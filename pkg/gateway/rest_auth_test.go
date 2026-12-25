package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// createTestConfigWithUser writes a minimal config.json with a gateway.users array
// containing one user with the given username and bcrypt password hash.
func createTestConfigWithUser(t *testing.T, dir, username, passwordHash string) {
	cfg := map[string]any{
		"version":   1, // required for LoadConfig/LoadConfigWithStore to skip v0 migration
		"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{},
		"gateway": map[string]any{
			"users": []any{
				map[string]any{
					"username":      username,
					"password_hash": passwordHash,
					"token_hash":    "",
					"role":          "admin",
				},
			},
		},
	}
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(dir+"/config.json", data, 0o600))
}

// newTestRestAPIWithHome creates a restAPI with homePath and onboardingMgr wired.
// This is used for tests that exercise tasks, state, onboarding, and config mutation endpoints.
// It writes a minimal config.json into the temp dir so safeUpdateConfigJSON can read and mutate it.
func newTestRestAPIWithHomeAuth(t *testing.T) *restAPI {
	t.Helper()
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	tmpDir := t.TempDir()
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
	// Write a minimal v1 config.json so safeUpdateConfigJSON can read and atomically update it.
	// version:1 prevents LoadConfig from treating it as v0 and running migration.
	minimalCfg := []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`)
	require.NoError(t, os.WriteFile(tmpDir+"/config.json", minimalCfg, 0o600))

	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	return &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		homePath:      tmpDir,
		taskStore:     task.New(tmpDir + "/tasks"),
	}
}

// --- HandleLogin tests ---

// TestHandleLogin_Success_NoTokenInAnswer verifies that POST /api/v1/auth/login
// with valid credentials returns 200 with the user's username and NO token
// field: the session cookie the answer sets is the sign-in credential (#2229),
// and no bearer-token row is stored (#2229 row 3).
// BDD: Given a user "testuser" with password "password123" in config.json,
// When POST /api/v1/auth/login {"username":"testuser","password":"password123"} is called,
// Then 200 with {"username":"testuser"} — no "token" key at all,
// And the omnipus-session cookie is set,
// And config.json's token set is unchanged.
// Turned over (was TestHandleLogin_Success, which asserted a
// non-empty "token" — exactly the field #2229 removes; renamed because the
// old name is no longer true).
func TestHandleLogin_Success_NoTokenInAnswer(t *testing.T) {
	api, tmpDir := newTestRestAPIWithUser(t, "testuser", "password123")

	before := tokenSetHashes2229R2(t, tmpDir, "testuser")

	w, session := loginAnswerCookies2229R2(t, api, `{"username":"testuser","password":"password123"}`)

	assert.Equal(t, http.StatusOK, w.Code, "login must succeed: %s", w.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.NotContains(t, resp, "token",
		"#2229: the login answer must not carry a token field at all")
	assert.Equal(t, "testuser", resp["username"])
	require.NotNil(t, session,
		"login must set the omnipus-session cookie — it is the sign-in credential now")

	after := tokenSetHashes2229R2(t, tmpDir, "testuser")
	assert.Equal(t, before, after,
		"#2229: a successful sign-in must not append a bearer-token row to config.json")
}

// assertLoginUnauthorized is a helper that POSTs a login body and asserts
// the response is 401 with {"error":"invalid credentials"}.
func assertLoginUnauthorized(t *testing.T, api *restAPI, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.HandleLogin(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "invalid credentials", resp["error"])
}

// newRestAPIWithSingleUser creates a minimal restAPI with one configured user.
func newRestAPIWithSingleUser(t *testing.T, username, passwordHash string) *restAPI {
	t.Helper()
	tmpDir := t.TempDir()
	createTestConfigWithUser(t, tmpDir, username, passwordHash)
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
	return &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}
}

// --- #2229 helpers ---
//
// #2229 removes the sign-in token from the login and onboarding answers. The
// old tests in this file asserted that sign-in ISSUES a bearer token; the
// requirement turns each of them around or re-proves it from a
// PLANTED old row: a token row a user already holds keeps working outside
// sign-in, the user's next sign-in with the password removes the row set
// (issue #2229 follow-up), and no sign-in may append or issue anything new.
// These helpers build and inspect that state.

// plantTokenRow2229R2 appends one planted bearer-token row to <username>'s
// tokens[] set in config.json on disk — the leftover shape of an install
// that predates #2229: a legacy "omnipus_<64hex>" raw whose set-entry hash
// is bcrypt over the full raw (for the legacy form TokenSecret(raw) == raw,
// so the hash also verifies through VerifyTokenAgainst's scan branch).
// Returns the raw token. Same proof as the sign-in rows, token from
// a PLANTED old row.
func plantTokenRow2229R2(t *testing.T, tmpDir, username string) string {
	t.Helper()
	raw, hash := legacyRawToken2229(t)
	rawCfg, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(rawCfg, &m))
	gwMap, ok := m["gateway"].(map[string]any)
	require.True(t, ok, "config.gateway must be an object")
	users, ok := gwMap["users"].([]any)
	require.True(t, ok, "config.gateway.users must be an array")
	planted := false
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
		planted = true
		break
	}
	require.True(t, planted, "user %q must exist in config.json to plant a token row", username)
	out, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "config.json"), out, 0o600))
	return raw
}

// plantReleaseTokenRow2229R2 appends one RELEASE-shape token row to
// <username>'s tokens in config.json on disk: the entry carries the embedded
// id a release-era sign-in persists, and its hash is bcrypt over
// TokenSecret(raw) (SEC-1 — the secret body only, never the full raw).
// Returns the raw token and its embedded id. Same proof shape as
// plantTokenRow2229R2, row in the release form.
func plantReleaseTokenRow2229R2(t *testing.T, tmpDir, username string) (raw, id string) {
	t.Helper()
	raw, id, hash := releaseShapeToken2229RR(t)
	rawCfg, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(rawCfg, &m))
	gwMap, ok := m["gateway"].(map[string]any)
	require.True(t, ok, "config.gateway must be an object")
	users, ok := gwMap["users"].([]any)
	require.True(t, ok, "config.gateway.users must be an array")
	planted := false
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok || um["username"] != username {
			continue
		}
		toks, _ := um["tokens"].([]any)
		um["tokens"] = append(toks, map[string]any{
			"id":         id,
			"hash":       hash,
			"created_at": "2020-01-01T00:00:00Z",
		})
		planted = true
		break
	}
	require.True(t, planted, "user %q must exist in config.json to plant a token row", username)
	out, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "config.json"), out, 0o600))
	return raw, id
}

// plantSessionHash2229R2 was removed with the field it served: sign-ins no
// longer write a single-slot session_token_hash (FR-100 stores sign-ins in
// browser_sessions.json; the field is removed from UserConfig, spec line
// 289). Its check lives on in TestHandleChangePassword_InvalidatesExistingToken
// as the browser_sessions.json precondition and post-change empty assertion.

// tokenSetHashes2229R2 returns the sorted list of hashes in <username>'s
// tokens[] set from config.json on disk. Compared as a whole sorted set, not
// a count: a sign-in that appended a row fails, and so does one that removed
// or rewrote one.
func tokenSetHashes2229R2(t *testing.T, tmpDir, username string) []string {
	t.Helper()
	rawCfg, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(rawCfg, &m))
	gwMap, ok := m["gateway"].(map[string]any)
	require.True(t, ok, "config.gateway must be an object")
	users, ok := gwMap["users"].([]any)
	require.True(t, ok, "config.gateway.users must be an array")
	hashes := []string{}
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok || um["username"] != username {
			continue
		}
		rawTokens, hasTokens := um["tokens"]
		if !hasTokens {
			// #2229 removes this key on a saved sign-in. A present null or
			// wrongly typed value is not the same as an absent list.
			break
		}
		toks, tokensAreArray := rawTokens.([]any)
		require.True(t, tokensAreArray, "a present tokens value must be an array, not null or another type")
		for _, e := range toks {
			entry, ok := e.(map[string]any)
			if !ok {
				continue
			}
			h, _ := entry["hash"].(string)
			hashes = append(hashes, h)
		}
		break
	}
	sort.Strings(hashes)
	return hashes
}

// tokenSetIDs2229R2 returns the sorted list of entry ids in <username>'s
// tokens[] set from config.json on disk. The id is what a logout presenting
// an id-tagged token locates its entry by, so the id set is the oracle for
// WHICH entry survived a revocation.
func tokenSetIDs2229R2(t *testing.T, tmpDir, username string) []string {
	t.Helper()
	rawCfg, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(rawCfg, &m))
	gwMap, ok := m["gateway"].(map[string]any)
	require.True(t, ok, "config.gateway must be an object")
	users, ok := gwMap["users"].([]any)
	require.True(t, ok, "config.gateway.users must be an array")
	ids := []string{}
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok || um["username"] != username {
			continue
		}
		rawTokens, hasTokens := um["tokens"]
		if !hasTokens {
			// #2229 removes this key on a saved sign-in. A present null or
			// wrongly typed value is not the same as an absent list.
			break
		}
		toks, tokensAreArray := rawTokens.([]any)
		require.True(t, tokensAreArray, "a present tokens value must be an array, not null or another type")
		for _, e := range toks {
			entry, ok := e.(map[string]any)
			if !ok {
				continue
			}
			id, _ := entry["id"].(string)
			ids = append(ids, id)
		}
		break
	}
	sort.Strings(ids)
	return ids
}

// verifyRawInSet2229R2 reports whether raw still verifies against
// <username>'s tokens[] set on disk, by the same rule config.VerifyTokenAgainst
// applies to a legacy raw: bcrypt compare of TokenSecret(raw) against every
// entry hash (TokenSecret(raw) == raw for the legacy no-id form).
func verifyRawInSet2229R2(t *testing.T, tmpDir, username, raw string) bool {
	t.Helper()
	rawCfg, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(rawCfg, &m))
	gwMap, ok := m["gateway"].(map[string]any)
	require.True(t, ok, "config.gateway must be an object")
	users, ok := gwMap["users"].([]any)
	require.True(t, ok, "config.gateway.users must be an array")
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok || um["username"] != username {
			continue
		}
		rawTokens, hasTokens := um["tokens"]
		if !hasTokens {
			// #2229 removes this key on a saved sign-in. A present null or
			// wrongly typed value is not the same as an absent list.
			break
		}
		toks, tokensAreArray := rawTokens.([]any)
		require.True(t, tokensAreArray, "a present tokens value must be an array, not null or another type")
		for _, e := range toks {
			entry, ok := e.(map[string]any)
			if !ok {
				continue
			}
			h, _ := entry["hash"].(string)
			if bcrypt.CompareHashAndPassword([]byte(h), []byte(config.TokenSecret(raw))) == nil {
				return true
			}
		}
	}
	return false
}

// loginAnswerCookies2229R2 POSTs a login body and returns the recorder plus
// the omnipus-session cookie the answer set (nil when none). After #2229 the
// session cookie — not a token in the body — is the sign-in credential, and
// checkBearerAuth's cookie branch (auth.go: ResolveUserFromCookie) is the
// real browser path it authenticates through.
func loginAnswerCookies2229R2(t *testing.T, api *restAPI, body string) (*httptest.ResponseRecorder, *http.Cookie) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.HandleLogin(w, req)
	var session *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == middleware.SessionCookieName && c.Value != "" {
			session = c
		}
	}
	return w, session
}

// cookieValidateAs2229R2 drives the REAL withAuth middleware with a session
// cookie and requires it to authenticate as wantUser (checkBearerAuth cookie
// branch -> HandleValidateToken). This is the proof that the cookie a
// sign-in issues is a working credential.
func cookieValidateAs2229R2(t *testing.T, api *restAPI, cookieValue, wantUser string) {
	t.Helper()
	validateHandler := api.withAuth(api.HandleValidateToken)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookieValue})
	w := httptest.NewRecorder()
	validateHandler(w, req)
	require.Equal(t, http.StatusOK, w.Code,
		"%s's session cookie must authenticate through withAuth: %s", wantUser, w.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, wantUser, resp["username"],
		"session cookie must authenticate as its own user, not another")
}

// TestHandleLogin_WrongPassword verifies that POST /api/v1/auth/login with a valid
// username but wrong password returns 401 Unauthorized.
// BDD: Given a user "testuser" with password "correctpassword" in config.json,
// When POST /api/v1/auth/login {"username":"testuser","password":"wrongpassword"} is called,
// Then 401 with {"error":"invalid credentials"}.
func TestHandleLogin_WrongPassword(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("correctpassword"), bcrypt.DefaultCost)
	require.NoError(t, err)
	api := newRestAPIWithSingleUser(t, "testuser", string(hash))
	assertLoginUnauthorized(t, api, `{"username":"testuser","password":"wrongpassword"}`)
}

// TestHandleLogin_UserNotFound verifies that POST /api/v1/auth/login with a
// non-existent username returns 401 Unauthorized.
// BDD: Given no user named "ghost" exists in config.json,
// When POST /api/v1/auth/login {"username":"ghost","password":"anypassword"} is called,
// Then 401 with {"error":"invalid credentials"}.
func TestHandleLogin_UserNotFound(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("somepassword"), bcrypt.DefaultCost)
	require.NoError(t, err)
	// Create config with "realuser" but the request uses "ghost"
	api := newRestAPIWithSingleUser(t, "realuser", string(hash))
	assertLoginUnauthorized(t, api, `{"username":"ghost","password":"anypassword"}`)
}

// TestHandleLogin_EmptyUsername verifies that POST /api/v1/auth/login with empty
// username returns 400 Bad Request.
// BDD: Given an empty username in the request body,
// When POST /api/v1/auth/login {"username":"","password":"password123"} is called,
// Then 400 with {"error":"username and password are required"}.
func TestHandleLogin_EmptyUsername(t *testing.T) {
	api := newTestRestAPIWithHomeAuth(t)

	body := `{"username":"","password":"password123"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	api.HandleLogin(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "username and password are required", resp["error"])
}

// TestHandleLogin_EmptyPassword verifies that POST /api/v1/auth/login with empty
// password returns 400 Bad Request.
// BDD: Given an empty password in the request body,
// When POST /api/v1/auth/login {"username":"testuser","password":""} is called,
// Then 400 with {"error":"username and password are required"}.
func TestHandleLogin_EmptyPassword(t *testing.T) {
	api := newTestRestAPIWithHomeAuth(t)

	body := `{"username":"testuser","password":""}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	api.HandleLogin(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "username and password are required", resp["error"])
}

// TestHandleLogin_MethodNotAllowed verifies that GET /api/v1/auth/login returns 405.
// BDD: Given a GET request to /auth/login,
// When the request is processed,
// Then 405 Method Not Allowed is returned.
func TestHandleLogin_MethodNotAllowed(t *testing.T) {
	api := newTestRestAPIWithHomeAuth(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/login", nil)
	w := httptest.NewRecorder()

	api.HandleLogin(w, req)

	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
}

// TestHandleLogin_TwoUsers_IndependentSessions verifies that two different
// users signing in get two different session cookies, each authenticated as
// its own user through the REAL withAuth cookie path, and that no answer
// carries a token (#2229).
// BDD: Given two valid user accounts,
// When each logs in with their own credentials,
// Then neither answer carries a token field,
// And the two omnipus-session cookies differ,
// And each cookie authenticates its own user through withAuth(validate).
// Turned over (was TestHandleLogin_DifferentInputProducesDifferentToken,
// which compared the removed answer tokens; renamed because its old name is
// no longer true — sign-ins no longer produce tokens at all).
func TestHandleLogin_TwoUsers_IndependentSessions(t *testing.T) {
	tmpDir := t.TempDir()

	hash1, err := bcrypt.GenerateFromPassword([]byte("password1"), bcrypt.DefaultCost)
	require.NoError(t, err)
	hash2, err := bcrypt.GenerateFromPassword([]byte("password2"), bcrypt.DefaultCost)
	require.NoError(t, err)

	cfg := map[string]any{
		"version":   1,
		"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{},
		"gateway": map[string]any{
			"users": []any{
				map[string]any{
					"username":      "user1",
					"password_hash": string(hash1),
					"token_hash":    "",
					"role":          "user",
				},
				map[string]any{
					"username":      "user2",
					"password_hash": string(hash2),
					"token_hash":    "",
					"role":          "admin",
				},
			},
		},
	}
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(tmpDir+"/config.json", data, 0o600))

	configObj := &config.Config{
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
	al := mustAgentLoop(t, configObj, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	// Login as user1 — no token in the answer, session cookie is the credential.
	w1, session1 := loginAnswerCookies2229R2(t, api, `{"username":"user1","password":"password1"}`)
	require.Equal(t, http.StatusOK, w1.Code, "user1 login must succeed: %s", w1.Body.String())
	var resp1 map[string]any
	require.NoError(t, json.Unmarshal(w1.Body.Bytes(), &resp1))
	assert.NotContains(t, resp1, "token", "#2229: user1's login answer carries no token field")

	// Login as user2.
	w2, session2 := loginAnswerCookies2229R2(t, api, `{"username":"user2","password":"password2"}`)
	require.Equal(t, http.StatusOK, w2.Code, "user2 login must succeed: %s", w2.Body.String())
	var resp2 map[string]any
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp2))
	assert.NotContains(t, resp2, "token", "#2229: user2's login answer carries no token field")

	require.NotNil(t, session1, "user1's login must set a session cookie")
	require.NotNil(t, session2, "user2's login must set a session cookie")
	assert.NotEqual(t, session1.Value, session2.Value,
		"two different users must receive different session cookies")

	// Each cookie authenticates its OWN user through the real withAuth cookie
	// path (checkBearerAuth -> ResolveUserFromCookie) — the session cookies
	// must not cross.
	cookieValidateAs2229R2(t, api, session1.Value, "user1")
	cookieValidateAs2229R2(t, api, session2.Value, "user2")
}

// TestHandleLogin_ConcurrentRequests verifies that concurrent login requests for
// the same user all succeed (rate limiting allows multiple attempts from same IP
// within the time window).
// BDD: Given multiple concurrent POST /api/v1/auth/login requests for the same user,
// When all are handled simultaneously,
// Then each receives 200 with a (potentially different) token.
func TestHandleLogin_ConcurrentRequests(t *testing.T) {
	// Reset global rate limiter to avoid cross-test pollution.
	globalLoginLimiter = newLoginRateLimiter()
	tmpDir := t.TempDir()
	hash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.DefaultCost)
	require.NoError(t, err)
	createTestConfigWithUser(t, tmpDir, "testuser", string(hash))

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
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	const n = 5
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			body := `{"username":"testuser","password":"password123"}`
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			api.HandleLogin(w, req)
			codes[idx] = w.Code
		}(i)
	}
	wg.Wait()

	for i, code := range codes {
		assert.Equal(t, http.StatusOK, code, "concurrent POST /auth/login[%d] must return 200", i)
	}
}

// --- HandleValidateToken tests ---

// TestHandleValidateToken_ValidToken verifies that GET /api/v1/auth/validate
// accepts a valid bearer token for user "testuser". The valid token comes
// from a PLANTED old token-set row: #2229 keeps every existing row working
// and login no longer issues tokens, so a planted
// row is the only way to obtain one.
// BDD: Given user "testuser" whose in-memory account holds one planted
// legacy bearer-token row,
// When GET /api/v1/auth/validate is called through the REAL withAuth
// middleware with Authorization: Bearer <planted raw>,
// Then 200 with {"username":"testuser"}.
// Must stay green before and after #2229.
func TestHandleValidateToken_ValidToken(t *testing.T) {
	tmpDir := t.TempDir()
	hash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.DefaultCost)
	require.NoError(t, err)
	createTestConfigWithUser(t, tmpDir, "testuser", string(hash))

	// Plant the old row in the IN-MEMORY account withAuth consults:
	// agent.GetConfig returns the same *config.Config passed to
	// mustAgentLoop, so assigning Gateway.Users here makes the planted row
	// live for checkBearerAuth (auth.go resolveBearerIdentity -> VerifyToken).
	plantedRaw, plantedHash := legacyRawToken2229(t)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1",
			Port: 8080,
			Users: []config.UserConfig{{
				Username:     "testuser",
				PasswordHash: string(hash),
				Tokens: []config.TokenEntry{{
					ID:        "",
					Hash:      config.BcryptHash(plantedHash),
					CreatedAt: "2020-01-01T00:00:00Z",
				}},
			}},
		},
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
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	// Route the planted token through the REAL withAuth middleware —
	// checkBearerAuth's bearer branch verifies it against the planted set row.
	validateHandler := api.withAuth(api.HandleValidateToken)
	validateReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	validateReq.Header.Set("Authorization", "Bearer "+plantedRaw)
	validateW := httptest.NewRecorder()
	validateHandler(validateW, validateReq)

	assert.Equal(t, http.StatusOK, validateW.Code,
		"the planted bearer token must validate through withAuth: %s", validateW.Body.String())
	var validateResp map[string]any
	require.NoError(t, json.Unmarshal(validateW.Body.Bytes(), &validateResp))
	assert.Equal(t, "testuser", validateResp["username"])
}

// TestHandleValidateToken_InvalidToken verifies that GET /api/v1/auth/validate
// with an invalid bearer token returns 401.
// BDD: Given an invalid bearer token "garbage-token",
// When GET /api/v1/auth/validate is called,
// Then 401 with {"error":"invalid token"}.
func TestHandleValidateToken_InvalidToken(t *testing.T) {
	api := newTestRestAPIWithHomeAuth(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	req.Header.Set("Authorization", "Bearer garbage-token-does-not-exist")
	w := httptest.NewRecorder()

	api.HandleValidateToken(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "invalid token", resp["error"])
}

// TestHandleValidateToken_MissingToken verifies that GET /api/v1/auth/validate
// without an Authorization header returns 401.
// BDD: Given no Authorization header,
// When GET /api/v1/auth/validate is called,
// Then 401 with {"error":"invalid token"}.
func TestHandleValidateToken_MissingToken(t *testing.T) {
	api := newTestRestAPIWithHomeAuth(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	w := httptest.NewRecorder()

	api.HandleValidateToken(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// TestHandleValidateToken_MethodNotAllowed verifies that POST /api/v1/auth/validate
// returns 405.
// BDD: Given a POST request to /auth/validate,
// When the request is processed,
// Then 405 Method Not Allowed is returned.
func TestHandleValidateToken_MethodNotAllowed(t *testing.T) {
	api := newTestRestAPIWithHomeAuth(t)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/validate", nil)
	w := httptest.NewRecorder()

	api.HandleValidateToken(w, req)

	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
}

// TestHandleLogin_RateLimitBlocksAtLimit verifies that after 5 failed login attempts
// from the same IP+username, the 6th attempt is rejected with 429 Too Many Requests.
// BDD: Given 5 failed login attempts for "rateuser" from the same IP,
// When a 6th login attempt is made,
// Then 429 Too Many Requests is returned.
func TestHandleLogin_RateLimitBlocksAtLimit(t *testing.T) {
	// Reset global rate limiter to avoid cross-test pollution.
	globalLoginLimiter = newLoginRateLimiter()
	tmpDir := t.TempDir()
	hash, err := bcrypt.GenerateFromPassword([]byte("correctpassword"), bcrypt.DefaultCost)
	require.NoError(t, err)
	createTestConfigWithUser(t, tmpDir, "rateuser", string(hash))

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
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	// Use a unique username to avoid colliding with other tests' rate limit state.
	// The rate limiter tracks (IP+username), so each test gets its own slot.
	body := `{"username":"rateuser","password":"wrongpassword"}`

	// First 5 attempts should all return 401 (wrong password), not rate limited.
	// All attempts come from the same IP so the rate limiter accumulates failures.
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "192.168.1.100:12345"
		w := httptest.NewRecorder()
		api.HandleLogin(w, req)
		assert.Equal(t, http.StatusUnauthorized, w.Code, "attempt %d should return 401", i+1)
	}

	// 6th attempt from same IP+username should be rate limited.
	// Note: this test requires the ability to reset globalLoginLimiter between test runs
	// to be fully reliable. In CI, rate limit state persists across tests.
	// Skipping in short mode to avoid flakiness.
	if testing.Short() {
		t.Skip("skipping rate limit test in short mode")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.168.1.100:12345"
	w := httptest.NewRecorder()
	api.HandleLogin(w, req)
	assert.Equal(t, http.StatusTooManyRequests, w.Code, "6th attempt should be rate limited")
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Contains(t, resp["error"], "too many login attempts")
}

// TestHandleLogin_SpoofedXFFDoesNotBypassLoginRateLimit is the direct
// regression test for the vulnerability the clientIP/TrustXFF fix closes:
// with gateway.trust_xff at its default (false), an attacker cannot defeat
// globalLoginLimiter's brute-force protection by sending a different spoofed
// X-Forwarded-For value on every request. Unlike TestHandleLogin_RateLimitBlocksAtLimit
// (which never sets X-Forwarded-For at all, so it wouldn't catch a
// regression that reintroduced XFF-trusting logic inside HandleLogin
// specifically), every attempt here comes from the SAME real RemoteAddr but
// a DIFFERENT spoofed XFF value — the 6th attempt must still be rate
// limited, proving clientIP resolves the real RemoteAddr for the actual
// HandleLogin call path, not just in isolation.
func TestHandleLogin_SpoofedXFFDoesNotBypassLoginRateLimit(t *testing.T) {
	globalLoginLimiter = newLoginRateLimiter()
	tmpDir := t.TempDir()
	hash, err := bcrypt.GenerateFromPassword([]byte("correctpassword"), bcrypt.DefaultCost)
	require.NoError(t, err)
	createTestConfigWithUser(t, tmpDir, "xffuser", string(hash))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080}, // TrustXFF left at its zero-value default: false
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
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	body := `{"username":"xffuser","password":"wrongpassword"}`

	// First 5 attempts: same real RemoteAddr, a DIFFERENT spoofed
	// X-Forwarded-For on every request (simulating the exact attack this
	// fix closes). All 5 return 401 (wrong password), not yet rate limited.
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("10.0.0.%d", i+1))
		req.RemoteAddr = "192.168.1.200:12345"
		w := httptest.NewRecorder()
		api.HandleLogin(w, req)
		assert.Equal(t, http.StatusUnauthorized, w.Code, "attempt %d should return 401", i+1)
	}

	if testing.Short() {
		t.Skip("skipping rate limit test in short mode")
	}

	// 6th attempt, yet another distinct spoofed XFF value: if clientIP were
	// still trusting X-Forwarded-For unconditionally, this would land in a
	// brand-new rate-limit bucket and return 401 (wrong password) instead of
	// 429 — the exact bypass this fix closes. It must be rate limited.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "10.0.0.99")
	req.RemoteAddr = "192.168.1.200:12345"
	w := httptest.NewRecorder()
	api.HandleLogin(w, req)
	assert.Equal(t, http.StatusTooManyRequests, w.Code,
		"6th attempt with a fresh spoofed X-Forwarded-For must still be rate limited (default trust_xff=false)")
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Contains(t, resp["error"], "too many login attempts")
}

// TestHandleLogin_DevModeBypass_DenyByDefault verifies that when no users are configured
// and no OMNIPUS_BEARER_TOKEN env var is set, requests are rejected with 401 (deny-by-default).
// BDD: Given no users in config.json and no OMNIPUS_BEARER_TOKEN env var set,
// When an unauthenticated request is made,
// Then 401 Unauthorized is returned (not admin access).
func TestHandleLogin_DevModeBypass_DenyByDefault(t *testing.T) {
	tmpDir := t.TempDir()
	// Write config with empty users array.
	cfg := map[string]any{
		"version":   1,
		"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{},
		"gateway": map[string]any{
			"users": []any{},
		},
	}
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(tmpDir+"/config.json", data, 0o600))

	testCfg := &config.Config{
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
	al := mustAgentLoop(t, testCfg, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	// Attempt login with no users configured.
	body := `{"username":"anyuser","password":"anypassword"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.HandleLogin(w, req)

	// Should return 401, not admin access.
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "invalid credentials", resp["error"])
}

// --- HandleLogout tests ---

// newTestRestAPIWithUserAndDir creates a restAPI backed by tmpDir with a single user
// already written to config.json. Returns the api and tmpDir.
// Used by logout and change-password tests where the caller needs to control tmpDir.
func newTestRestAPIWithUser(t *testing.T, username, password string) (*restAPI, string) {
	t.Helper()
	// #598, FR-098: each fixture starts with fresh auth limiters; tests of
	// the limiters themselves still exercise the production thresholds.
	laneCFreshAuthLimiters(t)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	tmpDir := t.TempDir()

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	require.NoError(t, err)
	createTestConfigWithUser(t, tmpDir, username, string(hash))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1", Port: 8080,
			// FR-092: the configured account must exist on disk and in the
			// running config for a stored browser sign-in to authenticate.
			Users: []config.UserConfig{{Username: username, PasswordHash: string(hash)}},
		},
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
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}
	return api, tmpDir
}

