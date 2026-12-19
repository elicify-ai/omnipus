// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_lifecycle_test.go — RED tests for #1096 lane C:
// order 1  TestBrowserSessions_SecondSignInKeepsFirst
//
//	(spec BDD "Signing in on a second browser keeps the first", US-7 AS1)
//
// order 16 TestLogout_EndsOnlyThisBrowser / TestChangePassword_EndsAllBrowsersAndTokens
//
//	(spec BDD "Sign out ends only this browser", "A password change ends every sign-in"; Q2 A)
//
// order 20 TestLogin_REST1595CookieJars / TestLogin_BearerSurvivesBelowCap / TestLogin_FailedSaveKeepsState
//
//	(#1595 scenarios; R4-MAJ-003)
//
// order 33 TestBrowserSessions_OldSingleSlotGrantsNothing
//
//	(Chief Architect ruling 19 Dec 20:22Z; FR-077, FR-100, no migration — founder Q1 A)
//
// RED on release f1f192a7b6: there is one single-slot sign-in
// (UserConfig.SessionTokenHash), no browser_sessions.json store and no
// /auth/browser-sessions routes. Every failure below names that missing
// behaviour; no test passes on release.
package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// TestBrowserSessions_SecondSignInKeepsFirst — order 1. Browsers A and B of
// the same person stay signed in at once (US-7 AS1). RED: the second login
// overwrites the single session_token_hash slot, so A's next authenticated
// request answers 401, and GET /auth/browser-sessions (which must hold both
// rows) does not exist (404).
func TestBrowserSessions_SecondSignInKeepsFirst(t *testing.T) {
	home := t.TempDir()
	srv := laneCStartGateway(t, home)

	a := laneCLogin(t, srv)
	b := laneCLogin(t, srv)

	res := a.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK,
		"browser A must stay signed in after browser B signs in (US-7 AS1): "+
			"release keeps one session_token_hash slot, so B's login killed A's sign-in")
	rows := laneCDecode(t, res)
	sessions, _ := rows["sessions"].([]any)
	require.Len(t, sessions, 2, "the set must hold both browser sign-ins")

	resB := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resB.Body.Close()
	laneCRequireStatus(t, resB, http.StatusOK, "browser B must be signed in too")
}

// TestLogout_EndsOnlyThisBrowser — order 16, Q2 A. Sign out ends this browser
// only; B stays signed in. RED: A's sign-in was already destroyed by B's
// login (single slot), so A's POST /auth/logout answers 401 instead of 204.
func TestLogout_EndsOnlyThisBrowser(t *testing.T) {
	home := t.TempDir()
	srv := laneCStartGateway(t, home)

	a := laneCLogin(t, srv)
	b := laneCLogin(t, srv)

	res := a.do(http.MethodPost, "/api/v1/auth/logout", nil, true)
	defer res.Body.Close()
	// 204 is the unchanged logout contract (HandleLogout, FR-087 "keeps
	// revoking the presented bearer token as today"); the spec adds no status.
	laneCRequireStatus(t, res, http.StatusNoContent,
		"Sign out must end A's sign-in (Q2 A): on release B's login already ended A's, so logout answered 401")

	resA := a.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resA.Body.Close()
	laneCRequireStatus(t, resA, http.StatusUnauthorized, "A must be signed out after Sign out")

	resB := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resB.Body.Close()
	laneCRequireStatus(t, resB, http.StatusOK, "B must stay signed in (Q2 A: Sign out ends this browser only)")
}

// TestChangePassword_EndsAllBrowsersAndTokens — order 16. Local mode: a
// password change ends every browser sign-in and every app token (FR-083).
// RED: A's sign-in was already destroyed by B's login (single slot), so the
// change answers 401 before anything else can be asserted.
func TestChangePassword_EndsAllBrowsersAndTokens(t *testing.T) {
	home := t.TempDir()
	srv := laneCStartGatewayWithTokens(t, home, 1)
	scriptToken := laneCFixtureBearerRaw(0)

	a := laneCLogin(t, srv)
	b := laneCLogin(t, srv)

	// Wrong current password changes nothing (C-1 "Ending is ordered" item 2).
	resWrong := a.do(http.MethodPost, "/api/v1/auth/change-password",
		map[string]any{"current_password": "wrong", "new_password": "NewPass456!"}, true)
	defer resWrong.Body.Close()
	laneCRequireStatus(t, resWrong, http.StatusUnauthorized,
		"wrong current password must answer 401 and change nothing")
	resStillB := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resStillB.Body.Close()
	laneCRequireStatus(t, resStillB, http.StatusOK, "nothing may change on a wrong current password")
	resStillScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/auth/browser-sessions")
	defer resStillScript.Body.Close()
	laneCRequireStatus(t, resStillScript, http.StatusOK, "the script's token survives a wrong current password")

	// Right current password: A, B and the script are all signed out (FR-083).
	res := a.do(http.MethodPost, "/api/v1/auth/change-password",
		map[string]any{"current_password": laneCPassword, "new_password": "NewPass456!"}, true)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK,
		"password change must succeed: on release A's cookie was already killed by B's login")

	for _, c := range []*laneCBrowser{a, b} {
		res := c.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusUnauthorized, "every browser sign-in must end (FR-083)")
	}
	resScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/auth/browser-sessions")
	defer resScript.Body.Close()
	laneCRequireStatus(t, resScript, http.StatusUnauthorized, "every app token must end (FR-083)")
}

