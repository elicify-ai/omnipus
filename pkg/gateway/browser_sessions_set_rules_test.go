// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — the sign-in set's cap and
// eviction rules (TDD orders 2, 3 and 31; Dataset D-5).
//
// RED author: qa-lead. Oracles: the BDD scenarios "The 11th sign-in ends the
// one used longest ago", "After a restart, unused sign-ins go first, earliest
// sign-in first" (D-5 rows 8, 10, 11), "Simultaneous sign-ins never exceed
// the cap" (FR-091, R2-MAJ-008), "A use racing an eviction is ordered by the
// eviction snapshot", FR-078's tie rule, FR-100 + founder Q113 B (last use is
// memory only and is never written to browser_sessions.json). Expected
// victims come from the dataset rows, never from the code.

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// Shared helpers for the cap/eviction tests
// ---------------------------------------------------------------------------

// bsDiskIDs returns the stored sign-in ids for the fixture's user, in disk
// order. The disk file is the store's own state (C-1 Storage), so eviction
// and pruning are checked there as well as through cookies and the list.
func bsDiskIDs(t *testing.T, home string) []string {
	t.Helper()
	users, _ := bsSessionsDiskJSON(t, home)["users"].(map[string]any)
	rows, _ := users[bsUsername].([]any)
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		m, _ := r.(map[string]any)
		id, _ := m["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

// bsListIDs lists through jar and returns the listed ids in order.
func bsListIDs(t *testing.T, f *bsFixture, jar *bsJar) []string {
	t.Helper()
	body := bsDecodeJSON(t, f.do(http.MethodGet, bsListPath, jar, "", nil, false))
	sessions, _ := body["sessions"].([]any)
	ids := make([]string, 0, len(sessions))
	for _, s := range sessions {
		row, _ := s.(map[string]any)
		id, _ := row["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

// bsRequireNoLastUseOnDisk pins Q113 B / FR-100: last use lives in memory
// only, so no entry in browser_sessions.json ever carries a last_used_at key.
func bsRequireNoLastUseOnDisk(t *testing.T, home string) {
	t.Helper()
	users, _ := bsSessionsDiskJSON(t, home)["users"].(map[string]any)
	rows, _ := users[bsUsername].([]any)
	require.NotEmpty(t, rows, "instrument: the disk file holds the user's entries")
	for i, r := range rows {
		m, _ := r.(map[string]any)
		require.NotContains(t, m, "last_used_at",
			"entry %d: last use is memory only and is never written to browser_sessions.json (Q113 B)", i)
	}
}

// bsCraftEntries builds n sign-in entries with distinct issued_at times (the
// first is the earliest) and ids that sort in creation order, returning the
// entries (for composing a disk file) and their live jars in the same order.
func bsCraftEntries(t *testing.T, n int, oldest time.Time, step time.Duration) ([]bsSessionEntry, []*bsJar) {
	t.Helper()
	entries := make([]bsSessionEntry, 0, n)
	jars := make([]*bsJar, 0, n)
	for i := 0; i < n; i++ {
		secret := bsSessionToken(t)
		id := []byte("1000000000000000") // 16 chars; the first two carry the index
		id[0] = byte('1' + i/9)
		id[1] = byte('1' + i%9)
		entries = append(entries, bsSessionEntry{
			ID:         string(id),
			Hash:       bsHashPassword(t, secret),
			IssuedAt:   oldest.Add(step * time.Duration(i)),
			Label:      "Unknown browser",
			DeviceKind: "unknown",
		})
		jars = append(jars, &bsJar{Session: string(id) + "." + secret})
	}
	return entries, jars
}

// bsJarFromResponse extracts a jar (session + CSRF cookies) from a login
// response, for the concurrent sign-in scenario where f.login cannot be used
// (it is single-threaded by construction of the subtest, not the fixture).
func bsJarFromResponse(t *testing.T, rec *httptest.ResponseRecorder) *bsJar {
	t.Helper()
	jar := &bsJar{}
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case bsSessionCookie:
			jar.Session = c.Value
		case bsHTTPCSRFCookie, "__Host-csrf":
			jar.CSRF = c.Value
		}
	}
	require.NotEmpty(t, jar.Session, "the login response carries a session cookie")
	return jar
}

// ---------------------------------------------------------------------------
// Orders 2 and 3 — TestBrowserSessions_EvictsLeastRecentlyUsed (D-5)
// ---------------------------------------------------------------------------

// TestBrowserSessions_EvictsLeastRecentlyUsed drives D-5 rows 1–4, 6, 7 and 9:
// the cap boundaries, use-order eviction, "used longest ago" not "signed in
// first", expiry before eviction, no self-exemption, and the full tie rule.
func TestBrowserSessions_EvictsLeastRecentlyUsed(t *testing.T) {
	t.Run("D-5 row 1: from empty, the first sign-in stores one live entry", func(t *testing.T) {
		f := newBSFixture(t)
		jar := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "the first sign-in")
		require.Len(t, bsDiskIDs(t, f.home), 1, "1 live, none ended")
	})

	t.Run("D-5 row 2: nine live plus a new sign-in is ten live, none ended", func(t *testing.T) {
		f := newBSFixture(t)
		jars := make([]*bsJar, 0, 9)
		for i := 0; i < 9; i++ {
			jars = append(jars, f.login(""))
		}
		tenth := f.login("")
		jars = append(jars, tenth)
		require.Len(t, bsDiskIDs(t, f.home), 10, "10 live after the tenth sign-in")
		for i, jar := range jars {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false),
				"sign-in %d survives below and at the cap (none ended)", i)
		}
	})

	t.Run("D-5 row 3: the 11th sign-in ends the one used longest ago", func(t *testing.T) {
		f := newBSFixture(t)
		jars := make([]*bsJar, 0, 10)
		for i := 0; i < 10; i++ {
			jars = append(jars, f.login(""))
		}
		// Use the browsers in sign-in order, so the first sign-in holds use t1,
		// the oldest of t1 < t2 < … < t10 (D-5 row 3).
		for i := 0; i < 10; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "use")
		}
		eleventh := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false), "the 11th sign-in")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false),
			"the sign-in used longest ago is ended (D-5 row 3)")
		for i := 1; i < 10; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "survivor")
		}
		require.NotContains(t, bsListIDs(t, f, eleventh), bsSessionID(jars[0].Session),
			"the ended sign-in is not listed")
		require.Len(t, bsDiskIDs(t, f.home), 10, "still 10 live after the eviction")
		bsRequireNoLastUseOnDisk(t, f.home)
	})

	t.Run("D-5 row 4: eviction orders by use, not by sign-in age", func(t *testing.T) {
		f := newBSFixture(t)
		jars := make([]*bsJar, 0, 10)
		for i := 0; i < 10; i++ {
			jars = append(jars, f.login(""))
		}
		// The tenth sign-in is never used after its mint; the other nine are
		// all used afterwards, so the LATEST sign-in is the one used longest
		// ago — and it is the one the 11th sign-in ends.
		for i := 0; i < 9; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "use")
		}
		eleventh := f.login("")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[9], "", nil, false),
			"the latest sign-in with the oldest use is ended (D-5 row 4: by use, not by age)")
		for i := 0; i < 9; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "survivor")
		}
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false), "the 11th sign-in")
	})

	// D-5 row 5 (two LIVE sign-ins share the oldest last use with different
	// sign-in times; the earlier-signed-in one ends) needs the two last uses
	// to be equal while both browsers stay live — only a controlled clock can
	// make two real requests land on the same instant. BLOCKED, never
	// skipped: required by FR-078's tie rule / D-5 row 5.
	t.Run("D-5 row 5: equal oldest last use, different sign-in times", func(t *testing.T) {
		t.Fatal("BLOCKED: controlled-clock seam for the sign-in store not implemented — " +
			"required by FR-078 (tie rule) / D-5 row 5")
	})

	t.Run("D-5 row 6: expired entries are pruned before eviction", func(t *testing.T) {
		f := newBSFixture(t)
		// Eight live sign-ins and two expired ones share the disk file; the
		// restart makes the store read it.
		liveEntries, live := bsCraftEntries(t, 8, time.Now().Add(-2*time.Hour), time.Minute)
		expiredEntries, expired := bsCraftEntries(t, 2, time.Now().Add(-25*time.Hour), time.Minute)
		bsWriteSessionsFile(t, f.home, append(append([]bsSessionEntry{}, liveEntries...), expiredEntries...))
		f.restartAPI()

		// Precondition: the expired ones are already refused before the new
		// sign-in, and the live ones work.
		for _, jar := range expired {
			bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "expired")
		}
		for _, jar := range live {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "live")
		}

		// The new sign-in: stored = 8 live + 1 new = 9; the two expired are
		// pruned and NO live sign-in is ended (expiry before eviction).
		ninth := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, ninth, "", nil, false), "the new sign-in")
		for i, jar := range live {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false),
				"live sign-in %d is not evicted by the pruning", i)
		}
		disk := bsDiskIDs(t, f.home)
		require.Len(t, disk, 9, "9 stored: the 2 expired pruned, none live ended")
		for _, jar := range expired {
			require.NotContains(t, disk, bsSessionID(jar.Session), "the expired entry is pruned from disk")
		}
		require.Contains(t, disk, bsSessionID(ninth.Session), "the new sign-in is stored")
	})

	t.Run("D-5 row 7: the caller's own least-used sign-in gets no exemption", func(t *testing.T) {
		f := newBSFixture(t)
		jars := make([]*bsJar, 0, 10)
		for i := 0; i < 10; i++ {
			jars = append(jars, f.login(""))
		}
		// Every browser is used after the first, so the FIRST browser's
		// sign-in is the least used — and that same browser signs in again.
		for i := 1; i < 10; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "use")
		}
		oldID := bsSessionID(jars[0].Session)
		again := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, again, "", nil, false),
			"the re-signing-in browser holds a live new sign-in")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false),
			"its own least-used old sign-in is ended: no exemption (D-5 row 7)")
		require.Len(t, bsDiskIDs(t, f.home), 10, "the set still holds ten")
		require.NotContains(t, bsDiskIDs(t, f.home), oldID, "the evicted old sign-in is gone from disk")
	})

	t.Run("D-5 row 9: full tie ends the lexically smaller id", func(t *testing.T) {
		f := newBSFixture(t)
		// Ten entries with the SAME issued_at and no uses (a restart forgets
		// last use), so the eviction's comparison key ties on both use and
		// sign-in time. The victim is deterministic: the lexically smaller id.
		const n = 10
		entries := make([]bsSessionEntry, 0, n)
		secrets := make(map[string]string, n)
		same := time.Now().Add(-time.Hour)
		ids := []string{
			"1111111111111111", "2222222222222222", "3333333333333333",
			"4444444444444444", "5555555555555555", "6666666666666666",
			"7777777777777777", "8888888888888888", "9999999999999999",
			"zzzzzzzzzzzzzzzz",
		}
		require.True(t, sort.StringsAreSorted(ids), "instrument: the ids sort 1…9 then z")
		for _, id := range ids {
			secret := bsSessionToken(t)
			secrets[id] = secret
			entries = append(entries, bsSessionEntry{
				ID:         id,
				Hash:       bsHashPassword(t, secret),
				IssuedAt:   same,
				Label:      "Unknown browser",
				DeviceKind: "unknown",
			})
		}
		bsWriteSessionsFile(t, f.home, entries)
		f.restartAPI()
		require.Len(t, bsDiskIDs(t, f.home), n, "instrument: the crafted set is stored")

		eleventh := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false), "the 11th sign-in")
		disk := bsDiskIDs(t, f.home)
		require.Len(t, disk, 10, "the cap still holds ten")
		require.NotContains(t, disk, "1111111111111111",
			"the full tie ends the lexically smaller id (D-5 row 9)")
		for _, id := range ids[1:] {
			require.Contains(t, disk, id, "every other tied sign-in survives")
		}
	})
}

