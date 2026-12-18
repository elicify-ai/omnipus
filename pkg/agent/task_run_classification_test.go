// task_run_classification_test.go — notifications spec T-37 / §8.1 (task
// outcome source): TaskExecutor's dispatch-origin classification. At
// execution entry runTask captures one immutable origin (task id, workspace
// id, task session id, run kind, trigger type as dispatched, occurrence time,
// plan id, run id when openRun succeeded); the terminal outcome is published
// from completeTaskWithResult only when it reports applied. task_started /
// task_finished / task_failed are published from that origin; every terminal
// path is enumerated (user Stop → nothing; manual runs → finished/failed
// only, started is the user's own action; plan dispatch origin engine only).
// Oracles are §8.1's classification matrix; the producer itself is
// pkg/agent/task_notify.go.

package agent

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// taskNotifyRecorder is the hook receiver: SetTaskNotificationHook installs
// exactly one receiver, so the recorder appends every event the producer
// publishes.
type taskNotifyRecorder struct{ events []TaskNotificationEvent }

func (r *taskNotifyRecorder) hook(ev TaskNotificationEvent) { r.events = append(r.events, ev) }

func (r *taskNotifyRecorder) starts() []TaskNotificationEvent {
	out := make([]TaskNotificationEvent, 0)
	for _, ev := range r.events {
		if ev.Kind == generated.NotificationKindTaskStarted {
			out = append(out, ev)
		}
	}
	return out
}

func (r *taskNotifyRecorder) outcomes() []TaskNotificationEvent {
	out := make([]TaskNotificationEvent, 0)
	for _, ev := range r.events {
		if ev.Kind != generated.NotificationKindTaskStarted {
			out = append(out, ev)
		}
	}
	return out
}

// newTaskNotifyRig wires a bare TaskExecutor (origins + agentLoop are all the
// classification layer touches) to a recording notification hook.
func newTaskNotifyRig(t *testing.T) (*TaskExecutor, *taskNotifyRecorder) {
	t.Helper()
	al, _, _, _, cleanup := newTestAgentLoop(t) //nolint:dogsled // only al and cleanup needed
	t.Cleanup(cleanup)
	rec := &taskNotifyRecorder{}
	al.SetTaskNotificationHook(rec.hook)
	return &TaskExecutor{agentLoop: al}, rec
}

func classificationTask(id string, trigger *task.Trigger) *task.Task {
	return &task.Task{
		ID: id, Title: "classify " + id, WorkspaceID: "ws-class",
		PlanID: "plan-1", AgentID: testDefaultAgentID, Trigger: trigger,
	}
}

// TestTaskRun_NotificationKindClassification drives the §8.1 matrix: the run
// kind and trigger captured at dispatch decide whether a start fires and
// which terminal kind the outcome maps to; a user Stop and a non-terminal
// final status publish nothing.
func TestTaskRun_NotificationKindClassification(t *testing.T) {
	cases := []struct {
		name        string
		trigger     *task.Trigger
		runKind     task.RunKind
		finalStatus task.Status
		cancelMsg   task.CancelReason
		result      string
		wantStarts  int
		wantOutcome generated.NotificationKind // "" = no outcome event
	}{
		// Calendar fire (scheduled kind + once/recurring trigger): the
		// schedule's own outcome is a schedule_* kind, and there is no
		// task_started — the Calendar fire is the user's configured intent,
		// not a new automatic pickup.
		{"calendar_once_done_publishes_schedule_finished",
			&task.Trigger{Type: task.TriggerOnce}, task.RunKindScheduled, task.StatusDone, "", "", 0,
			generated.NotificationKindScheduleFinished},
		{"calendar_recurring_failed_publishes_schedule_failed",
			&task.Trigger{Type: task.TriggerRecurring}, task.RunKindScheduled, task.StatusFailed, "", "boom", 0,
			generated.NotificationKindScheduleFailed},
		// Automatic, non-Calendar (scheduled kind + manual trigger — queue
		// drain, dependency unblock, plan dispatch): starts once at capture,
		// finishes as a task_* kind.
		{"automatic_manual_trigger_starts_then_task_finished",
			nil, task.RunKindScheduled, task.StatusDone, "", "", 1,
			generated.NotificationKindTaskFinished},
		// A user-launched run (manual kind): finished/failed only — the start
		// IS the user's own action, §8.1 never starts it.
		{"manual_run_kind_never_starts_finished_only",
			&task.Trigger{Type: task.TriggerManual}, task.RunKindManual, task.StatusDone, "", "", 0,
			generated.NotificationKindTaskFinished},
		{"manual_run_kind_failed",
			&task.Trigger{Type: task.TriggerManual}, task.RunKindManual, task.StatusFailed, "", "boom", 0,
			generated.NotificationKindTaskFailed},
		// A user Stop (CancelReason set) publishes nothing: the person knows.
		{"user_stopped_run_publishes_nothing",
			&task.Trigger{Type: task.TriggerOnce}, task.RunKindScheduled, task.StatusDone, "user pressed Stop", "", 0,
			""},
		// A non-terminal final status is not an outcome; nothing publishes.
		{"non_terminal_status_publishes_nothing",
			nil, task.RunKindManual, task.StatusNext, "", "", 0,
			""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			te, rec := newTaskNotifyRig(t)
			tk := classificationTask("tk-"+tc.name, tc.trigger)

			te.captureTaskOrigin(tk, "sess-"+tc.name, tc.runKind, &activeRun{runID: "run-1"})
			final := *tk
			final.Status = tc.finalStatus
			final.CancelReason = tc.cancelMsg
			te.publishTaskOutcome(&final, tc.result)

			require.Len(t, rec.starts(), tc.wantStarts, "§8.1: task_started fires only for an automatic, non-Calendar run")
			if tc.wantOutcome == "" {
				assert.Empty(t, rec.outcomes(),
					"§8.1: %s publishes no terminal notification", tc.name)
				assert.Empty(t, rec.events, "§8.1: the case must stay fully silent")
				return
			}
			out := rec.outcomes()
			require.Len(t, out, 1, "§8.1: exactly one terminal notification per applied completion")
			assert.Equal(t, tc.wantOutcome, out[0].Kind, "§8.1: the origin's calendar() class selects schedule_* vs task_*")
			assert.Equal(t, tk.ID, out[0].TaskID)
			assert.Equal(t, tk.Title, out[0].TaskTitle, "§8.1: the origin (not the final edit) carries the title")
			assert.Equal(t, tk.WorkspaceID, out[0].WorkspaceID)
			assert.Equal(t, tk.PlanID, out[0].PlanID)
			assert.Equal(t, tk.AgentID, out[0].AgentID)
			assert.Equal(t, "run-1", out[0].RunID, "§8.1: the run id from openRun rides the event")
			if tc.finalStatus == task.StatusFailed {
				require.NotEmpty(t, out[0].Cause,
					"§13.6/§15.4: a failed run's notification carries the neutral cause sentence")
				assert.NotEqual(t, tc.result, out[0].Cause,
					"§13.6/§15.4: the cause is the catalogue sentence, never the raw failure text")
			} else {
				assert.Empty(t, out[0].Cause, "a success carries no cause sentence")
			}
		})
	}
}

