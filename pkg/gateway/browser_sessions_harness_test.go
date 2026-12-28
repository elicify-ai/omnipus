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
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
			"username":      u.Username,
			"password_hash": u.PasswordHash,
			"token_hash":    "",
			"role":          "admin",
			// No session_token_hash here: the old single-slot fields are
			// removed from UserConfig (Chief Architect start note P3-B, spec
			// line 289), and the fixture mirrors a post-update install whose
			// sign-ins live in browser_sessions.json (FR-100).
			"tokens": tokens,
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
	// Fresh auth limiters for this gateway's requests, restored after the
	// test (#598, FR-098: the per-test-limiter convention — a whole-package
	// run's earlier tests must not 429 this test's sign-ins, and this test's
	// refused sign-ins must not 429 a later test's).
	laneCFreshAuthLimiters(t)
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
	// /api/v1/config is NOT part of registerAdditionalEndpoints: the boot
	// registers it itself (gateway_boot.go, withAuth + the config rate
	// limiter). Without this mirror the order-18 GET /config and the
	// Settings-save row answer 404 and never reach the handler.
	mux.Handle("/api/v1/config", api.withAuth(withRateLimit(configLimiter, api.HandleConfig)))
	csrfMW := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		middleware.WithClientIPFunc(api.clientIPWithLiveFallback),
	)
	srv := httptest.NewServer(csrfMW(mux))
	t.Cleanup(srv.Close)
	return srv
}

// laneCStartGatewayOnDiskConfig is laneCStartGatewayCfg for a config.json the
// caller wrote itself (and may have patched with keys the typed fixture
// cannot carry, such as the old install's leftover session_token_hash): the
// helper does NOT rewrite the file, it only starts the gateway on it.
func laneCStartGatewayOnDiskConfig(t *testing.T, cfg *config.Config, home string) *httptest.Server {
	t.Helper()
	// Fresh auth limiters, as laneCStartGatewayCfg does (#598 per-test-limiter convention).
	laneCFreshAuthLimiters(t)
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
		} else if items, ok := v.([]string); ok {
			for _, item := range items {
				req.Header.Add(k, item)
			}
		} else {
			require.Failf(b.t, "laneC harness: unsupported header value", "key %s has type %T", k, v)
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
// authenticate (hash is the hex SHA-256 digest of the secret part only).
func laneCMintEntry(id string, issuedAt time.Time, label, deviceKind string) laneCSignInEntry {
	secret := strings.Repeat("s", 43) // MintSessionToken's 43-char base64url secret shape
	hash := sha256.Sum256([]byte(secret))
	return laneCSignInEntry{ID: id, Hash: hex.EncodeToString(hash[:]), IssuedAt: issuedAt, Label: label, DeviceKind: deviceKind, Secret: secret}
}

func laneCCookieValue(e laneCSignInEntry) string { return e.ID + "." + e.Secret }

// laneCWrongSecret changes one base64url character without changing length.
func laneCWrongSecret(secret string) string {
	if secret[0] == 'A' {
		return "B" + secret[1:]
	}
	return "A" + secret[1:]
}

// laneCWriteSessionsFile writes browser_sessions.json for user with entries.
func laneCWriteSessionsFile(t *testing.T, home, user string, entries []laneCSignInEntry) {
	t.Helper()
	laneCWriteSessionsFileUsers(t, home, map[string][]laneCSignInEntry{user: entries})
}

// laneCWriteSessionsFileUsers writes browser_sessions.json holding every
// named account's entries in ONE file write (the C-1 Storage shape).
func laneCWriteSessionsFileUsers(t *testing.T, home string, entriesByUser map[string][]laneCSignInEntry) {
	t.Helper()
	usersDoc := make(map[string]any, len(entriesByUser))
	for user, entries := range entriesByUser {
		list := make([]map[string]any, 0, len(entries))
		for _, e := range entries {
			list = append(list, map[string]any{
				"id": e.ID, "hash": e.Hash,
				"issued_at": e.IssuedAt.UTC().Format(time.RFC3339Nano),
				"label":     e.Label, "device_kind": e.DeviceKind,
			})
		}
		usersDoc[user] = list
	}
	raw := map[string]any{"version": 1, "users": usersDoc}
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
	entries, ok := users[user].([]any)
	require.Truef(t, ok, "browser_sessions.json: user %q must hold a list of entries", user)
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		id, _ := entry["id"].(string)
		out = append(out, id)
	}
	return out
}