// injectUser returns a copy of r with a UserContextKey injected into the context,
// simulating what withAuth middleware does after a successful token validation.
func injectUser(r *http.Request, username string) *http.Request {
	user := &config.UserConfig{Username: username}
	ctx := context.WithValue(r.Context(), UserContextKey{}, user)
	return r.WithContext(ctx)
}

// TestHandleLogout_Success verifies that POST /api/v1/auth/logout with a valid
// authenticated session returns 204 No Content and revokes the presented
// bearer token from the on-disk tokens[] set.
// BDD: Given a user whose tokens[] set on disk holds one PLANTED old row
// (the leftover shape of an install that predates #2229 — login no longer
// issues tokens for the test to log out),
// When that user POSTs /auth/logout presenting the planted token,
// Then 204 No Content is returned and the planted row is gone from tokens[].
// Proven from a planted old row (was proven from a login-issued token; same
// proof, token from a planted old row — green before and after #2229).
// Traces to: Milestone 1 — HandleLogout implementation (pkg/gateway/rest_auth.go)
func TestHandleLogout_Success(t *testing.T) {
	api, tmpDir := newTestRestAPIWithUser(t, "logoutuser", "password123")

	// Plant the old row: tokens[] on disk holds exactly this one entry before
	// logout. Without this precondition, the "planted row gone" assertion
	// after logout would pass vacuously.
	plantedRaw := plantTokenRow2229R2(t, tmpDir, "logoutuser")
	require.Len(t, tokenSetHashes2229R2(t, tmpDir, "logoutuser"), 1,
		"precondition: exactly one planted token row on disk before logout")
	require.True(t, verifyRawInSet2229R2(t, tmpDir, "logoutuser", plantedRaw),
		"precondition: the planted token must verify against the on-disk set")

	// POST /auth/logout presenting the planted token, with the user injected
	// into context (simulates withAuth middleware after validating that same
	// token).
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+plantedRaw)
	req = injectUser(req, "logoutuser")
	w := httptest.NewRecorder()

	api.HandleLogout(w, req)

	require.Equal(t, http.StatusNoContent, w.Code, "logout must return 204 No Content")

	// The revocation must not take the user record or the tokens key with it:
	// logout removes a token entry, it must not delete the user or the key.
	// Read back in this test — tokenSetHashes2229R2 reports only the token
	// set, so a deleted user or a deleted key would make its empty result
	// vacuous.
	diskAfter, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)
	var diskMapAfter map[string]any
	require.NoError(t, json.Unmarshal(diskAfter, &diskMapAfter))
	gwMapAfter, ok := diskMapAfter["gateway"].(map[string]any)
	require.True(t, ok, "gateway config must survive logout")
	usersAfter, ok := gwMapAfter["users"].([]any)
	require.True(t, ok, "the users array must survive logout — logout revokes a token, it must not delete the user")
	require.Len(t, usersAfter, 1, "exactly the one user must remain after logout")
	userMapAfterLogout, ok := usersAfter[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "logoutuser", userMapAfterLogout["username"],
		"the logoutuser record must still be present after logout")
	// The tokens key must still be present AS AN ARRAY after logout: logout
	// empties the token entries, it must not delete the key, and a persisted
	// "tokens": null is a regression, not an empty set. Assert the []any
	// type here before emptiness: this also pins the key's presence, whereas
	// the shared helpers permit a missing key after a saved sign-in (#2229).
	tokensAfter, tokensAreArray := userMapAfterLogout["tokens"].([]any)
	require.True(t, tokensAreArray,
		"the tokens key must still be present (as an array) after logout — a null or missing set is a regression")

	// Verify persistence: the planted token is removed from tokens[] on disk.
	assert.Empty(t, tokensAfter,
		"the tokens array must be empty after logout — the planted row must be removed")
	assert.Empty(t, tokenSetHashes2229R2(t, tmpDir, "logoutuser"),
		"the planted row must be removed from tokens[] after logout")
	assert.False(t, verifyRawInSet2229R2(t, tmpDir, "logoutuser", plantedRaw),
		"the planted token must no longer verify after logout")
}

