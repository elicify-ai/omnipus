// notifications_rest_test.go — notifications spec T-22 + T-42 / §7.1, §7.3,
// §9.3 and the §512-wired error table: the REST surface of the notification
// centre, driven through the real HandleNotifications dispatcher.
// Landing-1 contract pinned here: the list projects the WP-0 shape (category,
// target.screen, revision); delete-one and clear-all exist with their spec
// statuses; mark-read of an unknown id is 404 (today it is 500); a store
// write failure answers 500 with code notification_store_unwritable and
// leaves the entry unread (§8.6); the preferences endpoints answer the §9.3
// codes. The preferences HANDLER does not exist yet (no route, no symbol at
// red-l1 0de100d6f), so its rows are BLOCKED-fatals naming the section — the
// shapes themselves are already pinned by T-48
// (pkg/api/generated/notifications_centre_contract_test.go).

package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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

// the8NotYetProducedKinds — §1.6: a PATCH naming one of these answers
// 400 unknown_notification_kind until landing 2.
var the8NotYetProducedKinds = []string{
	"provider_unreachable", "provider_error", "provider_quota_exhausted",
	"provider_rate_limited", "provider_connections_failing", "connection_restored",
	"resources_low", "concurrency_reduced",
}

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

	t.Run("prefs_get_lists_exactly_the_11_kinds", func(t *testing.T) {
		t.Fatalf("BLOCKED: GET /api/v1/notification-preferences handler not implemented — required by §1.6/§9.2. "+
			"Will assert 200 and a catalogue listing exactly the 11 landing-1 kinds %v — no more, no fewer.", landing1ProducedKinds)
	})

	t.Run("prefs_patch_unknown_kind_is_400", func(t *testing.T) {
		t.Fatalf("BLOCKED: PATCH /api/v1/notification-preferences handler not implemented — required by §1.6/§9.3. "+
			"Will assert: a PATCH naming any of the 8 not-yet-produced kinds %v answers 400 with code "+
			"unknown_notification_kind, until landing 2 adds them with their producers.", the8NotYetProducedKinds)
	})

	t.Run("prefs_patch_locked_switch_is_400", func(t *testing.T) {
		t.Fatal("BLOCKED: PATCH /api/v1/notification-preferences handler not implemented — required by §9.3. " +
			"Will assert: switching goal_paused Notify off answers 400 with code notification_switch_locked " +
			"(§6: the three Needs-you kinds' switches are locked on, D67/D69).")
	})

	t.Run("prefs_patch_system_wide_workspace_override_is_400", func(t *testing.T) {
		t.Fatal("BLOCKED: PATCH /api/v1/notification-preferences handler not implemented — required by §9.2/§9.3 (T-42). " +
			"Will assert: a workspace override for a System-wide kind (e.g. knowledge_drift under ws-1) answers 400 " +
			"with code system_wide_kind_global_only.")
	})

	t.Run("prefs_patch_unknown_workspace_is_400", func(t *testing.T) {
		t.Fatal("BLOCKED: PATCH /api/v1/notification-preferences handler not implemented — required by §9.3. " +
			"Will assert: a workspace override naming an unknown workspace id answers 400 with code unknown_workspace.")
	})

	t.Run("prefs_patch_stale_base_revision_is_409_with_current", func(t *testing.T) {
		t.Fatal("BLOCKED: PATCH /api/v1/notification-preferences handler not implemented — required by §9.3. " +
			"Will assert: a stale base_revision answers 409 with code preferences_changed and the body carries " +
			"the current preferences (chief-architect ruling G2: `current` present for preferences_changed).")
	})

	t.Run("prefs_patch_over_unreadable_is_409_without_current", func(t *testing.T) {
		t.Fatal("BLOCKED: PATCH /api/v1/notification-preferences handler not implemented — required by §9.3. " +
			"Will assert: saving over unreadable preferences without replace_unreadable answers 409 with code " +
			"preferences_unreadable and NO current in the body (chief-architect ruling G2: `current` absent here).")
	})
}
