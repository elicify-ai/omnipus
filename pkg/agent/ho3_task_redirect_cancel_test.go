// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// A redirect's one answering turn can itself end cancelled (L4 / #2043). The
// Chief Architect ruled on all three ways this can happen, so these three
// tests have one independent source: decisions/2026-12-06-ca-l4-redirect-ends-
// task-goal.md, section "MC oracle (CA, 7 Dec 2026, 10:28Z)":
//
//	Ruling: A. Each accepted action keeps its own spec meaning; nothing new is invented.
//	- A later accepted Stop: an ordinary stopped turn (FR-036), and the task ends as a Stop ends it: no try used, no judge round, no restart.
//	- A later accepted redirect: US-1 applies again, so exactly one new answering turn, then the Q1 A ending.
//	- No later accepted action: the cancellation code alone changes nothing; the task ends with the original held-Stop ending (Q1 A).
//
// Q1 A is the same file's line 11: "After that turn the task ends exactly as a
// Stop ends it (same status, same stop reason, no try used, no judge round, no
// restart)". Spec #1931 (00a3b7086) US-1 acceptance 2 ("a scheduled, task or
// verifier chat ... the same happens": the turn stops and exactly one new turn
// answers) and FR-008 ("run exactly one new turn with it") own the answering
// turn; FR-036's last sentence owns the later Stop ("A Stop that lands after
// the new turn has started is case 1 (FR-028 path) or an ordinary stopped turn
// (web path)"). HO-3 is "HO-1 in a scheduled chat and a task chat".
//
// Same boundary as the other HO-3 tests: only the model edge is fake; the task
// executor, the redirect admission, StopSession, the lifecycle, session, task
// and goal stores and the task-ending paths are the real ones. The ending
// oracle is a real plain Stop (ho3PlainStopEndingControl), never a constant
// read off the implementation.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// ho3SecondRedirectInstruction is the person's second instruction in C2. It
// differs from ho3RedirectInstruction and carries no task-prompt text
// (ho3TaskPromptProbe), so the model's latest real user message identifies
// which of the two redirects an answering call belongs to.
const ho3SecondRedirectInstruction = "HO3 second redirect: forget the first answer and instead name the one supplier with the lowest price"

// ho3LatestRealUserMessage is the latest user message of a model call that is
// not the runtime's "## Current Time" tail (the filter T1 and the failed-
// answer test use), trimmed; false when the call carries none.
func ho3LatestRealUserMessage(msgs []providers.Message) (string, bool) {
	latest, found := "", false
	for _, m := range msgs {
		if m.Role == "user" && !strings.HasPrefix(strings.TrimSpace(m.Content), "## Current Time") {
			latest, found = strings.TrimSpace(m.Content), true
		}
	}
	return latest, found
}

// ho3TurnStartCalls counts the worker calls that START a turn: those whose
// latest conversation message is not a tool result. A turn that claims also
// makes a closing call after its tool result; that call belongs to the same
// turn, so a count of turns does not depend on how many calls a turn takes.
func ho3TurnStartCalls(w *ho3Worker) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, msgs := range w.snapshots {
		if lastConversationMessageForFixture(msgs).Role != "tool" {
			n++
		}
	}
	return n
}

// ho3WaitRedirectMarkGone waits until the first redirect's revive is complete:
// RedirectSteeredSession's revive drops the session's redirect mark
// (task_redirect_stop.go::redirectRevived) only after it dispatched the
// answering turn, so the answering call can arrive a moment before the mark
// is gone. A later Stop or redirect sent in that moment would meet the first
// redirect's mark, not its own. This is only an ordering barrier for the
// arrangement; no assertion about the product is read from the registry. The
// key is the production key: the loop's own task executor and the session.
func ho3WaitRedirectMarkGone(t *testing.T, te *TaskExecutor, sessionID string) {
	t.Helper()
	key := redirectStopKey{te: te, sessionID: sessionID}
	require.Eventually(t, func() bool {
		redirectStopsMu.Lock()
		defer redirectStopsMu.Unlock()
		_, present := redirectStops[key]
		return !present
	}, 10*time.Second, 5*time.Millisecond,
		"arrange: the first redirect's revive finished (its hold on the session is dropped) before the later action")
}

