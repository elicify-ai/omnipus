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
