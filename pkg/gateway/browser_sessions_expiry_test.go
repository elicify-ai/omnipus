// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — server-side sign-in lifetime and
// the per-request bcrypt budget (TDD orders 4 and 5; Dataset D-6).
//
// RED author: qa-lead. Oracles: spec FR-079 (the server refuses a sign-in
// whose age is 24 hours or more, "whatever the browser sends"; boundary
// condition "When a sign-in is exactly 24 hours old, the system refuses it"),
// FR-077 (one comparison for an ordinary request; none for a cookie of neither
// form, an unknown id, or an empty part; D-6 rows 7, 8, 10–13), D-6 row 6
// (clock went back: 200, expires at issued + 24 h), founder Q112 A (24 h).

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// bsFixtureWithSession builds a fixture whose one account carries the given
// session token's hash with the given issue time in the in-memory config —
// the same fields the gateway persists today (UserConfig.SessionTokenHash,
// UserConfig.SessionIssuedAt).
func bsFixtureWithSession(t *testing.T, token string, issued time.Time) *bsFixture {
	return newBSFixtureMut(t, func(cfg *config.Config) {
		cfg.Gateway.Users = []config.UserConfig{{
			Username:         bsUsername,
			SessionTokenHash: bsBcryptHash(t, token),
			SessionIssuedAt:  middleware.FormatSessionIssuedAt(issued),
		}}
	})
}

// ---------------------------------------------------------------------------
// Order 4 — TestBrowserSessions_ExpiryEnforcedServerSide (D-6 rows 1–4, 6)
// ---------------------------------------------------------------------------

// TestBrowserSessions_ExpiryEnforcedServerSide: a sign-in issued <age> ago is
// answered <status> on a mandatory-auth route. The lifetime is enforced by the
// SERVER from the stored issue time — 24 h exactly is refused (boundary),
// 23 h 59 m 59 s is accepted (min-1), three days is refused, and a clock that
// went back (issue time 1 h in the future) still works until issued + 24 h.
func TestBrowserSessions_ExpiryEnforcedServerSide(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		age  time.Duration
		want int
	}{
		{"0s old (min)", 0, http.StatusOK},
		{"23h59m59s old (max-1s)", 23*time.Hour + 59*time.Minute + 59*time.Second, http.StatusOK},
		{"exactly 24h old (max)", 24 * time.Hour, http.StatusUnauthorized},
		{"3 days old", 72 * time.Hour, http.StatusUnauthorized},
		{"issued 1h in the future (clock went back)", -1 * time.Hour, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := bsSessionToken(t)
			f := bsFixtureWithSession(t, token, now.Add(-tc.age))
			rec := f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false)
			require.Equalf(t, tc.want, rec.Code,
				"a sign-in issued %s ago must answer %d on a mandatory route, got %d: %s",
				tc.age, tc.want, rec.Code, rec.Body.String())
		})
	}
}

// TestBrowserSessions_ExpiryOptionalAuthAnonymous is D-6 row 3's second half:
// an exactly-24h-old cookie on an OPTIONAL-auth route is not refused with 401
// — the request continues as anonymous (FR-079).
//
// The optional-auth route driven here is the SPA shell (`GET /`), which serves
// the embedded page for anonymous callers; a signed-in cookie and an anonymous
// one both get the page, never a 401, and no Set-Cookie re-issuance happens
// for the expired sign-in.
func TestBrowserSessions_ExpiryOptionalAuthAnonymous(t *testing.T) {
	token := bsSessionToken(t)
	f := bsFixtureWithSession(t, token, time.Now().Add(-24*time.Hour))
	rec := f.do(http.MethodGet, "/", &bsJar{Session: token}, "", nil, false)
	require.NotEqual(t, http.StatusUnauthorized, rec.Code,
		"an expired cookie on an optional-auth route must be served as anonymous, not refused 401 (got %d)", rec.Code)
	require.Equal(t, http.StatusOK, rec.Code, "the SPA shell must still serve")
	for _, c := range rec.Result().Cookies() {
		require.NotEqual(t, bsSessionCookie, c.Name,
			"an expired sign-in must never be re-issued as a cookie")
	}
}

// ---------------------------------------------------------------------------
// Order 5 — TestBrowserSessions_OneBcryptPerRequest (D-6 rows 7, 8, 10–13)
// ---------------------------------------------------------------------------

