package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/captureext"
)

func newDocumentLoadingChrome(t *testing.T) context.Context {
	t.Helper()
	if os.Getenv("OMNIPUS_BROWSER_E2E") != "1" {
		t.Skip("set OMNIPUS_BROWSER_E2E=1 to observe real Chrome network events")
	}
	execPath := requireBrowserOrFail(t)
	extDir, err := captureext.Seed(t.TempDir())
	require.NoError(t, err)
	coord, _ := spikeLaunchChrome(t, "document-failures", execPath, extDir)
	mgr, err := NewBrowserManager(BrowserConfig{
		Enabled: true, Headless: true, ExecPath: execPath, TrustPathChrome: true,
		ExtensionDir: extDir, ExtensionID: captureext.ExtensionID,
	}, security.NewSSRFChecker([]string{"127.0.0.1"}))
	require.NoError(t, err)
	mgr.AttachSharedChrome(coord, browserTestKey("document-failures"))
	t.Cleanup(mgr.Shutdown)
	tab, err := mgr.Session(mgr.OperatorSessionID())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(tab)
	t.Cleanup(cancel)
	return ctx
}

func TestBrowserHistoryChromeFailedAndReplacedLoadsAreDocuments(t *testing.T) {
	ctx, cancel := context.WithCancel(newDocumentLoadingChrome(t))
	defer cancel()
	initial, cancelInitial := context.WithTimeout(ctx, historyChromeWait)
	defer cancelInitial()

	pending := make(chan struct{}, 1)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/no-answer":
			// Close without an HTTP response, even if Chrome retries the request.
			panic(http.ErrAbortHandler)
		case "/held-replace":
			select {
			case pending <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-ctx.Done():
			}
		case "/replacement":
			_, _ = w.Write([]byte("replacement page"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)

	unansweredURL, replaceURL := site.URL+"/no-answer", site.URL+"/held-replace"
	unanswered := make(chan network.EventLoadingFailed, 1)
	replaced := make(chan network.EventLoadingFailed, 1)
	observeDocumentLoadFailures(ctx, map[string]chan network.EventLoadingFailed{unansweredURL: unanswered, replaceURL: replaced})
	require.NoError(t, runTab(initial, newTabCommand(network.Enable, network.EnableParams{})))

	require.NoError(t, runTab(initial, newTabCommand(page.Navigate, page.NavigateParams{URL: unansweredURL})), "send navigation to a server that does not answer")
	requireChromeDocumentFailure(t, initial, unanswered, "unanswered load", "net::ERR_EMPTY_RESPONSE", false)
	cancelInitial()

	t.Run("replace_pending_navigation", func(t *testing.T) {
		cancelChromeDocumentLoad(t, ctx, pending, replaceURL, replaced, "replaced load", newTabCommand(page.Navigate, page.NavigateParams{URL: site.URL + "/replacement"}))
	})
}

func cancelChromeDocumentLoad(t *testing.T, parent context.Context, pending <-chan struct{}, url string, failed <-chan network.EventLoadingFailed, label string, interrupt tabAction) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, historyChromeWait)
	defer cancel()
	navigated := startHeldChromeNavigation(t, ctx, pending, url, label)
	require.NoError(t, runTab(ctx, interrupt), "%s: interruption command did not succeed", label)
	requireChromeDocumentFailure(t, ctx, failed, label, "net::ERR_ABORTED", true)
	requireChromeCanceledNavigation(t, ctx, navigated, label)
}

func startHeldChromeNavigation(t *testing.T, ctx context.Context, pending <-chan struct{}, url, label string) <-chan error {
	t.Helper()
	navigated := make(chan error, 1)
	go func() {
		navigated <- runTab(ctx, newTabCommand(page.Navigate, page.NavigateParams{URL: url}))
	}()
	select {
	case <-pending:
	case err := <-navigated:
		t.Fatalf("%s: navigation returned before the held main-document request: %v", label, err)
	case <-ctx.Done():
		t.Fatalf("%s: Chrome never reached the held main-document request: %v", label, ctx.Err())
	}
	return navigated
}

func requireChromeCanceledNavigation(t *testing.T, ctx context.Context, navigated <-chan error, label string) {
	t.Helper()
	select {
	case err := <-navigated:
		require.NoError(t, err, "%s: Chrome must acknowledge the canceled navigation command", label)
	case <-ctx.Done():
		t.Fatalf("%s: Chrome did not acknowledge the canceled navigation command: %v", label, ctx.Err())
	}
}

func observeDocumentLoadFailures(ctx context.Context, byURL map[string]chan network.EventLoadingFailed) {
	// The listener is serial. Match the requested URL through its request ID;
	// never filter by event type or cancellation before asserting either field.
	out := make(map[network.RequestID]chan network.EventLoadingFailed)
	listenTab(ctx, func(event any) {
		switch e := event.(type) {
		case *network.EventRequestWillBeSent:
			if e.Request != nil {
				if dst := byURL[e.Request.URL]; dst != nil {
					out[e.RequestID] = dst
				}
			}
		case *network.EventLoadingFailed:
			if dst := out[e.RequestID]; dst != nil {
				select {
				case dst <- *e:
				default:
				}
			}
		}
	})
}

func requireChromeDocumentFailure(t *testing.T, ctx context.Context, events <-chan network.EventLoadingFailed, label, errorText string, cancelled bool) {
	t.Helper()
	select {
	case event := <-events:
		t.Logf("Chrome Network.loadingFailed: %s raw type=%q error=%q canceled=%t", label, event.Type, event.ErrorText, event.Canceled)
		require.Equal(t, "Document", string(event.Type), "%s must reach a Document-only filter", label)
		require.Equal(t, errorText, event.ErrorText, "%s had the wrong failure cause", label)
		require.Equal(t, cancelled, event.Canceled, "%s had the wrong cancellation flag", label)
	case <-ctx.Done():
		t.Fatalf("Chrome sent no Network.loadingFailed for the %s: %v", label, ctx.Err())
	}
}
