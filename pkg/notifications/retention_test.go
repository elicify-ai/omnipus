// retention_test.go — notifications spec T-04 / §8.5 age rule: every entry
// with created_at_ms ≥ 30×24h old is deleted — waiting Needs-you entries
// included (D80). Sweep at start-up, every 6 h, and on every write to that
// recipient's file; the sweep removes everything due for a recipient in one
// store change and sends all its ids in ONE notification_cleared frame
// (§7.2, no batch cap — chief-architect landing-1 check change 2).
// Quarantined corrupt files (<file>.corrupt-<unixnano>) older than 30 days
// are deleted by the same sweep. Aged fixtures are produced by editing the
// recipient's file after creation (entries age in place in real installs);
// creating them old would be swept by the on-write sweep itself — which the
// first test pins as its own behaviour.

package notifications

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ageEntriesInFile rewrites two entries' created_at_ms to 31 days ago —
// exactly how entries age between writes in a real install.
func ageEntriesInFile(t *testing.T, s *Store, username string, ids []string) {
	t.Helper()
	path := s.userFile(username)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc recipientDoc
	require.NoError(t, json.Unmarshal(raw, &doc))
	old := time.Now().Add(-31 * 24 * time.Hour).UnixMilli()
	for i := range doc.Items {
		for _, id := range ids {
			if doc.Items[i].ID == id {
				doc.Items[i].CreatedAtMs = old
			}
		}
	}
	out, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, out, 0o600))
}

// removalDeliveries filters a Notify/Sweep result to the removal frames
// (notification_deleted for one id, notification_cleared for several — §7.2).
func removalDeliveries(deliveries []Delivery) []Delivery {
	var out []Delivery
	for _, d := range deliveries {
		if d.Frame == FrameCleared || d.Frame == FrameDeleted {
			out = append(out, d)
		}
	}
	return out
}

// TestSweep_OnWriteDeletesAgedEntriesInOneStoreChange pins the write-path
// sweep: the write that lands a new entry also removes everything due, in one
// store change, reported as one cleared frame.
func TestSweep_OnWriteDeletesAgedEntriesInOneStoreChange(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	recent := now.Add(-time.Hour)

	mustCreate(t, s, capEntry("dana", "old-approval", "approval_requested", false, recent))
	mustCreate(t, s, capEntry("dana", "old-failed", "task_failed", true, recent))
	mustCreate(t, s, capEntry("dana", "new-approval", "approval_requested", false, recent))
	mustCreate(t, s, capEntry("dana", "new-failed", "task_failed", true, recent))

	list, revBefore, err := s.List("dana")
	require.NoError(t, err)
	require.Len(t, list, 4, "setup: no sweep on a read — reading never deletes")
	ageEntriesInFile(t, s, "dana", []string{"old-approval", "old-failed"})

	// The write that lands a new entry runs the sweep for this recipient.
	// task_failed defaults notify on (§6), so the store path is taken.
	deliveries := s.Notify(Event{
		Kind: TypeTaskFailed, Title: "Task \"sweep\" failed", Body: "boom",
		Target:   Target{Screen: ScreenTask, WorkspaceID: "ws-1", TaskID: "t-sweep"},
		Audience: everyone("dana"),
	})

	cleared := removalDeliveries(deliveries)
	require.Len(t, cleared, 1, "§7.2: one recipient's sweep is ONE removal frame")
	assert.Equal(t, "dana", cleared[0].Recipient)
	assert.ElementsMatch(t, []string{"old-approval", "old-failed"}, cleared[0].RemovedIDs,
		"§8.5/D80: the aged entries leave in the one frame — the waiting Needs-you entry included")
	assert.Greater(t, cleared[0].Revision, revBefore, "§8.4.1: the removal frame carries the store revision")

	list, _, err = s.List("dana")
	require.NoError(t, err)
	require.Len(t, list, 3)
	ids := capIDs(t, s, "dana")
	assert.True(t, ids["new-approval"], "§8.5: entries inside the 30-day window stay — needs-you included")
	assert.True(t, ids["new-failed"])
	assert.False(t, ids["old-approval"])
}

