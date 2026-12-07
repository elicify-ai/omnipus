// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — order 7:
// TestBrowserSessions_CrossSiteCookie. The cross-site read defense over the
// sign-in set, Dataset D-15, driven with the headers the guard reads
// (Sec-Fetch-Site: cross-site with a subresource Sec-Fetch-Dest).
//
// RED author: qa-lead. Oracles: Dataset D-15 and the BDD scenario outline
// "The cross-site read defense covers new and legacy cookies"; "refused"
// means the cookie is not evaluated (zero bcrypt compares), no cookie is
// re-sent, and the request continues as if it had no cookie; the dest set is
// `middleware.crossSiteSubresourceDests` (image, style, script, font, audio,
// video, track, object, embed, iframe, frame); row 6 pins R2-MAJ-007 (today's
// PlantedCookieGuard behaviour, unchanged). Expected outcomes come from the
// dataset, never from the code.

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fetchMeta renders the two Fetch Metadata headers the guard reads.
func fetchMeta(site, dest string) map[string]string {
	return map[string]string{"Sec-Fetch-Site": site, "Sec-Fetch-Dest": dest}
}

// TestBrowserSessions_CrossSiteCookie drives D-15 rows 1–10 through the real
// chain (PlantedCookieGuard first) and the real routes.
func TestBrowserSessions_CrossSiteCookie(t *testing.T) {
	t.Run("D-15 row 1: cross-site image with a new cookie is refused", func(t *testing.T) {
		f := newBSFixture(t)
		f.login(bsChromeUA) // the cookie is live; the guard must refuse without evaluating it
		rec := f.do(http.MethodGet, bsValidatePath, nil, "",
			fetchMeta("cross-site", "image"), false)
		require.Equal(t, http.StatusUnauthorized, rec.Code,
			"row 1: refused → 401 (got %d: %s)", rec.Code, rec.Body.String())
		require.Equal(t, int64(0), f.compares.Load(),
			"row 1: refused means the cookie is not evaluated — zero bcrypt compares")
		require.Empty(t, bsSetCookies(t, rec, bsSessionCookie),
			"row 1: refused means no cookie is re-sent and no clear set is added")
	})

	t.Run("D-15 row 2: cross-site script is refused", func(t *testing.T) {
		f := newBSFixture(t)
		f.login(bsChromeUA)
		rec := f.do(http.MethodGet, bsValidatePath, nil, "", fetchMeta("cross-site", "script"), false)
		require.Equal(t, http.StatusUnauthorized, rec.Code, "row 2: refused → 401 (got %d)", rec.Code)
		require.Equal(t, int64(0), f.compares.Load(), "row 2: zero compares")
	})

	t.Run("D-15 row 3: cross-site iframe and frame are refused (the WebKit case)", func(t *testing.T) {
		f := newBSFixture(t)
		f.login(bsChromeUA)
		for _, dest := range []string{"iframe", "frame"} {
			rec := f.do(http.MethodGet, bsValidatePath, nil, "", fetchMeta("cross-site", dest), false)
			require.Equalf(t, http.StatusUnauthorized, rec.Code,
				"row 3 (%s): refused → 401 (got %d: %s)", dest, rec.Code, rec.Body.String())
		}
		require.Equal(t, int64(0), f.compares.Load(), "row 3: zero compares")
	})

	t.Run("D-15 row 4: a legacy cookie is refused cross-site too", func(t *testing.T) {
		token := bsSessionToken(t)
		f, _ := bsNewLegacyFixture(t, token, time.Now().Add(-2*time.Hour))
		rec := f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "",
			fetchMeta("cross-site", "image"), false)
		require.Equal(t, http.StatusUnauthorized, rec.Code,
			"row 4: the legacy cookie is refused cross-site → 401 (got %d: %s)",
			rec.Code, rec.Body.String())
		require.Equal(t, int64(0), f.compares.Load(), "row 4: zero compares")
	})

	t.Run("D-15 row 5: cross-site image on an optional-auth route is served anonymous", func(t *testing.T) {
		f := newBSFixture(t)
		jar := f.login(bsChromeUA)
		f.resetCompares()
		rec := f.do(http.MethodGet, "/api/v1/state", jar, "", fetchMeta("cross-site", "image"), false)
		require.Equal(t, http.StatusOK, rec.Code,
			"row 5: refused on the optional-auth route means served as anonymous → 200 (got %d: %s)",
			rec.Code, rec.Body.String())
		require.Equal(t, int64(0), f.compares.Load(), "row 5: zero compares")
		bsRequireStateSignedIn(t, rec, false)
	})

	t.Run("D-15 row 6: cross-site with a planted duplicate — the clear set is sent, zero compares", func(t *testing.T) {
		// R2-MAJ-007: today's behaviour, unchanged — PlantedCookieGuard
		// appends the clear set before genuineSessionResend; the route
		// answers 401 planted_cookie_cleared.
		f := newBSFixture(t)
		genuine := f.login(bsChromeUA)
		idA := bsSessionID(genuine.Session)
		rec := f.do(http.MethodGet, bsValidatePath, nil, "",
			map[string]string{
				"Sec-Fetch-Site": "cross-site",
				"Sec-Fetch-Dest": "image",
				"Cookie":         bsSessionCookie + "=" + genuine.Session + "; " + bsSessionCookie + "=" + idA + ".plantedsecretxB",
			}, false)
		require.Equal(t, http.StatusUnauthorized, rec.Code,
			"row 6: the planted-cookie refusal (got %d: %s)", rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "planted_cookie_cleared",
			"row 6: code planted_cookie_cleared: %s", rec.Body.String())
		bsAssertCleared(t, rec, bsSessionCookie, "row 6")
		require.Equal(t, int64(0), f.compares.Load(),
			"row 6: zero bcrypt comparisons — the cross-site guard refuses before recovery verifies")
	})

	t.Run("D-15 row 7: same-origin is the positive control", func(t *testing.T) {
		f := newBSFixture(t)
		jar := f.login(bsChromeUA)
		rec := f.do(http.MethodGet, bsValidatePath, jar, "", fetchMeta("same-origin", "empty"), false)
		require.Equal(t, http.StatusOK, rec.Code, "row 7: the check can pass → 200 (got %d: %s)",
			rec.Code, rec.Body.String())
	})

	t.Run("D-15 row 8: cross-site top-level navigation is not refused by this guard", func(t *testing.T) {
		f := newBSFixture(t)
		jar := f.login(bsChromeUA)
		hdr := fetchMeta("cross-site", "document")
		hdr["Sec-Fetch-Mode"] = "navigate"
		rec := f.do(http.MethodGet, "/api/v1/state", jar, "", hdr, false)
		require.Equal(t, http.StatusOK, rec.Code,
			"row 8: a route that permits navigation is not refused by the subresource guard (got %d: %s)",
			rec.Code, rec.Body.String())
		bsRequireStateSignedIn(t, rec, true)
	})

	t.Run("D-15 row 9: cross-site fetch (dest empty) is not refused by this guard", func(t *testing.T) {
		f := newBSFixture(t)
		jar := f.login(bsChromeUA)
		rec := f.do(http.MethodGet, bsValidatePath, jar, "", fetchMeta("cross-site", "empty"), false)
		require.Equal(t, http.StatusOK, rec.Code,
			"row 9: SameSite=Strict and CSRF stand; this guard does not refuse dest empty (got %d: %s)",
			rec.Code, rec.Body.String())
	})

	t.Run("D-15 row 10: no Fetch Metadata headers — today's behaviour", func(t *testing.T) {
		f := newBSFixture(t)
		jar := f.login(bsChromeUA)
		rec := f.do(http.MethodGet, bsValidatePath, jar, "", nil, false)
		require.Equal(t, http.StatusOK, rec.Code,
			"row 10: an old browser without Fetch Metadata is not refused (SameSite=Strict stands; got %d: %s)",
			rec.Code, rec.Body.String())
	})
}
