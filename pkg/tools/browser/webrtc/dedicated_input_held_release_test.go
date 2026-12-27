package webrtc

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestDedicatedInputJoinsHeldReleaseBeforeFreshWork(t *testing.T) {
	for _, tc := range []struct {
		name              string
		failOnce, failAll bool
	}{
		{name: "release succeeds"},
		{name: "first release fails", failOnce: true},
		{name: "release keeps failing", failAll: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// This optional interface keeps the other RED tests buildable before
			// the peer exposes its held-input drain hook.
			type heldReleasePeer interface {
				SetHeldRelease(release func(ctx, retired context.Context) error)
			}
			events := make(chan string, 16)
			f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
				seq := *frame.ReliableSeq
				switch seq {
				case 1:
					events <- "mouse pressed"
				case 2:
					events <- "key pressed"
				case 3:
					events <- "input started"
					<-ctx.Done()
				case 5:
					events <- "fresh input"
				default:
					events <- "unexpected dispatch"
				}
			})
			peer, ok := any(f.peer).(heldReleasePeer)
			if !ok {
				t.Fatal("BLOCKED: SetHeldRelease not implemented — required by live-browser-view-recovery-spec.md (release held input before later input)")
			}
			allowRelease := make(chan struct{})
			defer close(allowRelease)
			var attempts atomic.Int32
			f.peer.SetActiveDispatchBudget(3 * time.Second)
			peer.SetHeldRelease(func(ctx, retired context.Context) error {
				if retired.Err() == nil {
					t.Error("held release received a live rather than retired source")
				}
				if first := attempts.Add(1) == 1; tc.failAll || (tc.failOnce && first) {
					if first {
						events <- "release failed"
					}
					return errors.New("test release failure")
				}
				events <- "releasing held input"
				select {
				case <-allowRelease:
					events <- "released mouse and key"
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			nextEvent := func(want string) {
				t.Helper()
				select {
				case got := <-events:
					require.Equal(t, want, got)
				case <-f.ctx.Done():
					t.Fatalf("missing action %q", want)
				}
			}
			require.Equal(t, "ready", f.state(t))
			mouse, key := releaseBudgetFrame("mouse_down", 1, 1), releaseBudgetFrame("key_down", 2, 2)
			mouse.Type, key.Type = "browser_input", "browser_input"
			f.send(t, mouse)
			nextEvent("mouse pressed")
			f.next(t, feedbackPacket(8, 0, 1, false))
			f.send(t, key)
			nextEvent("key pressed")
			f.next(t, feedbackPacket(8, 0, 2, false))
			sendText := func(seq int) {
				frame := progressText(0, seq)
				barrier := 2
				frame.GestureBarrier = &barrier
				f.send(t, frame)
			}
			sendText(3)
			nextEvent("input started")
			sendText(4)
			if tc.failOnce || tc.failAll {
				nextEvent("release failed")
			} else {
				nextEvent("releasing held input")
			}
			if tc.failAll {
				select {
				case <-f.peer.Closed():
					require.GreaterOrEqual(t, attempts.Load(), int32(2), "release must have failed again before retirement")
					require.Empty(t, events, "a still-held input must not run")
				case <-f.ctx.Done():
					t.Fatal("persistent release failure did not retire the connection")
				}
				return
			}
			sendText(5)
			if tc.failOnce {
				nextEvent("releasing held input")
			}
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for f.peer.inbound.Load() < 5 {
				select {
				case got := <-events:
					t.Fatalf("input ran before release succeeded: %q", got)
				case <-ticker.C:
				case <-f.ctx.Done():
					t.Fatal("fresh input never reached the connection during release")
				}
			}
			select {
			case allowRelease <- struct{}{}:
			case got := <-events:
				t.Fatalf("input ran before release succeeded: %q", got)
			case <-f.ctx.Done():
				t.Fatal("release never succeeded")
			}
			nextEvent("released mouse and key")
			nextEvent("fresh input")
			require.Empty(t, events)
		})
	}
}
