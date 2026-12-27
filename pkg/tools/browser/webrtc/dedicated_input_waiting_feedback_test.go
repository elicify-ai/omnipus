package webrtc

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestExpiredWaitingInputReportsAfterYoungerRunningInputFinishes(t *testing.T) {
	started := make(chan int, 5)
	first, second := make(chan struct{}), make(chan struct{})
	defer close(first)
	defer close(second)
	f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
		seq := *frame.ReliableSeq
		started <- seq
		var finish <-chan struct{}
		switch seq {
		case 1:
			finish = first
		case 2:
			finish = second
		default:
			return
		}
		select {
		case <-finish:
		case <-ctx.Done():
			t.Errorf("input %d was canceled before it finished", seq)
		}
	})
	f.peer.SetActiveDispatchBudget(3 * time.Second)
	require.Equal(t, "ready", f.state(t))
	nextStarted := func(want int) {
		t.Helper()
		select {
		case got := <-started:
			require.Equal(t, want, got)
		case state := <-f.states:
			t.Fatalf("waiting input failed the connection: %q", state)
		case <-f.ctx.Done():
			t.Fatalf("input %d never started", want)
		}
	}
	f.send(t, progressText(0, 1))
	nextStarted(1)
	f.send(t, progressText(0, 2))
	f.send(t, progressText(0, 3))
	// Use queue state only to synchronize with receipt. Exact nanosecond
	// boundaries are covered by the controlled-clock companion test.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		f.peer.queue.mu.Lock()
		admitted := f.peer.queue.reliable == 3
		f.peer.queue.mu.Unlock()
		if admitted {
			break
		}
		select {
		case <-ticker.C:
		case state := <-f.states:
			t.Fatalf("waiting input failed the connection: %q", state)
		case <-f.ctx.Done():
			t.Fatal("waiting input did not reach admission")
		}
	}
	waitingSince := time.Now()
	select {
	case <-time.After(500 * time.Millisecond):
	case <-f.ctx.Done():
		t.Fatal("first input already stopped")
	}
	select {
	case first <- struct{}{}:
	case <-f.ctx.Done():
		t.Fatal("first input did not finish")
	}
	nextStarted(2)
	f.next(t, feedbackPacket(8, 0, 1, false))
	select {
	case <-time.After(time.Until(waitingSince.Add(3 * time.Second))):
	case msg := <-f.replies:
		t.Fatalf("receipt sent before running input 2 ended: %x", msg.Data)
	case state := <-f.states:
		t.Fatalf("waiting age failed the connection: %q", state)
	case <-f.ctx.Done():
		t.Fatal("connection closed at waiting expiry")
	}
	require.Empty(t, f.replies, "waiting expiry must not claim completion for the running input")
	select {
	case second <- struct{}{}:
	case <-f.ctx.Done():
		t.Fatal("second input did not finish")
	}
	f.next(t, feedbackPacket(8, 0, 2, false))
	f.next(t, feedbackPacket(9, 0, 3, true))
	f.send(t, progressText(0, 4))
	nextStarted(4)
	f.next(t, feedbackPacket(8, 0, 4, false))
	require.Empty(t, started)
}
