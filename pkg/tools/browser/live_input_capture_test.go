package browser

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp/kb"
)

func TestLiveInputTabOperationWaitUsesCallerBudget(t *testing.T) {
	calls := 0
	lv := newNavigateTestLiveView(t, func(context.Context, time.Duration, ...tabAction) error { calls++; return nil })
	release, err := lv.mgr.acquireLiveTabCommand(context.Background(), lv.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = lv.dispatchInputContext(ctx, "viewer", LiveInput{Kind: "text", Text: "obsolete"})
	if !errors.Is(err, context.DeadlineExceeded) || calls != 0 {
		t.Fatalf("input bypassed in-flight tab operation: calls=%d err=%v", calls, err)
	}
}

// Hide only deadline discovery so the real caller timer expires before the
// target-derived operation timer. Its Done and Err remain the standard context
// implementation. This isolates the cancellation relay that races the two
// nearly-equal timers in TestLiveInputTabOperationWaitUsesCallerBudget.
type inputCallerWithoutDeadline struct{ context.Context }

func (inputCallerWithoutDeadline) Deadline() (time.Time, bool) { return time.Time{}, false }

func TestLiveInputCallerCancellationIdentitySurvivesRelay(t *testing.T) {
	for _, gateKind := range []string{"tab", "input"} {
		for _, deadline := range []bool{false, true} {
			mode := "manual"
			if deadline {
				mode = "deadline"
			}
			t.Run(gateKind+"/"+mode, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					calls := 0
					lv := newNavigateTestLiveView(t, func(context.Context, time.Duration, ...tabAction) error { calls++; return nil })
					if gateKind == "tab" {
						release, err := lv.mgr.acquireLiveTabCommand(context.Background(), lv.sessionID)
						if err != nil {
							t.Fatal(err)
						}
						defer release()
					} else {
						lv.mu.Lock()
						gate := lv.inputStateLocked().gate
						lv.mu.Unlock()
						gate <- struct{}{}
						defer func() { <-gate }()
					}
					caller, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
					defer cancel()
					expected := context.DeadlineExceeded
					if !deadline {
						expected = context.Canceled
						go func() { time.Sleep(10 * time.Millisecond); cancel() }()
					}
					err := lv.dispatchInputContext(inputCallerWithoutDeadline{caller}, "viewer", LiveInput{Kind: "text", Text: "obsolete"})
					if !errors.Is(err, expected) || calls != 0 {
						t.Fatalf("caller %s lost at %s gate: calls=%d err=%v, want %v", mode, gateKind, calls, err, expected)
					}
					if deadline && errors.Is(err, context.Canceled) {
						t.Fatalf("deadline was additionally classified as manual cancellation: %v", err)
					}
				})
			})
		}
	}
}

func TestLiveInputCallerCancellationPreservesUnrelatedDispatchError(t *testing.T) {
	caller, cancel := context.WithCancel(context.Background())
	defer cancel()
	fault := errors.New("controlled browser transport failure")
	calls := 0
	lv := newNavigateTestLiveView(t, func(context.Context, time.Duration, ...tabAction) error {
		calls++
		cancel()
		return fault
	})
	picture := installInputTestPicture(t, lv)
	err := lv.dispatchInputContext(caller, "viewer", inputWithTestPicture(picture, LiveInput{Kind: "text", Text: "one input"}))
	if !errors.Is(err, fault) || errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("caller cancellation masked unrelated dispatch failure: calls=%d err=%v", calls, err)
	}
}

func TestLiveInputOwnedReleaseSurvivesCaptureTransition(t *testing.T) {
	var sequence []input.DispatchKeyEventType
	lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if key, ok := commandParams[input.DispatchKeyEventParams](action); ok {
				sequence = append(sequence, key.Type)
			}
		}
		return nil
	})
	cs, _ := newRecoveryTestSession(t, &fakeRelay{})
	lv.mgr.captures = map[string]*CaptureSession{lv.sessionID: cs}
	lv.mgr.sessions[lv.sessionID] = &sessionEntry{tabs: []*tabEntry{{ctx: lv.tabCtx, targetID: "target-a"}}}
	frame, err := cs.BeginFrameTransition("target-a", 800, 600, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !cs.CommitFrameBoundary(frame.Generation, "target-a", 123) {
		t.Fatal("fixture boundary rejected")
	}
	in := LiveInput{Kind: "key_down", Key: "Shift", Code: "ShiftLeft", KeyCode: 16}
	if err := lv.dispatchInput("viewer", in); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.BeginFrameTransition("target-a", 900, 600, 1); err != nil {
		t.Fatal(err)
	}
	in.Kind = "key_up"
	if err := lv.dispatchInput("viewer", in); err != nil {
		t.Fatal(err)
	}
	if len(sequence) != 2 || sequence[0] != kb.KeyRawDown || sequence[1] != kb.KeyUp {
		t.Fatalf("transition stranded owned key: %v", sequence)
	}
}
