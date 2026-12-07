// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — the sign-in set's user-visible
// behaviour: several browsers at once, Sign out ending only this browser, the
// password change ending every sign-in and app token, and the #1595
// REST-driver jar scenarios.
//
// RED author: qa-lead. Oracles: signed-in-browsers-spec.md US-7 acceptance
// scenarios 1, 3, 4; the BDD scenarios "Signing in on a second browser keeps
// the first", "Sign out ends only this browser", "A password change ends every
// sign-in", "A REST driver's cookie sign-in survives a browser sign-in…",
// "An app token survives a browser sign-in below the token cap…"; founder
// Q2 A (Sign out ends this browser only).

import (
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// ---------------------------------------------------------------------------
// Order 1 — TestBrowserSessions_SecondSignInKeepsFirst
// BDD: Signing in on a second browser keeps the first (US-7 AS1).
// ---------------------------------------------------------------------------

// TestBrowserSessions_SecondSignInKeepsFirst signs browser A in, then the same
// person in on browser B, and requires BOTH to keep making authenticated
// requests. The oracle is the acceptance scenario itself: "an authenticated
// request from A answers 200 and one from B answers 200".
func TestBrowserSessions_SecondSignInKeepsFirst(t *testing.T) {
	f := newBSFixture(t)

	jarA := f.login("") // browser A
	jarB := f.login("") // browser B, same person

	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jarA, "", nil, false),
		"browser A after browser B signed in")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jarB, "", nil, false),
		"browser B")
}

// ---------------------------------------------------------------------------
// Order 17a — TestLogout_EndsOnlyThisBrowser
// BDD: Sign out ends only this browser (US-7 AS3; founder Q2 A).
// ---------------------------------------------------------------------------

// TestLogout_EndsOnlyThisBrowser: browsers A and B are signed in; A sends
// POST /auth/logout; then A's next authenticated request answers 401 and B's
// answers 200, and a script holding a bearer token keeps working (FR-087:
// ending browsers does not touch app tokens).
func TestLogout_EndsOnlyThisBrowser(t *testing.T) {
	f := newBSFixture(t)

	jarA := f.login("")
	jarB := f.login("")
	script := f.login("") // its Bearer is the script's app token

	// Precondition — both browsers and the script's bearer are live before
	// Sign out. On the pre-#1096 single slot this fails HERE, which is the
	// missing behaviour the spec bans (US-7 AS1), not a harness bug.
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jarA, "", nil, false), "precondition: browser A")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jarB, "", nil, false), "precondition: browser B")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
		"precondition: script bearer")

	rec := f.do(http.MethodPost, "/api/v1/auth/logout", jarA, "", nil, true)
	require.Equal(t, http.StatusNoContent, rec.Code, "logout must answer 204: %s", rec.Body.String())

	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jarA, "", nil, false), "browser A after Sign out")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jarB, "", nil, false), "browser B after A's Sign out")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
		"script bearer after A's Sign out (app tokens are not touched, FR-087)")
}

// ---------------------------------------------------------------------------
// Order 17b — TestChangePassword_EndsAllBrowsersAndTokens
// BDD: A password change ends every sign-in (US-7 AS4; FR-083, local mode).
// ---------------------------------------------------------------------------

// TestChangePassword_EndsAllBrowsersAndTokens: local mode, browsers A and B
// signed in and a script holding an app token from POST /auth/login; A changes
// the password; then A, B and the script are all refused 401.
func TestChangePassword_EndsAllBrowsersAndTokens(t *testing.T) {
	f := newBSFixture(t)
	f.t.Cleanup(config.SetEdition(config.EditionCore)) // local mode, pinned

	jarA := f.login("")
	jarB := f.login("")
	script := f.login("")

	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jarA, "", nil, false), "precondition: browser A")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jarB, "", nil, false), "precondition: browser B")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
		"precondition: script bearer")

	rec := f.do(http.MethodPost, "/api/v1/auth/change-password", jarA,
		`{"current_password":"`+bsPassword+`","new_password":"BS-NewPassw0rd-2"}`, nil, true)
	require.Equal(t, http.StatusOK, rec.Code, "password change must succeed: %s", rec.Body.String())

	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jarA, "", nil, false), "browser A after the password change")
	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jarB, "", nil, false), "browser B after the password change")
	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
		"script bearer after the password change (app tokens end too, FR-083)")
}

