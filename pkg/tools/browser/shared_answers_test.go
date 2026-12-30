package browser

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSharedAnswers_OnlyAgentLoadsGetMadeUpAnswers(t *testing.T) {
	const madeUp, actualAnswer = `{"items":2}`, `{"error":"basket gone"}`
	reg, mgr := newSharedBrowserPage(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		body := `<!doctype html><meta charset="utf-8"><style>body{margin:0} a{display:block;width:120px;height:60px}</style>
<a href="/linked">Open linked basket</a><output id="answer"></output>
<script>
const load = +(sessionStorage.load || 0) + 1;
sessionStorage.load = load;
fetch('/api/basket?load=' + load).then(r => r.text()).then(body => {
  document.getElementById('answer').textContent = body;
  document.body.dataset.readyLoad = load;
});
</script>`
		switch r.URL.Path {
		case "/basket", "/linked", "/agent-again":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		case "/api/basket":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			body = actualAnswer
		default:
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Errorf("serve basket fixture: %v", err)
		}
	}))
	t.Cleanup(site.Close)

	sharedBrowserCall(t, reg, "browser_navigate", map[string]any{
		"url": site.URL + "/basket", "answers": []any{basketRule()},
	})
	tab := sharedBrowserTab(t, mgr)
	wantBasket := func(load, path, body string) {
		t.Helper()
		var state []string
		sharedBrowserWait(t, tab, `[location.pathname, document.body?.dataset.readyLoad || '', document.getElementById('answer')?.textContent || '']`, &state, func() bool {
			return len(state) == 3 && state[0] == path && state[1] == load
		}, fmt.Sprintf("load %s of %s did not show an answer", load, path))
		require.Equal(t, []string{path, load, body}, state, "answer displayed on load %s of %s", load, path)
	}
	wantBasket("1", "/basket", madeUp)

	first := attachSharedBrowserViewer(t, mgr, "first-viewer")
	second := attachSharedBrowserViewer(t, mgr, "second-viewer")
	first.send(t, LiveInput{Kind: "reload"})
	wantBasket("2", "/basket", actualAnswer)

	// The second viewer clicks inside the fixture link, not an address-bar command.
	second.click(t, LiveInput{HasXY: true, X: 30, Y: 15, Button: "left"})
	wantBasket("3", "/linked", actualAnswer)

	// The rule still applies to the agent without adding it back.
	sharedBrowserCall(t, reg, "browser_navigate", map[string]any{"url": site.URL + "/agent-again"})
	wantBasket("4", "/agent-again", madeUp)
}
