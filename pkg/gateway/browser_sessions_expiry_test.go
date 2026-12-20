// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_expiry_test.go — RED tests for #1096 lane C:
// order 4 TestBrowserSessions_ExpiryEnforcedServerSide (D-6, through mandatory
//
//	and optional auth; 24 h enforced server-side — FR-079, founder Q112 A)
//
// order 5 TestBrowserSessions_OneBcryptPerRequest (the compare counter;
//
//	D-6 rows 7, 8, 10–13; FR-077: ≤ 1 bcrypt comparison per ordinary
//	request, zero for a cookie of neither form)
//
// Ages come from the spec-pinned browser_sessions.json file shape (backdated
// issued_at + gateway start), not from a clock seam. Every subtest carries the
// live-cookie control the datasets share (a fresh live sign-in must
// authenticate), so a row that would pass on release still goes red for the
// right reason (no store, single-slot cookie form).
package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// laneCExpiryGateway starts a gateway with two fixture sign-ins: "live"
// (issued 30 minutes ago) and one whose age the caller chooses.
func laneCExpiryGateway(t *testing.T, agedID string, issuedAt time.Time) (*httptestServerShim, *laneCBrowser) {
	t.Helper()
	live := laneCMintEntry("livesess00000001", time.Now().Add(-30*time.Minute).UTC(), "Chrome on macOS", "desktop")
	aged := laneCMintEntry(agedID, issuedAt.UTC(), "Firefox on Linux", "desktop")
	g := laneCFixtureGateway(t, []laneCSignInEntry{live, aged})
	return g, g.browsers["livesess00000001"]
}

// laneCAgedRequest sends GET /api/v1/user-context (mandatory auth) with the
// aged sign-in's cookie and returns the response.
func laneCAgedRequest(g *httptestServerShim, agedID string) *http.Response {
	g.t.Helper()
	res := g.browsers[agedID].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	return res
}

// laneCZeroCompares installs the counting compare and returns a reader.
func laneCZeroCompares(t *testing.T) func() int64 {
	t.Helper()
	var count int64
	restore := config.SetCompareHashAndPasswordForTest(func(hashedPassword, password []byte) error {
		count++
		return bcrypt.CompareHashAndPassword(hashedPassword, password)
	})
	t.Cleanup(restore)
	return func() int64 { return count }
}

