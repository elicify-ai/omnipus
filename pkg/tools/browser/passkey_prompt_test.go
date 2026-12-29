package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
)

const passkeySiteTimeout = 5 * time.Second

const passkeyRequestScript = `
let outcome = { name: "idle", elapsed: 0 };
async function askForPasskey() {
  const began = performance.now();
  outcome.name = "pending";
  if (window !== parent) parent.postMessage(outcome, "*");
  try {
    await navigator.credentials.get({publicKey: {
      challenge: new Uint8Array(32), rpId: location.hostname, timeout: %d
    }});
    outcome.name = "unexpected success";
  } catch (error) {
    outcome.name = error.name;
  }
  outcome.elapsed = performance.now() - began;
  if (window !== parent) parent.postMessage(outcome, "*");
}
`

const passkeyInputs = `<style>body{margin:0} #click{position:absolute;top:10px;left:10px;width:90px;height:30px} #text{position:absolute;top:50px;left:10px;width:90px;height:30px}</style>
<button id="click" onclick="window.clicks = (window.clicks || 0) + 1">Other</button>
<input id="text" aria-label="Other sign-in method">`

func newPasskeyTestSite(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		script := fmt.Sprintf(passkeyRequestScript, passkeySiteTimeout.Milliseconds())
		switch r.URL.Path {
		case "/opener":
			_, _ = fmt.Fprint(w, `<!doctype html><button onclick="window.open('/popup', '_blank', 'popup')">Open sign-in</button>`)
		case "/opener-immediate":
			_, _ = fmt.Fprint(w, `<!doctype html><button onclick="window.signIn = window.open('/immediate', '_blank', 'popup')">Open sign-in</button>`)
		case "/popup":
			_, _ = fmt.Fprint(w, `<!doctype html><script>`, script, `</script><button id="ask" style="position:absolute;top:100px;left:10px" onclick="askForPasskey()">Sign in</button>`, passkeyInputs)
		case "/host":
			_, _ = fmt.Fprintf(w, `<!doctype html><script>
let frameOutcome = {name: "idle", elapsed: 0};
addEventListener("message", e => {
  if (e.source === document.querySelector("iframe").contentWindow) frameOutcome = e.data;
});</script>
<iframe style="position:absolute;top:100px;left:10px;border:0" src="http://%s/frame" allow="publickey-credentials-get"></iframe>%s`,
				strings.Replace(r.Host, "127.0.0.1", "localhost", 1), passkeyInputs)
		case "/frame":
			_, _ = fmt.Fprint(w, `<!doctype html><script>`, script, `</script><button onclick="askForPasskey()">Use passkey</button>`)
		default:
			_, _ = fmt.Fprint(w, "<!doctype html><script>", script, "askForPasskey();</script>", passkeyInputs)
		}
	}))
	t.Cleanup(server.Close)
	return strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
}

func newPasskeyTestManager(t *testing.T, startPage string) (*BrowserManager, *BrowserCoordinator) {
	t.Helper()
	skipBrowserInCI(t)
	home := t.TempDir()
	cfg := BrowserConfig{
		Enabled: true, Headless: true, ExecPath: requireBrowserOrFail(t),
		ProfileDir:         filepath.Join(home, "browser", "profiles", "default"),
		StartPageURL:       startPage,
		PageTimeout:        30 * time.Second, // Match the normal configured page timeout.
		TakeControlEnabled: true,
	}
	coord := NewBrowserCoordinator(home, cfg)
	t.Cleanup(coord.Shutdown)
	mgr, err := NewBrowserManager(cfg, security.NewSSRFChecker([]string{"localhost", "127.0.0.1"}))
	require.NoError(t, err)
	mgr.AttachSharedChrome(coord, testKey)
	t.Cleanup(mgr.Shutdown)
	return mgr, coord
}

