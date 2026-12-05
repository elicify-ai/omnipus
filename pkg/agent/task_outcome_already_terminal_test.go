// task_outcome_already_terminal_test.go — defect U1L-02 (hands-on row
// U1L-02, #1604 landing 1): a Calendar-scheduled task run was in flight when
// an agent in another chat called the update_task tool with status "failed"
// on the same task. When the run returned, the close path
// (task_run_loop.go::runTask, the "Another writer (a Stop) already ended the
// task" branch) found the task already terminal and closed the run with NO
// notification, so no schedule_failed entry ever reached the centre.
//
// Oracle (never the code): Chief Architect ruling 4 Dec 2026, record
// /workspace/omnipus-coordination/decisions/2026-12-02-ca-1604-landing2-spec-check.md,
// last addendum (20:58Z), reading the notifications spec frozen at 5a64ca3a3
// (docs/internal/specs/notifications-spec.md line 733 and "Task outcome
// source" step 2, line 745):
//  1. When the run's close path finds its task already terminal and
//     CancelReason is NOT set, it publishes ONCE the outcome of the status
//     actually written, classified by the run's own dispatch origin. A
//     Calendar-scheduled run whose written status is failed is ONE
//     schedule_failed; done gives the finished kind.
//  2. When CancelReason IS set (a person's Stop): no notice.
//  3. No double notice: update_task itself publishes nothing.
//  4. NOT covered here, per the same ruling: an agent setting a task
//     terminal with NO run in flight — deliberately untested.
//
// Second pair — the judge CAS-conflict branch (CA addendum 21:40Z,
// coordination cfb7775): the run's own final completion write LOSES a race
// to another writer, completeTaskWithResult reports the status conflict
// (task_executor_judge.go, the ErrStatusConflict branch), the run delivers
// upward and closes with the OTHER writer's outcome — and must publish the
// authoritative written status once, with the run origin; a Stop
// (CancelReason set) gives none. Placement is deterministic, the repo's own
// lost-race convention (cf. task_executor_stop_toctou_test.go::
// simulateConcurrentStop and the T-37 duplicate-suppression row's direct
// completeTaskWithResult call): the other write lands while the run is held
// at the worker gate, then the completion write is driven with the run's
// stale in_progress expectation and loses by construction. Why not inside
// the running goroutine: the met path re-checks taskVerdictStillApplicable
// (task_run_loop.go) immediately after the judge turn, so a terminal write
// placed at the only earlier injectable seam (the judge provider) gets the
// verdict DROPPED before the CAS — the row could never go green; and the
// true gate→CAS window (the judge-verdict transcript append, the criteria
// projection, the goal-record write) runs through concrete *session.
// UnifiedStore / *task.Store / goal-store types the fixture cannot wrap
// without production changes, which the test author never makes. Driving
// the losing write directly pins the CA-named branch and its publication
// contract; the consumed origin is what keeps the released run from
// publishing a second notice, and both rows assert that end state.
//
// Fixture: the T-37 family's real-executor shape
// (task_outcome_origin_integration_test.go) — the real launcher wiring, task
// store, run store, Judge and completion write; the Calendar fire shape
// (SpawnReset + ExecuteTask) for the dispatch origin; the one-shot gate held
// at the worker's first model call to keep the run genuinely in flight. The
// other writer is production, not a synthetic: row A calls the REAL
// update_task tool (the defect's writer; an out-of-band failed write is
// accepted on an in-flight run — only prompt/criteria/dod freeze while
// running, pkg/task/fieldrules.go FrozenWhileRunningProperties); row B
// replays the exact patch the production Stop writer lands
// (plan_engine.go::writeTaskStoppedByPerson — the repo's established
// concurrent-Stop convention, cf. task_executor_stop_toctou_test.go); row C
// replays the store write update_task performs on an accepted done
// (persistUpdate: status done + completed_at, reached through
// WriteTaskReconciled) — the real tool refuses an out-of-band done on a
// criteria task BY DESIGN ("this task has acceptance criteria"), so the
// accepted patch is the only faithful build of the scenario.
package agent

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// u1lScheduledRunHeldAtGate starts a recurring Calendar task's scheduled run
// and holds it at the worker's first model call, with the notification hook
// recording. Everything on the hook from here on is a task outcome producer.
func u1lScheduledRunHeldAtGate(t *testing.T) (*AgentLoop, *task.Task, *t2EventLog, chan struct{}) {
	t.Helper()
	release := make(chan struct{})
	worker := newClaimingWorker(turnClaimMet("the scheduled work is verified"))
	al := newNativeTaskCompletionTestLoop(t, &t2GateProvider{LLMProvider: worker, release: release})
	tk := newCompletionContractTask(t, al, "native-agent", "already-terminal U1L-02 task")
	t2AttachRecurringTrigger(t, al, tk.ID)

	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)

	// The Calendar fire shape, exactly as the scheduler drives it: the reset
	// that clears the awaiting-occurrence park, then the real triggered
	// dispatch (the T-37 trigger-edited row's own fixture steps).
	_, err := al.taskStore.SpawnReset(tk.ID)
	require.NoError(t, err, "fixture: the scheduler's re-fire reset")
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	return al, tk, log, release
}

