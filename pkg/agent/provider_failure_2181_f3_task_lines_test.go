package agent

// Oracle: CA ruling 16 Dec 13:16Z ("untested behaviour doesn't land") and
// issue #2181 B12. A provider timeout's plain text is the turn_timed_out
// catalogue sentence plus "The provider call waited N <unit>." That text is
// what the task loop writes on two end states:
//   - finishRunTurn's execution-error branch: "Task execution failed: " + plain
//   - endAfterRedirectAnswer: the same line, then the held Stop ending
// A Stop with no provider timeout recorded ends "Stopped: " + the
// turn_canceled catalogue sentence (LLMError.yaml) and must not name a wait.
// N is not pinned (CA 16 Dec 12:36Z).

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/task"
)

func TestIssue2181F3TaskLines(t *testing.T) {
	t.Run("failed_run_transcript_names_the_wait", issue2181F3TaskLineFailedRun)
	t.Run("redirect_end_transcript_names_the_wait", issue2181F3TaskLineRedirectEnd)
	t.Run("stop_without_a_provider_timeout_names_no_wait", issue2181F3TaskLineStopHasNoWait)
}

// issue2181F3TimeoutTurnErr is the issue's recipe: the stub sleeps past the
// 1s request timeout, the one fallback stalls too, and the turn's own typed
// exit is what a task run receives. Counts come from the stub, not from logs.
func issue2181F3TimeoutTurnErr(t *testing.T) error {
	t.Helper()
	primary, backup, f := issue2181F3StallingPair(t)
	resp, callErr := f.rt.callProviderOnce(f.rf.callMessages, nil)
	f.rf.response, f.rf.err = resp, callErr
	if callErr == nil || resp != nil {
		t.Fatalf("B12 premise: response=%+v err=%v, want a provider timeout", resp, callErr)
	}
	issue2181F3RequireOneFallback(t, primary, backup)
	if flow := f.rr.handleProviderResponse(); flow != agentLoopRunTurnResponseReturn {
		t.Fatalf("B12 premise: provider response flow=%v, want the turn to return", flow)
	}
	if f.rr.ret1 == nil {
		t.Fatal("B12 premise: the turn returned no error")
	}
	return f.rr.ret1
}