// TestLogin_REST1595CookieJars — order 20, #1595. A REST driver signed in by
// POST /auth/login keeps its session and CSRF cookies in its own jar; a
// browser signs in; the driver signs in again; after each step both answer 200
// (spec BDD "A REST driver's cookie sign-in survives a browser sign-in, and
// the other way round"). RED: the second sign-in destroys the driver's
// single-slot sign-in.
func TestLogin_REST1595CookieJars(t *testing.T) {
	home := t.TempDir()
	srv := laneCStartGateway(t, home)

	driver := laneCLogin(t, srv) // the #1595 REST driver, cookie jar 1

	res := driver.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, "driver's cookie request must work after its own login")

	// A browser signs in (jar 2)…
	laneCLogin(t, srv)
	resAfterBrowser := driver.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resAfterBrowser.Body.Close()
	laneCRequireStatus(t, resAfterBrowser, http.StatusOK,
		"#1595: a browser sign-in must not end the REST driver's cookie sign-in")

	// …and the driver signs in again.
	driver2 := laneCLogin(t, srv)
	resAgain := driver2.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resAgain.Body.Close()
	laneCRequireStatus(t, resAgain, http.StatusOK, "#1595: the driver's re-sign-in must work")
}

// TestLogin_BearerSurvivesBelowCap — order 20, #1595 bearer-cap rows. An app
// token survives a browser sign-in below the token cap; the cap still holds
// (MaxUserTokens = 10, unchanged by this package — spec FR-087). RED
// component: the browser sign-in must join the browser set
// (GET /auth/browser-sessions), which does not exist on release.
func TestLogin_BearerSurvivesBelowCap(t *testing.T) {
	cases := []struct {
		stored     int
		wantScript int
		note       string
	}{
		{stored: 1, wantScript: http.StatusOK, note: "below the cap"},
		{stored: 9, wantScript: http.StatusOK, note: "the login brings it to 10"},
		{stored: 10, wantScript: http.StatusUnauthorized, note: "cap evicts the oldest bearer token (the script's)"},
	}
	for _, tc := range cases {
		t.Run(tc.note, func(t *testing.T) {
			home := t.TempDir()
			srv := laneCStartGatewayWithTokens(t, home, tc.stored)
			scriptToken := laneCFixtureBearerRaw(0) // token 0 is the oldest (CreatedAt ascending)

			// The browser signs in through POST /auth/login.
			b := laneCLogin(t, srv)

			res := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
			defer res.Body.Close()
			require.Equal(t, tc.wantScript, res.StatusCode,
				"stored=%d: script's bearer request must answer %d (MaxUserTokens cap unchanged)",
				tc.stored, tc.wantScript)

			// Feature side: the browser's sign-in joined the set (one row).
			resList := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
			defer resList.Body.Close()
			laneCRequireStatus(t, resList, http.StatusOK,
				"the browser's sign-in must join the signed-in set; release has no /auth/browser-sessions route")
			rows := laneCDecode(t, resList)
			sessions, _ := rows["sessions"].([]any)
			require.Len(t, sessions, 1, "exactly the browser's sign-in is listed")
		})
	}
}

