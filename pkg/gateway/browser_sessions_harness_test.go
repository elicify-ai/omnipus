// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Shared harness for the signed-in-browsers tests (#1096, carried in Settings
// #1519 as lane C).
//
// RED author: qa-lead. Spec: docs/internal/specs/signed-in-browsers-spec.md
// (Test Datasets D-5, D-6, D-7, D-14 to D-17; contract commit e30033a25).
//
// Every expected value below is derived from the spec, the contract and the
// founder answers — never from running the implementation. Oracles in one
// place:
//
//	constants and fixed bodies: spec C-1 "Fixed error bodies" (exact), D-6/D-7.
//	24 h lifetime:  founder Q112 A = middleware.SessionCookieMaxAge (86400 s).
//	eviction order: spec FR-091 (no last use since start, issued_at asc; then
//	                last use asc; ties issued_at asc, then id).
//	file:           spec C-1 Storage — $OMNIPUS_HOME/browser_sessions.json,
//	                mode 0600, shape {"version":1,"users":{...}}.
//
// The harness composes the route table the way gateway_boot.go composes the
// real chain (planted-cookie guard OUTSIDE CSRF, CSRF before the config
// snapshot, snapshot before mux dispatch); the preview-host dispatcher and
// NavigationGuard are omitted because no test here drives preview Hosts or
// previewed-page navigation.

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// The one account every fixture signs in as, and its password. The password
// hash is written at bcrypt.MinCost so fixture setup stays fast; the
// production login path compares against whatever is stored.
const (
	bsUsername = "signintest"
	bsPassword = "BS-Passw0rd-1"
)

// bsSessionCookie is the wire name of the sign-in cookie (middleware).
var bsSessionCookie = middleware.SessionCookieName

// bsHTTPCSRFCookie is the plain-HTTP CSRF cookie name (no TLS in these tests).
const bsHTTPCSRFCookie = "csrf"

// bsAnonCSRFHdr is a double-submit pair for anonymous auth probes. CSRF runs
// before auth; the pair lets these requests reach the authentication boundary.
var bsAnonCSRFHdr = map[string]string{
	"Cookie":       bsHTTPCSRFCookie + "=anon-csrf-probe",
	"X-Csrf-Token": "anon-csrf-probe",
}

// ---------------------------------------------------------------------------
// limiter isolation (#598, FR-098). The auth limiters are package globals;
// every auth-route test here resets them before its first request and again
// at cleanup, and never runs in parallel. Test-side state only — production
// limiters are restored exactly as they were.
// ---------------------------------------------------------------------------

// resetAuthLimitersForTest replaces every package-level auth limiter this
// package's tests can hit with a fresh one and restores the originals at
// cleanup. FR-098 names globalLoginLimiter "and its siblings".
func resetAuthLimitersForTest(t *testing.T) {
	t.Helper()
	prevLogin := globalLoginLimiter
	globalLoginLimiter = newLoginRateLimiter()
	prevReauth := reauthLimiter
	reauthLimiter = newAPIRateLimiter(10, 1*time.Minute)
	prevValidate := validateLimiter
	validateLimiter = newReadSizedAPIRateLimiter(30, 1*time.Minute)
	prevOnboarding := onboardingCompleteLimiter
	onboardingCompleteLimiter = newAPIRateLimiter(3, 1*time.Minute)
	prevConfig := configLimiter
	configLimiter = newAPIRateLimiter(240, 1*time.Minute)
	t.Cleanup(func() {
		globalLoginLimiter = prevLogin
		reauthLimiter = prevReauth
		validateLimiter = prevValidate
		onboardingCompleteLimiter = prevOnboarding
		configLimiter = prevConfig
	})
}

// ---------------------------------------------------------------------------
// fixture
// ---------------------------------------------------------------------------

