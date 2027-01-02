package browser

// element_timeout_e2e_test.go — issue #1995's contract, against real Chrome.
//
// THE FAULT: browser_get_text on a selector that matches nothing waited out
// its budget and then reported "the tab stopped answering … try
// browser_handle_dialog … re-navigate", because dialogAwareTimeout treats
// every CDP deadline as a stuck tab. An agent reading that message takes the
// wrong recovery path for a missing element — answering dialogs and
// re-navigating instead of fixing the locator.
//
// THE FIX UNDER TEST (tools_dialog.go::elementAwareTimeout): after a locator
// tool's deadline with no recorded dialog, ONE short, separately bounded page
// probe decides from the page itself whether the locator matches anything
// right now — page evidence, not chromedp's cached node state, which is
// exactly what can go stale on a tab that is perfectly alive (see
// dialogAwareTimeout's OBSERVED 2026-09-02 note). Nothing matching →
// "element not found", naming the locator the agent used. Present but hidden
// (browser_wait) → "did not become visible". Present where only presence was
// awaited, or the probe itself gets no answer → today's stuck-tab advice,
// unchanged.
//
// The first two tests FAIL on the pre-fix code (they receive the stuck-tab
// text) and PASS after it. The last two are GUARDS: they pin the cases the
// fix must not move — a recorded dialog still names it, and a tab that really
// does not answer (a live alert whose record was lost) still reports a stuck
// tab, with the diagnosis never doubling the total wait.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// elementTimeoutFixtureHTML — #probe exists; #ghost exists but is never
// visible; nothing on the page matches .absent-1995. One page serves all
// three cases, so a fixture bug cannot make one case pass by accident.
const elementTimeoutFixtureHTML = `<!DOCTYPE html>
<html>
<head><title>Element Timeout Fixture</title></head>
<body>
  <div id="probe">tab-answers-cdp</div>
  <div id="ghost" style="display:none">invisible</div>
  <script>
    function raiseAlert() { setTimeout(function () { alert('the tab is now wedged'); }, 0); }
  </script>
</body>
</html>`

func elementTimeoutServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(elementTimeoutFixtureHTML))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// elementTimeoutPage boots real Chrome on the fixture with the default test
// PageTimeout (15s) — deliberately LONGER than getTextWaitTimeout, so the 8s
// presence wait can time out while the tab context is still alive and the
// diagnosis probe can actually run. The FR-060 memory gate is pinned open for
// the same reason dialogPage pins it: under real memory pressure it refuses
// the tab in under a second and reads as an unrelated red.
func elementTimeoutPage(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipIfNoBrowser(t)
	srv := elementTimeoutServer(t)

	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }

	nav := mustGetTool(t, registry, "browser_navigate")
	res := nav.Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	return registry, mgr
}

// TestElementTimeout_E2E_MissingElementIsNotFound — THE issue #1995 case,
// exactly as reported: browser_get_text with a selector that matches nothing.
// The error must say NOT FOUND and name the locator the agent used, and must
// never carry the stuck-tab wording that sends the agent to
// browser_handle_dialog and a re-navigate.
func TestElementTimeout_E2E_MissingElementIsNotFound(t *testing.T) {
	registry, _ := elementTimeoutPage(t)

	start := time.Now()
	res := mustGetTool(t, registry, "browser_get_text").
		Execute(context.Background(), map[string]any{"selector": ".absent-1995"})
	elapsed := time.Since(start)

	require.NotNil(t, res)
	require.True(t, res.IsError, "a selector matching nothing must error; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, `element ".absent-1995" not found`,
		"the error must say NOT FOUND and name the locator the agent used; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "stopped answering",
		"a missing element must never be reported as a stuck tab — that is the whole issue; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "browser_handle_dialog",
		"a missing element must not point the agent at dialog handling; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "re-navigate",
		"a missing element must not send the agent re-navigating; got: %s", res.ForLLM)
	// The wait did run its budget (this is a wait-to-deadline case, not a fast
	// validation failure) — and the diagnosis added only its own small probe,
	// never a second full wait.
	assert.GreaterOrEqual(t, elapsed, getTextWaitTimeout,
		"the presence wait must actually have waited its budget; got: %s", elapsed)
	assert.Less(t, elapsed, 2*getTextWaitTimeout,
		"the diagnosis must not double the wait for a missing element; took %s", elapsed)
}

