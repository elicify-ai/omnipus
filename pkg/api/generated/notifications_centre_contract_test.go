// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// notifications_centre_contract_test.go — notifications spec T-48 / DS-FRAME,
// centre half (landing 1, WP-0): one positive and one negative fixture per
// notification frame variant and per new centre schema, validated against the
// AsyncAPI inline copies (the generators' source) and the component files
// (inboundschemas source). Positive frames are built from the generated Go
// types, so the generated types can express every valid shape; the
// unknown-field negatives are also refused by a strict decode into the
// generated type. DS-FRAME rows 11 and 17-19 (SystemLine, retry/fallback text,
// LLMError) belong to landing 2 and are not here.
package generated

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func centreNotification() Notification {
	sess := "sess-1"
	return Notification{
		Id:          "n-1",
		Type:        "schedule_failed",
		Category:    "tasks_plans",
		Severity:    "error",
		Title:       "Scheduled task failed",
		Read:        false,
		CreatedAtMs: 1_760_000_000_000,
		Revision:    7,
		Persisted:   true,
		LiveSeq:     0,
		Target:      NotificationTarget{Screen: "chat", SessionId: &sess},
	}
}

// centreAsMap round-trips v through JSON into a generic map so a negative
// fixture can add or remove one field from an otherwise valid shape.
func centreAsMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

func centreIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("n-%04d", i)
	}
	return ids
}

func centreCauses(n int) []struct {
	Provider string `json:"provider"`
	Reason   string `json:"reason"`
} {
	causes := make([]struct {
		Provider string `json:"provider"`
		Reason   string `json:"reason"`
	}, n)
	for i := range causes {
		causes[i].Provider = fmt.Sprintf("provider-%02d", i)
		causes[i].Reason = "dns_failure"
	}
	return causes
}

// strictDecodeFails asserts the generated Go type refuses a field it does not
// declare (DisallowUnknownFields), the Go-type half of the unknown-field rows.
func strictDecodeFails(t *testing.T, fixture any, into any) {
	t.Helper()
	raw, err := json.Marshal(fixture)
	require.NoError(t, err)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	require.Error(t, dec.Decode(into), "generated type must refuse the unknown field in %s", raw)
}

func TestNotificationCentreContract_CreatedFrame(t *testing.T) {
	// DS-FRAME row 1: notification_created with popup true is valid.
	created := NotificationCreatedFrame{Type: string(WsFrameTypeNotificationCreated), Notification: centreNotification(), Popup: true}
	mustPassAsyncAPI(t, "NotificationCreatedFrame", created)

	// DS-FRAME row 4: without the notification object it is invalid.
	missing := centreAsMap(t, created)
	delete(missing, "notification")
	mustFailAsyncAPI(t, "NotificationCreatedFrame", missing, "notification is required")

	// Volatile items travel in the same frame: persisted false, live_seq > 0.
	volatile := centreNotification()
	volatile.Persisted, volatile.LiveSeq, volatile.Revision = false, 1_760_000_000_000_001, 0
	mustPassAsyncAPI(t, "NotificationCreatedFrame", NotificationCreatedFrame{Type: "notification_created", Notification: volatile})
}

func TestNotificationCentreContract_ChangedFrame(t *testing.T) {
	// DS-FRAME row 3: notification_changed resolved is valid.
	n := centreNotification()
	resolvedAt := int64(1_760_000_000_500)
	n.ResolvedAtMs, n.Read = &resolvedAt, true
	changed := NotificationChangedFrame{Type: string(WsFrameTypeNotificationChanged), Change: "resolved", Notification: n}
	mustPassAsyncAPI(t, "NotificationChangedFrame", changed)

	// DS-FRAME row 2: a read change carrying a popup field is invalid.
	withPopup := centreAsMap(t, NotificationChangedFrame{Type: "notification_changed", Change: "read", Notification: centreNotification()})
	withPopup["popup"] = true
	mustFailAsyncAPI(t, "NotificationChangedFrame", withPopup, "notification_changed has no popup field")
	strictDecodeFails(t, withPopup, &NotificationChangedFrame{})

	// DS-FRAME row 14: change "created" is not a change kind.
	created := centreAsMap(t, changed)
	created["change"] = "created"
	mustFailAsyncAPI(t, "NotificationChangedFrame", created, "change is updated, read or resolved")
}