// bsFixture is one gateway under test: a real restAPI on a temp home, its real
// route table behind the boot-equivalent middleware chain, and a lazily
// started live server for the rows that need a real socket or a real client.
type bsFixture struct {
	t           *testing.T
	api         *restAPI
	home        string
	mux         *http.ServeMux
	chain       http.Handler
	srv         *httptest.Server
	srvURL      string
	compares    *atomic.Int64 // bcrypt compares since the last resetCompares
	mutate      func(cfg *config.Config)
	auditLogger *audit.Logger // wired into the restAPI when non-nil
}

// bsHashPassword hashes pw at bcrypt.MinCost (fixture speed only).
func bsHashPassword(t *testing.T, pw string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	require.NoError(t, err)
	return string(h)
}

// newBSFixture builds a gateway with the one fixture account and no sessions
// on disk. The bcrypt compare hook is installed for the whole test; call
// f.resetCompares() around the request you are counting.
func newBSFixture(t *testing.T) *bsFixture {
	return newBSFixtureMut(t, nil)
}

// newBSFixtureMut is newBSFixture with a hook into the gateway config before
// the restAPI is built (a CLI token, dev-mode bypass, …).
func newBSFixtureMut(t *testing.T, mutate func(cfg *config.Config)) *bsFixture {
	t.Helper()
	resetAuthLimitersForTest(t)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	f := &bsFixture{t: t, home: t.TempDir(), mutate: mutate}
	bsWriteBaseConfig(t, f.home)
	f.startAPI()
	var compares atomic.Int64
	f.compares = &compares
	restore := config.SetCompareHashAndPasswordForTest(func(hashed, pw []byte) error {
		compares.Add(1)
		return bcrypt.CompareHashAndPassword(hashed, pw)
	})
	t.Cleanup(restore)
	return f
}

// bsUserJSON is the config.json gateway.users entry the fixture writes.
func bsUserJSON(t *testing.T) map[string]any {
	return map[string]any{
		"username":      bsUsername,
		"password_hash": bsHashPassword(t, bsPassword),
		"token_hash":    "",
		"role":          "admin",
	}
}

// bsWriteBaseConfig writes the fixture's config.json (one user, no sessions).
func bsWriteBaseConfig(t *testing.T, home string, users ...map[string]any) {
	t.Helper()
	if len(users) == 0 {
		users = []map[string]any{bsUserJSON(t)}
	}
	list := make([]any, len(users))
	for i, u := range users {
		list[i] = u
	}
	cfg := map[string]any{
		"version":   1,
		"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{},
		"gateway":   map[string]any{"users": list},
	}
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), data, 0o600))
}

// startAPI builds the restAPI, the real route table and the middleware chain.
// Called again by restartAPI — "the gateway restarts" in the spec is a new
// gateway process on the same home folder; in-process that is a fresh restAPI
// (and therefore a fresh session store) reading the same files.
func (f *bsFixture) startAPI() {
	f.t.Helper()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         f.home,
				DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens:    4096,
			},
		},
	}
	// Load the accounts like a gateway boot; otherwise a restarted fixture
	// treats every saved cookie as an unknown account until the next login.
	disk, err := config.LoadConfig(filepath.Join(f.home, "config.json"))
	require.NoError(f.t, err, "the fixture's config.json loads")
	cfg.Gateway.Users = disk.Gateway.Users
	if f.mutate != nil {
		f.mutate(cfg)
	}
	al := mustAgentLoop(f.t, cfg, bus.NewMessageBus(), &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		homePath:      f.home,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(f.home),
		taskStore:     task.New(f.home + "/tasks"),
		auditor:       f.auditLogger,
	}
	f.api = api
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	// Boot registers these outside registerAdditionalEndpoints.
	mux.Handle("/api/v1/config", api.withAuth(withRateLimit(configLimiter, api.HandleConfig)))
	if spa := newSPAHandler(func() []string { return ResolveVideoEmbedHosts(al.GetConfig()) }); spa != nil {
		mux.Handle("/", spa)
	}
	f.mux = mux
	// gateway_boot.go composition, execution order: planted-cookie guard →
	// CSRF → config snapshot → mux. WithDefaultExempts + the active mode's
	// exempt paths, exactly as boot passes them.
	chain := api.plantedCookieGuard()(api.configSnapshotMiddleware(
		middleware.CSRFMiddleware(
			middleware.WithDefaultExempts(),
			middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		)(mux),
	))
	f.chain = chain
	if f.srv != nil {
		// A live server is already running: re-point its handler at the new
		// chain so a "restart" is observable through the same URL.
		f.srv.Config.Handler = chain
	}
}

