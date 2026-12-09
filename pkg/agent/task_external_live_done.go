// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// task_external_live_done.go — the done that ends a Board task run's turn on
// an external-CLI worker (#1994).
//
// A native task run's turn ends its open task chat with one done frame
// (runTurn's finalizeStreamer). The external-CLI task turn sent the run's
// tool_call_start/tool_call_end frames to that chat but never a done, so a
// viewer's chat stayed "Waiting for response" with Stop after the run ended,
// until a reload. The steered helper body already ends with a done
// (external_live_view.go, #1895); this gives the task body the same end.
package agent

import (
	"context"
	"errors"
)

// endTaskExternalLiveView sends the done that ends an external-CLI task turn
// in its task chat, marked failed when the turn failed. ts is the turn of the
// last CLI invocation; an invocation that a steer continuation superseded
// never sends one, so a chat sees exactly one done per task turn and no idle
// gap while the resumed run works (#1895).
//
// Only the done is sent here: every text, tool and error row of the run is
// already saved, so the streamer writes nothing, and a run failure stays
// reported where it is today (the run's error frame and the task run loop's
// failure row). When another execution now owns the session, its working
// state is not ended (A4, as settleDeferredExternalLiveDone); when ownership
// cannot be read and no other turn is registered, the done is sent and the
// read error logged (SFH-R2-1).
//
// The streamer's finalize error is returned for the caller to join into the
// turn's outcome, as on the native path (#1178), without the turn's latched
// transcript-save failure, which does not fail the run (ruling R1-d) but is
// announced to the chat once, as finishExternalLiveView does.
func (al *AgentLoop) endTaskExternalLiveView(ctx context.Context, ts *turnState, runErr error) error {
	if ts == nil {
		return nil
	}
	// A transcript-save failure latched during the run is made visible once
	// (SFH-1 of #1895, announceExternalSaveFailure), whether or not a done is
	// sent below; it does not fail the run (ruling R1-d).
	al.announceExternalSaveFailure(ts)
	o := al.sessionOwnership(ts)
	if o.registeredOther {
		if o.loadErr != nil {
			al.logOwnershipUnknown(ts, "task_done_suppressed_registered_owner", o.loadErr)
		}
		return nil
	}
	if o.loadErr == nil && o.recordOther {
		return nil
	}
	if o.loadErr != nil {
		al.logOwnershipUnknown(ts, "task_done_published", o.loadErr)
	}
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		ts.markTurnFailed()
	}
	ts.mu.RLock()
	active := ts.lastStreamer != nil
	ts.mu.RUnlock()
	if !active {
		if _, ok := ts.acquireExternalStreamer(al); !ok {
			// No chat is open on this session: nothing to end.
			return nil
		}
	}
	ts.markLastStreamerTranscriptPersisted()
	err := ts.finalizeStreamer(ctx)
	// finalizeStreamer can latch a save failure of its own (the pending call
	// accounting flush): announce it (once per turn), then keep it out of the
	// turn's error.
	if saveErr := ts.callAccountingError(); saveErr != nil {
		al.announceExternalSaveFailure(ts)
		err = withoutSaveFailure(err, saveErr)
	}
	return err
}
