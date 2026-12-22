// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_login_token_2229_test.go — issue #2229 (founder decision 21 Dec 2026,
// Q1 A): "each sign-in response (login and onboarding complete) carries a
// long-lived access token that the web app never stores or uses. Stop
// creating it." Bound by the Chief Architect ruling of 22 Dec 2026 on the
// #2229 read-only map: no sign-in answer contains a token; the tool token is
// the file <OMNIPUS_HOME>/cli.token written at every gateway start; token
// leaves BOTH LoginResponse AND OnboardingCompleteResponse; neither route
// stores a token row any more; existing leftover rows keep working and are
// not migrated.
//
// RED rows (fail on the pre-change code, for the right reason — the routes
// still mint, return and store tokens today):
//  1. the login answer carries no "token" field;
//  2. the onboarding-complete answer (local mode) carries no "token" field;
//  3. neither route stores a new row in the user's token list.
//
// GUARD rows (pass today; must keep passing after the change):
//  4. cookie sign-in still works after sign-in;
//  6. an OLD existing login-token row still authenticates, and a later
//     login does not remove it.
//
// Oracles come from the issue text and the ruling above, never from the
// current handler output.
package gateway

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// onboardAdmin2229 completes onboarding for admin/admin123 against gw, with
// the provider endpoint pointed at a hermetic stand-in (rest_onboarding_test.go's
// hermeticOnboardBody). Returns the raw response body.
//
// The /api/v1/onboarding/complete route is rate-limited to 3 requests/minute
// per IP by a package-global limiter (rest_auth.go onboardingCompleteLimiter),
// and every gateway instance in one test binary shares the 127.0.0.1 bucket —
// so a suite of fresh-install tests legitimately exhausts it. On 429 the
// helper waits out the Retry-After window and retries; the per-test assertion
// ("this test's onboarding succeeds") is never relaxed.
func onboardAdmin2229(t *testing.T, gw *testutil.TestGateway) []byte {
	t.Helper()
	body := hermeticOnboardBody(t,
		`{"provider":{"auth_method":"api_key","id":"openai","api_key":"sk-test"},`+
			`"admin":{"username":"admin","password":"admin123"}}`)

	deadline := time.Now().Add(4 * time.Minute)
	var raw []byte
	for attempt := 1; ; attempt++ {
		req, err := gw.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := gw.Do(req)
		require.NoError(t, err)
		raw, err = io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, err)

		if resp.StatusCode == http.StatusOK {
			return raw
		}
		if resp.StatusCode != http.StatusTooManyRequests {
			require.Fail(t, "issue #2229 precondition: onboarding must succeed",
				"got %d (response: %s)", resp.StatusCode, string(raw))
		}
		require.Less(t, time.Now(), deadline,
			"onboarding still rate-limited past the retry deadline — 429s beyond the shared per-IP window")
		wait := retryAfterSeconds2229(resp.Header.Get("Retry-After"), string(raw))
		t.Logf("onboarding 429 (shared per-IP onboarding budget); retrying in %s (attempt %d)", wait, attempt)
		time.Sleep(wait)
	}
}

// retryAfterSeconds2229 reads the 429's Retry-After (header first, then the
// body's "retry after N seconds" text), with a conservative 65s default that
// clears a 1-minute window.
func retryAfterSeconds2229(header, body string) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && n > 0 && n < 3600 {
		return time.Duration(n)*time.Second + 2*time.Second
	}
	if i := strings.Index(body, "retry after "); i >= 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(body[i+len("retry after "):])); err == nil && n > 0 && n < 3600 {
			return time.Duration(n)*time.Second + 2*time.Second
		}
	}
	return 65 * time.Second
}