// TestElementTimeout_E2E_HiddenElementReportsNotVisible — browser_wait's
// truthful answer (R2): the element EXISTS on the page but is never visible,
// so the wait runs into its deadline. The error must say that, not "stuck
// tab". A short timeout_ms keeps this test fast; the tab context outlives the
// wait either way, which is what lets the probe run.
func TestElementTimeout_E2E_HiddenElementReportsNotVisible(t *testing.T) {
	registry, _ := elementTimeoutPage(t)

	start := time.Now()
	res := mustGetTool(t, registry, "browser_wait").
		Execute(context.Background(), map[string]any{"selector": "#ghost", "timeout_ms": float64(2000)})
	elapsed := time.Since(start)

	require.NotNil(t, res)
	require.True(t, res.IsError, "waiting for a never-visible element must error; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "did not become visible",
		"the truthful answer for an element that exists but is hidden is that it did not become "+
			"visible in time; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "#ghost",
		"the error must name the locator the agent used; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "stopped answering",
		"a hidden element must never be reported as a stuck tab; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "browser_handle_dialog",
		"a hidden element must not point the agent at dialog handling; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "re-navigate",
		"a hidden element must not send the agent re-navigating; got: %s", res.ForLLM)
	assert.Less(t, elapsed, 2*getTextWaitTimeout,
		"the diagnosis must not double the wait for a hidden element; took %s", elapsed)
}

// TestElementTimeout_E2E_OpenDialogStillReportsTheDialog — GUARD (passes
// before AND after the fix): an OPEN, RECORDED dialog is reported as the
// dialog, with the recovery verb — never as a missing element, although the
// probed element is on the page. The diagnosis must answer from the recorded
// dialog without probing a renderer the dialog has wedged.
func TestElementTimeout_E2E_OpenDialogStillReportsTheDialog(t *testing.T) {
	registry, mgr := elementTimeoutPage(t)
	dialogTool := mustGetTool(t, registry, "browser_handle_dialog")

	dlg := raiseDialog(t, registry, mgr, "raiseAlert()")
	require.Equal(t, "alert", dlg.Type)

	res := mustGetTool(t, registry, "browser_get_text").
		Execute(context.Background(), map[string]any{"selector": "#probe"})
	require.NotNil(t, res)
	require.True(t, res.IsError, "get_text on a dialog-wedged tab must error; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "browser_handle_dialog",
		"an open dialog must still name the verb that clears it; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "the tab is now wedged",
		"the message must name WHICH dialog is blocking the tab; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "not found",
		"an open dialog must never be reported as a missing element; got: %s", res.ForLLM)

	// Unwedge, so the deferred cleanups are not fighting a blocked renderer.
	unwedge := dialogTool.Execute(context.Background(), map[string]any{"accept": false})
	require.False(t, unwedge.IsError, "dismissing the alert must succeed; got: %s", unwedge.ForLLM)
}