func TestBrowserPasskeyPrompt(t *testing.T) {
	t.Run("first_tab", func(t *testing.T) {
		mgr, _ := newPasskeyTestManager(t, newPasskeyTestSite(t))
		tab, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		assertPasskeyKeepsPageUsable(t, tab, `outcome`)
	})
	t.Run("tool_tab", func(t *testing.T) {
		site := newPasskeyTestSite(t)
		mgr, _ := newPasskeyTestManager(t, BlankPageURL)
		first, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		tool := &OpenTabTool{res: newFixedResolver(mgr)}
		result := tool.Execute(t.Context(), map[string]any{"url": site})
		require.False(t, result.IsError, "browser_open_tab failed: %s", result.ForLLM)
		tab, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		require.NotEqual(t, chromedp.FromContext(first).Target.TargetID, chromedp.FromContext(tab).Target.TargetID)
		assertPasskeyKeepsPageUsable(t, tab, `outcome`)
	})
	t.Run("adopted_popup", func(t *testing.T) {
		mgr, _ := newPasskeyTestManager(t, newPasskeyTestSite(t)+"/opener")
		opener, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		require.NoError(t, runTab(opener, tabStep(chromedp.MouseClickXY(35, 16))))
		require.Eventually(t, func() bool {
			tabs, active, listErr := mgr.ListTabs(testSessionID)
			return listErr == nil && len(tabs) == 2 && active == 1 && strings.HasSuffix(tabs[active].URL, "/popup")
		}, 10*time.Second, 50*time.Millisecond, "Chrome's popup was not adopted")
		popup, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		require.NoError(t, runTab(popup, tabStep(chromedp.MouseClickXY(35, 112))))
		assertPasskeyKeepsPageUsable(t, popup, `outcome`)
	})
	t.Run("cross_site_frame", func(t *testing.T) {
		host := strings.Replace(newPasskeyTestSite(t), "localhost", "127.0.0.1", 1)
		mgr, _ := newPasskeyTestManager(t, host+"/host")
		tab, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		infos, err := chromedp.Targets(tab)
		require.NoError(t, err)
		isSeparateTarget := false
		for _, info := range infos {
			isSeparateTarget = isSeparateTarget || (info.Type == "iframe" && strings.HasSuffix(info.URL, "/frame"))
		}
		require.True(t, isSeparateTarget, "fixture must use a separate cross-site Chrome target")
		require.NoError(t, runTab(tab, tabStep(chromedp.MouseClickXY(44, 117))))
		require.Eventually(t, func() bool {
			var phase string
			return runTab(tab, evaluateScript(`frameOutcome.name`, &phase)) == nil && phase == "pending"
		}, time.Second, 20*time.Millisecond, "cross-site frame did not start a WebAuthn request")
		assertPasskeyKeepsPageUsable(t, tab, `frameOutcome`)
	})
	t.Run("second_chat", func(t *testing.T) {
		mgr, _ := newPasskeyTestManager(t, BlankPageURL)
		first, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		second, err := mgr.Session(sessionKey(testKey, mustTabOwner("passkey-second-chat")))
		require.NoError(t, err)
		require.Same(t, chromedp.FromContext(first).Browser, chromedp.FromContext(second).Browser)
		require.NotEqual(t, chromedp.FromContext(first).Target.TargetID, chromedp.FromContext(second).Target.TargetID)
		site := newPasskeyTestSite(t)
		otherSite := strings.Replace(site, "localhost", "127.0.0.1", 1)
		require.NoError(t, runTab(second, tabStep(chromedp.Navigate(otherSite+"/opener"))))
		var hostname string
		require.NoError(t, runTab(second, evaluateScript(`location.hostname`, &hostname)))
		require.Equal(t, "127.0.0.1", hostname)
		require.NoError(t, runTab(second, tabStep(chromedp.Navigate(site)), evaluateScript(`location.hostname`, &hostname)))
		require.Equal(t, "localhost", hostname)
		assertPasskeyKeepsPageUsable(t, second, `outcome`)
	})
	t.Run("chrome_restart", func(t *testing.T) {
		mgr, coord := newPasskeyTestManager(t, BlankPageURL)
		original, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		pid := coord.PID()
		require.Positive(t, pid)
		proc, err := os.FindProcess(pid)
		require.NoError(t, err)
		require.NoError(t, proc.Kill()) // only the Chrome this fixture started
		// The coordinator's crash watcher cancels the old connection and
		// relaunches Chrome asynchronously. Wait for both, not just cancellation.
		require.Eventually(t, func() bool {
			now := coord.PID()
			return original.Err() != nil && now > 0 && now != pid
		}, 30*time.Second, 50*time.Millisecond, "coordinator did not replace the lost Chrome process")
		restarted, err := mgr.Session(testSessionID)
		require.NoError(t, err)
		require.Positive(t, coord.PID())
		require.NotEqual(t, pid, coord.PID())
		require.NoError(t, runTab(restarted, tabStep(chromedp.Navigate(newPasskeyTestSite(t)))))
		assertPasskeyKeepsPageUsable(t, restarted, `outcome`)
	})
}

