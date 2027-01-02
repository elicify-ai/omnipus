package webrtc

import (
	"context"
	"math"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

func pressureWheel(seq int, dx, dy float64) generated.BrowserInputFrame {
	epoch, control, barrier, modifiers := 1, 0, 0, 0
	x, y := 120.0, 240.0
	return generated.BrowserInputFrame{Type: "browser_input", Kind: "wheel", InputEpoch: &epoch, ControlEpoch: &control, GestureBarrier: &barrier, ReliableSeq: &seq, X: &x, Y: &y, DeltaX: &dx, DeltaY: &dy, Modifiers: &modifiers}
}

func TestDedicatedInputQueueWheelPendingMerge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var dispatchedRecord inputObservationLog[generated.BrowserInputFrame]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if *f.ReliableSeq == 1 {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return
				}
			}
			dispatchedRecord.add(f)
		}, func(reason string) { t.Errorf("unexpected failure: %s", reason) })
		defer q.close()
		q.submit(false, pressureWheel(1, 0, 10))
		<-entered
		q.submit(false, pressureWheel(2, 0, 20))
		q.submit(false, pressureWheel(3, 0, 30))
		close(release)
		synctest.Wait()
		dispatched := dispatchedRecord.snapshot()
		if len(dispatched) != 2 {
			t.Fatalf("pending compatible wheels dispatched %d times; want active plus one merged pending dispatch", len(dispatched))
		}
		if *dispatched[0].DeltaY != 10 || *dispatched[1].DeltaY != 50 {
			t.Fatalf("wheel totals changed: %+v", dispatched)
		}
		q.submit(false, pressureWheel(4, 0, 40))
		synctest.Wait()
		dispatched = dispatchedRecord.snapshot()
		if len(dispatched) != 3 || *dispatched[2].ReliableSeq != 4 {
			t.Fatal("merged sequence admission lost the next valid action")
		}
	})
}

func TestDedicatedInputQueueWheelSustainedPressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failed := make(chan string, 1)
		var totalRecord inputObservationCell[float64]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			select {
			case <-time.After(75 * time.Millisecond):
				totalRecord.update(func(value float64) float64 { return value + *f.DeltaY })
			case <-ctx.Done():
			}
		}, func(reason string) { failed <- reason })
		defer q.close()
		for seq := 1; seq <= 120; seq++ {
			q.submit(false, pressureWheel(seq, 0, 10))
			time.Sleep(30 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		if len(failed) != 0 {
			t.Fatalf("ordinary compatible wheel pressure failed: %s", <-failed)
		}
		total := totalRecord.snapshot()
		if total != 1200 {
			t.Fatalf("delivered wheel delta=%v want1200", total)
		}
	})
}

func TestDedicatedInputQueueWheelNonMergeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*generated.BrowserInputFrame)
	}{
		{"position", func(f *generated.BrowserInputFrame) { x := 121.0; f.X = &x }},
		{"modifiers", func(f *generated.BrowserInputFrame) { m := 2; f.Modifiers = &m }},
		{"capture_dimensions", func(f *generated.BrowserInputFrame) { w := 900.0; f.CaptureWidth = &w }},
		{"reverse_y", func(f *generated.BrowserInputFrame) { d := -10.0; f.DeltaY = &d }},
		{"reverse_x", func(f *generated.BrowserInputFrame) { d := -10.0; f.DeltaX = &d }},
		{"button", func(f *generated.BrowserInputFrame) { b := "left"; f.Button = &b }},
		{"nonfinite", func(f *generated.BrowserInputFrame) { d := math.Inf(1); f.DeltaY = &d }},
		{"overflow", func(f *generated.BrowserInputFrame) { d := math.MaxFloat64; f.DeltaY = &d }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				entered, release := make(chan struct{}), make(chan struct{})
				var gotRecord inputObservationLog[generated.BrowserInputFrame]
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
					if *f.ReliableSeq == 1 {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return
						}
					}
					gotRecord.add(f)
				}, func(reason string) { t.Errorf("unexpected failure: %s", reason) })
				defer q.close()
				q.submit(false, pressureWheel(1, 0, 1))
				<-entered
				a, b := pressureWheel(2, 10, 10), pressureWheel(3, 10, 10)
				if tc.name == "overflow" {
					d := math.MaxFloat64
					a.DeltaY = &d
				}
				tc.change(&b)
				q.submit(false, a)
				q.submit(false, b)
				close(release)
				synctest.Wait()
				got := gotRecord.snapshot()
				if len(got) != 3 || *got[1].ReliableSeq != 2 || *got[2].ReliableSeq != 3 {
					t.Fatal("incompatible wheels were merged or reordered")
				}
			})
		})
	}
}

