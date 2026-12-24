// store_write_order_tie_test.go — the same-millisecond tie contract for the
// per-user list and the cap (task 2, lead brief 2026-12-05; RED on the old
// store, GREEN from 5e9e50f256 on).
//
// Oracle (spec, never the implementation): notifications-spec.md §8.2
// step 6 (line 770) — every store write appends under the recipient's
// sidecar lock and bumps the revision, so file order IS write order. §3
// module table (line 173) and C5 (line 263): the recipient's list keeps
// the "cap 50 newest" — newest means latest-written, never a random id:
// ids are unguessable tokens (ntf_<random hex>), so comparing them is a
// coin flip, not an order ("Never break ties by ID: ids are random").
// Within one shared millisecond, newest first therefore means
// LATER-WRITTEN FIRST — in a fresh store, after the store is reopened
// from disk, and in the cap, which must evict the EARLIEST-WRITTEN entry
// of a tie first.
//
// Determinism: every entry carries an EXPLICIT id chosen so the banned id
// tie-break provably inverts the expected order (the first-written entry
// holds the lexicographically LARGEST id), and every entry shares one
// CreatedAtMs, so the old behaviour fails this test on EVERY run rather
// than by chance.
//
// Mutants that must die (named in the brief):
//   M1 — the id tie-break restored in sortNewestFirst: subtests
//        "later-written first" and "reopened from disk" fail (the
//        first-written zebra id sorts above the apple id).
//   M2 — the reverse step (slices.Reverse) removed: the stable sort keeps
//        file order for ties, so the same two subtests fail (earliest
//        written comes back first).
//   M3 — the id tie-break restored in applyCap's eviction order: the cap
//        evicts the LAST-written entry of the tie, and "cap evicts
//        earliest-written" fails.

package notifications

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListForUser_SameMillisecondTiesFollowWriteOrder(t *testing.T) {
	// One shared millisecond: every entry below is stamped with exactly this
	// value, so the whole fixture is one tie group by construction (not by
	// hoping two writes land inside the same millisecond).
	sharedMs := time.Now().UnixMilli()

	t.Run("later-written first in a fresh store", func(t *testing.T) {
		store := NewStore(t.TempDir())
		// The first-written entry carries the lexicographically LARGER id, so
		// the banned id tie-break would sort it first and fail this subtest
		// deterministically instead of by chance.
		_, err := store.Create(Notification{Recipient: "tie-owner", ID: "ntf_tie-zebra-written-first", Type: "task_started", Title: "written first", CreatedAtMs: sharedMs})
		require.NoError(t, err)
		_, err = store.Create(Notification{Recipient: "tie-owner", ID: "ntf_tie-apple-written-second", Type: "task_started", Title: "written second", CreatedAtMs: sharedMs})
		require.NoError(t, err)

		list, err := store.ListForUser("tie-owner")
		require.NoError(t, err)
		require.Len(t, list, 2, "both same-millisecond entries are stored")
		assert.Equal(t, "ntf_tie-apple-written-second", list[0].ID,
			"§8.2 step 6: within one millisecond the list is later-written first — never a random-id coin flip")
		assert.Equal(t, "ntf_tie-zebra-written-first", list[1].ID)
	})

	t.Run("the same order after the store is reopened from disk", func(t *testing.T) {
		dir := t.TempDir()
		store := NewStore(dir)
		_, err := store.Create(Notification{Recipient: "tie-owner", ID: "ntf_tie-zebra-written-first", Type: "task_started", Title: "written first", CreatedAtMs: sharedMs})
		require.NoError(t, err)
		_, err = store.Create(Notification{Recipient: "tie-owner", ID: "ntf_tie-apple-written-second", Type: "task_started", Title: "written second", CreatedAtMs: sharedMs})
		require.NoError(t, err)

		reopened := NewStore(dir)
		list, err := reopened.ListForUser("tie-owner")
		require.NoError(t, err)
		require.Len(t, list, 2, "the reopen finds both entries")
		assert.Equal(t, "ntf_tie-apple-written-second", list[0].ID,
			"the write order is the saved file order, so the tie order survives a reopen")
		assert.Equal(t, "ntf_tie-zebra-written-first", list[1].ID)
	})

	t.Run("the cap evicts the earliest-written entry of a tie first", func(t *testing.T) {
		store := NewStore(t.TempDir())
		// notificationCap is 50: write 51 same-millisecond entries. The ids
		// invert write order (the first-written entry holds the largest id,
		// the last-written the smallest), so a restored id tie-break in the
		// cap would evict the LAST-written entry — this subtest names it.
		ids := make([]string, notificationCap+1)
		for k := range ids {
			ids[k] = fmt.Sprintf("ntf_tie-cap-%03d", notificationCap-k)
		}
		for k := range ids {
			_, err := store.Create(Notification{Recipient: "tie-owner", ID: ids[k], Type: "task_started", Title: fmt.Sprintf("entry %d", k), CreatedAtMs: sharedMs})
			require.NoError(t, err)
		}

		list, err := store.ListForUser("tie-owner")
		require.NoError(t, err)
		require.Len(t, list, notificationCap, "C5 (spec line 263): the cap holds the newest 50")
		kept := make(map[string]bool, len(list))
		for _, item := range list {
			kept[item.ID] = true
		}
		assert.NotContains(t, kept, ids[0],
			"the cap evicts the EARLIEST-WRITTEN entry of the tie (write order), not an id coin flip")
		assert.Contains(t, kept, ids[len(ids)-1],
			"the LAST-written entry of the tie survives the cap")
	})
}
