package gateway

// browser_sessions_password_race_test.go — signed-in-browsers-spec.md, RED.
//
// Test Plan order 32: TestChangePassword_RacesSignIn — "A password change
// ends every sign-in (failure variants); A sign-in racing a password change
// never survives it" (C-1 "Ending is ordered" item 2, FR-083, R3-CRIT-001).
//
// Oracle (spec, never code):
//   - Wrong current password → 401 "current password is incorrect" as today,
//     nothing changed: every sign-in and app token still answers 200
//     (C-1 item 2 "a wrong current password changes nothing"; the password
//     scenario "with a wrong current password nothing changes and all three
//     still answer 200").
//   - A sign-in racing the change never survives it, both orders (Scenario
//     Outline "A sign-in racing a password change never survives it"):
//     C's sign-in holds the registry lock first → C answered 200 and was
//     then ended by the change, C's cookie answers 401; the change holds the
//     lock first → C's sign-in answers 401 (wrong password) and no entry for
//     C exists. Both operations hold the registry lock for their whole
//     operation (item 2; FR-083).
//   - The sign-in-file write failing: the password still changes, A, B and
//     the script answer 401, and the ended entries stay in the file until
//     the next successful write (C-1 item 1 accepted risk; scenario row).
//   - The config.json write failing: the answer is 500 as today, the
//     password and app tokens are unchanged, and every browser is signed
//     out; the person signs in with the old password (item 2; scenario row).
//
// RED on release: there is no browser set, so A's and B's pre-change 200s
// fail naming the missing set (FR-083/C-1 item 2). The barrier-dependent
// rows are t.Fatal("BLOCKED: …") naming the missing seam, per the brief —
// never t.Skip.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	laneCNewPassword   = "NewPass12345"   // the change's new password
	laneCWrongPassword = "WrongPass999xx" // a wrong current password
)

// laneCChangePassword posts the change-password form for b's session (the
// browser route carries CSRF, so the token goes with it).
func laneCChangePassword(t *testing.T, b *laneCBrowser, current, next string) *http.Response {
	t.Helper()
	return b.do(http.MethodPost, "/api/v1/auth/change-password", map[string]string{
		"current_password": current,
		"new_password":     next,
	}, true)
}

// laneCAssertSignedIn asserts one browser still authenticates (200 on the
// list) and closes the response.
func laneCAssertSignedIn(t *testing.T, b *laneCBrowser, what string) {
	t.Helper()
	laneCRequireStatus(t, b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false),
		http.StatusOK, what)
}

// laneCAssertSignedOut asserts one browser no longer authenticates.
func laneCAssertSignedOut(t *testing.T, b *laneCBrowser, what string) {
	t.Helper()
	laneCRequireStatus(t, b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false),
		http.StatusUnauthorized, what)
}

