// lifecycle_test.go — notifications spec T-07 / §8.3 entry lifecycle frames:
// every saved state change produces exactly the §7.2 frame for it — created
// (new entry), read (mark read / all read), resolved (§6 resolve trigger) —
// each carrying the full item and the store's new revision (§8.4.1: one
// counter, incremented once per saved change under the lock); resolved also
// sets read and resolved_at_ms. The updated and deleted/cleared halves are
// pinned by router_test.go (T-03) and delete_clear_test.go (T-06).

package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRouter_LifecycleFrames(t *testing.T) {
	s := newTestStore(t)

	// created (unread)
	created := s.Notify(taskFailedEvent("task:t-lc"))
	require.Len(t, created, 1)
	assert.Equal(t, FrameCreated, created[0].Frame)
	assert.NotNil(t, created[0].Item)
	assert.False(t, created[0].Item.Read, "§8.3: created starts unread")
	revCreated := created[0].Item.Revision
	assert.GreaterOrEqual(t, revCreated, int64(1))
	id := created[0].Item.ID

	// read
	readDeliveries, err := s.Read("dana", id)
	require.NoError(t, err)
	require.Len(t, readDeliveries, 1)
	assert.Equal(t, FrameChanged, readDeliveries[0].Frame, "§8.3: a read is a changed frame")
	assert.Equal(t, ChangeRead, readDeliveries[0].Change)
	assert.True(t, readDeliveries[0].Item.Read)
	assert.Greater(t, readDeliveries[0].Item.Revision, revCreated, "§8.4.1: the read bumps the revision once")

	// resolved (§6: task_failed is resolved by a later done run of the task)
	resolved := s.Resolve(TypeTaskFailed, "task:t-lc")
	require.Len(t, resolved, 1)
	assert.Equal(t, FrameChanged, resolved[0].Frame)
	assert.Equal(t, ChangeResolved, resolved[0].Change)
	item := resolved[0].Item
	require.NotNil(t, item)
	assert.True(t, item.Read, "§8.3: resolved is also read")
	assert.Greater(t, item.ResolvedAtMs, int64(0), "§8.3: resolved sets resolved_at_ms")
	assert.Greater(t, item.Revision, readDeliveries[0].Item.Revision, "§8.4.1: the resolve bumps the revision once")

	// read-all frames the remaining unread entries (§8.3 read row)
	mustCreate(t, s, capEntry("dana", "lc-second", "task_finished", false, capBase.Add(time.Second)))
	allRead, err := s.ReadAll("dana")
	require.NoError(t, err)
	require.NotEmpty(t, allRead)
	for _, d := range allRead {
		assert.Equal(t, FrameChanged, d.Frame)
		assert.Equal(t, ChangeRead, d.Change)
		assert.True(t, d.Item.Read)
	}
}
