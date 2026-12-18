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
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// approvalWaits counts, per acting session, the approval requests that are
// waiting in the approver right now. Session ids are unique across loops,
// so one process-wide table serves every AgentLoop.
var approvalWaits = newApprovalWaitTable()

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

// treeApprovalRecheck bounds how long the hold sleeps between re-reads of
// the helper tree and the task record when nothing in the table changes: a
// helper launched during the hold, or a Stop that ends the task, is seen
// within this time. It is a re-check interval, not a deadline on the card.
const treeApprovalRecheck = time.Second

// runTreeSessionIDs is the run session and every durable descendant of it.
// A partial walk is still used (a card it does see is still waiting); the
// walk error is logged.
func (te *TaskExecutor) runTreeSessionIDs(taskSessionID string) []string {
	ids := []string{taskSessionID}
	descendants, err := te.agentLoop.collectDescendantSessionIDs(taskSessionID)
	if err != nil {
		logger.WarnCF("task_executor", "task run: helper tree read incomplete while checking for a waiting approval",
			map[string]any{"session_id": taskSessionID, "error": err.Error()})
	}
	return append(ids, descendants...)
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
