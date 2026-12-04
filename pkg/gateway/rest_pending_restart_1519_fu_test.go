// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Settings #1519 lane B "Settings small fixes" — test-author tests for the
// two handed-over pending-restart items:
//
//   - FU-26 (follow-up 26): session.dm_scope is retired (omnipus-system-agent
//     spec FR-148: the global dm scope and its routing are removed), so it
//     must not be restart-gated and a saved value must never reach the
//     restart banner.
//   - The workspace-path-guard boot snapshot (frontend report finding 3,
//     backend item "NEW"): sandbox.workspace_path_guard is resolved by the
//     loader into Agents.Defaults.RestrictToWorkspace, which is json:"-"
//     (pkg/config/config.go). The boot snapshot is built by a JSON round
//     trip (deepCopyConfig, called once at boot through mustDeepCopyConfig —
//     pkg/gateway/gateway_boot.go), so a dropped field made a fresh install
//     list the guard as waiting for a restart on every boot, forever.
//
// Oracles: FR-036 (the list names exactly the gated keys that still differ
// from what runs), FR-148, pkg/config/keys.go constants, and the generated
// PendingRestartEntry reason "restart_required". Never the implementation.

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// envRestrictToWorkspace literally repeats pkg/config/validator.go's
// envRestrictToWorkspace (unexported there). clearWorkspaceGuardEnv removes
// the override for one test so a variable in the developer's shell cannot
// make an assertion pass or fail for the wrong reason (same pattern as
// pkg/config/workspace_path_guard_test.go::clearGuardEnv). t.Setenv fails a
// parallel test, which is wanted here.
const envRestrictToWorkspace = "OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE"

func clearWorkspaceGuardEnv(t *testing.T) {
	t.Helper()
	t.Setenv(envRestrictToWorkspace, "")
	if err := os.Unsetenv(envRestrictToWorkspace); err != nil {
		t.Fatalf("unsetting %s: %v", envRestrictToWorkspace, err)
	}
}

// freshInstallGatewayConfig is the config.json of a fresh install: gateway
// host/port only, no sandbox section, no session section.
func freshInstallGatewayConfig() map[string]any {
	return map[string]any{
		"version": float64(config.CurrentVersion),
		"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
	}
}

// newRealBootSnapshotAPI builds a restAPI whose appliedConfig went through
// the REAL boot snapshot path: config.LoadConfig + ApplyWarmupTimeoutDefault
// (the bootSnapshot helper of rest_pending_restart_test.go) followed by
// mustDeepCopyConfig, exactly as gateway_boot.go builds it at startup. The
// shared newPendingRestartAPI helper sets appliedConfig to the loaded config
// directly, which bypasses the JSON round trip this item is about.
func newRealBootSnapshotAPI(t *testing.T, applied, persisted map[string]any) *restAPI {
	t.Helper()
	tmpDir := t.TempDir()
	configPath := tmpDir + "/config.json"

	appliedDir := t.TempDir()
	appliedPath := appliedDir + "/config.json"
	writeConfig(t, appliedPath, applied)
	appliedCfg := mustDeepCopyConfig(bootSnapshot(t, appliedPath))
	require.NotNil(t, appliedCfg, "boot snapshot must build for a non-nil boot config")

	writeConfig(t, configPath, persisted)

	api := newTestRestAPIWithHome(t)
	api.homePath = tmpDir
	api.appliedConfig = appliedCfg
	return api
}

// findEntry returns the entry with the given key, or nil.
func findEntry(diffs []pendingRestartEntry, key string) *pendingRestartEntry {
	for i := range diffs {
		if diffs[i].Key == key {
			return &diffs[i]
		}
	}
	return nil
}

// TestRestartGatedKeys_DMScopeNotListed pins FU-26: session.dm_scope is
// retired (system-agent spec FR-148 removed the global dm scope), so a saved
// value must never reach the restart banner. The FR-036 keys stay pinned
// positively: if the list were emptied instead, the negative assertion alone
// could not tell that apart from the fix.
func TestRestartGatedKeys_DMScopeNotListed(t *testing.T) {
	keys := make(map[string]bool, len(RestartGatedKeys))
	for _, k := range RestartGatedKeys {
		keys[string(k)] = true
	}

	assert.False(t, keys[string(config.SessionDMScope)],
		"session.dm_scope is retired (FR-148) and must not be restart-gated; got %+v", RestartGatedKeys)
	// Instrument: the list still gates the keys FR-036 added, so this test
	// can see a list that lost its contents rather than only the dm_scope key.
	assert.True(t, keys[string(config.SandboxFilesystemModel)],
		"FR-036: sandbox.filesystem_model must stay restart-gated; got %+v", RestartGatedKeys)
	assert.True(t, keys[string(config.ToolsExecEnableProxy)],
		"FR-036: tools.exec.enable_proxy must stay restart-gated; got %+v", RestartGatedKeys)
	assert.True(t, keys[string(config.SandboxWorkspacePathGuard)],
		"FR-036: sandbox.workspace_path_guard must stay restart-gated; got %+v", RestartGatedKeys)
}