func TestDedicatedInputQueueWheelDoesNotCrossActionsOrHeldInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var gotRecord inputObservationLog[int]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if *f.ReliableSeq == 1 {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return
				}
			}
			gotRecord.add(*f.ReliableSeq)
		}, func(reason string) { t.Errorf("unexpected failure: %s", reason) })
		defer q.close()
		q.submit(false, pressureWheel(1, 0, 10))
		<-entered
		q.submit(false, pressureWheel(2, 0, 10))
		middle := pressureWheel(3, 0, 10)
		middle.Kind = "text"
		q.submit(false, middle)
		q.submit(false, pressureWheel(4, 0, 10))
		down := pressureWheel(5, 0, 10)
		down.Kind = "mouse_down"
		b, barrier := "left", 1
		down.Button = &b
		down.GestureBarrier = &barrier
		q.submit(false, down)
		for seq := 6; seq <= 7; seq++ {
			wheel := pressureWheel(seq, 0, 10)
			wheel.GestureBarrier = &barrier
			q.submit(false, wheel)
		}
		up := pressureWheel(8, 0, 10)
		up.Kind = "mouse_up"
		next := 2
		up.Button = &b
		up.GestureBarrier = &next
		q.submit(false, up)
		close(release)
		synctest.Wait()
		got := gotRecord.snapshot()
		if len(got) != 8 {
			t.Fatalf("dispatched sequence=%v want1through8", got)
		}
		for i, seq := range got {
			if seq != i+1 {
				t.Fatalf("out of order: %v", got)
			}
		}
	})
}

func TestDedicatedInputQueueWheelMergedOldestExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var startedRecord inputObservationLog[int]
		first, second := make(chan struct{}), make(chan struct{})
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, frame generated.BrowserInputFrame) {
			seq := *frame.ReliableSeq
			startedRecord.add(seq)
			var wait <-chan struct{}
			switch seq {
			case 1:
				wait = first
			case 2:
				wait = second
			default:
				return
			}
			select {
			case <-wait:
			case <-ctx.Done():
				t.Errorf("waiting wheel canceled unrelated running input %d", seq)
			}
		}, func(reason string) { t.Errorf("wait expiry failed the connection: %q", reason) })
		defer q.close()
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, progressText(0, 1))
		synctest.Wait()
		q.submit(false, progressText(0, 2))
		q.submit(false, pressureWheel(3, 0, 10))
		time.Sleep(500 * time.Millisecond)
		close(first)
		synctest.Wait()
		time.Sleep(400 * time.Millisecond)
		q.submit(false, pressureWheel(4, 0, 10))
		time.Sleep(2100 * time.Millisecond)
		synctest.Wait()
		close(second)
		synctest.Wait()
		q.submit(false, progressText(0, 5))
		synctest.Wait()
		started := startedRecord.snapshot()
		if !reflect.DeepEqual(started, []int{1, 2, 5}) {
			t.Fatalf("merge refreshed the oldest waiting deadline or stopped later input: %v", started)
		}
	})
}

func TestDedicatedInputQueueWheelSequenceGapStillFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		failed := make(chan string, 1)
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, _ generated.BrowserInputFrame) { close(entered); <-ctx.Done() }, func(reason string) { failed <- reason })
		defer q.close()
		q.submit(false, pressureWheel(1, 0, 10))
		<-entered
		q.submit(false, pressureWheel(2, 0, 10))
		q.submit(false, pressureWheel(3, 0, 10))
		q.submit(false, pressureWheel(5, 0, 10))
		synctest.Wait()
		select {
		case reason := <-failed:
			if reason != "invalid reliable sequence" {
				t.Fatalf("failure=%s", reason)
			}
		default:
			t.Fatal("coalescing bypassed sequence admission")
		}
	})
}

func TestDedicatedInputQueueWheelMergedRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		var gotRecord inputObservationLog[int]
		failed := make(chan string, 1)
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if *f.ControlEpoch == 0 {
				close(entered)
				<-ctx.Done()
				return
			}
			gotRecord.add(*f.ReliableSeq)
		}, func(reason string) { failed <- reason })
		defer q.close()
		q.submit(false, pressureWheel(1, 0, 10))
		<-entered
		q.submit(false, pressureWheel(2, 0, 10))
		q.submit(false, pressureWheel(3, 0, 10))
		_, done, err := q.pause(1)
		if err != nil {
			t.Fatal(err)
		}
		<-done
		if err := q.resume(1); err != nil {
			t.Fatal(err)
		}
		// Old identity is ignored even though it would otherwise be mergeable.
		q.submit(false, pressureWheel(4, 0, 10))
		fresh := pressureWheel(1, 0, 40)
		control := 1
		fresh.ControlEpoch = &control
		q.submit(false, fresh)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		got := gotRecord.snapshot()
		if len(got) != 1 || got[0] != 1 || len(failed) != 0 {
			t.Fatalf("retired merged work affected replacement: got%v failed%d", got, len(failed))
		}
	})
}

func TestDedicatedInputQueueWheelTimingRange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var timingsRecord inputObservationLog[InputQueueTiming]
		var framesRecord inputObservationLog[generated.BrowserInputFrame]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if *f.ReliableSeq == 1 {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
		}, func(reason string) { t.Errorf("unexpected failure: %s", reason) })
		defer q.close()
		q.setTimingObserver(func(f generated.BrowserInputFrame, timing InputQueueTiming) {
			framesRecord.add(f)
			timingsRecord.add(timing)
		})
		firstAt := time.Now()
		q.submit(false, pressureWheel(1, 0, 10))
		<-entered
		time.Sleep(30 * time.Millisecond)
		oldestAt := time.Now()
		q.submit(false, pressureWheel(2, 0, 20))
		time.Sleep(30 * time.Millisecond)
		q.submit(false, pressureWheel(3, 0, 30))
		close(release)
		synctest.Wait()
		timings, frames := timingsRecord.snapshot(), framesRecord.snapshot()
		if len(timings) != 2 {
			t.Fatalf("timing rows=%d want2", len(timings))
		}
		if timings[0] != (InputQueueTiming{EnqueuedAt: firstAt, FirstReliableSeq: 1, LastReliableSeq: 1, InputCount: 1}) {
			t.Fatalf("active timing=%+v", timings[0])
		}
		if timings[1] != (InputQueueTiming{EnqueuedAt: oldestAt, FirstReliableSeq: 2, LastReliableSeq: 3, InputCount: 2}) {
			t.Fatalf("merged timing=%+v", timings[1])
		}
		if *frames[1].ReliableSeq != 2 || *frames[1].DeltaY != 50 {
			t.Fatal("timing must describe the actual merged dispatch, keeping first sequence")
		}
	})
}