// TestBrowserSessions_ExpiryEnforcedServerSide — order 4, D-6 rows 1–4 and 6.
func TestBrowserSessions_ExpiryEnforcedServerSide(t *testing.T) {
	t.Run("D-6 row 1: age 0s → 200", func(t *testing.T) {
		g, live := laneCExpiryGateway(t, "agedsess00000001", time.Now())
		res := laneCAgedRequest(g, "agedsess00000001")
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK, "row 1: a brand-new sign-in authenticates (min boundary)")
		resLive := live.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer resLive.Body.Close()
		laneCRequireStatus(t, resLive, http.StatusOK, "control: the live sign-in authenticates")
	})

	t.Run("D-6 row 2: age 23h59m59s → 200", func(t *testing.T) {
		g, _ := laneCExpiryGateway(t, "agedsess00000001", time.Now().Add(-23*time.Hour-59*time.Minute-59*time.Second))
		res := laneCAgedRequest(g, "agedsess00000001")
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK, "row 2: one second before the lifetime still works (max−1)")
	})

	t.Run("D-6 row 3: age exactly 24h → 401 mandatory, anonymous optional", func(t *testing.T) {
		g, live := laneCExpiryGateway(t, "agedsess00000001", time.Now().Add(-24*time.Hour))
		res := laneCAgedRequest(g, "agedsess00000001")
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusUnauthorized,
			"row 3: exactly 24 hours old is refused (FR-079 max boundary; founder Q112 A)")

		// Optional-auth route: the request continues as if it had no cookie.
		aged := g.browsers["agedsess00000001"]
		resOpt := aged.do(http.MethodGet, "/api/v1/media/", nil, false)
		defer resOpt.Body.Close()
		// (control) the same request with no cookie at all:
		resNoCookie := laneCNoCookieGet(t, g.srv, "/api/v1/media/")
		defer resNoCookie.Body.Close()
		require.Equal(t, resNoCookie.StatusCode, resOpt.StatusCode,
			"row 3: on an optional-auth route the expired cookie must behave exactly like no cookie")

		resLive := live.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer resLive.Body.Close()
		laneCRequireStatus(t, resLive, http.StatusOK, "control: the live sign-in still authenticates")
	})

	t.Run("D-6 row 4: age 3 days → 401", func(t *testing.T) {
		g, _ := laneCExpiryGateway(t, "agedsess00000001", time.Now().Add(-72*time.Hour))
		res := laneCAgedRequest(g, "agedsess00000001")
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusUnauthorized, "row 4: far past the lifetime is refused")
	})

	t.Run("D-6 row 6: issued 1h in the future (clock went back) → 200, expires at issued+24h", func(t *testing.T) {
		issued := time.Now().Add(time.Hour)
		g, _ := laneCExpiryGateway(t, "agedsess00000001", issued)
		res := laneCAgedRequest(g, "agedsess00000001")
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK,
			"row 6: a future-issued sign-in works (parked clock-skew risk, behaviour stated)")

		// expires_at is signed_in_at + 24 h exactly (BrowserSession.expires_at).
		resList := g.browsers["livesess00000001"].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer resList.Body.Close()
		laneCRequireStatus(t, resList, http.StatusOK, "row 6: list to read expires_at")
		for _, row := range laneCListSessions(t, g.browsers["livesess00000001"]) {
			if row["id"] == "agedsess00000001" {
				expiresAt, _ := row["expires_at"].(string)
				want := issued.Add(24 * time.Hour).UTC().Format(time.RFC3339)
				require.Equal(t, want, expiresAt, "row 6: expires_at must be signed_in_at + 24 h exactly")
			}
		}
	})
}

