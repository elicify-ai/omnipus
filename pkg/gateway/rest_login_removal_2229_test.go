// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_login_removal_2229_test.go — issue #2229 follow-up: old login-token
// rows are removed at the FIRST browser login after the update. The agreed
// shape: in HandleLogin, after the password check and in the same config
// write as the new session, remove that user's tokens list; the onboard-era
// single token_hash stays; the machine-only CLI bearer (gateway.cli_token —
// the cli.token file tools read) stays; a wrong password changes nothing;
// every login performs the removal, so only the first has an effect.
//
// RED rows (fail on the pre-change code, for the right reason — HandleLogin
// leaves the tokens set untouched today):
//  1. correct password: the user's planted old row is gone from config.json
//     AND the old token gets 401 on a protected route.
//
// GUARD rows (hold on the pre-change code; must keep holding after):
//  2. wrong password: the row stays and the old token still works;
//  3. a token_hash bearer and the CLI bearer both still work after a
//     browser login;
//  4. a second user's tokens rows stay and work.
//
// Oracles come from the issue and the shape above, never from the current
// handler output. Harness mechanics follow the proven #2229 rows in
// rest_login_token_2229_test.go: planted rows made live through the
// production-shaped /reload path (authorizer: Gateway.Users or
// Gateway.CLIToken bearer only), auth enforced with WithBearerAuth, the
// pre-auth onboarding window opened by unsetting the boot env credential
// (t.Setenv's cleanup restores it), onboarding through the hermetic body.
package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// start2229F2Gateway boots the test gateway the way the removal rows need:
// auth enforced (WithBearerAuth), the machine-only CLI bearer seeded
// (WithCLIToken — the production cli.token credential, and the only bearer
// the /reload authorizer accepts after a real onboarding), and the pre-auth
// onboarding window opened by unsetting the boot env credential, exactly as
// TestCookieSignIn2229_WorksAfterSignIn does.
func start2229F2Gateway(t *testing.T) *testutil.TestGateway {
	t.Helper()
	gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty(), testutil.WithBearerAuth(), testutil.WithCLIToken())
	require.NoError(t, os.Unsetenv("OMNIPUS_BEARER_TOKEN")) // t.Setenv's cleanup restores it
	return gw
}

// reloadAfterPlant2229F2 makes an on-disk plant live the production way:
// POST /reload with the CLI bearer (the authorizer accepts Gateway.Users or
// Gateway.CLIToken bearers only). POST /reload only queues the reload and
// answers 200 at once, so the helper then asks the protected route with each
// planted raw token until every one is accepted (see waitBearerLive2229F2);
// a fixed sleep was too short on a slow race machine.
func reloadAfterPlant2229F2(t *testing.T, gw *testutil.TestGateway, plantedRaws ...string) {
	t.Helper()
	req, err := gw.NewRequest(http.MethodPost, "/reload", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+gw.CLIToken())
	resp, err := gw.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"issue #2229 setup: the /reload that makes the planted credential live must succeed (response: %s)", string(body))
	waitBearerLive2229F2(t, gw, plantedRaws...)
}

