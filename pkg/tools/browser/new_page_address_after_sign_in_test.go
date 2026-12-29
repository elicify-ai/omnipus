package browser

// new_page_address_after_sign_in_test.go — a result that names the page a call
// led to shows the automatic page address after sign-in input with the query
// and the fragment left out, and marked as shortened with three dots.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	addressPassword = "Aa1@b#c&d e2"
	addressCode     = "M8T2Q6"
	addressForm     = `<form action="/signed-in">` +
		`<input id="pw" name="password" type="password"><button id="send" type="submit">Sign in</button></form>`
	addressCodeForm = `<form action="/signed-in">` +
		`<input id="code" name="code" autocomplete="one-time-code">` +
		`<button id="send" type="submit">Sign in</button></form>`
	addressAlertForm = `<form action="/alerted">` +
		`<input id="pw" name="password" type="password"><button id="send" type="submit">Sign in</button></form>`
	addressPlainForm = `<form action="/plain#part">` +
		`<input type="hidden" name="x" value="1"><button id="send" type="submit">Send</button></form>`
)

// addressHits records the requests the test server received.
type addressHits struct {
	mu   sync.Mutex
	uris []string
}

func (h *addressHits) add(r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.uris = append(h.uris, r.URL.RequestURI())
}

// only returns the one request that reached path, parsed as a URL.
func (h *addressHits) only(t *testing.T, path string) *url.URL {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	var found []string
	for _, raw := range h.uris {
		u, err := url.Parse(raw)
		if err == nil && u.Path == path {
			found = append(found, raw)
		}
	}
	require.Len(t, found, 1, "the server got the page %s once; got %v", path, h.uris)
	u, err := url.Parse(found[0])
	require.NoError(t, err)
	return u
}

