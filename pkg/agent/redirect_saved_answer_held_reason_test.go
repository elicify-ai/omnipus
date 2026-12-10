// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// reRequireSavedAnswer checks the canonical session transcript, not streamed
// tokens. HO-1/HO-3, US-1 acceptance 1/2 and FR-008 require the instruction to
// be answered in this same chat, including after reload. The exact text is
// existing provider input reAnsweringTurnAnswer, never observed product output.
// Other entries (Stop notices and the goal outcome) are not extra answers.
func reRequireSavedAnswer(t *testing.T, run reRedirectRun) {
	t.Helper()
	entries, err := run.al.GetSessionStore().ReadTranscript(run.sid)
	require.NoError(t, err, "X3: read the run chat's persisted transcript after the redirect ended")
	saved := []string{}
	for _, entry := range entries {
		if entry.Role == "assistant" && entry.Content == reAnsweringTurnAnswer {
			saved = append(saved, entry.Content)
		}
	}
	require.Equal(t, []string{reAnsweringTurnAnswer}, saved,
		"X3 / HO-1 / HO-3 / US-1 / FR-008: exactly one assistant answer is saved in this chat for reload, not merely streamed")
}

// Q1 A explicitly requires endTaskWithoutAttempt with the HELD reason. This
// focused boundary case supplies a real held mark through the real mark/hold/
// hand-off methods, then runs the real ending with real task and goal stores.
// InterruptedTaskResult is a valid, distinct Stop reason (a one-time fire's
// gateway interruption); here it is an INPUT captured before the answer, not
// an expected value learned by running the method being tested. The oracle is
// identity with that input, independent of how any fallback is implemented.
//
// This does not claim that a public person's redirect produces a gateway-stop
// interruption. Public task/scheduled redirect reachability is covered by the
// existing RedirectEnd cases. This case isolates the held-vs-recomputed gap.
func TestRedirectHeldReason_AnswerEndingKeepsTheOriginalStopReason(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	worker := newREWorker(0)
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused in the held-reason ending"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	meta, err := al.GetSessionStore().NewScheduledSession(tk.AgentID)
	require.NoError(t, err, "arrange: create the real run chat for the ending-boundary input")
	inProgress := task.StatusInProgress
	tk, err = al.taskStore.Update(tk.ID, task.Patch{Status: &inProgress, SessionID: &meta.ID})
	require.NoError(t, err, "arrange: the task supplied to the ending is in progress")
	roundBefore := taskGoalRecordOf(t, tk.ID).Round

	heldReason := InterruptedTaskResult
	te := al.taskExecutor
	require.NotEqual(t, heldReason, te.stoppedTurnReason(tk.ID, meta.ID, context.Canceled),
		"X2b fixture guard: the captured Stop reason differs from what a fresh cancellation would recompute")
	id := te.markRedirectStop(meta.ID)
	t.Cleanup(func() { te.endRedirectStop(meta.ID, id) })
	require.True(t, te.holdForRedirect(meta.ID, tk.ID, heldReason),
		"arrange: the original Stop's reason was captured by its real redirect mark")
	const generation = 1 // one answering generation; no boundary arithmetic under test
	te.holdRedirectAnswer(meta.ID, generation, id)
	mark := te.takeRedirectAnswer(meta.ID, generation)
	require.NotNil(t, mark, "arrange: the real answering hand-off carries the held mark")
	te.redirectRevived(meta.ID, id)

	te.endAfterRedirectAnswer(tk, meta.ID, reAnsweringTurnAnswer, nil, "", nil, &taskRunState{turns: 1}, mark)

	ended, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "read the task after the real redirect ending")
	require.Equal(t, heldReason, ended.Result,
		"X2b / Q1 A: the ending uses the original held Stop reason exactly, never a recomputed cancellation reason")
	require.Equal(t, control.Status, ended.Status, "Q1 A: the same status as a real plain Stop")
	require.Equal(t, control.AttemptCount, ended.AttemptCount, "Q1 A: no try is used, as with a plain Stop")
	require.Equal(t, roundBefore, taskGoalRecordOf(t, tk.ID).Round, "Q1 A: the held-reason ending uses no goal round")
	require.Zero(t, judge.callCount(), "Q1 A: the held-reason ending calls no Judge")
	require.Zero(t, worker.callCount(), "boundary guard: this ending does not dispatch a new model turn")
}