// u1lWaitScheduledRunInFlight holds until the Calendar run is genuinely in
// flight: its run record is open AND its dispatch origin is captured with the
// scheduled + recurring class (capture follows openRun in the same goroutine,
// so the other writer below cannot race it). Returns the really opened run id
// and the captured origin, so the outcome's target can be asserted against
// what the run actually launched with.
func u1lWaitScheduledRunInFlight(t *testing.T, al *AgentLoop, taskID string) (string, taskDispatchOrigin) {
	t.Helper()
	var (
		runID  string
		origin taskDispatchOrigin
	)
	require.Eventually(t, func() bool {
		runs, err := al.taskStore.ListRuns(taskID)
		if err != nil || len(runs) != 1 || !runs[0].IsOpen() {
			return false
		}
		te := al.taskExecutor
		te.origins.mu.Lock()
		o, captured := te.origins.m[taskID]
		te.origins.mu.Unlock()
		if !captured || o.kind != task.RunKindScheduled || o.trigger != task.TriggerRecurring || o.runID == "" {
			return false
		}
		runID = runs[0].RunID
		origin = o
		return true
	}, 15*time.Second, 10*time.Millisecond,
		"fixture: the Calendar run is in flight with its origin captured")
	require.Equal(t, runID, origin.runID,
		"fixture truth: the captured origin carries the really opened run id")
	return runID, origin
}

// u1lWaitRunClosed polls until the run record is closed: the close path has
// executed (closeRun is inside the already-terminal branch, before and after
// the fix alike), so the branch's publication decision is final and the
// outcome count below is asserted against a settled run.
func u1lWaitRunClosed(t *testing.T, al *AgentLoop, taskID string) {
	t.Helper()
	require.Eventually(t, func() bool {
		runs, err := al.taskStore.ListRuns(taskID)
		return err == nil && len(runs) == 1 && !runs[0].IsOpen()
	}, 30*time.Second, 20*time.Millisecond,
		"fixture: the run's close path executed (the run record is closed)")
}

// u1lWaitOutcome polls until at least want outcome-kind events are on the
// hook, with the failure message naming the defect the red run must show.
func u1lWaitOutcome(t *testing.T, log *t2EventLog, want int) []TaskNotificationEvent {
	t.Helper()
	var out []TaskNotificationEvent
	require.Eventually(t, func() bool {
		out = log.outcomes()
		return len(out) >= want
	}, 15*time.Second, 10*time.Millisecond,
		"U1L-02 oracle: the run close path must publish the outcome of the status actually written when it finds the task already terminal without a CancelReason — observed fewer than expected (0 outcomes where exactly 1 is expected is the defect)")
	return out
}

// u1lWriteStopByPerson replays, through the real store, the exact patch the
// production writer of a person's Stop outcome lands
// (plan_engine.go::writeTaskStoppedByPerson): failed + CancelReason
// stopped_by_user + the marker result + a completion time.
func u1lWriteStopByPerson(t *testing.T, al *AgentLoop, taskID string) {
	t.Helper()
	failed := task.StatusFailed
	cancelReason := task.CancelReasonStoppedByUser
	result := fmt.Sprintf("%s Cancelled by tester via Stop.", memberCancelReasonMarker)
	now := time.Now().UTC().Format(time.RFC3339)
	unlock := task.LockTaskWriteOrder(taskID)
	defer unlock()
	_, err := al.taskStore.Update(taskID, task.Patch{
		Status: &failed, CancelReason: &cancelReason, Result: &result, CompletedAt: &now,
	})
	require.NoError(t, err, "fixture: the person's Stop outcome is written")
}

