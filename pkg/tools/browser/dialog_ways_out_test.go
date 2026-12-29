package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A page behind a dialog answers nothing until the dialog closes. The calls that
// lead away from it, or hand it over, must not wait for it. The page limit is two
// minutes here, so a slow machine cannot look like a call that waits for it.
func TestDialogOpen_WaysOutDontWaitForThePage(t *testing.T) {
	const pageLimit = 2 * time.Minute
	start := func(t *testing.T) (*tools.ToolRegistry, *BrowserManager, *a16Pages) {
		cfg := parityCfgProfile(t, t.TempDir())
		cfg.PageTimeout = pageLimit
		cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
		registry := tools.NewToolRegistry()
		mgr, err := registerToolsForTest(t, registry, cfg, security.NewSSRFChecker([]string{"127.0.0.1"}), true, t.TempDir(), true)
		require.NoError(t, err)
		t.Cleanup(mgr.Shutdown)
		pages := a16PageServer(t)
		parityNavigate(t, registry, pages.serveAt(t, "/dialog", s050PlainHTML))
		return registry, mgr, pages
	}
	quick := func(t *testing.T, registry *tools.ToolRegistry, name string, args map[string]any) {
		t.Helper()
		began := time.Now()
		res := parityExec(t, registry, name, args)
		t.Logf("%s %v took %s", name, args, time.Since(began).Round(time.Millisecond))
		require.False(t, res.IsError, "%s: %s", name, res.ForLLM)
		require.Less(t, time.Since(began), pageLimit/2, "%s waited for the page behind the dialog", name)
	}
	tab := func(mgr *BrowserManager, index int) context.Context {
		mgr.mu.Lock()
		defer mgr.mu.Unlock()
		return mgr.sessions[testSessionID].tabs[index].ctx
	}
	// shown asks a tab whether Chrome shows it. While a tab only pretends to have
	// the focus it always says yes.
	shown := func(t *testing.T, tab context.Context, want string) {
		t.Helper()
		var got string
		require.Eventually(t, func() bool {
			ctx, cancel := context.WithTimeout(tab, 10*time.Second)
			defer cancel()
			var err error
			got, err = chromedp.Run(ctx, chromedp.Evaluate[string]("document.visibilityState"))
			return err == nil && got == want
		}, 30*time.Second, 100*time.Millisecond, "want %s, got %s", want, got)
	}

	t.Run("open, switch and list", func(t *testing.T) {
		registry, mgr, pages := start(t)
		s050RaiseAlert(t, registry, mgr, "Held?")

		quick(t, registry, "browser_open_tab", map[string]any{"url": pages.serveAt(t, "/other", s050NextHTML)})
		quick(t, registry, "browser_list_tabs", map[string]any{})
		quick(t, registry, "browser_switch_tab", map[string]any{"tab_id": testTabIDAt(mgr, testSessionID, 0)})
		other := tab(mgr, 1)
		shown(t, other, "hidden") // Chrome shows the tab with the dialog now
		quick(t, registry, "browser_switch_tab", map[string]any{"tab_id": testTabIDAt(mgr, testSessionID, 1)})
		require.NoError(t, mgr.runTabFocusCDP(other, backgroundTabActions()...))
		shown(t, other, "visible")
		require.NoError(t, mgr.runTabFocusCDP(other, focusedTabActions()...))

		// What the page could not do behind the dialog it does afterwards: it no
		// longer pretends to be in front.
		quick(t, registry, "browser_handle_dialog", map[string]any{"accept": false})
		shown(t, tab(mgr, 0), "hidden")
	})

	t.Run("close", func(t *testing.T) {
		registry, mgr, pages := start(t)
		quick(t, registry, "browser_open_tab", map[string]any{"url": pages.serveAt(t, "/other", s050NextHTML)})
		quick(t, registry, "browser_switch_tab", map[string]any{"tab_id": testTabIDAt(mgr, testSessionID, 0)})
		s050RaiseAlert(t, registry, mgr, "Held?")
		quick(t, registry, "browser_close_tab", map[string]any{"tab_id": testTabIDAt(mgr, testSessionID, 0)})
		quick(t, registry, "browser_get_text", map[string]any{"selector": "#there"})
	})

	t.Run("hand over", func(t *testing.T) {
		notices := captureHandoverNotices(t)
		registry, mgr, _ := start(t)
		s050RaiseAlert(t, registry, mgr, "Held?")
		quick(t, registry, "browser_handover", map[string]any{"reason": "the dialog needs a person"})
		require.Equal(t, "the dialog needs a person", receiveHandoverNotice(t, notices).Reason)
	})
}

// The page of a new tab opens a dialog while it loads. The call has done what it
// was asked for: it names the dialog at once, and the tab keeps its page.
func TestOpenTab_PageOpensADialogWhileItLoads(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ask", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>Asks</title><body><script>alert("Read me")</script><p id="behind">Behind the dialog</p>`))
	})
	mux.HandleFunc("/first", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(s050PlainHTML)) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// The name localhost is allowed here, the address behind it is not.
	base, refused := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), srv.URL+"/ask"
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, refused, http.StatusFound) })

	registry := tools.NewToolRegistry()
	cfg := parityCfgProfile(t, t.TempDir()) // page limit 15 s
	mgr, err := registerToolsForTest(t, registry, cfg, security.NewSSRFChecker([]string{"localhost"}), true, t.TempDir(), true)
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	parityNavigate(t, registry, base+"/first")

	began := time.Now()
	res := parityExec(t, registry, "browser_open_tab", map[string]any{"url": base + "/ask"})
	took := time.Since(began)
	t.Logf("took %s: %s", took.Round(time.Millisecond), res.ForLLM)
	require.False(t, res.IsError, res.ForLLM)
	require.Less(t, took, 2*time.Second)
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &got))
	require.Equal(t, base+"/ask", got["url"])
	require.Equal(t, `The page opened a alert dialog saying "Read me". The tab is blocked until you answer it with browser_handle_dialog.`, got["dialog"])

	res = parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
	require.False(t, res.IsError, res.ForLLM)
	res = parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#behind"})
	require.False(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, "Behind the dialog")

	// A redirect to a refused address stays refused, dialog or not.
	res = parityExec(t, registry, "browser_open_tab", map[string]any{"url": base + "/away"})
	require.True(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, "is refused by the address protection")
	require.NotContains(t, res.ForLLM, "Read me")
	tabs, _, err := mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	for _, tab := range tabs {
		require.NotEqual(t, refused, tab.URL)
	}
}
