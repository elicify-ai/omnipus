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
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// DiscardedInput names one undelivered person's message a Stop discarded.
type DiscardedInput struct {
	// SessionID is the session whose queue held the message.
	SessionID string
	// MessageID is the original archive entry id of the message.
	MessageID string
}

// discardUndeliveredHumanInput removes sessionID's queued human input (items
// without a delegate steer receipt that are not upward wakes) and labels each
// archived original discarded. Input already committed into a running turn is
// not in the queue and is untouched. A failure to label one message is returned
// (joined) - the message is still discarded, its reply authority still revoked
// and it is still reported, never left to be consumed.
func (al *AgentLoop) discardUndeliveredHumanInput(sessionID string) ([]DiscardedInput, error) {
	if al == nil || al.steering == nil {
		return nil, nil
	}
	scopes := []string{sessionID}
	// An ordinary chat's turn is registered (and its queue scoped) under the
	// agent-scoped key agent:<agent>:session:<id>, not the bare session id;
	// liveTurnForSession resolves both that and a helper's bare-id turn.
	if ts := al.liveTurnForSession(sessionID); ts != nil && ts.sessionKey != "" && ts.sessionKey != sessionID {
		scopes = append(scopes, ts.sessionKey)
	}
	var out []DiscardedInput
	var errs []error
	for _, scope := range scopes {
		for _, item := range al.steering.takeHumanItemsScope(scope) {
			if item.transcriptEntryID == "" {
				continue // never archived (no entry to label)
			}
			// The message has left the queue whether or not its label can be
			// written, so a label failure is reported but must never stop the
			// reply authority from being revoked or the caller from learning
			// the message was discarded.
			if store := al.ResolveSessionStore(sessionID); store == nil {
				errs = append(errs, fmt.Errorf("label discarded input %q: no session store owns %q", item.transcriptEntryID, sessionID))
			} else if err := store.RecordInputDiscarded(sessionID, item.transcriptEntryID, ""); err != nil {
				errs = append(errs, fmt.Errorf("label discarded input %q: %w", item.transcriptEntryID, err))
			}
			// F4: when the discarded input is an admitted U8 request, its reply
			// authority ends with it. A message with no capture is a no-op.
			if dErr := al.DiscardRequest(sessionID, item.transcriptEntryID); dErr != nil {
				errs = append(errs, fmt.Errorf("revoke reply authority of discarded input %q: %w", item.transcriptEntryID, dErr))
			}
			out = append(out, DiscardedInput{SessionID: sessionID, MessageID: item.transcriptEntryID})
		}
	}
	err := errors.Join(errs...)
	if err != nil {
		logger.ErrorCF("agent", "stop: discarded input could not be labelled",
			map[string]any{"session_id": sessionID, "error": err.Error()})
	}
	return out, err
}

// #1512 (spec section 11 test 15; Chief Architect ruling option A, 16 Dec
// 2026): a person's message that reaches a session while a Stop is still
// winding it down (the Stop was accepted, its fence is in flight, the turn has
// not ended) does not run. It is dropped and reported the same way as the
// queued input the Stop itself discarded (discardUndeliveredHumanInput): its
// archive entry is labelled discarded, its reply authority revoked, and the
// Stop's OnInputDiscarded hook is told. Once the stop has landed, a message
// revives the session exactly as before (ADR-093, #1231). No wall-clock window.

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
	// removed when the window ends (watchStopDiscardWindow): the stop has
	// landed (no fence in flight and no live turn), the record is gone
	// (deleted), or the Stop was refused; a revive happens only after the
	// stop landed. A bound on the watch keeps the map from growing even if a
	// stop never lands.
	stopDiscardHooks = map[stopDiscardHookKey]stopDiscardHookEntry{}
)

// stopDiscardWindowPoll is how often watchStopDiscardWindow re-reads the
// session; a var so tests can shrink it.
var stopDiscardWindowPoll = 25 * time.Millisecond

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

// stopDiscardWindowOpen reports whether a Stop is still winding sessionID
// down: its lifecycle record carries an in-flight stop fence, or the stopped
// generation's turn is still registered. stoppedGen is the record's
// generation when the Stop was accepted (-1: the session has no record, so
// only the live turn counts). A revive mints a new generation, so its new
// turn does not hold the window open; a record that is gone (deleted) or
// unreadable closes it.
func (al *AgentLoop) stopDiscardWindowOpen(sessionID string, stoppedGen int) bool {
	live := al.liveTurnForSession(sessionID) != nil
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil || stoppedGen < 0 {
		return live
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil || rec == nil {
		return false
	}
	if lifecycleInFlightStopFence(rec) {
		return true
	}
	return live && rec.Generation == stoppedGen
}

// watchStopDiscardWindow removes the Stop hook entry token of sessionID once
// the window ends (stopDiscardWindowOpen is false), and at the latest when
// the Stop's own escalation is over (hard abort, detach and the settle
// margin), so no entry outlives its Stop.
func (al *AgentLoop) watchStopDiscardWindow(sessionID string, token uint64) {
	if token == 0 {
		return
	}
	deadline := time.Now().Add(cancelHardAbortDelay + cancelDetachDelay + stopSettleMargin)
	poll := stopDiscardWindowPoll
	stoppedGen := -1
	if lifecycle := al.GetSessionLifecycleStore(); lifecycle != nil {
		if rec, err := lifecycle.Load(sessionID); err == nil && rec != nil {
			stoppedGen = rec.Generation
		}
	}
	go func() {
		defer al.forgetStopDiscardHook(sessionID, token)
		for time.Now().Before(deadline) && al.stopDiscardWindowOpen(sessionID, stoppedGen) {
			time.Sleep(poll)
		}
	}()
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
