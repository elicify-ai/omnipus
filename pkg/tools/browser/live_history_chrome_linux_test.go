package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/captureext"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

const historyChromeWait = 45 * time.Second
const historyViewer = "viewer"

// The click target occupies x=0..199, y=0..99; the real link is below it.
const historyPageHTML = `<!doctype html><meta charset="utf-8">
<style>
body { margin: 0 }
button, a { display: block; width: 200px; height: 100px }
</style>
<script>window.clicks = 0</script>
<button id="section" onclick="window.clicks++; this.textContent = window.clicks">Click counter</button>`

type historyChromeEvent struct {
	url      string
	fragment string
	loader   cdp.LoaderID
	start    bool
	kind     page.NavigationType
}

type historyChrome struct {
	mgr        *BrowserManager
	cs         *CaptureSession
	tab        context.Context
	panel      string
	site       string
	events     <-chan historyChromeEvent
	recaptures sync.Map // capture generation -> successfully written request
}

func newHistoryChrome(t *testing.T, status int, pageBack <-chan struct{}) *historyChrome {
	t.Helper()
	return newHistoryChromeAt(t, status, pageBack, "/a")
}

func newHistoryChromeAt(t *testing.T, status int, pageBack <-chan struct{}, address string) *historyChrome {
	t.Helper()
	f := newChromePictureFixtureWithControl(t, "history", historyPages(t, status, pageBack), address, nil, true)
	f.click(t, 50, 50)
	f.requireClicks(t, "/a", 1)
	return f
}

func newChromePictureFixture(t *testing.T, label string, pageHandler http.HandlerFunc, address string, setup func(*BrowserManager, string, context.Context) error) *historyChrome {
	t.Helper()
	return newChromePictureFixtureWithControl(t, label, pageHandler, address, setup, false)
}

func newChromePictureFixtureWithControl(t *testing.T, label string, pageHandler http.HandlerFunc, address string, setup func(*BrowserManager, string, context.Context) error, control bool) *historyChrome {
	t.Helper()
	if os.Getenv("OMNIPUS_BROWSER_E2E") != "1" {
		t.Skip("set OMNIPUS_BROWSER_E2E=1 to run the live picture against a real Chrome")
	}
	execPath := requireBrowserOrFail(t)
	extDir, err := captureext.Seed(t.TempDir())
	require.NoError(t, err)
	coord, _ := spikeLaunchChrome(t, label, execPath, extDir)
	mgr, err := NewBrowserManager(BrowserConfig{
		Enabled: true, Headless: true, PageTimeout: 30 * time.Second,
		LiveViewEnabled: control, TakeControlEnabled: control,
		ExecPath: execPath, ExtensionDir: extDir, ExtensionID: captureext.ExtensionID, TrustPathChrome: true,
	}, security.NewSSRFChecker([]string{"127.0.0.1"}))
	require.NoError(t, err)
	mgr.AttachSharedChrome(coord, browserTestKey(label))
	t.Cleanup(mgr.Shutdown)

	site := httptest.NewServer(pageHandler)
	t.Cleanup(site.Close)
	t.Cleanup(site.CloseClientConnections)
	panel := mgr.OperatorSessionID()
	tab, err := mgr.Session(panel)
	require.NoError(t, err)
	open, cancel := context.WithTimeout(tab, historyChromeWait)
	defer cancel()
	require.NoError(t, runTab(open, tabStep(chromedp.Navigate(site.URL+address))), "open the Chrome picture fixture")
	if setup != nil {
		require.NoError(t, setup(mgr, panel, open), "prepare the page before starting capture")
	}
	events := watchHistoryChrome(t, tab)

	cs, err := mgr.EnsureCaptureSessionForPanel(panel, func() (*CaptureSession, error) {
		return NewCaptureSession(mgr, label, panel, webrtc.Config{StunServer: ""}, func(string, []byte) {}, t.Logf)
	})
	require.NoError(t, err)
	f := &historyChrome{mgr: mgr, cs: cs, tab: tab, panel: panel, site: site.URL, events: events}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/browser/capture-ingest", historyIngestHandler(cs, t.Logf, func(frame CaptureFrameState) {
		f.recaptures.Store(frame.Generation, frame)
	}))
	ingest := httptest.NewServer(mux)
	t.Cleanup(ingest.Close)
	t.Cleanup(cs.Stop)
	err = mgr.live.AttachContext(context.Background(), panel, historyViewer, nil, nil)
	require.NoError(t, err)
	_, err = cs.Start(open, "ws"+strings.TrimPrefix(ingest.URL, "http")+"/api/v1/browser/capture-ingest")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return cs.FrameState().Ready && cs.Stats().VideoPackets > 0 },
		historyChromeWait, 100*time.Millisecond, "setup: Chrome did not send the first confirmed picture")
	return f
}

