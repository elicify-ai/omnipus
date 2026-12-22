// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// Redirect-end RED tests (L4 #2043 item 1, hands-on finding: after
// /stop-redirect in a task chat or a scheduled run chat the run went back
// into the goal loop and the Judge made the agent finish the OLD goal).
//
// Oracle — the Chief Architect ruling Q1 A (decisions/
// 2026-12-06-ca-l4-redirect-ends-task-goal.md, 05:39Z) over the spec, never
// the fix: a redirect in a task or scheduled run chat keeps the L4 hold only
// for the ONE answering turn; after that turn the task ends EXACTLY as a
// plain Stop ends it — same status, same stop reason, no try used, no Judge
// round, no restart — and if the answering turn cannot start, the held task
// ends as the Stop would have. Spec line: issue #1931 US-1 scenario 2
// ("the turn stops and exactly one new turn answers in the same chat";
// copy at logs/chat-effort-lane/uat-2043/spec-1931-00a3b7086.md). The
// expected ending values are never copied from constants: each redirect
// case runs its own plain-Stop CONTROL on the same fixture and asserts the
// redirected task EQUALS the control's ending (status, result, attempts).
//
// Cases and RED expectation on 576be589c (the current L4 head, where the
// continuation is still an ordinary goal loop):
//   1. task chat (Run-now, RunKindManual): RED — the continuation's turn
//      answers with prose, the loop then spends a try on it
//      (spendInnerTry), prompts the model again for the OLD goal, and the
//      Judge adjudicates the met claim (task_run_loop.go::adjudicateRunClaim)
//      → Done, 1 Judge call, Round+1 — none of which the ruling allows.
//   2. scheduled run chat (trigger fire, RunKindScheduled): same RED.
//   3. control, plain Stop with no redirect (manual entry): GREEN on both
//      heads — Failed with the contract's stopped-turn result, no attempt,
//      no Judge round (pins what cases 1/2 must equal; complements
//      ho3_task_redirect_red_test.go's T7, which drives the ExecuteTask
//      entry).
//   4. the answering turn cannot start (the executor is draining, so the
//      revive's dispatch is refused for real): GREEN on 576be589c — today's
//      L4 rule already ends the held task as the Stop would (endRedirectStop)
//      — and must stay green after the fix.
//
// Fixtures: the landed ones (newGoalLoopTestLoop / newRunLoopTask /
// ho3WireTaskRedirectDeps, the claiming-worker shape of
// task_run_hard_stop_test.go). The only fake is the model edge. Production
// routines are never mocked.
import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const (
	// reRedirectInstruction is the person's /stop-redirect instruction.
	reRedirectInstruction = "Redirect-end: answer only this — name the one supplier with the lowest price — and then leave the task alone"
	// reAnsweringTurnAnswer is the answering turn's prose answer. It claims
	// nothing: a native worker claims only through goal_claim, so this turn
	// ends with no claim — exactly the shape that today sends the run back
	// into the goal loop, and that the ruling ends at the Stop's ending.
	reAnsweringTurnAnswer = "Answered: the lowest price is 10. Nothing else is pending."
	// reTaskPromptProbe is a substring of newRunLoopTask's task prompt; it
	// must never follow the person's instruction in the answering call.
	reTaskPromptProbe = "supplier quotes"
	rePersonID        = "person-redirect-end"
	// reOccurrenceMs is an arbitrary fixed occurrence join key for the
	// scheduled-fire case: the fixture task carries no RRULE, so the value
	// only has to be a stable instant (2026-12-06T02:00:00Z).
	reOccurrenceMs = int64(1764996000000)
)

// reStart starts a task's run through one of the two production entries the
// ruling names; the AgentLoop is handed in at call time because the control
// helper builds its own loop.
type reStart func(al *AgentLoop, tk *task.Task) error

// reStartManual is the task chat's production Run-now entry
// (task_executor.go::StartOccurrenceRun — POST /api/v1/tasks/{id}/runs,
// RunKindManual); reStartScheduled is the calendar trigger fire
// (SpawnTriggeredRun → ExecuteTask, RunKindScheduled) with the fixture's
// fixed occurrence key.
func reStartManual(al *AgentLoop, tk *task.Task) error {
	return al.taskExecutor.StartOccurrenceRun(context.Background(), tk.ID, nil)
}