// ---------------------------------------------------------------------------
// Order 21a — TestLogin_REST1595CookieJars
// BDD: A REST driver's cookie sign-in survives a browser sign-in (#1595).
// ---------------------------------------------------------------------------

// TestLogin_REST1595CookieJars reproduces #1595: a REST driver signs in by
// POST /auth/login and keeps its session and CSRF cookies in its own jar; the
// same person then signs in on a browser (a second, separate jar); the driver
// signs in again. After EVERY step both the driver's cookie request and the
// browser's request answer 200.
func TestLogin_REST1595CookieJars(t *testing.T) {
	f := newBSFixture(t)

	// The REST driver: a plain POST /auth/login whose cookies are kept.
	driverRec := f.tryLogin(bsUsername, bsPassword, "omnipus-rest-driver/1.0")
	require.Equal(t, http.StatusOK, driverRec.Code, "driver login failed: %s", driverRec.Body.String())
	driver := &bsJar{}
	for _, c := range driverRec.Result().Cookies() {
		switch c.Name {
		case bsSessionCookie:
			driver.Session = c.Value
		case bsHTTPCSRFCookie, "__Host-csrf":
			driver.CSRF = c.Value
		}
	}
	require.NotEmpty(t, driver.Session, "driver must hold a session cookie")

	// Step 1: the browser signs in.
	browser := f.login("")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, driver, "", nil, false),
		"driver's cookie request after the browser signed in (#1595)")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, browser, "", nil, false), "browser")

	// Step 2: the driver signs in again.
	driverRec2 := f.tryLogin(bsUsername, bsPassword, "omnipus-rest-driver/1.0")
	require.Equal(t, http.StatusOK, driverRec2.Code, "driver's second login failed")
	driver2 := &bsJar{}
	for _, c := range driverRec2.Result().Cookies() {
		switch c.Name {
		case bsSessionCookie:
			driver2.Session = c.Value
		case bsHTTPCSRFCookie, "__Host-csrf":
			driver2.CSRF = c.Value
		}
	}
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, driver2, "", nil, false),
		"driver's cookie request after its own second sign-in")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, browser, "", nil, false),
		"browser after the driver's second sign-in (#1595)")
}

// ---------------------------------------------------------------------------
// Order 21b — TestLogin_BearerSurvivesBelowCap
// BDD: An app token survives a browser sign-in below the token cap, and the
// cap still holds (US-7 AS1 rider; FR-087; MAJ-009).
// ---------------------------------------------------------------------------

// TestLogin_BearerSurvivesBelowCap: a script holds a bearer token from
// POST /auth/login; the same person signs in on a browser through
// POST /auth/login with <stored> bearer tokens stored in total. D-table:
// stored 1 → 200 (below the cap), stored 9 → 200 (the login brings it to 10),
// stored 10 with the script's the oldest → 401 (today's MaxUserTokens cap
// evicts the oldest bearer token — unchanged by this package). Every browser
// sign-in made on the way must still be listed (FR-087: sign-ins and app
// tokens are two independent sets).
func TestLogin_BearerSurvivesBelowCap(t *testing.T) {
	f := newBSFixture(t)

	// One login = one stored bearer token + one browser sign-in.
	script := f.login("") // stored = 1

	t.Run("stored 1, below the cap", func(t *testing.T) {
		browser := f.login("") // brings the token set to 2
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
			"script bearer with 2 stored tokens")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, browser, "", nil, false), "the browser sign-in")
	})

	// Log in 7 more times: the token set now holds 9 (login 1's script token
	// is still the oldest — recordSuccess never evicts, append keeps order).
	for i := 0; i < 7; i++ {
		rec := f.tryLogin(bsUsername, bsPassword, "omnipus-filler/1.0")
		require.Equal(t, http.StatusOK, rec.Code, "filler login %d failed: %s", i, rec.Body.String())
	}

	var lastBrowser *bsJar
	t.Run("stored 9, the login brings it to 10", func(t *testing.T) {
		browser := f.login("") // token set reaches exactly 10
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
			"script bearer with exactly 10 stored tokens (the cap boundary)")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, browser, "", nil, false), "the browser sign-in")
	})

	t.Run("stored 10, the script's token is the oldest", func(t *testing.T) {
		browser := f.login("") // the 11th mint evicts the OLDEST bearer token: the script's
		lastBrowser = browser
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
			"script bearer after the cap evicted the oldest token (today's cap, unchanged)")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, browser, "", nil, false), "the browser sign-in")
	})

	// The browser sign-ins are independent of the bearer cap: every sign-in
	// made above is still listed (FR-087).
	list := f.do(http.MethodGet, bsListPath, lastBrowser, "", nil, false)
	require.Equalf(t, http.StatusOK, list.Code,
		"GET /auth/browser-sessions must list the sign-ins independent of app tokens (got %d: %s)",
		list.Code, list.Body.String())
}