// TestBrowserSessions_OneBcryptPerRequest — order 5, D-6 rows 7, 8, 10–13 and
// the "One password-strength check per request" scenario (compare counter
// config.SetCompareHashAndPasswordForTest; package-global — no t.Parallel).
func TestBrowserSessions_OneBcryptPerRequest(t *testing.T) {
	t.Run("scenario: 10 live sign-ins, the 10th's cookie → exactly 1 bcrypt comparison", func(t *testing.T) {
		entries := laneCTenEntries()
		g := laneCFixtureGateway(t, entries)
		tenth := entries[9].ID
		count := laneCZeroCompares(t)

		res := g.browsers[tenth].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK, "the 10th sign-in must authenticate")
		require.Equal(t, int64(1), count(),
			"an ordinary request with one session cookie costs exactly 1 bcrypt comparison (FR-077); "+
				"release has no sign-in set, so the cookie was refused with 0 compares")
	})

	t.Run("D-6 row 7: valid id, wrong secret → 401, 1 compare, nothing re-sent", func(t *testing.T) {
		g, _ := laneCExpiryGateway(t, "agedsess00000001", time.Now().Add(-time.Hour))
		count := laneCZeroCompares(t)

		// The wrong-secret cookie rides a RAW Cookie header: overwriting the
		// fixture browser's session field changes nothing — the jar still
		// sends the genuine cookie (BE report 5b). The request carries the
		// CSRF cookie a real browser's jar holds, so the CSRF middleware's
		// safe-method re-mint has nothing to mint and the row's
		// "nothing is re-sent" assertion stays at full strength.
		res := laneCRawBrowserGet(t, g.srv, "agedsess00000001."+wrongSecret(g.t, "agedsess00000001"),
			"/api/v1/auth/browser-sessions")
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusUnauthorized, "row 7: a wrong secret is refused")
		require.Equal(t, int64(1), count(), "row 7: exactly 1 comparison for a well-formed known id (lookup by id, then compare)")
		require.Empty(t, res.Header.Values("Set-Cookie"), "row 7: nothing is re-sent")
	})

	formRow := func(name, cookieValue string) func(*testing.T) {
		return func(t *testing.T) {
			g, _ := laneCExpiryGateway(t, "agedsess00000001", time.Now().Add(-time.Hour))
			count := laneCZeroCompares(t)

			res := laneCRawCookieGet(t, g.srv, cookieValue, "/api/v1/auth/browser-sessions")
			defer res.Body.Close()
			laneCRequireStatus(t, res, http.StatusUnauthorized, name+": refused like any unknown cookie")
			require.Zero(t, count(),
				name+": zero bcrypt comparisons — the id/secret shape is checked before any compare (FR-077)")

			// Control (shared fixture): a well-formed live sign-in still works.
			resLive := g.browsers["livesess00000001"].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
			defer resLive.Body.Close()
			laneCRequireStatus(t, resLive, http.StatusOK,
				name+": control — a live `<id>.<secret>` cookie authenticates; release refuses every cookie "+
					"(single slot, no store), so the form rules below cannot hold")
		}
	}

	t.Run("D-6 row 8: `notacookie` (no dot; the old unprefixed form) → 401, zero compares", formRow(
		"row 8", "notacookie"))
	t.Run("D-6 row 10: `.<secret>` (empty id) → 401, zero compares", formRow(
		"row 10 (empty id)", ".s3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3"))
	t.Run("D-6 row 10b: `<id>.` (empty secret) → 401, zero compares", formRow(
		"row 10 (empty secret)", "agedsess00000001."))
	t.Run("D-6 row 11: 15-character id → 401, zero compares", formRow(
		"row 11 (15 chars)", "shortid1234567.s3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3"))
	t.Run("D-6 row 11b: 17-character id → 401, zero compares", formRow(
		"row 11 (17 chars)", "longerid123456789.s3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3"))
	t.Run("D-6 row 11c: id with a character outside [A-Za-z0-9_-] → 401, zero compares", formRow(
		"row 11 (bad char)", "b@d!d0000000001.s3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3"))
	t.Run("D-6 row 12: `<id>.<secret>.<more>` (extra separator) → 401, zero compares", formRow(
		"row 12", "agedsess00000001.s3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3.more"))
	t.Run("D-6 row 13: well-formed unknown id → 401, zero compares", formRow(
		"row 13", "unknownid0000001.s3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3cr3ts3"))
}

// ---------------------------------------------------------------------------
// Small helpers.

func wrongSecret(t *testing.T, id string) string {
	t.Helper()
	return "wrongsecretwrongsecretwrongsecretwrongsecre"
}

// laneCRawCookieGet sends a GET with exactly one Cookie header value.
func laneCRawCookieGet(t *testing.T, srv *httptest.Server, cookieValue, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("Cookie", "omnipus-session="+cookieValue)
	res, err := srv.Client().Do(req)
	require.NoError(t, err)
	return res
}

// laneCRawBrowserGet sends a GET shaped like a real browser's: the given
// session-cookie value plus the CSRF cookie the sign-in flow already put in
// the jar (laneCBrowserFromEntry seeds the same pair). Without a CSRF cookie
// the CSRF middleware's safe-method re-mint stamps a fresh csrf Set-Cookie
// onto the answer — that mint is not a session re-send, and D-6 row 7's
// "nothing is re-sent" oracle reads only what the sign-in machinery answers.
func laneCRawBrowserGet(t *testing.T, srv *httptest.Server, cookieValue, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("Cookie", "omnipus-session="+cookieValue+"; "+laneCCSRFCookie+"="+laneCFixtureCSRF)
	res, err := srv.Client().Do(req)
	require.NoError(t, err)
	return res
}

// laneCNoCookieGet sends a GET with no cookie at all (the anonymous control).
func laneCNoCookieGet(t *testing.T, srv *httptest.Server, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	require.NoError(t, err)
	res, err := srv.Client().Do(req)
	require.NoError(t, err)
	return res
}
