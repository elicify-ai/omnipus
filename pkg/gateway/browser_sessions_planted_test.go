// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — order 6:
// TestBrowserSessions_PlantedCookieRecovery. Duplicate-cookie recovery
// (genuineSessionResend over the set), Dataset D-14, driven through the real
// PlantedCookieGuard in the fixture's chain and the real mandatory-auth route.
//
// RED author: qa-lead. Oracles: Dataset D-14 and the BDD scenario outline
// "Duplicate-cookie recovery verifies by secret, within its budget"; the
// planted cookie's `planted_cookie_cleared` refusal (contract ErrorResponse
// code list); ADR-094 (ambiguity refused); the compare budget
// `plantedResendMaxComparisons` (grill MIN-006). Expected Set-Cookie shapes
// come from the dataset rows, never from the code.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// bsSetCookies returns the response's Set-Cookie cookies with the given name.
func bsSetCookies(t *testing.T, rec *httptest.ResponseRecorder, name string) []*http.Cookie {
	t.Helper()
	var out []*http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

// bsAssertCleared asserts one cleared Set-Cookie for name: empty value and a
// deletion marker (negative Max-Age or a past Expires).
func bsAssertCleared(t *testing.T, rec *httptest.ResponseRecorder, name, what string) {
	t.Helper()
	cookies := bsSetCookies(t, rec, name)
	require.NotEmpty(t, cookies, "%s: a clear Set-Cookie for %s is sent", what, name)
	cleared := false
	for _, c := range cookies {
		expired := c.MaxAge < 0 || (!c.Expires.IsZero() && c.Expires.Before(time.Now()))
		if c.Value == "" && expired {
			cleared = true
		}
	}
	require.True(t, cleared, "%s: the %s cookie is cleared (empty value, deletion marker)", what, name)
}

// bsAssertResent judges remaining life by Expires (CA Q2, FR-086), keeping
// the original fresh-sign-in window unchanged: >86,000 and <=86,400 seconds.
func bsAssertResent(t *testing.T, rec *httptest.ResponseRecorder, name, value, what string) {
	t.Helper()
	cookies := bsSetCookies(t, rec, name)
	resent := false
	for _, c := range cookies {
		remaining := c.Expires.Sub(time.Now()).Seconds()
		if c.Value == value && remaining > 86_000 && remaining <= 86_400 {
			resent = true
		}
	}
	require.True(t, resent, "%s: the genuine %s cookie is re-sent with its original expiry", what, name)
}

// bsAssertNoResent asserts no Set-Cookie for name carries value.
func bsAssertNoResent(t *testing.T, rec *httptest.ResponseRecorder, name, value, what string) {
	t.Helper()
	for _, c := range bsSetCookies(t, rec, name) {
		require.NotEqual(t, value, c.Value, "%s: nothing is re-sent for %s", what, name)
	}
}

// bsAssertPlantedRefusal asserts the planted-cookie refusal on a
// mandatory-auth route: 401 with code planted_cookie_cleared.
func bsAssertPlantedRefusal(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, rec.Code,
		"%s: the mandatory-auth route answers 401 (got %d: %s)", what, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "planted_cookie_cleared",
		"%s: the refusal carries code planted_cookie_cleared: %s", what, rec.Body.String())
}