// TestTaskRun_OutcomeNotifiesExactlyOnce pins §8.1's once-only guarantee on
// the terminal path: the first applied completion consumes the captured
// origin, so a second close of the same task publishes nothing (a recovered
// duplicate completion must never double-notify).
func TestTaskRun_OutcomeNotifiesExactlyOnce(t *testing.T) {
	te, rec := newTaskNotifyRig(t)
	tk := classificationTask("tk-once", &task.Trigger{Type: task.TriggerOnce})
	te.captureTaskOrigin(tk, "sess-once", task.RunKindScheduled, &activeRun{runID: "run-1"})

	final := *tk
	final.Status = task.StatusDone
	te.publishTaskOutcome(&final, "")
	te.publishTaskOutcome(&final, "")

	require.Len(t, rec.outcomes(), 1, "§8.1: a second close never notifies twice")
	assert.Empty(t, rec.starts())
}

// TestTaskRun_CaptureTwicePublishesStartedOnce pins the capture-side
// once-only rule: the same task picked up by its own goroutine keeps the
// launched class and publishes task_started exactly once, backfilling only
// the run id (§8.1: the class is the one the run was launched with).
func TestTaskRun_CaptureTwicePublishesStartedOnce(t *testing.T) {
	te, rec := newTaskNotifyRig(t)
	tk := classificationTask("tk-twice", nil) // automatic, non-Calendar

	te.captureTaskOrigin(tk, "sess-twice", task.RunKindScheduled, nil) // launch entry, no run yet
	te.captureTaskOrigin(tk, "sess-twice", task.RunKindScheduled, &activeRun{runID: "run-9"})

	starts := rec.starts()
	require.Len(t, starts, 1, "§8.1: task_started publishes once per execution")
	assert.Empty(t, starts[0].RunID,
		"§8.1: the launch-entry capture has no openRun success yet, so its start carries no run id")
	assert.Empty(t, rec.outcomes(), "capture alone publishes no terminal event")

	final := *tk
	final.Status = task.StatusDone
	te.publishTaskOutcome(&final, "")
	out := rec.outcomes()
	require.Len(t, out, 1)
	assert.Equal(t, "run-9", out[0].RunID, "the outcome carries the backfilled run id")
}

// TestTaskRun_OutcomeWithoutOriginPublishesNothing pins the recovered-run
// rule: a completion path that never passed an entry (a run recovered after a
// restart) has no captured origin, publishes nothing, and says so.
func TestTaskRun_OutcomeWithoutOriginPublishesNothing(t *testing.T) {
	te, rec := newTaskNotifyRig(t)
	tk := classificationTask("tk-noorigin", &task.Trigger{Type: task.TriggerOnce})
	final := *tk
	final.Status = task.StatusFailed

	te.publishTaskOutcome(&final, "boom")

	assert.Empty(t, rec.events,
		"§8.1: a completion without a captured dispatch origin never notifies")
}

// TestTaskRun_CalendarDispatchFailureNotifiesScheduleFailed pins the
// could-not-open-a-run path (§8.1): a Calendar trigger whose spawn failed
// still tells the person, as schedule_failed targeting the task with no run
// id and the neutral cause sentence.
func TestTaskRun_CalendarDispatchFailureNotifiesScheduleFailed(t *testing.T) {
	al, _, _, _, cleanup := newTestAgentLoop(t) //nolint:dogsled // only al and cleanup needed
	t.Cleanup(cleanup)
	rec := &taskNotifyRecorder{}
	al.SetTaskNotificationHook(rec.hook)

	tk := classificationTask("tk-dispatch-fail", &task.Trigger{Type: task.TriggerOnce})
	al.NotifyCalendarDispatchFailure(tk, errors.New("injected spawn refusal"))

	out := rec.outcomes()
	require.Len(t, out, 1, "§8.1: a Calendar dispatch failure is a schedule_failed notification")
	assert.Equal(t, generated.NotificationKindScheduleFailed, out[0].Kind)
	assert.Equal(t, tk.ID, out[0].TaskID)
	assert.Empty(t, out[0].RunID, "§8.1: no run opened, so the event carries no run id")
	assert.NotEmpty(t, out[0].Cause, "§13.6/§15.4: the neutral cause sentence rides the failure")
}
