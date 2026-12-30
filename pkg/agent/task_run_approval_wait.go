// task_run_approval_wait.go holds a task run's goal loop while an approval
// card anywhere in the run's helper tree is waiting for a person (#2181
// F-O1D-1).
//
// B4 case (a) lets a person-started task run ask that person to approve a
// call. The call's session (the run session or one of its helpers) then
// waits inside the approver until the person answers or the card expires.
// Without this hold, the parent kept ending turns with "still waiting",
// each spent one goal try, the tries ran out in about a minute, and the
// executor restarted the run, so the person's late answer could no longer
// help. While a card in the tree waits, the parent starts no new goal turn
// and spends no try; it goes on when the card is answered, expires (the
// card's own expiry, no new timer here) or is withdrawn by a Stop.
package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// approvalWaits counts, per acting session, the approval requests that are
// waiting in the approver right now. The acting session is the transcript
// session of the turn whose tool call asks (approvalWaitSession), not the
// session the card is shown in: a task run's helper may raise its card in
// the run's chat or in the person chat the run came from (B4 routing), and
// the run's goal loop finds the wait by its own helper tree either way.
// Session ids are unique across loops, so one process-wide table serves
// every AgentLoop.
var approvalWaits = newApprovalWaitTable()

// approvalWaitSession returns the session an approval wait is counted
// against: the asking turn's own transcript session when ctx carries a turn,
// else sessionID (a call outside a turn has no other session to go by).
func approvalWaitSession(ctx context.Context, sessionID string) string {
	if ts := turnStateFromContext(ctx); ts != nil && ts.transcriptSessionID != "" {
		return ts.transcriptSessionID
	}
	return sessionID
}

type approvalWaitTable struct {
	mu      sync.Mutex
	waiting map[string]int
	changed chan struct{}
}

func newApprovalWaitTable() *approvalWaitTable {
	return &approvalWaitTable{waiting: make(map[string]int), changed: make(chan struct{})}
}

// begin records one waiting approval request for sessionID; the returned
// func records its end and must be called exactly once.
func (w *approvalWaitTable) begin(sessionID string) func() {
	if sessionID == "" {
		return func() {}
	}
	w.mu.Lock()
	w.waiting[sessionID]++
	w.broadcastLocked()
	w.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			w.mu.Lock()
			if w.waiting[sessionID] <= 1 {
				delete(w.waiting, sessionID)
			} else {
				w.waiting[sessionID]--
			}
			w.broadcastLocked()
			w.mu.Unlock()
		})
	}
}

func (w *approvalWaitTable) broadcastLocked() {
	close(w.changed)
	w.changed = make(chan struct{})
}

// anyWaiting reports whether any of ids has a waiting approval request, and
// a channel that is closed at the next change of the table.
func (w *approvalWaitTable) anyWaiting(ids []string) (bool, <-chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range ids {
		if w.waiting[id] > 0 {
			return true, w.changed
		}
	}
	return false, w.changed
}

// treeApprovalRecheck covers a task ended without a card change (CA ruling
// #cross-team 1583424727312236655): another writer can end the task while
// the card still waits, and nothing in the approval table announces that.
// A card's start and end wake the hold at once through the table's changed
// channel; a helper launched during the hold is seen on that wake, because
// every wake re-reads the run's whole tree. It is a re-check interval, not a
// deadline on the card.
const treeApprovalRecheck = time.Second

// runTreeSessionIDs is the run session and every durable descendant of it.
// A partial walk is still used (a card it does see is still waiting); the
// walk error is logged.
func (te *TaskExecutor) runTreeSessionIDs(taskSessionID string) []string {
	descendants, err := te.agentLoop.collectDescendantSessionIDs(taskSessionID)
	if err != nil {
		logger.WarnCF("task_executor", "task run: helper tree read incomplete while checking for a waiting approval",
			map[string]any{"session_id": taskSessionID, "error": err.Error()})
	}
	ids := make([]string, 0, 1+len(descendants))
	ids = append(ids, taskSessionID)
	return append(ids, descendants...)
}

