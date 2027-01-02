package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Issue #1215 (founder decision 2026-10-07, option 1): a final handback
// delivered in THIS execution makes a later deadline error end the helper as
// completed with that result — never a second stop/failure notice.
//
// Issue #1306 removed the session lifetime budget, so the deadline error these
// tests inject (context.DeadlineExceeded) now stands for a provider request
// timeout, the only remaining source. Without a handback such an error is an
// ordinary failure with its real cause — never a "timeout" stop.

func admitExecution(t *testing.T, al *AgentLoop, id, runID string) *session.LifecycleRecord {
	t.Helper()
	if err := al.GetSessionLifecycleStore().Mutate(id, func(r *session.LifecycleRecord) error {
		r.ExecutionID = &session.ExecutionIdentity{RunID: runID, BootSeq: al.bootEpochFor()}
		r.State = session.LifecycleRunning
		return nil
	}); err != nil {
		t.Fatalf("admit execution %s: %v", runID, err)
	}
	rec, err := al.GetSessionLifecycleStore().Load(id)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return rec
}

func sendFinalHandback(t *testing.T, al *AgentLoop, childID, result string) {
	t.Helper()
	tool := tools.NewMessageParentTool(al.getUpwardDeliverer(), al.GetSessionLifecycleStore())
	tool.SetSessionMessagingEnabled(func() bool { return true })
	ctx := tools.WithDelegateSessionID(tools.WithTranscriptSessionID(context.Background(), childID), childID)
	res := tool.Execute(ctx, map[string]any{"kind": "handback", "mode": "final", "result_so_far": result})
	if res.IsError {
		t.Fatalf("message_parent handback: %s", res.ForLLM)
	}
}

// parentNoticeTexts returns every child-authored message text in the parent's inbox.
func parentNoticeTexts(t *testing.T, al *AgentLoop, parent, child string) []string {
	t.Helper()
	entries, err := al.GetMessageInboxStore().Entries(parent)
	if err != nil {
		t.Fatalf("Entries: %v", err)
	}
	var texts []string
	for _, e := range entries {
		if e.Kind != session.InboxEntryMessage || e.Message == nil {
			continue
		}
		raw, _ := e.Message.MarshalJSON()
		var f map[string]any
		if json.Unmarshal(raw, &f) != nil || f["session_id"] != child {
			continue
		}
		texts = append(texts, string(raw))
	}
	return texts
}

func mustLoadRec(t *testing.T, al *AgentLoop, id string) *session.LifecycleRecord {
	t.Helper()
	rec, err := al.GetSessionLifecycleStore().Load(id)
	if err != nil {
		t.Fatalf("Load(%s): %v", id, err)
	}
	return rec
}

func TestTimeoutAfterFinalHandback_CompletesWithHandbackResultAndNoTimeoutNotice(t *testing.T) {
	t.Run("the error alone", func(t *testing.T) {
		timeoutAfterFinalHandbackCompletes(t, turnResult{})
	})
	// The real exit of a timed-out turn returns its failed status as well.
	t.Run("the error and the failed status", func(t *testing.T) {
		timeoutAfterFinalHandbackCompletes(t, turnResult{status: TurnEndStatusError, turnFailed: true})
	})
}

func timeoutAfterFinalHandbackCompletes(t *testing.T, result turnResult) {
	t.Helper()
	al, cleanup := newSteerAL(t)
	defer cleanup()
	parent := newTestSteeringSession(t, al, "ws-1215-a")
	child := u1LaunchChild(t, al, parent, "t1215-a")
	wireSteerCompletionDeps(t, al)
	rec := admitExecution(t, al, child.SessionID, "run-a")

	sendFinalHandback(t, al, child.SessionID, "RESULT-MARKER-1215")
	if err := al.completeSteeredTurn(context.Background(), rec, result, context.DeadlineExceeded); err != nil {
		t.Fatalf("completeSteeredTurn(deadline): %v", err)
	}

	got := mustLoadRec(t, al, child.SessionID)
	if got.State != session.LifecycleCompleted {
		t.Fatalf("handed-back child after a timeout = %q (stop note %+v), want completed", got.State, got.StopNote)
	}
	for _, text := range parentNoticeTexts(t, al, parent, child.SessionID) {
		if strings.Contains(text, "stopped_child") || strings.Contains(text, "cause: timeout") || strings.Contains(text, "timeout:") {
			t.Errorf("parent received a timeout/stopped notice for a handed-back child: %s", text)
		}
	}
	if !strings.Contains(strings.Join(parentNoticeTexts(t, al, parent, child.SessionID), "\n"), "RESULT-MARKER-1215") {
		t.Errorf("the handback result never reached the parent")
	}
}

