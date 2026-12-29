package browser

// shared_signin_tabs_test.go — all tabs of one browser share the sign-in.
//
// The rule is the browser parity spec's FR-017 table row "Logins | Shared
// with the normal tabs, same browser" (docs/internal/specs/browser-agent-parity-spec.md).
// Its test, TestParity_S017_4_OwnTabSharesLogins, went with the extra tabs on
// 2026-12-29; the rule still holds for every tab of the one Chrome profile.
//
// Real Chrome through the registered tools: the person signs in on /login in
// their tab; a chat that has no tab yet opens /account with browser_open_tab
// in a new tab and reads "Hello Mia". Counter-check in the same test: before
// the sign-in, that address answers "Not signed in". The signed-in tab stays
// open on /login, as the person left it.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// sharedSignInWaitGreeting polls #greeting until it shows want. The page's
// greeting fills in after its own fetch, so a single read races it; any
// settled text other than want fails with what the page actually said.
func sharedSignInWaitGreeting(t *testing.T, w *parityWheel, reg *tools.ToolRegistry, turn, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	last := "no answer yet"
	for {
		res := w.exec(t, reg, turn, "browser_get_text", map[string]any{"selector": "#greeting"})
		if res != nil && !res.IsError {
			var body map[string]any
			if err := json.Unmarshal([]byte(res.ForLLM), &body); err != nil {
				t.Fatalf("browser_get_text must answer JSON; got: %s", res.ForLLM)
			}
			text, _ := body["text"].(string)
			if text == want {
				return
			}
			last = fmt.Sprintf("%q", text)
			if text != "" && text != "checking…" {
				t.Fatalf("/account must greet %q; the page says %q", want, text)
			}
		} else if res != nil {
			last = res.ForLLM
		}
		if time.Now().After(deadline) {
			t.Fatalf("#greeting never showed %q within 10s; last read: %s", want, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// sharedSignInWaitComplete waits until the person's sign-in response page is
// up with both markers the test-page contract sets: the "Signed in" heading,
// the local-storage token and the session cookie.
func sharedSignInWaitComplete(t *testing.T, w *parityWheel) {
	t.Helper()
	want, err := json.Marshal([]string{
		"Signed in",
		browserpages.LoginLocalValue,
		"sid=" + browserpages.LoginCookieValue,
	})
	require.NoError(t, err)
	const read = `JSON.stringify([` +
		`(document.querySelector('#signed-in') || {}).textContent || '', ` +
		`localStorage.getItem('tok') || '', document.cookie])`
	deadline := time.Now().Add(10 * time.Second)
	last := "no answer yet"
	for {
		res := w.exec(t, w.regPerson, parityTurnPerson, "browser_evaluate", map[string]any{"js": read})
		if res != nil && !res.IsError {
			var body map[string]any
			if err := json.Unmarshal([]byte(res.ForLLM), &body); err == nil {
				value, _ := body["result"].(string)
				if value == string(want) {
					return
				}
				last = value
			} else {
				last = res.ForLLM
			}
		} else if res != nil {
			last = res.ForLLM
		}
		if time.Now().After(deadline) {
			t.Fatalf("the sign-in did not finish within 10s: want %s, last read: %s", want, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestSharedSignIn_ChatTabGreetsHelloMiaAfterPersonSignsIn checks the rule
// "all tabs of one browser share the sign-in" end to end on real Chrome.
func TestSharedSignIn_ChatTabGreetsHelloMiaAfterPersonSignsIn(t *testing.T) {
	skipBrowserInCI(t)
	srv := parityPages(t)
	w := newParityWheel(t)
	operator := w.mgr.OperatorSessionID()

	// Counter-check before any sign-in: in this fresh profile /account does
	// not know the person, so the greeting below can only come from the
	// sign-in in the person's tab.
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/account")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the person opens /account; got: %s", res.ForLLM)
	sharedSignInWaitGreeting(t, w, w.regPerson, parityTurnPerson, "Not signed in")

	// The person signs in on /login in that one tab.
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/login")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the person opens /login; got: %s", res.ForLLM)
	for _, field := range []struct{ selector, text string }{
		{"#username", browserpages.LoginUser},
		{"#password", browserpages.LoginPassword},
	} {
		res = w.exec(t, w.regPerson, parityTurnPerson, "browser_type",
			map[string]any{"selector": field.selector, "text": field.text})
		require.False(t, res.IsError, "the person types into %s; got: %s", field.selector, res.ForLLM)
	}
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_click", map[string]any{"selector": "#signin"})
	require.False(t, res.IsError, "the person clicks Sign in; got: %s", res.ForLLM)
	sharedSignInWaitComplete(t, w)

	signedInTabs, _, err := w.mgr.ListTabs(operator)
	require.NoError(t, err)
	require.Len(t, signedInTabs, 1, "premise: the person signed in in one tab")
	signedIn := signedInTabs[0]
	require.Equal(t, srv.MainURL("/login"), signedIn.URL, "premise: the person's tab is on the sign-in page")

	noOwnTab, _, err := w.mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	require.Empty(t, noOwnTab, "premise: the chat has no tab of its own yet")

	// The chat without a tab of its own opens /account with browser_open_tab:
	// it must be a new tab, not the person's signed-in tab.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/account")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the chat opens /account in a new tab; got: %s", res.ForLLM)
	opened := decodeJSON(t, res.ForLLM)
	openedID, _ := opened["tab_id"].(string)
	require.NotEmpty(t, openedID, "the open result names the new tab; got: %s", res.ForLLM)
	require.NotEqual(t, signedIn.ID, openedID, "the chat opens a new tab, not the person's signed-in tab")
	require.Equal(t, srv.MainURL("/account"), opened["url"], "the new tab is on /account")

	// The new tab shares the browser profile's sign-in: it greets the person.
	sharedSignInWaitGreeting(t, w, w.regAgent, parityTurnAgent, "Hello Mia")

	// The signed-in tab stays open and stays the person's: same tab, same
	// page, still signed in, next to the chat's new tab.
	after, _, err := w.mgr.ListTabs(operator)
	require.NoError(t, err)
	require.Len(t, after, 2, "the chat's new tab opened next to the person's")
	byID := map[string]Tab{}
	for _, tab := range after {
		byID[tab.ID] = tab
	}
	kept, ok := byID[signedIn.ID]
	require.True(t, ok, "the person's signed-in tab is still open")
	require.Equal(t, srv.MainURL("/login"), kept.URL, "the signed-in tab stays on /login")
	chatTab, ok := byID[openedID]
	require.True(t, ok, "the chat's new tab is listed")
	require.Equal(t, srv.MainURL("/account"), chatTab.URL, "the chat's new tab is on /account")

	urls := w.targetURLs(t)
	require.Contains(t, urls, srv.MainURL("/login"), "the signed-in tab is still open in Chrome")
	require.Contains(t, urls, srv.MainURL("/account"), "the chat's new tab is open in Chrome")

	w.mgr.mu.Lock()
	var signedInCtx context.Context
	var signedInByChat, chatTabByChat bool
	if se := w.mgr.sessions[operator]; se != nil {
		for _, tab := range se.tabs {
			switch tab.publicID() {
			case signedIn.ID:
				signedInCtx, signedInByChat = tab.ctx, tab.byChat
			case openedID:
				chatTabByChat = tab.byChat
			}
		}
	}
	w.mgr.mu.Unlock()
	require.NotNil(t, signedInCtx, "the signed-in tab is still in the manager")
	require.False(t, signedInByChat, "the signed-in tab stays the person's")
	require.True(t, chatTabByChat, "the new tab is the chat's")

	readCtx, cancel := context.WithTimeout(signedInCtx, 5*time.Second)
	defer cancel()
	var heading string
	require.NoError(t, runTab(readCtx, evaluateScript(
		"(document.querySelector('#signed-in') || {}).textContent || ''", &heading)),
		"the signed-in tab still answers in Chrome")
	require.Equal(t, "Signed in", strings.TrimSpace(heading), "the signed-in tab still shows the person's sign-in")
}
