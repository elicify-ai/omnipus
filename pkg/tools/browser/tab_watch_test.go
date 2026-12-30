package browser

// tab_watch_test.go — the contract of tab_watch.go: a feature listens from
// the very start; a new tab is announced BEFORE it loads anything, a tab that
// a page opened is already loading; each function gets one context for
// commands now and one that lives as long as the browser, tab or embedded
// page, for listening; an error is logged and does not close the tab, and a
// failing watcher must not stop the others.
//
// Spec oracles: the interface text above, and FR-014's "Exactly one function
// attaches [an embedded page of another site]". The integration row reaches
// that function through a normal tool call after the page adds a frame.
//
// Every watcher this file registers is guarded by its own manager pointer:
// announceTab and announceFrame fan out to watchers registered by earlier
// tests too, and a watcher of a finished test must stay silent for every
// other manager.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// testsBaseTabEvent is what a tabOpened call saw at announce time.
type testsBaseTabEvent struct {
	id                 target.ID
	requestsAtAnnounce int
	hrefAtAnnounce     string
}

// testsBaseWatchRecorder records what the watchers were told. Every check
// first compares the manager the manager-pointer guard: watchers registered
// here must be silent for every manager but their own.
type testsBaseWatchRecorder struct {
	mu   sync.Mutex
	mgr  *BrowserManager
	tabs []testsBaseTabEvent

	browserStarts int
	browserCtx    context.Context

	// done records the ids whose listening context has ended.
	done map[target.ID]bool

	// frames records what announceFrame passed through.
	frames []struct {
		tab   target.ID
		ctx   context.Context
		frame target.ID
	}

	// requests reads the page server's request count; nil when unused.
	requests func() int
}

func newTestsBaseWatchRecorder(mgr *BrowserManager) *testsBaseWatchRecorder {
	return &testsBaseWatchRecorder{mgr: mgr, done: map[target.ID]bool{}}
}

func (r *testsBaseWatchRecorder) isMine(m *BrowserManager) bool { return m == r.mgr }

func (r *testsBaseWatchRecorder) tabEvents() []testsBaseTabEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]testsBaseTabEvent(nil), r.tabs...)
}

func (r *testsBaseWatchRecorder) ctxEnded(id target.ID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done[id]
}

// watchListening registers the recorder as a watcher. tabOpened spawns the
// context listeners: one goroutine per announced tab whose only job is to
// record when the tab's listening context ends.
func (r *testsBaseWatchRecorder) watchListening() {
	watchBrowsers(browserWatcher{
		name: "test-listening",
		browserStarted: func(_ context.Context, m *BrowserManager, browser context.Context) error {
			if !r.isMine(m) {
				return nil
			}
			r.mu.Lock()
			r.browserStarts++
			r.browserCtx = browser
			r.mu.Unlock()
			return nil
		},
		tabOpened: func(ctx context.Context, m *BrowserManager, tab context.Context, id target.ID) error {
			if !r.isMine(m) {
				return nil
			}
			ev := testsBaseTabEvent{id: id}
			if r.requests != nil {
				ev.requestsAtAnnounce = r.requests()
			}
			var href string
			_ = runTab(ctx, evaluateScript("location.href", &href))
			ev.hrefAtAnnounce = href
			r.mu.Lock()
			r.tabs = append(r.tabs, ev)
			r.mu.Unlock()
			go func() {
				<-tab.Done() // the listening context lives as long as the tab
				r.mu.Lock()
				r.done[id] = true
				r.mu.Unlock()
			}()
			return nil
		},
	})
}

// testsBasePageServer serves the pages the tab-watch rows need and counts
// every request it receives, so a test can prove that nothing reached the
// page. The instrument is checked at the end of every row that relies on the
// count (a count that cannot move proves nothing).
func testsBasePageServer(t *testing.T, mainPage string) (*httptest.Server, func() int) {
	t.Helper()
	var mu sync.Mutex
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		count++
		mu.Unlock()
		switch req.URL.Path {
		case "/probe":
			w.Write([]byte{0x47, 0x49, 0x46, 0x38, 0x39, 0x61}) // a broken-but-fine gif prefix
			return
		case "/opener":
			w.Write([]byte(`<!DOCTYPE html><html><head><title>Opener</title></head><body>` +
				`<a id="pop" href="/target" target="_blank">open a new tab</a></body></html>`))
			return
		case "/target":
			w.Write([]byte(`<!DOCTYPE html><html><head><title>Target</title></head>` +
				`<body><p id="here">the page a page opened</p></body></html>`))
			return
		default:
			w.Write([]byte(mainPage))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return count
	}
}

