package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"
)

func TestLiveInputAcceptedInEveryPictureState(t *testing.T) {
	for _, state := range []string{"absent", "unstarted", "pending", "stopped", "current"} {
		t.Run(state, func(t *testing.T) {
			var mouse []*input.DispatchMouseEventParams
			var keys []*input.DispatchKeyEventParams
			lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
				for _, action := range actions {
					if cmd, ok := commandParams[input.DispatchMouseEventParams](action); ok {
						mouse = append(mouse, cmd)
					} else if cmd, ok := commandParams[input.DispatchKeyEventParams](action); ok {
						keys = append(keys, cmd)
					} else {
						t.Errorf("unexpected Chrome command %T", action)
					}
				}
				return nil
			})
			lv.cssViewportW, lv.cssViewportH = 800, 600
			lv.mgr.sessions[lv.sessionID] = &sessionEntry{tabs: []*tabEntry{{ctx: lv.tabCtx, targetID: "panel-tab"}}}
			if state != "absent" {
				cs, _ := newRecoveryTestSession(t, &fakeRelay{})
				lv.mgr.captures = map[string]*CaptureSession{lv.sessionID: cs}
				if state != "unstarted" {
					frame, err := cs.BeginFrameTransition("panel-tab", 800, 600, 1)
					require.NoError(t, err)
					if state != "pending" {
						require.True(t, cs.CommitFrameBoundary(frame.Generation, "panel-tab", 123))
					}
				}
				if state == "stopped" {
					cs.Stop()
				}
			}
			click := LiveInput{Kind: "mouse_down", Button: "left", HasXY: true, X: 100, Y: 75, CaptureWidth: 400, CaptureHeight: 300}
			wheel := click
			wheel.Kind, wheel.Button, wheel.DeltaY = "wheel", "", 25
			assertInput := func(in LiveInput) {
				t.Helper()
				if err := lv.dispatchInput("viewer", in); err != nil {
					t.Errorf("%s refused with %s picture: %v", in.Kind, state, err)
				}
			}
			assertInput(click)
			assertInput(wheel)
			assertInput(LiveInput{Kind: "key_down", Key: "a", Code: "KeyA", KeyCode: 65})
			require.Len(t, mouse, 2, "one press and one wheel must reach Chrome")
			require.Equal(t, "mousePressed", string(mouse[0].Type))
			require.Equal(t, "mouseWheel", string(mouse[1].Type))
			for _, cmd := range mouse {
				require.Equal(t, 200.0, cmd.X)
				require.Equal(t, 150.0, cmd.Y)
			}
			require.Equal(t, 25.0, mouse[1].DeltaY)
			require.Len(t, keys, 1)
			require.Equal(t, "KeyA", keys[0].Code)
		})
	}
}

func TestLiveInputQueuedBeforePictureChangeRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var commands []string
		lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
			for _, action := range actions {
				cmd, ok := commandParams[input.InsertTextParams](action)
				require.True(t, ok)
				commands = append(commands, cmd.Text)
			}
			return nil
		})
		picture := installInputTestPicture(t, lv)
		lv.mu.Lock()
		gate := lv.inputStateLocked().gate
		lv.mu.Unlock()
		gate <- struct{}{}
		result := make(chan error, 1)
		go func() { result <- lv.dispatchInput("viewer", LiveInput{Kind: "text", Text: "queued text"}) }()
		synctest.Wait()
		select {
		case err := <-result:
			<-gate
			t.Fatalf("input ended before its admission gate reopened: %v", err)
		default:
		}
		_, err := lv.mgr.captures[lv.sessionID].BeginFrameTransition(picture.TargetID, 900, 600, 1)
		<-gate
		require.NoError(t, err)
		require.NoError(t, <-result, "picture transition must not refuse queued input")
		require.Equal(t, []string{"queued text"}, commands)
	})
}

func TestLiveDocumentTransitionKeepsRunningInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		entered := make(chan string, 2)
		finish := make(chan struct{})
		defer close(finish)
		previous := f.lv.runCDP
		f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
			if len(actions) == 1 {
				if cmd, ok := commandParams[input.InsertTextParams](actions[0]); ok {
					entered <- cmd.Text
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-finish:
						return ctx.Err()
					}
				}
			}
			return previous(ctx, timeout, actions...)
		}
		result := make(chan error, 1)
		go func() { result <- f.lv.dispatchInput("viewer", LiveInput{Kind: "text", Text: "running text"}) }()
		synctest.Wait()
		select {
		case cmd := <-entered:
			require.Equal(t, "running text", cmd)
		case err := <-result:
			t.Fatalf("command did not start without a picture claim: %v", err)
		default:
			t.Fatal("command did not reach Chrome")
		}
		f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: "next"})
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("running command ended during the picture transition: %v", err)
		default:
		}
		finish <- struct{}{}
		require.NoError(t, <-result)
		synctest.Wait()
		require.Empty(t, entered, "running command was dispatched again")
	})
}
