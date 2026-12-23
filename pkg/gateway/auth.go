// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

var warnUnauthOnce sync.Once

// configFromContext retrieves the config snapshot stored by configSnapshotMiddleware.
// Returns nil if no snapshot was stored (caller should fall back to GetConfig()).
func configFromContext(ctx context.Context) *config.Config {
	cfg, _ := ctx.Value(ctxkey.ConfigContextKey{}).(*config.Config)
	return cfg
}

// configContextKey is an unexported alias for ctxkey.ConfigContextKey.
// It is kept for internal use and test compatibility. External packages must
// use ctxkey.ConfigContextKey directly.
type configContextKey = ctxkey.ConfigContextKey

// UserContextKey is an alias for ctxkey.UserContextKey kept for compatibility
// with existing code in this package that uses the gateway-local type name.
type UserContextKey = ctxkey.UserContextKey

// CLITokenContextKey is an alias for ctxkey.CLITokenContextKey kept for
// compatibility with existing code in this package that uses the
// gateway-local type name.
type CLITokenContextKey = ctxkey.CLITokenContextKey

// AuthResult holds the outcome of a bearer token check.
type AuthResult struct {
	Authenticated bool
	User          *config.UserConfig
	// ViaCLIToken is true only when User was authenticated against
	// Gateway.CLIToken (the synthetic "cli" identity), never when it came
	// from a real Gateway.Users row. Callers that inject User into the
	// request context under UserContextKey must also inject this under
	// CLITokenContextKey so downstream handlers (e.g. HandleLogout) can
	// tell the two apart — see CLITokenContextKey's doc for why that
	// distinction matters.
	ViaCLIToken bool
	// ViaSessionCookie is true only when User was authenticated by the
	// omnipus-session cookie a browser login issued, never by a bearer
	// token. Person-only routes that refuse every token read it through
	// sessionCookieAuthContextKey (tool-parity spec r17 §3.3, row 9.23).
	ViaSessionCookie bool
	// BrowserSignIn is the sign-in that authenticated a cookie request
	// (#1096); nil for every other credential.
	BrowserSignIn *browsersession.Entry
	// browserSignInLookup is set only by the dev_mode_bypass branch: a
	// deferred lookup of the request's browser sign-in, which withAuth puts
	// into the request context through middleware.WithBrowserSignInLookup
	// (#1096 FR-092).
	browserSignInLookup func() *browsersession.Entry
}

// resolveBearerIdentity resolves a raw bearer token (already stripped of the
// "Bearer " prefix / WS auth-frame envelope) against the configured
// identities in cfg.Gateway.Users and the dedicated cfg.Gateway.CLIToken.
// Which is tried first depends on the token shape, documented below. This
// is the exact lookup that
// checkBearerAuth, authenticateWS (websocket.go), and withOptionalAuth
// (rest_auth.go) each need — it was previously reimplemented independently in
// all three. This helper performs no policy decisions (dev-mode bypass,
// legacy OMNIPUS_BEARER_TOKEN fallback, rejection/response-writing) and has
// no side effects on w/conn/wc — callers own that, since the three callers
// apply genuinely different policy around a non-match (checkBearerAuth and
// authenticateWS are fail-closed; withOptionalAuth is deliberately fail-open).
//
// Returns (user, viaCLIToken, true) on a match; (nil, false, false) when the
// token matches neither. The returned *config.UserConfig for a Users-loop
// match aliases the live entry inside cfg.Gateway.Users (same as the
// pre-refactor inline code did) — safe because cfg is itself a point-in-time
// snapshot the caller already holds.
//
// Order depends on token shape, so a CLI call does not pay one bcrypt per
// stored user token:
//
//   - ID-tagged ("omnipus_<id>_<body>"): human accounts first, then the CLI
//     slot. An id miss does not scan (see VerifyTokenAgainst), so a human
//     token is one bcrypt and an unknown id is none. Humans stay ahead of
//     the CLI slot: an id-tagged user token cannot be claimed as the CLI
//     identity.
//   - No id (legacy "omnipus_<hex>", which is every CLI token minted today):
//     the CLI slot first, then human accounts. A valid CLI bearer is one
//     bcrypt. A legacy string that is both the CLI token and a user token
//     resolves as the CLI identity. Those strings are independently random
//     256-bit values; fresh user tokens are id-tagged and are not on this
//     branch. A legacy user token pays one failed CLI compare, then the
//     same scan as before.
func resolveBearerIdentity(
	cfg *config.Config,
	rawToken string,
) (user *config.UserConfig, viaCLIToken bool, matched bool) {
	if config.TokenIDFromRaw(rawToken) != "" {
		if user, ok := matchUserBearer(cfg, rawToken); ok {
			return user, false, true
		}
		if cfg.Gateway.VerifyCLIToken(rawToken) == nil {
			return &config.UserConfig{Username: "cli"}, true, true
		}
		return nil, false, false
	}
	// Legacy no-id bearer. CLI first: the common case is the machine token,
	// and scanning every user hash before it is the cost this avoids.
	if cfg.Gateway.VerifyCLIToken(rawToken) == nil {
		return &config.UserConfig{Username: "cli"}, true, true
	}
	if user, ok := matchUserBearer(cfg, rawToken); ok {
		return user, false, true
	}
	return nil, false, false
}

