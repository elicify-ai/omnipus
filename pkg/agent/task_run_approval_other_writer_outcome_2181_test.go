package agent

// #2181 Q-M1 B (CA ruling #cross-team 1583610921719308432, 22:24Z): the
// approval-wait already-terminal close must follow T-37 (U1L-02). The
// run-loop's own already-terminal close settles the run AND publishes the
// other writer's outcome once
// (task_run_loop.go::settleRunEndedByAnotherWriter + the
// publishOtherWriterOutcome call beside it, the "// T-37, U1L-02" line); the
// #2181 approval-wait path (task_run_approval_wait.go::afterApprovalHold,
// the settleRunEndedByAnotherWriter call at its terminal branch) settles
// WITHOUT the publish — the CA ruled the fix moves the publish into the
// helper. These tests pin the ruled behaviour on the approval-wait path,
// written BEFORE any product change (RED first; the developer's fix makes
// the red row green without touching this file).
//
// Oracle (never the code): the T-37 frozen oracle, restated for this path —
//   1. the approval-wait close finds the task already terminal, CancelReason
//      NOT set (another writer, e.g. a done write with a result): it settles
//      the run AND publishes ONCE the outcome of the status actually
//      written, classified by the run's own captured dispatch origin — here
//      a direct ExecuteTask dispatch (scheduled kind, manual trigger, not a
//      Calendar run), so a done write is ONE task_finished;
//   2. the other writer was a person's Stop (CancelReason stopped_by_user,
//      the production stop-writer patch, replayed through the real store as
//      u1lWriteStopByPerson does): NOTHING is published — zero outcomes of
//      any kind;
//   3. no double notice: the other writer itself publishes nothing, and the
//      published count stays exactly what rule 1/2 says.
//
// Expected on c423f884e7 (the release merge, BEFORE the fix): row 1 is RED —
// the approval-wait path publishes nothing, so exactly 0 outcomes arrive
// where exactly 1 is ruled; row 2 is GREEN — the path publishes nothing at
// all today, and must stay silent under the fix (the CancelReason veto).
// The red row's failure message names that defect.
//
// Fixtures: the #2181 approval-hold family
// (task_run_approval_moved_2181_test.go — startHeldTaskRun holds a real run
// at a waiting approval card; requireRunStandsDown frees the slot, requires
// the record closed and no further turn; TaskEndedDoneDuringHold is row 1's
// own writer shape), observed the T-37 way (task_outcome_already_terminal_
// test.go — the gateway's real notification hook seam on t2EventLog,
// u1lWaitOutcome's defect-naming wait, u1lWriteStopByPerson's stop-writer
// replay, the settled require.Never windows).

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// approvalHoldOrigin2181 returns the dispatch origin the held run captured
// at its entry (the U1L-02 pattern: read under the executor's own lock), so
// the ruled outcome's classification and target assert against what the run
// really launched with — and so the fixture proves an origin EXISTS for the
// publish the fixed path must make (no origin would publish nothing and the
// row could never go green).
func approvalHoldOrigin2181(t *testing.T, al *AgentLoop, taskID string) taskDispatchOrigin {
	t.Helper()
	var origin taskDispatchOrigin
	te := al.taskExecutor
	require.Eventually(t, func() bool {
		te.origins.mu.Lock()
		o, captured := te.origins.m[taskID]
		te.origins.mu.Unlock()
		if !captured || o.runID == "" {
			return false
		}
		origin = o
		return true
	}, 15*time.Second, 10*time.Millisecond,
		"fixture: the held run captured its dispatch origin at entry (with its run id)")
	runs, err := al.taskStore.ListRuns(taskID)
	require.NoError(t, err)
	require.Len(t, runs, 1, "fixture: the one run record for the one run")
	require.Equal(t, runs[0].RunID, origin.runID,
		"fixture truth: the captured origin carries the really opened run id")
	require.False(t, origin.calendar(),
		"fixture truth: a direct ExecuteTask dispatch is not a Calendar run, so the ruled done outcome classifies as task_finished")
	return origin
}

