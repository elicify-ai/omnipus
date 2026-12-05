package gateway

// HC: /workspace/wt/a-1094-worker22-red/pkg/omnpkg/host.go.
// B4: /workspace/logs/1094/spec-b4-connectors.md.
// CA: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// Live request construction matches rest_packages_loop.go:84 at 694f73e99.
// CA 103:375-377 and 110:413-418: one real Host, api non-nil here, no boot substitute.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type b6LiveHostFixture struct {
	api  *restAPI
	host omnpkg.Host
	key  []byte
}

func newB6LiveHostFixture(t *testing.T) *b6LiveHostFixture {
	t.Helper()
	api := newTestRestAPIWithHome(t)
	cfg := api.agentLoop.GetConfig()
	cfg.Version = config.CurrentVersion
	cfg.Gateway.LogLevel = "warn"
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)                                        // HC:30-34: real live and durable config fixture.
	require.NoError(t, os.WriteFile(api.configPath(), raw, 0o600)) // HC:30-34: seed the one writer's actual file.
	key := bytes.Repeat([]byte{0x23}, 32)                          // Synthetic fixture key; never an operator key.
	api.credStore = credentials.NewStore(filepath.Join(api.homePath, "credentials.json"))
	require.NoError(t, api.credStore.UnlockWithKey(key))                                     // HC:37-41 / CA 103:377: real open store.
	require.NoError(t, api.credStore.Set("host_fixture_control", "synthetic-control-value")) // HC:37-41: nonempty readable control store.
	t.Cleanup(api.credStore.Close)
	return &b6LiveHostFixture{api: api, host: &packageHost{a: api, actor: "alice"}, key: key}
}

// HC:30-34,59-61: inspect the actual persisted artifact; read failure must stay fatal.
// Local to this file so BE1 does not need the separate DeleteWorkspace RED pack.
func b6HostRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "read fixture %s", path) // Same read/error assertion as the original b6Read helper; no changed oracle.
	return data
}

func b6LiveDiskConfig(t *testing.T, f *b6LiveHostFixture) *config.Config {
	t.Helper()
	raw, err := os.ReadFile(f.api.configPath())
	require.NoError(t, err) // HC:30-34: read back the real persisted writer result.
	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg)) // HC:30-34: invalid persisted JSON is not success.
	return &cfg
}

// Oracle HC:30-34,79-89; B4:178,263,265; CA 103:376,110:413.
// Config writer + UpdateConfig are one group: exercise the Host's real writer path, not a copied implementation.
func TestB6HostUpdateConfig(t *testing.T) {
	t.Run("writer_applies_fn_under_configMu", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		beforePort := f.api.agentLoop.GetConfig().Gateway.Port
		called, locked := false, false
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			called = true
			if f.api.configMu.TryLock() {
				f.api.configMu.Unlock()
			} else {
				locked = true
			}
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.NoError(t, err)                                                 // HC:30-34: successful mutation, not not_built.
		assert.True(t, called)                                                 // HC:30-34: the supplied mutation must actually execute.
		assert.True(t, locked)                                                 // HC:31: mutation occurs under the real configMu, not a fake lock.
		assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence)                // HC:32-33: known successful save.
		assert.Equal(t, "debug", b6LiveDiskConfig(t, f).Gateway.LogLevel)      // HC:30-34: exact persisted mutation.
		assert.Equal(t, "debug", f.api.agentLoop.GetConfig().Gateway.LogLevel) // HC:30-34: live config follows successful writer refresh.
		assert.Equal(t, beforePort, b6LiveDiskConfig(t, f).Gateway.Port)       // HC:30: apply fn, not unrelated field changes.
	})
	t.Run("refused_fn_leaves_config_unchanged", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		beforeDisk := b6HostRead(t, f.api.configPath())
		beforeLive, err := json.Marshal(f.api.agentLoop.GetConfig())
		require.NoError(t, err) // HC:30-34 / B4:178: capture unchanged-state control before refusal.
		refused := errors.New("synthetic mutation refusal")
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			cfg.Gateway.LogLevel = "debug"
			return refused
		})
		assert.ErrorIs(t, err, refused)                                // B4:178 / HC:30-34: closure refusal is surfaced, not swallowed or replaced by not_built.
		assert.Equal(t, omnpkg.PersistenceNone, wr.Persistence)        // HC:33 / B4:178: refusal writes nothing.
		assert.Equal(t, beforeDisk, b6HostRead(t, f.api.configPath())) // B4:178: exact file bytes unchanged.
		afterLive, marshalErr := json.Marshal(f.api.agentLoop.GetConfig())
		require.NoError(t, marshalErr)                          // HC:30-34 / B4:178: inspect the actual live state.
		assert.JSONEq(t, string(beforeLive), string(afterLive)) // B4:178: mutation returning an error must not leak into live config.
	})
	t.Run("saved_but_refresh_failed_reports_done", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		f.api.credStore.Close() // Real refresh fault: closed nonempty store; no mocked Host/writer.
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.Error(t, err)                                              // HC:32 / B4:265: refresh failure is surfaced; exact wrapping is unspecified.
		assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence)           // HC:32 / B4:265: refresh error does not erase durable-write evidence.
		assert.Equal(t, "debug", b6LiveDiskConfig(t, f).Gateway.LogLevel) // HC:32: independently confirm the save, not just error/no-error.
	})
}