func reStartScheduled(al *AgentLoop, tk *task.Task) error {
	occ := reOccurrenceMs
	return al.taskExecutor.SpawnTriggeredRun(context.Background(), tk.ID, &occ)
}

// reWorker is the one fake: the model edge. Call 1 blocks until its context
// is cancelled (the redirect's own Stop) and returns context.Canceled — the
// shape finishRunTurn classifies as a stopped turn. Every call is recorded.
// Calls from claimFrom on claim met, so a goal loop that (wrongly, per the
// ruling) continues converges deterministically through the real Judge;
// the answering turn itself (call 2) returns prose and no claim. A final
// tool-result call gets the claim's closing text.
type reWorker struct {
	mu        sync.Mutex
	calls     int
	snapshots [][]providers.Message
	arrived   chan struct{}
	claimFrom int
}

func newREWorker(claimFrom int) *reWorker {
	return &reWorker{arrived: make(chan struct{}, 16), claimFrom: claimFrom}
}

func (w *reWorker) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	w.mu.Lock()
	w.calls++
	n := w.calls
	w.snapshots = append(w.snapshots, append([]providers.Message(nil), msgs...))
	claimFrom := w.claimFrom
	w.mu.Unlock()
	select {
	case w.arrived <- struct{}{}:
	default:
	}
	if lastConversationMessageForFixture(msgs).Role == "tool" {
		return &providers.LLMResponse{Content: "Redirect-end: the claim's closing text."}, nil
	}
	if n == 1 {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if claimFrom > 0 && n >= claimFrom {
		args := map[string]any{"status": tools.GoalClaimStatusMet, "evidence": "Redirect-end evidence: the answer above stands in the chat"}
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: fmt.Sprintf("call-redirect-end-claim-%d", n), Type: "function",
			Name: tools.GoalClaimToolName, Arguments: args,
		}}}, nil
	}
	return &providers.LLMResponse{Content: reAnsweringTurnAnswer}, nil
}

func (w *reWorker) GetDefaultModel() string { return "redirect-end-worker-model" }

func (w *reWorker) callCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls
}

// awaitCall waits until the numbered call has arrived and returns a copy of
// the messages the model was asked with.
func (w *reWorker) awaitCall(t *testing.T, n int, d time.Duration) []providers.Message {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		w.mu.Lock()
		have := len(w.snapshots)
		var snap []providers.Message
		if have >= n {
			snap = append([]providers.Message(nil), w.snapshots[n-1]...)
		}
		w.mu.Unlock()
		if snap != nil {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("redirect-end: the worker's call %d never arrived (have %d)", n, have)
		}
		select {
		case <-w.arrived:
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// reOpenRunGuard pins the arrange's run kind (and occurrence, when set) on
// the OPEN run record — the durable distinction between a task chat and a
// scheduled run chat.
func reOpenRunGuard(t *testing.T, al *AgentLoop, tk *task.Task, sid string, wantKind task.RunKind, wantOcc *int64) {
	t.Helper()
	run, err := al.taskStore.OpenRunForSession(tk.ID, sid)
	require.NoError(t, err, "arrange: the open run record is readable for the run chat")
	require.Equal(t, wantKind, run.Kind, "arrange guard: the run chat was started through the entry under test")
	if wantOcc != nil {
		require.NotNil(t, run.OccurrenceMs, "arrange guard: the scheduled fire recorded its occurrence key")
		require.Equal(t, *wantOcc, *run.OccurrenceMs, "arrange guard: the scheduled fire recorded the occurrence under test")
	}
}

// rePlainStopControl runs the CONTROL: the same fixture started through the
// same entry, stopped by a plain StopSession with no redirect. It returns
// the terminal task record — the expected ending every redirect case must
// EQUAL — after guarding that the control itself is the release Stop
// semantics (the stopped worker is never prompted again, no Judge round).
func rePlainStopControl(t *testing.T, start reStart) *task.Task {
	t.Helper()
	worker := newREWorker(0)
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)

	require.NoError(t, start(al, tk), "arrange: the control run starts")
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "arrange: read the running control task")
	require.NotEmpty(t, running.SessionID, "arrange: the control run bound its session")

	_, stopErr := al.StopSession(context.Background(), StopRequest{
		SessionID: running.SessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: rePersonID},
	})
	require.NoError(t, stopErr, "arrange: the plain Stop is accepted")

	waitExecutorRunsDone(t, al.taskExecutor)
	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "arrange: read the control task after its Stop")
	require.Equal(t, 1, worker.callCount(), "arrange guard: the control's stopped worker is never prompted again")
	require.Zero(t, judge.callCount(), "arrange guard: a plain Stop spends no Judge round")
	return final
}