// testsBaseRealChromeRegistry builds the agent's way into a real Chrome: the
// full browser tool set on a registry, a fresh manager, and a fresh profile.
func testsBaseRealChromeRegistry(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipBrowserInCI(t)
	// A manual temp dir, not t.TempDir(): Chrome's profile directory may keep
	// files its cleanup cannot remove (the pattern of browser_e2e_test.go).
	profileDir, err := os.MkdirTemp("", "omnipus-test-chrome-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(profileDir) })

	cfg := BrowserConfig{
		Enabled:         true,
		Headless:        true,
		PageTimeout:     15 * time.Second,
		ProfileDir:      profileDir,
		TrustPathChrome: true,
	}
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, cfg,
		security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(m *BrowserManager) ManagerResolver { return newFixedResolver(m) })
	t.Cleanup(mgr.Shutdown)
	return registry, mgr
}

// testsBaseAgentCtx is the context an agent's call carries: an agent id and a
// turn id.
func testsBaseAgentCtx(turnID string) context.Context {
	ctx := tools.WithAgentID(context.Background(), "test-agent")
	return tools.WithTurnID(ctx, turnID)
}

// testsBaseWaitFor polls cond until it holds or the limit passes.
func testsBaseWaitFor(t *testing.T, limit time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: not true within %s", what, limit)
}

// TestTabWatch_NewTabAnnouncedBeforeItLoadsAnything — the watcher is told
// about a new tab before the tab has asked the page for anything. The proof
// is a page that would have sent requests (its document, then its image): at
// announce time the server has received none of them.
func TestTabWatch_NewTabAnnouncedBeforeItLoadsAnything(t *testing.T) {
	skipIfNoBrowser(t)
	mainPage := `<!DOCTYPE html><html><head><title>Main</title></head>` +
		`<body><img src="/probe" alt="probe"></body></html>`
	srv, requests := testsBasePageServer(t, mainPage)

	registry, mgr := testsBaseRealChromeRegistry(t)
	rec := newTestsBaseWatchRecorder(mgr)
	rec.requests = requests
	rec.watchListening()

	result := registry.ExecuteWithContext(testsBaseAgentCtx("tabwatch-load-1"),
		"browser_open_tab", map[string]any{"url": srv.URL + "/"}, "", "", nil)
	require.NotNil(t, result)
	require.False(t, result.IsError, "browser_open_tab must work: %s", result.ForLLM)

	events := rec.tabEvents()
	require.Len(t, events, 1, "exactly one tab must have been announced")
	ev := events[0]
	require.NotEmpty(t, ev.id, "the announcement must carry the tab's target id")
	require.Equal(t, 0, ev.requestsAtAnnounce,
		"the announcement must happen before the tab loads anything: the page server must have received no request yet")
	require.Equal(t, "about:blank", ev.hrefAtAnnounce,
		"at announce time the tab is still on the blank page")

	// Instrument check: the same server count MUST move now — otherwise the
	// zero above would prove nothing.
	testsBaseWaitFor(t, 10*time.Second, "the page and its probe to reach the server", func() bool {
		return requests() >= 2
	})

	require.Equal(t, 1, recBrowserStarts(rec),
		"browserStarted runs once per Chrome the manager connects to")
}

func recBrowserStarts(r *testsBaseWatchRecorder) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.browserStarts
}

