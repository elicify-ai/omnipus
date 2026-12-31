// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ADR-093 D4 — an open conversation keeps its delegation. The ordinary
// inbound-turn admission path (processMessage) admits the turn through a
// revival check: when the message's chat's own lifecycle record is terminal
// or durably stopped at its current generation, the record is revived (new
// generation via resumed_from, terminal history immutable) BEFORE any tool
// runs, so a delegate call in that very turn succeeds.
//
// Root goal follow-ups also reuse this ordinary admission/completion wrapper.
// They retain their system origin and use handback revival authority: a finished
// root may start its next round, but a system wake never resumes a stopped root.
// Other system messages keep their existing entry paths.

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// reviveInboundIsHumanTurn is MIN-004's human predicate: only an ordinary
// human message can revive. A system wake arrives with channel "system"
// and/or the steer-wake metadata key
// (loop_inbound.go::processSystemMessage's own dispatch key) and is excluded.
func reviveInboundIsHumanTurn(msg bus.InboundMessage) bool {
	if msg.Channel == "system" || msg.Metadata[ownerWakeMetadataKey] != "" {
		return false
	}
	return msg.Metadata["steer_message_id"] == ""
}

// lifecycleInFlightStopFence reports whether rec carries a stop fence for
// its CURRENT generation while the record is still live — not terminal and
// not LifecycleStopped (i.e. queued, running, or needs_input). This is the
// dying-turn shape LifecycleRecord.Stopped() also reports true for: the stop
// has been stamped but the turn it targets has not exited yet, so admission
// still refuses any new work in the session's name (the delegate
// steer/respond closures refuse it, SteerLauncher.Dispatch refuses it).
// Reviving this shape would clear the fence, mark the record queued and
// clear its ExecutionID, then strand a helper nobody runs; running a fresh
// turn on it would start a SECOND turn on the dying session. A landed
// LifecycleStopped record and a terminal record are never this shape — both
// stay revivable.
func lifecycleInFlightStopFence(rec *session.LifecycleRecord) bool {
	if rec == nil || rec.Stop == nil {
		return false
	}
	if rec.Terminal() || rec.State == session.LifecycleStopped {
		return false
	}
	return rec.Stop.Generation == rec.Generation
}

// inboundStopFenceInFlight returns a visible error when msg's session's own
// lifecycle record carries an in-flight stop fence
// (lifecycleInFlightStopFence) — the one shape the ordinary inbound-turn
// admission must neither revive nor run a second turn on
// (runInboundTurnWithRevival). A blank id, a missing store, a gone record
// (ErrLifecycleNotFound) and every non-fence shape are nil: the revivable
// check and the plain turn keep their existing behavior. An unreadable
// record — a read failure other than not-found — is returned wrapped:
// runInboundTurnWithRevival refuses the message with it, a visible failure
// the sender can retry, instead of proceeding on a fence check that never
// ran.
func (al *AgentLoop) inboundStopFenceInFlight(sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	store := al.GetSessionLifecycleStore()
	if sessionID == "" || store == nil {
		return nil
	}
	rec, err := store.Load(sessionID)
	if err != nil {
		if errors.Is(err, session.ErrLifecycleNotFound) {
			return nil // no record: no fence can be in flight
		}
		return fmt.Errorf("steer: inbound stop-fence check: load session %q: %w", sessionID, err)
	}
	if !lifecycleInFlightStopFence(rec) {
		return nil
	}
	// curatedTurnError, not a plain error: the text is Omnipus-authored and
	// provider-free, so the session worker publishes it as written
	// (translate_error.go::userVisibleTurnError) instead of the generic
	// "can't tell why" sentence the classifier would give an untyped error.
	return &curatedTurnError{text: fmt.Sprintf("session %s is stopping (a stop is in flight for its current generation); retry once the stop has landed", sessionID)}
}

// inboundRevivable reports whether sessionID's lifecycle record is terminal
// or has LANDED LifecycleStopped — the two states ADR-093 D4 lets an
// ordinary human message revive. An in-flight stop fence (Stopped() is also
// true for that shape: a Stop stamped for the current generation while the
// state is still live) is NOT revivable here — the dying turn is still
// registered, and inboundStopFenceInFlight refuses it upstream with a
// visible error. No record (ErrLifecycleNotFound), a blank id or a missing
// store is not revivable: nothing to revive, nothing to guess about. Any
// OTHER Load error is a real read failure: it is logged at error level with
// the session id and still reads as "not revivable" (the turn must run),
// but the log keeps a broken record from being indistinguishable from a
// healthy one afterwards (gate SFH#2).
func (al *AgentLoop) inboundRevivable(sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	store := al.GetSessionLifecycleStore()
	if sessionID == "" || store == nil {
		return false
	}
	rec, err := store.Load(sessionID)
	if err != nil {
		if !errors.Is(err, session.ErrLifecycleNotFound) {
			logger.ErrorCF("agent", "adr093: inbound revival check could not read the lifecycle record",
				map[string]any{"session_id": sessionID, "error": err.Error()})
		}
		return false
	}
	// Terminal OR landed LifecycleStopped only — deliberately not Stopped():
	// Stopped() is also true for an in-flight fence, and that shape must
	// never read as revivable (see lifecycleInFlightStopFence).
	return rec.Terminal() || rec.State == session.LifecycleStopped
}

