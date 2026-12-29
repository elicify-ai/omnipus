package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// Two sites load the same script. Chrome keeps a web cache per site, so the server
// is asked for it twice. Chrome does that on its own; this test notices a version
// that stops doing it. With the separation switched off the server is asked once,
// which shows that the test can see a shared cache.
func TestManagedChrome_KeepsAWebCachePerSite(t *testing.T) {
	skipBrowserInCI(t)
	chrome := requireBrowserOrFail(t)
	for name, c := range map[string]struct {
		off  string
		asks int64
	}{
		"as it starts":            {"", 2},
		"separation switched off": {",SplitCacheByNetworkIsolationKey", 1},
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int64
			mux := http.NewServeMux()
			mux.HandleFunc("/lib.js", func(w http.ResponseWriter, _ *http.Request) {
				asked.Add(1)
				w.Header().Set("Cache-Control", "public, max-age=3600")
				w.Header().Set("Content-Type", "text/javascript")
				_, _ = fmt.Fprint(w, "window.lib = 1")
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			mux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = fmt.Fprintf(w, `<!doctype html><script src="%s/lib.js"></script>`, srv.URL)
			})

			profile := t.TempDir()
			start := managedExecAllocatorOpts(BrowserConfig{Headless: true, ProfileDir: profile}, "151")
			disabled := 0
			for i, arg := range start.Args {
				if strings.HasPrefix(arg, "--disable-features=") {
					start.Args[i] += c.off
					disabled++
				}
			}
			require.Equal(t, 1, disabled, "one list of features that are off")
			browser, err := launchManagedPipe(context.Background(), chrome,
				pipeLaunchConfig{args: start.Args, env: start.Env, userDataDir: profile})
			require.NoError(t, err)
			t.Cleanup(browser.cancel)
			tab, closeTab := chromedp.NewContext(browser.rootCtx)
			t.Cleanup(closeTab)

			for _, site := range []string{strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), srv.URL} {
				require.NoError(t, chromedp.Do(tab, chromedp.Navigate(site+"/page")))
				ran, err := chromedp.Run(tab, chromedp.Evaluate[int]("window.lib || 0"))
				require.NoError(t, err)
				require.Equal(t, 1, ran, "the script ran on %s", site)
			}
			require.Equal(t, c.asks, asked.Load(), "how often the server was asked for the script")
		})
	}
}