func historyPages(t *testing.T, status int, pageBack <-chan struct{}) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		var body string
		switch r.URL.Path {
		case "/a":
			body = historyPageHTML + `<a href="/b">Open B</a>`
		case "/b":
			body = historyPageHTML
			if pageBack != nil {
				body += `<script>fetch('/page-back').then(r => { if (r.ok) history.back() })</script>`
			}
		case "/page-back":
			select {
			case <-r.Context().Done():
			case <-pageBack:
				w.WriteHeader(http.StatusNoContent)
			}
			return
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/a" {
			w.WriteHeader(status)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Logf("history fixture response ended: %v", err)
		}
	}
}

func watchHistoryChrome(t *testing.T, tab context.Context) <-chan historyChromeEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(tab)
	t.Cleanup(cancel)
	events := make(chan historyChromeEvent, 32)
	main := cdp.FrameID(chromedp.FromContext(tab).Target.TargetID)
	listenTab(ctx, func(event any) {
		var nav historyChromeEvent
		switch e := event.(type) {
		case *page.EventFrameStartedNavigating:
			if e.FrameID != main {
				return
			}
			nav = historyChromeEvent{url: e.URL, loader: e.LoaderID, start: true}
		case *page.EventFrameNavigated:
			if e.Frame == nil || e.Frame.ID != main || e.Frame.ParentID != "" {
				return
			}
			nav = historyChromeEvent{url: e.Frame.URL, fragment: e.Frame.URLFragment, loader: e.Frame.LoaderID, kind: e.Type}
		default:
			return
		}
		select {
		case events <- nav:
		default:
			t.Error("history event observer overflowed")
		}
	})
	return events
}

func (f *historyChrome) historyEnd(t *testing.T, path string, restored bool) historyChromeEvent {
	t.Helper()
	start, end := f.waitNavigation(t, path, restored)
	if restored {
		require.Equal(t, page.NavigationTypeBackForwardCacheRestore, end.kind, "proves nothing: page was not restored from memory")
	} else {
		require.Equal(t, page.NavigationTypeNavigation, end.kind, "404 Back must be an ordinary navigation")
		require.NotEmpty(t, start.loader, "404 Back did not report a document number at start")
		require.Equal(t, start.loader, end.loader, "404 Back start and end must name the same document")
	}
	require.NotEmpty(t, end.loader, "Chrome completion did not identify a document")
	t.Logf("Chrome %s completion for %s (start/end document IDs equal: %t)", end.kind, path, start.loader == end.loader)
	return end
}

func (f *historyChrome) waitNavigation(t *testing.T, path string, restored bool) (historyChromeEvent, historyChromeEvent) {
	t.Helper()
	timer := time.NewTimer(historyChromeWait)
	defer timer.Stop()
	documentPath, _, withFragment := strings.Cut(path, "#")
	var start historyChromeEvent
	for {
		select {
		case event := <-f.events:
			url := event.url
			if withFragment {
				// Match the document but keep raw URLs, so a protocol mismatch
				// is reported rather than silently filtered out.
				url, _, _ = strings.Cut(url, "#")
			}
			if url != f.site+documentPath {
				continue
			}
			if !event.start {
				return start, event
			}
			start = event
		case <-timer.C:
			if restored {
				t.Fatalf("proves nothing: page was not restored from memory (no main-frame completion for %s)", path)
			}
			t.Fatalf("no main-frame completion for %s", path)
		}
	}
}