// TestTabWatch_TabOpenedByAPageIsAnnounced — a tab the PAGE opens (a link
// with target="_blank", no popup blocker involved) is announced to the
// watchers like any other tab, and is adopted into the session's tab set.
func TestTabWatch_TabOpenedByAPageIsAnnounced(t *testing.T) {
	skipIfNoBrowser(t)
	srv, _ := testsBasePageServer(t, "unused")
	registry, mgr := testsBaseRealChromeRegistry(t)
	rec := newTestsBaseWatchRecorder(mgr)
	rec.watchListening()

	open := registry.ExecuteWithContext(testsBaseAgentCtx("tabwatch-pageopen-1"),
		"browser_navigate", map[string]any{"url": srv.URL + "/opener"}, "", "", nil)
	require.NotNil(t, open)
	require.False(t, open.IsError, "navigate to the opener page must work: %s", open.ForLLM)

	testsBaseWaitFor(t, 10*time.Second, "the first (opener) tab to be announced", func() bool {
		return len(rec.tabEvents()) >= 1
	})

	click := registry.ExecuteWithContext(testsBaseAgentCtx("tabwatch-pageopen-2"),
		"browser_click", map[string]any{"selector": "#pop"}, "", "", nil)
	require.NotNil(t, click)
	require.False(t, click.IsError, "clicking the target=_blank link must work: %s", click.ForLLM)

	// The page opened a tab of its own; the manager adopts it and the
	// watchers hear about it.
	testsBaseWaitFor(t, 15*time.Second, "the page-opened tab to be announced", func() bool {
		return len(rec.tabEvents()) >= 2
	})
	events := rec.tabEvents()
	require.NotEqual(t, events[0].id, events[1].id,
		"the announced page-opened tab must be a new target, not the opener's")

	// Instrument check: the adopted tab really landed in the session's set.
	testsBaseWaitFor(t, 15*time.Second, "the adopted tab to appear in the tab list", func() bool {
		tabs, _, err := mgr.ListTabs(testSessionID)
		return err == nil && len(tabs) >= 2
	})
}

// TestTabWatch_ListeningContextLivesAndDiesWithTheTab — the second context a
// watcher gets lives as long as the tab and ends with it, while the browser's
// own listening context outlives every single tab.
func TestTabWatch_ListeningContextLivesAndDiesWithTheTab(t *testing.T) {
	skipIfNoBrowser(t)
	srv, _ := testsBasePageServer(t, `<!DOCTYPE html><html><head><title>Main</title></head><body></body></html>`)
	registry, mgr := testsBaseRealChromeRegistry(t)
	rec := newTestsBaseWatchRecorder(mgr)
	rec.watchListening()

	// Two tabs: closing the second must not disturb the first, and must not
	// trip the "never leaves zero tabs" replacement path.
	for i, turn := range []string{"tabwatch-ctx-1", "tabwatch-ctx-2"} {
		result := registry.ExecuteWithContext(testsBaseAgentCtx(turn),
			"browser_open_tab", map[string]any{"url": srv.URL + "/"}, "", "", nil)
		require.NotNil(t, result)
		require.False(t, result.IsError, "open tab %d must work: %s", i, result.ForLLM)
	}
	testsBaseWaitFor(t, 15*time.Second, "both tabs to be announced", func() bool {
		return len(rec.tabEvents()) >= 2
	})
	events := rec.tabEvents()
	closing := events[1].id
	keeping := events[0].id

	// Alive while the tab lives.
	time.Sleep(300 * time.Millisecond)
	require.False(t, rec.ctxEnded(closing),
		"the listening context must live while the tab lives")
	require.False(t, rec.ctxEnded(keeping))

	closeResult := registry.ExecuteWithContext(testsBaseAgentCtx("tabwatch-ctx-3"),
		"browser_close_tab", map[string]any{"tab_id": testTabIDAt(mgr, testSessionID, 1)}, "", "", nil)
	require.NotNil(t, closeResult)
	require.False(t, closeResult.IsError, "closing the tab must work: %s", closeResult.ForLLM)

	testsBaseWaitFor(t, 5*time.Second, "the closed tab's listening context to end with it", func() bool {
		return rec.ctxEnded(closing)
	})
	time.Sleep(200 * time.Millisecond)
	require.False(t, rec.ctxEnded(keeping),
		"the tab that was not closed must keep its listening context")

	// The browser's own listening context is not the tab's: it must have
	// survived the close.
	rec.mu.Lock()
	browserCtx := rec.browserCtx
	rec.mu.Unlock()
	require.NotNil(t, browserCtx, "browserStarted must have run for this browser")
	select {
	case <-browserCtx.Done():
		t.Fatal("the browser's listening context must not end when one tab closes")
	case <-time.After(300 * time.Millisecond):
		// still alive: as long as the browser, not as long as the tab
	}
}

