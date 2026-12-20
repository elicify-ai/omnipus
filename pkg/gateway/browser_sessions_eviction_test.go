// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_eviction_test.go — RED tests for #1096 lane C:
// order 2  TestBrowserSessions_EvictsLeastRecentlyUsed  (D-5 rows 1–7, 9)
// order 3  TestBrowserSessions_RestartEvictionOrder     (D-5 rows 8, 10, 11)
// order 31 TestBrowserSessions_MintCountsAsUse          (D-5 rows 12, 13;
//
//	FR-091; the eviction-snapshot barrier half is named in-file)
//
// The controlled clock is realised with the spec-pinned browser_sessions.json
// file shape (C-1 Storage): backdated issued_at values and a gateway (re)start
// replace a clock seam; last-use order comes from real request sequencing, not
// sleeps. Exact shared-last-use ties (D-5 rows 5's and 9's last-use halves)
// additionally need the controlled-clock store unit the spec's Test Hierarchy
// requires — no seam exists on release; the issued_at/id tie-break is covered
// through the no-use-since-restart branch, which uses the same rule (FR-091).
package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// laneCFixtureGateway starts a gateway over a browser_sessions.json fixture.
func laneCFixtureGateway(t *testing.T, entries []laneCSignInEntry) *httptestServerShim {
	t.Helper()
	home := t.TempDir()
	laneCWriteSessionsFile(t, home, laneCUsername, entries)
	cfg := laneCFixtureConfig(home)
	srv := laneCStartGatewayCfg(t, cfg, home)
	browsers := make(map[string]*laneCBrowser, len(entries))
	for _, e := range entries {
		browsers[e.ID] = laneCBrowserFromEntry(t, srv, e)
	}
	return &httptestServerShim{srv: srv, home: home, browsers: browsers, t: t}
}

// httptestServerShim carries the fixture gateway, its home and its browsers.
type httptestServerShim struct {
	srv      *httptest.Server
	home     string
	browsers map[string]*laneCBrowser
	t        *testing.T
}

// use makes one authenticated request with b's cookie (records a last use).
func (g *httptestServerShim) use(id string) {
	g.t.Helper()
	b := g.browsers[id]
	res := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(g.t, res, http.StatusOK, "sign-in "+id+" must authenticate for its use")
}

// ids returns the listed sign-in ids in the spec's list order.
func (g *httptestServerShim) ids(probe string) []string {
	g.t.Helper()
	b := g.browsers[probe]
	if b == nil {
		for _, bb := range g.browsers {
			b = bb
			break
		}
	}
	rows := laneCListSessions(g.t, b)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		id, _ := r["id"].(string)
		out = append(out, id)
	}
	return out
}

