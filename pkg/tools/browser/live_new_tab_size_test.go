package browser

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/stretchr/testify/require"
)

// newTabSize is a tab that has just been opened in a panel of 800x600.
type newTabSize struct {
	*viewportFrameFixture
	tab    context.Context
	scales int
}

// openNewTabSize opens the tab. Its page has the size inner, which each setting of the
// window can change through bounds.
func openNewTabSize(t *testing.T, inner chromePageSize, bounds func(windowBoundsAction) chromePageSize) *newTabSize {
	t.Helper()
	f := &newTabSize{viewportFrameFixture: newViewportFrameFixture(t)}
	_, err := f.mgr.OpenTab(testSessionID)
	require.NoError(t, err)
	f.tab, _, err = f.mgr.activeTargetSnapshot(testSessionID)
	require.NoError(t, err)
	f.lv.mu.Lock()
	f.lv.tabCtx, f.lv.lastKnownActiveCtx, f.lv.pendingViewportTarget = f.tab, f.tab, f.tab
	f.lv.mu.Unlock()
	f.measuredScale = 2
	page := inner
	inside := f.lv.runCDP
	f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			switch a := action.(type) {
			case windowBoundsAction:
				page = bounds(a)
			case viewportContentGeometryAction:
				*a.width, *a.height = page.width, page.height
				*a.clientWidth, *a.clientHeight = page.width-page.scrollBar, page.height
			}
			if isScaleAction(action) {
				f.scales++
			}
			f.measuredW, f.measuredH = page.width-page.scrollBar, page.height
		}
		return inside(ctx, timeout, actions...)
	}
	return f
}

type chromePageSize struct{ width, height, scrollBar int }

// The window has the size of the panel already, as after every size command. Setting it
// again would make the page too small first, and wait for a size that cannot come.
func TestNewTabInAWindowThatFitsKeepsItAndDoesNotWait(t *testing.T) {
	for name, inner := range map[string]chromePageSize{
		"exactly": {800, 600, 0}, "nearly": {792, 608, 0}, "with a scroll bar": {800, 600, 15},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := openNewTabSize(t, inner, func(windowBoundsAction) chromePageSize { return inner })
				start := time.Now()
				f.lv.reapplyViewportPass(f.tab, 800, 600, 2)
				require.Zero(t, time.Since(start), "nothing to wait for")
				require.Zero(t, f.bounds, "the window must stay as it is")
				require.Equal(t, 1, f.scales, "each tab needs its own sharpness")
				require.Len(t, f.commands, 1, "one picture of the new tab")
				_, target, err := f.mgr.activeTargetSnapshot(testSessionID)
				require.NoError(t, err)
				frame := f.commands[0]
				require.Equal(t, string(target), frame.TargetID)
				require.Equal(t, [2]int{inner.width - inner.scrollBar, inner.height}, [2]int{frame.Width, frame.Height})
				f.lv.mu.Lock()
				defer f.lv.mu.Unlock()
				require.Equal(t, [2]int{inner.width - inner.scrollBar, inner.height}, [2]int{f.lv.cssViewportW, f.lv.cssViewportH}, "clicks are mapped with the size of the page")
				require.InDelta(t, 2, f.lv.cssViewportScale, 0)
				require.Nil(t, f.lv.pendingViewportTarget)
				require.False(t, f.lv.pageSize.changing)
				require.True(t, f.lv.pageSize.since.IsZero(), "no size changed, so no click is refused for it")
			})
		})
	}
}

// Such a tab still waits for its size, and the first click after that reaches the page.
func TestNewTabInAWindowThatDoesNotFitGetsTheSizeAndTheFirstClick(t *testing.T) {
	const controls = 87 // the height of Chrome's own controls
	for name, inner := range map[string]chromePageSize{
		"too small": {800, 591, 0}, "too large": {1280, 720, 0}, "not laid out": {},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const viewer, late = "panel", 100 * time.Millisecond
				var asked [][2]int
				f := openNewTabSize(t, inner, func(a windowBoundsAction) chromePageSize {
					asked = append(asked, [2]int{a.width, a.height})
					return chromePageSize{a.width, a.height - controls, 0}
				})
				f.reg.mgr, f.mgr.cfg.TakeControlEnabled = f.mgr, true
				f.lv.viewers[viewer] = struct{}{}
				f.lv.lastRequestedW, f.lv.lastRequestedH, f.lv.lastRequestedScale = 800, 600, 2
				var pressed [][2]float64
				inside := f.lv.runCDP
				f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
					for _, action := range actions {
						if _, is := action.(windowBoundsAction); is {
							time.Sleep(late)
						}
						if mouse, is := commandParams[input.DispatchMouseEventParams](action); is && mouse.Type == input.DispatchMouseEventTypeMousePressed {
							require.Equal(t, [2]int{800, 600}, [2]int{f.measuredW, f.measuredH}, "the click came before the size")
							pressed = append(pressed, [2]float64{mouse.X, mouse.Y})
						}
					}
					return inside(ctx, timeout, actions...)
				}
				start := time.Now()
				require.True(t, f.lv.reapplyViewportToNewTarget(f.tab))
				// "Open tab" is answered after this.
				require.NoError(t, f.reg.RefreshCaptureFrameContext(t.Context(), testSessionID, f.cs))
				require.GreaterOrEqual(t, time.Since(start), 2*late, "the new tab must wait for its size")
				require.Equal(t, [][2]int{{800, 600}, {800, 600 + controls}}, asked)
				require.Len(t, f.commands, 1, "one picture of the new tab")
				require.Equal(t, [2]int{800, 600}, [2]int{f.commands[0].Width, f.commands[0].Height})
				require.NoError(t, f.reg.InputContext(t.Context(), testSessionID, viewer, LiveInput{
					Kind: "mouse_down", Button: "left", HasXY: true, X: 100, Y: 75, ReceivedAt: time.Now(),
					CaptureWidth: 800, CaptureHeight: 600, TabID: sharedViewerInputTabID(t, f.mgr, testSessionID),
				}))
				require.Equal(t, [][2]float64{{100, 75}}, pressed, "the first click must reach the page")
			})
		})
	}
}

