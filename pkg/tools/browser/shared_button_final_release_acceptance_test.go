package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedButtonReleasesAfterTheOtherViewersPressIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pressPending, refusePress := make(chan struct{}), make(chan struct{})
		defer func() {
			select {
			case <-refusePress:
			default:
				close(refusePress)
			}
		}()
		refused := &cdproto.Error{Code: -32000, Message: "fixture refused the second press"}
		var releases []int64
		reg, sid := sharedButtonFixture(t, func(mouse *input.DispatchMouseEventParams) error {
			if mouse.Type == chromedp.MousePressed && mouse.X == 60 {
				close(pressPending)
				<-refusePress
				return refused
			}
			if mouse.Type == chromedp.MouseReleased {
				releases = append(releases, mouse.Buttons)
			}
			return nil
		})
		send := func(viewer, kind string, x float64) error {
			return reg.InputContext(context.Background(), sid, viewer, LiveInput{Kind: kind, Button: "left", X: x, Y: 30, HasXY: true})
		}
		require.NoError(t, send("A", "mouse_down", 20))
		second := make(chan error, 1)
		go func() { second <- send("B", "mouse_down", 60) }()
		synctest.Wait()
		select {
		case <-pressPending:
		default:
			t.Fatal("B's press must be pending at Chrome before A releases")
		}
		require.NoError(t, send("A", "mouse_up", 20))
		assert.Empty(t, releases, "A's release must be deferred while B's press could still succeed")
		close(refusePress)
		require.ErrorIs(t, <-second, refused)
		synctest.Wait()
		assert.Equal(t, []int64{0}, releases, "after B's refusal, exactly one release must clear the button in Chrome")
	})
}

func TestSharedButtonGetsItsFinalReleaseWhileTheEarlierReleaseIsConfirming(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		firstRelease, confirmRelease := make(chan struct{}), make(chan struct{})
		defer func() {
			select {
			case <-confirmRelease:
			default:
				close(confirmRelease)
			}
		}()
		var commands []string
		var releaseMasks []int64
		reg, sid := sharedButtonFixture(t, func(mouse *input.DispatchMouseEventParams) error {
			commands = append(commands, string(mouse.Type))
			if mouse.Type == chromedp.MouseReleased {
				releaseMasks = append(releaseMasks, mouse.Buttons)
				if len(releaseMasks) == 1 {
					close(firstRelease)
					<-confirmRelease
				}
			}
			return nil
		})
		send := func(viewer, kind string) error {
			return reg.InputContext(context.Background(), sid, viewer, LiveInput{Kind: kind, Button: "left", X: 20, Y: 30, HasXY: true})
		}
		require.NoError(t, send("A", "mouse_down"))
		confirmed := make(chan error, 1)
		go func() { confirmed <- send("A", "mouse_up") }()
		synctest.Wait()
		select {
		case <-firstRelease:
		default:
			t.Fatal("A's release must have reached Chrome and still be awaiting confirmation")
		}
		require.NoError(t, send("B", "mouse_down"))
		require.NoError(t, send("B", "mouse_up"))
		assert.Equal(t, []int64{0}, releaseMasks, "B must not dispatch a release while A's is still being confirmed")
		close(confirmRelease)
		require.NoError(t, <-confirmed)
		synctest.Wait()
		assert.Equal(t, []string{"mousePressed", "mouseReleased", "mousePressed", "mouseReleased"}, commands, "B's later press needs exactly one final release")
		assert.Equal(t, []int64{0, 0}, releaseMasks, "both releases clear the left button; no extra release is sent")
	})
}

func sharedButtonFixture(t *testing.T, dispatch func(*input.DispatchMouseEventParams) error) (*LiveViewRegistry, string) {
	t.Helper()
	lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if mouse, ok := commandParams[input.DispatchMouseEventParams](action); ok {
				if err := dispatch(mouse); err != nil {
					return err
				}
			}
		}
		return nil
	})
	installInputTestPicture(t, lv)
	lv.mgr.cfg.TakeControlEnabled = true
	lv.viewers["A"], lv.viewers["B"] = struct{}{}, struct{}{}
	reg := lv.mgr.Live()
	reg.views[lv.sessionID] = lv
	return reg, lv.sessionID
}
