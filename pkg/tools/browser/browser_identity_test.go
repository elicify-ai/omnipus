package browser

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// identityPage reports to its server what its own script reads about the browser.
// Chrome gives a window of 0x0 while the page is still being built, so the page
// reports when the window has a size, and after 10 s in any case.
const identityPage = `<!DOCTYPE html><title>identity</title><p>identity</p><script>
const started = Date.now();
function report() {
	if (window.outerWidth === 0 && Date.now() - started < 10000) { setTimeout(report, 20); return; }
	fetch('/report', {method: 'POST', body: JSON.stringify({
		userAgent: navigator.userAgent,
		platform: navigator.platform,
		webdriver: String(navigator.webdriver),
		ownWebdriver: Object.prototype.hasOwnProperty.call(navigator, 'webdriver'),
		window: [window.outerWidth, window.outerHeight],
		screen: [screen.width, screen.height],
		waitedMs: Date.now() - started,
	})});
}
window.addEventListener('load', report);
</script>`

// TestManagedChrome_TellsOneStoryAboutItself — what a website can read about the
// browser fits together in a real Chrome: the User-Agent, navigator.platform and
// the sec-ch-ua-platform header name the system this test runs on,
// navigator.webdriver is a normal Chrome's false, and the window fits the screen.
func TestManagedChrome_TellsOneStoryAboutItself(t *testing.T) {
	system, ok := map[string]struct{ userAgent, platform, header string }{
		"darwin":  {"(Macintosh; Intel Mac OS X ", "MacIntel", `"macOS"`},
		"windows": {"(Windows NT ", "Win32", `"Windows"`},
		"linux":   {"(X11; Linux ", "Linux ", `"Linux"`},
	}[runtime.GOOS]
	require.True(t, ok, "no expectation for %s", runtime.GOOS)

	type report struct {
		header, sentUserAgent string
		body                  []byte
		err                   error
	}
	reports := make(chan report, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/report" {
			body, err := io.ReadAll(r.Body)
			reports <- report{r.Header.Get("Sec-Ch-Ua-Platform"), r.UserAgent(), body, err}
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, identityPage)
	}))
	t.Cleanup(srv.Close)

	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.URL+"/")

	var got report
	select {
	case got = <-reports:
	case <-time.After(30 * time.Second):
		t.Fatal("the page didn't report what it sees")
	}
	require.NoError(t, got.err)
	t.Logf("header platform %s, page %s", got.header, got.body)
	var page struct {
		UserAgent    string `json:"userAgent"`
		Platform     string `json:"platform"`
		Webdriver    string `json:"webdriver"`
		OwnWebdriver bool   `json:"ownWebdriver"`
		Window       [2]int `json:"window"`
		Screen       [2]int `json:"screen"`
	}
	require.NoError(t, json.Unmarshal(got.body, &page))

	assert.Contains(t, page.UserAgent, system.userAgent, "navigator.userAgent names another system")
	assert.Equal(t, page.UserAgent, got.sentUserAgent, "the page and the server see different User-Agents")
	assert.True(t, strings.HasPrefix(page.Platform, system.platform), "navigator.platform is %q", page.Platform)
	assert.Equal(t, system.header, got.header, "sec-ch-ua-platform names another system")

	assert.Equal(t, "false", page.Webdriver, "navigator.webdriver must be false, as in a normal Chrome")
	assert.False(t, page.OwnWebdriver, "webdriver must not be an own property of navigator")

	require.Positive(t, page.Window[0])
	require.Positive(t, page.Window[1])
	assert.LessOrEqual(t, page.Window[0], page.Screen[0], "window %v, screen %v", page.Window, page.Screen)
	assert.LessOrEqual(t, page.Window[1], page.Screen[1], "window %v, screen %v", page.Window, page.Screen)
}