// waitBearerLive2229F2 waits, for up to 15 s, until GET /api/v1/agents answers
// 200 for every given raw bearer, i.e. until the queued reload has made the
// planted rows live. It fails with the last status when one is still refused
// after 15 s; the assertions that follow the call are unchanged.
func waitBearerLive2229F2(t *testing.T, gw *testutil.TestGateway, raws ...string) {
	t.Helper()
	for _, raw := range raws {
		deadline := time.Now().Add(15 * time.Second)
		var status int
		for {
			req, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+raw)
			req.Header.Del("Cookie")
			resp, err := gw.Do(req)
			require.NoError(t, err)
			status = resp.StatusCode
			resp.Body.Close()
			if status == http.StatusOK {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("issue #2229 setup: the planted bearer was still refused (last status %d) 15 s after /reload", status)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// bearerAgentsGet2229F2 issues GET /api/v1/agents with exactly the given
// bearer raw (explicit Authorization — the harness default is overridden, so
// the row under test is the only credential in play) and no cookies.
func bearerAgentsGet2229F2(t *testing.T, gw *testutil.TestGateway, raw string) *http.Response {
	t.Helper()
	req, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Del("Cookie")
	resp, err := gw.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() }) // lint bodyclose
	return resp
}

// wrongPasswordLogin2229F2 POSTs a login with a deliberately wrong password
// and returns the response status after draining the body.
func wrongPasswordLogin2229F2(t *testing.T, gw *testutil.TestGateway, body string) int {
	t.Helper()
	req, err := gw.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := gw.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	return resp.StatusCode
}

// plantTokenHash2229F2 writes the onboard-era single bearer hash onto
// <username>'s user row in config.json on disk — the token_hash field
// `omnipus onboard` persists (hash of the FULL raw token, the legacy form
// config.VerifyTokenAgainst verifies in its legacy branch).
func plantTokenHash2229F2(t *testing.T, gw *testutil.TestGateway, username, hash string) {
	t.Helper()
	m := readConfigJSON2229F2(t, gw)
	gwRaw, haveGateway := m["gateway"]
	require.True(t, haveGateway, "config.json must carry a gateway section to plant a token_hash into")
	gwMap, ok := gwRaw.(map[string]any)
	require.True(t, ok, "config.json gateway must decode as an object to plant a token_hash into")
	usersRaw, haveUsers := gwMap["users"]
	require.True(t, haveUsers, "config.json gateway.users must exist to plant a token_hash into")
	users, ok := usersRaw.([]any)
	require.True(t, ok, "config.json gateway.users must decode as an array to plant a token_hash into")
	planted := false
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name == username {
			um["token_hash"] = hash
			planted = true
			break
		}
	}
	require.True(t, planted, "user %q must exist in config.json to plant a token_hash", username)
	writeConfigJSON2229F2(t, gw, m)
}

// plantUserRow2229F2 appends a bearer-only second user holding one planted
// old tokens row — the WithSeededAdmin account shape: no password hash, so
// the account authenticates by bearer and never logs in.
func plantUserRow2229F2(t *testing.T, gw *testutil.TestGateway, username, hash string) {
	t.Helper()
	m := readConfigJSON2229F2(t, gw)
	gwRaw, haveGateway := m["gateway"]
	require.True(t, haveGateway, "config.json must carry a gateway section to plant a user row into")
	gwMap, ok := gwRaw.(map[string]any)
	require.True(t, ok, "config.json gateway must decode as an object to plant a user row into")
	users, _ := gwMap["users"].([]any)
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name == username {
			t.Fatalf("user %q must not exist before the plant", username)
		}
	}
	gwMap["users"] = append(users, map[string]any{
		"username": username,
		"tokens": []any{map[string]any{
			"id":         "",
			"hash":       hash,
			"created_at": "2020-01-01T00:00:00Z",
		}},
	})
	writeConfigJSON2229F2(t, gw, m)
}

// plantPasswordUserRow2229F2 appends a PASSWORD-backed user holding one
// planted old tokens row — password_hash = bcrypt(password) at test cost —
// so the account can sign in with its password like a real second account.
// Unlike plantUserRow2229F2's bearer-only row (an account that never signs
// in), this is the account shape the scoping row needs: the removal under
// test fires on THEIR sign-in.
func plantPasswordUserRow2229F2(t *testing.T, gw *testutil.TestGateway, username, password, hash string) {
	t.Helper()
	m := readConfigJSON2229F2(t, gw)
	gwRaw, haveGateway := m["gateway"]
	require.True(t, haveGateway, "config.json must carry a gateway section to plant a user row into")
	gwMap, ok := gwRaw.(map[string]any)
	require.True(t, ok, "config.json gateway must decode as an object to plant a user row into")
	users, _ := gwMap["users"].([]any)
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name == username {
			t.Fatalf("user %q must not exist before the plant", username)
		}
	}
	pwHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	gwMap["users"] = append(users, map[string]any{
		"username":      username,
		"password_hash": string(pwHash),
		"tokens": []any{map[string]any{
			"id":         "",
			"hash":       hash,
			"created_at": "2020-01-01T00:00:00Z",
		}},
	})
	writeConfigJSON2229F2(t, gw, m)
}

