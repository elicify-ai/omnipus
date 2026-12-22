// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// HO-3 (hands-on row, spec 00a3b7086 "Hands-on Scenarios": "HO-1 in a
// scheduled chat and a task chat — same as HO-1") red tests for the L4
// #2043 fix round, plus the guards the lead asked for. HO-1's oracle: the
// turn stops; the instruction is ANSWERED in the same chat. For an
// instruction to be answerable, the task run's first provider call after the
// redirect must carry the person's instruction as its latest user message
// (HO-3 traces to FR-002/FR-008). The tester's FAIL (uat-2043
// tester/REPORT.md HO-3 row, 17:07Z): the stop worked, the instruction was
// saved in the same chat and a new turn ran there — but the instruction was
// never answered, because the run's first turn sent the whole task text
// again; and in the scheduled run the redirect also ended the task goal as
// failed (card "Goal not met", task status Failed).
//
// Oracle: the hands-on rows and the spec, never the fix. The task fixtures
// (newGoalLoopTestLoop / newRunLoopTask / the claiming-worker shape) are the
// landed ones; the only fake is the model edge, exactly as in
// task_run_hard_stop_test.go. Production routines are never mocked.
//
// RED expectation (the lead's brief): the first four tests fail on the
// broken head (b7fa3a3de) for the stated reason and pass on the merge with
// work/l4-ho3-be (a5d99b318 + 620ae9dac + 8f3dcd251). The last two are
// GUARDS: behaviour that must hold on BOTH heads.
import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const (
	// ho3RedirectInstruction is the person's instruction after the Stop.
	ho3RedirectInstruction = "HO3 redirect: stop the report and instead list the three supplier prices, one line each"
	// ho3TaskPromptProbe is a substring of newRunLoopTask's task prompt
	// ("Write report.md summarising the three supplier quotes."). It must
	// never reach the model AFTER the person's instruction.
	ho3TaskPromptProbe = "supplier quotes"
	ho3PersonID        = "person-ho3"
)

// ho3Worker is the one fake: the model edge. Call 1 blocks until its context
// is cancelled (the redirect's own Stop) and returns context.Canceled — the
// shape finishRunTurn classifies as a stopped turn. Every turn-start call is
// recorded (role and content per message) so a test can read what the model
// was actually asked. A call >= holdFrom blocks until letContinueRun or its
// own context is cancelled (holdFrom 0: only call 1 blocks). Later calls
// claim met, so a revived run can finish cleanly through the real Judge.
type ho3Worker struct {
	mu        sync.Mutex
	calls     int
	snapshots [][]providers.Message
	arrived   chan struct{}
	holdFrom  int
	release   chan struct{}
	releaseAt sync.Once
}

func newHO3Worker() *ho3Worker {
	return &ho3Worker{arrived: make(chan struct{}, 16), release: make(chan struct{})}
}

func (w *ho3Worker) holdContinuationFrom(n int) *ho3Worker {
	w.mu.Lock()
	w.holdFrom = n
	w.mu.Unlock()
	return w
}

func (w *ho3Worker) letContinueRun() {
	w.releaseAt.Do(func() { close(w.release) })
}

func (w *ho3Worker) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	w.mu.Lock()
	w.calls++
	n := w.calls
	w.snapshots = append(w.snapshots, append([]providers.Message(nil), msgs...))
	holdFrom := w.holdFrom
	w.mu.Unlock()
	select {
	case w.arrived <- struct{}{}:
	default:
	}
	if lastConversationMessageForFixture(msgs).Role == "tool" {
		return &providers.LLMResponse{Content: "HO3: the claim's closing text."}, nil
	}
	if n == 1 {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if holdFrom > 0 && n >= holdFrom {
		select {
		case <-w.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	args := map[string]any{"status": tools.GoalClaimStatusMet, "evidence": "HO3 evidence: the requested lines exist in the chat"}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: fmt.Sprintf("call-ho3-goal-claim-%d", n), Type: "function",
		Name: tools.GoalClaimToolName, Arguments: args,
	}}}, nil
}

func (w *ho3Worker) GetDefaultModel() string { return "ho3-worker-model" }