// TestHandleLogout_DevBypassUser_ClearsCookiesNo500 proves that a logout by the
// synthetic dev_mode_bypass identity ("_dev_bypass", which checkBearerAuth
// injects when gateway.dev_mode_bypass=true and no Bearer header is present)
// clears the browser cookies and returns 204 — instead of 500 "user not found"
// (the identity has no Gateway.Users row). This mirrors the CLI-token
// synthetic-identity path and is what makes the SPA's cookie-only UI logout
// clear the session cookie under the e2e harness (which always runs with
// dev_mode_bypass=true). Regression guard for ADR-044 FR-020 / auth.spec.ts (d).
func TestHandleLogout_DevBypassUser_ClearsCookiesNo500(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "realadmin", "password123")

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	// Inject the synthetic bypass identity — deliberately NOT a Gateway.Users row.
	req = injectUser(req, "_dev_bypass")
	w := httptest.NewRecorder()

	api.HandleLogout(w, req)

	require.Equal(t, http.StatusNoContent, w.Code,
		"logout by the synthetic _dev_bypass identity must return 204, not 500")

	// Both browser cookies must be expired (cleared value), so the browser drops
	// them from the jar — the exact behavior auth.spec.ts (d) asserts.
	var sawSessionCleared, sawCSRFCleared bool
	for _, c := range w.Result().Cookies() {
		if c.Name == "omnipus-session" && c.Value == "" {
			sawSessionCleared = true
		}
		if (c.Name == "__Host-csrf" || c.Name == "csrf") && c.Value == "" {
			sawCSRFCleared = true
		}
	}
	assert.True(t, sawSessionCleared, "omnipus-session cookie must be cleared on bypass-user logout")
	assert.True(t, sawCSRFCleared, "CSRF cookie must be cleared on bypass-user logout")
}

// TestHandleLogout_TokenNoLongerValid verifies that after logout the token cannot
// be used to authenticate: HandleValidateToken returns 401 when no user is in context.
// BDD: Given a logged-out user (context has no UserContextKey),
// When GET /api/v1/auth/validate is called,
// Then 401 Unauthorized is returned.
// Traces to: Milestone 1 — HandleLogout implementation (pkg/gateway/rest_auth.go)
func TestHandleLogout_TokenNoLongerValid(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "logoutuser2", "password123")

	// Simulate post-logout state: no user in context (token_hash is empty, withAuth
	// would not inject a user for a token that doesn't match any hash).
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	req.Header.Set("Authorization", "Bearer stale-token-after-logout")
	// No user injected in context — as withAuth would behave with invalid token.
	w := httptest.NewRecorder()

	api.HandleValidateToken(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code,
		"validate must return 401 when no user is in context (post-logout state)")
}

