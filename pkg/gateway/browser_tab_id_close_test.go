package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

const tabIDCloseChat = "shared-tab-id-close"

func TestBrowserTabIDClose_TwoViewersCloseDifferentPagesFromSavedLists(t *testing.T) {
	f := newTabIDCloseFixture(t)
	sendPanelTabActionByID(t, f.first, "close", f.firstList[f.a])
	require.Equal(t, map[string]string{f.b: f.firstList[f.b], f.c: f.firstList[f.c]},
		readTabIDCloseList(t, f.first, 2), "closing A must leave both B and C")

	// Do not consume the refreshed list on the second connection. B has moved
	// into A's old position, but the second viewer still holds B's original ID.
	sendPanelTabActionByID(t, f.second, "close", f.secondList[f.b])
	want := map[string]string{f.c: f.firstList[f.c]}
	require.Equal(t, want, readTabIDCloseList(t, f.second, 1), "the second viewer must see only page C")
	require.Equal(t, want, readTabIDCloseList(t, f.first, 1), "both viewers must agree on the surviving page")
	require.ElementsMatch(t, append(f.otherTargets, f.c), f.chrome.pages(), "only C must remain among the viewers' browser targets")
}

func TestBrowserTabIDClose_AlreadyGoneIsRefusedWithoutClosingAnotherPage(t *testing.T) {
	f := newTabIDCloseFixture(t)
	sendPanelTabActionByID(t, f.first, "close", f.firstList[f.b])
	want := map[string]string{f.a: f.firstList[f.a], f.c: f.firstList[f.c]}
	require.Equal(t, want, readTabIDCloseList(t, f.first, 2), "B must be gone before the second close")

	sendPanelTabActionByID(t, f.second, "close", f.secondList[f.b])
	status := readBrowserStatusFrame(t, f.second, 5*time.Second)
	require.Equal(t, "error", status.State, "the viewer who tried the stale ID must receive a refusal")
	require.Equal(t, tabIDCloseChat, status.SessionID)
	require.Regexp(t, `(?i)\btab\b`, status.Message, "the refusal must identify the tab as the problem")
	require.Regexp(t, `(?i)\b(already (gone|closed)|was closed|no longer (open|exists)|not (found|open)|unknown tab|no such tab|does not exist)\b`, status.Message,
		"tell the viewer the requested tab is gone, not just that close failed")

	// A newly attached panel reads current state, not an update buffered before
	// the refused command. Confirm the Chrome-side targets agree as well.
	_, fresh := attachTabIDCloseViewer(t, f.server, f.agentID, f.firstToken, 2)
	require.Equal(t, want, fresh, "a refused close must leave both other pages open")
	require.ElementsMatch(t, append(f.otherTargets, f.a, f.c), f.chrome.pages(), "the refused close must not change any browser target")
}

type tabIDCloseFixture struct {
	first, second         *websocket.Conn
	firstList, secondList map[string]string
	a, b, c               string
	server                *httptest.Server
	agentID, firstToken   string
	otherTargets          []string
	chrome                *tabIDCloseChrome
}

func newTabIDCloseFixture(t *testing.T) tabIDCloseFixture {
	t.Helper()
	endpoint, chrome := newTabIDCloseCDP(t)
	firstToken := "omnipus_" + strings.Repeat("1", 64)
	secondToken := "omnipus_" + strings.Repeat("2", 64)
	h, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
		for i, token := range []string{firstToken, secondToken} {
			hash, err := bcrypt.GenerateFromPassword([]byte(token), bcrypt.MinCost)
			require.NoError(t, err)
			cfg.Gateway.Users = append(cfg.Gateway.Users, config.UserConfig{
				Username: fmt.Sprintf("fixture-person-%d", i),
				Tokens:   []config.TokenEntry{{Hash: config.BcryptHash(hash)}},
			})
		}
	})
	t.Cleanup(h.Wait)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	agentID := primaryChatAgent(al.GetRegistry()).ID
	first, one := attachTabIDCloseViewer(t, srv, agentID, firstToken, 1)
	second, secondOne := attachTabIDCloseViewer(t, srv, agentID, secondToken, 1)
	require.Equal(t, one, secondOne)
	sendPanelTabActionByID(t, first, "open", "")
	two := readTabIDCloseList(t, first, 2)
	require.Equal(t, two, readTabIDCloseList(t, second, 2))
	sendPanelTabActionByID(t, first, "open", "")
	firstList := readTabIDCloseList(t, first, 3)
	secondList := readTabIDCloseList(t, second, 3)
	require.Equal(t, firstList, secondList, "both viewers must have the same IDs for the same three pages")
	var otherTargets []string
	for _, page := range chrome.pages() {
		if _, listed := firstList[page]; !listed {
			otherTargets = append(otherTargets, page) // e.g. the remote connection's bootstrap target
		}
	}
	return tabIDCloseFixture{
		first: first, second: second, firstList: firstList, secondList: secondList,
		a: newlyListedPage(t, nil, one), b: newlyListedPage(t, one, two), c: newlyListedPage(t, two, firstList),
		server: srv, agentID: agentID, firstToken: firstToken, chrome: chrome, otherTargets: otherTargets,
	}
}

