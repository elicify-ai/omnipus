package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// ErrPreviousExecutionPending refuses an ordinary admission while the previous
// execution of the same chat session has not settled its disposition. The user
// text for it lives in TranslateTurnError.
var ErrPreviousExecutionPending = errors.New("ordinary admission: previous execution disposition is still pending")

// ordinaryAdmissionRefusalError marks a refusal produced by the ORDINARY (human,
// scheduled, hand-back) admission, as opposed to a steered dispatch or a
// cancel. It unwraps to its cause, so a refusal caused by
// steer.ErrStaleGeneration still satisfies errors.Is(err, steer.ErrStaleGeneration)
// for the callers that rely on it; TranslateTurnError maps only this type (and
// ErrPreviousExecutionPending) to the "still finishing" sentence.
type ordinaryAdmissionRefusalError struct{ cause error }

func (e *ordinaryAdmissionRefusalError) Error() string { return e.cause.Error() }
func (e *ordinaryAdmissionRefusalError) Unwrap() error { return e.cause }

func refuseOrdinaryAdmission(cause error) error { return &ordinaryAdmissionRefusalError{cause: cause} }

// refuseOrdinaryIfStale marks err as an ordinary-admission refusal when it is a
// stale-generation refusal, and returns every other error unchanged.
func refuseOrdinaryIfStale(err error) error {
	if errors.Is(err, steer.ErrStaleGeneration) {
		return refuseOrdinaryAdmission(err)
	}
	return err
}

// The worker's outer processTurn owns this carrier through its continuation,
// response and typing-stop tails. A direct processMessage owns its own carrier.
type ordinaryExecutionEntry struct {
	disposition *executionDisposition
	// The exact producer and its settled live-end decision travel together.
	// Successive steering turns can share a disposition but never a turn.
	replyTurn *turnState
}
type ordinaryExecutionEntryKey struct{}

func ordinaryExecutionContext(ctx context.Context) (context.Context, *ordinaryExecutionEntry) {
	entry := &ordinaryExecutionEntry{}
	return context.WithValue(ctx, ordinaryExecutionEntryKey{}, entry), entry
}

func ordinaryExecutionFromContext(ctx context.Context) *ordinaryExecutionEntry {
	entry, _ := ctx.Value(ordinaryExecutionEntryKey{}).(*ordinaryExecutionEntry)
	return entry
}

func ordinaryReplyTurnID(ctx context.Context) string {
	if entry := ordinaryExecutionFromContext(ctx); entry != nil && entry.replyTurn != nil {
		return entry.replyTurn.turnID
	}
	return ""
}

func ordinaryDispositionFromContext(ctx context.Context) *executionDisposition {
	if entry := ordinaryExecutionFromContext(ctx); entry != nil {
		return entry.disposition
	}
	return nil
}

// A zero preparation is valid only for a path without a concrete lifecycle
// store/session. A missing record for a real ordinary session is minted first.
type ordinaryExecutionPreparation struct {
	execution *executionDisposition
	roomCost  *roomCostMeter
}

// prepareOrdinaryExecution reuses identity preparation, not steered capacity or
// FIFO admission. System goal/owner wakes can continue a finished root but never
// acquire a person's authority to resume an operator-stopped session.
func (al *AgentLoop) prepareOrdinaryExecution(ctx context.Context, msg bus.InboundMessage, opts processOptions) (ordinaryExecutionPreparation, error) {
	if opts.goalWake != nil {
		return al.prepareOrdinarySessionExecution(ctx, msg.SessionID, opts, &handbackRevivalPrincipal)
	}
	if msg.Metadata[ownerWakeMetadataKey] != "" {
		return al.prepareOrdinarySessionExecution(ctx, msg.SessionID, opts, &ownerWakeRevivalPrincipal, msg.TranscriptEntryID)
	}
	if !reviveInboundIsHumanTurn(msg) {
		return ordinaryExecutionPreparation{}, nil
	}
	by := steer.Principal{Kind: steer.PrincipalKindHuman, ID: msg.GatewayUserID}
	return al.prepareOrdinarySessionExecution(ctx, msg.SessionID, opts, &by, msg.TranscriptEntryID)
}

