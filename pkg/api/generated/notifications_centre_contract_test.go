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
// LLMError) belong to landing 2 and are not here. Founder N2 = A dropped the
// volatile mode (`persisted`, `live_seq`), and the Chief Architect's landing-1
// check dropped the 1,000-id batching of notification_cleared: those fields
// are refused and one frame carries all of an operation's ids.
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

	// N2 = A: the volatile mode is gone, so a notification carrying
	// persisted or live_seq is refused.
	for field, value := range map[string]any{"persisted": false, "live_seq": 1} {
		withField := centreAsMap(t, created)
		inner, ok := withField["notification"].(map[string]any)
		require.True(t, ok, "SETUP: notification must decode to an object")
		inner[field] = value
		mustFailAsyncAPI(t, "NotificationCreatedFrame", withField, field+" was dropped (N2 = A)")
	}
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
	// DS-FRAME row 5: id and revision is valid.
	deleted := NotificationDeletedFrame{Type: string(WsFrameTypeNotificationDeleted), Id: "n-1", Revision: 8}
	mustPassAsyncAPI(t, "NotificationDeletedFrame", deleted)

	// DS-FRAME row 6: carrying a notification object is invalid.
	withItem := centreAsMap(t, deleted)
	withItem["notification"] = centreAsMap(t, centreNotification())
	mustFailAsyncAPI(t, "NotificationDeletedFrame", withItem, "notification_deleted carries no notification")
	strictDecodeFails(t, withItem, &NotificationDeletedFrame{})

	// N2 = A: revision is the only counter; live_seq is refused.
	withSeq := centreAsMap(t, deleted)
	withSeq["live_seq"] = 0
	mustFailAsyncAPI(t, "NotificationDeletedFrame", withSeq, "live_seq was dropped (N2 = A)")
	strictDecodeFails(t, withSeq, &NotificationDeletedFrame{})

	empty := centreAsMap(t, deleted)
	empty["id"] = ""
	mustFailAsyncAPI(t, "NotificationDeletedFrame", empty, "id is non-empty")
}

func TestNotificationCentreContract_ClearedFrame(t *testing.T) {
	// Landing-1 check change 2: one frame per operation with all its ids — no
	// batch cap. 2,500 sits on no former batch boundary.
	cleared := NotificationClearedFrame{Type: string(WsFrameTypeNotificationCleared), ClearedIds: centreIDs(2500), Revision: 9}
	mustPassAsyncAPI(t, "NotificationClearedFrame", cleared)

	// N2 = A: live_seq is refused.
	withSeq := centreAsMap(t, NotificationClearedFrame{Type: "notification_cleared", ClearedIds: []string{"n-1"}, Revision: 9})
	withSeq["live_seq"] = 0
	mustFailAsyncAPI(t, "NotificationClearedFrame", withSeq, "live_seq was dropped (N2 = A)")
	strictDecodeFails(t, withSeq, &NotificationClearedFrame{})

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

			// N2 = A: persisted is refused.
			saved := centreAsMap(t, centreNotification())
			saved["persisted"] = true
			schema.fail(t, "Notification", saved, "persisted was dropped (N2 = A)")

			// D68 (landing 2, spec a194b2d98 §11.2): stop_notice is removed —
			// the Stop outcome is a system line in the chat, never a centre
			// carrier. The landing-1 allowance ("valid until landing 2",
			// §1.6 Out) expired with this landing: the kind is now invalid.
			stop := centreAsMap(t, centreNotification())
			stop["type"] = "stop_notice"
			stop["category"] = "system_wide"
			schema.fail(t, "Notification", stop, "stop_notice was removed at landing 2 (D68)")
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
	list := NotificationList{Items: []Notification{centreNotification()}, UnreadCount: 1, Revision: 7}
	mustPassComponent(t, "NotificationList", list)

	missing := centreAsMap(t, list)
	delete(missing, "revision")
	mustFailComponent(t, "NotificationList", missing, "revision is required")

	withSeq := centreAsMap(t, list)
	withSeq["live_seq"] = 0
	mustFailComponent(t, "NotificationList", withSeq, "live_seq was dropped (N2 = A)")
	strictDecodeFails(t, withSeq, &NotificationList{})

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
	// D68 (landing 2): stop_notice is REMOVED from the centre — its outcomes
	// are §11.2 system lines in the chat where Stop was pressed. Brief 14 A.
	require.False(t, NotificationKind("stop_notice").Valid(),
		"D68: landing 2 removed stop_notice from the contract enum — a Stop outcome is a §11.2 system line, never a centre kind")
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