// TestHandleLogout_RevokesOnlyPresentedToken proves that logout removes ONLY
// the caller's presented bearer token from the set; tokens for other
// concurrent sessions stay valid.
//
// BDD: Given a user whose tokens[] set on disk holds TWO planted old rows
// (the leftover shape of an install that predates #2229 — login no longer
// issues tokens to build the two-session state),
// When that user POSTs /auth/logout presenting planted token-1,
// Then token-1 is removed from the on-disk set,
// And planted token-2 still verifies.
// Green before and after #2229.
func TestHandleLogout_RevokesOnlyPresentedToken(t *testing.T) {
	api, tmpDir := newTestRestAPIWithUser(t, "multiuser", "multi-pass-123")

	tok1 := plantTokenRow2229R2(t, tmpDir, "multiuser")
	tok2 := plantTokenRow2229R2(t, tmpDir, "multiuser")
	require.Len(t, tokenSetHashes2229R2(t, tmpDir, "multiuser"), 2,
		"precondition: two planted token rows on disk before logout")

	// Logout presenting tok1.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+tok1)
	req = injectUser(req, "multiuser")
	w := httptest.NewRecorder()
	api.HandleLogout(w, req)
	require.Equal(t, http.StatusNoContent, w.Code, "logout must return 204")

	// Exactly ONE row must remain after logging out one of two sessions, and
	// it must be tok2's.
	hashes := tokenSetHashes2229R2(t, tmpDir, "multiuser")
	require.Len(t, hashes, 1,
		"exactly ONE token must remain after logging out one of two sessions")
	assert.False(t, verifyRawInSet2229R2(t, tmpDir, "multiuser", tok1),
		"the logged-out token (tok1) must be revoked")
	assert.True(t, verifyRawInSet2229R2(t, tmpDir, "multiuser", tok2),
		"the other session's token (tok2) must remain valid")
}

// TestHandleLogout_RevokesOnlyPresentedIDTaggedToken2229 verifies the same
// single-session revocation for RELEASE-shape token rows — rows carrying the
// embedded id a release-era sign-in persists. The legacy-shape sibling above
// plants only empty-id rows, so revocation of an ID-TAGGED entry (located by
// id, then confirmed by a bcrypt verify over TokenSecret(raw)) is exercised
// only here: logout presenting one id-tagged token must remove exactly its
// own entry and leave the other session's id-tagged entry both on disk and
// verifying. Fails on a logout that cannot match an id-tagged entry (nothing
// removed) and on one that removes every entry of the user.
func TestHandleLogout_RevokesOnlyPresentedIDTaggedToken2229(t *testing.T) {
	api, tmpDir := newTestRestAPIWithUser(t, "multiiduser", "multi-pass-123")

	tok1Raw, tok1ID := plantReleaseTokenRow2229R2(t, tmpDir, "multiiduser")
	tok2Raw, tok2ID := plantReleaseTokenRow2229R2(t, tmpDir, "multiiduser")
	require.NotEqual(t, tok1ID, tok2ID,
		"fixture: the two planted release-shape rows must carry distinct ids")
	require.Len(t, tokenSetHashes2229R2(t, tmpDir, "multiiduser"), 2,
		"precondition: two planted release-shape token rows on disk before logout")
	require.True(t, verifyRawInSet2229R2(t, tmpDir, "multiiduser", tok1Raw),
		"precondition: the presented id-tagged token must verify against the on-disk set")

	// Logout presenting tok1.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+tok1Raw)
	req = injectUser(req, "multiiduser")
	w := httptest.NewRecorder()
	api.HandleLogout(w, req)
	require.Equal(t, http.StatusNoContent, w.Code, "logout must return 204")

	// Exactly ONE row must remain after logging out one of two id-tagged
	// sessions, and it must be the OTHER session's entry: the id set is the
	// oracle for which entry survived.
	remainingIDs := tokenSetIDs2229R2(t, tmpDir, "multiiduser")
	require.Len(t, remainingIDs, 1,
		"exactly ONE token row must remain after logging out one of two id-tagged sessions")
	require.Equal(t, []string{tok2ID}, remainingIDs,
		"the remaining row must be the other session's id-tagged entry (tok2), not the presented one")
	assert.False(t, verifyRawInSet2229R2(t, tmpDir, "multiiduser", tok1Raw),
		"the logged-out id-tagged token (tok1) must be revoked")
	assert.True(t, verifyRawInSet2229R2(t, tmpDir, "multiiduser", tok2Raw),
		"the other session's id-tagged token (tok2) must remain valid")
}

// TestHandleLogout_Unauthenticated verifies that POST /api/v1/auth/logout without
// an authenticated user in context returns 401 Unauthorized.
// BDD: Given no user is in the request context,
// When POST /api/v1/auth/logout is called,
// Then 401 Unauthorized is returned.
// Traces to: Milestone 1 — HandleLogout implementation (pkg/gateway/rest_auth.go)
func TestHandleLogout_Unauthenticated(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "logoutuser3", "password123")

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	// No user injected — simulates missing/invalid Bearer token.
	w := httptest.NewRecorder()

	api.HandleLogout(w, req)

	require.Equal(t, http.StatusUnauthorized, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "not authenticated", resp["error"])
}

// TestHandleLogout_MethodNotAllowed verifies that GET /api/v1/auth/logout returns 405.
// BDD: Given a GET request to /auth/logout,
// When the request is processed,
// Then 405 Method Not Allowed is returned.
// Traces to: Milestone 1 — HandleLogout implementation (pkg/gateway/rest_auth.go)
func TestHandleLogout_MethodNotAllowed(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "logoutuser4", "password123")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/logout", nil)
	req = injectUser(req, "logoutuser4")
	w := httptest.NewRecorder()

	api.HandleLogout(w, req)

	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
}

// TestHandleLogout_CLITokenAuth_ReturnsNoContent proves the CLI-token logout
// regression fix. Commit 17bfff82 moved the CLI's machine bearer token out
// of Gateway.Users (where it lived as a role-less "cli" row) into the
// dedicated Gateway.CLIToken field, but HandleLogout still looked the
// caller up by username in the Gateway.Users JSON array — a CLI-token
// caller has no such row (a fresh CLI-only install can have ZERO
// Gateway.Users entries), so the lookup fell through to
// `fmt.Errorf("user not found in config")` and the handler responded 500.
//
// This drives the FULL real auth path — checkBearerAuth's Gateway.CLIToken
// branch via api.withAuth, not a hand-injected context — so it exercises
// exactly what a real CLI `omnipus ... logout` call does. Pre-fix (verified
// by temporarily reverting HandleLogout's CLITokenContextKey short-circuit),
// this test fails: safeUpdateConfigJSON runs against the on-disk config
// (whose gateway.users array is empty, matching a realistic CLI-only
// install) and returns the "user not found in config" error, producing a
// 500 instead of the expected 204.
func TestHandleLogout_CLITokenAuth_ReturnsNoContent(t *testing.T) {
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	tmpDir := t.TempDir()

	plainToken := "omnipus_" + strings.Repeat("d", 64)
	hash, err := bcrypt.GenerateFromPassword([]byte(plainToken), bcrypt.MinCost)
	require.NoError(t, err)

	// On-disk config mirrors a realistic CLI-only install: a CLI token but
	// ZERO Gateway.Users entries — there is no "cli" row to relocate
	// because this install never had one (fresh install, not a migrated
	// legacy config with a role-less "cli" user row).
	onDisk := map[string]any{
		"version":   1,
		"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{},
		"gateway": map[string]any{
			"users":     []any{},
			"cli_token": map[string]any{"id": "", "hash": string(hash)},
		},
	}
	data, err := json.Marshal(onDisk)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "config.json"), data, 0o600))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host:     "127.0.0.1",
			Port:     8080,
			CLIToken: &config.TokenEntry{Hash: config.BcryptHash(hash)},
		},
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
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+plainToken)
	w := httptest.NewRecorder()

	api.withAuth(api.HandleLogout)(w, req)

	require.Equal(t, http.StatusNoContent, w.Code,
		"a CLI-token-authenticated logout must return 204, not 500 (body: %s)", w.Body.String())
}

// --- HandleChangePassword tests ---