// Oracle HC:59-61,73-82; CA 103:374,110:413; existing delete-editor contract
// skills_boot.go:207-230 and agentstore/skill_grants.go:48-53: drop only this grant from every stored agent.
func TestB6HostRemoveSkillGrants(t *testing.T) {
	f := newB6LiveHostFixture(t)
	const slug = "host-remove"
	originals := []config.AgentConfig{
		{ID: "host-grant-a", Name: "First control", Description: "Keep this description", Type: config.AgentTypeCustom,
			Skills: []string{slug, "host-keep-a"}, SkillGrants: map[string]string{slug: "synthetic-drop-a", "host-keep-a": "synthetic-keep-a"}},
		{ID: "host-grant-b", Name: "Second control", MaxToolIterations: 7, Type: config.AgentTypeCustom,
			Skills: []string{"host-keep-b", slug}, SkillGrants: map[string]string{slug: "synthetic-drop-b", "host-keep-b": "synthetic-keep-b"}},
		{ID: "host-grant-control", Name: "Untouched agent", Type: config.AgentTypeCustom,
			Skills: []string{"host-keep-c"}, SkillGrants: map[string]string{"host-keep-c": "synthetic-keep-c"}},
	}
	for _, original := range originals {
		seedListedAgent(t, f.api, original)
		stored, err := agentstore.New(f.api.homePath).Get(original.ID)
		require.NoError(t, err)             // HC:59-61: prove real durable records exist before invoking the Host.
		require.Equal(t, original, *stored) // HC:59-61: nonvacuous grants and unrelated-field controls.
	}
	controlPath := filepath.Join(f.api.homePath, "entities", "agents", "host-grant-control.json")
	controlBefore := b6HostRead(t, controlPath)
	wr, err := f.host.RemoveSkillGrants(slug)
	assert.NoError(t, err)                                  // HC:59-61: real existing delete editor must run, not not_built.
	assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence) // HC:60,73-82: changed grant records actually persisted.
	expected := []config.AgentConfig{
		{ID: "host-grant-a", Name: "First control", Description: "Keep this description", Type: config.AgentTypeCustom,
			Skills: []string{"host-keep-a"}, SkillGrants: map[string]string{"host-keep-a": "synthetic-keep-a"}},
		{ID: "host-grant-b", Name: "Second control", MaxToolIterations: 7, Type: config.AgentTypeCustom,
			Skills: []string{"host-keep-b"}, SkillGrants: map[string]string{"host-keep-b": "synthetic-keep-b"}},
		originals[2],
	}
	for _, want := range expected {
		stored, readErr := agentstore.New(f.api.homePath).Get(want.ID)
		require.NoError(t, readErr)                         // HC:59-61: reopen the real store, not a cached roster or fake Host.
		assert.Equal(t, want, *stored, "agent %s", want.ID) // HC:59-61 / existing editor: exact remainder, including binding generations and other fields.
	}
	assert.Equal(t, controlBefore, b6HostRead(t, controlPath)) // Existing editor: an agent without this key is not written.
}

