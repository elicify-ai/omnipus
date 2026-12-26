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
// order 20 TestLogin_REST1595CookieJars / TestLogin_SignInRemovesAccountAppTokensKeepsCLIToken / TestLogin_FailedSaveKeepsState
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
	"encoding/json"
	"errors"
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

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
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
	api, srv := laneCStartGatewayWithTokensAPI(t, home, 0)
	scriptToken := laneCFixtureBearerRaw(0)

	a := laneCLogin(t, srv)
	b := laneCLogin(t, srv)

	// The script's token row is planted AFTER the two sign-ins: a saved
	// sign-in removes the account's older rows (issue #2229), so a row
	// seeded before the sign-ins would be gone before the password change
	// could end it.
	laneCPlantLegacyTokenRow(t, api, laneCUsername, scriptToken)
	resScriptPre := laneCBearerGet(t, srv, scriptToken, "/api/v1/auth/browser-sessions")
	defer resScriptPre.Body.Close()
	laneCRequireStatus(t, resScriptPre, http.StatusOK,
		"precondition: the planted script token must authenticate before any password change")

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

// TestLogin_SignInRemovesAccountAppTokensKeepsCLIToken — order 20, the spec
// scenario "A browser sign-in removes the account's older app tokens and
// keeps the command-line token" (signed-in-browsers-spec.md, US-7 AS1,
// #2229). Sign-in creates no bearer token and removes the account's old
// rows only when saved. The spec's four example rows:
//
//	credential                              stored  status  note
//	an older app token of the account       1       401     the saved sign-in removed the account's rows
//	an older app token of the account       9       401     every row of the account goes, not only the oldest
//	an older app token of another account   1       200     only the signing-in account's rows go
//	the command-line token                  0       200     a sign-in never touches the command-line token
//
// Each row also asserts the scenario's other two "Then" clauses beside the
// status: the sign-in answer carries no token (issue #2229), and the
// browser's sign-in joins the set.
func TestLogin_SignInRemovesAccountAppTokensKeepsCLIToken(t *testing.T) {
	for _, tc := range []struct {
		name       string
		stored     int    // older app-token rows stored for the signing-in account
		kind       string // "own": one of the account's rows; "other": another account's row; "cli": the command-line token
		wantScript int
		note       string
	}{
		{"an older app token of the account, 1 stored", 1, "own", http.StatusUnauthorized,
			"the saved sign-in removed the account's rows"},
		{"an older app token of the account, 9 stored", 9, "own", http.StatusUnauthorized,
			"every row of the account goes, not only the oldest"},
		{"an older app token of another account, 1 stored", 1, "other", http.StatusOK,
			"only the signing-in account's rows go"},
		{"the command-line token, 0 stored", 0, "cli", http.StatusOK,
			"a sign-in never touches the command-line token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			var srv *httptest.Server
			var scriptRaw string
			var otherRowHash string
			if tc.kind == "other" {
				// The signing-in account holds one stored row; a second,
				// bearer-only account holds one stored row of its own that
				// the sign-in must leave alone.
				cfg := laneCFixtureConfig(home)
				ownRaw := laneCFixtureBearerRaw(0)
				h, err := bcrypt.GenerateFromPassword([]byte(ownRaw), bcrypt.MinCost)
				require.NoError(t, err)
				cfg.Gateway.Users[0].Tokens = append(cfg.Gateway.Users[0].Tokens, config.TokenEntry{
					ID:        "tok00",
					Hash:      config.BcryptHash(h),
					CreatedAt: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
				})
				otherRaw := laneCFixtureBearerRaw(700)
				oh, err := bcrypt.GenerateFromPassword([]byte(otherRaw), bcrypt.MinCost)
				require.NoError(t, err)
				otherRowHash = string(oh)
				cfg.Gateway.Users = append(cfg.Gateway.Users, config.UserConfig{
					Username: "otheracct",
					Tokens: []config.TokenEntry{{
						ID:        "tokother",
						Hash:      config.BcryptHash(oh),
						CreatedAt: time.Now().UTC().Add(-30 * time.Minute).Format(time.RFC3339),
					}},
				})
				srv = laneCStartGatewayCfg(t, cfg, home)
				scriptRaw = otherRaw
			} else {
				_, srv = laneCStartGatewayWithTokensAPI(t, home, tc.stored)
				if tc.kind == "own" {
					scriptRaw = laneCFixtureBearerRaw(0) // token 0 is the oldest (CreatedAt ascending)
				} else {
					scriptRaw = laneCCliToken
				}
			}

			// Positive controls: all credentials being tested work before the
			// sign-in. In the nine-row example, check every row, not just the
			// oldest one (#2229, US-7 example table).
			raws := []string{scriptRaw}
			if tc.kind == "own" {
				raws = make([]string, tc.stored)
				for i := range raws {
					raws[i] = laneCFixtureBearerRaw(i)
				}
			}
			for i, raw := range raws {
				pre := laneCBearerGet(t, srv, raw, "/api/v1/user-context")
				defer pre.Body.Close()
				laneCRequireStatus(t, pre, http.StatusOK,
					fmt.Sprintf("positive control: credential %d must authenticate before sign-in", i+1))
			}

			// The browser signs in through POST /auth/login and the sign-in
			// is saved; the answer carries no token (issue #2229).
			att := laneCTryLogin(t, srv)
			require.Equal(t, http.StatusOK, att.status, "the sign-in must be saved: %s", att.body)
			var ans map[string]any
			require.NoError(t, json.Unmarshal([]byte(att.body), &ans),
				"the sign-in answer must be JSON: %s", att.body)
			_, hasToken := ans["token"]
			require.False(t, hasToken,
				"the sign-in answer carries no token (issue #2229): %s", att.body)

			// Every old credential answers the example's exact status.
			for i, raw := range raws {
				res := laneCBearerGet(t, srv, raw, "/api/v1/user-context")
				defer res.Body.Close()
				require.Equal(t, tc.wantScript, res.StatusCode,
					"stored=%d %s credential=%d: the script's bearer request must answer %d (%s)",
					tc.stored, tc.kind, i+1, tc.wantScript, tc.note)
			}
			if tc.kind == "own" {
				require.Empty(t, tokenSetHashes2229R2(t, home, laneCUsername),
					"#2229: every stored app-token row of the signing-in account must be gone")
			}

			// The browser's sign-in joins the set (one row).
			resList := att.browser.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
			defer resList.Body.Close()
			laneCRequireStatus(t, resList, http.StatusOK,
				"the browser's sign-in must join the signed-in set")
			rows := laneCDecode(t, resList)
			sessions, _ := rows["sessions"].([]any)
			require.Len(t, sessions, 1, "exactly the browser's sign-in is listed")

			// The "other" row's scoping proof on disk: the second account's
			// stored row must still sit in config.json after the sign-in.
			if tc.kind == "other" {
				require.True(t, laneCUserHasTokenRowOnDisk(t, home, "otheracct", otherRowHash),
					"a sign-in must remove only the signing-in account's rows — "+
						"the other account's stored row must stay on disk")
			}
		})
	}
}

