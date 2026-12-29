package notifications

// unknown_kind_entry_1604_test.go — an entries file can hold an entry of a
// kind this build does not know, for example one a later build wrote before
// the person went back to this build (#1604). Saving another entry keeps the
// unknown one in the file as it was (the entry here has only fields this build
// knows; other fields are not covered). It is not listed, it does not count as
// unread, and it takes no place in the limit of 50 entries (notifications
// spec §8.5, Count): the limit still works on the entries that are shown.
// The retired Stop entry (stop_notice, spec §6 and D68) is the one kind that
// a save still removes from the file.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	unknownKindEntryID = "n-later-build"
	retiredStopEntryID = "n-old-stop"
)

// unknownKindDelivered splits what a save sends into the one new entry and the
// ids removed. A removal frame names ids only, never an entry.
func unknownKindDelivered(t *testing.T, sent []Delivery) (created string, removed []string) {
	t.Helper()
	for _, d := range sent {
		switch d.Frame {
		case FrameCreated:
			require.Empty(t, created, "one new entry per save")
			require.NotNil(t, d.Item)
			created = d.Item.ID
		case FrameDeleted, FrameCleared:
			removed = append(removed, d.RemovedIDs...)
		default:
			require.Failf(t, "unexpected frame", "%+v", d)
		}
	}
	require.NotEmpty(t, created, "the new entry is sent")
	return created, removed
}

// unknownKindStoredEntries reads the entries of the recipient's file.
func unknownKindStoredEntries(t *testing.T, path string) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	entries := make(map[string]map[string]any, len(doc.Items))
	for _, item := range doc.Items {
		id, ok := item["id"].(string)
		require.True(t, ok, "entry without an id: %v", item)
		require.NotContains(t, entries, id, "an id is stored once")
		entries[id] = item
	}
	return entries
}

func TestStore_EntryOfAnUnknownKindIsKeptButNotShownCountedOrLimited(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	now := time.Now()
	msAgo := func(ago time.Duration) int64 { return now.Add(-ago).UnixMilli() }

	// 49 unread entries of a current kind, written oldest first. One more save
	// brings the shown list to the limit of 50.
	items := make([]map[string]any, 0, 51)
	known := make([]string, 0, 49)
	for i := range 49 {
		id := fmt.Sprintf("n-known-%02d", i)
		known = append(known, id)
		items = append(items, map[string]any{
			"recipient": "dana", "id": id, "type": "task_failed", "category": "tasks_plans",
			"title": "Task failed", "severity": "error", "read": false,
			"created_at_ms": msAgo(time.Duration(100-i) * time.Minute), "revision": i + 1,
			"target": map[string]any{"screen": "task", "workspace_id": "ws-1", "task_id": id},
		})
	}
	// Unread, and neither the oldest nor the newest entry of the file.
	unknown := map[string]any{
		"recipient": "dana", "id": unknownKindEntryID, "type": "kind_from_a_later_build",
		"category": "system_wide", "title": "Written by a later build", "body": "Kept as written.",
		"severity": "warning", "read": false, "created_at_ms": msAgo(75 * time.Minute), "revision": 50,
		"target": map[string]any{"screen": "chat", "session_id": "sess-later"},
	}
	// The Stop entry as the previous release stored it: also unread, and also
	// neither the oldest nor the newest.
	retired := map[string]any{
		"recipient": "dana", "id": retiredStopEntryID, "type": "stop_notice",
		"category": "system_wide", "title": "Stop could not finish", "body": "Press Stop again.",
		"severity": "warning", "read": false, "created_at_ms": msAgo(80 * time.Minute), "revision": 48,
		"target": map[string]any{"screen": "chat", "session_id": "sess-old"},
	}
	items = append(items, unknown, retired)
	sum := sha256.Sum256([]byte("dana"))
	path := filepath.Join(dir, "u_"+hex.EncodeToString(sum[:])+".json")
	data, err := json.MarshalIndent(map[string]any{"username": "dana", "revision": 50, "items": items}, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	wantUnknown, err := json.Marshal(unknown)
	require.NoError(t, err)

	// A read hides both and writes nothing.
	list, err := s.ListForUser("dana")
	require.NoError(t, err)
	atStart := make([]string, 0, len(list))
	for _, n := range list {
		atStart = append(atStart, n.ID)
	}
	assert.ElementsMatch(t, known, atStart, "before any save: only entries of current kinds are listed")
	unread, err := s.UnreadCount("dana")
	require.NoError(t, err)
	assert.Equal(t, len(known), unread, "before any save: only entries of current kinds count as unread")
	afterRead, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(data), string(afterRead), "a read writes nothing")

	assertShownAndKept := func(shownIDs []string, when string) {
		t.Helper()
		list, err := s.ListForUser("dana")
		require.NoError(t, err)
		listed := make([]string, 0, len(list))
		for _, n := range list {
			listed = append(listed, n.ID)
		}
		assert.ElementsMatch(t, shownIDs, listed, "%s: every entry of a current kind within the limit is listed, the unknown one is not", when)
		unread, err := s.UnreadCount("dana")
		require.NoError(t, err)
		assert.Equal(t, len(shownIDs), unread, "%s: the unknown entry does not count as unread", when)
		entries := unknownKindStoredEntries(t, path)
		assert.Len(t, entries, len(shownIDs)+1, "%s: the file holds the shown entries and the unknown one", when)
		assert.NotContains(t, entries, retiredStopEntryID, "%s: the save removed the retired Stop entry", when)
		if assert.Contains(t, entries, unknownKindEntryID, "%s: the unknown entry is still in the file", when) {
			got, err := json.Marshal(entries[unknownKindEntryID])
			require.NoError(t, err)
			assert.JSONEq(t, string(wantUnknown), string(got), "%s: the unknown entry is kept as it was", when)
		}
	}

	// The first save: 49 + 1 shown entries, plus the unknown one in the file.
	first, removed := unknownKindDelivered(t, s.Notify(taskFailedEvent("report-1")))
	for _, id := range removed {
		assert.Equal(t, retiredStopEntryID, id, "nothing but the retired Stop entry is removed by the first save")
	}
	assertShownAndKept(append(slices.Clone(known), first), "after the first save")

	// The second save is the 51st shown entry: the oldest shown one makes room,
	// the unknown entry is not touched.
	second, removed := unknownKindDelivered(t, s.Notify(taskFailedEvent("report-2")))
	assert.Equal(t, []string{known[0]}, removed, "the oldest shown entry is removed")
	assertShownAndKept(append(slices.Clone(known[1:]), first, second), "after the second save")
}
