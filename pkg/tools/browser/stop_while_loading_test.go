package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A page that never answers is being opened in a normal tab, and the turn is
// stopped. The call ends within a second, Chrome drops the request, and the tab is
// blank.
func TestStop_EndsTheLoadingOfANormalTab(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		args       map[string]any // the slow address when empty
		// before are the pages opened first; the slow one still answers then.
		before []string
		back   bool
	}{
		{name: "open tab", tool: "browser_open_tab", before: []string{"/plain"}},
		{name: "navigate", tool: "browser_navigate", before: []string{"/plain"}},
		{
			name: "back", tool: "browser_navigate", before: []string{"/slow", "/plain"},
			args: map[string]any{"action": "back"},
		},
		{
			name: "forward", tool: "browser_navigate", before: []string{"/plain", "/slow"}, back: true,
			args: map[string]any{"action": "forward"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var silent atomic.Bool
			asked, dropped := make(chan struct{}, 4), make(chan struct{}, 4)
			mux := http.NewServeMux()
			page := func(w http.ResponseWriter, title string) {
				w.Header().Set("Content-Type", "text/html")
				// Going back asks the server again: Chrome keeps no page in its memory
				// that was answered with another status than 200.
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusNonAuthoritativeInfo)
				_, _ = w.Write([]byte("<!doctype html><title>" + title + "</title>"))
			}
			mux.HandleFunc("/plain", func(w http.ResponseWriter, _ *http.Request) { page(w, "Plain") })
			mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
				if !silent.Load() {
					page(w, "Slow")
					return
				}
				asked <- struct{}{}
				<-r.Context().Done()
				dropped <- struct{}{}
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			registry, mgr := parityRegistry(t)

			for _, path := range tc.before {
				parityNavigate(t, registry, srv.URL+path)
			}
			if tc.back {
				res := parityExec(t, registry, "browser_navigate", map[string]any{"action": "back"})
				require.False(t, res.IsError, "got: %s", res.ForLLM)
			}
			silent.Store(true)
			args := tc.args
			if args == nil {
				args = map[string]any{"url": srv.URL + "/slow"}
			}

			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			done := make(chan *tools.ToolResult, 1)
			go func() { done <- parityExecCtx(t, registry, tc.tool, ctx, args) }()
			select {
			case <-asked:
			case res := <-done:
				t.Fatalf("premise: the page must still be loading; got: %s", res.ForLLM)
			case <-time.After(10 * time.Second):
				t.Fatal("premise: Chrome must ask for the slow page")
			}

			stopped := time.Now()
			stop()
			select {
			case res := <-done:
				require.Less(t, time.Since(stopped), time.Second)
				require.True(t, res.IsError, "got: %s", res.ForLLM)
			case <-time.After(5 * time.Second):
				t.Fatal("the call goes on after the Stop")
			}
			require.Zero(t, mgr.InFlight(), "the browser counts no running call")
			select {
			case <-dropped:
			case <-time.After(5 * time.Second):
				t.Fatal("Chrome still waits for the page")
			}
			tab, err := mgr.Session(testSessionID)
			require.NoError(t, err)
			at, err := chromedp.Run(tab, chromedp.Location())
			require.NoError(t, err)
			require.Equal(t, "about:blank", at)
		})
	}
}