// loginUser2229F2 POSTs a CORRECT-password sign-in as <username> — the
// generic form of loginAdmin2229 — and asserts the sign-in succeeded with a
// session cookie issued.
func loginUser2229F2(t *testing.T, gw *testutil.TestGateway, username, password string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	require.NoError(t, err)
	req, err := gw.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(string(body)))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := gw.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"issue #2229 precondition: the %q sign-in must succeed (response: %s)", username, string(raw))
	hasSession := false
	for _, c := range resp.Cookies() {
		if c.Name == middleware.SessionCookieName && c.Value != "" {
			hasSession = true
		}
	}
	require.True(t, hasSession,
		"issue #2229 guard: a successful sign-in must still issue the session cookie")
}

// readTokenHash2229F2 returns <username>'s token_hash from config.json on
// disk ("" when absent).
func readTokenHash2229F2(t *testing.T, gw *testutil.TestGateway, username string) string {
	t.Helper()
	m := readConfigJSON2229F2(t, gw)
	gwMap, ok := m["gateway"].(map[string]any)
	if !ok {
		return ""
	}
	users, ok := gwMap["users"].([]any)
	if !ok {
		return ""
	}
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name == username {
			h, _ := um["token_hash"].(string)
			return h
		}
	}
	return ""
}

// readConfigJSON2229F2 parses the gateway's config.json on disk.
func readConfigJSON2229F2(t *testing.T, gw *testutil.TestGateway) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(gw.ConfigPath())
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

// writeConfigJSON2229F2 persists the config document back to disk.
func writeConfigJSON2229F2(t *testing.T, gw *testutil.TestGateway, m map[string]any) {
	t.Helper()
	out, err := json.MarshalIndent(m, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(gw.ConfigPath(), out, 0o600))
}

// TestLoginRemovesOldTokenRows_2229F2 — RED row 1. The first browser login
// with the CORRECT password removes that user's old tokens rows: the planted
// row is gone from config.json, and the old token gets 401 on a protected
// route. Fails on the pre-change code, where HandleLogin leaves the tokens
// set untouched (row still on disk, bearer still 200).
func TestLoginRemovesOldTokenRows_2229F2(t *testing.T) {
	gw := start2229F2Gateway(t)
	onboardAdmin2229(t, gw)

	raw, hash := legacyRawToken2229(t)
	appendLegacyRow2229(t, gw, "admin", hash)
	reloadAfterPlant2229F2(t, gw, raw)

	require.True(t, tokenRowWithHash2229(t, gw, "admin", hash),
		"positive control: the planted old row must be on disk before login")

	pos := bearerAgentsGet2229F2(t, gw, raw)
	defer pos.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, pos.StatusCode,
		"positive control: the planted old token must authenticate before any login")

	unauth := unauthenticatedAgentsGet2229(t, gw)
	defer unauth.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusUnauthorized, unauth.StatusCode,
		"issue #2229 setup: the protected route must refuse an unauthenticated request (auth enforced)")

	loginAdmin2229(t, gw)

	// THE ORACLE: the user's old tokens rows are gone from the config.
	remaining := tokenRowHashes2229(t, gw, "admin")
	require.Empty(t, remaining,
		"issue #2229: the first browser login must remove the user's old tokens rows from the config — "+
			"rows still on disk after login: %v", remaining)

	// The removal is real, not cosmetic: the old token no longer
	// authenticates on a protected route.
	old := bearerAgentsGet2229F2(t, gw, raw)
	defer old.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusUnauthorized, old.StatusCode,
		"issue #2229: the old token must get 401 on a protected route once the login removed its row")
}

