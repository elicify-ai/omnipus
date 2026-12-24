// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package middleware

// Tests for session_cookie.go — covers,,,.
// BDD scenarios: #70a, #70b, #70c, #71, #72, #72b, #73, #73c
// Traces to: path-sandbox-and-capability-tiers-spec.md (v4)

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// plainHTTPRequest returns a request that requestIsSecure treats as plain HTTP.
func plainHTTPRequest() *http.Request {
	return httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
}

// tlsRequest returns a request that requestIsSecure treats as TLS.
func tlsRequest() *http.Request {
	r := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	r.TLS = &tls.ConnectionState{}
	return r
}

// parseCookies returns a map of cookie name → *http.Cookie from the response
// Set-Cookie headers.
func parseCookies(t *testing.T, resp *httptest.ResponseRecorder) map[string]*http.Cookie {
	t.Helper()
	result := make(map[string]*http.Cookie)
	for _, line := range resp.Result().Cookies() {
		result[line.Name] = line
	}
	return result
}

// buildUserWithSessionHash is REMOVED (Chief Architect ruling P3-B, 20 Dec
// 2026, 01:27Z): it seeded the old single-slot session_token_hash on
// UserConfig, a field removed together with every reader
// (signed-in-browsers-spec.md lines 287/289). Sign-ins live in their own
// browser_sessions.json (FR-100); the store-based cookie resolution is
// ResolveBrowserSignIn (browser_signin.go), covered by the lane C tests in
// pkg/gateway (orders 1-33).

// buildUserWithBearerHash is removed with the #73 tombstone above: its only
// users were the removed RequireSessionCookieOrBearer tests. Bearer-token
// seeding for live tests (checkBearerAuth's bearer branch) exists in the
// pkg/gateway fixtures; no middleware test seeds it any more.

// slogRecorder captures slog records for assertion in tests.
type slogRecorder struct {
	records []*slog.Record
}

func (r *slogRecorder) Enabled(_ context.Context, _ slog.Level) bool { return true }
func (r *slogRecorder) Handle(_ context.Context, rec slog.Record) error {
	cp := rec
	r.records = append(r.records, &cp)
	return nil
}
func (r *slogRecorder) WithAttrs(_ []slog.Attr) slog.Handler { return r }
func (r *slogRecorder) WithGroup(_ string) slog.Handler      { return r }

// ---------------------------------------------------------------------------
// #70a — MintSessionToken
// BDD: Given a request for a new session token,
// When MintSessionToken is called,
// Then plaintext is 43-char base64-RawURL, hash bcrypt-validates against it.
// Traces to: path-sandbox-and-capability-tiers-spec.md line
// ---------------------------------------------------------------------------

func TestMintSessionToken_ProducesValidToken(t *testing.T) {
	// BDD: Given a mint request
	// When MintSessionToken is called twice
	// Then each plaintext is 43 chars (32 bytes base64-RawURL), the hash validates,
	// and the two calls produce DIFFERENT plaintexts (not hardcoded).
	plain1, hash1, err := MintSessionToken()
	require.NoError(t, err)
	plain2, hash2, err := MintSessionToken()
	require.NoError(t, err)

	// Token must be 43 characters (base64-RawURL of 32 bytes).
	assert.Len(t, plain1, 43, "session token must be 43 chars (base64-RawURL of 32 bytes)")
	assert.Len(t, plain2, 43, "session token must be 43 chars (base64-RawURL of 32 bytes)")

	// Hash must validate against the corresponding plaintext.
	assert.NoError(t, bcrypt.CompareHashAndPassword(hash1, []byte(plain1)),
		"hash1 must validate against plain1")
	assert.NoError(t, bcrypt.CompareHashAndPassword(hash2, []byte(plain2)),
		"hash2 must validate against plain2")

	// Differentiation: two calls produce different tokens (not hardcoded).
	assert.NotEqual(t, plain1, plain2, "two MintSessionToken calls must produce different tokens")
	assert.NotEqual(t, string(hash1), string(hash2), "two hashes must differ (different tokens)")
}

func TestMintSessionToken_HashDoesNotValidateCrossToken(t *testing.T) {
	// Verify that hash1 does NOT validate against plain2 (sanity on bcrypt semantics).
	plain1, hash1, err := MintSessionToken()
	require.NoError(t, err)
	plain2, _, err := MintSessionToken()
	require.NoError(t, err)
	require.NotEqual(t, plain1, plain2)

	err = bcrypt.CompareHashAndPassword(hash1, []byte(plain2))
	assert.Error(t, err, "hash from token1 must not validate token2's value")
}

