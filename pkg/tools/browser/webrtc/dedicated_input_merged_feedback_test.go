package webrtc

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestMergedWheelsFinishThroughLastSequence(t *testing.T) {
	seen := make(chan generated.BrowserInputFrame, 4)
	finish := make(chan struct{})
	defer close(finish)
	f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
		seen <- frame
		if *frame.ReliableSeq == 1 {
			select {
			case <-finish:
			case <-ctx.Done():
			}
		}
	})
	require.Equal(t, "ready", f.state(t))
	first := progressText(0, 1)
	first.TabId = "t1"
	f.send(t, first)
	select {
	case got := <-seen:
		require.Equal(t, first, got)
	case <-f.ctx.Done():
		t.Fatal("initial input did not start")
	}
	w, h := 800.0, 600.0
	for _, wheel := range []generated.BrowserInputFrame{pressureWheel(2, 0, 10), pressureWheel(3, 0, 20)} {
		wheel.CaptureWidth, wheel.CaptureHeight = &w, &h
		wheel.TabId = "t1"
		f.send(t, wheel)
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		f.peer.queue.mu.Lock()
		arrived := f.peer.queue.reliable == 3
		f.peer.queue.mu.Unlock()
		if arrived {
			break
		}
		select {
		case <-ticker.C:
		case state := <-f.states:
			t.Fatalf("mergeable wheel failed the connection: %q", state)
		case <-f.ctx.Done():
			t.Fatal("wheel pair did not reach admission")
		}
	}
	select {
	case finish <- struct{}{}:
	case <-f.ctx.Done():
		t.Fatal("initial input did not finish")
	}
	select {
	case wheel := <-seen:
		require.Equal(t, "wheel", wheel.Kind)
		require.Equal(t, "t1", wheel.TabId)
		require.Equal(t, 30.0, *wheel.DeltaY, "both pending steps must reach Chrome in the one command")
	case <-f.ctx.Done():
		t.Fatal("merged wheel never dispatched")
	}
	last := 0
	for last < 3 {
		select {
		case msg := <-f.replies:
			require.False(t, msg.IsString)
			switch {
			case last == 0 && string(msg.Data) == string(feedbackPacket(8, 0, 1, false)):
				last = 1
			default:
				require.Equal(t, feedbackPacket(8, 0, 3, false), msg.Data, "the merged wheel must finish through its last sequence")
				last = 3
			}
		case state := <-f.states:
			t.Fatalf("finishing merged wheel failed the connection: %q", state)
		case <-f.ctx.Done():
			t.Fatal("merged wheel did not finish through the last sequence")
		}
	}
	wantFresh := progressText(0, 4)
	wantFresh.TabId = "t1"
	f.send(t, wantFresh)
	f.next(t, feedbackPacket(8, 0, 4, false))
	select {
	case fresh := <-seen:
		require.Equal(t, wantFresh, fresh)
	case <-f.ctx.Done():
		t.Fatal("next input did not reach the browser")
	}
	require.Empty(t, seen)
}
