// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — order 32:
// TestChangePassword_RacesSignIn. The local-mode password change ends every
// sign-in and app token; its failure variants and the two serialized orders
// of a sign-in racing it.
//
// RED author: qa-lead. Oracles: the BDD scenario "A password change ends
// every sign-in" (its three failure variants), the scenario outline "A
// sign-in racing a password change never survives it" (both example orders),
// C-1 "Ending is ordered" item 2 via the grill records R3-CRIT-001 (sign-in
// and password change hold the session registry lock for their whole
// operation; wrong current password changes nothing) and R4-MIN-001 (wrong
// current password stays 401 "current password is incorrect"), FR-083 (local
// mode), FR-095. Expected outcomes come from the spec, never from the code.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// TestChangePassword_RacesSignIn runs the password-change failure variants
// and the two race orders. Local mode is pinned for the whole test (FR-083:
// local mode only).
func TestChangePassword_RacesSignIn(t *testing.T) {
	newFixture := func(t *testing.T) (*bsFixture, *bsJar, *bsJar, *bsJar) {
		t.Helper()
		f := newBSFixture(t)
		t.Cleanup(config.SetEdition(config.EditionCore)) // local mode, pinned
		a := f.login(bsChromeUA)
		b := f.login(bsSafariUA)
		script := f.login("") // its bearer is the script's app token
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, a, "", nil, false), "precondition: browser A")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "precondition: browser B")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
			"precondition: script bearer")
		return f, a, b, script
	}

	changeWith := func(t *testing.T, f *bsFixture, a *bsJar, current, newPW string) *httptest.ResponseRecorder {
		t.Helper()
		return f.do(http.MethodPost, "/api/v1/auth/change-password", a,
			`{"current_password":"`+current+`","new_password":"`+newPW+`"}`, nil, true)
	}

	t.Run("wrong current password changes nothing (stays 401)", func(t *testing.T) {
		f, a, b, script := newFixture(t)
		rec := changeWith(t, f, a, "Definitely-Not-The-Password", "BS-NewPassw0rd-2")
		require.Equal(t, http.StatusUnauthorized, rec.Code,
			"R4-MIN-001: a wrong current password answers 401, not 403 (got %d: %s)",
			rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "current password is incorrect",
			"the 401 names the wrong current password (R4-MIN-001)")

		// Nothing changed: all three still answer 200.
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, a, "", nil, false), "browser A")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "browser B")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
			"script bearer")
		// The password itself is unchanged: the old one still signs in.
		login := f.tryLogin(bsUsername, bsPassword, "")
		require.Equal(t, http.StatusOK, login.Code, "the old password still signs in: %s", login.Body.String())
	})

	t.Run("config.json write fails — 500, sign-ins end, script and old password survive", func(t *testing.T) {
		f, a, b, script := newFixture(t)
		// The fault: a read-only home. Reads work; no temporary file can be
		// created, so the config write (the password hash) fails — and with
		// it the whole change. The sign-ins still end: the change refuses
		// them in memory first (R3-CRIT-001), so a failed file write never
		// resurrects a sign-in.
		require.NoError(t, os.Chmod(f.home, 0o555))
		t.Cleanup(func() { _ = os.Chmod(f.home, 0o755) })
		rec := changeWith(t, f, a, bsPassword, "BS-NewPassw0rd-2")
		require.NoError(t, os.Chmod(f.home, 0o755))

		require.Equal(t, http.StatusInternalServerError, rec.Code,
			"a failed config write answers 500 (got %d: %s)", rec.Code, rec.Body.String())

		// A and B answer 401 although the change failed overall.
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, a, "", nil, false), "browser A")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "browser B")
		// The script's app token and the old password still work: config.json
		// kept the previous state.
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
			"script bearer survives the failed change")
		login := f.tryLogin(bsUsername, bsPassword, "")
		require.Equal(t, http.StatusOK, login.Code, "the old password still signs in: %s", login.Body.String())
		login = f.tryLogin(bsUsername, "BS-NewPassw0rd-2", "")
		require.Equal(t, http.StatusUnauthorized, login.Code,
			"the new password was never stored (the change failed): got %d", login.Code)
	})

	// The variant "instead the write of the sign-in file fails" — the
	// password still changes, A, B and the script answer 401, and A's and B's
	// entries stay in browser_sessions.json until the next successful write —
	// needs a fault that fails ONLY the sign-in file's write while config.json
	// still saves. Every filesystem fault strong enough to fail the atomic
	// rename destroys or covers the file whose contents the variant then
	// asserts. The spec prescribes the write-failure seam for exactly this
	// (integration tests: "failed saves through the write-failure seam",
	// FR-099). BLOCKED, never skipped.
	t.Run("sign-in file write fails — the password still changes", func(t *testing.T) {
		t.Fatal("BLOCKED: write-failure seam failing only the browser_sessions.json write not implemented — " +
			"required by FR-099 / the scenario 'A password change ends every sign-in' (order 32)")
	})

	t.Run("race order: C's sign-in holds the lock first, then the change ends it", func(t *testing.T) {
		// The scenario outline's first example order, serialized: C signs in
		// with the OLD password to completion; the password change then runs.
		// C's sign-in answered 200 and was then ended by the change.
		f, a, b, script := newFixture(t)
		c := f.login("") // C signs in with the old password, first
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, c, "", nil, false),
			"C's sign-in answered 200")
		resp := changeWith(t, f, a, bsPassword, "BS-NewPassw0rd-2")
		require.Equal(t, http.StatusOK, resp.Code, "the change succeeds: %s", resp.Body.String())
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, c, "", nil, false),
			"C's cookie answers 401 — the change ended the sign-in it had already accepted")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, a, "", nil, false), "browser A")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "browser B")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
			"the script's app token ends too (FR-083)")
	})

	t.Run("race order: the change holds the lock first, C's sign-in answers 401", func(t *testing.T) {
		// The scenario outline's second example order, serialized: the
		// password change completes; C then signs in with the OLD password —
		// refused, and no entry for C exists anywhere.
		f, a, _, _ := newFixture(t)
		resp := changeWith(t, f, a, bsPassword, "BS-NewPassw0rd-2")
		require.Equal(t, http.StatusOK, resp.Code, "the change succeeds: %s", resp.Body.String())
		login := f.tryLogin(bsUsername, bsPassword, "") // C signs in with the old password
		require.Equal(t, http.StatusUnauthorized, login.Code,
			"C's sign-in answers 401 (wrong password): got %d: %s", login.Code, login.Body.String())
		// No entry for C exists: the change ended every sign-in, and C's
		// refused sign-in stored nothing.
		require.Empty(t, bsDiskIDs(t, f.home),
			"no sign-in entry remains after the change — C's refused sign-in stored none")
	})

	// The barrier-driven interleavings themselves — a sign-in that has passed
	// its password check but not yet minted while the change clears the set,
	// and the reverse — need a seam that holds the session registry lock
	// between another operation's steps (the scenario's "test barriers"). No
	// HTTP-level lever can force those two interleavings deterministically.
	// BLOCKED, never skipped: required by C-1 item 2 / order 32.
	t.Run("both interleavings with barriers never let a sign-in survive", func(t *testing.T) {
		t.Fatal("BLOCKED: registry-lock barrier seam (hold the session registry lock between another operation's steps) not implemented — " +
			"required by C-1 item 2 / the scenario outline 'A sign-in racing a password change never survives it' (order 32)")
	})
}
