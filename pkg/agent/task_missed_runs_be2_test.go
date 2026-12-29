package agent

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/task"
)

func TestBE2MissedRuns_DaysValue(t *testing.T) {
	assert.Equal(t, "Monday 21 December", missedDaysValue([]string{"Monday 21 December"}))
	assert.Equal(t, "Monday 21 December and Tuesday 22 December",
		missedDaysValue([]string{"Monday 21 December", "Tuesday 22 December"}))
	assert.Equal(t, "Monday 21 December, Tuesday 22 December and Wednesday 23 December",
		missedDaysValue([]string{"Monday 21 December", "Tuesday 22 December", "Wednesday 23 December"}))
	assert.Equal(t, "Monday 21 December to Friday 25 December",
		missedDaysValue([]string{"Monday 21 December", "Tuesday 22 December", "Wednesday 23 December", "Thursday 24 December", "Friday 25 December"}))
}

func TestBE2MissedRuns_LocalDaysInRoutineZone(t *testing.T) {
	tz := "Asia/Jakarta"
	tk := &task.Task{ID: "t1", Trigger: &task.Trigger{Type: task.TriggerRecurring, Config: task.TriggerConfig{Tz: &tz}}}
	// 2026-12-21 20:00 UTC is Tuesday 22 December 03:00 in Jakarta.
	ms := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC).UnixMilli()
	assert.Equal(t, []string{"Tuesday 22 December"}, missedLocalDays(tk, []int64{ms, ms + 60_000}))
	bad := "Nowhere/Unknown"
	tk.Trigger.Config.Tz = &bad
	assert.Equal(t, []string{"Monday 21 December"}, missedLocalDays(tk, []int64{ms}), "§13.6: UTC for an unknown zone")
}

func TestBE2MissedRuns_EventShape(t *testing.T) {
	al := &AgentLoop{}
	var got []TaskNotificationEvent
	al.SetTaskNotificationHook(func(ev TaskNotificationEvent) { got = append(got, ev) })
	tk := &task.Task{ID: "t1", Title: "Nightly sync", WorkspaceID: "ws-1", AgentID: "a1"}
	ms := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC).UnixMilli()
	al.NotifyMissedRuns(tk, []int64{ms, ms + 60_000, ms + 120_000})
	require.Len(t, got, 1, "FR-L2-8: one entry per routine, whatever the number of instants")
	ev := got[0]
	assert.Equal(t, generated.NotificationKindScheduleFailed, ev.Kind)
	assert.Equal(t, "t1", ev.TaskID)
	assert.Empty(t, ev.RunID, "FR-L2-8: target task without run_id")
	assert.Equal(t, "Nightly sync", ev.TaskTitle)
	assert.Equal(t, "It did not run on Wednesday 23 December because the server was not running then. "+
		"Missed runs are not run later; use Run now in the task if it is still needed.", ev.Cause)
	al.NotifyMissedRuns(tk, nil)
	assert.Len(t, got, 1, "no instants, no entry")
}

// TestBE2MissedRuns_OneEntryPerBootNoRepeat drives the real boot sweep: a
// routine with no source chat misses runs; the first boot raises exactly one
// schedule_failed event and no chat line; later boots with no new missed run
// raise nothing.
func TestBE2MissedRuns_OneEntryPerBootNoRepeat(t *testing.T) {
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	var mu sync.Mutex
	var events []TaskNotificationEvent
	al.SetTaskNotificationHook(func(ev TaskNotificationEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	store := task.New(tasksDir)
	storePath := filepath.Join(dir, "triggers", "jobs.json")
	clk := newTriggerFakeClock()
	s1 := NewTaskTriggerScheduler(storePath, store, al.taskExecutor)
	s1.dispatch = (&dispatchRecorder{}).dispatch
	s1.SetClock(clk)
	require.NoError(t, s1.Start())
	now := clk.Now().UTC()
	occ := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	for !occ.After(now.Add(time.Minute)) {
		occ = occ.Add(24 * time.Hour)
	}
	rule, tzName := "FREQ=WEEKLY;COUNT=5", "UTC"
	dtstart := occ.UnixMilli()
	tsk := &task.Task{
		Title: "Nightly sync", Prompt: "sync", Action: task.ActionLLM, Status: task.StatusNext,
		AgentID: "native-agent", WorkspaceID: "default",
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &tzName}},
	}
	require.NoError(t, store.Create(tsk))
	s1.OnTaskUpserted(tsk)
	missed := time.UnixMilli(armedInstantLocked(t, s1, tsk.ID))
	s1.Stop()
	clk.Advance(missed.Sub(clk.Now()) + 26*time.Hour)

	boot := func(st *task.Store) {
		s := NewTaskTriggerScheduler(storePath, st, al.taskExecutor)
		s.dispatch = (&dispatchRecorder{}).dispatch
		s.SetClock(clk)
		require.NoError(t, s.StartAfterPhysicalBoot())
		require.NoError(t, s.Reconcile())
		s.Stop()
	}
	boot(store)
	mu.Lock()
	require.Len(t, events, 1, "FR-L2-8: exactly one schedule_failed per routine per boot")
	ev := events[0]
	mu.Unlock()
	assert.Equal(t, generated.NotificationKindScheduleFailed, ev.Kind)
	assert.Equal(t, tsk.ID, ev.TaskID)
	assert.True(t, strings.HasPrefix(ev.Cause, "It did not run on "+missed.UTC().Format("Monday 2 January")+" because"), ev.Cause)

	clk.Advance(time.Minute)
	boot(task.New(tasksDir))
	clk.Advance(time.Minute)
	boot(task.New(tasksDir))
	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, events, 1, "FR-L2-8: a later boot does not raise it again for recorded run times")
}