// TestLogin_FailedSaveKeepsState — order 20, R4-MAJ-003: a failed write of a
// sign-in leaves no half state. Both caps reached; in turn each of the two
// writes of a sign-in made to fail; the 11th browser signs in with the right
// password; memory, config.json, browser_sessions.json and every existing app
// token stay as they were; the answer is 500; no new sign-in or token works.
func TestLogin_FailedSaveKeepsState(t *testing.T) {
	// Subtest 1: the config.json write fails (read-only home) — runnable
	// without any seam: os.Chmod on the home directory.
	t.Run("config.json write fails via a read-only home", func(t *testing.T) {
		home := t.TempDir()
		srv := laneCStartGatewayWithTokens(t, home, 10) // 10 app tokens (cap reached)
		scriptToken := laneCFixtureBearerRaw(0)

		// 10 browser sign-ins (RED: release keeps only one).
		var live []*laneCBrowser
		for i := 0; i < 10; i++ {
			live = append(live, laneCLogin(t, srv))
		}
		prober := laneCLogin(t, srv)

		beforeCfg := laneCReadFileBytes(t, filepath.Join(home, "config.json"))

		// Make every config.json write fail: read-only home directory.
		require.NoError(t, os.Chmod(home, 0o500), "must be able to make the home read-only")
		t.Cleanup(func() { _ = os.Chmod(home, 0o700) })

		eleventh := laneCLogin(t, srv)
		// On release the login succeeds (it overwrites the single slot);
		// with the feature it must answer 500 and change nothing (R4-MAJ-003).
		res := eleventh.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusInternalServerError,
			"a sign-in whose config.json write failed must answer 500 (R4-MAJ-003); release accepted the login")

		require.Equal(t, beforeCfg, laneCReadFileBytes(t, filepath.Join(home, "config.json")),
			"config.json must be byte-for-byte unchanged")
		resScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
		defer resScript.Body.Close()
		laneCRequireStatus(t, resScript, http.StatusOK, "no existing app token may be lost")
		for _, c := range live {
			res := c.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
			defer res.Body.Close()
			laneCRequireStatus(t, res, http.StatusOK, "all 10 browser sign-ins must still answer 200")
		}
		_ = prober
	})

	// Subtest 2: the browser_sessions.json write fails through the FR-099
	// write-failure seam (browser_sessions_seams_test.go). On release the
	// seam is nil: the row dies at its nil check with t.Fatal("BLOCKED: …")
	// naming the seam — never t.Skip.
	t.Run("sign-in file write fails via the FR-099 seam", func(t *testing.T) {
		if laneCBrowserSessionsWriteFailSeam == nil {
			t.Fatal("BLOCKED: the FR-099 write-failure seam for browser_sessions.json not implemented on release - spec FR-099 (Test seam), R4-MAJ-003, order 20")
		}
		home := t.TempDir()
		srv := laneCStartGatewayWithTokens(t, home, 10) // 10 app tokens (cap reached)
		scriptToken := laneCFixtureBearerRaw(0)

		// 10 browser sign-ins (RED: release keeps only one).
		var live []*laneCBrowser
		for i := 0; i < 10; i++ {
			live = append(live, laneCLogin(t, srv))
		}

		beforeCfg := laneCReadFileBytes(t, filepath.Join(home, "config.json"))
		beforeSessions := laneCReadFileBytes(t, filepath.Join(home, laneCSessionsFile))

		// Fail only the sign-in-file write: the seam leaves config.json
		// writes alone (FR-099).
		ctrl := laneCArmedWriteFail(t)

		// The 11th browser signs in with the right password.
		eleventh := laneCTryLogin(t, srv)
		require.Equal(t, http.StatusInternalServerError, eleventh.status,
			"a sign-in whose sign-in-file write failed must answer 500 and change nothing (R4-MAJ-003); release accepted the login")

		// No half state: memory, config.json, browser_sessions.json and every
		// existing app token stay as they were (FR-078).
		require.Equal(t, beforeCfg, laneCReadFileBytes(t, filepath.Join(home, "config.json")),
			"config.json must be byte-for-byte unchanged (no bearer token may survive a failed sign-in)")
		require.Equal(t, beforeSessions, laneCReadFileBytes(t, filepath.Join(home, laneCSessionsFile)),
			"browser_sessions.json must be byte-for-byte unchanged")
		resScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
		defer resScript.Body.Close()
		laneCRequireStatus(t, resScript, http.StatusOK, "no existing app token may be lost")
		for _, c := range live {
			res := c.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
			defer res.Body.Close()
			laneCRequireStatus(t, res, http.StatusOK, "all 10 browser sign-ins must still answer 200")
		}
		// No new sign-in works: the failed sign-in issued no cookie.
		require.Empty(t, eleventh.browser.session, "a failed sign-in must issue no session cookie (R4-MAJ-003)")
		require.GreaterOrEqual(t, ctrl.Attempts(), 1, "the seam saw the failed sign-in-file write")
	})
}