// A person's own size command always sets the window, also when the page has the size.
func TestSizeCommandOfAPersonStillSetsTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inner := chromePageSize{800, 600, 0}
		f := openNewTabSize(t, inner, func(windowBoundsAction) chromePageSize { return inner })
		applied, err := f.reg.SetViewportContext(t.Context(), testSessionID, 800, 600, 2)
		require.NoError(t, err)
		require.True(t, applied)
		require.Equal(t, 1, f.bounds)
	})
}

// The same in a real Chrome: every later tab has the size of the first one. Only the last
// one, whose window got another size meanwhile, gets it set again. Each takes a click.
func TestLaterTabsInChromeHaveTheSizeAndTakeTheFirstClick(t *testing.T) {
	_, mgr := newSharedBrowserPage(t)
	first := sharedBrowserTab(t, mgr)
	viewer := attachSharedBrowserViewer(t, mgr, "panel")
	applied, err := viewer.live.SetViewportContext(t.Context(), testSessionID, 900, 640, 2)
	require.NoError(t, err)
	require.True(t, applied)
	lv, ok := viewer.live.lookup(testSessionID)
	require.True(t, ok)
	asked := make(chan CaptureFrameState, 64)
	cs, _ := adapterFixture(t)
	cs.mgr, cs.panelSessionID = mgr, lv.sessionID
	mgr.captureMu.Lock()
	mgr.captures = map[string]*CaptureSession{lv.sessionID: cs}
	mgr.captureMu.Unlock()
	_, _, err = cs.BindIngestRecaptureContext(t.Context(), func(string, *string, int, int, int) error { return nil }, func(_ context.Context, frame CaptureFrameState, _ func() bool) error {
		asked <- frame
		return nil
	}, func() {})
	require.NoError(t, err)
	var set atomic.Int32
	inside := lv.runCDP
	lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if _, is := action.(windowBoundsAction); is {
				set.Add(1)
			}
		}
		return inside(ctx, timeout, actions...)
	}
	for _, tab := range []string{"second", "third", "fourth", "after another window size"} {
		fits := tab != "after another window size"
		if !fits {
			require.NoError(t, runTab(first, windowBoundsAction{width: 620, height: 480}))
		}
		set.Store(0)
		for len(asked) > 0 {
			<-asked
		}
		start := time.Now()
		opened, openErr := mgr.openTab(t.Context(), testSessionID)
		require.NoError(t, openErr)
		open := time.Since(start)
		page := opened.entry.ctx
		require.NoError(t, runTab(page, evaluateScript(`addEventListener('mousedown', e => { window.hit = [e.clientX, e.clientY] })`, nil)))
		start = time.Now()
		require.NoError(t, viewer.live.RefreshCaptureFrameContext(t.Context(), lv.sessionID, cs)) // as after every tab command
		t.Logf("%s: open after %v, its size after another %v, window set %d times", tab, open, time.Since(start), set.Load())
		require.Equal(t, fits, set.Load() == 0, "%s: only a window that does not fit is set", tab)
		var size struct{ W, H, Scale float64 }
		sharedBrowserRead(t, page, `({W: innerWidth, H: innerHeight, Scale: devicePixelRatio})`, &size)
		require.InDelta(t, 900, size.W, viewportDriftTolerancePx)
		require.InDelta(t, 640, size.H, viewportDriftTolerancePx)
		require.InDelta(t, 2, size.Scale, 0.01, "each tab needs its own sharpness")
		viewer.click(t, LiveInput{Button: "left", HasXY: true, X: 100, Y: 75, ReceivedAt: time.Now(), CaptureWidth: size.W, CaptureHeight: size.H, TabID: sharedViewerInputTabID(t, mgr, testSessionID)})
		var hit []float64
		sharedBrowserWait(t, page, `window.hit || []`, &hit, func() bool { return len(hit) == 2 }, tab+": the first click must reach the page")
		require.InDeltaSlice(t, []float64{100, 75}, hit, 1)
		time.Sleep(300 * time.Millisecond) // a second request would come within this time
		require.Len(t, asked, 1, "%s: one request for a recording", tab)
		frame := <-asked
		require.Equal(t, string(opened.entry.targetID), frame.TargetID)
		require.InDelta(t, 2, frame.Scale, 0.01)
	}
}
