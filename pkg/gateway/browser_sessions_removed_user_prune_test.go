package gateway

// browser_sessions_removed_user_prune_test.go — C-1 "A removed user":
// entries of a user who no longer exists in config.json are refused at
// authentication and pruned at the store's next write. These rows pin what
// that prune must and must not do to what the removed user left open, and
// what it must leave alone for users that still exist.
//
// The rows use a two-account fixture whose config.json is rewritten on disk
// WITHOUT the removed account while the gateway is running: the running
// settings still list both accounts, so the only account source the prune
// can consult is the disk file. A failure here could also mean the prune
// asked the running settings instead of the disk (the lock-order guard
// of issue #1096), not only that grants were not revoked.
//
// Rows and their required behaviour (spec C-1 "A removed user"; issue #1096):
//   1. TestRemovedUserPreviewLinkRefusedAfterPrune — the prune must end the
//      removed account's sign-ins through the normal end path: FR-092 makes
//      every cause that ends sign-ins revoke the sign-in's preview grants,
//      so a preview link the removed browser opened must be refused after
//      the prune, the way revoked grants are refused.
//   2. TestRemovedUserConnectionClosedByPeriodicCheckAfterPrune — once the
//      prune publishes the set without the removed account's ids, the
//      periodic socket check (C-1 item 4, 500 ms cadence) must find each
//      open socket's id absent from the published set and close it; the row
//      bounds that at 2 s.
//   3. TestPruneKeepsOtherUsersConnectionAndPreviewLink — a guard: only the
//      removed account's sign-ins end; an account still in config.json
//      keeps its open connection and its preview links through the same
//      prune.
//   4. TestRemovedUserPreviewLinkRefusedAfterPruneViaEnd — the same refusal
//      required when the prune is triggered through the store's end path
//      (the removed account's other browser signs out via the real logout
//      endpoint, Tx.End): that write must prune the account's remaining
//      sign-ins and end them the same way.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	laneCPruneRemovedUser = "removeduser"
	laneCPruneKeptUser    = "keptuser"
	laneCPruneWS          = "lanecprunews"
	laneCPruneDoc         = "doc.html"
	laneCPruneDocBody     = "<html><body>lanec prune fixture document</body></html>"
)

// laneCPruneStartGateway boots the harness gateway with two accounts and
// their staged sign-ins, the production endpoint registration (the Library
// preview routes included) and the chat WebSocket route, CSRF-wired exactly
// as the boot does it.
func laneCPruneStartGateway(t *testing.T, home string, entriesByUser map[string][]laneCSignInEntry) (*httptest.Server, *restAPI, map[string]*laneCBrowser) {
	t.Helper()
	laneCFreshAuthLimiters(t)
	laneCWriteSessionsFileUsers(t, home, entriesByUser)
	cfg := laneCPruneTwoUserConfig(home, laneCPruneRemovedUser, laneCPruneKeptUser)
	// config.json must be on disk before the gateway starts: the sign-in
	// that triggers the prune reads it (C-1 "A removed user": the prune asks
	// whether the account still exists in config.json on disk).
	laneCWriteConfig(t, home, cfg)
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(home),
		homePath:      home,
		taskStore:     task.New(home + "/tasks"),
	}
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	mux.Handle("/api/v1/chat/ws", newWSHandler(msgBus, al, ""))
	csrfMW := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		middleware.WithClientIPFunc(api.clientIPWithLiveFallback),
	)
	srv := httptest.NewServer(csrfMW(mux))
	t.Cleanup(srv.Close)
	browsers := make(map[string]*laneCBrowser, len(entriesByUser))
	for _, entries := range entriesByUser {
		for _, e := range entries {
			browsers[e.ID] = laneCBrowserFromEntry(t, srv, e)
		}
	}
	return srv, api, browsers
}