func newlyListedPage(t *testing.T, before, after map[string]string) string {
	t.Helper()
	for page, id := range before {
		require.Equal(t, id, after[page], "opening a tab must preserve the identity of existing page %s", page)
	}
	var added []string
	for page := range after {
		if _, present := before[page]; !present {
			added = append(added, page)
		}
	}
	require.Len(t, added, 1, "exactly one distinctly identifiable page must appear")
	return added[0]
}

func sendPanelTabActionByID(t *testing.T, conn *websocket.Conn, action, id string) {
	t.Helper()
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, marshalTabActionFrame(t, action, id)))
}

func attachTabIDCloseViewer(t *testing.T, srv *httptest.Server, agentID, token string, count int) (*websocket.Conn, map[string]string) {
	t.Helper()
	conn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = conn.Close() })
	writeBrowserAuthFrame(t, conn, token)
	require.NoError(t, conn.WriteJSON(generated.BrowserAttachFrame{Type: "browser_attach", AgentId: agentID, SessionId: tabIDCloseChat}))
	return conn, readTabIDCloseFrames(t, conn, count, true)
}

func readTabIDCloseList(t *testing.T, conn *websocket.Conn, count int) map[string]string {
	t.Helper()
	return readTabIDCloseFrames(t, conn, count, false)
}

func readTabIDCloseFrames(t *testing.T, conn *websocket.Conn, count int, attaching bool) map[string]string {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	var pages map[string]string
	for attaching || pages == nil {
		_, raw, err := conn.ReadMessage()
		require.NoError(t, err, "waiting for %d tabs", count)
		var status generated.BrowserStatusFrame
		require.NoError(t, json.Unmarshal(raw, &status))
		if status.Type == "error" || (status.Type == "browser_status" && status.State == "error") {
			t.Fatalf("expected a tab update, got refusal: %s", raw)
		}
		if status.Type == "browser_status" && status.State == "attached" {
			require.NotNil(t, status.SessionId)
			require.Equal(t, tabIDCloseChat, *status.SessionId)
			attaching = false
		}
		if status.Type != "browser_tabs" {
			continue
		}
		var list generated.BrowserTabsFrame
		require.NoError(t, json.Unmarshal(raw, &list))
		require.NotNil(t, list.SessionId)
		require.Equal(t, tabIDCloseChat, *list.SessionId)
		if len(list.Tabs) != count {
			continue // a previously queued snapshot can precede this command's update
		}
		byPage := make(map[string]string, count)
		ids := make(map[string]bool, count)
		for _, tab := range list.Tabs {
			require.NotNil(t, tab.Url, "every fixture target must have a page URL")
			page := *tab.Url
			require.NotEmpty(t, page, "the fake Chrome target must report its fixture URL")
			require.NotContains(t, byPage, page, "fixture page identities must be distinct")
			id := requirePanelTabID(t, tab)
			require.False(t, ids[id], "different pages must not share tab ID %q", id)
			ids[id], byPage[page] = true, id
		}
		pages = byPage
	}
	return pages
}

// Only the browser process is simulated. A distinct fixture page is bound to
// each target, and only a real Target.closeTarget command can remove it.
type tabIDCloseChrome struct {
	mu         sync.Mutex
	targets    map[string]string
	nextTarget int
}