// TestElementTimeout_E2E_UnrecordedWedgeStillReportsStuckTab — GUARD (passes
// before AND after the fix): the "tab that really does not answer" case. A
// live alert wedges the renderer, but the manager's record of it is deleted
// first — the pre-listener/lost-record shape dialogAwareTimeout's hedge was
// written for. The tab must still be reported as stuck, never as a missing
// element (#probe is on the page, and a wedged renderer cannot answer the
// probe anyway), and the separately bounded probe must not double the wait.
func TestElementTimeout_E2E_UnrecordedWedgeStillReportsStuckTab(t *testing.T) {
	registry, mgr := elementTimeoutPage(t)
	dialogTool := mustGetTool(t, registry, "browser_handle_dialog")

	raiseDialog(t, registry, mgr, "raiseAlert()")

	// Lose the record — the wedge stays, the map entry goes. The session's
	// presence was already proven by raiseDialog's poll above.
	mgr.mu.Lock()
	se := mgr.sessions[testSessionID]
	delete(se.pendingDialogs, se.active().targetID)
	mgr.mu.Unlock()

	start := time.Now()
	res := mustGetTool(t, registry, "browser_get_text").
		Execute(context.Background(), map[string]any{"selector": "#probe"})
	elapsed := time.Since(start)

	require.NotNil(t, res)
	require.True(t, res.IsError, "get_text on a wedged tab must error; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "stopped answering",
		"a tab that really does not answer must still be reported as stuck; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "browser_handle_dialog",
		"the stuck-tab message must still name the recovery verb; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "re-navigate",
		"the stuck-tab message must still name the re-navigate that recovers it; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "not found",
		"a wedged tab must never be reported as a missing element; got: %s", res.ForLLM)
	// The diagnosis's own check is separately bounded: wait + small probe,
	// never wait + wait.
	assert.Less(t, elapsed, 2*getTextWaitTimeout,
		"the diagnosis must not double the wait for a genuinely stuck tab; took %s", elapsed)

	// Unwedge, so the deferred cleanups are not fighting a blocked renderer.
	unwedge := dialogTool.Execute(context.Background(), map[string]any{"accept": false})
	require.False(t, unwedge.IsError, "dismissing the alert must succeed; got: %s", unwedge.ForLLM)
}

// ---------------------------------------------------------------------------
// Fix round 2 — the diagnosis must stay honest about its OWN conditions.
//
// Review of 007217355, silent-failure F2 and test-review F2/F3, code review
// F2/F3:
//
//   - the diagnosis probe derived its budget from the caller's ALREADY
//     EXPIRED context, so whenever the page limit ended before the wait
//     (browser_wait with timeout_ms above the page limit; get_text's 8s
//     wait under a page limit below 8s), the probe was born dead and a
//     HEALTHY tab got the stuck-tab message. The probe now derives its
//     budget from the tab's own context — never born dead, still ended at
//     once by a closed tab or a Stop.
//   - a temporary marker (text= and role= locators) that lost its element
//     because the page replaced it was reported as the CALLER's locator
//     matching nothing. Marker absence now says the page changed; the
//     locator may still match.
// ---------------------------------------------------------------------------

// elementPageLimitFixtureHTML — the same shape as elementTimeoutFixtureHTML;
// nothing on the page matches .absent-1995.
const elementPageLimitFixtureHTML = `<!DOCTYPE html>
<html>
<head><title>Element Page Limit Fixture</title></head>
<body>
  <div id="probe">alive</div>
</body>
</html>`

// elementPageLimitPage boots real Chrome with a PageTimeout the test chooses
// — the point of these cases is a page limit SHORTER than the tool's own
// wait, the shape where the diagnosis used to be born dead.
func elementPageLimitPage(t *testing.T, pageLimit time.Duration) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	skipIfNoBrowser(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(elementPageLimitFixtureHTML))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cfg := testBrowserCfg(t)
	cfg.PageTimeout = pageLimit
	registry, mgr := newPermissiveRegistry(t, cfg)
	mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }

	res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)
	return registry, mgr
}

// rendererStillAnswers proves the tab was HEALTHY when the tool gave up: a
// fresh evaluate on the same tab must return. A tab that answers is not a
// tab that "stopped answering".
func rendererStillAnswers(t *testing.T, mgr *BrowserManager) {
	t.Helper()
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var sum int
	require.NoError(t, runTab(tabCtx, evaluateScript(`1+1`, &sum)),
		"the renderer must still answer after the failure — the diagnosis must not have killed the tab")
	require.Equal(t, 2, sum)
}

