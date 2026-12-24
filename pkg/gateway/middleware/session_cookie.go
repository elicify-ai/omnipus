// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package middleware

// Session-cookie infrastructure for the SPA's auth surface (path-sandbox-and-
// capability-tiers spec, /..).
//
// Threat model and contract:
//
// 1. The cookie carries the PLAINTEXT browser sign-in value <id>.<secret>.
// The server never keeps the secret at rest: browser_sessions.json holds a
// bcrypt hash of it per sign-in (#1096, signed-in-browsers spec C-1), and
// ResolveBrowserSignIn (browser_signin.go) does the one comparison.
//
// 2. Cookie attributes:
// - Name: omnipus-session (un-prefixed; we cannot use __Host- because the
// __Host- prefix forces Secure=true which the browser drops on plain
// HTTP, breaking dev). Same trade-off as the CSRF fallback in csrf.go.
// - Secure: requestIsSecure(r) — set when the request reached us via TLS
// (r.TLS != nil) or X-Forwarded-Proto: https. — same posture as
// IssueCSRFCookie so plain-HTTP dev still works.
// - HttpOnly: true. Differs from __Host-csrf (which is HttpOnly: false so
// the SPA can read it for the double-submit echo). The session cookie
// must NOT be readable from JavaScript — that's its whole point.
// - SameSite: Strict. Blocks cross-origin sends. Note: SameSite=Strict
// does NOT protect against same-site (subdomain) attacks; documented
// as the deployment assumption in spec §"Subdomain isolation".
// - Path: /. The session is gateway-wide.
// - Max-Age: 86400 (24 h, ). Browsers retain across tab close and
// restart within that window.
//
// 3. Auth resolution lives in pkg/gateway (checkBearerAuth, withOptionalAuth
// and the WebSocket handlers), which call ResolveBrowserSignIn for the
// cookie and the bearer lookup for the Authorization header.
//
// 4. Logout: the caller (HandleLogout) ends this browser's sign-in and
// revokes the presented bearer token; this file supplies ClearSessionCookie
// + ClearCSRFCookie so the response also revokes both browser-side cookies.
//
// 5. The middleware NEVER allows a request through when neither auth source
// is present. Fail-closed semantics, same as withAuth.

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// SessionCookieName is the name of the HttpOnly auth cookie issued at login.
//
// Un-prefixed (no __Host-) so it survives plain-HTTP deployments — same trade-
// off the CSRF fallback makes (CSRFCookieNameHTTP). The cookie's protections
// come from SameSite=Strict + HttpOnly + Path=/, not the cookie-prefix layer.
const SessionCookieName = "omnipus-session"

// SessionCookieMaxAge is the cookie lifetime in seconds (24 h).
// Browsers persist the cookie across tab/window close within this window.
const SessionCookieMaxAge = 86400

// sessionTokenBytes is the entropy of a fresh session token (256 bits) before
// base64 encoding. Matches generateUserToken's payload size in rest_auth.go.
const sessionTokenBytes = 32

// ErrSessionNotFound is returned by ResolveBrowserSignIn when the cookie is
// missing or names no live browser sign-in. Callers MUST treat this as a 401
// condition.
//
// This is package-local — distinct from pkg/tools.ErrSessionNotFound (which
// covers shell sessions, an unrelated concept). No import collision because
// the two packages never import each other.
var ErrSessionNotFound = errors.New("session not found")

// RequestIsSecure reports whether the request reached the gateway over TLS,
// either directly (r.TLS != nil) or via an ingress that forwards
// X-Forwarded-Proto: https.
//
// Exported so HandleLogin in pkg/gateway can match the CSRF cookie's
// Secure-flag posture exactly. Internally the same check drives
// IssueCSRFCookie's pick of __Host-csrf vs csrf.
func RequestIsSecure(r *http.Request) bool {
	return requestIsSecure(r)
}