// reRedirectRun is one redirected run driven to its (ruling-required) end.
type reRedirectRun struct {
	al          *AgentLoop
	tk          *task.Task
	sid         string
	worker      *reWorker
	judge       *b6ScriptedJudge
	final       *task.Task
	goalID      string
	roundBefore int
}

// reRedirectToEnd runs the experiment: start through start, redirect with
// the instruction through the production entry
// (steer_redirect.go::RedirectSteeredSession), assert the answering turn
// received the instruction, and wait for the run to end. The caller names
// the ending it requires.
func reRedirectToEnd(t *testing.T, start reStart, wantKind task.RunKind, wantOcc *int64) reRedirectRun {
	t.Helper()
	worker := newREWorker(3) // call 2 = the answering prose turn; claims from call 3 on
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	goalID := taskGoalRecordOf(t, tk.ID).GoalID
	roundBefore := taskGoalRecordOf(t, tk.ID).Round

	require.NoError(t, start(al, tk), "arrange: the run starts")
	worker.awaitCall(t, 1, 10*time.Second) // the run's first turn is inside the model call
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "arrange: read the running task")
	require.NotEmpty(t, running.SessionID, "arrange: the run bound its session")
	sid := running.SessionID
	reOpenRunGuard(t, al, tk, sid, wantKind, wantOcc)

	require.NoError(t, al.RedirectSteeredSession(context.Background(), sid,
		steer.Principal{Kind: steer.PrincipalKindHuman, ID: rePersonID}, reRedirectInstruction),
		"the redirect of the run chat is accepted (one Stop + the instruction)")

	// The ONE answering turn: its first provider call carries the person's
	// instruction as the latest real user message (the turn machinery always
	// appends its "## Current Time" user preamble after the conversation, on
	// every head — the instruction's position is judged among the real
	// prompt messages, exactly as ho3's T1 does).
	revived := worker.awaitCall(t, 2, 30*time.Second)
	lastUser := -1
	for i, m := range revived {
		if m.Role == "user" && !strings.HasPrefix(strings.TrimSpace(m.Content), "## Current Time") {
			lastUser = i
		}
	}
	require.NotEqual(t, -1, lastUser, "the answering call carries a real user message")
	require.Equal(t, reRedirectInstruction, strings.TrimSpace(revived[lastUser].Content),
		"#1931 US-1 scenario 2: the one new turn answers the person's instruction")
	for i, m := range revived[lastUser+1:] {
		require.NotContains(t, m.Content, reTaskPromptProbe,
			"nothing after the instruction may re-send the task text (message %d after the instruction)", i)
	}

	// The run must END — the ruling's core: after the one answering turn
	// there is no goal loop, no Judge, no restart. Which end is asserted by
	// the caller against the control.
	require.Eventually(t, func() bool {
		cur, readErr := al.taskStore.Get(tk.ID)
		return readErr == nil && task.IsTerminal(cur.Status)
	}, 30*time.Second, 100*time.Millisecond, "the redirected run reaches an end within the bounded wait")
	waitExecutorRunsDone(t, al.taskExecutor)

	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "read the task after its end")
	return reRedirectRun{
		al: al, tk: tk, sid: sid, worker: worker, judge: judge,
		final: final, goalID: goalID, roundBefore: roundBefore,
	}
}

