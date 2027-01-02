// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// A person's message that reaches a chat after the stopped turn's end was sent,
// but before the Stop has landed on the chat's record, waits here. Nothing may
// run on the chat until the Stop lands, yet the person has seen the old turn
// end, so the message is not part of what that Stop discards (#1512). The
// landing releases it and it runs as an ordinary new turn. A later Stop, or a
// Stop that cannot land, drops it and the person is told.
//
// The list is held in memory only. Every input in it is already saved.
package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// waitingInput is one waiting message. pending is the hand-over a redirect
// uses too: through it a Stop either drops the message or, once the message is
// being handed to its new turn, waits and then stops that turn.
type waitingInput struct {
	msg     bus.InboundMessage
	pending *pendingRedirect
}

func (w *waitingInput) stopped() bool { return w.pending.wasStopped() }

// waitingInputs are one chat's waiting messages in the order they arrived.
type waitingInputs struct {
	items []*waitingInput
	// running: released; one goroutine runs them, one turn after the other.
	running bool
	// notify is the hook of the latest Stop the messages waited on.
	notify func(DiscardedInput)
}

var (
	waitingInputsMu sync.Mutex
	// waitingInputsByChat holds a chat's entry only while a message waits or
	// its released messages are running.
	waitingInputsByChat = map[stopDiscardHookKey]*waitingInputs{}
)

func (al *AgentLoop) waitingInputsKey(sessionID string) stopDiscardHookKey {
	return stopDiscardHookKey{al: al, sessionID: strings.TrimSpace(sessionID)}
}

// hasWaitingInputs reports whether messages wait on sessionID's Stop, or still
// run one after the other after its landing.
func (al *AgentLoop) hasWaitingInputs(sessionID string) bool {
	waitingInputsMu.Lock()
	defer waitingInputsMu.Unlock()
	return waitingInputsByChat[al.waitingInputsKey(sessionID)] != nil
}

// addWaitingInput puts msg behind the messages already waiting. false: as many
// wait as a chat's queue may hold.
func (al *AgentLoop) addWaitingInput(sessionID string, msg bus.InboundMessage) bool {
	hook := al.stopDiscardHook(sessionID)
	key := al.waitingInputsKey(sessionID)
	waitingInputsMu.Lock()
	defer waitingInputsMu.Unlock()
	list := waitingInputsByChat[key]
	if list == nil {
		list = &waitingInputs{}
		waitingInputsByChat[key] = list
	}
	if len(list.items) >= MaxQueueSize {
		return false
	}
	if hook != nil {
		list.notify = hook
	}
	list.items = append(list.items, &waitingInput{msg: msg, pending: al.registerPendingRedirect(key.sessionID)})
	return true
}

// takeStoppingInput decides what happens to a person's saved message that
// reached sessionID while a Stop is in flight, or while earlier messages wait
// on that Stop. taken: the message was dropped and reported (the stopped turn's
// end was not sent yet), or it waits. Otherwise the Stop landed first and rec
// is the record as it is now.
//
// entryMu is held from the record read to the add. The stopped execution holds
// it from its retirement to its landing write, so a message is either in the
// list before the Stop lands, or sees the landed record.
func (al *AgentLoop) takeStoppingInput(sessionID string, msg bus.InboundMessage) (taken bool, rec *session.LifecycleRecord, err error) {
	gate := al.steerAdmission()
	gate.entryMu.Lock()
	rec, err = al.GetSessionLifecycleStore().Load(sessionID)
	if err != nil {
		gate.entryMu.Unlock()
		return false, nil, fmt.Errorf("read %q while its Stop is in flight: %w", sessionID, err)
	}
	stopping := lifecycleInFlightStopFence(rec)
	if stopping {
		taken = al.executionDispositionFor(al.executionClaimFor(rec)).endSent() && al.addWaitingInput(sessionID, msg)
	} else if al.hasWaitingInputs(sessionID) {
		taken = al.addWaitingInput(sessionID, msg)
	}
	gate.entryMu.Unlock()
	if taken || !stopping {
		return taken, rec, nil
	}
	if derr := al.discardStoppingInput(sessionID, strings.TrimSpace(msg.TranscriptEntryID), al.stopDiscardHook(sessionID)); derr != nil {
		logger.WarnCF("agent", "#1512: message dropped while a Stop was in flight; its discarded label failed",
			map[string]any{"session_id": sessionID, "error": derr.Error()})
	}
	return true, rec, nil
}

