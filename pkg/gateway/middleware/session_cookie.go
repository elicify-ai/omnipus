// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package middleware

// Session-cookie infrastructure for the SPA's auth surface (path-sandbox-and-
// capability-tiers spec, /..).
//
// Threat model and contract:
//
// 1. The cookie carries "<id>.<secret>" (#1096): a non-secret sign-in id
// and the PLAINTEXT secret. The server never keeps the cookie value — only
// the request-scoped value travels through ResolveBrowserSession. The
// disk-persisted artifact is one entry of the sign-in file
// ($OMNIPUS_HOME/browser_sessions.json, owned by BrowserSessions) holding
// bcrypt(secret), up to config.MaxBrowserSessions per account. The id picks
// the one entry to compare, so a request costs one bcrypt comparison.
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
// 3. Auth resolution: RequireSessionCookieOrBearer accepts EITHER
// a valid bearer token OR a valid session cookie. When BOTH are present
// and identify different users, the cookie wins (it's the primary path);
// the mismatch is logged at a configurable level. The default is "warn"
// so collisions are visible to operators; tests assert on the message.
//
// 4. Logout: the caller (HandleLogout) ends this browser's sign-in only
// (BrowserSessions.EndAndSave); this middleware
// supplies ClearSessionCookie + ClearCSRFCookie so the response also
// revokes both browser-side cookies.
//
// 5. The middleware NEVER allows a request through when neither auth source
// is present. Fail-closed semantics, same as withAuth.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/testseam"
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

// ErrSessionNotFound is returned by ResolveUserFromCookie when the cookie is
// missing or its plaintext value does not bcrypt-match any user's stored
// SessionTokenHash. Callers MUST treat this as a 401 condition.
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
// the caller persists to disk (UserConfig.SessionTokenHash). Separating minting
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