// resetUnifiedMetaStatusActive is the shared post-revive session-list status
// reset (ADR-093 MIN-002), used by the human-message path
// (reviveOrdinaryRecordWithExecution) and the child-revive path (steering.go::
// ReviveStoppedSession). It never reports success falsely (gate SFH#4): a
// failed SetMeta or a missing store is error-logged with the session id — but
// not returned as an error, because every caller has already completed the
// actual revive by the time this runs; returning the failure here would make
// runInboundTurnWithRevival log the FALSE claim that the revive failed and
// the turn runs unrevived when the record is in fact live on its new
// generation. reconcileUnifiedMetaStatus (boot_sweep.go) repairs a
// still-stale list status on the next boot.
func (al *AgentLoop) resetUnifiedMetaStatusActive(sessionID string) {
	if store := al.ResolveSessionStore(sessionID); store != nil {
		active := session.StatusActive
		if err := store.SetMeta(sessionID, session.MetaPatch{Status: &active}); err != nil {
			logger.ErrorCF("agent", "adr093: record revived, but resetting the session-list status to active failed",
				map[string]any{"session_id": sessionID, "error": err.Error()})
		}
		return
	}
	logger.ErrorCF("agent", "adr093: record revived, but no session store owns this session — the session-list status was not reset to active",
		map[string]any{"session_id": sessionID})
}

// ordinaryRedirectAdmittedTestHook is a test-only synchronization seam fired
// in runInboundTurnWithRevival right after the admitted turn has finished a
// redirect's hand-over (finishPendingRedirectAdmitted), before the turn runs.
// It lets a test act exactly once a Stop can reach the new turn (#2043
// FR-036), without timing. It receives the session id only. Always nil in
// production; set only by tests in this package, which restore it with
// t.Cleanup.
var ordinaryRedirectAdmittedTestHook func(sessionID string)

// runInboundTurnWithRevival prepares a genuine lifecycle-backed ordinary
// admission before constructing its turn. Stopped resumes retain the
// generation; terminal follow-ups use Revive's next generation. Preparation
// errors are visible and never fall through to an unstamped execution.
// A session worker retains ownership through its full drain/output tail;
// a direct caller completes its own disposition after runAgentLoop returns.
func (al *AgentLoop) runInboundTurnWithRevival(
	ctx context.Context,
	agent *AgentInstance,
	msg bus.InboundMessage,
	opts processOptions,
) (resp string, usedAgent *AgentInstance, runErr error) {
	entry := ordinaryExecutionFromContext(ctx)
	directOwner := entry == nil
	if directOwner {
		ctx, entry = ordinaryExecutionContext(ctx)
	}
	// A group-chat room request re-checks its room under the room lock before
	// it is dequeued into a turn (FR-217): a request cancelled by /pause, a
	// member removal or a room deletion never runs.
	room, proceed := al.gateRoomRequest(msg)
	if !proceed {
		return "", agent, nil
	}
	opts.roomCost = al.newTurnRoomMeter(msg)
	defer func() { runErr = errors.Join(runErr, al.finishRoomTurn(opts.roomCost, runErr)) }()
	preparation, prepErr := al.prepareOrdinaryExecution(ctx, msg, opts)
	prepErr = errors.Join(prepErr, room.prepared(prepErr))
	if errors.Is(prepErr, errOwnerWakeRetained) {
		// F8: the chat was stopped; the answer stays in its transcript and the
		// owner is not run. Nothing is reported - a Stop is not a failure.
		// A re-published held request is dropped again: let the next admitted
		// turn re-publish it.
		if msg.TranscriptEntryID != "" {
			al.heldRepublished.Delete(msg.TranscriptEntryID)
		}
		logger.InfoCF("agent", "owner wake dropped: the conversation is stopped; the answer is retained in its transcript",
			map[string]any{"session_id": msg.SessionID})
		return "", agent, nil
	}
	if prepErr != nil {
		return "", agent, prepErr
	}
	// The turn is admitted: a request this inbound carries is now given to the
	// model (idempotent with the session worker's own mark).
	al.markRequestDelivered(msg.SessionID, msg.TranscriptEntryID)
	// #2043 FR-036: a redirect handing its instruction to this turn is done;
	// a Stop that waited for the hand-over now reaches this turn.
	finishPendingRedirectAdmitted(ctx)
	if ordinaryRedirectAdmittedTestHook != nil {
		ordinaryRedirectAdmittedTestHook(msg.SessionID)
	}
	d := preparation.execution
	entry.disposition = d
	opts.executionDisposition = d
	if msg.Channel == "webchat" && msg.OperatorPrompt && msg.SessionID == opts.TranscriptSessionID {
		opts.ordinarySavedInputID = msg.TranscriptEntryID
	}
	if directOwner {
		defer func() { runErr = errors.Join(runErr, al.finishExecutionDisposition(d)) }()
	}
	if id := inboundMetadata(msg, secretResumeMetadataKey); id != "" {
		secretRecord, claimed, claimErr := al.SecretRequests().ClaimResume(id, msg.SessionID)
		if claimErr != nil || !claimed {
			return "", agent, claimErr
		}
		opts.UserMessage = secretrequest.ResumeMessage(secretRecord)
	}
	resp, runErr = al.runAgentLoop(ctx, agent, opts)
	d.recordTurnOutcome(runErr)
	return resp, agent, runErr
}
