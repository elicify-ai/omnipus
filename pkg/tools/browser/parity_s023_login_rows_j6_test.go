// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// parity_s023_login_rows_j6_test.go — the save/load/list/clear rows of
// FR-023 (S-023.1 to .4, .8, .9, .10) and the chat-channel and frame rows of
// FR-024 (S-024.7, .8, .11) on the real Chrome. Expected values are the
// spec's result shapes and M-texts: the save result carries name, site and
// counts but never contents; the stored file is sealed; a load puts the
// state back; a clear signs out of that site only; a delete of a copy while
// the browser is still signed in says so (M-71); a site over 5 MB is not
// saved (M-38); a second save or load waits, then is refused (M-74); a
// saved login is typed in a turn from a chat channel, each agent with its
// own login (S-024.11, S-024.22); a page the call's own answers rule serves
// gets no saved login (S-024.20); a form inside a frame belongs to the
// frame's own page (S-024.7 refuses with M-41, S-024.8 types).

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

const (
	j6Greet     = "Hello Mia"
	j6CookieVal = "j6-cookie-value-7Kq2"
	j6Date      = `^\d{4}-\d{2}-\d{2}$`
)

// j6StateServer is a signed-in-looking page: the sign-in address /signin
// sets the session cookie and the local storage greeting once; every other
// load only reads what is already there, so a cleared site stays signed out.
func j6StateServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<input id="user" value="">
<p id="greet"></p>
<script>
if (location.pathname === '/signin') {
  document.cookie = 'j6session=` + j6CookieVal + `; path=/';
  localStorage.setItem('j6greet', '` + j6Greet + `');
}
document.getElementById('greet').textContent = localStorage.getItem('j6greet') || 'Not signed in';
</script>
</body></html>`))
	}))
	t.Cleanup(server.Close)
	return server
}

// j6BigServer stores 6 MB in local storage on load — over the 5 MB cap. Two
// million three-byte characters: Chrome accepts them (2 million UTF-16 units,
// under its per-origin quota) while the stored bytes are over 5 MB. A refused
// write would leave the test with nothing to save, so a failed set is loud:
// the page title carries the marker and the test's positive control reads the
// stored length before it saves.
func j6BigServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<script>
try {
  localStorage.setItem('j6big', '\u20ac'.repeat(2000000));
} catch (e) {
  document.title = 'J6-STORE-FAILED';
}
</script>
</body></html>`))
	}))
	t.Cleanup(server.Close)
	return server
}

// j6FrameFormServer is the embedded form's own page (the second site): a
// password field and nothing else.
func j6FrameFormServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<input id="pw" type="password">
</body></html>`))
	}))
	t.Cleanup(server.Close)
	return server
}

// j6RedirectLoginServer serves /login as a redirect to target — the login
// page is gone before any call can run (S-024.5's given). The target is the
// bare password-field page: the second site's own form.
func j6RedirectLoginServer(t *testing.T, target string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<input id="pw" type="password">
</body></html>`))
	}))
	t.Cleanup(server.Close)
	return server
}