// joinWaitingInputs puts a person's message behind the ones that wait on a
// Stop, or that run one after the other after its landing, so a later message
// never overtakes an earlier one. false: none wait; the caller routes msg.
func (al *AgentLoop) joinWaitingInputs(msg bus.InboundMessage) bool {
	if !reviveInboundIsHumanTurn(msg) || strings.TrimSpace(msg.TranscriptEntryID) == "" ||
		inboundMetadata(msg, secretResumeMetadataKey) != "" || !al.hasWaitingInputs(msg.SessionID) {
		return false
	}
	taken, _, err := al.takeStoppingInput(strings.TrimSpace(msg.SessionID), msg)
	if err != nil {
		logger.WarnCF("agent", "a message could not join the messages waiting on a Stop; it is routed as usual",
			map[string]any{"session_id": msg.SessionID, "error": err.Error()})
	}
	return taken
}

// releaseWaitingInputs runs sessionID's waiting messages: its Stop landed.
func (al *AgentLoop) releaseWaitingInputs(sessionID string) {
	key := al.waitingInputsKey(sessionID)
	waitingInputsMu.Lock()
	defer waitingInputsMu.Unlock()
	list := waitingInputsByChat[key]
	if list == nil || list.running {
		return
	}
	list.running = true
	go al.runWaitingInputs(key.sessionID)
}

// runWaitingInputs gives each waiting message its own ordinary turn, in order.
// Each starts when the one before it has fully ended.
func (al *AgentLoop) runWaitingInputs(sessionID string) {
	for {
		item := al.nextWaitingInput(sessionID)
		if item == nil {
			return
		}
		if !al.awaitSettledExecution(sessionID) {
			al.dropWaitingInputs(sessionID, nil, nil) // shutting down
			continue
		}
		if !item.pending.beginHandoff() {
			al.dropWaitingInputs(sessionID, nil, (*waitingInput).stopped)
			continue
		}
		if !al.removeWaitingInput(sessionID, item) {
			item.pending.finish()
			continue
		}
		sessionKey := ""
		// A routing failure is reported by the turn itself.
		if route, _, err := al.resolveMessageRoute(item.msg); err == nil {
			sessionKey = resolveScopeKey(route, item.msg.SessionKey)
		}
		ended := make(chan struct{})
		if !al.runRevivedOrdinaryTurnThen(item.msg, sessionKey, nil, item.pending, func() { close(ended) }) {
			al.reportDroppedWaitingInputs(sessionID, al.waitingInputsNotify(sessionID), []*waitingInput{item})
			continue
		}
		<-ended
	}
}

// nextWaitingInput is the first waiting message, still in the list. With none
// left it removes the chat's entry and returns nil.
func (al *AgentLoop) nextWaitingInput(sessionID string) *waitingInput {
	key := al.waitingInputsKey(sessionID)
	waitingInputsMu.Lock()
	defer waitingInputsMu.Unlock()
	list := waitingInputsByChat[key]
	if list == nil {
		return nil
	}
	if len(list.items) == 0 {
		delete(waitingInputsByChat, key)
		return nil
	}
	return list.items[0]
}

func (al *AgentLoop) removeWaitingInput(sessionID string, item *waitingInput) bool {
	waitingInputsMu.Lock()
	defer waitingInputsMu.Unlock()
	list := waitingInputsByChat[al.waitingInputsKey(sessionID)]
	if list == nil {
		return false
	}
	at := slices.Index(list.items, item)
	if at < 0 {
		return false
	}
	list.items = slices.Delete(list.items, at, at+1)
	return true
}

// awaitSettledExecution waits until no execution of sessionID is unsettled.
// false: the loop is shutting down.
func (al *AgentLoop) awaitSettledExecution(sessionID string) bool {
	if al.admission == nil {
		return true
	}
	stopping := al.inboundRunContext().Done()
	for {
		var previous *executionDisposition
		al.admission.mu.Lock()
		if owner := al.admission.activeScopes[sessionID]; owner != nil {
			previous = owner.execution
		}
		al.admission.mu.Unlock()
		if previous == nil {
			return true
		}
		select {
		case <-previous.done:
		case <-stopping:
			return false
		}
	}
}