// matchUserBearer reports the first Gateway.Users entry whose token set
// accepts rawToken. Every configured account is tried: a pre-single-user
// install can still carry a leftover extra account (config.warnAboutExtraUsers
// logs that at load time; it is not truncated here, because dropping it would
// race a legitimate account's own in-flight login). An id-tagged token indexes
// straight to one hash inside VerifyToken; a legacy token scans that account.
func matchUserBearer(cfg *config.Config, rawToken string) (*config.UserConfig, bool) {
	for i := range cfg.Gateway.Users {
		if cfg.Gateway.Users[i].VerifyToken(rawToken) == nil {
			return &cfg.Gateway.Users[i], true
		}
	}
	return nil, false
}

// bearerAccountsConfigured reports whether any account-based auth (human
// Gateway.Users accounts or the CLI's dedicated token) is configured.
// checkBearerAuth and authenticateWS both use this to decide whether an
// unmatched token should be rejected outright (accounts are configured, so
// falling through to the legacy OMNIPUS_BEARER_TOKEN env var would let a
// stale env token override a real account's failed auth) versus allowed to
// fall through to that legacy path (no accounts configured yet).
func bearerAccountsConfigured(cfg *config.Config) bool {
	return len(cfg.Gateway.Users) > 0 || cfg.Gateway.CLIToken != nil
}

