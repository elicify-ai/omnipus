// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_expiry_wait_cap_test.go — FR-088: the sign-in hub never
// waits longer than its one-minute cap on a single expiry wait before
// re-checking, so a machine clock that jumps forward (a suspend, a step)
// ends a sign-in whose lifetime has already passed within the cap, instead
// of waiting out the armed delay in real time. The outcome per entry is the
// spec's own: one browser_sign_in.ended per ended sign-in id with its cause
// and saved, and every end cause revokes that sign-in's grants (spec FR-088,
// docs/internal/specs/signed-in-browsers-spec.md line 1331: "an expiry end
// is always `saved: true` because expiry needs no file write"; FR-092 for
// the revocation).
//
// Determinism, with no product change beyond the reviewed clock seam: the
// row sets the hub's maxWait to 50 ms (the seam field, default one minute)
// and moves the hub's clock — the store reads the same clock — past A's
// expiry with no real time passing. A's lifetime ends 30 minutes out, far
// above the cap. On a product whose timer still waits the full armed delay,
// the timer fires 30 minutes later in real time and the row's two-second
// window finds nothing; on a product that applies the cap, the timer fires
// within the cap, the sweep reads the moved clock, and A ends inside the
// window. The overrides happen before the store's first authenticated load,
// which is what publishes the set and arms the timer, so the first armed
// delay is already the capped one.
//
// Expected on the seam commit (the fields exist, the cap is not applied
// yet): RED — no ended event and live grants at the oracles. Expected with
// the cap applied: GREEN. The default-cap assertion below is the drift
// guard: a normally built hub must carry exactly time.Minute.
package gateway

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBrowserSessions_CappedExpiryWaitEndsAfterClockJump(t *testing.T) {
	const aID = "aaaaaaaaaaaaaaaa"

	// A's lifetime ends 30 minutes after the row starts (the same anchor the
	// other rows use, with an armed delay far above the one-minute cap); B is
	// seeded but unused — its grants are never minted and its entry, issued
	// an hour ago with a 24-hour lifetime, never ends in this window.
	aIssuedAt := func() time.Time { return time.Now().Add(-24*time.Hour + 30*time.Minute) }
	bIssuedAt := func() time.Time { return time.Now().Add(-time.Hour) }
	e := laneCStartPreviewEnvTimesOpts(t, aIssuedAt, bIssuedAt, nil, true)
	api := e.api
	aKey := browserGrantKeyPrefix + aID
	hub := api.signIns()

	// Drift guard: a normally built hub caps one expiry wait at exactly one
	// minute — production cannot drift.
	require.Equal(t, time.Minute, hub.maxWait,
		"FR-088: the shipped cap on one expiry wait is one minute on a normally built hub")

	// The reviewed clock seam, set before the first arm: the cap shrinks to
	// 50 ms and the hub's clock — the store reads the same clock — becomes
	// this row's fake. The fake starts at the real now, so the seeded
	// entries' real-anchored issue times read correctly until the jump.
	hub.maxWait = 50 * time.Millisecond
	var clockMu sync.Mutex
	fake := time.Now()
	hub.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return fake
	}
	setClock := func(ts time.Time) {
		clockMu.Lock()
		fake = ts
		clockMu.Unlock()
	}

	// A's grants exist before its expiry (one live grant per kind).
	e.mintAll(e.browsers[aID])

	// Premise: A is published, live under the real clock, nothing ended —
	// the seeded sign-ins predate the audit log, so the drive has created no
	// sign-in and ended none.
	published := hub.store.Get(aID)
	require.NotNil(t, published, "premise: A is published before the clock jump")
	require.False(t, published.ExpiredAt(time.Now()),
		"premise: A is live before the clock jump")
	laneCRequireEndedEvents(t, e.home, "expiry", true, 0)

	// Hold the sweep at the last revoker: all three real grants have gone,
	// but HandleExpired has not appended the audit event yet.
	revoked := make(chan struct{})
	allowAudit := make(chan struct{})
	releaseAudit := sync.OnceFunc(func() { close(allowAudit) })
	defer releaseAudit()
	hub.addRevoker(func(key string) {
		if key == aKey {
			close(revoked)
			<-allowAudit
		}
	})

	// The clock jump: past A's expiry (30 minutes out) with no real time
	// passing. Both observations share the original two-second test bound.
	deadline := time.Now().Add(2 * time.Second)
	setClock(time.Now().Add(31 * time.Minute))
	select {
	case <-revoked:
	case <-time.After(time.Until(deadline)):
		t.Fatal("FR-088: A must reach grant revocation after the capped expiry wait")
	}
	require.Zero(t, laneCALiveGrantsTotal(api, aKey), "all three grants are revoked before the audit append")
	laneCRequireEndedEvents(t, e.home, "expiry", true, 0)
	releaseAudit()

	// Seeing revocation alone is insufficient; wait for the real audit line.
	for time.Now().Before(deadline) {
		if laneCExpiryEndObservable(api, aKey, e.home, aID) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// FR-088: exactly one browser_sign_in.ended, cause=expiry, saved=true,
	// naming A (spec FR-088 line 1331: an expiry end is always saved: true).
	laneCRequireEndedEvents(t, e.home, "expiry", true, 0, aID)

	// FR-092: the ended sign-in's grants are revoked — all three stores.
	require.Zero(t, laneCLibLiveGrants(api, aKey),
		"FR-092: A's Library grants are revoked after the capped expiry wait")
	require.Zero(t, laneCMailLiveGrants(api, aKey),
		"FR-092: A's mail-preview grants are revoked after the capped expiry wait")
	require.Zero(t, laneCAttachLiveGrants(api, aKey),
		"FR-092: A's attachment grants are revoked after the capped expiry wait")
}
