// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The expectations in these tests come from issue #2360: no change after a
// start means no notice; a real change shows the running and saved values.
// A loaded configuration alone is not the snapshot taken at startup.
func isolateStartupRestartEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE",
		"OMNIPUS_AGENTS_DEFAULTS_ALLOW_READ_OUTSIDE_WORKSPACE",
		"OMNIPUS_AGENTS_DEFAULTS_MAX_TOOL_ITERATIONS",
		"OMNIPUS_TOOLS_EXEC_ENABLE_PROXY",
		"OMNIPUS_GATEWAY_HOST",
		"OMNIPUS_GATEWAY_PORT",
		"OMNIPUS_GATEWAY_PUBLIC_URL",
		"OMNIPUS_SECURITY_PLATFORM_AUTH_ISSUER",
		"OMNIPUS_SECURITY_PLATFORM_AUTH_CLIENT_ID",
		"OMNIPUS_SECURITY_PLATFORM_AUTH_INSTANCE_ID",
		"OMNIPUS_SECURITY_PLATFORM_AUTH_KEYS",
		"DEVPOD_PREVIEW_URL",
	} {
		t.Setenv(key, "")
	}
}

func loadStartupRestartConfig(t *testing.T, path string) *config.Config {
	t.Helper()
	cfg, err := config.LoadConfig(path)
	require.NoError(t, err, "startup configuration must load before testing its snapshot")
	cfg.Tools.ApplyWarmupTimeoutDefault()
	return cfg
}

func newStartupRestartAPI(t *testing.T, stored map[string]any) (*restAPI, *config.Config) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	stored["version"] = config.CurrentVersion
	raw, err := json.Marshal(stored)
	require.NoError(t, err)
	path := filepath.Join(home, "config.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	cfg := loadStartupRestartConfig(t, path)
	return &restAPI{homePath: home, appliedConfig: mustDeepCopyConfig(cfg)}, cfg
}

func startupRestartEntries(t *testing.T, api *restAPI) []gen.PendingRestartEntry {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/config/pending-restart", nil)
	api.HandlePendingRestart(w, r)
	require.Equal(t, http.StatusOK, w.Code, "pending-restart must answer successfully: %s", w.Body.String())
	require.Equal(t, "application/json", w.Header().Get("Content-Type"))
	var entries []gen.PendingRestartEntry
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &entries))
	require.NotNil(t, entries, "the handler must return an array, not null")
	return entries
}

func saveStartupWorkspaceGuard(t *testing.T, api *restAPI, enabled bool) {
	t.Helper()
	written, err := config.UpdateConfigFile(api.configPath(), func(doc map[string]any) error {
		sandbox, ok := doc["sandbox"].(map[string]any)
		if !ok {
			sandbox = make(map[string]any)
			doc["sandbox"] = sandbox
		}
		sandbox["workspace_path_guard"] = enabled
		return nil
	})
	require.NoError(t, err, "the setting must be saved before checking the notice")
	require.True(t, written.Committed, "the config writer must commit the saved setting")
	var stored config.Config
	require.NoError(t, json.Unmarshal(written.Bytes, &stored))
	require.NotNil(t, stored.Sandbox.WorkspacePathGuard)
	require.Equal(t, enabled, *stored.Sandbox.WorkspacePathGuard, "verify the saved bytes, not a loaded override")
}

func TestStartupRestartNoticeIsEmptyForFreshConfiguration(t *testing.T) {
	isolateStartupRestartEnvironment(t)
	api, live := newStartupRestartAPI(t, map[string]any{})
	require.Nil(t, live.Sandbox.WorkspacePathGuard, "fresh configuration has no saved workspace limit")
	require.True(t, live.Agents.Defaults.RestrictToWorkspace, "the default running limit is on")
	assert.Equal(t, []gen.PendingRestartEntry{}, startupRestartEntries(t, api),
		"an unchanged fresh start must not claim the workspace limit is off or needs a restart")
}

func TestStartupRestartNoticeShowsRunningAndSavedWorkspaceLimit(t *testing.T) {
	isolateStartupRestartEnvironment(t)
	for _, tc := range []struct {
		name    string
		running bool
		saved   bool
	}{
		{name: "on to off", running: true, saved: false},
		{name: "off to on", running: false, saved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, live := newStartupRestartAPI(t, map[string]any{
				"sandbox": map[string]any{"workspace_path_guard": tc.running},
			})
			require.Equal(t, tc.running, live.Agents.Defaults.RestrictToWorkspace)
			saveStartupWorkspaceGuard(t, api, tc.saved)
			want := []gen.PendingRestartEntry{{
				Key:            string(config.SandboxWorkspacePathGuard),
				AppliedValue:   tc.running,
				PersistedValue: tc.saved,
				Reason:         gen.PendingRestartEntryReasonRestartRequired,
			}}
			assert.Equal(t, want, startupRestartEntries(t, api),
				"exactly one saved change must show now=%t and after=%t", tc.running, tc.saved)
			assert.Equal(t, tc.running, live.Agents.Defaults.RestrictToWorkspace,
				"saving must not change the running limit")
		})
	}
}