// FormatSessionIssuedAt renders a session issue time the way it is stored in
// gateway.users[].session_issued_at: RFC 3339, UTC, whole seconds. Every
// sign-in point that persists a session hash stores this next to it; the
// planted-cookie guard (planted_cookie.go) derives the genuine cookie's
// original expiry from it.
func FormatSessionIssuedAt(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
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

// MintBrowserSession creates a new browser sign-in (#1096 C-1): a fresh id,
// the 43-character secret MintSessionToken makes, bcrypt over the secret
// only, the issue time from the sign-in clock, and the label and device kind
// derived from r's User-Agent (the raw header is not kept). Returns the
// cookie value "<id>.<secret>" and the entry to store. bcrypt runs here, so
// callers mint before taking the config lock.
func MintBrowserSession(r *http.Request) (string, config.BrowserSessionEntry, error) {
	id, err := config.NewBrowserSessionID()
	if err != nil {
		return "", config.BrowserSessionEntry{}, err
	}
	secret, hash, err := MintSessionToken()
	if err != nil {
		return "", config.BrowserSessionEntry{}, err
	}
	ua := ""
	if r != nil {
		ua = r.Header.Get("User-Agent")
	}
	label, kind := config.DescribeUserAgent(ua)
	entry := config.BrowserSessionEntry{
		ID:         id,
		Hash:       config.BcryptHash(hash),
		IssuedAt:   FormatSessionIssuedAt(BrowserSessionNow()),
		Label:      label,
		DeviceKind: kind,
	}
	return config.FormatBrowserSessionCookie(id, secret), entry, nil
}

// IssueSessionCookie signs the named user in on this browser: it mints a new
// sign-in (MintBrowserSession), adds it to the user's set through
// BrowserSessions.Admit (one serialised write of the sign-in file, so
// concurrent sign-ins never push the set past config.MaxBrowserSessions), and
// only then writes the omnipus-session cookie "<id>.<secret>" to w.
//
// On any error (RNG, bcrypt, config write, user not found) it returns the
// error and DOES NOT write the cookie. Callers MUST surface a 500 then.
//
// Returns the cookie value so a caller can re-send the SAME sign-in later
// (the desktop claim step, which adds no entry).
func IssueSessionCookie(
	w http.ResponseWriter,
	r *http.Request,
	username string,
) (string, error) {
	if username == "" {
		return "", fmt.Errorf("session: username is required")
	}

	value, entry, err := MintBrowserSession(r)
	if err != nil {
		return "", err
	}

	// The sign-in joins the set in one serialised write; an eviction it
	// causes takes effect only once that write is saved (FR-078, C-1).
	if err := BrowserSessions.Admit(username, entry); err != nil {
		// The write failed: DO NOT write the cookie. Caller will 500.
		return "", err
	}

	WriteSessionCookie(w, r, value)
	return value, nil
}

// ErrSessionCookieCrossSiteSubresource is returned by ResolveUserFromCookie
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

// ResolveUserFromCookie reads the omnipus-session cookie and returns the
// account of the live browser sign-in it proves (ResolveBrowserSession), or
// ErrSessionNotFound.
//
// A cookie on a cross-site subresource request is not evaluated at all and
// yields ErrSessionCookieCrossSiteSubresource, which wraps ErrSessionNotFound
// (see IsCrossSiteSubresourceRequest for the threat and why nothing legitimate
// depends on it). The check runs before any compare.
func ResolveUserFromCookie(r *http.Request, users []config.UserConfig) (*config.UserConfig, error) {
	m, err := ResolveBrowserSession(r, users)
	if err != nil {
		return nil, err
	}
	return m.User, nil
}

// BrowserSessionMatch is the browser sign-in a request's cookie proved
// (#1096): the account, the sign-in id and its fixed expiry.
type BrowserSessionMatch struct {
	User      *config.UserConfig
	ID        string
	ExpiresAt time.Time
	Legacy    bool
}

// ResolveBrowserSession resolves the omnipus-session cookie to one live
// sign-in of the set (signed-in-browsers spec C-1):
//
//   - a cross-site subresource request is refused before any compare
//     (FR-094), as is a request the planted-cookie guard marked failed;
//   - "<id>.<secret>" costs one bcrypt compare against that id's entry, an
//     unprefixed value one compare against the legacy entry only, anything
//     else none (FR-077);
//   - a sign-in 24 hours old or older is refused whatever the browser sends
//     (FR-079), and so is one ended in this process (C-1 "Ending is
//     ordered"), even if its config write failed.
//
// On success the use is recorded in memory (Q113 B).
func ResolveBrowserSession(r *http.Request, users []config.UserConfig) (*BrowserSessionMatch, error) {
	if r == nil {
		return nil, ErrSessionNotFound
	}
	if CredentialReadFailed(r.Context()) {
		// FR-015 (ADR-094): the planted-cookie detector marked this request's
		// credential read failed — the raw Cookie header carries a duplicated
		// reserved name, so no cookie value on it can be trusted.
		return nil, ErrSessionNotFound
	}
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie == nil || cookie.Value == "" {
		return nil, ErrSessionNotFound
	}
	if IsCrossSiteSubresourceRequest(r) {
		return nil, ErrSessionCookieCrossSiteSubresource
	}
	m := BrowserSessions.matchValue(cookie.Value, users, BrowserSessionNow)
	if m == nil {
		return nil, ErrSessionNotFound
	}
	// No-op outside the s1seams test build: a test may pause here, after
	// authentication and before the last-use store (FR-091, row 5 of the
	// eviction-snapshot scenario).
	testseam.BeforeBrowserSessionTouch(m.ID)
	BrowserSessions.Touch(m.ID, BrowserSessionNow())
	if m.Legacy {
		// FR-076: the migrated entry has no label of its own; derive it from
		// the first request's User-Agent (only the label is kept).
		label, kind := config.DescribeUserAgent(r.Header.Get("User-Agent"))
		BrowserSessions.SetLabel(m.ID, label, kind)
	}
	return m, nil
}

// matchValue verifies one cookie value against the accounts' sign-in sets
// with at most one compare (run outside the store lock), then checks expiry
// (clock read after the compare) and ending. nil when it proves nothing live.
// An account no longer in users never matches.
func (b *BrowserSessionStore) matchValue(value string, users []config.UserConfig, now func() time.Time) *BrowserSessionMatch {
	for _, set := range b.setsFor(users) {
		if config.BrowserSessionCandidates(set.sessions, value) == 0 {
			continue
		}
		idx := config.MatchBrowserSession(set.sessions, value)
		if idx < 0 {
			// The one candidate was compared and failed. FR-077 allows one
			// compare, so no further account is tried.
			return nil
		}
		e := set.sessions[idx]
		exp, ok := e.ExpiresAt()
		if !ok || !now().Before(exp) {
			return nil
		}
		if b.IsEnded(e.ID) {
			return nil
		}
		user := *set.user
		return &BrowserSessionMatch{User: &user, ID: e.ID, ExpiresAt: exp, Legacy: e.Legacy}
	}
	return nil
}

// ClearSessionCookie writes a Set-Cookie header that revokes the session
// cookie (Max-Age=0). Defense-in-depth: the server-side hash is also cleared
// by HandleLogout so even a stale cookie value will fail to authenticate.
//
// Mirrors the Secure-flag posture of IssueSessionCookie — the browser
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
// RequireSessionCookieOrBearer to distinguish "no cookie sent at all"
// from "cookie sent but didn't match any user" ( — replay attack
// detection signal). r.Cookie returns http.ErrNoCookie when the named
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
//	cookie present + ResolveUserFromCookie failed → stale/expired session
//	cookie absent, accounts configured            → never signed in
//	cookie absent, nothing configured             → setup incomplete
//
// Before this existed, all three collapsed into one silent 10-second read
// timeout on the WS handshake (see classifyWSAuthRefusal in
// pkg/gateway/websocket.go). The gateway could re-derive this from
// r.Cookie(SessionCookieName) itself, but cookie-presence semantics belong
// with the cookie's other invariants, next to ResolveUserFromCookie, so the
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
// that did NOT bcrypt-match any configured user (SFH-1, preview-on-main-
// listener pass-2 fix round).
//
// This is the exported, call-site-usable twin of the detection
// RequireSessionCookieOrBearer already performs internally (see its cookie-
// resolution branch below, which now delegates here) — it lets the three
// LIVE cookie-fallback sites that each re-derive their own
// middleware.ResolveUserFromCookie fallback — gateway.checkBearerAuth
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

// resolveBearerUser returns the user matching an Authorization: Bearer
// token, or nil if there is no bearer header or the token doesn't match a
// known user. This is intentionally a parallel implementation of
// pkg/gateway.checkBearerAuth's bearer branch — we cannot import
// pkg/gateway from middleware (cyclic), and the caller-supplied config is
// already in scope.
//
// Only checks the per-user list. Legacy OMNIPUS_BEARER_TOKEN env var is
// out of scope for the cookie-or-bearer middleware: that fallback is for
// API/CLI clients that have NEVER used the SPA, and the env-var path does
// not have a UserConfig to attach to the request context.
func resolveBearerUser(r *http.Request, users []config.UserConfig) *config.UserConfig {
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		return nil
	}
	rawToken := strings.TrimPrefix(auth, prefix)
	if rawToken == "" {
		return nil
	}
	for i := range users {
		user := users[i]
		if user.TokenHash.IsZero() {
			continue
		}
		if user.TokenHash.Verify(rawToken) == nil {
			return &user
		}
	}
	return nil
}