// ho3FailureRowCount counts the executor's failed-turn rows in a run session's
// chat: the "Task execution failed: ..." entries that
// task_run_loop.go::appendRunErrorTranscript writes (it also flips the session
// to failed). A stopped turn is not a failed turn, so a Stop must leave none.
func ho3FailureRowCount(t *testing.T, al *AgentLoop, sid string) int {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "read the run session's transcript")
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(strings.TrimSpace(e.Content), "Task execution failed") {
			n++
		}
	}
	return n
}

// ho3PlainStopFailureRows runs the same real plain Stop as
// ho3PlainStopEndingControl and returns how many failed-turn rows the stopped
// run's chat ended with. What a Stop shows comes from this real Stop, not from
// a constant: the redirect cases must show the same after their cancelled
// answering turn ("ends as a Stop ends it"; "an ordinary stopped turn").
func ho3PlainStopFailureRows(t *testing.T) int {
	t.Helper()
	worker := newHO3Worker()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judgeInst.Provider = &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	tk := newRunLoopTask(t, al, nil)
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil),
		"arrange: the failure-row control run starts")
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "arrange: read the running control task")
	require.NotEmpty(t, running.SessionID, "arrange: the control run bound its session")
	_, stopErr := al.StopSession(context.Background(), StopRequest{
		SessionID: running.SessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID},
	})
	require.NoError(t, stopErr, "arrange: the plain Stop is accepted")
	waitExecutorRunsDone(t, al.taskExecutor)
	return ho3FailureRowCount(t, al, running.SessionID)
}

// C1 — CA MC oracle, first bullet: a LATER accepted Stop on the redirect's
// answering turn is an ordinary stopped turn (FR-036) and the task ends as a
// Stop ends it: same status, same stop reason, no try used, no Judge round, no
// restart, and no failed-turn row in the chat. The answering call is held
// inside the model until the person's real StopSession cancels it.
// RE-AIMED (CA #cross-team 21 Dec 18:04Z; MAJ-003 kept: a person's Stop
// keeps the paired goal record ACTIVE — a stop is not an adjudication,
// plan_engine's goal-record settlement): the one-goal-outcome-line pin
// became the goal-record-stays-active pin (no goal outcome line for a
// person's Stop).
func TestHO3_CancelledRedirectAnswer_ALaterStopEndsAsThePlainStopControl(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	controlFailureRows := ho3PlainStopFailureRows(t)
	worker := newHO3Worker().holdContinuationFrom(2) // the answering call stays inside the model until a Stop cancels it
	defer worker.letContinueRun()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused after a later Stop of the answering turn"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round // before execution or redirect can spend a goal try

	sid := ho3StartRedirectedTask(t, al, worker, tk)
	answer := worker.awaitCall(t, 2, 20*time.Second) // original task call + the redirect's one answering call (FR-008)
	instruction, found := ho3LatestRealUserMessage(answer)
	require.True(t, found, "fixture guard: the answering call has a real user message")
	require.Equal(t, ho3RedirectInstruction, instruction,
		"HO-3 / FR-008: the held answering call is for the person's redirect instruction")
	ho3WaitRedirectMarkGone(t, al.taskExecutor, sid)

	res, err := al.StopSession(context.Background(), StopRequest{
		SessionID: sid,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID},
	})
	require.NoError(t, err, "CA MC A (C1): the later Stop is accepted")
	require.NoError(t, res.RootErr, "CA MC A (C1): the later Stop reaches the answering turn")
	require.NotEmpty(t, res.Report.Reached, "CA MC A (C1): the later Stop stamped the answering turn's session")

	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	require.Equal(t, 2, worker.callCount(),
		"CA MC A (C1): original task call + the one cancelled answering call; no restart, no further call after the Stop")
	require.Equal(t, "active", string(taskGoalRecordOf(t, tk.ID).State),
		"MAJ-003 (CA 21 Dec 18:04Z): a person's Stop keeps the paired goal record ACTIVE — a stop is not an adjudication")
	require.Zero(t, ho3GoalOutcomeCount(t, al, sid),
		"CA MC A (C1): the task ends once, as a Stop ends it — no goal outcome line for a person's Stop (MAJ-003, CA 21 Dec 18:04Z)")
	require.Equal(t, controlFailureRows, ho3FailureRowCount(t, al, sid),
		"CA MC A (C1): a later Stop makes the answering turn an ordinary stopped turn (FR-036) — the chat shows no 'Task execution failed' row, as after a plain Stop")
}

