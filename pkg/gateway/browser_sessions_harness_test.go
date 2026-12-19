// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_harness_test.go — shared RED harness for the lane C
// signed-in-browsers tests (#1096, orders 1–33).
//
// Oracle: docs/internal/specs/signed-in-browsers-spec.md (C-1 contract,
// C-1 Storage, "Ending is ordered" items 1–6, D-5/D-6/D-7/D-14/D-15/D-16/D-17)
// and the Chief Architect's 19 Dec 2026 rulings. Nothing here derives an
// expected value from the implementation.
//
// RED state: no part of the signed-in-browsers feature exists on release
// f1f192a7b6 (no /auth/browser-sessions routes, no browser_sessions.json
// store, single-slot SessionTokenHash cookie). Every test that uses this
// harness is expected to fail for that reason, never to pass.
package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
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

// laneCUser is the one human account the tests use (the product holds at most
// one account; spec Assumptions).
const (
	laneCUsername      = "admin"
	laneCPassword      = "TestPass123"
	laneCSessionCookie = middleware.SessionCookieName  // "omnipus-session"
	laneCCSRFCookie    = middleware.CSRFCookieNameHTTP // plain-HTTP test server
	laneCSessionsFile  = "browser_sessions.json"
	laneCFixtureCSRF   = "lanec-fixture-csrf"
	laneCCliTokenID    = "laneCcli"
	laneCCliTokenBody  = "laneCcliSecretBody43charsssssssssssssssssssssss"
	laneCCliToken      = "omnipus_" + laneCCliTokenID + "_" + laneCCliTokenBody
)

// laneCNewAPI builds a restAPI on home with the one user account (used by
// tests that construct the API directly, e.g. the socket tests).
func laneCNewAPI(t *testing.T, home string) *restAPI {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(laneCPassword), bcrypt.MinCost)
	require.NoError(t, err)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1",
			Port: 8080,
			Users: []config.UserConfig{{
				Username:     laneCUsername,
				PasswordHash: string(hash),
			}},
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         home,
				DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens:    4096,
			},
		},
	}
	laneCWriteConfig(t, home, cfg)
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	return &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(home),
		homePath:      home,
		taskStore:     task.New(home + "/tasks"),
	}
}

// laneCWriteConfig writes config.json for home from cfg (so login, which
// reads disk, and withAuth, which reads the live config, agree).
func laneCWriteConfig(t *testing.T, home string, cfg *config.Config) {
	t.Helper()
	users := make([]map[string]any, 0, len(cfg.Gateway.Users))
	for _, u := range cfg.Gateway.Users {
		tokens := make([]map[string]any, 0, len(u.Tokens))
		for _, tok := range u.Tokens {
			tokens = append(tokens, map[string]any{
				"id":         tok.ID,
				"hash":       string(tok.Hash),
				"created_at": tok.CreatedAt,
			})
		}
		users = append(users, map[string]any{
			"username":           u.Username,
			"password_hash":      u.PasswordHash,
			"token_hash":         "",
			"role":               "admin",
			"session_token_hash": u.SessionTokenHash,
			"tokens":             tokens,
		})
	}
	raw := map[string]any{
		"version":   1,
		"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{},
		"gateway":   map[string]any{"users": users},
	}
	data, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), data, 0o600))
}

// laneCStartGateway serves the real route chain on a real HTTP server:
// registerAdditionalEndpoints (the production registration call) wrapped by
// the boot's CSRF middleware wiring (gateway_boot.go, CSRF double-submit).
func laneCStartGateway(t *testing.T, home string) *httptest.Server {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(laneCPassword), bcrypt.MinCost)
	require.NoError(t, err)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host:  "127.0.0.1",
			Port:  8080,
			Users: []config.UserConfig{{Username: laneCUsername, PasswordHash: string(hash)}},
		},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: home, DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096,
		}},
	}
	return laneCStartGatewayCfg(t, cfg, home)
}