// browserSessionEntriesOnDisk returns user's stored entries from
// browser_sessions.json as raw maps — the FR-100 disk oracle for tests
// outside the lane C files (e.g. the login persistence assertions in
// rest_auth_cookie_test.go, spec line 287: sign-ins live in their own file,
// never in config.json). An absent user key returns no entries: a refused
// sign-in's abort rewrites the file from the unchanged in-memory set
// (rest_auth.go::loginConfigUpdate, C-1 item 2 / FR-078), leaving no list
// for the user. A present-but-corrupt shape still fails.
func browserSessionEntriesOnDisk(t *testing.T, home, user string) []map[string]any {
	t.Helper()
	m := laneCReadSessionsFile(t, home)
	users, _ := m["users"].(map[string]any)
	raw, present := users[user]
	if !present || raw == nil {
		return nil
	}
	entries, ok := raw.([]any)
	require.Truef(t, ok, "browser_sessions.json: user %q must hold a list of entries when present", user)
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		entry, isMap := e.(map[string]any)
		require.True(t, isMap, "every stored entry must be an object")
		out = append(out, entry)
	}
	return out
}

// laneCNewStoreID mints a fresh sign-in id in the FR-077 shape (16 base64url
// characters from 12 random bytes).
func laneCNewStoreID(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("fixture sign-in id: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// laneCAppendStoreEntries appends entries to username's list in the existing
// browser_sessions.json under home (creating the file when absent), so a
// second sign-in for an existing account joins the set instead of replacing
// it (FR-078: one account holds up to ten browser sign-ins).
func laneCAppendStoreEntries(t *testing.T, home, username string, entries []laneCSignInEntry) {
	t.Helper()
	usersDoc := map[string]any{}
	if _, err := os.Stat(filepath.Join(home, laneCSessionsFile)); err == nil {
		m := laneCReadSessionsFile(t, home)
		if raw, ok := m["users"].(map[string]any); ok {
			usersDoc = raw
		}
	}
	// Absent or null = no entries yet (a fresh seed); a present value that is
	// not a list is a corrupt store file and fails loudly instead of panicking
	// (forcetypeassert: never assert unchecked in a test helper).
	var existing []any
	if raw, ok := usersDoc[username].([]any); ok {
		existing = raw
	} else if usersDoc[username] != nil {
		t.Fatalf("browser_sessions.json: user %q must hold a list of entries when present", username)
	}
	list := append([]any{}, existing...)
	for _, e := range entries {
		list = append(list, map[string]any{
			"id": e.ID, "hash": e.Hash,
			"issued_at": e.IssuedAt.UTC().Format(time.RFC3339Nano),
			"label":     e.Label, "device_kind": e.DeviceKind,
		})
	}
	usersDoc[username] = list
	raw := map[string]any{"version": 1, "users": usersDoc}
	data, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, laneCSessionsFile), data, 0o600))
}

// laneCSeedStoreUsers seeds one live browser sign-in per username into
// browser_sessions.json under home (one file write, every account present)
// and returns each username's plaintext cookie value "<id>.<secret>"
// (FR-077). This is the FR-100 seeding (spec line 287: the sign-in store,
// not config.json, holds sign-ins) for pre-existing harnesses that now
// resolve their omnipus-session cookie against the store (Chief Architect
// ruling P3-B, 20 Dec 2026, ruling 1; FR-092). The caller aims the gateway's
// store at home: api.homePath for the REST/optional-auth paths, $OMNIPUS_HOME
// for the WS handler's hub.
func laneCSeedStoreUsers(t *testing.T, home string, usernames ...string) map[string]string {
	t.Helper()
	cookies := make(map[string]string, len(usernames))
	byUser := make(map[string][]laneCSignInEntry, len(usernames))
	for _, name := range usernames {
		e := laneCMintEntry(laneCNewStoreID(t), time.Now().UTC().Add(-time.Hour), "Chrome on macOS", "desktop")
		byUser[name] = append(byUser[name], e)
		cookies[name] = laneCCookieValue(e)
	}
	laneCWriteSessionsFileUsers(t, home, byUser)
	return cookies
}

// laneCSeedStoreUser seeds one live browser sign-in for username into
// browser_sessions.json under home and returns the plaintext cookie value
// "<id>.<secret>" (FR-077) and the entry.
func laneCSeedStoreUser(t *testing.T, home, username string) (string, laneCSignInEntry) {
	t.Helper()
	e := laneCMintEntry(laneCNewStoreID(t), time.Now().UTC().Add(-time.Hour), "Chrome on macOS", "desktop")
	laneCWriteSessionsFile(t, home, username, []laneCSignInEntry{e})
	return laneCCookieValue(e), e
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
	// On success the body is left UNREAD so the decode/exact-body helpers
	// after this call see the whole response (BE report section 5a-1: the
	// unconditional read emptied every later decode). Only a failure spends
	// the body, as the failure message's evidence.
	if res.StatusCode == want {
		return
	}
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
