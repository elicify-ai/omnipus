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
//   - a cancelled run context ends the task the way a stopped turn does,
//     never another turn;
//   - a task another writer moved out of in progress (for example back to
//     next) keeps that writer's status: no turn, no try, and the run record
//     closes Failed, saying the task was moved while an approval waited.
func (te *TaskExecutor) afterApprovalHold(ctx context.Context, t *task.Task, taskSessionID string, run *activeRun) (*task.Task, bool) {
	current, err := te.store.Get(t.ID)
	if err != nil {
		te.closeRun(t.ID, run, task.StatusFailed,
			fmt.Sprintf("the run waited for an approval, then the task record could not be re-read: %v", err))
		return nil, false
	}
	if task.IsTerminal(current.Status) {
		te.settleRunEndedByAnotherWriter(current, taskSessionID, run)
		return nil, false
	}
	if ctx.Err() != nil {
		reason := te.stoppedTurnReason(t.ID, taskSessionID, context.Canceled)
		logger.InfoCF("task_executor", "task run: stopped while an approval waited — ending the task, no attempt used, no restart",
			map[string]any{"task_id": t.ID, "session_id": taskSessionID})
		te.endTaskWithoutAttempt(current, taskSessionID, reason, run)
		return nil, false
	}
	if current.Status != task.StatusInProgress {
		logger.InfoCF("task_executor", "task run: the task left in progress while an approval waited — the run stands down, the task keeps that writer's status",
			map[string]any{"task_id": t.ID, "session_id": taskSessionID, "status": string(current.Status)})
		// The task's status is the other writer's; the run record still
		// closes, as completeTaskWithResult closes it when a status conflict
		// drops a late outcome. A terminal task never reaches this branch: it
		// settled above with its own status and result.
		te.closeRun(t.ID, run, task.StatusFailed, taskMovedDuringApprovalReason)
		return nil, false
	}
	return current, true
}

// holdWhileTreeApprovalWaits blocks while an approval card in the run's
// helper tree is waiting, and reports whether it held at all. It returns
// when no card in the tree waits any more, when ctx ends, or when the task
// is no longer in progress (a Stop or another writer ended it).
func (te *TaskExecutor) holdWhileTreeApprovalWaits(ctx context.Context, t *task.Task, taskSessionID string) bool {
	if te.agentLoop == nil || taskSessionID == "" {
		return false
	}
	held := false
	for {
		waiting, changed := approvalWaits.anyWaiting(te.runTreeSessionIDs(taskSessionID))
		if !waiting {
			if held {
				logger.InfoCF("task_executor", "task run: the approval in the helper tree is settled — the goal loop goes on",
					map[string]any{"task_id": t.ID, "session_id": taskSessionID})
			}
			return held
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
		case <-ctx.Done():
			recheck.Stop()
			return held
		}
		recheck.Stop()
		if !te.taskVerdictStillApplicable(t.ID) {
			return held
		}
	}
}