// TestBrowserSessions_PlantedCookieRecovery drives D-14 through the real
// guard and route. idA/idB are ids of live sign-ins created by the test
// before the request (an unknown id would prove nothing about lookup).
func TestBrowserSessions_PlantedCookieRecovery(t *testing.T) {
	cookiePair := func(first, second string) map[string]string {
		return map[string]string{"Cookie": first + "; " + second}
	}
	sess := func(value string) string { return bsSessionCookie + "=" + value }

	t.Run("D-14 row 1: genuine then planted, same id", func(t *testing.T) {
		f := newBSFixture(t)
		genuine := f.login(bsChromeUA)
		idA := bsSessionID(genuine.Session)
		rec := f.do(http.MethodGet, bsValidatePath, nil, "",
			cookiePair(sess(genuine.Session), sess(idA+".plantedsecretxA")), false)
		bsAssertPlantedRefusal(t, rec, "row 1")
		bsAssertCleared(t, rec, bsSessionCookie, "row 1")
		bsAssertResent(t, rec, bsSessionCookie, genuine.Session, "row 1")
		require.LessOrEqual(t, f.compares.Load(), int64(2), "row 1: at most 2 compares")
	})

	t.Run("D-14 row 2: planted then genuine, same id — order does not matter", func(t *testing.T) {
		f := newBSFixture(t)
		genuine := f.login(bsChromeUA)
		idA := bsSessionID(genuine.Session)
		rec := f.do(http.MethodGet, bsValidatePath, nil, "",
			cookiePair(sess(idA+".plantedsecretxA"), sess(genuine.Session)), false)
		bsAssertPlantedRefusal(t, rec, "row 2")
		bsAssertCleared(t, rec, bsSessionCookie, "row 2")
		bsAssertResent(t, rec, bsSessionCookie, genuine.Session, "row 2")
		require.LessOrEqual(t, f.compares.Load(), int64(2), "row 2: at most 2 compares")
	})

	t.Run("D-14 row 3: two valid cookies are refused as ambiguous — clear only", func(t *testing.T) {
		f := newBSFixture(t)
		a := f.login(bsChromeUA)
		b := f.login(bsSafariUA)
		rec := f.do(http.MethodGet, bsValidatePath, nil, "",
			cookiePair(sess(a.Session), sess(b.Session)), false)
		bsAssertPlantedRefusal(t, rec, "row 3")
		bsAssertCleared(t, rec, bsSessionCookie, "row 3")
		bsAssertNoResent(t, rec, bsSessionCookie, a.Session, "row 3")
		bsAssertNoResent(t, rec, bsSessionCookie, b.Session, "row 3")
	})

	t.Run("D-14 row 4: legacy unprefixed genuine plus planted", func(t *testing.T) {
		// The legacy fixture crafts config.json's single-slot sign-in; the
		// legacy cookie value is the raw token (no id prefix), and the set
		// entry is derived from its hash. The genuine token is re-sent with
		// ITS original expiry — issued 2 h ago, so about 22 h remain (not the
		// fresh-login window the other rows assert).
		token := bsSessionToken(t)
		f, storedHash := bsNewLegacyFixture(t, token, time.Now().Add(-2*time.Hour))
		derivedID := bsLegacyDerivedID(storedHash)
		rec := f.do(http.MethodGet, bsValidatePath, nil, "",
			cookiePair(sess(token), sess(derivedID+".plantedsecretxA")), false)
		bsAssertPlantedRefusal(t, rec, "row 4")
		resent := false
		for _, c := range bsSetCookies(t, rec, bsSessionCookie) {
			remaining := c.Expires.Sub(time.Now()).Seconds()
			if c.Value == token && remaining > 79_000 && remaining <= 79_400 {
				resent = true
			}
		}
		require.True(t, resent,
			"row 4: the legacy genuine cookie is re-sent with its original (≈22 h remaining) expiry")
		require.LessOrEqual(t, f.compares.Load(), int64(2), "row 4: at most 2 compares")
	})

	t.Run("D-14 row 5: five candidates over budget — clear only", func(t *testing.T) {
		f := newBSFixture(t)
		genuine := f.login(bsChromeUA)
		others := []*bsJar{f.login(bsSafariUA), f.login(bsFirefoxUA), f.login(""), f.login("")}
		parts := []string{}
		for _, o := range others {
			parts = append(parts, sess(bsSessionID(o.Session)+".junksecretAAAA"))
		}
		parts = append(parts, sess(genuine.Session)) // genuine last
		rec := f.do(http.MethodGet, bsValidatePath, nil, "",
			map[string]string{"Cookie": strings.Join(parts, "; ")}, false)
		bsAssertPlantedRefusal(t, rec, "row 5")
		bsAssertCleared(t, rec, bsSessionCookie, "row 5")
		bsAssertNoResent(t, rec, bsSessionCookie, genuine.Session, "row 5")
		require.LessOrEqual(t, f.compares.Load(), int64(4),
			"row 5: over the budget the guard refuses — 0 compares is correct, never more than 4")
	})

	t.Run("D-14 row 5b: four candidates at the budget — genuine re-sent, exactly 4 compares", func(t *testing.T) {
		f := newBSFixture(t)
		genuine := f.login(bsChromeUA)
		others := []*bsJar{f.login(bsSafariUA), f.login(bsFirefoxUA), f.login("")}
		parts := []string{}
		for _, o := range others {
			parts = append(parts, sess(bsSessionID(o.Session)+".junksecretAAAA"))
		}
		parts = append(parts, sess(genuine.Session)) // genuine last, 4 candidates
		rec := f.do(http.MethodGet, bsValidatePath, nil, "",
			map[string]string{"Cookie": strings.Join(parts, "; ")}, false)
		bsAssertPlantedRefusal(t, rec, "row 5b")
		bsAssertResent(t, rec, bsSessionCookie, genuine.Session, "row 5b")
		require.Equal(t, int64(4), f.compares.Load(),
			"row 5b: exactly the budget's compares ran when verification really runs")
	})

	// Q12: the store clock hook exists, but does not control this decision.
	// Team B 7 Dec 11:36Z rejects a wall-clock boundary substitute: keep this loud
	// until the backend exposes the planted re-send clock itself.
	t.Run("D-14 row 6: expiry during verify", func(t *testing.T) {
		t.Fatal("BLOCKED: planted re-send clock not controllable — middleware/planted_cookie.go:390 passes " +
			"private plantedResendNow (time.Now), not BrowserSessionNow; a planted re-send clock hook is missing — " +
			"required by the expiry-during-verification decision point in D-14 rows 6 and 6b / FR-086 (order 6); owner: backend lead")
	})

	t.Run("D-14 row 7: two copies of the same genuine value are one candidate", func(t *testing.T) {
		// CA Q3: verification deduplicates values; occurrence-count detection
		// still clears/refuses the request (ADR-094 FR-015).
		f := newBSFixture(t)
		genuine := f.login(bsChromeUA)
		for _, probe := range []struct{ method, path string }{
			{http.MethodGet, bsValidatePath},
			{http.MethodPost, bsOthersPath},
		} {
			t.Run(probe.method, func(t *testing.T) {
				f.resetCompares()
				rec := f.do(probe.method, probe.path, nil, "",
					cookiePair(sess(genuine.Session), sess(genuine.Session)), false)
				bsAssertPlantedRefusal(t, rec, "row 7")
				bsRequireFullSessionClearSet(t, rec, probe.path)
				bsRequireOriginalCookieExpiry(t, f, genuine, rec)
				require.Equal(t, int64(1), f.comparesSince(), "two equal copies cost exactly one verification")
			})
		}
	})
}
