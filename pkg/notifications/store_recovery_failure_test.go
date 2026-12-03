// store_recovery_failure_test.go — brief-22/23 silent-failure finding SF-N1:
// no read or write may ever answer at or below a revision this store already
// published, whatever happened to the recipient's file outside the store or
// to the recovery itself.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §8.4.3: the counter is "strictly increasing" — every answered revision
//     sits above every revision previously published for that recipient
//     (floor B: "a tab ignores a list whose `revision` is lower than the
//     newest revision it has already applied", §8.4.3).
//   - §8.4.1 (as amended by gate finding B3, 2026-12-03): after quarantine
//     or replace_unreadable the counter restarts "at a value above every
//     revision previously published".
//   - §8.5: a file that cannot be saved over "is left for the next attempt"
//     — the corrupt original survives a failed recovery attempt.
//
// Four failure modes are pinned:
//
//	A. The recipient file is removed outside the store after revisions
//	   were published. A missing file reads as revision 0; the store must
//	   bring the next read back above its own published high-water mark
//	   (fa2890479's catchUpLocked), never answer 0.
//	B. The recipient file is replaced outside the store by an OLDER copy
//	   (a restored backup). The older revision must never be answered as
//	   the store revision; the copy's entries are kept and the file is
//	   brought forward above the published mark, saved once.
//	C. The replacement save cannot complete (the mid-flight window the
//	   copy-then-replace design exists for is not buildable with portable
//	   permissions, so the premise is its reachable form: a read-only
//	   store directory at the recovery attempt). The store must refuse a
//	   fabricated recovered list it could not save, and the corrupt
//	   original must survive.
//	D. The wall clock steps back (NTP correction, a synced home from an
//	   ahead machine): the time-based recovery revision must still land
//	   above a published revision the clock has already passed.
//
// A, B, C and D are RED on 278c285ba (the pre-fix recovery answers 0 for a
// missing file, answers the older copy's own revision, answers a recovery it
// never saved, and cannot exceed a revision the clock passed). All are GREEN
// on the fix (fa2890479 + ff4905ed6: catchUpLocked, the published floor,
// copy-then-replace quarantine).
package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sfRecipientFile(t *testing.T, store *Store, user string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(user))
	return filepath.Join(store.Dir(), "u_"+hex.EncodeToString(sum[:])+".json")
}

func sfAheadRevision() int64 {
	// A revision the clock has already passed: §8.4.1's amendment makes
	// recovery revisions time-based, so a clock that ran ahead (or a synced
	// home from an ahead machine) leaves published revisions above the
	// current wall clock.
	return time.Now().Add(24 * time.Hour).UnixMilli()
}