// TestElementTimeout_E2E_PageLimitExpiresBeforeTheWait — G3: when the page
// limit ends before the tool's own wait (browser_wait with timeout_ms above
// the page limit; get_text's 8s presence wait under a 3s page limit), the tab
// is healthy and the locator is simply absent: the answer must be NOT FOUND,
// never the stuck-tab text. The diagnosis's extra look may take at most three
// seconds beyond the page limit — pinned here as a NUMBER (page limit + 4s
// hard ceiling), not read from the program's constant.
//
// RED on the pre-round-2 code: the probe derived its budget from the expired
// context, got no answer, and both tools reported the tab as stuck.
func TestElementTimeout_E2E_PageLimitExpiresBeforeTheWait(t *testing.T) {
	const pageLimit = 3 * time.Second

	t.Run("browser_get_text with an 8s wait under a 3s page limit", func(t *testing.T) {
		registry, mgr := elementPageLimitPage(t, pageLimit)

		start := time.Now()
		res := mustGetTool(t, registry, "browser_get_text").
			Execute(context.Background(), map[string]any{"selector": ".absent-1995"})
		elapsed := time.Since(start)

		require.NotNil(t, res)
		require.True(t, res.IsError, "a selector matching nothing must error; got: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, `element ".absent-1995" not found`,
			"the page limit ended before the wait — the locator is still simply absent; got: %s", res.ForLLM)
		assert.NotContains(t, res.ForLLM, "stopped answering",
			"a healthy tab whose page limit expired is not a tab that stopped answering; got: %s", res.ForLLM)
		assert.NotContains(t, res.ForLLM, "browser_handle_dialog",
			"the stuck-tab dialog advice must not appear for an absent element; got: %s", res.ForLLM)
		rendererStillAnswers(t, mgr)
		// The look may run at most three seconds beyond the page limit
		// (pinned as a number: +4s hard ceiling leaves one second of
		// scheduling tolerance).
		assert.Less(t, elapsed, pageLimit+(4*time.Second),
			"the diagnosis may add at most three seconds beyond the page limit; took %s", elapsed)
	})

	t.Run("browser_wait with timeout_ms above the page limit", func(t *testing.T) {
		registry, mgr := elementPageLimitPage(t, pageLimit)

		start := time.Now()
		res := mustGetTool(t, registry, "browser_wait").
			Execute(context.Background(), map[string]any{"selector": ".absent-1995", "timeout_ms": float64(10000)})
		elapsed := time.Since(start)

		require.NotNil(t, res)
		require.True(t, res.IsError, "a selector matching nothing must error; got: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, `element ".absent-1995" not found`,
			"the requested wait outlived the page limit — the answer is still not found; got: %s", res.ForLLM)
		assert.NotContains(t, res.ForLLM, "stopped answering",
			"a healthy tab whose page limit expired is not a tab that stopped answering; got: %s", res.ForLLM)
		rendererStillAnswers(t, mgr)
		// FR-044: a PASSED timeout_ms
		// (100..60000) counts, also when it is longer than the page limit —
		// the wait ran its OWN 10 s (the addition pins 10 to 12 s), not the
		// page limit's 3 s. Without timeout_ms nothing changes (the first
		// subtest above).
		assert.GreaterOrEqual(t, elapsed, 10*time.Second,
			"the passed timeout_ms counts above the page limit — the wait ran its own 10 s; took %s", elapsed)
		assert.LessOrEqual(t, elapsed, 12*time.Second,
			"A23's bound: not found after the wait's own 10 s, 10 to 12 s; took %s", elapsed)
	})
}

// elementReplaceFixtureHTML — one element matching text=hello that the page
// replaces with an equal twin EVERY FEW MILLISECONDS, by itself. The marker
// machinery the old observer watched is gone; what stays is the situation the
// row is about: the page keeps replacing the element while a read runs.
const elementReplaceFixtureHTML = `<!DOCTYPE html>
<html>
<head><title>Element Replace Fixture</title></head>
<body>
  <span id="first">hello</span>
  <script>
    setInterval(function () {
      var el = document.getElementById('first');
      if (!el) { return; }
      var twin = document.createElement("span");
      twin.id = "first";
      twin.textContent = el.textContent;
      el.parentNode.replaceChild(twin, el);
    }, 5);
  </script>
</body>
</html>`