// TestLogin_FailedSaveKeepsState — order 20, R4-MAJ-003: a failed write of a
// sign-in leaves no half state. Ten browser sign-ins stand and ten older
// app-token rows are planted for the account; in turn each of the two writes
// of a sign-in made to fail; the 11th browser signs in with the right
// password; memory, config.json, browser_sessions.json and every planted
// app-token row stay as they were — the removal of the account's rows
// happens only together with a saved sign-in (#2229, FR-078); the answer is
// 500 and no new sign-in works.
func TestLogin_FailedSaveKeepsState(t *testing.T) {
	// Subtest 1: the config.json write fails (read-only home) — runnable
	// without any seam: os.Chmod on the home directory.
	t.Run("config.json write fails via a read-only home", func(t *testing.T) {
		home := t.TempDir()
		api, srv := laneCStartGatewayWithTokensAPI(t, home, 0)

		// 10 browser sign-ins. Sign-in creates no bearer token (issue
		// #2229), so there are no response tokens to keep: the older
		// app-token rows this row probes are planted AFTER the sign-ins,
		// through the production config write. (A saved sign-in removes the
		// account's older rows — issue #2229 — so the rows can only exist
		// from now on.)
		var live []*laneCBrowser
		for i := 0; i < 10; i++ {
			att := laneCTryLogin(t, srv)
			require.Equal(t, http.StatusOK, att.status, "sign-in %d must succeed (FR-078)", i+1)
			require.NotEmpty(t, att.browser.session, "sign-in %d must issue its browser credential", i+1)
			require.NotEmpty(t, att.browser.csrf, "sign-in %d must issue its CSRF cookie", i+1)
			var answer map[string]any
			require.NoError(t, json.Unmarshal([]byte(att.body), &answer))
			require.NotContains(t, answer, "token", "#2229: sign-in must not return a bearer token")
			live = append(live, att.browser)
		}
		planted := make([]string, 0, 10)
		for i := 0; i < 10; i++ {
			raw := laneCFixtureBearerRaw(200 + i)
			laneCPlantLegacyTokenRow(t, api, laneCUsername, raw)
			planted = append(planted, raw)
		}
		// Precondition: every planted row authenticates before the failed
		// sign-in.
		for i, raw := range planted {
			resPre := laneCBearerGet(t, srv, raw, "/api/v1/user-context")
			defer resPre.Body.Close()
			laneCRequireStatus(t, resPre, http.StatusOK,
				fmt.Sprintf("precondition: planted row %d must authenticate before the failed sign-in", i+1))
		}

		require.Len(t, browserSessionEntriesOnDisk(t, home, laneCUsername), 10,
			"precondition: all ten browser sign-ins must be stored before the failed eleventh sign-in")
		beforeCfg := laneCReadFileBytes(t, filepath.Join(home, "config.json"))
		beforeSessions := laneCReadFileBytes(t, filepath.Join(home, laneCSessionsFile))

		// Make every config.json write fail: read-only home directory.
		require.NoError(t, os.Chmod(home, 0o500), "must be able to make the home read-only")
		t.Cleanup(func() { _ = os.Chmod(home, 0o700) })

		// The eleventh browser signs in with the right password. The
		// request helper leaves the status to this row: spec line 817
		// requires 500 when the sign-in cannot be saved.
		eleventh := laneCTryLogin(t, srv)
		require.Equal(t, http.StatusInternalServerError, eleventh.status,
			"a sign-in whose config.json write failed must answer 500 and change nothing "+
				"(R4-MAJ-003, spec line 817); release accepted the login")
		require.Empty(t, eleventh.browser.session,
			"a failed sign-in must issue no session cookie (spec line 817: no new sign-in works)")

		// No half state: config.json, every planted app-token row and all 10
		// browser sign-ins stay as they were (spec line 817). The removal of
		// the account's rows happens only together with a SAVED sign-in —
		// a failed save must leave the older rows working (#2229, FR-078).
		require.Equal(t, beforeCfg, laneCReadFileBytes(t, filepath.Join(home, "config.json")),
			"config.json must be byte-for-byte unchanged")
		require.Equal(t, beforeSessions, laneCReadFileBytes(t, filepath.Join(home, laneCSessionsFile)),
			"browser_sessions.json must be byte-for-byte unchanged")
		for i, tok := range planted {
			resScript := laneCBearerGet(t, srv, tok, "/api/v1/user-context")
			defer resScript.Body.Close()
			laneCRequireStatus(t, resScript, http.StatusOK,
				fmt.Sprintf("no app token may be lost: planted row %d still authenticates after the failed sign-in", i+1))
		}
		for _, c := range live {
			res := c.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
			defer res.Body.Close()
			laneCRequireStatus(t, res, http.StatusOK, "all 10 browser sign-ins must still answer 200")
		}

		// No new sign-in works: the failed sign-in issued no cookie, so the
		// 11th browser's request is refused like any unauthenticated one.
		resEleventh := eleventh.browser.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer resEleventh.Body.Close()
		laneCRequireStatus(t, resEleventh, http.StatusUnauthorized,
			"the failed sign-in grants nothing (spec line 817: no new sign-in or token works)")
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
		api, srv := laneCStartGatewayWithTokensAPI(t, home, 0)

		// 10 browser sign-ins. As in subtest 1: sign-in creates no bearer
		// token (issue #2229), so the older app-token rows this row probes
		// are planted AFTER the sign-ins, through the production config
		// write (config.json writes still work here — the seam fails only
		// the sign-in file).
		var live []*laneCBrowser
		for i := 0; i < 10; i++ {
			att := laneCTryLogin(t, srv)
			require.Equal(t, http.StatusOK, att.status, "sign-in %d must succeed (FR-078)", i+1)
			require.NotEmpty(t, att.browser.session, "sign-in %d must issue its browser credential", i+1)
			require.NotEmpty(t, att.browser.csrf, "sign-in %d must issue its CSRF cookie", i+1)
			var answer map[string]any
			require.NoError(t, json.Unmarshal([]byte(att.body), &answer))
			require.NotContains(t, answer, "token", "#2229: sign-in must not return a bearer token")
			live = append(live, att.browser)
		}
		planted := make([]string, 0, 10)
		for i := 0; i < 10; i++ {
			raw := laneCFixtureBearerRaw(200 + i)
			laneCPlantLegacyTokenRow(t, api, laneCUsername, raw)
			planted = append(planted, raw)
		}
		// Precondition: every planted row authenticates before the failed
		// sign-in.
		for i, raw := range planted {
			resPre := laneCBearerGet(t, srv, raw, "/api/v1/user-context")
			defer resPre.Body.Close()
			laneCRequireStatus(t, resPre, http.StatusOK,
				fmt.Sprintf("precondition: planted row %d must authenticate before the failed sign-in", i+1))
		}

		require.Len(t, browserSessionEntriesOnDisk(t, home, laneCUsername), 10,
			"precondition: all ten browser sign-ins must be stored before the failed eleventh sign-in")
		beforeCfg := laneCReadFileBytes(t, filepath.Join(home, "config.json"))
		beforeSessions := laneCReadFileBytes(t, filepath.Join(home, laneCSessionsFile))

		// Fail only the sign-in-file write: the seam leaves config.json
		// writes alone (FR-099). Arming installs the hook with failing=false;
		// the row must actually fail the write (BE report 5a-2).
		ctrl := laneCArmedWriteFail(t)
		ctrl.setFailing(true)

		// The 11th browser signs in with the right password.
		eleventh := laneCTryLogin(t, srv)
		require.Equal(t, http.StatusInternalServerError, eleventh.status,
			"a sign-in whose sign-in-file write failed must answer 500 and change nothing (R4-MAJ-003); release accepted the login")

		// No half state: memory, config.json, browser_sessions.json and every
		// existing app token stay as they were (FR-078).
		require.Equal(t, beforeCfg, laneCReadFileBytes(t, filepath.Join(home, "config.json")),
			"config.json must be byte-for-byte unchanged (every older bearer token must survive a failed sign-in)")
		require.Equal(t, beforeSessions, laneCReadFileBytes(t, filepath.Join(home, laneCSessionsFile)),
			"browser_sessions.json must be byte-for-byte unchanged")
		for i, tok := range planted {
			resScript := laneCBearerGet(t, srv, tok, "/api/v1/user-context")
			defer resScript.Body.Close()
			laneCRequireStatus(t, resScript, http.StatusOK,
				fmt.Sprintf("no app token may be lost: planted row %d still authenticates after the failed sign-in", i+1))
		}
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

// TestLogin_FailedRefreshTakesSignInBack — #2229, spec scope rule beside
// FR-078: "If saving worked but the refresh failed, the sign-in is taken back
// and the old rows stay removed." The refresh after the config.json write is
// made to fail the real way, without a test hook: the only agent record on
// disk is unparseable. The first sign-in answers 500 and leaves no browser
// sign-in; the account's older app-token rows are gone from config.json; once
// the record is out of the way, a second sign-in works.
func TestLogin_FailedRefreshTakesSignInBack(t *testing.T) {
	home := t.TempDir()
	_, srv := laneCStartGatewayWithTokensAPI(t, home, 2)

	old := []string{laneCFixtureBearerRaw(0), laneCFixtureBearerRaw(1)}
	for i, raw := range old {
		res := laneCBearerGet(t, srv, raw, "/api/v1/user-context")
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK,
			fmt.Sprintf("positive control: older row %d must authenticate before the sign-in", i+1))
	}
	require.Len(t, tokenSetHashes2229R2(t, home, laneCUsername), 2,
		"positive control: both older rows are stored before the sign-in")

	agentsDir := filepath.Join(home, "entities", "agents")
	require.NoError(t, os.MkdirAll(agentsDir, 0o700))
	broken := filepath.Join(agentsDir, "broken-2229.json")
	require.NoError(t, os.WriteFile(broken, []byte("{not json"), 0o600))

	first := laneCTryLogin(t, srv)
	require.Equal(t, http.StatusInternalServerError, first.status,
		"a sign-in whose refresh failed must answer with an error: %s", first.body)
	require.Empty(t, first.browser.session, "a taken-back sign-in must issue no session cookie")
	require.Empty(t, tokenSetHashes2229R2(t, home, laneCUsername),
		"the config.json write was saved: the account's older rows stay removed")
	require.Empty(t, browserSessionEntriesOnDisk(t, home, laneCUsername),
		"the sign-in is taken back: no browser sign-in may be stored")

	// The refresh can succeed again.
	require.NoError(t, os.Rename(broken, broken+".aside"))

	second := laneCTryLogin(t, srv)
	require.Equal(t, http.StatusOK, second.status, "the second sign-in must work: %s", second.body)
	require.NotEmpty(t, second.browser.session, "the second sign-in must issue its browser credential")
	require.Len(t, browserSessionEntriesOnDisk(t, home, laneCUsername), 1,
		"exactly the second browser sign-in is stored")
	require.Len(t, laneCListedIDs(t, second.browser), 1, "exactly the second sign-in is listed")
	require.Empty(t, tokenSetHashes2229R2(t, home, laneCUsername), "the older rows stay removed")
	for i, raw := range old {
		res := laneCBearerGet(t, srv, raw, "/api/v1/user-context")
		defer res.Body.Close()
		require.Equal(t, http.StatusUnauthorized, res.StatusCode,
			"older row %d must be refused once the running config is refreshed", i+1)
	}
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

	// The old install's leftover keys go into config.json as raw JSON (the
	// UserConfig fields are removed, spec line 289: "A leftover key in an
	// old config.json is ignored and grants no sign-in; no migration").
	hash, err := bcrypt.GenerateFromPassword([]byte(oldCookie), bcrypt.MinCost)
	require.NoError(t, err)
	cfg := laneCFixtureConfig(home)
	laneCWriteConfig(t, home, cfg)
	cfgPath := filepath.Join(home, "config.json")
	raw, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	gw, _ := m["gateway"].(map[string]any)
	users, _ := gw["users"].([]any)
	require.NotEmpty(t, users, "the fixture user must be in config.json")
	user, _ := users[0].(map[string]any)
	user["session_token_hash"] = string(hash) // the leftover old single-slot key
	user["session_issued_at"] = time.Now().UTC().Format(time.RFC3339)
	patched, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cfgPath, patched, 0o600))
	srv := laneCStartGatewayOnDiskConfig(t, cfg, home)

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
	require.True(t, errors.Is(statErr, os.ErrNotExist),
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

// laneCFixtureBearerRaw is the raw bearer token for fixture slot i.
func laneCFixtureBearerRaw(i int) string {
	return fmt.Sprintf("omnipus_%064d", i)
}

// laneCBearerGet issues a GET request authenticated only by a bearer token.
func laneCBearerGet(t *testing.T, srv *httptest.Server, rawToken, path string) *http.Response {
	t.Helper()
	return laneCBearerDo(t, srv, rawToken, http.MethodGet, path)
}

// laneCBearerDo issues a request of the caller's method authenticated only by
// a bearer token. The /auth/browser-sessions/{id} route is DELETE-only
// (contracts/openapi.yaml); D-7 rows 3/6/7 and the PersonOnly bearer row must
// send DELETE — a GET on that path answers 405 (BE report 5b).
func laneCBearerDo(t *testing.T, srv *httptest.Server, rawToken, method, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, nil)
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

// laneCStartGatewayWithTokensAPI starts a gateway with n fixture bearer
// tokens and keeps the api handle, so a test can plant rows after sign-ins through the
// production write path (safeUpdateConfigJSON — the write the handlers
// themselves use; its success refreshes the running config, exactly what a
// boot-time seed would have loaded). Everything else mirrors
// laneCStartGatewayCfg: fresh auth limiters (#598), the config written to
// disk, the production registration, the boot's CSRF middleware wiring
// (gateway_boot.go, CSRF double-submit).
func laneCStartGatewayWithTokensAPI(t *testing.T, home string, n int) (*restAPI, *httptest.Server) {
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
	laneCFreshAuthLimiters(t)
	laneCWriteConfig(t, home, cfg)
	// #2229: the command-line credential must be persisted as well as
	// present in memory, so a saved sign-in can refresh the same fixture.
	configPath := filepath.Join(home, "config.json")
	data := laneCReadFileBytes(t, configPath)
	var disk map[string]any
	require.NoError(t, json.Unmarshal(data, &disk))
	gateway, isGateway := disk["gateway"].(map[string]any)
	require.True(t, isGateway, "the fixture config must contain gateway settings")
	gateway["cli_token"] = cfg.Gateway.CLIToken
	data, err := json.Marshal(disk)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, data, 0o600))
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
	mux.Handle("/api/v1/config", api.withAuth(withRateLimit(configLimiter, api.HandleConfig)))
	csrfMW := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		middleware.WithClientIPFunc(api.clientIPWithLiveFallback),
	)
	srv := httptest.NewServer(csrfMW(mux))
	t.Cleanup(srv.Close)
	return api, srv
}