// laneCStartGatewayCfg is laneCStartGateway for a prebuilt config (bearer
// fixtures, single-slot fixtures, extra users).
func laneCStartGatewayCfg(t *testing.T, cfg *config.Config, home string) *httptest.Server {
	t.Helper()
	laneCWriteConfig(t, home, cfg)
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
	csrfMW := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		middleware.WithClientIPFunc(api.clientIPWithLiveFallback),
	)
	srv := httptest.NewServer(csrfMW(mux))
	t.Cleanup(srv.Close)
	return srv
}

// laneCBrowser is one signed-in browser: its own cookie jar (the #1595 shape).
type laneCBrowser struct {
	t       *testing.T
	srv     *httptest.Server
	client  *http.Client
	session string // raw omnipus-session cookie value
	csrf    string // raw csrf cookie value (echoed in X-CSRF-Token)
}

// laneCLogin signs a fresh browser in through POST /api/v1/auth/login and
// keeps its session + CSRF cookies in its own jar.
func laneCLogin(t *testing.T, srv *httptest.Server) *laneCBrowser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	b := &laneCBrowser{t: t, srv: srv, client: &http.Client{Jar: jar}}
	res := b.raw(http.MethodPost, "/api/v1/auth/login",
		map[string]any{"username": laneCUsername, "password": laneCPassword})
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode, "login must succeed: %s", laneCReadBody(t, res))
	for _, c := range res.Cookies() {
		switch c.Name {
		case laneCSessionCookie:
			b.session = c.Value
		case laneCCSRFCookie, middleware.CSRFCookieName:
			b.csrf = c.Value
		}
	}
	require.NotEmpty(t, b.session, "login must issue %s", laneCSessionCookie)
	require.NotEmpty(t, b.csrf, "login must issue a CSRF cookie")
	return b
}

// do sends an authenticated request from this browser. State-changing methods
// carry the double-submit X-CSRF-Token (FR-081) unless csrf is false.
func (b *laneCBrowser) do(method, path string, body any, csrf bool) *http.Response {
	b.t.Helper()
	hdr := map[string]any(nil)
	if csrf {
		hdr = map[string]any{"X-CSRF-Token": b.csrf}
	}
	return b.doFull(method, path, body, hdr)
}

func (b *laneCBrowser) doFull(method, path string, body any, hdr map[string]any) *http.Response {
	b.t.Helper()
	var payload io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			payload = strings.NewReader(v)
		default:
			raw, err := json.Marshal(v)
			require.NoError(b.t, err)
			payload = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, b.srv.URL+path, payload)
	require.NoError(b.t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		if s, ok := v.(string); ok {
			req.Header.Set(k, s)
		} else {
			for _, item := range v.([]string) {
				req.Header.Add(k, item)
			}
		}
	}
	res, err := b.client.Do(req)
	require.NoError(b.t, err)
	return res
}

// raw sends a request with no CSRF echo and no extra headers (cookies still
// ride the jar; a fixture browser's session cookie can be set directly).
func (b *laneCBrowser) raw(method, path string, body any) *http.Response {
	b.t.Helper()
	return b.doFull(method, path, body, nil)
}

func laneCReadBody(t *testing.T, res *http.Response) string {
	t.Helper()
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return string(raw)
}

// ---------------------------------------------------------------------------
// browser_sessions.json fixtures (spec C-1 Storage file shape — the oracle
// for the file is the spec, not the implementation):
// {"version":1,"users":{"<username>":[{"id","hash","issued_at","label","device_kind"}…]}}
// ---------------------------------------------------------------------------

// laneCSignInEntry is one stored sign-in entry (five required properties).
type laneCSignInEntry struct {
	ID         string    `json:"id"`
	Hash       string    `json:"hash"`
	IssuedAt   time.Time `json:"issued_at"`
	Label      string    `json:"label"`
	DeviceKind string    `json:"device_kind"`

	Secret string `json:"-"` // never written; the cookie's secret part
}

// laneCMintEntry mints a sign-in entry whose cookie `<id>.<secret>` will
// authenticate (hash is bcrypt over the secret part only; spec C-1 Storage).
func laneCMintEntry(id string, issuedAt time.Time, label, deviceKind string) laneCSignInEntry {
	secret := strings.Repeat("s", 43) // MintSessionToken's 43-char base64url secret shape
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
	if err != nil {
		panic(err) // fixture minting cannot fail on a sane host
	}
	return laneCSignInEntry{ID: id, Hash: string(hash), IssuedAt: issuedAt, Label: label, DeviceKind: deviceKind, Secret: secret}
}

