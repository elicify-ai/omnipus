// notifications_rest_test.go — notifications spec T-22 + T-42 / §7.1, §7.3,
// §9.3 and the §512-wired error table: the REST surface of the notification
// centre, driven through the real HandleNotifications and
// HandleNotificationPreferences dispatchers. Landing-1 contract pinned here:
// the list projects the WP-0 shape (category, target.screen, revision);
// delete-one and clear-all exist with their spec statuses; mark-read of an
// unknown id is 404 (today it is 500); a store write failure answers 500
// with code notification_store_unwritable and leaves the entry unread (§8.6);
// the preferences endpoints answer the §9.3 codes and the G2 conflict bodies
// (current present only for preferences_changed).

package gateway

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// landing1ProducedKinds — §1.6: only these 11 kinds are visible in landing 1.
var landing1ProducedKinds = []string{
	"approval_requested", "question_asked", "goal_paused",
	"task_started", "task_finished", "task_failed",
	"schedule_finished", "schedule_failed",
	"goal_reached", "goal_given_up", "knowledge_drift",
}

// landing2NewKinds — §6/§14.3: the incident, memory and disk kinds landing 2
// adds to the catalogue (landing 1 named them 400 unknown_notification_kind).
var landing2NewKinds = []string{
	"provider_unreachable", "provider_error", "provider_quota_exhausted",
	"provider_rate_limited", "provider_connections_failing", "connection_restored",
	"resources_low", "concurrency_reduced",
}

// landing2ProducedKinds is the full §6 catalogue from landing 2 on: the 11
// landing-1 kinds plus the 8 landing-2 kinds. stop_notice is NOT a member —
// D68 removed the kind outright (§1.6 Out).
var landing2ProducedKinds = append(append([]string(nil), landing1ProducedKinds...), landing2NewKinds...)

func newNotificationsRESTAPI(t *testing.T) (*restAPI, *notifications.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store := notifications.NewStore(dir)
	return &restAPI{notifStore: store}, store, dir
}

func notifRESTRequest(t *testing.T, api *restAPI, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	resp := httptest.NewRecorder()
	api.HandleNotifications(resp, withUser(req, "dana"))
	return resp
}

// notifPrefsRequest drives HandleNotificationPreferences directly — the
// preferences endpoints are their own route (rest.go registers
// /api/v1/notification-preferences on HandleNotificationPreferences), not
// paths under HandleNotifications.
func notifPrefsRequest(t *testing.T, api *restAPI, method string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, "/api/v1/notification-preferences", reader)
	resp := httptest.NewRecorder()
	api.HandleNotificationPreferences(resp, withUser(req, "dana"))
	return resp
}

func seedCentreEntry(t *testing.T, store *notifications.Store, sessionID string) notifications.Notification {
	t.Helper()
	n, err := store.Create(notifications.Notification{
		Recipient:   "dana",
		Type:        notifications.TypeScheduleFailed, // §6: schedule_failed
		Title:       `Scheduled task "Nightly report" failed`,
		Severity:    notifications.SeverityError,
		SessionID:   sessionID,
		AgentID:     "mia",
		CoalesceKey: "schedule:job-1",
	})
	require.NoError(t, err)
	return n
}