// TestHandleChangePassword_Success verifies that POST /api/v1/auth/change-password
// with correct current_password and a valid new_password returns 200 {"success":true}
// and persists the new password hash to disk.
// BDD: Given authenticated user "cpuser" with password "OldPass123",
// When POST /auth/change-password {"current_password":"OldPass123","new_password":"NewPass456"} is called,
// Then 200 {"success":true} and config.json has an updated password_hash.
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_Success(t *testing.T) {
	api, tmpDir := newTestRestAPIWithUser(t, "cpuser", "OldPass123")

	body := `{"current_password":"OldPass123","new_password":"NewPass456"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = injectUser(req, "cpuser")
	w := httptest.NewRecorder()

	api.HandleChangePassword(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, true, resp["success"], "change-password must return {success:true}")

	// Verify persistence: new password_hash matches "NewPass456" on disk.
	diskData, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)
	var diskCfg map[string]any
	require.NoError(t, json.Unmarshal(diskData, &diskCfg))
	gwMap, gwOk := diskCfg["gateway"].(map[string]any)
	require.True(t, gwOk, "config.gateway must be an object")
	users, usersOk := gwMap["users"].([]any)
	require.True(t, usersOk, "config.gateway.users must be an array")
	require.Len(t, users, 1)
	userMap, userMapOk := users[0].(map[string]any)
	require.True(t, userMapOk, "config.gateway.users[0] must be an object")
	newHash, _ := userMap["password_hash"].(string)
	require.NotEmpty(t, newHash, "password_hash must be updated on disk")
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(newHash), []byte("NewPass456")),
		"new password_hash must match the new password")
	// Differentiation: old password must NOT match the new hash.
	require.Error(t, bcrypt.CompareHashAndPassword([]byte(newHash), []byte("OldPass123")),
		"old password must not match the new hash — proves the hash was actually changed")
}

// TestHandleChangePassword_NewPasswordEnablesCookieSignIn verifies that after a
// password change the user can sign in with the new password and the issued
// session cookie authenticates through the real withAuth cookie path — with
// no token in the answer (#2229).
// BDD: Given a user "cpuser2" whose password was changed from "OldPass999" to "NewPass999",
// When POST /auth/login with the new password is called,
// Then 200 OK with no token field in the answer,
// And the omnipus-session cookie authenticates as cpuser2 through withAuth.
// Turned over (was TestHandleChangePassword_NewPasswordEnablesLogin,
// which asserted a non-empty token — renamed because the old name is no
// longer true).
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_NewPasswordEnablesCookieSignIn(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser2", "OldPass999")

	// Change password.
	cpBody := `{"current_password":"OldPass999","new_password":"NewPass999"}`
	cpReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(cpBody))
	cpReq.Header.Set("Content-Type", "application/json")
	cpReq = injectUser(cpReq, "cpuser2")
	cpW := httptest.NewRecorder()
	api.HandleChangePassword(cpW, cpReq)
	require.Equal(t, http.StatusOK, cpW.Code, "change-password must succeed")

	// Sign in with the new password — should succeed, with the session cookie
	// as the credential and no token in the answer.
	loginW, session := loginAnswerCookies2229R2(t, api, `{"username":"cpuser2","password":"NewPass999"}`)
	require.Equal(t, http.StatusOK, loginW.Code, "login with new password must succeed: %s", loginW.Body.String())
	var loginResp map[string]any
	require.NoError(t, json.Unmarshal(loginW.Body.Bytes(), &loginResp))
	assert.NotContains(t, loginResp, "token",
		"#2229: the post-change sign-in answer must not carry a token field")
	require.NotNil(t, session,
		"the post-change sign-in must set the omnipus-session cookie")
	cookieValidateAs2229R2(t, api, session.Value, "cpuser2")
}

// TestHandleChangePassword_OldPasswordRejectedAfterChange verifies that after a
// password change, the old password can no longer be used to log in.
// BDD: Given a user "cpuser3" who changed password from "OldPassXXX" to "NewPassXXX",
// When POST /auth/login with the OLD password is called,
// Then 401 Unauthorized is returned.
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_OldPasswordRejectedAfterChange(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser3", "OldPassXXX")

	// Change password.
	cpBody := `{"current_password":"OldPassXXX","new_password":"NewPassXXX"}`
	cpReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(cpBody))
	cpReq.Header.Set("Content-Type", "application/json")
	cpReq = injectUser(cpReq, "cpuser3")
	cpW := httptest.NewRecorder()
	api.HandleChangePassword(cpW, cpReq)
	require.Equal(t, http.StatusOK, cpW.Code)

	// Login with old password — must fail.
	loginBody := `{"username":"cpuser3","password":"OldPassXXX"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginW := httptest.NewRecorder()
	api.HandleLogin(loginW, loginReq)
	assert.Equal(t, http.StatusUnauthorized, loginW.Code,
		"old password must be rejected after a successful change")
}

// TestHandleChangePassword_WrongCurrentPassword verifies that providing an incorrect
// current_password returns 401 Unauthorized.
// BDD: Given authenticated user "cpuser4",
// When POST /auth/change-password {"current_password":"WrongPassword","new_password":"NewPass456"} is called,
// Then 401 with {"error":"current password is incorrect"}.
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_WrongCurrentPassword(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser4", "RealPass123")

	body := `{"current_password":"WrongPassword","new_password":"NewPass456"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = injectUser(req, "cpuser4")
	w := httptest.NewRecorder()

	api.HandleChangePassword(w, req)

	require.Equal(t, http.StatusUnauthorized, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "current password is incorrect", resp["error"])
}

// TestHandleChangePassword_TooShort verifies that a new_password shorter than 8
// characters returns 400 Bad Request.
// BDD: Given authenticated user "cpuser5",
// When POST /auth/change-password {"current_password":"RealPass","new_password":"short"} is called,
// Then 400 with {"error":"new password must be at least 8 characters"}.
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_TooShort(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser5", "RealPass")

	// Boundary: new_password is 5 chars — below the 8-char minimum.
	body := `{"current_password":"RealPass","new_password":"short"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = injectUser(req, "cpuser5")
	w := httptest.NewRecorder()

	api.HandleChangePassword(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "new password must be at least 8 characters", resp["error"])
}

// TestHandleChangePassword_ExactlyEightChars verifies that a new_password of exactly
// 8 characters is accepted (boundary: min valid length).
// BDD: Given authenticated user "cpuser6",
// When POST /auth/change-password with new_password of exactly 8 chars is called,
// Then 200 {"success":true}.
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_ExactlyEightChars(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser6", "OldPass8")

	// Boundary: new_password is exactly 8 chars — minimum valid length.
	body := `{"current_password":"OldPass8","new_password":"12345678"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = injectUser(req, "cpuser6")
	w := httptest.NewRecorder()

	api.HandleChangePassword(w, req)

	require.Equal(t, http.StatusOK, w.Code,
		"new_password of exactly 8 chars must be accepted")
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, true, resp["success"])
}

// TestHandleChangePassword_MissingFields verifies that POST /auth/change-password
// with an empty body returns 400 Bad Request.
// BDD: Given an empty request body,
// When POST /auth/change-password {} is called,
// Then 400 with {"error":"current_password and new_password are required"}.
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_MissingFields(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser7", "AnyPass123")

	body := `{}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = injectUser(req, "cpuser7")
	w := httptest.NewRecorder()

	api.HandleChangePassword(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "current_password and new_password are required", resp["error"])
}

// TestHandleChangePassword_MethodNotAllowed verifies that GET /auth/change-password returns 405.
// BDD: Given a GET request to /auth/change-password,
// When the request is processed,
// Then 405 Method Not Allowed is returned.
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_MethodNotAllowed(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser8", "AnyPass123")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/change-password", nil)
	req = injectUser(req, "cpuser8")
	w := httptest.NewRecorder()

	api.HandleChangePassword(w, req)

	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
}

// TestHandleChangePassword_Unauthenticated verifies that POST /auth/change-password
// without a user in context returns 401 Unauthorized.
// BDD: Given no user in request context,
// When POST /auth/change-password is called,
// Then 401 Unauthorized is returned.
// Traces to: Milestone 1 — HandleChangePassword implementation (pkg/gateway/rest_auth.go)
func TestHandleChangePassword_Unauthenticated(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser9", "AnyPass123")

	body := `{"current_password":"AnyPass123","new_password":"NewPass456"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	// No user injected in context.
	w := httptest.NewRecorder()

	api.HandleChangePassword(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// --- Token entropy and hash-storage regression guards ---

// TestHandleLogin_SessionCookieNotPlaintextInConfig verifies hash-only storage
// of the browser cookie under FR-100 and C-1 Storage: browser_sessions.json
// holds bcrypt over the cookie's secret part, while neither that file nor
// config.json contains the plaintext credential. Sign-in adds no bearer-token
// row and the answer carries no token field (#2229).
// BDD: Given a user "hashcheckuser" with a known password,
// When POST /api/v1/auth/login succeeds,
// Then the answer carries no token field,
// And browser_sessions.json holds one entry matching the cookie id with
// bcrypt(secret), not the removed single-slot session_token_hash,
// And neither persisted file contains the plaintext cookie or secret,
// And no bearer-token row was appended.
func TestHandleLogin_SessionCookieNotPlaintextInConfig(t *testing.T) {
	api, tmpDir := newTestRestAPIWithUser(t, "hashcheckuser", "hash-check-pw-123")

	before := tokenSetHashes2229R2(t, tmpDir, "hashcheckuser")

	loginBody := `{"username":"hashcheckuser","password":"hash-check-pw-123"}`
	w, session := loginAnswerCookies2229R2(t, api, loginBody)

	require.Equal(t, http.StatusOK, w.Code, "login must succeed: %s", w.Body.String())

	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.NotContains(t, resp, "token",
		"#2229: the login answer must not carry a token field")
	require.NotNil(t, session, "login must issue the session cookie — the credential under test")

	raw, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)

	var diskCfg map[string]any
	require.NoError(t, json.Unmarshal(raw, &diskCfg))
	gw, gwOk := diskCfg["gateway"].(map[string]any)
	require.True(t, gwOk, "config.gateway must be an object")
	usersRaw, usersRawOk := gw["users"].([]any)
	require.True(t, usersRawOk, "config.gateway.users must be an array")
	require.Len(t, usersRaw, 1)
	userMap, userMapOk := usersRaw[0].(map[string]any)
	require.True(t, userMapOk, "config.gateway.users[0] must be an object")

	// C-1 Storage: <id>.<secret>; only bcrypt(secret) is persisted, in the
	// dedicated sign-in file, never in the removed config.json fields.
	cookieID, cookieSecret, hasSeparator := strings.Cut(session.Value, ".")
	require.True(t, hasSeparator, "the browser cookie must have the specified <id>.<secret> shape")
	require.Len(t, cookieID, 16, "C-1 Storage: the browser id is 16 characters")
	require.Len(t, cookieSecret, 43, "C-1 Storage: the browser secret is 43 characters")
	entries := browserSessionEntriesOnDisk(t, tmpDir, "hashcheckuser")
	require.Len(t, entries, 1, "FR-100: sign-in must save exactly one browser entry")
	require.Equal(t, cookieID, entries[0]["id"], "the stored entry must belong to the issued cookie")
	sessionHash, hashIsString := entries[0]["hash"].(string)
	require.True(t, hashIsString, "the saved browser entry must hold a string hash")
	require.NotEmpty(t, sessionHash, "the issued cookie's secret must have a stored hash")
	require.NoError(t,
		bcrypt.CompareHashAndPassword([]byte(sessionHash), []byte(cookieSecret)),
		"C-1 Storage: the browser entry must hold bcrypt of only the cookie's secret part")
	require.NotContains(t, userMap, "session_token_hash", "FR-100: sign-in must not recreate the old hash field")
	require.NotContains(t, userMap, "session_issued_at", "FR-100: sign-in must not recreate the old timestamp field")

	sessionRaw, err := os.ReadFile(filepath.Join(tmpDir, laneCSessionsFile))
	require.NoError(t, err)
	for name, data := range map[string][]byte{"config.json": raw, "browser_sessions.json": sessionRaw} {
		assert.NotContains(t, string(data), session.Value,
			"the plaintext cookie must not appear in %s", name)
		assert.NotContains(t, string(data), cookieSecret,
			"the plaintext cookie secret must not appear in %s", name)
	}

	after := tokenSetHashes2229R2(t, tmpDir, "hashcheckuser")
	assert.Equal(t, before, after,
		"#2229: sign-in must not append a bearer-token row to config.json")
}

// TestHandleLogin_FirstSignInRemovesPlantedOldRow_2229F2 verifies the #2229
// follow-up removal: the first browser login after the update removes the
// user's old tokens rows. The planted old row from a pre-change install is
// gone from the config after the first sign-in and no longer verifies; a
// second sign-in still succeeds and leaves the (already empty) set empty —
// every login performs the removal, so only the first has an effect.
// BDD: Given a user "rotateuser" whose tokens[] set holds one PLANTED old row,
// When POST /api/v1/auth/login is called with the correct password,
// Then the disk token set holds no rows after the first sign-in,
// And the planted token no longer verifies,
// And a second sign-in succeeds and leaves the set empty.
// (Turns TestHandleLogin_RepeatedSignIn_PlantedOldRowStaysAndWorks, which
// asserted the row stays and keeps working — the behaviour this change
// removes. Wrong-password behaviour is GUARD row 2 in
// rest_login_removal_2229_test.go.)
func TestHandleLogin_FirstSignInRemovesPlantedOldRow_2229F2(t *testing.T) {
	api, tmpDir := newTestRestAPIWithUser(t, "rotateuser", "rotate-pass-123")

	plantedRaw := plantTokenRow2229R2(t, tmpDir, "rotateuser")
	before := tokenSetHashes2229R2(t, tmpDir, "rotateuser")
	require.Len(t, before, 1, "precondition: exactly one planted token row on disk")

	doLogin := func() {
		t.Helper()
		body := `{"username":"rotateuser","password":"rotate-pass-123"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.HandleLogin(w, req)
		require.Equal(t, http.StatusOK, w.Code, "login must succeed: %s", w.Body.String())

		var resp map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.NotContains(t, resp, "token",
			"#2229: the login answer must not carry a token field")
	}

	doLogin()

	// THE ORACLE: the planted row is removed at the FIRST sign-in — the set
	// holds no rows any more, and the planted raw no longer verifies.
	afterFirst := tokenSetHashes2229R2(t, tmpDir, "rotateuser")
	require.Empty(t, afterFirst,
		"issue #2229: the first browser login must remove the user's old tokens rows — "+
			"rows still on disk after the first sign-in: %v", afterFirst)
	require.False(t, verifyRawInSet2229R2(t, tmpDir, "rotateuser", plantedRaw),
		"issue #2229: the planted old token must no longer verify once its row is removed")

	// Every login performs the removal, so only the first has an effect: the
	// second sign-in succeeds and leaves the already-empty set empty.
	doLogin()
	afterSecond := tokenSetHashes2229R2(t, tmpDir, "rotateuser")
	require.Empty(t, afterSecond,
		"issue #2229: the second sign-in must succeed and leave the set empty — "+
			"rows on disk after the second sign-in: %v", afterSecond)
}

// --- apiRateLimiter tests ---

// TestAPIRateLimiter_AllowsUnderLimit verifies that requests below the limit are allowed.
// BDD: Given a rate limiter with limit=3 per minute,
// When 3 requests come from the same IP,
// Then all 3 are allowed.
// Traces to: Milestone 1 — apiRateLimiter implementation (pkg/gateway/rest_auth.go)
func TestAPIRateLimiter_AllowsUnderLimit(t *testing.T) {
	limiter := newAPIRateLimiter(3, time.Minute)

	for i := 0; i < 3; i++ {
		assert.True(t, limiter.allow("192.168.1.1"),
			"request %d should be allowed (under limit)", i+1)
	}
}

// TestAPIRateLimiter_BlocksAtLimit verifies that the (limit+1)th request is rejected.
// BDD: Given a rate limiter with limit=3 per minute,
// When 4 requests come from the same IP,
// Then the 4th request is rejected.
// Traces to: Milestone 1 — apiRateLimiter implementation (pkg/gateway/rest_auth.go)
func TestAPIRateLimiter_BlocksAtLimit(t *testing.T) {
	limiter := newAPIRateLimiter(3, time.Minute)

	// Exhaust the limit.
	for i := 0; i < 3; i++ {
		require.True(t, limiter.allow("10.0.0.1"), "request %d should be allowed", i+1)
	}

	// 4th request must be rejected.
	assert.False(t, limiter.allow("10.0.0.1"), "request 4 must be blocked — limit exhausted")
}

// TestAPIRateLimiter_DifferentIPsAreIndependent verifies that rate limiting is per-IP,
// so exhausting one IP does not affect another.
// BDD: Given a rate limiter with limit=2,
// When IP-A exhausts its limit and IP-B makes its first request,
// Then IP-B's request is still allowed.
// Traces to: Milestone 1 — apiRateLimiter implementation (pkg/gateway/rest_auth.go)
func TestAPIRateLimiter_DifferentIPsAreIndependent(t *testing.T) {
	limiter := newAPIRateLimiter(2, time.Minute)

	// Exhaust limit for IP-A.
	require.True(t, limiter.allow("1.1.1.1"))
	require.True(t, limiter.allow("1.1.1.1"))
	require.False(t, limiter.allow("1.1.1.1"), "IP-A should be blocked")

	// IP-B is unaffected.
	assert.True(t, limiter.allow("2.2.2.2"), "IP-B must not be blocked by IP-A exhaustion")
}

// TestAPIRateLimiter_RetryAfterIsPositiveWhenBlocked verifies that retryAfter returns
// a positive value when the IP is over the limit.
// Traces to: Milestone 1 — apiRateLimiter implementation (pkg/gateway/rest_auth.go)
func TestAPIRateLimiter_RetryAfterIsPositiveWhenBlocked(t *testing.T) {
	limiter := newAPIRateLimiter(1, time.Minute)

	// Exhaust the single-request window.
	require.True(t, limiter.allow("3.3.3.3"))
	require.False(t, limiter.allow("3.3.3.3"))

	// retryAfter should be > 0 since the window hasn't expired.
	after := limiter.retryAfter("3.3.3.3")
	assert.Greater(t, after, 0, "retryAfter must be positive when IP is over limit")
}

// TestAPIRateLimiter_RetryAfterIsZeroForUnknownIP verifies that retryAfter returns 0
// for an IP with no recorded timestamps.
// Traces to: Milestone 1 — apiRateLimiter implementation (pkg/gateway/rest_auth.go)
func TestAPIRateLimiter_RetryAfterIsZeroForUnknownIP(t *testing.T) {
	limiter := newAPIRateLimiter(10, time.Minute)
	assert.Equal(t, 0, limiter.retryAfter("unknown-ip"),
		"retryAfter must be 0 for an IP with no entries")
}

// TestWithRateLimit_Returns429WithRetryAfterHeader verifies the withRateLimit wrapper
// sets the Retry-After header and returns 429 when the limit is exceeded.
// Traces to: Milestone 1 — withRateLimit implementation (pkg/gateway/rest_auth.go)
func TestWithRateLimit_Returns429WithRetryAfterHeader(t *testing.T) {
	limiter := newAPIRateLimiter(1, time.Minute)
	handlerCalled := 0
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled++
		w.WriteHeader(http.StatusOK)
	})
	wrapped := withRateLimit(limiter, inner)

	// First request: allowed.
	req1 := httptest.NewRequest(http.MethodGet, "/test", nil)
	req1.RemoteAddr = "5.5.5.5:1234"
	w1 := httptest.NewRecorder()
	wrapped.ServeHTTP(w1, req1)
	require.Equal(t, http.StatusOK, w1.Code, "first request must be allowed")
	assert.Equal(t, 1, handlerCalled)

	// Second request: blocked (limit=1).
	req2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	req2.RemoteAddr = "5.5.5.5:1234"
	w2 := httptest.NewRecorder()
	wrapped.ServeHTTP(w2, req2)
	require.Equal(t, http.StatusTooManyRequests, w2.Code, "second request must be 429")
	assert.Equal(t, 1, handlerCalled, "inner handler must not be called on 429")

	// Retry-After header must be present and parseable as an integer >= 1.
	retryAfterHeader := w2.Header().Get("Retry-After")
	assert.NotEmpty(t, retryAfterHeader, "Retry-After header must be set on 429")

	// Response body must contain error field.
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &resp))
	errMsg, errMsgOk := resp["error"].(string)
	require.True(t, errMsgOk, "response error field must be a string")
	assert.Contains(t, errMsg, "rate limit exceeded",
		"429 body must describe the rate limit error")
}