// S10's server-side conditions are distinct from the panel's P3 notice and
// from whether the input transport accepts a click. Check them independently.
func (f *historyChrome) waitDocumentPicture(t *testing.T, previous uint64, end historyChromeEvent) {
	t.Helper()
	lv, ok := f.mgr.live.lookup(f.panel)
	require.True(t, ok, "fixture lost the live attachment")
	require.Eventually(t, func() bool {
		lv.mu.Lock()
		watch := lv.documentWatch
		lv.mu.Unlock()
		return watch != nil && historyWatchLoader(watch) == end.loader && !historyDocumentPending(f.cs)
	}, historyChromeWait, 100*time.Millisecond, "server document watch left %s pending", end.url)

	_, target, err := f.mgr.activeTargetSnapshot(f.panel)
	require.NoError(t, err, "read the active browser target")
	require.Eventually(t, func() bool {
		frame := f.cs.FrameState()
		if !frame.Ready || frame.Generation <= previous || frame.TargetID != string(target) {
			return false
		}
		sent, ok := f.recaptures.Load(frame.Generation)
		if !ok {
			return false
		}
		request := fixtureValue[CaptureFrameState](sent)
		return request.CaptureID == frame.CaptureID && request.TargetID == frame.TargetID
	}, historyChromeWait, 100*time.Millisecond, "no requested picture for %s was confirmed by the encoder", end.url)

	ctx, cancel := context.WithTimeout(f.tab, historyChromeWait)
	defer cancel()
	var visible *page.FrameTree
	require.NoError(t, runTab(ctx, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		var err error
		visible, err = readFrameTree(ctx, s)
		return err
	})), "read the shown browser document after confirmation")
	require.NotNil(t, visible, "no frame tree after picture confirmation")
	require.NotNil(t, visible.Frame, "no main frame after picture confirmation")
	require.Equal(t, end.loader, visible.Frame.LoaderID, "confirmed picture must belong to the shown document")
}

func (f *historyChrome) followLink(t *testing.T) {
	t.Helper()
	before := f.cs.FrameState().Generation
	f.click(t, 50, 150)
	_, end := f.waitNavigation(t, "/b", false)
	require.Equal(t, page.NavigationTypeNavigation, end.kind, "setup: link must load B normally")
	f.waitDocumentPicture(t, before, end)
}

func (f *historyChrome) click(t *testing.T, x, y float64) {
	t.Helper()
	frame := f.cs.FrameState()
	for _, kind := range []string{"mouse_down", "mouse_up"} {
		in := LiveInput{
			Kind: kind, HasXY: true, X: x, Y: y, Button: "left",
			CaptureWidth: float64(frame.Width), CaptureHeight: float64(frame.Height),
		}
		ctx, cancel := context.WithTimeout(context.Background(), historyChromeWait)
		err := f.mgr.live.InputContext(ctx, f.panel, historyViewer, in)
		cancel()
		require.NoError(t, err, "%s at (%g,%g) did not reach Chrome", kind, x, y)
	}
}

func (f *historyChrome) requireClicks(t *testing.T, path string, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.tab, historyChromeWait)
	defer cancel()
	require.Equal(t, path, readPage[string](t, ctx, "location.pathname"), "click must hit the intended page")
	require.Equal(t, want, readPage[int](t, ctx, "window.clicks"), "click must arrive once at %s", path)
}

func (f *historyChrome) clickAfterHistory(t *testing.T, previous uint64, path string, restored bool, want int) {
	t.Helper()
	end := f.historyEnd(t, path, restored) // Without this independent witness the test cannot prove a restore.
	f.waitDocumentPicture(t, previous, end)
	f.click(t, 50, 50)
	f.requireClicks(t, path, want)
}

func (f *historyChrome) back(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), historyChromeWait)
	defer cancel()
	require.NoError(t, f.mgr.live.InputContext(ctx, f.panel, historyViewer, LiveInput{Kind: "navigate_back"}), "live-view Back command")
}

