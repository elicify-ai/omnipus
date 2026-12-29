package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewPage_MiddleStepShortensLongReceiptAddressWithoutBreakingJSON(t *testing.T) {
	const title = "Order receipt"
	const receiptText = "The kitchen has the order."
	const addressLimit = 1_000 // The spec counts the address as written in the result.
	// A long, ordinary address makes the step too long without looking like encoded data.
	path := "/receipt/" + strings.Repeat("north-wing-4/", 250) + "order"
	posted := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /form", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><title>Order form</title><p id="intro">Ready to send</p>
<form method="post" action="%s"><button id="send" type="submit">Send</button></form>`, path)
	})
	mux.HandleFunc("POST /receipt/", func(w http.ResponseWriter, r *http.Request) {
		select {
		case posted <- r.URL.RequestURI():
		default:
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><title>%s</title><p id="receipt">%s</p>`, title, receiptText)
	})
	pages := httptest.NewServer(mux)
	t.Cleanup(pages.Close)
	fullAddress := pages.URL + path
	require.Greater(t, len(fullAddress), addressLimit, "the actual address exceeds the spec's limit")

	e := step52Start(t)
	e.w.allow(t, "browser_steps")
	offerToolLevels(e.w.al.GetConfig(), "browser_steps", "browser_navigate", "browser_click", "browser_get_text")
	sid := e.w.chatSession(t)
	hintScript(e.w, sid,
		hintOpen("form", pages.URL+"/form"),
		autoToolCall("steps", "browser_steps", parityS022StepsJSON(
			stepJSON("browser_get_text", `{"selector":"#intro"}`),
			stepJSON("browser_click", `{"selector":"#send"}`),
			stepJSON("browser_get_text", `{"selector":"#receipt"}`),
		)))
	parityFireDispatchChatTurn(t, e.w.al, sid, "Send the form and read the receipt.")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)

	select {
	case received := <-posted:
		require.Equal(t, path, received, "the server received the full, unshortened address")
	default:
		t.Fatal("the server did not receive the order")
	}
	text := e.w.provider.resultForCall(sid, "steps")
	require.Contains(t, text, "browser_steps: 3 of 3 steps are done.")
	before, rest, ok := strings.Cut(text, "\n2. browser_click: done\n")
	require.True(t, ok, "the sending step completed: %s", text)
	middle, after, ok := strings.Cut(rest, "\n3. browser_get_text: done\n")
	require.True(t, ok, "the last step ran separately: %s", text)
	require.Contains(t, before, "Ready to send")
	require.Contains(t, after, receiptText)
	require.NotContains(t, before+after, `"new_page"`, "only the sending step owns the receipt")
	body := strings.TrimSpace(middle)
	if wrapped, marked := strings.CutPrefix(body, "[UNTRUSTED_CONTENT]\n"); marked {
		body, ok = strings.CutSuffix(wrapped, "\n[/UNTRUSTED_CONTENT]")
		require.True(t, ok, "the text from the page has a closing marker")
	}
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &got), "the middle step is one complete JSON object")
	require.Equal(t, true, got["success"], "the complete result still says the click succeeded")
	receipt, ok := got["new_page"].(map[string]any)
	require.True(t, ok, "the middle step contains a complete receipt object")
	require.Len(t, receipt, 2, "the receipt has an address and a title")
	require.Equal(t, title, receipt["title"], "the short title is unchanged")
	address, ok := receipt["url"].(string)
	require.True(t, ok, "the receipt has a written address")
	prefix, shortened := strings.CutSuffix(address, "...")
	require.True(t, shortened, "the shortened address ends in three dots")
	require.True(t, strings.HasPrefix(prefix, pages.URL+"/receipt/"), "the shortened address still identifies the receipt")
	require.True(t, strings.HasPrefix(fullAddress, prefix), "shortening preserves the original address prefix")
	require.LessOrEqual(t, len(address), addressLimit, "the shortened address fits the spec's limit")
}
