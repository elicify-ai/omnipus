package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

func TestBrowserChromeStopCancelsPendingNavigationFromLoadedPage(t *testing.T) {
	checkChromeStop(t, false)
}

// Characterization only: Chrome may refuse Stop after a previously failed page.
func TestBrowserChromeStopOutcomeAfterAnErrorPage(t *testing.T) {
	checkChromeStop(t, true)
}

func checkChromeStop(t *testing.T, errorPage bool) {
	t.Helper()
	tab, cancelTab := context.WithCancel(newDocumentLoadingChrome(t))
	defer cancelTab()
	pending := make(chan struct{}, 1)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loaded":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><title>Loaded before Stop</title>"))
		case "/no-answer":
			panic(http.ErrAbortHandler)
		case "/held":
			select {
			case pending <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-tab.Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)

	initialURL, failedURL, heldURL := site.URL+"/loaded", site.URL+"/no-answer", site.URL+"/held"
	unanswered := make(chan network.EventLoadingFailed, 1)
	stopped := make(chan network.EventLoadingFailed, 1)
	observeDocumentLoadFailures(tab, map[string]chan network.EventLoadingFailed{failedURL: unanswered, heldURL: stopped})
	prepareChromeStopPage(t, tab, initialURL, failedURL, unanswered, errorPage)

	stop, err := buildInputAction(LiveInput{Kind: "stop_loading"})
	require.NoError(t, err, "build the same Stop action used by the live browser")
	ctx, cancel := context.WithTimeout(tab, historyChromeWait)
	defer cancel()
	navigated := startHeldChromeNavigation(t, ctx, pending, heldURL, "Stop probe")
	if err := runTab(ctx, stop); err != nil {
		t.Logf("Chrome Stop refused (prior error page=%t): %v", errorPage, err)
		if !errorPage {
			t.Errorf("Chrome Stop must be accepted while navigation from a loaded page awaits its first response: %v", err)
			observeStopFromPage(t, ctx, stopped)
		}
		return
	}
	t.Logf("Chrome Stop accepted (prior error page=%t)", errorPage)
	if !errorPage {
		requireChromeDocumentFailure(t, ctx, stopped, "stopped load from loaded page", "net::ERR_ABORTED", true)
		requireChromeCanceledNavigation(t, ctx, navigated, "stopped load from loaded page")
		return
	}
	select {
	case event := <-stopped:
		t.Logf("Chrome Network.loadingFailed: stopped load after error page raw type=%q error=%q canceled=%t", event.Type, event.ErrorText, event.Canceled)
	case <-ctx.Done():
		t.Logf("Chrome Stop was accepted after an error page but no terminal event was observed: %v", ctx.Err())
	}
}

func observeStopFromPage(t *testing.T, parent context.Context, stopped <-chan network.EventLoadingFailed) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	var called bool
	if err := runTab(ctx, evaluateScript(`(() => {
		if (document.title !== "Loaded before Stop") return false;
		window.stop();
		return true;
	})()`, &called)); err != nil {
		t.Logf("old page could not run window.stop: %v", err)
		return
	}
	if !called {
		t.Log("old page could not run window.stop: the loaded document is no longer available")
		return
	}
	select {
	case event := <-stopped:
		t.Logf("Chrome Network.loadingFailed: window.stop raw type=%q error=%q canceled=%t", event.Type, event.ErrorText, event.Canceled)
	case <-ctx.Done():
		t.Logf("old page called window.stop but no terminal event was observed: %v", ctx.Err())
	}
}

func prepareChromeStopPage(t *testing.T, tab context.Context, initialURL, failedURL string, unanswered <-chan network.EventLoadingFailed, errorPage bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, historyChromeWait)
	defer cancel()
	require.NoError(t, runTab(ctx, newTabCommand(network.Enable, network.EnableParams{})))
	if !errorPage {
		require.NoError(t, runTab(ctx, tabStep(chromedp.Navigate(initialURL))), "finish loading the ordinary page")
		var state [2]string
		require.NoError(t, runTab(ctx, evaluateScript(`[document.title, document.readyState]`, &state)))
		require.Equal(t, [2]string{"Loaded before Stop", "complete"}, state, "Stop must start on a loaded ordinary page")
		t.Log("Chrome verified the ordinary page and document.readyState=complete before the held navigation")
		return
	}
	require.NoError(t, runTab(ctx, newTabCommand(page.Navigate, page.NavigateParams{URL: failedURL})))
	requireChromeDocumentFailure(t, ctx, unanswered, "unanswered load before Stop", "net::ERR_EMPTY_RESPONSE", false)
	require.Eventually(t, func() bool {
		var frame *page.FrameTree
		err := runTab(ctx, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
			var err error
			frame, err = readFrameTree(ctx, s)
			return err
		}))
		return err == nil && frame != nil && frame.Frame != nil && frame.Frame.UnreachableURL == failedURL
	}, historyChromeWait, 20*time.Millisecond, "setup: Chrome never showed the error page for the unanswered address")
	t.Log("Chrome independently identified the unanswered address as the error page before the held navigation")
}