// j6FrameHostServer embeds frameSrc in an iframe titled "Pay" — the first
// site, whose page carries the second site's form.
func j6FrameHostServer(t *testing.T, frameSrc string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<iframe title="Pay" src="` + frameSrc + `" style="width:360px;height:120px;"></iframe>
</body></html>`))
	}))
	t.Cleanup(server.Close)
	return server
}

// j6UnlockStore opens the file's store with a fixed key.
func j6UnlockStore(t *testing.T) *credentials.Store {
	t.Helper()
	store := credentials.NewStore(t.TempDir() + "/credentials.json")
	key := make([]byte, 32)
	for i := range key {
		key[i] = 0x73
	}
	require.NoError(t, store.UnlockWithKey(key))
	t.Cleanup(store.Close)
	return store
}

// j6CommitSiteLogin commits a website login card for one site and label.
// j6CommitSiteLogin stores a website login the person's card save produces,
// for the named agent — the fill reads the logins of the calling agent, so
// the recipient carries that agent.
func j6CommitSiteLogin(t *testing.T, store *credentials.Store, req, agentID, site, label, password string) {
	t.Helper()
	_, err := store.CommitCard(req, req+"-session", []credentials.CardValue{{
		BaseName: "j6_" + strings.ReplaceAll(req, "-", "_"),
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, AgentID: agentID, WorkspaceID: testWorkspaceID,
			Site: site, Label: label, Field: "password",
		},
		Value:    password,
		Username: "j6-user",
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the %q login for %s", label, site)
}

// j6CommitAgentLogin is j6CommitSiteLogin with the login's own user name —
// two logins for one site that must stay distinguishable in the page
// server's record.
func j6CommitAgentLogin(t *testing.T, store *credentials.Store, req, agentID, site, label, username, password string) {
	t.Helper()
	_, err := store.CommitCard(req, req+"-session", []credentials.CardValue{{
		BaseName: "j6_" + strings.ReplaceAll(req, "-", "_"),
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, AgentID: agentID, WorkspaceID: testWorkspaceID,
			Site: site, Label: label, Field: "password",
		},
		Value:    password,
		Username: username,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the %q login for %s", label, site)
}

// j6StorageOf reads one local-storage key on the open page.
func j6StorageOf(t *testing.T, reg *tools.ToolRegistry, key string) string {
	t.Helper()
	res := parityExec(t, reg, "browser_evaluate", map[string]any{"js": "localStorage.getItem('" + key + "')"})
	require.False(t, res.IsError, "reading %s must succeed; got: %s", key, res.ForLLM)
	value, _ := decodeJSON(t, res.ForLLM)["result"]
	if value == nil {
		return ""
	}
	text, _ := value.(string)
	return text
}

// TestParity_S023_1234_SaveListLoadClear_Journey walks the spec's own
// sequence: save (S-023.1), list of two (S-023.3), clear of one site while
// the other keeps its cookies (S-023.4), load puts the state back
// (S-023.2 — after the browser was emptied of that site).
func TestParity_S023_1234_SaveListLoadClear_Journey(t *testing.T) {
	siteA := j6StateServer(t)
	siteB := j6StateServer(t)
	store := j6UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	aSite, aErr := credentials.WebsiteOf(siteA.URL)
	require.NoError(t, aErr)
	bSite, bErr := credentials.WebsiteOf(siteB.URL)
	require.NoError(t, bErr)

	// S-023.1 — save on /account: the result has name, sites, counts — and
	// no contents. The sign-in happens at the sign-in address; /account
	// itself never writes state (a re-signed-in page could never show the
	// clear below).
	parityNavigate(t, registry, siteA.URL+"/signin")
	parityNavigate(t, registry, siteA.URL+"/account")
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "save", "name": "shop"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "save succeeds; got: %s", res.ForLLM)
	saved := decodeJSON(t, res.ForLLM)
	require.Equal(t, true, saved["success"], "the save succeeded")
	require.Equal(t, "shop", saved["saved"], "the result names the login")
	require.Equal(t, []any{aSite}, saved["sites"], "the result names the site")
	require.GreaterOrEqual(t, saved["cookies"], float64(1), "the result counts the cookies")
	require.NotNil(t, saved["local_storage"], "the result counts the storage entries")
	require.NotContains(t, res.ForLLM, j6CookieVal, "the result never carries the cookie's value")
	require.NotContains(t, res.ForLLM, j6Greet, "the result never carries stored contents")

	// The stored file is sealed: the folder's files never carry the values
	// in plain form. Positive control: Read returns them (they were stored,
	// sealed), so the sweep below could have seen a leak.
	_, contents, readErr := credentials.NewSavedLogins(store).Read(testWorkspaceID, "agent-a", "shop")
	require.NoError(t, readErr, "positive control: the saved login reads back")
	require.Contains(t, string(contents), j6CookieVal, "positive control: the cookie value was stored (sealed)")
	sweep := filepath.Join(filepath.Dir(store.Path()), "system", "browser_logins")
	files, leaked := j6FilesKeepingSecrets(t, sweep, j6CookieVal, j6Greet)
	require.GreaterOrEqual(t, files, 1, "the sweep read the stored file(s)")
	require.False(t, leaked, "no file under the saved-logins folder carries a plain value")

	// A second login on the second site, for S-023.3's "two logins".
	parityNavigate(t, registry, siteB.URL+"/signin")
	parityNavigate(t, registry, siteB.URL+"/account")
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "save", "name": "portal"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "second save succeeds; got: %s", res.ForLLM)
	savedB := decodeJSON(t, res.ForLLM)
	require.Equal(t, []any{bSite}, savedB["sites"], "the second save names its own site")

	// S-023.3 — list: names, sites, dates; nothing else.
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "list"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "list succeeds; got: %s", res.ForLLM)
	logins, _ := decodeJSON(t, res.ForLLM)["logins"].([]any)
	require.Len(t, logins, 2, "the list carries the two logins")
	seen := map[string]bool{}
	for _, item := range logins {
		entry, _ := item.(map[string]any)
		name, _ := entry["name"].(string)
		seen[name] = true
		require.Regexp(t, j6Date, entry["saved"], "%s carries its date", name)
		require.NotContains(t, res.ForLLM, j6CookieVal, "the list never carries contents")
	}
	require.True(t, seen["shop"] && seen["portal"], "the list names both logins: %v", seen)

	// S-023.4 — clear on the first site only: its state goes, the second
	// site's cookies remain.
	parityNavigate(t, registry, siteA.URL+"/account")
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "clear"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "clear succeeds; got: %s", res.ForLLM)
	parityNavigate(t, registry, siteA.URL+"/account")
	require.NotEqual(t, j6Greet, j6StorageOf(t, registry, "j6greet"), "the first site is signed out")
	parityNavigate(t, registry, siteB.URL+"/account")
	require.Equal(t, j6Greet, j6StorageOf(t, registry, "j6greet"), "the second site keeps its state")

	// S-023.2 — load puts the emptied first site back.
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "load", "name": "shop"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "load succeeds; got: %s", res.ForLLM)
	loaded := decodeJSON(t, res.ForLLM)
	require.Equal(t, true, loaded["success"], "the load succeeded")
	require.GreaterOrEqual(t, loaded["entries_loaded"], float64(1), "the load counts its entries")
	parityNavigate(t, registry, siteA.URL+"/account")
	require.Equal(t, j6Greet, j6StorageOf(t, registry, "j6greet"), "the page shows the loaded state again")
}

// j6FilesKeepingSecrets walks dir and reports how many files it read and
// whether any of them carries one of the plain secrets.
func j6FilesKeepingSecrets(t *testing.T, dir string, secrets ...string) (files int, leaked bool) {
	t.Helper()
	walkErr := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		files++
		for _, secret := range secrets {
			if strings.Contains(string(data), secret) {
				leaked = true
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walking %s: %v", dir, walkErr)
	}
	return files, leaked
}

// TestParity_S023_8_DeleteWhileSignedIn_M71 — deleting the stored copy while
// this browser is still signed in says so (M-71) and the page still shows
// the sign-in; the clear afterwards signs out.
func TestParity_S023_8_DeleteWhileSignedIn_M71(t *testing.T) {
	siteA := j6StateServer(t)
	store := j6UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	aSite, aErr := credentials.WebsiteOf(siteA.URL)
	require.NoError(t, aErr)

	parityNavigate(t, registry, siteA.URL+"/signin")
	parityNavigate(t, registry, siteA.URL+"/account")
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "save", "name": "shop"})
	require.False(t, res.IsError, "fixture save; got: %s", res.ForLLM)

	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "delete", "name": "shop"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "delete answers success; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, `the saved copy "shop" is deleted.`, "M-71's first half")
	require.Contains(t, res.ForLLM, "This browser is still signed in to "+aSite, "M-71 names the site")
	require.Contains(t, res.ForLLM, `use action "clear" there to sign out.`, "M-71's advice")
	require.NotContains(t, res.ForLLM, j6CookieVal, "the result never carries contents")

	require.Equal(t, j6Greet, j6StorageOf(t, registry, "j6greet"), "still signed in after the delete")

	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "clear"})
	require.False(t, res.IsError, "clear succeeds; got: %s", res.ForLLM)
	parityNavigate(t, registry, siteA.URL+"/account")
	require.NotEqual(t, j6Greet, j6StorageOf(t, registry, "j6greet"), "the clear signed the browser out")
}

// TestParity_S023_10_SiteOver5MB_M38 — a site holding 6 MB in local storage
// is not saved (M-38) and nothing is stored.
func TestParity_S023_10_SiteOver5MB_M38(t *testing.T) {
	siteBig := j6BigServer(t)
	store := j6UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)

	// Positive control: saving a small site works and the list shows it, so
	// the empty list below could have seen the difference.
	siteA := j6StateServer(t)
	parityNavigate(t, registry, siteA.URL+"/signin")
	parityNavigate(t, registry, siteA.URL+"/account")
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "save", "name": "small"})
	require.False(t, res.IsError, "positive control save; got: %s", res.ForLLM)

	parityNavigate(t, registry, siteBig.URL+"/")
	// Positive control: the 6 MB are really in local storage (two million
	// three-byte characters), so the save below had something over the cap
	// to refuse — and Chrome's quota did not quietly eat the page's write.
	// A refused write would show the page's J6-STORE-FAILED title marker.
	stored := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "String((localStorage.getItem('j6big') || '').length) + '|' + document.title"})
	require.NotNil(t, stored)
	require.False(t, stored.IsError, "reading the stored size must succeed; got: %s", stored.ForLLM)
	require.Contains(t, stored.ForLLM, "2000000",
		"positive control: the over-cap value is really stored, so the save below had it to refuse")
	require.NotContains(t, stored.ForLLM, "J6-STORE-FAILED",
		"positive control: the page stored its value; the marker would say Chrome refused it")

	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login",
		map[string]any{"action": "save", "name": "bigsite"})
	require.NotNil(t, res)
	require.True(t, res.IsError, "the over-cap site is refused")
	require.Contains(t, res.ForLLM, "the login of this site is larger than 5 MB and was not saved.",
		"M-38, word for word")

	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "list"})
	logins, _ := decodeJSON(t, res.ForLLM)["logins"].([]any)
	require.Len(t, logins, 1, "nothing was stored for the over-cap site; only the positive control remains")
	first, _ := logins[0].(map[string]any)
	require.Equal(t, "small", first["name"], "the remaining login is the positive control's")
}

// TestParity_S023_9_HeldSlotSecondLoad_M74 — the spec's forced half: while a
// first save or load holds the workspace browser, a second one waits and is
// then refused with M-74.
func TestParity_S023_9_HeldSlotSecondLoad_M74(t *testing.T) {
	store := j6UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)

	// Hold the one-at-a-time slot of this workspace's browser (the forced
	// first load).
	done, holdErr := oneLoginAtATime(context.Background(), testKey)
	require.NoError(t, holdErr, "fixture: hold the login slot")
	defer done()

	res := j5ExecAsAgent(t, registry, "agent-b", "browser_login",
		map[string]any{"action": "load", "name": "shop"})
	require.NotNil(t, res)
	require.True(t, res.IsError, "the second load is refused while the first holds the browser")
	require.Contains(t, res.ForLLM,
		"another agent is saving or loading a login in this browser. Nothing was done. Try again in a moment.",
		"M-74, word for word")
}

// TestParity_S024_11_ChannelTurn_TypesSavedLogin — covers S-024.11. Two
// runs in a turn started by a message from a chat channel: an agent without
// a login of its own is refused with M-40 and nothing is typed; the agent
// with the login types both fields from it, signs in, and the account page
// shows the greeting. The spec lets a saved
// login be typed in a channel turn, by the agent and its helpers; the
// earlier refusal of such turns is gone from these rows.
func TestParity_S024_11_ChannelTurn_TypesSavedLogin(t *testing.T) {
	pages := parityPages(t)
	store := j6UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginUsable, true)
	site, siteErr := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, siteErr, "fixture: the pages server is a website")

	t.Run("agent without a login", func(t *testing.T) {
		parityNavigate(t, registry, pages.MainURL("/login"))
		// The channel rides the call, the way a real conversation's call
		// arrives: ExecuteWithContext stamps channel and chat into the
		// context itself, so a channel pre-set on the context is replaced,
		// never read.
		ctx := tools.WithAgentID(parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID), "agent-b")
		res := registry.ExecuteWithContext(ctx, "browser_type",
			map[string]any{"selector": "#username", "saved_login": "password"}, "discord", "chat-j6", nil)
		require.NotNil(t, res)
		require.True(t, res.IsError, "agent B has no login of its own; got: %s", res.ForLLM)
		require.Equal(t,
			"browser_type: no login is saved for "+site+". Ask for it now with request_secret and website \""+site+
				"\"; you go on after the person has answered.",
			res.ForLLM, "M-40, word for word, with the tool's own prefix; got: %s", res.ForLLM)
		require.Equal(t, 0, j5CountEvents(t, auditCap, audit.EventBrowserPasswordFilled), "nothing was typed")
	})

	t.Run("agent with the login", func(t *testing.T) {
		// The login carries the one pair the page server accepts, so the
		// accepted sign-in below proves the saved values were typed.
		j6CommitAgentLogin(t, store, "j6-channel", "agent-a", site, "Main account",
			browserpages.LoginUser, browserpages.LoginPassword)
		parityNavigate(t, registry, pages.MainURL("/login"))
		ctx := tools.WithAgentID(parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID), "agent-a")
		res := registry.ExecuteWithContext(ctx, "browser_type",
			map[string]any{"fields": []any{
				map[string]any{"selector": "#username", "saved_login": "username"},
				map[string]any{"selector": "#password", "saved_login": "password"},
			}}, "discord", "chat-j6", nil)
		require.NotNil(t, res)
		require.False(t, res.IsError, "both fields are typed from the saved login; got: %s", res.ForLLM)
		res = registry.ExecuteWithContext(ctx, "browser_click",
			map[string]any{"selector": "#signin"}, "discord", "chat-j6", nil)
		require.NotNil(t, res)
		require.False(t, res.IsError, "the sign-in goes through; got: %s", res.ForLLM)

		// The page server received the saved sign-in exactly once, with the
		// saved values, accepted.
		require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
			10*time.Second, 50*time.Millisecond, "the sign-in attempt reached the page server")
		attempt := pages.Of("login")[0]
		require.True(t, attempt.Bool("ok"), "the saved credentials are accepted by the page")
		require.Equal(t, browserpages.LoginUser, attempt.Str("username"), "the saved user name was typed")

		// The account page greets a signed-in browser.
		parityNavigate(t, registry, pages.MainURL("/account"))
		res = registry.ExecuteWithContext(ctx, "browser_get_text",
			map[string]any{"selector": "body"}, "discord", "chat-j6", nil)
		require.NotNil(t, res)
		require.False(t, res.IsError, "got: %s", res.ForLLM)
		require.Contains(t, res.ForLLM, "Hello Mia", "the account page shows the greeting; got: %s", res.ForLLM)
	})
}

// TestParity_S024_22_HelperTypesOwnLogin — covers S-024.22: a helper with a
// login of its own, in a turn started by a message from a chat channel,
// types its own login and signs in. Helpers use their own logins, never the
// main agent's: both agents hold a login for the site with different user
// names, and the page server's record shows the helper's own user name was
// typed.
func TestParity_S024_22_HelperTypesOwnLogin(t *testing.T) {
	pages := parityPages(t)
	store := j6UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	site, siteErr := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, siteErr, "fixture: the pages server is a website")
	// The discriminator: the main agent's login holds values the page
	// server rejects, the helper's own login holds the one accepted pair —
	// an accepted sign-in can only have come from the helper's own login.
	j6CommitSiteLogin(t, store, "j6-helper-main", "agent-a", site, "Main account", "j6-main-pw-Xk7n")
	j6CommitAgentLogin(t, store, "j6-helper-own", "helper-a", site, "Main account",
		browserpages.LoginUser, browserpages.LoginPassword)

	parityNavigate(t, registry, pages.MainURL("/login"))
	ctx := tools.WithAgentID(parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID), "helper-a")
	res := registry.ExecuteWithContext(ctx, "browser_type",
		map[string]any{"fields": []any{
			map[string]any{"selector": "#username", "saved_login": "username"},
			map[string]any{"selector": "#password", "saved_login": "password"},
		}}, "discord", "chat-j6", nil)
	require.NotNil(t, res)
	require.False(t, res.IsError, "the helper types its own login; got: %s", res.ForLLM)
	res = registry.ExecuteWithContext(ctx, "browser_click",
		map[string]any{"selector": "#signin"}, "discord", "chat-j6", nil)
	require.NotNil(t, res)
	require.False(t, res.IsError, "the sign-in goes through; got: %s", res.ForLLM)

	require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
		10*time.Second, 50*time.Millisecond, "the sign-in attempt reached the page server")
	attempt := pages.Of("login")[0]
	require.True(t, attempt.Bool("ok"), "the helper's own credentials are accepted by the page")
	require.Equal(t, browserpages.LoginUser, attempt.Str("username"),
		"the helper's own login was typed (the page's accepted user name; the helper's is the only login whose password the page accepts), never the main agent's")

	parityNavigate(t, registry, pages.MainURL("/account"))
	res = registry.ExecuteWithContext(ctx, "browser_get_text",
		map[string]any{"selector": "body"}, "discord", "chat-j6", nil)
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Hello Mia", "the account page shows the greeting; got: %s", res.ForLLM)
}

// TestParity_S024_20_RuleServedLogin_M97 — covers S-024.20: a saved login
// is only typed into the real website. When the login page comes from a
// rule in the call's answers, the fill is refused with M-97, nothing is
// typed, and the real site never saw a sign-in; the same page without the
// rule gets the login. A rule that only blocks a request (the page's
// picture) is no rule-served page: the real page gets the login.
func TestParity_S024_20_RuleServedLogin_M97(t *testing.T) {
	pages := parityPages(t)
	store := j6UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginUsable, true)
	site, siteErr := credentials.WebsiteOf(pages.MainURL("/login"))
	require.NoError(t, siteErr, "fixture: the pages server is a website")
	// The login carries the one pair the page server accepts, so the two
	// accepted sign-ins below prove the saved values were typed.
	j6CommitAgentLogin(t, store, "j6-rule", "agent-a", site, "Main account",
		browserpages.LoginUser, browserpages.LoginPassword)
	form := `<html><body><img src="/banner.png" alt=""><form id="login" action="/signin" method="post">` +
		`<input id="username" name="username"><input id="password" name="password" type="password">` +
		`<button id="signin" type="submit">Sign in</button></form></body></html>`

	t.Run("page from the rule", func(t *testing.T) {
		res := parityExec(t, registry, "browser_navigate", map[string]any{
			"url": pages.MainURL("/login"),
			"answers": []any{map[string]any{
				"address": pages.MainURL("/login"), "type": "text/html", "body": form,
			}},
		})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the rule-served page opens; got: %s", res.ForLLM)
		res = j5ExecAsAgent(t, registry, "agent-a", "browser_type",
			map[string]any{"selector": "#password", "saved_login": "password"})
		require.NotNil(t, res)
		require.True(t, res.IsError, "a page the rule serves gets no saved login; got: %s", res.ForLLM)
		require.Contains(t, res.ForLLM,
			"browser_type: this page, or a part of it, comes from your own network rule, "+
				"not from the real website. The saved login was not typed. Remove the rule, "+
				"open the page again, and tell the person about it.",
			"M-97, word for word, with the tool's own prefix; got: %s", res.ForLLM)
		require.Equal(t, 0, j5CountEvents(t, auditCap, audit.EventBrowserPasswordFilled), "nothing was typed")
		require.Empty(t, pages.Of("login"), "the real site received no sign-in")
	})

	t.Run("the same page without the rule", func(t *testing.T) {
		res := parityExec(t, registry, "browser_navigate", map[string]any{
			"url": pages.MainURL("/login"), "answers": []any{},
		})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the real page opens; got: %s", res.ForLLM)
		res = j5ExecAsAgent(t, registry, "agent-a", "browser_type",
			map[string]any{"fields": []any{
				map[string]any{"selector": "#username", "saved_login": "username"},
				map[string]any{"selector": "#password", "saved_login": "password"},
			}})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the real page gets the login; got: %s", res.ForLLM)
		res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#signin"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the sign-in goes through; got: %s", res.ForLLM)
		require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
			10*time.Second, 50*time.Millisecond, "the real site received the sign-in")
		require.True(t, pages.Of("login")[0].Bool("ok"), "the saved credentials are accepted by the page")
	})

	t.Run("a rule that only blocks the picture", func(t *testing.T) {
		// A rule that only refuses a request the page makes (its picture)
		// does not serve any page part: the open page is the real website's,
		// so the saved login is typed and the sign-in goes through.
		res := parityExec(t, registry, "browser_navigate", map[string]any{
			"url": pages.MainURL("/login"),
			"answers": []any{map[string]any{
				"address": pages.MainURL("/banner.png"), "fail": true,
			}},
		})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the real page opens; got: %s", res.ForLLM)
		res = j5ExecAsAgent(t, registry, "agent-a", "browser_type",
			map[string]any{"fields": []any{
				map[string]any{"selector": "#username", "saved_login": "username"},
				map[string]any{"selector": "#password", "saved_login": "password"},
			}})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the blocked picture is no reason to refuse the fill; got: %s", res.ForLLM)
		before := len(pages.Of("login"))
		res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#signin"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "the sign-in goes through; got: %s", res.ForLLM)
		require.Eventually(t, func() bool { return len(pages.Of("login")) == before+1 },
			10*time.Second, 50*time.Millisecond, "the real site received the sign-in")
		require.True(t, pages.Of("login")[before].Bool("ok"), "the saved credentials are accepted by the page")
	})
}

// TestParity_S024_78_Frame_FormLivesInFrame — a form inside a frame belongs
// to the frame's own page: a login for the first site is refused with M-41
// naming the frame's site (S-024.7), a login for the frame's own site is
// typed (S-024.8). Each half holds one login, the one its spec row gives the
// agent — no login_label: the spec's call is the frame of S-024.4's call.
func TestParity_S024_78_Frame_FormLivesInFrame(t *testing.T) {
	form := j6FrameFormServer(t) // the second site: <input id="pw">
	host := j6FrameHostServer(t, form.URL+"/pay")
	store := j6UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginUsable, true)
	hostSite, hostErr := credentials.WebsiteOf(host.URL)
	require.NoError(t, hostErr)
	formSite, formErr := credentials.WebsiteOf(form.URL)
	require.NoError(t, formErr)

	// S-024.7 — the stored login is for the host site; the field lives in
	// the frame of the second site: M-41 with the frame's site, field empty.
	j6CommitSiteLogin(t, store, "j6-frame-a", "agent-a", hostSite, "Main account", "j6-frame-host-pw-Wq8z")
	parityNavigate(t, registry, host.URL+"/login")
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_type", parityArgs(t, map[string]any{
		"selector": "#pw", "frame": "Pay",
		"saved_login": "password",
	}))
	require.NotNil(t, res)
	require.True(t, res.IsError, "the host site's login is refused on the frame's page")
	require.Contains(t, res.ForLLM, "the open page is "+formSite, "M-41 names the frame's site")
	require.Contains(t, res.ForLLM, `the login "Main account" is for `+hostSite, "M-41 names the login's site")
	require.Contains(t, res.ForLLM, "Nothing was typed.", "M-41's tail")
	require.Contains(t, res.ForLLM, "no login is saved for "+formSite, "M-41 then M-40")
	require.Equal(t, 0, j5CountEvents(t, auditCap, audit.EventBrowserPasswordFilled),
		"the field stays empty: no fill was delivered")

	// S-024.8 — the frame's own login is typed into the frame's field.
	j6CommitSiteLogin(t, store, "j6-frame-b", "agent-a", formSite, "Frame account", "j6-frame-form-pw-Vn3m")
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_type", parityArgs(t, map[string]any{
		"selector": "#pw", "frame": "Pay",
		"saved_login": "password",
	}))
	require.NotNil(t, res)
	require.False(t, res.IsError, "the frame's own login is typed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "filled", "the result says the field was filled")
	require.Equal(t, 1, j5CountEvents(t, auditCap, audit.EventBrowserPasswordFilled),
		"exactly one password-filled entry, for the frame's fill")
	for _, entry := range auditCap.entries(t) {
		if entry["event"] != audit.EventBrowserPasswordFilled {
			continue
		}
		details, _ := entry["details"].(map[string]any)
		require.Equal(t, formSite, details["site"], "the fill's site is the frame's own page")
		require.NotContains(t, entryString(entry), "j6-frame-form-pw-Vn3m", "no password in the audit entry")
	}
}

// entryString renders one audit entry for value sweeps.
func entryString(entry map[string]any) string {
	data, _ := json.Marshal(entry)
	return string(data)
}

// TestParity_S024_5_LoginPageRedirected_M41 — covers S-024.5: /login
// redirects to the second site before the call, so the open page IS the
// second site; the first site's login is refused with M-41 naming the second
// site, and the second site received nothing.
func TestParity_S024_5_LoginPageRedirected_M41(t *testing.T) {
	second := j6FrameFormServer(t) // the second site: the redirect's target
	redirector := j6RedirectLoginServer(t, second.URL+"/pay")
	store := j6UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginUsable, true)
	firstSite, firstErr := credentials.WebsiteOf(redirector.URL)
	require.NoError(t, firstErr)
	secondSite, secondErr := credentials.WebsiteOf(second.URL)
	require.NoError(t, secondErr)
	j6CommitSiteLogin(t, store, "j6-redirect", "agent-a", firstSite, "Main account", "j6-redirect-pw-Tq6w")

	parityNavigate(t, registry, redirector.URL+"/login")
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_type", parityArgs(t, map[string]any{
		"selector": "#pw", "saved_login": "password",
	}))
	require.NotNil(t, res)
	require.True(t, res.IsError, "the login of the gone page's site is refused")
	require.Contains(t, res.ForLLM, "the open page is "+secondSite, "M-41 names the second site")
	require.Contains(t, res.ForLLM, `the login "Main account" is for `+firstSite, "M-41 names the login's site")
	require.Contains(t, res.ForLLM, "Nothing was typed.", "nothing was typed")
	require.Contains(t, res.ForLLM, "no login is saved for "+secondSite, "M-41 then M-40")
	require.Equal(t, 0, j5CountEvents(t, auditCap, audit.EventBrowserPasswordFilled),
		"nothing was received there: no fill was delivered")
}
