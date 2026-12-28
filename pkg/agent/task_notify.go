package agent

import (
	"errors"
	"strings"
	"sync"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// TaskNotificationEvent reports one task execution's start or outcome to the
// notification centre (notifications spec §8.1, "Task outcome source"). Kind
// is one of task_started, task_finished, task_failed, schedule_finished,
// schedule_failed. Cause is the neutral cause sentence of a failure, never the
// text of an error. AgentReason is set only when the run ended because the
// agent itself reported that it could not go on, and gave a reason (§13.6): that
// reason, unmasked and unshortened, without the rest of the result; the receiver
// masks it, shortens it and shows it instead of Cause. SessionID is the task
// session the execution ran in, captured at dispatch with RunID (§7.6: a task
// target carries run_id and session_id when a run exists).
// not-wire-format
type TaskNotificationEvent struct {
	Kind        generated.NotificationKind
	TaskID      string
	TaskTitle   string
	WorkspaceID string
	RunID       string
	SessionID   string
	PlanID      string
	AgentID     string
	Cause       string
	AgentReason string
}

// TaskNotificationFunc receives TaskNotificationEvent.
type TaskNotificationFunc func(TaskNotificationEvent)

// SetTaskNotificationHook installs the single receiver. Nil removes it.
func (al *AgentLoop) SetTaskNotificationHook(fn TaskNotificationFunc) {
	if al == nil {
		return
	}
	if fn == nil {
		al.taskNotifyHook.Store(nil)
		return
	}
	al.taskNotifyHook.Store(&fn)
}

func (al *AgentLoop) notifyTask(ev TaskNotificationEvent) {
	if al == nil {
		return
	}
	if hook := al.taskNotifyHook.Load(); hook != nil {
		(*hook)(ev)
	}
}

// taskDispatchOrigin is the immutable class of one execution, captured at its
// entry (§8.1 step 1): never re-read from the task later, since an edit can
// replace its trigger while it runs.
type taskDispatchOrigin struct {
	sessionID   string
	workspaceID string
	planID      string
	title       string
	agentID     string
	runID       string
	kind        task.RunKind
	trigger     task.TriggerType
}

// calendar reports a Calendar-scheduled execution: run kind scheduled with a
// once or recurring trigger at dispatch.
func (o taskDispatchOrigin) calendar() bool {
	return o.kind == task.RunKindScheduled && (o.trigger == task.TriggerOnce || o.trigger == task.TriggerRecurring)
}

// automatic reports an automatic, non-Calendar execution (queue drain,
// dependency unblock, plan dispatch): run kind scheduled with a manual trigger.
func (o taskDispatchOrigin) automatic() bool {
	return o.kind == task.RunKindScheduled && !o.calendar()
}

// taskOrigins holds the captured origin of every execution in flight, by
// task id. A task runs one execution at a time.
type taskOrigins struct {
	mu sync.Mutex
	m  map[string]taskDispatchOrigin
}

// captureTaskOrigin records an execution's origin at its entry and publishes
// task_started for an automatic, non-Calendar run. An origin already captured
// for the same task and session (a launched run picked up by its own
// goroutine) is kept, so the class is the one the run was launched with and
// task_started is published once.
func (te *TaskExecutor) captureTaskOrigin(t *task.Task, sessionID string, kind task.RunKind, run *activeRun) {
	if te == nil || t == nil {
		return
	}
	o := taskDispatchOrigin{
		sessionID: sessionID, workspaceID: t.WorkspaceID, planID: t.PlanID,
		title: t.Title, agentID: t.AgentID, kind: kind, trigger: task.TriggerManual,
	}
	if t.Trigger != nil && t.Trigger.Type != "" {
		o.trigger = t.Trigger.Type
	}
	if run != nil {
		o.runID = run.runID
	}
	te.origins.mu.Lock()
	if te.origins.m == nil {
		te.origins.m = make(map[string]taskDispatchOrigin)
	}
	if prev, ok := te.origins.m[t.ID]; ok && prev.sessionID == sessionID {
		if prev.runID == "" && o.runID != "" {
			prev.runID = o.runID
			te.origins.m[t.ID] = prev
		}
		te.origins.mu.Unlock()
		return
	}
	te.origins.m[t.ID] = o
	te.origins.mu.Unlock()
	if o.automatic() {
		te.agentLoop.notifyTask(o.event(generated.NotificationKindTaskStarted, t.ID, ""))
	}
}

// publishTaskOutcome publishes the outcome of an applied completion write
// (§8.1 step 2) and forgets the origin. A user Stop (CancelReason set)
// publishes nothing. An execution with no captured origin (a completion path
// that never passed an entry, e.g. a recovered run after a restart) publishes
// nothing and says so.
//
// agentReason is optional: the reason the agent gave when it reported itself
// that it could not go on (§13.6). Any further values are ignored.
func (te *TaskExecutor) publishTaskOutcome(final *task.Task, result string, agentReason ...string) {
	te.publishTaskOutcomeForRun(final, result, nil, agentReason...)
}

// publishTaskOutcomeForRun is publishTaskOutcome for the run that ended the
// task: a failed outcome's cause is the catalogue sentence of the typed turn
// error the run kept (taskOutcomeCause), so the centre entry names the same
// failure kind as the task card (#2358). agentReason is as in
// publishTaskOutcome.
func (te *TaskExecutor) publishTaskOutcomeForRun(
	final *task.Task, result string, run *activeRun, agentReason ...string,
) {
	if te == nil || final == nil {
		return
	}
	te.origins.mu.Lock()
	o, ok := te.origins.m[final.ID]
	delete(te.origins.m, final.ID)
	te.origins.mu.Unlock()
	if !ok {
		logTaskNotifyNoOrigin(final.ID)
		return
	}
	if final.CancelReason != "" {
		return
	}
	var kind generated.NotificationKind
	cause := ""
	switch {
	case final.Status == task.StatusDone && o.calendar():
		kind = generated.NotificationKindScheduleFinished
	case final.Status == task.StatusDone:
		kind = generated.NotificationKindTaskFinished
	case final.Status == task.StatusFailed && o.calendar():
		kind, cause = generated.NotificationKindScheduleFailed, taskOutcomeCause(result, run)
	case final.Status == task.StatusFailed:
		kind, cause = generated.NotificationKindTaskFailed, taskOutcomeCause(result, run)
	default:
		return
	}
	ev := o.event(kind, final.ID, cause)
	if final.Status == task.StatusFailed && len(agentReason) > 0 {
		ev.AgentReason = agentReason[0]
	}
	te.agentLoop.notifyTask(ev)
}

// taskOutcomeCause is the cause sentence of a failed task's centre entry: the
// catalogue sentence of the typed turn error the run kept, or, when no turn
// error ended the run (no run tracked, another writer, a verdict), the
// sentence read from the result text as before.
func taskOutcomeCause(result string, run *activeRun) string {
	if run != nil && run.failureErr != nil {
		return NotificationCauseSentence(run.failureErr)
	}
	return NotificationCauseSentence(errors.New(result))
}

// publishOtherWriterOutcome is the one call for a run that finds another
// writer already ended its task (the run-loop's already-terminal close and the
// completion write's status conflict). T-37 (CA ruling 2026-12-04 20:58Z and
// 21:40Z, U1L-02): that writer (e.g. an agent's update_task) has no dispatch
// origin and publishes nothing, so the run publishes once the status actually
// written, with its own captured origin; a Stop (CancelReason) still gives
// nothing. A reason the run's agent gave does not belong to that writer's
// outcome and is not passed on. publishTaskOutcome uses the origin up, so a
// second close cannot publish again and the origin does not stay behind.
func (te *TaskExecutor) publishOtherWriterOutcome(written *task.Task) {
	te.publishTaskOutcome(written, written.Result)
}

func (o taskDispatchOrigin) event(kind generated.NotificationKind, taskID, cause string) TaskNotificationEvent {
	return TaskNotificationEvent{
		Kind: kind, TaskID: taskID, TaskTitle: o.title, WorkspaceID: o.workspaceID,
		RunID: o.runID, SessionID: o.sessionID, PlanID: o.planID, AgentID: o.agentID, Cause: cause,
	}
}

// NotifyCalendarDispatchFailure publishes schedule_failed for a Calendar
// trigger that could not open a run (task missing, spawn refused): target the
// task, no run id (§8.1).
func (al *AgentLoop) NotifyCalendarDispatchFailure(t *task.Task, err error) {
	if al == nil || t == nil {
		return
	}
	al.notifyTask(TaskNotificationEvent{
		Kind: generated.NotificationKindScheduleFailed, TaskID: t.ID, TaskTitle: t.Title,
		WorkspaceID: t.WorkspaceID, PlanID: t.PlanID, AgentID: t.AgentID,
		Cause: NotificationCauseSentence(err),
	})
}

// missedRunBody is the frozen §13.6 missed-run body (FR-L2-8); {value} is
// the missed local days (missedDaysValue).
const missedRunBody = "It did not run on {value} because the server was not running then. Missed runs are not run later; use Run now in the task if it is still needed."

// NotifyMissedRuns publishes one schedule_failed centre entry for a Calendar
// routine whose run times the boot sweep newly recorded as missed (FR-L2-8):
// target the task without a run id, coalesce key schedule:<task_id> (both
// set by the receiver from the task id, as for a Calendar dispatch failure),
// the §13.6 title and the frozen §13.6 missed-run body. The caller calls it
// once per routine per boot, only with instants this boot newly recorded, so
// a later boot never raises it again for the same run times. The next
// successful run of the routine resolves it (schedule:<task_id>).
func (al *AgentLoop) NotifyMissedRuns(t *task.Task, instants []int64) {
	if al == nil || t == nil || len(instants) == 0 {
		return
	}
	days := missedLocalDays(t, instants)
	if len(days) == 0 {
		return
	}
	al.notifyTask(TaskNotificationEvent{
		Kind: generated.NotificationKindScheduleFailed, TaskID: t.ID, TaskTitle: t.Title,
		WorkspaceID: t.WorkspaceID, PlanID: t.PlanID, AgentID: t.AgentID,
		Cause: strings.Replace(missedRunBody, "{value}", missedDaysValue(days), 1),
	})
}

// missedDaysValue writes the §13.6 {value} of the missed-run body from the
// distinct missed local days, in order: one day alone; two or three listed,
// the last joined with "and"; more than three as "{first day} to {last
// day}".
func missedDaysValue(days []string) string {
	switch n := len(days); {
	case n == 0:
		return ""
	case n == 1:
		return days[0]
	case n <= 3:
		return strings.Join(days[:n-1], ", ") + " and " + days[n-1]
	default:
		return days[0] + " to " + days[n-1]
	}
}

func logTaskNotifyNoOrigin(taskID string) {
	logger.WarnCF("task_executor", "task outcome has no captured dispatch origin; no centre notification",
		map[string]any{"task_id": taskID})
}
