// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Cookie-issuance and disk-state tests for HandleLogin.
// BDD test IDs: #70b, #70c
// Traces to: path-sandbox-and-capability-tiers-spec.md / (v4)
//
// (#70a, HandleRegisterAdmin cookie issuance, removed — single-user model,
// the register-admin endpoint was deleted along with the rest of the
// multi-account machinery.)

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// parseCookiesFromRecorder returns a map of Set-Cookie name → *http.Cookie.
func parseCookiesFromRecorder(w *httptest.ResponseRecorder) map[string]*http.Cookie {
	result := make(map[string]*http.Cookie)
	for _, c := range w.Result().Cookies() {
		result[c.Name] = c
	}
	return result
}

// loadDiskUsers reads config.json from dir and returns the users list.
func loadDiskUsers(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(data, &m))
	gw, ok := m["gateway"].(map[string]any)
	require.True(t, ok, "gateway key must be present")
	users, _ := gw["users"].([]any)
	var result []map[string]any
	for _, u := range users {
		um, ok := u.(map[string]any)
		if ok {
			result = append(result, um)
		}
	}
	return result
}

// ---------------------------------------------------------------------------
// #70b — HandleLogin cookie issuance
// BDD: Given a valid login request,
// When HandleLogin succeeds,
// Then Set-Cookie includes omnipus-session (HttpOnly, SameSite=Strict, Path=/,
// Max-Age=86400) and __Host-csrf (or csrf on plain HTTP).
// Disk state (FR-100, spec line 287): a browser_sessions.json entry exists
// whose hash is the hex SHA-256 digest of the cookie's secret part (FR-077).
// Traces to: path-sandbox-and-capability-tiers-spec.md
// ---------------------------------------------------------------------------

