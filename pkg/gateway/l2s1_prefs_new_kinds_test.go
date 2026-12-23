// l2s1_prefs_new_kinds_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1, S-L2-03;
// main spec §6, §9.1/9.2; SC-001; T-22/T-42's landing-2 rows; DS-PREF row 6).
//
// The 8 incident/memory/disk kinds become nameable in PATCH, listed by GET
// with their §6 defaults, and stay global-only; the needs-you locks and the
// truly-unknown rejection are controls.
//
// RED on this base: GET lists only the 11 landing-1 kinds and every PATCH
// naming one of the 8 answers 400 unknown_notification_kind (landing-2 spec
// §3.1 makes them produced). The landing-1 pins that assert exactly that
// (notifications_rest_test.go the8NotYetProducedKinds and the produced-
// catalogue row) are reconciled to landing 2 at GREEN by this same author.
package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// l2s1ProducedKinds is the §6 catalogue from landing 2 on: the 11 landing-1
// kinds plus the 8 step-1 kinds, in §6 order (needs-you, tasks & plans,
// system-wide).
var l2s1ProducedKinds = []string{
	"approval_requested", "question_asked", "goal_paused",
	"task_started", "task_finished", "task_failed",
	"schedule_finished", "schedule_failed", "goal_reached", "goal_given_up",
	"provider_unreachable", "provider_error", "provider_quota_exhausted",
	"provider_rate_limited", "provider_connections_failing", "connection_restored",
	"resources_low", "concurrency_reduced", "knowledge_drift",
}

// l2s1NewKinds is the 8 kinds landing 2 adds (§6).
var l2s1NewKinds = []string{
	"provider_unreachable", "provider_error", "provider_quota_exhausted",
	"provider_rate_limited", "provider_connections_failing", "connection_restored",
	"resources_low", "concurrency_reduced",
}

func TestL2S1NotificationPreferencesREST_NewKinds(t *testing.T) {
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
		assert.ElementsMatch(t, l2s1ProducedKinds, kinds,
			"SC-001/S-L2-03: GET lists all 19 kinds — today the 8 step-1 kinds are missing (landing-2 spec §3.1)")

		// §6: every step-1 kind ships notify ON and pop-up ON.
		for _, kind := range l2s1NewKinds {
			row, ok := prefs.Global[kind]
			if assert.True(t, ok, "%s must appear in the caller's record", kind) {
				assert.True(t, row.Notify, "§6: %s notify On", kind)
				assert.True(t, row.Popup, "§6: %s pop-up On", kind)
			}
		}
	})

	t.Run("patch_names_each_step1_kind_globally", func(t *testing.T) {
		api, _, _ := newNotificationsRESTAPI(t)
		for i, kind := range l2s1NewKinds {
			resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
				"base_revision": int64(i),
				"global":        map[string]any{kind: map[string]any{"notify": false}},
			})
			require.Equal(t, 200, resp.Code,
				"§9.2/S-L2-03: kind %s is nameable at landing 2 — today it answers unknown_notification_kind, body %s", kind, resp.Body.String())
			var prefs generated.NotificationPreferences
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &prefs))
			assert.Equal(t, int64(i+1), prefs.Revision, "§9.1: each accepted update bumps the revision")
			require.NotNil(t, prefs.Global[kind], "the accepted patch lands on %s", kind)
			assert.False(t, prefs.Global[kind].Notify, "the patch turned %s's notify off", kind)
		}
	})

	t.Run("patch_workspace_override_on_a_step1_kind_is_global_only", func(t *testing.T) {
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
}