func TestNotificationCentreREST(t *testing.T) {
	t.Run("list_projects_wp0_shape", func(t *testing.T) {
		api, store, _ := newNotificationsRESTAPI(t)
		seedCentreEntry(t, store, "sess-9")

		resp := notifRESTRequest(t, api, http.MethodGet, "/api/v1/notifications", nil)
		require.Equal(t, 200, resp.Code)
		var list generated.NotificationList
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &list))

		assert.GreaterOrEqual(t, list.Revision, int64(1),
			"§8.4.3: the list carries the store's revision, never zero")
		require.Len(t, list.Items, 1)
		item := list.Items[0]
		assert.Equal(t, "schedule_failed", item.Type)
		assert.Equal(t, "tasks_plans", item.Category,
			"§6: schedule kinds land under tasks_plans")
		assert.Equal(t, "chat", item.Target.Screen,
			"§7.6: a gateway schedule failure with a session targets screen chat")
		require.NotNil(t, item.Target.SessionId)
		assert.Equal(t, "sess-9", *item.Target.SessionId)
	})

	t.Run("delete_removes_entry", func(t *testing.T) {
		api, store, _ := newNotificationsRESTAPI(t)
		n := seedCentreEntry(t, store, "sess-9")

		resp := notifRESTRequest(t, api, http.MethodDelete, "/api/v1/notifications/"+n.ID, nil)
		require.Equal(t, 204, resp.Code, "§8.5/§7.3: delete one answers 204, got %d body %s", resp.Code, resp.Body.String())

		list, err := store.ListForUser("dana")
		require.NoError(t, err)
		assert.Empty(t, list, "§8.5: delete one is real removal from the file")
	})

	t.Run("delete_unknown_id_is_404", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)
		resp := notifRESTRequest(t, api, http.MethodDelete, "/api/v1/notifications/ntf-gone", nil)
		assert.Equal(t, 404, resp.Code, "§512 error table: delete of an unknown id is 404, got %d", resp.Code)
	})

	t.Run("clear_all_removes_everything", func(t *testing.T) {
		api, store, _ := newNotificationsRESTAPI(t)
		seedCentreEntry(t, store, "sess-9")
		seedCentreEntry(t, store, "sess-10")

		resp := notifRESTRequest(t, api, http.MethodDelete, "/api/v1/notifications", nil)
		require.Equal(t, 204, resp.Code, "§8.5/§7.3: clear all answers 204, got %d body %s", resp.Code, resp.Body.String())

		list, err := store.ListForUser("dana")
		require.NoError(t, err)
		assert.Empty(t, list, "§8.5: clear all empties the file")
	})

	t.Run("mark_read_unknown_id_is_404", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)
		resp := notifRESTRequest(t, api, http.MethodPost, "/api/v1/notifications/ntf-gone/read", nil)
		assert.Equal(t, 404, resp.Code,
			"§512 error table: mark-read of an unknown id is 404 — a missing row is not a store failure, got %d", resp.Code)
	})

	t.Run("mark_read_store_unwritable_is_500_notification_store_unwritable", func(t *testing.T) {
		api, store, dir := newNotificationsRESTAPI(t)
		n := seedCentreEntry(t, store, "sess-9")

		require.NoError(t, os.Chmod(dir, 0o500), "setup: make the store directory unwritable")
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		resp := notifRESTRequest(t, api, http.MethodPost, "/api/v1/notifications/"+n.ID+"/read", nil)
		require.Equal(t, 500, resp.Code, "§7.3: a failed save answers 500, got %d", resp.Code)
		var body map[string]any
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))
		assert.Equal(t, "notification_store_unwritable", body["code"],
			"§8.2/§7.3: the store-write failure carries its code, got body %s", resp.Body.String())

		// §8.6: a failed save leaves the item unread — no optimistic flip.
		list, err := store.ListForUser("dana")
		require.NoError(t, err)
		if assert.Len(t, list, 1) {
			assert.False(t, list[0].Read, "§8.6: the entry stays unread after the failed save")
		}
	})

	t.Run("delete_store_unwritable_is_500_notification_store_unwritable", func(t *testing.T) {
		api, store, dir := newNotificationsRESTAPI(t)
		n := seedCentreEntry(t, store, "sess-9")

		require.NoError(t, os.Chmod(dir, 0o500), "setup: make the store directory unwritable")
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		resp := notifRESTRequest(t, api, http.MethodDelete, "/api/v1/notifications/"+n.ID, nil)
		require.Equal(t, 500, resp.Code, "§7.3: a failed delete answers 500, got %d body %s", resp.Code, resp.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))
		assert.Equal(t, "notification_store_unwritable", body["code"],
			"§7.3: the store-write failure carries its code, got body %s", resp.Body.String())

		// §8.6: the failed change leaves the data — the entry is still there.
		list, err := store.ListForUser("dana")
		require.NoError(t, err)
		assert.Len(t, list, 1, "§8.6: the entry survives the failed delete")
	})

	t.Run("clear_all_store_unwritable_is_500_notification_store_unwritable", func(t *testing.T) {
		api, store, dir := newNotificationsRESTAPI(t)
		seedCentreEntry(t, store, "sess-9")
		// A second DISTINCT entry — seedCentreEntry's coalesce key would merge
		// a same-key seed into the first (§8.3), and the clear must have more
		// than one thing to clear.
		_, err := store.Create(notifications.Notification{
			Recipient:   "dana",
			Type:        notifications.TypeScheduleFailed,
			Title:       `Scheduled task "Weekly report" failed`,
			Severity:    notifications.SeverityError,
			SessionID:   "sess-10",
			AgentID:     "mia",
			CoalesceKey: "schedule:job-2",
		})
		require.NoError(t, err)

		require.NoError(t, os.Chmod(dir, 0o500), "setup: make the store directory unwritable")
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

		resp := notifRESTRequest(t, api, http.MethodDelete, "/api/v1/notifications", nil)
		require.Equal(t, 500, resp.Code, "§7.3: a failed clear all answers 500, got %d body %s", resp.Code, resp.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))
		assert.Equal(t, "notification_store_unwritable", body["code"],
			"§7.3: the store-write failure carries its code, got body %s", resp.Body.String())

		list, err := store.ListForUser("dana")
		require.NoError(t, err)
		assert.Len(t, list, 2, "§8.6: the entries survive the failed clear all")
	})
}