// --- clientIP / TrustXFF tests ---
//
// These prove the fix for the XFF-trust gap: clientIP used to trust
// X-Forwarded-For unconditionally, letting a caller send a different spoofed
// value on every request to get a fresh rate-limit bucket each time and
// defeat login/API brute-force protection. clientIP must now honor XFF only
// when the context config snapshot has Gateway.TrustXFF true, and must strip
// the port from the RemoteAddr fallback (matching canonicalRemoteIP).

// contextWithTrustXFF returns a context carrying a config snapshot with the
// given Gateway.TrustXFF value, simulating what configSnapshotMiddleware
// injects on every real request in production (see
// TestConfigSnapshotMiddleware_InjectsConfig below for the middleware itself).
func contextWithTrustXFF(trustXFF bool) context.Context {
	cfg := &config.Config{Gateway: config.GatewayConfig{TrustXFF: trustXFF}}
	return context.WithValue(context.Background(), configContextKey{}, cfg)
}

// TestClientIP_IgnoresSpoofedXFFByDefault verifies that with no config in
// context (or TrustXFF: false, the documented default) a client-supplied
// X-Forwarded-For header is ignored entirely — clientIP falls back to
// r.RemoteAddr. This is the core brute-force-protection fix: an attacker
// cannot spoof a fresh IP per request to dodge globalLoginLimiter/apiRateLimiter.
func TestClientIP_IgnoresSpoofedXFFByDefault(t *testing.T) {
	// No config in context at all (mirrors a caller that runs before
	// configSnapshotMiddleware, e.g. the CSRF mismatch reporter).
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "203.0.113.9:54321"
	req.Header.Set("X-Forwarded-For", "6.6.6.6")
	assert.Equal(t, "203.0.113.9", clientIP(req),
		"without a config snapshot, XFF must be ignored and RemoteAddr (port-stripped) used")

	// Explicit TrustXFF: false in context — the documented default posture.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req2.RemoteAddr = "203.0.113.9:9999"
	req2.Header.Set("X-Forwarded-For", "6.6.6.6")
	req2 = req2.WithContext(contextWithTrustXFF(false))
	assert.Equal(t, "203.0.113.9", clientIP(req2),
		"TrustXFF: false must ignore a spoofed X-Forwarded-For header")
}

// TestClientIP_HonorsXFFWhenTrustXFFConfigured verifies the behind-a-trusted-
// proxy use case still works: when the config snapshot has Gateway.TrustXFF
// true, X-Forwarded-For is honored — specifically its RIGHTMOST entry, the
// one hop the trusted proxy wrote itself (M4).
//
// The fixture models what the documented nginx deployment actually delivers.
// `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for` APPENDS the
// connecting peer to whatever the client already sent, so a client that sends
// `X-Forwarded-For: 6.6.6.6` arrives as `6.6.6.6, <its real address>`. The
// previous version of this test used `198.51.100.42, 10.0.0.1` and asserted
// the leftmost entry — a header shape nginx never produces, and an assertion
// that pinned the attacker-controlled half of a real one.
func TestClientIP_HonorsXFFWhenTrustXFFConfigured(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "10.0.0.1:443" // the trusted reverse proxy's address
	// "6.6.6.6" is the client's own forged claim; nginx appended its real
	// address after it.
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 198.51.100.42")
	req = req.WithContext(contextWithTrustXFF(true))

	assert.Equal(t, "198.51.100.42", clientIP(req),
		"TrustXFF: true must honor the trusted rightmost X-Forwarded-For entry, never the client's forged claim")

	// A single-entry header (Caddy's documented header_up
	// X-Forwarded-For {remote_host}, which REPLACES rather than appends) is
	// unaffected by the change.
	single := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	single.RemoteAddr = "10.0.0.1:443"
	single.Header.Set("X-Forwarded-For", "198.51.100.42")
	single = single.WithContext(contextWithTrustXFF(true))
	assert.Equal(t, "198.51.100.42", clientIP(single),
		"a single-entry X-Forwarded-For is the real client under either reading")
}

// TestClientIP_StripsPortFromRemoteAddr verifies the second bug fix: the
// no-XFF fallback path must strip the port from r.RemoteAddr, not return it
// verbatim. Before the fix, a client whose HTTP client opened a fresh TCP
// connection per request (a new ephemeral port each time) would get a fresh
// rate-limit bucket every time even without touching any header.
func TestClientIP_StripsPortFromRemoteAddr(t *testing.T) {
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req1.RemoteAddr = "192.168.1.50:11111"
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req2.RemoteAddr = "192.168.1.50:22222"

	ip1 := clientIP(req1)
	ip2 := clientIP(req2)
	assert.Equal(t, "192.168.1.50", ip1, "port must be stripped from RemoteAddr")
	assert.Equal(t, ip1, ip2,
		"two requests from the same host on different ephemeral ports must resolve to the same client IP")
}

// TestWithRateLimit_SpoofedXFFDoesNotBypassLimitByDefault is the end-to-end
// enforcement proof: two requests from the SAME underlying connection but
// with DIFFERENT spoofed X-Forwarded-For values must land in the SAME
// rate-limit bucket (the attack this whole fix defeats), because
// withRateLimit uses clientIP, and by default (no trusted-proxy config)
// clientIP ignores X-Forwarded-For entirely.
func TestWithRateLimit_SpoofedXFFDoesNotBypassLimitByDefault(t *testing.T) {
	limiter := newAPIRateLimiter(1, time.Minute)
	handlerCalled := 0
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled++
		w.WriteHeader(http.StatusOK)
	})
	wrapped := withRateLimit(limiter, inner)

	// First request: allowed. Spoofed XFF #1.
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req1.RemoteAddr = "203.0.113.77:5000"
	req1.Header.Set("X-Forwarded-For", "1.1.1.1")
	w1 := httptest.NewRecorder()
	wrapped.ServeHTTP(w1, req1)
	require.Equal(t, http.StatusOK, w1.Code, "first request must be allowed")

	// Second request: same underlying connection (RemoteAddr), but a
	// DIFFERENT spoofed XFF value. Before the fix this created a brand-new
	// rate-limit bucket and would have been allowed (200); after the fix it
	// must be blocked (429) because the real RemoteAddr is what's counted.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req2.RemoteAddr = "203.0.113.77:5001"
	req2.Header.Set("X-Forwarded-For", "2.2.2.2")
	w2 := httptest.NewRecorder()
	wrapped.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusTooManyRequests, w2.Code,
		"a different spoofed X-Forwarded-For value must NOT reset the rate-limit bucket")
	assert.Equal(t, 1, handlerCalled, "inner handler must be called exactly once")
}

// --- configSnapshotMiddleware / configFromContext tests ---

// TestConfigSnapshotMiddleware_InjectsConfig verifies that configSnapshotMiddleware
// stores the current config in the request context under configContextKey.
// Traces to: Milestone 1 — configSnapshotMiddleware (pkg/gateway/auth.go)
func TestConfigSnapshotMiddleware_InjectsConfig(t *testing.T) {
	api := newTestRestAPIWithHomeAuth(t)

	var capturedCfg *config.Config
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedCfg = configFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	handler := api.configSnapshotMiddleware(inner)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	assert.NotNil(t, capturedCfg,
		"configSnapshotMiddleware must inject a non-nil config into context")
}

// TestConfigFromContext_ReturnsNilWithoutMiddleware verifies that configFromContext
// returns nil when the middleware has not been applied.
// Traces to: Milestone 1 — configFromContext (pkg/gateway/auth.go)
func TestConfigFromContext_ReturnsNilWithoutMiddleware(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	result := configFromContext(req.Context())
	assert.Nil(t, result,
		"configFromContext must return nil when no config was stored in context")
}

// TestConfigFromContext_ReturnsDifferentConfigThanLive verifies the differentiation
// property: two contexts with different configs return different values.
// Traces to: Milestone 1 — configFromContext (pkg/gateway/auth.go)
func TestConfigFromContext_ReturnsDifferentConfigThanLive(t *testing.T) {
	cfg1 := &config.Config{}
	cfg2 := &config.Config{}
	cfg2.Gateway.Host = "different-host"

	ctx1 := context.WithValue(context.Background(), configContextKey{}, cfg1)
	ctx2 := context.WithValue(context.Background(), configContextKey{}, cfg2)

	result1 := configFromContext(ctx1)
	result2 := configFromContext(ctx2)

	assert.Equal(t, cfg1, result1, "context1 must return cfg1")
	assert.Equal(t, cfg2, result2, "context2 must return cfg2")
	assert.NotEqual(t, result1, result2,
		"different context snapshots must return different configs — proves it's not hardcoded")
}