// HC:35-36: real network-edge MCP server, real loop/manager/registry, real Host.
func newB6LiveMCPFixture(t *testing.T) (*b6LiveHostFixture, *tools.MCPRegistry) {
	t.Helper()
	connector := issue1296MCPServer(t) // Existing loopback fixture advertises read/write and a fixed synthetic reply.
	f := newB6LiveHostFixture(t)
	cfg := f.api.agentLoop.GetConfig()
	cfg.Tools.MCP.Enabled = true
	cfg.Tools.MCP.Discovery.Enabled = false
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"hostprobe": {Enabled: true, Type: "http", URL: connector.URL},
	}
	registry := tools.NewMCPRegistry()
	f.api.agentLoop.SetCentralMCPRegistries(registry, tools.NewBuiltinRegistry())
	return f, registry
}

// Oracle HC:35-36; B4:182,245-247 (apply config; an off entry disconnects and removes its tools).
func TestB6HostReconcileMCP(t *testing.T) {
	t.Run("connects_configured_server_and_its_tools_work", func(t *testing.T) {
		f, registry := newB6LiveMCPFixture(t)
		before, _, _ := f.api.agentLoop.MCPServerStatus("hostprobe")
		require.Equal(t, "disconnected", before) // HC:35-36: configured-but-not-running positive control.
		err := f.host.ReconcileMCP()
		assert.NoError(t, err) // HC:35-36: must apply to the real running manager, not not_built.
		status, count, message := f.api.agentLoop.MCPServerStatus("hostprobe")
		assert.Equal(t, "connected", status, "%s", message) // HC:35-36: observe live manager, not configured snapshot.
		assert.Equal(t, 2, count)                           // HC:35-36: loopback fixture has exactly read/write, no missing/duplicate registration.
		names := []string{}
		for _, tool := range registry.All() {
			names = append(names, tool.Name())
		}
		assert.ElementsMatch(t, []string{"mcp_hostprobe_read", "mcp_hostprobe_write"}, names) // HC:35-36: exact advertised set; documented lossless public prefix.
		tool, found := registry.Get("mcp_hostprobe_read")
		require.True(t, found) // HC:35-36: execution control must use the tool registered by the real reconciliation.
		result := tool.Execute(context.Background(), map[string]any{})
		require.NotNil(t, result)                                           // HC:35-36: real network tool call, not a forged connected flag.
		assert.False(t, result.IsError, "%s", result.ForLLM)                // HC:35-36: connected tool must be usable.
		assert.Contains(t, result.ForLLM, "mcp-assignment-network-control") // HC:35-36: exact synthetic network reply from the existing fixture.
	})
	t.Run("disabled_config_disconnects_previously_running_server", func(t *testing.T) {
		f, registry := newB6LiveMCPFixture(t)
		require.NoError(t, f.api.agentLoop.ReconcileMCP(context.Background())) // B4:245-246: establish a genuinely running server as the removal control.
		before, count, message := f.api.agentLoop.MCPServerStatus("hostprobe")
		require.Equal(t, "connected", before, "%s", message) // B4:245-246: otherwise disconnect would be vacuous.
		require.Equal(t, 2, count)                           // B4:246: both real advertised tools must exist before removal.
		cfg := f.api.agentLoop.GetConfig()
		disabled := cfg.Tools.MCP.Servers["hostprobe"]
		disabled.Enabled = false
		cfg.Tools.MCP.Servers["hostprobe"] = disabled
		assert.NoError(t, f.host.ReconcileMCP()) // HC:35-36 / B4:246: apply the now-disabled configuration.
		status, count, message := f.api.agentLoop.MCPServerStatus("hostprobe")
		assert.Equal(t, "disconnected", status, "%s", message) // B4:246: live connection gone, not merely configured off.
		assert.Equal(t, 0, count)                              // B4:246: no registered tool from the disconnected server.
		assert.Empty(t, registry.All())                        // B4:246: all of this isolated server's tools evicted.
	})
}