// elementReadMissFixtureHTML — one element matching text=hello inside a
// same-origin embedded page. The page itself makes every read of the found
// element miss: when the tool starts reading the element (the read asks for
// its localName first), the page removes the embedded page it lives in and
// puts a fresh one with the same element in its place. The read fails because
// the page it ran in is gone, and the next search finds the new element —
// every time, until the wait runs out. window.__found counts the searches
// that found the element (its getRootNode was asked for while picking it),
// window.__reads counts the reads that reached the element, and window.__swaps
// counts the pages replaced.
const elementReadMissFixtureHTML = `<!DOCTYPE html>
<html>
<head><title>Element Read Miss Fixture</title></head>
<body>
  <script>
    window.__swaps = 0;
    window.__found = 0;
    window.__reads = 0;
    window.__armed = false;
    var frameHTML = '<span id="first">hello</span><script>' +
      'var s = document.getElementById("first");' +
      'Object.defineProperty(s, "localName", {get: function () {' +
      '  if (window.parent.__armed) {' +
      '    window.parent.__armed = false;' +
      '    window.parent.__reads++;' +
      '    window.parent.__swap(window.frameElement);' +
      '  }' +
      '  return "span";' +
      '}});' +
      'var realRoot = Node.prototype.getRootNode;' +
      'Node.prototype.getRootNode = function () {' +
      '  if (this && this.id === "first") {' +
      '    window.parent.__found++;' +
      '    window.parent.__armed = true;' +
      '  }' +
      '  return realRoot.apply(this, arguments);' +
      '};' +
      '<\/script>';
    window.__swap = function (old) {
      if (old && old.parentNode) {
        old.remove();
        window.__swaps++;
      }
      setTimeout(function () {
        var f = document.createElement('iframe');
        f.srcdoc = '<!doctype html><html><body>' + frameHTML + '</body></html>';
        document.body.appendChild(f);
      }, 0);
    };
    window.__swap(null);
  </script>
</body>
</html>`

// TestElementTimeout_E2E_ReplacedElementReportsPageChanged keeps its purpose:
// a page that replaces the element under a read is NOT "the locator matches
// nothing". Its page replaces the element by itself every few milliseconds,
// so the honest answers are the two the rule allows: the read returns the
// text, or it says that the page kept replacing the element — never "not
// found". A second case forces every read to miss, so the error wording for
// reading is checked too.
func TestElementTimeout_E2E_ReplacedElementReportsPageChanged(t *testing.T) {
	skipIfNoBrowser(t)

	t.Run("the page keeps replacing the element", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(elementReplaceFixtureHTML))
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)

		registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
		mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }
		res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
		require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)

		got := mustGetTool(t, registry, "browser_get_text").
			Execute(context.Background(), map[string]any{"text": "hello"})
		require.NotNil(t, got)
		if !got.IsError {
			// Allowed answer one: the read caught a live twin and returned the text.
			assert.Contains(t, got.ForLLM, "hello",
				"a successful read of a self-replacing element returns its text; got: %s", got.ForLLM)
			return
		}
		// Allowed answer two: the failure says the page kept replacing it.
		assert.Contains(t, got.ForLLM, "kept replacing it",
			"the honest answer names the page that kept replacing the element; got: %s", got.ForLLM)
		assert.NotContains(t, got.ForLLM, "not found",
			"the twin still matches text=hello — the locator does NOT match nothing; got: %s", got.ForLLM)
		assert.NotContains(t, got.ForLLM, "stopped answering",
			"the page answered; the tab is not stuck; got: %s", got.ForLLM)
	})

	t.Run("every read is forced to miss", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(elementReadMissFixtureHTML))
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)

		registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
		mgr.memoryPressureFn = func(int) (bool, bool) { return false, true }
		res := mustGetTool(t, registry, "browser_navigate").Execute(context.Background(), map[string]any{"url": srv.URL})
		require.False(t, res.IsError, "navigate must succeed; got: %s", res.ForLLM)

		got := mustGetTool(t, registry, "browser_get_text").
			Execute(context.Background(), map[string]any{"text": "hello"})
		require.NotNil(t, got)
		require.True(t, got.IsError,
			"the found element was in a page that was taken out before every read — the read must fail; got: %s", got.ForLLM)
		assert.Contains(t, got.ForLLM, "kept replacing it",
			"the honest answer names the page that kept replacing the element; got: %s", got.ForLLM)
		assert.NotContains(t, got.ForLLM, "not found",
			"the twin still matches text=hello — the locator does NOT match nothing; got: %s", got.ForLLM)
		assert.NotContains(t, got.ForLLM, "stopped answering",
			"the page answered; the tab is not stuck; got: %s", got.ForLLM)

		tab, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		var found, reads, swaps int
		require.NoError(t, runTab(tab, evaluateScript(`window.__found`, &found)))
		require.NoError(t, runTab(tab, evaluateScript(`window.__reads`, &reads)))
		require.NoError(t, runTab(tab, evaluateScript(`window.__swaps`, &swaps)))
		t.Logf("page counts: found=%d read=%d swaps=%d", found, reads, swaps)
		assert.GreaterOrEqual(t, found, 2,
			"test set-up: the search must find the element again after the first page was replaced; found=%d", found)
		assert.Equal(t, found, reads,
			"test set-up: every found element must have reached its read; found=%d read=%d", found, reads)
		assert.Positive(t, swaps, "test set-up: the page did not replace the embedded page")
	})
}

