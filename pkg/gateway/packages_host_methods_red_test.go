package gateway

// #1094 worker21: direct behavior rows for the six Host methods.
// Traces to: /workspace/logs/1094/spec-base.md lines 358, 836, 1398–1401;
// /workspace/logs/1094/spec-b4-connectors.md lines 263–264;
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md
// ruling 103 points 1–6 (lines 373–378).

import (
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
	"github.com/stretchr/testify/require"
)

// Obtain the Host through a production constructor path. This deliberately
// does not pin packageHost's obsolete *restAPI field or invent deps fields.
func worker21RequestHost(t *testing.T, api *restAPI) *packageHost {
	t.Helper()
	k, err := api.planKindsWith(context.Background(), "worker21", omnpkg.RunOpPreview,
		"new", "", nil, &omnpkg.Manifest{}, nil, true)
	// Traces to: CA103 point 3, line 375: the request path builds one Host.
	require.NoError(t, err)
	// Traces to: CA103 point 3, line 375: the constructor produces the real Host.
	require.NotNil(t, k.host)
	return k.host
}

func worker21HostFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	// Traces to: /workspace/logs/1094/spec-base.md line 358: verify persisted evidence.
	require.NoError(t, err)
	return raw
}

func worker21HostDiskConfig(t *testing.T, api *restAPI) config.Config {
	t.Helper()
	var cfg config.Config
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 263: real config.json content.
	require.NoError(t, json.Unmarshal(worker21HostFile(t, api.configPath()), &cfg))
	return cfg
}

func worker21HostStore(t *testing.T, home string) (*credentials.Store, []byte) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	// Traces to: CA103 point 5, line 377: the boot credential store is open.
	require.NoError(t, store.UnlockWithKey(key))
	t.Cleanup(store.Close)
	return store, key
}

// Traces to: /workspace/logs/1094/spec-base.md lines 358 and 1401;
// /workspace/logs/1094/spec-b4-connectors.md line 263; CA103 point 4.
// Given the real request Host, When two different changes are made, Then
// each is persisted and refreshed with the write's own revision, not a constant.
func Test1094Host_UpdateConfigPersistsDifferentChanges(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	h := worker21RequestHost(t, api)
	var previousRevision string
	for _, level := range []string{"info", "error"} {
		t.Run(level, func(t *testing.T) {
			called := 0
			out, err := h.UpdateConfig(func(cfg *config.Config) error {
				called++
				cfg.Gateway.LogLevel = level
				return nil
			})
			// Traces to: base line 1401: a successful write reports done.
			require.NoError(t, err)
			// Traces to: B4 line 263: apply the supplied change, not a canned response.
			require.Equal(t, 1, called)
			// Traces to: base line 1401: outcome is typed PersistenceDone.
			require.Equal(t, omnpkg.PersistenceDone, out.Persistence)
			// Traces to: base line 358: the revision comes from the write.
			require.NotEmpty(t, out.Revision)
			// Traces to: base line 358: distinct persisted content has distinct write evidence.
			require.NotEqual(t, previousRevision, out.Revision)
			previousRevision = out.Revision
			// Traces to: B4 line 263: read back the actual saved config.
			require.Equal(t, level, worker21HostDiskConfig(t, api).Gateway.LogLevel)
			// Traces to: B4 line 263: the in-memory config receives the same change.
			require.Equal(t, level, h.RunningConfig().Gateway.LogLevel)
		})
	}
}