// TestTaskRunApprovalHold2181_OtherWriterDoneDuringHold_PublishesOneOutcome —
// ruled row 1: a NON-Stop writer ends the held task Done, with a result,
// while the approval waits; the approval-wait close settles the run AND
// publishes exactly ONE outcome — the done the status actually written,
// classified by the run's own dispatch origin. RED on c423f884e7: the path
// publishes nothing, so 0 outcomes arrive where exactly 1 is ruled.
func TestTaskRunApprovalHold2181_OtherWriterDoneDuringHold_PublishesOneOutcome(t *testing.T) {
	al, worker, tk := startHeldTaskRun(t)
	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)

	// Fixture truth: the held run has its origin, with the run's target.
	origin := approvalHoldOrigin2181(t, al, tk.ID)

	// The other writer, exactly TaskEndedDoneDuringHold's shape: a plain
	// store write of Done + a result, while the hold is engaged. No
	// CancelReason — not a Stop.
	done := task.StatusDone
	const otherResult = "finished by another writer while the approval waited"
	result := otherResult
	_, err := al.taskStore.Update(tk.ID, task.Patch{Status: &done, Result: &result})
	require.NoError(t, err, "another writer ends the task Done, with its result, while the approval waits")
	stored, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusDone, stored.Status, "fixture truth: the task record is done")
	require.Empty(t, stored.CancelReason, "fixture truth: the other writer's write carries no CancelReason")

	// Oracle rule 3, held live: the writer wrote the status while the run is
	// still held, so anything on the hook now could only have come from the
	// writer — and the writer publishes nothing.
	require.Empty(t, log.outcomes(), "oracle rule 3: the other writer publishes nothing")

	// The hold exits on the terminal task; the run stands down (slot freed,
	// record closed with the task's own status, no further turn).
	run := requireRunStandsDown(t, al, worker, tk.ID)
	require.Equal(t, task.StatusDone, run.Status,
		"fixture truth: the run closes with the task's own status (the settled part the path already does)")

	// The ruled publication: exactly ONE outcome — RED on c423f884e7 (0
	// arrive; u1lWaitOutcome's failure message names the defect).
	outcomes := u1lWaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1,
		"oracle rule 1: exactly one outcome for the written done on the approval-wait close — 0 outcomes where 1 is expected is the defect")
	require.Equal(t, generated.NotificationKindTaskFinished, outcomes[0].Kind,
		"oracle rule 1: the run's own dispatch origin (scheduled kind, manual trigger, not Calendar) classifies the done write as task_finished")

	// The run's target (§8.1 rule 4: run_id when a run record exists).
	require.Equal(t, tk.ID, outcomes[0].TaskID)
	require.Equal(t, origin.runID, outcomes[0].RunID, "the target carries the really opened run id")
	require.Equal(t, tk.Title, outcomes[0].TaskTitle)
	require.Equal(t, tk.WorkspaceID, outcomes[0].WorkspaceID)
	require.Equal(t, tk.AgentID, outcomes[0].AgentID)
	require.Equal(t, origin.sessionID, outcomes[0].SessionID)
	require.Empty(t, outcomes[0].PlanID, "the task belongs to no plan")
	require.Empty(t, outcomes[0].Cause, "a finished outcome carries no failure cause")

	// Settled: the count stays exactly 1 — nothing else notifies, ever.
	require.Never(t, func() bool { return len(log.outcomes()) > 1 },
		2*time.Second, 20*time.Millisecond,
		"oracle rule 3: no second outcome — the written status was published once and nothing else notifies")
}

// TestTaskRunApprovalHold2181_PersonStopDuringHold_PublishesNoOutcome —
// ruled row 2: a PERSON's Stop ends the held task while the approval waits
// (the production stop-writer patch, replayed through the real store); the
// approval-wait close settles the run and publishes NOTHING — zero outcomes
// of any kind. GREEN on c423f884e7, and must stay green under the fix: the
// CancelReason veto keeps a Stop silent.
func TestTaskRunApprovalHold2181_PersonStopDuringHold_PublishesNoOutcome(t *testing.T) {
	al, worker, tk := startHeldTaskRun(t)
	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)

	// The person's Stop lands during the hold, through the real store, as
	// the production stop writer writes it (u1lWriteStopByPerson's replay).
	u1lWriteStopByPerson(t, al, tk.ID)
	stored, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, stored.Status,
		"fixture truth: the Stop outcome is failed")
	require.Equal(t, task.CancelReasonStoppedByUser, stored.CancelReason,
		"fixture truth: the Stop outcome carries its CancelReason")
	require.Empty(t, log.outcomes(),
		"the Stop writer publishes nothing")

	// The hold exits on the terminal task; the run stands down.
	run := requireRunStandsDown(t, al, worker, tk.ID)
	require.Equal(t, task.StatusFailed, run.Status,
		"fixture truth: the run closes with the Stop's own status")

	// Settled and silent: the close path ran; nothing may reach the hook —
	// zero outcomes of any kind, and nothing at all published since the hook
	// was attached (the capture's own task_started precedes the attach, so
	// the snapshot starts empty and must stay empty).
	require.Never(t, func() bool { return len(log.outcomes()) > 0 },
		2*time.Second, 20*time.Millisecond,
		"oracle rule 2: a run the user stopped (CancelReason set) publishes nothing — zero outcomes of any kind on the approval-wait close")
	require.Empty(t, log.snapshot(),
		"oracle rule 2: the hook recorded nothing at all for a held run the person stopped")
}