func TestNotificationCentreContract_DeletedFrame(t *testing.T) {
	// DS-FRAME row 5: id, revision and live_seq is valid.
	deleted := NotificationDeletedFrame{Type: string(WsFrameTypeNotificationDeleted), Id: "n-1", Revision: 8, LiveSeq: 0}
	mustPassAsyncAPI(t, "NotificationDeletedFrame", deleted)

	// DS-FRAME row 6: carrying a notification object is invalid.
	withItem := centreAsMap(t, deleted)
	withItem["notification"] = centreAsMap(t, centreNotification())
	mustFailAsyncAPI(t, "NotificationDeletedFrame", withItem, "notification_deleted carries no notification")
	strictDecodeFails(t, withItem, &NotificationDeletedFrame{})

	empty := centreAsMap(t, deleted)
	empty["id"] = ""
	mustFailAsyncAPI(t, "NotificationDeletedFrame", empty, "id is non-empty")
}

func TestNotificationCentreContract_ClearedFrame(t *testing.T) {
	// DS-FRAME row 13: 1,000 ids is valid.
	mustPassAsyncAPI(t, "NotificationClearedFrame",
		NotificationClearedFrame{Type: string(WsFrameTypeNotificationCleared), ClearedIds: centreIDs(1000), Revision: 9, LiveSeq: 0})

	// DS-FRAME row 8: 1,001 ids is invalid.
	mustFailAsyncAPI(t, "NotificationClearedFrame",
		NotificationClearedFrame{Type: "notification_cleared", ClearedIds: centreIDs(1001), Revision: 9}, "at most 1,000 ids")

	// DS-FRAME row 7: 0 ids is invalid.
	mustFailAsyncAPI(t, "NotificationClearedFrame",
		NotificationClearedFrame{Type: "notification_cleared", ClearedIds: []string{}, Revision: 9}, "at least one id")

	// §7.2: ids are unique.
	mustFailAsyncAPI(t, "NotificationClearedFrame",
		NotificationClearedFrame{Type: "notification_cleared", ClearedIds: []string{"n-1", "n-1"}, Revision: 9}, "ids are unique")
}

func TestNotificationCentreContract_Notification(t *testing.T) {
	for _, schema := range []struct {
		name string
		pass func(*testing.T, string, any)
		fail func(*testing.T, string, any, string)
	}{
		{"asyncapi", mustPassAsyncAPI, mustFailAsyncAPI},
		{"component", mustPassComponent, mustFailComponent},
	} {
		t.Run(schema.name, func(t *testing.T) {
			// DS-FRAME row 16: 10 causes and causes_omitted 1 is valid.
			n := centreNotification()
			n.Type, n.Category, n.Severity = "provider_connections_failing", "system_wide", "error"
			n.Target = NotificationTarget{Screen: "providers_settings"}
			omitted := 1
			n.Causes, n.CausesOmitted = centreCauses(10), &omitted
			schema.pass(t, "Notification", n)

			// DS-FRAME row 15: 11 causes is invalid.
			n.Causes = centreCauses(11)
			schema.fail(t, "Notification", n, "at most 10 causes")

			// DS-FRAME row 9: a top-level session_id is invalid (moved into target).
			top := centreAsMap(t, centreNotification())
			top["session_id"] = "sess-1"
			schema.fail(t, "Notification", top, "session_id lives in target")

			// DS-FRAME row 10: target screen none is invalid.
			none := centreAsMap(t, centreNotification())
			none["target"] = map[string]any{"screen": "none"}
			schema.fail(t, "Notification", none, "there is no none screen")

			// The removed stop_notice kind is not in the closed catalogue.
			stop := centreAsMap(t, centreNotification())
			stop["type"] = "stop_notice"
			schema.fail(t, "Notification", stop, "stop_notice was removed (D68)")
		})
	}
	strictDecodeFails(t, map[string]any{"session_id": "sess-1"}, &Notification{})
}

