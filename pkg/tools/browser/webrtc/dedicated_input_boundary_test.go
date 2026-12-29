package webrtc

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// R2 in docs/plan/browser-input-connection/spec.md permits loss and sequence
// gaps for hover, but never stale positions or unbounded pending hover work.
func TestDedicatedInputHoverKeepsOnlyNewestEligiblePosition(t *testing.T) {
	for _, tc := range []struct {
		name    string
		packets [][3]int // sequence, gesture barrier, x
		want    int
	}{
		{"duplicate", [][3]int{{1, 2, 10}, {1, 2, 99}}, 10},
		{"older", [][3]int{{2, 2, 20}, {1, 2, 99}}, 20},
		{"lost packet", [][3]int{{1, 2, 10}, {3, 2, 30}}, 30},
		{"latest only", [][3]int{{1, 2, 10}, {2, 2, 20}, {3, 2, 30}}, 30},
		{"future barrier", [][3]int{{1, 2, 10}, {2, 3, 99}}, 10},
		{"past barrier", [][3]int{{1, 2, 10}, {2, 1, 99}}, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			delivered := make(chan generated.BrowserInputFrame, 8)
			q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
				if f.Kind == "text" {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return
					}
					return
				}
				if f.Kind == "mouse_move" {
					delivered <- f
					<-ctx.Done()
				}
			}, func(reason string) { t.Errorf("valid hover failed: %s", reason) })
			t.Cleanup(q.close)
			q.submit(false, boundaryInput("text", 1, 0))
			awaitInputSignal(t, entered, "blocked browser operation")
			// A completed button gesture advances the barrier twice.
			button := "left"
			for i, kind := range []string{"mouse_down", "mouse_up"} {
				f := boundaryInput(kind, i+2, i+1)
				f.Button = &button
				q.submit(false, f)
			}
			for _, packet := range tc.packets {
				f := boundaryInput("mouse_move", 0, packet[1])
				f.ReliableSeq = nil
				seq, x := packet[0], float64(packet[2])
				f.HoverSeq, f.X = &seq, &x
				q.submit(true, f)
			}
			close(release)
			select {
			case f := <-delivered:
				if f.Kind != "mouse_move" || f.X == nil || *f.X != float64(tc.want) {
					t.Fatalf("hover delivered %+v; want mouse_move at x=%d", f, tc.want)
				}
			case <-time.After(time.Second):
				t.Fatal("newest eligible hover was not delivered")
			}
			// Browser execution is still gated, so pending work cannot race
			// this check or be hidden by cancellation clearing the queue.
			q.mu.Lock()
			pendingReliable, pendingHover := len(q.frames), q.hover != nil
			q.mu.Unlock()
			if pendingReliable != 0 || pendingHover {
				t.Fatalf("extra pending input: reliable=%d hover=%v", pendingReliable, pendingHover)
			}
			_, done, err := q.pause(1)
			if err != nil {
				t.Fatal(err)
			}
			awaitInputSignal(t, done, "hover worker retirement")
			select {
			case extra := <-delivered:
				t.Fatalf("extra hover delivered: %+v", extra)
			default:
			}
		})
	}
}

// Safe-integer limits come from BrowserInputFrame's contract; zero is allowed
// for control/barrier and forbidden for peer/reliable/hover identities.
func TestDedicatedInputCounterBoundaries(t *testing.T) {
	const wireMax = 9007199254740991
	for _, minimum := range []int{0, 1} {
		for _, tc := range []struct {
			name  string
			value *int
			want  bool
		}{
			{"missing", nil, false},
			{"below minimum", boundaryInt(minimum - 1), false},
			{"minimum", boundaryInt(minimum), true},
			{"minimum plus one", boundaryInt(minimum + 1), true},
			{"maximum minus one", boundaryInt(wireMax - 1), true},
			{"maximum", boundaryInt(wireMax), true},
			{"overflow", boundaryInt(wireMax + 1), false},
		} {
			t.Run(fmt.Sprintf("min%d/%s", minimum, tc.name), func(t *testing.T) {
				if got := validInputCounter(tc.value, minimum); got != tc.want {
					t.Fatalf("counter valid=%v, want %v for minimum %d, value %v", got, tc.want, minimum, tc.value)
				}
			})
		}
	}
}

// The control epoch rides the same safe-integer contract: the boundary
// value is a valid successor, one past it is not.
func TestDedicatedInputPauseSafeIntegerBound(t *testing.T) {
	const wireMax = 9007199254740991
	t.Run("boundary successor", func(t *testing.T) {
		q := newDedicatedInputQueue(context.Background(), 1, wireMax-1, func(context.Context, generated.BrowserInputFrame) {
			t.Error("queue dispatched input that was never submitted")
		}, func(reason string) { t.Errorf("valid pause failed: %s", reason) })
		t.Cleanup(q.close)
		_, done, err := q.pause(wireMax)
		if err != nil {
			t.Fatal(err)
		}
		awaitInputSignal(t, done, "paused worker retirement")
	})
	t.Run("overflow", func(t *testing.T) {
		q := newDedicatedInputQueue(context.Background(), 1, wireMax, func(context.Context, generated.BrowserInputFrame) {}, func(string) {})
		t.Cleanup(q.close)
		if _, _, err := q.pause(wireMax + 1); err == nil {
			t.Fatal("pause accepted a control epoch above the safe-integer bound")
		}
	})
}