// TestBrowserSessions_EvictsLeastRecentlyUsed — order 2, D-5 rows 1–7 and 9.
// RED: no sign-in set exists on release (single slot, no list route).
func TestBrowserSessions_EvictsLeastRecentlyUsed(t *testing.T) {
	t.Run("D-5 row 1: 0 live, new sign-in → 1 live, none ended", func(t *testing.T) {
		g := laneCFixtureGateway(t, nil)
		b := laneCLogin(t, g.srv)
		require.Len(t, laneCListSessions(t, b), 1, "row 1: one sign-in after the first login")
	})

	t.Run("D-5 row 2: 9 live, new sign-in → 10 live, none ended", func(t *testing.T) {
		entries := laneCTenEntries()
		g := laneCFixtureGateway(t, entries[:9])
		laneCLogin(t, g.srv)
		require.Len(t, g.ids(entries[0].ID), 10, "row 2: ten sign-ins, none ended")
	})

	t.Run("D-5 row 3: 10 live, uses t1<…<t10, 11th → the t1 sign-in ended", func(t *testing.T) {
		entries := laneCTenEntries()
		g := laneCFixtureGateway(t, entries)
		for _, e := range entries { // last-use order = request order t1..t10
			g.use(e.ID)
		}
		laneCLogin(t, g.srv)
		got := g.ids(entries[1].ID)
		require.Len(t, got, 10, "row 3: exactly one ended, ten live")
		require.NotContains(t, got, entries[0].ID, "row 3: the sign-in used longest ago (t1) is ended")
	})

	t.Run("D-5 row 4: t3 oldest use though signed in latest → the t3 sign-in ended", func(t *testing.T) {
		entries := laneCTenEntries() // issued_at ascending: entries[0] signed in first
		g := laneCFixtureGateway(t, entries)
		// Use order: S3 first (oldest use), then everyone else.
		g.use(entries[2].ID)
		for i, e := range entries {
			if i == 2 {
				continue
			}
			g.use(e.ID)
		}
		laneCLogin(t, g.srv)
		got := g.ids(entries[0].ID)
		require.NotContains(t, got, entries[2].ID,
			"row 4: eviction is by last use, not by sign-in age — the t3 sign-in is ended")
		require.Len(t, got, 10, "row 4: ten live after the eviction")
	})

	t.Run("D-5 row 5 (tie rule via the restart branch): unused ones go first by issued_at", func(t *testing.T) {
		// Exact shared-oldest-last-use ties need the controlled-clock store
		// unit (spec Test Hierarchy). The same FR-091 tie-break (issued_at
		// ascending) is covered here: two sign-ins unused since the start,
		// issued at different times; eight used after the start.
		entries := laneCTenEntries()
		g := laneCFixtureGateway(t, entries)
		for _, e := range entries[2:] { // everyone except the two unused
			g.use(e.ID)
		}
		laneCLogin(t, g.srv)
		got := g.ids(entries[2].ID)
		require.NotContains(t, got, entries[0].ID,
			"row 5: of the two un-used sign-ins the one signed in earlier is ended first")
		require.Contains(t, got, entries[1].ID, "row 5: the later-issued unused sign-in survives this eviction")
	})

	t.Run("D-5 row 6: 10 stored, 2 expired (8 live), new sign-in → 2 pruned, 9 stored", func(t *testing.T) {
		entries := laneCTenEntries()
		// Backdate two entries past the 24-hour lifetime (founder Q112 A).
		expired := make([]laneCSignInEntry, 0, 10)
		expired = append(expired,
			laneCMintEntry("expiredeadbeef01", time.Now().Add(-25*time.Hour), "Chrome on macOS", "desktop"),
			laneCMintEntry("expiredeadbeef02", time.Now().Add(-26*time.Hour), "Firefox on Linux", "desktop"),
		)
		g := laneCFixtureGateway(t, append(expired, entries[:8]...))
		laneCLogin(t, g.srv) // expiry prunes before eviction (spec FR-078)
		got := g.ids(entries[0].ID)
		require.Len(t, got, 9, "row 6: 8 live + the new sign-in = 9 stored")
		require.NotContains(t, got, expired[0].ID, "row 6: expired entries are pruned")
		require.NotContains(t, got, expired[1].ID, "row 6: expired entries are pruned")
		file := laneCSessionIDs(g.t, g.home, laneCUsername)
		require.Len(t, file, 9, "row 6: browser_sessions.json holds 9 entries after the prune")
		for _, x := range expired {
			require.NotContains(t, file, x.ID, "row 6: the pruned entries are gone from disk")
		}
	})

	t.Run("D-5 row 7: current browser is the least used → that sign-in is ended", func(t *testing.T) {
		entries := laneCTenEntries()
		g := laneCFixtureGateway(t, entries)
		for i, e := range entries {
			if i == 0 {
				continue // entries[0] stays least used
			}
			g.use(e.ID)
		}
		// The 11th sign-in comes from the least-used browser itself. Its jar
		// no longer carries the old session cookie (the browser signed out in
		// another tab), so the login presents no session cookie: FR-091's
		// use-marking has nothing to mark, and the row's premise — this
		// sign-in is the least used at the 11th sign-in — still holds. (The
		// presented-cookie variant of this row is row 7b below: the login
		// route is optional-auth, so issuing a sign-in with the old cookie
		// presented marks that sign-in used before the eviction runs.)
		self := g.browsers[entries[0].ID]
		jarURL, err := url.Parse(g.srv.URL)
		require.NoError(t, err)
		self.client.Jar.SetCookies(jarURL, []*http.Cookie{
			{Name: laneCSessionCookie, Value: "", MaxAge: -1}, // remove from the jar
		})
		res := self.do(http.MethodPost, "/api/v1/auth/login",
			map[string]any{"username": laneCUsername, "password": laneCPassword}, false)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK, "row 7: the least-used browser signs in an 11th time")
		got := g.ids(entries[2].ID)
		require.Len(t, got, 10, "row 7: ten live")
		require.NotContains(t, got, entries[0].ID,
			"row 7: the least-used sign-in is ended — no self exemption (spec FR-078)")
	})

	t.Run("D-5 row 7b: the same browser presenting its old cookie — the login marks it used (FR-091)", func(t *testing.T) {
		entries := laneCTenEntries()
		g := laneCFixtureGateway(t, entries)
		for i, e := range entries {
			if i == 0 {
				continue // entries[0] stays least used until its own login
			}
			g.use(e.ID)
		}
		// The login route is optional-auth: the presented session cookie is
		// resolved and marked used before the handler runs (FR-091: last use
		// "is updated on every authenticated request of that sign-in").
		// Issuing the 11th sign-in with the old cookie presented therefore
		// marks entries[0] used at that moment, and the eviction's victim is
		// the next-oldest use (entries[1], used first in the loop above) —
		// not entries[0]. The no-self-exemption property itself stays with
		// row 7, where the old cookie is not presented and the least-used
		// sign-in really is the victim.
		self := g.browsers[entries[0].ID]
		res := self.do(http.MethodPost, "/api/v1/auth/login",
			map[string]any{"username": laneCUsername, "password": laneCPassword}, false)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK,
			"row 7b: the least-used browser signs in an 11th time, presenting its old cookie")
		got := g.ids(entries[2].ID)
		require.Len(t, got, 10, "row 7b: ten live")
		require.NotContains(t, got, entries[1].ID,
			"row 7b: the login itself is an authenticated request of the presented sign-in (FR-091), "+
				"so the victim is the next-oldest use, not the presented sign-in")
		require.Contains(t, got, entries[0].ID,
			"row 7b: the presented sign-in was marked used by its own login (FR-091) and survives this eviction")
	})

	t.Run("D-5 row 9 (full tie): identical issued_at, unused since start → lexically smaller id ended", func(t *testing.T) {
		same := time.Now().Add(-3 * time.Hour).UTC()
		tieA := laneCMintEntry("aaaaaaaaaaaaaaaa", same, "Chrome on macOS", "desktop")
		tieB := laneCMintEntry("zzzzzzzzzzzzzzzz", same, "Edge on Windows", "desktop")
		rest := laneCTenEntries()[2:]
		g := laneCFixtureGateway(t, append([]laneCSignInEntry{tieA, tieB}, rest...))
		for _, e := range rest {
			g.use(e.ID)
		}
		laneCLogin(t, g.srv)
		got := g.ids(rest[0].ID)
		require.NotContains(t, got, "aaaaaaaaaaaaaaaa",
			"row 9: full tie (no use since the start, identical issued_at) ends the lexically smaller id")
		require.Contains(t, got, "zzzzzzzzzzzzzzzz", "row 9: the other tie member survives")
	})
}

