package agent

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Round 2a: use a real receipt URL that fits the decoded address allowance,
// but would overflow the middle-step budget if every & expands to \u0026.
func TestNewPage_R2_EscapedAddressKeepsCompleteRecord(t *testing.T) {
	const receiptTitle = "Tea order received"
	const receiptText = "This is the tea receipt"
	receiptPath := "/receipt?order=tea" + strings.Repeat("&x", 399)
	posted := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /form", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<!doctype html><p id="status">Ready</p><form method="post" action="%s"><button id="send">Send</button></form>`, html.EscapeString(receiptPath))
	})
	mux.HandleFunc("POST /receipt", func(w http.ResponseWriter, r *http.Request) {
		select {
		case posted <- r.URL.RequestURI():
		default:
		}
		fmt.Fprintf(w, `<!doctype html><title>%s</title><p id="receipt">%s</p>`, receiptTitle, receiptText)
	})
	pages := httptest.NewServer(mux)
	t.Cleanup(pages.Close)
	address := pages.URL + receiptPath
	require.Less(t, len(address), 1_000, "no address shortening is necessary")
	escaped, err := json.Marshal(address)
	require.NoError(t, err)
	require.Greater(t, len(escaped), 2_000, "HTML escaping alone would overflow the middle-step budget")

	middle, tail := newPageR2MiddleStep(t, pages.URL+"/form", "browser_click", `{"selector":"#send"}`,
		"browser_get_text", `{"selector":"#receipt"}`)
	require.Contains(t, tail, receiptText, "the next step can read the actual receipt")
	select {
	case uri := <-posted:
		require.Equal(t, receiptPath, uri, "Chrome sent the full query, including every separator")
	default:
		t.Fatal("the website never received the form")
	}
	start := strings.IndexByte(middle, '{')
	require.NotEqual(t, -1, start, "the middle step includes a structured result: %s", middle)
	var got struct {
		NewPage map[string]string `json:"new_page"`
	}
	require.NoError(t, json.NewDecoder(strings.NewReader(middle[start:])).Decode(&got),
		"JSON escaping must not cut inside the navigation record: %s", middle)
	require.Equal(t, map[string]string{"url": address, "title": receiptTitle}, got.NewPage)
}

// Round 2b: ordinary Evaluate data can contain a property named new_page.
// Keep it byte-for-byte, even when the ordinary text after it can be cut.
func TestNewPage_R2_EvaluatePreservesNestedPageData(t *testing.T) {
	pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><p id="status">Same document</p>`)
	}))
	t.Cleanup(pages.Close)
	address := pages.URL + "/report"
	const ownRecord = `{"title":"Order data","url":"https://sample.invalid/order","approved":false,"extra":{"count":7,"unit":"cups"}}`
	const prose = "Ordinary notes about the order. "
	const repeats = 160
	js := `({new_page:` + ownRecord + `, notes:` + fmt.Sprintf("%q.repeat(%d)", prose, repeats) + `})`
	lastJS := `document.querySelector('#status').textContent + ' at ' + location.href`
	middle, tail := newPageR2MiddleStep(t, address, "browser_evaluate", fmt.Sprintf(`{"js":%q}`, js),
		"browser_evaluate", fmt.Sprintf(`{"js":%q}`, lastJS))
	require.Contains(t, tail, "Same document at "+address, "no action navigated")
	require.NotEmpty(t, middle, "the model received the evaluation result")
	_, nested, ok := strings.Cut(middle, `"new_page":`)
	require.True(t, ok, "the fixture property reached the model: %s", middle)
	var data json.RawMessage
	dec := json.NewDecoder(strings.NewReader(nested))
	require.NoError(t, dec.Decode(&data), "the early nested data fits before any allowed cut: %s", middle)
	require.Equal(t, ownRecord, string(data), "the valid JSON in the page's own record is retained verbatim")
	require.Contains(t, nested[dec.InputOffset():], strings.Repeat(prose, 3), "ordinary prose following the nested record is still present")
}

func newPageR2MiddleStep(t *testing.T, address, middleTool, middleArgs, tailTool, tailArgs string) (string, string) {
	t.Helper()
	e := step52Start(t)
	e.w.allow(t, "browser_steps", middleTool, tailTool)
	offerToolLevels(e.w.al.GetConfig(), "browser_steps", "browser_navigate", "browser_get_text", middleTool, tailTool)
	sid := e.w.chatSession(t)
	hintScript(e.w, sid, hintOpen("open", address), autoToolCall("steps", "browser_steps", parityS022StepsJSON(
		stepJSON("browser_get_text", `{"selector":"#status"}`),
		stepJSON(middleTool, middleArgs),
		stepJSON(tailTool, tailArgs),
	)))
	parityFireDispatchChatTurn(t, e.w.al, sid, "Do the three browser steps on this page.")
	parityFireWaitTurnSettledAfter(t, e.w.al, sid, 0)
	text := e.w.provider.resultForCall(sid, "steps")
	require.Contains(t, text, "browser_steps: 3 of 3 steps are done.", "all three real steps completed")
	before, rest, ok := strings.Cut(text, "\n2. "+middleTool+": done\n")
	require.True(t, ok, "the middle step emitted its own result: %s", text)
	middle, after, ok := strings.Cut(rest, "\n3. "+tailTool+": done\n")
	require.True(t, ok, "the last step starts separately: %s", text)
	require.NotContains(t, before+after, `"new_page"`, "the first and last readings don't claim a navigation")
	return middle, after
}
