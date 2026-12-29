package gateway

// Stored notifications of a kind the contract no longer has (#1604 step 1;
// notifications spec §8.5, store contents).
//
// Requirement: a stored entry of a kind that left the contract (stop_notice: a
// Stop outcome is now a chat line, D68) is not shown and not counted, and it is
// removed at the next write. Entries of current kinds are left as they are.
//
// Each test writes the entries file the way the previous release saved it
// (§15.2 file name), then drives the real REST handlers.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

const (
	retiredKindUser    = "dana"
	retiredKindOldID   = "n-old-stop"
	retiredKindOld     = "stop_notice"
	retiredKindKeepID  = "n-keep"
	retiredKindDoneID  = "n-known-done"
	retiredKindFixture = "../../tests/fixtures/notifications-retired-kinds/list-answer.json"
	// retiredKindFixtureCreated is the synthetic created_at_ms of the fixture.
	retiredKindFixtureCreated = float64(1790000000000)
)

// retiredKindOldStop is one Stop entry as the previous release stored it.
func retiredKindOldStop(createdMs int64) map[string]any {
	return map[string]any{
		"recipient": retiredKindUser, "id": retiredKindOldID, "type": retiredKindOld,
		"category": "system_wide", "title": "Stop could not finish", "body": "Press Stop again.",
		"severity": "warning", "read": false, "created_at_ms": createdMs, "revision": 4,
		"target": map[string]any{"screen": "chat", "session_id": "sess-old"},
	}
}

// retiredKindKeep is one unread entry of a current kind.
func retiredKindKeep(createdMs int64) map[string]any {
	return map[string]any{
		"recipient": retiredKindUser, "id": retiredKindKeepID, "type": "goal_paused",
		"category": "needs_you", "title": "Goal paused", "severity": "needs_you",
		"read": false, "created_at_ms": createdMs, "revision": 5,
		"target": map[string]any{"screen": "chat", "session_id": "sess-keep"},
	}
}

// retiredKindDone is one read entry of a second current kind.
func retiredKindDone(createdMs int64) map[string]any {
	return map[string]any{
		"recipient": retiredKindUser, "id": retiredKindDoneID, "type": "task_failed",
		"category": "tasks_plans", "title": "Task failed", "severity": "error",
		"read": true, "created_at_ms": createdMs, "updated_at_ms": createdMs, "revision": 3,
		"target": map[string]any{"screen": "task", "workspace_id": "ws-1", "task_id": "t-1"},
	}
}