func (w *ho3Worker) callCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls
}

// awaitCall waits until the numbered turn-start call has arrived and returns
// a copy of the messages the model was asked with.
func (w *ho3Worker) awaitCall(t *testing.T, n int, d time.Duration) []providers.Message {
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
			t.Fatalf("HO3: the worker's call %d never arrived (have %d)", n, have)
		}
		select {
		case <-w.arrived:
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// ho3WireTaskRedirectDeps installs the production wiring the redirect and the
// goal-outcome path need, mirroring the boot wiring (gateway_boot.go wires the
// lifecycle store onto BOTH the loop — RedirectSteeredSession reads it — and
// the executor, whose dispatch mints the session's durable record through it)
// and the landed fixtures (task_executor_judge_test.go's stores;
// task_run_hard_stop_test.go's goal-ended hook, which is what writes the
// outcome line). Called before the task starts, so the record exists when the
// redirect loads it.
func ho3WireTaskRedirectDeps(t *testing.T, al *AgentLoop) {
	t.Helper()
	lifecycle := session.NewLifecycleStore(t.TempDir())
	al.SetSessionMessagingStores(session.NewMessageInboxStore(t.TempDir()), lifecycle)
	al.taskExecutor.SetLifecycleStore(lifecycle)
	// The lifecycle store activates the ordinary-execution admission gate,
	// which refuses a dispatch without a minted boot epoch — the landed
	// fixture mints the genuine one (its comment names exactly this error).
	mintGenuineBootEpochForLoop(t, al)
	t.Cleanup(tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome))
}

// ho3GoalOutcomeCount reads the run session's goal outcome entries — the
// persisted data behind the "Goal not met … Ended after 0 of 20 tries."
// card (goal_outcome entry, ending "other", rounds_used 0).
func ho3GoalOutcomeCount(t *testing.T, al *AgentLoop, sid string) int {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "read the run session's transcript")
	n := 0
	for _, e := range entries {
		if e.SystemSubtype == session.SystemSubtypeGoalOutcome {
			n++
		}
	}
	return n
}

// ho3StartRedirectedTask runs a task to its first worker call (the turn is
// inside the model call) and redirects the run's session with the person's
// instruction through the production entry (/stop-redirect on a steered
// task-origin session → RedirectSteeredSession).
func ho3StartRedirectedTask(t *testing.T, al *AgentLoop, worker *ho3Worker, tk *task.Task) string {
	t.Helper()
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil),
		"arrange: the task run starts")
	worker.awaitCall(t, 1, 10*time.Second) // the run's first turn is inside the model call
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "arrange: read the running task")
	require.NotEmpty(t, running.SessionID, "arrange: the run bound its session")
	require.NoError(t, al.RedirectSteeredSession(context.Background(), running.SessionID,
		steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID}, ho3RedirectInstruction),
		"the redirect of the task chat is accepted (one Stop + the instruction)")
	return running.SessionID
}

// ho3PlainStopEndingControl uses the same ExecuteTask entry as the three
// HO-3 runs below. Ruling Q1 A derives their ending from a real plain Stop,
// not from copied status/reason constants (redirect_end_task_goal_red_test.go).
func ho3PlainStopEndingControl(t *testing.T) *task.Task {
	t.Helper()
	return rePlainStopControl(t, func(al *AgentLoop, tk *task.Task) error {
		return al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil)
	})
}