// reAssertEndsAsTheStopDid asserts the ruling's whole ending contract of run
// against the control's ending: same status, same stop reason, no try used,
// no Judge round, no further turn or restart within a bounded wait, exactly
// one ending line carrying the Stop's reason, and the goal's try count
// unchanged.
func reAssertEndsAsTheStopDid(t *testing.T, run reRedirectRun, control *task.Task) {
	t.Helper()
	require.Equal(t, control.Status, run.final.Status,
		"CA ruling Q1 A: after the one answering turn the task ends exactly as a plain Stop ends it — same status as the control")
	require.Equal(t, control.Result, run.final.Result,
		"CA ruling Q1 A: the redirected task carries the Stop's stop reason, not a goal-loop ending")
	require.Equal(t, control.AttemptCount, run.final.AttemptCount,
		"CA ruling Q1 A: no try is used — the attempt counter matches the plain Stop's")
	require.Zero(t, run.judge.callCount(),
		"CA ruling Q1 A: no Judge round — the met claim of the answering turn is never adjudicated against the old goal")

	settled := run.worker.callCount()
	require.Equal(t, 2, settled,
		"#1931 US-1 scenario 2: exactly one answering turn after the stopped one — the goal loop never re-prompts the model")
	time.Sleep(2 * time.Second) // bounded negative wait: no further turn or restart arrives
	require.Equal(t, settled, run.worker.callCount(),
		"CA ruling Q1 A: no further turn or restart within the bounded wait")

	waitForGoalOutcomeEntry(t, run.al.GetSessionStore(), run.sid)
	require.Equal(t, 1, ho3GoalOutcomeCount(t, run.al, run.sid),
		"the run session carries exactly one goal outcome line for the ending")
	entry := requireOneGoalOutcome(t, run.al.GetSessionStore(), run.sid, run.goalID)
	require.Contains(t, entry.Content, control.Result,
		"the ending line carries the Stop's reason — not a goal-loop verdict")

	after := taskGoalRecordOf(t, run.tk.ID)
	require.Equal(t, run.roundBefore, after.Round,
		"CA ruling Q1 A: no try used — the goal's try count is unchanged by the whole redirect")
}

// 1 — task chat: a running Run-now task turn, /stop-redirect with an
// instruction. Exactly one answering turn carries the instruction; then the
// task ends exactly as the plain-Stop control (run in this same test)
// ended: same status, same stop reason, no try, no Judge round, no restart.
func TestRedirectEnd_TaskChatRedirectGetsOneAnsweringTurnThenEndsAsTheStopDid(t *testing.T) {
	control := rePlainStopControl(t, reStartManual)
	run := reRedirectToEnd(t, reStartManual, task.RunKindManual, nil)
	reAssertEndsAsTheStopDid(t, run, control)
	reRequireSavedAnswer(t, run)
}

// 2 — scheduled run chat: a running trigger-fired run turn gets the same
// redirect, through the calendar's production entry, and must end the same
// way.
func TestRedirectEnd_ScheduledRunRedirectGetsOneAnsweringTurnThenEndsAsTheStopDid(t *testing.T) {
	control := rePlainStopControl(t, reStartScheduled)
	occ := reOccurrenceMs
	run := reRedirectToEnd(t, reStartScheduled, task.RunKindScheduled, &occ)
	reAssertEndsAsTheStopDid(t, run, control)
	reRequireSavedAnswer(t, run)
}

