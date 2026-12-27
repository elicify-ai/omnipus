package webrtc

import (
	"context"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func releaseBudgetFrame(kind string, seq, barrier int) generated.BrowserInputFrame {
	epoch, control, modifiers := 1, 0, 0
	x, y, width, height := 120.0, 240.0, 800.0, 600.0
	button, code, key := "left", "ArrowLeft", "ArrowLeft"
	f := generated.BrowserInputFrame{Kind: kind, InputEpoch: &epoch, ControlEpoch: &control, ReliableSeq: &seq, GestureBarrier: &barrier, CaptureWidth: &width, CaptureHeight: &height, Modifiers: &modifiers}
	switch kind {
	case "mouse_down", "mouse_up", "mouse_move":
		f.X, f.Y, f.Button = &x, &y, &button
	case "key_down", "key_up":
		f.Code, f.Key = &code, &key
	}
	return f
}

func TestDedicatedReleaseBudgetPreservesExactPairAfterOneSecond(t *testing.T) {
	for _, press := range []string{"mouse_down", "key_down"} {
		t.Run(press, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				up := "mouse_up"
				if press == "key_down" {
					up = "key_up"
				}
				finish := make(chan struct{})
				var gotRecord inputObservationLog[string]
				var failuresRecord inputObservationLog[string]
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
					if f.Kind == press {
						select {
						case <-finish:
						case <-ctx.Done():
						}
					}
					if ctx.Err() == nil {
						gotRecord.add(f.Kind)
					}
				}, func(reason string) { failuresRecord.add(reason) })
				defer q.close()
				q.setActiveDispatchBudget(3 * time.Second)
				source := q.ctx
				q.submit(false, releaseBudgetFrame(press, 1, 1))
				synctest.Wait()
				time.Sleep(100 * time.Millisecond)
				q.submit(false, releaseBudgetFrame(up, 2, 2))
				time.Sleep(1900 * time.Millisecond)
				synctest.Wait()
				failures := failuresRecord.snapshot()
				if source.Err() != nil || len(failures) != 0 {
					t.Errorf("sole matching release expired before active press deadline: %v %v", source.Err(), failures)
				}
				close(finish)
				synctest.Wait()
				got := gotRecord.snapshot()
				if !reflect.DeepEqual(got, []string{press, up}) {
					t.Errorf("pair not delivered once in order: %v", got)
				}
				if q.ctx != source || source.Err() != nil {
					t.Error("valid pair retired its held-input source")
				}
			})
		})
	}
}

func TestDedicatedReleaseBudgetRetainsStrictMixedAndMismatchExpiry(t *testing.T) {
	for _, variant := range []string{"following text", "drag move", "repeat before up", "other held key", "wrong button", "wrong key", "geometry", "modifiers"} {
		t.Run(variant, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				press, up := "mouse_down", "mouse_up"
				if variant == "repeat before up" || variant == "wrong key" {
					press, up = "key_down", "key_up"
				}
				var failuresRecord inputObservationLog[string]
				var endedRecord inputObservationCell[int]
				var startedRecord inputObservationLog[string]
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
					startedRecord.add(f.Kind)
					if f.Kind == "text" || (variant == "other held key" && *f.ReliableSeq == 1) {
						return
					}
					<-ctx.Done()
					endedRecord.update(func(value int) int { return value + 1 })
				}, func(reason string) { failuresRecord.add(reason) })
				defer q.close()
				q.setActiveDispatchBudget(3 * time.Second)
				seq, barrier := 1, 1
				if variant == "other held key" {
					q.submit(false, releaseBudgetFrame("key_down", seq, barrier))
					synctest.Wait()
					seq++
					barrier++
				}
				q.submit(false, releaseBudgetFrame(press, seq, barrier))
				synctest.Wait()
				time.Sleep(100 * time.Millisecond)
				seq++
				barrier++
				if variant == "drag move" {
					q.submit(false, releaseBudgetFrame("mouse_move", seq, barrier-1))
					seq++
				}
				if variant == "repeat before up" {
					q.submit(false, releaseBudgetFrame(press, seq, barrier))
					seq++
					barrier++
				}
				release := releaseBudgetFrame(up, seq, barrier)
				switch variant {
				case "wrong button":
					*release.Button = "right"
				case "wrong key":
					*release.Code, *release.Key = "ArrowRight", "ArrowRight"
				case "geometry":
					*release.CaptureWidth = 900
				case "modifiers":
					*release.Modifiers = 1
				}
				q.submit(false, release)
				if variant == "following text" {
					q.submit(false, releaseBudgetFrame("text", seq+1, barrier))
				}
				want := make([]string, 1, 2)
				want[0] = press
				if variant == "other held key" {
					want = []string{"key_down", press}
				}
				// The running press is already 100 ms old. Neither an exact
				// pair nor a mismatch changes its three-second deadline.
				time.Sleep(2900*time.Millisecond - time.Nanosecond)
				synctest.Wait()
				ended, started, failures := endedRecord.snapshot(), startedRecord.snapshot(), failuresRecord.snapshot()
				require.Zero(t, ended, "running press ended before three seconds")
				require.Equal(t, want, started, "waiting inputs must not overtake the press")
				require.Empty(t, failures)
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				ended, started, failures = endedRecord.snapshot(), startedRecord.snapshot(), failuresRecord.snapshot()
				require.Equal(t, 1, ended)
				require.Equal(t, want, started, "mixed backlog must be dropped, not replayed")
				require.Empty(t, failures)
				if variant == "following text" {
					seq++
				}
				q.submit(false, releaseBudgetFrame("text", seq+1, barrier))
				synctest.Wait()
				started, failures = startedRecord.snapshot(), failuresRecord.snapshot()
				require.Equal(t, append(want, "text"), started)
				require.Empty(t, failures)
			})
		})
	}
}

