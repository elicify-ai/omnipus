// cap_test.go — notifications spec T-05 / §8.5 (R-NC-4, D80; S-27, MIN-002):
// the per-user cap of 50 stays a safety bound, but eviction removes only
// handled or informational entries, oldest first; unresolved Needs-you
// entries (approval_requested, question_asked, goal_paused — unread and
// unresolved) are NEVER evicted, so a file may hold more than 50 entries when
// more than 50 requests are waiting. The cap is therefore not a hard bound;
// the age rule is. Every expectation below is §8.5's wording, not the current
// retain() behaviour (which blindly keeps the newest 50).

package notifications

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const capBaseMs = 1_760_000_000_000

func capEntry(recipient, id, kind string, read bool, at int64) Notification {
	return Notification{
		Recipient: recipient, ID: id, Type: kind,
		Title: "cap entry " + id, Severity: "info",
		Read: read, CreatedAtMs: at, CoalesceKey: "cap:" + id,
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
// unresolved approval; the 51st creation must evict the oldest handled
// informational entry instead (§8.5).
func TestCap_NeverEvictsUnresolvedNeedsYou(t *testing.T) {
	s := newTestStore(t)

	// The one unresolved Needs-you entry — oldest in the file.
	_, err := s.Create(capEntry("dana", "n-approval-old", "approval_requested", false, capBaseMs))
	require.NoError(t, err)
	// 49 handled informational entries, all newer than the approval.
	for i := 0; i < 49; i++ {
		_, err := s.Create(capEntry("dana", "n-info-"+string(rune('a'+i)), "task_finished", true, capBaseMs+int64(i)+1))
		require.NoError(t, err)
	}
	// The 51st creation crosses the cap.
	_, err = s.Create(capEntry("dana", "n-info-new", "task_finished", true, capBaseMs+100))
	require.NoError(t, err)

	list, err := s.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, list, 50, "§8.5: the cap still bounds handled/informational entries")

	ids := capIDs(t, s, "dana")
	assert.True(t, ids["n-approval-old"],
		"§8.5: an unresolved Needs-you entry is never evicted, not even the oldest")
	assert.False(t, ids["n-info-a"],
		"§8.5: eviction removes the oldest handled informational entry")
	assert.True(t, ids["n-info-new"], "the entry that crossed the cap is kept")
}

// TestCap_NeedsYouFloodSurvives (S-27, MIN-002): with 51 unresolved
// Needs-you entries and 3 handled ones, the 3 handled are evicted and all 51
// Needs-you entries survive — the file may hold more than 50 entries.
func TestCap_NeedsYouFloodSurvives(t *testing.T) {
	s := newTestStore(t)

	needsYouKinds := []string{"approval_requested", "question_asked", "goal_paused"}
	for i := 0; i < 51; i++ {
		kind := needsYouKinds[i%len(needsYouKinds)]
		_, err := s.Create(capEntry("dana", "n-need-"+string(rune('a'+i/26))+string(rune('a'+i%26)), kind, false, capBaseMs+int64(i)))
		require.NoError(t, err)
	}
	for i := 0; i < 3; i++ {
		_, err := s.Create(capEntry("dana", "n-done-"+string(rune('a'+i)), "task_finished", true, capBaseMs+200+int64(i)))
		require.NoError(t, err)
	}

	ids := capIDs(t, s, "dana")
	for i := 0; i < 51; i++ {
		id := "n-need-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		assert.Truef(t, ids[id],
			"§8.5/MIN-002: waiting Needs-you entry %q survives the cap", id)
	}
	assert.False(t, ids["n-done-a"], "§8.5: handled entries are the eviction candidates")

	list, err := s.ListForUser("dana")
	require.NoError(t, err)
	assert.Greater(t, len(list), 50,
		"§8.5/MIN-002: the cap is not a hard bound while Needs-you entries wait")
}
