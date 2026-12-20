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
	res := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, what)
}

// laneCAssertSignedOut asserts one browser no longer authenticates.
func laneCAssertSignedOut(t *testing.T, b *laneCBrowser, what string) {
	t.Helper()
	res := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusUnauthorized, what)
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

	// The sign-in-file write failing (C-1 item 2, scenario row): the password
	// still changes, A, B and the script answer 401, and the ended entries
	// stay in the file until the next successful write. The FR-099 seam
	// (browser_sessions_seams_test.go) fails only the sign-in-file write and
	// leaves config.json writes alone — a read-only home cannot express this
	// variant (it fails both). On release the seam is nil: the row dies at
	// its nil check with t.Fatal("BLOCKED: …").
	t.Run("the sign-in-file write failing still ends every sign-in", func(t *testing.T) {
		if laneCBrowserSessionsWriteFailSeam == nil {
			t.Fatal("BLOCKED: the FR-099 write-failure seam for browser_sessions.json (fail only the sign-in-file write; config.json writes alone) not implemented on release - spec C-1 item 2, Scenario: A password change ends every sign-in, order 32")
		}
		srv, home, a, b, scriptToken := newBoard(t)
		ctrl := laneCArmedWriteFail(t)
		ctrl.setFailing(true) // arming installs the hook with failing=false; the change's sign-in-file write must fail (BE report 5a-2)

		// A changes the password with the correct current password; only the
		// sign-in-file write fails (C-1 item 2: the password still changes).
		res := laneCChangePassword(t, a, laneCPassword, laneCNewPassword)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK,
			"the password still changes when only the sign-in-file write failed (C-1 item 2)")

		// A, B and the script answer 401: every sign-in and app token ended.
		laneCAssertSignedOut(t, a, "A's sign-in is ended by the change (FR-083)")
		laneCAssertSignedOut(t, b, "B's sign-in is ended by the change (FR-083)")
		resScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
		defer resScript.Body.Close()
		laneCRequireStatus(t, resScript, http.StatusUnauthorized,
			"the app token is ended by the password change (FR-083)")

		// The ended entries stay in the file until the next successful write
		// (C-1 item 1, accepted risk).
		ids := laneCSessionIDs(t, home, laneCUsername)
		require.Contains(t, ids, "aaaaaaaaaaaaaaaa", "A's entry stays in the file until the next successful write")
		require.Contains(t, ids, "bbbbbbbbbbbbbbbb", "B's entry stays in the file until the next successful write")
		require.GreaterOrEqual(t, ctrl.Attempts(), 1, "the seam saw the change's failed sign-in-file write")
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

	// The race, both orders (R3-CRIT-001). Each row drives the FR-091
	// registry-lock barrier (browser_sessions_seams_test.go): one operation
	// is staged while it holds the session registry lock, the other fires
	// while the lock is held, then the staged one is released. On release the
	// seam is nil: each row dies at its nil check with t.Fatal("BLOCKED: …").
	// The expected outcomes are the Scenario Outline's.
	t.Run("C's sign-in holds the registry lock first", func(t *testing.T) {
		if laneCRegistryLockBarrierSeam == nil {
			t.Fatal("BLOCKED: the FR-091 registry-lock barrier (stage C's sign-in while it holds the registry lock) not implemented on release - spec C-1 item 2, Scenario Outline: A sign-in racing a password change never survives it, R3-CRIT-001, order 32")
		}
		srv, home, a, b, scriptToken := newBoard(t)

		inLock := make(chan struct{})
		resume := make(chan struct{})
		stop := laneCRegistryLockBarrierSeam("sign-in", func() <-chan struct{} {
			close(inLock)
			return resume
		})
		t.Cleanup(stop)

		// C signs in with the old password and stages under the registry lock.
		cDone := make(chan *laneCLoginAttempt, 1)
		go func() { cDone <- laneCTryLogin(t, srv) }()
		select {
		case <-inLock:
		case <-time.After(10 * time.Second):
			t.Fatal("C's sign-in never reached the registry-lock barrier")
		}

		// The password change fires while C holds the lock; it must wait
		// (C-1 item 2: both operations hold the registry lock for their whole
		// operation).
		chgDone := make(chan int, 1)
		go func() {
			res := laneCChangePassword(t, a, laneCPassword, laneCNewPassword)
			defer res.Body.Close()
			chgDone <- res.StatusCode
		}()
		select {
		case code := <-chgDone:
			t.Fatalf("the password change answered %d while C's sign-in still held the registry lock", code)
		default:
		}

		// Release C: it finishes first (200, in the set), then the change
		// ends every sign-in — C's fresh one included.
		close(resume)
		c := <-cDone
		require.Equal(t, http.StatusOK, c.status, "C's sign-in completed while it held the registry lock")
		chg := <-chgDone
		require.Equal(t, http.StatusOK, chg, "the password change succeeds after C's sign-in")

		// C answered 200 and was then ended: its cookie answers 401.
		require.NotEmpty(t, c.browser.session, "C's completed sign-in issued a session cookie")
		resC := c.browser.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer resC.Body.Close()
		laneCRequireStatus(t, resC, http.StatusUnauthorized, "C's fresh sign-in was then ended by the change (R3-CRIT-001)")

		// A and B are ended too; the app token is gone; the file holds no
		// sign-in (the change wrote the file without every id).
		laneCAssertSignedOut(t, a, "A's sign-in is ended by the change")
		laneCAssertSignedOut(t, b, "B's sign-in is ended by the change")
		resScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
		defer resScript.Body.Close()
		laneCRequireStatus(t, resScript, http.StatusUnauthorized, "the app token is ended by the change (FR-083)")
		require.Empty(t, laneCSessionIDs(t, home, laneCUsername),
			"no entry for C exists — the change's write removed every sign-in, C's included")

		// After the change no browser sign-in made with the old password
		// answers 200 (the Outline's Then).
		late := laneCTryLogin(t, srv)
		require.Equal(t, http.StatusUnauthorized, late.status,
			"a browser sign-in with the old password after the change answers 401")
	})

	t.Run("the password change holds the lock first", func(t *testing.T) {
		if laneCRegistryLockBarrierSeam == nil {
			t.Fatal("BLOCKED: the FR-091 registry-lock barrier (stage the password change while it holds the registry lock) not implemented on release - spec C-1 item 2, Scenario Outline: A sign-in racing a password change never survives it, R3-CRIT-001, order 32")
		}
		srv, home, a, b, scriptToken := newBoard(t)

		inLock := make(chan struct{})
		resume := make(chan struct{})
		stop := laneCRegistryLockBarrierSeam("password-change", func() <-chan struct{} {
			close(inLock)
			return resume
		})
		t.Cleanup(stop)

		// The change stages under the registry lock.
		chgDone := make(chan int, 1)
		go func() {
			res := laneCChangePassword(t, a, laneCPassword, laneCNewPassword)
			defer res.Body.Close()
			chgDone <- res.StatusCode
		}()
		select {
		case <-inLock:
		case <-time.After(10 * time.Second):
			t.Fatal("the password change never reached the registry-lock barrier")
		}

		// C signs in with the old password while the change holds the lock;
		// its sign-in must wait for the lock.
		cDone := make(chan *laneCLoginAttempt, 1)
		go func() { cDone <- laneCTryLogin(t, srv) }()
		select {
		case att := <-cDone:
			t.Fatalf("C's sign-in answered %d while the password change still held the registry lock", att.status)
		default:
		}

		// Release the change: it ends every sign-in and writes the new
		// password; C then takes the lock and checks the password.
		close(resume)
		chg := <-chgDone
		require.Equal(t, http.StatusOK, chg, "the password change completes first")
		c := <-cDone
		require.Equal(t, http.StatusUnauthorized, c.status,
			"C's sign-in answers 401 (wrong password) after the change (R3-CRIT-001)")
		// C's refusal is a LOGIN's wrong-password answer, which stays today's
		// "invalid credentials" (rest_auth.go::HandleLogin); the spec's
		// 401 "current password is incorrect" (spec line 273) is the
		// CHANGE-password path's text, not the login path's (BE report 5b).
		require.Contains(t, c.body, "invalid credentials",
			"C's refusal is today's login wrong-password answer, unchanged")
		require.Empty(t, c.browser.session, "the refused sign-in issued no session cookie")

		// No entry for C exists; A, B and the script are ended by the change.
		require.Empty(t, laneCSessionIDs(t, home, laneCUsername),
			"no entry for C exists in browser_sessions.json")
		laneCAssertSignedOut(t, a, "A's sign-in is ended by the change")
		laneCAssertSignedOut(t, b, "B's sign-in is ended by the change")
		resScript := laneCBearerGet(t, srv, scriptToken, "/api/v1/user-context")
		defer resScript.Body.Close()
		laneCRequireStatus(t, resScript, http.StatusUnauthorized, "the app token is ended by the change (FR-083)")
	})
}