// ownerWakeRevivalPrincipal admits the owner wake after a guest answer. Like the
// hand-back principal it may start the next round of a finished chat; it never
// continues a stopped one (errOwnerWakeRetained).
var ownerWakeRevivalPrincipal = steer.Principal{Kind: steer.PrincipalKindAgent, ID: "owner-wake"}

// errOwnerWakeRetained reports that an owner wake met a stopped chat: nothing is
// admitted, the answer stays in the transcript.
var errOwnerWakeRetained = errors.New("ordinary admission: owner wake dropped: the conversation is stopped")

// prepareOrdinarySessionExecution admits one ordinary execution of sessionID and,
// once it is admitted, delivers the requests held for the session while it was
// stopped (deliverHeldRequests): an admitted turn is the session running again.
// The delivery runs after the admission locks are released. admittingEntryID is
// the transcript entry of the message being admitted (absent when the execution
// is not a message): if that message is itself a held request's wake, the delivery
// skips that request, which this very turn is about to give to the model.
func (al *AgentLoop) prepareOrdinarySessionExecution(ctx context.Context, sessionID string, opts processOptions, revival *steer.Principal, admittingEntryID ...string) (ordinaryExecutionPreparation, error) {
	preparation, err := al.admitOrdinarySessionExecution(ctx, sessionID, opts, revival)
	if err == nil && preparation.execution != nil {
		if opts.roomCost == nil {
			opts.roomCost = al.newRoomMeterForOptions(opts)
		}
		opts.roomCost.sessionID = sessionID
		opts.roomCost.scope = opts.SessionKey
		preparation.roomCost = opts.roomCost
		al.deliverHeldRequestsWithMeter(sessionID, opts.roomCost, admittingEntryID...)
	}
	if opts.goalWake != nil {
		err = markOrdinaryGoalPreTurn(err)
	}
	return preparation, err
}