// TestSweep_ExplicitCallDeletesEverythingDue pins the standalone entry point
// (start-up / every 6 h): Sweep deletes every aged entry of every recipient
// it covers and reports them, deletes quarantined corrupt files older than
// 30 days (S-25: age read from the file name's corrupt-<unixnano> suffix,
// not its mtime), and a second sweep changes nothing.
func TestSweep_ExplicitCallDeletesEverythingDue(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	mustCreate(t, s, capEntry("dana", "aged", "task_finished", true, now.Add(-time.Hour)))
	ageEntriesInFile(t, s, "dana", []string{"aged"})

	// A quarantined corrupt entries file 31 days old, and a fresh one.
	oldQuarantine := fmt.Sprintf("%s.corrupt-%d", s.userFile("dana"), now.Add(-31*24*time.Hour).UnixNano())
	require.NoError(t, os.WriteFile(oldQuarantine, []byte("{"), 0o600))
	freshQuarantine := fmt.Sprintf("%s.corrupt-%d", s.userFile("dana"), now.UnixNano())
	require.NoError(t, os.WriteFile(freshQuarantine, []byte("{"), 0o600))

	first := removalDeliveries(s.Sweep(now))
	require.Len(t, first, 1)
	assert.Equal(t, FrameDeleted, first[0].Frame,
		"§7.2: one aged id is one notification_deleted frame")
	assert.ElementsMatch(t, []string{"aged"}, first[0].RemovedIDs)

	list, _, err := s.List("dana")
	require.NoError(t, err)
	assert.Empty(t, list, "§8.5/D80: the aged entry is gone")

	_, err = os.Stat(oldQuarantine)
	assert.True(t, errors.Is(err, os.ErrNotExist), "§8.5/S-25: a corrupt-quarantine file older than 30 days is swept")
	_, err = os.Stat(freshQuarantine)
	assert.NoError(t, err, "§8.5/S-25: a fresh quarantine file stays")

	second := s.Sweep(now)
	assert.Empty(t, second, "§8.4.3: a repeated sweep/clear changes nothing")
}

// TestSweep_AgeBoundaryAtExactly30DaysDeletes pins §8.5's age boundary
// exactly: "every entry with created_at_ms ≥ 30×24h old is deleted" (D80:
// waiting Needs-you entries included). An entry created EXACTLY 30 days ago
// at the sweep instant is due — the removal comparison is inclusive. A
// strict-inequality regression (`<` instead of `<=`) leaves the boundary
// entry in the file and this test fails. The 30×24h age here is the spec's,
// written as a literal so a drift of the code's own retention constant away
// from §8.5 is caught too.
func TestSweep_AgeBoundaryAtExactly30DaysDeletes(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()

	mustCreate(t, s, capEntry("dana", "boundary", "task_finished", true, now.Add(-time.Hour)))
	// Age the entry to exactly the boundary millisecond, in the file, the way
	// a real install ages entries between writes.
	path := s.userFile("dana")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc recipientDoc
	require.NoError(t, json.Unmarshal(raw, &doc))
	exactBoundary := now.Add(-30 * 24 * time.Hour).UnixMilli()
	for i := range doc.Items {
		doc.Items[i].CreatedAtMs = exactBoundary
	}
	out, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, out, 0o600))

	removed := removalDeliveries(s.Sweep(now))
	require.Len(t, removed, 1, "§8.5: an entry exactly 30×24h old is due at the boundary")
	assert.Equal(t, FrameDeleted, removed[0].Frame, "§7.2: one boundary id is one notification_deleted frame")
	assert.ElementsMatch(t, []string{"boundary"}, removed[0].RemovedIDs,
		"§8.5/D80: the boundary entry itself is removed — created ≥ 30 days old is deleted")

	list, _, err := s.List("dana")
	require.NoError(t, err)
	assert.Empty(t, list, "§8.5: the exactly-30-day entry does not survive its own boundary")
}