// restartAPI models a gateway restart: a fresh restAPI and session store on
// the same home folder. File state survives; in-memory state does not.
func (f *bsFixture) restartAPI() {
	f.t.Helper()
	f.startAPI()
}

// serve starts the live server once and returns its base URL. Used by the
// socket rows and any row that needs a real network peer.
func (f *bsFixture) serve() string {
	f.t.Helper()
	if f.srv == nil {
		f.srv = httptest.NewServer(f.chain)
		f.srvURL = f.srv.URL
		f.t.Cleanup(f.srv.Close)
	}
	return f.srvURL
}

// resetCompares zeroes the bcrypt compare counter.
func (f *bsFixture) resetCompares() { f.compares.Store(0) }

// comparesSince reports the bcrypt compares since the last resetCompares.
func (f *bsFixture) comparesSince() int64 { return f.compares.Load() }

// ---------------------------------------------------------------------------
// sign-in helpers
// ---------------------------------------------------------------------------

// bsJar is one browser's cookie jar plus the bearer token its login minted.
type bsJar struct {
	Session string // omnipus-session cookie value
	CSRF    string // csrf cookie value (plain HTTP)
	Bearer  string // access_token from the login response
}

// bsSessionID returns the sign-in id inside a `<id>.<secret>` cookie value
// (spec FR-077: 16 base64url characters before the separator). Empty when the
// value has no id prefix — the pre-#1096 single-slot format.
func bsSessionID(cookieValue string) string {
	id, _, ok := strings.Cut(cookieValue, ".")
	if !ok {
		return ""
	}
	return id
}

// cookieHeader renders the jar as a Cookie header (same-origin request).
func (j *bsJar) cookieHeader() string {
	if j == nil {
		return ""
	}
	var b strings.Builder
	if j.Session != "" {
		b.WriteString(bsSessionCookie + "=" + j.Session)
	}
	if j.CSRF != "" {
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		b.WriteString(bsHTTPCSRFCookie + "=" + j.CSRF)
	}
	return b.String()
}

// csrfHeader renders the double-submit header value for this jar.
func (j *bsJar) csrfHeader() string {
	if j == nil {
		return ""
	}
	return j.CSRF
}

// login signs a browser in through the real POST /auth/login route with the
// given User-Agent. Fails the test when the login itself fails.
func (f *bsFixture) login(userAgent string) *bsJar {
	f.t.Helper()
	rec := f.tryLogin(bsUsername, bsPassword, userAgent)
	require.Equal(f.t, http.StatusOK, rec.Code, "fixture login failed: %s", rec.Body.String())
	var body struct {
		Token    string `json:"token"`
		Username string `json:"username"`
	}
	require.NoError(f.t, json.Unmarshal(rec.Body.Bytes(), &body))
	jar := &bsJar{Bearer: body.Token}
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case bsSessionCookie:
			jar.Session = c.Value
		case bsHTTPCSRFCookie, "__Host-csrf":
			jar.CSRF = c.Value
		}
	}
	require.NotEmpty(f.t, jar.Session, "login must set the session cookie")
	return jar
}

// tryLogin posts one login attempt and returns the raw recorder (used by the
// limiter row for wrong-password attempts, which must not fail the test).
func (f *bsFixture) tryLogin(username, password, userAgent string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)))
	req.Header.Set("Content-Type", "application/json")
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	rec := httptest.NewRecorder()
	f.chain.ServeHTTP(rec, req)
	return rec
}

// ---------------------------------------------------------------------------
// request helpers
// ---------------------------------------------------------------------------

