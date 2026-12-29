// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_onboarding_cookie_test.go — FR-011, session-cookie issuance on
// HandleCompleteOnboarding. LOCAL-MODE ONLY (ADR-0010 WP5): restored from
// upstream (merge base 184d724773789513a4a7fd404596115ea4ec55cf) for
// config.EditionAuthMode() == config.AuthModeLocal, where this route
// bootstraps the caller's first session — there is none to arrive with, the
// way there is in platform mode (ADR-0008).
//
// BDD (S13): Given a fresh install, When POST /api/v1/onboarding/complete
// succeeds, Then an omnipus-session cookie bound to the admin username is
// set (after user-persist) And a subsequent /api/v1/* with it authenticates
// And When session-cookie issuance errors Then onboarding returns 500 and is not
// marked complete.
package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// loadDiskUsers (gateway.users straight off tmpDir/config.json) is defined
// once for the package in rest_auth_cookie_test.go — reused here rather
// than redeclared.

// TestOnboardingIssuesSessionCookie_RoundTrip proves that a successful LOCAL
// MODE onboarding both (a) sets the omnipus-session cookie bound to the
// admin username, with the sign-in stored in browser_sessions.json whose
// hash is the hex SHA-256 digest of the cookie's secret part (FR-100, spec line 1304;
// spec line 287; FR-077), and (b) that cookie subsequently authenticates a
// real /api/v1/* request through checkBearerAuth's store-resolved cookie
// path (FR-092) — proving the two halves of the feature (onboarding issuance
// + gateway acceptance) interoperate end to end.
func TestOnboardingIssuesSessionCookie_RoundTrip(t *testing.T) {
	withEdition(t, config.EditionCore)
	tmpDir := t.TempDir()
	minimalCfg := []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`)
	require.NoError(t, os.WriteFile(tmpDir+"/config.json", minimalCfg, 0o600))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         tmpDir,
				DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens:    4096,
			},
		},
	}
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := newOnboardingTestAPI(t, tmpDir, al)

	require.False(t, api.onboardingMgr.IsComplete(), "onboarding should not be complete initially")

	body := `{"provider":{"auth_method":"api_key","id":"openai","api_key":"sk-test"},"admin":{"username":"admin","password":"secret123"}}`
	body = hermeticOnboardBody(t, body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	api.HandleCompleteOnboarding(w, req)

	require.Equal(t, http.StatusOK, w.Code, "onboarding must succeed: %s", w.Body.String())

	// --- (a) the omnipus-session cookie was issued, bound to the admin username ---
	var sessionCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == middleware.SessionCookieName {
			sessionCookie = c
			break
		}
	}
	require.NotNil(t, sessionCookie, "Set-Cookie must include omnipus-session after onboarding completes")
	assert.True(t, sessionCookie.HttpOnly, "session cookie must be HttpOnly")
	assert.Equal(t, "/", sessionCookie.Path)
	assert.NotEmpty(t, sessionCookie.Value)

	// Disk state (FR-100, spec line 1304 "Onboarding's last step signs the
	// person's browser in" and spec line 287, P3-B ruling 1): the sign-in
	// lives in browser_sessions.json, whose entry's id is the issued cookie's
	// id prefix and whose hash is the hex SHA-256 digest of the cookie's secret part
	// (FR-077). The old single-slot session_token_hash write on config.json
	// is gone (spec line 289).
	entries := browserSessionEntriesOnDisk(t, tmpDir, "admin")
	require.Len(t, entries, 1, "onboarding's final step must store its sign-in in browser_sessions.json (FR-100)")
	id, secret, splitOK := browsersession.SplitCookie(sessionCookie.Value)
	require.True(t, splitOK, "the issued cookie must carry the <id>.<secret> form (FR-077)")
	assert.Equal(t, entries[0]["id"], id, "the store entry's id is the cookie's id prefix")
	entryHash, _ := entries[0]["hash"].(string)
	require.NotEmpty(t, entryHash, "the store entry carries the encoded digest of the secret part")
	digest := sha256.Sum256([]byte(secret))
	require.Equal(t, hex.EncodeToString(digest[:]), entryHash,
		"the store entry must hold SHA-256 of the cookie's secret part only")

	// --- (b) the cookie subsequently authenticates a real /api/v1/* request ---
	// al.GetConfig() reflects the just-persisted user because safeUpdateConfigJSON
	// (used by the admin-persist write) refreshes the in-memory config
	// synchronously before returning; the cookie resolves against the sign-in
	// store the caller puts in the context (FR-092).
	liveCfg := al.GetConfig()
	store := api.signInStore()

	authReq := httptest.NewRequest(http.MethodGet, "/api/v1/state", nil)
	authReq.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: sessionCookie.Value})
	authW := httptest.NewRecorder()
	result := checkBearerAuth(withSignInStore(context.Background(), store), authW, authReq, liveCfg)

	require.True(t, result.Authenticated, "the onboarding-issued cookie must authenticate a subsequent request")
	require.NotNil(t, result.User)
	assert.Equal(t, "admin", result.User.Username)
	wrong, wrongResult := store.Authenticate(id + "." + laneCWrongSecret(secret))
	require.Nil(t, wrong, "the onboarding cookie id is not sufficient without the right secret")
	require.Equal(t, browsersession.AuthNone, wrongResult, "the wrong secret must remain refused")
}

// TestOnboardingCookieFailureReturns500 proves that when session-cookie
// issuance fails (simulated here via the issueSessionCookieFn test seam —
// see rest_onboarding.go — standing in for a real-world disk fault mid-
// onboarding), HandleCompleteOnboarding:
//   - responds 500 (never 200-without-cookie),
//   - does NOT set the omnipus-session cookie on the response, and
//   - does NOT mark onboarding complete (commitOnboarding/state.json is never
//     reached — the reservation is released, so a retry is possible).
func TestOnboardingCookieFailureReturns500(t *testing.T) {
	withEdition(t, config.EditionCore)
	orig := issueSessionCookieFn
	t.Cleanup(func() { issueSessionCookieFn = orig })
	issueSessionCookieFn = func(
		_ http.ResponseWriter,
		_ *http.Request,
		_ string,
		_ func(func(map[string]any) error) error,
	) (string, error) {
		return "", errors.New("simulated session cookie issuance failure")
	}

	tmpDir := t.TempDir()
	minimalCfg := []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`)
	require.NoError(t, os.WriteFile(tmpDir+"/config.json", minimalCfg, 0o600))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         tmpDir,
				DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens:    4096,
			},
		},
	}
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := newOnboardingTestAPI(t, tmpDir, al)

	body := `{"provider":{"auth_method":"api_key","id":"openai","api_key":"sk-test"},"admin":{"username":"admin","password":"secret123"}}`
	body = hermeticOnboardBody(t, body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	api.HandleCompleteOnboarding(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code,
		"onboarding must 500 when the session cookie cannot be issued — never 200-without-cookie")

	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.NotEmpty(t, resp["error"])

	for _, c := range w.Result().Cookies() {
		assert.NotEqual(t, middleware.SessionCookieName, c.Name,
			"no omnipus-session cookie must be set when session-cookie issuance fails")
	}

	assert.False(t, api.onboardingMgr.IsComplete(),
		"onboarding must NOT be marked complete when session-cookie issuance fails")
}