// ---------------------------------------------------------------------------
// Order 3 — TestBrowserSessions_RestartEvictionOrder (D-5 rows 8, 10, 11)
// ---------------------------------------------------------------------------

// TestBrowserSessions_RestartEvictionOrder drives the restart scenario
// outline: after a restart, unused sign-ins go first, earliest sign-in first
// — the last use was memory only, so the pre-restart uses are forgotten
// (founder Q113 B) and none is ever written to the file.
func TestBrowserSessions_RestartEvictionOrder(t *testing.T) {
	// The D-5 row 8 shape: ten crafted sign-ins, A the earliest, then eight
	// others, B after them; the gateway restarts; nobody uses anything.
	craft := func(t *testing.T, f *bsFixture) []*bsJar {
		entries, jars := bsCraftEntries(t, 10, time.Now().Add(-3*time.Hour), 10*time.Minute)
		bsWriteSessionsFile(t, f.home, entries)
		f.restartAPI()
		// Instrument: the crafted set loaded. One check, on the NEWEST jar
		// (its use cannot change the expected victim); the restart that
		// follows re-forgets that use, so nobody is used since the restart.
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[9], "", nil, false),
			"the crafted set loaded from browser_sessions.json")
		f.restartAPI()
		return jars
	}

	t.Run("D-5 row 8: nobody used since the restart — the earliest sign-in ends", func(t *testing.T) {
		f := newBSFixture(t)
		jars := craft(t, f)
		eleventh := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false), "the 11th sign-in")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false),
			"A (earliest sign-in among those not used since the restart) is ended (D-5 row 8)")
		for i := 1; i < 10; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "survivor")
		}
		bsRequireNoLastUseOnDisk(t, f.home)
	})

	t.Run("D-5 row 10: A used after the restart — B ends instead", func(t *testing.T) {
		f := newBSFixture(t)
		jars := craft(t, f)
		// A is used after the restart, so it no longer counts as unused.
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false), "A used after the restart")
		eleventh := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false), "the 11th sign-in")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false),
			"A was used since the restart and survives")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[1], "", nil, false),
			"B (earliest of the still-unused) is ended (D-5 row 10)")
		bsRequireNoLastUseOnDisk(t, f.home)
	})

	t.Run("D-5 row 11: all used since the restart — back to plain use order", func(t *testing.T) {
		f := newBSFixture(t)
		jars := craft(t, f)
		// All ten are used in sign-in order; the one used FIRST after the
		// restart is again the one used longest ago.
		for _, jar := range jars {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "use")
		}
		eleventh := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false), "the 11th sign-in")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false),
			"the sign-in used at 12:01 (first after the restart) is ended (D-5 row 11)")
		for i := 1; i < 10; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "survivor")
		}
		bsRequireNoLastUseOnDisk(t, f.home)
	})
}