// checkBearerAuth validates the Authorization header.
// It resolves the bearer through resolveBearerIdentity (every configured
// Gateway.Users account can still match — a pre-single-user install may
// carry leftover extra accounts; config.warnAboutExtraUsers flags that at
// load time and they are not dropped here), then falls back to the legacy
// OMNIPUS_BEARER_TOKEN env var for backward compatibility.
// Returns AuthResult so callers can distinguish authenticated from anonymous.
func checkBearerAuth(ctx context.Context, w http.ResponseWriter, r *http.Request, cfg *config.Config) AuthResult {
	auth := r.Header.Get("Authorization")
	prefix := "Bearer "

	// dev_mode_bypass short-circuit: when auth isn't configured AND bypass is
	// enabled, allow the request (even with no Authorization header at all).
	// This makes the SPA reviewable on a fresh install without onboarding
	// first. The account and OMNIPUS_BEARER_TOKEN paths below still run for
	// the non-bypass case.
	if !strings.HasPrefix(auth, prefix) && cfg.Gateway.DevModeBypass {
		slog.Warn(
			"AUTH-BYPASS",
			"users_count",
			len(cfg.Gateway.Users),
			"bypass_flag",
			cfg.Gateway.DevModeBypass,
			"has_bearer",
			strings.HasPrefix(auth, prefix),
		)
		warnUnauthOnce.Do(func() {
			slog.Warn("DEV MODE: API has no authentication. Set gateway.dev_mode_bypass=false for production.")
		})
		// #1096 FR-092: a request that also carries the cookie of a live
		// browser sign-in keeps that sign-in, so preview minting (keyed by the
		// sign-in id) works for signed-in browsers under the bypass. The
		// identity stays devBypassUser and ViaSessionCookie stays false, so
		// person-only routes keep refusing. No cookie, or one that does not
		// resolve to a live sign-in, leaves the result exactly as before.
		// The lookup is deferred: it includes a deliberately slow secret
		// compare, and only preview minting and callerSignIn need the
		// sign-in, so it runs once on first use (middleware.BrowserSignInFrom)
		// and never for any other request. It captures this request, its
		// store and this config's users, and lives only as long as the
		// request. An error or a nil user yields no sign-in (fail closed).
		store, users := signInStoreFromContext(ctx), cfg.Gateway.Users
		return AuthResult{
			Authenticated: true,
			User:          &devBypassUser,
			browserSignInLookup: func() *browsersession.Entry {
				if user, entry, err := middleware.ResolveBrowserSignIn(r, store, users); err == nil && user != nil {
					return entry
				}
				return nil
			},
		}
	}

	if !strings.HasPrefix(auth, prefix) {
		// FR-009: no Bearer prefix — fall back to the omnipus-session cookie
		// before rejecting. The SPA no longer sends a bearer token at all
		// (Wave 1 cutover: it relies on the browser auto-attaching this
		// HttpOnly cookie); this is now the primary browser-auth path.
		// Programmatic/CLI clients that never carry the cookie still hit the
		// Bearer branch above unaffected. Fail-closed: no cookie, or a
		// present-but-invalid one, falls through to the same 401 the
		// missing-Bearer case always returned.
		// #1096 FR-077: the cookie resolves against the browser sign-in
		// store the caller put in the request context (withAuth).
		if user, entry, err := middleware.ResolveBrowserSignIn(r, signInStoreFromContext(ctx), cfg.Gateway.Users); err == nil && user != nil {
			return AuthResult{Authenticated: true, User: user, ViaSessionCookie: true, BrowserSignIn: entry}
		}
		// ADR-094 FR-015 (review F5): the planted-cookie guard found a
		// duplicated reserved cookie, already stamped the clear lines and
		// marked the credential read failed. Answer with the typed
		// planted_cookie_cleared envelope (401) instead of the generic
		// missing-Bearer 401, so the SPA can offer its one Retry action. The
		// request stays unauthenticated either way (fail closed).
		if middleware.CredentialReadFailed(r.Context()) {
			middleware.WritePlantedCookieCleared(w, http.StatusUnauthorized)
			return AuthResult{Authenticated: false}
		}
		// SFH-1: surface "cookie present but invalid" (replay/probe/stale
		// cookie) as a log line — silent for the routine "no cookie at all"
		// case (see LogInvalidSessionCookiePresent's doc). Log-only: the
		// fail-closed 401 below is unchanged either way.
		middleware.LogInvalidSessionCookiePresent(r, cfg)
		jsonErr(w, http.StatusUnauthorized, "unauthorized: missing Bearer token")
		return AuthResult{Authenticated: false}
	}
	rawToken := strings.TrimPrefix(auth, prefix)

	// 1 & 2. Configured identities. Which of the human accounts and the CLI
	// slot is tried first depends on token shape; see resolveBearerIdentity.
	// Shared with authenticateWS (websocket.go) and withOptionalAuth
	// (rest_auth.go), which previously reimplemented this lookup independently.
	if user, viaCLIToken, matched := resolveBearerIdentity(cfg, rawToken); matched {
		return AuthResult{Authenticated: true, User: user, ViaCLIToken: viaCLIToken}
	}

	// Auth is configured (a human account and/or a CLI token exist) but the
	// presented token matched neither — reject without falling through to the
	// legacy env-token path below. This preserves prior behavior: once any
	// account-based auth is configured, an unmatched token is rejected
	// immediately rather than being checked against OMNIPUS_BEARER_TOKEN.
	if bearerAccountsConfigured(cfg) {
		jsonErr(w, http.StatusUnauthorized, "unauthorized: invalid Bearer token")
		return AuthResult{Authenticated: false}
	}

	// 3. Fallback: legacy OMNIPUS_BEARER_TOKEN env var.
	required := os.Getenv("OMNIPUS_BEARER_TOKEN")
	if required == "" {
		if cfg.Gateway.DevModeBypass {
			// Auth not configured — development mode. Warn once at startup.
			warnUnauthOnce.Do(func() {
				slog.Warn("DEV MODE: API has no authentication. Set gateway.dev_mode_bypass=false for production.")
			})
			// Allow all requests in dev mode. Provide a synthetic User so
			// handlers that read *UserConfig from context (e.g.
			// /auth/validate) see an identity instead of nil.
			return AuthResult{Authenticated: true, User: &devBypassUser}
		}
		// No auth configured — deny by default (fail closed).
		jsonErr(w, http.StatusUnauthorized, "unauthorized: no users configured, complete onboarding first")
		return AuthResult{Authenticated: false}
	}
	if subtle.ConstantTimeCompare([]byte(rawToken), []byte(required)) != 1 {
		jsonErr(w, http.StatusUnauthorized, "unauthorized: invalid Bearer token")
		return AuthResult{Authenticated: false}
	}
	// Synthetic User for the env-token path: handlers reading *UserConfig
	// from context need a non-nil identity even when no per-user entry exists.
	return AuthResult{Authenticated: true, User: &envTokenUser}
}