func TestDedicatedInputInvalidCountersCancelBeforeDispatch(t *testing.T) {
	for _, field := range []string{"peer", "control", "barrier", "reliable", "hover"} {
		for _, bad := range []*int{nil, boundaryInt(-1), boundaryInt(9007199254740992)} {
			t.Run(fmt.Sprintf("%s/%v", field, bad), func(t *testing.T) {
				failures := make(chan string, 2)
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(context.Context, generated.BrowserInputFrame) {
					t.Error("invalid counter reached browser execution")
				}, func(reason string) { failures <- reason })
				t.Cleanup(q.close)
				f := boundaryInput("text", 1, 0)
				want := "invalid input identity"
				switch field {
				case "peer":
					f.InputEpoch = bad
				case "control":
					f.ControlEpoch = bad
				case "barrier":
					f.GestureBarrier = bad
				case "reliable":
					f.ReliableSeq = bad
					want = "invalid reliable sequence"
				case "hover":
					f.Kind = "mouse_move"
					f.ReliableSeq = nil
					f.HoverSeq = bad
					want = "invalid hover payload"
				}
				q.submit(field == "hover", f)
				select {
				case reason := <-failures:
					if reason != want {
						t.Fatalf("failure=%q, want %q", reason, want)
					}
				case <-time.After(time.Second):
					t.Fatalf("%s invalid counter did not fail", field)
				}
				awaitInputSignal(t, q.done, "invalid input worker cancellation")
			})
		}
	}
}

// Saturation must preserve the running input, settle the dropped backlog,
// and release the held button before dispatching the next admitted input.
func TestDedicatedInputSaturationReleasesHeldButtonAndContinues(t *testing.T) {
	events := make(chan string, 8)
	finish := make(chan struct{})
	defer close(finish)
	f := openInputFeedbackConnection(t, InputBinaryProtocol, func(ctx context.Context, frame generated.BrowserInputFrame) {
		events <- fmt.Sprintf("%s:%d", frame.Kind, *frame.ReliableSeq)
		if *frame.ReliableSeq == 2 {
			select {
			case <-finish:
			case <-ctx.Done():
				t.Error("overflow canceled the running input")
			}
		}
	})
	// Use the announced hook if it exists. The old queue's fatal overflow is
	// checked first; an implementation that survives it must prove release too.
	peer, hasRelease := any(f.peer).(interface {
		SetHeldRelease(release func(ctx, retired context.Context) error)
	})
	if hasRelease {
		peer.SetHeldRelease(func(_, retired context.Context) error {
			if retired.Err() == nil {
				t.Error("release needs the retired source")
			}
			events <- "release"
			return nil
		})
	}
	require.Equal(t, "ready", f.state(t))
	next := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			require.Equal(t, want, got)
		case <-f.ctx.Done():
			t.Fatalf("missing action %q", want)
		}
	}
	down := releaseBudgetFrame("mouse_down", 1, 1)
	down.Type = "browser_input"
	f.send(t, down)
	next("mouse_down:1")
	// Let the command complete before stalling sequence 2.
	stalled := progressText(0, 2)
	barrier := 1
	stalled.GestureBarrier = &barrier
	f.send(t, stalled)
	next("text:2")
	overflow := 2 + inputQueueCapacity + 1
	for seq := 3; seq <= overflow; seq++ {
		frame := progressText(0, seq)
		frame.GestureBarrier = &barrier
		f.send(t, frame)
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		f.peer.queue.mu.Lock()
		admitted := f.peer.queue.reliable == overflow
		f.peer.queue.mu.Unlock()
		if admitted {
			break
		}
		select {
		case <-ticker.C:
		case state := <-f.states:
			t.Fatalf("overflow failed the connection: %q", state)
		case <-f.ctx.Done():
			t.Fatal("overflow input was not received")
		}
	}
	if !hasRelease {
		t.Fatal("BLOCKED: SetHeldRelease not implemented — required by live-browser-view-recovery-spec.md (overflow releases held input)")
	}
	require.Empty(t, events)
	select {
	case finish <- struct{}{}:
	case <-f.ctx.Done():
		t.Fatal("running input did not finish")
	}
	// The initial finished cursor may be sent by itself or cumulated with 2.
	select {
	case msg := <-f.replies:
		require.False(t, msg.IsString)
		if reflect.DeepEqual(msg.Data, feedbackPacket(8, 0, 1, false)) {
			f.next(t, feedbackPacket(8, 0, 2, false))
		} else {
			require.Equal(t, feedbackPacket(8, 0, 2, false), msg.Data)
		}
	case state := <-f.states:
		t.Fatalf("overflow failed the connection: %q", state)
	case <-f.ctx.Done():
		t.Fatal("the running input did not get a finished receipt")
	}
	f.next(t, feedbackPacket(9, 0, overflow, true))
	fresh := progressText(0, overflow+1)
	fresh.GestureBarrier = &barrier
	f.send(t, fresh)
	next("release")
	next(fmt.Sprintf("text:%d", overflow+1))
	f.next(t, feedbackPacket(8, 0, overflow+1, false))
	require.Empty(t, events, "overflow must not replay an old press or queued input")
}

func boundaryInt(value int) *int { return &value }

func boundaryInput(kind string, sequence, barrier int) generated.BrowserInputFrame {
	return generated.BrowserInputFrame{Type: "browser_input", Kind: kind, InputEpoch: boundaryInt(1), ControlEpoch: boundaryInt(0), ReliableSeq: boundaryInt(sequence), GestureBarrier: boundaryInt(barrier)}
}

func awaitInputSignal(t *testing.T, signal <-chan struct{}, operation string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(time.Second):
		t.Fatalf("timed out awaiting %s", operation)
	}
}