// TestLogin_FailedSaveKeepsState pins checkpoint 1's rule (order 20, scenario
// "A failed save of a new sign-in changes nothing"): a sign-in whose write
// fails changes NOTHING — the answer is a failed sign-in (500), memory,
// config.json and browser_sessions.json keep the previous state, and the
// bearer token the login would have minted is never added (existing app
// tokens are never lost). Both caps are reached first (10 sign-ins, 10 bearer
// tokens), and each of the two writes is made to fail in turn:
// browser_sessions.json via a directory at its path; config.json via a
// read-only home folder (the atomic write cannot create its temporary file).
func TestLogin_FailedSaveKeepsState(t *testing.T) {
	f := newBSFixture(t)

	// Reach both caps: every login stores one bearer token and one sign-in.
	var first *bsJar
	for i := 0; i < 10; i++ {
		rec := f.tryLogin(bsUsername, bsPassword, "cap-filler/1.0")
		require.Equalf(t, http.StatusOK, rec.Code, "cap login %d failed: %s", i+1, rec.Body.String())
		if i == 9 {
			first = &bsJar{}
			for _, c := range rec.Result().Cookies() {
				switch c.Name {
				case bsSessionCookie:
					first.Session = c.Value
				case bsHTTPCSRFCookie, "__Host-csrf":
					first.CSRF = c.Value
				}
			}
		}
	}
	require.NotEmpty(t, first.Session, "precondition: the tenth browser's cookie")
	cfgAtCaps := bsConfigDiskRaw(t, f.home)

	t.Run("browser_sessions.json write fails", func(t *testing.T) {
		stash := bsSessionsPath(f.home) + ".stash"
		require.NoError(t, os.Rename(bsSessionsPath(f.home), stash))
		require.NoError(t, os.Mkdir(bsSessionsPath(f.home), 0o700))
		rec := f.tryLogin(bsUsername, bsPassword, "")
		require.Equal(t, http.StatusInternalServerError, rec.Code,
			"a login whose browser-set write fails answers 500 like any failed sign-in (got %d: %s)",
			rec.Code, rec.Body.String())
		require.Equal(t, cfgAtCaps, bsConfigDiskRaw(t, f.home),
			"the failed sign-in must not touch config.json: no bearer token, no change at all")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, first, "", nil, false),
			"an earlier browser keeps working after the failed sign-in")
		require.NoError(t, os.Remove(bsSessionsPath(f.home)))
		require.NoError(t, os.Rename(stash, bsSessionsPath(f.home)))
	})

	t.Run("config.json write fails", func(t *testing.T) {
		// A read-only home: reads still work, no temporary file can be created,
		// so the config write fails. The store's write fails with it — the
		// previous state stays everywhere.
		require.NoError(t, os.Chmod(f.home, 0o555))
		rec := f.tryLogin(bsUsername, bsPassword, "")
		require.NoError(t, os.Chmod(f.home, 0o755)) // restore for cleanup and probes
		require.Equal(t, http.StatusInternalServerError, rec.Code,
			"a login whose config write fails answers 500 (got %d: %s)", rec.Code, rec.Body.String())
		require.Equal(t, cfgAtCaps, bsConfigDiskRaw(t, f.home),
			"the failed sign-in must not change config.json at all")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, first, "", nil, false),
			"an earlier browser keeps working after the failed sign-in")
	})
}
