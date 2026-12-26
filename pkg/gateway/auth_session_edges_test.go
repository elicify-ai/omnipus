// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// auth_session_edges_test.go — checker round 3, removed-tests #14, #15, #17
// and #25: the old single-slot middleware (RequireSessionCookieOrBearer,
// session_cookie_test.go at release 460841689b:420–640) was removed with its
// API; this file pins the surviving oracles against the new auth chain.
// #12 (cookie-only passes), #13 (bearer-only passes) and #16 (neither → 401)
// are already covered by wave3_bearer_auth_test.go::TestWithAuthAcceptsSessionCookie,
// TestWithAuthBearerStillWorks and TestNoCredentialReturns401 — this file
// adds what those do not carry: the both-present rows (#14/#15), the
// nil-context config fallback (#17) and the no-restart usability of a fresh
// sign-in (#25). Oracles come from spec line 265 and FR-081, never from the
// code's output.
package gateway

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// laneEBothAuthAPI builds the withAuth fixture: two accounts, each with its
// own app token, and one seeded store sign-in per account. The two sign-ins
// go into the store file in ONE write (laneCSeedStoreUsers): the singular
// helper writes a whole file per call and a second call would clobber the
// first account's entry (caught by this addendum's own diagnostic run).
func laneEBothAuthAPI(t *testing.T) (*restAPI, string, string, string, string) {
	t.Helper()
	os.Unsetenv("OMNIPUS_BEARER_TOKEN")
	tmpDir := t.TempDir()
	cookies := laneCSeedStoreUsers(t, tmpDir, "cookie-user", "bearer-user")
	cookieA, cookieB := cookies["cookie-user"], cookies["bearer-user"]
	tokenA := "omnipus_" + strings.Repeat("3", 64)
	tokenB := "omnipus_" + strings.Repeat("4", 64)
	hashA, err := bcrypt.GenerateFromPassword([]byte(tokenA), bcrypt.MinCost)
	require.NoError(t, err)
	hashB, err := bcrypt.GenerateFromPassword([]byte(tokenB), bcrypt.MinCost)
	require.NoError(t, err)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Users: []config.UserConfig{
				{Username: "cookie-user", Tokens: []config.TokenEntry{{Hash: config.BcryptHash(hashA)}}},
				{Username: "bearer-user", Tokens: []config.TokenEntry{{Hash: config.BcryptHash(hashB)}}},
			},
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: tmpDir, DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096},
			List: []config.AgentConfig{{ID: "mia", Home: tmpDir}},
		},
	}
	api := &restAPI{
		agentLoop:     mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{}),
		allowedOrigin: "http://localhost:3000",
		homePath:      tmpDir, // the store (FR-092) reads the seeded browser_sessions.json here
	}
	return api, cookieA, cookieB, tokenA, tokenB
}

// TestWithAuth_BothCredentials_BearerWins — removed tests #14 (both same
// user passes) and #15 (both different users), whose cookie-wins answer was
// changed by spec line 265 and FR-081: a request carrying an Authorization
// header is a BEARER request and never acts as a browser sign-in, whatever
// cookie rides along.
func TestWithAuth_BothCredentials_BearerWins(t *testing.T) {
	api, cookieA, cookieB, tokenA, tokenB := laneEBothAuthAPI(t)

	capture := func(t *testing.T, cookie, bearer string) (int, *config.UserConfig, bool) {
		t.Helper()
		var gotUser *config.UserConfig
		var viaCookie bool
		handler := api.withAuth(func(w http.ResponseWriter, r *http.Request) {
			gotUser, _ = r.Context().Value(UserContextKey{}).(*config.UserConfig)
			viaCookie, _ = r.Context().Value(sessionCookieAuthContextKey{}).(bool)
			w.WriteHeader(http.StatusOK)
		})
		r := httptest.NewRequest(http.MethodGet, "/api/v1/state", nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookie})
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		handler(w, r)
		return w.Code, gotUser, viaCookie
	}

	t.Run("both credentials of the same account → authenticated once, through the bearer's path (#14)", func(t *testing.T) {
		code, user, viaCookie := capture(t, cookieA, tokenA)
		require.Equal(t, http.StatusOK, code, "a cookie and a bearer of the same account authenticate (removed #14)")
		require.NotNil(t, user)
		assert.Equal(t, "cookie-user", user.Username)
		require.False(t, viaCookie,
			"FR-081: the request authenticated by a bearer never acts as a browser sign-in")
	})

	t.Run("cookie and bearer of different accounts → the bearer's principal wins (#15, changed by FR-081)", func(t *testing.T) {
		code, user, viaCookie := capture(t, cookieA, tokenB)
		require.Equal(t, http.StatusOK, code, "the request still authenticates")
		require.NotNil(t, user)
		require.Equal(t, "bearer-user", user.Username,
			"spec line 265 / FR-081: the bearer credential wins — the old cookie-wins answer is retired")
		require.False(t, viaCookie, "the cookie is not consulted when a bearer is presented")
	})

	t.Run("the browser sign-in a bearer request acts as is nil (FR-081)", func(t *testing.T) {
		var gotSignIn any
		handler := api.withAuth(func(w http.ResponseWriter, r *http.Request) {
			gotSignIn = middleware.BrowserSignInFrom(r.Context())
			w.WriteHeader(http.StatusOK)
		})
		r := httptest.NewRequest(http.MethodGet, "/api/v1/state", nil)
		r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookieB})
		r.Header.Set("Authorization", "Bearer "+tokenA)
		w := httptest.NewRecorder()
		handler(w, r)
		require.Equal(t, http.StatusOK, w.Code)
		require.Nil(t, gotSignIn,
			"FR-081: a bearer-authenticated request acts as no browser sign-in, even with a valid cookie alongside")
	})
}

