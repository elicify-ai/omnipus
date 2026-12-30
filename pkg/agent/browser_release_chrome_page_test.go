package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestChromePageKeepsAgentRightButtonWhenViewerReleasesLeft(t *testing.T) {
	chromeURL := startReleasePageChrome2334(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	url, pressedRight, resume := rightPressReplyRelay2334(t, chromeURL, ctx)
	cfg, err := browser.DefaultConfig()
	require.NoError(t, err)
	cfg.Enabled, cfg.Headless = true, true
	cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
	cfg.StartPageURL, cfg.CDPURL = "about:blank", url
	mgr, err := browser.NewBrowserManager(cfg, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	const ownerID, viewerID = "shared-release-page", "viewer"
	key, err := browser.ParseBrowsingKeyString("ws:release-page")
	require.NoError(t, err)
	owner, err := browser.TabOwnerSession(ownerID)
	require.NoError(t, err)
	mgr.AttachPool(nil, key)
	tabSet := key.String() + "/" + owner.String()
	live := mgr.Live()
	require.NoError(t, live.AttachContext(ctx, tabSet, viewerID, nil, nil))
	defer live.Detach(tabSet, viewerID)
	defer resume()
	page, err := mgr.SessionContext(ctx, tabSet)
	require.NoError(t, err)
	installed, err := chromedp.Run(page, chromedp.Evaluate[bool](`(() => {
		document.body.innerHTML = '<button id="press-target" style="position:fixed;left:20px;top:20px;width:40px;height:40px">Press</button>';
		window.releaseEvents = [];
		for (const kind of ['mousedown', 'mouseup', 'pointerup']) {
			document.addEventListener(kind, e => releaseEvents.push({kind, button:e.button, buttons:e.buttons}), true);
		}
		document.addEventListener('contextmenu', e => e.preventDefault(), true);
		return true;
	})()`))
	require.NoError(t, err)
	require.True(t, installed)

	registry := tools.NewToolRegistry()
	require.NoError(t, browser.RegisterTools(registry, releasePageManager2334{mgr, key, owner}, false, t.TempDir(), false))
	click, found := registry.Get("browser_click")
	require.True(t, found)
	toolCtx := tools.WithAgentID(tools.WithTurnID(tools.WithTranscriptSessionID(ctx, ownerID), "release-click-turn"), "release-agent")
	result := make(chan *tools.ToolResult, 1)
	go func() {
		result <- click.Execute(toolCtx, map[string]any{"selector": "#press-target", "button": "right"})
	}()
	select {
	case <-pressedRight:
	case early := <-result:
		t.Fatalf("the real click tool returned without holding its right press: %s", early.ForLLM)
	case <-ctx.Done():
		t.Fatal("Chrome did not acknowledge the real tool's right press")
	}

	type domInput struct {
		Kind    string `json:"kind"`
		Button  int    `json:"button"`
		Buttons int    `json:"buttons"`
	}
	record := func() []domInput {
		t.Helper()
		events, readErr := chromedp.Run(page, chromedp.Evaluate[[]domInput](`window.releaseEvents`))
		require.NoError(t, readErr)
		return events
	}
	const left, right = 1, 2
	require.Equal(t, []domInput{{"mousedown", 2, right}}, record(), "Chrome must register the agent's real press first")
	tabs, active, err := mgr.ListTabs(tabSet)
	require.NoError(t, err)
	require.GreaterOrEqual(t, active, 0)
	require.Less(t, active, len(tabs))
	require.NoError(t, live.InputContext(ctx, tabSet, viewerID, browser.LiveInput{
		Kind: "mouse_down", TabID: tabs[active].ID, X: 40, Y: 40, HasXY: true, Button: "left",
	}))
	pressed := make([]domInput, 2, 5)
	pressed[0], pressed[1] = domInput{"mousedown", 2, right}, domInput{"mousedown", 0, left | right}
	require.Equal(t, pressed, record(), "Chrome must observe both actual holds")
	require.NoError(t, live.ReleaseViewerInputContext(ctx, tabSet, viewerID))
	afterViewer := record()
	t.Logf("page after viewer release, before agent release: %+v", afterViewer)
	resume()
	select {
	case completed := <-result:
		require.False(t, completed.IsError, "finish the real tool click: %s", completed.ForLLM)
	case <-ctx.Done():
		t.Fatal("the tool did not finish its right click after the press reply arrived")
	}
	afterAgent := record()
	t.Logf("page after agent release: %+v", afterAgent)
	wantViewer := append(pressed, domInput{"mouseup", 0, right})
	require.Equal(t, wantViewer, afterViewer, "viewer release must send a left mouseup with right still down, and no last-button pointerup")
	require.Equal(t, append(wantViewer, domInput{"pointerup", 2, 0}, domInput{"mouseup", 2, 0}), afterAgent,
		"only the agent's final release should end the combined hold")
}

type releasePageManager2334 struct {
	mgr   *browser.BrowserManager
	key   browser.BrowsingKey
	owner browser.TabOwner
}

func (r releasePageManager2334) ManagerFor(context.Context) (*browser.BrowserManager, browser.BrowsingKey, browser.TabOwner, error) {
	return r.mgr, r.key, r.owner, nil
}

func startReleasePageChrome2334(t *testing.T) string {
	t.Helper()
	profile := t.TempDir()
	// Chrome's child processes can still write here for a moment after Chrome
	// itself is gone. Cleanups run in reverse order, so this one runs once
	// Chrome was told to stop and before the test deletes its folder.
	t.Cleanup(func() {
		require.Eventually(t, func() bool { return os.RemoveAll(profile) == nil },
			10*time.Second, 50*time.Millisecond, "Chrome must stop writing to its profile")
	})
	const chromeStartLimit = 60 * time.Second
	opts := append([]chromedp.ExecAllocatorOption(nil), chromedp.DefaultExecAllocatorOptions[:]...)
	// With the WebSocket dialer, the allocator picks a free debugging port.
	opts = append(opts, remote.WebSocket, chromedp.NoSandbox, chromedp.ExecPath(parityS022ChromePath(t)),
		chromedp.UserDataDir(profile), chromedp.WSURLReadTimeout(chromeStartLimit))
	allocator, stopAllocator := chromedp.NewExecAllocator(context.Background(), opts...)
	t.Cleanup(stopAllocator)
	boot, stopBoot := chromedp.NewContext(allocator)
	t.Cleanup(stopBoot)
	// A deadline on the first Run's context would also stop the Chrome it starts.
	// Bound the wait for readiness, leaving the browser alive until test cleanup.
	startup := time.NewTimer(chromeStartLimit)
	defer startup.Stop()
	ready := make(chan error, 1)
	go func() {
		_, err := chromedp.Run(boot, chromedp.Evaluate[bool](`true`))
		ready <- err
	}()
	select {
	case err := <-ready:
		require.NoError(t, err, "start Chrome")
	case <-startup.C:
		t.Fatalf("Chrome did not start within %s", chromeStartLimit)
	}
	data, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, lines, 2)
	require.True(t, strings.HasPrefix(lines[1], "/devtools/browser/"))
	return "ws://127.0.0.1:" + lines[0] + lines[1]
}

// The relay forwards the real press to Chrome before parking its response. Other
// commands and replies continue to flow so the viewer can act on the same tab.
func rightPressReplyRelay2334(t *testing.T, chromeURL string, ctx context.Context) (string, <-chan struct{}, func()) {
	t.Helper()
	observed, resume := make(chan struct{}), make(chan struct{})
	var observedOnce, resumeOnce sync.Once
	unpark := func() { resumeOnce.Do(func() { close(resume) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up, resp, err := websocket.DefaultDialer.DialContext(ctx, chromeURL, nil)
		if err != nil {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			http.Error(w, "Chrome debugging connection is unavailable", http.StatusBadGateway)
			return
		}
		defer up.Close()
		down, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer down.Close()
		type message struct {
			ID     int64  `json:"id"`
			Method string `json:"method"`
			Params struct {
				Type   string `json:"type"`
				Button string `json:"button"`
			} `json:"params"`
		}
		var rightPress atomic.Int64
		go func() {
			defer up.Close()
			for {
				kind, data, err := down.ReadMessage()
				if err != nil {
					return
				}
				var m message
				if json.Unmarshal(data, &m) == nil && m.Method == "Input.dispatchMouseEvent" && m.Params.Type == "mousePressed" && m.Params.Button == "right" {
					rightPress.CompareAndSwap(0, m.ID)
				}
				if up.WriteMessage(kind, data) != nil {
					return
				}
			}
		}()
		var writer sync.Mutex
		write := func(kind int, data []byte) error {
			writer.Lock()
			defer writer.Unlock()
			return down.WriteMessage(kind, data)
		}
		for {
			kind, data, err := up.ReadMessage()
			if err != nil {
				return
			}
			var m message
			if json.Unmarshal(data, &m) == nil && m.ID > 0 && m.ID == rightPress.Load() {
				observedOnce.Do(func() { close(observed) })
				go func() {
					select {
					case <-resume:
						_ = write(kind, data)
					case <-ctx.Done():
					}
				}()
				continue
			}
			if write(kind, data) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(unpark)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/release-page", observed, unpark
}