// A Stop wins: an aborted turn is never turned into a finished one.
func TestTimeoutAfterFinalHandback_AbortedTurnKeepsItsStatus(t *testing.T) {
	al, cleanup := newSteerAL(t)
	defer cleanup()
	parent := newTestSteeringSession(t, al, "ws-2486-abort")
	child := u1LaunchChild(t, al, parent, "t2486-abort")
	wireSteerCompletionDeps(t, al)
	rec := admitExecution(t, al, child.SessionID, "run-abort")
	sendFinalHandback(t, al, child.SessionID, "RESULT-MARKER-ABORT")

	aborted := turnResult{status: TurnEndStatusAborted}
	require.NoError(t, al.completeSteeredTurn(context.Background(), rec, aborted, context.DeadlineExceeded))
	got := mustLoadRec(t, al, child.SessionID)
	require.NotEqual(t, session.LifecycleCompleted, got.State, "an aborted turn is not a finished one")
}

// toolCutOutOfTime lets a real hard cut run out of time while the save of its
// call's end hangs, and returns what the real tool exit then hands to the
// helper's completion.
func toolCutOutOfTime(t *testing.T) (turnResult, error) {
	t.Helper()
	f := newUAT6cTranscriptFixture(t)
	ex := f.begin(t)
	ex.rx.rr.rq.ri.rf.rt.al.eventBus = NewEventBus()
	atSave, unblock := make(chan string, 1), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	session.SetToolCallSettleHoldForTest(func(store *session.UnifiedStore, sid string, _ session.ArchiveAddress, id session.ToolCallID, status string) {
		if store != f.store || sid != f.sid || id != uat6cCall {
			return
		}
		select {
		case atSave <- status:
		default:
		}
		<-unblock
	})
	t.Cleanup(func() {
		release()
		uat6cReceive(t, ex.started.endDone, "the released save of the cut")
		session.SetToolCallSettleHoldForTest(nil)
	})
	require.True(t, f.ts.requestHardAbort(), "instrument: the hard cut starts")
	require.Equal(t, "cancelled", uat6cReceive(t, atSave, "the cut's own save"), "instrument: the cut hangs in its save")

	flow := ex.abortToolDispatch("tool_result")
	require.Equal(t, agentLoopRunTurnToolsExecuteReturn, flow)
	var notSaved *messageNotSavedError
	require.ErrorAs(t, ex.rx.ret1, &notSaved, "instrument: the cut ran out of time during its save")
	return ex.rx.ret0, ex.rx.ret1
}

// A helper that has handed over its final answer stays finished when its hard
// cut then runs out of time in a save that hangs. The first case has the cut's
// error only, like the cases above. The second also has the failed status that
// the real exit returns with it.
func TestTimeoutAfterFinalHandback_ToolCutOutOfTime_StaysCompleted(t *testing.T) {
	cutResult, cutErr := toolCutOutOfTime(t)
	for _, tc := range []struct {
		name   string
		result turnResult
	}{
		{"the error of the cut", turnResult{}},
		{"the whole result of the cut turn", cutResult},
	} {
		t.Run(tc.name, func(t *testing.T) {
			al, cleanup := newSteerAL(t)
			defer cleanup()
			parent := newTestSteeringSession(t, al, "ws-2486-cut")
			child := u1LaunchChild(t, al, parent, "t2486-cut")
			wireSteerCompletionDeps(t, al)
			rec := admitExecution(t, al, child.SessionID, "run-cut")
			sendFinalHandback(t, al, child.SessionID, "RESULT-MARKER-2486")

			require.NoError(t, al.completeSteeredTurn(context.Background(), rec, tc.result, cutErr))

			got := mustLoadRec(t, al, child.SessionID)
			require.Equal(t, session.LifecycleCompleted, got.State,
				"a helper that handed over its answer stays finished; failed reason %q, stop note %+v", got.FailedReason, got.StopNote)
			notices := strings.Join(parentNoticeTexts(t, al, parent, child.SessionID), "\n")
			require.Contains(t, notices, "RESULT-MARKER-2486", "the parent keeps the handed-over answer")
			for _, bad := range []string{"failed:", "stopped_child", "cause: timeout", "couldn't save"} {
				require.NotContains(t, notices, bad, "the parent gets no second, failed ending")
			}
		})
	}
}