func TestDedicatedReleaseBudgetRejectsInvalidSequenceAndBarrier(t *testing.T) {
	for _, field := range []string{"sequence", "barrier"} {
		t.Run(field, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var failuresRecord inputObservationLog[string]
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, _ generated.BrowserInputFrame) { <-ctx.Done() }, func(reason string) { failuresRecord.add(reason) })
				defer q.close()
				q.setActiveDispatchBudget(2 * time.Second)
				q.submit(false, releaseBudgetFrame("mouse_down", 1, 1))
				synctest.Wait()
				release := releaseBudgetFrame("mouse_up", 2, 2)
				want := "invalid reliable sequence"
				if field == "sequence" {
					*release.ReliableSeq = 3
				} else {
					*release.GestureBarrier = 1
					want = "invalid gesture barrier"
				}
				q.submit(false, release)
				synctest.Wait()
				failures := failuresRecord.snapshot()
				if !reflect.DeepEqual(failures, []string{want}) || q.ctx.Err() == nil {
					t.Errorf("invalid release obtained budget exception: %v %v", failures, q.ctx.Err())
				}
			})
		})
	}
}

func TestDedicatedReleaseBudgetLateArrivalCannotResetPressDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish := make(chan struct{})
		var pressCtxRecord inputObservationCell[context.Context]
		var deliveredRecord inputObservationLog[string]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, frame generated.BrowserInputFrame) {
			deliveredRecord.add(frame.Kind)
			if frame.Kind == "mouse_down" {
				pressCtxRecord.store(ctx)
				<-finish
			}
		}, func(reason string) { t.Errorf("cutoff failed the connection: %q", reason) })
		defer q.close()
		defer close(finish)
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, releaseBudgetFrame("mouse_down", 1, 1))
		synctest.Wait()
		pressCtx := pressCtxRecord.snapshot()
		require.NotNil(t, pressCtx)
		time.Sleep(2 * time.Second)
		q.submit(false, releaseBudgetFrame("mouse_up", 2, 2))
		time.Sleep(time.Second - time.Nanosecond)
		synctest.Wait()
		pressCtx = pressCtxRecord.snapshot()
		require.NoError(t, pressCtx.Err(), "press expired before its original deadline")
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		pressCtx = pressCtxRecord.snapshot()
		require.Error(t, pressCtx.Err(), "late release extended a noncooperating press")
		delivered := deliveredRecord.snapshot()
		require.Equal(t, []string{"mouse_down"}, delivered)
	})
}

func TestDedicatedReleaseBudgetBoundsNoncooperatingRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finishPress, finishRelease := make(chan struct{}), make(chan struct{})
		defer close(finishRelease)
		var releaseCtxRecord inputObservationCell[context.Context]
		var failuresRecord inputObservationLog[string]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if f.Kind == "mouse_down" {
				<-finishPress
			} else {
				releaseCtxRecord.store(ctx)
				<-finishRelease
			}
		}, func(reason string) { failuresRecord.add(reason) })
		defer q.close()
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, releaseBudgetFrame("mouse_down", 1, 1))
		synctest.Wait()
		q.submit(false, releaseBudgetFrame("mouse_up", 2, 2))
		time.Sleep(1500 * time.Millisecond)
		close(finishPress)
		synctest.Wait()
		releaseCtx := releaseCtxRecord.snapshot()
		require.NotNil(t, releaseCtx, "matching release did not start its own budget")
		time.Sleep(3*time.Second - time.Nanosecond)
		synctest.Wait()
		releaseCtx = releaseCtxRecord.snapshot()
		require.NoError(t, releaseCtx.Err(), "release execution budget was shortened")
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		releaseCtx = releaseCtxRecord.snapshot()
		require.Error(t, releaseCtx.Err(), "noncooperating release exceeded its own budget")
		failures := failuresRecord.snapshot()
		require.Empty(t, failures, "a scoped cutoff is not a terminal peer failure")
	})
}