// ADR-081: expected order is authored explicitly, independent of queue internals.
func TestDedicatedInputQueueBarrierAndOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, unblock := make(chan struct{}), make(chan struct{})
	got := make(chan string, 8)
	q := newDedicatedInputQueue(ctx, 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
		if f.Kind == "text" {
			close(entered)
			select {
			case <-unblock:
			case <-ctx.Done():
				return
			}
		}
		got <- f.Kind
	}, func(string) { t.Error("unexpected failure") })
	defer q.close()
	frame := func(kind string, seq, barrier int) generated.BrowserInputFrame {
		e, c := 1, 0
		return generated.BrowserInputFrame{Type: "browser_input", Kind: kind, InputEpoch: &e, ControlEpoch: &c, ReliableSeq: &seq, GestureBarrier: &barrier}
	}
	q.submit(false, frame("text", 1, 0))
	<-entered
	down := frame("mouse_down", 2, 1)
	button := "left"
	down.Button = &button
	q.submit(false, down)
	hover := frame("mouse_move", 0, 0)
	hover.ReliableSeq = nil
	hs := 1
	hover.HoverSeq = &hs
	q.submit(true, hover)
	up := frame("mouse_up", 3, 2)
	up.Button = &button
	q.submit(false, up)
	close(unblock)
	for _, want := range []string{"text", "mouse_down", "mouse_up"} {
		select {
		case actual := <-got:
			if actual != want {
				t.Fatalf("dispatch=%s want=%s", actual, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %s", want)
		}
	}
	fresh := frame("mouse_move", 0, 2)
	fresh.ReliableSeq = nil
	freshSeq := 2
	fresh.HoverSeq = &freshSeq
	q.submit(true, fresh)
	select {
	case actual := <-got:
		if actual != "mouse_move" {
			t.Fatalf("fresh hover=%s", actual)
		}
	case <-time.After(time.Second):
		t.Fatal("fresh hover missing")
	}
	select {
	case extra := <-got:
		t.Fatalf("extra event %s", extra)
	default:
	}
}

func TestDedicatedInputQueueRejectsHoverActionsAndSaturation(t *testing.T) {
	for _, kind := range []string{"key_down", "wheel", "text", "mouse_down"} {
		t.Run(kind, func(t *testing.T) {
			failed := make(chan string, 1)
			q := newDedicatedInputQueue(context.Background(), 1, 0, func(context.Context, generated.BrowserInputFrame) { t.Error("invalid hover dispatched") }, func(s string) { failed <- s })
			defer q.close()
			e, c, h, b := 1, 0, 1, 0
			q.submit(true, generated.BrowserInputFrame{Kind: kind, InputEpoch: &e, ControlEpoch: &c, HoverSeq: &h, GestureBarrier: &b})
			select {
			case s := <-failed:
				if s != "invalid hover payload" {
					t.Fatalf("reason %q", s)
				}
			case <-time.After(time.Second):
				t.Fatal("invalid hover did not fail peer")
			}
		})
	}
	t.Run("saturation drops waiting input without canceling the running sink", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			var startedRecord inputObservationLog[int]
			q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, frame generated.BrowserInputFrame) {
				seq := *frame.ReliableSeq
				startedRecord.add(seq)
				if seq == 1 {
					select {
					case <-release:
					case <-ctx.Done():
						t.Error("overflow canceled running input")
					}
				}
			}, func(reason string) { t.Errorf("overflow failed the connection: %q", reason) })
			defer q.close()
			q.submit(false, progressText(0, 1))
			synctest.Wait()
			overflow := 1 + inputQueueCapacity + 1
			for seq := 2; seq <= overflow+1; seq++ {
				q.submit(false, progressText(0, seq))
			}
			synctest.Wait()
			started := startedRecord.snapshot()
			if !reflect.DeepEqual(started, []int{1}) {
				t.Fatalf("waiting input overtook the running sink: %v", started)
			}
			close(release)
			synctest.Wait()
			started = startedRecord.snapshot()
			if !reflect.DeepEqual(started, []int{1, overflow + 1}) {
				t.Fatalf("backlog replayed or new input lost: %v", started)
			}
		})
	})
}

func TestDedicatedInputQueueControlRetiresPendingAndInFlight(t *testing.T) {
	entered := make(chan struct{})
	got := make(chan int, 3)
	q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
		if *f.ControlEpoch == 0 && *f.ReliableSeq == 1 {
			close(entered)
			<-ctx.Done()
			return
		}
		got <- *f.ReliableSeq
	}, func(s string) { t.Errorf("failure: %s", s) })
	defer q.close()
	e, c, b := 1, 0, 0
	for i := 1; i <= 2; i++ {
		seq := i
		q.submit(false, generated.BrowserInputFrame{Kind: "text", InputEpoch: &e, ControlEpoch: &c, ReliableSeq: &seq, GestureBarrier: &b})
		if i == 1 {
			<-entered
		}
	}
	source, done, err := q.pause(1)
	if err != nil {
		t.Fatal(err)
	}
	if source.Err() != context.Canceled {
		t.Fatal("old source remains live")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("old dispatch did not retire")
	}
	if err = q.resume(1); err != nil {
		t.Fatal(err)
	}
	seq := 3
	q.submit(false, generated.BrowserInputFrame{Kind: "text", InputEpoch: &e, ControlEpoch: &c, ReliableSeq: &seq, GestureBarrier: &b})
	newControl, newSeq := 1, 1
	q.submit(false, generated.BrowserInputFrame{Kind: "text", InputEpoch: &e, ControlEpoch: &newControl, ReliableSeq: &newSeq, GestureBarrier: &b})
	select {
	case actual := <-got:
		if actual != 1 {
			t.Fatalf("old pending input executed: %d", actual)
		}
	case <-time.After(time.Second):
		t.Fatal("new epoch did not execute")
	}
}

