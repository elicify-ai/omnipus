package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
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
    outcome.message = error.message;
    outcome.browserRefusal = error instanceof DOMException;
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
let framePointerReady = false;
const frameProbeTrace = [];
function outerReceipt(kind, event) {
  const frame = document.querySelector('iframe');
  const {left, top, width, height} = frame.getBoundingClientRect();
  frameProbeTrace.push({side:'outer', kind, at:performance.timeOrigin+performance.now(),
    target:event?.target.tagName, x:event?.clientX, y:event?.clientY,
    geometry:[left, top, width, height], hit:document.elementFromPoint(44,117)?.tagName});
}
for (const kind of ['pointerdown','pointerup','click']) {
  document.addEventListener(kind, e => { if (e.isTrusted) outerReceipt(kind, e); }, true);
}
addEventListener("message", e => {
  if (e.source !== document.querySelector("iframe").contentWindow) return;
  if (e.data === "passkey-button-pointer-entered") {
    framePointerReady = true;
    outerReceipt('move-received');
  } else if (e.data?.frameProbe) {
    frameProbeTrace.push(e.data.frameProbe);
  } else {
    frameOutcome = e.data;
    frameProbeTrace.push({side:'child', kind:'outcome', at:performance.timeOrigin+performance.now(), ...e.data});
  }
});</script>
<iframe style="position:absolute;top:100px;left:10px;border:0" src="http://%s/frame" allow="publickey-credentials-get"></iframe>%s`,
				strings.Replace(r.Host, "127.0.0.1", "localhost", 1), passkeyInputs)
		case "/frame":
			_, _ = fmt.Fprint(w, `<!doctype html><script>`, script, `</script><button onclick="askForPasskey()">Use passkey</button><script>