// admitOrdinarySessionExecution is shared by human and scheduled entries.
// A nil revival principal never revives: the ordinary dispatch guard still
// refuses stopped/terminal records. A non-human trigger resumes only a standing
// root stopped by restart; an operator Stop remains binding. No steered slot is reserved.
func (al *AgentLoop) admitOrdinarySessionExecution(ctx context.Context, sessionID string, opts processOptions, revival *steer.Principal) (ordinaryExecutionPreparation, error) {
	store := al.GetSessionLifecycleStore()
	if sessionID == "" || store == nil {
		return ordinaryExecutionPreparation{}, nil
	}
	// The previous execution of this conversation may still be finishing
	// its tail (its answer is already out). Wait, bounded, for its owner to
	// settle it before admitting the next one, instead of refusing a
	// message that arrived a moment early. Never waits on this caller's
	// own execution, and never under the admission locks.
	al.awaitPreviousOrdinaryExecution(ctx, sessionID)
	gate := al.steerAdmission()
	gate.entryMu.Lock()
	defer gate.entryMu.Unlock()
	// Explicit cancellation cannot revive a root or consume a parent report.
	// A deadline may only have ended the predecessor wait: preserve the pending
	// owner's refusal below instead of disguising it as a context timeout.
	if err := ctx.Err(); errors.Is(err, context.Canceled) {
		return ordinaryExecutionPreparation{}, err
	}
	al.admission.mu.Lock()
	owner := al.admission.activeScopes[sessionID]
	pending := owner != nil && owner.execution != nil
	al.admission.mu.Unlock()
	if pending {
		return ordinaryExecutionPreparation{}, ErrPreviousExecutionPending
	}
	// With no pending owner, an ended caller still cannot admit fresh work.
	if err := ctx.Err(); err != nil {
		return ordinaryExecutionPreparation{}, err
	}
	if al.activeTurnForCancel(sessionID, CancelScope{SessionID: sessionID, TurnOnly: true}) != nil {
		return ordinaryExecutionPreparation{}, refuseOrdinaryAdmission(fmt.Errorf("ordinary admission: %w: an execution is already registered", steer.ErrStaleGeneration))
	}
	bootSeq := al.bootEpochFor()
	if bootSeq == 0 {
		return ordinaryExecutionPreparation{}, fmt.Errorf("ordinary admission: no minted boot epoch")
	}
	rec, err := store.Load(sessionID)
	if errors.Is(err, session.ErrLifecycleNotFound) {
		rec, err = al.ensureOrdinaryRootRecord(store, sessionID, opts.TranscriptStore)
	}
	if err != nil {
		return ordinaryExecutionPreparation{}, fmt.Errorf("ordinary admission: read saved session: %w", err)
	}
	if opts.goalWake != nil {
		if wakeErr := al.checkOrdinaryGoalWake(rec, opts.goalWake); wakeErr != nil {
			return ordinaryExecutionPreparation{}, wakeErr
		}
	}
	if fenceErr := al.inboundStopFenceInFlight(sessionID); fenceErr != nil {
		return ordinaryExecutionPreparation{}, fenceErr
	}
	// F8: the owner wake never continues a stopped chat. This is decided here,
	// under the admission lock and on the record just read, so a Stop that lands
	// after the producer's precheck is still honoured; a Stop that lands after
	// this point ends the admitted turn through the ordinary Stop path.
	if revival != nil && revival.Kind == ownerWakeRevivalPrincipal.Kind && revival.ID == ownerWakeRevivalPrincipal.ID &&
		rec.State == session.LifecycleStopped {
		return ordinaryExecutionPreparation{}, errOwnerWakeRetained
	}
	if opts.goalWake != nil {
		goalReminderPreRevivalCheckpoint(sessionID)
		// Final ordinary goal-wake cut. It shares the canceller mutex Stop uses
		// for acceptance, and it stays after the passive seam above. Live Stop
		// effects still run only after that mutex is released.
		cascade := al.steerCanceller().cascadeLock(sessionID)
		cascade.Lock()
		defer cascade.Unlock()
		rec, err = al.recheckOrdinaryGoalWake(store, sessionID, opts.goalWake)
		if err != nil {
			return ordinaryExecutionPreparation{}, err
		}
		goalReminderAfterGoalValidationCheckpoint(sessionID)
	}
	identity := session.ExecutionIdentity{RunID: freshRunID(), BootSeq: bootSeq}
	stampedByRevival := false
	// A person continues any landed stop. A normal scheduled trigger continues
	// only a restart-stopped standing root, through the same existing revival.
	if revival != nil && (rec.Terminal() || (rec.State == session.LifecycleStopped &&
		(revival.Kind == steer.PrincipalKindHuman ||
			(revival.Kind == scheduledRevivalPrincipal.Kind && revival.ID == scheduledRevivalPrincipal.ID && restartStoppedStandingRoot(rec))))) {
		if reviveErr := al.reviveOrdinaryRecordWithExecution(ctx, rec, identity, *revival); reviveErr != nil {
			return ordinaryExecutionPreparation{}, fmt.Errorf("ordinary admission: explicit revival failed: %w", reviveErr)
		}
		rec, err = store.Load(sessionID)
		if err != nil {
			return ordinaryExecutionPreparation{}, fmt.Errorf("ordinary admission: read revived session: %w", err)
		}
		stampedByRevival = true
	}
	if err := al.checkNewAdmission(rec); err != nil {
		return ordinaryExecutionPreparation{}, refuseOrdinaryIfStale(err)
	}
	claim := executionClaim{SessionID: rec.SessionID, Generation: rec.Generation, RunID: identity.RunID, BootSeq: identity.BootSeq}
	if !stampedByRevival {
		if err := stampAdmissionExecution(store, rec.SessionID, rec.Generation, claim.RunID, claim.BootSeq, rec.ExecutionID); err != nil {
			return ordinaryExecutionPreparation{}, fmt.Errorf("ordinary admission: %w", refuseOrdinaryIfStale(err))
		}
	} else if !claim.matches(rec) {
		return ordinaryExecutionPreparation{}, refuseOrdinaryIfStale(steer.ErrStaleGeneration)
	}
	d := newExecutionDisposition(claim)
	if rec.SteeredBy != nil {
		d.helperOrigin = &rec.Provenance
	}
	if err := al.admission.attachExecution(sessionID, d); err != nil {
		return ordinaryExecutionPreparation{}, err
	}
	if opts.goalWake != nil && opts.goalWake.reminder {
		noteGoalCheckInExecution(opts.goalWake.goalID, opts.goalWake.messageID, claim)
	}
	return ordinaryExecutionPreparation{execution: d}, nil
}