// TestTabWatch_AFailingWatcherDoesNotStopTheOthers — announceTab fans out to
// every watcher; a watcher whose call fails is logged and the others still
// hear the tab. Needs no Chrome: the fan-out is the manager's own loop.
func TestTabWatch_AFailingWatcherDoesNotStopTheOthers(t *testing.T) {
	_, mgr := testsBaseNoChromeRegistry(t)
	rec := newTestsBaseWatchRecorder(mgr)

	watchBrowsers(browserWatcher{
		name: "test-fails",
		tabOpened: func(_ context.Context, m *BrowserManager, _ context.Context, _ target.ID) error {
			if !rec.isMine(m) {
				return nil
			}
			return fmt.Errorf("this feature is not available: deliberate watcher failure")
		},
	})
	watchBrowsers(browserWatcher{
		name: "test-records",
		tabOpened: func(_ context.Context, m *BrowserManager, _ context.Context, id target.ID) error {
			if !rec.isMine(m) {
				return nil
			}
			rec.mu.Lock()
			rec.tabs = append(rec.tabs, testsBaseTabEvent{id: id})
			rec.mu.Unlock()
			return nil
		},
	})

	mgr.announceTab(context.Background(), "tab-of-a-page")

	events := rec.tabEvents()
	require.Len(t, events, 1, "the failing watcher must not stop the others")
	require.Equal(t, target.ID("tab-of-a-page"), events[0].id)
}

// TestTabWatch_FrameAnnounceContract — announceFrame tells every frame
// watcher exactly what the attaching function passed: the tab that shows the
// embedded page, the frame's own context, and the frame's id. A failing frame
// watcher must not stop the others. Needs no Chrome: the fan-out is the
// manager's own loop.
func TestTabWatch_FrameAnnounceContract(t *testing.T) {
	_, mgr := testsBaseNoChromeRegistry(t)
	rec := newTestsBaseWatchRecorder(mgr)

	watchBrowsers(browserWatcher{
		name: "test-frame-fails",
		frameAttached: func(_ context.Context, m *BrowserManager, _ target.ID, _ context.Context, _ target.ID) error {
			if !rec.isMine(m) {
				return nil
			}
			return fmt.Errorf("this feature is not available: deliberate watcher failure")
		},
	})
	frameCtx := context.WithValue(context.Background(), testsBaseFrameCtxKey{}, "frame listening ctx")
	watchBrowsers(browserWatcher{
		name: "test-frame-records",
		frameAttached: func(_ context.Context, m *BrowserManager, tab target.ID, frame context.Context, id target.ID) error {
			if !rec.isMine(m) {
				return nil
			}
			rec.mu.Lock()
			rec.frames = append(rec.frames, struct {
				tab   target.ID
				ctx   context.Context
				frame target.ID
			}{tab: tab, ctx: frame, frame: id})
			rec.mu.Unlock()
			return nil
		},
	})

	mgr.announceFrame("tab-showing-it", frameCtx, "frame-9")

	rec.mu.Lock()
	frames := append([]struct {
		tab   target.ID
		ctx   context.Context
		frame target.ID
	}(nil), rec.frames...)
	rec.mu.Unlock()
	require.Len(t, frames, 1, "the failing watcher must not stop the others")
	require.Equal(t, target.ID("tab-showing-it"), frames[0].tab)
	require.Equal(t, target.ID("frame-9"), frames[0].frame)
	require.Equal(t, frameCtx, frames[0].ctx,
		"the frame watcher must get the frame's own listening context, not a copy or a different one")
}

// testsBaseFrameCtxKey marks the frame context in the contract test above.
type testsBaseFrameCtxKey struct{}