// TestElementTimeout_E2E_MidWaitTabSwitchReportsTheRightTab — the diagnosis
// must describe the tab the failed call ran on (recheck of 88b1beb8e, code
// review N1). Tab A holds #ghost, present but never visible; DURING the wait
// a second tab is opened and becomes the session's active tab, and that tab's
// page has no #ghost at all. A diagnosis that resolves the tab AFTER the
// switch probes the new tab and reports "not found"; the correct diagnosis
// answers from the tab captured at the call's start.
//
// RED before the start-of-call binding: the answer says "not found" — tab B's
// truth about a call that never touched tab B.
func TestElementTimeout_E2E_MidWaitTabSwitchReportsTheRightTab(t *testing.T) {
	registry, mgr := elementTimeoutPage(t)
	waitTool := mustGetTool(t, registry, "browser_wait")

	done := make(chan *tools.ToolResult, 1)
	go func() {
		done <- waitTool.Execute(context.Background(), map[string]any{"selector": "#ghost", "timeout_ms": float64(1500)})
	}()

	// Mid-wait: the second tab opens and becomes the active one.
	time.Sleep(300 * time.Millisecond)
	if _, err := mgr.OpenTab(testSessionID); err != nil {
		t.Fatalf("opening the second tab must succeed: %v", err)
	}

	res := <-done
	require.NotNil(t, res)
	require.True(t, res.IsError, "a wait on a hidden element must fail; got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "did not become visible",
		"the diagnosis must describe the call's own tab, where #ghost exists but is hidden; got: %s", res.ForLLM)
	assert.NotContains(t, res.ForLLM, "not found",
		"the diagnosis must not describe the tab switched to mid-wait; got: %s", res.ForLLM)
}

// TestElementTimeout_E2E_ProbeSeesRenderedElementAsVisible — the POSITIVE
// half of the real measurement (CHECK of the round-5 head, F3): the probe
// answers from the page's own rendering, so a rendered element is FOUND and
// VISIBLE, a display:none element is FOUND and measured NOT visible, and a
// selector nothing matches is NOT FOUND. Every expectation here comes from
// the fixture's own markup — #probe is a plain rendered div, #ghost is
// display:none, and nothing on the page matches .absent-1995 — never from
// the probe's code.
func TestElementTimeout_E2E_ProbeSeesRenderedElementAsVisible(t *testing.T) {
	_, mgr := elementTimeoutPage(t)
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)

	look, err := probeLocatorPresent(tabCtx, "#probe")
	require.NoError(t, err)
	require.True(t, look.Found, "#probe is on the page")
	require.True(t, look.Visible, "#probe is a plain rendered div, so the page shows it")

	look, err = probeLocatorPresent(tabCtx, "#ghost")
	require.NoError(t, err)
	require.True(t, look.Found, "#ghost is on the page")
	require.False(t, look.Visible, "#ghost is display:none, so the page hides it")

	look, err = probeLocatorPresent(tabCtx, ".absent-1995")
	require.NoError(t, err)
	require.False(t, look.Found, "nothing on the page matches .absent-1995")
	require.False(t, look.Visible, "nothing is there to be visible")
}
