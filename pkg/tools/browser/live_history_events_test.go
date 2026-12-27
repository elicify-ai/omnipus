package browser

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
)

const (
	historyFrame = "main"
	// Public literal: the typed-address command performs URL validation, but
	// the protocol stand-in below never issues a network request.
	historyA = "https://8.8.8.8/a"
	historyB = "https://8.8.8.8/b"
	historyC = "https://8.8.8.8/c"
)

type historyEventBrowser struct {
	*viewportFrameFixture
	watch *liveDocumentWatch

	mu      sync.Mutex
	visible cdp.Frame
	entries []*page.NavigationEntry
	index   int
	typed   string
	filmed  []cdp.LoaderID
	clicks  []historyEventClick
}

type historyEventClick struct {
	loader cdp.LoaderID
	kind   string
	button input.MouseButton
	x, y   float64
}

func newHistoryEventBrowser(t *testing.T, initial cdp.LoaderID, addresses ...string) *historyEventBrowser {
	t.Helper()
	f := &historyEventBrowser{viewportFrameFixture: newViewportFrameFixture(t), index: len(addresses) - 1}
	f.mgr.ssrf = security.NewSSRFChecker(nil)
	for i, url := range addresses {
		f.entries = append(f.entries, &page.NavigationEntry{ID: int64(i + 1), URL: url})
	}
	f.show(initial, addresses[f.index])
	f.atSend = func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.filmed = append(f.filmed, f.visible.LoaderID)
	}
	ctx, cancel := context.WithCancel(f.lv.tabCtx)
	t.Cleanup(cancel)
	f.watch = &liveDocumentWatch{lv: f.lv, ctx: ctx, target: f.lv.tabCtx, frameID: historyFrame, loaderID: initial}
	f.lv.documentWatch = f.watch
	viewport := f.lv.runCDP
	f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			var err error
			switch action.(type) {
			case windowBoundsAction, layoutMetricsAction, viewportFrameGeometryAction:
				err = viewport(ctx, timeout, action)
			default:
				err = action.Do(ctx, liveInputExecutor(f.protocol))
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	return f
}

func (f *historyEventBrowser) protocol(_ context.Context, method string, params, result any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch method {
	case "Page.getNavigationHistory":
		r := fixtureValue[*page.GetNavigationHistoryResult](result)
		r.CurrentIndex, r.Entries = int64(f.index), f.entries
	case "Page.navigateToHistoryEntry":
		entry := fixtureValue[page.NavigateToHistoryEntryParams](params).EntryID
		if f.index == 0 || f.entries[f.index-1].ID != entry {
			return fmt.Errorf("Back command chose history entry %d from index %d", entry, f.index)
		}
		// The history cursor reflects where the browser is headed. Its visible
		// document changes separately, never as a side effect of a CDP read.
		f.index--
	case "Page.navigate":
		f.typed = fixtureValue[page.NavigateParams](params).URL
	case "Page.getFrameTree":
		visible := f.visible
		fixtureValue[*page.GetFrameTreeResult](result).FrameTree = &page.FrameTree{Frame: &visible}
	case "Page.createIsolatedWorld":
		fixtureValue[*page.CreateIsolatedWorldResult](result).ExecutionContextID = 1
	case "Runtime.evaluate":
		// Chrome-side stand-in: the two animation frames have been painted.
	case "Input.dispatchMouseEvent":
		mouse := fixtureValue[input.DispatchMouseEventParams](params)
		f.clicks = append(f.clicks, historyEventClick{loader: f.visible.LoaderID, kind: string(mouse.Type), button: mouse.Button, x: mouse.X, y: mouse.Y})
	default:
		return fmt.Errorf("unexpected history test protocol command %s", method)
	}
	return nil
}

func (f *historyEventBrowser) show(loader cdp.LoaderID, url string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.visible = cdp.Frame{ID: historyFrame, LoaderID: loader, URL: url}
}

