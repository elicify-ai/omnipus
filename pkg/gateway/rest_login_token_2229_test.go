// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_login_token_2229_test.go — issue #2229:
// "each sign-in response (login and onboarding complete) carries a
// long-lived access token that the web app never stores or uses. Stop
// creating it." Bound by the issue #2229 requirement: no sign-in answer
// contains a token; the tool token is
// the file <OMNIPUS_HOME>/cli.token created at gateway start if missing; token
// leaves BOTH LoginResponse AND OnboardingCompleteResponse; NOTHING REPLACES
// IT; neither route stores a token row any more; a leftover row is removed
// at the user's next sign-in with the password (issue #2229 follow-up).
//
// RED rows (fail on the pre-change code, for the right reason — the routes
// still mint, return and store tokens today):
//  1. the login answer's COMPLETE set of top-level JSON keys equals the
//     expected list (current keys minus token), and no header or cookie
//     other than the session/CSRF pair carries a bearer-like value;
//  2. the onboarding-complete answer (local mode) meets its expected key
//     list, with the same bearer-delivery scan;
//  3. neither route stores a new row in the user's token list (full row
//     hash-set identity, not just a count).
//
// GUARD rows (pass today; must keep passing after the change):
//  4. cookie sign-in still works after BOTH sign-ins — the cookies issued
//     by onboarding, and the cookies issued by login;
//  6. an OLD existing login-token row still authenticates on its own; the
//     row-6 login subtest turns with the follow-up: a browser login removes
//     the user's old rows (issue #2229 follow-up).
//
// Expected key lists and their source (the rule:
// "compare the COMPLETE set of top-level JSON keys in the answer with the
// expected list — the current answer keys minus token"):
//   - login: the pre-change answer is gen.LoginResponse{token, username}
//     (rest_auth.go HandleLogin; the struct's warning field is documented
//     "Never present on POST /auth/login"), so expected = {username}.
//   - onboarding complete: the pre-change local-mode answer is
//     gen.OnboardingCompleteResponse{token(omitempty), username, warning}
//     (rest_onboarding.go; warning is the documented conditional advisory
//     the handler attaches for plaintext-key storage / unverified-key
//     outcomes), so expected = {username} or {username, warning}.
//     The contracts themselves are guarded by make verify-contracts.
//
// Oracles come from the issue text and the requirement above, never from the
// current handler output. Strengthened to: complete-key-set comparison,
// nothing-replaces-it delivery scan,
// hash-set identity, onboarding-cookie guard, bounded retry.
package gateway

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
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

// signInResponse2229 is everything one sign-in answer hands back that the
// #2229 oracles inspect: the body, the session/CSRF cookies, and the full
// header+cookie surface for the nothing-replaces-it scan.
type signInResponse2229 struct {
	body          []byte
	sessionCookie *http.Cookie
	csrfCookie    *http.Cookie
	header        http.Header
	cookies       []*http.Cookie
}

// onboardAdmin2229 completes onboarding for admin/admin123 against gw, with
// the provider endpoint pointed at a hermetic stand-in (rest_onboarding_test.go's
// hermeticOnboardBody). Returns the raw response body.
func onboardAdmin2229(t *testing.T, gw *testutil.TestGateway) []byte {
	t.Helper()
	return onboardAdminWithCookies2229(t, gw).body
}

