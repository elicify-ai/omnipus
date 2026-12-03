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
//	A. The replacement save cannot complete. The mid-flight window the
//	   copy-then-replace design exists for (quarantine copy done,
//	   replacement save failing) is not buildable with portable
//	   permissions, so the premise is built from its reachable form: the
//	   store directory is read-only at the recovery attempt, so nothing
//	   — quarantine copy or replacement — can be saved. The store must
//	   then refuse to answer a fabricated recovered list: a recovery it
//	   could not save must not be answered at all, and never at or below
//	   a published revision (here above the clock, via the same ahead
//	   fixture as B), and the corrupt original must survive for the next
//	   attempt (§8.5: left in place, nothing saved over it).
//	B. The wall clock steps back (NTP correction, a synced home from a
//	   machine whose clock ran ahead). recoveryRevision() reads the clock
//	   at recovery time, so a published revision can legitimately sit
//	   above the current wall clock — and the recovery must still land
//	   above it.
//
// Both subtests are expected RED on 278c285ba: the pre-fix recovery answers
// lists it never saved (at the wall clock, below the published revision),
// and a time-based recovery cannot exceed a revision the clock already
// passed. Both are GREEN on the developer's fix (l1-gate-fix, 9efccacb7
// merged with this branch): a recovery that cannot be saved is a refused
// read/write with the corrupt file kept, and recoveryRevision's floor keeps
// the restart above everything published.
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
			CoalesceKey: "schedule:sf1-a",
		})
		require.NoError(t, err, "setup: the sidecar-creating write succeeds")

		// A published revision above the current wall clock — same fixture
		// as subtest B (§8.4.1 makes recovery revisions time-based, so a
		// clock that ran ahead leaves published revisions the clock has
		// passed). Generic JSON at the §15.2 name, no internal struct.
		published := time.Now().Add(24 * time.Hour).UnixMilli()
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
			CoalesceKey: "schedule:sf1-after",
		})
		if err == nil {
			require.Greater(t, created.Revision, published,
				"§8.4.1: a write through the failed replacement carries a revision above every published one (SF-N1: %d)", created.Revision)
		}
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