func (f *historyEventBrowser) back(t *testing.T, wantAddress string) {
	t.Helper()
	before := f.index
	require.NoError(t, f.lv.dispatchInputContext(context.Background(), "viewer", LiveInput{Kind: "navigate_back"}), "fixture Back command")
	require.Equal(t, before-1, f.index, "Back must actually be sent to Chrome")
	require.Equal(t, wantAddress, f.entries[f.index].URL, "Back must target the intended history entry")
}

func (f *historyEventBrowser) start(loader cdp.LoaderID, url string, kind page.FrameStartedNavigatingNavigationType) {
	f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: historyFrame, LoaderID: loader, URL: url, NavigationType: kind})
}

func (f *historyEventBrowser) end(loader cdp.LoaderID, url string, kind page.NavigationType, embedded bool) {
	frame := &cdp.Frame{ID: historyFrame, LoaderID: loader, URL: url}
	if embedded {
		frame.ID, frame.ParentID = "child", historyFrame
	}
	f.watch.onEvent(&page.EventFrameNavigated{Frame: frame, Type: kind})
}

func historyDocumentPending(cs *CaptureSession) bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.documentPendingLocked()
}

func historyWatchLoader(w *liveDocumentWatch) cdp.LoaderID {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.loaderID
}

func (f *historyEventBrowser) requireClosed(t *testing.T, pictures int, at string) {
	t.Helper()
	synctest.Wait()
	require.True(t, historyDocumentPending(f.cs), "%s: server finished the wrong document", at)
	require.False(t, f.cs.FrameState().Ready, "%s: server confirmed a picture of the wrong document", at)
	require.Len(t, f.commands, pictures, "%s: requested a picture before the current page change finished", at)
}

// Document completion and media confirmation are the server-side conditions
// behind S10, not an assertion about whether the panel renders P3. A click
// cannot stand in for either condition after input stops depending on video.
func (f *historyEventBrowser) requireOpen(t *testing.T, pictures int, shown cdp.LoaderID, at string) {
	t.Helper()
	synctest.Wait()
	require.False(t, historyDocumentPending(f.cs), "%s: server document watch left the page change pending", at)
	require.Equal(t, shown, historyWatchLoader(f.watch), "%s: watch finished for the wrong document", at)
	require.Len(t, f.commands, pictures, "%s: want exactly one new picture for this page change", at)
	require.Equal(t, shown, f.filmed[pictures-1], "%s: encoder was asked to film the wrong document", at)
	request := f.commands[pictures-1]
	require.False(t, f.cs.FrameState().Ready, "%s: server confirmed the picture before the encoder replied", at)
	require.Equal(t, f.before.TargetID, request.TargetID, "%s: recapture targeted the wrong tab", at)
	require.True(t, f.cs.CommitFrameBoundary(request.Generation, request.TargetID, uint32(17+pictures)), "%s: the requested picture must be accepted", at)
	confirmed := f.cs.FrameState()
	require.True(t, confirmed.Ready, "%s: the requested picture was not confirmed", at)
	require.Equal(t, request.Generation, confirmed.Generation, "%s: confirmed the wrong picture", at)

	clickStart := len(f.clicks)
	for _, kind := range []string{"mouse_down", "mouse_up"} {
		in := LiveInput{
			Kind: kind, HasXY: true, Button: "left", X: 50, Y: 50,
			CaptureWidth: float64(confirmed.Width), CaptureHeight: float64(confirmed.Height),
		}
		require.NoError(t, f.lv.dispatchInputContext(context.Background(), "viewer", in), "%s: %s to the shown document", at, kind)
	}
	require.Equal(t, []historyEventClick{
		{loader: shown, kind: string(chromedp.MousePressed), button: input.MouseButtonLeft, x: 50, y: 50},
		{loader: shown, kind: string(chromedp.MouseReleased), button: input.MouseButtonLeft, x: 50, y: 50},
	}, f.clicks[clickStart:], "%s: one complete click must arrive at the shown document", at)
	synctest.Wait()
	require.Len(t, f.commands, pictures, "%s: requested a duplicate picture after confirmation", at)
}

const (
	historyStart   = page.FrameStartedNavigatingNavigationTypeHistoryDifferentDocument
	historyRestore = page.NavigationTypeBackForwardCacheRestore
)

