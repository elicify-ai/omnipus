// delete_clear_test.go — notifications spec T-06 / §8.5 delete-one /
// clear-all: real removal from the file, waiting Needs-you entries included
// (D80); no 409; a Clear all is one store change sent as ONE
// notification_cleared frame carrying all its ids (§7.2); each operation
// bumps the revision once (§8.4.1). Deleting or clearing never touches the
// underlying request (§8.3/D80) — that half is pinned by the stop-outcome and
// approval producers, not here.

package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStore_DeleteOneAndClearAll(t *testing.T) {
	s := newTestStore(t)

	mustCreate(t, s, capEntry("dana", "keep-me", "approval_requested", false, capBase))
	mustCreate(t, s, capEntry("dana", "delete-me", "task_finished", true, capBase.Add(time.Second)))
	_, revAfterSeed, err := s.List("dana")
	require.NoError(t, err)

	// D80: delete one removes exactly that entry — the waiting Needs-you
	// entry is as deletable as any other.
	deliveries, err := s.Delete("dana", "delete-me")
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	assert.Equal(t, FrameDeleted, deliveries[0].Frame, "§7.2/§8.3: a single removal is a notification_deleted frame")
	assert.Equal(t, []string{"delete-me"}, deliveries[0].RemovedIDs)
	assert.Greater(t, deliveries[0].Revision, revAfterSeed, "§8.4.1: the removal frame carries the new revision")

	list, _, err := s.List("dana")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "keep-me", list[0].ID)

	_, err = s.Delete("dana", "ntf-gone")
	assert.Error(t, err, "§512 error table: delete of an unknown id is an error (REST answers 404)")

	// Clear all removes the rest in one store change.
	deliveries, err = s.Clear("dana")
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	assert.Equal(t, FrameCleared, deliveries[0].Frame, "§7.2: clear all is one cleared frame")
	assert.ElementsMatch(t, []string{"keep-me"}, deliveries[0].RemovedIDs)

	list, _, err = s.List("dana")
	require.NoError(t, err)
	assert.Empty(t, list, "§8.5: clear all empties the file")
}