// loginAdmin2229 logs admin/admin123 in against gw. Returns the raw response
// body plus the session and CSRF cookies the login minted.
func loginAdmin2229(t *testing.T, gw *testutil.TestGateway) ([]byte, *http.Cookie, *http.Cookie) {
	t.Helper()
	req, err := gw.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"admin","password":"admin123"}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := gw.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"issue #2229 precondition: login must succeed (response: %s)", string(raw))

	var sessionCookie, csrfCookie *http.Cookie
	for _, c := range resp.Cookies() {
		switch c.Name {
		case middleware.SessionCookieName:
			sessionCookie = c
		case middleware.CSRFCookieName, middleware.CSRFCookieNameHTTP:
			csrfCookie = c
		}
	}
	require.NotNil(t, sessionCookie, "issue #2229 guard: login must still issue the session cookie")
	require.NotEmpty(t, sessionCookie.Value)
	require.NotNil(t, csrfCookie, "issue #2229 guard: login must still issue the CSRF cookie")
	require.NotEmpty(t, csrfCookie.Value)
	return raw, sessionCookie, csrfCookie
}

// readTokenRows2229 counts the entries of <username>'s "tokens" array in the
// gateway's config.json on disk, and reports whether the user row exists at
// all (so "user absent" and "user with zero rows" stay distinguishable). A
// fresh install's config.json has no users key at all — that is (0, false),
// not an error.
func readTokenRows2229(t *testing.T, gw *testutil.TestGateway, username string) (int, bool) {
	t.Helper()
	raw, err := os.ReadFile(gw.ConfigPath())
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	gwMap, ok := m["gateway"].(map[string]any)
	require.True(t, ok, "config.json must carry a gateway object")
	users, ok := gwMap["users"].([]any)
	if !ok {
		return 0, false
	}
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name == username {
			toks, _ := um["tokens"].([]any)
			return len(toks), true
		}
	}
	return 0, false
}

// legacyRawToken2229 builds a made-up LEGACY bearer ("omnipus_" + 64 hex, no
// embedded id — exactly the pre-SEC-1 shape): TokenSecret hashes it whole, and
// VerifyTokenAgainst scans every row for it (pkg/config/config_gateway.go).
func legacyRawToken2229(t *testing.T) (raw string, hash string) {
	t.Helper()
	body := make([]byte, 32)
	_, err := rand.Read(body)
	require.NoError(t, err)
	raw = "omnipus_" + hex.EncodeToString(body)
	h, err := bcrypt.GenerateFromPassword([]byte(raw), bcrypt.MinCost)
	require.NoError(t, err)
	return raw, string(h)
}

// appendLegacyRow2229 appends a legacy token row (no id, whole-token hash) to
// <username>'s tokens in config.json on disk — simulating a leftover row from
// an install that predates the #2229 change, which the ruling says is kept
// working and never migrated.
func appendLegacyRow2229(t *testing.T, gw *testutil.TestGateway, username, hash string) {
	t.Helper()
	raw, err := os.ReadFile(gw.ConfigPath())
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	gwMap := m["gateway"].(map[string]any)
	users := gwMap["users"].([]any)
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok || um["username"] != username {
			continue
		}
		toks, _ := um["tokens"].([]any)
		um["tokens"] = append(toks, map[string]any{
			"id":         "",
			"hash":       hash,
			"created_at": "2020-01-01T00:00:00Z",
		})
		break
	}
	out, err := json.MarshalIndent(m, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(gw.ConfigPath(), out, 0o600))
}

// assertAnswerHasNoToken2229 decodes a sign-in answer and asserts, at the
// wire layer, that it has no "token" key. The username key doubles as the
// positive control: it proves the body parsed and really is a sign-in answer,
// so a passing "no token" can never come from a broken probe.
func assertAnswerHasNoToken2229(t *testing.T, body []byte, what string) {
	t.Helper()
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &m), "%s must return a parseable JSON object", what)
	require.Contains(t, m, "username",
		"%s positive control: the answer carries username, so the probe saw the real body", what)
	require.NotContains(t, m, "token",
		"issue #2229: the %s must not carry a token field — the web app never stores or uses it, "+
			"and the Chief Architect ruling of 22 Dec 2026 says no sign-in answer contains one", what)
}

// TestLoginAnswer2229_NoTokenField — RED row 1. The login answer carries no
// "token" field. Fails on the pre-change code, where HandleLogin returns
// gen.LoginResponse{Token: …} and the generated type marshals "token" always
// (json tag without omitempty).
func TestLoginAnswer2229_NoTokenField(t *testing.T) {
	gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
	onboardAdmin2229(t, gw)
	body, _, _ := loginAdmin2229(t, gw)
	assertAnswerHasNoToken2229(t, body, "login answer")
}