// emptyJoinMultiError is an error whose Unwrap reports a joined cause list
// with no causes at all.
type emptyJoinMultiError struct{}

func (emptyJoinMultiError) Error() string { return "joined from no causes" }

func (emptyJoinMultiError) Unwrap() []error { return []error{} }

// #2487: a handback can absorb a deadline, not a save failure joined with it.
func TestOnlyHandbackDeadline_RejectsJoinedSaveFailure(t *testing.T) {
	saveRefused := errors.New("transcript save refused")
	mixed := errors.Join(context.DeadlineExceeded, saveRefused)
	nested := errors.Join(errToolCutTimeLimit, mixed)
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"mixed join", mixed, false},
		{"nested mixed join", nested, false},
		{"wrapped mixed join", fmt.Errorf("settle tool call: %w", nested), false},
		{"wrapped deadline-only join", fmt.Errorf("settle tool call: %w", errors.Join(context.DeadlineExceeded, errToolCutTimeLimit)), true},
		{"join with no causes", emptyJoinMultiError{}, false},
		{"wrapped join with no causes", fmt.Errorf("settle tool call: %w", emptyJoinMultiError{}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, onlyHandbackDeadline(tc.err), "classification of %v", tc.err)
		})
	}
}

func TestDeadlineErrorWithoutHandback_FailsWithRealCauseNotTimeoutStop(t *testing.T) {
	al, cleanup := newSteerAL(t)
	defer cleanup()
	parent := newTestSteeringSession(t, al, "ws-1215-b")
	child := u1LaunchChild(t, al, parent, "t1215-b")
	wireSteerCompletionDeps(t, al)
	rec := admitExecution(t, al, child.SessionID, "run-b")

	if err := al.completeSteeredTurn(context.Background(), rec, turnResult{}, context.DeadlineExceeded); err != nil {
		t.Fatalf("completeSteeredTurn(deadline): %v", err)
	}
	got := mustLoadRec(t, al, child.SessionID)
	if got.State != session.LifecycleFailed {
		t.Fatalf("child after a provider deadline error = %q (stop note %+v), want failed with the real cause", got.State, got.StopNote)
	}
	if got.StopNote != nil {
		t.Fatalf("child after a provider deadline error carries stop note %+v, want none (no lifetime-limit stop, #1306)", got.StopNote)
	}
	// SFH F2: preserve the real timeout classification, never raw wrapped
	// provider text in durable handbacks. This is not a lifetime-limit Stop.
	if want := "failed: " + UserMessageForCode(CodeTurnTimedOut); got.FailedReason != want || strings.Contains(got.FailedReason, "lifetime") {
		t.Fatalf("failed reason = %q, want exact translated timeout %q and no lifetime-limit wording", got.FailedReason, want)
	}
}

func TestResumeAfterTimeoutThenHandback_CompletesAndOldHandbackDoesNotLeak(t *testing.T) {
	al, cleanup := newSteerAL(t)
	defer cleanup()
	parent := newTestSteeringSession(t, al, "ws-1215-c")
	child := u1LaunchChild(t, al, parent, "t1215-c")
	wireSteerCompletionDeps(t, al)

	// Execution 1 hands back, then is stopped by something other than the
	// deadline path (a plain cancel), so its mark must NOT cover execution 2.
	rec1 := admitExecution(t, al, child.SessionID, "run-c1")
	sendFinalHandback(t, al, child.SessionID, "FIRST-RUN-RESULT")
	if err := al.completeSteeredTurn(context.Background(), rec1, turnResult{}, context.Canceled); err != nil {
		t.Fatalf("completeSteeredTurn(cancel): %v", err)
	}
	if st := mustLoadRec(t, al, child.SessionID).State; st != session.LifecycleStopped {
		t.Fatalf("precondition: cancelled execution = %q, want stopped", st)
	}
	if _, err := al.steerCanceller().Revive(context.Background(), child.SessionID, steer.Principal{Kind: steer.PrincipalKindHuman, ID: "dan"}); err != nil {
		t.Fatalf("Revive: %v", err)
	}

	// Execution 2 hits a deadline error WITHOUT its own handback: failed, not
	// completed — an earlier execution's handback must not cover it.
	rec2 := admitExecution(t, al, child.SessionID, "run-c2")
	if err := al.completeSteeredTurn(context.Background(), rec2, turnResult{}, context.DeadlineExceeded); err != nil {
		t.Fatalf("completeSteeredTurn(deadline, no handback in this execution): %v", err)
	}
	if got := mustLoadRec(t, al, child.SessionID); got.State != session.LifecycleFailed {
		t.Fatalf("execution 2 without its own handback = %q %+v, want failed: an earlier execution's handback must not cover it", got.State, got.StopNote)
	}

	// Resume after the failure, hand back in the new execution, hit a deadline error again.
	if _, err := al.steerCanceller().Revive(context.Background(), child.SessionID, steer.Principal{Kind: steer.PrincipalKindHuman, ID: "dan"}); err != nil {
		t.Fatalf("Revive after failure: %v", err)
	}
	rec3 := admitExecution(t, al, child.SessionID, "run-c3")
	sendFinalHandback(t, al, child.SessionID, "RESUMED-RESULT")
	if err := al.completeSteeredTurn(context.Background(), rec3, turnResult{}, context.DeadlineExceeded); err != nil {
		t.Fatalf("completeSteeredTurn(deadline after handback): %v", err)
	}
	if got := mustLoadRec(t, al, child.SessionID); got.State != session.LifecycleCompleted {
		t.Fatalf("resumed child that handed back then timed out = %q, want completed", got.State)
	}
}

