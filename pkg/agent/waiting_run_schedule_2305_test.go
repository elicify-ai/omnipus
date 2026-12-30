package agent

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
)

func stopWaitingTask2305(t *testing.T, w *waitingRunWorld2305, tk *task.Task, sid string) {
	t.Helper()
	engine := NewPlanEngine(w.al, w.plans, w.tasks, w.te)
	t.Cleanup(engine.Stop)
	stopped, err := engine.StopTask(t.Context(), tk.ID, "person", "web")
	require.NoError(t, err)
	require.Equal(t, task.CancelReasonStoppedByUser, stopped.CancelReason, "Stop must be recorded for the waiting task")
	run := w.join(t, tk)
	require.Equal(t, task.StatusFailed, run.Status)
	stored, err := w.tasks.Get(tk.ID)
	require.NoError(t, err)
	require.Zero(t, stored.AttemptCount, "Stop spends no attempt")
	require.Eventually(t, func() bool {
		rec, err := w.al.GetSessionLifecycleStore().Load(sid)
		return err == nil && rec.State == session.LifecycleStopped
	}, waitingRunDeadline2305, 10*time.Millisecond, "the run's lifecycle must settle as stopped")
}

// Stop ends both a pending approval and an approved step that is still in line.
func TestWaitingRun_Stop(t *testing.T) {
	t.Run("before-answer", func(t *testing.T) {
		w := newWaitingRunWorld2305(t)
		tk := w.newTask(t, "Waiting for approval", waitingRunScript2305{steps: []string{"pending-stop"}})
		sid := w.start(t, tk)
		card := w.card(t, "pending-stop")
		child := w.helper(t, sid, "Waiting helper", waitingRunScript2305{steps: []string{"pending-helper-stop"}}, steer.DispatchRunning)
		childCard := w.card(t, "pending-helper-stop")
		for _, id := range []string{sid, child.SessionID} {
			waiting, _ := approvalWaits.anyWaiting([]string{id})
			require.True(t, waiting, "both approval waits must be live before Stop")
		}
		stopWaitingTask2305(t, w, tk, sid)
		require.Eventually(t, func() bool {
			waiting, _ := approvalWaits.anyWaiting([]string{sid, child.SessionID})
			return !waiting
		}, waitingRunDeadline2305, 10*time.Millisecond, "Stop must end both approval waits without a person's answer")
		var stopped *session.LifecycleRecord
		waitFor(t, 20*time.Second, func() bool {
			cur, err := w.al.GetSessionLifecycleStore().Load(child.SessionID)
			if err != nil || cur == nil || cur.Generation != child.Generation || cur.State != session.LifecycleStopped {
				return false
			}
			stopped = cur
			return true
		})
		require.Equal(t, session.LifecycleStopped, stopped.State)
		card.answer <- true
		childCard.answer <- true
		w.noWrite(t, "pending-stop")
		w.noWrite(t, "pending-helper-stop")
		require.Empty(t, w.model.results, "the stopped turn did not continue to the model")
	})
	t.Run("approved-but-queued", func(t *testing.T) {
		w := newWaitingRunWorld2305(t)
		a := w.newTask(t, "Stop after yes", waitingRunScript2305{steps: []string{"stopped-after-yes"}})
		sa := w.start(t, a)
		ca := w.card(t, "stopped-after-yes")
		b := w.newTask(t, "Continue after yes", waitingRunScript2305{steps: []string{"next-after-stop"}})
		sb := w.start(t, b)
		cb := w.card(t, "next-after-stop")
		x, endX := w.heldTask(t, "Busy first")
		y, endY := w.heldTask(t, "Busy second")
		ca.answer <- true
		w.queued(t, sa)
		cb.answer <- true
		w.queued(t, sb)
		stopWaitingTask2305(t, w, a, sa)
		endX()
		require.Equal(t, "next-after-stop", w.result(t), "the next queued approval proceeds after Stop")
		endY()
		for _, tk := range []*task.Task{b, x, y} {
			w.join(t, tk)
		}
		w.written(t, "next-after-stop")
		w.noWrite(t, "stopped-after-yes")
		require.Empty(t, w.model.results, "no stopped step or retry reached the model")
	})
}