// u1lWriteDoneLikeUpdateTask performs the store write the update_task tool
// performs on an ACCEPTED done: WriteTaskReconciled
// (pkg/tools/task_write_reconcile.go) → store.Update with the patch
// persistUpdate builds for done — the status, the result and a completion
// time — under the same LockTaskWriteOrder hold. The real tool refuses an
// out-of-band done on a criteria task by design, so the accepted patch is
// replayed at the store seam (row A uses the real tool).
func u1lWriteDoneLikeUpdateTask(t *testing.T, al *AgentLoop, taskID, result string) {
	t.Helper()
	done := task.StatusDone
	now := time.Now().UTC().Format(time.RFC3339)
	unlock := task.LockTaskWriteOrder(taskID)
	defer unlock()
	updated, err := al.taskStore.Update(taskID, task.Patch{
		Status: &done, Result: &result, CompletedAt: &now,
	})
	require.NoError(t, err, "fixture: the other writer's done status is written")
	require.Equal(t, task.StatusDone, updated.Status, "fixture truth: the task record is done")
}

// TestTaskOutcomeAlreadyTerminal_OtherWriterFailedDuringRun_OneScheduleFailed_U1L02 —
// the U1L-02 repro: an update_task "failed" write from another chat lands
// while the Calendar run is in flight. The run's close path finds the task
// already terminal with NO CancelReason and publishes exactly ONE
// schedule_failed — the outcome of the status actually written, classified by
// the run's own dispatch origin — carrying the run's target. The tool itself
// publishes nothing, so the count stays exactly one.
func TestTaskOutcomeAlreadyTerminal_OtherWriterFailedDuringRun_OneScheduleFailed_U1L02(t *testing.T) {
	al, tk, log, release := u1lScheduledRunHeldAtGate(t)
	runID, origin := u1lWaitScheduledRunInFlight(t, al, tk.ID)

	// The defect's writer, unmodified: the REAL update_task tool, called as
	// an agent in another chat calls it — the task's assignee agent id, no
	// running-task id of this task, no turn provenance.
	const rawResult = "update_task writer: marking this failed from another chat"
	res := tools.NewTaskUpdateTool(al.taskStore).Execute(
		tools.WithAgentID(context.Background(), tk.AgentID),
		map[string]any{"task_id": tk.ID, "status": "failed", "result": rawResult},
	)
	require.False(t, res.IsError, "fixture: the out-of-band failed write is accepted: %s", res.ForLLM)
	stored, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, stored.Status, "fixture truth: the task record is failed")
	require.Empty(t, stored.CancelReason, "fixture truth: the write carries no CancelReason")

	// Oracle rule 3, held live: the tool wrote the status and the run is
	// still held, so anything on the hook now could only have come from the
	// writer — and the writer publishes nothing.
	require.Empty(t, log.snapshot(), "oracle rule 3: the other writer publishes nothing")

	close(release)
	u1lWaitRunClosed(t, al, tk.ID)

	outcomes := u1lWaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1,
		"oracle rule 1: exactly one outcome for the written failed status — 0 outcomes where 1 is expected is the defect")
	require.Equal(t, generated.NotificationKindScheduleFailed, outcomes[0].Kind,
		"oracle rule 1: the run's own dispatch origin (scheduled + recurring) classifies the failed write as schedule_failed")

	// The run's target (§8.1 rule 4: run_id when a run record exists).
	require.Equal(t, tk.ID, outcomes[0].TaskID)
	require.Equal(t, runID, outcomes[0].RunID, "the target carries the really opened run id")
	require.Equal(t, tk.Title, outcomes[0].TaskTitle)
	require.Equal(t, tk.WorkspaceID, outcomes[0].WorkspaceID)
	require.Equal(t, tk.AgentID, outcomes[0].AgentID)
	require.Equal(t, origin.sessionID, outcomes[0].SessionID)
	require.Empty(t, outcomes[0].PlanID, "the task belongs to no plan")

	// The cause is the neutral cause sentence, never the writer's raw text
	// (TaskNotificationEvent's contract for a failed outcome).
	require.NotEmpty(t, outcomes[0].Cause, "a failed outcome carries its neutral cause sentence")
	require.NotEqual(t, rawResult, outcomes[0].Cause, "the cause is never the task's raw result text")

	// Settled: the count stays exactly 1 — nothing else notifies, ever.
	require.Never(t, func() bool { return len(log.outcomes()) > 1 },
		2*time.Second, 20*time.Millisecond,
		"oracle rule 3: no second outcome — the written status was published once and nothing else notifies")
}