// TestNotificationPreferencesREST — the preferences endpoints (§9), split
// from the centre table to stay under the 240-line function budget: the
// §9.3 codes, the G2 conflict bodies and the DS-PREF rows 5 and 10.
func TestNotificationPreferencesREST(t *testing.T) {
	t.Run("prefs_get_lists_exactly_the_produced_kinds", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		resp := notifPrefsRequest(t, api, http.MethodGet, nil)
		require.Equal(t, 200, resp.Code, "§9.2: GET answers the caller's record, got %d body %s", resp.Code, resp.Body.String())
		var prefs generated.NotificationPreferences
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &prefs))

		assert.Equal(t, "defaults", string(prefs.LoadState), "§9.1: a user with no file reads load_state defaults")
		kinds := make([]string, 0, len(prefs.Catalogue))
		for _, row := range prefs.Catalogue {
			kinds = append(kinds, string(row.Kind))
		}
		assert.ElementsMatch(t, landing2ProducedKinds, kinds,
			"§1.6/SC-001: the catalogue lists exactly the produced kinds — the 11 landing-1 kinds plus landing 2's 8; stop_notice is removed by D68 and must not be listed")
		assert.NotContains(t, kinds, "stop_notice", "§1.6 Out/D68: the removed kind is not in the catalogue")
		assert.True(t, prefs.Global["approval_requested"].Notify, "§6/D69: approval_requested ships notify on")
	})

	t.Run("prefs_patch_removed_or_unknown_kind_is_400", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)
		// D68 (§1.6 Out): stop_notice existed as a kind through landing 1 and
		// is REMOVED at landing 2 — a switch naming the removed kind is
		// rejected exactly like a never-known kind. (The landing-2 kinds'
		// own 200 flip is pinned by landing2_prefs_new_kinds_test.go.)
		for _, kind := range []string{"stop_notice", "totally_unknown_kind"} {
			resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
				"base_revision": 0,
				"global":        map[string]any{kind: map[string]any{"notify": false}},
			})
			require.Equal(t, 400, resp.Code, "§1.6/§9.3: kind %q is not in the contract enum", kind)
			assert.Equal(t, "unknown_notification_kind", errBodyCode(t, resp),
				"§9.3: the rejection names unknown_notification_kind, body %s", resp.Body.String())
		}
	})

	t.Run("prefs_patch_locked_switch_is_400", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"global":        map[string]any{"goal_paused": map[string]any{"notify": false}},
		})
		require.Equal(t, 400, resp.Code, "§9.3: a locked switch set off is rejected, got %d", resp.Code)
		assert.Equal(t, "notification_switch_locked", errBodyCode(t, resp),
			"§6/D67/D69: the three Needs-you kinds' switches are locked on, body %s", resp.Body.String())
	})

	t.Run("prefs_patch_system_wide_workspace_override_is_400", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"workspaces":    map[string]any{"ws-1": map[string]any{"knowledge_drift": map[string]any{"notify": "off"}}},
		})
		require.Equal(t, 400, resp.Code, "§9.2/§9.3: a System-wide kind has no workspace overrides (T-42)")
		assert.Equal(t, "system_wide_kind_global_only", errBodyCode(t, resp),
			"§9.2: system_wide_kind_global_only, body %s", resp.Body.String())
	})

	t.Run("prefs_patch_unknown_workspace_is_400", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"workspaces":    map[string]any{"ws-gone": map[string]any{"task_failed": map[string]any{"notify": "off"}}},
		})
		require.Equal(t, 400, resp.Code, "§9.3: workspace ids are checked against existing workspaces")
		assert.Equal(t, "unknown_workspace", errBodyCode(t, resp), "§9.3, body %s", resp.Body.String())
	})

	t.Run("prefs_patch_stale_base_revision_is_409_with_current", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		first := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"global":        map[string]any{"task_failed": map[string]any{"notify": false}},
		})
		require.Equal(t, 200, first.Code, "§9.2: a fresh base_revision is accepted, got %d body %s", first.Code, first.Body.String())

		stale := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"global":        map[string]any{"task_started": map[string]any{"popup": true}},
		})
		require.Equal(t, 409, stale.Code, "§9.3: a stale base_revision answers 409, got %d body %s", stale.Code, stale.Body.String())
		var body generated.NotificationPreferencesConflict
		require.NoError(t, json.Unmarshal(stale.Body.Bytes(), &body))
		assert.Equal(t, generated.NotificationPreferencesConflictCodePreferencesChanged, body.Code, "§9.3")
		require.NotNil(t, body.Current, "G2: preferences_changed carries the current preferences")
		assert.Equal(t, int64(1), body.Current.Revision, "§9.1: the current record's revision is the one accepted update")
	})

	t.Run("prefs_patch_over_unreadable_is_409_without_current", func(t *testing.T) {
		api, store, dir := newNotificationsRESTAPI(t)
		sum := sha256.Sum256([]byte("dana"))
		prefsPath := filepath.Join(dir, "u_"+hex.EncodeToString(sum[:])+".prefs.json")
		require.NoError(t, os.WriteFile(prefsPath, []byte("{garbage"), 0o600), "setup: corrupt the preferences file")

		get := notifPrefsRequest(t, api, http.MethodGet, nil)
		require.Equal(t, 200, get.Code)
		var prefs generated.NotificationPreferences
		require.NoError(t, json.Unmarshal(get.Body.Bytes(), &prefs))
		assert.Equal(t, "unreadable", string(prefs.LoadState), "§9.1: a corrupt file reads as unreadable over REST too")

		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 1,
			"global":        map[string]any{"task_failed": map[string]any{"notify": false}},
		})
		require.Equal(t, 409, resp.Code, "§9.3: saving over unreadable without replace_unreadable is refused, got %d", resp.Code)
		var body generated.NotificationPreferencesConflict
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))
		assert.Equal(t, generated.NotificationPreferencesConflictCodePreferencesUnreadable, body.Code, "§9.3")
		assert.Nil(t, body.Current, "G2: preferences_unreadable carries NO current — there is nothing to show")

		raw, err := os.ReadFile(prefsPath)
		require.NoError(t, err)
		assert.Equal(t, "{garbage", string(raw), "§9.1: the unreadable file is not overwritten by the refused PATCH")
		_ = store
	})

	t.Run("prefs_stop_notice_is_not_configurable", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		// D68 (§1.6 Out, landing 2): the stop_notice kind is REMOVED — the
		// Stop outcomes are chat system lines now (§11.2), never centre
		// entries — so there is no switch to configure, and none may
		// resurrect.
		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"global":        map[string]any{"stop_notice": map[string]any{"notify": false}},
		})
		require.Equal(t, 400, resp.Code,
			"§1.6 Out/D68: the removed kind is not configurable, got %d body %s",
			resp.Code, resp.Body.String())
		assert.Equal(t, "unknown_notification_kind", errBodyCode(t, resp),
			"§1.6 Out/D68: a switch for the removed kind answers unknown_notification_kind, body %s", resp.Body.String())

		get := notifPrefsRequest(t, api, http.MethodGet, nil)
		require.Equal(t, 200, get.Code)
		assert.NotContains(t, get.Body.String(), "stop_notice",
			"§1.6 Out/D68: GET's catalogue has no stop_notice row")
	})
}