// TestBrowserSessions_RestartEvictionOrder — order 3, D-5 rows 8, 10, 11
// (Q113 B: last use is memory only; after a restart unused sign-ins go first,
// earliest sign-in first).
func TestBrowserSessions_RestartEvictionOrder(t *testing.T) {
	// Row 8's fixture: A in at 09:00, B in at 10:00, eight others 10:30–11:40.
	laneCFixture := func(t *testing.T) ([]laneCSignInEntry, *httptestServerShim) {
		now := time.Now()
		entries := []laneCSignInEntry{
			laneCMintEntry("row8aaaaaaaaaa01", now.Add(-3*time.Hour), "Chrome on macOS", "desktop"), // A 09:00
			laneCMintEntry("row8bbbbbbbbbb02", now.Add(-2*time.Hour), "Safari on iPadOS", "tablet"), // B 10:00
		}
		for i := 3; i <= 10; i++ {
			entries = append(entries, laneCMintEntry(
				fmt.Sprintf("row8%012d", i), now.Add(-time.Duration(90-(i-3)*5)*time.Minute),
				"Firefox on Linux", "desktop"))
		}
		g := laneCFixtureGateway(t, entries)
		return entries, g
	}

	t.Run("D-5 row 8: nobody used since the restart → A (earliest sign-in) ended", func(t *testing.T) {
		entries, g := laneCFixture(t)
		laneCLogin(t, g.srv) // the 11th sign-in
		got := g.ids(entries[1].ID)
		require.NotContains(t, got, entries[0].ID,
			"row 8: pre-restart use is forgotten (Q113 B); the earliest-signed-in unused sign-in goes first")
		require.Contains(t, got, entries[1].ID, "row 8: B stays")
		require.Len(t, got, 10, "row 8: ten live")
	})

	t.Run("D-5 row 10: A used after the restart → B ended", func(t *testing.T) {
		entries, g := laneCFixture(t)
		g.use(entries[0].ID) // A used at 12:05 (after the restart)
		laneCLogin(t, g.srv) // the 11th sign-in at 12:10
		// The probe is a surviving sign-in: B (entries[1]) is this row's
		// eviction victim, so listing through B's own browser would answer
		// 401 before the assertions run (the same probe-eviction defect the
		// BE report named for rows 7/13; row 10 has it too).
		got := g.ids(entries[2].ID)
		require.NotContains(t, got, entries[1].ID,
			"row 10: A was used since the restart, so B (earliest unused) goes first")
		require.Contains(t, got, entries[0].ID, "row 10: A survives")
	})

	t.Run("D-5 row 11: all ten used in sign-in order → the one used first is ended", func(t *testing.T) {
		entries, g := laneCFixture(t)
		for _, e := range entries { // uses 12:01…12:10 in sign-in order
			g.use(e.ID)
		}
		laneCLogin(t, g.srv) // the 11th sign-in at 12:11
		got := g.ids(entries[1].ID)
		require.NotContains(t, got, entries[0].ID,
			"row 11: with everyone used since the restart, plain 'used longest ago' applies")
		require.Len(t, got, 10, "row 11: ten live")
	})
}