// TestHandlePendingRestart_DMScopeNotGated pins the handler half of FU-26: a
// saved dm_scope that differs from the booted one produces no pending entry
// at all — the retired setting never reaches the banner (FR-148), and
// nothing else differs in this fixture (FR-036: the list names only keys
// that still differ).
func TestHandlePendingRestart_DMScopeNotGated(t *testing.T) {
	applied := map[string]any{
		"version": float64(config.CurrentVersion),
		"session": map[string]any{"dm_scope": "per-channel-peer"},
		"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
	}
	// The operator's old config.json still carries the retired global scope.
	persisted := map[string]any{
		"version": float64(config.CurrentVersion),
		"session": map[string]any{"dm_scope": "global"},
		"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
	}
	api := newPendingRestartAPI(t, applied, persisted)

	w := callPendingRestart(t, api)
	require.Equal(t, http.StatusOK, w.Code)
	diffs := decodeDiffs(t, w.Body.Bytes())

	assert.Nil(t, findEntry(diffs, string(config.SessionDMScope)),
		"a retired dm_scope value must not be listed as waiting for a restart; got %+v", diffs)
	assert.Empty(t, diffs,
		"only the retired dm_scope differs, so nothing may be listed; got %+v", diffs)
}

// TestMustDeepCopyConfig_KeepsRestrictToWorkspace pins the boot-snapshot
// carry-over of the guard's resolved value: RestrictToWorkspace is
// json:"-" (pkg/config/config.go), so the JSON round trip drops it, and the
// snapshot must carry it over by hand — in both directions (true and false),
// so the fix cannot degenerate into "always true".
func TestMustDeepCopyConfig_KeepsRestrictToWorkspace(t *testing.T) {
	clearWorkspaceGuardEnv(t)

	t.Run("fresh install resolves the guard on and the snapshot keeps it", func(t *testing.T) {
		dir := t.TempDir()
		path := dir + "/config.json"
		writeConfig(t, path, freshInstallGatewayConfig())
		boot := bootSnapshot(t, path)
		assert.True(t, boot.Agents.Defaults.RestrictToWorkspace,
			"loader oracle (applyWorkspacePathGuard): unset sandbox.workspace_path_guard stays on")

		snap := mustDeepCopyConfig(boot)
		require.NotNil(t, snap)
		assert.True(t, snap.Agents.Defaults.RestrictToWorkspace,
			"the boot snapshot must keep the resolved guard value, not drop it to false in the JSON round trip")
	})

	t.Run("a saved false stays false in the snapshot", func(t *testing.T) {
		dir := t.TempDir()
		path := dir + "/config.json"
		savedOff := freshInstallGatewayConfig()
		savedOff["sandbox"] = map[string]any{"workspace_path_guard": false}
		writeConfig(t, path, savedOff)
		boot := bootSnapshot(t, path)
		assert.False(t, boot.Agents.Defaults.RestrictToWorkspace,
			"loader oracle: a saved sandbox.workspace_path_guard=false resolves the guard off")

		snap := mustDeepCopyConfig(boot)
		require.NotNil(t, snap)
		assert.False(t, snap.Agents.Defaults.RestrictToWorkspace,
			"the carry-over must copy the resolved value, not force true")
	})
}

// TestHandlePendingRestart_FreshInstallGuardNotListed reproduces the fresh
// install through the REAL boot snapshot (mustDeepCopyConfig, as
// gateway_boot.go builds appliedConfig): applied and persisted config.json
// are byte-identical fresh-install files, so nothing waits for a restart —
// and sandbox.workspace_path_guard must not be listed (FR-036: the list
// names only keys that still differ from what runs). Found live after
// onboarding (frontend report finding 3): the entry appeared on the first
// boot and again after every restart.
func TestHandlePendingRestart_FreshInstallGuardNotListed(t *testing.T) {
	clearWorkspaceGuardEnv(t)
	fresh := freshInstallGatewayConfig()
	api := newRealBootSnapshotAPI(t, fresh, fresh)

	w := callPendingRestart(t, api)
	require.Equal(t, http.StatusOK, w.Code)
	diffs := decodeDiffs(t, w.Body.Bytes())

	assert.Nil(t, findEntry(diffs, string(config.SandboxWorkspacePathGuard)),
		"a fresh install runs the guard it resolved at boot; it must not be listed as waiting; got %+v", diffs)
	assert.Empty(t, diffs,
		"applied and persisted config.json are identical, so nothing may be listed; got %+v", diffs)
}

// TestHandlePendingRestart_SavedGuardFalseLists pins the direction the
// snapshot corruption used to swallow: a guard saved off (persisted
// sandbox.workspace_path_guard=false) against a boot that ran it on IS a
// real pending change and must be listed once, with persisted=false,
// applied=true and reason restart_required (FR-036/FR-037).
func TestHandlePendingRestart_SavedGuardFalseLists(t *testing.T) {
	clearWorkspaceGuardEnv(t)
	fresh := freshInstallGatewayConfig()
	persisted := freshInstallGatewayConfig()
	persisted["sandbox"] = map[string]any{"workspace_path_guard": false}
	api := newRealBootSnapshotAPI(t, fresh, persisted)

	w := callPendingRestart(t, api)
	require.Equal(t, http.StatusOK, w.Code)
	diffs := decodeDiffs(t, w.Body.Bytes())

	found := findEntry(diffs, string(config.SandboxWorkspacePathGuard))
	require.NotNil(t, found, "a guard saved off while the boot ran it on must be listed; got %+v", diffs)
	assert.Equal(t, false, found.PersistedValue, "persisted value is the saved false")
	assert.Equal(t, true, found.AppliedValue, "applied value is the guard the boot resolved on")
	assert.Equal(t, gen.PendingRestartEntryReasonRestartRequired, found.Reason,
		"the entry reason is restart_required")

	// Nothing else differs between the two configs.
	raw, err := json.Marshal(diffs)
	require.NoError(t, err)
	assert.Len(t, diffs, 1, "exactly the guard entry is listed; got %s", string(raw))
}