// generateSessionToken creates a fresh 32-byte cryptographically-random
// session token, base64-RawURL encoded. Same payload size as the bearer-token
// generator in pkg/gateway/rest_auth.go:655 (generateUserToken). Encoded
// length is 43 ASCII characters.
//
// The token is the PLAINTEXT cookie value the server sends to the client.
// The server stores bcrypt(token) at rest; the client carries the plaintext.
// This is the same pattern as the bearer token (rest_auth.go:243).
func generateSessionToken() (string, error) {
	buf := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("session: rand.Read: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// MintSessionToken creates a fresh 32-byte cryptographically-random session
// token and its bcrypt hash. Returns (plaintext, hash, error).
//
// The returned plaintext is what goes into the cookie value; the hash is what
// the caller persists to disk (browser_sessions.json). Separating minting
// from I/O lets callers batch the hash write with other disk operations in a
// single safeUpdateConfigJSON call.
func MintSessionToken() (string, []byte, error) {
	token, err := generateSessionToken()
	if err != nil {
		return "", nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(token), bcrypt.DefaultCost)
	if err != nil {
		return "", nil, fmt.Errorf("session: bcrypt: %w", err)
	}
	return token, hash, nil
}

// WriteSessionCookie writes the omnipus-session cookie to w carrying the
// given plaintext token. This is header-only (no disk I/O) and cannot fail.
// Callers MUST persist the corresponding bcrypt hash to disk BEFORE calling
// this function so the cookie is valid on the next request.
func WriteSessionCookie(w http.ResponseWriter, r *http.Request, plaintext string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    plaintext,
		Path:     "/",
		HttpOnly: true,
		Secure:   requestIsSecure(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   SessionCookieMaxAge,
	})
}

// ErrSessionCookieCrossSiteSubresource is returned by ResolveBrowserSignIn
// when the request carries a session cookie but is a cross-site subresource
// request (see IsCrossSiteSubresourceRequest). The cookie is not evaluated at
// all — it may be perfectly valid.
//
// It WRAPS ErrSessionNotFound, so every existing caller's "no usable cookie"
// handling applies unchanged: withAuth answers 401, optional auth proceeds
// anonymously, and the WebSocket handlers fall back to frame auth.
var ErrSessionCookieCrossSiteSubresource = fmt.Errorf(
	"%w: session cookie ignored on a cross-site subresource request", ErrSessionNotFound)

// crossSiteSubresourceDests are the Sec-Fetch-Dest values on which a
// cross-site request's session cookie is ignored: the subresource
// destinations, plus the two nested-navigation ones (iframe, frame).
//
// Deliberately ABSENT: "document" (a top-level navigation, including a login or
// a link from elsewhere), "empty" (fetch and XHR — the SPA's own calls are
// same-origin, and a previewed page's are blocked by connect-src 'none'),
// "websocket", and the worker destinations. Nothing in this list is a flow the
// product relies on cross-site: see IsCrossSiteSubresourceRequest.
var crossSiteSubresourceDests = map[string]struct{}{
	"image": {}, "style": {}, "script": {}, "font": {},
	"audio": {}, "video": {}, "track": {}, "object": {}, "embed": {},
	"iframe": {}, "frame": {},
}

// IsCrossSiteSubresourceRequest reports whether the browser labelled r as a
// cross-site subresource (or nested-frame) request: Sec-Fetch-Site: cross-site
// and a Sec-Fetch-Dest in crossSiteSubresourceDests. Header values are compared
// case-insensitively after trimming, because a proxy or client may not keep the
// browser's lower-case tokens.
//
// THREAT (ADR-067 D15.8, FIX4 preview-cookie-residual, 2026-09-14). WebKit
// attaches the SameSite=Strict session cookie to a FRAMED preview's subresource
// requests while itself labelling them Sec-Fetch-Site: cross-site — measured in
// every framed shape, the product's included. SameSite cannot stop it, because
// site-for-cookies is computed from the top-level page, and that page is
// Omnipus. So an untrusted HTML preview could make logged-in GET requests. The
// preview isolation policy (pkg/gateway/library_isolation_policy.go) now keeps
// a preview off the API whenever the gateway knows its origin; this check is
// the defence in depth for the one configuration the policy cannot confine —
// the 'self' fallback on a wildcard bind with no gateway.public_url — and for
// any future sandboxed document.
//
// WHY IT BREAKS NOTHING LEGITIMATE. Chromium and Firefox never send a
// SameSite=Strict cookie on a cross-site request, so no working flow can depend
// on one arriving. The SPA's own subresources are same-origin (measured:
// Sec-Fetch-Site: same-origin on all three engines); the Library preview frame
// is a same-origin iframe; provider sign-in is a device-code flow and the SPA's
// window.open calls are top-level documents. A request with no Fetch Metadata —
// a CLI, an older browser, a stripping proxy — is not matched. Bearer tokens are
// not affected at all: this governs the cookie only.
//
// NOT A BOUNDARY BY ITSELF. A browser without Fetch Metadata support sends no
// Sec-Fetch-Site, and then nothing here applies; SameSite=Strict and the
// preview isolation policy are what stand in that case.
func IsCrossSiteSubresourceRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return false
	}
	_, subresource := crossSiteSubresourceDests[strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")))]
	return subresource
}