// A clock advance that expires an idle plan does not expire its busy neighbor.
func TestWaitingRun_Plan(t *testing.T) {
	w := newWaitingRunWorld2305(t)
	clock := newTriggerFakeClock()
	engine := NewPlanEngine(w.al, w.plans, w.tasks, w.te)
	engine.clock = clock
	w.al.SetPlanEngine(engine)
	t.Cleanup(engine.Stop)
	mkPlan := func(title string) *plan.Plan {
		p := &plan.Plan{Title: title, WorkspaceID: att2181Workspace, OwnerAgentID: testDefaultAgentID, State: plan.StateRunning}
		require.NoError(t, w.plans.Create(p))
		stamp := clock.Now().UTC().Format(time.RFC3339)
		p, err := w.plans.Update(p.ID, plan.Patch{LastActivityAt: &stamp})
		require.NoError(t, err)
		return p
	}
	active := mkPlan("Plan waiting for its member")
	idle := mkPlan("Plan without work in flight")
	tk := w.newTask(t, "Waiting plan member", waitingRunScript2305{steps: []string{"plan-note"}})
	member, err := w.tasks.Update(tk.ID, task.Patch{PlanID: &active.ID})
	require.NoError(t, err)
	w.start(t, member)
	card := w.card(t, "plan-note")
	clock.Advance(8 * 24 * time.Hour)
	engine.idleExpirySweep()
	still, err := w.plans.Get(active.ID)
	require.NoError(t, err)
	require.Equal(t, plan.StateRunning, still.State, "a member waiting for approval counts as work in flight")
	control, err := w.plans.Get(idle.ID)
	require.NoError(t, err)
	require.Equal(t, plan.StateFailed, control.State, "same sweep expires the actually idle control")
	require.Equal(t, plan.FailedReasonIdleExpired, control.FailedReason)
	w.noWrite(t, "plan-note")
	card.answer <- true
	require.Equal(t, "plan-note", w.result(t))
	w.join(t, member)
	w.written(t, "plan-note")
}

type waitingRunCalendar2305 struct {
	*waitingRunWorld2305
	clock     *triggerFakeClock
	scheduler *TaskTriggerScheduler
	path      string
}

func newWaitingRunCalendar2305(t *testing.T) *waitingRunCalendar2305 {
	t.Helper()
	w := newWaitingRunWorld2305(t)
	clock := newTriggerFakeClock()
	path := filepath.Join(t.TempDir(), "triggers", "jobs.json")
	scheduler := NewTaskTriggerScheduler(path, w.tasks, w.te)
	scheduler.SetClock(clock)
	require.NoError(t, scheduler.Start())
	t.Cleanup(scheduler.Stop)
	w.al.SetTaskTriggerScheduler(scheduler)
	return &waitingRunCalendar2305{waitingRunWorld2305: w, clock: clock, scheduler: scheduler, path: path}
}

func (c *waitingRunCalendar2305) createTimed(t *testing.T, recurring bool, step string) (*task.Task, int64) {
	t.Helper()
	at := c.clock.Now().Add(time.Minute).Truncate(time.Second).UnixMilli()
	trigger := &task.Trigger{Type: task.TriggerOnce, Config: task.TriggerConfig{AtMs: &at}}
	if recurring {
		rule, zone := "FREQ=MINUTELY;COUNT=3", "UTC"
		trigger = &task.Trigger{Type: task.TriggerRecurring, Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &at, Tz: &zone}}
	}
	tk := c.newTask(t, "Scheduled note", waitingRunScript2305{steps: []string{step}})
	tk, err := c.tasks.Update(tk.ID, task.Patch{Trigger: &trigger})
	require.NoError(t, err)
	c.scheduler.OnTaskUpserted(tk)
	return tk, at
}

func (c *waitingRunCalendar2305) fire() {
	c.clock.Advance(time.Minute)
	c.scheduler.RunDueJobs(c.clock.Now())
	c.scheduler.WaitForLane()
}

func (c *waitingRunCalendar2305) joinRuns(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		c.te.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(waitingRunDeadline2305):
		t.Fatal("the task executor did not finish its history writes")
	}
	joinGoalFixtureRuns(t, c.al)
}

func (c *waitingRunCalendar2305) runs(t *testing.T, tk *task.Task) []task.TaskRun {
	t.Helper()
	runs, err := c.tasks.ListRuns(tk.ID)
	require.NoError(t, err)
	return runs
}

func requireWaitingRunSkipped2305(t *testing.T, runs []task.TaskRun, occurrence int64) {
	t.Helper()
	var matching []task.TaskRun
	for _, run := range runs {
		if run.OccurrenceMs != nil && *run.OccurrenceMs == occurrence {
			matching = append(matching, run)
		}
	}
	require.Len(t, matching, 1, "one history row at the skipped occurrence")
	require.Equal(t, task.StatusSkipped, matching[0].Status)
	require.False(t, matching[0].IsOpen())
	require.Empty(t, matching[0].SessionID, "a skipped occurrence must not start another chat")
}

