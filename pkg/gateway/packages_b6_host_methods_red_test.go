package gateway

// HC: /workspace/wt/a-1094-worker22-red/pkg/omnpkg/host.go.
// B4: /workspace/logs/1094/spec-b4-connectors.md.
// CA: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// Live request construction uses restAPI.newPackageHost, as the real request path does.
// CA 103:375-377 and 110:413-418: one real Host, api non-nil here, no boot substitute.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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
	return &b6LiveHostFixture{api: api, host: api.newPackageHost("alice", nil), key: key}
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
	beforeRemoval := time.Now().UTC()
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
		if want.ID != originals[2].ID {
			require.NotNil(t, stored.UpdatedAt, "CA232: changed agent %s must have updated_at", want.ID)
			assert.False(t, stored.UpdatedAt.Before(beforeRemoval), "CA232: agent %s updated_at must not predate grant removal", want.ID)
			want.UpdatedAt = stored.UpdatedAt
		}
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
		registered := registry.All()
		names := make([]string, 0, len(registered))
		for _, tool := range registered {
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

// Oracle HC:42-47; B4:193,264,585-605; CA 106:395-398: query reference names,
// including non-MCP consumers, never stored membership or resolved values.
func TestB6HostCredentialInUse(t *testing.T) {
	const ref = "host_reference_name"
	for _, row := range []struct {
		name   string
		oracle string
		set    func(*config.Config)
		stored bool
		want   bool
	}{
		{"provider", "B4:264 / CA 106:396 provider refs", func(cfg *config.Config) {
			cfg.Providers = []*config.ModelConfig{{Provider: "host-provider", Model: "host-model", APIKeyRef: ref}}
		}, false, true},
		{"channel", "B4:597-600 / CA 106:396 channel refs", func(cfg *config.Config) {
			cfg.Channels = map[string]config.ChannelInstanceConfig{"host-channel": {Type: "telegram", Enabled: true, TokenRef: ref}}
		}, false, true},
		{"mailbox", "B4:597-600 / CA 106:396 mailbox refs", func(cfg *config.Config) {
			cfg.Mailboxes = config.MailboxesConfig{"host-agent": {"host-workspace": {Enabled: true, WorkspaceID: "host-workspace", PasswordRef: ref}}}
		}, false, true},
		{"voice_elevenlabs", "B4:602-605 / CA 106:398 voice via nonChannelRefsFor", func(cfg *config.Config) {
			cfg.Voice.ElevenLabsAPIKeyRef = ref
		}, false, true},
		{"voice_groq", "B4:602-605 / CA 106:398 voice via nonChannelRefsFor", func(cfg *config.Config) {
			cfg.Voice.GroqAPIKeyRef = ref
		}, false, true},
		{"web_search", "B4:602-605 / CA 106:398 web search via nonChannelRefsFor", func(cfg *config.Config) {
			cfg.Tools.Web.Brave.Enabled = true
			cfg.Tools.Web.Brave.APIKeyRef = ref
		}, false, true},
		{"marketplace_auth_token", "B4:602-605 / CA 106:396 nonChannelRefsFor", func(cfg *config.Config) {
			cfg.Tools.Skills.Marketplaces = []config.MarketplaceConfig{{Name: "host-market", Type: config.MarketplaceTypeClawHub, Enabled: true, AuthTokenRef: ref}}
		}, false, true},
		{"marketplace_token", "B4:602-605 / CA 106:396 nonChannelRefsFor", func(cfg *config.Config) {
			cfg.Tools.Skills.Marketplaces = []config.MarketplaceConfig{{Name: "host-market", Type: config.MarketplaceTypeGitHub, Enabled: true, TokenRef: ref}}
		}, false, true},
		{"mcp_env_ref", "CA 106:396 every MCP EnvRefs value", func(cfg *config.Config) {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"host-server": {Enabled: true, Type: "stdio", EnvRefs: map[string]string{"TOKEN": ref}}}
		}, false, true},
		{"mcp_header_ref", "CA 106:396 every MCP HeaderRefs value", func(cfg *config.Config) {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"host-server": {Enabled: true, Type: "http", HeaderRefs: map[string]string{"Authorization": ref}}}
		}, false, true},
		{"trimmed_reference_name", "CA 106:396 trimmed names", func(cfg *config.Config) {
			cfg.Voice.GroqAPIKeyRef = "  " + ref + "  "
		}, false, true},
		{"unreferenced_and_not_stored", "HC:42-47 / B4:264 exact false control", func(*config.Config) {}, false, false},
		{"stored_but_unreferenced", "HC:42-47 / B4:264 references, not store membership", func(*config.Config) {}, true, false},
		{"literal_env_value_is_not_a_reference", "CA 106:397 literal Env values excluded", func(cfg *config.Config) {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"host-server": {Type: "stdio", Env: map[string]string{"TOKEN": ref}}}
		}, false, false},
		{"literal_header_value_is_not_a_reference", "CA 106:397 literal Headers values excluded", func(cfg *config.Config) {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"host-server": {Type: "http", Headers: map[string]string{"Authorization": ref}}}
		}, false, false},
		{"other_reference_name_is_not_a_match", "HC:42-47 name equality, not prefix matching", func(cfg *config.Config) {
			cfg.Voice.GroqAPIKeyRef = ref + "_other"
		}, false, false},
		{"env_variable_name_is_not_the_ref_value", "CA 106:396 EnvRefs values, not keys", func(cfg *config.Config) {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"host-server": {Type: "stdio", EnvRefs: map[string]string{ref: "other-reference"}}}
		}, false, false},
		{"header_name_is_not_the_ref_value", "CA 106:396 HeaderRefs values, not keys", func(cfg *config.Config) {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"host-server": {Type: "http", HeaderRefs: map[string]string{ref: "other-reference"}}}
		}, false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newB6LiveHostFixture(t)
			row.set(f.api.agentLoop.GetConfig())
			storedNames := []string{"host_fixture_control"}
			if row.stored {
				require.NoError(t, f.api.credStore.Set(ref, "synthetic-unreferenced-value")) // HC:42-47: a stored-only name must still answer false.
				storedNames = append(storedNames, ref)
			}
			before, err := f.api.credStore.List()
			require.NoError(t, err)                       // HC:44-45: inspect names only to prove the no-value fixture.
			require.ElementsMatch(t, storedNames, before) // HC:44-45: true rows reference a name with no stored value; stored-only row is a separate false control.
			f.api.credStore.Close()
			_, lockedErr := f.api.credStore.Get(ref)
			require.ErrorIs(t, lockedErr, credentials.ErrStoreLocked) // HC:44-45: demonstrate that resolving any value is impossible in this real store.
			used, err := f.host.CredentialInUse(ref)
			assert.NoError(t, err, "oracle %s", row.oracle)          // HC:42-47: reference-only query succeeds without decrypting a value.
			assert.Equal(t, row.want, used, "oracle %s", row.oracle) // HC:42-47 / row oracle: exact referenced/unreferenced result, not a no-error-only check.
		})
	}
}

