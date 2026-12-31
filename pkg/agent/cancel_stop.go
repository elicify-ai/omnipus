// cancel_stop.go: exact-turn, non-terminal Stop within the shared cancel state machine.

package agent

import (
	"errors"
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// activeTurnForCancel keeps legacy routing-root cancellation separate from a
// Stop targeting a session's own turn. ScopeSelfOnly with a raw root ID is not
// sufficient: resolveInterruptAnchors also matches descendants' routing IDs.
func (al *AgentLoop) activeTurnForCancel(sessionID string, scope CancelScope) TurnCancelHook {
	if !scope.TurnOnly {
		return al.GetActiveTurnHookForSession(sessionID)
	}
	if ts := al.getActiveTurnState(sessionID); ts != nil && ts.IsAlive() {
		return ts
	}
	var found *turnState
	al.activeTurnStates.Range(func(_, value any) bool {
		ts, ok := value.(*turnState)
		if ok && ts.IsAlive() && (ts.transcriptSessionID == sessionID || al.tsExecutionClaim(ts, "").SessionID == sessionID) {
			found = ts
			return false
		}
		return true
	})
	if found == nil {
		return nil
	}
	return found
}

func (rc *agentLoopRequestCancel) validateStopGeneration() (CancelOutcome, error, bool) {
	if !rc.scope.TurnOnly || rc.scope.Generation == 0 {
		return CancelOutcome{}, nil, false
	}
	store := rc.al.GetSessionLifecycleStore()
	if store == nil {
		return CancelOutcome{}, fmt.Errorf("Stop: lifecycle store is not configured"), true
	}
	rec, err := store.Load(rc.sessionID)
	if err != nil {
		return CancelOutcome{}, err, true
	}
	if rec.Generation > rc.scope.Generation {
		return CancelOutcome{SkippedNewerGeneration: true}, nil, true
	}
	selected, carried := stopSelectionFromContext(rc.ctx)
	if !carried {
		return CancelOutcome{}, fmt.Errorf("Stop: session %q has no carried accepted execution/control selection", rc.sessionID), true
	}
	if !stopSelectionMatchesRecord(selected, rec) {
		return CancelOutcome{SkippedNewerGeneration: true}, nil, true
	}
	if rec.Generation != rc.scope.Generation || rec.Stop == nil || rec.Stop.Generation != rc.scope.Generation {
		return CancelOutcome{}, fmt.Errorf("Stop: session %q no longer carries generation %d's Stop", rc.sessionID, rc.scope.Generation), true
	}
	return CancelOutcome{}, nil, false
}

// claimCancel is the first-cancel-wins claim without a client screen
// checkpoint: a user Stop then keeps the cut at server receipt.
func (ts *turnState) claimCancel(stopOnly bool) bool {
	return ts.claimCancelShown(stopOnly, nil)
}

// claimCancelShown is the first-cancel-wins claim. shown is the stopping
// client's screen checkpoint (#1534); only a user Stop (stopOnly) stores it,
// and only the winning claim, so a later Stop from another tab, /stop or REST
// cannot replace it.
func (ts *turnState) claimCancelShown(stopOnly bool, shown *StopShown) bool {
	ts.cancelMu.Lock()
	defer ts.cancelMu.Unlock()
	if ts.cancelFired.Load() {
		return false
	}
	// Publish Stop semantics BEFORE any cancellation can wake the disposal
	// tail. Administrative cancellation continues to end session-owned goals.
	if stopOnly {
		ts.stopRequested.Store(true)
		if shown != nil {
			ts.stopCheckpoint = ts.resolveStopCheckpoint(*shown)
		}
		// #1534: the saved stopped answer ends where the screen stopped.
		// Cut the turn's streamer off before providerCancel runs; deltas
		// still in flight are published (the browser discards them) but not
		// saved. Only a user Stop cuts; administrative cancel and hard abort
		// keep today's behaviour. Inline optional interface, like the other
		// streamer capabilities in turn_stream.go.
		ts.mu.RLock()
		s := ts.lastStreamer
		ts.mu.RUnlock()
		if cut, ok := s.(interface{ CutoffAtStop() }); ok {
			cut.CutoffAtStop()
		}
	}
	ts.cancelFired.Store(true)
	return true
}

// admitUnlessStopped decides one admission against the cancel claim: admit
// runs only while no claim was made, and a claim never falls between the
// check and admit. So either the claim finds what admit recorded, or the
// caller learns that the claim came first. admit must only change memory:
// the lock is not for disk, network or tool work. nil admits nothing and
// only reports the order.
func (ts *turnState) admitUnlessStopped(admit func()) bool {
	ts.cancelMu.Lock()
	defer ts.cancelMu.Unlock()
	if ts.cancelFired.Load() {
		return false
	}
	if admit != nil {
		admit()
	}
	return true
}

// removeSelectedStopAdmission drops only the queued admission named by the
// stop effect this TurnOnly Stop accepted. A missing record is an ordinary
// chat with nothing in the steer queue. Any other lookup failure is returned.
func (rc *agentLoopRequestCancel) removeSelectedStopAdmission() error {
	if rc.al.GetSessionLifecycleStore() == nil || rc.sessionID == "" || rc.scope.Generation == 0 {
		return nil
	}
	selected, current, err := rc.al.stopSelectionForCallback(rc.ctx, rc.sessionID, rc.scope.Generation)
	if err != nil {
		if errors.Is(err, session.ErrLifecycleNotFound) {
			return nil
		}
		return err
	}
	if !current {
		rc.skippedNewerGeneration = true
		return nil
	}
	rc.al.removeQueuedStopEffects(rc.sessionID, []session.StopEffect{selected.Effect})
	return nil
}

func (rc *agentLoopRequestCancel) claimActiveTurn() bool {
	if rc.activeTurn == nil {
		return false
	}
	if !rc.scope.TurnOnly {
		return rc.activeTurn.ClaimCancel()
	}
	ts, ok := rc.activeTurn.(*turnState)
	if !ok {
		return false
	}
	if selected, carried := stopSelectionFromContext(rc.ctx); carried && !liveTurnMatchesStop(ts, selected) {
		rc.skippedNewerGeneration = true
		return false
	}
	if rc.skippedNewerGeneration {
		return false
	}
	ts.mu.RLock()
	generation := ts.generation
	ts.mu.RUnlock()
	// Ordinary root turns have no reconstructed generation (zero). Their
	// durable generation is checked by validateStopGeneration instead.
	if rc.scope.Generation > 0 && generation > rc.scope.Generation {
		rc.skippedNewerGeneration = true
		return false
	}
	return ts.claimCancelShown(true, rc.scope.Shown)
}

func (rc *agentLoopRequestCancel) cancelTurnIDs() []string {
	if rc.scope.TurnOnly {
		return []string{rc.activeTurn.TurnID()}
	}
	return rc.al.collectDescendantTurnIDs(rc.sessionID)
}

func (rc *agentLoopRequestCancel) liveCancelTargets() []*turnState {
	if !rc.scope.TurnOnly {
		return rc.al.liveTurnStatesAmong(rc.al.collectDescendantTurnIDs(rc.sessionID))
	}
	// Capture identity, not a session-key re-scan. Neither a descendant nor a
	// replacement turn may inherit this Stop's hard/detach timers.
	if ts, ok := rc.activeTurn.(*turnState); ok && ts.IsAlive() {
		if selected, carried := stopSelectionFromContext(rc.ctx); carried && !liveTurnMatchesStop(ts, selected) {
			return nil
		}
		return []*turnState{ts}
	}
	return nil
}

func (rc *agentLoopRequestCancel) interruptCancelTargets(hard bool) ([]string, error) {
	if !rc.scope.TurnOnly {
		if hard {
			return rc.al.InterruptSessionHard(rc.sessionID, ScopeSubtree, rc.hint)
		}
		return rc.al.Interrupt(rc.sessionID, ScopeSubtree, rc.hint)
	}
	var interrupted []string
	for _, ts := range rc.liveCancelTargets() {
		ts.cancelling.Store(true)
		interrupted = append(interrupted, ts.turnID)
		if hard {
			// liveCancelTargets matched a carried selection to this exact
			// turn. Legacy controls without one keep the generic hard cut.
			_, selected := stopSelectionFromContext(rc.ctx)
			ts.requestHardAbortWithStop(selected)
			rc.al.emitEvent(EventKindInterruptReceived,
				ts.eventMeta("InterruptSessionHard", "turn.interrupt.received"),
				InterruptReceivedPayload{Kind: InterruptKindHard})
			continue
		}
		ts.mu.RLock()
		cancel := ts.providerCancel
		ts.mu.RUnlock()
		if cancel != nil {
			cancel()
		}
		if ts.requestGracefulInterrupt(rc.hint) {
			rc.al.emitEvent(EventKindInterruptReceived,
				ts.eventMeta("Interrupt", "turn.interrupt.received"),
				InterruptReceivedPayload{Kind: InterruptKindGraceful, HintLen: len(rc.hint)})
		}
	}
	return interrupted, nil
}