// TestChangePassword_RacesSignIn — order 32 (FR-083, C-1 item 2, R3-CRIT-001).
func TestChangePassword_RacesSignIn(t *testing.T) {
	// Board: A and B are browser sign-ins in browser_sessions.json; the
	// script holds an app token (app tokens are out of this package's cap
	// rules — FR-087). newBoard hands back every principal the rows need.
	newBoard := func(t *testing.T) (*httptest.Server, string, *laneCBrowser, *laneCBrowser, string) {
		t.Helper()
		home := t.TempDir()
		srv := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
		scriptToken := laneCFixtureBearerRaw(900) // laneCFixtureConfigWithBearer's "tokscript"
		entries := []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().UTC().Add(-1*time.Hour), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().UTC().Add(-30*time.Minute), "Safari on iPadOS", "tablet"),
		}
		laneCWriteSessionsFile(t, home, laneCUsername, entries)
		a := laneCBrowserFromEntry(t, srv, entries[0])
		b := laneCBrowserFromEntry(t, srv, entries[1])
		return srv, home, a, b, scriptToken
	}

	// Wrong current password: 401 "current password is incorrect", nothing
	// changed — all three still answer 200 (C-1 item 2).
	t.Run("a wrong current password changes nothing", func(t *testing.T) {
		srv, home, a, b, scriptToken := newBoard(t)

		// Pre-checks: all three principals are live. RED on release: the
		// browser set does not exist, so A and B answer 401 here — the
		// failure names the missing set (FR-083).
		laneCAssertSignedIn(t, a, "A must be live before the refused change (FR-083)")
		laneCAssertSignedIn(t, b, "B must be live before the refused change (FR-083)")
		resPreScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
		laneCRequireStatus(t, resPreScript, http.StatusOK, "the script's app token must be live before the change")
		resPreScript.Body.Close()

		res := laneCChangePassword(t, a, laneCWrongPassword, laneCNewPassword)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusUnauthorized, "a wrong current password must be refused")
		require.Contains(t, laneCReadBody(t, res), "current password is incorrect",
			"the wrong-password body is today's text, unchanged (FR-083)")

		// Nothing changed: every sign-in and app token still answers 200.
		laneCAssertSignedIn(t, a, "a refused change must leave A signed in")
		laneCAssertSignedIn(t, b, "a refused change must leave B signed in")
		resScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
		defer resScript.Body.Close()
		laneCRequireStatus(t, resScript, http.StatusOK, "a refused change must leave the app token live")

		// And the sign-ins file still holds both entries.
		require.Len(t, laneCSessionIDs(t, home, laneCUsername), 2,
			"a refused change must not touch the sign-in file")
	})

	// The sign-in-file write failing (C-1 item 1 accepted risk, scenario
	// row): the password still changes, A, B and the script answer 401, and
	// the ended entries stay in the file until the next successful write.
	// This needs a seam that fails only the sign-in-file write while the
	// config.json write succeeds — a read-only home fails both, so it cannot
	// express this variant. No such seam exists on release.
	t.Run("the sign-in-file write failing still ends every sign-in", func(t *testing.T) {
		t.Fatal("BLOCKED: no seam to fail only the browser_sessions.json write (FR-099 write-failure hook) — " +
			"required by Test Plan order 32 / C-1 item 1 accepted risk; expected: the password still changes, " +
			"A, B and the script answer 401, the ended entries stay in the file until the next successful write")
	})

	// The config.json write failing (item 2, scenario row): the answer is
	// 500 as today, the password and app tokens are unchanged, and every
	// browser is signed out; the person signs in with the old password.
	// Runnable without a seam: a read-only home fails the config.json write.
	t.Run("the config.json write failing signs every browser out and keeps the old password", func(t *testing.T) {
		srv, home, a, b, scriptToken := newBoard(t)

		laneCAssertSignedIn(t, a, "A must be live before the change (RED on release: no set, FR-083)")
		laneCAssertSignedIn(t, b, "B must be live before the change (RED on release: no set, FR-083)")

		// Fail every config.json write: read-only home directory.
		require.NoError(t, os.Chmod(home, 0o500), "must be able to make the home read-only")
		t.Cleanup(func() { _ = os.Chmod(home, 0o700) })

		res := laneCChangePassword(t, a, laneCPassword, laneCNewPassword)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusInternalServerError,
			"a change whose config.json write failed must answer 500 as today (C-1 item 2)")

		// Every browser is signed out even though the write failed; the app
		// token and the password are unchanged.
		laneCAssertSignedOut(t, a, "A must be signed out even on the failing change (C-1 item 2)")
		laneCAssertSignedOut(t, b, "B must be signed out even on the failing change (C-1 item 2)")
		resScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
		defer resScript.Body.Close()
		laneCRequireStatus(t, resScript, http.StatusOK,
			"the app token must be unchanged when the config.json write failed")

		// The person signs in with the old password.
		require.NoError(t, os.Chmod(home, 0o700), "must restore the home for the re-sign-in")
		reSign := laneCLogin(t, srv) // laneCPassword is the old (still current) password
		laneCAssertSignedIn(t, reSign, "the old password must still sign in after the failed change")
	})

	// The race, both orders (R3-CRIT-001). Each needs a barrier that holds
	// the registry lock while the other operation is fully staged; no such
	// hook exists on release. The expected outcomes are the Scenario
	// Outline's, written here so the GREEN implementer inherits the oracle.
	t.Run("C's sign-in holds the registry lock first", func(t *testing.T) {
		t.Fatal("BLOCKED: no registry-lock barrier hook to stage C's sign-in under the lock (FR-091 lock hooks) — " +
			"required by Test Plan order 32 / R3-CRIT-001; expected: C's sign-in answered 200 and was then " +
			"ended by the change; C's cookie answers 401")
	})

	t.Run("the password change holds the lock first", func(t *testing.T) {
		t.Fatal("BLOCKED: no registry-lock barrier hook to stage the change under the lock (FR-091 lock hooks) — " +
			"required by Test Plan order 32 / R3-CRIT-001; expected: C's sign-in answers 401 (wrong password) " +
			"and no entry for C exists in browser_sessions.json")
	})
}
