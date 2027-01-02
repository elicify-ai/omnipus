// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// FR-024 (session-core): Stop discards the person's web/channel input that was
// admitted but not yet committed into the agent's model input. The archived
// message stays; it is labelled "discarded / stopped_before_delivery" in a
// read-only sidecar so REST and replay can show it, and the caller of the Stop
// learns which messages were discarded so a live client can be told at once.
package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// DiscardedInput names one undelivered person's message a Stop discarded.
type DiscardedInput struct {
	// SessionID is the session whose queue held the message.
	SessionID string
	// MessageID is the original archive entry id of the message.
	MessageID string
}

// discardUndeliveredHumanInput takes only messages that have not reached the
// model. A Stop's callback can notify the client and interrupt compute before
// the queued messages' labels are saved. With no callback the caller owns the
// strict save and gets its error directly.
func (al *AgentLoop) discardUndeliveredHumanInput(sessionID string, stop ...func([]DiscardedInput)) ([]DiscardedInput, error) {
	out := al.takeUndeliveredHumanInput(sessionID)
	if len(stop) == 0 {
		return out, al.saveDiscardedHumanInput(sessionID, out)
	}
	stop[0](out)
	if len(out) != 0 {
		go func(items []DiscardedInput) {
			if err := al.saveDiscardedHumanInput(sessionID, items); err != nil {
				al.reportDiscardedInputSaveFailure(sessionID, err)
			}
		}(slices.Clone(out))
	}
	return out, nil
}

// reportDiscardedInput tells the person that their messages did not run, then
// labels them in the background, because the store may be what is stuck.
func (al *AgentLoop) reportDiscardedInput(sessionID string, notify func(DiscardedInput), discarded []DiscardedInput) {
	notifyDiscarded(notify, discarded)
	go func() {
		if err := al.saveDiscardedHumanInput(sessionID, discarded); err != nil {
			al.reportDiscardedInputSaveFailure(sessionID, err)
		}
	}()
}

// discardInputLeftAfterEnd drops a person's messages that were still queued
// when their stopped turn's end had already been sent, and reports them like the
// queued input a Stop discards. left is what the queue held. The inputs that
// started the turn can be among it, because a failed continuation puts them
// back; they were delivered and are not reported. It returns the number reported.
func (al *AgentLoop) discardInputLeftAfterEnd(ctx context.Context, sessionID string, left []steeringQueueItem) int {
	var started []string
	if entry := ordinaryExecutionFromContext(ctx); entry != nil && entry.replyTurn != nil {
		started = entry.replyTurn.opts.InitialSteeringCorrelationIDs
	}
	var discarded []DiscardedInput
	for _, item := range left {
		if item.transcriptEntryID == "" || slices.Contains(started, item.correlationID) {
			continue
		}
		al.settleRequest(item.transcriptEntryID)
		discarded = append(discarded, DiscardedInput{SessionID: sessionID, MessageID: item.transcriptEntryID})
	}
	if len(discarded) > 0 {
		al.reportDiscardedInput(sessionID, al.stopDiscardHook(sessionID), discarded)
	}
	return len(discarded)
}

func (al *AgentLoop) takeUndeliveredHumanInput(sessionID string) []DiscardedInput {
	if al == nil || al.steering == nil {
		return nil
	}
	scopes := []string{sessionID}
	if ts := al.liveTurnForSession(sessionID); ts != nil && ts.sessionKey != "" && ts.sessionKey != sessionID {
		scopes = append(scopes, ts.sessionKey)
	}
	var out []DiscardedInput
	for _, scope := range scopes {
		for _, item := range al.steering.takeHumanItemsScope(scope) {
			if item.transcriptEntryID != "" {
				al.settleRequest(item.transcriptEntryID)
				out = append(out, DiscardedInput{SessionID: sessionID, MessageID: item.transcriptEntryID})
			}
		}
	}
	return out
}

func (al *AgentLoop) saveDiscardedHumanInput(sessionID string, discarded []DiscardedInput) error {
	var errs []error
	for _, input := range discarded {
		if err := al.DiscardRequest(sessionID, input.MessageID); err != nil {
			errs = append(errs, fmt.Errorf("revoke reply authority of discarded input %q: %w", input.MessageID, err))
		}
		if store := al.ResolveSessionStore(sessionID); store == nil {
			errs = append(errs, fmt.Errorf("label discarded input %q: no session store owns %q", input.MessageID, sessionID))
		} else if err := store.RecordInputDiscarded(sessionID, input.MessageID, ""); err != nil {
			errs = append(errs, fmt.Errorf("label discarded input %q: %w", input.MessageID, err))
		}
	}
	return errors.Join(errs...)
}