// TestBrowserSessions_MintCountsAsUse — order 31, D-5 rows 12, 13 (R2-MAJ-008:
// a new sign-in counts as used when it is made — FR-091).
func TestBrowserSessions_MintCountsAsUse(t *testing.T) {
	t.Run("D-5 row 12: N1 and N2 sign in making no requests → each ends the then-oldest-used", func(t *testing.T) {
		entries := laneCTenEntries()
		g := laneCFixtureGateway(t, entries)
		for _, e := range entries { // used at 08:01 … 08:10
			g.use(e.ID)
		}
		n1 := laneCLogin(t, g.srv) // 09:00; counts as used at mint time
		laneCLogin(t, g.srv)       // N2 at 09:01
		n1ID := strings.SplitN(n1.session, ".", 2)[0]
		got := g.ids(entries[2].ID)
		require.NotContains(t, got, entries[0].ID, "row 12: N1 ended the 08:01 sign-in")
		require.NotContains(t, got, entries[1].ID, "row 12: N2 ended the 08:02 sign-in")
		require.Len(t, got, 10, "row 12: the set never exceeds 10")
		require.Contains(t, got, n1ID, "row 12: N1 stays (its mint counted as use)")
	})

	t.Run("D-5 row 13: after a restart, N1's mint counts as use → N2 ends the earliest unused", func(t *testing.T) {
		now := time.Now()
		entries := laneCTenEntries(now)
		g := laneCFixtureGateway(t, entries) // restart at 12:00; nobody used since
		n1 := laneCLogin(t, g.srv)           // 12:05; counts as used at 12:05
		laneCLogin(t, g.srv)                 // the 11th-after-that sign-in at 12:06
		n1ID := strings.SplitN(n1.session, ".", 2)[0]
		// The probe is entries[2]: N1's login evicted entries[0] and the next
		// login evicted entries[1], so listing through entries[1]'s own
		// browser would answer 401 (BE report 5b: the probe was itself the
		// evicted entry).
		got := g.ids(entries[2].ID)
		require.NotContains(t, got, entries[0].ID,
			"row 13: the earliest-signed-in of the ten unused sign-ins is ended")
		require.NotContains(t, got, entries[1].ID,
			"row 13: the second sign-in ended the next earliest unused one (D-5 row 13's N2)")
		require.Contains(t, got, n1ID, "row 13: N1 stays — it counts as used at its mint (FR-091)")
		require.Len(t, got, 10, "row 13: ten live")
	})

	t.Run("FR-091 snapshot: a use stored before the 11th sign-in's snapshot counts", func(t *testing.T) {
		// The reverse interleaving (use stored AFTER the eviction snapshot does
		// not count) needs the eviction-snapshot test barrier the spec's
		// scenario names ("paused at a test barrier just before it stores its
		// last use"); no barrier seam exists on release. The runnable half
		// pins the snapshot ordering: the use made before the sign-in COUNTS,
		// so the used sign-in is not the eviction victim — the earliest
		// UNUSED sign-in is (FR-091's order; the row previously asserted the
		// reverse, expecting the used entry to be evicted — BE report 5b).
		entries := laneCTenEntries()
		g := laneCFixtureGateway(t, entries)
		g.use(entries[0].ID)
		laneCLogin(t, g.srv)
		// The probe is entries[2], a surviving unused sign-in: entries[1]
		// (earliest issued of the unused) is the eviction victim.
		got := g.ids(entries[2].ID)
		require.Contains(t, got, entries[0].ID,
			"FR-091: the eviction snapshot saw the use, so the used sign-in is NOT ended")
		require.NotContains(t, got, entries[1].ID,
			"FR-091: the victim is the earliest UNUSED sign-in, not the used one")
		require.Len(t, got, 10, "FR-091: ten live after the eviction")
	})
}

// laneCTenEntries is D-5's standard ten live sign-ins, issued_at ascending.
func laneCTenEntries(base ...time.Time) []laneCSignInEntry {
	now := time.Now()
	if len(base) > 0 {
		now = base[0]
	}
	labels := []struct {
		label string
		kind  string
	}{
		{"Chrome on macOS", "desktop"}, {"Safari on iPadOS", "tablet"},
		{"Firefox on Linux", "desktop"}, {"Edge on Windows", "desktop"},
		{"Chrome on iOS", "phone"}, {"Chrome on Android", "phone"},
		{"Opera on Windows", "desktop"}, {"Chrome on ChromeOS", "desktop"},
		{"Safari on macOS", "desktop"}, {"Unknown browser", "unknown"},
	}
	out := make([]laneCSignInEntry, 0, 10)
	for i, l := range labels {
		id := fmt.Sprintf("sess%012d", i) // 16 chars, matches ^[A-Za-z0-9_-]{16}$
		issued := now.Add(-time.Duration(200-10*i) * time.Minute)
		out = append(out, laneCMintEntry(id, issued.UTC(), l.label, l.kind))
	}
	return out
}