// Oracle CA ruling 113 point 2: one callback per reached mutation; no Host retry.
// A read/parse failure calls it zero times and reports none with that error.
func TestB6HostUpdateConfigRuling113(t *testing.T) {
	t.Run("successful_write_calls_once", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		calls := 0
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			calls++
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.NoError(t, err)                                            // CA 113 point 2 / HC UpdateConfig: successful real mutation.
		assert.Equal(t, 1, calls)                                         // CA 113 point 2: exactly once, not zero or a retry.
		assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence)           // HC UpdateConfig: the requested write persisted.
		assert.Equal(t, "debug", b6LiveDiskConfig(t, f).Gateway.LogLevel) // HC UpdateConfig: actual durable effect.
	})
	t.Run("refused_callback_calls_once", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		before := b6HostRead(t, f.api.configPath())
		calls := 0
		refused := errors.New("synthetic ruling113 refusal")
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			calls++
			cfg.Gateway.LogLevel = "debug"
			return refused
		})
		assert.ErrorIs(t, err, refused)                            // CA 113 point 2 / HC UpdateConfig: return the callback refusal.
		assert.Equal(t, 1, calls)                                  // CA 113 point 2: a refused mutation is not retried.
		assert.Equal(t, omnpkg.PersistenceNone, wr.Persistence)    // HC UpdateConfig: refusal saves nothing.
		assert.Equal(t, before, b6HostRead(t, f.api.configPath())) // HC UpdateConfig: exact no-write control.
	})
	t.Run("refresh_failure_does_not_retry", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		f.api.credStore.Close() // Real refresh fault, as in the existing save-then-refresh row.
		calls := 0
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			calls++
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.Error(t, err)                                              // HC UpdateConfig: the refresh fault is surfaced; exact wrapping remains unruled.
		assert.Equal(t, 1, calls)                                         // CA 113 point 2: a refresh error never retries the callback.
		assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence)           // HC UpdateConfig / B4 R8: the save still happened.
		assert.Equal(t, "debug", b6LiveDiskConfig(t, f).Gateway.LogLevel) // HC UpdateConfig: inspect actual saved bytes.
	})
	t.Run("unreadable_config_never_calls_callback", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		f.api.homePath = t.TempDir() // Real absent config file in a fresh home; no deletion or permission assumptions.
		_, readErr := os.ReadFile(f.api.configPath())
		require.ErrorIs(t, readErr, os.ErrNotExist) // CA 113 point 2: prove the real read fault before invoking Host.
		beforeLive, err := json.Marshal(f.api.agentLoop.GetConfig())
		require.NoError(t, err) // CA 113 point 2: capture the live-state no-mutation control.
		calls := 0
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			calls++
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.Equal(t, 0, calls)                               // CA 113 point 2: no callback when config cannot be read.
		assert.Equal(t, omnpkg.PersistenceNone, wr.Persistence) // CA 113 point 2: no write occurred.
		assert.ErrorIs(t, err, os.ErrNotExist)                  // CA 113 point 2: the read error, not not_built, reaches the caller.
		var pathErr *os.PathError
		if assert.ErrorAs(t, err, &pathErr) { // CA 113 point 2: preserve the concrete read failure.
			assert.Equal(t, f.api.configPath(), pathErr.Path) // CA 113 point 2: fault belongs to this config file.
		}
		afterLive, marshalErr := json.Marshal(f.api.agentLoop.GetConfig())
		require.NoError(t, marshalErr)                          // CA 113 point 2: inspect actual live config after refusal.
		assert.JSONEq(t, string(beforeLive), string(afterLive)) // CA 113 point 2: live state stays unchanged.
		_, afterErr := os.Stat(f.api.configPath())
		assert.ErrorIs(t, afterErr, os.ErrNotExist) // CA 113 point 2: Host did not replace the missing input with a write.
	})
	t.Run("malformed_config_never_calls_callback", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		malformed := []byte("{")
		require.False(t, json.Valid(malformed))                                // CA 113 point 2: known malformed input, not a valid JSON fixture.
		require.NoError(t, os.WriteFile(f.api.configPath(), malformed, 0o600)) // CA 113 point 2: real parse fault at the filesystem edge.
		beforeLive, err := json.Marshal(f.api.agentLoop.GetConfig())
		require.NoError(t, err) // CA 113 point 2: capture the unchanged live-state control.
		calls := 0
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			calls++
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.Equal(t, 0, calls)                               // CA 113 point 2: no callback when config cannot be parsed.
		assert.Equal(t, omnpkg.PersistenceNone, wr.Persistence) // CA 113 point 2: no write occurred.
		var syntaxErr *json.SyntaxError
		assert.ErrorAs(t, err, &syntaxErr)                            // CA 113 point 2: the parse failure, not not_built, reaches the caller.
		assert.Equal(t, malformed, b6HostRead(t, f.api.configPath())) // CA 113 point 2: exact input bytes remain untouched.
		afterLive, marshalErr := json.Marshal(f.api.agentLoop.GetConfig())
		require.NoError(t, marshalErr)                          // CA 113 point 2: inspect actual live config after parse refusal.
		assert.JSONEq(t, string(beforeLive), string(afterLive)) // CA 113 point 2: no mutation escaped to live config.
	})
}