func assertPasskeyKeepsPageUsable(t *testing.T, tab context.Context, expression string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, passkeySiteTimeout+3*time.Second)
	defer cancel()
	var probe struct {
		Outcome string
		Clicks  int
		Text    string
	}
	require.NoError(t, runTab(ctx,
		tabStep(chromedp.MouseClickXY(40, 25)),
		tabStep(chromedp.MouseClickXY(40, 65)),
		tabStep(chromedp.KeyEvent("a")),
		evaluateScript(`({Outcome: (`+expression+`).name, Clicks: window.clicks || 0, Text: document.querySelector('#text').value})`, &probe),
	))
	assert.Equal(t, "pending", probe.Outcome, "the page must receive input while the passkey request is pending")
	assert.Equal(t, 1, probe.Clicks, "Chrome acknowledged the click, but the page did not receive it")
	assert.Equal(t, "a", probe.Text, "Chrome acknowledged typing, but the page did not receive it")

	var outcome struct {
		Name    string
		Elapsed float64
	}
	require.Eventually(t, func() bool {
		return runTab(ctx, evaluateScript(expression, &outcome)) == nil && outcome.Name != "pending"
	}, passkeySiteTimeout+2*time.Second, 50*time.Millisecond, "request remained pending after the site's timeout")
	require.Equal(t, "NotAllowedError", outcome.Name)
	// The test page asks for a short timeout; reject immediate errors such as
	// a permission-policy denial or a request made on an unfocused document.
	require.GreaterOrEqual(t, outcome.Elapsed, float64(passkeySiteTimeout.Milliseconds())-100)
	t.Logf("page got click=%d, text=%q; WebAuthn returned %s after %.0f ms", probe.Clicks, probe.Text, outcome.Name, outcome.Elapsed)
}