// ClearSessionCookie writes a Set-Cookie header that revokes the session
// cookie (Max-Age=0). Defense-in-depth: the server-side hash is also cleared
// by HandleLogout so even a stale cookie value will fail to authenticate.
//
// Mirrors the Secure-flag posture of WriteSessionCookie — the browser
// matches Secure=true cookies only against TLS origins, so the deletion
// must use the same flag the issuance did.
func ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   requestIsSecure(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1, // -1 → Max-Age=0 in the wire encoding (immediate expiry)
	})
}

// ClearCSRFCookie writes a Set-Cookie header that revokes the CSRF cookie
// (per — defense-in-depth on logout). Picks the cookie name
// based on requestIsSecure so it matches whichever flavor IssueCSRFCookie
// originally wrote (__Host-csrf on TLS, csrf on plain HTTP).
//
// HttpOnly stays false (matching IssueCSRFCookie) so the browser treats the
// deletion as the same cookie it stored. The browser's deletion semantics
// require an exact attribute match on Name + Path + Domain.
func ClearCSRFCookie(w http.ResponseWriter, r *http.Request) {
	if requestIsSecure(r) {
		http.SetCookie(w, &http.Cookie{
			Name:     CSRFCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: false,
			Secure:   true,
			SameSite: http.SameSiteStrictMode,
			MaxAge:   -1,
		})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieNameHTTP,
		Value:    "",
		Path:     "/",
		HttpOnly: false,
		Secure:   false,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// resolveAuthMismatchLogger picks the slog log function matching the
// configured AuthMismatchLogLevel. Default "warn"; allowed "debug", "info",
// "warn". Unknown values fall back to warn (fail-loud — operators see the
// collision rather than missing it).
func resolveAuthMismatchLogger(level string) func(msg string, args ...any) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.Debug
	case "info":
		return slog.Info
	case "warn", "":
		return slog.Warn
	default:
		// Unrecognized — log at warn (the default). Boot-time validator
		// in pkg/config also rejects unknown values, so this branch is
		// defense-in-depth for races or legacy configs.
		return slog.Warn
	}
}

// hasOmnipusSessionCookie reports whether the request carries the
// omnipus-session cookie (regardless of its value's validity). Used by
// LogInvalidSessionCookiePresent to distinguish "no cookie sent at all"
// from "cookie sent but named no live sign-in" (replay attack detection
// signal). r.Cookie returns http.ErrNoCookie when the named
// cookie is absent; any other return path means a cookie WAS present.
//
// Unexported alias kept for this package's own call sites; HasSessionCookie
// is the identical exported twin (see its doc for why it exists).
func hasOmnipusSessionCookie(r *http.Request) bool {
	return HasSessionCookie(r)
}

