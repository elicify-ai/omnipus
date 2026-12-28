// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// parity_s023_local_s024_mask_j7_test.go — three more acceptance rows on the
// real Chrome: S-023.7 (save/load/clear works on a local page), S-051.14
// (a taken tick refuses the fill with M-56, word for word), and S-024.13
// (a page that prints the password gets it masked in the text result —
// FR-027's sensitive-value replacer).

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestParity_S023_7_LocalPage_SaveClearLoad — the same save/clear/load
// mechanics on the pages server's /login-local: saved, signed out by the
// clear, back by the load.
func TestParity_S023_7_LocalPage_SaveClearLoad(t *testing.T) {
	pages := parityPages(t)
	store := j6UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	site, siteErr := credentials.WebsiteOf(pages.MainURL("/login-local"))
	require.NoError(t, siteErr)

	parityNavigate(t, registry, pages.MainURL("/login-local"))
	require.NoError(t, storeErr(t, registry, "localStorage.setItem('j7tok','tok-j7-local-9Wc')"),
		"fixture: put a token into the local page's storage")

	res := j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "save", "name": "localshop"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "save on a local page succeeds; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, site, "the result names the local site")
	require.NotContains(t, res.ForLLM, "tok-j7-local-9Wc", "the result never carries contents")

	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "clear"})
	require.False(t, res.IsError, "clear succeeds; got: %s", res.ForLLM)
	parityNavigate(t, registry, pages.MainURL("/login-local"))
	require.NotEqual(t, "tok-j7-local-9Wc", j6StorageOf(t, registry, "j7tok"), "signed out after the clear")

	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "load", "name": "localshop"})
	require.False(t, res.IsError, "load succeeds; got: %s", res.ForLLM)
	parityNavigate(t, registry, pages.MainURL("/login-local"))
	require.Equal(t, "tok-j7-local-9Wc", j6StorageOf(t, registry, "j7tok"), "the local page is signed in again")
}

// storeErr runs one browser_evaluate and fails the test when it errors.
func storeErr(t *testing.T, reg *tools.ToolRegistry, js string) error {
	t.Helper()
	res := parityExec(t, reg, "browser_evaluate", map[string]any{"js": js})
	if res == nil || res.IsError {
		return fmt.Errorf("evaluate %q failed: %v", js, res)
	}
	return nil
}

// TestParity_S051_14_TakenTickRefuses_M56 — the tick was taken away, so the
// fill is refused with M-56, word for word, and nothing is filled.
func TestParity_S051_14_TakenTickRefuses_M56(t *testing.T) {
	site := j6FrameFormServer(t)
	store := j6UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginNotApproved, true)
	pageSite, siteErr := credentials.WebsiteOf(site.URL)
	require.NoError(t, siteErr)
	j6CommitSiteLogin(t, store, "j7-taken-tick", "agent-a", pageSite, "Main account", "j7-taken-pw-Rt5k")

	parityNavigate(t, registry, site.URL+"/login")
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_type", parityArgs(t, map[string]any{
		"selector": "#pw", "saved_login": "password", "login_label": "Main account",
	}))
	require.NotNil(t, res)
	require.True(t, res.IsError, "the taken tick refuses the fill")
	require.Contains(t, res.ForLLM,
		`the login "Main account" for `+pageSite+` is not approved for this task, so nothing was typed. `+
			`A person can approve it in the task's Calendar entry under "Website logins". Do not try again; report this.`,
		"M-56, word for word")
	require.Equal(t, 0, j5CountEvents(t, auditCap, audit.EventBrowserPasswordFilled), "nothing was filled")
}

// j7EchoServer is a page that prints whatever is in its password field into
// the page text (the row's "the page prints the password as it is").
func j7EchoServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<input id="pw" type="password">
<p id="echo">nothing yet</p>
<script>
document.getElementById('pw').addEventListener('input', function () {
	document.getElementById('echo').textContent = 'typed: ' + this.value;
});
</script>
</body></html>`))
	}))
	t.Cleanup(server.Close)
	return server
}

// TestParity_S024_13_PrintedPasswordIsMasked — the page really prints the
// password (first snapshot, no replacer: the text carries it — the positive
// control), and with FR-027's sensitive-value replacer set the same text is
// masked instead.
func TestParity_S024_13_PrintedPasswordIsMasked(t *testing.T) {
	const j7pw = "j7-echo-pw-Zk4m-would-leak"
	site := j7EchoServer(t)
	store := j6UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	pageSite, siteErr := credentials.WebsiteOf(site.URL)
	require.NoError(t, siteErr)
	j6CommitSiteLogin(t, store, "j7-echo", "agent-a", pageSite, "Main account", j7pw)

	parityNavigate(t, registry, site.URL+"/login")
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_type", parityArgs(t, map[string]any{
		"selector": "#pw", "saved_login": "password", "login_label": "Main account",
	}))
	require.NotNil(t, res)
	require.False(t, res.IsError, "the fill succeeds; got: %s", res.ForLLM)

	// Positive control: the page text carries the password, so the masking
	// assertion below could have seen the failure.
	snap := parityExec(t, registry, "browser_snapshot", map[string]any{})
	require.NotNil(t, snap)
	require.False(t, snap.IsError, "snapshot succeeds; got: %s", snap.ForLLM)
	require.Contains(t, snap.ForLLM, "typed: "+j7pw, "positive control: the page prints the password")

	// With the replacer set (FR-027, as the agent wiring does), the same
	// text comes out masked.
	previous := sensitiveReplacer.Load()
	SetSensitiveDataReplacer(strings.NewReplacer(j7pw, "••••••"))
	t.Cleanup(func() {
		if previous != nil {
			SetSensitiveDataReplacer(previous)
			return
		}
		SetSensitiveDataReplacer(nil)
	})
	parityNavigate(t, registry, site.URL+"/login")
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_type", parityArgs(t, map[string]any{
		"selector": "#pw", "saved_login": "password", "login_label": "Main account",
	}))
	require.False(t, res.IsError, "the refill succeeds; got: %s", res.ForLLM)
	snap = parityExec(t, registry, "browser_snapshot", map[string]any{})
	require.False(t, snap.IsError, "masked snapshot succeeds; got: %s", snap.ForLLM)
	require.NotContains(t, snap.ForLLM, j7pw, "the printed password never reaches the result")
	require.Contains(t, snap.ForLLM, "typed: ••••••", "the masked text stands in the page's own words")
}
