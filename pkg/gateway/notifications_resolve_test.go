// notifications_resolve_test.go — notifications spec T-25 / §8.3 + §6: a
// landing-1 resolve trigger flips the open entry to Handled and emits exactly
// one notification_changed frame with change "resolved", read=true and
// resolved_at_ms set; an already-resolved entry never resolves twice. The
// trigger driven here is §6's schedule_failed → resolved by the next
// successful run of the same job (scheduledRunner.onSuccess), through the
// real runner into the real store and the real WS forwarder. The other §6
// triggers are pinned at their own seams: the router's resolve mechanics in
// pkg/notifications (lifecycle/router tests), task_failed by a later done run
// in notifications_producers_test.go.

package gateway

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

func TestRouter_EmitsResolvedFrames(t *testing.T) {
	runner, store, ch, sessID := newPushRig(t)
	job := &cron.CronJob{ID: "job-r", Name: "Nightly index", AgentID: "mia", CreatedBy: "dana"}

	runner.onFailure(job, sessID, errors.New("provider unreachable"))
	entries, err := store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, entries, 1, "instrument: the failure made one entry")
	require.False(t, entries[0].Read, "instrument: the failure entry starts unread")
	require.Zero(t, entries[0].ResolvedAtMs, "instrument: the failure entry starts unresolved")

	// §6: the next successful run of the same job resolves the open failure
	// AND raises its own schedule_finished entry (§6: notify on by default).
	runner.onSuccess(job, sessID)

	entries, err = store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, entries, 2, "§6: the resolved failure stays as Handled; the success raises its own finished entry")
	var failed notifications.Notification
	for _, e := range entries {
		if e.Type == notifications.TypeScheduleFailed {
			failed = e
		}
	}
	require.NotEmpty(t, failed.ID, "instrument: the failure entry is still in the file")
	assert.True(t, failed.Read, "§8.3: resolved sets read")
	assert.Greater(t, failed.ResolvedAtMs, int64(0), "§8.3: resolved sets resolved_at_ms")

	frames := readPushFrames(t, ch, 3)
	var created generated.NotificationCreatedFrame
	require.NoError(t, json.Unmarshal(frames[0], &created))
	require.Equal(t, "notification_created", created.Type, "instrument: frame 1 is the failure's created")

	var changed generated.NotificationChangedFrame
	require.NoError(t, json.Unmarshal(frames[1], &changed))
	assert.Equal(t, "notification_changed", changed.Type,
		"§8.3: the resolve is one changed frame, got raw %s", frames[1])
	assert.Equal(t, notifications.ChangeResolved, changed.Change, "§8.3: the change kind is resolved")
	assert.Equal(t, failed.ID, changed.Notification.Id, "§8.3: the frame carries the resolved entry's id")
	assert.True(t, changed.Notification.Read, "§8.3: the frame carries read=true")
	require.NotNil(t, changed.Notification.ResolvedAtMs, "§8.3: the frame carries resolved_at_ms")
	assert.Greater(t, *changed.Notification.ResolvedAtMs, int64(0))

	// Already resolved: a second success must not resolve again. Its only
	// frame is the finished entry's coalesced refresh — never a "resolved".
	resolvedAt := failed.ResolvedAtMs
	runner.onSuccess(job, sessID)
	again := readPushFrames(t, ch, 1)
	var refresh generated.NotificationChangedFrame
	require.NoError(t, json.Unmarshal(again[0], &refresh))
	assert.NotEqual(t, notifications.ChangeResolved, refresh.Change,
		"§8.3: an already-resolved entry never resolves twice, got raw %s", again[0])

	entries, err = store.ListForUser("dana")
	require.NoError(t, err)
	for _, e := range entries {
		if e.Type == notifications.TypeScheduleFailed {
			assert.Equal(t, resolvedAt, e.ResolvedAtMs,
				"§8.3: the failure entry keeps its first resolved_at_ms")
		}
	}
}
