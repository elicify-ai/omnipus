// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// parity_s023_seam_halfway_j8_test.go — S-023.11: the load is broken off
// after the cookies (forced in the test, seam
// page_storage.go::betweenCookiesAndStorage — nil in the program). Then:
// M-70, word for word, and /account shows no name.
//
// Oracle: spec FR-023 row S-023.11 and the message table's M-70. The row's
// own words fix the break point ("after the cookies"), and that is exactly
// where the seam sits: replaceSite sets the cookies, then calls the hook,
// then writes the local storage. A load that breaks there HAS started, so
// the load path signs the browser out of the site instead of leaving half a
// login behind, and says so in M-70 (the reason in the message is the
// error's own text). A load without the forced break signs in again at the
// end of the test — the instrument check that the M-70 came from the break,
// not from a broken save.

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// j8WaitGreeting polls the /account greeting. The greeting fills in after
// the page's own fetch, so a single read races the page (the parity_s017
// pattern).
func j8WaitGreeting(t *testing.T, reg *tools.ToolRegistry, want, why string) {
	t.Helper()
	require.Eventually(t, func() bool {
		res := j5ExecAsAgent(t, reg, "agent-a", "browser_get_text", map[string]any{"selector": "#greeting"})
		if res == nil || res.IsError {
			return false
		}
		text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
		return strings.Contains(text, want)
	}, 5*time.Second, 200*time.Millisecond, why)
}

// TestParity_S023_11_LoadBrokenAfterCookies_M70 — the forced break after
// the cookies: M-70, word for word; the site is signed out (/account shows
// no name); a load without the break signs in again.
func TestParity_S023_11_LoadBrokenAfterCookies_M70(t *testing.T) {
	pages := parityPages(t)
	store := j6UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginUsable, true)
	site, siteErr := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, siteErr, "fixture: the pages server is a website")

	// Sign in for real (S-023.1's given): /login sets the session cookie and
	// the storage token.
	parityNavigate(t, registry, pages.MainURL("/login"))
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_type",
		map[string]any{"selector": "#username", "text": browserpages.LoginUser})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_type",
		map[string]any{"selector": "#password", "text": browserpages.LoginPassword})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_click",
		map[string]any{"selector": "#signin"})
	require.False(t, res.IsError, "the sign-in goes through; got: %s", res.ForLLM)

	// Save the signed-in state under "shop" (S-023.1's when).
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "save", "name": "shop"})
	require.False(t, res.IsError, "the save of the signed-in page succeeds; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, site, "the save names the site")

	// Positive control before anything is forced: /account says Hello Mia.
	// This proves the save captured a working session and that the greeting
	// readout can see a signed-in state at all.
	parityNavigate(t, registry, pages.MainURL("/account"))
	j8WaitGreeting(t, registry, "Hello Mia", "the saved session works on /account")

	// Signed out by the clear (S-023.4's mechanics) — the state the broken
	// load starts from.
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "clear"})
	require.False(t, res.IsError, "the clear signs the browser out; got: %s", res.ForLLM)
	parityNavigate(t, registry, pages.MainURL("/account"))
	j8WaitGreeting(t, registry, "Not signed in", "the clear signed the browser out")

	// The forced break: after the cookies, before the local storage. The
	// hook is nil in the program; the cleanup puts it back whatever happens.
	betweenCookiesAndStorage = func() error { return errors.New("forced break") }
	t.Cleanup(func() { betweenCookiesAndStorage = nil })

	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "load", "name": "shop"})
	require.True(t, res.IsError, "the broken load is refused; got: %s", res.ForLLM)
	require.Equal(t,
		`browser_login: loading the login "shop" failed halfway (forced break). This browser is now signed out of `+site+`.`,
		res.ForLLM, "M-70, word for word, with the tool's own prefix and the error's own text as the reason")
	require.Equal(t, 0, j5CountEvents(t, auditCap, audit.EventBrowserLoginLoaded),
		"a load that broke halfway is not a loaded login")

	// The sign-out really happened: /account shows no name.
	parityNavigate(t, registry, pages.MainURL("/account"))
	j8WaitGreeting(t, registry, "Not signed in", "the broken load signed the browser out of the site")

	// The instrument check: with the hook back to nil, the same load signs
	// in again — the M-70 above was the forced break, not a broken save.
	betweenCookiesAndStorage = nil
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "load", "name": "shop"})
	require.False(t, res.IsError, "the load without the forced break succeeds; got: %s", res.ForLLM)
	require.Equal(t, 1, j5CountEvents(t, auditCap, audit.EventBrowserLoginLoaded),
		"the load that ran to the end is the one that counts as loaded")
	parityNavigate(t, registry, pages.MainURL("/account"))
	j8WaitGreeting(t, registry, "Hello Mia", "the normal load signs in again")
}