// TestOnboardingAnswer2229_NoTokenField — RED row 2. The onboarding-complete
// answer carries no "token" field, in local mode (EditionCore — the everyday
// open-source mode the issue is about; pinned explicitly per the
// rest_onboarding_local_test.go convention instead of relying on the source
// default). Fails on the pre-change code, where HandleCompleteOnboarding sets
// OnboardingCompleteResponse.Token in local mode.
func TestOnboardingAnswer2229_NoTokenField(t *testing.T) {
	withEdition(t, config.EditionCore)
	gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
	body := onboardAdmin2229(t, gw)
	assertAnswerHasNoToken2229(t, body, "onboarding-complete answer")
}

// TestSignIn2229_StoresNoNewTokenRow — RED row 3, both routes. Neither route
// stores a new row in the user's token list any more (ruling: "neither route
// stores a token row any more"). Asserted as a delta (after == before) so the
// row holds both today (onboarding seeds one) and after the change (none).
func TestSignIn2229_StoresNoNewTokenRow(t *testing.T) {
	t.Run("login stores no new token row", func(t *testing.T) {
		gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
		onboardAdmin2229(t, gw)
		before, found := readTokenRows2229(t, gw, "admin")
		require.True(t, found, "positive control: the admin row must exist after onboarding")
		loginAdmin2229(t, gw)
		after, found := readTokenRows2229(t, gw, "admin")
		require.True(t, found, "positive control: the admin row must still exist after login")
		require.Equal(t, before, after,
			"issue #2229: login must not store a new token row (before %d, after %d)", before, after)
	})

	t.Run("onboarding complete stores no token row", func(t *testing.T) {
		withEdition(t, config.EditionCore)
		gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
		before, found := readTokenRows2229(t, gw, "admin")
		require.False(t, found, "positive control: a fresh install has no admin row yet")
		require.Equal(t, 0, before)
		onboardAdmin2229(t, gw)
		after, found := readTokenRows2229(t, gw, "admin")
		require.True(t, found,
			"positive control: onboarding must still create the admin account")
		require.Equal(t, 0, after,
			"issue #2229: onboarding complete must not store a token row (found %d)", after)
	})
}

// TestCookieSignIn2229_WorksAfterSignIn — GUARD row 4. Cookie sign-in keeps
// working after sign-in (ruling: "sign-in by cookie works after both").
//
// The gateway boots with auth ENFORCED (WithBearerAuth sets dev_mode_bypass
// false); its only authentication authority at boot is the legacy
// OMNIPUS_BEARER_TOKEN env credential, which would keep the pre-auth
// onboarding window closed. The window check reads os.Getenv at request time
// (hasAuthenticationAuthority, rest_auth.go) and the gateway runs in this
// process, so unsetting the env credential after boot opens the window —
// without ever touching dev_mode_bypass, config.json, or any bearer. A
// cookie-only 200 is therefore a real oracle: an unauthenticated request to
// the same endpoint must 401, proving the session cookie did the work. No
// sign-in answer's token is used anywhere, so the guard keeps passing after
// #2229.
func TestCookieSignIn2229_WorksAfterSignIn(t *testing.T) {
	gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty(), testutil.WithBearerAuth())
	os.Unsetenv("OMNIPUS_BEARER_TOKEN") // t.Setenv's cleanup restores it

	onboardAdmin2229(t, gw)
	_, sessionCookie, csrfCookie := loginAdmin2229(t, gw)

	// Negative control: no cookie, no bearer → 401. Proves the endpoint is
	// really gated (dev_mode_bypass is false and the env credential is
	// unset), so the 200 below came from the cookie alone.
	noAuthReq, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
	require.NoError(t, err)
	noAuthReq.Header.Del("Authorization")
	noAuthResp, err := gw.Do(noAuthReq)
	require.NoError(t, err)
	defer noAuthResp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, noAuthResp.StatusCode,
		"issue #2229 guard setup: without a cookie the endpoint must refuse (auth is enforced)")

	// The guard itself: cookie alone (no Authorization header — the SPA shape
	// under ADR-044), with the matching CSRF cookie+header, must authenticate.
	cookieReq, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
	require.NoError(t, err)
	cookieReq.Header.Del("Authorization")
	cookieReq.AddCookie(sessionCookie)
	cookieReq.AddCookie(csrfCookie)
	cookieReq.Header.Set("X-Csrf-Token", csrfCookie.Value)
	cookieResp, err := gw.Do(cookieReq)
	require.NoError(t, err)
	defer cookieResp.Body.Close()
	require.Equal(t, http.StatusOK, cookieResp.StatusCode,
		"issue #2229 guard: cookie sign-in must keep working after sign-in")
}