const receiptButton = document.querySelector('button');
function childReceipt(kind, e) {
  const {left, top, width, height} = receiptButton.getBoundingClientRect();
  parent.postMessage({frameProbe:{side:'child', kind, at:performance.timeOrigin+performance.now(),
    target:e?.target.tagName, button:e ? receiptButton.contains(e.target) : undefined,
    x:e?.clientX, y:e?.clientY, geometry:[left,top,width,height]}}, '*');
}
for (const kind of ['pointermove','pointerdown','pointerup','click']) {
  document.addEventListener(kind, e => { if (e.isTrusted) childReceipt(kind, e); }, true);
}
childReceipt('script');
requestAnimationFrame(() => childReceipt('first-frame'));
new ResizeObserver(() => childReceipt('button-size')).observe(receiptButton);
receiptButton.addEventListener("pointermove", e => {
  if (e.isTrusted) parent.postMessage("passkey-button-pointer-entered", "*");
});</script>`)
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
		const x, y = 44, 117
		// Target discovery does not guarantee that the remote frame receives input.
		// Wait for a harmless move to reach the button, then click it once.
		mode := os.Getenv("FRAME_RECEIPT_MODE")
		defer func() {
			var trace json.RawMessage
			err := runTab(tab, evaluateScript(`({outcome:frameOutcome, trace:frameProbeTrace})`, &trace))
			if err != nil {
				t.Errorf("FRAME RECEIPT could not read events: %v", err)
			} else {
				t.Logf("FRAME RECEIPT %s", trace)
			}
		}()
		if mode != "agent-early" {
		require.Eventually(t, func() bool {
			var ready bool
			return runTab(tab,
				newTabCommand(input.DispatchMouseEvent, input.DispatchMouseEventParams{
					Type: chromedp.MouseMoved, X: x, Y: y,
				}),
				evaluateScript(`framePointerReady`, &ready),
			) == nil && ready
		}, time.Second, 20*time.Millisecond, "passkey button did not receive a pointer move")
		}
		switch mode {
		case "raw":
			require.NoError(t, runTab(tab, tabStep(chromedp.MouseClickXY(x, y))))
		case "agent-early", "agent-ready":
			tool := &ClickTool{res: newFixedResolver(mgr)}
			result := tool.Execute(t.Context(), map[string]any{"x": x, "y": y})
			t.Logf("FRAME TOOL success=%t result=%s", !result.IsError, result.ForLLM)
			assert.False(t, result.IsError, "browser_click returned an error: %s", result.ForLLM)
		default:
			t.Fatalf("unrecognized diagnostic mode %q", mode)
		}
		var last json.RawMessage
		var phase struct { Name string `json:"name"` }
		var evaluateErr error
		started := assert.Eventually(t, func() bool {
			evaluateErr = runTab(tab, evaluateScript(`frameOutcome`, &last))
			return evaluateErr == nil && json.Unmarshal(last, &phase) == nil && phase.Name == "pending"
		}, time.Second, 20*time.Millisecond, "cross-site frame did not start a WebAuthn request")
		if !started {
			t.Fatalf("FRAME OUTCOME last=%s evalError=%v", last, evaluateErr)
		}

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
			if start.refusedAtOnce() {
				t.Skipf("popup reload not proven here: request refused at once (%s: %s)", start.Name, start.Message)
			}
			require.Equal(t, "pending", start.Name, "precondition: the popup request must be pending before adoption")
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var original float64
			var before, after passkeyPopupObservation
			require.NoError(t, runTab(popup, evaluateScript(`performance.timeOrigin`, &original),
				evaluateScript(passkeyPopupObservationScript, &before)))
			require.Zero(t, before.Clicks, "the recovery probe must send the first click")
			if before.refusedAtOnce() {
				t.Skipf("popup reload not proven here: request refused at once (%s: %s)", before.Name, before.Message)
			}
			require.Equal(t, "pending", before.Name, "precondition: the request must still be open when the click is sent")
			require.NoError(t, runTab(popup, tabStep(chromedp.MouseClickXY(40, 25)),
				evaluateScript(passkeyPopupObservationScript, &after)))
			if after.Clicks == 1 {
				t.Skip("popup reload not proven here: click went through")
			}
			require.Zero(t, after.Clicks, "precondition: the popup's first passkey request must have swallowed a click")
			require.Equal(t, "pending", after.Name, "precondition: a blocked click must leave the request pending")

			if method == "panel" {
				live := mgr.Live()
				_, err := live.AttachContext(ctx, testSessionID, "passkey-reload-viewer", nil, nil, nil)
				require.NoError(t, err)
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

type passkeyPopupObservation struct {
	Name           string  `json:"name"`
	Elapsed        float64 `json:"elapsed"`
	Message        string  `json:"message"`
	BrowserRefusal bool    `json:"browserRefusal"`
	Clicks         int     `json:"clicks"`
}

const passkeyPopupObservationScript = `({name: outcome.name, elapsed: outcome.elapsed, message: outcome.message || "", browserRefusal: outcome.browserRefusal === true, clicks: window.clicks || 0})`

func (s passkeyPopupObservation) refusedAtOnce() bool {
	// Only a browser rejection in the first fraction of a second qualifies.
	// A request that used its five-second budget, or a script error, does not.
	return s.BrowserRefusal && s.Message != "" && s.Elapsed <= float64((250*time.Millisecond).Milliseconds()) &&
		(s.Name == "NotSupportedError" || s.Name == "NotAllowedError")
}

func openPasskeyPopupBeforeAdoption(t *testing.T, mgr *BrowserManager) (context.Context, passkeyPopupObservation) {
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
  if (!popup || popup.closed || popup.location.pathname !== '/immediate' ||
      popup.document.readyState !== 'complete' || !popup.document.querySelector('#click')) return {};
  return popup.eval('` + passkeyPopupObservationScript + `');
})()`
	var start passkeyPopupObservation
	var probeErr error
	require.Eventually(t, func() bool {
		var observed passkeyPopupObservation
		probeErr = runTab(opener, evaluateScript(openerProbe, &observed))
		start = observed
		return probeErr != nil || (start.Name != "" && start.Name != "idle")
	}, 4*time.Second, 20*time.Millisecond, "popup did not ask for a passkey before adoption")
	require.NoError(t, probeErr, "could not observe the popup before adoption")
	tabs, _, err := mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	require.Len(t, tabs, 1, "the page must have asked before adoption")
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
	// testing.T cancels its own context before cleanup, which would kill the
	// browser leader before we could ask Chrome to shut down its children.
	chrome, stop := context.WithCancel(context.Background())
	cmd := exec.CommandContext(chrome, requireBrowserOrFail(t), "--headless=new", "--no-sandbox",
		"--no-first-run", "--no-default-browser-check", "--remote-debugging-port=0", "--user-data-dir="+profile, BlankPageURL)
	// Keep a pipe rather than handing descendants a file descriptor for stderr.
	// Wait then joins both the browser process and the inherited output pipes.
	cmd.Stdout, cmd.Stderr = io.Discard, io.MultiWriter(os.Stderr)
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	var endpoint string
	t.Cleanup(func() { closePasskeyExternalChrome(t, cmd, stop, endpoint) })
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

func closePasskeyExternalChrome(t *testing.T, cmd *exec.Cmd, stop context.CancelFunc, endpoint string) {
	t.Helper()
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stopOnTimeout := context.AfterFunc(ctx, stop)
	defer stopOnTimeout()
	if endpoint == "" {
		stop() // Startup failed before Chrome published an address.
	} else {
		conn, response, err := websocket.DefaultDialer.DialContext(ctx, endpoint, nil)
		if !assert.NoError(t, err, "connect to external Chrome to shut it down") {
			if response != nil {
				assert.NoError(t, response.Body.Close())
			}
			stop()
		} else {
			defer conn.Close()
			deadline, _ := ctx.Deadline()
			if !assert.NoError(t, conn.SetWriteDeadline(deadline)) ||
				!assert.NoError(t, conn.WriteJSON(map[string]any{"id": 1, "method": "Browser.close"}), "shut down external Chrome gracefully") {
				stop()
			}
		}
	}
	require.NoError(t, cmd.Wait(), "wait for external Chrome and its inherited output pipes before cleaning its profile")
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