func (al *AgentLoop) reportDiscardedInputSaveFailure(sessionID string, err error) {
	logger.ErrorCF("agent", "stop: discarded input could not be recorded",
		map[string]any{"session_id": sessionID, "error": err.Error()})
	llm := TranslateTurnError(&messageNotSavedError{role: "user", cause: err})
	al.emitEvent(EventKindError, EventMeta{SessionKey: sessionID, TracePath: "stop.discard"}, ErrorPayload{
		Stage: "session_save", Code: string(llm.Code), Message: llm.Message, SessionID: sessionID,
	})
}

// #1512 (spec section 11 test 15; Chief Architect ruling option A, 16 Dec
// 2026): a person's message that reaches a session while a Stop is still
// winding it down (the Stop was accepted, its fence is in flight, the turn's
// end was not sent yet) does not run. It is dropped and reported the same way
// as the queued input the Stop itself discarded (discardUndeliveredHumanInput): its
// archive entry is labelled discarded, its reply authority revoked, and the
// Stop's OnInputDiscarded hook is told. A message that arrives after that end
// was sent waits for the landing instead (stop_waiting_input.go). Once the stop
// has landed, a message revives the session exactly as before (ADR-093, #1231).
// No wall-clock window.

type stopDiscardHookKey struct {
	al        *AgentLoop
	sessionID string
}

// stopDiscardHookEntry is one Stop's kept hook; token tells a later Stop's
// entry for the same session apart, so a window's cleanup never removes it.
type stopDiscardHookEntry struct {
	notify func(DiscardedInput)
	token  uint64
}

var (
	stopDiscardHooksMu  sync.Mutex
	stopDiscardHooksSeq uint64 // last token handed out; guarded by stopDiscardHooksMu
	// stopDiscardHooks holds the OnInputDiscarded hook of the latest Stop of
	// each session, only while that Stop winds the session down. The entry is
	// removed when the window ends: where the stop lands (the fence is
	// cleared), on revive, or at once when the Stop is refused or nothing is
	// in flight after it was accepted (keepStopDiscardHookWhileStopping).
	stopDiscardHooks = map[stopDiscardHookKey]stopDiscardHookEntry{}
)

// noteStopDiscardHook keeps notify (may be nil) as sessionID's latest Stop
// hook for #1512 drops and returns the entry's token (0: nothing kept).
func (al *AgentLoop) noteStopDiscardHook(sessionID string, notify func(DiscardedInput)) uint64 {
	sessionID = strings.TrimSpace(sessionID)
	if al == nil || sessionID == "" {
		return 0
	}
	stopDiscardHooksMu.Lock()
	defer stopDiscardHooksMu.Unlock()
	stopDiscardHooksSeq++
	stopDiscardHooks[stopDiscardHookKey{al: al, sessionID: sessionID}] = stopDiscardHookEntry{notify: notify, token: stopDiscardHooksSeq}
	return stopDiscardHooksSeq
}

// stopDiscardHook returns sessionID's latest Stop hook (nil when none).
func (al *AgentLoop) stopDiscardHook(sessionID string) func(DiscardedInput) {
	stopDiscardHooksMu.Lock()
	defer stopDiscardHooksMu.Unlock()
	return stopDiscardHooks[stopDiscardHookKey{al: al, sessionID: strings.TrimSpace(sessionID)}].notify
}

// stopDiscardHookHeld reports whether a Stop hook entry is kept for
// sessionID. Internal observation point for tests: after the stop has landed
// it is false.
func (al *AgentLoop) stopDiscardHookHeld(sessionID string) bool {
	stopDiscardHooksMu.Lock()
	defer stopDiscardHooksMu.Unlock()
	_, ok := stopDiscardHooks[stopDiscardHookKey{al: al, sessionID: strings.TrimSpace(sessionID)}]
	return ok
}