// ho3RequirePlainStopEnding replaces only the stale Done-through-Judge ending
// of T1/T5/T6. CA ruling Q1 A (2026-12-06, line 11): after the one answering
// turn the task ends as a plain Stop, with the held reason, no try or Judge.
func ho3RequirePlainStopEnding(t *testing.T, al *AgentLoop, tk, control *task.Task, judge *b6ScriptedJudge, roundBefore int) {
	t.Helper()
	require.Eventually(t, func() bool {
		cur, err := al.taskStore.Get(tk.ID)
		return err == nil && task.IsTerminal(cur.Status)
	}, 20*time.Second, 100*time.Millisecond,
		"CA ruling Q1 A: the task ends after the one answering turn")
	waitExecutorRunsDone(t, al.taskExecutor)
	ended, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "read the task after the answering turn ended")
	require.Equal(t, control.Status, ended.Status,
		"CA ruling Q1 A: after the one answering turn, same status as the plain-Stop control")
	require.Equal(t, control.Result, ended.Result,
		"CA ruling Q1 A: after the one answering turn, same stop reason as the plain-Stop control")
	require.Equal(t, control.AttemptCount, ended.AttemptCount,
		"CA ruling Q1 A: the answering turn uses no attempt, as with the plain-Stop control")
	// Inner goal tries have their own counter; unchanged AttemptCount alone
	// cannot catch spendInnerTry. The baseline precedes the run and redirect.
	require.Equal(t, roundBefore, taskGoalRecordOf(t, tk.ID).Round,
		"CA ruling Q1 A: no try used — the goal's Round is unchanged after the answering turn")
	require.Zero(t, judge.callCount(), "CA ruling Q1 A: no Judge round after the answering turn")
}

// T1 — HO-3, task chat: stop a task-origin session, then redirect it with an
// instruction. The revived run's FIRST provider call has the instruction as
// its LAST user message, with no task text after it. RED on the broken head:
// the revived run's first turn sends the whole task text again, so the
// instruction never reaches the model.
func TestHO3_RedirectOfATaskChatRunsTheInstructionAsTheRevivedRunsFirstPrompt(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	worker := newHO3Worker()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "HO3 judge"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round // snapshot before the run or redirect can spend a try

	sid := ho3StartRedirectedTask(t, al, worker, tk)
	_ = sid

	revived := worker.awaitCall(t, 2, 20*time.Second) // the revived run's first call
	// The turn machinery always appends its "## Current Time" user preamble
	// after the conversation (prompt_cache_tail.go; the Anthropic provider
	// even keys its cache marks on that prefix), on every head. The
	// instruction's position is therefore judged among the real prompt
	// messages: the latest user message that is not the time tail.
	lastUser := -1
	for i, m := range revived {
		if m.Role == "user" && !strings.HasPrefix(strings.TrimSpace(m.Content), "## Current Time") {
			lastUser = i
		}
	}
	require.NotEqual(t, -1, lastUser, "the revived call carries a real user message")
	require.Equal(t, ho3RedirectInstruction, strings.TrimSpace(revived[lastUser].Content),
		"HO-3: the revived run's latest real user message must be the person's instruction, not the task text")
	for i, m := range revived[lastUser+1:] {
		require.NotContains(t, m.Content, ho3TaskPromptProbe,
			"HO-3: nothing may follow the person's instruction carrying the task text again (message %d after the instruction)", i)
	}

	// Q1 A: once the instruction has its one answering turn, the task ends
	// exactly as the plain-Stop control; the old goal is not judged.
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
}

// T5, task half — HO-3/HO-14: the saved redirect instruction shows live as
// the person's bubble, exactly once, in a task chat. On the broken head
// nothing on the revive path publishes the saved instruction, so it appears
// only after a reload. The Main-web-chat half lives in
// ho14_webchat_drop_red_test.go; the scheduled run's revive shares this
// path (reviveStoppedSession → appendSteeredInstruction), so this test pins
// both halves' shared code.
func TestHO3_TaskChatRedirectShowsTheSavedInstructionLiveAsThePersonsBubble(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	worker := newHO3Worker()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "HO3 judge"}
	judgeInst.Provider = judge
	pub := &publishingDeps{fakeAddressDeps: fakeAddressDeps{
		eligible: map[string]bool{"default/native-agent": true},
	}}
	al.SetAddressDeps(pub)
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round // snapshot before the run or redirect can spend a try

	sid := ho3StartRedirectedTask(t, al, worker, tk)
	worker.awaitCall(t, 2, 20*time.Second) // the revive dispatched: the save (and the live show) precede it

	// Fixture guard: the instruction IS saved as the chat's user entry on
	// both heads (appendSteeredInstruction predates the fix).
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "read the task chat's transcript")
	saved := 0
	for _, e := range entries {
		if e.Role == "user" && strings.Contains(e.Content, ho3RedirectInstruction) {
			saved++
		}
	}
	require.Equal(t, 1, saved, "arrange guard: the instruction is saved in the task chat's transcript on both heads")

	var hits []session.TranscriptEntry
	pub.pmu.Lock()
	for _, e := range pub.published {
		if e.Role == "user" && strings.TrimSpace(e.Content) == ho3RedirectInstruction {
			hits = append(hits, e)
		}
	}
	pub.pmu.Unlock()
	require.Len(t, hits, 1,
		"HO-3: the saved instruction must show live in the task chat as the person's bubble, exactly once — not only after a reload")

	// Q1 A: the answering turn ends at the plain Stop's ending, not Done
	// through a Judge round on the old goal.
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
}