// laneCPlantLegacyTokenRow appends one legacy-shape bearer row (no id, hash =
// bcrypt over the full raw — the leftover-row shape the #2229 rows use) to
// <username>'s tokens through the production config write, so the running
// config and config.json on disk both carry it (a post-boot plant, for rows
// that must exist only AFTER the sign-ins that would have removed them).
func laneCPlantLegacyTokenRow(t *testing.T, api *restAPI, username, raw string) {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(raw), bcrypt.MinCost)
	require.NoError(t, err)
	require.NoError(t, api.safeUpdateConfigJSON(func(m map[string]any) error {
		gw, ok := m["gateway"].(map[string]any)
		if !ok {
			return fmt.Errorf("gateway config is not a map")
		}
		users, ok := gw["users"].([]any)
		if !ok {
			return fmt.Errorf("gateway.users is not an array")
		}
		for _, u := range users {
			um, ok := u.(map[string]any)
			if !ok {
				continue
			}
			if name, _ := um["username"].(string); name != username {
				continue
			}
			toks, _ := um["tokens"].([]any)
			um["tokens"] = append(toks, map[string]any{
				"id":         "",
				"hash":       string(h),
				"created_at": "2020-01-01T00:00:00Z",
			})
			return nil
		}
		return fmt.Errorf("user %q not found in config", username)
	}))
}

// laneCUserHasTokenRowOnDisk reports whether <username>'s tokens in
// config.json on disk still contain a row with exactly <hash>.
func laneCUserHasTokenRowOnDisk(t *testing.T, home, username, hash string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "config.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(data, &m))
	gw, _ := m["gateway"].(map[string]any)
	if gw == nil {
		return false
	}
	users, _ := gw["users"].([]any)
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name != username {
			continue
		}
		toks, _ := um["tokens"].([]any)
		for _, e := range toks {
			em, ok := e.(map[string]any)
			if !ok {
				continue
			}
			if h, _ := em["hash"].(string); h == hash {
				return true
			}
		}
		return false
	}
	return false
}