// A WebSocket control may overtake an old reliable packet on the other PC.
// Neither its sequence nor its gesture boundary may poison the next epoch.
func TestDedicatedInputQueueControlOvertakesReliablePacket(t *testing.T) {
	delivered := make(chan generated.BrowserInputFrame, 4)
	failures := make(chan string, 4)
	q := newDedicatedInputQueue(context.Background(), 1, 0, func(_ context.Context, f generated.BrowserInputFrame) { delivered <- f }, func(reason string) { failures <- reason })
	defer q.close()
	peer, old, first, zero := 1, 0, 1, 0
	q.submit(false, generated.BrowserInputFrame{Kind: "text", InputEpoch: &peer, ControlEpoch: &old, ReliableSeq: &first, GestureBarrier: &zero})
	select {
	case <-delivered:
	case <-time.After(time.Second):
		t.Fatal("initial input missing")
	}
	_, done, err := q.pause(1)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("old worker did not retire")
	}
	if err := q.resume(1); err != nil {
		t.Fatal(err)
	}
	lateSeq, boundary, next := 2, 1, 1
	// This was sent before control, but reaches the server after its ack.
	q.submit(false, generated.BrowserInputFrame{Kind: "mouse_down", InputEpoch: &peer, ControlEpoch: &old, ReliableSeq: &lateSeq, GestureBarrier: &boundary})
	q.submit(false, generated.BrowserInputFrame{Kind: "mouse_down", InputEpoch: &peer, ControlEpoch: &next, ReliableSeq: &first, GestureBarrier: &boundary})
	select {
	case f := <-delivered:
		if *f.ControlEpoch != 1 || *f.ReliableSeq != 1 || *f.GestureBarrier != 1 {
			t.Fatalf("wrong epoch delivered: %#v", f)
		}
	case reason := <-failures:
		t.Fatalf("valid new epoch failed: %s", reason)
	case <-time.After(time.Second):
		t.Fatal("new epoch input missing")
	}
}

// The clock and blocked browser boundary are controlled; queue admission,
// ordering, cancellation and failure delivery remain the production paths.
func TestDedicatedInputQueueReliableAgeBoundary(t *testing.T) {
	for _, sample := range []struct {
		name string
		age  time.Duration
		want []int
	}{
		{"before deadline", 3*time.Second - time.Nanosecond, []int{1, 2, 3}},
		{"at deadline", 3 * time.Second, []int{1}},
		{"after deadline", 3*time.Second + time.Nanosecond, []int{1}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var startedRecord inputObservationLog[int]
				var endedRecord inputObservationCell[bool]
				release := make(chan struct{})
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, frame generated.BrowserInputFrame) {
					seq := *frame.ReliableSeq
					startedRecord.add(seq)
					if seq == 1 {
						select {
						case <-release:
						case <-ctx.Done():
							endedRecord.store(true)
						}
					}
				}, func(reason string) { t.Errorf("waiting pressure failed the connection: %q", reason) })
				defer q.close()
				q.setActiveDispatchBudget(3 * time.Second)
				q.submit(false, releaseBudgetFrame("key_down", 1, 1))
				synctest.Wait()
				q.submit(false, releaseBudgetFrame("key_up", 2, 2))
				third := progressText(0, 3)
				barrier := 2
				third.GestureBarrier = &barrier
				q.submit(false, third)
				time.Sleep(sample.age)
				synctest.Wait()
				ended := endedRecord.snapshot()
				if ended != (sample.age >= 3*time.Second) {
					t.Fatalf("running command cutoff at %s = %t", sample.age, ended)
				}
				close(release)
				synctest.Wait()
				started := startedRecord.snapshot()
				if !reflect.DeepEqual(started, sample.want) {
					t.Fatalf("dispatch=%v, want %v", started, sample.want)
				}
				fresh := progressText(0, 4)
				fresh.GestureBarrier = &barrier
				q.submit(false, fresh)
				synctest.Wait()
				started = startedRecord.snapshot()
				if want := append(sample.want, 4); !reflect.DeepEqual(started, want) {
					t.Fatalf("same-round fresh input did not continue: dispatch=%v, want %v", started, want)
				}
			})
		})
	}
}