// taskMovedDuringApprovalReason is the result a run record closes with when
// another writer moved its task out of in progress while an approval waited.
const taskMovedDuringApprovalReason = "the task was moved out of in progress while an approval waited"

// afterApprovalHold decides how a run goes on after a hold. It reports the
// re-read task and true when the run continues: the task is still in
// progress and the run's context is live. Otherwise the run has been ended or
// stands down here, and the caller returns runStepEnded:
//   - a terminal task (a Stop or another writer ended it) settles as such,
//     and the run record closes with the task's own status and result;
//   - a cancelled run context or an accepted Stop ends the task the way a
//     stopped turn does, never another turn;
//   - a gateway that shuts down leaves the task Failed with
//     InterruptedTaskResult, as the next boot does for a run cut off by it;
//   - a task another writer moved out of in progress (for example back to
//     next) keeps that writer's status: no turn, no try, and the run record
//     closes Failed, saying the task was moved while an approval waited.
//
// It is the one gate back to work after a hold, and true always means that
// the run holds its place in the queue: a hold that ended without one leaves
// the place given back, and it is taken here first. A task record that cannot
// be read is none of the cases above: the run lends its place and reads once
// more after the usual pause; if that fails too, its run record closes Failed
// with the reason. A Stop and a shutdown do not need the record.
func (te *TaskExecutor) afterApprovalHold(ctx context.Context, t *task.Task, taskSessionID string, run *activeRun) (*task.Task, bool) {
	execution := taskExecutionFor(ctx, taskSessionID)
	place := te.agentLoop.runPlaceOf(execution, te.dispatchSema)
	if place != nil {
		place.away = true // the pool knows whether it is; taking or keeping a held place changes nothing
	}
	defer place.keep()
	stopped := func() bool { return !te.heldRunMayGoOn(ctx, execution, t.ID) }
	readFailed := false
	executionOver := false
	for {
		current, err := te.store.Get(t.ID)
		end := te.heldRunEnd(ctx, execution)
		if end == heldRunLive && executionOver {
			end = heldRunStopped
		}
		switch {
		case err == nil:
			readFailed = false
		case errors.Is(err, task.ErrNotFound):
			te.closeRun(t.ID, run, task.StatusFailed, taskNotReReadReason(err))
			return nil, false
		case end == heldRunStopped:
			current = t // a Stop does not wait for the record
		case end == heldRunInterrupted:
			te.endRunTaskUnreadable(t, taskSessionID, run, InterruptedTaskResult, err)
			return nil, false
		case readFailed:
			te.appendRunErrorTranscript(t, taskSessionID, te.agentLoop.GetSessionStore(), taskUnreadableNotice)
			te.endRunTaskUnreadable(t, taskSessionID, run, taskNotReReadReason(err), err)
			return nil, false
		default:
			readFailed = true
			logger.WarnCF("task_executor", "task run: the task record could not be read after an approval wait — the run reads it once more",
				map[string]any{"task_id": t.ID, "session_id": taskSessionID, "error": err.Error()})
			place.giveBack()
			pauseForRecheck(ctx, te.agentLoop.stopping())
			continue
		}
		if !te.runGoesOnAfterHold(current, taskSessionID, run, end) {
			return nil, false
		}
		if te.holdWhileTreeApprovalWaits(ctx, t, taskSessionID) {
			// Another card was open, or a Stop came: decide again.
			if place != nil {
				place.away = true
			}
			continue
		}
		if place == nil || !place.away {
			return current, true // read, and asked for a Stop, while the run holds its place
		}
		// Granted or stopped, everything is asked again before work starts.
		executionOver = place.takeAgain(stopped, nil, ctx.Done(), te.agentLoop.stopping()) == placeEnded
	}
}