// onboardAdminWithCookies2229 is onboardAdmin2229 plus the full answer
// surface: local-mode onboarding "issues the session and CSRF cookies here —
// this IS the sign-in" (rest_onboarding.go), and the answer's header+cookie
// surface feeds the nothing-replaces-it scan.
//
// The /api/v1/onboarding/complete route is rate-limited to 3 requests/minute
// per IP by a package-global limiter (rest_auth.go onboardingCompleteLimiter),
// and every gateway instance in one test binary shares the 127.0.0.1 bucket —
// so a suite of fresh-install tests legitimately exhausts it. A 429 is retried
// ONLY when the body is that shared limiter's ("rate limit"); the retry
// deadline is checked before every attempt, each wait is capped at 65 s AND at
// the remaining budget, and an exhausted budget fails loudly. The per-test
// assertion ("this test's onboarding succeeds") is never relaxed.
func onboardAdminWithCookies2229(t *testing.T, gw *testutil.TestGateway) *signInResponse2229 {
	t.Helper()
	body := hermeticOnboardBody(t,
		`{"provider":{"auth_method":"api_key","id":"openai","api_key":"sk-test"},`+
			`"admin":{"username":"admin","password":"admin123"}}`)

	deadline := time.Now().Add(4 * time.Minute)
	for attempt := 1; ; attempt++ {
		require.True(t, time.Now().Before(deadline),
			"onboarding retry budget exhausted before attempt %d — the shared per-IP "+
				"onboarding limiter window never cleared within 4 minutes", attempt)

		req, err := gw.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := gw.Do(req)
		require.NoError(t, err)
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, err)

		if resp.StatusCode == http.StatusOK {
			ans := &signInResponse2229{body: raw, header: resp.Header, cookies: resp.Cookies()}
			for _, c := range resp.Cookies() {
				switch c.Name {
				case middleware.SessionCookieName:
					ans.sessionCookie = c
				case middleware.CSRFCookieName, middleware.CSRFCookieNameHTTP:
					ans.csrfCookie = c
				}
			}
			require.NotNil(t, ans.sessionCookie,
				"issue #2229 guard: onboarding (local mode) must still issue the session cookie — it IS the sign-in")
			require.NotEmpty(t, ans.sessionCookie.Value)
			require.NotNil(t, ans.csrfCookie,
				"issue #2229 guard: onboarding (local mode) must still issue the CSRF cookie")
			require.NotEmpty(t, ans.csrfCookie.Value)
			return ans
		}
		if resp.StatusCode == http.StatusTooManyRequests &&
			strings.Contains(strings.ToLower(string(raw)), "rate limit") {
			wait := retryAfterSeconds2229(resp.Header.Get("Retry-After"), string(raw))
			if remaining := time.Until(deadline); wait > remaining {
				require.Fail(t, "onboarding 429 wait exceeds the remaining retry budget",
					"wait %s, remaining %s — not sleeping past the deadline", wait, remaining)
			}
			t.Logf("onboarding 429 (shared per-IP onboarding budget); retrying in %s (attempt %d)", wait, attempt)
			time.Sleep(wait)
			// The server closes an idle connection after 30 s and the wait can
			// be exactly that long, so the next request must open a new one.
			gw.HTTPClient.CloseIdleConnections()
			continue
		}
		require.Fail(t, "issue #2229 precondition: onboarding must succeed",
			"got %d (response: %s)", resp.StatusCode, string(raw))
	}
}

// retryAfterSeconds2229 reads the 429's Retry-After (header first, then the
// body's "retry after N seconds" text). Every wait is capped at 65 s —
// clearing the limiter's 1-minute window — whatever the header claims.
func retryAfterSeconds2229(header, body string) time.Duration {
	wait := 65 * time.Second
	if n, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && n > 0 {
		wait = time.Duration(n)*time.Second + 2*time.Second
	} else if i := strings.Index(body, "retry after "); i >= 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(body[i+len("retry after "):])); err == nil && n > 0 {
			wait = time.Duration(n)*time.Second + 2*time.Second
		}
	}
	if wait > 65*time.Second {
		wait = 65 * time.Second
	}
	return wait
}

// loginAdmin2229 logs admin/admin123 in against gw and returns the full
// sign-in answer surface.
func loginAdmin2229(t *testing.T, gw *testutil.TestGateway) *signInResponse2229 {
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

	ans := &signInResponse2229{body: raw, header: resp.Header, cookies: resp.Cookies()}
	for _, c := range resp.Cookies() {
		switch c.Name {
		case middleware.SessionCookieName:
			ans.sessionCookie = c
		case middleware.CSRFCookieName, middleware.CSRFCookieNameHTTP:
			ans.csrfCookie = c
		}
	}
	require.NotNil(t, ans.sessionCookie, "issue #2229 guard: login must still issue the session cookie")
	require.NotEmpty(t, ans.sessionCookie.Value)
	require.NotNil(t, ans.csrfCookie, "issue #2229 guard: login must still issue the CSRF cookie")
	require.NotEmpty(t, ans.csrfCookie.Value)
	return ans
}

