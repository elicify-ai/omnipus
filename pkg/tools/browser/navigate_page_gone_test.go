package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Supply the observed Chrome reply at the load boundary. Waiting for explicit
// browser and HTTP events makes the returned reply independent of Chrome timing.
func TestNavigate_PageGone(t *testing.T) {
	gone := &cdproto.Error{Code: -32000, Message: "Inspected target navigated or closed"}

	t.Run("names_the_page_shown", func(t *testing.T) {
		srv := parityPages(t)
		registry, mgr := parityRegistry(t)
		ctx, tab, tool := pageGoneTestTab(t, registry, mgr)
		asked, shown := srv.MainURL("/a25-forward-meta"), srv.MainURL("/a25-after")
		res := tool.openPage(ctx, turnScope{mgr: mgr, sid: testSessionID}, tab, asked, func(load context.Context) error {
			arrived := make(chan struct{}, 1)
			main := cdp.FrameID(chromedp.FromContext(load).Target.TargetID)
			listenTab(load, func(ev any) {
				if e, ok := ev.(*page.EventFrameNavigated); ok && e.Frame.ID == main && e.Frame.URL == shown {
					select {
					case arrived <- struct{}{}:
					default:
					}
				}
			})
			// The initial reply may itself report the overtake on this Chrome.
			_, err := cdp.Call(load, chromedp.FromContext(load).Target, page.Navigate, page.NavigateParams{URL: asked})
			if err != nil {
				require.ErrorContains(t, err, gone.Error())
			}
			select {
			case <-arrived:
			case <-load.Done():
				t.Fatalf("the meta refresh did not open %s: %v", shown, load.Err())
			}
			return gone
		}, tabSetup{})

		require.False(t, res.IsError, "an overtake with the new page present is not a failed load: %s", res.ForLLM)
		got := decodeFirstJSON(t, res.ForLLM)
		require.Equal(t, shown, got["url"])
		require.Equal(t, "After", got["title"])
		require.EqualValues(t, http.StatusOK, got["status"])
		require.Equal(t, asked, got["asked_for"])
	})

	t.Run("closed_target_is_still_a_failure", func(t *testing.T) {
		request, release := make(chan struct{}, 1), make(chan struct{})
		defer close(release)
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case request <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		t.Cleanup(srv.Close)
		registry, mgr := parityRegistry(t)
		ctx, tab, tool := pageGoneTestTab(t, registry, mgr)
		var replied time.Time
		res := tool.openPage(ctx, turnScope{mgr: mgr, sid: testSessionID}, tab, srv.URL, func(load context.Context) error {
			at := chromedp.FromContext(load)
			ended := make(chan error, 1)
			go func() {
				out, err := cdp.Call(load, at.Target, page.Navigate, page.NavigateParams{URL: srv.URL})
				if err == nil && out.ErrorText != "" {
					err = &chromedp.LoadError{ErrorText: out.ErrorText}
				}
				ended <- err
			}()
			select {
			case <-request:
			case <-load.Done():
				t.Fatalf("the load did not start before the target close: %v", load.Err())
			}
			_, err := cdp.Call(load, at.Browser, target.CloseTarget, target.CloseTargetParams{TargetID: at.Target.TargetID})
			require.NoError(t, err, "Chrome must accept the close for the target that is loading")
			require.Error(t, <-ended, "the real in-flight navigation must end unsuccessfully")
			replied = time.Now()
			return gone
		}, tabSetup{})

		t.Logf("closed target: time from Chrome reply to tool response: %s", time.Since(replied))
		wantRefusal(t, res, tool.Name(), "page load failed: Inspected target navigated or closed (-32000)")
		// Chrome acknowledges CloseTarget before it finishes closing the target.
		require.Eventually(t, func() bool { return closedInChrome(ctx, tab) }, time.Second, 10*time.Millisecond,
			"Chrome must confirm the tab is actually gone")
	})

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"refused_hop_after_abort", &chromedp.LoadError{ErrorText: "net::ERR_ABORTED"}},
		{"refused_hop_after_page_gone", gone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requested, release := make(chan struct{}, 1), make(chan struct{})
			defer close(release)
			mux := http.NewServeMux()
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			refused := srv.URL + "/blocked"
			mux.HandleFunc("/forward", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprintf(w, `<title>Forwarding</title><script>location.assign(%q)</script>`, refused)
			})
			mux.HandleFunc("/blocked", func(_ http.ResponseWriter, r *http.Request) {
				select {
				case requested <- struct{}{}:
				default:
				}
				select {
				case <-r.Context().Done():
				case <-release:
				}
			})
			asked := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) + "/forward"
			cfg := parityCfg(t)
			cfg.PageTimeout = time.Second // The forwarded request intentionally never commits.
			registry := tools.NewToolRegistry()
			mgr, err := registerToolsForTest(t, registry, cfg, security.NewSSRFChecker([]string{"localhost"}), false, t.TempDir(), true)
			require.NoError(t, err)
			t.Cleanup(mgr.Shutdown)
			ctx, tab, tool := pageGoneTestTab(t, registry, mgr)
			require.NoError(t, mgr.checkAddress(ctx, asked), "the forwarding address is allowed")
			res := tool.openPage(ctx, turnScope{mgr: mgr, sid: testSessionID}, tab, asked, func(load context.Context) error {
				_, err := cdp.Call(load, chromedp.FromContext(load).Target, page.Navigate, page.NavigateParams{URL: asked})
				if err != nil {
					require.ErrorContains(t, err, gone.Error())
				}
				select {
				case <-requested:
				case <-load.Done():
					t.Fatalf("the forbidden hop never went out: %v", load.Err())
				}
				return tc.err
			}, tabSetup{})

			wantRefusal(t, res, tool.Name(), "the address 127.0.0.1 is refused by the address protection")
			read, cancel := context.WithTimeout(tab, time.Second)
			defer cancel()
			var shown string
			require.NoError(t, runTab(read, tabRead(chromedp.Location(), &shown)))
			require.Equal(t, "about:blank", shown, "the tab must leave the refused URL")
		})
	}
}

func pageGoneTestTab(t *testing.T, registry *tools.ToolRegistry, mgr *BrowserManager) (context.Context, context.Context, *NavigateTool) {
	t.Helper()
	ctx := parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID)
	tab, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	registered := mustGetTool(t, registry, "browser_navigate")
	tool, ok := registered.(*NavigateTool)
	require.True(t, ok, "the navigation tool must be registered as *NavigateTool; got %T", registered)
	return ctx, tab, tool
}