// taskUnreadableNotice is the line in the run's chat when it ends because its
// task record could not be read twice in a row.
const taskUnreadableNotice = "I had to end this run: the file that stores this task could not be read. " +
	"Check the disk, then restart Omnipus and run the task again."

func taskNotReReadReason(err error) string {
	return fmt.Sprintf("the run waited for an approval, then the task record could not be re-read: %v", err)
}

// endRunTaskUnreadable ends a run whose task record cannot be read: the run
// record and the session close Failed. The task record cannot be written; if
// it is readable at the next boot, that boot settles it.
func (te *TaskExecutor) endRunTaskUnreadable(t *task.Task, taskSessionID string, run *activeRun, result string, err error) {
	logger.ErrorCF("task_executor", "task run: the run ends while its task record cannot be read",
		map[string]any{"task_id": t.ID, "session_id": taskSessionID, "result": result, "error": err.Error()})
	te.finalizeTaskLifecycle(taskSessionID, task.StatusFailed)
	te.closeRun(t.ID, run, task.StatusFailed, result)
}

// heldRunEnd says whether something ended a waiting run from outside its task.
type heldRunEnd int

const (
	heldRunLive heldRunEnd = iota
	// heldRunStopped: a Stop was accepted for exactly its execution, or its
	// context ended. Between two turns a Stop finds no turn to cancel and
	// reaches only the execution.
	heldRunStopped
	// heldRunInterrupted: the gateway is shutting down. A run's own context
	// is detached and does not say so.
	heldRunInterrupted
)

func (te *TaskExecutor) heldRunEnd(ctx context.Context, execution *executionDisposition) heldRunEnd {
	switch {
	case executionStopPending(execution):
		return heldRunStopped
	case te.agentLoop.isStopping():
		return heldRunInterrupted
	case ctx.Err() != nil:
		return heldRunStopped
	default:
		return heldRunLive
	}
}

// heldRunMayGoOn reports whether a waiting run may go on: nothing ended it,
// and its task is readable and still in progress. false only ends the wait;
// what follows is afterApprovalHold's decision, also for an unreadable record.
func (te *TaskExecutor) heldRunMayGoOn(ctx context.Context, execution *executionDisposition, taskID string) bool {
	return te.heldRunEnd(ctx, execution) == heldRunLive && te.taskVerdictStillApplicable(taskID)
}

// runGoesOnAfterHold settles a run that ended during a hold, and reports
// whether there was nothing to settle. A redirect's own Stop leaves the task
// to that redirect, as for a stopped turn (task_redirect_stop.go).
func (te *TaskExecutor) runGoesOnAfterHold(current *task.Task, taskSessionID string, run *activeRun, end heldRunEnd) bool {
	if task.IsTerminal(current.Status) {
		te.settleRunEndedByAnotherWriter(current, taskSessionID, run)
		return false
	}
	if end == heldRunStopped {
		reason := te.stoppedTurnReason(current.ID, taskSessionID, context.Canceled)
		if te.holdForRedirect(taskSessionID, current.ID, reason) {
			logger.InfoCF("task_executor", "task run: stopped by a redirect between two turns — the task continues with the new instruction, no attempt used",
				map[string]any{"task_id": current.ID, "session_id": taskSessionID})
			return false
		}
		logger.InfoCF("task_executor", "task run: stopped between two turns — ending the task, no attempt used, no restart",
			map[string]any{"task_id": current.ID, "session_id": taskSessionID})
		te.endTaskStoppedTurn(current, taskSessionID, reason, run)
		return false
	}
	if current.Status != task.StatusInProgress {
		logger.InfoCF("task_executor", "task run: the task left in progress while an approval waited — the run stands down, the task keeps that writer's status",
			map[string]any{"task_id": current.ID, "session_id": taskSessionID, "status": string(current.Status)})
		// The task's status is the other writer's; the run record still
		// closes, as completeTaskWithResult closes it when a status conflict
		// drops a late outcome. A terminal task never reaches this branch: it
		// settled above with its own status and result.
		te.closeRun(current.ID, run, task.StatusFailed, taskMovedDuringApprovalReason)
		return false
	}
	if end == heldRunInterrupted {
		logger.InfoCF("task_executor", "task run: the gateway shuts down while an approval waited — the task ends as interrupted, no attempt used",
			map[string]any{"task_id": current.ID, "session_id": taskSessionID})
		te.endTaskStoppedTurn(current, taskSessionID, InterruptedTaskResult, run)
		return false
	}
	return true
}