func TestBrowserHistoryEventsOpensAfterCachedBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D3", historyA, historyB)
		f.back(t, historyA)
		f.start("D4", historyA, historyStart)
		f.show("D2", historyA)
		f.end("D2", historyA, historyRestore, false)
		f.requireOpen(t, 1, "D2", "after Back to a")
	})
}

func TestBrowserHistoryEventsOpensAfterEachSequentialBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D4", historyA, historyB, historyC)
		f.back(t, historyB)
		f.start("D5", historyB, historyStart)
		f.show("D3", historyB)
		f.end("D3", historyB, historyRestore, false)
		f.requireOpen(t, 1, "D3", "after first Back to b")
		f.back(t, historyA)
		f.start("D6", historyA, historyStart)
		f.show("D2", historyA)
		f.end("D2", historyA, historyRestore, false)
		f.requireOpen(t, 2, "D2", "after second Back to a")
	})
}

func TestBrowserHistoryEventsOnlyOpensAfterLatestBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D4", historyA, historyB, historyC)
		f.back(t, historyB)
		f.start("D5", historyB, historyStart)
		f.back(t, historyA)
		f.start("D6", historyA, historyStart)
		f.show("D3", historyB)
		f.end("D3", historyB, historyRestore, false)
		f.requireClosed(t, 0, "after superseded Back to b")
		f.show("D2", historyA)
		f.end("D2", historyA, historyRestore, false)
		f.requireOpen(t, 1, "D2", "after latest Back to a")
	})
}

// Guard: a late cache restore must not finish the newer typed navigation.
func TestBrowserHistoryEventsOnlyOpensAfterNewTypedAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D3", historyA, historyC)
		f.back(t, historyA)
		f.start("D4", historyA, historyStart)
		require.NoError(t, f.lv.dispatchInputContext(context.Background(), "viewer", LiveInput{Kind: "navigate", URL: historyB}), "fixture navigate command")
		require.Equal(t, historyB, f.typed, "typed address must actually be sent to Chrome")
		f.start("D5", historyB, page.FrameStartedNavigatingNavigationTypeDifferentDocument)
		f.show("D2", historyA)
		f.end("D2", historyA, historyRestore, false)
		f.requireClosed(t, 0, "after late Back to a")
		f.show("D5", historyB)
		f.end("D5", historyB, page.NavigationTypeNavigation, false)
		f.requireOpen(t, 1, "D5", "after typed address b")
	})
}

func TestBrowserHistoryEventsOnlyOpensAfterMainFrameRestores(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D3", historyA, historyB)
		f.back(t, historyA)
		f.start("D4", historyA, historyStart)
		f.end("D2", historyA, historyRestore, true)
		f.requireClosed(t, 0, "after an embedded frame's end")
		f.show("D2", historyA)
		f.end("D2", historyA, historyRestore, false)
		f.requireOpen(t, 1, "D2", "after the main frame's end")
	})
}

// Guard: reloading on Back is an ordinary load, not a memory restore.
func TestBrowserHistoryEventsOnlyOpensAfterMatchingReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D2", historyA, historyB)
		f.back(t, historyA)
		f.start("D3", historyA, historyStart)
		f.end("D1", historyA, page.NavigationTypeNavigation, false)
		f.requireClosed(t, 0, "after an outdated ordinary end")
		f.show("D3", historyA)
		f.end("D3", historyA, page.NavigationTypeNavigation, false)
		f.requireOpen(t, 1, "D3", "after the matching ordinary end")
	})
}

func TestBrowserHistoryEventsOnlyOpensForLatestDocumentAtSameAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D4", historyA, historyA, historyC)
		f.back(t, historyA)
		f.start("D5", historyA, historyStart)
		f.back(t, historyA)
		f.start("D6", historyA, historyStart)
		// The first document is briefly visible while the second Back is
		// pending. An honest frame-tree read reports it, not D6 or D2.
		f.show("D3", historyA)
		f.end("D3", historyA, historyRestore, false)
		f.requireClosed(t, 0, "after the first document at a")
		f.show("D2", historyA)
		f.end("D2", historyA, historyRestore, false)
		f.requireOpen(t, 1, "D2", "after the second document at a")
	})
}