// Oracle CA ruling 113 point 4: inspect actual persisted absence and retained values.
// This helper reopens the encrypted file; it does not substitute for Host or Store.
func b6Ruling113CredentialRemainder(t *testing.T, f *b6LiveHostFixture, names []string, values map[string]string) {
	t.Helper()
	reopened := credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
	require.NoError(t, reopened.UnlockWithKey(f.key)) // CA 113 point 4: actual on-disk result, using only the synthetic key.
	t.Cleanup(reopened.Close)
	actual, err := reopened.List()
	require.NoError(t, err)                // CA 113 point 4: a persisted membership read must succeed.
	assert.ElementsMatch(t, names, actual) // CA 113 point 4: exact requested absence, no unrelated removal.
	for _, name := range names {
		value, readErr := reopened.Get(name)
		require.NoError(t, readErr)                                                    // CA 113 point 4 / HC DeleteCredentials: unaffected values remain readable.
		assert.Equal(t, values[name], value, "retained synthetic credential %s", name) // CA 113 point 4: preserve untouched values, not just names.
	}
}

// Oracle CA ruling 113 point 4, including the 09:27Z correction: a nonempty
// request is done whenever every named credential is absent, even on a repeat.
func TestB6HostDeleteCredentialsRuling113(t *testing.T) {
	for _, row := range []struct {
		name      string
		remove    []string
		remaining []string
		repeat    bool
	}{
		{"missing_only_is_done", []string{"host_rule_missing"}, []string{"host_fixture_control", "host_rule_delete"}, false},
		{"existing_and_missing_are_done", []string{"host_rule_missing", "host_rule_delete"}, []string{"host_fixture_control"}, false},
		{"duplicate_name_removed_once", []string{"host_rule_delete", "host_rule_delete", "host_rule_delete"}, []string{"host_fixture_control"}, false},
		{"repeated_removal_is_done", []string{"host_rule_delete"}, []string{"host_fixture_control"}, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newB6LiveHostFixture(t)
			values := map[string]string{"host_fixture_control": "synthetic-control-value", "host_rule_delete": "synthetic-ruling113-delete"}
			require.NoError(t, f.api.credStore.Set("host_rule_delete", values["host_rule_delete"])) // CA 113 point 4: genuine existing-key control.
			before, err := f.api.credStore.List()
			require.NoError(t, err)                                                                // CA 113 point 4: prove the real store is readable before the Host call.
			require.ElementsMatch(t, []string{"host_fixture_control", "host_rule_delete"}, before) // CA 113 point 4: exact existing and missing input classes.
			_, missingErr := f.api.credStore.Get("host_rule_missing")
			var missing *credentials.NotFoundError
			require.ErrorAs(t, missingErr, &missing)            // CA 113 point 4: the named missing credential is truly absent, not a locked-store fault.
			require.Equal(t, "host_rule_missing", missing.Name) // CA 113 point 4: exact missing-name positive control.
			wr, err := f.host.DeleteCredentials(row.remove)
			assert.NoError(t, err)                                  // CA 113 point 4: absent and repeated names never cause a removal error.
			assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence) // CA 113 point 4 correction: every nonempty satisfied absence request is done.
			b6Ruling113CredentialRemainder(t, f, row.remaining, values)
			if row.repeat {
				again, repeatErr := f.host.DeleteCredentials(row.remove)
				assert.NoError(t, repeatErr)                               // CA 113 point 4: idempotent retry after actual first removal.
				assert.Equal(t, omnpkg.PersistenceDone, again.Persistence) // CA 113 point 4 correction: removing no further entry still answers done.
				b6Ruling113CredentialRemainder(t, f, row.remaining, values)
			}
		})
	}
	for _, row := range []struct {
		name  string
		names []string
	}{
		{"nil_list_writes_nothing", nil},
		{"empty_list_writes_nothing", []string{}},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newB6LiveHostFixture(t)
			path := filepath.Join(f.api.homePath, "credentials.json")
			beforeSeed, err := os.Stat(path)
			require.NoError(t, err)                                                                        // CA 113 point 4: actual credential-file identity before a real control write.
			require.NoError(t, f.api.credStore.Set("host_empty_write_control", "synthetic-empty-control")) // CA 113 point 4: instrument-positive real atomic store write.
			before, err := os.Stat(path)
			require.NoError(t, err)                           // CA 113 point 4: record file identity after the control write.
			require.False(t, os.SameFile(beforeSeed, before)) // CA 113 point 4 instrument: this observation can detect a real atomic rewrite.
			beforeBytes := b6HostRead(t, path)
			wr, err := f.host.DeleteCredentials(row.names)
			assert.NoError(t, err)                                  // CA 113 point 4: empty input is a successful no-op.
			assert.Equal(t, omnpkg.PersistenceNone, wr.Persistence) // CA 113 point 4: only the empty list answers none.
			assert.Equal(t, beforeBytes, b6HostRead(t, path))       // CA 113 point 4: exact stored content remains unchanged.
			after, statErr := os.Stat(path)
			require.NoError(t, statErr)                        // CA 113 point 4: the real backing file still exists.
			assert.True(t, os.SameFile(before, after))         // CA 113 point 4: no atomic replacement, unlike the proven control write.
			assert.Equal(t, before.ModTime(), after.ModTime()) // CA 113 point 4: no timestamp-visible in-place write either.
			b6Ruling113CredentialRemainder(t, f, []string{"host_fixture_control", "host_empty_write_control"}, map[string]string{
				"host_fixture_control": "synthetic-control-value", "host_empty_write_control": "synthetic-empty-control",
			})
		})
	}
	t.Run("program_owned_name_keeps_existing_error", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		const reference = "program.host_ruling113"
		const value = "synthetic-program-ruling113-value"
		generation, err := f.api.credStore.CommitProgramCredential(reference, value, nil)
		require.NoError(t, err) // CA 113 point 4 / current program-scoped API: genuine program-owned entry, never fake metadata.
		originalValue, originalGeneration, readErr := credentials.ReadProgramCredential(f.api.credStore, reference)
		require.NoError(t, readErr)                      // CA 113 point 4: program-scoped read proves the real ownership/binding fixture.
		require.Equal(t, value, originalValue)           // CA 113 point 4: synthetic value exists before refusal.
		require.Equal(t, generation, originalGeneration) // CA 113 point 4: capture the published generation.
		controlErr := f.api.credStore.Delete(reference)
		require.ErrorIs(t, controlErr, credentials.ErrProgramOwned) // CA 113 point 4: ordinary Delete still refuses this actual owned entry.
		var controlOwned *credentials.ProgramOwnedError
		require.ErrorAs(t, controlErr, &controlOwned)       // CA 113 point 4: current concrete refusal is the independently read code-path contract.
		require.Equal(t, reference, controlOwned.Reference) // CA 113 point 4: current error names the protected reference.
		before := b6HostRead(t, filepath.Join(f.api.homePath, "credentials.json"))
		wr, err := f.host.DeleteCredentials([]string{reference})
		assert.ErrorIs(t, err, credentials.ErrProgramOwned) // CA 113 point 4: Host must preserve today's guarded refusal, not not_built.
		var owned *credentials.ProgramOwnedError
		if assert.ErrorAs(t, err, &owned) { // CA 113 point 4: retain the existing typed error, with wrapping allowed.
			assert.Equal(t, reference, owned.Reference)                                                               // CA 113 point 4: the returned error names this entry.
			assert.Equal(t, "credentials: \"program.host_ruling113\" is owned by a connected program", owned.Error()) // CA 113 point 4 / ProgramOwnedError.Error: unchanged precise refusal.
		}
		assert.Equal(t, omnpkg.PersistenceNone, wr.Persistence)                                   // HC DeleteCredentials: the refused single-name operation persisted no deletion.
		assert.Equal(t, before, b6HostRead(t, filepath.Join(f.api.homePath, "credentials.json"))) // CA 113 point 4: program-owned entry is not changed by ordinary removal.
		reopened := credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
		require.NoError(t, reopened.UnlockWithKey(f.key)) // CA 113 point 4: independently inspect the actual retained file.
		t.Cleanup(reopened.Close)
		afterValue, afterGeneration, afterErr := credentials.ReadProgramCredential(reopened, reference)
		require.NoError(t, afterErr)                 // CA 113 point 4: program-owned token and binding remain valid.
		assert.Equal(t, value, afterValue)           // CA 113 point 4: no collateral value mutation.
		assert.Equal(t, generation, afterGeneration) // CA 113 point 4: ordinary deletion cannot advance the protected generation.
	})
}