// issue2181F3StopTurnErr is a Stop that records no provider timeout: the turn
// context is already cancelled, so the stub sees no HTTP request.
func issue2181F3StopTurnErr(t *testing.T) error {
	t.Helper()
	answer := func(w http.ResponseWriter, _ *http.Request, body map[string]any, _ int) {
		issue2181F3Answer(w, body)
	}
	primary, primaryURL := issue2181F3Endpoint(t, answer)
	backup, backupURL := issue2181F3Endpoint(t, answer)
	f := newIssue2181F3Turn(t, primaryURL, backupURL, "", 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.rt.turnCtx = ctx
	resp, callErr := f.rt.callProviderOnce(f.rf.callMessages, nil)
	f.rf.response, f.rf.err = resp, callErr
	if !errors.Is(callErr, context.Canceled) || resp != nil {
		t.Fatalf("B12 stop premise: response=%+v err=%v, want context.Canceled and no answer", resp, callErr)
	}
	primaryN, backupN := len(primary.snapshot()), len(backup.snapshot())
	if primaryN != 0 || backupN != 0 {
		t.Fatalf("B12 stop premise: stub recorded primary=%d backup=%d; a Stop records no provider timeout", primaryN, backupN)
	}
	if flow := f.rr.handleProviderResponse(); flow != agentLoopRunTurnResponseReturn {
		t.Fatalf("B12 stop premise: provider response flow=%v, want the turn to return", flow)
	}
	if f.rr.ret1 == nil || !errors.Is(f.rr.ret1, context.Canceled) {
		t.Fatalf("B12 stop premise: turn error=%v, want a cancellation", f.rr.ret1)
	}
	return f.rr.ret1
}

// issue2181F3InProgressTask is one real task run at its attempt limit, so a
// broken run ends Failed instead of restarting. Max attempts 1 is the task's
// own limit, not a product default.
func issue2181F3InProgressTask(t *testing.T) (*AgentLoop, *task.Task, string) {
	t.Helper()
	one := 1
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	tk := newRunLoopTask(t, al, &one)
	claimed, claimErr := al.taskStore.ClaimForRun(tk.ID, time.Now())
	if claimErr != nil {
		t.Fatalf("B12 arrange: claim the run: %v", claimErr)
	}
	sid, sessErr := al.taskExecutor.createTaskSessionSync(claimed)
	if sessErr != nil {
		t.Fatalf("B12 arrange: create the run session: %v", sessErr)
	}
	current, getErr := al.taskStore.Get(tk.ID)
	if getErr != nil {
		t.Fatalf("B12 arrange: re-read the task: %v", getErr)
	}
	if current.Status != task.StatusInProgress || sid == "" {
		t.Fatalf("B12 arrange: status=%q session=%q, want in progress with a session", current.Status, sid)
	}
	return al, current, sid
}

func issue2181F3TaskFailureLines(t *testing.T, al *AgentLoop, sid string) []string {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	if err != nil {
		t.Fatalf("B12: read the run transcript: %v", err)
	}
	lines := make([]string, 0, 1)
	for _, entry := range entries {
		if strings.HasPrefix(strings.TrimSpace(entry.Content), "Task execution failed:") {
			lines = append(lines, entry.Content)
		}
	}
	return lines
}

// issue2181F3RequireTaskFailureWait fails when the one failure line omits the
// wait sentence or the timeout catalogue sentence.
func issue2181F3RequireTaskFailureWait(t *testing.T, al *AgentLoop, sid string) string {
	t.Helper()
	lines := issue2181F3TaskFailureLines(t, al, sid)
	if len(lines) != 1 {
		t.Fatalf("B12: want exactly one \"Task execution failed:\" transcript line, got %d (%q)", len(lines), lines)
	}
	line := lines[0]
	catalogue := UserMessageForCode(CodeTurnTimedOut)
	if !strings.Contains(line, catalogue) {
		t.Errorf("B12: task failure line must carry the timeout catalogue sentence %q; got %q", catalogue, line)
	}
	if !issue2181F3WaitSentence.MatchString(line) {
		t.Errorf("B12: task failure line must include how long the call waited (\"The provider call waited N <unit>.\"); got %q", line)
	}
	return line
}

func issue2181F3TaskLineFailedRun(t *testing.T) {
	turnErr := issue2181F3TimeoutTurnErr(t)
	al, tk, sid := issue2181F3InProgressTask(t)
	step, _, redispatch := al.taskExecutor.finishRunTurn(
		context.Background(), tk, sid, "", turnErr, "", nil, &taskRunState{})
	if step != runStepFailedRun || redispatch != "" {
		t.Fatalf("B12: step=%v redispatch=%q, want a failed run that ends the task (attempt limit 1)", step, redispatch)
	}
	line := issue2181F3RequireTaskFailureWait(t, al, sid)
	final, getErr := al.taskStore.Get(tk.ID)
	if getErr != nil {
		t.Fatalf("B12: re-read the task: %v", getErr)
	}
	if final.Status != task.StatusFailed {
		t.Fatalf("B12: status=%q, want failed (result %q)", final.Status, final.Result)
	}
	if final.AttemptCount != 1 {
		t.Errorf("B12: attempt_count=%d, want 1 — a provider timeout breaks the run", final.AttemptCount)
	}
	if !issue2181F3WaitSentence.MatchString(final.Result) {
		t.Errorf("B12: the failed task result must name the wait; got %q", final.Result)
	}
	t.Logf("B12 failed-run transcript: %s", line)
}

func issue2181F3TaskLineRedirectEnd(t *testing.T) {
	turnErr := issue2181F3TimeoutTurnErr(t)
	al, tk, sid := issue2181F3InProgressTask(t)
	// Held Stop reason is an input, captured the way a redirect holds a Stop
	// (mark, hold, hand-off). It is not an observed product sentence.
	const heldReason = "Stopped: the person sent a new instruction"
	te := al.taskExecutor
	id := te.markRedirectStop(sid)
	t.Cleanup(func() { te.endRedirectStop(sid, id) })
	if !te.holdForRedirect(sid, tk.ID, heldReason) {
		t.Fatal("B12 arrange: the redirect did not hold the Stop")
	}
	const generation = 1
	te.holdRedirectAnswer(sid, generation, id)
	mark := te.takeRedirectAnswer(sid, generation)
	if mark == nil {
		t.Fatal("B12 arrange: the answering hand-off carried no redirect mark")
	}
	te.redirectRevived(sid, id)
	calls := 0
	redispatch := te.executeTaskRun(withRedirectAnswer(context.Background(), mark), tk, sid, "", nil,
		func(string) (string, error) {
			calls++
			return "", turnErr
		})
	if calls != 1 || redispatch != "" {
		t.Fatalf("B12: redirect answering calls=%d redispatch=%q, want the one answering turn and no restart", calls, redispatch)
	}
	line := issue2181F3RequireTaskFailureWait(t, al, sid)
	final, getErr := al.taskStore.Get(tk.ID)
	if getErr != nil {
		t.Fatalf("B12: re-read the task: %v", getErr)
	}
	if final.Status != task.StatusFailed {
		t.Fatalf("B12: status=%q, want failed (result %q)", final.Status, final.Result)
	}
	if final.Result != heldReason {
		t.Errorf("B12: redirect end result=%q, want the held Stop reason %q", final.Result, heldReason)
	}
	if final.AttemptCount != 0 {
		t.Errorf("B12: redirect end used %d attempts, want 0", final.AttemptCount)
	}
	t.Logf("B12 redirect-end transcript: %s", line)
}

func issue2181F3TaskLineStopHasNoWait(t *testing.T) {
	turnErr := issue2181F3StopTurnErr(t)
	al, tk, sid := issue2181F3InProgressTask(t)
	step, _, redispatch := al.taskExecutor.finishRunTurn(
		context.Background(), tk, sid, "", turnErr, "", nil, &taskRunState{})
	if step != runStepEnded || redispatch != "" {
		t.Fatalf("B12: a Stop must end the task with no restart; step=%v redispatch=%q", step, redispatch)
	}
	final, getErr := al.taskStore.Get(tk.ID)
	if getErr != nil {
		t.Fatalf("B12: re-read the task: %v", getErr)
	}
	// turn_canceled has no neutral twin, so the task surface uses the catalogue
	// sentence. The "Stopped: " prefix is the task loop's own stop result.
	want := "Stopped: " + UserMessageForCode(CodeTurnCanceled)
	if final.Status != task.StatusFailed {
		t.Fatalf("B12: status=%q, want failed (result %q)", final.Status, final.Result)
	}
	if final.Result != want {
		t.Errorf("B12: Stop result=%q, want %q", final.Result, want)
	}
	if strings.Contains(final.Result, "The provider call waited") {
		t.Errorf("FINDING: a Stop with no provider timeout recorded names a provider wait; got %q", final.Result)
	}
	if final.AttemptCount != 0 {
		t.Errorf("B12: a Stop used %d attempts, want 0", final.AttemptCount)
	}
	entries, readErr := al.GetSessionStore().ReadTranscript(sid)
	if readErr != nil {
		t.Fatalf("B12: read the run transcript: %v", readErr)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Content, "The provider call waited") {
			t.Errorf("FINDING: a Stop transcript names a provider wait: %q", entry.Content)
		}
	}
}
