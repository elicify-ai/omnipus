package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
)

// Repair round 2 row 6: a second person's click must not wait for the
// first person's reload. Only Chrome's reply to reload is held here.
func TestSharedViewerClickDoesNotWaitForAnotherViewersReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reloadAtChrome := make(chan struct{})
		releaseReload := make(chan struct{})
		reloadDone := make(chan error, 1)
		defer close(releaseReload)
		type mouseEvent struct {
			kind string
			x, y float64
		}
		var delivered []mouseEvent
		var width, height int64
		lv := newNavigateTestLiveView(t, func(ctx context.Context, _ time.Duration, actions ...tabAction) error {
			for _, action := range actions {
				if measure, ok := action.(layoutMetricsAction); ok {
					*measure.w, *measure.h = width, height
				}
				if _, ok := commandParams[page.ReloadParams](action); ok {
					close(reloadAtChrome)
					select {
					case <-releaseReload:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				if mouse, ok := commandParams[input.DispatchMouseEventParams](action); ok {
					delivered = append(delivered, mouseEvent{string(mouse.Type), mouse.X, mouse.Y})
				}
			}
			return nil
		})
		frame := installInputTestPicture(t, lv)
		width, height = int64(frame.Width), int64(frame.Height)
		lv.mgr.cfg.TakeControlEnabled = true
		registry := lv.mgr.Live()
		registry.views[lv.sessionID] = lv
		const first, second = "reloading-viewer", "clicking-viewer"
		lv.viewers[first], lv.viewers[second] = struct{}{}, struct{}{}
		go func() {
			reloadDone <- registry.InputContext(context.Background(), lv.sessionID, first, LiveInput{Kind: "reload"})
		}()
		synctest.Wait()
		select {
		case <-reloadAtChrome:
		case err := <-reloadDone:
			t.Fatalf("the reload did not reach Chrome: %v", err)
		default:
			t.Fatal("the fixture did not observe the reload at Chrome")
		}

		// Shorter than the reload's budget. Virtual time makes this a bounded
		// ordering check, not a measurement of the machine's speed.
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		click := LiveInput{Kind: "mouse_down", Button: "left", HasXY: true, X: 40, Y: 60, CaptureWidth: float64(frame.Width), CaptureHeight: float64(frame.Height)}
		assert.NoError(t, registry.InputContext(ctx, lv.sessionID, second, click), "the other viewer's press must reach Chrome before the reload is released")
		click.Kind = "mouse_up"
		assert.NoError(t, registry.InputContext(ctx, lv.sessionID, second, click), "the other viewer's release must reach Chrome before the reload is released")
		assert.Equal(t, []mouseEvent{{string(chromedp.MousePressed), 40, 60}, {string(chromedp.MouseReleased), 40, 60}}, delivered, "exact click in press-release order while Chrome is still handling the reload")
		select {
		case err := <-reloadDone:
			t.Fatalf("the reload must still be outstanding when the click is checked: %v", err)
		default:
		}
	})
}