// do runs one request through the full chain. jar may be nil (anonymous).
// Extra headers go through hdr; CSRFHeader adds the jar's X-Csrf-Token.
func (f *bsFixture) do(method, path string, jar *bsJar, body string, hdr map[string]string, withCSRF bool) *httptest.ResponseRecorder {
	f.t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c := jar.cookieHeader(); c != "" {
		req.Header.Set("Cookie", c)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if withCSRF {
		req.Header.Set(middleware.CSRFHeaderName, jar.csrfHeader())
	}
	rec := httptest.NewRecorder()
	f.chain.ServeHTTP(rec, req)
	return rec
}

// bearerHeader is the Authorization header value for a bearer-token request.
func bearerHeader(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// decodeJSON decodes a 200-style JSON body into m. Fails the test otherwise.
func bsDecodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, "expected a JSON 200, got %d: %s", rec.Code, rec.Body.String())
	var m map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m), "body must be JSON: %s", rec.Body.String())
	return m
}

// ---------------------------------------------------------------------------
// error-body oracle (spec C-1 "Fixed error bodies" — exact)
// ---------------------------------------------------------------------------

// bsAssertError asserts one fixed error body, whole: status, the exact `error`
// text and the exact `code`. when count is non-nil the details.count is
// asserted to equal *count and no other details key may exist.
func bsAssertError(t *testing.T, rec *httptest.ResponseRecorder, status int, errText, code string, count *int) {
	t.Helper()
	require.Equal(t, status, rec.Code, "body: %s", rec.Body.String())
	var m map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m), "error body must be JSON: %s", rec.Body.String())
	require.Equal(t, errText, m["error"], "exact error text (spec C-1 fixed body)")
	require.Equal(t, code, m["code"], "exact error code (spec C-1 fixed body)")
	if count != nil {
		details, ok := m["details"].(map[string]any)
		require.True(t, ok, "details must be an object holding count: %v", m["details"])
		got, isFloat := details["count"].(float64)
		require.True(t, isFloat, "details.count must be a number: %v", details)
		require.Equal(t, float64(*count), got, "details.count (spec C-1)")
		require.Len(t, details, 1, "details must hold only count")
	} else {
		_, hasDetails := m["details"]
		require.False(t, hasDetails, "this fixed body carries no details: %v", m)
	}
}

// ---------------------------------------------------------------------------
// file helpers (C-1 Storage: $OMNIPUS_HOME/browser_sessions.json)
// ---------------------------------------------------------------------------

// bsSessionsPath is the sign-in file's path under home.
func bsSessionsPath(home string) string {
	return filepath.Join(home, "browser_sessions.json")
}

// bsSessionsDiskJSON reads browser_sessions.json and returns its decoded
// shape. Fails the test when the file is missing or is not valid JSON.
func bsSessionsDiskJSON(t *testing.T, home string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(bsSessionsPath(home))
	require.NoError(t, err, "browser_sessions.json must exist")
	var m map[string]any
	require.NoError(t, json.Unmarshal(data, &m), "browser_sessions.json must be valid JSON: %s", string(data))
	return m
}

// bsSessionFileMode asserts the file is mode 0600 (spec C-1 Storage).
func bsSessionFileMode(t *testing.T, home string) {
	t.Helper()
	info, err := os.Stat(bsSessionsPath(home))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm(),
		"browser_sessions.json must be mode 0600 (spec C-1 Storage), got %v", info.Mode().Perm())
}

// bsSessionToken mints a fresh 43-character secret the way
// middleware.MintSessionToken does (32 random bytes, base64 RawURL) so crafted
// legacy cookies are indistinguishable in shape from real ones.
func bsSessionToken(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 32)
	_, err := rand.Read(buf)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(buf)
}

// bsSessionEntry is one entry of a hand-crafted browser_sessions.json, with
// exactly the file properties C-1 Storage lists (five required, legacy
// optional).
type bsSessionEntry struct {
	ID         string
	Hash       string // bcrypt over the secret part only
	IssuedAt   time.Time
	Label      string
	DeviceKind string
	Legacy     bool
}

