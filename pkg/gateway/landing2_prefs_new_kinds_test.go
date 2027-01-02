// landing2_prefs_new_kinds_test.go — the T-22/T-42 landing-2 preference rows
// (notifications spec docs/internal/specs/notifications-1604-landing2-spec.md
// §3.1 tests T-22/T-42; main spec §9.2, §9.3, §19.1, SC-001, DS-PREF row 6):
// the 8 incident, memory and disk kinds become nameable in PATCH and listed
// by GET, and stay global-only.
//
// RED on the landing-1 tree: every PATCH naming one of the 8 answers
// unknown_notification_kind and GET lists only the 11 landing-1 kinds. The
// landing-1 rows in notifications_rest_test.go that pinned that rejection are
// reconciled to landing 2 at GREEN by their owner; this file pins the
// landing-2 outcome.
package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// l2KindsAll19 — §6's closed catalogue in landing-2 form (SC-001).
var l2KindsAll19 = []string{
	"approval_requested", "question_asked", "goal_paused",
	"task_started", "task_finished", "task_failed",
	"schedule_finished", "schedule_failed",
	"goal_reached", "goal_given_up",
	"provider_unreachable", "provider_error", "provider_quota_exhausted",
	"provider_rate_limited", "provider_connections_failing", "connection_restored",
	"resources_low", "concurrency_reduced", "knowledge_drift",
}

// l2KindsNew8 — the 8 kinds the second half adds (§3.1; landing 1 produced
// the other 11).
var l2KindsNew8 = []string{
	"provider_unreachable", "provider_error", "provider_quota_exhausted",
	"provider_rate_limited", "provider_connections_failing", "connection_restored",
	"resources_low", "concurrency_reduced",
}

func TestNotificationPreferencesREST_Landing2Kinds(t *testing.T) {
	t.Run("get_lists_all_19_kinds", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		resp := notifPrefsRequest(t, api, http.MethodGet, nil)
		require.Equal(t, 200, resp.Code, "§9.2, body %s", resp.Body.String())
		var prefs generated.NotificationPreferences
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &prefs))

		kinds := make([]string, 0, len(prefs.Catalogue))
		for _, row := range prefs.Catalogue {
			kinds = append(kinds, string(row.Kind))
		}
		assert.ElementsMatch(t, l2KindsAll19, kinds,
			"SC-001: GET lists all 19 kinds — today the 8 landing-2 kinds are missing")

		// §6: every landing-2 kind ships notify ON and pop-up ON.
		for _, kind := range l2KindsNew8 {
			row, ok := prefs.Global[kind]
			require.True(t, ok, "%s must appear in the caller's record", kind)
			assert.True(t, row.Notify, "§6: %s notify On", kind)
			assert.True(t, row.Popup, "§6: %s pop-up On", kind)
		}
	})

	t.Run("patch_names_each_landing2_kind_globally", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)
		for i, kind := range l2KindsNew8 {
			resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
				"base_revision": int64(i),
				"global":        map[string]any{kind: map[string]any{"notify": false}},
			})
			require.Equal(t, 200, resp.Code,
				"§9.2/SC-001: kind %s is nameable at landing 2 — today it answers unknown_notification_kind, body %s", kind, resp.Body.String())
			var prefs generated.NotificationPreferences
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &prefs))
			assert.Equal(t, int64(i+1), prefs.Revision, "§9.1: each accepted update bumps the revision")
			require.NotNil(t, prefs.Global[kind], "the accepted patch lands on %s", kind)
			assert.False(t, prefs.Global[kind].Notify, "the patch turned %s's notify off", kind)
		}
	})

	t.Run("patch_workspace_override_on_a_landing2_kind_is_global_only", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		for _, kind := range []string{"provider_unreachable", "resources_low", "concurrency_reduced"} {
			resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
				"base_revision": 0,
				"workspaces":    map[string]any{"ws-1": map[string]any{kind: map[string]any{"notify": "off"}}},
			})
			require.Equal(t, 400, resp.Code, "§9.2: a system-wide kind has no workspace overrides (kind %s)", kind)
			assert.Equal(t, "system_wide_kind_global_only", errBodyCode(t, resp),
				"§9.2/DS-PREF row 6: kind %s must answer system_wide_kind_global_only — today it answers unknown_notification_kind, body %s", kind, resp.Body.String())
		}
	})

	t.Run("control_truly_unknown_kind_still_400", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"global":        map[string]any{"totally_unknown_kind": map[string]any{"notify": false}},
		})
		require.Equal(t, 400, resp.Code, "§9.3: a kind outside the contract enum stays rejected")
		assert.Equal(t, "unknown_notification_kind", errBodyCode(t, resp), "§9.3, body %s", resp.Body.String())
	})

	t.Run("control_locked_kinds_stay_locked", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)

		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"global":        map[string]any{"approval_requested": map[string]any{"popup": false}},
		})
		require.Equal(t, 400, resp.Code, "§6/D69: the needs-you locks survive the catalogue growth")
		assert.Equal(t, "notification_switch_locked", errBodyCode(t, resp), "§9.3, body %s", resp.Body.String())
	})

	t.Run("control_stop_notice_stays_unnameable", func(t *testing.T) {
		// The NotificationKind contract's own rule: stop_notice has no
		// preference switch and cannot be named in a preferences update.
		api, _, _ := newNotificationsRESTAPI(t)

		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": 0,
			"global":        map[string]any{"stop_notice": map[string]any{"notify": false}},
		})
		require.Equal(t, 400, resp.Code, "the contract: stop_notice cannot be named in a preferences update")
		assert.Equal(t, "unknown_notification_kind", errBodyCode(t, resp), "body %s", resp.Body.String())
	})
}