// ---- review round (#1215): edge cases of the completion mark ----

type failMutateLifecycle struct{ *session.LifecycleStore }

func (failMutateLifecycle) Mutate(string, func(*session.LifecycleRecord) error) error {
	return errors.New("simulated lifecycle write failure")
}

func setHandbackMark(t *testing.T, al *AgentLoop, id string, mark session.FinalHandbackMark) {
	t.Helper()
	if err := al.GetSessionLifecycleStore().Mutate(id, func(r *session.LifecycleRecord) error {
		r.FinalHandback = &mark
		return nil
	}); err != nil {
		t.Fatalf("set mark: %v", err)
	}
}

// A goal-bearing session ends through the goal loop, never through the mark.
func TestHandbackMark_GoalSessionIsExcluded(t *testing.T) {
	al, _ := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	lifecycle := session.NewLifecycleStore(t.TempDir())
	al.SetSessionMessagingStores(session.NewMessageInboxStore(t.TempDir()), lifecycle)
	wireSteerCompletionDeps(t, al)
	parentMeta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "native-agent")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	rec := stampG5ExitedExecution(t, al, launchGoalBearingChild947(t, al, parentMeta.ID, "call-1215-goal"))
	setHandbackMark(t, al, rec.SessionID, session.FinalHandbackMark{
		RunID: rec.ExecutionID.RunID, BootSeq: rec.ExecutionID.BootSeq, Result: "GOAL-CHILD-RESULT",
	})
	rec = mustLoadRec(t, al, rec.SessionID)

	if err := al.completeSteeredTurn(context.Background(), rec, turnResult{}, context.DeadlineExceeded); err != nil {
		t.Fatalf("completeSteeredTurn: %v", err)
	}
	// The handback mark never applies to a goal child: a deadline error is
	// an ordinary failure for it (no lifetime-limit stop since #1306).
	got := mustLoadRec(t, al, rec.SessionID)
	if got.State != session.LifecycleFailed || got.StopNote != nil {
		t.Fatalf("goal-bearing session after a deadline error = %q %+v, want failed with no stop note — the handback mark must not apply to it", got.State, got.StopNote)
	}
}

func TestHandbackMark_EmptyResultSetsNoMark(t *testing.T) {
	al, cleanup := newSteerAL(t)
	defer cleanup()
	parent := newTestSteeringSession(t, al, "ws-1215-empty")
	child := u1LaunchChild(t, al, parent, "t1215-empty")
	wireSteerCompletionDeps(t, al)
	admitExecution(t, al, child.SessionID, "run-empty")

	tool := tools.NewMessageParentTool(al.getUpwardDeliverer(), al.GetSessionLifecycleStore())
	tool.SetSessionMessagingEnabled(func() bool { return true })
	ctx := tools.WithDelegateSessionID(tools.WithTranscriptSessionID(context.Background(), child.SessionID), child.SessionID)
	tool.Execute(ctx, map[string]any{"kind": "handback", "mode": "final", "result_so_far": "   "})
	if got := mustLoadRec(t, al, child.SessionID); got.FinalHandback != nil {
		t.Fatalf("an empty final handback set a completion mark: %+v", got.FinalHandback)
	}
}

