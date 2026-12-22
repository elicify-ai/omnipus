// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// task_stop_restart_goal_2181_test.go — #2181 "after Stop: what the person is
// told", round-4 rows (CA #cross-team 21 Dec 2026 18:04Z, recorded in the
// ca-rulings record; founder #delivery 21 Dec 16:16Z; MAJ-003 kept).
//
// Rows:
//  1. Test2181HardCancel_FailedNotPersonStopped_MainChatKeepsErrorMessage —
//     the D1 guard: a task that failed WITHOUT a person's Stop (a hard
//     cancel records no Stop, so the cancel reason stays empty) still gets
//     the error-framed completion notice in the main chat, and never the
//     stop handback. GREEN on the fixed head; must stay green.
//  2. Test2181Restart_AfterRunChatStop_GoalLoopRuns — after a person
//     run-chat Stop (failed + stopped_by_user), the board's restart
//     (POST /tasks/{id}/restart: the record reset plus the loop notify)
//     starts the run again with the goal loop ACTIVE: the paired goal
//     record is active and no goal-activation failure is logged. RED on the
//     fixed head, where the goal record was ended at the Stop; the CA's
//     MAJ-003 ruling keeps the record active, so the restart runs the goal
//     loop.
package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// Test2181HardCancel_FailedNotPersonStopped_MainChatKeepsErrorMessage is the
// D1 guard (CA 21 Dec 18:04Z): the F2 stop handback is only for a person's
// Stop. A hard cancel of the run's session records no Stop, so the task ends
// plain Failed and the main chat keeps the error-framed completion notice
// ("reported an error"), never the "Task run stopped:" handback.
func Test2181HardCancel_FailedNotPersonStopped_MainChatKeepsErrorMessage(t *testing.T) {
	row := startRun2181(t, true)

	// Main-chat snapshot before the cancel: only new entries are judged.
	seen := make(map[string]bool)
	entries, err := row.al.GetSessionStore().ReadTranscript(row.root)
	require.NoError(t, err)
	for _, e := range entries {
		seen[e.ID] = true
	}

	// A hard cancel — NOT a person's Stop: no Stop is recorded on the run's
	// lifecycle record, so the person-vs-gateway check stamps no
	// stopped_by_user and the ending stays a plain Failed.
	_, err = row.al.InterruptSessionHard(row.sid, ScopeSubtree, "#2181 D1 guard: a hard cancel is not a person's Stop")
	require.NoError(t, err, "the hard cancel is accepted on the live run")
	require.Eventually(t, func() bool {
		got, checkErr := GetTaskStore(row.al).Get(row.tk.ID)
		return checkErr == nil && got != nil && task.IsTerminal(got.Status)
	}, 20*time.Second, 20*time.Millisecond, "the task must be terminal after the hard cancel")
	row.al.taskExecutor.Drain(20 * time.Second)

	// Instrument: the ending really is the non-person-stopped shape, or this
	// row proves nothing about that case.
	got, err := GetTaskStore(row.al).Get(row.tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, got.Status, "instrument: the hard-cancelled task ends Failed")
	require.NotEqual(t, want2181CancelReason, string(got.CancelReason),
		"instrument: a hard cancel is not a person's Stop — no stopped_by_user cancel reason")

	entries, err = row.al.GetSessionStore().ReadTranscript(row.root)
	require.NoError(t, err)
	errorShown, stopHandback := false, false
	for _, e := range entries {
		if seen[e.ID] {
			continue
		}
		if strings.Contains(e.Content, "reported an error") {
			errorShown = true
		}
		if strings.Contains(e.Content, "Task run stopped:") {
			stopHandback = true
		}
	}
	require.True(t, errorShown,
		"D1 (CA 21 Dec 18:04Z): a failed task that was NOT person-stopped still gets the error-framed completion notice in the main chat")
	require.False(t, stopHandback,
		"D1 (CA 21 Dec 18:04Z): the stop handback (\"Task run stopped:\") is only for a person's Stop — a non-person-stopped failure shows none")
}

// Test2181Restart_AfterRunChatStop_GoalLoopRuns is the restart row (CA 21
// Dec 18:04Z): after a person run-chat Stop the board's restart — the record
// reset plus the loop notify, the same two agent-side calls the gateway's
// task-restart handler makes — starts the run again with the goal loop
// active: the paired goal record stays active (MAJ-003: a stop is not an
// adjudication) and no goal-activation failure is logged.
func Test2181Restart_AfterRunChatStop_GoalLoopRuns(t *testing.T) {
	zlogs := captureLogFile(t, logger.DEBUG)
	worker := newHO3Worker()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "arrange: read the running task")
	require.NotEmpty(t, running.SessionID, "arrange: the run bound its session")

	_, stopErr := al.StopSession(context.Background(), StopRequest{
		SessionID: running.SessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID},
	})
	require.NoError(t, stopErr, "the person's run-chat Stop is accepted")
	waitExecutorRunsDone(t, al.taskExecutor)

	// Instrument: the Stop's ruled ending — the restart the board offers
	// only exists for this shape.
	got, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, got.Status, "instrument: the Stop ended the task Failed")
	require.Equal(t, "stopped_by_user", string(got.CancelReason),
		"instrument: the person's Stop stamped the ruled cancel reason")

	// The restart's precondition is the ruling itself: the paired goal
	// record is ACTIVE after the person's Stop (MAJ-003 — a stop is not an
	// adjudication), so the restarted run has a goal loop to run.
	require.Equal(t, "active", string(taskGoalRecordOf(t, tk.ID).State),
		"MAJ-003 (CA 21 Dec 18:04Z): the restart's precondition — a person's Stop keeps the paired goal record ACTIVE, so the goal loop has a record to run")

	// The board's play button, in-process: the restart handler's two
	// agent-side calls — the validated record reset, then the loop notify.
	require.NoError(t, task.ValidateStandaloneRestart(got.Status, got.CancelReason),
		"instrument: the board offers the restart for this task's shape")
	updated, err := GetTaskStore(al).RestartReset(tk.ID)
	require.NoError(t, err, "the restart resets the stopped task")
	al.NotifyTaskUpserted(updated)

	// Production starts the restarted (queued, `next`) task through the
	// heartbeat queue drain — pkg/heartbeat/task_drain.go calls
	// TaskExecutor.CheckQueuedTasks — and the gateway restart handler stops
	// at the notify. The fixture runs the same drain here, so the restarted
	// run starts the way the heartbeat starts it.
	al.taskExecutor.CheckQueuedTasks(context.Background())

	worker.awaitCall(t, 2, 20*time.Second) // the restarted run prompts the model again

	// The goal loop ran through the restart: the record is still active
	// after the restarted run's first model call, and no goal-activation
	// failure was logged.
	require.Equal(t, "active", string(taskGoalRecordOf(t, tk.ID).State),
		"CA 21 Dec 18:04Z: the restart runs the goal loop — the paired goal record is still ACTIVE after the restarted run's first call, not ended")
	require.NotContains(t, zlogs(), "goal activation failed",
		"CA 21 Dec 18:04Z: the restarted run must not log the goal-activation failure — the goal loop runs")
}