func TestRecoveryFailure_NeverPublishesRevisionAtOrBelowPublished_SF1(t *testing.T) {
	const user = "dana"

	t.Run("recipient_file_removed_outside_restarts_above_published", func(t *testing.T) {
		store := NewStore(t.TempDir())
		published := int64(0)
		for i := 0; i < 2; i++ {
			_, err := store.Create(Notification{
				Recipient:   user,
				Type:        TypeScheduleFailed,
				Title:       fmt.Sprintf(`Scheduled task "Nightly report" failed %d`, i),
				Severity:    SeverityError,
				CoalesceKey: fmt.Sprintf("schedule:sf1a-%d", i),
			})
			require.NoError(t, err, "setup: create entry %d", i)
			_, rev, err := store.List(user)
			require.NoError(t, err)
			published = rev
		}
		require.GreaterOrEqual(t, published, int64(2), "setup: published revisions exist")

		// The file is removed outside the store (a wiped data dir, a
		// syncing tool). The store still knows what it published.
		file := sfRecipientFile(t, store, user)
		require.FileExists(t, file, "setup: the recipient file exists")
		require.NoError(t, os.Remove(file), "setup: the file is removed outside the store")

		// The next read must be at a revision above the store's own
		// published high-water mark — a missing file reads as revision 0,
		// and 0 is exactly what floor B forbids.
		items, recovered, err := store.List(user)
		require.NoError(t, err, "§8.4.3: the missing file is recovered, never a read failure")
		require.Greater(t, recovered, published,
			"§8.4.3 strictly increasing + §8.4.3 floor B: after the file is removed outside the store, the next list is above the published high-water mark (SF-N1: it came back at %d, published %d)", recovered, published)
		require.Empty(t, items, "the removed file's entries are gone — the fresh document holds none")

		// And the counter keeps climbing from there.
		created, err := store.Create(Notification{
			Recipient:   user,
			Type:        TypeScheduleFailed,
			Title:       `Scheduled task "Nightly report" failed after the removal`,
			Severity:    SeverityError,
			CoalesceKey: "schedule:sf1a-after",
		})
		require.NoError(t, err, "§8.2: the write succeeds on the recovered store")
		require.Greater(t, created.Revision, published,
			"§8.4.3: the entry written after the removal publishes above the published high-water mark (SF-N1: %d ≤ %d)", created.Revision, published)
	})

	t.Run("recipient_file_replaced_by_older_copy_restarts_and_keeps_entries", func(t *testing.T) {
		store := NewStore(t.TempDir())
		// Two real writes: after the first, snapshot the file bytes — that
		// snapshot IS the older copy the scenario restores.
		_, err := store.Create(Notification{
			Recipient:   user,
			Type:        TypeScheduleFailed,
			Title:       `Scheduled task "Nightly report" failed (older copy's entry)`,
			Severity:    SeverityError,
			CoalesceKey: "schedule:sf1b-old",
		})
		require.NoError(t, err, "setup: the first write succeeds")
		file := sfRecipientFile(t, store, user)
		olderCopy, err := os.ReadFile(file)
		require.NoError(t, err, "setup: the older copy is snapshotted")
		var olderDoc struct {
			Revision int64 `json:"revision"`
		}
		require.NoError(t, json.Unmarshal(olderCopy, &olderDoc), "setup: the snapshot decodes")
		olderRevision := olderDoc.Revision

		_, err = store.Create(Notification{
			Recipient:   user,
			Type:        TypeScheduleFailed,
			Title:       `Scheduled task "Nightly report" failed (newer)`,
			Severity:    SeverityError,
			CoalesceKey: "schedule:sf1b-new",
		})
		require.NoError(t, err, "setup: the second write succeeds")
		_, published, err := store.List(user)
		require.NoError(t, err)
		require.Greater(t, published, olderRevision, "setup: a newer revision was published")

		// The file is replaced outside the store by the older copy (a
		// restored backup): readable, valid, but behind the published mark.
		require.NoError(t, os.WriteFile(file, olderCopy, 0o600),
			"setup: the file is replaced by the older copy")

		// The next read must restart above the published mark, keep the
		// older copy's entries, and answer with one stable store revision.
		items, recovered, err := store.List(user)
		require.NoError(t, err, "§8.4.3: the behind-copy is brought forward, never a read failure")
		require.Greater(t, recovered, published,
			"§8.4.3 strictly increasing + §8.4.3 floor B: a file replaced by an older copy is never answered at its own lower revision (SF-N1: answered %d ≤ published %d)", recovered, published)
		require.Len(t, items, 1, "the older copy's entries are kept by the catch-up")
		assert.Equal(t, "schedule:sf1b-old", items[0].CoalesceKey,
			"the kept entry is the older copy's own")

		// The catch-up saved once: a second read answers the same revision
		// and changes nothing.
		_, again, err := store.List(user)
		require.NoError(t, err)
		require.Equal(t, recovered, again, "§8.4.3: the catch-up is saved once — the second read is stable at the restarted revision")
	})

	t.Run("failed_replacement_save_answers_nothing_below_published", func(t *testing.T) {
		store := NewStore(t.TempDir())
		// A real write first, so the recipient's lock sidecar exists the way
		// it does in any installed store (the healthy List below never takes
		// the sidecar lock; without it the read-only directory would fail
		// the lock itself and the premise would say nothing about recovery).
		_, err := store.Create(Notification{
			Recipient:   user,
			Type:        TypeScheduleFailed,
			Title:       `Scheduled task "Nightly report" failed once`,
			Severity:    SeverityError,
			CoalesceKey: "schedule:sf1c",
		})
		require.NoError(t, err, "setup: the sidecar-creating write succeeds")

		// A published revision above the current wall clock — same fixture
		// as subtest D. Generic JSON at the §15.2 name, no internal struct.
		published := sfAheadRevision()
		file := sfRecipientFile(t, store, user)
		ahead := fmt.Sprintf(`{"username":%q,"revision":%d,"items":[]}`, user, published)
		require.NoError(t, os.WriteFile(file, []byte(ahead), 0o600),
			"setup: the entries file holds the ahead revision")
		_, seen, err := store.List(user)
		require.NoError(t, err, "setup: the file reads")
		require.Equal(t, published, seen, "setup: the published revision is what the file holds")

		// The file becomes unreadable, and the replacement save cannot
		// happen: the store directory is read-only for the recovery attempt.
		require.NoError(t, os.WriteFile(file, []byte("{not json at all"), 0o600),
			"setup: the file is corrupted")
		// The chmod premise is a file-permission fact: 0o550 stops an
		// unprivileged writer only, so as root the premise cannot be built
		// and the fixture refuses to pretend (team-lead-accepted exception).
		if os.Geteuid() == 0 {
			t.Skip("fixture premise (0o550 makes the store directory read-only) does not hold for root")
		}
		require.NoError(t, os.Chmod(store.Dir(), 0o550), "setup: the store directory is read-only for the recovery attempt")
		t.Cleanup(func() { _ = os.Chmod(store.Dir(), 0o700) })

		// The next read: refuse, or answer above every published revision —
		// never a fabricated recovered list the store could not save, and
		// never at or below what was published (§8.4.1 + §8.4.3 floor B).
		items, recovered, err := store.List(user)
		if err == nil {
			require.Greater(t, recovered, published,
				"§8.4.1 + §8.4.3 floor B: a recovery that could not be saved must not be answered, and never at or below a published revision (SF-N1: answered %d ≤ published %d, with nothing persisted)", recovered, published)
			require.Empty(t, items, "the unsaved recovery's list holds no entries")
		}
		require.FileExists(t, file,
			"§8.5: the corrupt original is not lost while the replacement save fails — it is left for the next attempt")

		// The next write: refuse (§8.2 step 6 — no entry, nothing pushed) or
		// land above every published revision.
		created, err := store.Create(Notification{
			Recipient:   user,
			Type:        TypeScheduleFailed,
			Title:       `Scheduled task "Nightly report" failed after the failed replacement`,
			Severity:    SeverityError,
			CoalesceKey: "schedule:sf1c-after",
		})
		if err == nil {
			require.Greater(t, created.Revision, published,
				"§8.4.1: a write through the failed replacement carries a revision above every published one (SF-N1: %d)", created.Revision)
		}
	})

	t.Run("wall_clock_step_back_cannot_lower_the_recovery_revision", func(t *testing.T) {
		store := NewStore(t.TempDir())
		published := sfAheadRevision()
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