// laneCPruneTwoUserConfig is the two-account fixture settings (both accounts
// in the RUNNING settings; the disk file is written from the same value).
func laneCPruneTwoUserConfig(home string, usernames ...string) *config.Config {
	cfg := laneCFixtureConfig(home)
	cfg.Gateway.Users = cfg.Gateway.Users[:0]
	for _, name := range usernames {
		hash, err := bcrypt.GenerateFromPassword([]byte(laneCPassword), bcrypt.MinCost)
		if err != nil {
			panic(err)
		}
		cfg.Gateway.Users = append(cfg.Gateway.Users, config.UserConfig{Username: name, PasswordHash: string(hash)})
	}
	return cfg
}

// laneCPruneWriteConfigUsers rewrites config.json on disk with only the named
// accounts — the removal step: the running settings are not reloaded, so the
// account is removed from the disk file alone (C-1 "A removed user").
func laneCPruneWriteConfigUsers(t *testing.T, home string, usernames ...string) {
	t.Helper()
	cfg := laneCPruneTwoUserConfig(home, usernames...)
	laneCWriteConfig(t, home, cfg)
}

// laneCPruneLogin signs one fixture account in through the real login
// endpoint. The login limiter is reset first (the per-test-limiter
// convention of the auth-limiter tests): the limiter is not under test here.
func laneCPruneLogin(t *testing.T, srv *httptest.Server, username string) {
	t.Helper()
	globalLoginLimiter = newLoginRateLimiter()
	res := laneCPrunePost(t, srv, "/api/v1/auth/login", map[string]any{
		"username": username, "password": laneCPassword,
	})
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode,
		"the kept account's sign-in must succeed: it is the store write whose prepare step runs the prune")
}

// laneCPrunePost posts one JSON request without cookies (no session), so it
// is safe for the sign-in and mint endpoints whose authentication comes from
// the body or the token.
func laneCPrunePost(t *testing.T, srv *httptest.Server, path string, body any) *http.Response {
	t.Helper()
	return laneCPruneDo(t, srv, http.MethodPost, path, body)
}

func laneCPruneDo(t *testing.T, srv *httptest.Server, method, path string, body any) *http.Response {
	t.Helper()
	var req *http.Request
	if body != nil {
		req = laneCPruneJSONRequest(t, method, srv.URL+path, body)
	} else {
		var err error
		req, err = http.NewRequest(method, srv.URL+path, nil)
		require.NoError(t, err)
	}
	res, err := srv.Client().Do(req)
	require.NoError(t, err, "%s %s transport error", method, path)
	return res
}

// laneCPruneMintLibrary mints one Library preview grant through the real
// endpoint with the browser's own session and returns the preview path the
// mint hands out.
func laneCPruneMintLibrary(t *testing.T, b *laneCBrowser) string {
	t.Helper()
	res := b.do(http.MethodPost, "/api/v1/library/preview-token", map[string]any{
		"workspace_id": laneCPruneWS, "path": laneCPruneDoc, "scope": "file",
	}, true)
	defer res.Body.Close()
	require.Equal(t, http.StatusCreated, res.StatusCode,
		"the fixture sign-in must authenticate to mint its Library preview grant")
	m := laneCDecode(t, res)
	url, _ := m["url"].(string)
	require.NotEmpty(t, url, "the Library mint must return the preview url")
	return url
}

// laneCPruneGetPath GETs a minted preview path the way a browser does: a
// bare, unauthenticated request (the token travels in the path).
func laneCPruneGetPath(t *testing.T, srv *httptest.Server, path string) (int, string) {
	t.Helper()
	res := laneCPruneDo(t, srv, http.MethodGet, path, nil)
	defer res.Body.Close()
	return res.StatusCode, laneCReadBody(t, res)
}