// HasSessionCookie reports whether the request carries the omnipus-session
// cookie AT ALL, regardless of whether its value matches any account. It is
// a pure predicate on the request — never an auth decision.
//
// Exported for the WebSocket auth path (gateway.WSHandler.authenticateWS and
// gateway.BrowserWSHandler.authenticate), which must tell three genuinely
// different failure states apart and report the right one to the operator
// and the SPA:
//
//	cookie present + ResolveBrowserSignIn failed  → stale/expired session
//	cookie absent, accounts configured            → never signed in
//	cookie absent, nothing configured             → setup incomplete
//
// Before this existed, all three collapsed into one silent 10-second read
// timeout on the WS handshake (see classifyWSAuthRefusal in
// pkg/gateway/websocket.go). The gateway could re-derive this from
// r.Cookie(SessionCookieName) itself, but cookie-presence semantics belong
// with the cookie's other invariants, next to ResolveBrowserSignIn, so the
// two can never disagree about what "present" means.
func HasSessionCookie(r *http.Request) bool {
	if r == nil {
		return false
	}
	_, err := r.Cookie(SessionCookieName)
	return err == nil
}

// LogInvalidSessionCookiePresent logs, at the level configured by
// cfg.Gateway.AuthMismatchLogLevel, when r carried an omnipus-session cookie
// that named no live browser sign-in (SFH-1, preview-on-main-listener pass-2
// fix round).
//
// It lets the three LIVE cookie-fallback sites — gateway.checkBearerAuth
// (auth.go), gateway.WSHandler.authenticateWS (websocket.go), and
// gateway.BrowserWSHandler.authenticate (browser_ws.go) — surface the same
// replay/probe/stale-cookie signal instead of silently falling through to
// their next auth mechanism (bearer/frame/anonymous) with no trace.
//
// Silent (no log line, no side effect at all) when the request carries NO
// omnipus-session cookie whatsoever — that is the routine "not authenticated
// via cookie" case (e.g. a plain CLI/bearer request), not a security signal.
// Only a cookie that was actually SENT but matched nothing is logged.
//
// LOG-ONLY: this function never changes an auth decision and has no return
// value. Callers must still perform their own fail-closed/fallback logic
// exactly as before regardless of whether this logs.
//
// cfg may be nil (defensive — production callers always have a non-nil
// config in hand at this point, but tests may not); a nil cfg logs at the
// resolver's default level ("warn") rather than skipping the log entirely,
// since the cookie-present signal is still worth surfacing even without a
// configured level.
func LogInvalidSessionCookiePresent(r *http.Request, cfg *config.Config) {
	if !hasOmnipusSessionCookie(r) {
		return
	}
	var level string
	if cfg != nil {
		level = cfg.Gateway.AuthMismatchLogLevel
	}
	logFn := resolveAuthMismatchLogger(level)
	if IsCrossSiteSubresourceRequest(r) {
		// A DIFFERENT signal from an invalid cookie, and logged as one. The
		// cookie was never evaluated and may be perfectly valid: what arrived is
		// a browser sending it on a cross-site subresource request — on WebKit, a
		// framed untrusted preview requesting a gateway path (ADR-067 D15.8).
		// Calling that "invalid" would send an operator hunting a replay that is
		// not happening. No path is logged: request paths on this gateway can
		// carry preview and serve tokens.
		logFn("auth: session cookie ignored on a cross-site subresource request",
			"remote_addr", r.RemoteAddr,
			"sec_fetch_dest", strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest"))))
		return
	}
	logFn("auth: cookie present but invalid; falling back to bearer", "remote_addr", r.RemoteAddr)
}

// writeJSONError writes a 4xx/5xx JSON error response in the gateway's
// canonical { "error": "..." } shape. Local mirror of jsonErr in pkg/gateway
// (cannot import that package here without a cycle).
func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": msg}); err != nil {
		slog.Debug("writeJSONError: encode failed", "error", err)
	}
}