// newTurnStateForAdmission preserves the ordinary routing/history key. The
// canonical lifecycle identity comes only from its admitted execution carrier.
func (al *AgentLoop) newTurnStateForAdmission(agent *AgentInstance, opts processOptions) (*turnState, error) {
	// #1263 R1/R5: the persisted root origin of the session chain decides
	// whether anybody can answer an approval, for every ordinary entry.
	al.applyTurnAttendance(&opts)
	ts := newTurnState(agent, opts, al.newTurnEventScope(agent.ID, opts.SessionKey))
	d := opts.executionDisposition
	if d == nil {
		return ts, nil
	}
	gate := al.steerAdmission()
	gate.entryMu.Lock()
	defer gate.entryMu.Unlock()
	rec, err := al.GetSessionLifecycleStore().Load(d.claim.SessionID)
	if err != nil {
		return nil, withOrdinaryGoalPreTurn(opts, fmt.Errorf("ordinary admission: validate producing identity: %w", err))
	}
	if !d.claim.matches(rec) || al.executionDispositionFor(d.claim) != d {
		return nil, withOrdinaryGoalPreTurn(opts, refuseOrdinaryAdmission(fmt.Errorf("ordinary admission: %w: selected owner changed", steer.ErrStaleGeneration)))
	}
	if ok, reason := reserveDispatch(rec, d.claim.Generation); !ok {
		return nil, withOrdinaryGoalPreTurn(opts, refuseOrdinaryIfStale(dispatchRefusalError(reason)))
	}
	ts.generation = d.claim.Generation
	if err := ts.setExecutionIdentity(d.claim.RunID, d.claim.BootSeq); err != nil {
		return nil, withOrdinaryGoalPreTurn(opts, err)
	}
	if !d.steered && opts.ordinaryChatAudience && opts.ordinarySavedInputID != "" &&
		opts.Channel == "webchat" && opts.ChatID != "" && !opts.NoHistory && !opts.SendResponse &&
		ts.transcriptSessionID == d.claim.SessionID && ts.transcriptStore != nil {
		ts.toolSaveTerminal = &ordinaryToolSaveTerminal{}
	}
	if !al.registerTurnIfAbsent(ts) {
		return nil, withOrdinaryGoalPreTurn(opts, refuseOrdinaryAdmission(fmt.Errorf("ordinary admission: %w: registration was already claimed", steer.ErrStaleGeneration)))
	}
	if _, err := commitSteeredExecutionState(al.GetSessionLifecycleStore(), d.claim, session.LifecycleRunning, ""); err != nil {
		al.activeTurnStates.CompareAndDelete(ts.sessionKey, ts)
		return nil, withOrdinaryGoalPreTurn(opts, refuseOrdinaryIfStale(err))
	}
	if opts.goalWake != nil {
		frame, err := al.recordOrdinaryGoalReminder(ts)
		if err != nil {
			al.finishRefusedSteeredTurnBody(ts)
			return nil, withOrdinaryGoalPreTurn(opts, err)
		}
		ts.opts.goalReminderFrame = frame
	}
	return ts, nil
}

// previousExecutionSettleBudget bounds how long a new ordinary admission
// waits for the previous execution of the same conversation to settle.
const previousExecutionSettleBudget = 5 * time.Second

// awaitPreviousOrdinaryExecution waits until the execution currently
// attached to scope (if any, and not the caller's own) has settled, the
// budget runs out, or ctx ends. Admission then decides as before.
func (al *AgentLoop) awaitPreviousOrdinaryExecution(ctx context.Context, scope string) {
	if al.admission == nil || scope == "" {
		return
	}
	al.admission.mu.Lock()
	var previous *executionDisposition
	if owner := al.admission.activeScopes[scope]; owner != nil {
		previous = owner.execution
	}
	al.admission.mu.Unlock()
	if previous == nil || previous == ordinaryDispositionFromContext(ctx) {
		return
	}
	timer := time.NewTimer(previousExecutionSettleBudget)
	defer timer.Stop()
	select {
	case <-previous.done:
	case <-timer.C:
		logger.WarnCF("agent", "ordinary admission: previous execution did not settle within the wait budget; admission proceeds and may be refused",
			map[string]any{"session_id": scope, "blocking_run_id": previous.claim.RunID, "budget": previousExecutionSettleBudget.String()})
	case <-ctx.Done():
	}
}