// TestBrowserSessions_OldSingleSlotGrantsNothing — order 33 (Chief Architect
// ruling 19 Dec 20:22Z). A config.json with session_token_hash (and
// session_issued_at) set plus the matching old unprefixed cookie: the request
// answers 401, lists no sign-in, writes no entry. No migration (founder Q1 A).
// RED: on release the old unprefixed cookie IS the cookie form, so the
// request answers 200.
func TestBrowserSessions_OldSingleSlotGrantsNothing(t *testing.T) {
	home := t.TempDir()
	oldCookie := strings.Repeat("o", 43)

	hash, err := bcrypt.GenerateFromPassword([]byte(oldCookie), bcrypt.MinCost)
	require.NoError(t, err)
	cfg := laneCFixtureConfig(home)
	cfg.Gateway.Users[0].SessionTokenHash = config.BcryptHash(hash)
	cfg.Gateway.Users[0].SessionIssuedAt = time.Now().UTC().Format(time.RFC3339)
	srv := laneCStartGatewayCfg(t, cfg, home)

	// The matching old unprefixed cookie (no `<id>.` prefix).
	req := func(path string) *http.Response {
		r, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		require.NoError(t, err)
		r.Header.Set("Cookie", laneCSessionCookie+"="+oldCookie)
		res, err := srv.Client().Do(r)
		require.NoError(t, err)
		return res
	}

	res := req("/api/v1/user-context")
	defer res.Body.Close()
	require.Equal(t, http.StatusUnauthorized, res.StatusCode,
		"the old unprefixed single-slot cookie must grant nothing (FR-077, founder Q1 A): "+
			"release accepts it via SessionTokenHash (got %d)", res.StatusCode)

	// No sign-in is listed (the store never reads session_token_hash, FR-100).
	resList := req("/api/v1/auth/browser-sessions")
	defer resList.Body.Close()
	laneCRequireStatus(t, resList, http.StatusUnauthorized, "no sign-in may be listed for the old cookie")

	// No entry is written to browser_sessions.json.
	_, statErr := os.Stat(filepath.Join(home, laneCSessionsFile))
	require.True(t, os.IsNotExist(statErr),
		"the old single-slot cookie must write no entry to browser_sessions.json (FR-100)")
}

// ---------------------------------------------------------------------------
// Helpers shared with the other lane C test files.
// ---------------------------------------------------------------------------

// laneCFixtureConfig is the one-user base config for fixture-driven tests.
// Gateway.CLIToken is set so the PersonOnly matrix's CLI-token row has the
// machine credential to present: the raw token is `omnipus_<id>_<body>` and
// the entry's hash is bcrypt over the body only (config.TokenSecret).
func laneCFixtureConfig(home string) *config.Config {
	hash, err := bcrypt.GenerateFromPassword([]byte(laneCPassword), bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	cliHash, err := bcrypt.GenerateFromPassword([]byte(laneCCliTokenBody), bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	return &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1",
			Port: 8080,
			CLIToken: &config.TokenEntry{
				ID:   laneCCliTokenID,
				Hash: config.BcryptHash(cliHash),
			},
			Users: []config.UserConfig{{Username: laneCUsername, PasswordHash: string(hash)}},
		},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: home, DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096,
		}},
	}
}

// laneCFixtureConfigWithBearer is laneCFixtureConfig plus one valid account
// bearer token (laneCFixtureBearerRaw(900)) standing for a token minted by
// POST /auth/login (the #1595 script's credential shape).
func laneCFixtureConfigWithBearer(home string) *config.Config {
	cfg := laneCFixtureConfig(home)
	raw := laneCFixtureBearerRaw(900)
	hash, err := bcrypt.GenerateFromPassword([]byte(raw), bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	cfg.Gateway.Users[0].Tokens = append(cfg.Gateway.Users[0].Tokens, config.TokenEntry{
		ID:        "tokscript",
		Hash:      config.BcryptHash(hash),
		CreatedAt: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
	})
	return cfg
}

// laneCStartGatewayWithTokens starts a gateway whose user holds n fixture
// bearer tokens (CreatedAt ascending, so token 0 is the oldest). The raw
// token for slot i is laneCFixtureBearerRaw(i).
func laneCStartGatewayWithTokens(t *testing.T, home string, n int) *httptest.Server {
	t.Helper()
	cfg := laneCFixtureConfig(home)
	for i := 0; i < n; i++ {
		raw := laneCFixtureBearerRaw(i)
		h, err := bcrypt.GenerateFromPassword([]byte(raw), bcrypt.MinCost)
		require.NoError(t, err)
		cfg.Gateway.Users[0].Tokens = append(cfg.Gateway.Users[0].Tokens, config.TokenEntry{
			ID:        fmt.Sprintf("tok%02d", i),
			Hash:      config.BcryptHash(h),
			CreatedAt: time.Now().UTC().Add(-time.Duration(100-i) * time.Minute).Format(time.RFC3339),
		})
	}
	return laneCStartGatewayCfg(t, cfg, home)
}

// laneCFixtureBearerRaw is the raw bearer token for fixture slot i.
func laneCFixtureBearerRaw(i int) string {
	return fmt.Sprintf("omnipus_%064d", i)
}

// laneCBearerGet issues a request authenticated only by a bearer token.
func laneCBearerGet(t *testing.T, srv *httptest.Server, rawToken, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+rawToken)
	res, err := srv.Client().Do(req)
	require.NoError(t, err)
	return res
}

func laneCReadFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}