// devBypassUser is the synthetic identity returned when the request passes
// via gateway.dev_mode_bypass. Handlers that read *UserConfig from context
// (HandleValidateToken etc.) see "_dev_bypass" rather than nil.
var devBypassUser = config.UserConfig{Username: "_dev_bypass"}

// envTokenUser is the synthetic identity returned when the request passes
// via the legacy OMNIPUS_BEARER_TOKEN environment fallback.
var envTokenUser = config.UserConfig{Username: "_env_token"}

// plantedCookieGuard builds the ADR-094 FR-015 planted-cookie guard with the
// gateway's wiring: the audit log and the live account list (read per
// request) it validates the genuine session against before re-sending it.
// Production (gateway_boot.go) and the test chain that mirrors it
// (buildProductionMiddlewareChain) both build the guard here.
func (a *restAPI) plantedCookieGuard() func(http.Handler) http.Handler {
	return middleware.PlantedCookieGuard(
		middleware.WithPlantedCookieAuditLog(a.agentLoop.AuditLogger()),
		middleware.WithPlantedCookieSessionStore(a.signInStore),
	)
}

// configSnapshotMiddleware snapshots the current config into the request context
// so all handlers in the same request see a consistent config. This prevents a
// race condition during hot-reload where the config pointer can be replaced
// mid-iteration, causing auth failures under concurrent load.
func (a *restAPI) configSnapshotMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := a.agentLoop.GetConfig()
		ctx := context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, cfg)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type signInStoreCtxKey struct{}

// withSignInStore puts the browser sign-in store of this gateway into the
// request context for checkBearerAuth (#1096).
func withSignInStore(ctx context.Context, store *browsersession.Store) context.Context {
	return context.WithValue(ctx, signInStoreCtxKey{}, store)
}

func signInStoreFromContext(ctx context.Context) *browsersession.Store {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(signInStoreCtxKey{}).(*browsersession.Store)
	return s
}