func TestBrowserHistoryChromeClickAfterBack(t *testing.T) {
	f := newHistoryChrome(t, http.StatusOK, nil)
	f.followLink(t)
	before := f.cs.FrameState().Generation
	f.back(t)
	f.clickAfterHistory(t, before, "/a", true, 2)
}

func TestBrowserHistoryChromeClickAfterBackToFragment(t *testing.T) {
	const path = "/a"
	address := path + historySectionFragment
	f := newHistoryChromeAt(t, http.StatusOK, nil, address)
	f.followLink(t)
	before := f.cs.FrameState().Generation
	f.back(t)
	start, end := f.waitNavigation(t, address, true)
	t.Logf("Chrome Back events: start URL=%q; end URL=%q URLFragment=%q type=%s", start.url, end.url, end.fragment, end.kind)
	require.Equal(t, page.NavigationTypeBackForwardCacheRestore, end.kind, "proves nothing: page was not restored from memory")
	require.Equal(t, f.site+address, start.url, "Chrome start URL must include the fragment")
	require.Equal(t, f.site+path, end.url, "Chrome frame URL must exclude the fragment")
	require.Equal(t, historySectionFragment, end.fragment, "Chrome frame must report the fragment separately")
	require.NotEmpty(t, start.loader, "Chrome start must identify the provisional document")
	require.NotEmpty(t, end.loader, "Chrome completion must identify the restored document")
	require.NotEqual(t, start.loader, end.loader, "cached Back must restore the original document ID")
	f.waitDocumentPicture(t, before, end)
	f.click(t, 50, 50)
	f.requireClicks(t, path, 2)
	ctx, cancel := context.WithTimeout(f.tab, historyChromeWait)
	defer cancel()
	require.Equal(t, historySectionFragment, readPage[string](t, ctx, "location.hash"), "click must hit the restored fragment page")
}

func TestBrowserHistoryChromeClickAfterBackAndForward(t *testing.T) {
	f := newHistoryChrome(t, http.StatusOK, nil)
	f.followLink(t)
	// Keep driving the other direction even if Back exposes the bug.
	t.Run("back", func(t *testing.T) {
		before := f.cs.FrameState().Generation
		f.back(t)
		f.clickAfterHistory(t, before, "/a", true, 2)
	})
	t.Run("forward", func(t *testing.T) {
		before := f.cs.FrameState().Generation
		// The live-view transport only exposes Back. Use Omnipus's existing
		// browser_navigate Forward command on the same operator tab set.
		tool := &NavigateTool{res: &fixedResolver{mgr: f.mgr, key: f.mgr.BrowsingKey(), owner: TabOwnerWorkspace()}}
		ctx, cancel := context.WithTimeout(context.Background(), historyChromeWait)
		defer cancel()
		result := tool.Execute(ctx, map[string]any{"action": "forward"})
		require.NotNil(t, result, "browser_navigate Forward returned no result")
		require.False(t, result.IsError, "browser_navigate Forward failed: %s", result.ForLLM)
		require.Nil(t, result.Deferred, "browser_navigate Forward was deferred")
		f.clickAfterHistory(t, before, "/b", true, 1)
	})
}

func TestBrowserHistoryChromeClickAfterPageInitiatedBack(t *testing.T) {
	pageBack := make(chan struct{})
	f := newHistoryChrome(t, http.StatusOK, pageBack)
	f.followLink(t)
	before := f.cs.FrameState().Generation
	// Release the page's pending HTTP response. Only the page script calls
	// history.back(); no live-view or CDP navigation command precedes it.
	close(pageBack)
	f.clickAfterHistory(t, before, "/a", true, 2)
}

// Guard: a 404 with usable HTML forces an ordinary load on Back, not a restore.
func TestBrowserHistoryChromeClickAfterReloadingOnBack(t *testing.T) {
	f := newHistoryChrome(t, http.StatusNotFound, nil)
	f.followLink(t)
	before := f.cs.FrameState().Generation
	f.back(t)
	f.clickAfterHistory(t, before, "/a", false, 1)
}
