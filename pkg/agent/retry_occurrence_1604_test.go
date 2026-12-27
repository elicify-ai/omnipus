// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build goolm && stdjson

package agent

// Issue #1604: a repeating task's run for one date is one entry of the run
// history, and the automatic retry of a failed attempt continues that entry.
//
// ORACLES (spec only, never the code):
//   - docs/internal/specs/task-run-history-spec.md §2.1 and ADR-050 RD1/RD7:
//     a run is keyed by the calendar instant it realizes (occurrence_ms), the
//     calendar's join key, and is opened once and closed once;
//   - docs/tasks.md, "Run history": "An automatic retry stays in the same
//     row; the link then opens the latest attempt's chat."
// So one calendar fire whose first attempt fails, and whose automatic retry
// succeeds, leaves exactly ONE entry: dated with that instant, closed as done,
// linked to the retry's chat.
//
// The test drives the real seams: the calendar fire's dispatch
// (SpawnTriggeredRun), a run started under the assignee's main, the run loop's
// own failure path and the automatic redispatch it performs. Only the model is
// faked.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// runEntries1604 renders run entries for a failure message.
func runEntries1604(runs []task.TaskRun) string {
	var b strings.Builder
	for _, r := range runs {
		date := "no date"
		if r.OccurrenceMs != nil {
			date = time.UnixMilli(*r.OccurrenceMs).UTC().Format(time.RFC3339)
		}
		ended := "not ended"
		if r.EndedAt != nil {
			ended = "ended"
		}
		fmt.Fprintf(&b, "\n  run %s: date %s, status %s, %s, kind %s, session %s",
			r.RunID, date, r.Status, ended, r.Kind, r.SessionID)
	}
	return b.String()
}

func TestRetryOccurrence1604_DatedRunStaysOneEntryAfterAutomaticRetry(t *testing.T) {
	provider := &retry1261FailOnceProvider{}
	al, _ := retry1261Loop(t, nil, provider)

	// The assignee has a main in the workspace, so the run starts under it,
	// as a workspace team member's task does.
	main, err := al.GetSessionStore().GetOrCreateMainSession(testWS, rtAssignee)
	require.NoError(t, err)
	al.taskExecutor.SetMainSessionResolver(&u6FakeMainResolver{
		elig: map[[2]string]string{{testWS, rtAssignee}: main.ID},
	})

	// One instant of a daily series, the date the calendar fires for.
	occurrence := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC).UnixMilli()
	rule, zone, dtstart := "FREQ=DAILY;COUNT=5", "UTC", occurrence
	tk := &task.Task{
		Title: "daily task whose dated run is retried", AgentID: rtAssignee,
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &zone}},
	}
	retry1261GoalTask(t, al, tk)

	// Record the run list while the first, failing attempt is running.
	var (
		mu         sync.Mutex
		firstRuns  []task.TaskRun
		firstError error
	)
	provider.onFirst = func() {
		runs, listErr := GetTaskStore(al).ListRuns(tk.ID)
		mu.Lock()
		firstRuns, firstError = runs, listErr
		mu.Unlock()
		// Start times are stored to the second: fail only once the next one has
		// begun, so an entry the retry might open starts later than this one.
		if len(runs) == 1 {
			if started, parseErr := time.Parse(time.RFC3339, runs[0].StartedAt); parseErr == nil {
				time.Sleep(time.Until(started.Add(time.Second)))
			}
		}
	}

	// The calendar fire dispatches with the instant it realizes, unattended.
	ctx := tools.WithAutoDenyAsk(context.Background(), true)
	require.NoError(t, al.taskExecutor.SpawnTriggeredRun(ctx, tk.ID, &occurrence),
		"fixture: the calendar fire must start the run")

	final := retry1261WaitSettled(t, al, tk.ID)
	// The run entry is closed before the run releases its dispatch slot.
	require.Eventually(t, func() bool {
		return !taskExecutorHoldsDispatchSlot(al.taskExecutor, tk.ID)
	}, retry1261Timeout, 50*time.Millisecond, "the run never released its dispatch slot")

	// Instrument checks: the scenario really happened.
	require.Equal(t, task.StatusDone, final.Status,
		"fixture: the automatic retry must succeed (result: %s)", final.Result)
	require.Equal(t, 1, final.AttemptCount,
		"fixture: exactly one attempt must fail before the retry that succeeds")
	mu.Lock()
	defer mu.Unlock()
	require.NoError(t, firstError)
	require.Len(t, firstRuns, 1, "fixture: the first attempt opens one entry:%s", runEntries1604(firstRuns))
	require.NotNil(t, firstRuns[0].OccurrenceMs, "fixture: the first attempt's entry is dated")
	require.Equal(t, occurrence, *firstRuns[0].OccurrenceMs, "fixture: the first attempt's entry has the fired date")
	require.Equal(t, task.StatusInProgress, firstRuns[0].Status, "fixture: the first attempt's entry is running")
	record, recordError := al.GetSessionLifecycleStore().Load(firstRuns[0].SessionID)
	require.NoError(t, recordError)
	require.Equal(t, main.ID, record.SteeringSessionID(), "fixture: the run starts under the assignee's main")

	// The oracle.
	runs := retry1261Runs(t, al, tk.ID)
	entries := runEntries1604(runs)
	assert.Len(t, runs, 1,
		"one calendar fire with one automatic retry is one entry, with no extra entry:%s", entries)

	var dated []task.TaskRun
	for _, r := range runs {
		if r.OccurrenceMs != nil && *r.OccurrenceMs == occurrence {
			dated = append(dated, r)
		}
	}
	require.Len(t, dated, 1, "exactly one entry for the fired date:%s", entries)
	entry := dated[0]
	assert.Equal(t, firstRuns[0].RunID, entry.RunID, "the retry continues the first attempt's entry:%s", entries)
	assert.Equal(t, task.StatusDone, entry.Status, "the entry for the date is closed as done:%s", entries)
	assert.NotNil(t, entry.EndedAt, "a closed entry records its end:%s", entries)
	assert.Equal(t, task.RunKindScheduled, entry.Kind, "the entry stays a calendar run:%s", entries)
	assert.Equal(t, final.SessionID, entry.SessionID, "the entry links to the latest attempt's chat:%s", entries)
}