// TestHandleValidateToken_TriggerReloadNotConfigured documents a known limitation:
// TriggerReload returns "reload not configured" in the test environment because
// AgentLoop.Run() is never called during unit tests.
// This is not a production bug — it's a test environment limitation.
// TestLogin_AfterOnboardingWithoutRestart verifies that after onboarding completes
// (which writes users to disk via safeUpdateConfigJSON), a subsequent login
// succeeds without a process restart and the session cookie it issues
// authenticates through the REAL withAuth cookie path — with no token in the
// answer (#2229).
//
// Before the A2 fix, safeUpdateConfigJSON only wrote to disk. The in-memory config
// (used by withAuth via GetConfig()) still had no users, so checkBearerAuth fell
// into the "no users configured" branch and returned 401 for every request.
//
// After the fix, safeUpdateConfigJSON calls refreshConfigAndRewireServices so GetConfig()
// returns the config with the newly created admin user immediately.
func TestLogin_AfterOnboardingWithoutRestart(t *testing.T) {
	tmpDir := t.TempDir()
	// Fresh gateway — no users in-memory config.
	// version:1 is required — any other version now fails to load outright
	// (there is no legacy migration path).
	minimalCfg := []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`)
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "config.json"), minimalCfg, 0o600))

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

	t.Setenv("OMNIPUS_MASTER_KEY", testMasterKey)
	credStore, credErr := func() (*credentials.Store, error) {
		s := credentials.NewStore(filepath.Join(tmpDir, "credentials.json"))
		if err := credentials.Unlock(s); err != nil {
			return nil, err
		}
		return s, nil
	}()
	require.NoError(t, credErr)

	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
		credStore:     credStore,
	}

	// Step 1: Complete onboarding — writes admin to disk AND refreshes in-memory config.
	// Use a provider body that passes ValidateProviders (model field required).
	onboardBody := `{"provider":{"auth_method":"api_key","id":"openai","api_key":"sk-test","model":"gpt-4o"},"admin":{"username":"admin","password":"secret123"}}`
	onboardBody = hermeticOnboardBody(t, onboardBody)
	onboardReq := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", strings.NewReader(onboardBody))
	onboardReq.Header.Set("Content-Type", "application/json")
	onboardW := httptest.NewRecorder()
	api.HandleCompleteOnboarding(onboardW, onboardReq)
	require.Equal(t, http.StatusOK, onboardW.Code, "onboarding must succeed: %s", onboardW.Body.String())

	// Step 2: Login with the newly created admin credentials — no token in the
	// answer; the session cookie is the credential (#2229).
	loginBody := `{"username":"admin","password":"secret123"}`
	loginW, session := loginAnswerCookies2229R2(t, api, loginBody)
	require.Equal(t, http.StatusOK, loginW.Code, "login must succeed after onboarding: %s", loginW.Body.String())
	var loginResp map[string]any
	require.NoError(t, json.Unmarshal(loginW.Body.Bytes(), &loginResp))
	assert.NotContains(t, loginResp, "token",
		"#2229: the post-onboarding login answer must not carry a token field")
	require.NotNil(t, session, "login must set the omnipus-session cookie")

	// Step 3: Authenticate with the session cookie via the REAL withAuth
	// cookie branch (falls back to GetConfig() since no
	// configSnapshotMiddleware in unit tests). Before A2 fix this returns 401.
	cookieValidateAs2229R2(t, api, session.Value, "admin")
}

// TestHandleValidateToken_TriggerReloadNotConfigured keeps its original
// point — validate works in the unit-test environment where reload is not
// configured — but the valid bearer now comes from a PLANTED old token-set
// row (login no longer issues tokens), and the
// request goes through the REAL withAuth middleware instead of a hand-built
// context injection.
// BDD: Given user "testuser" whose in-memory account holds one planted
// legacy bearer-token row,
// When GET /api/v1/auth/validate is called through withAuth with that bearer,
// Then 200 with {"username":"testuser"}.
func TestHandleValidateToken_TriggerReloadNotConfigured(t *testing.T) {
	tmpDir := t.TempDir()
	hash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.DefaultCost)
	require.NoError(t, err)
	createTestConfigWithUser(t, tmpDir, "testuser", string(hash))

	plantedRaw, plantedHash := legacyRawToken2229(t)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1",
			Port: 8080,
			Users: []config.UserConfig{{
				Username:     "testuser",
				PasswordHash: string(hash),
				Tokens: []config.TokenEntry{{
					ID:        "",
					Hash:      config.BcryptHash(plantedHash),
					CreatedAt: "2020-01-01T00:00:00Z",
				}},
			}},
		},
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
	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}

	// The planted bearer, routed through the REAL withAuth middleware (no
	// reload configured in this environment — GetConfig serves the request).
	validateHandler := api.withAuth(api.HandleValidateToken)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	req.Header.Set("Authorization", "Bearer "+plantedRaw)
	w := httptest.NewRecorder()
	validateHandler(w, req)

	assert.Equal(t, http.StatusOK, w.Code,
		"validate must accept the planted bearer through withAuth: %s", w.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "testuser", resp["username"])
}

// TestHandleChangePassword_InvalidatesExistingToken verifies that after a
// successful password change, the existing credentials are invalidated:
//  1. token_hash is cleared in config.json on disk, every browser sign-in of
//     the user is ended (FR-083; spec line 273 — a password change ends
//     every sign-in), and the user's whole bearer-token set is emptied
//     (SEC-1 / UAT #399).
//  2. The planted old bearer token no longer verifies and, presented to
//     /auth/validate through the real withAuth, returns 401.
//
// The bearer token is a PLANTED old token-set row (sign-in creates no token
// since #2229). It is planted AFTER the seed sign-in: a saved sign-in
// removes the account's existing rows, so only a row planted afterwards is
// still live for the password change to end.
//
// BDD: Given a user "tknuser" with password "OldTokenPass1" who signed in —
// the sign-in stored in browser_sessions.json (FR-100) — and holds one
// planted old tokens[] row,
// When POST /auth/change-password with correct current_password succeeds,
// Then: (a) token_hash is empty in config.json on disk,
//
//	(b) no sign-in entry for the user remains in browser_sessions.json
//	    (FR-083 — the store is the session storage since FR-100; the old
//	    single-slot session_token_hash on config.json is removed, spec
//	    line 289),
//	(c) the planted row is gone from the tokens set,
//	(d) the planted token presented to /auth/validate via withAuth
//	    returns 401 Unauthorized.
//
// This test is designed to FAIL on code where HandleChangePassword did NOT
// clear token_hash / end the stored sign-ins / empty the token set, and PASS
// on the fixed code.
func TestHandleChangePassword_InvalidatesExistingToken(t *testing.T) {
	api, tmpDir := newTestRestAPIWithUser(t, "tknuser", "OldTokenPass1")

	// Step 1: the seed sign-in. It answers 200 and stores the browser
	// sign-in in browser_sessions.json (FR-100, spec line 287) — that entry
	// is what the password change must end. It answers with the session
	// cookie only: no token field (issue #2229).
	seedW := httptest.NewRecorder()
	seedR := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"tknuser","password":"OldTokenPass1"}`))
	seedR.Header.Set("Content-Type", "application/json")
	api.HandleLogin(seedW, seedR)
	require.Equal(t, http.StatusOK, seedW.Code,
		"the seed sign-in must succeed (got %s)", seedW.Body.String())
	var seedAns map[string]any
	require.NoError(t, json.Unmarshal(seedW.Body.Bytes(), &seedAns),
		"the sign-in answer must be JSON: %s", seedW.Body.String())
	_, hasTokenField := seedAns["token"]
	require.False(t, hasTokenField,
		"the sign-in answers with the session cookie only — no token field (issue #2229): %s", seedW.Body.String())

	// Step 2: plant the old token row after the sign-in. Under #2229, a
	// saved sign-in removes existing rows, so this credential must be
	// planted afterwards to remain live for the password change.
	plantedRaw := plantTokenRow2229R2(t, tmpDir, "tknuser")
	require.NoError(t, api.safeUpdateConfigJSON(func(map[string]any) error { return nil }),
		"the planted bearer must be loaded into the running config")
	require.NotEmpty(t, tokenSetHashes2229R2(t, tmpDir, "tknuser"),
		"a planted token row must be live on disk before the password change (precondition)")
	require.True(t, verifyRawInSet2229R2(t, tmpDir, "tknuser", plantedRaw),
		"precondition: the planted token must verify before the password change")

	// FR-100 precondition (spec line 287): the seed sign-in is stored in
	// browser_sessions.json under the restAPI's home — it is that entry the
	// password change must end (FR-083). This replaces the old planted
	// session_token_hash precondition: sign-ins no longer write a
	// single-slot session_token_hash (spec line 289), so the equivalent
	// proof lives on the sign-in store — required present here, asserted
	// empty after the change, with the cookie accepted before and refused
	// afterwards through the real authentication middleware.
	require.Len(t, browserSessionEntriesOnDisk(t, tmpDir, "tknuser"), 1,
		"precondition: the seed sign-in is stored in browser_sessions.json (FR-100)")
	cookies := parseCookiesFromRecorder(seedW)
	sessionCookie, hasSessionCookie := cookies[middleware.SessionCookieName]
	require.True(t, hasSessionCookie, "the seed sign-in must issue a session cookie")
	require.NotEmpty(t, sessionCookie.Value, "the issued session cookie must carry a credential")
	beforeCookieReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	beforeCookieReq.AddCookie(sessionCookie)
	beforeCookieW := httptest.NewRecorder()
	api.withAuth(api.HandleValidateToken)(beforeCookieW, beforeCookieReq)
	require.Equal(t, http.StatusOK, beforeCookieW.Code,
		"precondition: the stored browser credential must authenticate before the password change")

	// Step 3: Change password — must clear token_hash, empty the bearer set,
	// and end every sign-in of the user (FR-083, spec line 273).
	cpBody := `{"current_password":"OldTokenPass1","new_password":"NewTokenPass2"}`
	cpReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(cpBody))
	cpReq.Header.Set("Content-Type", "application/json")
	cpReq = injectUser(cpReq, "tknuser")
	cpW := httptest.NewRecorder()
	api.HandleChangePassword(cpW, cpReq)
	require.Equal(t, http.StatusOK, cpW.Code,
		"change-password must succeed (got %s)", cpW.Body.String())

	// Step 4: Verify token_hash is cleared on disk, no sign-in entry of the
	// user remains in browser_sessions.json (FR-083), and the bearer set is
	// emptied.
	diskDataAfter, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	require.NoError(t, err)
	var diskCfgAfter map[string]any
	require.NoError(t, json.Unmarshal(diskDataAfter, &diskCfgAfter))
	gwAfter, ok := diskCfgAfter["gateway"].(map[string]any)
	require.True(t, ok, "gateway key must be present in config.json after change-password")
	usersAfter, ok := gwAfter["users"].([]any)
	require.True(t, ok, "users array must be present in config.json after change-password")
	require.Len(t, usersAfter, 1)
	userMapAfter, ok := usersAfter[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "", userMapAfter["token_hash"],
		"token_hash must be cleared in config.json after password change — "+
			"old token must be invalidated")
	// The single-slot session_token_hash check of the pre-merge row proved
	// the signed-in browser's cookie credential was cleared. Sign-ins no
	// longer write that field (FR-100 moved sign-ins to browser_sessions.json,
	// spec line 289), so the equivalent proof is the sign-in store: the entry
	// required present above is asserted absent below. What remains provable
	// about the removed field is its absence — a password change must not
	// resurrect a single-slot session credential.
	_, hasSessionHash := userMapAfter["session_token_hash"]
	assert.False(t, hasSessionHash,
		"the removed single-slot session_token_hash must not come back on a password change (spec line 289)")
	require.Empty(t, browserSessionEntriesOnDisk(t, tmpDir, "tknuser"),
		"a password change ends every browser sign-in: no entry may remain in "+
			"browser_sessions.json (FR-083, spec line 273)")
	afterCookieReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	afterCookieReq.AddCookie(sessionCookie)
	afterCookieW := httptest.NewRecorder()
	api.withAuth(api.HandleValidateToken)(afterCookieW, afterCookieReq)
	assert.Equal(t, http.StatusUnauthorized, afterCookieW.Code,
		"the previously valid browser credential must be refused after the password change (FR-083)")
	// SEC-1 / UAT #399: the active bearer-token SET must also be emptied, else the
	// old token still verifies via UserConfig.VerifyToken and the password change
	// would not invalidate existing sessions.
	assert.Empty(t, tokenSetHashes2229R2(t, tmpDir, "tknuser"),
		"tokens set must be cleared in config.json after password change — "+
			"old bearer tokens must be invalidated")
	assert.False(t, verifyRawInSet2229R2(t, tmpDir, "tknuser", plantedRaw),
		"the planted token must no longer verify after the password change")

	// Step 5: The planted token, routed through withAuth (which calls
	// checkBearerAuth and verifies against the in-memory config), must yield
	// 401 because HandleChangePassword cleared the token state above.
	//
	// safeUpdateConfigJSON calls refreshConfigAndRewireServices after every write,
	// so GetConfig() already reflects the cleared token state — no process restart
	// required. This assertion FAILS if HandleChangePassword does NOT clear
	// the token state (the planted row still matches → withAuth injects the
	// user → 200).
	validateHandler := api.withAuth(api.HandleValidateToken)
	validateReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	validateReq.Header.Set("Authorization", "Bearer "+plantedRaw)
	validateW := httptest.NewRecorder()
	validateHandler(validateW, validateReq)
	assert.Equal(t, http.StatusUnauthorized, validateW.Code,
		"old bearer token must be rejected after password change (token state cleared): %s",
		validateW.Body.String())
}