func TestHandleLogin_IssuesSessionCookie(t *testing.T) {
	tmpDir := t.TempDir()
	hash, err := bcrypt.GenerateFromPassword([]byte("TestPass123"), bcrypt.DefaultCost)
	require.NoError(t, err)
	createTestConfigWithUser(t, tmpDir, "cookieuser", string(hash))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: tmpDir, DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096},
		},
	}
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	body := `{"username":"cookieuser","password":"TestPass123"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	api.HandleLogin(w, req)

	require.Equal(t, http.StatusOK, w.Code)

	cookies := parseCookiesFromRecorder(w)

	// omnipus-session cookie must be present.
	sessionCookie, ok := cookies[middleware.SessionCookieName]
	require.True(t, ok, "Set-Cookie must include omnipus-session after login")

	// Session cookie attributes.
	assert.Equal(t, "/", sessionCookie.Path, "session cookie Path must be /")
	assert.True(t, sessionCookie.HttpOnly, "session cookie must be HttpOnly")
	assert.Equal(t, http.SameSiteStrictMode, sessionCookie.SameSite, "SameSite must be Strict")
	assert.Equal(t, middleware.SessionCookieMaxAge, sessionCookie.MaxAge, "MaxAge must be 86400")
	// Plain HTTP request: Secure must be false.
	assert.False(t, sessionCookie.Secure, "plain-HTTP login: Secure must be false")

	// CSRF cookie must also be present (either __Host-csrf or csrf).
	_, csrfTLS := cookies["__Host-csrf"]
	_, csrfHTTP := cookies["csrf"]
	assert.True(t, csrfTLS || csrfHTTP, "Set-Cookie must include CSRF cookie after login")

	// Disk state (FR-100, spec line 287): the sign-in lives in its own file
	// browser_sessions.json, never in config.json — the old single-slot
	// session_token_hash is removed (P3-B, spec line 289), so the login's
	// persistence oracle is a store entry whose hash is the hex SHA-256 digest of the
	// cookie's secret part (FR-077, the `<id>.<secret>` cookie form).
	entries := browserSessionEntriesOnDisk(t, tmpDir, "cookieuser")
	require.Len(t, entries, 1, "the login must store its sign-in in browser_sessions.json (FR-100)")
	id, secret, splitOK := browsersession.SplitCookie(sessionCookie.Value)
	require.True(t, splitOK, "the issued cookie must carry the <id>.<secret> form (FR-077)")
	require.Equal(t, entries[0]["id"], id, "the store entry's id is the cookie's id prefix")
	entryHash, _ := entries[0]["hash"].(string)
	require.NotEmpty(t, entryHash, "the store entry carries the encoded digest of the secret part")
	digest := sha256.Sum256([]byte(secret))
	assert.Equal(t, hex.EncodeToString(digest[:]), entryHash,
		"the store entry must hold SHA-256 of the cookie's secret part only")
	wrong, result := api.signInStore().Authenticate(id + "." + laneCWrongSecret(secret))
	require.Nil(t, wrong, "a correct id alone must not authenticate")
	require.Equal(t, browsersession.AuthNone, result, "the wrong secret must be refused")
}

func TestHandleLogin_BothCookiesEmitted(t *testing.T) {
	// Differentiation: two different users produce different session cookie values.
	tmpDir := t.TempDir()
	hash1, _ := bcrypt.GenerateFromPassword([]byte("Pass1111"), bcrypt.DefaultCost)
	hash2, _ := bcrypt.GenerateFromPassword([]byte("Pass2222"), bcrypt.DefaultCost)

	cfgJSON := map[string]any{
		"version":   1,
		"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{},
		"gateway": map[string]any{
			"users": []any{
				map[string]any{"username": "user1", "password_hash": string(hash1), "token_hash": "", "role": "admin"},
				map[string]any{"username": "user2", "password_hash": string(hash2), "token_hash": "", "role": "admin"},
			},
		},
	}
	data, err := json.Marshal(cfgJSON)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "config.json"), data, 0o600))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1", Port: 8080,
			Users: []config.UserConfig{
				{Username: "user1"},
				{Username: "user2"},
			},
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: tmpDir, DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096},
		},
	}
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	w1 := httptest.NewRecorder()
	r1 := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"username":"user1","password":"Pass1111"}`))
	r1.Header.Set("Content-Type", "application/json")
	api.HandleLogin(w1, r1)

	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"username":"user2","password":"Pass2222"}`))
	r2.Header.Set("Content-Type", "application/json")
	api.HandleLogin(w2, r2)

	require.Equal(t, http.StatusOK, w1.Code)
	require.Equal(t, http.StatusOK, w2.Code)

	cookies1 := parseCookiesFromRecorder(w1)
	cookies2 := parseCookiesFromRecorder(w2)

	session1 := cookies1[middleware.SessionCookieName]
	session2 := cookies2[middleware.SessionCookieName]

	require.NotNil(t, session1, "user1 login must produce a session cookie")
	require.NotNil(t, session2, "user2 login must produce a session cookie")

	// Differentiation: two different logins must produce different cookie values.
	assert.NotEqual(t, session1.Value, session2.Value,
		"two different user logins must produce different session token values (not hardcoded)")
}

// ---------------------------------------------------------------------------
// #70c — HandleLogout clears both cookies
// BDD: Given an authenticated user,
// When HandleLogout is called,
// Then both omnipus-session and csrf cookies are revoked (MaxAge ≤ 0).
// Traces to: path-sandbox-and-capability-tiers-spec.md
// ---------------------------------------------------------------------------

func TestHandleLogout_ClearsBothCookies(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "logoutcookie", "LogoutPass1")

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req = injectUser(req, "logoutcookie")
	w := httptest.NewRecorder()

	api.HandleLogout(w, req)

	require.Equal(t, http.StatusNoContent, w.Code, "logout must return 204")

	cookies := parseCookiesFromRecorder(w)

	// omnipus-session must be revoked.
	sessionCookie, ok := cookies[middleware.SessionCookieName]
	require.True(t, ok, "Set-Cookie for omnipus-session must be present on logout")
	assert.LessOrEqual(t, sessionCookie.MaxAge, 0,
		"omnipus-session MaxAge must be ≤ 0 on logout (revoked)")

	// CSRF cookie must be revoked (either __Host-csrf or csrf).
	csrfTLS, hasTLS := cookies["__Host-csrf"]
	csrfHTTP, hasHTTP := cookies["csrf"]
	if hasTLS {
		assert.LessOrEqual(t, csrfTLS.MaxAge, 0, "__Host-csrf MaxAge must be ≤ 0 on logout")
	} else if hasHTTP {
		assert.LessOrEqual(t, csrfHTTP.MaxAge, 0, "csrf MaxAge must be ≤ 0 on logout")
	} else {
		t.Error("logout must revoke either __Host-csrf or csrf cookie (MAJ-004)")
	}
}

// TestHandleLogout_ClearsSessionTokenHashOnDisk is REMOVED (Chief Architect
// ruling P3-B, 20 Dec 2026, 01:27Z): its whole point was the logout handler
// clearing the single-slot session_token_hash under gateway.users[] in
// config.json. That storage is gone: a logout ends one browser sign-in by
// removing its entry from browser_sessions.json (signed-in-browsers-spec.md
// line 287: "At gateway start the session store reads no session_token_hash
// and no session_issued_at from config.json (FR-100)"; line 289: the fields
// are removed from the user configuration type together with every reader).
// The logout behaviour is covered by the lane C tests TestLogout_EndsOnlyThisBrowser
// (order 16) and TestBrowserSessions_OldSingleSlotGrantsNothing (order 33,
// spec lines 287/289). The file stays (no deletion) as the tombstone of the
// removed test.

// TestRevokeUserToken_ClearsLegacyTokenHashWhenPresentedTokenVerifies covers
// revokeUserToken's legacy single-token_hash branch directly. This branch had
// ZERO test coverage anywhere in the suite before this test: grep confirmed no
// test file referenced revokeUserToken at all. Mutation-proven — deleting the
// legacy-clear block entirely left TestHandleLogout*/TestHandleLogin*/
// TestHandleChangePassword* all green (0 --- FAIL), because none of them ever
// populates a legacy token_hash in the first place; HandleLogin only ever
// writes to the tokens[] set (SEC-1/UAT #399).
func TestRevokeUserToken_ClearsLegacyTokenHashWhenPresentedTokenVerifies(t *testing.T) {
	const rawToken = "legacy-raw-token-abc123"
	hashBytes, err := bcrypt.GenerateFromPassword([]byte(rawToken), bcrypt.DefaultCost)
	require.NoError(t, err, "test setup: bcrypt hash of the legacy raw token")

	userMap := map[string]any{
		"token_hash": string(hashBytes),
	}

	revokeUserToken(userMap, rawToken, "")

	got, ok := userMap["token_hash"].(string)
	require.True(t, ok, "token_hash key must remain present (cleared to empty, not deleted)")
	assert.Empty(t, got,
		"revokeUserToken must clear the legacy token_hash when the presented raw token "+
			"verifies against it — this is the branch rest_auth.go:807-810 implements and it had "+
			"no test anywhere in the suite before this one")
}

// TestRevokeUserToken_LeavesLegacyTokenHashWhenPresentedTokenDoesNotVerify is
// the negative control for the test above — proves the clear is conditional
// on verification, not unconditional. Without this, a mutant that always
// clears token_hash regardless of the presented token would pass the
// positive test above.
func TestRevokeUserToken_LeavesLegacyTokenHashWhenPresentedTokenDoesNotVerify(t *testing.T) {
	const rawToken = "legacy-raw-token-abc123"
	hashBytes, err := bcrypt.GenerateFromPassword([]byte(rawToken), bcrypt.DefaultCost)
	require.NoError(t, err, "test setup: bcrypt hash of the legacy raw token")

	userMap := map[string]any{
		"token_hash": string(hashBytes),
	}

	revokeUserToken(userMap, "a-completely-different-wrong-token", "")

	got, ok := userMap["token_hash"].(string)
	require.True(t, ok)
	assert.Equal(t, string(hashBytes), got,
		"revokeUserToken must NOT clear token_hash when the presented token does not verify "+
			"against it — the clear is conditional, not unconditional")
}
