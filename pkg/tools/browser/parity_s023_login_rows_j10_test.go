// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// parity_s023_login_rows_j10_test.go — the FR-023 error rows whose
// refusals sit at the edges of what a browser and a store can answer: no
// website, a locked store, a load that breaks halfway, a site the browser
// cannot reach.
//
// Oracle: spec FR-023 and the message table —
//
//	S-023.12: "an empty tab; /account (two) | login save and clear in the
//	          empty tab; save, name: a/b on /account | M-79 both times,
//	          M-78. Nothing stored, nobody signed out."
//	S-023.13: "the encrypted store is locked | login save, load, list,
//	          delete (four) | M-57 with 'Nothing was done.'"
//	S-023.14: "the load is broken off after the cookies, and signing out
//	          fails too (both forced) | login load | M-80, naming both
//	          reasons; it does not say that the browser is signed out."
//	S-023.15: "the browser doesn't answer whether it is still signed in
//	          (forced) | login delete | M-81; the stored copy is gone."
//
// The forced breaks use the program's own seams and the browser's real
// dead ends — no product switch: the halfway break is the
// betweenCookiesAndStorage seam (nil in the program) closing the session's
// tab, so the clean-up sign-out has no live page to speak to; "the browser
// doesn't answer" is a saved storage text the page's check script cannot
// answer from (it parses, but is not a list, so the script throws and no
// answer comes back). No password and no cookie value is typed anywhere:
// the saved states here carry no secret, and no assert prints a stored
// value.

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// j10DeleteSite is a loopback site of its own for the delete row's saved
// login — not the page server's site. Nothing listens there, which does
// not matter: the hidden page of any address opens, and the row's forcing
// is the saved storage text below, not the site's reachability.
const j10DeleteSite = "http://127.0.0.1:9"

// j10SavedLoginState is the saved state of one site as a cookie and a
// local-storage entry, no values of interest. The storage text is a JSON
// object, not a list — the page's sign-in check parses it and then has no
// list to look in, which is the row's own forcing (S-023.15).
func j10SavedLoginState(site string) []byte {
	return []byte(fmt.Sprintf(
		`{"site":%q,"cookies":[{"name":"sid","domain":"localhost","path":"/"}],"storage":"{\"tok\":\"1\"}","entries":1}`,
		site))
}

// j10SeedLogin stores a saved login with the given raw state, the way the
// save action does (the same store the login tool reads).
func j10SeedLogin(t *testing.T, store *credentials.Store, agentID, name, site string) {
	t.Helper()
	replaced, err := credentials.NewSavedLogins(store).Save(testWorkspaceID, agentID, credentials.SavedLogin{
		Name:    name,
		Sites:   []string{site},
		SavedAt: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
	}, j10SavedLoginState(site))
	require.NoError(t, err, "fixture: the saved login %q is stored", name)
	require.False(t, replaced, "fixture: the first save of %q replaces nothing", name)
}

// TestParity_S023_12_EmptyTabAndBadName_M79_M78 — covers S-023.12. Two
// cases: (a) in the browser's own fresh empty tab, save and clear are
// refused with M-79 (save: "Nothing was saved.", clear: "Nothing was
// done."), nothing is stored and nobody is signed out; (b) on /account a
// save with the name "a/b" is refused with M-78 and nothing is stored.
//
// Planted mistake that turns it red: an empty page treated as a website, a
// bad name accepted, an empty-tab clear that reports a sign-out, or a
// stored row behind any of the refusals.
func TestParity_S023_12_EmptyTabAndBadName_M79_M78(t *testing.T) {
	pages := parityPages(t)
	store := j6UnlockStore(t)

	t.Run("empty tab", func(t *testing.T) {
		registry, audits := j5LoginRegistry(t, store, tools.LoginUsable, true)

		// The session's fresh tab: no navigation has happened, so the page
		// is the browser's own empty one.
		res := refusalOf(t, j5ExecAsAgent(t, registry, "agent-a", "browser_login",
			map[string]any{"action": "save", "name": "shop"}))
		require.Equal(t,
			"browser_login: the open page (about:blank) belongs to no website. Nothing was saved.",
			res, "M-79 for save, word for word")

		res = refusalOf(t, j5ExecAsAgent(t, registry, "agent-a", "browser_login",
			map[string]any{"action": "clear"}))
		require.Equal(t,
			"browser_login: the open page (about:blank) belongs to no website. Nothing was done.",
			res, "M-79 for clear, word for word")

		// Nothing stored, nobody signed out.
		require.Equal(t, 0, j5CountEvents(t, audits, audit.EventBrowserLoginSaved),
			"nothing was stored by the refused save")
		require.Equal(t, 0, j5CountEvents(t, audits, audit.EventBrowserLoginCleared),
			"nobody was signed out by the refused clear")
		_, _, err := credentials.NewSavedLogins(store).Read(testWorkspaceID, "agent-a", "shop")
		require.ErrorIs(t, err, credentials.ErrNoSavedLogin, "no saved login exists")
	})

	t.Run("bad name on the account page", func(t *testing.T) {
		registry, audits := j5LoginRegistry(t, store, tools.LoginUsable, true)
		parityNavigate(t, registry, pages.MainURL("/account"))

		res := refusalOf(t, j5ExecAsAgent(t, registry, "agent-a", "browser_login",
			map[string]any{"action": "save", "name": "a/b"}))
		require.Equal(t,
			`browser_login: name must have 1 to 40 letters, digits, spaces, "-" or "_". Nothing was done.`,
			res, "M-78, word for word")

		require.Equal(t, 0, j5CountEvents(t, audits, audit.EventBrowserLoginSaved),
			"nothing was stored under the refused name")
		_, _, err := credentials.NewSavedLogins(store).Read(testWorkspaceID, "agent-a", "shop")
		require.ErrorIs(t, err, credentials.ErrNoSavedLogin, "no saved login exists")
	})
}