func (c *tabIDCloseChrome) pages() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	open := make([]string, 0, len(c.targets))
	for _, page := range c.targets {
		open = append(open, page)
	}
	return open
}

func newTabIDCloseCDP(t *testing.T) (string, *tabIDCloseChrome) {
	t.Helper()
	return startTabIDCloseCDP(t, nil)
}

const auditPreviousHistoryEntry = int64(11)

func startTabIDCloseCDP(t *testing.T, historyBack func(int64)) (string, *tabIDCloseChrome) {
	t.Helper()
	chrome := &tabIDCloseChrome{targets: make(map[string]string)}
	var connsMu sync.Mutex
	var conns []*websocket.Conn
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		connsMu.Lock()
		conns = append(conns, conn)
		connsMu.Unlock()
		serveTabIDCloseCDP(conn, chrome, historyBack)
	}))
	t.Cleanup(func() {
		connsMu.Lock()
		for _, conn := range conns {
			_ = conn.Close()
		}
		connsMu.Unlock()
		server.Close()
	})
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/tab-close-fixture", chrome
}

func serveTabIDCloseCDP(conn *websocket.Conn, chrome *tabIDCloseChrome, historyBack func(int64)) {
	sessions := make(map[string]string)
	for {
		var cmd struct {
			ID      int64  `json:"id"`
			Method  string `json:"method"`
			Session string `json:"sessionId"`
			Params  struct {
				TargetID   string `json:"targetId"`
				Expression string `json:"expression"`
				EntryID    int64  `json:"entryId"`
			} `json:"params"`
		}
		if err := conn.ReadJSON(&cmd); err != nil {
			return
		}
		result := map[string]any{}
		chrome.mu.Lock()
		target := cmd.Params.TargetID
		if target == "" {
			target = sessions[cmd.Session]
		}
		page := chrome.targets[target]
		switch cmd.Method {
		case "Target.createTarget":
			chrome.nextTarget++
			target = fmt.Sprintf("fixture-target-%d", chrome.nextTarget)
			chrome.targets[target] = fmt.Sprintf("https://tab-fixture.test/page-%d", chrome.nextTarget)
			result["targetId"] = target
		case "Target.attachToTarget":
			id := fmt.Sprintf("fixture-session-%d", len(sessions)+1)
			sessions[id] = target
			result["sessionId"] = id
		case "Target.getTargets":
			result["targetInfos"] = []any{}
		case "Target.getTargetInfo":
			result["targetInfo"] = map[string]any{"targetId": target, "type": "page", "title": page, "url": page, "attached": true}
		case "Target.closeTarget":
			result["success"] = page != ""
			delete(chrome.targets, target)
		case "Page.addScriptToEvaluateOnNewDocument":
			result["identifier"] = "fixture-script"
		case "Page.getNavigationHistory":
			if historyBack != nil {
				result["currentIndex"] = 1
				result["entries"] = []map[string]any{
					{"id": auditPreviousHistoryEntry, "url": page + "/earlier"},
					{"id": auditPreviousHistoryEntry + 1, "url": page},
				}
			}
		case "Page.navigateToHistoryEntry":
			if historyBack != nil {
				historyBack(cmd.Params.EntryID)
			}
		case "Page.getFrameTree":
			result["frameTree"] = map[string]any{"frame": map[string]any{"id": "fixture-frame", "loaderId": "fixture-loader", "url": page, "mimeType": "text/html"}}
		case "DOM.getDocument":
			result["root"] = map[string]any{"nodeId": 1, "backendNodeId": 1, "nodeType": 9, "nodeName": "#document"}
		case "Browser.getWindowForTarget":
			result["windowId"] = 1
			result["bounds"] = map[string]any{"windowState": "normal"}
		case "Runtime.evaluate":
			switch cmd.Params.Expression {
			case "document.title", "document.location.toString()", "document.location.href", "window.location.href":
				result["result"] = map[string]any{"type": "string", "value": page}
			default:
				result["result"] = viewportRuntimeEvaluate(cmd.Params.Expression, func() (int, int, float64) { return 800, 600, 1 })
			}
		}
		chrome.mu.Unlock()
		response := map[string]any{"id": cmd.ID, "result": result}
		if cmd.Session != "" {
			response["sessionId"] = cmd.Session
		}
		if err := conn.WriteJSON(response); err != nil {
			return
		}
	}
}
