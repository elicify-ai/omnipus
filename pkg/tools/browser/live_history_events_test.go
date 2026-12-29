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

const historySectionFragment = "#section"

func TestBrowserHistoryEventsOpensAfterCachedBackToFragment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		address := historyA + historySectionFragment
		f := newHistoryEventBrowser(t, "D3", address, historyB)
		f.back(t, address)
		f.start("D4", address, historyStart)
		f.show("D2", historyA)
		f.mu.Lock()
		f.visible.URLFragment = historySectionFragment
		shown := f.visible
		f.mu.Unlock()
		f.watch.onEvent(&page.EventFrameNavigated{Frame: &shown, Type: historyRestore})
		f.requireOpen(t, 1, "D2", "after cached Back to a#section")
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

// historyPaintHold pauses the real document paint action at Chrome's evaluation
// response, without blocking frame-tree reads or the next navigation event.
func historyPaintHold(f *historyEventBrowser, loader cdp.LoaderID) (<-chan struct{}, func()) {
	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	run := f.lv.runCDP
	f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			paint, ok := action.(documentPaintAction)
			if !ok || paint.loaderID != loader {
				if err := run(ctx, timeout, action); err != nil {
					return err
				}
				continue
			}
			err := paint.Do(ctx, liveInputExecutor(func(ctx context.Context, method string, params, result any) error {
				if method == "Runtime.evaluate" {
					enterOnce.Do(func() { close(entered) })
					<-release
				}
				return f.protocol(ctx, method, params, result)
			}))
			if err != nil {
				return err
			}
		}
		return nil
	}
	return entered, func() { releaseOnce.Do(func() { close(release) }) }
}

func historyPaintReached(t *testing.T, entered <-chan struct{}, loader cdp.LoaderID) bool {
	t.Helper()
	synctest.Wait()
	select {
	case <-entered:
		t.Logf("%s paint evaluation held before the next restore", loader)
		return true
	default:
		t.Logf("%s paint evaluation did not start before the next restore", loader)
		return false
	}
}

func restoreSameHistoryAddress(f *historyEventBrowser, loader cdp.LoaderID) {
	f.show(loader, historyA)
	f.end(loader, historyA, historyRestore, false)
}

func TestBrowserHistoryEventsConfirmsFinalDocumentAtSameAddress(t *testing.T) {
	t.Run("after_first_picture", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newHistoryEventBrowser(t, "D4", historyA, historyA, historyC)
			for _, start := range []cdp.LoaderID{"D5", "D6"} {
				f.back(t, historyA)
				f.start(start, historyA, historyStart)
			}
			restoreSameHistoryAddress(f, "D3")
			synctest.Wait()
			// Chrome really shows D3 here. A picture of it is allowed, but
			// not required. If requested, confirm it before Chrome shows D2.
			prior := len(f.commands)
			if prior != 0 {
				require.Equal(t, []cdp.LoaderID{"D3"}, f.filmed, "any interim picture must be of the visible D3")
				request := f.commands[0]
				require.True(t, f.cs.CommitFrameBoundary(request.Generation, request.TargetID, 17), "the requested D3 picture can be confirmed while D3 is visible")
			}
			restoreSameHistoryAddress(f, "D2")
			f.requireOpen(t, prior+1, "D2", "after the final restore at a")
		})
	})

	t.Run("during_first_paint", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newHistoryEventBrowser(t, "D4", historyA, historyA, historyC)
			entered, release := historyPaintHold(f, "D3")
			defer release()
			for _, start := range []cdp.LoaderID{"D5", "D6"} {
				f.back(t, historyA)
				f.start(start, historyA, historyStart)
			}
			restoreSameHistoryAddress(f, "D3")
			held := historyPaintReached(t, entered, "D3")
			prior := len(f.commands)
			restoreSameHistoryAddress(f, "D2")
			// Consume D2's end before releasing D3. A frame-tree retry of
			// D3 must not substitute for handling a received D2 end.
			synctest.Wait()
			release()
			// The historical base may not start D3 at all. Still drive D2
			// and fail at the final document oracle, not the fixture barrier.
			f.requireOpen(t, prior+1, "D2", "after the final restore during D3 paint")
			require.True(t, held, "D2 must have arrived while D3 was painting for this replay to prove the overlap")
		})
	})

	t.Run("three_overlapping_restores", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newHistoryEventBrowser(t, "D5", historyA, historyA, historyA, historyC)
			enteredD4, releaseD4 := historyPaintHold(f, "D4")
			defer releaseD4()
			enteredD3, releaseD3 := historyPaintHold(f, "D3")
			defer releaseD3()
			enteredD2, releaseD2 := historyPaintHold(f, "D2")
			defer releaseD2()
			for _, start := range []cdp.LoaderID{"D6", "D7", "D8"} {
				f.back(t, historyA)
				f.start(start, historyA, historyStart)
			}
			restoreSameHistoryAddress(f, "D4")
			heldD4 := historyPaintReached(t, enteredD4, "D4")
			restoreSameHistoryAddress(f, "D3")
			// Keep D4 blocked until D3 has had a chance to start its own paint.
			heldD3 := historyPaintReached(t, enteredD3, "D3")
			releaseD4()
			synctest.Wait()
			prior := len(f.commands)
			restoreSameHistoryAddress(f, "D2")
			if heldD4 {
				require.True(t, heldD3, "the second page never reached its paint step while the first was preparing")
				// Do not let a retry of D3 stand in for accepting D2's end.
				// D2 must start its own paint before D3 can be released.
				require.True(t, historyPaintReached(t, enteredD2, "D2"), "the final page never reached its paint step while the second was preparing")
			}
			releaseD3()
			releaseD2()
			f.requireOpen(t, prior+1, "D2", "after the third restore at a during D3 paint")
			require.True(t, heldD4, "D3 must have arrived while D4 was painting")
		})
	})
}

