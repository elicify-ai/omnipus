// store_recovery_write_test.go — brief-22 gate finding N2: B3's recovery
// revision was pinned on the LIST path only (quarantine_revision_test.go
// corrupts the file and reads through Store.List). The spec's rule has no
// list-path exception, so this file pins the same ordering on the WRITE path
// and on the preferences replace.
//
// Oracle (notifications spec, frozen at 8c23aef87, as amended 2026-12-03 by
// gate finding B3):
//   - §8.4.1: "The server keeps one monotonic counter per recipient, the
//     store revision … After an unreadable file is quarantined, or replaced
//     with `replace_unreadable`, the counter restarts at a value above every
//     revision previously published (time-based), so it stays strictly
//     increasing but can jump." The counter is per recipient — the next
//     operation that touches the file, a write included, sees the recovered
//     counter.
//   - §8.4.3 floor B: "a tab ignores a list whose `revision` is lower than
//     the newest revision it has already applied" — a write-path recovery
//     that restarted at 0 would publish an entry below what open tabs hold.
//   - §15.2 file names: `u_<sha256(username)>.json` (entries) and the
//     preferences file's own per-user name; the corrupt file is quarantined
//     (§8.5), never silently overwritten.
//
// The fix's mechanism stays the backend owner's choice; the tests pin only
// the observable ordering and the quarantine.
package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func corruptEntriesFile(t *testing.T, store *Store, user string) string {
	t.Helper()
	file := filepath.Join(store.Dir(), "u_"+userFileHash(user)+".json")
	require.FileExists(t, file, "setup: the recipient file exists at its §15.2 name")
	require.NoError(t, os.WriteFile(file, []byte("{not json at all"), 0o600),
		"setup: the file is corrupted")
	return file
}

// userFileHash re-derives the §15.2 name hash the store uses, so the fixture
// corrupts exactly the store's own file.
func userFileHash(username string) string {
	sum := sha256.Sum256([]byte(username))
	return hex.EncodeToString(sum[:])
}

// TestWriteRecoversQuarantinedRecipient_AboveEverythingPublished_B3WritePath —
// the same §8.4.1 ordering as the B3 list-path test, reached through a
// producer-style write (Store.Create — the storage primitive under
// Store.Notify) with NO List in between: a producer that writes before any
// tab has listed must still land above everything published.
func TestWriteRecoversQuarantinedRecipient_AboveEverythingPublished_B3WritePath(t *testing.T) {
	store := NewStore(t.TempDir())
	const user = "dana"

	maxSeen := int64(0)
	for i := 0; i < 3; i++ {
		_, err := store.Create(Notification{
			Recipient:   user,
			Type:        TypeScheduleFailed,
			Title:       fmt.Sprintf(`Scheduled task "Nightly report" failed %d`, i),
			Severity:    SeverityError,
			CoalesceKey: fmt.Sprintf("schedule:job-%d", i),
		})
		require.NoError(t, err, "setup: create entry %d", i)
		_, rev, err := store.List(user)
		require.NoError(t, err)
		maxSeen = rev
	}
	require.GreaterOrEqual(t, maxSeen, int64(3), "setup: three saved changes published revisions")

	file := corruptEntriesFile(t, store, user)

	// The write that hits the corrupt file first — no read, no sweep, no
	// other touch before it.
	created, err := store.Create(Notification{
		Recipient:   user,
		Type:        TypeScheduleFailed,
		Title:       `Scheduled task "Nightly report" failed after recovery`,
		Severity:    SeverityError,
		CoalesceKey: "schedule:job-after-corrupt",
	})
	require.NoError(t, err, "§8.4.1: the write quarantines the corrupt file and succeeds — never a failed producer call")
	require.Greater(t, created.Revision, maxSeen,
		"§8.4.1 + §8.4.3 floor B: the entry written after the recovery carries a revision above every revision previously published (N2: it restarted at %d)", created.Revision)

	// The recovered document is the fresh list §8.5's quarantine describes:
	// only the just-created entry is in it, at the revision the write saved.
	items, rev, err := store.List(user)
	require.NoError(t, err)
	require.Len(t, items, 1, "§8.5: the quarantined file's entries are gone — the recovered document holds only the new entry")
	assert.Equal(t, created.ID, items[0].ID, "the recovered list holds the written entry")
	assert.Equal(t, created.Revision, rev,
		"§7.1 + §8.4.1: the store revision at the read is the write's own saved revision — nothing else wrote in between")
	require.FileExists(t, quarantineTargetOf(t, store.Dir(), file),
		"§8.5: the corrupt file was quarantined, not silently overwritten")
}

// TestPrefsReplaceUnreadable_RestartsAboveEverythingPublished_B3Prefs — the
// preferences half of §8.4.1's 2026-12-03 amendment: a replacement written
// with `replace_unreadable: true` restarts the file's revision above every
// revision previously published (§15.1 file body rule, :851). N2: only the
// unreadable-replace path's ordering was unpinned.
func TestPrefsReplaceUnreadable_RestartsAboveEverythingPublished_B3Prefs(t *testing.T) {
	store := NewStore(t.TempDir())
	const user = "dana"

	// Publish a real revision history first: two accepted updates, so the
	// published revision is a counter value, not the fresh-file 0.
	on := true
	upd := PreferencesUpdate{
		Global: map[string]SwitchPatch{"task_finished": {Notify: &on}},
	}
	exists := func(string) bool { return true }
	for i := 0; i < 2; i++ {
		prefs, err := store.UpdatePreferences(user, PreferencesUpdate{
			BaseRevision: store.Preferences(user).Revision,
			Global:       upd.Global,
		}, exists)
		require.NoError(t, err, "setup: accepted update %d", i+1)
		require.Greater(t, prefs.Revision, int64(i), "setup: §9.1's +1-per-accepted-update counter climbs")
	}
	published := store.Preferences(user).Revision
	require.GreaterOrEqual(t, published, int64(2), "setup: two accepted updates published revisions")

	// Corrupt the preferences file at its own per-user name.
	prefsFile := filepath.Join(store.Dir(), "u_"+userFileHash(user)+".prefs.json")
	require.FileExists(t, prefsFile, "setup: the preferences file exists")
	require.NoError(t, os.WriteFile(prefsFile, []byte("{not json at all"), 0o600),
		"setup: the preferences file is corrupted")

	// The confirmed replace (§9.2 replace_unreadable: true) succeeds and
	// restarts the counter above everything published.
	replaced, err := store.UpdatePreferences(user, PreferencesUpdate{
		BaseRevision:      0,
		ReplaceUnreadable: true,
		Global:            upd.Global,
	}, exists)
	require.NoError(t, err, "§9.2: the confirmed replace proceeds over an unreadable file")
	require.Greater(t, replaced.Revision, published,
		"§15.1 (:851) + §8.4.1: the replaced file's revision restarts above every revision previously published (N2: it restarted at %d)", replaced.Revision)
	assert.Equal(t, replaced.Revision, store.Preferences(user).Revision,
		"§9.1: the replaced revision is the stored one — the replace really wrote")
	assert.True(t, replaced.Global["task_finished"].Notify,
		"§9.2: the replace applies the update's own values to the fresh file")
}