func TestDedicatedInputQueueExpiryCancelsBlockedSourceWithoutMoreArrivals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var startedRecord inputObservationLog[int]
		var canceledRecord inputObservationCell[bool]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, frame generated.BrowserInputFrame) {
			seq := *frame.ReliableSeq
			startedRecord.add(seq)
			if seq == 1 {
				<-ctx.Done()
				canceledRecord.store(true)
			}
		}, func(reason string) { t.Errorf("queue timer failed the connection: %q", reason) })
		defer q.close()
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, progressText(0, 1))
		synctest.Wait()
		q.submit(false, progressText(0, 2))
		time.Sleep(3*time.Second - time.Nanosecond)
		synctest.Wait()
		canceled, started := canceledRecord.snapshot(), startedRecord.snapshot()
		if canceled || !reflect.DeepEqual(started, []int{1}) {
			t.Fatalf("early cutoff or reordered dispatch: canceled=%t started=%v", canceled, started)
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		canceled, started = canceledRecord.snapshot(), startedRecord.snapshot()
		if !canceled || !reflect.DeepEqual(started, []int{1}) {
			t.Fatalf("timer did not cut off the active command and discard waiting work: canceled=%t started=%v", canceled, started)
		}
		q.submit(false, progressText(0, 3))
		synctest.Wait()
		started = startedRecord.snapshot()
		if !reflect.DeepEqual(started, []int{1, 3}) {
			t.Fatalf("fresh input failed to dispatch without replay: %v", started)
		}
	})
}

func TestDedicatedInputQueueRetirementStopsExpiry(t *testing.T) {
	for _, retirement := range []string{"pause", "close"} {
		t.Run(retirement, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				entered := make(chan struct{}, 2)
				failed := make(chan string, 2)
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, _ generated.BrowserInputFrame) {
					entered <- struct{}{}
					<-ctx.Done()
				}, func(reason string) { failed <- reason })
				defer q.close()
				epoch, control, barrier, first, second := 1, 0, 0, 1, 2
				q.submit(false, generated.BrowserInputFrame{Kind: "text", InputEpoch: &epoch, ControlEpoch: &control, GestureBarrier: &barrier, ReliableSeq: &first})
				<-entered
				q.submit(false, generated.BrowserInputFrame{Kind: "text", InputEpoch: &epoch, ControlEpoch: &control, GestureBarrier: &barrier, ReliableSeq: &second})
				if retirement == "pause" {
					_, done, err := q.pause(1)
					if err != nil {
						t.Fatal(err)
					}
					<-done
					if err := q.resume(1); err != nil {
						t.Fatal(err)
					}
				} else {
					q.close()
				}
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if len(failed) != 0 {
					t.Fatal("retired backlog timer failed the closed or replacement source")
				}
				if len(entered) != 0 {
					t.Fatal("retired queued input dispatched")
				}
			})
		})
	}
}

// A bounded browser-command stall must end the work without a new control
// command or replaying anything from the discarded backlog.
func TestDedicatedInputQueueExpiryContinuesWithoutControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, canceled, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var finishOnce sync.Once
		release := func() { finishOnce.Do(func() { close(finish) }) }
		defer release()
		var dispatchedRecord inputObservationLog[[2]int]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, frame generated.BrowserInputFrame) {
			dispatchedRecord.add([2]int{*frame.ControlEpoch, *frame.ReliableSeq})
			if *frame.ReliableSeq == 1 {
				close(entered)
				<-ctx.Done()
				close(canceled)
				<-finish
			}
		}, func(reason string) { t.Errorf("drop failed the connection: %q", reason) })
		defer q.close()
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, releaseBudgetFrame("key_down", 1, 1))
		<-entered
		q.submit(false, releaseBudgetFrame("key_up", 2, 2))
		time.Sleep(3 * time.Second)
		synctest.Wait()
		select {
		case <-canceled:
		default:
			t.Fatal("expired running input was not canceled")
		}
		release()
		fresh := progressText(0, 3)
		barrier := 2
		fresh.GestureBarrier = &barrier
		q.submit(false, fresh)
		synctest.Wait()
		dispatched := dispatchedRecord.snapshot()
		if want := [][2]int{{0, 1}, {0, 3}}; !reflect.DeepEqual(dispatched, want) {
			t.Fatalf("same-round dispatch=%v, want %v", dispatched, want)
		}
	})
}