// Oracle HC:37-38; B4:106 (F15); CA 103:377: list stored names, never values; no ordering promise.
func TestB6HostCredentialNames(t *testing.T) {
	t.Run("returns_complete_name_set_without_values", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		for name, value := range map[string]string{"host_zulu": "synthetic-zulu-value", "host_alpha": "synthetic-alpha-value"} {
			require.NoError(t, f.api.credStore.Set(name, value)) // HC:37-38: real encrypted-store inputs, not fake Host answers.
		}
		names, err := f.host.CredentialNames()
		assert.NoError(t, err)                                                                      // HC:37-38: successful enumeration, not not_built.
		assert.ElementsMatch(t, []string{"host_fixture_control", "host_zulu", "host_alpha"}, names) // HC:37-38: exact complete names, order unspecified.
		raw, marshalErr := json.Marshal(names)
		require.NoError(t, marshalErr) // HC:37-38: inspect the actual returned carrier for value leakage.
		for _, value := range []string{"synthetic-control-value", "synthetic-zulu-value", "synthetic-alpha-value"} {
			assert.NotContains(t, string(raw), value) // HC:37: no synthetic credential value may appear in the result.
		}
	})
	t.Run("empty_store_has_no_names", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		require.NoError(t, f.api.credStore.Delete("host_fixture_control")) // HC:37-38: a real persisted empty store, not an absent fixture.
		names, err := f.host.CredentialNames()
		assert.NoError(t, err)                     // HC:37-38: an empty name set is still a successful list.
		assert.ElementsMatch(t, []string{}, names) // HC:37-38: exact empty set, without inventing nil-vs-empty wire shape.
	})
}

// Oracle HC:39-41,73-82; CA 103:377: remove exactly the requested existing names and report their durable write.
func TestB6HostDeleteCredentials(t *testing.T) {
	for _, row := range []struct {
		name      string
		remove    []string
		remaining []string
	}{
		{"subset_keeps_other_credentials", []string{"host_delete_a", "host_delete_b"}, []string{"host_fixture_control", "host_keep"}},
		{"all_existing_names_leaves_empty_store", []string{"host_delete_a", "host_delete_b", "host_fixture_control", "host_keep"}, []string{}},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newB6LiveHostFixture(t)
			values := map[string]string{
				"host_fixture_control": "synthetic-control-value", "host_delete_a": "synthetic-delete-a-value",
				"host_delete_b": "synthetic-delete-b-value", "host_keep": "synthetic-keep-value",
			}
			for name, value := range values {
				require.NoError(t, f.api.credStore.Set(name, value)) // HC:39-41: seed real existing credentials, never a fake store.
			}
			before, err := f.api.credStore.List()
			require.NoError(t, err)                                                                                           // HC:39-41: real nonempty deletion control.
			require.ElementsMatch(t, []string{"host_fixture_control", "host_delete_a", "host_delete_b", "host_keep"}, before) // HC:39-41: prove every requested key existed before deletion.
			wr, err := f.host.DeleteCredentials(row.remove)
			assert.NoError(t, err)                                  // HC:39-41: selected existing names are removable, not not_built.
			assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence) // HC:39-41,73-82: known durable credential-store write.
			reopened := credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
			require.NoError(t, reopened.UnlockWithKey(f.key)) // HC:39-41: independently reopen the actual encrypted file with its synthetic key.
			t.Cleanup(reopened.Close)
			after, err := reopened.List()
			require.NoError(t, err)                       // HC:39-41: actual persisted membership, not the Host's result alone.
			assert.ElementsMatch(t, row.remaining, after) // HC:39-41: exact requested removal, no collateral deletions.
			for _, name := range row.remaining {
				value, readErr := reopened.Get(name)
				require.NoError(t, readErr)                                                    // HC:39-41: retained credentials must still decrypt after reopening.
				assert.Equal(t, values[name], value, "retained synthetic credential %s", name) // HC:39-41: untouched values, not just untouched names.
			}
		})
	}
}