func TestStartupRestartNoticeClearsAfterRestart(t *testing.T) {
	isolateStartupRestartEnvironment(t)
	for _, tc := range []struct {
		name    string
		running bool
		saved   bool
	}{
		{name: "restart with limit off", running: true, saved: false},
		{name: "restart with limit on", running: false, saved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, _ := newStartupRestartAPI(t, map[string]any{
				"sandbox": map[string]any{"workspace_path_guard": tc.running},
			})
			saveStartupWorkspaceGuard(t, api, tc.saved)
			restarted := loadStartupRestartConfig(t, api.configPath())
			require.Equal(t, tc.saved, restarted.Agents.Defaults.RestrictToWorkspace)
			api.appliedConfig = mustDeepCopyConfig(restarted)
			assert.Equal(t, []gen.PendingRestartEntry{}, startupRestartEntries(t, api),
				"a new start applies the saved value and must clear its restart notice")
		})
	}
}

func TestStartupRestartNoticeHonorsEnvironmentWorkspaceLimit(t *testing.T) {
	isolateStartupRestartEnvironment(t)
	for _, tc := range []struct {
		name     string
		env      string
		saved    bool
		running  bool
		omitSave bool
	}{
		{name: "environment on beats saved off", env: "true", saved: false, running: true},
		{name: "environment off beats saved on", env: "false", saved: true, running: false},
		{name: "environment on with no saved limit", env: "true", running: true, omitSave: true},
		{name: "environment off with no saved limit", env: "false", running: false, omitSave: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OMNIPUS_AGENTS_DEFAULTS_RESTRICT_TO_WORKSPACE", tc.env)
			stored := map[string]any{}
			if !tc.omitSave {
				stored["sandbox"] = map[string]any{"workspace_path_guard": tc.saved}
			}
			api, live := newStartupRestartAPI(t, stored)
			require.Equal(t, tc.running, live.Agents.Defaults.RestrictToWorkspace,
				"environment decides the value used to construct the running tools")
			assert.Equal(t, []gen.PendingRestartEntry{}, startupRestartEntries(t, api),
				"environment override must not create a false notice immediately after start")
			saveStartupWorkspaceGuard(t, api, !tc.saved)
			assert.Equal(t, []gen.PendingRestartEntry{}, startupRestartEntries(t, api),
				"changing an overridden saved value does not change what a restart would run")
		})
	}
}

// restartSettingField follows JSON field tags rather than copying the restart
// registry. A future registry entry without a covered field fails loudly.
func restartSettingField(t *testing.T, cfg *config.Config, key config.ConfigKey) reflect.Value {
	t.Helper()
	v := reflect.ValueOf(cfg).Elem()
	for _, part := range strings.Split(string(key), ".") {
		for v.Kind() == reflect.Pointer {
			require.False(t, v.IsNil(), "restart setting %q must have a nonzero fixture", key)
			v = v.Elem()
		}
		require.Equal(t, reflect.Struct, v.Kind(), "restart setting %q must address a config field", key)
		found := false
		for i := 0; i < v.NumField(); i++ {
			field := v.Type().Field(i)
			if strings.Split(field.Tag.Get("json"), ",")[0] == part {
				v = v.Field(i)
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("BLOCKED: restart setting %q has no configuration field — required by issue #2360 snapshot coverage", key)
		}
	}
	for v.Kind() == reflect.Pointer {
		require.False(t, v.IsNil(), "restart setting %q must have a nonzero fixture", key)
		v = v.Elem()
	}
	return v
}

func startupRuntimeSettings(v reflect.Value, prefix string, values map[string]any) {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		if field.PkgPath != "" {
			continue
		}
		name := prefix + field.Name
		if strings.Split(field.Tag.Get("json"), ",")[0] == "-" {
			values[name] = v.Field(i).Interface()
		} else {
			startupRuntimeSettings(v.Field(i), name+".", values)
		}
	}
}