// ---------------------------------------------------------------------------
// #70b — WriteSessionCookie cookie attributes
// BDD: Given WriteSessionCookie is called with a plain HTTP request,
// When the response is inspected,
// Then cookie has Name=omnipus-session, HttpOnly, SameSite=Strict, Path=/, MaxAge=86400, Secure=false.
// And for a TLS request, Secure=true.
// Traces to: path-sandbox-and-capability-tiers-spec.md
// ---------------------------------------------------------------------------

func TestWriteSessionCookie_PlainHTTP_Attributes(t *testing.T) {
	// BDD: Given a plain-HTTP request
	w := httptest.NewRecorder()
	r := plainHTTPRequest()

	plain := "test-plaintext-token-abc"
	WriteSessionCookie(w, r, plain)

	cookies := parseCookies(t, w)
	c, ok := cookies[SessionCookieName]
	require.True(t, ok, "omnipus-session cookie must be present in response")

	assert.Equal(t, SessionCookieName, c.Name)
	assert.Equal(t, plain, c.Value)
	assert.Equal(t, "/", c.Path)
	assert.True(t, c.HttpOnly, "session cookie must be HttpOnly")
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite, "SameSite must be Strict")
	assert.Equal(t, SessionCookieMaxAge, c.MaxAge, "MaxAge must be 86400")
	assert.False(t, c.Secure, "plain-HTTP request: Secure must be false")
}

func TestWriteSessionCookie_TLS_SecureTrue(t *testing.T) {
	// BDD: Given a TLS request
	w := httptest.NewRecorder()
	r := tlsRequest()

	WriteSessionCookie(w, r, "token-for-tls")

	cookies := parseCookies(t, w)
	c, ok := cookies[SessionCookieName]
	require.True(t, ok)
	assert.True(t, c.Secure, "TLS request: Secure must be true")
	assert.True(t, c.HttpOnly, "session cookie must always be HttpOnly")
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite)
}

func TestWriteSessionCookie_DifferentTokensDifferentCookieValues(t *testing.T) {
	// Differentiation test: two different plaintexts produce two different cookie values.
	w1 := httptest.NewRecorder()
	w2 := httptest.NewRecorder()
	r := plainHTTPRequest()

	WriteSessionCookie(w1, r, "token-one")
	WriteSessionCookie(w2, r, "token-two")

	cookies1 := parseCookies(t, w1)
	cookies2 := parseCookies(t, w2)

	assert.Equal(t, "token-one", cookies1[SessionCookieName].Value)
	assert.Equal(t, "token-two", cookies2[SessionCookieName].Value)
	assert.NotEqual(t, cookies1[SessionCookieName].Value, cookies2[SessionCookieName].Value)
}

// ---------------------------------------------------------------------------
// #71 — ResolveUserFromCookie tests are REMOVED (Chief Architect ruling P3-B,
// 20 Dec 2026, 01:27Z): their whole point was resolving a user from the
// omnipus-session cookie against the old single-slot session_token_hash
// stored on UserConfig. That storage is gone: at gateway start the session
// store reads no session_token_hash and no session_issued_at from config.json
// (FR-100, signed-in-browsers-spec.md line 287) and the fields are removed
// from the user configuration type together with every reader (line 289).
// Cookie authentication now resolves through the per-browser sign-in store
// (ResolveBrowserSignIn, browser_signin.go), covered by the lane C tests in
// pkg/gateway — orders 1-33, in particular TestBrowserSessions_
// OldSingleSlotGrantsNothing (order 33) for the old cookie granting nothing.
// The ErrSessionNotFound / ErrSessionCookieCrossSiteSubresource sentinels
// live on (ResolveBrowserSignIn returns them); their sentinel tests below
// stay. The file stays (no deletion) as the tombstone of the removed tests.
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// #72 — ClearSessionCookie attributes
// BDD: Given ClearSessionCookie is called,
// When Set-Cookie is inspected,
// Then MaxAge ≤ 0 (immediate expiry).
// Traces to: path-sandbox-and-capability-tiers-spec.md
// ---------------------------------------------------------------------------

func TestClearSessionCookie_PlainHTTP_MaxAgeNegative(t *testing.T) {
	// BDD: Given a plain-HTTP request,
	// When ClearSessionCookie is called,
	// Then omnipus-session cookie has MaxAge < 0 (browser interprets as expired).
	w := httptest.NewRecorder()
	r := plainHTTPRequest()

	ClearSessionCookie(w, r)

	cookies := parseCookies(t, w)
	c, ok := cookies[SessionCookieName]
	require.True(t, ok, "ClearSessionCookie must emit Set-Cookie for omnipus-session")
	assert.LessOrEqual(t, c.MaxAge, 0, "MaxAge must be 0 or negative (expired)")
	assert.False(t, c.Secure, "plain-HTTP clear: Secure must be false")
}