// C2 — CA MC oracle, second bullet: a LATER accepted redirect while the first
// answering turn runs. US-1 applies again: the first answering turn stops and
// EXACTLY ONE new answering turn runs with the second instruction; only then
// does the Q1 A ending come. The task stays in progress, with its goal active
// and no outcome line, until that second answering turn is over (the same
// in-window facts T6 pins for the first). B (refusing the second redirect its
// answer) is rejected by the CA ruling.
func TestHO3_CancelledRedirectAnswer_ALaterRedirectGetsOneNewAnswerThenEndsAsThePlainStopControl(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	controlFailureRows := ho3PlainStopFailureRows(t)
	worker := newHO3Worker().holdContinuationFrom(2) // every answering call stays inside the model until released or cancelled
	defer worker.letContinueRun()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused after the redirects' answering turns"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round // before execution or redirect can spend a goal try

	sid := ho3StartRedirectedTask(t, al, worker, tk)
	first := worker.awaitCall(t, 2, 20*time.Second) // the first redirect's answering call
	firstInstruction, found := ho3LatestRealUserMessage(first)
	require.True(t, found, "fixture guard: the first answering call has a real user message")
	require.Equal(t, ho3RedirectInstruction, firstInstruction,
		"HO-3 / FR-008: the first answering call is for the person's first redirect instruction")
	ho3WaitRedirectMarkGone(t, al.taskExecutor, sid)
	before := taskGoalRecordOf(t, tk.ID)

	require.NoError(t, al.RedirectSteeredSession(context.Background(), sid,
		steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID}, ho3SecondRedirectInstruction),
		"CA MC A (C2) / US-1 acceptance 2: a second redirect of the same task chat is accepted while the first answering turn runs")

	// The second answering call must start while the task is still in
	// progress. Poll rather than wait once, so a task that ended early (the
	// cancelled first answer taken for the whole continuation) fails at once
	// with its status, not at the deadline.
	deadline := time.Now().Add(30 * time.Second)
	for worker.callCount() < 3 {
		cur, getErr := al.taskStore.Get(tk.ID)
		require.NoError(t, getErr, "CA MC A (C2): read the task while the second answering turn starts")
		require.False(t, task.IsTerminal(cur.Status),
			"CA MC A (C2) / US-1 acceptance 2: the task ended (status %v, result %q) before the later redirect's one new answering turn started",
			cur.Status, cur.Result)
		if time.Now().After(deadline) {
			t.Fatalf("CA MC A (C2) / US-1 acceptance 2: the later redirect's answering call never arrived (calls so far: %d)", worker.callCount())
		}
		time.Sleep(10 * time.Millisecond)
	}
	second := worker.awaitCall(t, 3, 5*time.Second)
	secondInstruction, found := ho3LatestRealUserMessage(second)
	require.True(t, found, "fixture guard: the second answering call has a real user message")
	require.Equal(t, ho3SecondRedirectInstruction, secondInstruction,
		"CA MC A (C2) / US-1 acceptance 2: the one new answering turn answers the LATER redirect's instruction")

	// While the second answering turn runs (its call is held): the task is
	// still in progress, nothing has ended it, and the goal is untouched.
	cur, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "read the task while the second answering turn runs")
	require.Equal(t, task.StatusInProgress, cur.Status,
		"CA MC A (C2): the task stays in progress while the later redirect's answering turn runs")
	require.NotContains(t, cur.Result, "Stopped:",
		"CA MC A (C2): the cancelled first answer left no stopped-turn result on the task")
	require.Equal(t, 0, ho3GoalOutcomeCount(t, al, sid),
		"CA MC A (C2): no goal outcome line while the later redirect's answering turn runs")
	after := taskGoalRecordOf(t, tk.ID)
	require.Equal(t, before.State, after.State,
		"CA MC A (C2): the goal keeps its state across the later redirect")
	require.Equal(t, before.Round, after.Round,
		"CA MC A (C2): the later redirect uses no try — the goal's try count is unchanged")
	require.Equal(t, 3, ho3TurnStartCalls(worker),
		"CA MC A (C2) / US-1 acceptance 2: original turn + two answering turns, one per redirect, so far")

	worker.letContinueRun() // only the ending step may finish the second answering turn
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	require.Equal(t, 3, ho3TurnStartCalls(worker),
		"CA MC A (C2) / US-1 acceptance 2: exactly one answering turn per accepted redirect; after the second the task ends — no third turn, no restart")
	waitForGoalOutcomeEntry(t, al.GetSessionStore(), sid)
	require.Equal(t, 1, ho3GoalOutcomeCount(t, al, sid),
		"CA MC A (C2): the task ends once, as a Stop ends it — one goal outcome line, as a plain Stop writes")
	require.Equal(t, controlFailureRows, ho3FailureRowCount(t, al, sid),
		"CA MC A (C2): the first answer was stopped by the later redirect, an ordinary stopped turn — the chat shows no 'Task execution failed' row, as after a plain Stop")
}