// TestNotificationPreferencesDSRows — DS-PREF rows 5 and 10 (S-37): the
// inherit drop and the deleted-workspace drop, split out to stay under the
// 240-line function budget.
func TestNotificationPreferencesDSRows(t *testing.T) {
	t.Run("prefs_patch_last_override_inherit_drops_the_workspace", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)
		// Workspace existence is resolved from <home>/workspaces/<id>.json
		// (rest_workspaces.go readWorkspaceFile); the test wires its own home.
		api.homePath = t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(api.homePath, "workspaces"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "workspaces", "ws-1.json"),
			[]byte(`{"id":"ws-1","name":"WS 1"}`), 0o600), "setup: workspace ws-1 exists")

		first := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"workspaces":    map[string]any{"ws-1": map[string]any{"task_failed": map[string]any{"popup": "off"}}},
		})
		require.Equal(t, 200, first.Code, "setup: the override is accepted, got %d body %s", first.Code, first.Body.String())

		stored := notifPrefsRequest(t, api, http.MethodGet, nil)
		require.Equal(t, 200, stored.Code)
		var before generated.NotificationPreferences
		require.NoError(t, json.Unmarshal(stored.Body.Bytes(), &before))
		require.Contains(t, before.Workspaces, "ws-1", "setup: the stored override is present before the inherit")

		// DS-PREF row 5 (S-37): setting the workspace's LAST override back to
		// inherit removes that override, and a workspace whose fields are all
		// inherit is dropped (§9.1).
		second := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 1,
			"workspaces":    map[string]any{"ws-1": map[string]any{"task_failed": map[string]any{"popup": "inherit"}}},
		})
		require.Equal(t, 200, second.Code, "§9.2: inherit is accepted, got %d body %s", second.Code, second.Body.String())
		var after generated.NotificationPreferences
		require.NoError(t, json.Unmarshal(second.Body.Bytes(), &after))
		assert.Empty(t, after.Workspaces,
			"DS-PREF row 5/§9.1: a workspace whose fields are all inherit is dropped")
		assert.Equal(t, int64(2), after.Revision, "§9.1: the accepted update bumps the revision")

		// The drop is persisted in the file, not just echoed in the response.
		reget := notifPrefsRequest(t, api, http.MethodGet, nil)
		require.Equal(t, 200, reget.Code)
		var persisted generated.NotificationPreferences
		require.NoError(t, json.Unmarshal(reget.Body.Bytes(), &persisted))
		assert.Empty(t, persisted.Workspaces,
			"DS-PREF row 5: the workspace stays dropped after a reload of the record")
	})

	t.Run("prefs_patch_drops_override_of_deleted_workspace_on_next_save", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)
		api.homePath = t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(api.homePath, "workspaces"), 0o700))
		wsFile := filepath.Join(api.homePath, "workspaces", "ws-1.json")
		require.NoError(t, os.WriteFile(wsFile, []byte(`{"id":"ws-1","name":"WS 1"}`), 0o600))

		first := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"workspaces":    map[string]any{"ws-1": map[string]any{"task_failed": map[string]any{"notify": "off"}}},
		})
		require.Equal(t, 200, first.Code, "setup: the override is accepted while the workspace exists, got %d", first.Code)

		// The workspace is deleted. DS-PREF row 10 (S-37): the NEXT accepted
		// update drops the stale override — that update need not name ws-1.
		require.NoError(t, os.Remove(wsFile), "setup: delete the workspace")

		second := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 1,
			"global":        map[string]any{"task_started": map[string]any{"popup": true}},
		})
		require.Equal(t, 200, second.Code, "§9.2: the next update is accepted, got %d body %s", second.Code, second.Body.String())

		reget := notifPrefsRequest(t, api, http.MethodGet, nil)
		require.Equal(t, 200, reget.Code)
		var prefs generated.NotificationPreferences
		require.NoError(t, json.Unmarshal(reget.Body.Bytes(), &prefs))
		assert.NotContains(t, prefs.Workspaces, "ws-1",
			"DS-PREF row 10: an override for a deleted workspace is dropped on the next accepted save")
	})
}

// errBodyCode extracts the machine code from a JSON error body (§7.3).
func errBodyCode(t *testing.T, resp *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))
	code, _ := body["code"].(string)
	return code
}
