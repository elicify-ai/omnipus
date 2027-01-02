package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 4 §14: refuse a click received before resize completion, but let
// a fresh click reach Chrome even if the video sends no new-size picture.
func TestSharedClickAfterResizeDoesNotNeedANewPicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newViewportFrameFixture(t)
		f.reg.mgr = f.mgr
		f.mgr.cfg.TakeControlEnabled = true
		const viewer = "resize-viewer"
		f.lv.viewers[viewer] = struct{}{}
		w, h := f.before.Width+100, f.before.Height+100
		f.measuredW, f.measuredH, f.measuredScale = w, h, f.before.Scale
		var mouse []input.DispatchMouseEventParams
		run := f.lv.runCDP
		f.lv.runCDP = func(ctx context.Context, budget time.Duration, actions ...tabAction) error {
			for _, action := range actions {
				if cmd, ok := commandParams[input.DispatchMouseEventParams](action); ok {
					mouse = append(mouse, *cmd)
				}
			}
			return run(ctx, budget, actions...)
		}

		point := LiveInput{
			Kind: "mouse_down", Button: "left", HasXY: true, X: 100, Y: 75, ReceivedAt: time.Now(),
			CaptureWidth: float64(f.before.Width), CaptureHeight: float64(f.before.Height),
		}
		time.Sleep(time.Millisecond) // Distinguish the earlier input from actual resize completion on the virtual clock.
		applied, err := f.reg.SetViewerSizeContext(context.Background(), f.lv.sessionID, viewer, w, h, f.before.Scale)
		require.NoError(t, err)
		require.True(t, applied)
		require.Positive(t, f.bounds, "outer bounds were sent to Chrome")
		require.Len(t, f.commands, 1, "the capture edge received a resize, but sends no picture")
		pending := f.cs.FrameState()
		require.Equal(t, [2]int{w, h}, [2]int{pending.Width, pending.Height})
		require.False(t, pending.Ready, "no new-size picture was sent")

		assert.EqualError(t, f.reg.InputContext(context.Background(), f.lv.sessionID, viewer, point),
			"browser live: the size of the page was not known at that moment, so your last click or scroll was not sent; do it again if it is still needed",
			"a click received before resize completion must report why it did not dispatch")
		assert.Empty(t, mouse, "the old click never reached Chrome")
		time.Sleep(time.Millisecond)
		point.ReceivedAt = time.Now()
		require.NoError(t, f.reg.InputContext(context.Background(), f.lv.sessionID, viewer, point), "a fresh click reaches Chrome without a new picture")
		point.Kind = "mouse_up"
		require.NoError(t, f.reg.InputContext(context.Background(), f.lv.sessionID, viewer, point))
		require.Len(t, mouse, 2)
		assert.Equal(t, [2]string{"mousePressed", "mouseReleased"}, [2]string{string(mouse[0].Type), string(mouse[1].Type)})
		// The click on the 800×600 picture maps to the 900×700 viewport: (100×900/800, 75×700/600).
		assert.Equal(t, [2]float64{112.5, 87.5}, [2]float64{mouse[0].X, mouse[0].Y})
		assert.False(t, f.cs.FrameState().Ready, "input must not require the video to recover")
	})
}
