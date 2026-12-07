// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — the three endpoints' route
// table, registration shape and the person gate (TDD orders 12, 13, 24).
//
// RED author: qa-lead. Oracles: signed-in-browsers-spec.md C-1 (paths, the
// response matrix, `security: [BearerAuth]`), FR-080 (registered with withAuth
// + middleware.RequirePersonSession in local AND platform mode), FR-081 (the
// bearer never acts as a browser sign-in), the BDD scenario outline "Only a
// signed-in person may use the browser list" (the full credential matrix) and
// "A request with a bearer token never acts as a browser sign-in".

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// bsCLIToken mints a legacy-shape CLI token (no id) the way the CLI mints
// them; the fixture verifies it against cfg.Gateway.CLIToken.
func bsCLIToken(t *testing.T) string {
	t.Helper()
	return "omnipus_" + strings.Repeat("c", 64)
}

// ---------------------------------------------------------------------------
// Order 24 — TestBrowserSessions_RouteTable
// FR-080: the three endpoints registered with withAuth + RequirePersonSession
// in local AND platform mode.
// ---------------------------------------------------------------------------

// TestBrowserSessions_RouteTable registers the real route table per mode and
// requires the three browser-session routes to exist in BOTH modes, to answer
// 401 (not 404) for an anonymous caller, and to sit behind
// RequirePersonSession (a CLI token gets 403 person_session_required — the
// gate's fingerprint — never 200 and never a bare 401).
func TestBrowserSessions_RouteTable(t *testing.T) {
	cliTok := bsCLIToken(t)
	t.Run("anonymous write without CSRF is refused first", func(t *testing.T) {
		f := newBSFixture(t)
		rec := f.do(http.MethodPost, bsOthersPath, nil, "{}", nil, false)
		require.Equal(t, http.StatusForbidden, rec.Code, "Q8: CSRF precedes authentication on a write")
		require.JSONEq(t, `{"error":"csrf cookie missing"}`, rec.Body.String())
		withPair := f.do(http.MethodPost, bsOthersPath, nil, "{}", bsAnonCSRFHdr, false)
		require.Equal(t, http.StatusUnauthorized, withPair.Code, "with valid CSRF, the same anonymous write reaches auth")
	})

	for _, mode := range []struct {
		name    string
		edition string
	}{
		{"local", config.EditionCore},
		{"platform", config.EditionHosted},
	} {
		t.Run(mode.name, func(t *testing.T) {
			t.Cleanup(config.SetEdition(mode.edition))
			var f *bsFixture
			if mode.name == "platform" {
				// Platform mode delegates sign-in to a provider; the harness's
				// login helper is local-mode only, so this mode's fixture is
				// only probed with the credentials the matrix uses.
				f = newBSFixtureMut(t, func(cfg *config.Config) {
					cfg.Gateway.CLIToken = &config.TokenEntry{Hash: bsBcryptHash(t, cliTok)}
				})
			} else {
				f = newBSFixtureMut(t, func(cfg *config.Config) {
					cfg.Gateway.CLIToken = &config.TokenEntry{Hash: bsBcryptHash(t, cliTok)}
				})
			}

			for _, probe := range []struct {
				method, path string
			}{
				{http.MethodGet, bsListPath},
				{http.MethodDelete, bsEndPath("AAAAAAAAAAAAAAAA")},
				{http.MethodPost, bsOthersPath},
			} {
				t.Run(fmt.Sprintf("%s %s anonymous", probe.method, probe.path), func(t *testing.T) {
					rec := f.do(probe.method, probe.path, nil, "{}", bsAnonCSRFHdr, false)
					require.NotEqualf(t, http.StatusNotFound, rec.Code,
						"%s %s must be registered in %s mode (FR-080); got 404", probe.method, probe.path, mode.name)
					require.Equalf(t, http.StatusUnauthorized, rec.Code,
						"an unauthenticated call must be refused 401 (got %d: %s)", rec.Code, rec.Body.String())
				})

				t.Run(fmt.Sprintf("%s %s cli token", probe.method, probe.path), func(t *testing.T) {
					rec := f.do(probe.method, probe.path, nil, "{}", bearerHeader(cliTok), false)
					require.NotEqualf(t, http.StatusNotFound, rec.Code,
						"%s %s must be registered in %s mode (FR-080); got 404", probe.method, probe.path, mode.name)
					require.Equalf(t, http.StatusForbidden, rec.Code,
						"a CLI token must be refused by RequirePersonSession (got %d: %s)", rec.Code, rec.Body.String())
					require.Contains(t, rec.Body.String(), bsErrPersonCode,
						"the 403 must carry the person_session_required code")
				})
			}
		})
	}
}

// bsBcryptHash hashes secret at MinCost for fixtures, as a BcryptHash.
func bsBcryptHash(t *testing.T, secret string) config.BcryptHash {
	t.Helper()
	return config.BcryptHash(bsHashPassword(t, secret))
}

