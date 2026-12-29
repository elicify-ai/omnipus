package browser

// page_view.go — the screen that a page sees: the size, touch and color scheme
// that browser_navigate sets with view.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	minViewSide   = 200
	maxViewWidth  = 3840
	maxViewHeight = 2160
	// viewTouchPoints is how many fingers a touch screen reports.
	viewTouchPoints = 5
)

// pageView is a screen that a page is shown on. A width of 0 keeps the size of
// the window, and an empty scheme the one of the browser.
type pageView struct {
	width, height int
	touch         bool
	scheme        string
}

var viewPresets = map[string]pageView{
	"phone":   {width: 390, height: 844, touch: true},
	"tablet":  {width: 820, height: 1180, touch: true},
	"desktop": {width: 1280, height: 720},
}

// viewRequest is what a call asks for: nothing (nil), off, or a view.
type viewRequest struct {
	off  bool
	view pageView
}

// parseView reads the view option of a call. Names and fixed values that don't
// exist were refused before the call.
func parseView(toolName string, args map[string]any) (*viewRequest, *tools.ToolResult) {
	given, _ := args["view"].(map[string]any)
	if len(given) == 0 {
		return nil, nil
	}
	if off, _ := given["off"].(bool); off {
		for _, other := range []string{"preset", "width", "height", "touch", "scheme"} {
			if _, ok := given[other]; ok {
				return nil, optionsExclude(toolName, "off", other)
			}
		}
		return &viewRequest{off: true}, nil
	}
	for _, side := range []string{"width", "height"} {
		if refusal := onlyOneOf(toolName, given, "preset", side); refusal != nil {
			return nil, refusal
		}
	}
	var view pageView
	if preset, ok := given["preset"].(string); ok {
		view = viewPresets[preset]
	}
	width, hasWidth, widthErr := wholeNumber(toolName, given, "width")
	height, hasHeight, heightErr := wholeNumber(toolName, given, "height")
	if err := cmp.Or(widthErr, heightErr); err != nil {
		return nil, tools.ErrorResult(err.Error())
	}
	if hasWidth || hasHeight {
		view.width, view.height = width, height
		if view.width < minViewSide || view.width > maxViewWidth || view.height < minViewSide || view.height > maxViewHeight {
			return nil, tools.ErrorResult(fmt.Sprintf(
				"%s: the view must be %d to %d wide and %d to %d high.",
				toolName, minViewSide, maxViewWidth, minViewSide, maxViewHeight,
			))
		}
	}
	if touch, ok := given["touch"].(bool); ok {
		view.touch = touch
	}
	view.scheme, _ = given["scheme"].(string)
	return &viewRequest{view: view}, nil
}

// describe says in a result which view holds.
func (v pageView) describe() map[string]any {
	size, scheme := "normal", "normal"
	if v.width > 0 {
		size = fmt.Sprintf("%dx%d", v.width, v.height)
	}
	if v.scheme != "" {
		scheme = v.scheme
	}
	return map[string]any{"size": size, "touch": v.touch, "scheme": scheme}
}

// addView puts the view that the tab has now into a result. A tab that never
// had one is not mentioned, unless the call asked for a change.
func addView(result map[string]any, tab context.Context, asked *viewRequest) {
	if view, shown := shownView(tab); shown || asked != nil {
		if !shown {
			view = pageView{}
		}
		result["view"] = view.describe()
	}
}

// heldView is the view of one tab. It holds until it is switched off, the tab
// closes or the turn ends. While a person drives, it is lifted, not forgotten.
type heldView struct {
	mgr *BrowserManager
	sid string
	tab context.Context

	// View changes are serialized so that the end of a
	// turn and a person's take-over cannot overtake each other.
	gate chan struct{}

	mu     sync.Mutex
	view   pageView
	lifted bool
	ended  bool
	// release drops the step that ends the view with the turn.
	release func()
}

// heldViews holds the views of all tabs by the context of the tab.
var heldViews = struct {
	mu    sync.Mutex
	byTab map[context.Context]*heldView
}{byTab: make(map[context.Context]*heldView)}

func heldViewOf(tab context.Context) *heldView {
	heldViews.mu.Lock()
	defer heldViews.mu.Unlock()
	return heldViews.byTab[tab]
}

