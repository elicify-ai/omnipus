// cancel_detach.go: the last checkpoint of a Stop, which gives up on turns that did not end.

package agent

import (
	"context"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
)

// cancelFinishLimit is how long the detach checkpoint waits, in total, for
// turns that have saved everything and only have to end.
const cancelFinishLimit = time.Second

// detachStuckTurns runs when the hard cut's time is up. A stuck turn is
// abandoned at once. A turn whose saves all returned in time is about to publish
// its own ending, which abandoning would suppress, so it gets until the shared
// limit to finish. The detached frame and the audit entry are sent once, and
// only when a turn was really abandoned.
func (rc *agentLoopRequestCancel) detachStuckTurns(hardAt time.Time) {
	stillAlive := rc.liveCancelTargets()
	if !rc.scope.TurnOnly && rc.al.hasPendingDescendantSpawn(rc.sessionID, rc.scope) {
		// This is the LAST scheduled checkpoint: no further timer re-scans this
		// identity. However much later the spawn reaches registerActiveTurn,
		// consumePreArmedCancel finds this latch and gives it its own full
		// cancel cascade. Arm before any wait, so the child cannot slip past.
		rc.al.armChainReactionCancelLatch(rc.sessionID, rc.scope, rc.canceller, rc.hooks)
	}

	var ending []*turnState
	reported := false
	for _, ts := range stillAlive {
		saved := ts.savedAfterHardCut()
		if ts.waitingForLiveSaveAfterCut(saved) {
			continue
		}
		if saved {
			ending = append(ending, ts)
		} else {
			ts.MarkAbandoned()
			reported = true
		}
	}
	if reported {
		rc.reportDetached(hardAt)
	}
	if len(ending) == 0 {
		return
	}

	limit, cancel := context.WithTimeout(context.Background(), cancelFinishLimit)
	defer cancel()
	late := false
	for _, ts := range ending {
		select {
		case <-ts.Finished():
		case <-limit.Done():
		}
		if ts.IsAlive() && !ts.waitingForLiveSaveAfterCut(true) {
			ts.MarkAbandoned()
			late = true
		}
	}
	if late && !reported {
		rc.reportDetached(hardAt)
	}
}

func (rc *agentLoopRequestCancel) reportDetached(hardAt time.Time) {
	if rc.hooks.SendStageFrame != nil {
		rc.hooks.SendStageFrame(rc.sessionID, "detached")
	}
	audit.Emit(rc.ctx, rc.auditLogger, audit.EventTurnCancelStuck, audit.SeverityWarn, map[string]any{
		"session_id":                      rc.sessionID,
		"turn_id":                         rc.turnID,
		"goroutine_age_after_hard_cancel": time.Since(hardAt).String(),
	})
}

// waitingForLiveSaveAfterCut exempts only the live completion's final save
// wait. A provider, inline tool body or failed tool cut is still detachable.
func (ts *turnState) waitingForLiveSaveAfterCut(endsSaved bool) bool {
	if !ts.liveSaveWaiting.Load() || !ts.cancelFired.Load() || !ts.stopRequested.Load() || ts.inlineToolBodies.Load() != 0 {
		return false
	}
	ts.mu.RLock()
	cut := ts.toolCut
	ts.mu.RUnlock()
	return cut == nil || endsSaved && cut.err == nil
}

// savedAfterHardCut reports whether the save of every end the hard cut found
// open returned before the cut's deadline, and the turn is not inside a tool
// body, so that only its own exit remains. A turn that had no tool call to cut
// waits on something else, such as the model, and is never in this state.
func (ts *turnState) savedAfterHardCut() bool {
	ts.mu.RLock()
	cut := ts.toolCut
	ts.mu.RUnlock()
	if cut == nil {
		return false
	}
	// The join ends at the cut's own deadline, as in MarkAbandoned.
	ts.cancelStartedTool()
	// The cut can save a call's end while the turn is still inside its body.
	return !cut.unsaved && ts.inlineToolBodies.Load() == 0
}