// T6 — HO-3, scheduled half: WHILE the answering turn runs, a redirected
// scheduled task chat stays in progress with its goal active. It shows no
// "Goal not met … 0 of 20 tries" line and uses no try. AFTER that turn, Q1 A
// ends it as a plain Stop. The original broken head ended the task and goal
// before the answering turn; that must still fail the unchanged running-turn
// assertions below.
//
// Scope note: this test drives the run-level redirect decision
// (task_run_loop.go::finishRunTurn) that the task-chat and scheduled-run
// halves share; the calendar trigger itself stays HO-3's hands-on row.
func TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	worker := newHO3Worker().holdContinuationFrom(2) // original assertions observe the answering turn still running
	defer worker.letContinueRun()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "HO3 judge"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round // snapshot before the run or redirect can spend a try

	sid := ho3StartRedirectedTask(t, al, worker, tk)
	before := taskGoalRecordOf(t, tk.ID)

	worker.awaitCall(t, 2, 20*time.Second) // the continuation's first call: the redirect was delivered

	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err, "read the task after the redirect was delivered")
	require.Equal(t, task.StatusInProgress, final.Status,
		"HO-3 scheduled: the run the person redirected stays in progress — not ended Failed by its own Stop")
	require.NotContains(t, final.Result, "Stopped:",
		"HO-3 scheduled: the redirected run carries no stopped-turn result")

	require.Equal(t, 0, ho3GoalOutcomeCount(t, al, sid),
		"HO-3 scheduled: no goal outcome line while the redirected run continues — no 'Goal not met … Ended after 0 of 20 tries.' card")

	after := taskGoalRecordOf(t, tk.ID)
	require.Equal(t, before.State, after.State,
		"HO-3 scheduled: the goal keeps its state (active, not ended) across the redirect")
	require.Equal(t, before.Round, after.Round,
		"HO-3 scheduled: the redirect uses no try — the goal's try count is unchanged")

	worker.letContinueRun() // only the ending step may finish the answering turn
	// Q1 A: the answering turn ends at the plain Stop's ending, not Done
	// through a Judge round on the old goal.
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
}

// T7 — GUARD (passes on both heads): a plain Stop with no redirect still
// ends the task as today — Failed "Stopped: …", no attempt used, no
// restart, no second worker call, no Judge call. Mirrors
// task_run_hard_stop_test.go's hard-stop
// pins through the person's own StopSession, so the redirect round cannot
// have changed what a plain Stop does. RE-AIMED (CA #cross-team 21 Dec
// 18:04Z; MAJ-003 kept: a person's Stop keeps the paired goal record
// ACTIVE — a stop is not an adjudication, plan_engine's goal-record
// settlement): the goal-record-ending pin became the goal-record-stays-
// active pin (no goal outcome line for a person's Stop).
func TestHO3_Guard_APlainStopWithoutARedirectStillEndsTheTask(t *testing.T) {
	worker := newHO3Worker()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.NotEmpty(t, running.SessionID)

	_, stopErr := al.StopSession(context.Background(), StopRequest{
		SessionID: running.SessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID},
	})
	require.NoError(t, stopErr, "the plain Stop is accepted")

	waitExecutorRunsDone(t, al.taskExecutor)
	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, final.Status, "guard: the plain Stop still ends the task Failed")
	require.Equal(t, stoppedTurnResult, final.Result, "guard: with the contract's stopped-turn result")
	require.Zero(t, final.AttemptCount, "guard: no attempt is used")
	require.Equal(t, 1, worker.callCount(), "guard: the stopped worker is not prompted again")
	require.Zero(t, judge.callCount(), "guard: no Judge call")
	require.Equal(t, "active", string(taskGoalRecordOf(t, tk.ID).State),
		"MAJ-003 (CA 21 Dec 18:04Z): a person's Stop keeps the paired goal record ACTIVE — a stop is not an adjudication")
	require.Zero(t, ho3GoalOutcomeCount(t, al, running.SessionID),
		"guard (MAJ-003, CA 21 Dec 18:04Z): no goal outcome line for a person's Stop — the goal record stays active, not ended")
}

