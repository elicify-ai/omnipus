package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// #2487 (FR-002 and the nested-helper acceptance brief): a helper that
// ended its first turn waiting on a descendant must not publish that turn's
// waiting text just because the descendant finished during the save wait.
func TestChatSaving2487NestedHelperFinalSaveRunsOneFollowup(t *testing.T) {
	const (
		waitingText = "I am waiting for the garden count."
		innerAnswer = "The garden has four apple trees."
		finalAnswer = "The completed count is four apple trees."
		guard       = 10 * time.Second // Deadlock guard, not an ordering or latency oracle.
	)
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	t.Setenv("OMNIPUS_MAX_PARALLEL_AGENTS", "")
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	al.GetConfig().Performance.MaxParallelAgents = 2  // Two real concurrent helpers.
	al.GetConfig().Performance.MaxDelegationDepth = 2 // Parent -> outer -> inner.
	p := &r1CompletionProvider{
		answers: []string{waitingText, innerAnswer, finalAnswer},
		entered: make(chan int, 3),
		release: []chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})},
	}
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("SETUP: registered test agent is missing")
	}
	inst.Provider = p
	parentID := newTestSteeringSession(t, al, "ws-1")
	outer := g1LaunchQueuedChild(t, al, parentID, "save-wait-2487-outer")

	type waitDecision struct{ captured, waiting bool }
	paused := make(chan waitDecision, 1)
	release := make(chan struct{})
	var releaseOnce, pauseOnce sync.Once
	resumeOuter := func() { releaseOnce.Do(func() { close(release) }) }
	previous := steeredAfterTurnSaveTestHook
	steeredAfterTurnSaveTestHook = func(id string, captured, waiting bool) {
		if id == outer.SessionID {
			pauseOnce.Do(func() {
				paused <- waitDecision{captured, waiting}
				<-release
			})
		}
	}
	t.Cleanup(func() {
		resumeOuter()
		p.openAll()
		joinGoalFixtureRuns(t, al)
		steeredAfterTurnSaveTestHook = previous
	})

	dispatchChild(t, al, outer.SessionID, outer.Generation, true)
	r1AwaitProvider(t, p, 0) // The outer provider is still in its first turn.
	inner := g1LaunchQueuedChild(t, al, outer.SessionID, "save-wait-2487-inner")
	dispatchChild(t, al, inner.SessionID, inner.Generation, true)
	r1AwaitProvider(t, p, 1) // The inner provider cannot finish until explicitly released.
	p.open(0)

	select {
	case got := <-paused:
		t.Logf("outer save wait reached before inner release: captured=%t waiting=%t", got.captured, got.waiting)
		if !got.captured || !got.waiting {
			// Keep running on base: the absent snapshot is not the behavioral RED proof.
			t.Errorf("outer pre-save decision at pause: captured=%t waiting=%t; want captured=true waiting=true", got.captured, got.waiting)
		}
	case <-time.After(guard):
		t.Fatal("SETUP: outer did not reach the post-save pause with the inner provider held")
	}

	// The first turn no longer accepts inline input. Observe its real queued
	// bus wake, then drive the original envelope through the normal consumer
	// after the initial completion tail has had its chance to send to parent.
	p.open(1)
	var wake bus.InboundMessage
	select {
	case wake = <-al.bus.InboundChan():
	case <-time.After(guard):
		t.Fatal("SETUP: inner completion did not put a real wake on the inbound queue while outer was paused")
	}
	wantWakeID := fmt.Sprintf("%s:%d:final", inner.SessionID, inner.Generation)
	if wake.Channel != "system" || wake.AsyncTranscriptSessionID != outer.SessionID ||
		inboundMetadata(wake, "steer_message_id") != wantWakeID ||
		inboundMetadata(wake, "steer_generation") != fmt.Sprint(outer.Generation) || !strings.Contains(wake.Content, innerAnswer) {
		t.Fatalf("SETUP: queued wake = channel %q recipient %q message %q generation %q text %q; want system wake to %q, id %q, generation %d, carrying %q",
			wake.Channel, wake.AsyncTranscriptSessionID, inboundMetadata(wake, "steer_message_id"),
			inboundMetadata(wake, "steer_generation"), wake.Content, outer.SessionID, wantWakeID, outer.Generation, innerAnswer)
	}
	if got := rootReopenedRecord(t, al, inner.SessionID); got.State != session.LifecycleCompleted {
		t.Fatalf("SETUP: inner state when its wake was queued = %q; want completed", got.State)
	}
	t.Logf("before outer release, received inner's real inbound queue item: recipient=%s id=%s generation=%d content=%q",
		outer.SessionID, wantWakeID, outer.Generation, wake.Content)

	resumeOuter()
	joinGoalFixtureRuns(t, al)
	beforeFollowup := nestedWait2487ParentAnswers(t, al, parentID, outer.SessionID)
	if len(beforeFollowup) != 0 {
		t.Errorf("outer first completion sent parent answers before the queued wake ran: got %q; want none (waiting text must never reach parent)", beforeFollowup)
	}

	p.open(2)
	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if _, err := al.processSystemMessage(ctx, wake); err != nil {
		t.Errorf("consume real queued inner wake: %v; want one successful follow-up", err)
	}
	joinGoalFixtureRuns(t, al)

	requests := p.Requests()
	if len(requests) != 3 { // One model call in each original turn; exactly one in the follow-up.
		t.Errorf("follow-up model calls = %d; want exactly 1 beyond the two original turns", len(requests)-2)
	}
	if len(requests) >= 3 {
		count := 0
		for _, msg := range requests[2] {
			if msg.Role == "user" && !msg.Volatile {
				count += strings.Count(msg.Content, innerAnswer)
			}
		}
		if count != 1 {
			t.Errorf("inner result occurrences in follow-up's user input = %d; want 1", count)
		}
	}
	if got := nestedWait2487ParentAnswers(t, al, parentID, outer.SessionID); len(got) != 1 || got[0] != finalAnswer {
		t.Errorf("exact parent handbacks = %q; want [%q] only", got, finalAnswer)
	}
	if got := rootReopenedRecord(t, al, outer.SessionID); got.State != session.LifecycleCompleted || !got.Terminal() {
		t.Errorf("outer durable state = %q; want completed, not left running", got.State)
	}
	if al.liveTurnForSession(outer.SessionID) != nil || al.steeredAdmissionHeld(outer.SessionID) != nil {
		t.Error("outer still has a live turn or an execution slot after final delivery")
	}
}

func nestedWait2487ParentAnswers(t *testing.T, al *AgentLoop, parentID, outerID string) []string {
	t.Helper()
	msgs, _, more, err := al.GetMessageInboxStore().Drain(parentID, outerID, "", 10)
	if err != nil || more {
		t.Fatalf("read parent's real inbox: more=%t error=%v", more, err)
	}
	var answers []string
	if len(msgs) > 0 {
		answers = make([]string, 0, len(msgs))
	}
	for _, msg := range msgs {
		handback, err := msg.AsSessionMessageHandback()
		if err != nil || handback.Mode != generated.SessionMessageHandbackModeFinal || handback.SessionId != outerID {
			t.Errorf("parent delivery from outer = %+v, error=%v; want a final handback from %q", handback, err, outerID)
		}
		answers = append(answers, handback.ResultSoFar)
	}
	return answers
}