// shownView returns the view that the tab has to show now, if there is one.
func shownView(tab context.Context) (pageView, bool) {
	h := heldViewOf(tab)
	if h == nil {
		return pageView{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.view, !h.lifted && !h.ended
}

// setView gives the tab a view, in place of the one that it may have.
func (m *BrowserManager) setView(ctx context.Context, sid string, tab context.Context, view pageView) error {
	heldViews.mu.Lock()
	h := heldViews.byTab[tab]
	if h == nil {
		h = &heldView{mgr: m, sid: sid, tab: tab, gate: make(chan struct{}, 1), release: func() {}}
		heldViews.byTab[tab] = h
		context.AfterFunc(tab, h.forget)
	}
	heldViews.mu.Unlock()

	h.mu.Lock()
	h.view = view
	dropOld := h.release
	h.mu.Unlock()
	dropOld()

	release, err := m.atTurnEnd(ctx, "phone view", h.end)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.release = release
	h.mu.Unlock()
	err = h.show(ctx)
	if tab.Err() != nil {
		release() // the view went with the tab
		return tab.Err()
	}
	return err
}

// endView takes the view off the tab. A tab without one is left alone.
func endView(ctx context.Context, tab context.Context) error {
	h := heldViewOf(tab)
	if h == nil {
		return nil
	}
	h.mu.Lock()
	release := h.release
	h.mu.Unlock()
	if err := h.end(ctx); err != nil {
		return err // the end of the turn tries again
	}
	release()
	return nil
}

func (h *heldView) forget() {
	heldViews.mu.Lock()
	defer heldViews.mu.Unlock()
	if heldViews.byTab[h.tab] == h {
		delete(heldViews.byTab, h.tab)
	}
}

// end takes the view off for good. A tab that is gone counts as done.
func (h *heldView) end(ctx context.Context) error {
	h.mu.Lock()
	h.ended = true
	h.mu.Unlock()
	if err := h.show(ctx); err != nil {
		return err
	}
	h.forget()
	return nil
}

// lift takes the view off while a person drives, or puts it back.
func (h *heldView) lift(ctx context.Context, lifted bool) error {
	h.mu.Lock()
	h.lifted = lifted
	h.mu.Unlock()
	return h.show(ctx)
}

// show brings the tab to the state that the fields ask for.
func (h *heldView) show(ctx context.Context) error {
	select {
	case h.gate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-h.gate }()
	if h.tab.Err() != nil {
		return nil
	}
	view, shown := shownView(h.tab)
	err := h.mgr.showView(ctx, h.sid, h.tab, view, shown)
	if err != nil && h.tab.Err() != nil {
		return nil
	}
	return err
}

// showView puts the view on the tab, or takes it off. The tab that the live
// picture shows goes the way of every size change, so that the picture and the
// person's clicks follow. Any other tab has no picture.
func (m *BrowserManager) showView(ctx context.Context, sid string, tab context.Context, view pageView, shown bool) error {
	lv, watched := m.live.lookup(sid)
	if active, _, err := m.activeTargetSnapshot(sid); err != nil || active != tab {
		watched = false
	}
	if !watched {
		run, cancel := context.WithTimeout(tab, viewportOperationTimeout)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		err := runTab(run, viewCommands(view, shown, 0)...)
		return errors.Join(err, ctx.Err())
	}
	if !shown {
		return lv.removePageView(ctx, tab)
	}
	if _, err := lv.applyPageView(ctx, tab); err != nil && !errors.Is(err, errViewChanged) {
		return err
	}
	return nil // or it ended meanwhile, and whoever ended it takes it off
}

// viewCommands are the commands that put a view on a tab or take it off. scale
// is the sharpness of the picture, 0 for the one of the browser.
func viewCommands(view pageView, shown bool, scale float64) []tabAction {
	if !shown {
		view = pageView{}
	}
	var size tabAction = newTabCommand(emulation.ClearDeviceMetricsOverride, cdp.Empty{})
	if view.width > 0 || scale > 1 {
		// Not the browser's "mobile": with it, a page that says nothing about its
		// width is laid out 980 wide, whatever the size of the screen.
		size = newTabCommand(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
			Width: int64(view.width), Height: int64(view.height), DeviceScaleFactor: scale,
		})
	}
	touch := emulation.SetTouchEmulationEnabledParams{Enabled: view.touch}
	if view.touch {
		touch.MaxTouchPoints = viewTouchPoints
	}
	return []tabAction{
		size,
		newTabCommand(emulation.SetTouchEmulationEnabled, touch),
		newTabCommand(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
			Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: view.scheme}},
		}),
	}
}

// hasTouchView says whether the tab is shown on a touch screen now. A plain
// click is a tap then.
func hasTouchView(tab context.Context) bool {
	view, shown := shownView(tab)
	return shown && view.touch
}

// tapAt touches the page with one finger and lets go, while the keys in modifiers
// are held (the sum of chromedp.Modifier values, 0 for none). The browser makes the
// click of it. Its own switch that turns mouse clicks into touches loses some.
func tapAt(x, y float64, modifiers int64) tabAction {
	return tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		for _, event := range []input.DispatchTouchEventParams{
			{Type: input.DispatchTouchEventTypeTouchStart, TouchPoints: []*input.TouchPoint{{X: x, Y: y}}, Modifiers: modifiers},
			{Type: input.DispatchTouchEventTypeTouchEnd, TouchPoints: []*input.TouchPoint{}, Modifiers: modifiers},
		} {
			if _, err := cdp.Call(ctx, s, input.DispatchTouchEvent, event); err != nil {
				return err
			}
		}
		return nil
	})
}

