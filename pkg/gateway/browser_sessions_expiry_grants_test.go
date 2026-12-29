// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_expiry_grants_test.go — the lead's 19:30Z rows (PM go
// 19:27Z, corrected 19:30Z: real time, no fake clock): FR-092 (every end
// cause, expiry included, MUST revoke all grants of that sign-in) and FR-088
// (one browser_sign_in.ended event per expiry), with the sweep cadence of
// C-1 item 4 (at least once a second). A's seeded entry expires a few
// seconds after the row starts (its issue time is anchored here, evaluated
// just before the store file is written); the row sends no request with A's
// cookie until after the sweep window, then polls for at most the expiry
// plus a 3 s margin before asserting.
//
// Expected on HEAD 25bb445b68: rows 1 and 2 fail as assertions at the grant
// oracle — the sweep (browser_signins.go::expiryCheck) runs only while
// sockets are registered and sweeps only the registered ids, so a sign-in
// with no open socket is never swept and its grants stay live; the guard row
// (B's grants untouched) passes. The fixture now carries an auditor (the
// way TestBrowserSessions_Audit arms it), so the ended-event oracle is
// reachable once a sweep exists: it pins cause=expiry with saved=true (CA
// ruling 20 Dec 22:52Z: expiry audited saved: true; FR-088 carries `saved`
// true or false, spec line 741 pins saved: false for the failed save only).
// Today's product writes saved=false on the auth-path expiry
// (browsersession/store.go::HandleExpired → OnSaved(ended, false)), so the
// product owes the ruling's flip too. The product fixes come later, after
// the founder decides.
package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
)

// laneCLibLiveGrants counts one session key's live Library preview grants
// (the served store is published on the api — rest_library_preview.go).
func laneCLibLiveGrants(api *restAPI, sessionKey string) int {
	st := api.previewTokens.Load()
	if st == nil {
		return 0
	}
	return st.LiveCountForSession(sessionKey)
}

