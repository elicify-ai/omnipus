package gateway

// Stored notifications of a kind this build does not know (#1604), for example
// written by a later build before the person went back to this one. The server
// keeps them in the file and hides them: they are not listed or counted, and no
// action of the person changes or removes them. The 30-day age rule
// (notifications spec §8.5, Age) still removes them. An id that is not listed
// answers like an id that is not there (§7.3: unknown id → 404).
//
// The file is written the way a build stores it (§15.2 file name), then the real
// REST handlers are driven, with the helpers of
// notifications_retired_kind_test.go.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	laterKindID    = "n-later-build"
	laterKindOldID = "n-later-build-old"
	laterKind      = "kind_from_a_later_build"
)

// laterKindEntry is one unread entry of a kind this build does not know.
func laterKindEntry(id string, createdMs int64) map[string]any {
	return map[string]any{
		"recipient": retiredKindUser, "id": id, "type": laterKind, "category": "system_wide",
		"title": "Written by a later build", "body": "Kept as written.", "severity": "warning",
		"read": false, "created_at_ms": createdMs, "revision": 2,
		"target": map[string]any{"screen": "chat", "session_id": "sess-later"},
	}
}

func TestNotificationsUnknownKind_ActionsOfThePersonLeaveItAlone(t *testing.T) {
	api, _, dir := newNotificationsRESTAPI(t)
	loop, pushed := retiredKindPushes(t)
	api.agentLoop = loop
	now := time.Now().UnixMilli()
	later := laterKindEntry(laterKindID, now-2000)
	expired := laterKindEntry(laterKindOldID, now-(31*24*time.Hour).Milliseconds())
	path := retiredKindStore(t, dir, 5, retiredKindKeep(now-1000), retiredKindDone(now-3000), later, expired)
	wantLater, err := json.Marshal(later)
	require.NoError(t, err)

	// laterKept checks the file: the later-build entry is there as it was.
	laterKept := func(when string) []string {
		t.Helper()
		_, _, stored := retiredKindDoc(t, path)
		ids := retiredKindIDs(t, stored)
		assert.Contains(t, ids, laterKindID, "%s: the unknown entry stays in the file", when)
		for _, item := range stored {
			if item["id"] == laterKindID {
				got, err := json.Marshal(item)
				require.NoError(t, err)
				assert.JSONEq(t, string(wantLater), string(got), "%s: the unknown entry is unchanged", when)
			}
		}
		return ids
	}

	answer, items := retiredKindList(t, api)
	assert.Equal(t, []string{retiredKindKeepID, retiredKindDoneID}, retiredKindIDs(t, items), "the unknown entries are not listed")
	assert.Equal(t, float64(1), answer["unread_count"], "the unknown entries are not counted")

	resp := notifRESTRequest(t, api, http.MethodPost, "/api/v1/notifications/"+laterKindID+"/read", nil)
	assert.Equal(t, http.StatusNotFound, resp.Code, "mark read of a hidden id: %s", resp.Body.String())
	resp = notifRESTRequest(t, api, http.MethodDelete, "/api/v1/notifications/"+laterKindID, nil)
	assert.Equal(t, http.StatusNotFound, resp.Code, "delete of a hidden id: %s", resp.Body.String())
	// The age rule may run on this write and send the removal of the 30-day-old
	// entry; nothing about the hidden id asked for is sent.
	for _, p := range pushed() {
		assert.NotEqual(t, laterKindID, p.ID, "nothing is sent for a hidden id: %+v", p)
		assert.NotContains(t, p.RemovedIDs, laterKindID, "nothing is sent for a hidden id: %+v", p)
		assert.Nil(t, p.Notification, "no entry is sent for a hidden id: %+v", p)
	}
	laterKept("after mark read and delete of the hidden id")

	resp = notifRESTRequest(t, api, http.MethodPost, "/api/v1/notifications/read-all", nil)
	require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())
	ids := laterKept("after mark all as read")
	assert.ElementsMatch(t, []string{retiredKindKeepID, retiredKindDoneID, laterKindID}, ids,
		"the save removed only the entry older than 30 days")

	resp = notifRESTRequest(t, api, http.MethodDelete, "/api/v1/notifications", nil)
	require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())
	ids = laterKept("after clear all")
	assert.Equal(t, []string{laterKindID}, ids, "clear all removes the listed entries only")

	cleared := 0
	for _, p := range pushed() {
		if n := p.Notification; n != nil {
			assert.NotEqual(t, laterKindID, n.Id, "the unknown entry is never sent: %+v", p)
			assert.NotEqual(t, laterKind, n.Type, "the unknown entry is never sent: %+v", p)
		}
		assert.NotEqual(t, laterKindID, p.ID, "the unknown entry is never sent: %+v", p)
		assert.NotContains(t, p.RemovedIDs, laterKindID, "the unknown entry is not removed: %+v", p)
		if p.Frame == "notification_cleared" {
			cleared++
			assert.ElementsMatch(t, []string{retiredKindKeepID, retiredKindDoneID}, p.RemovedIDs, "clear all names the listed entries")
		}
	}
	assert.Equal(t, 1, cleared, "clear all is sent once")

	answer, items = retiredKindList(t, api)
	assert.Empty(t, items, "the list is empty after clear all")
	assert.Equal(t, float64(0), answer["unread_count"])
}