// --- triggerReloadAndWait tests (B5 poll loop) ---

// newTestRestAPIForReload builds a minimal restAPI backed by a temp dir and
// returns both the api and the underlying AgentLoop so tests can configure
// SetReloadFunc and drive ClearReloadPending.
func newTestRestAPIForReload(t *testing.T) (*restAPI, *agentLoopWrapper) {
	t.Helper()
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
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
	apiObj := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
	}
	return apiObj, &agentLoopWrapper{al: al}
}

// agentLoopWrapper gives access to reload control methods in tests without
// importing agent.AgentLoop directly (the interface enforces only what we need).
type agentLoopWrapper struct {
	al interface {
		SetReloadFunc(fn func() error)
		MarkReloadPending()
		ClearReloadPending()
	}
}

// TestTriggerReloadAndWait_PollsUntilNotPending verifies that triggerReloadAndWait
// returns nil once IsReloadPending() clears — i.e., the polling loop unblocks
// when a goroutine calls ClearReloadPending after ~50ms.
//
// BDD: Given a reloadFunc that keeps reloadPending=true until ClearReloadPending
// is called by a goroutine, when triggerReloadAndWait is called,
// then it blocks briefly and returns nil once the pending flag clears.
func TestTriggerReloadAndWait_PollsUntilNotPending(t *testing.T) {
	apiObj, wrap := newTestRestAPIForReload(t)

	// The reloadFunc marks the reload pending, mirroring production: the flag is
	// set by the gateway's trigger (services.beginReload, under the mutex that
	// clears it), NOT by TriggerReload. A fake that returned nil without marking
	// would mean "no reload queued", and the poll loop would correctly return at
	// once — leaving this test asserting nothing.
	wrap.al.SetReloadFunc(func() error {
		wrap.al.MarkReloadPending()
		return nil
	})

	go func() {
		time.Sleep(50 * time.Millisecond)
		wrap.al.ClearReloadPending()
	}()

	start := time.Now()
	err := apiObj.triggerReloadAndWait()
	elapsed := time.Since(start)

	require.NoError(t, err, "triggerReloadAndWait must return nil when reload completes")
	// Must have polled for at least 40ms (pending was set), but well under the deadline.
	assert.GreaterOrEqual(t, elapsed.Milliseconds(), int64(40),
		"triggerReloadAndWait must poll until the pending flag clears")
	assert.Less(t, elapsed, reloadWaitTimeout,
		"triggerReloadAndWait must return well before its deadline")
}

// TestTriggerReloadAndWait_AlreadyInProgress_PollsThrough verifies that when
// TriggerReload returns ErrReloadAlreadyInProgress, triggerReloadAndWait falls
// through to the polling loop and returns nil when IsReloadPending() clears.
//
// BDD: Given a reloadFunc that simulates "already in progress", when
// triggerReloadAndWait is called, then it polls until the pending flag is
// cleared and returns nil.
func TestTriggerReloadAndWait_AlreadyInProgress_PollsThrough(t *testing.T) {
	apiObj, wrap := newTestRestAPIForReload(t)

	// reloadFunc returns the "already in progress" sentinel string. TriggerReload
	// sets reloadPending=true before calling it, so the poll loop will see pending=true.
	wrap.al.SetReloadFunc(func() error {
		return fmt.Errorf("reload already in progress")
	})

	// Clear the pending flag from a goroutine after ~50ms.
	go func() {
		time.Sleep(50 * time.Millisecond)
		wrap.al.ClearReloadPending()
	}()

	err := apiObj.triggerReloadAndWait()
	require.NoError(t, err,
		"triggerReloadAndWait must return nil on ErrReloadAlreadyInProgress poll-through")
}

// --- triggerReloadAndWaitOutcome tests (FIX 4) ---

// TestTriggerReloadAndWaitOutcome_ConfirmedReload_ReturnsConfirmedTrue is the
// positive-case proof: when IsReloadPending() clears within the poll window,
// triggerReloadAndWaitOutcome must report confirmed=true.
func TestTriggerReloadAndWaitOutcome_ConfirmedReload_ReturnsConfirmedTrue(t *testing.T) {
	apiObj, wrap := newTestRestAPIForReload(t)

	wrap.al.SetReloadFunc(func() error {
		return nil
	})
	go func() {
		time.Sleep(50 * time.Millisecond)
		wrap.al.ClearReloadPending()
	}()

	confirmed, err := apiObj.triggerReloadAndWaitOutcome()
	require.NoError(t, err)
	assert.True(t, confirmed, "a reload confirmed within the poll window must report confirmed=true")
}

// TestTriggerReloadAndWaitOutcome_TimesOutStillPending_ReturnsUnconfirmed is
// the FIX 4 regression test: before this fix, a reload that never confirmed
// within the poll window was indistinguishable from a confirmed one — both
// triggerReloadAndWait return values were nil. Nothing ever calls
// ClearReloadPending here, so IsReloadPending() stays true for the whole
// (shortened, via reloadWaitTimeout) poll window, forcing the timeout
// branch deterministically rather than relying on a slow real 5s wait.
func TestTriggerReloadAndWaitOutcome_TimesOutStillPending_ReturnsUnconfirmed(t *testing.T) {
	apiObj, wrap := newTestRestAPIForReload(t)

	prevDeadline := reloadWaitTimeout
	reloadWaitTimeout = 150 * time.Millisecond
	t.Cleanup(func() { reloadWaitTimeout = prevDeadline })

	// The reloadFunc marks the reload pending, mirroring production: the flag
	// is set by the gateway's trigger (services.beginReload), NOT by
	// TriggerReload itself (see TriggerReload's own doc comment) — a fake
	// that returned nil without marking would mean "no reload queued", and
	// the poll loop would correctly return at once, leaving this test
	// asserting nothing (see TestTriggerReloadAndWait_PollsUntilNotPending's
	// identical setup above).
	wrap.al.SetReloadFunc(func() error {
		wrap.al.MarkReloadPending()
		return nil
	})
	// Deliberately never call ClearReloadPending — the pending flag must
	// still be set when the poll loop hits the deadline.

	start := time.Now()
	confirmed, err := apiObj.triggerReloadAndWaitOutcome()
	elapsed := time.Since(start)

	require.NoError(t, err,
		"a timeout must still return a nil error — the 15 existing call sites outside this "+
			"fix's scope that only check err must not start treating a slow reload as a hard failure")
	assert.False(t, confirmed,
		"FIX 4: a reload that never confirmed within the poll window must report confirmed=false, "+
			"not be indistinguishable from a genuinely confirmed reload")
	assert.GreaterOrEqual(t, elapsed, 150*time.Millisecond,
		"must have actually waited out the poll window, not returned early")

	// The reload really is still marked pending; clear it so nothing in
	// AgentLoop teardown depends on it.
	wrap.al.ClearReloadPending()
}

// TestHandleChangePassword_ReloadTimeout_LogsDistinctWarning is the FIX 4
// regression test for HandleChangePassword's own call site: before this fix,
// a reload that timed out without confirming was completely silent (the old
// `if err := a.triggerReloadAndWait(); err != nil` guard never fires when
// err is nil, which it always is on a timeout) — an operator had no way to
// know the freshly-cleared token set might not be live everywhere yet. This
// proves the new confirmed==false branch logs a distinct message.
func TestHandleChangePassword_ReloadTimeout_LogsDistinctWarning(t *testing.T) {
	api, _ := newTestRestAPIWithUser(t, "cpuser-reload-timeout", "OldPass123")

	prevDeadline := reloadWaitTimeout
	reloadWaitTimeout = 150 * time.Millisecond
	t.Cleanup(func() { reloadWaitTimeout = prevDeadline })

	// Wire a reload func that marks the reload pending (mirroring production
	// — see TriggerReload's own doc comment for why TriggerReload itself
	// deliberately does not) and deliberately never clear the pending flag,
	// so triggerReloadAndWaitOutcome (called from inside HandleChangePassword)
	// runs out the (shortened) poll window with confirmed=false.
	api.agentLoop.SetReloadFunc(func() error {
		api.agentLoop.MarkReloadPending()
		return nil
	})
	t.Cleanup(func() { api.agentLoop.ClearReloadPending() })

	logFile := filepath.Join(t.TempDir(), "change-password-reload-timeout.log")
	prevLevel := logger.GetLevel()
	t.Cleanup(logger.DisableConsole())
	logger.SetLevel(logger.WARN)
	require.NoError(t, logger.EnableFileLogging(logFile))
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prevLevel)
	})
	// HandleChangePassword's new confirmed==false branch uses a bare
	// slog.Warn (matching the existing err!=nil branch right next to it).
	// In production this reaches gateway.log because RunContextWithOptions
	// installs the slog→logger bridge at boot (FIX 1) before any handler
	// can run; this test binary never calls RunContextWithOptions, so the
	// bridge must be installed explicitly here to observe the same real
	// behavior — same pattern as slog_bridge_wiring_test.go.
	prevDefault := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prevDefault) })
	installSlogBridge()

	body := `{"current_password":"OldPass123","new_password":"NewPass456"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = injectUser(req, "cpuser-reload-timeout")
	w := httptest.NewRecorder()

	api.HandleChangePassword(w, req)

	// The wire response is unaffected — HandleChangePassword still reports
	// success (gen.OperationResult has no field to carry this distinction;
	// see triggerReloadAndWaitOutcome's doc comment). The password change
	// itself is genuinely unconditional on the reload outcome.
	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())

	logged, readErr := os.ReadFile(logFile)
	require.NoError(t, readErr)
	assert.Contains(t, string(logged), "did not confirm within the poll window",
		"a reload that timed out unconfirmed must now be logged distinctly, "+
			"not silently indistinguishable from a confirmed reload")
	assert.Contains(t, string(logged), "cpuser-reload-timeout")
}

// TestSessionUsableWithoutRestart is REMOVED in this merge (lane C's test-pack
// reconciliation, "removed test #25"): it drove
// middleware.IssueSessionCookie, the retired single-slot cookie issuer —
// sign-ins no longer write a session_token_hash (FR-100 stores sign-ins in
// browser_sessions.json; the field is removed from UserConfig, spec line
// 289). Its property — a credential issued against the account is usable AT
// ONCE through the real chain, with no restart — lives on as
// auth_session_edges_test.go::TestLogin_UsableImmediatelyWithoutRestart,
// which drives the real sign-in flow (POST /api/v1/auth/login → the browser
// sign-in store) and reads the login-minted cookie immediately. This comment
// stays as the tombstone of the removed test.