// Traces to: /workspace/logs/1094/spec-base.md lines 358 and 1401;
// CA103 point 4 (line 376): nothing written is PersistenceNone.
func Test1094Host_UpdateConfigRefusalDoesNotPersist(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	h := worker21RequestHost(t, api)
	before := worker21HostFile(t, api.configPath())
	beforeLevel := h.RunningConfig().Gateway.LogLevel
	refused := errors.New("worker21 mutation refused")
	out, err := h.UpdateConfig(func(cfg *config.Config) error {
		cfg.Gateway.LogLevel = "must-not-save"
		return refused
	})
	// Traces to: base line 1401: the actual refusal must not be hidden by not_built/generic error.
	require.ErrorIs(t, err, refused)
	// Traces to: base line 1401: refused mutation left the file as it was.
	require.Equal(t, omnpkg.PersistenceNone, out.Persistence)
	// Traces to: base line 358: no produced revision when no write occurred.
	require.Empty(t, out.Revision)
	// Traces to: base line 1401: compare full bytes, not just a success flag.
	require.Equal(t, before, worker21HostFile(t, api.configPath()))
	// Traces to: B4 line 263: refused config changes must not reach live consumers.
	require.Equal(t, beforeLevel, h.RunningConfig().Gateway.LogLevel)
}