// oracle: BE1 doc comment, accepted by lead 5 Dec.
// packageHost.UpdateConfig promises that only fn's changed keys are patched;
// every other key, including stored secrets, stays byte for byte. This is the
// developer's own doc comment, accepted by the lead; the CA can overrule it.
func TestB6HostUpdateConfigS2APreservation(t *testing.T) {
	t.Run("unrelated_change_preserves_stored_secret_and_extra_keys", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		const secret = "https://synthetic.invalid/host-s2a-stored-webhook"
		const extra = "synthetic-host-s2a-extra-value"
		// CA178 D3 / Q39 A, C-2: settle the one writer's self-heal before
		// freezing this fixture. The oracle below still permits only log_level
		// to change, not another heal or typed serialization of the controls.
		_, err := config.UpdateConfigFile(f.api.configPath(), nil)
		require.NoError(t, err, "G1 fixture: settle the one writer's canonical healed layout")
		var raw map[string]any
		require.NoError(t, json.Unmarshal(b6HostRead(t, f.api.configPath()), &raw), "G1 fixture: decode actual config")
		gateway, ok := raw["gateway"].(map[string]any)
		require.True(t, ok, "G1 fixture: actual gateway object must exist")
		gateway["host_s2a_extra"] = extra
		raw["host_s2a_extra"] = map[string]any{"retained": extra, "zero": 0, "disabled": false}
		raw["channels"] = map[string]any{
			"google-chat.host-s2a": map[string]any{
				"type": "google-chat", "enabled": false, "webhook_url": secret, "host_s2a_extra": extra,
			},
		}
		before, err := json.MarshalIndent(raw, "", "  ")
		require.NoError(t, err, "G1 fixture: use the one writer's existing canonical layout")
		require.NoError(t, os.WriteFile(f.api.configPath(), before, 0o600), "G1 fixture: persist synthetic secret and extra keys")
		require.Equal(t, before, b6HostRead(t, f.api.configPath()), "G1 fixture: controls are genuinely on disk")

		var typed config.Config
		require.NoError(t, json.Unmarshal(before, &typed), "G1 instrument: fixture must also decode as real config")
		channel := typed.Channels["google-chat.host-s2a"]
		require.Equal(t, secret, channel.WebhookURL.String(), "G1 instrument: stored value inhabits the real SecureString field")
		roundTrip, err := json.Marshal(&typed)
		require.NoError(t, err, "G1 instrument: separate typed round trip must be observable")
		require.NotContains(t, string(roundTrip), secret, "G1 instrument: whole typed serialization would destroy the stored secret")
		require.NotContains(t, string(roundTrip), extra, "G1 instrument: whole typed serialization would lose unknown controls")

		// Oracle G1: only this requested leaf may differ. Canonical fixture
		// formatting avoids inventing preservation of arbitrary whitespace.
		oldToken := []byte(`"log_level": "warn"`)
		newToken := []byte(`"log_level": "debug"`)
		require.Equal(t, 1, bytes.Count(before, oldToken), "G1 fixture: exactly one requested leaf, no ambiguous replacement")
		want := bytes.Replace(before, oldToken, newToken, 1)
		calls := 0
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			calls++
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.NoError(t, err, "G1 / Host.UpdateConfig: unrelated valid mutation succeeds")
		assert.Equal(t, 1, calls, "CA113 point 2: one callback, never a retry")
		assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence, "Host.UpdateConfig: requested save happened")
		assert.Equal(t, want, b6HostRead(t, f.api.configPath()), "oracle: BE1 doc comment, accepted by lead 5 Dec: only log_level changes; stored secret and every extra key retain their exact bytes")
	})
}

