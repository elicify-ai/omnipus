package agent

// Oracle: issue #2181 B12, comment line 579, and the CA ruling of 16 Dec 12:36Z.
// On a provider timeout, one fallback attempt, then the helper event and the
// task result name how long the last call waited ("The provider call waited
// N seconds."). Do not drop the helper with only "retry".
// The chat-path control must already pass on 36e20552b. On that commit the
// steered helper event already names the wait. The task result does not,
// and that missing wait is the RED leaf.

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// issue2181F3WaitSentence is the CA ruling's sentence. The number is not
// pinned: the ruling requires a number and a unit for the last call, not one
// rounded value and not the sum of the primary and the fallback.
var issue2181F3WaitSentence = regexp.MustCompile(`The provider call waited [0-9]+ (?:ms|second|seconds|minutes)\.`)

func TestIssue2181F3HelperWait(t *testing.T) {
	t.Run("control_chat_timeout_names_the_wait", issue2181F3HelperWaitChatControl)
	t.Run("helper_result_names_the_last_call_wait", issue2181F3HelperWaitResult)
}

// issue2181F3StallingPair is the issue's recipe: a stub provider that sleeps
// past the deadline, with one configured fallback. The 1 second timeout is
// the fixture's request_timeout, not a product default and not an elapsed
// assertion.
func issue2181F3StallingPair(t *testing.T) (*issue2181F3Peer, *issue2181F3Peer, *routing1340ReviewFixture) {
	t.Helper()
	stall := func(_ http.ResponseWriter, r *http.Request, _ map[string]any, _ int) {
		<-r.Context().Done()
	}
	primary, primaryURL := issue2181F3Endpoint(t, stall)
	backup, backupURL := issue2181F3Endpoint(t, stall)
	return primary, backup, newIssue2181F3Turn(t, primaryURL, backupURL, "", 1)
}

// issue2181F3RequireOneFallback counts attempts on the stub, not in product logs.
func issue2181F3RequireOneFallback(t *testing.T, primary, backup *issue2181F3Peer) {
	t.Helper()
	primaryN, backupN := len(primary.snapshot()), len(backup.snapshot())
	if primaryN != 1 || backupN != 1 {
		t.Fatalf("B12 premise: stub recorded primary=%d backup=%d HTTP requests; want exactly one primary call and one fallback attempt", primaryN, backupN)
	}
}

func issue2181F3HelperWaitChatControl(t *testing.T) {
	primary, backup, f := issue2181F3StallingPair(t)
	f.rf.response, f.rf.err = f.rt.callProviderOnce(f.rf.callMessages, nil)
	if f.rf.err == nil || f.rf.response != nil {
		t.Fatalf("control premise: response=%+v err=%v, want a provider timeout", f.rf.response, f.rf.err)
	}
	issue2181F3RequireOneFallback(t, primary, backup)
	payload, _ := issue2181F3Notice(t, f)
	if !issue2181F3WaitSentence.MatchString(payload.Message) {
		t.Errorf("control: chat timeout must name the wait (The provider call waited N <unit>); got %q", payload.Message)
	}
}

func issue2181F3HelperWaitResult(t *testing.T) {
	primary, backup, f := issue2181F3StallingPair(t)
	f.rf.response, f.rf.err = f.rt.callProviderOnce(f.rf.callMessages, nil)
	if f.rf.err == nil || f.rf.response != nil {
		t.Fatalf("B12 premise: response=%+v err=%v, want a provider timeout", f.rf.response, f.rf.err)
	}
	issue2181F3RequireOneFallback(t, primary, backup)
	if flow := f.rr.handleProviderResponse(); flow != agentLoopRunTurnResponseReturn {
		t.Fatalf("B12 premise: provider response flow=%v, want the turn to return", flow)
	}
	runErr := f.rr.ret1
	if runErr == nil {
		t.Fatal("B12 premise: the turn returned no error")
	}

	// Task result sentence. task_run_loop.go::finishRunTurn publishes
	// "execution error: " + turnErrorUserText for a failed attempt.
	taskResult := "execution error: " + turnErrorUserText(runErr)

	// Helper event text. steer_completion.go::completionDisposition builds the
	// failure reason; completionMessage puts it on the child-to-parent error;
	// helper_event_delivery.go::deliverySummary is the helper event text.
	outcome, _, failureReason := completionDisposition(turnResult{status: TurnEndStatusError}, runErr, "")
	msg, err := f.al.completionMessage(&session.LifecycleRecord{
		SessionID: "b12-helper", AgentID: "b12-helper-agent",
	}, outcome, "", failureReason)
	if err != nil {
		t.Fatalf("B12 premise: could not build the helper completion message: %v", err)
	}
	helperEvent := deliverySummary(msg)
	t.Logf("B12 task result: %s", taskResult)
	t.Logf("B12 helper event: %s", helperEvent)

	issue2181F3RequireWaitNotOnlyRetry(t, "task result", taskResult)
	issue2181F3RequireWaitNotOnlyRetry(t, "helper event", helperEvent)
}

// issue2181F3RequireWaitNotOnlyRetry fails when the surface omits the wait
// sentence, including when the only advice left is "retry".
func issue2181F3RequireWaitNotOnlyRetry(t *testing.T, surface, text string) {
	t.Helper()
	if issue2181F3WaitSentence.MatchString(text) {
		return
	}
	t.Errorf("B12: %s must include how long the last provider call waited (\"The provider call waited N <unit>.\"); got %q", surface, text)
	if strings.Contains(strings.ToLower(text), "retry") {
		t.Errorf("B12: %s dropped the helper with only retry and no wait; got %q", surface, text)
	}
}