// assertAnswerKeys2229 — compare the COMPLETE
// set of top-level JSON keys in a real sign-in answer against the expected
// list ("the current answer keys minus token" — #2229:
// "token leaves LoginResponse AND OnboardingCompleteResponse;
// nothing replaces it"). One check catches renamed, missing and extra fields.
// allowedSets lists the acceptable complete key sets (sorted); the onboarding
// answer carries the documented conditional warning field, so it allows both
// shapes. The username key doubles as the positive control — required in
// every set — proving the body parsed and really is a sign-in answer.
func assertAnswerKeys2229(t *testing.T, body []byte, what string, allowedSets ...[]string) {
	t.Helper()
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &m), "%s must return a parseable JSON object", what)
	got := make([]string, 0, len(m))
	for k := range m {
		got = append(got, k)
	}
	sort.Strings(got)
	for _, allowed := range allowedSets {
		if strings.Join(allowed, ",") == strings.Join(got, ",") {
			return
		}
	}
	require.Fail(t, "issue #2229: sign-in answer key set must match the expected list",
		"%s: got keys %v; allowed sets: %v — the requirement removes token and nothing replaces it",
		what, got, allowedSets)
}

// assertNoBearerDelivery2229 — #2229: "nothing replaces it". No
// response header, and no cookie other than the session and CSRF pair, may
// carry a bearer-like value ("omnipus_" prefix): a renamed field or a second
// delivery channel for the token fails here, on the pre-change code AND after
// any future change.
func assertNoBearerDelivery2229(t *testing.T, header http.Header, cookies []*http.Cookie) {
	t.Helper()
	for key, vals := range header {
		if key == http.CanonicalHeaderKey("Set-Cookie") {
			continue // cookie values are scanned by name below
		}
		for _, v := range vals {
			require.NotContains(t, v, "omnipus_",
				"issue #2229 (requirement: nothing replaces it): response header %q carries a bearer-like value", key)
		}
	}
	for _, c := range cookies {
		switch c.Name {
		case middleware.SessionCookieName, middleware.CSRFCookieName, middleware.CSRFCookieNameHTTP:
			continue // the sign-in cookies themselves
		}
		require.NotContains(t, c.Value, "omnipus_",
			"issue #2229 (requirement: nothing replaces it): response cookie %q carries a bearer-like value", c.Name)
	}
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

// tokenRowHashes2229 returns the SORTED set of token-row hashes of
// <username> in config.json on disk — the full row identity, so a replacement
// that preserves the count cannot pass as "no new row".
func tokenRowHashes2229(t *testing.T, gw *testutil.TestGateway, username string) []string {
	t.Helper()
	raw, err := os.ReadFile(gw.ConfigPath())
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	var hashes []string
	gwMap, _ := m["gateway"].(map[string]any)
	users, _ := gwMap["users"].([]any)
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok || um["username"] != username {
			continue
		}
		toks, _ := um["tokens"].([]any)
		for _, tok := range toks {
			if tm, ok := tok.(map[string]any); ok {
				h, _ := tm["hash"].(string)
				hashes = append(hashes, h)
			}
		}
		break
	}
	sort.Strings(hashes)
	return hashes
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
// <username>'s tokens in config.json on disk — a leftover row from an install
// that predates issue #2229. Such a row keeps working until the user's next
// sign-in with the password, which removes it (issue #2229 follow-up).
func appendLegacyRow2229(t *testing.T, gw *testutil.TestGateway, username, hash string) {
	t.Helper()
	raw, err := os.ReadFile(gw.ConfigPath())
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	gwMap, gwOk := m["gateway"].(map[string]any)
	if !gwOk {
		t.Fatalf("config.json must carry a gateway object to plant a token row")
	}
	users, usersOk := gwMap["users"].([]any)
	if !usersOk {
		t.Fatalf("config.json gateway must carry a users array to plant a token row")
	}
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

// cookieOnlyAgentsGet2229 issues GET /api/v1/agents with ONLY the given
// session+CSRF cookies (no Authorization header — the SPA shape under
// ADR-044) and returns the response for status assertions.
func cookieOnlyAgentsGet2229(t *testing.T, gw *testutil.TestGateway,
	sessionCookie, csrfCookie *http.Cookie) *http.Response {
	t.Helper()
	req, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
	require.NoError(t, err)
	req.Header.Del("Authorization")
	req.AddCookie(sessionCookie)
	req.AddCookie(csrfCookie)
	req.Header.Set("X-Csrf-Token", csrfCookie.Value)
	resp, err := gw.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// unauthenticatedAgentsGet2229 issues GET /api/v1/agents with no cookie and
// no bearer, for the negative control.
func unauthenticatedAgentsGet2229(t *testing.T, gw *testutil.TestGateway) *http.Response {
	t.Helper()
	req, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
	require.NoError(t, err)
	req.Header.Del("Authorization")
	resp, err := gw.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// TestLoginAnswer2229_NoTokenField — RED row 1. The login answer's COMPLETE
// key set must equal the expected list ({username} — the pre-change keys
// {token, username} minus token; the struct's warning field is documented
// "Never present on POST /auth/login"), and nothing on the answer replaces
// the token (no header, no non-sign-in cookie, carries a bearer-like value).
// Fails on the pre-change code, where HandleLogin returns
// gen.LoginResponse{Token: …} and the generated type marshals "token" always
// (json tag without omitempty).
func TestLoginAnswer2229_NoTokenField(t *testing.T) {
	gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
	onboardAdmin2229(t, gw)
	ans := loginAdmin2229(t, gw)
	assertAnswerKeys2229(t, ans.body, "login answer", []string{"username"})
	assertNoBearerDelivery2229(t, ans.header, ans.cookies)
}

// TestOnboardingAnswer2229_NoTokenField — RED row 2. The onboarding-complete
// answer (local mode — EditionCore, the everyday open-source mode the issue
// is about, pinned explicitly per the rest_onboarding_local_test.go
// convention instead of relying on the source default) must carry exactly the
// expected keys ({username}, plus the documented conditional warning), and
// nothing on the answer replaces the token. Fails on the pre-change code,
// where HandleCompleteOnboarding sets OnboardingCompleteResponse.Token in
// local mode.
func TestOnboardingAnswer2229_NoTokenField(t *testing.T) {
	withEdition(t, config.EditionCore)
	gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
	ans := onboardAdminWithCookies2229(t, gw)
	assertAnswerKeys2229(t, ans.body, "onboarding-complete answer",
		[]string{"username"}, []string{"username", "warning"})
	assertNoBearerDelivery2229(t, ans.header, ans.cookies)
}

// TestSignIn2229_StoresNoNewTokenRow — RED row 3, both routes. Neither route
// stores a new row in the user's token list any more (#2229: "neither route
// stores a token row any more"). The login subtest requires the token list
// EMPTY after the login — issue #2229 follow-up: the first browser login
// removes the user's old rows; the before-login positive control still
// anchors on the planted row's hash being readable.
func TestSignIn2229_StoresNoNewTokenRow(t *testing.T) {
	t.Run("login stores no new token row", func(t *testing.T) {
		gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
		onboardAdmin2229(t, gw)
		// Plant one old-style token row (the leftover state of an install
		// that predates issue #2229, same mechanism as the old-row guard
		// below). The fix makes onboarding store no row — that is the
		// onboarding subtest's own point — so this subtest's precondition and
		// positive control must anchor on a planted row, not an onboarding-era
		// one. The control therefore requires the planted hash itself to be
		// readable, not a specific set size: on the pre-change code the old
		// onboarding row is still there next to the planted one, and only the
		// planted hash being readable rules out an empty read passing as
		// "no new row".
		_, plantedHash := legacyRawToken2229(t)
		appendLegacyRow2229(t, gw, "admin", plantedHash)
		beforeHashes := tokenRowHashes2229(t, gw, "admin")
		require.NotEmpty(t, beforeHashes,
			"positive control: the token set must be readable and non-empty before login")
		require.Contains(t, beforeHashes, plantedHash,
			"positive control: the planted row's exact hash must be readable before login — "+
				"an empty read must not pass as 'no new row'")

		loginAdmin2229(t, gw)

		// Issue #2229 follow-up: the first browser login removes the user's
		// old tokens rows — the list must be EMPTY after the login.
		afterHashes := tokenRowHashes2229(t, gw, "admin")
		require.Empty(t, afterHashes,
			"issue #2229: the first browser login removes the user's old tokens rows — "+
				"the token list must be empty after login, got %v", afterHashes)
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
// working after BOTH sign-ins (#2229: "sign-in by cookie works after
// both"): the cookies ONBOARDING issues (local mode's own sign-in) and the
// cookies LOGIN issues, each authenticated against a protected request before
// and independent of the other, each with the same unauthenticated 401
// negative control. The gateway boots with auth ENFORCED (WithBearerAuth sets
// dev_mode_bypass false); its only authentication authority at boot is the
// legacy OMNIPUS_BEARER_TOKEN env credential, which would keep the pre-auth
// onboarding window closed. The window check reads os.Getenv at request time
// (hasAuthenticationAuthority, rest_auth.go) and the gateway runs in this
// process, so unsetting the env credential after boot opens the window —
// without ever touching dev_mode_bypass, config.json, or any bearer. The
// harness's t.Setenv ran first, so the test framework restores the value at
// test end. No t.Parallel: the env change is process-wide. A cookie-only 200
// is therefore a real oracle: an unauthenticated request to the same endpoint
// must 401, proving the session cookie did the work. No sign-in answer's
// token is used anywhere, so the guard keeps passing after #2229.
func TestCookieSignIn2229_WorksAfterSignIn(t *testing.T) {
	gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty(), testutil.WithBearerAuth())
	require.NoError(t, os.Unsetenv("OMNIPUS_BEARER_TOKEN")) // t.Setenv's cleanup restores it

	t.Run("cookies issued by onboarding authenticate", func(t *testing.T) {
		ans := onboardAdminWithCookies2229(t, gw) // before any login

		noAuthResp := unauthenticatedAgentsGet2229(t, gw)
		defer noAuthResp.Body.Close() // lint bodyclose
		require.Equal(t, http.StatusUnauthorized, noAuthResp.StatusCode,
			"issue #2229 guard setup: without a cookie the endpoint must refuse (auth is enforced)")

		cookieResp := cookieOnlyAgentsGet2229(t, gw, ans.sessionCookie, ans.csrfCookie)
		defer cookieResp.Body.Close() // lint bodyclose
		require.Equal(t, http.StatusOK, cookieResp.StatusCode,
			"issue #2229 guard: the session cookie ONBOARDING issued must authenticate (it IS the sign-in)")
	})

	t.Run("cookies issued by login authenticate", func(t *testing.T) {
		ans := loginAdmin2229(t, gw)

		noAuthResp := unauthenticatedAgentsGet2229(t, gw)
		defer noAuthResp.Body.Close() // lint bodyclose
		require.Equal(t, http.StatusUnauthorized, noAuthResp.StatusCode,
			"issue #2229 guard setup: without a cookie the endpoint must refuse (auth is enforced)")

		cookieResp := cookieOnlyAgentsGet2229(t, gw, ans.sessionCookie, ans.csrfCookie)
		defer cookieResp.Body.Close() // lint bodyclose
		require.Equal(t, http.StatusOK, cookieResp.StatusCode,
			"issue #2229 guard: cookie sign-in must keep working after sign-in")
	})
}

// TestOldLoginTokenRow2229_StillWorks — GUARD row 6. An OLD existing
// login-token row keeps working until its user's next sign-in with the
// password, which removes it (issue #2229 follow-up). Two subtests:
//
//   - still-authenticates: a legacy-shaped leftover row, seeded into config
//     and made live through the production-shaped /reload path, still
//     authenticates a bearer request.
//   - login removes an old row: the first browser login removes the user's
//     old tokens rows (issue #2229 follow-up). safeUpdateConfigJSON is a
//     file read-modify-write (rest_config.go::safeUpdateConfigJSON), so the
//     row's removal is observable in config.json on disk without a reload.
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
		// POST /reload only queues the reload: wait until the planted row is live.
		waitBearerLive2229F2(t, gw, raw)

		oldReq, err := gw.NewRequest(http.MethodGet, "/api/v1/agents", nil)
		require.NoError(t, err)
		oldReq.Header.Set("Authorization", "Bearer "+raw)
		oldResp, err := gw.Do(oldReq)
		require.NoError(t, err)
		defer oldResp.Body.Close()
		require.Equal(t, http.StatusOK, oldResp.StatusCode,
			"issue #2229 guard: an OLD existing login token row must still authenticate")
	})

	t.Run("login removes an old row", func(t *testing.T) {
		gw := testutil.StartTestGateway(t, testutil.WithAllowEmpty())
		onboardAdmin2229(t, gw)
		_, hash := legacyRawToken2229(t)
		appendLegacyRow2229(t, gw, "admin", hash)
		require.True(t, tokenRowWithHash2229(t, gw, "admin", hash),
			"positive control: the leftover row must be on disk before login")

		loginAdmin2229(t, gw)

		// The oracle is the OLD ROW's removal: the first browser login
		// removes the user's old tokens rows (issue #2229 follow-up), so the
		// planted leftover row must be gone from config.json.
		require.False(t, tokenRowWithHash2229(t, gw, "admin", hash),
			"issue #2229: the first browser login must remove the user's old token rows — "+
				"the leftover row is still in config.json")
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