func TestNotificationCentreContract_Target(t *testing.T) {
	// §7.6 / DS-TARGET: a screen with its required ids is valid; one required
	// id missing is invalid. The per-screen rule lives in the AsyncAPI copy.
	ws, task := "ws-1", "task-1"
	mustPassAsyncAPI(t, "NotificationTarget", NotificationTarget{Screen: "task", WorkspaceId: &ws, TaskId: &task})
	mustPassComponent(t, "NotificationTarget", NotificationTarget{Screen: "task", WorkspaceId: &ws, TaskId: &task})
	mustFailAsyncAPI(t, "NotificationTarget", NotificationTarget{Screen: "chat"}, "chat needs session_id")
	mustFailAsyncAPI(t, "NotificationTarget", NotificationTarget{Screen: "task", TaskId: &task}, "task needs workspace_id")
	mustFailComponent(t, "NotificationTarget", map[string]any{"screen": "none"}, "there is no none screen")
}

func TestNotificationCentreContract_List(t *testing.T) {
	list := NotificationList{Items: []Notification{centreNotification()}, UnreadCount: 1, Revision: 7, LiveSeq: 0}
	mustPassComponent(t, "NotificationList", list)

	missing := centreAsMap(t, list)
	delete(missing, "revision")
	mustFailComponent(t, "NotificationList", missing, "revision is required")

	old := centreAsMap(t, list)
	old["notifications"] = old["items"]
	delete(old, "items")
	mustFailComponent(t, "NotificationList", old, "the list key is items (greenfield)")
}

func TestNotificationCentreContract_KindAndFailureReason(t *testing.T) {
	mustPassComponent(t, "NotificationKind", "approval_requested")
	mustFailComponent(t, "NotificationKind", "notification_delivery_failed", "reserved for Part 2, not in the Part-1 enum")
	mustPassComponent(t, "FailureReason", "connection_refused")
	mustFailComponent(t, "FailureReason", "network", "not a failure reason")
	require.True(t, NotificationKind("goal_paused").Valid())
	require.False(t, NotificationKind("stop_notice").Valid())
}

func centrePreferences() map[string]any {
	return map[string]any{
		"revision":   4,
		"load_state": "ok",
		"catalogue": []any{map[string]any{
			"kind": "approval_requested", "category": "needs_you", "workspace_overridable": true,
			"default_notify": true, "default_popup": true, "notify_locked": true, "popup_locked": true,
		}},
		"global":     map[string]any{"task_failed": map[string]any{"notify": true, "popup": false}},
		"workspaces": map[string]any{"ws-1": map[string]any{"task_failed": map[string]any{"notify": "inherit", "popup": "off"}}},
	}
}

func TestNotificationCentreContract_Preferences(t *testing.T) {
	mustPassComponent(t, "NotificationPreferences", centrePreferences())

	bad := centrePreferences()
	bad["load_state"] = "broken"
	mustFailComponent(t, "NotificationPreferences", bad, "load_state is ok, defaults or unreadable")
}

func TestNotificationCentreContract_PreferencesUpdate(t *testing.T) {
	mustPassComponent(t, "NotificationPreferencesUpdate", map[string]any{
		"base_revision": 4,
		"global":        map[string]any{"task_failed": map[string]any{"popup": false}},
		"workspaces":    map[string]any{"ws-1": map[string]any{"task_failed": map[string]any{"popup": "inherit"}}},
	})

	// DS-FRAME row 12: without base_revision it is invalid.
	mustFailComponent(t, "NotificationPreferencesUpdate", map[string]any{
		"global": map[string]any{"task_failed": map[string]any{"popup": false}},
	}, "base_revision is required")

	// §29: the Part-2 external switch is reserved by name, not part of the shape.
	mustFailComponent(t, "NotificationPreferencesUpdate", map[string]any{
		"base_revision": 4,
		"global":        map[string]any{"task_failed": map[string]any{"external": true}},
	}, "external is reserved for Part 2")
}

func TestNotificationCentreContract_PreferencesConflict(t *testing.T) {
	mustPassComponent(t, "NotificationPreferencesConflict", map[string]any{
		"error": "These settings changed in another tab.", "code": "preferences_changed", "current": centrePreferences(),
	})
	mustFailComponent(t, "NotificationPreferencesConflict", map[string]any{
		"error": "conflict", "code": "notification_switch_locked",
	}, "a 400 code is not a 409 conflict code")
}