// oracle: Host.UpdateConfig and Persistence doc comments (I29, B4 R8):
// done means the write is on disk; a failed write cannot report done.
// CA113 point 2 supplies callback count only. None versus unknown for this
// filesystem fault remains OPEN; this row deliberately does not choose one.
func TestB6HostUpdateConfigS2AWriteFailure(t *testing.T) {
	t.Run("failed_atomic_write_never_reports_done", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		path := f.api.configPath()
		before := b6HostRead(t, path)
		preserved := filepath.Join(f.api.homePath, "host-s2a-preserved-config.json")
		marker := filepath.Join(path, "host-s2a-blocker")
		probe := filepath.Join(f.api.homePath, "host-s2a-rename-control")
		markerBytes := []byte("synthetic-host-s2a-nonempty-directory")
		probeBytes := []byte("synthetic-host-s2a-rename-probe")
		_, statErr := os.Stat(preserved)
		require.ErrorIs(t, statErr, os.ErrNotExist, "G2 fixture: preserve to a previously absent path, never overwrite")
		calls := 0
		faultReady := false
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			calls++
			cfg.Gateway.LogLevel = "debug"
			// Read and parse already succeeded. Preserve the original file,
			// then obstruct only the final file-replacement boundary. No chmod
			// assumption (the runner may be root), deletion or production seam.
			require.NoError(t, os.Rename(path, preserved), "G2 fixture: keep the original config bytes")
			require.NoError(t, os.Mkdir(path, 0o700), "G2 fixture: obstruct the destination with a real directory")
			require.NoError(t, os.WriteFile(marker, markerBytes, 0o600), "G2 fixture: destination directory must be nonempty")
			require.NoError(t, os.WriteFile(probe, probeBytes, 0o600), "G2 instrument: real regular-file replacement control")
			controlErr := os.Rename(probe, path)
			var controlLink *os.LinkError
			require.ErrorAs(t, controlErr, &controlLink, "G2 instrument: this filesystem must actually refuse file-over-directory rename")
			require.Equal(t, "rename", controlLink.Op, "G2 instrument: control fault is at replacement, not setup")
			require.Equal(t, path, controlLink.New, "G2 instrument: control faults at the same destination")
			faultReady = true
			return nil
		})
		require.Equal(t, 1, calls, "CA113 point 2: read and parse reached one mutation callback")
		require.True(t, faultReady, "G2 instrument: callback completed successfully with the write obstruction armed")
		require.Error(t, err, "Host.UpdateConfig: actual failed write must return an error")
		var writeLink *os.LinkError
		if assert.ErrorAs(t, err, &writeLink, "G2 instrument: returned fault must be the real writer's rename failure") {
			assert.Equal(t, "rename", writeLink.Op, "G2 instrument: failed write, not failed read or parse")
			assert.Equal(t, path, writeLink.New, "G2 instrument: writer fault belongs to this config destination")
			assert.NotEqual(t, probe, writeLink.Old, "G2 instrument: Host did not merely return the separate control error")
		}
		assert.NotEqual(t, omnpkg.PersistenceDone, wr.Persistence, "oracle: Host.UpdateConfig / Persistence: failed save is never done; none versus unknown is OPEN")
		assert.Equal(t, before, b6HostRead(t, preserved), "G2 instrument: original file bytes were preserved, not deleted")
		assert.Equal(t, markerBytes, b6HostRead(t, marker), "G2 instrument: failed write did not replace the nonempty directory")
		assert.Equal(t, probeBytes, b6HostRead(t, probe), "G2 instrument: failed positive control kept its source file")
	})
}