// TestTabWatch_FrameAttachedFiresFromTheRealAttachPath is the integration
// half of the frame row: when the ONE attaching function of FR-014 attaches
// an embedded page of another site, the watchers must hear frameAttached with
// the tab that shows it and the frame's own listening context.
//
// The page starts without an iframe. Only a later page click adds one, so
// browser_type must discover and attach that new target through the normal
// production path. This test never calls attachFrame/session/announceFrame.
func TestTabWatch_FrameAttachedFiresFromTheRealAttachPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if req.URL.Path == "/card" {
			fmt.Fprint(w, `<!doctype html><title>Payment</title><label for="card-number">Card number</label><input id="card-number">`)
			return
		}
		fmt.Fprint(w, `<!doctype html><title>Late frame</title>
<button id="add-frame" onclick="addFrame()">Add payment frame</button>
<script>
function addFrame() {
  var f = document.createElement('iframe');
  f.id = 'late-frame'; f.title = 'Payment';
  f.src = 'http://127.0.0.1:' + location.port + '/card';
  f.style.width = '360px'; f.style.height = '180px';
  document.body.appendChild(f);
}
</script>`)
	}))
	t.Cleanup(srv.Close)

	// This row uses two different sites on the loopback fixture. The parity
	// registry admits those hosts and requires real Chrome (never skips).
	registry, mgr := parityRegistry(t)
	rec := newTestsBaseWatchRecorder(mgr)
	rec.watchListening()
	type frameEvent struct {
		tab, id            target.ID
		command, listening context.Context
		hasCommandLimit    bool
	}
	frames := make(chan frameEvent, 2)
	watchBrowsers(browserWatcher{
		name: "tests-late-frame-path",
		frameAttached: func(ctx context.Context, m *BrowserManager, tab target.ID, frame context.Context, id target.ID) error {
			if m != mgr {
				return nil
			}
			_, limited := ctx.Deadline()
			frames <- frameEvent{tab: tab, id: id, command: ctx, listening: frame, hasCommandLimit: limited}
			return nil
		},
	})

	ctx := parityAgentCtx(context.Background(), paritySessionKey, parityOwner, "tabwatch-late-frame")
	navigate := registry.ExecuteWithContext(ctx, "browser_navigate",
		map[string]any{"url": strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)}, "", "", nil)
	require.NotNil(t, navigate)
	require.False(t, navigate.IsError, "navigate to the main site: %s", navigate.ForLLM)
	tabs := rec.tabEvents()
	require.Len(t, tabs, 1)
	tabCtx, err := mgr.activeTabContext(testSessionID)
	require.NoError(t, err)
	var initialFrames int
	require.NoError(t, runTab(tabCtx, evaluateScript("document.querySelectorAll('iframe').length", &initialFrames)))
	require.Zero(t, initialFrames, "the frame must not exist at navigation time")
	require.Empty(t, frames, "there is no frame announcement before the page adds it")

	click := registry.ExecuteWithContext(ctx, "browser_click", map[string]any{"selector": "#add-frame"}, "", "", nil)
	require.NotNil(t, click)
	require.False(t, click.IsError, "the page adds the iframe after navigation: %s", click.ForLLM)
	typed := registry.ExecuteWithContext(ctx, "browser_type",
		map[string]any{"selector": "#card-number", "text": "4111"}, "", "", nil)
	require.NotNil(t, typed)
	require.False(t, typed.IsError, "normal lookup must find the late cross-site field: %s", typed.ForLLM)

	var event frameEvent
	select {
	case event = <-frames:
	case <-time.After(5 * time.Second):
		t.Fatal("the real frame attach path did not deliver frameAttached for the late iframe")
	}
	require.Empty(t, frames, "one real attachment sends exactly one announcement")
	require.Equal(t, tabs[0].id, event.tab, "frameAttached names the tab that contains the iframe")
	// Read the id from the iframe element, not from a URL/target-list match.
	inspect, cancelInspect := context.WithTimeout(tabCtx, 5*time.Second)
	defer cancelInspect()
	object, err := ask(inspect, runtime.Evaluate, runtime.EvaluateParams{Expression: "document.querySelector('#late-frame')"})
	require.NoError(t, err)
	require.NotNil(t, object.Result)
	require.NotEmpty(t, object.Result.ObjectID)
	node, err := ask(inspect, dom.DescribeNode, dom.DescribeNodeParams{ObjectID: object.Result.ObjectID})
	require.NoError(t, err)
	require.NotNil(t, node.Node)
	require.NotEmpty(t, node.Node.FrameID)
	require.Equal(t, target.ID(node.Node.FrameID), event.id, "the announcement carries this element's actual frame id")
	require.NotEqual(t, event.tab, event.id, "a foreign-site iframe is a target of its own")
	require.Equal(t, event.id, chromedp.FromContext(event.listening).Target.TargetID)
	require.True(t, event.hasCommandLimit, "the callback's command context has a time limit")
	require.ErrorIs(t, event.command.Err(), context.Canceled, "the callback's command context ends after the callback")
	require.NoError(t, event.listening.Err(), "the listening context outlives the tool call")
	_, limited := event.listening.Deadline()
	require.False(t, limited, "the listening context is not the tool call's limited context")
	read, cancelRead := context.WithTimeout(event.listening, 5*time.Second)
	defer cancelRead()
	var value string
	require.NoError(t, runTab(read, evaluateScript("document.getElementById('card-number').value", &value)))
	require.Equal(t, "4111", value, "the announced context reaches the frame, with the value typed through the registry")
}
