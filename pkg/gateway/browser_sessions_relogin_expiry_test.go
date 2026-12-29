// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_relogin_expiry_test.go — FR-088 / FR-092: a sign-in whose
// 24-hour lifetime ends while the expiry timer has not run yet must still be
// ended when a new sign-in of the same account drops it from the published
// set. The spec pins the outcome per entry: one browser_sign_in.ended per
// ended sign-in id with its cause and saved (spec FR-088,
// docs/internal/specs/signed-in-browsers-spec.md line 1331: "an expiry end
// is always `saved: true` because expiry needs no file write"), and every
// end cause revokes that sign-in's grants (FR-092) — the sign-in that left
// the set is no exception.
//
// Determinism, with no product change: the row holds the sign-in hub's
// timerMu — the existing leaf lock the sweep and the re-arm take — across
// the expiry moment. The timer fires and parks on timerMu; the row then
// drives a real login, whose PrepareSignIn/Commit drops the expired entry
// (the sign-in path builds the new list from the account's live entries and
// excludes expired ones) while the sweep is parked. The drop commits before
// the lock is released, so the parked sweep finds the entry gone whichever
// waiter wins the lock afterwards. On a product that ends a dropped expired
// entry in the sign-in path itself (outside timerMu), the same row is green.
//
// Expected on fd584deaa7: RED — the dropped entry is never ended: its
// Library, mail-preview and attachment grants stay live until their own TTL
// and no browser_sign_in.ended is written for it.
package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBrowserSessions_NewSignInEndsPendingExpiry(t *testing.T) {
	const aID = "aaaaaaaaaaaaaaaa"

	// A expires about 10 s after the row starts (the real timer arms for
	// that moment at the env's first load); B stays live. Grants are minted
	// for both with their positive controls.
	fx := laneCExpiryGrantsRow(t, false, 10*time.Second)
	hub := fx.env.api.signIns()
	aExpiresAt := time.Now().Add(10 * time.Second)

	// Hold the sweep's own lock before the expiry moment: the timer's sweep
	// parks on it, and the login's re-arm parks behind it.
	hub.timerMu.Lock()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { hub.timerMu.Unlock() }) }
	t.Cleanup(release)

	// Premise: A is published and live before its expiry, nothing ended.
	published := hub.store.Get(aID)
	require.NotNil(t, published, "premise: A is published before its expiry moment")
	require.False(t, published.ExpiredAt(time.Now()),
		"premise: A is live before its expiry moment")

	// Wait (bounded) for the expiry moment, then premise again: A is past
	// its lifetime per the wall clock while the sweep is parked on the held
	// lock — the F-A window, held open instead of raced.
	for time.Now().Before(aExpiresAt) {
		time.Sleep(100 * time.Millisecond)
	}
	expired := hub.store.Get(aID)
	require.NotNil(t, expired, "premise: A is still published while the sweep is parked")
	require.True(t, expired.ExpiredAt(time.Now()),
		"premise: A is past its 24-hour lifetime while the sweep is parked")
	laneCRequireEndedEvents(t, fx.env.home, "expiry", true, 0)

	// The new sign-in through the normal path (REST login) runs in its own
	// goroutine: the handler parks in the re-arm on the held lock, but its
	// PrepareSignIn/Commit has already dropped A from the published set.
	type loginResult struct {
		status int
		err    error
	}
	done := make(chan loginResult, 1)
	go func() {
		body, merr := json.Marshal(map[string]string{
			"username": laneCUsername,
			"password": laneCPassword,
		})
		if merr != nil {
			done <- loginResult{err: merr}
			return
		}
		res, perr := http.Post(fx.env.srv.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
		if perr != nil {
			done <- loginResult{err: perr}
			return
		}
		defer res.Body.Close()
		done <- loginResult{status: res.StatusCode}
	}()

	// The drop commits while the sweep is parked: poll (bounded) for A
	// leaving the published set.
	dropped := false
	for i := 0; i < 50; i++ {
		if hub.store.Get(aID) == nil {
			dropped = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	require.True(t, dropped,
		"premise: the new sign-in dropped the expired entry from the published set while the sweep was parked")

	// Release the sweep; the parked sweep and the login's re-arm proceed in
	// either order — A is already gone from the published set.
	release()

	// The login completes once the lock is free (bounded).
	select {
	case r := <-done:
		require.NoError(t, r.err, "the login POST completed")
		require.Equal(t, http.StatusOK, r.status, "the new sign-in answers 200")
	case <-time.After(5 * time.Second):
		t.Fatal("the login POST did not complete after the lock was released")
	}

	// Revocation can be visible before the audit append.
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if laneCExpiryEndObservable(fx.env.api, fx.aKey, fx.env.home, aID) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}

	// FR-092: the dropped entry's grants are revoked — all three stores.
	require.Zero(t, laneCLibLiveGrants(fx.env.api, fx.aKey),
		"FR-092: the expired sign-in dropped by the new sign-in has its Library grants revoked")
	require.Zero(t, laneCMailLiveGrants(fx.env.api, fx.aKey),
		"FR-092: its mail-preview grants are revoked")
	require.Zero(t, laneCAttachLiveGrants(fx.env.api, fx.aKey),
		"FR-092: its attachment grants are revoked")

	// FR-088: exactly one browser_sign_in.ended, cause=expiry, saved=true,
	// naming A (spec FR-088 line 1331). The row's own login is a sign-in,
	// and FR-088 (spec line 1331) writes browser_sign_in.created at every
	// sign-in, so the drive's created count is exactly 1.
	laneCRequireEndedEvents(t, fx.env.home, "expiry", true, 1, aID)
}