// TestOldLoginTokenRow2229_StillWorks — GUARD row 6. An OLD existing
// login-token row keeps working (ruling: "an OLD existing login token still
// works (no clean-up of old rows)"; issue: "Existing leftover rows are not
// migrated"). Two subtests:
//
//   - still-authenticates: a legacy-shaped leftover row, seeded into config
//     and made live through the production-shaped /reload path, still
//     authenticates a bearer request.
//   - not-cleaned-up-by-login: a later login must not remove the leftover
//     row. safeUpdateConfigJSON is a file read-modify-write
//     (rest_config.go::safeUpdateConfigJSON), so the row's survival is
//     observable in config.json on disk without a reload.
//
// Neither subtest reads anything out of a sign-in answer, so both keep
// passing after #2229 removes the token from the answers.
func TestOldLoginTokenRow2229_StillWorks(t *testing.T) {
	t.Run("old bearer still authenticates", func(t *testing.T) {
		gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty(), testutil.WithSeededAdmin())
		raw, hash := legacyRawToken2229(t)
		appendLegacyRow2229(t, gw, "admin", hash)

		// Make the edit live the production way: POST /reload with an account
		// bearer (the seeded admin's — the same credential class the reload
		// authorizer accepts; never a sign-in answer's token).
		reloadReq, err := gw.NewRequest(http.MethodPost, "/reload", nil)
		require.NoError(t, err)
		reloadResp, err := gw.Do(reloadReq)
		require.NoError(t, err)
		defer reloadResp.Body.Close()
		require.Equal(t, http.StatusOK, reloadResp.StatusCode,
			"issue #2229 guard setup: reload with the account bearer must succeed")
		time.Sleep(500 * time.Millisecond) // same grace the retention test waits

		oldReq, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
		require.NoError(t, err)
		oldReq.Header.Set("Authorization", "Bearer "+raw)
		oldResp, err := gw.Do(oldReq)
		require.NoError(t, err)
		defer oldResp.Body.Close()
		require.Equal(t, http.StatusOK, oldResp.StatusCode,
			"issue #2229 guard: an OLD existing login token row must still authenticate")
	})

	t.Run("login does not remove an old row", func(t *testing.T) {
		gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
		onboardAdmin2229(t, gw)
		_, hash := legacyRawToken2229(t)
		appendLegacyRow2229(t, gw, "admin", hash)
		require.True(t, tokenRowWithHash2229(t, gw, "admin", hash),
			"positive control: the leftover row must be on disk before login")

		loginAdmin2229(t, gw)

		// The oracle is the OLD ROW's survival, not the row count: on the
		// pre-change code a login still appends its own row (that is RED row
		// 3's business), and after the change it adds none — either way the
		// leftover row must still be there ("no clean-up of old rows").
		require.True(t, tokenRowWithHash2229(t, gw, "admin", hash),
			"issue #2229 guard: a later login must not clean up old token rows — "+
				"the leftover row must still be in config.json")
	})
}

// tokenRowWithHash2229 reports whether <username>'s tokens in config.json on
// disk contain an entry with exactly <hash>.
func tokenRowWithHash2229(t *testing.T, gw *testutil.TestGateway, username, hash string) bool {
	t.Helper()
	raw, err := os.ReadFile(gw.ConfigPath())
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	gwMap, ok := m["gateway"].(map[string]any)
	if !ok {
		return false
	}
	users, ok := gwMap["users"].([]any)
	if !ok {
		return false
	}
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok || um["username"] != username {
			continue
		}
		toks, _ := um["tokens"].([]any)
		for _, tok := range toks {
			if tm, ok := tok.(map[string]any); ok && tm["hash"] == hash {
				return true
			}
		}
		return false
	}
	return false
}
