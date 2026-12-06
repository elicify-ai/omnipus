// notification_prefs_patch_validation_test.go — brief-15 RED for gate
// round-1 finding B2 (architect F4): PATCH /api/v1/notification-preferences
// bypasses the inbound-validation strategy.
//
// Oracle (the CONTRACT, never the handler):
//   - `contracts/components/schemas/NotificationPreferencesUpdate.yaml`:
//     `required: [base_revision]` and `additionalProperties: false`.
//   - `contracts/openapi.yaml` PATCH /notification-preferences: a rejected
//     update is `400` with the ErrorResponse shape (the four named codes are
//     the SEMANTIC rejections); `409` is reserved for a STALE base_revision
//     (`preferences_changed`) and for `preferences_unreadable` — a body that
//     never carried a usable `base_revision` is not a stale revision, it is
//     a schema-invalid request.
//   - notifications spec §9.2: "PATCH with `base_revision` (required)."
//     "Any 400 rejects the whole update."
//
// So: a PATCH body without `base_revision`, and a PATCH body with an unknown
// member, must each be answered 400 with nothing applied. The generated Go
// type cannot tell a missing `base_revision` from `0` (it is a plain int64),
// which is exactly why the body must go through `decodeAndValidate` (the
// inbound validation strategy). Gate finding N1 (round 2): the contract does
// not depend on that strategy's switch — the handler validates the PATCH
// unconditionally, whatever `gateway.validate_inbound` says — so both B2
// cases are now repeated with the switch left at its default (false). A
// regression that passes the config value instead of validating
// unconditionally keeps the original test green (it also sets the switch)
// and dies on the new one.
package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

func newPrefsValidationAPI(t *testing.T, validateInbound bool) (*restAPI, *notifications.Store) {
	t.Helper()
	tmpDir := t.TempDir()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1",
			Port: 0,
			// N1: the caller picks the switch — true for the strategy finding
			// itself (B2), false (the shipped default) for the new test that
			// pins the PATCH's unconditional validation.
			ValidateInbound: validateInbound,
			Users:           []config.UserConfig{{Username: "dana"}},
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         tmpDir,
				DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens:    4096,
			},
		},
	}
	al := mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})
	store := notifications.NewStore(t.TempDir())
	api := &restAPI{agentLoop: al, homePath: tmpDir, notifStore: store}
	return api, store
}

func TestNotificationPrefsPatch_RejectsContractInvalidBodies_B2(t *testing.T) {
	api, store := newPrefsValidationAPI(t, true)

	// Baseline: task_finished ships notify off by default (§6); turn it ON so
	// an applied update would visibly flip it.
	on := true
	patch := map[string]notifications.SwitchPatch{
		"task_finished": {Notify: &on},
	}
	_, err := store.UpdatePreferences("dana", notifications.PreferencesUpdate{
		BaseRevision: store.Preferences("dana").Revision,
		Global:       patch,
	}, func(string) bool { return true })
	require.NoError(t, err, "setup: turn task_finished notify on")
	baseline := store.Preferences("dana")
	require.True(t, baseline.Global["task_finished"].Notify,
		"setup: task_finished notify is on")
	baseRevision := baseline.Revision

	assertUnchanged := func(stage string) {
		t.Helper()
		now := store.Preferences("dana")
		require.Equal(t, baseRevision, now.Revision,
			"%s: a rejected update writes nothing — the revision must not move", stage)
		require.True(t, now.Global["task_finished"].Notify,
			"%s: nothing was applied", stage)
	}

	t.Run("missing base_revision is a 400, not an applied update", func(t *testing.T) {
		// No base_revision key at all — the schema's required member.
		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"global": map[string]any{"task_finished": map[string]any{"notify": false}},
		})
		require.Equal(t, http.StatusBadRequest, resp.Code,
			"§9.2 + NotificationPreferencesUpdate required: a PATCH without base_revision is a 400 contract-validation error (it leaked as base_revision 0)")
		var errBody generated.ErrorResponse
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &errBody),
			"the contract's 400 carries the ErrorResponse shape")
		require.NotEmpty(t, errBody.Error, "the 400 names the rejection")
		assertUnchanged("missing base_revision")
	})

	t.Run("an unknown member is a 400, not an ignored member", func(t *testing.T) {
		// additionalProperties: false — the schema closes the shape.
		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": baseRevision,
			"bogus_member":  true,
		})
		require.Equal(t, http.StatusBadRequest, resp.Code,
			"NotificationPreferencesUpdate additionalProperties:false: an unknown member is a 400")
		assertUnchanged("unknown member")
	})
}

// TestNotificationPrefsPatch_RejectsContractInvalidBodies_WhateverValidateInboundSays_B2 —
// the N1 half of the B2 finding: the same two contract-invalid bodies with
// `gateway.validate_inbound` left at its shipped default (false). §9.2's
// "PATCH with `base_revision` (required)" does not carry a strategy-switch
// exception, and the handler validates the PATCH unconditionally ("Always
// schema-validated, whatever gateway.validate_inbound says",
// notifications_centre.go::patchNotificationPreferences) — a regression that
// consults the config value here survives the original test (whose fixture
// also sets the switch true) and dies on this one.
func TestNotificationPrefsPatch_RejectsContractInvalidBodies_WhateverValidateInboundSays_B2(t *testing.T) {
	api, store := newPrefsValidationAPI(t, false)

	// The same baseline as the B2 test: task_finished notify turned ON, so a
	// leaked application of the `notify: false` patch is visible in the value
	// as well as in the revision.
	on := true
	_, err := store.UpdatePreferences("dana", notifications.PreferencesUpdate{
		BaseRevision: store.Preferences("dana").Revision,
		Global:       map[string]notifications.SwitchPatch{"task_finished": {Notify: &on}},
	}, func(string) bool { return true })
	require.NoError(t, err, "setup: turn task_finished notify on")
	baseRevision := store.Preferences("dana").Revision

	assertUnchanged := func(stage string) {
		t.Helper()
		now := store.Preferences("dana")
		require.Equal(t, baseRevision, now.Revision,
			"%s: a rejected update writes nothing — the revision must not move", stage)
		require.True(t, now.Global["task_finished"].Notify,
			"%s: nothing was applied", stage)
	}

	t.Run("missing base_revision is a 400 with validate_inbound off", func(t *testing.T) {
		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"global": map[string]any{"task_finished": map[string]any{"notify": false}},
		})
		require.Equal(t, http.StatusBadRequest, resp.Code,
			"§9.2: the required base_revision is enforced whatever gateway.validate_inbound says — a plain decode reads it as 0, a fresh file's revision, and applies the update")
		var errBody generated.ErrorResponse
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &errBody),
			"the contract's 400 carries the ErrorResponse shape")
		require.NotEmpty(t, errBody.Error, "the 400 names the rejection")
		assertUnchanged("missing base_revision, validate_inbound off")
	})

	t.Run("an unknown member is a 400 with validate_inbound off", func(t *testing.T) {
		resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
			"base_revision": baseRevision,
			"bogus_member":  true,
		})
		require.Equal(t, http.StatusBadRequest, resp.Code,
			"NotificationPreferencesUpdate additionalProperties:false: an unknown member is a 400 whatever gateway.validate_inbound says")
		assertUnchanged("unknown member, validate_inbound off")
	})
}