func TestStartupSnapshotPreservesEveryRestartSetting(t *testing.T) {
	isolateStartupRestartEnvironment(t)
	t.Run("all registered settings have nonzero values", func(t *testing.T) {
		// These are valid fixture values, not a second registry of tested keys.
		// Iteration and coverage below always come from RestartGatedKeys.
		fixture := map[string]any{
			"sandbox": map[string]any{
				"mode": "enforce", "audit_log": true, "workspace_path_guard": true,
				"allowed_paths": []string{t.TempDir()}, "filesystem_model": "open",
			},
			"session": map[string]any{"dm_scope": "per-channel-peer"},
			"tools": map[string]any{
				"exec":             map[string]any{"enable_proxy": true},
				"run_in_workspace": map[string]any{"warmup_timeout_seconds": 61},
			},
			"gateway": map[string]any{
				"host": "127.0.0.1", "port": 8080, "public_url": "https://snapshot.example",
			},
			"security": map[string]any{"platform_auth": map[string]any{
				"issuer": "https://issuer.example", "client_id": "snapshot-client", "instance_id": "snapshot-instance",
				"keys": []any{map[string]any{
					"kid": "snapshot-key", "alg": "EdDSA", "public_key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
				}},
			}},
		}
		api, live := newStartupRestartAPI(t, fixture)
		require.NotEmpty(t, RestartGatedKeys, "an empty registry cannot prove coverage")
		for _, key := range RestartGatedKeys {
			t.Run(string(key), func(t *testing.T) {
				loaded := restartSettingField(t, live, key)
				require.False(t, loaded.IsZero(), "exercise %q with a nonzero loaded value", key)
				copied := restartSettingField(t, api.appliedConfig, key)
				assert.Equal(t, loaded.Interface(), copied.Interface(),
					"startup snapshot must preserve the loaded restart setting %q", key)
				if key == config.SandboxWorkspacePathGuard {
					assert.Equal(t, true, api.appliedConfig.Agents.Defaults.RestrictToWorkspace,
						"the snapshot must preserve the resolved on value, not just its saved pointer")
				}
			})
		}
		assert.Equal(t, []gen.PendingRestartEntry{}, startupRestartEntries(t, api),
			"all registered values have just started; none can be pending")
	})
	t.Run("resolved runtime values survive too", func(t *testing.T) {
		// An environment-only nonzero setting and fresh-load provenance expose
		// a repair that carries only the workspace restriction boolean.
		t.Setenv("OMNIPUS_AGENTS_DEFAULTS_ALLOW_READ_OUTSIDE_WORKSPACE", "true")
		api, live := newStartupRestartAPI(t, map[string]any{})
		require.True(t, live.Agents.Defaults.AllowReadOutsideWorkspace)
		loaded, copied := map[string]any{}, map[string]any{}
		startupRuntimeSettings(reflect.ValueOf(live), "", loaded)
		startupRuntimeSettings(reflect.ValueOf(api.appliedConfig), "", copied)
		require.NotEmpty(t, loaded, "runtime-field discovery must inspect a nonempty field set")
		names := make([]string, 0, len(loaded))
		for name := range loaded {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, loaded[name], copied[name],
					"startup snapshot lost %s: loaded=%#v snapshot=%#v", name, loaded[name], copied[name])
			})
		}
	})
}

func TestStartupSnapshotRemainsIndependentOfLiveConfiguration(t *testing.T) {
	isolateStartupRestartEnvironment(t)
	originalPath := t.TempDir()
	api, live := newStartupRestartAPI(t, map[string]any{
		"gateway": map[string]any{"port": 8080},
		"sandbox": map[string]any{
			"workspace_path_guard": true,
			"allowed_paths":        []string{originalPath},
			"tool_policies":        map[string]any{"bash": "ask"},
		},
		"session": map[string]any{"identity_links": map[string]any{"person": []string{"original-peer"}}},
	})
	snapshot := api.appliedConfig
	live.Gateway.Port = 9090
	*live.Sandbox.WorkspacePathGuard = false
	live.Sandbox.AllowedPaths[0] = "changed-path"
	live.Sandbox.ToolPolicies["bash"] = "deny"
	live.Session.IdentityLinks["person"][0] = "changed-peer"

	assert.Equal(t, 8080, snapshot.Gateway.Port, "scalar stays at its startup value")
	require.NotNil(t, snapshot.Sandbox.WorkspacePathGuard)
	assert.Equal(t, true, *snapshot.Sandbox.WorkspacePathGuard, "pointer target must not alias live configuration")
	assert.Equal(t, []string{originalPath}, snapshot.Sandbox.AllowedPaths, "slice storage must not alias live configuration")
	assert.Equal(t, "ask", snapshot.Sandbox.ToolPolicies["bash"], "map must not alias live configuration")
	assert.Equal(t, map[string][]string{"person": {"original-peer"}}, snapshot.Session.IdentityLinks,
		"nested slice storage in a map must remain independent")
}