// retiredKindStore writes the recipient's entries file into dir.
func retiredKindStore(t *testing.T, dir string, revision int, items ...map[string]any) string {
	t.Helper()
	sum := sha256.Sum256([]byte(retiredKindUser))
	path := filepath.Join(dir, "u_"+hex.EncodeToString(sum[:])+".json")
	data, err := json.MarshalIndent(map[string]any{
		"username": retiredKindUser, "revision": revision, "items": items,
	}, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

// retiredKindDoc reads the entries file back: its bytes, revision and entries.
func retiredKindDoc(t *testing.T, path string) ([]byte, float64, []map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc struct {
		Revision float64          `json:"revision"`
		Items    []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	return raw, doc.Revision, doc.Items
}

// retiredKindIDs lists the ids of JSON entries in the given order.
func retiredKindIDs(t *testing.T, items []map[string]any) []string {
	t.Helper()
	ids := make([]string, 0, len(items))
	for _, item := range items {
		id, ok := item["id"].(string)
		require.True(t, ok, "entry without an id: %v", item)
		ids = append(ids, id)
	}
	return ids
}

// retiredKindList calls GET /api/v1/notifications and returns the decoded answer
// and its entries.
func retiredKindList(t *testing.T, api *restAPI) (map[string]any, []map[string]any) {
	t.Helper()
	resp := notifRESTRequest(t, api, http.MethodGet, "/api/v1/notifications", nil)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	var answer map[string]any
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &answer))
	rawItems, ok := answer["items"].([]any)
	require.True(t, ok, "items must be a JSON array: %s", resp.Body.String())
	items := make([]map[string]any, 0, len(rawItems))
	for _, raw := range rawItems {
		item, ok := raw.(map[string]any)
		require.True(t, ok, "entry is not an object: %s", resp.Body.String())
		items = append(items, item)
	}
	return answer, items
}

// retiredKindPushes returns a real agent loop and a reader for the notification
// frames published on it.
func retiredKindPushes(t *testing.T) (*agent.AgentLoop, func() []agent.NotificationPayload) {
	t.Helper()
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	home := t.TempDir()
	al := mustAgentLoop(t, &config.Config{Agents: config.AgentsConfig{
		Defaults: config.AgentDefaults{Home: home, DefaultModel: config.DefaultModel{Model: "test-model"}},
		List:     []config.AgentConfig{{ID: "mia", Home: home}},
	}}, msgBus, &restMockProvider{})
	var mu sync.Mutex
	var seen []agent.NotificationPayload
	al.SetEventSyncTap(func(evt agent.Event) {
		if evt.Kind != agent.EventKindNotification {
			return
		}
		if payload, ok := evt.Payload.(agent.NotificationPayload); ok {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, payload)
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	return al, func() []agent.NotificationPayload {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

// The list leaves the retired entry out, does not count it, and answers exactly
// what tests/fixtures/notifications-retired-kinds/list-answer.json holds;
// src/lib/notifications-retired-kind-list.contract.test.ts checks that the
// browser's generated schema accepts that answer.
func TestNotificationsRetiredKind_ListHidesItAndDoesNotCountIt(t *testing.T) {
	api, _, dir := newNotificationsRESTAPI(t)
	now := time.Now().UnixMilli()
	keepCreated := now - 1000
	retiredKindStore(t, dir, 5, retiredKindKeep(keepCreated), retiredKindOldStop(now-2000))

	answer, items := retiredKindList(t, api)

	assert.Equal(t, []string{retiredKindKeepID}, retiredKindIDs(t, items),
		"§8.5: a stored entry of a retired kind must not be shown")
	assert.Equal(t, float64(1), answer["unread_count"],
		"§8.5: a stored entry of a retired kind must not be counted")
	if t.Failed() {
		return
	}
	require.Equal(t, float64(keepCreated), items[0]["created_at_ms"])
	items[0]["created_at_ms"] = retiredKindFixtureCreated
	got, err := json.Marshal(answer)
	require.NoError(t, err)
	want, err := os.ReadFile(retiredKindFixture)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(got), "the list answer must be the one the browser test accepts")
}

// Mark all as read sends no retired entry, and the file it writes no longer
// holds it. The current entry is sent as read and stays.
func TestNotificationsRetiredKind_MarkAllReadNeitherSendsNorKeepsIt(t *testing.T) {
	api, _, dir := newNotificationsRESTAPI(t)
	loop, pushed := retiredKindPushes(t)
	api.agentLoop = loop
	now := time.Now().UnixMilli()
	seeded := retiredKindKeep(now - 1000)
	path := retiredKindStore(t, dir, 5, seeded, retiredKindOldStop(now-2000))

	resp := notifRESTRequest(t, api, http.MethodPost, "/api/v1/notifications/read-all", nil)
	require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())

	keepFrames := 0
	for _, p := range pushed() {
		// A removal frame naming only the id is not the entry and is not
		// asserted either way.
		old := p.ID == retiredKindOldID || p.NotificationType == retiredKindOld
		if n := p.Notification; n != nil {
			old = old || n.Id == retiredKindOldID || n.Type == retiredKindOld
		}
		assert.False(t, old, "§8.5: the retired entry must not be sent: %+v", p)
		if p.Notification != nil && p.Notification.Id == retiredKindKeepID {
			keepFrames++
			assert.Equal(t, retiredKindUser, p.Recipient)
			assert.Equal(t, "notification_changed", p.Frame)
			assert.Equal(t, "read", p.Change)
			assert.True(t, p.Notification.Read)
		}
	}
	// Proves the push path is observed, so the check above is not vacuous.
	assert.Equal(t, 1, keepFrames, "the current entry must be sent once as read")

	raw, _, stored := retiredKindDoc(t, path)
	assert.Equal(t, []string{retiredKindKeepID}, retiredKindIDs(t, stored),
		"§8.5: the next write must remove the retired entry")
	assert.False(t, bytes.Contains(raw, []byte(retiredKindOld)), "§8.5: nothing of the retired kind may stay on disk")
	for _, item := range stored {
		if item["id"] != retiredKindKeepID {
			continue
		}
		assert.Equal(t, true, item["read"])
		for _, key := range []string{"recipient", "type", "category", "title", "severity", "created_at_ms", "target"} {
			want, err := json.Marshal(seeded[key])
			require.NoError(t, err)
			got, err := json.Marshal(item[key])
			require.NoError(t, err)
			assert.JSONEq(t, string(want), string(got), "current entry field %q must be unchanged", key)
		}
	}

	answer, items := retiredKindList(t, api)
	assert.Equal(t, []string{retiredKindKeepID}, retiredKindIDs(t, items))
	assert.Equal(t, float64(0), answer["unread_count"])
}

// A file holding only current kinds is left alone: a read does not rewrite it,
// and a write keeps every entry it had. Passes before the filter exists and
// must still pass with it.
func TestNotificationsKnownKinds_ReadAndWriteLeaveThemUnchanged(t *testing.T) {
	api, store, dir := newNotificationsRESTAPI(t)
	now := time.Now().UnixMilli()
	seeded := []map[string]any{retiredKindKeep(now - 1000), retiredKindDone(now - 3000)}
	path := retiredKindStore(t, dir, 5, seeded...)
	before, _, _ := retiredKindDoc(t, path)

	answer, items := retiredKindList(t, api)
	assert.Equal(t, []string{retiredKindKeepID, retiredKindDoneID}, retiredKindIDs(t, items))
	assert.Equal(t, float64(1), answer["unread_count"])
	afterRead, _, _ := retiredKindDoc(t, path)
	assert.Equal(t, string(before), string(afterRead), "a read must not rewrite a file of current kinds")

	added, err := store.Create(notifications.Notification{
		Recipient: retiredKindUser, Type: notifications.TypeGoalReached, Title: "Goal reached",
		Severity: notifications.SeveritySuccess,
		Target:   &notifications.Target{Screen: notifications.ScreenChat, SessionID: "sess-new"},
	})
	require.NoError(t, err)
	_, revision, stored := retiredKindDoc(t, path)
	require.Equal(t, float64(6), revision, "the write must have happened")
	assert.ElementsMatch(t, []string{retiredKindKeepID, retiredKindDoneID, added.ID}, retiredKindIDs(t, stored))
	for _, want := range seeded {
		for _, got := range stored {
			if got["id"] != want["id"] {
				continue
			}
			wantJSON, err := json.Marshal(want)
			require.NoError(t, err)
			gotJSON, err := json.Marshal(got)
			require.NoError(t, err)
			assert.JSONEq(t, string(wantJSON), string(gotJSON), "current entry %v must be unchanged by the write", want["id"])
		}
	}
}
