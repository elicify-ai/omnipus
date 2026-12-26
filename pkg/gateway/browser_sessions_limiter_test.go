// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_limiter_test.go — RED test for #1096 lane C:
// order 21 TestAuthLimiters_IsolatedPerTest — eleven sign-ins in one test do
//
//	not trip a shared limiter (#598, FR-098): the test fixture resets
//	every package-level auth limiter (globalLoginLimiter and its
//	siblings reauthLimiter and configLimiter) before the test's first
//	request and again in t.Cleanup; the poisoned state is proven real
//	first, and the production limits are proven unchanged after.
//
// The fixture below IS the rider's deliverable (test code only — production
// limiters stay as they are). RED component on release: the feature side of
// the leg (the sign-ins joining the signed-in set, GET /auth/browser-sessions)
// does not exist, so the leg fails naming that; the limiter legs themselves
// pin behaviour that must stay (429 after 5 failures, production unchanged).
package gateway

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// laneCFreshAuthLimiters is the FR-098 fixture: every package-level auth
// limiter is reset before the test's first request and again in t.Cleanup,
// so a test that signs in eleven times cannot trip a limiter an earlier test
// in the same binary poisoned, and cannot poison one for a later test.
// Tests using this fixture (or the bcrypt compare hook) never run in
// parallel; none of the lane C tests call t.Parallel.
func laneCFreshAuthLimiters(t *testing.T) {
	t.Helper()
	reset := func() {
		globalLoginLimiter = newLoginRateLimiter()
		reauthLimiter = newAPIRateLimiter(10, 1*time.Minute)
		configLimiter = newAPIRateLimiter(240, 1*time.Minute)
	}
	reset()
	t.Cleanup(reset)
}

// laneCLoginStatus posts one login attempt from a throwaway jar and returns
// the status code (the limiter's observable).
func laneCLoginStatus(t *testing.T, srv *httptest.Server, username, password string) int {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	b := &laneCBrowser{t: t, srv: srv, client: &http.Client{Jar: jar}}
	res := b.raw(http.MethodPost, "/api/v1/auth/login",
		map[string]any{"username": username, "password": password})
	defer res.Body.Close()
	return res.StatusCode
}

// TestAuthLimiters_IsolatedPerTest — order 21.
func TestAuthLimiters_IsolatedPerTest(t *testing.T) {
	// Given: the package login limiter used up by an earlier step in the same
	// test binary — five wrong-password sign-ins — and a check that a further
	// wrong-password sign-in answers 429 (the poisoned state is real).
	home := t.TempDir()
	srv := laneCStartGateway(t, home)
	for i := 0; i < 5; i++ {
		require.Equal(t, http.StatusUnauthorized, laneCLoginStatus(t, srv, laneCUsername, "wrong-pass-"+string(rune('a'+i))),
			"poison leg %d: a wrong-password sign-in answers 401", i+1)
	}
	poisoned := laneCLoginStatus(t, srv, laneCUsername, "wrong-again")
	require.Equal(t, http.StatusTooManyRequests, poisoned,
		"the poisoned state must be real: the 6th failed sign-in answers 429 after 5 failures (#598, production limit unchanged)")

	// When: a new test starts through the fixture and signs in 11 times with
	// the right password. The fixture resets every package limiter before the
	// first request.
	laneCFreshAuthLimiters(t)
	home2 := t.TempDir()
	srv2 := laneCStartGateway(t, home2)
	var last *laneCBrowser
	for i := 0; i < 11; i++ {
		// laneCLogin requires HTTP 200 internally: a shared-limiter 429 fails
		// here, naming the limiter the fixture must have cleared.
		last = laneCLogin(t, srv2)
	}
	// Then: none answered 429 — the eleventh sign-in succeeded through the
	// fixture's fresh limiters. Feature side: the sign-ins joined the
	// signed-in set (cap 10 held) — the route does not exist on release.
	res := last.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK,
		"the eleven sign-ins must join the signed-in set (FR-098's test context needs the set); "+
			"release has no /auth/browser-sessions route")
	rows := laneCListSessions(t, last)
	require.Len(t, rows, 10, "the cap still holds after eleven sign-ins (founder cap of 10)")

	// And: the existing limiter tests still see 429 after 5 failures —
	// the fixture must not have weakened the production limits.
	laneCFreshAuthLimiters(t)
	home3 := t.TempDir()
	srv3 := laneCStartGateway(t, home3)
	for i := 0; i < 5; i++ {
		require.Equal(t, http.StatusUnauthorized, laneCLoginStatus(t, srv3, laneCUsername, "wrong-"+string(rune('a'+i))),
			"limits leg %d: a wrong-password sign-in answers 401", i+1)
	}
	require.Equal(t, http.StatusTooManyRequests, laneCLoginStatus(t, srv3, laneCUsername, "wrong-final"),
		"production limits are unchanged: 429 after 5 failures (FR-098 resets nothing in production)")
}