var _ = watchWheel(wheelWatcher{name: "phone view", changed: func(
	ctx context.Context, m *BrowserManager, tabSet string, held bool,
) error {
	heldViews.mu.Lock()
	var views []*heldView
	for _, h := range heldViews.byTab {
		if h.mgr == m && h.sid == tabSet {
			views = append(views, h)
		}
	}
	heldViews.mu.Unlock()
	errs := make([]error, 0, len(views))
	for _, h := range views {
		errs = append(errs, h.lift(ctx, held))
	}
	return errors.Join(errs...)
}})

// errViewChanged says that a view began or ended while a size change waited for
// its turn, so that the change no longer fits.
var errViewChanged = errors.New("browser live: the view of the page changed meanwhile")

// applyPageView shows the tab in its view and lets the live picture follow. The
// window keeps its size: the view is smaller than some windows can be.
func (lv *LiveView) applyPageView(caller, tabCtx context.Context) (bool, error) {
	var cs *CaptureSession
	var ready CaptureFrameState
	return lv.withViewportAdmission(caller, tabCtx, func(operation context.Context) (applied bool, err error) {
		view, shown := shownView(tabCtx)
		if !shown {
			return false, errViewChanged
		}
		width, height, scale := lv.sizeInView(view)
		cs, err = lv.changeView(operation, viewCommands(view, true, scale), scale)
		if err != nil {
			return false, err
		}
		ready, err = lv.measureView(operation, tabCtx, cs, width, height)
		return true, err
	}, func(operation context.Context) error {
		return recaptureMeasured(operation, cs, ready)
	})
}

// sizeInView returns the size of the page in a view and the sharpness of its
// picture.
func (lv *LiveView) sizeInView(view pageView) (width, height int, scale float64) {
	lv.mu.Lock()
	width, height, scale = lv.lastRequestedW, lv.lastRequestedH, max(lv.lastRequestedScale, 1)
	lv.mu.Unlock()
	if view.width > 0 {
		width, height = view.width, view.height
	}
	if float64(width)*float64(height)*scale*scale > maxViewportPhysicalPixels {
		scale = 1
	}
	return width, height, scale
}

// keepViewSize sends the size of the view again. When the tab goes to another
// page, the browser draws that one in the size of the window at first, and the
// picture would show it like that.
func (lv *LiveView) keepViewSize(ctx, tab context.Context) error {
	view, shown := shownView(tab)
	if !shown || view.width == 0 {
		return nil
	}
	_, _, scale := lv.sizeInView(view)
	return lv.runCDP(ctx, viewportSetTimeout, viewCommands(view, true, scale)[0])
}

// removePageView takes the view off the tab. The tab gets back the size that the
// person's window asked for, or that of the browser window if none did.
func (lv *LiveView) removePageView(caller, tabCtx context.Context) error {
	var cs *CaptureSession
	var ready CaptureFrameState
	var width, height int
	var scale float64
	_, err := lv.withViewportAdmission(caller, tabCtx, func(operation context.Context) (applied bool, err error) {
		lv.mu.Lock()
		width, height, scale = lv.lastRequestedW, lv.lastRequestedH, max(lv.lastRequestedScale, 1)
		lv.mu.Unlock()
		cs, err = lv.changeView(operation, viewCommands(pageView{}, false, scale), scale)
		if err != nil || width > 0 {
			return err == nil, err
		}
		ready, err = lv.measureView(operation, tabCtx, cs, 0, 0)
		return true, err
	}, func(operation context.Context) error {
		return recaptureMeasured(operation, cs, ready)
	})
	if err != nil || width <= 0 {
		return err
	}
	_, err = lv.applyViewportContext(caller, tabCtx, width, height, scale)
	return err
}

// changeView sends the commands. The picture so far shows another size, so it is
// marked as out of date first.
func (lv *LiveView) changeView(operation context.Context, commands []tabAction, scale float64) (*CaptureSession, error) {
	cs := lv.mgr.CaptureSessionForPanel(lv.sessionID)
	if cs != nil {
		_, id, err := lv.mgr.activeTargetSnapshot(lv.sessionID)
		if err != nil {
			return nil, err
		}
		if _, err := cs.BeginFrameTransition(string(id), 0, 0, scale); err != nil {
			return nil, err
		}
	}
	lv.invalidateCSSViewportCache()
	return cs, lv.runCDP(operation, viewportSetTimeout, commands...)
}

// measureView waits until the page has its new size, width and height if they
// are known, and starts the picture with what the page really has.
func (lv *LiveView) measureView(
	operation, tabCtx context.Context, cs *CaptureSession, width, height int,
) (ready CaptureFrameState, err error) {
	if width > 0 {
		if _, _, settleErr := lv.settleCSSViewport(operation, width, height); settleErr != nil {
			return ready, settleErr
		}
	}
	if cs == nil {
		return ready, nil
	}
	measured, err := lv.measureCaptureFrame(operation, cs)
	if err != nil {
		return ready, err
	}
	if err := lv.acceptViewportConvergence(operation, tabCtx, measured, true); err != nil {
		return ready, err
	}
	return cs.BeginFrameTransition(measured.TargetID, measured.Width, measured.Height, measured.Scale)
}