// TestParity_S023_13_LockedStore_FourActions_M57 — covers S-023.13. With
// the encrypted store locked, all four actions are refused with M-57 and
// "Nothing was done." — one subtest per action.
//
// Planted mistake that turns it red: any action that answers from memory,
// works partially, or words the refusal differently.
func TestParity_S023_13_LockedStore_FourActions_M57(t *testing.T) {
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost"})
	registry := tools.NewToolRegistry()
	registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			return &j5LockedResolver{fixedResolver: newFixedResolver(mgr)}
		})

	for _, action := range []string{"save", "load", "list", "delete"} {
		t.Run(action, func(t *testing.T) {
			args := map[string]any{"action": action}
			if action != "list" {
				args["name"] = "shop"
			}
			res := refusalOf(t, j5ExecAsAgent(t, registry, "agent-a", "browser_login", args))
			require.Equal(t,
				"browser_login: the store for saved logins is not available (locked). Nothing was done.",
				res, "M-57 with \"Nothing was done.\", word for word (%s)", action)
		})
	}
}

// TestParity_S023_14_LoadHalfwayAndSignOutFails_M80 — covers S-023.14. The
// load breaks after the cookies (the betweenCookiesAndStorage seam, nil in
// the program), and the sign-out that cleans up a broken load fails too:
// the hook closes the tab set the call runs in, so the page the sign-out
// was given no longer answers. M-80 names both reasons and does NOT say
// the browser is signed out.
//
// Planted mistake that turns it red: a sign-out failure swallowed into the
// plain M-70 ("This browser is now signed out" — the sentence the spec
// forbids here), a silence, or a missing reason.
func TestParity_S023_14_LoadHalfwayAndSignOutFails_M80(t *testing.T) {
	pages := parityPages(t)
	store := j6UnlockStore(t)
	site, siteErr := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, siteErr, "fixture: the pages server is a website")
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost"})
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(got *BrowserManager) ManagerResolver {
			return &j5LoginResolver{fixedResolver: newFixedResolver(got),
				store: store, use: tools.LoginUsable, mayAsk: true}
		})
	j10SeedLogin(t, store, "agent-a", "shop", site)

	// The tab the load runs in is the session's real one; navigating gives
	// it a page and the site the login belongs to.
	parityNavigate(t, registry, pages.MainURL("/account"))

	// Both forced: the break after the cookies, and a sign-out that cannot
	// answer because its tab is gone by then. The close must really land —
	// a close that misses would leave the sign-out working, and the row
	// would pass for the wrong reason — so the result is checked after the
	// call returns.
	var closedTabs []Tab
	var closeErr error
	betweenCookiesAndStorage = func() error {
		closedTabs, _, closeErr = mgr.CloseTab(testSessionID, 0)
		return errors.New("forced break")
	}
	t.Cleanup(func() { betweenCookiesAndStorage = nil })

	res := refusalOf(t, j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "load", "name": "shop"}))
	require.NoError(t, closeErr, "fixture: the session's tab closes")
	require.NotEmpty(t, closedTabs, "fixture: the closed tab's set answers")
	require.Contains(t, res,
		`browser_login: loading the login "shop" failed halfway (forced break), and signing this browser out of `+site+` failed too (`,
		"M-80 names both reasons; got: %s", res)
	require.Contains(t, res, `Open the site and use action "clear".`,
		"M-80's advice stands; got: %s", res)
	require.NotContains(t, res, "This browser is now signed out",
		"it does not say that the browser is signed out")
}

// TestParity_S023_15_DeleteWhenBrowserDoesNotAnswer_M81 — covers S-023.15.
// The browser cannot answer whether it is still signed in at the saved
// site: the saved storage text parses, but is not a list, so the page's
// check script throws and no answer comes back (the hidden page itself
// opens — the check, not the page, is what fails). The deletion still
// lands: M-81 says the copy is deleted and that it is not known, and the
// stored copy is gone.
//
// Planted mistake that turns it red: a deletion that waits for the
// browser, claims the browser is signed in or out, or leaves the stored
// copy behind.
func TestParity_S023_15_DeleteWhenBrowserDoesNotAnswer_M81(t *testing.T) {
	store := j6UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	j10SeedLogin(t, store, "agent-a", "shop", j10DeleteSite)

	// The stored copy is readable before the delete (the positive control
	// that the delete's answer comes from the browser check, not from a
	// broken fixture).
	_, _, err := credentials.NewSavedLogins(store).Read(testWorkspaceID, "agent-a", "shop")
	require.NoError(t, err, "positive control: the stored copy is readable")

	res := j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "delete", "name": "shop"})
	require.NotNil(t, res, "the delete answers")
	require.False(t, res.IsError, "the deletion itself is not refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM,
		`browser_login: the saved copy "shop" is deleted. It is not known whether this browser is still signed in there (`,
		"M-81's fixed words with the browser's own reason; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "still signed in to",
		"it does not claim the browser is signed in")
	require.NotContains(t, res.ForLLM, "clear",
		"it does not tell the agent to clear anything")

	// The stored copy is gone.
	_, _, err = credentials.NewSavedLogins(store).Read(testWorkspaceID, "agent-a", "shop")
	require.ErrorIs(t, err, credentials.ErrNoSavedLogin, "the stored copy is gone")
}