// ---------------------------------------------------------------------------
// Order 12 — TestBrowserSessions_PersonOnly
// BDD outline: Only a signed-in person may use the browser list — the full
// credential matrix over all three endpoints.
// ---------------------------------------------------------------------------

// TestBrowserSessions_PersonOnly runs the spec's credential matrix: each
// credential row against GET /auth/browser-sessions, DELETE
// /auth/browser-sessions/{X} and POST /auth/browser-sessions/sign-out-others,
// where X is another live sign-in. On any refusal nothing may change.
func TestBrowserSessions_PersonOnly(t *testing.T) {
	cliTok := bsCLIToken(t)

	t.Run("browser sign-in of the account", func(t *testing.T) {
		f := newBSFixture(t)
		owner := f.login("")
		other := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsListPath, owner, "", nil, false), "GET list")
		require.Equalf(t, http.StatusNoContent,
			f.do(http.MethodDelete, bsEndPath(bsSessionID(other.Session)), owner, "", nil, true).Code,
			"DELETE another live sign-in with a cookie+CSRF answers 204")
		require.Equalf(t, http.StatusOK,
			f.do(http.MethodPost, bsOthersPath, owner, "", nil, true).Code,
			"sign-out-others with a cookie+CSRF answers 200")
	})

	t.Run("bearer token from POST /auth/login", func(t *testing.T) {
		f := newBSFixture(t)
		owner := f.login("")
		other := f.login("")
		hdr := bearerHeader(owner.Bearer)
		// GET is allowed but marks no row current (FR-081); that shape is
		// asserted in detail by the bearer row of order 13 — here only the
		// matrix's statuses.
		require.Equalf(t, http.StatusOK, f.do(http.MethodGet, bsListPath, nil, "", hdr, false).Code,
			"GET list with a bearer token answers 200")
		require.Equalf(t, http.StatusNoContent,
			f.do(http.MethodDelete, bsEndPath(bsSessionID(other.Session)), nil, "", hdr, false).Code,
			"DELETE with a bearer token answers 204 (no current sign-in to protect, no CSRF)")
		require.Equalf(t, http.StatusConflict,
			f.do(http.MethodPost, bsOthersPath, nil, "", hdr, false).Code,
			"sign-out-others with only a bearer answers 409 browser_session_required")
	})

	t.Run("invalid bearer plus a valid cookie", func(t *testing.T) {
		f := newBSFixture(t)
		owner := f.login("")
		other := f.login("")
		// Mandatory auth never falls back to the cookie when a bearer is
		// presented and invalid (FR-081).
		hdr := map[string]string{
			"Authorization": "Bearer omnipus_notarealtoken_" + strings.Repeat("0", 56),
		}
		for _, probe := range []struct{ method, path string }{
			{http.MethodGet, bsListPath},
			{http.MethodDelete, bsEndPath(bsSessionID(other.Session))},
			{http.MethodPost, bsOthersPath},
		} {
			rec := f.do(probe.method, probe.path, owner, "{}", hdr, false)
			require.Equalf(t, http.StatusUnauthorized, rec.Code,
				"%s %s with an invalid bearer must be 401, never a cookie fallback (got %d: %s)",
				probe.method, probe.path, rec.Code, rec.Body.String())
		}
	})

	t.Run("cli token", func(t *testing.T) {
		f := newBSFixtureMut(t, func(cfg *config.Config) {
			cfg.Gateway.CLIToken = &config.TokenEntry{Hash: bsBcryptHash(t, cliTok)}
		})
		owner := f.login("")
		other := f.login("")
		f.restartAPI() // re-apply the CLI-token mutate after the logins' config reload
		hdr := bearerHeader(cliTok)
		for _, probe := range []struct{ method, path string }{
			{http.MethodGet, bsListPath},
			{http.MethodDelete, bsEndPath(bsSessionID(other.Session))},
			{http.MethodPost, bsOthersPath},
		} {
			rec := f.do(probe.method, probe.path, nil, "{}", hdr, false)
			require.Equalf(t, http.StatusForbidden, rec.Code,
				"%s %s with a CLI token must be 403 person_session_required (got %d: %s)",
				probe.method, probe.path, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), bsErrPersonCode)
		}
		// The owner's sign-ins all survived the refused calls.
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, owner, "", nil, false), "owner after refusals")
	})

	t.Run("dev bypass on", func(t *testing.T) {
		f := newBSFixtureMut(t, func(cfg *config.Config) { cfg.Gateway.DevModeBypass = true })
		for _, probe := range []struct{ method, path string }{
			{http.MethodGet, bsListPath},
			{http.MethodDelete, bsEndPath("AAAAAAAAAAAAAAAA")},
			{http.MethodPost, bsOthersPath},
		} {
			// Dev bypass authenticates the request (bypass short-circuit) but
			// RequirePersonSession refuses it: bypass means nobody was
			// actually authenticated.
			rec := f.do(probe.method, probe.path, nil, "{}", bsAnonCSRFHdr, false)
			require.Equalf(t, http.StatusForbidden, rec.Code,
				"%s %s under dev bypass must be 403 person_session_required (got %d: %s)",
				probe.method, probe.path, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), bsErrPersonCode)
		}
	})

	t.Run("legacy env token with no account", func(t *testing.T) {
		// No account, only the legacy env token: the synthetic env identity is
		// not a configured person (RequirePersonSession's
		// not_a_configured_person refusal).
		envTok := "omnipus_envfallback_" + strings.Repeat("e", 48)
		t.Setenv("OMNIPUS_BEARER_TOKEN", envTok)
		f := &bsFixture{t: t, home: t.TempDir(), compares: bsSharedCounter(t)}
		// gateway.users = [] — no account at all.
		data, err := json.Marshal(map[string]any{
			"version":   1,
			"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
			"providers": []any{},
			"gateway":   map[string]any{"users": []any{}},
		})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(f.home, "config.json"), data, 0o600))
		f.startAPI()
		hdr := bearerHeader(envTok)
		for _, probe := range []struct{ method, path string }{
			{http.MethodGet, bsListPath},
			{http.MethodDelete, bsEndPath("AAAAAAAAAAAAAAAA")},
			{http.MethodPost, bsOthersPath},
		} {
			rec := f.do(probe.method, probe.path, nil, "{}", hdr, false)
			require.Equalf(t, http.StatusForbidden, rec.Code,
				"%s %s with the legacy env token must be 403 person_session_required (got %d: %s)",
				probe.method, probe.path, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), bsErrPersonCode)
		}
	})

	t.Run("none", func(t *testing.T) {
		f := newBSFixture(t)
		for _, probe := range []struct{ method, path string }{
			{http.MethodGet, bsListPath},
			{http.MethodDelete, bsEndPath("AAAAAAAAAAAAAAAA")},
			{http.MethodPost, bsOthersPath},
		} {
			rec := f.do(probe.method, probe.path, nil, "{}", bsAnonCSRFHdr, false)
			require.Equalf(t, http.StatusUnauthorized, rec.Code,
				"%s %s with no credential must be 401 (got %d: %s)", probe.method, probe.path, rec.Code, rec.Body.String())
		}
	})
}