// TestWrongPasswordKeepsOldTokenRows_2229F2 — GUARD row 2. A WRONG-password
// login is refused and changes nothing: the planted old row stays on disk
// (full hash-set identity) and the old token still authenticates.
func TestWrongPasswordKeepsOldTokenRows_2229F2(t *testing.T) {
	gw := start2229F2Gateway(t)
	onboardAdmin2229(t, gw)

	raw, hash := legacyRawToken2229(t)
	appendLegacyRow2229(t, gw, "admin", hash)
	reloadAfterPlant2229F2(t, gw, raw)

	beforeHashes := tokenRowHashes2229(t, gw, "admin")
	require.Contains(t, beforeHashes, hash,
		"positive control: the planted old row must be on disk before the refused login")

	status := wrongPasswordLogin2229F2(t, gw, `{"username":"admin","password":"not-the-password"}`)
	require.Equal(t, http.StatusUnauthorized, status,
		"issue #2229 setup: a wrong password must be refused")

	// Nothing changes: the row set is byte-identical...
	afterHashes := tokenRowHashes2229(t, gw, "admin")
	require.Equal(t, beforeHashes, afterHashes,
		"issue #2229: a wrong-password login must leave the tokens rows untouched — got %v, want %v",
		afterHashes, beforeHashes)
	require.True(t, tokenRowWithHash2229(t, gw, "admin", hash),
		"issue #2229: the planted old row must survive a wrong-password login")

	// ...and the old token still works.
	old := bearerAgentsGet2229F2(t, gw, raw)
	defer old.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, old.StatusCode,
		"issue #2229: the old token must still authenticate after a wrong-password login")
}

// TestLoginKeepsTokenHashAndCLIToken_2229F2 — GUARD row 3. The two
// credentials the removal must NOT touch keep working across a browser
// login: the onboard-era single token_hash (planted in the user row, the
// `omnipus onboard` shape) and the machine-only CLI bearer
// (gateway.cli_token, the cli.token file tools read).
func TestLoginKeepsTokenHashAndCLIToken_2229F2(t *testing.T) {
	gw := start2229F2Gateway(t)
	onboardAdmin2229(t, gw)

	legacyRaw, legacyHash := legacyRawToken2229(t)
	plantTokenHash2229F2(t, gw, "admin", legacyHash)
	reloadAfterPlant2229F2(t, gw, legacyRaw)

	cliRaw := gw.CLIToken()
	require.NotEmpty(t, cliRaw,
		"issue #2229 setup: the harness must seed the machine-only CLI bearer")

	legacyPos := bearerAgentsGet2229F2(t, gw, legacyRaw)
	defer legacyPos.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, legacyPos.StatusCode,
		"positive control: the token_hash bearer must authenticate before any login")
	cliPos := bearerAgentsGet2229F2(t, gw, cliRaw)
	defer cliPos.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, cliPos.StatusCode,
		"positive control: the CLI bearer must authenticate before any login")

	loginAdmin2229(t, gw)

	// token_hash stays on disk, byte-identical.
	require.Equal(t, legacyHash, readTokenHash2229F2(t, gw, "admin"),
		"issue #2229: the login must not touch the user's token_hash — the onboard-era credential stays")

	// And both still WORK after the browser login.
	legacyAfter := bearerAgentsGet2229F2(t, gw, legacyRaw)
	defer legacyAfter.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, legacyAfter.StatusCode,
		"issue #2229: the token_hash bearer must still authenticate after a browser login")
	cliAfter := bearerAgentsGet2229F2(t, gw, cliRaw)
	defer cliAfter.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, cliAfter.StatusCode,
		"issue #2229: the CLI bearer must still authenticate after a browser login")
}

// TestLoginKeepsOtherUsersTokenRows_2229F2 — GUARD row 4. The removal is
// scoped to the signing-in user: a second user's planted old row stays on
// disk and still authenticates after the first user's browser login.
func TestLoginKeepsOtherUsersTokenRows_2229F2(t *testing.T) {
	gw := start2229F2Gateway(t)
	onboardAdmin2229(t, gw)

	secondRaw, secondHash := legacyRawToken2229(t)
	plantUserRow2229F2(t, gw, "seconduser", secondHash)
	reloadAfterPlant2229F2(t, gw, secondRaw)

	pos := bearerAgentsGet2229F2(t, gw, secondRaw)
	defer pos.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, pos.StatusCode,
		"positive control: the second user's planted token must authenticate before any login")

	// The FIRST user signs in — the browser login that removes their rows.
	loginAdmin2229(t, gw)

	// The second user's rows stay...
	require.True(t, tokenRowWithHash2229(t, gw, "seconduser", secondHash),
		"issue #2229: a login must remove only the signing-in user's tokens rows — "+
			"the second user's row must stay on disk")

	// ...and still work.
	after := bearerAgentsGet2229F2(t, gw, secondRaw)
	defer after.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, after.StatusCode,
		"issue #2229: the second user's token must still authenticate after another user's login")
}