// TestBrowserSessions_OneBcryptPerRequest drives every D-6 cookie form through
// the real auth path with the compare counter installed and asserts both the
// status and the exact comparison cost:
//
//	valid new-format cookie      → 200, exactly 1 compare   (FR-077)
//	valid id, wrong secret       → 401, exactly 1 compare
//	`notacookie` (no dot, not legacy) → 401, zero compares
//	`.<secret>` / `<id>.`        → 401, zero compares
//	id of 15 / 17 chars, or with a character outside [A-Za-z0-9_-] → 401, zero
//	`<id>.<secret>.<more>`       → 401, zero compares
//	well-formed unknown id       → 401, zero compares (the id is only a lookup key)
func TestBrowserSessions_OneBcryptPerRequest(t *testing.T) {
	t.Run("new-format cookie authenticates with exactly one compare", func(t *testing.T) {
		f := newBSFixture(t)
		jar := f.login("")
		// FR-077: the cookie value is `<id>.<secret>`, id matching
		// ^[A-Za-z0-9_-]{16}$ and the secret the 43-character base64url body
		// MintSessionToken already makes.
		require.Regexp(t, `^[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{43}$`, jar.Session,
			"the session cookie must be <16-char id>.<43-char secret> (FR-077); got %q", jar.Session)
		f.resetCompares()
		rec := f.do(http.MethodGet, bsValidatePath, jar, "", nil, false)
		bsRequireAuthed(t, rec, "the new-format cookie")
		require.Equal(t, int64(1), f.comparesSince(),
			"an ordinary request with one session cookie costs exactly 1 bcrypt comparison (FR-077), got %d", f.comparesSince())
	})

	t.Run("valid id with wrong secret costs one compare", func(t *testing.T) {
		f := newBSFixture(t)
		jar := f.login("")
		id := bsSessionID(jar.Session)
		require.Len(t, id, 16, "precondition: the cookie must carry a 16-char id (FR-077)")
		tampered := id + "." + bsSessionToken(t) // a different 43-char secret
		f.resetCompares()
		rec := f.do(http.MethodGet, bsValidatePath, &bsJar{Session: tampered}, "", nil, false)
		bsRequireRefused(t, rec, "a cookie with a wrong secret")
		require.Equal(t, int64(1), f.comparesSince(),
			"the lookup-by-id then one compare path costs exactly 1 comparison even on a wrong secret, got %d", f.comparesSince())
	})

	t.Run("malformed forms cost zero compares", func(t *testing.T) {
		f := newBSFixture(t) // D-6 row 8: zero compares when no legacy entry exists
		f.login("")
		bad := bsSessionToken(t) // a real 43-char secret for the shape rows
		for _, tc := range []struct {
			name, cookie string
		}{
			{"no dot, not legacy", "notacookie"},
			{"empty id", "." + bad},
			{"empty secret", strings.Repeat("A", 16) + "."},
			{"id of 15 chars", strings.Repeat("A", 15) + "." + bad},
			{"id of 17 chars", strings.Repeat("A", 17) + "." + bad},
			{"id with a character outside the alphabet", "AAAAAAAAAAAAAAAA!" + "." + bad},
			{"extra separator", strings.Repeat("A", 16) + "." + bad + ".more"},
			{"well-formed unknown id", strings.Repeat("b", 16) + "." + bad},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f.resetCompares()
				rec := f.do(http.MethodGet, bsValidatePath, &bsJar{Session: tc.cookie}, "", nil, false)
				bsRequireRefused(t, rec, "%s", "cookie "+tc.name)
				require.Equal(t, int64(0), f.comparesSince(),
					"a cookie of neither form, an unknown id or an empty part must cost NO bcrypt comparison (FR-077, D-6), got %d", f.comparesSince())
			})
		}
	})

	t.Run("legacy cookie costs one comparison even with a new-format entry live", func(t *testing.T) {
		// A legacy (unprefixed) cookie is compared ONLY with the entry marked
		// legacy: true (FR-077). The fixture carries one legacy session
		// (today's single-slot shape) and a crafted set file with one
		// new-format entry; the legacy cookie must authenticate with exactly
		// ONE comparison — the new-format entry's secret is never tried.
		// Regression-shaped: the base already costs one compare for a legacy
		// cookie; the assertion that bites at GREEN is that a second live
		// entry does not raise the cost.
		legacyToken := bsSessionToken(t)
		f := bsFixtureWithSession(t, legacyToken, time.Now())
		newSecret := bsSessionToken(t)
		bsWriteSessionsFile(t, f.home, []bsSessionEntry{
			{ID: "AAAAAAAAAAAAAAAA", Hash: bsHashPassword(t, newSecret),
				IssuedAt: time.Now(), Label: "Chrome on macOS", DeviceKind: "desktop"},
			{ID: "BBBBBBBBBBBBBBBB", Hash: bsHashPassword(t, legacyToken),
				IssuedAt: time.Now(), Label: "Unknown browser", DeviceKind: "unknown", Legacy: true},
		})
		f.restartAPI() // the store reads the crafted file at gateway start
		f.resetCompares()
		rec := f.do(http.MethodGet, bsValidatePath, &bsJar{Session: legacyToken}, "", nil, false)
		bsRequireAuthed(t, rec, "the legacy cookie")
		require.Equal(t, int64(1), f.comparesSince(),
			"a legacy cookie costs exactly one comparison against the legacy entry — never one per stored sign-in, got %d", f.comparesSince())
	})
}