func (al *AgentLoop) waitingInputsNotify(sessionID string) func(DiscardedInput) {
	waitingInputsMu.Lock()
	defer waitingInputsMu.Unlock()
	if list := waitingInputsByChat[al.waitingInputsKey(sessionID)]; list != nil {
		return list.notify
	}
	return nil
}

// dropWaitingInputs drops the waiting messages that match (nil: all) and tells
// the person. notify is the hook of the Stop that drops them; nil uses the one
// kept with the list.
func (al *AgentLoop) dropWaitingInputs(sessionID string, notify func(DiscardedInput), match func(*waitingInput) bool) {
	key := al.waitingInputsKey(sessionID)
	waitingInputsMu.Lock()
	list := waitingInputsByChat[key]
	if list == nil {
		waitingInputsMu.Unlock()
		return
	}
	var dropped []*waitingInput
	list.items = slices.DeleteFunc(list.items, func(item *waitingInput) bool {
		if match != nil && !match(item) {
			return false
		}
		dropped = append(dropped, item)
		return true
	})
	if notify == nil {
		notify = list.notify
	}
	if len(list.items) == 0 && !list.running {
		delete(waitingInputsByChat, key)
	}
	waitingInputsMu.Unlock()
	al.reportDroppedWaitingInputs(sessionID, notify, dropped)
}

// reportDroppedWaitingInputs tells the person that dropped messages did not run
// and labels them, like the queued input a Stop discards: the person first, the
// labels in the background, because the store may be what is stuck.
func (al *AgentLoop) reportDroppedWaitingInputs(sessionID string, notify func(DiscardedInput), dropped []*waitingInput) {
	if len(dropped) == 0 {
		return
	}
	discarded := make([]DiscardedInput, 0, len(dropped))
	for _, item := range dropped {
		item.pending.finish()
		al.settleRequest(item.msg.TranscriptEntryID)
		discarded = append(discarded, DiscardedInput{SessionID: sessionID, MessageID: item.msg.TranscriptEntryID})
	}
	logger.InfoCF("agent", "messages that waited for a Stop to land were dropped; they did not run",
		map[string]any{"session_id": sessionID, "count": len(discarded)})
	notifyDiscarded(notify, discarded)
	go func() {
		if err := al.saveDiscardedHumanInput(sessionID, discarded); err != nil {
			al.reportDiscardedInputSaveFailure(sessionID, err)
		}
	}()
}

// dropWaitingInputsIfNotLanded ends the wait on a Stop that could not land:
// claim's execution is over and nothing else lands its fence, so no release can
// follow. A landed Stop already released the messages.
func (al *AgentLoop) dropWaitingInputsIfNotLanded(claim executionClaim) {
	if !al.hasWaitingInputs(claim.SessionID) {
		return
	}
	rec, err := al.GetSessionLifecycleStore().Load(claim.SessionID)
	if err == nil && (!lifecycleInFlightStopFence(rec) || al.executionClaimFor(rec) != claim) {
		return
	}
	fields := map[string]any{"session_id": claim.SessionID}
	if err != nil {
		fields["error"] = err.Error()
	}
	logger.WarnCF("agent", "a Stop did not land; the messages waiting for it are dropped", fields)
	al.dropWaitingInputs(claim.SessionID, nil, nil)
}

// endSent reports whether the end of this execution's latest turn was sent to
// the person. The turn's end claim is that decision: it is taken just before
// the done frame goes out. A turn without the claim (another channel, a helper)
// never reports it. Called under entryMu, which guards turn.
func (d *executionDisposition) endSent() bool {
	return d != nil && d.turn != nil && d.turn.toolSaveTerminal != nil &&
		d.turn.toolSaveTerminal.owner.Load() != toolSaveTerminalOpen
}

// claimOrdinaryReplyEnd takes the end claim for an answer that did not stream:
// the channel sends the turn's done frame with it.
func claimOrdinaryReplyEnd(ctx context.Context) {
	if entry := ordinaryExecutionFromContext(ctx); entry != nil && entry.replyTurn != nil && entry.replyTurn.toolSaveTerminal != nil {
		entry.replyTurn.toolSaveTerminal.owner.CompareAndSwap(toolSaveTerminalOpen, toolSaveTerminalStreamed)
	}
}