// TestWithAuth_NilContextConfig_FallsBackToGetConfig — removed test #17's
// replacement against the new code: the old RequireSessionCookieOrBearer
// answered a nil getCfg with 500 "config unavailable" and panicked at wiring
// time on a nil callback (removed #19); the new chain has no getCfg
// indirection to pass nil to — it prefers the configSnapshotMiddleware's
// snapshot and falls back to agentLoop.GetConfig() when that middleware did
// not run (rest.go::withAuthAndBodyLimit), logging a warn. Never a 500,
// never a panic; the fallback is real and observable.
func TestWithAuth_NilContextConfig_FallsBackToGetConfig(t *testing.T) {
	api, cookieA, cookieB, _, _ := laneEBothAuthAPI(t)
	// Fixture premise, observed the same way the fixture account checks
	// observe it: the one-write seed put each sign-in on its own account.
	require.Equal(t, "cookie-user", laneCCookieAccount(t, api, cookieA),
		"fixture: the seeded cookie-user sign-in authenticates as cookie-user")
	require.Equal(t, "bearer-user", laneCCookieAccount(t, api, cookieB),
		"fixture: the seeded bearer-user sign-in authenticates as bearer-user")

	capture := laneCCaptureLogs(t)
	var gotUser *config.UserConfig
	handler := api.withAuth(func(w http.ResponseWriter, r *http.Request) {
		gotUser, _ = r.Context().Value(UserContextKey{}).(*config.UserConfig)
		w.WriteHeader(http.StatusOK)
	})
	// Deliberately no configSnapshotMiddleware in this chain: the context
	// carries no config snapshot, which is the old nil-getCfg case's shape.
	r := httptest.NewRequest(http.MethodGet, "/api/v1/state", nil)
	r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookieA})
	w := httptest.NewRecorder()
	handler(w, r)

	require.Equal(t, http.StatusOK, w.Code,
		"the fallback authenticates the request — never the old 500 'config unavailable' (removed #17), never a panic (removed #19)")
	require.NotNil(t, gotUser)
	require.Equal(t, "cookie-user", gotUser.Username)
	found := false
	for _, rec := range capture.records {
		if rec.level.String() == "WARN" && strings.Contains(rec.msg, "configFromContext returned nil") {
			found = true
		}
	}
	require.True(t, found, "the fallback logs its warn naming the missing config snapshot")
}

// TestLogin_UsableImmediatelyWithoutRestart — removed test #25
// (TestSessionUsableWithoutRestart): a credential issued against the account
// is usable AT ONCE through the real chain, with no restart. The old test
// issued the retired single-slot cookie via middleware.IssueSessionCookie;
// the replacement drives the real sign-in flow (POST /api/v1/auth/login →
// the browser sign-in store) and reads the login-minted cookie immediately.
func TestLogin_UsableImmediatelyWithoutRestart(t *testing.T) {
	home := t.TempDir()
	srv := laneCStartGatewayCfg(t, laneCFixtureConfig(home), home)
	b := laneCLogin(t, srv) // the real sign-in flow, no restart in between
	res := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode,
		"a login-minted browser sign-in authenticates immediately after the login, with no restart (removed #25)")
	m := laneCDecode(t, res)
	require.Equal(t, float64(10), m["max_sessions"], "the response is the real list, not an error shape")

	who := b.do(http.MethodGet, "/api/v1/auth/validate", nil, false)
	defer who.Body.Close()
	laneCRequireStatus(t, who, http.StatusOK, "GET /auth/validate with the login-minted cookie")
	require.Equal(t, laneCUsername, laneCDecode(t, who)["username"],
		"the login-minted cookie is signed in as the user who logged in")
}
