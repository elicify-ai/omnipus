package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// FR-002 (#2487): a descendant result arriving at the end of the outer
// helper's save wait runs one follow-up; only that answer goes to its parent.
func TestChatSaving2487LiveWakeConsumerDeliversOnlyFollowupFinal(t *testing.T) {
	const (
		waitingText = "I am waiting for the seed count."
		innerAnswer = "The tray contains seven sunflower seeds."
		finalAnswer = "The confirmed count is seven sunflower seeds."
		guard       = 10 * time.Second // Deadlock guard, not an ordering assertion.
	)
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	t.Setenv("OMNIPUS_MAX_PARALLEL_AGENTS", "")
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	al.GetConfig().Performance.MaxParallelAgents = 2
	al.GetConfig().Performance.MaxDelegationDepth = 2
	provider := &r1CompletionProvider{
		answers: []string{waitingText, innerAnswer, finalAnswer},
		entered: make(chan int, 3),
		release: []chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})},
	}
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("SETUP: registered test agent is missing")
	}
	inst.Provider = provider
	parentID := newTestSteeringSession(t, al, "ws-1")
	outer := g1LaunchQueuedChild(t, al, parentID, "live-consumer-2487-outer")

	type saveDecision struct{ captured, waiting bool }
	paused := make(chan saveDecision, 1)
	release := make(chan struct{})
	var pauseOnce, releaseOnce sync.Once
	resume := func() { releaseOnce.Do(func() { close(release) }) }
	oldSaveHook, oldWakeHook := steeredAfterTurnSaveTestHook, steeredWakeBeforeAdmissionTestHook
	steeredAfterTurnSaveTestHook = func(id string, captured, waiting bool) {
		if id == outer.SessionID {
			pauseOnce.Do(func() {
				paused <- saveDecision{captured, waiting}
				<-release
			})
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var consumerDone chan struct{}
	t.Cleanup(func() {
		resume()
		provider.openAll()
		cancel()
		if consumerDone != nil {
			select {
			case <-consumerDone:
			case <-time.After(guard):
				t.Fatal("cleanup: real wake consumer did not exit after releasing all gates and cancelling")
			}
		}
		joinGoalFixtureRuns(t, al)
		steeredAfterTurnSaveTestHook, steeredWakeBeforeAdmissionTestHook = oldSaveHook, oldWakeHook
	})

	dispatchChild(t, al, outer.SessionID, outer.Generation, true)
	r1AwaitProvider(t, provider, 0)
	inner := g1LaunchQueuedChild(t, al, outer.SessionID, "live-consumer-2487-inner")
	dispatchChild(t, al, inner.SessionID, inner.Generation, true)
	r1AwaitProvider(t, provider, 1)
	provider.open(0)
	select {
	case got := <-paused:
		t.Logf("first outer save wait reached before inner release: captured=%t waiting=%t", got.captured, got.waiting)
		if !got.captured || !got.waiting {
			t.Errorf("outer pre-save decision at pause: captured=%t waiting=%t; want captured=true waiting=true", got.captured, got.waiting)
		}
	case <-time.After(guard):
		t.Fatal("SETUP: outer did not reach its post-save pause with the inner provider held")
	}

	provider.open(1)
	var wake bus.InboundMessage
	select {
	case wake = <-al.bus.InboundChan():
	case <-time.After(guard):
		t.Fatal("SETUP: inner result did not reach the inbound queue while outer was paused")
	}
	wantWakeID := fmt.Sprintf("%s:%d:final", inner.SessionID, inner.Generation)
	if wake.Channel != "system" || wake.AsyncTranscriptSessionID != outer.SessionID ||
		inboundMetadata(wake, "steer_message_id") != wantWakeID ||
		inboundMetadata(wake, "steer_generation") != fmt.Sprint(outer.Generation) || !strings.Contains(wake.Content, innerAnswer) {
		t.Fatalf("SETUP: inbound wake = channel %q recipient %q message %q generation %q text %q; want system wake to %q, id %q, generation %d, carrying %q",
			wake.Channel, wake.AsyncTranscriptSessionID, inboundMetadata(wake, "steer_message_id"),
			inboundMetadata(wake, "steer_generation"), wake.Content, outer.SessionID, wantWakeID, outer.Generation, innerAnswer)
	}
	if got := rootReopenedRecord(t, al, inner.SessionID); got.State != session.LifecycleCompleted {
		t.Fatalf("SETUP: inner at publication = %q; want completed", got.State)
	}
	t.Logf("received real inbound queue item while outer held: recipient=%s id=%s generation=%d content=%q",
		outer.SessionID, wantWakeID, outer.Generation, wake.Content)

	entered := make(chan struct{})
	var enteredOnce sync.Once
	steeredWakeBeforeAdmissionTestHook = func(id, messageID string) {
		if id == outer.SessionID && messageID == wantWakeID {
			enteredOnce.Do(func() { close(entered) })
		}
	}
	var consumeErr error
	consumerDone = make(chan struct{})
	go func() {
		defer close(consumerDone)
		_, consumeErr = al.processSystemMessage(ctx, wake)
	}()
	select {
	case <-entered:
		t.Logf("real wake consumer reached admission before outer release: recipient=%s id=%s", outer.SessionID, wantWakeID)
	case <-consumerDone:
		// If it signalled entry and then exited, the route receipt still exists.
		select {
		case <-entered:
			t.Logf("real wake consumer reached admission and returned before outer release: recipient=%s id=%s", outer.SessionID, wantWakeID)
		default:
			t.Fatalf("SETUP: consumer exited without entering real wake admission: %v", consumeErr)
		}
	case <-time.After(guard):
		t.Fatal("SETUP: real wake admission did not observe the inner result while outer was held")
	}
	// The consumer may still be waiting on the outer execution. Never join it
	// with the gate closed, and do not require a particular settlement route.
	resume()
	provider.open(2)
	select {
	case <-consumerDone:
		if consumeErr != nil {
			t.Errorf("real wake consumer returned %v; want a successful follow-up", consumeErr)
		}
	case <-time.After(guard):
		t.Fatal("real wake consumer did not finish after outer release")
	}
	joinGoalFixtureRuns(t, al)

	requests := provider.Requests()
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
	got := nestedWait2487ParentAnswers(t, al, parentID, outer.SessionID)
	for _, answer := range got {
		if strings.Contains(answer, waitingText) {
			t.Errorf("parent received outer waiting text %q; want no waiting text", answer)
		}
	}
	if len(got) != 1 || got[0] != finalAnswer {
		t.Errorf("exact parent handbacks = %q; want [%q] only", got, finalAnswer)
	}
	if rec := rootReopenedRecord(t, al, outer.SessionID); rec.State != session.LifecycleCompleted || !rec.Terminal() {
		t.Errorf("outer durable state = %q; want completed", rec.State)
	}
	if al.liveTurnForSession(outer.SessionID) != nil || al.steeredAdmissionHeld(outer.SessionID) != nil {
		t.Error("outer still has a live turn or an execution slot after final delivery")
	}
}