// bsSharedCounter returns a fresh atomic counter and installs the compare
// hook for it, for fixtures built by hand (newBSFixture already does this).
func bsSharedCounter(t *testing.T) *atomic.Int64 {
	t.Helper()
	var c atomic.Int64
	restore := config.SetCompareHashAndPasswordForTest(func(hashed, pw []byte) error {
		c.Add(1)
		return bcrypt.CompareHashAndPassword(hashed, pw)
	})
	t.Cleanup(restore)
	return &c
}

// ---------------------------------------------------------------------------
// Order 13 — TestBrowserSessions_BearerNeverActsAsBrowser
// BDD: A request with a bearer token never acts as a browser sign-in
// (FR-081), including preview-grant ownership.
// ---------------------------------------------------------------------------

// TestBrowserSessions_BearerNeverActsAsBrowser: browser A's valid cookie and a
// valid bearer token of the same account in ONE request, no CSRF header; the
// sign-out-others call must answer 409 (the bearer wins: no browser sign-in is
// acting), no sign-in may end, and the list must mark no row current.
func TestBrowserSessions_BearerNeverActsAsBrowser(t *testing.T) {
	f := newBSFixture(t)

	jarA := f.login("")
	jarB := f.login("")

	// Mixed credential: A's cookie AND A's bearer, no CSRF header.
	mixed := func(method, path string) *httptest.ResponseRecorder {
		hdr := bearerHeader(jarA.Bearer)
		return f.do(method, path, jarA, "{}", hdr, false)
	}

	require.Equalf(t, http.StatusConflict, mixed(http.MethodPost, bsOthersPath).Code,
		"sign-out-others with a mixed cookie+bearer request answers 409 browser_session_required "+
			"(the bearer wins; a bearer request is never a browser sign-in, FR-081)")

	// No sign-in ended: B's cookie still authenticates.
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jarB, "", nil, false),
		"browser B after the refused mixed sign-out-others")

	// The list marks no row current for the mixed request (FR-081: current is
	// false everywhere for a bearer-authenticated request).
	list := mixed(http.MethodGet, bsListPath)
	require.Equalf(t, http.StatusOK, list.Code, "the list must answer for a bearer-authenticated caller: %s", list.Body.String())
	body := bsDecodeJSON(t, list)
	sessions, _ := body["sessions"].([]any)
	require.NotNil(t, sessions, "the list must carry sessions")
	require.Len(t, sessions, 2, "both sign-ins must still be listed")
	for i, s := range sessions {
		row, _ := s.(map[string]any)
		require.Equal(t, false, row["current"],
			"row %d: a bearer-authenticated list request marks no row current (FR-081)", i)
	}
}