// newAddressTest opens formHTML at /step and serves the pages a form leads to.
func newAddressTest(t *testing.T, formHTML string) (*signInTest, *addressHits) {
	t.Helper()
	s := newSignInTest(t, formHTML)
	hits := &addressHits{}
	page := func(title, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			hits.add(r)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>` + title +
				`</title></head><body>` + body + `</body></html>`))
		}
	}
	s.pages.mux.HandleFunc("/signed-in", page("Signed in", `<h1 id="signed-in">Signed in</h1>`))
	s.pages.mux.HandleFunc("/alerted", page("Alerted",
		`<h1 id="alerted">Alerted</h1><script>alert('Welcome?')</script>`))
	s.pages.mux.HandleFunc("/plain", page("Plain", `<h1 id="plain">Plain</h1>`))
	return s, hits
}

// addressWithLogin stores addressPassword as the login of the test site.
func addressWithLogin(t *testing.T, s *signInTest, req string) {
	t.Helper()
	store := j6UnlockStore(t)
	s.card.store, s.card.use = store, tools.LoginUsable
	j6CommitSiteLogin(t, store, req, "agent-a", s.pages.url, "Main account", addressPassword)
}

// addressModelText is a result as the model receives it.
func addressModelText(res *tools.ToolResult) string {
	text := res.ContentForLLM()
	if res.Hint != "" {
		text += "\n" + res.Hint
	}
	return text
}

// addressForms lists the forms a typed value can take in a text or an address.
func addressForms(value string) []string {
	escaped := url.QueryEscape(value)
	return []string{
		value,
		escaped,
		strings.ReplaceAll(escaped, "+", "%20"),
		url.PathEscape(value),
		strings.ReplaceAll(value, "&", `\u0026`),
	}
}

// requireAddressHidden fails when text holds value in any of its forms.
func requireAddressHidden(t *testing.T, text, value string) {
	t.Helper()
	for _, form := range addressForms(value) {
		require.NotContains(t, text, form, "the result holds the value entered after sign-in")
	}
}

// newPageOf returns the new_page field of a result that names a page.
func newPageOf(t *testing.T, result string) map[string]any {
	t.Helper()
	page, ok := decodeFirstJSON(t, result)["new_page"].(map[string]any)
	require.True(t, ok, "the result names the page that opened: %s", result)
	return page
}

func requireAddressPage(t *testing.T, page map[string]any, wantURL, wantTitle string) {
	t.Helper()
	require.Equal(t, wantURL, page["url"], "the address is shortened with three dots")
	require.Equal(t, wantTitle, page["title"], "the page title is kept")
}

func addressWait(t *testing.T, s *signInTest, selector string) {
	t.Helper()
	res := parityExec(t, s.registry, "browser_wait", map[string]any{"selector": selector})
	require.False(t, res.IsError, "the page shows %s: %s", selector, res.ForLLM)
}

// TestNewPage_AddressAfterSignInInput — after a stored password or a code was
// typed in the tab, a result that names the page the form led to leaves out the
// query and the fragment and marks the address with three dots. Through
// browser_steps and in the answer to a dialog of the next page the same holds.
// In a tab where nothing was typed, the full address is named.
func TestNewPage_AddressAfterSignInInput(t *testing.T) {
	t.Run("1_stored_password", func(t *testing.T) {
		s, hits := newAddressTest(t, addressForm)
		addressWithLogin(t, s, "address-password")
		filled := typeSavedPassword(context.Background(), s.registry, "")
		require.False(t, filled.IsError, filled.ForLLM)
		clicked := parityExec(t, s.registry, "browser_click", map[string]any{"selector": "#send"})
		require.False(t, clicked.IsError, clicked.ForLLM)
		text := addressModelText(clicked)
		requireAddressHidden(t, text, addressPassword)
		requireAddressPage(t, newPageOf(t, text), s.pages.url+"/signed-in...", "Signed in")
		require.Equal(t, addressPassword, hits.only(t, "/signed-in").Query().Get("password"),
			"the value entered reached the server")
		addressWait(t, s, "#signed-in")
	})

	t.Run("2_code_from_card", func(t *testing.T) {
		s, hits := newAddressTest(t, addressCodeForm)
		s.card.open = answered(tools.SignInAnswered, addressCode)
		filled := parityExec(t, s.registry, "browser_type", askCode(nil))
		require.False(t, filled.IsError, filled.ForLLM)
		clicked := parityExec(t, s.registry, "browser_click", map[string]any{"selector": "#send"})
		require.False(t, clicked.IsError, clicked.ForLLM)
		text := addressModelText(clicked)
		requireAddressHidden(t, text, addressCode)
		requireAddressPage(t, newPageOf(t, text), s.pages.url+"/signed-in...", "Signed in")
		require.Equal(t, addressCode, hits.only(t, "/signed-in").Query().Get("code"),
			"the code entered reached the server")
		addressWait(t, s, "#signed-in")
	})

	t.Run("3a_steps", func(t *testing.T) {
		s, hits := newAddressTest(t, addressForm)
		addressWithLogin(t, s, "address-steps")
		ctx := tools.WithAgentID(parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID), "agent-a")
		steps := []any{
			newPageStep("browser_type", map[string]any{"selector": "#pw", "saved_login": "password"}),
			newPageStep("browser_click", map[string]any{"selector": "#send"}),
		}
		res := s.registry.Execute(WithStepRunner(ctx, &a25StepRunner{registry: s.registry}), "browser_steps",
			map[string]any{"steps": steps})
		require.False(t, res.IsError, res.ForLLM)
		text := addressModelText(res)
		requireAddressHidden(t, text, addressPassword)
		_, click, ok := strings.Cut(text, "\n2. browser_click: done\n")
		require.True(t, ok, "the second step is the click: %s", text)
		requireAddressPage(t, newPageOf(t, click), s.pages.url+"/signed-in...", "Signed in")
		require.Equal(t, addressPassword, hits.only(t, "/signed-in").Query().Get("password"),
			"the value entered reached the server")
		addressWait(t, s, "#signed-in")
	})

	t.Run("3b_dialog_answer", func(t *testing.T) {
		s, hits := newAddressTest(t, addressAlertForm)
		addressWithLogin(t, s, "address-dialog")
		filled := typeSavedPassword(context.Background(), s.registry, "")
		require.False(t, filled.IsError, filled.ForLLM)
		clicked := parityExec(t, s.registry, "browser_click", map[string]any{"selector": "#send"})
		require.False(t, clicked.IsError, clicked.ForLLM)
		requireAddressHidden(t, addressModelText(clicked), addressPassword)
		handled := parityExec(t, s.registry, "browser_handle_dialog", map[string]any{"accept": true})
		require.False(t, handled.IsError, handled.ForLLM)
		text := addressModelText(handled)
		requireAddressHidden(t, text, addressPassword)
		dialog, ok := decodeFirstJSON(t, text)["dialog"].(map[string]any)
		require.True(t, ok, "the answer names the dialog: %s", text)
		require.Equal(t, s.pages.url+"/alerted...", dialog["url"], "the dialog address is shortened")
		require.Equal(t, "alert", dialog["type"])
		require.Equal(t, addressPassword, hits.only(t, "/alerted").Query().Get("password"),
			"the value entered reached the server")
		addressWait(t, s, "#alerted")
	})

	t.Run("4_nothing_typed", func(t *testing.T) {
		s, hits := newAddressTest(t, addressPlainForm)
		clicked := parityExec(t, s.registry, "browser_click", map[string]any{"selector": "#send"})
		require.False(t, clicked.IsError, clicked.ForLLM)
		text := addressModelText(clicked)
		requireAddressPage(t, newPageOf(t, text), s.pages.url+"/plain?x=1#part", "Plain")
		require.Equal(t, "1", hits.only(t, "/plain").Query().Get("x"),
			"the form value reached the server")
		addressWait(t, s, "#plain")
	})
}