// The outcome belongs to the run of the date that was retried. A second open
// run of the same task, for another date and started later, is not it.
//
// ORACLES: docs/tasks.md, "Run history": "one row per run, its outcome, and a
// link into its chat. An automatic retry stays in the same row";
// task-run-history-spec.md §2.1: occurrence_ms is the instant a run realizes,
// the calendar join key; ADR-050 RD5 and RD7: the completion closes the open
// run with that outcome, and a run is identified per (task_id, occurrence_ms).
func TestRetryOccurrence1604_NewerOpenRunOfAnotherDateStaysOpenAfterAutomaticRetry(t *testing.T) {
	provider := &retry1261FailOnceProvider{}
	al, _ := retry1261Loop(t, nil, provider)

	main, err := al.GetSessionStore().GetOrCreateMainSession(testWS, rtAssignee)
	require.NoError(t, err)
	al.taskExecutor.SetMainSessionResolver(&u6FakeMainResolver{
		elig: map[[2]string]string{{testWS, rtAssignee}: main.ID},
	})

	// Two dates of one daily series: the calendar fires for the second, while
	// the first date's run is still open.
	otherDate := time.Date(2026, 12, 19, 2, 0, 0, 0, time.UTC).UnixMilli()
	occurrence := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC).UnixMilli()
	rule, zone, dtstart := "FREQ=DAILY;COUNT=5", "UTC", otherDate
	tk := &task.Task{
		Title: "daily task with another date's run still open", AgentID: rtAssignee,
		Trigger: &task.Trigger{Type: task.TriggerRecurring,
			Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &dtstart, Tz: &zone}},
	}
	retry1261GoalTask(t, al, tk)
	const otherSession = "session-1604-other-date"

	// While the first, failing attempt is running, open the other date's run.
	// It starts in a later second, so it is the newest open run by start time.
	var (
		mu       sync.Mutex
		firstRun task.TaskRun
		decoy    task.TaskRun
		hookErr  error
	)
	provider.onFirst = func() {
		mu.Lock()
		defer mu.Unlock()
		runs, listErr := GetTaskStore(al).ListRuns(tk.ID)
		if listErr != nil || len(runs) != 1 {
			hookErr = fmt.Errorf("want one run during the first attempt, got %d (error %v)", len(runs), listErr)
			return
		}
		firstRun = runs[0]
		started, parseErr := time.Parse(time.RFC3339, firstRun.StartedAt)
		if parseErr != nil {
			hookErr = parseErr
			return
		}
		// Start times are stored to the second.
		time.Sleep(time.Until(started.Add(time.Second)))
		other := otherDate
		opened, created, openErr := GetTaskStore(al).OpenRun(
			tk.ID, &other, task.RunKindScheduled, otherSession, nil)
		if openErr != nil || !created {
			hookErr = fmt.Errorf("open the other date's run: created %v, error %v", created, openErr)
			return
		}
		decoy = *opened
	}

	ctx := tools.WithAutoDenyAsk(context.Background(), true)
	require.NoError(t, al.taskExecutor.SpawnTriggeredRun(ctx, tk.ID, &occurrence),
		"fixture: the calendar fire must start the run")

	final := retry1261WaitSettled(t, al, tk.ID)
	require.Eventually(t, func() bool {
		return !taskExecutorHoldsDispatchSlot(al.taskExecutor, tk.ID)
	}, retry1261Timeout, 50*time.Millisecond, "the run never released its dispatch slot")

	// Instrument checks: the retry happened, and the two open runs were as
	// described.
	require.Equal(t, task.StatusDone, final.Status,
		"fixture: the automatic retry must succeed (result: %s)", final.Result)
	require.Equal(t, 1, final.AttemptCount,
		"fixture: exactly one attempt must fail before the retry that succeeds")
	mu.Lock()
	defer mu.Unlock()
	require.NoError(t, hookErr)
	require.NotNil(t, firstRun.OccurrenceMs, "fixture: the fired run is dated")
	require.Equal(t, occurrence, *firstRun.OccurrenceMs, "fixture: the fired run has the fired date")
	require.Greater(t, decoy.StartedAt, firstRun.StartedAt,
		"fixture: the other date's run must be the newest by start time")

	// The oracle.
	runs := retry1261Runs(t, al, tk.ID)
	entries := runEntries1604(runs)
	require.Len(t, runs, 2, "one entry for each of the two dates, no extra entry:%s", entries)
	byDate := map[int64]task.TaskRun{}
	for _, r := range runs {
		require.NotNil(t, r.OccurrenceMs, "every entry is dated:%s", entries)
		byDate[*r.OccurrenceMs] = r
	}
	require.Contains(t, byDate, occurrence, "one entry for the fired date:%s", entries)
	require.Contains(t, byDate, otherDate, "one entry for the other date:%s", entries)

	fired := byDate[occurrence]
	assert.Equal(t, firstRun.RunID, fired.RunID, "the retry continues the fired date's entry:%s", entries)
	assert.Equal(t, task.StatusDone, fired.Status, "the fired date's entry is closed as done:%s", entries)
	assert.NotNil(t, fired.EndedAt, "the fired date's entry records its end:%s", entries)
	assert.Equal(t, final.SessionID, fired.SessionID,
		"the fired date's entry links to the latest attempt's chat:%s", entries)

	untouched := byDate[otherDate]
	assert.Equal(t, decoy.RunID, untouched.RunID, "the other date keeps its own entry:%s", entries)
	assert.Equal(t, task.StatusInProgress, untouched.Status, "the other date's run stays open:%s", entries)
	assert.Nil(t, untouched.EndedAt, "the other date's run has no end:%s", entries)
	assert.Empty(t, untouched.Result, "the other date's run gets no outcome:%s", entries)
	assert.Equal(t, otherSession, untouched.SessionID, "the other date keeps its own chat:%s", entries)
}