// Guard: the ordinary end of the document being painted by initialization is
// not a second restore and must not replace the record or request another picture.
func TestBrowserHistoryEventsKeepsInitialPaintOnMatchingOrdinaryEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D2", historyA)
		entered, release := historyPaintHold(f, "D2")
		defer release()
		f.watch.events = make(chan liveDocumentEvent, 1)
		f.watch.initialize(true)
		select {
		case event := <-f.watch.events:
			require.IsType(t, &liveDocumentInitial{}, event.value)
			f.watch.onEvent(event.value)
			f.watch.processed.Store(event.sequence)
		default:
			t.Fatal("fixture did not receive the initial document event")
		}
		require.True(t, historyPaintReached(t, entered, "D2"), "initial document paint must be held before the ordinary end")
		f.watch.mu.Lock()
		initial := f.watch.work
		f.watch.mu.Unlock()
		require.NotNil(t, initial, "initial paint must have a current document record")
		f.end("D2", historyA, page.NavigationTypeNavigation, false)
		f.watch.mu.Lock()
		current := f.watch.work
		f.watch.mu.Unlock()
		require.Same(t, initial, current, "matching ordinary end must keep the initial document record")
		release()
		f.requireOpen(t, 1, "D2", "after the matching ordinary end during initial paint")
	})
}

// Guard: Stop retires the old picture before it knows the current document's
// identity. The ordinary end must not replace that still-unidentified work.
func TestBrowserHistoryEventsKeepsStopRecoveryOnOrdinaryEndBeforeTreeReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHistoryEventBrowser(t, "D2", historyA)
		entered, release := make(chan struct{}), make(chan struct{})
		var enterOnce, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		defer unblock()
		stopCalls := 0
		run := f.lv.runCDP
		f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
			for _, action := range actions {
				_, treeRead := action.(tabActionFunc)
				if !treeRead && !isPlainCommand(action, page.StopLoading.Method) {
					if err := run(ctx, timeout, action); err != nil {
						return err
					}
					continue
				}
				err := action.Do(ctx, liveInputExecutor(func(ctx context.Context, method string, params, result any) error {
					switch method {
					case page.StopLoading.Method:
						stopCalls++
						return nil
					case page.GetFrameTree.Method:
						enterOnce.Do(func() { close(entered) })
						<-release
					}
					return f.protocol(ctx, method, params, result)
				}))
				if err != nil {
					return err
				}
			}
			return nil
		}

		// No navigation-start event sets a loader before Stop creates the work.
		require.NoError(t, f.lv.dispatchInputContext(context.Background(), "viewer", LiveInput{Kind: "stop_loading"}), "fixture Stop command")
		synctest.Wait()
		require.Equal(t, 1, stopCalls, "Stop must reach Chrome exactly once")
		select {
		case <-entered:
		default:
			t.Fatal("Stop recovery did not reach the held page-tree read")
		}
		f.watch.mu.Lock()
		stopped := f.watch.work
		var loader cdp.LoaderID
		var settling bool
		if stopped != nil {
			loader, settling = stopped.loaderID, stopped.settling
		}
		f.watch.mu.Unlock()
		require.NotNil(t, stopped, "Stop must create a document record")
		require.True(t, settling, "Stop recovery must be preparing a picture while the tree reply is held")
		require.Empty(t, loader, "Stop recovery's document number must still be empty while the tree reply is held")

		f.end("D2", historyA, page.NavigationTypeNavigation, false)
		f.watch.mu.Lock()
		current := f.watch.work
		f.watch.mu.Unlock()
		require.Same(t, stopped, current, "ordinary end must keep the still-unidentified Stop recovery record")
		unblock()
		f.requireOpen(t, 1, "D2", "after the ordinary end during Stop's page-tree read")
	})
}