// TestTaskOutcomeAlreadyTerminal_PersonStopDuringRun_NoOutcome_U1L02 — the
// Stop half of the oracle: a person's Stop (CancelReason set) landing while
// the Calendar run is in flight gives NO notice when the run returns — zero
// events of any kind on the hook.
func TestTaskOutcomeAlreadyTerminal_PersonStopDuringRun_NoOutcome_U1L02(t *testing.T) {
	al, tk, log, release := u1lScheduledRunHeldAtGate(t)
	u1lWaitScheduledRunInFlight(t, al, tk.ID)

	u1lWriteStopByPerson(t, al, tk.ID)
	stored, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, stored.Status,
		"fixture truth: the Stop outcome is failed")
	require.Equal(t, task.CancelReasonStoppedByUser, stored.CancelReason,
		"fixture truth: the Stop outcome carries its CancelReason")

	close(release)
	u1lWaitRunClosed(t, al, tk.ID)

	// Settled and silent: the close path ran; nothing may reach the hook —
	// not while it ran, and not in the quiet window after it.
	require.Never(t, func() bool { return len(log.snapshot()) > 0 },
		2*time.Second, 20*time.Millisecond,
		"oracle rule 2: a run the user stopped (CancelReason set) publishes nothing — zero events of any kind")
	require.Empty(t, log.snapshot(),
		"oracle rule 2: the hook recorded nothing for a stopped run")
}

// TestTaskOutcomeAlreadyTerminal_OtherWriterDoneDuringRun_OneScheduleFinished_U1L02 —
// the done half: a done write from another writer while the Calendar run is
// in flight gives exactly ONE schedule_finished when the run returns — the
// finished kind of the status actually written, by the run's own dispatch
// origin. The other writer is the store write update_task performs on an
// accepted done; the real tool refuses an out-of-band done on a criteria
// task BY DESIGN (see the file header), so the accepted patch is replayed at
// the store seam.
func TestTaskOutcomeAlreadyTerminal_OtherWriterDoneDuringRun_OneScheduleFinished_U1L02(t *testing.T) {
	al, tk, log, release := u1lScheduledRunHeldAtGate(t)
	runID, origin := u1lWaitScheduledRunInFlight(t, al, tk.ID)

	const rawResult = "another writer marked this done out of band"
	u1lWriteDoneLikeUpdateTask(t, al, tk.ID, rawResult)
	require.Empty(t, log.snapshot(),
		"oracle rule 3: the other writer publishes nothing")

	close(release)
	u1lWaitRunClosed(t, al, tk.ID)

	outcomes := u1lWaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1,
		"oracle rule 1: exactly one outcome for the written done — 0 outcomes where 1 is expected is the defect")
	require.Equal(t, generated.NotificationKindScheduleFinished, outcomes[0].Kind,
		"oracle rule 1: the run's own dispatch origin classifies the done write as schedule_finished")

	// The run's target.
	require.Equal(t, tk.ID, outcomes[0].TaskID)
	require.Equal(t, runID, outcomes[0].RunID, "the target carries the really opened run id")
	require.Equal(t, tk.Title, outcomes[0].TaskTitle)
	require.Equal(t, tk.WorkspaceID, outcomes[0].WorkspaceID)
	require.Equal(t, tk.AgentID, outcomes[0].AgentID)
	require.Equal(t, origin.sessionID, outcomes[0].SessionID)
	require.Empty(t, outcomes[0].PlanID, "the task belongs to no plan")
	require.Empty(t, outcomes[0].Cause, "a finished outcome carries no failure cause")

	// Settled: the count stays exactly 1.
	require.Never(t, func() bool { return len(log.outcomes()) > 1 },
		2*time.Second, 20*time.Millisecond,
		"oracle rule 3: no second outcome — nothing else notifies")
}

// u1lDriveLosingCompletion drives the run's own final completion write with
// the run's stale in_progress expectation while the disk already holds the
// other writer's terminal outcome — the CAS conflicts, the write loses, and
// completeTaskWithResult takes its ErrStatusConflict branch. The nil run
// mirrors the T-37 duplicate-suppression row's direct call; the origin under
// which the branch publishes belongs to the genuinely in-flight run (held at
// the gate), which is what the outcome's target asserts against.
func u1lDriveLosingCompletion(t *testing.T, al *AgentLoop, tk *task.Task) bool {
	t.Helper()
	stored, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "fixture: read the task the other writer ended")
	require.True(t, task.IsTerminal(stored.Status),
		"fixture truth: the other writer's terminal status is on disk before the run's completion write")
	applied := al.taskExecutor.completeTaskWithResult(
		stored, stored.SessionID, task.StatusInProgress, true, "the losing completion work is verified", nil)
	require.False(t, applied,
		"the run's final completion write really lost the race — the status conflict must drop it, never overwrite the other writer's outcome")
	return applied
}