// T8 — HO-3: if the redirect's restart is refused, the held task ends as
// stopped, not hanging. The refusal here is the executor draining (a real
// production state: dispatchLaunchedTask refuses with ErrExecutorDraining),
// so the revive's dispatch is refused for real on both heads. The promise
// under test: the task reaches the stopped end (Failed "Stopped: …", no
// attempt used) within a bounded wait and never prompts the model again —
// it must not stay in progress with nothing running it.
func TestHO3_RefusedRestartEndsTheHeldTaskAsStoppedNotHanging(t *testing.T) {
	worker := newHO3Worker()
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)

	// The refusal is armed BEFORE the redirect, so the revive's dispatch is
	// refused for real: Drain closes intake at once and then waits for the
	// running dispatch to finish (bounded; the run's goroutine ends at the
	// stopped turn, on either head).
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		al.taskExecutor.Drain(time.Minute)
	}()

	require.NoError(t, al.RedirectSteeredSession(context.Background(), running.SessionID,
		steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID}, ho3RedirectInstruction),
		"the redirect is accepted; its restart is the part that gets refused")

	require.Eventually(t, func() bool {
		cur, readErr := al.taskStore.Get(tk.ID)
		return readErr == nil && cur.Status == task.StatusFailed
	}, 20*time.Second, 100*time.Millisecond,
		"HO-3: the task ends when the redirect's restart is refused — never left in progress with nothing running it")
	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, stoppedTurnResult, final.Result, "HO-3: ended as the Stop would have ended it")
	require.Zero(t, final.AttemptCount, "HO-3: no attempt used")
	require.Equal(t, 1, worker.callCount(), "HO-3: the refused restart must not prompt the model again")

	select {
	case <-drainDone:
	case <-time.After(30 * time.Second):
		t.Log("HO3 T8 diag: the executor's drain wait did not return within 30s")
	}
}

// T9 — GUARD (passes on both heads): a second Stop after the redirect is
// final. After a redirect has delivered its instruction and the
// continuation runs, a person's plain Stop (no redirect) ends the task for
// good: Failed "Stopped: …", no attempt used, no restart, no further
// worker call.
func TestHO3_Guard_ASecondStopAfterTheRedirectIsFinal(t *testing.T) {
	worker := newHO3Worker().holdContinuationFrom(2) // the continuation stays inside its model call
	al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
	ho3WireTaskRedirectDeps(t, al)
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
	judgeInst.Provider = judge
	tk := newRunLoopTask(t, al, nil)

	sid := ho3StartRedirectedTask(t, al, worker, tk)
	worker.awaitCall(t, 2, 20*time.Second) // the continuation's turn is inside the model call

	_, stopErr := al.StopSession(context.Background(), StopRequest{
		SessionID: sid,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID},
	})
	require.NoError(t, stopErr, "the second Stop is accepted")

	waitExecutorRunsDone(t, al.taskExecutor)
	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, final.Status, "guard: the second Stop is final — the task ends Failed")
	require.Equal(t, stoppedTurnResult, final.Result, "guard: with the contract's stopped-turn result")
	require.Zero(t, final.AttemptCount, "guard: no attempt used")
	require.Equal(t, 2, worker.callCount(), "guard: no further worker call after the second Stop")
	worker.letContinueRun() // let a stray holder unwind, if any
}
