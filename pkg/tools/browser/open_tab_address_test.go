package browser

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// browser_open_tab names the address that the new tab really has. When it cannot be
// read, the new tab is closed again and everything else is as before.
func TestOpenTab_AddressOfTheOpenedPage(t *testing.T) {
	mux := http.NewServeMux()
	html := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!doctype html>" + body))
		})
	}
	html("/plain", `<title>Plain</title><p id="here">Here</p>`)
	// It loads and gives its title. After that it is busy for good and answers nothing.
	html("/busy", `<title>Busy</title><script>
Object.defineProperty(document, "title", {get() {
	const later = new MessageChannel();
	later.port1.onmessage = () => { for (;;); };
	later.port2.postMessage(0);
	return "Busy";
}});
</script>`)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	registry := tools.NewToolRegistry()
	cfg := parityCfgProfile(t, t.TempDir())
	cfg.PageTimeout = 5 * time.Second
	mgr, err := registerToolsForTest(t, registry, cfg, security.NewSSRFChecker([]string{"127.0.0.1"}), true, t.TempDir(), true)
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	list := func() []Tab {
		tabs, _, listErr := mgr.ListTabs(testSessionID)
		require.NoError(t, listErr)
		return tabs
	}
	pagesInChrome := func() (n int) {
		tab, callErr := mgr.Session(testSessionID)
		require.NoError(t, callErr)
		found, callErr := cdp.Call(tab, chromedp.FromContext(tab).Browser, target.GetTargets, target.GetTargetsParams{})
		require.NoError(t, callErr)
		for _, info := range found.TargetInfos {
			if info.Type == "page" {
				n++
			}
		}
		return n
	}
	notRead := func() {
		t.Helper()
		res := parityExec(t, registry, "browser_open_tab", map[string]any{"url": srv.URL + "/busy"})
		require.True(t, res.IsError, res.ForLLM)
		require.Equal(t,
			"browser_open_tab: the address of the opened page could not be read, so the new tab was closed. You can try again.",
			res.ForLLM)
	}

	// An address that can be read: three tabs, and the first one is the active one.
	parityNavigate(t, registry, srv.URL+"/plain")
	for i := 1; i <= 2; i++ {
		res := parityExec(t, registry, "browser_open_tab", map[string]any{"url": srv.URL + "/plain"})
		require.False(t, res.IsError, res.ForLLM)
		var got map[string]any
		require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &got))
		require.Equal(t, srv.URL+"/plain", got["url"])
		tabs, active, listErr := mgr.ListTabs(testSessionID)
		require.NoError(t, listErr)
		require.Len(t, tabs, i+1)
		require.Equal(t, i, active, "the tab just opened must be active")
		require.True(t, tabs[active].Active)
		require.Equal(t, srv.URL+"/plain", tabs[active].URL)
		require.NotEmpty(t, tabs[active].ID)
		require.Equal(t, tabs[active].ID, got["tab_id"], "name the tab that opened and is active")
		require.NotContains(t, got, "active_index")
		require.NotContains(t, got, "active_tab_id", "omit a separate active ID when the opened tab is active")
	}
	res := parityExec(t, registry, "browser_switch_tab", map[string]any{"tab_id": testTabIDAt(mgr, testSessionID, 0)})
	require.False(t, res.IsError, res.ForLLM)
	before, inChrome := list(), pagesInChrome()
	require.Len(t, before, 3)
	require.True(t, before[0].Active)

	// One that can't: the new tab is gone, the three others and the active one stay.
	notRead()
	require.Equal(t, before, list())
	require.Eventually(t, func() bool { return pagesInChrome() == inChrome }, 10*time.Second, 100*time.Millisecond,
		"the tab is closed in Chrome too")
	res = parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#here"})
	require.False(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, "Here")

	// A tab that was there before is never the one that is closed.
	old, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	require.False(t, mgr.closeOpenedTab(old, testSessionID, mgr.tabsBeforeOpening(testSessionID)))
	require.Equal(t, before, list())
}