// ---------------------------------------------------------------------------
// Order 31 — TestBrowserSessions_MintCountsAsUse (D-5 rows 12, 13)
// ---------------------------------------------------------------------------

// TestBrowserSessions_MintCountsAsUse pins R2-MAJ-008: a new sign-in counts
// as used when it is made, so back-to-back sign-ins never evict each other
// while unused older ones remain, and the set never exceeds the cap even when
// sign-ins arrive together.
func TestBrowserSessions_MintCountsAsUse(t *testing.T) {
	t.Run("D-5 row 12: the mint of N2 counts as use, so N1 stays", func(t *testing.T) {
		f := newBSFixture(t)
		jars := make([]*bsJar, 0, 10)
		for i := 0; i < 10; i++ {
			jars = append(jars, f.login("")) // uses 08:01 … 08:10 in sign-in order
		}
		n1 := f.login("") // 09:00; evicts the 08:01 sign-in; makes no request
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false),
			"the 08:01 sign-in was ended by N1")
		f.login("") // N2, 09:01; the mint itself is the use
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, n1, "", nil, false),
			"N1 stays: N2's mint saw N1's mint as its use (R2-MAJ-008)")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[1], "", nil, false),
			"the 08:02 sign-in was ended by N2")
		for i := 2; i < 10; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "survivor")
		}
		require.Len(t, bsDiskIDs(t, f.home), 10, "the cap still holds ten")
	})

	t.Run("D-5 row 13: a mint after a restart counts as use too", func(t *testing.T) {
		f := newBSFixture(t)
		entries, jars := bsCraftEntries(t, 10, time.Now().Add(-3*time.Hour), 10*time.Minute)
		bsWriteSessionsFile(t, f.home, entries)
		f.restartAPI()    // 12:00; nobody uses anything
		n1 := f.login("") // 12:05; makes no request; its mint counts as used
		eleventh := f.login("")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false), "the 12:06 sign-in")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false),
			"the earliest-signed-in of the ten unused ones is ended (D-5 row 13)")
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, n1, "", nil, false),
			"N1 stays: its mint counted as used at 12:05")
		bsRequireNoLastUseOnDisk(t, f.home)
	})

	t.Run("five sign-ins released together never exceed the cap", func(t *testing.T) {
		// The scenario's own oracle: 10 live sign-ins S1…S10 (minted in
		// order, so S1 holds the oldest use), then N1…N5 released together
		// from a test barrier. All five answer 200; the set holds exactly
		// N1…N5 and S6…S10; S1…S5 are refused (FR-091, R2-MAJ-008).
		f := newBSFixture(t)
		s := make([]*bsJar, 0, 10)
		for i := 0; i < 10; i++ {
			s = append(s, f.login(""))
		}
		resetAuthLimitersForTest(t) // the burst must not trip a shared limiter (#598)

		const burst = 5
		release := make(chan struct{})
		recs := make([]*httptest.ResponseRecorder, burst)
		var wg sync.WaitGroup
		for i := 0; i < burst; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-release
				recs[i] = f.tryLogin(bsUsername, bsPassword, "simultaneous-burst")
			}(i)
		}
		close(release) // the barrier: all five released together
		wg.Wait()

		newJars := make([]*bsJar, 0, burst)
		for i, rec := range recs {
			require.NotNil(t, rec, "burst %d never answered", i)
			require.Equalf(t, http.StatusOK, rec.Code, "burst %d must answer 200: %s", i, rec.Body.String())
			newJars = append(newJars, bsJarFromResponse(t, rec))
		}
		for i := 0; i < 5; i++ {
			bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, s[i], "", nil, false),
				"S1…S5 are refused (each new sign-in counts as used when it is made)")
		}
		for i := 5; i < 10; i++ {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, s[i], "", nil, false),
				"S6…S10 survive")
		}
		for i, jar := range newJars {
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false),
				"N%d is live", i+1)
		}
		// The set holds exactly N1…N5 and S6…S10, in memory and on disk.
		want := []string{}
		for _, jar := range newJars {
			want = append(want, bsSessionID(jar.Session))
		}
		for i := 5; i < 10; i++ {
			want = append(want, bsSessionID(s[i].Session))
		}
		sort.Strings(want)
		got := append([]string{}, bsDiskIDs(t, f.home)...)
		sort.Strings(got)
		require.Equal(t, want, got, "the set holds exactly N1…N5 and S6…S10")
	})

	// The scenario "A use racing an eviction is ordered by the eviction
	// snapshot": S1's request is paused at a test barrier just before it
	// stores its last use; an 11th sign-in completes; S1's request resumes.
	// Nothing in the harness can pause a request inside the handler without
	// a production seam. BLOCKED, never skipped: required by FR-091 / order
	// 31. The paired lock oracle ("storing the use never takes the registry
	// lock") is pinned by the socket lock-hooks test (order 14).
	t.Run("a use racing an eviction is ordered by the eviction snapshot", func(t *testing.T) {
		t.Fatal("BLOCKED: test-barrier seam pausing a request just before its last-use store not implemented — " +
			"required by FR-091 / the scenario 'A use racing an eviction is ordered by the eviction snapshot' (order 31)")
	})
}
