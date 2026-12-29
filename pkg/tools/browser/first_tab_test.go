package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
)

// wireChrome answers the browser protocol like a Chrome that is already running,
// and keeps the names of the commands it got.
func wireChrome(t *testing.T) (root context.Context, sent func(method string) int) {
	t.Helper()
	var mu sync.Mutex
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for tabs := 0; ; {
			var command struct {
				ID      int64           `json:"id"`
				Method  string          `json:"method"`
				Session string          `json:"sessionId"`
				Params  json.RawMessage `json:"params"`
			}
			if conn.ReadJSON(&command) != nil {
				return
			}
			mu.Lock()
			methods = append(methods, command.Method)
			mu.Unlock()
			result := map[string]any{}
			switch command.Method {
			case "Target.createTarget":
				tabs++
				result["targetId"] = "page-" + strconv.Itoa(tabs)
			case "Target.attachToTarget":
				result["sessionId"] = "session-" + strconv.Itoa(tabs)
			case "Runtime.evaluate":
				result["result"] = map[string]any{"type": "string", "value": "", "className": "Window"}
			case "Page.getFrameTree":
				result["frameTree"] = map[string]any{"frame": map[string]any{"id": "frame", "url": BlankPageURL}}
			case "Page.addScriptToEvaluateOnNewDocument":
				result["identifier"] = "1"
			case "DOM.getDocument":
				result["root"] = map[string]any{"nodeId": 1, "nodeType": 9, "nodeName": "#document", "localName": "", "nodeValue": ""}
			}
			answer := map[string]any{"id": command.ID, "result": result}
			if command.Session != "" {
				answer["sessionId"] = command.Session
			}
			if conn.WriteJSON(answer) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	alloc, stop := newRemoteBrowserContext(context.Background(), "ws"+strings.TrimPrefix(server.URL, "http")+"/devtools/browser/fixture")
	t.Cleanup(stop)
	root, cancel := chromedp.NewContext(alloc)
	t.Cleanup(cancel)
	require.NoError(t, chromedp.ListenBrowser(root, func(any) {}), "connect to the browser")
	return root, func(method string) int {
		mu.Lock()
		defer mu.Unlock()
		return len(slices.DeleteFunc(slices.Clone(methods), func(m string) bool { return m != method }))
	}
}

// Every page that Chrome opens starts a process of its own, so a tab nobody asked
// for makes the first call of an agent slower. Opening the first tab must create
// one tab, and the second one more.
func TestFirstTabOpensOneTabInChrome(t *testing.T) {
	for _, sid := range []string{testSessionID, sessionKey(testKey, mustTurnOwner(t, "turn-1"))} {
		root, sent := wireChrome(t)
		m, err := NewBrowserManager(BrowserConfig{Enabled: true, Headless: true, PageTimeout: 5 * time.Second, ProfileDir: t.TempDir()},
			security.NewSSRFChecker(nil))
		require.NoError(t, err)
		m.mu.Lock()
		m.allocCtx, m.allocCancel, m.started = root, func() {}, true //nolint:fatcontext // Every round has a browser and a context of its own.
		m.mu.Unlock()
		t.Cleanup(m.Shutdown)

		_, err = m.OpenTurnTab(context.Background(), sid)
		require.NoError(t, err)
		require.Equal(t, 1, sent("Target.createTarget"), "%s: the first tab", sid)
		_, err = m.OpenTurnTab(context.Background(), sid)
		require.NoError(t, err)
		require.Equal(t, 2, sent("Target.createTarget"), "%s: with the second tab", sid)
		require.Len(t, m.sessions[sid].tabs, 2)
	}
}

func mustTurnOwner(t *testing.T, turn string) TabOwner {
	t.Helper()
	owner, err := TabOwnerTurn(turn)
	require.NoError(t, err)
	return owner
}

// Chrome for Testing's own list of experiments made the first tab take seconds.
func TestManagedChrome_StartsWithoutTheTestExperiments(t *testing.T) {
	for name, headless := range map[string]bool{"with a window": false, "without a window": true} {
		t.Run(name, func(t *testing.T) {
			args := managedExecAllocatorOpts(BrowserConfig{Headless: headless, ExtensionID: "id"}, "151").Args
			require.Contains(t, args, "--disable-field-trial-config")
		})
	}
}