func TestBrowserPasskeyPromptImmediatePopupRecoversOnReload(t *testing.T) {
	for _, method := range []string{"panel", "agent"} {
		t.Run(method, func(t *testing.T) {
			site := newPasskeyTestSite(t)
			mgr, _ := newPasskeyTestManager(t, site+"/opener-immediate")
			popup, start := openPasskeyPopupBeforeAdoption(t, mgr)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var original float64
			var before, after passkeyPopupState
			require.NoError(t, runTab(popup,
				evaluateScript(`performance.timeOrigin`, &original),
				evaluateScript(passkeyPopupProbe, &before),
				tabStep(chromedp.MouseClickXY(40, 25)),
				evaluateScript(passkeyPopupProbe, &after)))
			require.Zero(t, before.Clicks, "the recovery probe must send the first click")
			if start.linuxHeadless160(mgr) && after.Clicks == 1 &&
				(start.Name == "pending" && before.Name == "pending" && after.Name == "pending" ||
					start.endedBeforeTimeout() && before.endedBeforeTimeout() && after.endedBeforeTimeout()) {
				t.Skipf("condition not reached on Linux headless Chrome 160: popup request did not block the first click (state=%s, page clicks=%d)", after.Name, after.Clicks)
			}
			require.Equal(t, "pending", before.Name, "precondition: the request must still be open when the click is sent")
			require.Equal(t, "pending", after.Name, "precondition: the click must not end the request")
			require.Zero(t, after.Clicks, "precondition: the popup's first passkey request must have swallowed a click")

			if method == "panel" {
				live := mgr.Live()
				require.NoError(t, live.AttachContext(ctx, testSessionID, "passkey-reload-viewer", nil, nil))
				defer live.Detach(testSessionID, "passkey-reload-viewer")
				require.NoError(t, live.InputContext(ctx, testSessionID, "passkey-reload-viewer", LiveInput{Kind: "reload"}))
			} else {
				navigate := &NavigateTool{res: newFixedResolver(mgr)}
				result := navigate.Execute(ctx, map[string]any{"url": site + "/immediate"})
				require.False(t, result.IsError, "agent reload failed: %s", result.ForLLM)
			}
			require.Eventually(t, func() bool {
				var current float64
				return runTab(popup, evaluateScript(`document.readyState === 'complete' ? performance.timeOrigin : 0`, &current)) == nil && current > original
			}, 3*time.Second, 20*time.Millisecond, "reload did not produce a new document in the popup")
			assertPasskeyKeepsPageUsable(t, popup, `outcome`)
		})
	}
}

type passkeyPopupState struct {
	Name      string  `json:"name"`
	Elapsed   float64 `json:"elapsed"`
	Clicks    int     `json:"clicks"`
	UserAgent string  `json:"userAgent"`
}

const passkeyPopupProbe = `({name: outcome.name, elapsed: outcome.elapsed, clicks: window.clicks || 0, userAgent: navigator.userAgent})`

func (p passkeyPopupState) linuxHeadless160(mgr *BrowserManager) bool {
	return runtime.GOOS == "linux" && mgr.cfg.Headless && strings.Contains(p.UserAgent, "HeadlessChrome/160.")
}

func (p passkeyPopupState) endedBeforeTimeout() bool {
	// Keep the same timeout margin as assertPasskeyKeepsPageUsable. A normal
	// expiry before we could send a click is not proof that no prompt blocked it.
	return p.Name == "NotAllowedError" && p.Elapsed < float64(passkeySiteTimeout.Milliseconds()-100)
}

func openPasskeyPopupBeforeAdoption(t *testing.T, mgr *BrowserManager) (context.Context, passkeyPopupState) {
	t.Helper()
	opener, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	// Keep passive discovery out of this race. Reconciliation will adopt the
	// real popup only after its first script has already submitted the request.
	require.NoError(t, runTab(opener,
		newTabCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: false}),
		tabStep(chromedp.MouseClickXY(35, 16))))
	const openerProbe = `(() => {
		const popup = window.signIn;
		if (!popup || popup.closed || popup.location.pathname !== '/immediate' || popup.document.readyState !== 'complete' || !popup.document.querySelector('#click')) return {};
		return popup.eval('` + passkeyPopupProbe + `');
	})()`
	var start passkeyPopupState
	require.Eventually(t, func() bool {
		var observed passkeyPopupState
		if runTab(opener, evaluateScript(openerProbe, &observed)) != nil || observed.Name == "" || observed.Name == "idle" {
			return false
		}
		start = observed
		return true
	}, 4*time.Second, 20*time.Millisecond, "popup did not ask for a passkey before adoption")
	if !start.linuxHeadless160(mgr) || !start.endedBeforeTimeout() {
		require.Equal(t, "pending", start.Name, "precondition: the popup request must be pending before adoption")
	}
	tabs, _, err := mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	require.Len(t, tabs, 1, "the popup's first request must precede adoption")
	adoption, err := mgr.ReconcileTabs(testSessionID)
	require.NoError(t, err)
	require.True(t, adoption.Adopted, "reconciliation did not adopt the popup")
	popup, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	return popup, start
}

