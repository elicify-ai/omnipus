// cap_test.go — notifications spec T-05 / §8.5 (R-NC-4, D80; S-27, MIN-002):
// the per-user cap of 50 stays a safety bound, but eviction removes only
// handled or informational entries, oldest first; unresolved Needs-you
// entries (approval_requested, question_asked, goal_paused — unread and
// unresolved) are NEVER evicted, so a file may hold more than 50 entries when
// more than 50 requests are waiting. The cap is therefore not a hard bound;
// the age rule is. Fixtures use recent timestamps: the §8.5 age sweep (30
// days, on every write) would otherwise delete the seeds before the cap
// logic runs.

package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// capBase is one day old — inside the 30-day age window, far from the sweep.
var capBase = time.Now().Add(-24 * time.Hour)

func capEntry(recipient, id, kind string, read bool, at time.Time) Notification {
	return Notification{
		Recipient: recipient, ID: id, Type: kind,
		Title: "cap entry " + id, Severity: "info",
		Read: read, CreatedAtMs: at.UnixMilli(), CoalesceKey: "cap:" + id,
	}
}

func mustCreate(t *testing.T, s *Store, n Notification) {
	t.Helper()
	if _, err := s.Create(n); err != nil {
		t.Fatalf("Create(%s): %v", n.ID, err)
	}
}

func capIDs(t *testing.T, s *Store, recipient string) map[string]bool {
	t.Helper()
	list, err := s.ListForUser(recipient)
	require.NoError(t, err)
	ids := make(map[string]bool, len(list))
	for _, n := range list {
		ids[n.ID] = true
	}
	return ids
}

// TestCap_NeverEvictsUnresolvedNeedsYou: the oldest entry overall is an
// unresolved approval; eviction must spend the handled entries first and then
// the older unhandled informational ones — the waiting approval is never a
// candidate (§8.5). The file crosses the cap by THREE with only TWO handled
// entries present, so a regression that treats a waiting Needs-you entry as
// an ordinary eviction candidate must reach past the two handled entries
// straight into the approval — the oldest non-handled entry in the file — and
// evict it. (The earlier 49-handled-fillers form let such a regression pass:
// with every filler handled, the mutation's extra victims were all handled
// entries too, and the approval was never reached.)
func TestCap_NeverEvictsUnresolvedNeedsYou(t *testing.T) {
	s := newTestStore(t)

	// The one unresolved Needs-you entry — oldest in the file, and under the
	// regression the third entry the evictor reaches.
	mustCreate(t, s, capEntry("dana", "n-approval-old", "approval_requested", false, capBase))
	// Two handled informational entries — the natural first eviction victims.
	for i := 0; i < 2; i++ {
		mustCreate(t, s, capEntry("dana", "n-done-"+string(rune('a'+i)), "task_finished", true, capBase.Add(time.Duration(i+1)*time.Millisecond)))
	}
	// Fifty unhandled informational entries, all newer than the approval.
	for i := 0; i < 50; i++ {
		mustCreate(t, s, capEntry("dana", "n-info-"+string(rune('a'+i)), "task_failed", false, capBase.Add(10*time.Millisecond+time.Duration(i)*time.Millisecond)))
	}

	list, err := s.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, list, 50, "§8.5: the cap still bounds the file at 50")

	ids := capIDs(t, s, "dana")
	assert.True(t, ids["n-approval-old"],
		"§8.5: an unresolved Needs-you entry is never evicted, not even the oldest entry in the file")
	assert.False(t, ids["n-done-a"], "§8.5: eviction removes handled entries first")
	assert.False(t, ids["n-done-b"], "§8.5: eviction removes handled entries first")
	assert.False(t, ids["n-info-a"], "§8.5: then the oldest unhandled informational entries")
	assert.True(t, ids["n-info-z"], "the newest entries are kept")
}

// TestCap_NeedsYouFloodSurvives (S-27, MIN-002): with 51 unresolved
// Needs-you entries and 3 handled ones, the 3 handled are evicted and all 51
// Needs-you entries survive — the file may hold more than 50 entries.
func TestCap_NeedsYouFloodSurvives(t *testing.T) {
	s := newTestStore(t)

	needsYouKinds := []string{"approval_requested", "question_asked", "goal_paused"}
	floodID := func(i int) string {
		return "n-need-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
	}
	for i := 0; i < 51; i++ {
		mustCreate(t, s, capEntry("dana", floodID(i), needsYouKinds[i%len(needsYouKinds)], false, capBase.Add(time.Duration(i)*time.Millisecond)))
	}
	for i := 0; i < 3; i++ {
		mustCreate(t, s, capEntry("dana", "n-done-"+string(rune('a'+i)), "task_finished", true, capBase.Add(200*time.Millisecond+time.Duration(i)*time.Millisecond)))
	}

	ids := capIDs(t, s, "dana")
	for i := 0; i < 51; i++ {
		assert.Truef(t, ids[floodID(i)],
			"§8.5/MIN-002: waiting Needs-you entry %q survives the cap", floodID(i))
	}
	assert.False(t, ids["n-done-a"], "§8.5: handled entries are the eviction candidates")

	list, err := s.ListForUser("dana")
	require.NoError(t, err)
	assert.Greater(t, len(list), 50,
		"§8.5/MIN-002: the cap is not a hard bound while Needs-you entries wait")
}