func TestDedicatedReleaseBudgetRetirementClearsContinuation(t *testing.T) {
	for _, mode := range []string{"pause", "close"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var gotRecord inputObservationLog[string]
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) { gotRecord.add(f.Kind); <-ctx.Done() }, func(reason string) { t.Errorf("unexpected failure: %s", reason) })
				defer q.close()
				q.setActiveDispatchBudget(2 * time.Second)
				source, done := q.ctx, q.done
				q.submit(false, releaseBudgetFrame("key_down", 1, 1))
				synctest.Wait()
				q.submit(false, releaseBudgetFrame("key_up", 2, 2))
				if mode == "close" {
					q.close()
				} else {
					retired, wait, err := q.pause(1)
					if err != nil || retired != source || wait != done {
						t.Errorf("retirement identity changed: %v", err)
					}
				}
				synctest.Wait()
				got := gotRecord.snapshot()
				if source.Err() == nil || !reflect.DeepEqual(got, []string{"key_down"}) {
					t.Errorf("retired continuation executed: %v %v", source.Err(), got)
				}
				select {
				case <-done:
				default:
					t.Error("old dispatch did not join")
				}
				if mode == "pause" {
					if err := q.resume(1); err != nil {
						t.Error(err)
					}
					if q.ctx == source || q.ctx.Err() != nil {
						t.Error("replacement source is not fresh")
					}
				}
			})
		})
	}
}

func TestDedicatedReleaseBudgetPhysicalModifierIdentity(t *testing.T) {
	for _, tc := range []struct {
		code          string
		before, after int
		want          bool
	}{
		{"ShiftLeft", 8, 0, true}, {"AltRight", 1, 0, true},
		{"ControlLeft", 2, 0, true}, {"MetaRight", 4, 0, true},
		{"ShiftLeft", 10, 0, false}, {"KeyA", 0, 8, false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			press, release := releaseBudgetFrame("key_down", 1, 1), releaseBudgetFrame("key_up", 2, 2)
			*press.Code, *release.Code = tc.code, tc.code
			*press.Modifiers, *release.Modifiers = tc.before, tc.after
			// Logical key labels can change; the physical key is authoritative.
			*press.Key, *release.Key = "pressed-label", "released-label"
			if got := matchingPressRelease(press, release); got != tc.want {
				t.Errorf("matching physical release=%v want%v", got, tc.want)
			}
		})
	}
}

func TestDedicatedReleaseBudgetPrintablePressTextPreserved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish := make(chan struct{})
		var gotRecord inputObservationLog[generated.BrowserInputFrame]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if f.Kind == "key_down" {
				select {
				case <-finish:
				case <-ctx.Done():
				}
			}
			if ctx.Err() == nil {
				gotRecord.add(f)
			}
		}, func(reason string) { t.Errorf("unexpected failure: %s", reason) })
		defer q.close()
		q.setActiveDispatchBudget(2 * time.Second)
		press, release := releaseBudgetFrame("key_down", 1, 1), releaseBudgetFrame("key_up", 2, 2)
		*press.Code, *release.Code = "KeyA", "KeyA"
		*press.Key, *release.Key = "a", "a"
		text := "a"
		press.Text = &text
		q.submit(false, press)
		synctest.Wait()
		q.submit(false, release)
		time.Sleep(1500 * time.Millisecond)
		close(finish)
		synctest.Wait()
		got := gotRecord.snapshot()
		if len(got) != 2 {
			t.Fatalf("printable pair dispatched %d times; want press and release", len(got))
		}
		if got[0].Kind != "key_down" || got[0].Text == nil || *got[0].Text != "a" || got[1].Kind != "key_up" || got[1].Text != nil {
			t.Fatalf("printable press or text-free release was rewritten: %+v", got)
		}
	})
}

func TestDedicatedReleaseBudgetRejectsTextOnRelease(t *testing.T) {
	press, release := releaseBudgetFrame("key_down", 1, 1), releaseBudgetFrame("key_up", 2, 2)
	*press.Code, *release.Code = "KeyA", "KeyA"
	text := "a"
	press.Text, release.Text = &text, &text
	if matchingPressRelease(press, release) {
		t.Error("release carrying unexpected text obtained continuation allowance")
	}
}