// TestTaskOutcomeAlreadyTerminal_JudgeWriteLosesToOneWriter_OneScheduleFailed_U1L02 —
// CA addendum 21:40Z: the run's final completion write loses to another
// writer's terminal write (here, the REAL update_task tool writing failed
// while the Calendar run is in flight). The conflict branch closes the run
// with the other writer's outcome and must publish exactly ONE
// schedule_failed — the status actually written, classified by the run's own
// dispatch origin — carrying the run's target; the origin is consumed, so
// the released run's own close must not publish a second notice.
func TestTaskOutcomeAlreadyTerminal_JudgeWriteLosesToOneWriter_OneScheduleFailed_U1L02(t *testing.T) {
	al, tk, log, release := u1lScheduledRunHeldAtGate(t)
	runID, origin := u1lWaitScheduledRunInFlight(t, al, tk.ID)

	// The other writer wins the race: the defect's real update_task tool
	// writes failed while the run is held at its first model call.
	const rawResult = "update_task writer: failed before the run's completion write"
	res := tools.NewTaskUpdateTool(al.taskStore).Execute(
		tools.WithAgentID(context.Background(), tk.AgentID),
		map[string]any{"task_id": tk.ID, "status": "failed", "result": rawResult},
	)
	require.False(t, res.IsError, "fixture: the out-of-band failed write is accepted: %s", res.ForLLM)
	require.Empty(t, log.snapshot(),
		"oracle rule 3: the other writer publishes nothing")

	// The run's own final completion write — stale in_progress expectation —
	// loses to the written terminal status.
	u1lDriveLosingCompletion(t, al, tk)

	outcomes := u1lWaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1,
		"judge-conflict oracle: exactly one outcome for the authoritative written status — 0 outcomes where 1 is expected is the defect")
	require.Equal(t, generated.NotificationKindScheduleFailed, outcomes[0].Kind,
		"judge-conflict oracle: the published notice carries the status actually written (failed), classified by the run's own dispatch origin")

	// The run's target.
	require.Equal(t, tk.ID, outcomes[0].TaskID)
	require.Equal(t, runID, outcomes[0].RunID, "the target carries the really opened run id")
	require.Equal(t, tk.Title, outcomes[0].TaskTitle)
	require.Equal(t, tk.WorkspaceID, outcomes[0].WorkspaceID)
	require.Equal(t, tk.AgentID, outcomes[0].AgentID)
	require.Equal(t, origin.sessionID, outcomes[0].SessionID)
	require.Empty(t, outcomes[0].PlanID, "the task belongs to no plan")
	require.NotEmpty(t, outcomes[0].Cause, "a failed outcome carries its neutral cause sentence")
	require.NotEqual(t, rawResult, outcomes[0].Cause, "the cause is never the task's raw result text")

	// The origin is used up: the released run's own close (the
	// already-terminal branch) must not publish a second notice.
	close(release)
	u1lWaitRunClosed(t, al, tk.ID)
	require.Len(t, log.outcomes(), 1,
		"judge-conflict oracle: the consumed origin keeps the run's own close silent — the count stays exactly 1 after the run ends")
	require.Never(t, func() bool { return len(log.outcomes()) > 1 },
		2*time.Second, 20*time.Millisecond,
		"judge-conflict oracle: no second outcome from any path")
}

// TestTaskOutcomeAlreadyTerminal_JudgeWriteLosesToStop_NoOutcome_U1L02 — the
// Stop half of the same race: the other writer is a person's Stop
// (CancelReason set) and the run's completion write loses to it. The
// conflict branch closes with the Stop outcome and publishes nothing — zero
// events of any kind, including after the released run's own close.
func TestTaskOutcomeAlreadyTerminal_JudgeWriteLosesToStop_NoOutcome_U1L02(t *testing.T) {
	al, tk, log, release := u1lScheduledRunHeldAtGate(t)
	u1lWaitScheduledRunInFlight(t, al, tk.ID)

	u1lWriteStopByPerson(t, al, tk.ID)
	stored, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.CancelReasonStoppedByUser, stored.CancelReason,
		"fixture truth: the Stop outcome carries its CancelReason")
	require.Empty(t, log.snapshot(),
		"the Stop writer publishes nothing")

	// The run's completion write loses to the Stop — dropped, not applied.
	u1lDriveLosingCompletion(t, al, tk)

	// Silence through the conflict branch, the released run's own close, and
	// a settle window.
	close(release)
	u1lWaitRunClosed(t, al, tk.ID)
	require.Never(t, func() bool { return len(log.snapshot()) > 0 },
		2*time.Second, 20*time.Millisecond,
		"judge-conflict oracle: a Stop's CancelReason publishes nothing — zero events of any kind")
	require.Empty(t, log.snapshot(),
		"judge-conflict oracle: the hook recorded nothing for a race lost to a Stop")
}