// C3 — CA MC oracle, third bullet: the answering turn ends cancelled and NO
// Stop or redirect follows (the test sends none). "The cancellation code alone
// changes nothing": the task ends with the original held-Stop ending (Q1 A).
// The model edge returns a bare context.Canceled for the answering call (the
// failed-answer test's fixture with the cancellation code): the turn context is
// alive, so nothing accepted a Stop. The original task call is still cancelled
// by the redirect's own Stop, as in every HO-3 test.
func TestHO3_CancelledRedirectAnswer_WithNoLaterActionEndsAsTheHeldStopControl(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	controlFailureRows := ho3PlainStopFailureRows(t)
	require.Equal(t, CodeTurnCanceled, TranslateTurnError(context.Canceled).Code,
		"fixture guard: a bare context.Canceled from the model edge carries the cancellation code the CA ruling names")
	worker := &ho3FailedAnswerWorker{ho3Worker: newHO3Worker(), failure: context.Canceled}
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused after a cancelled redirect answer"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round // before execution or redirect can spend a goal try

	sid := ho3StartRedirectedTask(t, al, worker.ho3Worker, tk)
	answer := worker.awaitCall(t, 2, 20*time.Second) // original task call + exactly one answering call (FR-008)
	instruction, found := ho3LatestRealUserMessage(answer)
	require.True(t, found, "fixture guard: the cancelled answering call has a real user message")
	require.Equal(t, ho3RedirectInstruction, instruction,
		"HO-3 / FR-008: the cancelled answering call is for the person's redirect instruction")

	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	require.Equal(t, int32(1), worker.failures.Load(),
		"fixture guard: exactly the one answering model call returned the cancellation")
	require.Equal(t, 2, worker.callCount(),
		"CA MC A (C3): original task call + one cancelled answering call; the cancellation alone starts no further turn")
	waitForGoalOutcomeEntry(t, al.GetSessionStore(), sid)
	require.Equal(t, 1, ho3GoalOutcomeCount(t, al, sid),
		"CA MC A (C3): the task ends once, as the held Stop ends it — one goal outcome line, as a plain Stop writes")
	require.Equal(t, controlFailureRows, ho3FailureRowCount(t, al, sid),
		"CA MC A (C3): the cancellation code alone changes nothing — the chat shows no 'Task execution failed' row, as after a plain Stop")
}