// 3 — control (green on both heads): a plain Stop with no redirect, driven
// through the task chat's Run-now entry, ends the task with the release
// Stop semantics — Failed with the contract's stopped-turn result, no
// attempt used, no Judge round, the stopped worker never prompted again.
// This pins the ending cases 1 and 2 must equal. RE-AIMED (CA #cross-team
// 21 Dec 18:04Z; MAJ-003 kept: a person's Stop keeps the paired goal
// record ACTIVE — a stop is not an adjudication, plan_engine's
// goal-record settlement): the goal outcome line pins became the
// goal-record-stays-active pins (no goal outcome line for a person's
// Stop); the same-record and no-try checks stay.
func TestRedirectEnd_Control_APlainStopEndsTheTaskWithoutAJudgeRound(t *testing.T) {
	worker := newREWorker(0)
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	goalID := taskGoalRecordOf(t, tk.ID).GoalID
	roundBefore := taskGoalRecordOf(t, tk.ID).Round

	require.NoError(t, reStartManual(al, tk), "arrange: the Run-now run starts")
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "arrange: read the running task")
	require.NotEmpty(t, running.SessionID, "arrange: the run bound its session")
	reOpenRunGuard(t, al, tk, running.SessionID, task.RunKindManual, nil)

	_, stopErr := al.StopSession(context.Background(), StopRequest{
		SessionID: running.SessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: rePersonID},
	})
	require.NoError(t, stopErr, "the plain Stop is accepted")
	waitExecutorRunsDone(t, al.taskExecutor)

	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "read the task after its Stop")
	require.Equal(t, task.StatusFailed, final.Status,
		"release Stop semantics: a plain Stop ends the task Failed (task_redirect_stop.go header)")
	require.Equal(t, stoppedTurnResult, final.Result,
		"release Stop semantics: with the contract's stopped-turn result")
	require.Zero(t, final.AttemptCount, "no attempt is used")
	require.Equal(t, 1, worker.callCount(), "the stopped worker is never prompted again")
	require.Zero(t, judge.callCount(), "no Judge round")
	after := taskGoalRecordOf(t, tk.ID)
	require.Equal(t, "active", string(after.State),
		"MAJ-003 (CA 21 Dec 18:04Z): a person's Stop keeps the paired goal record ACTIVE — a stop is not an adjudication")
	require.Equal(t, goalID, after.GoalID,
		"MAJ-003 (CA 21 Dec 18:04Z): the active record is the run's own paired record, not a replacement")
	require.Zero(t, ho3GoalOutcomeCount(t, al, running.SessionID),
		"MAJ-003 (CA 21 Dec 18:04Z): no goal outcome line for a person's Stop — the goal record stays active, not ended")
	require.Equal(t, roundBefore, after.Round, "a plain Stop uses no try")
}

// 4 — the answering turn cannot start (the executor is draining, so the
// revive's dispatch is refused for real): the held task ends as the Stop
// would have ended it — the control's status and reason — within a bounded
// wait, and the model is never prompted with the instruction.
func TestRedirectEnd_RefusedAnsweringTurnEndsTheTaskAsTheStopDid(t *testing.T) {
	control := rePlainStopControl(t, reStartManual)

	worker := newREWorker(3)
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)

	require.NoError(t, reStartManual(al, tk), "arrange: the run starts")
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "arrange: read the running task")
	require.NotEmpty(t, running.SessionID, "arrange: the run bound its session")

	// The refusal is armed BEFORE the redirect, so the revive's dispatch is
	// refused for real: Drain closes intake at once and then waits for the
	// running dispatch to finish (bounded; the run's goroutine ends at the
	// stopped turn).
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		al.taskExecutor.Drain(time.Minute)
	}()

	require.NoError(t, al.RedirectSteeredSession(context.Background(), running.SessionID,
		steer.Principal{Kind: steer.PrincipalKindHuman, ID: rePersonID}, reRedirectInstruction),
		"the redirect is accepted; its answering turn is the part that cannot start")

	require.Eventually(t, func() bool {
		cur, readErr := al.taskStore.Get(tk.ID)
		return readErr == nil && task.IsTerminal(cur.Status)
	}, 30*time.Second, 100*time.Millisecond,
		"the held task ends when the answering turn cannot start — never left in progress with nothing running it")
	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "read the held task after its end")

	require.Equal(t, control.Status, final.Status,
		"the unstartable answering turn ends the task as the Stop would have — same status as the control")
	require.Equal(t, control.Result, final.Result,
		"with the Stop's reason, not a goal-loop ending")
	require.Equal(t, control.AttemptCount, final.AttemptCount, "no try is used")
	require.Zero(t, judge.callCount(), "no Judge round")
	require.Equal(t, 1, worker.callCount(),
		"the answering turn never started — the instruction never reached the model")

	settled := worker.callCount()
	time.Sleep(2 * time.Second)
	require.Equal(t, settled, worker.callCount(), "no further turn or restart within the bounded wait")

	select {
	case <-drainDone:
	case <-time.After(30 * time.Second):
		t.Log("redirect-end: the executor's drain wait did not return within 30s")
	}
}
