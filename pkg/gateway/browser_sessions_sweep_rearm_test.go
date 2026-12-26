// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_sweep_rearm_test.go — FR-088: the expiry sweep re-arms
// itself after each pass, so the one-minute cap on a single wait keeps
// delivering ends even when nothing else wakes the hub. The spec's outcome
// per entry is one browser_sign_in.ended per ended sign-in id with its cause
// and saved, and every end cause revokes that sign-in's grants (spec FR-088,
// docs/internal/specs/signed-in-browsers-spec.md line 1331: "an expiry end
// is always `saved: true` because expiry needs no file write"; FR-092 for
// the revocation).
//
// The row isolates the sweep's own re-arm as the only possible waker: A's
// lifetime ends 30 minutes out; the cap is set to 50 ms; the clock is moved
// past A's expiry only AFTER a pause longer than the cap, so every firing
// in the pause finds nothing expired and must re-arm itself to keep the
// cadence going. The drive sends no request after the grant mints and
// registers no socket, so no other path can arm the timer or end A. On a
// product whose sweep does not re-arm, the timer dies at the first firing
// and the moved clock is never read: nothing ends A within the window.
//
// Expected on HEAD: GREEN — the re-armed sweep reads the moved clock within
// the cap and A ends. Expected with the sweep's own re-arm removed: RED —
// no ended event, grants live.
package gateway

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBrowserSessions_ExpirySweepRearmsItself(t *testing.T) {
	const aID = "aaaaaaaaaaaaaaaa"

	// A's lifetime ends 30 minutes after the row starts (the same anchor the
	// other rows use, far above the cap); B is seeded but unused — its grants
	// are never minted and its entry never ends in this window.
	aIssuedAt := func() time.Time { return time.Now().Add(-24*time.Hour + 30*time.Minute) }
	bIssuedAt := func() time.Time { return time.Now().Add(-time.Hour) }
	e := laneCStartPreviewEnvTimesOpts(t, aIssuedAt, bIssuedAt, nil, true)
	api := e.api
	aKey := browserGrantKeyPrefix + aID
	hub := api.signIns()

	// The cap and the clock, set before the first arm (the mints publish the
	// set and arm the timer): firings every 50 ms, and the store reads the
	// same clock the hub does. The fake starts at the real now, so the
	// seeded entries' real-anchored issue times read correctly until the
	// jump.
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

	// A's grants exist before its expiry. These mints are the drive's only
	// requests; everything after them is in-process, so no request can arm
	// the timer, and no socket is registered.
	e.mintAll(e.browsers[aID])

	// Premise: A is published, live, and nothing has been created or ended
	// (the seeded sign-ins predate the audit log; this drive creates no
	// sign-in of its own).
	published := hub.store.Get(aID)
	require.NotNil(t, published, "premise: A is published before the pause")
	require.False(t, published.ExpiredAt(time.Now()),
		"premise: A is live before the pause")
	laneCRequireEndedEvents(t, e.home, "expiry", true, 0)

	// A pause longer than the cap: every firing in this window finds nothing
	// expired (the clock has not moved) and must re-arm itself — the
	// behaviour under test.
	time.Sleep(400 * time.Millisecond)

	// The clock jump, after the pause: past A's expiry (30 minutes out) with
	// no real time passing. Only a re-armed timer can now deliver the end.
	setClock(time.Now().Add(31 * time.Minute))

	// Bounded poll, about two seconds: the re-armed sweep fires within the
	// cap, reads the moved clock, and A's grants go.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if laneCALiveGrantsTotal(api, aKey) == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// FR-088: exactly one browser_sign_in.ended, cause=expiry, saved=true,
	// naming A (spec FR-088 line 1331). The drive created no sign-in, so the
	// created count is 0.
	laneCRequireEndedEvents(t, e.home, "expiry", true, 0, aID)

	// FR-092: the ended sign-in's grants are revoked — all three stores.
	require.Zero(t, laneCLibLiveGrants(api, aKey),
		"FR-092: A's Library grants are revoked by the re-armed sweep")
	require.Zero(t, laneCMailLiveGrants(api, aKey),
		"FR-092: A's mail-preview grants are revoked by the re-armed sweep")
	require.Zero(t, laneCAttachLiveGrants(api, aKey),
		"FR-092: A's attachment grants are revoked by the re-armed sweep")
}