func laneCCookieValue(e laneCSignInEntry) string { return e.ID + "." + e.Secret }

// laneCWriteSessionsFile writes browser_sessions.json for user with entries.
func laneCWriteSessionsFile(t *testing.T, home, user string, entries []laneCSignInEntry) {
	t.Helper()
	list := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		list = append(list, map[string]any{
			"id": e.ID, "hash": e.Hash,
			"issued_at": e.IssuedAt.UTC().Format(time.RFC3339Nano),
			"label":     e.Label, "device_kind": e.DeviceKind,
		})
	}
	raw := map[string]any{"version": 1, "users": map[string]any{user: list}}
	data, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, laneCSessionsFile), data, 0o600))
}

// laneCReadSessionsFile reads browser_sessions.json raw (the spec file shape).
func laneCReadSessionsFile(t *testing.T, home string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, laneCSessionsFile))
	require.NoError(t, err, "browser_sessions.json must exist")
	var m map[string]any
	require.NoError(t, json.Unmarshal(data, &m))
	return m
}

// laneCSessionIDs returns the stored ids of user from browser_sessions.json.
func laneCSessionIDs(t *testing.T, home, user string) []string {
	t.Helper()
	m := laneCReadSessionsFile(t, home)
	users, _ := m["users"].(map[string]any)
	out := []string{}
	for _, e := range users[user].([]any) {
		entry, _ := e.(map[string]any)
		id, _ := entry["id"].(string)
		out = append(out, id)
	}
	return out
}

// laneCBrowserFromEntry builds a browser whose jar carries the fixture
// sign-in's cookie `<id>.<secret>`. The CSRF pair is self-seeded ("fixture"
// value in both the cookie and the X-CSRF-Token header): the double-submit
// check compares cookie and header only (csrf.go semantics 3), so a fixture
// browser can make CSRF-guarded mutations the way a real sign-in's browser
// does with its login-issued pair.
func laneCBrowserFromEntry(t *testing.T, srv *httptest.Server, e laneCSignInEntry) *laneCBrowser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	jar.SetCookies(u, []*http.Cookie{
		{Name: laneCSessionCookie, Value: laneCCookieValue(e)},
		{Name: laneCCSRFCookie, Value: laneCFixtureCSRF},
	})
	return &laneCBrowser{t: t, srv: srv, client: &http.Client{Jar: jar}, session: laneCCookieValue(e), csrf: laneCFixtureCSRF}
}

// ---------------------------------------------------------------------------
// Small assertion helpers with distinguishable failures.
// ---------------------------------------------------------------------------

func laneCRequireStatus(t *testing.T, res *http.Response, want int, what string) {
	t.Helper()
	body := laneCReadBody(t, res)
	require.Equal(t, want, res.StatusCode, "%s: want HTTP %d, got %d, body %s", what, want, res.StatusCode, body)
}

func laneCDecode(t *testing.T, res *http.Response) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(laneCReadBody(t, res)), &m), "response must be JSON")
	return m
}

// laneCListSessions GETs /auth/browser-sessions and returns the parsed list.
func laneCListSessions(t *testing.T, b *laneCBrowser) []map[string]any {
	t.Helper()
	res := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, "GET /auth/browser-sessions")
	m := laneCDecode(t, res)
	sessions, ok := m["sessions"].([]any)
	require.True(t, ok, "BrowserSessionList.sessions missing: %v", m)
	out := make([]map[string]any, 0, len(sessions))
	for _, s := range sessions {
		entry, _ := s.(map[string]any)
		out = append(out, entry)
	}
	maximum, ok := m["max_sessions"].(float64)
	require.True(t, ok, "BrowserSessionList.max_sessions missing")
	require.Equal(t, float64(10), maximum, "max_sessions must be 10 (founder cap)")
	return out
}