// forgetStopDiscardHook removes sessionID's kept hook if it is still the
// entry token named; a newer Stop's entry is left alone.
func (al *AgentLoop) forgetStopDiscardHook(sessionID string, token uint64) {
	key := stopDiscardHookKey{al: al, sessionID: strings.TrimSpace(sessionID)}
	stopDiscardHooksMu.Lock()
	defer stopDiscardHooksMu.Unlock()
	if entry, ok := stopDiscardHooks[key]; ok && entry.token == token {
		delete(stopDiscardHooks, key)
	}
}

// keepStopDiscardHookWhileStopping keeps notify as sessionID's Stop hook
// after its Stop was accepted, only while a stop fence is in flight on the
// session's record. It notes first and checks second, so the entry can never
// outlive the window: a landing that ran before the check is seen by it, and
// one that runs after the note removes the entry itself
// (endStopDiscardWindow). It also restores the entry of a Stop whose
// pre-acceptance entry an earlier stop's landing removed.
func (al *AgentLoop) keepStopDiscardHookWhileStopping(sessionID string, notify func(DiscardedInput)) {
	token := al.noteStopDiscardHook(sessionID, notify)
	if token == 0 {
		return
	}
	if lifecycle := al.GetSessionLifecycleStore(); lifecycle != nil {
		if rec, err := lifecycle.Load(sessionID); err == nil && rec != nil && lifecycleInFlightStopFence(rec) {
			return
		}
	}
	al.forgetStopDiscardHook(sessionID, token)
}

// endStopDiscardWindow removes sessionID's kept Stop hook and releases the
// messages that waited for this moment: the window ended because the stop
// landed (its fence was cleared) or the session was revived.
// Called right after the landing or revive write on the lifecycle record.
// Entries are created only by an accepted Stop and removed by that write. No
// delete path removes a lifecycle record whose stop is still open (pruning
// takes terminal records only), so the landing still runs and removes the
// entry even when the session's files were deleted first.
func (al *AgentLoop) endStopDiscardWindow(sessionID string) {
	key := stopDiscardHookKey{al: al, sessionID: strings.TrimSpace(sessionID)}
	stopDiscardHooksMu.Lock()
	delete(stopDiscardHooks, key)
	stopDiscardHooksMu.Unlock()
	al.releaseWaitingInputs(sessionID)
}

// endStopDiscardWindow is the canceller's form for its own landing and revive
// writes: it ends the window on the AgentLoop that owns this canceller.
func (c *SteerCanceller) endStopDiscardWindow(sessionID string) {
	steerCancellerRegistryMu.Lock()
	var owners []*AgentLoop
	for al, owned := range steerCancellerRegistry {
		if owned == c {
			owners = append(owners, al)
		}
	}
	steerCancellerRegistryMu.Unlock()
	for _, al := range owners {
		al.endStopDiscardWindow(sessionID)
	}
}

// discardStoppingInput drops a person's message that reached sessionID while
// a Stop is in flight: no turn starts on it. entryID is the archive entry the
// sender already wrote for it (bus.InboundMessage.TranscriptEntryID, never
// empty here); it is labelled discarded / stopped_before_delivery, its reply
// authority revoked, and notify (the Stop's OnInputDiscarded hook) told. A
// label failure is returned; the message is still dropped and reported.
func (al *AgentLoop) discardStoppingInput(sessionID, entryID string, notify func(DiscardedInput)) error {
	var errs []error
	if store := al.ResolveSessionStore(sessionID); store == nil {
		errs = append(errs, fmt.Errorf("label discarded input %q: no session store owns %q", entryID, sessionID))
	} else if err := store.RecordInputDiscarded(sessionID, entryID, ""); err != nil {
		errs = append(errs, fmt.Errorf("label discarded input %q: %w", entryID, err))
	}
	if dErr := al.DiscardRequest(sessionID, entryID); dErr != nil {
		errs = append(errs, fmt.Errorf("revoke reply authority of discarded input %q: %w", entryID, dErr))
	}
	notifyDiscarded(notify, []DiscardedInput{{SessionID: sessionID, MessageID: entryID}})
	err := errors.Join(errs...)
	if err != nil {
		logger.ErrorCF("agent", "#1512: a message dropped while a Stop was in flight could not be labelled",
			map[string]any{"session_id": sessionID, "entry_id": entryID, "error": err.Error()})
	}
	return err
}