// Bounded-work contract: merging a compatible pending wheel consumes no new
// slot, but adding any distinct action must still respect the capacity limit.
func TestDedicatedInputQueueWheelCapacityAdmission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		pending     int
		kind        string
		delta       float64
		gap         bool
		wantFailure string
	}{
		{"merge at capacity", inputQueueCapacity, "wheel", 20, false, ""},
		{"distinct below capacity", inputQueueCapacity - 1, "wheel", -20, false, ""},
		{"distinct at capacity", inputQueueCapacity, "wheel", -20, false, "reliable input queue full"},
		{"text at capacity", inputQueueCapacity, "text", 20, false, "reliable input queue full"},
		{"sequence gap cannot merge", inputQueueCapacity, "wheel", 20, true, "invalid reliable sequence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				entered, release := make(chan struct{}), make(chan struct{})
				var deliveredRecord inputObservationLog[generated.BrowserInputFrame]
				var failuresRecord inputObservationLog[string]
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
					if *f.ReliableSeq == 1 {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return
						}
					}
					deliveredRecord.add(f)
				}, func(reason string) { failuresRecord.add(reason) })
				defer q.close()
				q.submit(false, pressureWheel(1, 0, 1))
				<-entered
				for seq := 2; seq <= tc.pending; seq++ {
					f := pressureWheel(seq, 0, 0)
					f.Kind = "text"
					text := "@日本"
					f.Text = &text
					q.submit(false, f)
				}
				q.submit(false, pressureWheel(tc.pending+1, 0, 10))
				seq := tc.pending + 2
				if tc.gap {
					seq++
				}
				next := pressureWheel(seq, 0, tc.delta)
				next.Kind = tc.kind
				q.submit(false, next)
				if tc.wantFailure == "reliable input queue full" {
					synctest.Wait()
					failures, delivered := failuresRecord.snapshot(), deliveredRecord.snapshot()
					if len(failures) != 0 || len(delivered) != 0 {
						t.Fatalf("overflow failed or ran work early: failures=%v delivered=%d", failures, len(delivered))
					}
					q.submit(false, pressureWheel(seq+1, 0, 5))
					close(release)
					synctest.Wait()
					delivered = deliveredRecord.snapshot()
					if len(delivered) != 2 || *delivered[0].ReliableSeq != 1 || *delivered[1].ReliableSeq != seq+1 || *delivered[1].DeltaY != 5 {
						t.Fatalf("overflow replayed pending wheels or lost fresh input: %+v", delivered)
					}
					return
				}
				if tc.wantFailure != "" {
					failures := failuresRecord.snapshot()
					if !reflect.DeepEqual(failures, []string{tc.wantFailure}) {
						t.Fatalf("failures=%v want [%s]", failures, tc.wantFailure)
					}
					synctest.Wait()
					delivered := deliveredRecord.snapshot()
					if len(delivered) != 0 {
						t.Fatalf("canceled queue delivered %d actions", len(delivered))
					}
					return
				}
				failures := failuresRecord.snapshot()
				if len(failures) != 0 {
					t.Fatalf("compatible admission failed: %v", failures)
				}
				close(release)
				synctest.Wait()
				wantCount := tc.pending + 2
				if tc.delta > 0 {
					wantCount--
				}
				delivered := deliveredRecord.snapshot()
				if len(delivered) != wantCount {
					t.Fatalf("delivered=%d want %d", len(delivered), wantCount)
				}
				for i := 1; i < tc.pending; i++ {
					if delivered[i].Kind != "text" || *delivered[i].Text != "@日本" || *delivered[i].ReliableSeq != i+1 {
						t.Fatalf("typed text or ordering changed at %d", i)
					}
				}
				wantDelta := tc.delta
				if tc.delta > 0 {
					wantDelta += 10
				}
				if got := *delivered[len(delivered)-1].DeltaY; got != wantDelta {
					t.Fatalf("last wheel delta=%v want %v", got, wantDelta)
				}
				q.submit(false, pressureWheel(seq+1, 0, 5))
				synctest.Wait()
				failures, delivered = failuresRecord.snapshot(), deliveredRecord.snapshot()
				if len(failures) != 0 || len(delivered) != wantCount+1 || *delivered[len(delivered)-1].ReliableSeq != seq+1 {
					t.Fatalf("next sequential input lost: failures=%v count=%d", failures, len(delivered))
				}
			})
		})
	}
}