// Both the calendar and Run now must leave the open approval run alone.
func TestWaitingRun_Overlap(t *testing.T) {
	c := newWaitingRunCalendar2305(t)
	tk, at := c.createTimed(t, true, "overlap")
	c.fire()
	card := c.card(t, "overlap")
	before := c.runs(t, tk)
	require.Len(t, before, 1)
	require.True(t, before[0].IsOpen())
	c.fire()
	after := c.runs(t, tk)
	require.Len(t, after, 2, "one live run and one skip")
	requireWaitingRunSkipped2305(t, after, at+time.Minute.Milliseconds())
	require.ErrorIs(t, c.te.StartOccurrenceRun(t.Context(), tk.ID, nil), task.ErrAlreadyRunning, "Run now must refuse an already waiting task")
	require.Equal(t, after, c.runs(t, tk), "Run now must not add another history row")
	card.answer <- true
	require.Equal(t, "overlap", c.result(t))
	c.joinRuns(t)
	c.written(t, "overlap")
	require.Len(t, c.runs(t, tk), 2)
}

// A refusal settles the current run but never replays an occurrence.
func TestWaitingRun_NothingIsCaughtUpAfterANo(t *testing.T) {
	for _, tc := range []struct {
		name              string
		recurring, manual bool
	}{
		{name: "repeating", recurring: true},
		{name: "one-time-on-calendar"},
		{name: "one-time-started-early", manual: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newWaitingRunCalendar2305(t)
			tk, at := c.createTimed(t, tc.recurring, "deny-write")
			if tc.manual {
				require.NoError(t, c.te.StartOccurrenceRun(t.Context(), tk.ID, nil))
			} else {
				c.fire()
			}
			card := c.card(t, "deny-write")
			if tc.recurring || tc.manual {
				c.fire()
			}
			card.answer <- false
			require.Equal(t, "deny-write", c.result(t), "the denied tool returns to the running model")
			c.joinRuns(t)
			c.noWrite(t, "deny-write")
			before := c.runs(t, tk)
			wantRuns := 1
			if tc.recurring {
				requireWaitingRunSkipped2305(t, before, at+time.Minute.Milliseconds())
				wantRuns++
			}
			if tc.manual {
				var skipped []task.TaskRun
				for _, row := range before {
					if row.Status == task.StatusSkipped {
						skipped = append(skipped, row)
					}
				}
				require.Len(t, skipped, 1, "the one-time task's only scheduled time has one skipped history row")
				require.Empty(t, skipped[0].SessionID, "the skipped time must not start a second chat")
				require.Equal(t, task.RunKindScheduled, skipped[0].Kind)
				wantRuns++
			}
			require.Len(t, before, wantRuns, "answering No closes only the original run")
			for _, r := range before {
				require.False(t, r.IsOpen())
			}
			c.scheduler.Stop()
			boot := NewTaskTriggerScheduler(c.path, c.tasks, c.te)
			boot.SetClock(c.clock)
			require.NoError(t, boot.StartAfterPhysicalBoot())
			t.Cleanup(boot.Stop)
			c.al.SetTaskTriggerScheduler(boot)
			boot.RunDueJobs(c.clock.Now())
			boot.WaitForLane()
			require.Equal(t, before, c.runs(t, tk), "starting again does not catch up settled or skipped work")
			if tc.recurring {
				c.model.set(tk.ID, waitingRunScript2305{steps: []string{"next-planned"}})
				c.scheduler = boot
				c.fire()
				c.card(t, "next-planned").answer <- true
				require.Equal(t, "next-planned", c.result(t))
				c.joinRuns(t)
				c.written(t, "next-planned")
				after := c.runs(t, tk)
				require.Len(t, after, wantRuns+1)
				var occurrences []int64
				for _, r := range after {
					if r.OccurrenceMs != nil {
						occurrences = append(occurrences, *r.OccurrenceMs)
					}
				}
				require.ElementsMatch(t, []int64{at, at + time.Minute.Milliseconds(), at + 2*time.Minute.Milliseconds()}, occurrences)
			} else {
				c.clock.Advance(time.Minute)
				boot.RunDueJobs(c.clock.Now())
				boot.WaitForLane()
				require.Equal(t, before, c.runs(t, tk), "one-time work must not restart at a later tick either")
			}
		})
	}
}