// RequireSessionCookieOrBearer returns a middleware that admits a request
// authenticated by EITHER a valid omnipus-session cookie OR a valid bearer
// token. On success the matching *config.UserConfig is stored on
// the context under ctxkey.UserContextKey{} (matching withAuth's convention).
//
// Resolution rules:
//
// 1. Resolve cookie → cookieUser (may be nil).
// 2. Resolve bearer → bearerUser (may be nil).
// 3. If both are nil → 401.
// 4. If exactly one is non-nil → that user is the principal.
// 5. If both are non-nil and identify the SAME username → that user is the
// principal (no log entry; common case).
// 6. If both are non-nil and identify DIFFERENT users → COOKIE WINS, log at
// cfg.Gateway.AuthMismatchLogLevel ("warn" by default) with the message:
// "auth: cookie+bearer identify different users; cookie wins;
// cookie_user=<a> bearer_user=<b>"
//
// The getCfg argument is a closure rather than a captured pointer because
// the gateway's config pointer is swapped on hot-reload; the closure
// returns the current pointer at request time. Tests pass a function that
// returns a stable test config.
//
// Failure mode: if getCfg returns nil (production never permits this; tests
// might) the middleware returns 500 — fail-closed. We don't fall back to a
// "no users configured" allow path because that would defeat the purpose of
// the middleware.
func RequireSessionCookieOrBearer(getCfg func() *config.Config) func(http.Handler) http.Handler {
	if getCfg == nil {
		// Programmer error — building the middleware without a config
		// accessor is unrecoverable. Panic at construction so it surfaces
		// during boot or test wiring rather than as a 500 in production.
		panic("middleware.RequireSessionCookieOrBearer: getCfg is required")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cfg := getCfg()
			if cfg == nil {
				// No config available — fail-closed.
				writeJSONError(w, http.StatusInternalServerError, "auth: config unavailable")
				return
			}
			users := cfg.Gateway.Users

			cookieUser, cookieErr := ResolveUserFromCookie(r, users)
			// (silent-failure-hunter): distinguish "no cookie / not
			// found" (ErrSessionNotFound — expected, falls through to
			// bearer auth) from unexpected errors (bcrypt internal failure,
			// etc.) AND from "cookie present but didn't match any user"
			// (replay attack / stale cookie campaign). Without this branch,
			// a corrupted cookie or a probe campaign is indistinguishable
			// from "no cookie" — invisible to operators.
			if cookieErr != nil && !errors.Is(cookieErr, ErrSessionNotFound) {
				logFn := resolveAuthMismatchLogger(cfg.Gateway.AuthMismatchLogLevel)
				logFn("auth: cookie resolution unexpected error",
					"error", cookieErr, "remote_addr", r.RemoteAddr)
			} else if errors.Is(cookieErr, ErrSessionNotFound) {
				// Cookie was sent but didn't bcrypt-match any stored hash.
				// This is the signal of a replay attempt or a stale cookie
				// after a server-side hash rotation. Log so operators can
				// correlate spikes with attacks or password resets.
				// Delegates to the exported helper (SFH-1) so this exact
				// detection/message logic has a single source of truth shared
				// with the three live cookie-fallback call sites in
				// pkg/gateway (checkBearerAuth, authenticateWS,
				// BrowserWSHandler.authenticate). LogInvalidSessionCookiePresent
				// is itself a no-op when no cookie was present at all, so the
				// hasOmnipusSessionCookie(r) guard that used to live here now
				// lives inside the helper.
				LogInvalidSessionCookiePresent(r, cfg)
			}
			bearerUser := resolveBearerUser(r, users)

			var principal *config.UserConfig
			switch {
			case cookieUser == nil && bearerUser == nil:
				writeJSONError(w, http.StatusUnauthorized, "unauthorized")
				return
			case cookieUser != nil && bearerUser == nil:
				principal = cookieUser
			case cookieUser == nil && bearerUser != nil:
				principal = bearerUser
			case cookieUser != nil && bearerUser != nil:
				if cookieUser.Username != bearerUser.Username {
					// Collision — cookie wins, log at configured level.
					logFn := resolveAuthMismatchLogger(cfg.Gateway.AuthMismatchLogLevel)
					logFn(
						"auth: cookie+bearer identify different users; cookie wins; cookie_user="+
							cookieUser.Username+" bearer_user="+bearerUser.Username,
						"cookie_user", cookieUser.Username,
						"bearer_user", bearerUser.Username,
					)
				}
				principal = cookieUser
			}

			ctx := context.WithValue(r.Context(), ctxkey.UserContextKey{}, principal)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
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