// laneCPruneWriteWorkspaceFixture stages the fixture workspace the way the
// mint route finds it: the workspace record file the mint's workspace.Exists
// check reads (workspaces/<id>.json) and the document the Library grant
// serves in the workspace's work tree.
func laneCPruneWriteWorkspaceFixture(t *testing.T, home string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces"), 0o700),
		"the workspaces record directory must exist before the record is written")
	require.NoError(t, os.WriteFile(filepath.Join(home, "workspaces", laneCPruneWS+".json"), []byte("{}"), 0o600),
		"the fixture workspace record must exist (the mint route checks workspace.Exists)")
	dir, err := workspace.SafeWorkDir(home, laneCPruneWS)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(dir, 0o700), "the work tree must exist before the document is written")
	require.NoError(t, os.WriteFile(filepath.Join(dir, laneCPruneDoc), []byte(laneCPruneDocBody), 0o600))
}

// laneCPruneEntries stages one live sign-in per account (issued an hour ago,
// well inside the 24-hour lifetime so expiry never interferes with the rows).
func laneCPruneEntries(t *testing.T) (map[string][]laneCSignInEntry, map[string]laneCSignInEntry) {
	t.Helper()
	byUser := map[string][]laneCSignInEntry{}
	byName := map[string]laneCSignInEntry{}
	for _, name := range []string{laneCPruneRemovedUser, laneCPruneKeptUser} {
		e := laneCMintEntry(laneCNewStoreID(t), time.Now().UTC().Add(-time.Hour), "Chrome on macOS", "desktop")
		byUser[name] = []laneCSignInEntry{e}
		byName[name] = e
	}
	return byUser, byName
}

// TestRemovedUserPreviewLinkRefusedAfterPrune — the removed account's preview
// link must stop working after the prune (FR-092: every cause that ends
// sign-ins revokes the sign-in's preview grants; C-1 "A removed user" makes
// the next store write such a cause for the removed account). The trigger is
// a sign-in of the account that still exists, whose write cannot revoke the
// removed account's grants by itself; the row first proves the SAME link
// answers 200 before the removal, so a failure is the refusal missing after
// the prune and nothing else.
func TestRemovedUserPreviewLinkRefusedAfterPrune(t *testing.T) {
	home := t.TempDir()
	entriesByUser, byName := laneCPruneEntries(t)
	srv, api, browsers := laneCPruneStartGateway(t, home, entriesByUser)
	laneCPruneWriteWorkspaceFixture(t, home)

	removed := browsers[byName[laneCPruneRemovedUser].ID]
	libURL := laneCPruneMintLibrary(t, removed)

	// The link works before the removal: 200 with the granted bytes.
	status, body := laneCPruneGetPath(t, srv, libURL)
	require.Equal(t, http.StatusOK, status,
		"the freshly minted preview link must serve before the account is removed")
	require.Contains(t, body, laneCPruneDocBody, "the served bytes must be the granted document")

	// The removal: the disk file alone loses the account; the running
	// settings keep listing it.
	laneCPruneWriteConfigUsers(t, home, laneCPruneKeptUser)

	// The next store write (the kept account's sign-in) runs the prune.
	laneCPruneLogin(t, srv, laneCPruneKeptUser)

	// The prune ran and dropped exactly the removed account.
	store := api.signInStore()
	require.Nil(t, store.Get(byName[laneCPruneRemovedUser].ID),
		"the removed account's entry must be pruned at the store's next write")
	require.NotNil(t, store.Get(byName[laneCPruneKeptUser].ID),
		"the kept account's entry must survive the prune")

	// The oracle: the same link is refused afterwards, as an unknown grant is.
	status, body = laneCPruneGetPath(t, srv, libURL)
	require.Equal(t, http.StatusNotFound, status,
		"the removed account's preview link still answers %d after the account was "+
			"removed: the prune must end the sign-in through the end path, which revokes "+
			"its preview grants (FR-092 via C-1 \"A removed user\", issue #1096), and the "+
			"link must then be refused the way revoked grants are refused", status)
	require.NotContains(t, body, laneCPruneDocBody,
		"the refusal must not carry the granted bytes")
}