// laneCMailLiveGrants counts one session key's live mail-preview grants of
// any kind, expiry-aware (the served store is published on the api —
// rest_mail_preview.go). Caller-visible locking only; no store state leaks.
func laneCMailLiveGrants(api *restAPI, sessionKey string) int {
	st := api.mailPreviewTokens.Load()
	if st == nil {
		return 0
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.now()
	n := 0
	for tok := range st.bySession[sessionKey] {
		if g, ok := st.byToken[tok]; ok && now.Before(g.ExpiresAt) {
			n++
		}
	}
	return n
}

// laneCAttachLiveGrants counts one session key's live attachment grants.
func laneCAttachLiveGrants(api *restAPI, sessionKey string) int {
	st := api.mailAttachmentTokens.Load()
	if st == nil {
		return 0
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.countLiveLocked(sessionKey)
}

// laneCALiveGrantsTotal is the three-store total for one session key.
func laneCALiveGrantsTotal(api *restAPI, sessionKey string) int {
	return laneCLibLiveGrants(api, sessionKey) +
		laneCMailLiveGrants(api, sessionKey) +
		laneCAttachLiveGrants(api, sessionKey)
}

func laneCExpiryEndObservable(api *restAPI, sessionKey, home, id string) bool {
	if laneCALiveGrantsTotal(api, sessionKey) != 0 {
		return false
	}

	// The reader can catch an append in progress; wait for its newline.
	data, err := os.ReadFile(filepath.Join(home, "system", "audit.jsonl"))
	if err != nil || len(data) == 0 || data[len(data)-1] != '\n' {
		return false
	}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		var entry audit.Entry
		if json.Unmarshal(line, &entry) == nil && entry.Event == "browser_sign_in.ended" && entry.Details["id"] == id {
			return true
		}
	}
	return false
}

// laneCExpiryRowFixture is what a sweep row needs from the shared builder:
// one struct instead of a six-value list, so no call site needs a
// blank-identifier list (golangci-lint dogsled). The fixture is exactly what
// the builder always provided — no assertion changes.
type laneCExpiryRowFixture struct {
	env      *laneCPreviewEnv
	aKey     string
	bKey     string
	linksA   laneCGrantLinks
	linksB   laneCGrantLinks
	deadline time.Time
}

// laneCExpiryGrantsRow builds one row's environment: A expires a few seconds
// after the row starts (real time), B stays live; both mint their three
// grants with positive controls before A's expiry; optionally B's socket is
// held open the way an upgrade registers it.
func laneCExpiryGrantsRow(t *testing.T, bSocketOpen bool, aExpiryIn time.Duration) laneCExpiryRowFixture {
	t.Helper()

	// A's issue time anchors its expiry to THIS row's start (the 24-hour
	// sign-in lifetime): issued = now − 24 h + aExpiryIn ⇒ expires ≈ aExpiryIn from
	// now. Evaluated inside the env builder, just before the file is written.
	aIssuedAt := func() time.Time { return time.Now().Add(-24*time.Hour + aExpiryIn) }
	bIssuedAt := func() time.Time { return time.Now().Add(-time.Hour) }
	// The env is audited so the ended-event oracle below is reachable at all:
	// with no auditor nothing is written and the assertion could never pass
	// under a correct sweep (CA ruling 20 Dec 22:52Z: expiry audited saved:
	// true; FR-088 writes through the existing auditor). homePath is
	// unchanged, so the stores and mints behave exactly as before.
	e := laneCStartPreviewEnvTimesOpts(t, aIssuedAt, bIssuedAt, nil, true)
	api := e.api
	aID, bID := "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"
	aKey, bKey := browserGrantKeyPrefix+aID, browserGrantKeyPrefix+bID

	// Both sign-ins mint all three grants BEFORE A's expiry, each with its
	// positive control (a link that never worked would make the post-expiry
	// refusal meaningless). The mints are also the store's first
	// authenticated loads, which publish the set (a socket registration
	// before that first load is refused deny-by-default).
	linksA := e.mintAll(e.browsers[aID])
	linksB := e.mintAll(e.browsers[bID])

	if bSocketOpen {
		// B's socket is held the way an upgrade registers it — the same
		// registry state the WS handlers create, which is the registry the
		// sweep reads (C-1 item 4). The env's mux carries no WS route (that
		// registration is boot-only), so the socket is registered directly.
		sock, ok := api.signIns().registerSocket("/api/v1/chat/ws", bID)
		require.True(t, ok, "the fixture registers B's socket in the real registry")
		t.Cleanup(func() { api.signIns().unregisterSocket(bID, sock) })
	}

	// The sweep deadline: A's expiry (aExpiryIn from the builder's anchor,
	// re-evaluated here — the re-evaluation only widens the margin) plus the
	// 3 s margin over C-1 item 4's once-a-second cadence.
	deadline := aIssuedAt().Add(24*time.Hour + 3*time.Second)
	return laneCExpiryRowFixture{env: e, aKey: aKey, bKey: bKey, linksA: linksA, linksB: linksB, deadline: deadline}
}

func TestBrowserSessions_ExpirySweepRevokesGrants(t *testing.T) {
	for _, tc := range []struct {
		name        string
		bSocketOpen bool
	}{
		{"row 1: A expires with no socket anywhere — its grants go, one expiry event", false},
		{"row 2: B keeps a socket open while A (no socket) expires — A's grants still go", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := laneCExpiryGrantsRow(t, tc.bSocketOpen, 3*time.Second)
			api := fx.env.api

			// From here no request carries A's cookie until after the sweep
			// window: poll for at most the sweep bound plus margin.
			for time.Now().Before(fx.deadline) {
				time.Sleep(250 * time.Millisecond)
				if laneCALiveGrantsTotal(api, fx.aKey) == 0 {
					break
				}
			}

			// FR-092: within the sweep bound all three grant stores hold
			// zero live grants for A's session key.
			require.Zero(t, laneCLibLiveGrants(api, fx.aKey),
				"FR-092: A's expiry must revoke its Library grants within the sweep bound (C-1 item 4: at least once a second) — a sign-in with no open socket is swept like any other")
			require.Zero(t, laneCMailLiveGrants(api, fx.aKey),
				"FR-092: A's expiry must revoke its mail-preview grants within the sweep bound")
			require.Zero(t, laneCAttachLiveGrants(api, fx.aKey),
				"FR-092: A's expiry must revoke its attachment grants within the sweep bound")

			// ... and a fresh fetch of each grant URL is refused.
			fx.env.refuseAll(fx.linksA, "FR-092: A's grant URLs are refused after its expiry")

			// FR-088: exactly one browser_sign_in.ended with cause=expiry and
			// saved=true names A — written by the sweep, before any request
			// of A's could have triggered the auth path's own expiry write
			// (CA ruling 20 Dec 22:52Z: expiry audited saved: true; FR-088
			// carries `saved` true or false, and spec line 741 pins
			// saved: false for the failed save only).
			laneCRequireEndedEvents(t, fx.env.home, "expiry", true, 0, "aaaaaaaaaaaaaaaa")

			// A later request with A's expired cookie is refused and adds no
			// second event: the expiry is written once (FR-088), and its
			// saved value is the ruling's too.
			resA := fx.env.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
			defer resA.Body.Close()
			laneCRequireStatus(t, resA, http.StatusUnauthorized, "the expired sign-in is refused (24-hour lifetime, seeded issue time)")
			laneCRequireEndedEvents(t, fx.env.home, "expiry", true, 0, "aaaaaaaaaaaaaaaa")

			// Guard (FR-092: the revocation is per sign-in id — none for
			// other ids): B's grants are untouched by A's expiry.
			require.Equal(t, 1, laneCLibLiveGrants(api, fx.bKey),
				"FR-092: B's Library grant survives A's expiry — the revocation names A's id, none for other ids")
			require.Equal(t, 1, laneCMailLiveGrants(api, fx.bKey),
				"FR-092: B's mail-preview grant survives A's expiry")
			require.Equal(t, 1, laneCAttachLiveGrants(api, fx.bKey),
				"FR-092: B's attachment grant survives A's expiry")
			fx.env.expectServed(fx.linksB.libraryURL, laneCDocContent, "guard: B's Library link still serves after A's expiry")
			fx.env.expectServed("/mail-preview/html/"+fx.linksB.mailToken, "Hello there", "guard: B's mail link still serves after A's expiry")
			fx.env.expectServed("/mail-preview/attachment/"+fx.linksB.attachToken, laneCAttachContent, "guard: B's attachment link still serves after A's expiry")
		})
	}

	t.Run("guard row: B's grants are untouched while A (no socket) expires", func(t *testing.T) {
		fx := laneCExpiryGrantsRow(t, false, 3*time.Second)
		api := fx.env.api

		for time.Now().Before(fx.deadline) {
			time.Sleep(250 * time.Millisecond)
		}

		// This row asserts ONLY B's side (green today, must stay green): a
		// correct sweep that revokes A must never touch another sign-in of
		// the same account (FR-092, none for other ids).
		require.Equal(t, 1, laneCLibLiveGrants(api, fx.bKey),
			"FR-092: B's Library grant is untouched while A expires")
		require.Equal(t, 1, laneCMailLiveGrants(api, fx.bKey),
			"FR-092: B's mail-preview grant is untouched while A expires")
		require.Equal(t, 1, laneCAttachLiveGrants(api, fx.bKey),
			"FR-092: B's attachment grant is untouched while A expires")
		fx.env.expectServed(fx.linksB.libraryURL, laneCDocContent, "guard: B's Library link serves after the sweep window")
		fx.env.expectServed("/mail-preview/html/"+fx.linksB.mailToken, "Hello there", "guard: B's mail link serves after the sweep window")
		fx.env.expectServed("/mail-preview/attachment/"+fx.linksB.attachToken, laneCAttachContent, "guard: B's attachment link serves after the sweep window")
	})
}

