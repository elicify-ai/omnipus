package agent

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// approvalTaskCheck is shared by the run, its own card and all its helpers.
// A single timer reads the task while anyone waits. A final synchronous read
// fences the step even when an answer or place arrives before the next tick.
type approvalTaskCheck struct {
	store             *task.Store
	taskID, sessionID string
	refs              int // guarded by TaskExecutor.mu
	quit              chan struct{}
	ended             context.Context
	end               context.CancelFunc

	mu      sync.Mutex
	live    bool // guarded by mu; once true, never reset
	waiters int
	started bool
	retryAt time.Time
	checked chan struct{}
	problem *approvalTaskProblem
}

type approvalTaskProblem struct {
	current *task.Task
	err     error
}

// approvalTask retains the same check across a turn, its callers and the
// between-turn hold. The run retains it even after its last card has closed so
// the run owner can settle a terminal result without reading the file again.
func (te *TaskExecutor) approvalTask(taskID, sessionID string) (*approvalTaskCheck, func()) {
	te.mu.Lock()
	if te.approvalTasks == nil {
		te.approvalTasks = make(map[string]*approvalTaskCheck)
	}
	check := te.approvalTasks[sessionID]
	created := check == nil
	if created {
		ended, end := context.WithCancel(context.Background())
		check = &approvalTaskCheck{store: te.store, taskID: taskID, sessionID: sessionID,
			quit: make(chan struct{}), ended: ended, end: end, checked: make(chan struct{})}
		// Publish the check locked so readers wait for its first task read,
		// without holding the executor lock during that read.
		check.mu.Lock()
		te.approvalTasks[sessionID] = check
	}
	check.refs++
	te.mu.Unlock()
	if created {
		current, err := check.store.Get(taskID)
		check.live = err != nil || (current.Status == task.StatusInProgress && current.SessionID == sessionID)
		check.mu.Unlock()
	}
	return check, func() {
		te.mu.Lock()
		defer te.mu.Unlock()
		check.refs--
		if check.refs == 0 {
			delete(te.approvalTasks, sessionID)
			close(check.quit)
			check.end()
		}
	}
}

func (c *approvalTaskCheck) beginWait() func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waiters++
	if !c.started {
		c.started = true
		go c.watch()
	}
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.waiters--
	}
}

func (c *approvalTaskCheck) watch() {
	timer := time.NewTimer(treeApprovalRecheck)
	defer timer.Stop()
	for {
		select {
		case <-c.quit:
			return
		case <-c.ended.Done():
			return
		case <-timer.C:
			c.mu.Lock()
			if c.waiters == 0 {
				c.started = false
				c.mu.Unlock()
				return
			}
			delay := treeApprovalRecheck
			if _, retry := c.readLocked(); retry {
				delay = time.Until(c.retryAt)
			}
			close(c.checked)
			c.checked = make(chan struct{})
			c.mu.Unlock()
			timer.Reset(delay)
		}
	}
}

func (c *approvalTaskCheck) nextCheck() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checked
}

func (c *approvalTaskCheck) inspect() (current *task.Task, retry bool, checked <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	current, retry = c.readLocked()
	return current, retry, c.checked
}

// inspectAfterTurn shares the read if a helper is still waiting or an
// approval check has an unresolved result. An ordinary turn reads as before.
func (c *approvalTaskCheck) inspectAfterTurn() (current *task.Task, retry, checked bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.waiters == 0 && c.retryAt.IsZero() && c.problem == nil {
		return nil, false, false
	}
	current, retry = c.readLocked()
	return current, retry, true
}

func (c *approvalTaskCheck) readLocked() (*task.Task, bool) {
	if c.problem != nil {
		return nil, false
	}
	if time.Now().Before(c.retryAt) {
		return nil, true
	}
	current, err := c.store.Get(c.taskID)
	if err == nil && current.Status == task.StatusInProgress && current.SessionID == c.sessionID {
		c.live = true
	}
	switch {
	case err == nil && (current.Status == task.StatusInProgress || !c.live):
		c.retryAt = time.Time{}
		return current, false
	case err != nil && !errors.Is(err, task.ErrNotFound) && c.retryAt.IsZero():
		// An answer, a place or another helper can wake the same check before
		// the next tick. None of those events counts as a second failed read.
		c.retryAt = time.Now().Add(treeApprovalRecheck)
		logger.WarnCF("task_executor", "task run: the task record could not be read during an approval wait — the run reads it once more",
			map[string]any{"task_id": c.taskID, "session_id": c.sessionID, "error": err.Error()})
		return nil, true
	default:
		c.problem = &approvalTaskProblem{current: current, err: err}
		c.end()
		return nil, false
	}
}

func (c *approvalTaskCheck) awaitRead(ctx context.Context, stopping <-chan struct{}) *task.Task {
	for {
		if ctx.Err() != nil {
			return nil
		}
		current, retry, checked := c.inspect()
		if !retry {
			return current
		}
		select {
		case <-checked:
		case <-c.ended.Done():
			return nil
		case <-stopping:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

func (c *approvalTaskCheck) failure() *approvalTaskProblem {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.problem
}

// readTaskAfterRunTurn keeps the ordinary post-turn read, except when an
// approval is already using the shared check. A transient fault then follows
// the existing hold, not the ordinary read-error exit.
func (te *TaskExecutor) readTaskAfterRunTurn(ctx context.Context, t *task.Task, taskSessionID string, run *activeRun) (*task.Task, error, bool) {
	execution := taskExecutionFor(ctx, taskSessionID)
	if te.heldRunEnd(ctx, execution) == heldRunLive {
		check, release := te.approvalTask(t.ID, taskSessionID)
		defer release()
		current, retry, checked := check.inspectAfterTurn()
		if checked {
			if retry {
				place := te.agentLoop.runPlaceOf(execution, te.dispatchSema)
				place.giveBack()
				after, ok := te.afterApprovalHold(ctx, t, taskSessionID, run)
				return after, nil, ok
			}
			if te.settleApprovalTaskProblem(t, taskSessionID, run, check.failure()) {
				return current, nil, false
			}
			return current, nil, true
		}
	}
	current, err := te.store.Get(t.ID)
	return current, err, true
}

// settleApprovalTaskProblem is called only by the task run owner. Helpers
// withdraw and abort their own waiting turns; they never settle the parent.
func (te *TaskExecutor) settleApprovalTaskProblem(t *task.Task, taskSessionID string, run *activeRun, problem *approvalTaskProblem) bool {
	if problem == nil {
		return false
	}
	if problem.err == nil {
		te.runGoesOnAfterHold(problem.current, taskSessionID, run, heldRunLive)
		return true
	}
	if errors.Is(problem.err, task.ErrNotFound) {
		te.finalizeTaskLifecycle(taskSessionID, task.StatusFailed)
		te.closeRun(t.ID, run, task.StatusFailed, taskNotReReadReason(problem.err))
		return true
	}
	te.agentLoop.noteApprovalWaitInChat(taskSessionID, t.AgentID, taskUnreadableNotice, "task_unreadable")
	te.endRunTaskUnreadable(t, taskSessionID, run, taskNotReReadReason(problem.err), problem.err)
	return true
}