// The mark is keyed to RunID AND BootSeq: the same RunID from another boot is inert.
func TestHandbackMark_SameRunIDEarlierBootSeqIsInert(t *testing.T) {
	al, cleanup := newSteerAL(t)
	defer cleanup()
	parent := newTestSteeringSession(t, al, "ws-1215-boot")
	child := u1LaunchChild(t, al, parent, "t1215-boot")
	wireSteerCompletionDeps(t, al)
	rec := admitExecution(t, al, child.SessionID, "run-boot")
	setHandbackMark(t, al, child.SessionID, session.FinalHandbackMark{
		RunID: "run-boot", BootSeq: rec.ExecutionID.BootSeq + 1, Result: "OTHER-BOOT-RESULT",
	})
	rec = mustLoadRec(t, al, child.SessionID)

	if err := al.completeSteeredTurn(context.Background(), rec, turnResult{}, context.DeadlineExceeded); err != nil {
		t.Fatalf("completeSteeredTurn: %v", err)
	}
	// Not completed by the other boot's mark: the deadline error is an
	// ordinary failure (no lifetime-limit stop since #1306).
	if got := mustLoadRec(t, al, child.SessionID); got.State != session.LifecycleFailed {
		t.Fatalf("a mark from another boot completed the child (state %q); want failed", got.State)
	}
}

// A failed mark write must be visible to the child, and the handback itself
// still counts as delivered (no error result that would invite a re-send).
func TestHandbackMark_SaveFailureIsVisibleInToolResult(t *testing.T) {
	al, cleanup := newSteerAL(t)
	defer cleanup()
	parent := newTestSteeringSession(t, al, "ws-1215-fail")
	child := u1LaunchChild(t, al, parent, "t1215-fail")
	wireSteerCompletionDeps(t, al)
	admitExecution(t, al, child.SessionID, "run-fail")

	tool := tools.NewMessageParentTool(al.getUpwardDeliverer(), failMutateLifecycle{al.GetSessionLifecycleStore()})
	tool.SetSessionMessagingEnabled(func() bool { return true })
	ctx := tools.WithDelegateSessionID(tools.WithTranscriptSessionID(context.Background(), child.SessionID), child.SessionID)
	res := tool.Execute(ctx, map[string]any{"kind": "handback", "mode": "final", "result_so_far": "DONE-1215"})
	if res.IsError {
		t.Fatalf("a delivered handback must not become an error result: %s", res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "WAS delivered") || !strings.Contains(res.ForLLM, "completion mark could not be saved") {
		t.Fatalf("tool result must say the mark was not saved, got: %s", res.ForLLM)
	}
}

// FACT for the founder (not an endorsement), measured here: a steer sent into
// a LIVE turn after a final handback joins the SAME execution — no new RunID —
// so the mark stays valid. Completion then does NOT complete over the queued
// steer: it returns errCompleteSteeringPending and the child stays running so
// the steer is consumed. (What happens if the continuation turn itself then
// dies by deadline was not measured: by code reading the mark is still valid,
// so it would complete with the first handback's result.)
func TestHandbackMark_SteerIntoLiveTurnKeepsExecutionAndDefersCompletion(t *testing.T) {
	al, cleanup := newSteerAL(t)
	defer cleanup()
	parent := newTestSteeringSession(t, al, "ws-1215-steer")
	child := u1LaunchChild(t, al, parent, "t1215-steer")
	wireSteerCompletionDeps(t, al)
	admitExecution(t, al, child.SessionID, "run-steer")
	sendFinalHandback(t, al, child.SessionID, "FIRST-RESULT")

	if _, _, err := al.EnqueueSteeringMessageWithStatus(child.SessionID, child.AgentID,
		providers.Message{Role: "user", Content: "one more thing"}, ""); err != nil {
		t.Fatalf("steer: %v", err)
	}
	after := mustLoadRec(t, al, child.SessionID)
	if after.ExecutionID == nil || after.ExecutionID.RunID != "run-steer" {
		t.Fatalf("steer into a live turn changed the execution: %+v", after.ExecutionID)
	}
	if res, ok := after.FinalHandbackThisExecution(); !ok || res != "FIRST-RESULT" {
		t.Fatalf("mark after the steer = %q ok=%v", res, ok)
	}
	err := al.completeSteeredTurn(context.Background(), after, turnResult{}, context.DeadlineExceeded)
	if !errors.Is(err, errCompleteSteeringPending) {
		t.Fatalf("completion over a queued steer = %v, want errCompleteSteeringPending", err)
	}
	if got := mustLoadRec(t, al, child.SessionID); got.State != session.LifecycleRunning {
		t.Fatalf("state after the deferred completion = %q, want running (steer must be consumed first)", got.State)
	}
}
