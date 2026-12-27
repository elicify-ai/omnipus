package webrtc

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func TestDedicatedControlReportsDiscardAgainstTheOldEpoch(t *testing.T) {
	seen := make(chan [2]int, 5)
	canceled := make(chan struct{})
	allowReturn := make(chan struct{})
	defer close(allowReturn)
	f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
		epoch, seq := *frame.ControlEpoch, *frame.ReliableSeq
		seen <- [2]int{epoch, seq}
		if epoch == 0 && seq == 1 {
			<-ctx.Done()
			close(canceled)
			<-allowReturn
		}
	})
	require.Equal(t, "ready", f.state(t))
	f.send(t, progressText(0, 1))
	select {
	case got := <-seen:
		require.Equal(t, [2]int{0, 1}, got)
	case <-f.ctx.Done():
		t.Fatal("first input did not start")
	}
	f.send(t, progressText(0, 2))
	f.send(t, progressText(0, 3))
	// Synchronize with the arrival of the waiting packets. The actual result
	// below is observed on the ordered data channel, not in queue state.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		f.peer.queue.mu.Lock()
		ready := f.peer.queue.reliable == 3
		f.peer.queue.mu.Unlock()
		if ready {
			break
		}
		select {
		case <-ticker.C:
		case <-f.ctx.Done():
			t.Fatal("the two waiting packets did not reach admission")
		}
	}
	_, done, err := f.peer.PauseControl(1)
	require.NoError(t, err)
	select {
	case <-canceled:
	case <-f.ctx.Done():
		t.Fatal("control did not retire the running input")
	}
	select {
	case allowReturn <- struct{}{}:
	case <-f.ctx.Done():
		t.Fatal("retired input did not return")
	}
	select {
	case <-done:
	case <-f.ctx.Done():
		t.Fatal("retired input did not join")
	}
	require.NoError(t, f.peer.ResumeControl(1))
	f.send(t, progressText(1, 1))
	// The retired callback must not publish M1, on either its own or the new
	// control epoch. The only old-epoch receipt concerns the waiting inputs.
	f.next(t, feedbackPacket(9, 0, 3, true))
	f.next(t, feedbackPacket(8, 1, 1, false))
	select {
	case got := <-seen:
		require.Equal(t, [2]int{1, 1}, got)
	case <-f.ctx.Done():
		t.Fatal("fresh input did not dispatch after control")
	}
	require.Empty(t, seen, "old waiting work must never reach Chrome")
	require.Equal(t, pion.DataChannelStateOpen, f.reliable.ReadyState())
}

func TestDedicatedControlDamageStillFailsConnection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*generated.BrowserInputFrame)
		reason string
	}{
		{"missing identity", func(f *generated.BrowserInputFrame) { f.ControlEpoch = nil }, "invalid input identity"},
		{"sequence gap", func(f *generated.BrowserInputFrame) { seq := 2; f.ReliableSeq = &seq }, "invalid reliable sequence"},
		{"press did not advance barrier", func(f *generated.BrowserInputFrame) {
			*f = releaseBudgetFrame("mouse_down", 1, 0)
			f.Type = "browser_input"
		}, "invalid gesture barrier"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := make(chan generated.BrowserInputFrame, 1)
			f := openInputFeedbackConnection(t, InputBinaryProtocol, func(_ context.Context, frame generated.BrowserInputFrame) { seen <- frame })
			require.Equal(t, "ready", f.state(t))
			bad := progressText(0, 1)
			tc.change(&bad)
			f.send(t, bad)
			require.Equal(t, tc.reason, f.state(t))
			select {
			case <-f.peer.Closed():
			case <-f.ctx.Done():
				t.Fatal("damaged ordered counters did not retire the peer")
			}
			require.Empty(t, seen)
			require.Empty(t, f.replies)
		})
	}
}

func TestDedicatedInputSendsSharedGoldenFeedback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lost    bool
		running int
	}{
		{"dropped_unstarted_lost", true, 22},
		{"dropped_nothing_unstarted_lost", false, 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered := make(chan int, 1)
			f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
				if *frame.ReliableSeq == tc.running {
					entered <- *frame.ReliableSeq
					<-ctx.Done()
				}
			})
			require.Equal(t, "ready", f.state(t))
			f.peer.SetActiveDispatchBudget(3 * time.Second)
			for epoch := 1; epoch <= 4; epoch++ {
				f.advance(t, epoch)
			}
			for seq := 1; seq < tc.running; seq++ {
				f.send(t, progressText(4, seq))
				if seq == 17 {
					golden, _ := goldenInputPacket(t, "finished")
					f.next(t, golden)
				} else {
					f.next(t, feedbackPacket(8, 4, seq, false))
				}
			}
			f.send(t, progressText(4, tc.running))
			select {
			case seq := <-entered:
				require.Equal(t, tc.running, seq)
			case <-f.ctx.Done():
				t.Fatal("input for drop frame did not start")
			}
			if tc.lost {
				f.send(t, progressText(4, 23))
			}
			f.next(t, feedbackPacket(8, 4, tc.running, false))
			golden, _ := goldenInputPacket(t, tc.name)
			f.next(t, golden)
		})
	}
}