// TestLoginRemovesOnlySecondPositionSignersRows_2229F2 — GUARD row 4b, the
// removal is scoped to the SIGNING-IN user, not to a config position: the
// signing-in account sits in SECOND position of gateway.users (a real
// password-backed account that signs in), while the FIRST account also holds
// a planted old row. The second-position account signs in with its password —
// only ITS row is removed (gone from disk, its raw token 401); the first
// account's row stays on disk and still authenticates. Fails on a removal
// that targets the FIRST account instead of the signing-in one — the row
// TestLoginKeepsOtherUsersTokenRows_2229F2 signs in as the first position,
// so it cannot see that break.
func TestLoginRemovesOnlySecondPositionSignersRows_2229F2(t *testing.T) {
	gw := start2229F2Gateway(t)
	onboardAdmin2229(t, gw)

	// FIRST account (admin, position 0): a planted old row that must survive
	// the other account's sign-in.
	firstRaw, firstHash := legacyRawToken2229(t)
	appendLegacyRow2229(t, gw, "admin", firstHash)
	// SECOND position: the password-backed signing-in account, own old row.
	secondRaw, secondHash := legacyRawToken2229(t)
	plantPasswordUserRow2229F2(t, gw, "secondsigner", "second-pass-123", secondHash)
	reloadAfterPlant2229F2(t, gw, firstRaw, secondRaw)

	// Positive controls: both rows on disk, both raws authenticate, the
	// protected route refuses an unauthenticated request.
	require.True(t, tokenRowWithHash2229(t, gw, "admin", firstHash),
		"positive control: the first account's planted row must be on disk before any sign-in")
	require.True(t, tokenRowWithHash2229(t, gw, "secondsigner", secondHash),
		"positive control: the second-position account's planted row must be on disk before any sign-in")
	firstPos := bearerAgentsGet2229F2(t, gw, firstRaw)
	defer firstPos.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, firstPos.StatusCode,
		"positive control: the first account's token must authenticate before any sign-in")
	secondPos := bearerAgentsGet2229F2(t, gw, secondRaw)
	defer secondPos.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, secondPos.StatusCode,
		"positive control: the second-position account's token must authenticate before any sign-in")
	unauth := unauthenticatedAgentsGet2229(t, gw)
	defer unauth.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusUnauthorized, unauth.StatusCode,
		"issue #2229 setup: the protected route must refuse an unauthenticated request (auth enforced)")

	// THE SIGN-IN UNDER TEST: the SECOND-position account signs in.
	loginUser2229F2(t, gw, "secondsigner", "second-pass-123")

	// ORACLE: the signing-in account's rows are removed...
	require.Empty(t, tokenRowHashes2229(t, gw, "secondsigner"),
		"issue #2229: the sign-in must remove the SIGNING-IN account's token rows — "+
			"the second-position account's row must be gone after its own sign-in; rows still on disk: %v",
		tokenRowHashes2229(t, gw, "secondsigner"))
	secondAfter := bearerAgentsGet2229F2(t, gw, secondRaw)
	defer secondAfter.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusUnauthorized, secondAfter.StatusCode,
		"issue #2229: the signing-in account's old token must get 401 once its own sign-in removed the row")

	// SCOPING CONTROL: ...and ONLY the signing-in account's rows — the first
	// account's row stays on disk and still works.
	require.True(t, tokenRowWithHash2229(t, gw, "admin", firstHash),
		"issue #2229: a sign-in must remove only the signing-in account's token rows — "+
			"the first account's row must stay on disk")
	firstAfter := bearerAgentsGet2229F2(t, gw, firstRaw)
	defer firstAfter.Body.Close() // bodyclose: Response.Body.Close is idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, firstAfter.StatusCode,
		"issue #2229: the first account's token must still authenticate after another account's sign-in")
}