// Hold the page load open until the first script's passkey request settles.
// Otherwise a command sent after Navigate can still race ahead of Chrome's
// prompt, giving a false pass for the before-first-script requirement.
func TestBrowserPasskeyPromptConfiguredBeforeFirstPageLoad(t *testing.T) {
	settled := make(chan string, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hold-load":
			select {
			case <-release:
			case <-r.Context().Done():
			}
		case "/settled":
			settled <- r.URL.Query().Get("name")
			close(release)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, `<!doctype html><script>%s
askForPasskey().then(() => fetch('/settled?name=' + outcome.name));</script>
<img src="/hold-load">`, fmt.Sprintf(passkeyRequestScript, passkeySiteTimeout.Milliseconds()))
		}
	}))
	t.Cleanup(server.Close)
	mgr, _ := newPasskeyTestManager(t, strings.Replace(server.URL, "127.0.0.1", "localhost", 1))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, err := mgr.SessionContext(ctx, testSessionID)
	require.NoError(t, err, "initial navigation waited for a passkey request that did not settle")
	select {
	case name := <-settled:
		require.Equal(t, "NotAllowedError", name)
	default:
		t.Fatal("tab opened without the page's first passkey request settling")
	}
}

func TestBrowserPasskeyPromptExternalChromeIsUnchanged(t *testing.T) {
	skipBrowserInCI(t)
	profile := t.TempDir()
	chrome, stop := context.WithCancel(t.Context())
	cmd := exec.CommandContext(chrome, requireBrowserOrFail(t), "--headless=new", "--no-sandbox",
		"--no-first-run", "--no-default-browser-check", "--remote-debugging-port=0", "--user-data-dir="+profile, BlankPageURL)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop()
		_ = cmd.Wait() // The fixture ends by canceling the Chrome process.
	})
	var endpoint string
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
		port, path, ok := strings.Cut(strings.TrimSpace(string(data)), "\n")
		if err != nil || !ok || path == "" {
			return false
		}
		endpoint = "ws://127.0.0.1:" + port + path
		return true
	}, 15*time.Second, 50*time.Millisecond, "external Chrome did not publish its debugger endpoint")

	var enables, navigations atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream, response, err := websocket.DefaultDialer.DialContext(r.Context(), endpoint, nil)
		if err != nil {
			if response != nil {
				_ = response.Body.Close()
			}
			http.Error(w, "could not reach test Chrome: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer upstream.Close()
		upgrader := websocket.Upgrader{}
		client, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return // Upgrade sends the HTTP error itself.
		}
		defer client.Close()
		go func() {
			defer client.Close()
			relayPasskeyTestCDP(client, upstream, nil)
		}()
		relayPasskeyTestCDP(upstream, client, func(method string) {
			switch method {
			case "WebAuthn.enable":
				enables.Add(1)
			case "Page.navigate":
				navigations.Add(1)
			}
		})
	}))
	t.Cleanup(proxy.Close)
	mgr, err := NewBrowserManager(BrowserConfig{
		CDPURL: "ws" + strings.TrimPrefix(proxy.URL, "http"), StartPageURL: BlankPageURL,
	}, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	tab, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	var title string
	require.NoError(t, runTab(tab, tabStep(chromedp.Navigate("data:text/html,<title>external Chrome</title>")), tabRead(chromedp.Title(), &title)))
	require.Equal(t, "external Chrome", title)
	require.Positive(t, navigations.Load(), "observer must see Chrome's real navigation command")
	require.Zero(t, enables.Load(), "Omnipus must not configure WebAuthn on external Chrome")
}

func relayPasskeyTestCDP(to, from *websocket.Conn, observe func(string)) {
	for {
		kind, message, err := from.ReadMessage()
		if err != nil {
			return // The connection has closed.
		}
		if observe != nil {
			var command struct {
				Method string `json:"method"`
			}
			if json.Unmarshal(message, &command) == nil {
				observe(command.Method)
			}
		}
		if err := to.WriteMessage(kind, message); err != nil {
			return // The connection has closed.
		}
	}
}