// TestRemovedUserConnectionClosedByPeriodicCheckAfterPrune — the removed
// account's open live connection must be closed soon after the prune: the
// periodic check (C-1 item 4) reads the published set and closes each socket
// whose id it no longer holds. The check's cadence is 500 ms; the 2 s bound
// is the row's own margin over that cadence.
func TestRemovedUserConnectionClosedByPeriodicCheckAfterPrune(t *testing.T) {
	home := t.TempDir()
	entriesByUser, byName := laneCPruneEntries(t)
	srv, api, _ := laneCPruneStartGateway(t, home, entriesByUser)

	conn := laneCDialChatSocket(t, srv, laneCCookieValue(byName[laneCPruneRemovedUser]))
	laneCWaitRegisteredSockets(t, api, byName[laneCPruneRemovedUser].ID, 1,
		"the removed account's open connection")

	laneCPruneWriteConfigUsers(t, home, laneCPruneKeptUser)
	laneCPruneLogin(t, srv, laneCPruneKeptUser)
	store := api.signInStore()
	require.Nil(t, store.Get(byName[laneCPruneRemovedUser].ID),
		"the removed account's entry must be pruned at the store's next write")

	res := laneCDrainUntilClose(t, conn, 2*time.Second)
	require.True(t, res.ClosedBySrv,
		"the removed account's open connection was still open 2 s after the prune — "+
			"the periodic check must close sockets whose id the published set no "+
			"longer holds (C-1 item 4, issue #1096)")
}

// TestPruneKeepsOtherUsersConnectionAndPreviewLink — the prune ends only the
// removed account's sign-ins: an account still in config.json keeps its open
// live connection and its preview links through the same store write
// (C-1 "A removed user" is scoped to accounts that no longer exist). A fix
// that revokes or closes too much fails this row.
func TestPruneKeepsOtherUsersConnectionAndPreviewLink(t *testing.T) {
	home := t.TempDir()
	entriesByUser, byName := laneCPruneEntries(t)
	srv, api, browsers := laneCPruneStartGateway(t, home, entriesByUser)
	laneCPruneWriteWorkspaceFixture(t, home)

	kept := browsers[byName[laneCPruneKeptUser].ID]
	keptURL := laneCPruneMintLibrary(t, kept)
	keptConn := laneCDialChatSocket(t, srv, laneCCookieValue(byName[laneCPruneKeptUser]))
	laneCWaitRegisteredSockets(t, api, byName[laneCPruneKeptUser].ID, 1,
		"the kept account's open connection")

	// Both controls before the removal: the kept account's link serves and
	// its connection is open.
	status, _ := laneCPruneGetPath(t, srv, keptURL)
	require.Equal(t, http.StatusOK, status,
		"the kept account's preview link must serve before the prune")

	laneCPruneWriteConfigUsers(t, home, laneCPruneKeptUser)
	laneCPruneLogin(t, srv, laneCPruneKeptUser)
	store := api.signInStore()
	require.Nil(t, store.Get(byName[laneCPruneRemovedUser].ID),
		"the removed account's entry must be pruned at the store's next write")
	require.NotNil(t, store.Get(byName[laneCPruneKeptUser].ID),
		"the kept account's entry must survive the prune")

	// The kept account's connection stays open: no close arrives within the
	// same 2 s window the removed account's close must land in.
	res := laneCDrainUntilClose(t, keptConn, 2*time.Second)
	require.True(t, res.TimedOut,
		"the prune must not close the kept account's live connection (only the removed "+
			"account's sign-ins end); the connection was closed by the server instead")

	// The kept account's link still serves the granted bytes.
	status, body := laneCPruneGetPath(t, srv, keptURL)
	require.Equal(t, http.StatusOK, status,
		"the kept account's preview link must keep working after the prune")
	require.Contains(t, body, laneCPruneDocBody,
		"the kept account's link must still serve the granted bytes")
}