// bsWriteSessionsFile writes browser_sessions.json with the given entries in
// the C-1 Storage file shape. Tests craft this file to pin how the store reads
// it; the hash is used exactly as given.
func bsWriteSessionsFile(t *testing.T, home string, entries []bsSessionEntry) {
	t.Helper()
	list := make([]any, len(entries))
	for i, e := range entries {
		m := map[string]any{
			"id":          e.ID,
			"hash":        e.Hash,
			"issued_at":   middleware.FormatSessionIssuedAt(e.IssuedAt),
			"label":       e.Label,
			"device_kind": e.DeviceKind,
		}
		if e.Legacy {
			m["legacy"] = true
		}
		list[i] = m
	}
	data, err := json.Marshal(map[string]any{
		"version": 1,
		"users":   map[string]any{bsUsername: list},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(bsSessionsPath(home), data, 0o600))
}

// bsConfigDiskRaw reads config.json raw bytes (byte-for-byte comparisons).
func bsConfigDiskRaw(t *testing.T, home string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "config.json"))
	require.NoError(t, err)
	return data
}

// ---------------------------------------------------------------------------
// spec oracles that several files share
// ---------------------------------------------------------------------------

const (
	// spec C-1 "Fixed error bodies" (checkpoint-1 revision: no pending-removal
	// code — a failed save answers an UNCODED plain 500).
	bsErrNotFoundText = "no signed-in browser with this id"
	bsErrNotFoundCode = "browser_session_not_found"
	bsErrCurrentText  = "this is the browser you are using; use sign out instead"
	bsErrCurrentCode  = "browser_session_is_current"
	bsErrRequiredText = "only a signed-in browser can sign out other browsers"
	bsErrRequiredCode = "browser_session_required"

	// Checkpoint 1: the failed-save answer's exact body (uncoded jsonErr).
	bsErrNotSavedText = "Signed out, but the change could not be saved"

	// spec FR-080 / middleware: the person gate.
	bsErrPersonCode = "person_session_required"
)

// bsAssertUncodedError asserts an uncoded plain error body: the given status,
// exactly {"error": ...}, no code and no details key.
func bsAssertUncodedError(t *testing.T, rec *httptest.ResponseRecorder, status int, errText string) {
	t.Helper()
	require.Equal(t, status, rec.Code, "body: %s", rec.Body.String())
	var m map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m), "error body must be JSON: %s", rec.Body.String())
	require.Equal(t, errText, m["error"], "exact error text (checkpoint 1)")
	_, hasCode := m["code"]
	require.False(t, hasCode, "the failed-save 500 is uncoded (checkpoint 1): %v", m)
	_, hasDetails := m["details"]
	require.False(t, hasDetails, "the failed-save 500 carries no details: %v", m)
	require.Len(t, m, 1, "the failed-save body is exactly {error}")
}

// route paths (contract /auth/browser-sessions… under the gateway's /api/v1).
const (
	bsListPath      = "/api/v1/auth/browser-sessions"
	bsEndPathPrefix = "/api/v1/auth/browser-sessions/"
	bsOthersPath    = "/api/v1/auth/browser-sessions/sign-out-others"
)

// bsEndPath renders the DELETE path for one id.
func bsEndPath(id string) string { return bsEndPathPrefix + id }

// bsValidatePath is an existing mandatory-auth route used as the
// "authenticated request" probe in the set-level rows.
const bsValidatePath = "/api/v1/auth/validate"

// bsRequireAuthed asserts a probe request is authenticated (HTTP 200).
func bsRequireAuthed(t *testing.T, rec *httptest.ResponseRecorder, what string, args ...any) {
	t.Helper()
	require.Equalf(t, http.StatusOK, rec.Code, "%s must be signed in (got %d: %s)", fmt.Sprintf(what, args...), rec.Code, rec.Body.String())
}

// bsRequireRefused asserts a probe request is refused 401.
func bsRequireRefused(t *testing.T, rec *httptest.ResponseRecorder, what string, args ...any) {
	t.Helper()
	require.Equalf(t, http.StatusUnauthorized, rec.Code, "%s must be refused after the sign-in ended (got %d: %s)", fmt.Sprintf(what, args...), rec.Code, rec.Body.String())
}