// pauseForRecheck waits one re-check interval, or less when ctx ends or the
// gateway shuts down.
func pauseForRecheck(ctx context.Context, stopping <-chan struct{}) {
	recheck := time.NewTimer(treeApprovalRecheck)
	defer recheck.Stop()
	select {
	case <-recheck.C:
	case <-stopping:
	case <-ctx.Done():
	}
}

// holdWhileTreeApprovalWaits blocks while an approval card in the run's
// helper tree is waiting, and reports whether it held at all. It returns
// when no card in the tree waits any more, when the run is stopped, when the
// gateway shuts down, or when the task is no longer in progress or cannot be
// read. A run already stopped when it gets here also reports true, card or
// not, so that no Judge and no turn starts for it.
//
// While it holds, the run lends its place in the queue to other work
// (task_run_place.go) and takes one again once the cards are settled. A hold
// ended by a Stop or another writer waits for no place and leaves it given
// back. Every true result therefore goes through afterApprovalHold, which
// lets no run go on without a place.
func (te *TaskExecutor) holdWhileTreeApprovalWaits(ctx context.Context, t *task.Task, taskSessionID string) bool {
	if te.agentLoop == nil || taskSessionID == "" {
		return false
	}
	execution := taskExecutionFor(ctx, taskSessionID)
	held := false
	place := te.agentLoop.runPlaceOf(execution, te.dispatchSema)
	handedOver := false
	defer func() {
		if !handedOver { // a panic: count the run as holding, its end takes it off
			place.keep()
		}
	}()
	ownCard := false
	stopped := func() bool { return !te.heldRunMayGoOn(ctx, execution, t.ID) }
	for {
		waiting, changed := approvalWaits.anyWaiting(te.runTreeSessionIDs(taskSessionID))
		// The last question before the run goes on, with or without a card. It
		// comes after the helper tree was read from disk, which takes time.
		if executionStopPending(execution) {
			handedOver = true
			return true
		}
		if !waiting {
			if place != nil && place.away {
				var onQueued func()
				if ownCard { // for a helper's card the helper wrote its own line
					onQueued = func() { te.agentLoop.noteApprovedStepQueued(taskSessionID, t.AgentID) }
				}
				if place.takeAgain(stopped, onQueued, ctx.Done(), te.agentLoop.stopping()) != placeGranted {
					handedOver = true
					return held
				}
				ownCard = false
				continue // another card may have opened while the run queued
			}
			if held {
				logger.InfoCF("task_executor", "task run: the approval in the helper tree is settled — the goal loop goes on",
					map[string]any{"task_id": t.ID, "session_id": taskSessionID})
			}
			return held
		}
		place.giveBack()
		if own, _ := approvalWaits.anyWaiting([]string{taskSessionID}); own {
			ownCard = true
		}
		if !held {
			held = true
			logger.InfoCF("task_executor", "task run: an approval in the helper tree is waiting for a person — no new goal turn, no try spent",
				map[string]any{"task_id": t.ID, "session_id": taskSessionID})
		}
		recheck := time.NewTimer(treeApprovalRecheck)
		select {
		case <-changed:
		case <-recheck.C:
		case <-te.agentLoop.stopping():
		case <-ctx.Done():
		}
		recheck.Stop()
		if stopped() {
			handedOver = true
			return held
		}
	}
}