// TestRemovedUserPreviewLinkRefusedAfterPruneViaEnd — the same required
// refusal, triggered through the store's end path: the removed account's
// OTHER browser signs out through the real logout endpoint, and that write
// must prune the account's remaining sign-ins (C-1 "A removed user" puts the
// prune at the store's next write, whatever write it is). The trigger cannot
// revoke the link being checked by itself: the logout ends only the
// signing-out sign-in, whose grants are keyed to that sign-in, so a failure
// here is the prune's missing grant revocation and nothing else.
func TestRemovedUserPreviewLinkRefusedAfterPruneViaEnd(t *testing.T) {
	home := t.TempDir()
	// Two sign-ins for the removed account (one mints the link, the other
	// signs out), one for the kept account.
	entries := map[string][]laneCSignInEntry{
		laneCPruneRemovedUser: {
			laneCMintEntry(laneCNewStoreID(t), time.Now().UTC().Add(-time.Hour), "Chrome on macOS", "desktop"),
			laneCMintEntry(laneCNewStoreID(t), time.Now().UTC().Add(-time.Hour), "Firefox on Linux", "desktop"),
		},
		laneCPruneKeptUser: {
			laneCMintEntry(laneCNewStoreID(t), time.Now().UTC().Add(-time.Hour), "Chrome on macOS", "desktop"),
		},
	}
	srv, api, browsers := laneCPruneStartGateway(t, home, entries)
	laneCPruneWriteWorkspaceFixture(t, home)

	linkBrowser := browsers[entries[laneCPruneRemovedUser][0].ID]
	outBrowser := browsers[entries[laneCPruneRemovedUser][1].ID]

	libURL := laneCPruneMintLibrary(t, linkBrowser)

	// The link works before the removal and the sign-out: 200 with the
	// granted bytes.
	status, body := laneCPruneGetPath(t, srv, libURL)
	require.Equal(t, http.StatusOK, status,
		"the freshly minted preview link must serve before the account is removed")
	require.Contains(t, body, laneCPruneDocBody, "the served bytes must be the granted document")

	// The removal: the disk file alone loses the account; the running
	// settings keep listing it.
	laneCPruneWriteConfigUsers(t, home, laneCPruneKeptUser)

	// The trigger: the removed account's other browser signs out through the
	// real endpoint (the store's end path). Its write runs the prune. The
	// contract's only success answer is 204, "Signed out and the removal
	// saved" — the saved removal is the write this row rides.
	res := outBrowser.do(http.MethodPost, "/api/v1/auth/logout", nil, true)
	defer res.Body.Close()
	require.Equal(t, http.StatusNoContent, res.StatusCode,
		"the removed account's other browser must be able to sign out: its sign-out is "+
			"the write whose end path runs the prune")

	// The prune ran and dropped the whole removed account.
	store := api.signInStore()
	require.Nil(t, store.Get(entries[laneCPruneRemovedUser][0].ID),
		"the removed account's remaining sign-in must be pruned at the sign-out's write")
	require.Nil(t, store.Get(entries[laneCPruneRemovedUser][1].ID),
		"the signing-out sign-in must be ended by its own sign-out")
	require.NotNil(t, store.Get(entries[laneCPruneKeptUser][0].ID),
		"the kept account's sign-in must survive the prune")

	// The oracle: the same link is refused afterwards, as an unknown grant is.
	status, body = laneCPruneGetPath(t, srv, libURL)
	require.Equal(t, http.StatusNotFound, status,
		"the removed account's preview link still answers %d after the account was "+
			"removed: the sign-out's write pruned the account's remaining sign-ins, and "+
			"that prune must end them through the end path, which revokes their preview "+
			"grants (FR-092 via C-1 \"A removed user\", issue #1096)", status)
	require.NotContains(t, body, laneCPruneDocBody,
		"the refusal must not carry the granted bytes")
}

// laneCPruneJSONRequest builds one JSON-bodied request for the cookie-free
// POSTs of these rows.
func laneCPruneJSONRequest(t *testing.T, method, url string, body any) *http.Request {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequest(method, url, bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	return req
}