// TestBrowserSessions_ExpiryEndedEventOnce — FR-088, one ended event per
// expiry, with no socket and no request in the window. A's seeded entry
// expires about 2 s after the row starts (real time, the same anchor the
// rows above use); the row sends no request with A's cookie and registers no
// socket for A. Once the bounded window ends: exactly one
// browser_sign_in.ended with cause=expiry and saved=true names A — and it
// stays exactly one after a later request with the expired cookie and after
// a socket check (the hub's own expiry check runs one tick with B's live
// socket registered).
//
// The saved value is the spec's own: FR-088 (docs/internal/specs/
// signed-in-browsers-spec.md line 1331) — "`saved` is false only when the
// sign-in file write for that end failed, and an expiry end is always
// `saved: true` because expiry needs no file write, CA ruling 20 Dec
// 22:52Z".
//
// Expected on HEAD: RED with zero events — nothing ends a sign-in that has
// no open socket and no later request (browser_signins.go::expiryCheck runs
// only while sockets are registered and sweeps only the registered ids), so
// the audit log holds no browser_sign_in.ended at all.
func TestBrowserSessions_ExpiryEndedEventOnce(t *testing.T) {
	const aID = "aaaaaaaaaaaaaaaa"
	const bID = "bbbbbbbbbbbbbbbb"
	fx := laneCExpiryGrantsRow(t, false, 2*time.Second)
	hub := fx.env.api.signIns()

	// Poll until the sweep's event appears or the bounded window ends; no
	// request with A's cookie and no socket for A in the window (FR-088).
	for time.Now().Before(fx.deadline) {
		time.Sleep(250 * time.Millisecond)
		if len(laneCAuditOf(laneCAuditEvents(t, fx.env.home), "browser_sign_in.ended")) > 0 {
			break
		}
	}

	// Premise: A's entry is published and past its lifetime — the row's own
	// expiry anchor, checked, not assumed.
	expired := hub.store.Get(aID)
	require.NotNil(t, expired, "premise: A's sign-in entry is published in the store")
	require.True(t, expired.ExpiredAt(time.Now()),
		"premise: A's entry is past its 24-hour lifetime (seeded issue time)")

	// FR-088: exactly one browser_sign_in.ended, cause=expiry, saved=true,
	// naming A — and none other (spec FR-088: an expiry end is always
	// saved: true; the failed save alone writes saved: false).
	laneCRequireEndedEvents(t, fx.env.home, "expiry", true, 0, aID)

	// It stays one after a later request with the expired cookie: the
	// request is refused and writes no second event (FR-088: once per ended
	// sign-in id).
	res := fx.env.browsers[aID].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusUnauthorized,
		"the expired sign-in is refused (24-hour lifetime, seeded issue time)")
	laneCRequireEndedEvents(t, fx.env.home, "expiry", true, 0, aID)

	// ... and it stays one after a socket check: the hub's expiry check runs
	// at least one tick with B's live socket registered, and A's event count
	// is still exactly one.
	sock, ok := hub.registerSocket("/api/v1/chat/ws", bID)
	require.True(t, ok, "the fixture registers B's live socket for the check")
	time.Sleep(700 * time.Millisecond) // one checker tick (expiryCheckInterval is 500 ms)
	hub.unregisterSocket(bID, sock)
	laneCRequireEndedEvents(t, fx.env.home, "expiry", true, 0, aID)
}