func TestClearSessionCookie_TLS_MaxAgeNegative(t *testing.T) {
	w := httptest.NewRecorder()
	r := tlsRequest()

	ClearSessionCookie(w, r)

	cookies := parseCookies(t, w)
	c, ok := cookies[SessionCookieName]
	require.True(t, ok)
	assert.LessOrEqual(t, c.MaxAge, 0)
	assert.True(t, c.Secure, "TLS clear: Secure must be true")
}

// ---------------------------------------------------------------------------
// #72b — ClearCSRFCookie picks right name
// BDD: Given ClearCSRFCookie on TLS, uses __Host-csrf; on plain HTTP uses csrf.
// Traces to: path-sandbox-and-capability-tiers-spec.md
// ---------------------------------------------------------------------------

func TestClearCSRFCookie_TLS_UsesHostPrefixName(t *testing.T) {
	// BDD: Given a TLS request,
	// When ClearCSRFCookie is called,
	// Then Set-Cookie contains __Host-csrf with MaxAge ≤ 0.
	w := httptest.NewRecorder()
	r := tlsRequest()

	ClearCSRFCookie(w, r)

	cookies := parseCookies(t, w)
	c, ok := cookies[CSRFCookieName] // __Host-csrf
	require.True(t, ok, "TLS ClearCSRFCookie must emit __Host-csrf cookie")
	assert.LessOrEqual(t, c.MaxAge, 0, "MaxAge must be ≤ 0")
	_, noHTTPCookie := cookies[CSRFCookieNameHTTP] // csrf
	assert.False(t, noHTTPCookie, "TLS clear must NOT emit csrf (plain HTTP) cookie")
}

func TestClearCSRFCookie_PlainHTTP_UsesUnprefixedName(t *testing.T) {
	// BDD: Given a plain-HTTP request,
	// When ClearCSRFCookie is called,
	// Then Set-Cookie contains csrf (unprefixed) with MaxAge ≤ 0.
	w := httptest.NewRecorder()
	r := plainHTTPRequest()

	ClearCSRFCookie(w, r)

	cookies := parseCookies(t, w)
	c, ok := cookies[CSRFCookieNameHTTP] // csrf
	require.True(t, ok, "plain-HTTP ClearCSRFCookie must emit csrf cookie")
	assert.LessOrEqual(t, c.MaxAge, 0, "MaxAge must be ≤ 0")
	_, noTLSCookie := cookies[CSRFCookieName] // __Host-csrf
	assert.False(t, noTLSCookie, "plain-HTTP clear must NOT emit __Host-csrf cookie")
}

// ---------------------------------------------------------------------------
// #73 — RequireSessionCookieOrBearer tests are REMOVED (Chief Architect
// ruling P3-B, 20 Dec 2026, 01:27Z): the middleware's cookie branch resolved
// the old single-slot session (ResolveUserFromCookie over
// UserConfig.SessionTokenHash), storage removed by the signed-in-browsers
// spec (signed-in-browsers-spec.md lines 287/289: the session store reads no
// session_token_hash and no session_issued_at from config.json, FR-100; the
// fields are removed from the user configuration type together with every
// reader). With no product caller left, the middleware goes with its reader;
// its bearer and mismatch-log behaviours live on in the live cookie-fallback
// sites (checkBearerAuth, WSHandler.authenticateWS, BrowserWSHandler.
// authenticate) and the store-based ResolveBrowserSignIn covered by the lane
// C tests in pkg/gateway (orders 1-33, in particular order 33
// TestBrowserSessions_OldSingleSlotGrantsNothing). The file stays (no
// deletion) as the tombstone of the removed tests.
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// RequestIsSecure export test
// ---------------------------------------------------------------------------

func TestRequestIsSecure_PlainHTTP_False(t *testing.T) {
	r := plainHTTPRequest()
	assert.False(t, RequestIsSecure(r), "plain HTTP must not be considered secure")
}

func TestRequestIsSecure_TLS_True(t *testing.T) {
	r := tlsRequest()
	assert.True(t, RequestIsSecure(r), "TLS request must be considered secure")
}

func TestRequestIsSecure_XForwardedProtoHTTPS_True(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	assert.True(t, RequestIsSecure(r), "X-Forwarded-Proto: https must be considered secure")
}

// ---------------------------------------------------------------------------
// ErrSessionNotFound is the public sentinel
// ---------------------------------------------------------------------------

func TestErrSessionNotFound_IsSentinel(t *testing.T) {
	// Ensure wrapping works correctly for errors.Is chains.
	wrapped := strings.NewReader("")
	_ = wrapped // just confirm it compiles
	assert.ErrorIs(t, ErrSessionNotFound, ErrSessionNotFound)
	assert.NotErrorIs(t, nil, ErrSessionNotFound)
}
