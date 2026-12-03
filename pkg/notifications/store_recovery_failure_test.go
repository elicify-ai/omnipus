// store_recovery_failure_test.go — brief-22 silent-failure finding SF-N1
// (RED until the developer's fix lands on l1-gate-fix): the recovery path's
// own failure modes must never publish a revision at or below what was
// already published.
//
// Oracle (notifications spec, frozen at 8c23aef87, §8.4.1 as amended by gate
// finding B3, 2026-12-03; §8.4.3 floor B; §8.5 quarantine):
//   - "After an unreadable file is quarantined … the counter restarts at a
//     value above every revision previously published (time-based), so it
//     stays strictly increasing but can jump."
//   - floor B: "a tab ignores a list whose `revision` is lower than the
//     newest revision it has already applied" — a recovery that surfaces
//     revision 0, or any revision below a published one, makes every open
//     tab ignore the recovered list and every recovered entry.
//
// Two failure modes are pinned:
//
//	A. The replacement save fails after the quarantine's rename succeeded
//	   (the rename needs only directory-modify permission; the atomic
//	   write can still fail — ENOSPC, or a permission flip between the
//	   two steps). The dangerous on-disk state is exactly: no entries
//	   file, revisions already published from the lost one. Neither
//	   trigger is deterministic in a test, so the state is fixtures
//	   directly; how it arose does not change what the next reader must
//	   do.
//	B. The wall clock steps back (NTP correction, a synced home from a
//	   machine whose clock ran ahead). recoveryRevision() reads the clock
//	   at recovery time, so a published revision can legitimately sit
//	   above the current wall clock — and the recovery must still land
//	   above it.
//
// Both subtests are expected RED at 278c285ba: the missing file reads as an
// empty document at revision 0, and a time-based recovery cannot exceed a
// revision the clock already passed.
package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func sfRecipientFile(t *testing.T, store *Store, user string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(user))
	return filepath.Join(store.Dir(), "u_"+hex.EncodeToString(sum[:])+".json")
}

func TestRecoveryFailure_NeverPublishesRevisionAtOrBelowPublished_SF1(t *testing.T) {
	const user = "dana"

	t.Run("failed_replacement_save_leaves_no_revision_zero_file", func(t *testing.T) {
		store := NewStore(t.TempDir())
		maxSeen := int64(0)
		for i := 0; i < 2; i++ {
			_, err := store.Create(Notification{
				Recipient:   user,
				Type:        TypeScheduleFailed,
				Title:       fmt.Sprintf(`Scheduled task "Nightly report" failed %d`, i),
				Severity:    SeverityError,
				CoalesceKey: fmt.Sprintf("schedule:sf1-%d", i),
			})
			require.NoError(t, err, "setup: create entry %d", i)
			_, rev, err := store.List(user)
			require.NoError(t, err)
			maxSeen = rev
		}
		require.GreaterOrEqual(t, maxSeen, int64(2), "setup: published revisions exist")

		// The exact on-disk state a failed replacement save leaves: the
		// quarantine's rename moved the unreadable file aside (§8.5's
		// .corrupt-<unixnano> sibling) and nothing was written in its place.
		file := sfRecipientFile(t, store, user)
		require.FileExists(t, file, "setup: the recipient file exists")
		require.NoError(t, os.Rename(file, file+fmt.Sprintf(".corrupt-%d", time.Now().UnixNano())),
			"setup: the unreadable file is quarantined aside")
		require.NoFileExists(t, file, "setup: the replacement save did not happen — no entries file remains")

		// The next read: the recovered list must sit above everything
		// published from the lost file — never at 0 (floor B).
		_, recovered, err := store.List(user)
		require.NoError(t, err, "§8.5: the missing file after a quarantine reads as an empty recovered list, never a read failure")
		require.Greater(t, recovered, maxSeen,
			"§8.4.1 + §8.4.3 floor B: after a quarantine whose replacement save failed, the next list is at a revision above every revision already published (SF-N1: it came back at %d)", recovered)

		// The next write: the entry it saves must publish above the lost
		// file's revisions too.
		created, err := store.Create(Notification{
			Recipient:   user,
			Type:        TypeScheduleFailed,
			Title:       `Scheduled task "Nightly report" failed after the failed replacement`,
			Severity:    SeverityError,
			CoalesceKey: "schedule:sf1-after",
		})
		require.NoError(t, err, "§8.2: the write succeeds on the recovered store")
		require.Greater(t, created.Revision, maxSeen,
			"§8.4.1: the entry written after the failed replacement save carries a revision above every revision already published (SF-N1: it came back at %d)", created.Revision)
	})

	t.Run("wall_clock_step_back_cannot_lower_the_recovery_revision", func(t *testing.T) {
		store := NewStore(t.TempDir())
		// A revision the clock already passed: §8.4.1's amendment makes
		// recovery revisions time-based, so a clock that ran ahead (or a
		// synced home from an ahead machine) leaves published revisions
		// above the current wall clock. The file is written as generic JSON
		// with the §15.2 name, so the fixture depends on no internal struct.
		published := time.Now().Add(24 * time.Hour).UnixMilli()
		file := sfRecipientFile(t, store, user)
		doc := fmt.Sprintf(`{"username":%q,"revision":%d,"items":[]}`, user, published)
		require.NoError(t, os.MkdirAll(store.Dir(), 0o700), "setup: the store directory exists")
		require.NoError(t, os.WriteFile(file, []byte(doc), 0o600), "setup: the entries file holds the ahead revision")
		_, seen, err := store.List(user)
		require.NoError(t, err, "setup: the file reads")
		require.Equal(t, published, seen, "setup: the published revision is what the file holds")

		// The file becomes unreadable; the recovery must restart ABOVE the
		// published revision even though the current clock is behind it.
		require.NoError(t, os.WriteFile(file, []byte("{not json at all"), 0o600),
			"setup: the file is corrupted")
		_, recovered, err := store.List(user)
		require.NoError(t, err, "§8.5: the corrupt file is quarantined, never a read failure")
		require.Greater(t, recovered, published,
			"§8.4.1 + §8.4.3 floor B: a wall-clock step back must not give the recovery a revision below one already published (SF-N1: %d ≤ published %d)", recovered, published)
	})
}