// Traces to: /workspace/logs/1094/spec-base.md lines 358 and 1401;
// CA103 point 4: a failed refresh after save remains PersistenceDone.
func Test1094Host_UpdateConfigSavedButRefreshFailedIsDone(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	api.credStore = credentials.NewStore(filepath.Join(api.homePath, "credentials.json"))
	h := worker21RequestHost(t, api)
	beforeLevel := h.RunningConfig().Gateway.LogLevel
	out, err := h.UpdateConfig(func(cfg *config.Config) error {
		cfg.Gateway.LogLevel = "error"
		return nil
	})
	// Traces to: base line 1401: preserve the refresh error; here the real refresh sees a locked vault.
	require.ErrorIs(t, err, credentials.ErrStoreLocked)
	// Traces to: base line 1401: the file was saved even though refresh failed.
	require.Equal(t, omnpkg.PersistenceDone, out.Persistence)
	// Traces to: base line 358: the successful save supplies write evidence.
	require.NotEmpty(t, out.Revision)
	// Traces to: base line 1401: the real saved bytes hold the requested change.
	require.Equal(t, "error", worker21HostDiskConfig(t, api).Gateway.LogLevel)
	// Traces to: base line 1401: failed refresh is not reported as applied live.
	require.Equal(t, beforeLevel, h.RunningConfig().Gateway.LogLevel)
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 263;
// CA103 point 4 (line 376): before the loop exists, reconciliation is a no-op.
func Test1094Host_ReconcileMCPNilLoopIsNoop(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	before := []byte(`{"tools":{"mcp":{"enabled":true,"servers":{"fixture":{"enabled":false,"command":"must-not-start"}}}}}`)
	// Traces to: B4 line 263: baseline for checking that the boot no-op does no work.
	require.NoError(t, os.WriteFile(path, before, 0o600))
	h := worker21RequestHost(t, &restAPI{homePath: home})
	// Traces to: CA103 point 4: nil-loop ReconcileMCP succeeds, not not_built/needs-live.
	require.NoError(t, h.ReconcileMCP())
	// Traces to: CA103 point 4: no-op must not rewrite persisted server state.
	require.Equal(t, before, worker21HostFile(t, path))
}

// Traces to: /workspace/logs/1094/spec-base.md line 836;
// CA103 point 5 (line 377): stored names can be read before any loop exists.
func Test1094Host_CredentialNamesAtBootNamesOnly(t *testing.T) {
	home := t.TempDir()
	store, _ := worker21HostStore(t, home)
	api := &restAPI{homePath: home, credStore: store}
	h := worker21RequestHost(t, api)
	for i, pairs := range [][][2]string{
		{{"W21_STORED_A", "synthetic-value-a"}},
		{{"W21_STORED_A", "synthetic-value-a"}, {"W21_STORED_B", "synthetic-value-b"}},
	} {
		t.Run([]string{"one_name", "two_names"}[i], func(t *testing.T) {
			want := make([]string, 0, len(pairs))
			for _, pair := range pairs {
				// Traces to: CA103 point 5: use the real encrypted store already open at boot.
				require.NoError(t, store.Set(pair[0], pair[1]))
				want = append(want, pair[0])
			}
			before := worker21HostFile(t, store.Path())
			got, err := h.CredentialNames()
			// Traces to: CA103 point 5: no running-gateway refusal at boot.
			require.NoError(t, err)
			// Traces to: base line 836: the exact names, not plaintext values.
			require.ElementsMatch(t, want, got)
			// Traces to: base line 836: a names read must not resolve/rewrite the vault.
			require.Equal(t, before, worker21HostFile(t, store.Path()))
		})
	}
}

// Traces to: CA103 point 5 (line 377); /workspace/logs/1094/spec-base.md line 358.
// Given two stored credentials at boot, When one is deleted through Host,
// Then reopening the real vault proves exactly that deletion and sibling content.
func Test1094Host_DeleteCredentialsAtBootPersistsExactSubset(t *testing.T) {
	for _, deleted := range []string{"W21_DELETE_A", "W21_DELETE_B"} {
		t.Run(deleted, func(t *testing.T) {
			home := t.TempDir()
			store, key := worker21HostStore(t, home)
			for _, name := range []string{"W21_DELETE_A", "W21_DELETE_B"} {
				// Traces to: CA103 point 5: test real boot-store writes and reads.
				require.NoError(t, store.Set(name, "synthetic-value-for-"+name))
			}
			h := worker21RequestHost(t, &restAPI{homePath: home, credStore: store})
			out, err := h.DeleteCredentials([]string{deleted})
			// Traces to: CA103 point 5: deletion works without an agent loop.
			require.NoError(t, err)
			// Traces to: base line 358: report the actual credential-store write.
			require.Equal(t, omnpkg.PersistenceDone, out.Persistence)
			reopened := credentials.NewStore(store.Path())
			// Traces to: CA103 point 5: durable state, not just in-memory acceptance.
			require.NoError(t, reopened.UnlockWithKey(key))
			t.Cleanup(reopened.Close)
			for _, name := range []string{"W21_DELETE_A", "W21_DELETE_B"} {
				value, readErr := reopened.Get(name)
				if name == deleted {
					var notFound *credentials.NotFoundError
					// Traces to: CA103 point 5: the named entry is actually gone.
					require.ErrorAs(t, readErr, &notFound)
					// Traces to: CA103 point 5: only the requested name was removed.
					require.Equal(t, deleted, notFound.Name)
				} else {
					// Traces to: CA103 point 5: unrelated stored credentials remain readable.
					require.NoError(t, readErr)
					// Traces to: CA103 point 5: preservation means the full original value.
					require.Equal(t, "synthetic-value-for-"+name, value)
				}
			}
		})
	}
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264;
// /workspace/logs/1094/spec-base.md line 1399; CA103 point 6.
func Test1094Host_CredentialInUseUsesAllReferencedNames(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	cfg := api.agentLoop.GetConfig()
	cfg.Providers = []*config.ModelConfig{{Provider: "fixture", APIKeyRef: "W21_USE_PROVIDER"}}
	cfg.Channels = map[string]config.ChannelInstanceConfig{"fixture": {TokenRef: "W21_USE_CHANNEL"}}
	cfg.Mailboxes = config.MailboxesConfig{"a": {"w": {PasswordRef: "W21_USE_MAIL"}}}
	cfg.Voice.GroqAPIKeyRef = "W21_USE_VOICE"
	cfg.Tools.Web.Tavily.APIKeyRef = "W21_USE_SEARCH"
	cfg.Tools.Skills.Marketplaces = []config.MarketplaceConfig{{TokenRef: "W21_USE_MARKET"}}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"fixture": {
		EnvRefs: map[string]string{"TOKEN": "W21_USE_MCP_ENV"}, HeaderRefs: map[string]string{"Authorization": "W21_USE_MCP_HEADER"},
	}}
	h := worker21RequestHost(t, api)
	for _, name := range []string{"W21_USE_PROVIDER", "W21_USE_CHANNEL", "W21_USE_MAIL", "W21_USE_VOICE",
		"W21_USE_SEARCH", "W21_USE_MARKET", "W21_USE_MCP_ENV", "W21_USE_MCP_HEADER", "W21_UNUSED"} {
		t.Run(name, func(t *testing.T) {
			got, err := h.CredentialInUse(name)
			// Traces to: B4 line 264: names only; none of these refs is stored or resolved.
			require.NoError(t, err)
			// Traces to: B4 line 264: membership changes with the input name.
			require.Equal(t, name != "W21_UNUSED", got)
		})
	}
}

// Traces to: CA103 points 1–2 (lines 373–374); Host.RemoveSkillGrants' base S4
// contract: use the existing delete-grant editor, preserving every other grant.
func Test1094Host_RemoveSkillGrantsPreservesOtherGrants(t *testing.T) {
	for _, slug := range []string{"w21-alpha", "w21-beta"} {
		t.Run(slug, func(t *testing.T) {
			home := t.TempDir()
			store := agentstore.New(home)
			beforeByID := map[string]config.AgentConfig{}
			for _, id := range []string{"w21-agent-a", "w21-agent-b"} {
				ac := &config.AgentConfig{ID: id, Name: "Name for " + id,
					Skills: []string{"w21-alpha", "w21-beta", "w21-keep"}}
				// Traces to: /workspace/logs/1094/spec-b3-skills.md line 188: the existing editor operates on stored agents.
				require.NoError(t, store.Create(id, ac))
				// Create rebinds grants from installed folders; supplying a map to
				// Create would be discarded. Seed exact bindings through the real
				// store API and verify them before exercising Host grant removal.
				bindings := map[string]string{"w21-alpha": "gen-alpha", "w21-beta": "gen-beta", "w21-keep": "gen-keep"}
				added, bindErr := store.AddSkillBindings(id, bindings)
				// Traces to: /workspace/logs/1094/spec-b3-skills.md line 188: establish real sibling bindings.
				require.NoError(t, bindErr)
				// Traces to: /workspace/logs/1094/spec-b3-skills.md line 188: the fixture must actually hold the grants it checks.
				require.Equal(t, bindings, added)
				before, readErr := store.Get(id)
				// Traces to: /workspace/logs/1094/spec-b3-skills.md line 188: full-record preservation baseline.
				require.NoError(t, readErr)
				beforeByID[id] = *before
			}
			h := worker21RequestHost(t, &restAPI{homePath: home})
			out, err := h.RemoveSkillGrants(slug)
			// Traces to: CA103 point 2: the Host method performs the actual grant removal.
			require.NoError(t, err)
			// Traces to: base line 358: successful stored writes are done, not none.
			require.Equal(t, omnpkg.PersistenceDone, out.Persistence)
			for _, id := range []string{"w21-agent-a", "w21-agent-b"} {
				got, readErr := agentstore.New(home).Get(id)
				// Traces to: CA103 point 2: verify the persisted records, not a callback count.
				require.NoError(t, readErr)
				wantSkills := []string{"w21-alpha", "w21-beta", "w21-keep"}
				wantGrants := map[string]string{"w21-alpha": "gen-alpha", "w21-beta": "gen-beta", "w21-keep": "gen-keep"}
				delete(wantGrants, slug)
				kept := make([]string, 0, 2)
				for _, name := range wantSkills {
					if name != slug {
						kept = append(kept, name)
					}
				}
				// Traces to: CA103 point 2: remove only the named skill from every agent.
				require.Equal(t, kept, got.Skills)
				// Traces to: CA103 point 2: preserve each sibling's generation binding.
				require.Equal(t, wantGrants, got.SkillGrants)
				// Traces to: /workspace/logs/1094/spec-b3-skills.md line 188: the existing grant editor removes only this grant.
				want := beforeByID[id]
				want.Skills, want.SkillGrants = kept, wantGrants
				// Traces to: /workspace/logs/1094/spec-b3-skills.md line 188: full record, not only name/shape.
				require.Equal(t, &want, got)
			}
		})
	}
}
