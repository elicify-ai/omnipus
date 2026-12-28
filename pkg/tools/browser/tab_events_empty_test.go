package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

// tabThatSends is the tab "page-1" of a browser that is only a stand-in. When it
// gets the command on, it sends events, each a method and its content, and then
// answers.
func tabThatSends(t *testing.T, on string, events [][2]string) context.Context {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var command struct {
				ID      int64  `json:"id"`
				Method  string `json:"method"`
				Session string `json:"sessionId"`
			}
			if conn.ReadJSON(&command) != nil {
				return
			}
			result := `{}`
			switch command.Method {
			case "Target.createTarget":
				result = `{"targetId":"page-1"}`
			case "Target.attachToTarget":
				result = `{"sessionId":"session-1"}`
			case "Runtime.evaluate":
				result = `{"result":{"type":"string","value":"","className":"Window"}}`
			case "Page.getFrameTree":
				result = `{"frameTree":{"frame":{"id":"page-1","url":"about:blank"}}}`
			case "DOM.getDocument":
				result = `{"root":{"nodeId":1,"nodeType":9,"nodeName":"#document","localName":"","nodeValue":""}}`
			case on:
				for _, event := range events {
					if conn.WriteJSON(map[string]any{
						"sessionId": command.Session, "method": event[0], "params": json.RawMessage(event[1]),
					}) != nil {
						return
					}
				}
			}
			answer := map[string]any{"id": command.ID, "result": json.RawMessage(result)}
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
	tab, cancel := chromedp.NewContext(alloc)
	t.Cleanup(cancel)
	_, err := chromedp.Run(tab, chromedp.Evaluate[string]("''"))
	require.NoError(t, err)
	require.Equal(t, "page-1", string(chromedp.FromContext(tab).Target.TargetID))
	return tab
}

// An event without its request or response says nothing. The ones after it count.
func TestWatchRedirectHops_EventsWithoutContent(t *testing.T) {
	const main = `"type":"Document","frameId":"page-1"`
	tab := tabThatSends(t, page.BringToFront.Method, [][2]string{
		{"Network.requestWillBeSent", `{"requestId":"1","loaderId":"empty",` + main + `}`},
		{"Network.requestWillBeSent", `{"requestId":"2","loaderId":"full",` + main + `,"request":{"url":"https://shop.example/"}}`},
		{"Network.responseReceived", `{"requestId":"2","loaderId":"full",` + main + `}`},
		{"Network.responseReceived", `{"requestId":"2","loaderId":"full",` + main + `,"response":{"status":404}}`},
		{"Page.frameNavigated", `{"frame":{"id":"page-1","loaderId":"full","url":"https://shop.example/"}}`},
	})
	r := watchRedirectHops(tab)
	_, err := cdp.Call(tab, chromedp.FromContext(tab).Target, page.BringToFront, cdp.Empty{})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.shown == "full"
	}, 5*time.Second, 10*time.Millisecond, "the last event arrives")
	r.mu.Lock()
	defer r.mu.Unlock()
	require.Equal(t, []string{"https://shop.example/"}, r.seen)
	require.Len(t, r.pages, 1)
	require.Equal(t, pageOnTheWay{first: "https://shop.example/", code: 404}, *r.pages["full"])
}
