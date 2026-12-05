package credentials

// Ruling 106 supplements the original worker21 RED group without changing it.
// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md
// lines 394–398; /workspace/logs/1094/spec-b4-connectors.md line 264.
// Normalization is BLOCKED at the pinned base. ResolveAll preservation is a
// positive regression control and is expected to PASS before extraction.

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// Traces to: CA106 line 396: the names-only result is trimmed, empty refs are
// dropped, and duplicates are removed. Given repetitions across config sources,
// When names are enumerated, Then each normalized name occurs exactly once.
func Test1094ReferencedNames_CARuling106NormalizesReferences(t *testing.T) {
	cfg := &config.Config{
		Providers: []*config.ModelConfig{
			{Provider: "fixture-a", APIKeyRef: " \tW21_NORMAL_A\n"},
			{Provider: "fixture-empty", APIKeyRef: " \t\n"},
		},
		Channels: map[string]config.ChannelInstanceConfig{
			"fixture": {TokenRef: "W21_NORMAL_A", AppTokenRef: "\t "},
		},
		Mailboxes: config.MailboxesConfig{"a": {"w": {PasswordRef: "  W21_NORMAL_B  "}}},
	}
	cfg.Voice.GroqAPIKeyRef = "W21_NORMAL_A  "
	cfg.Tools.Skills.Marketplaces = []config.MarketplaceConfig{{AuthTokenRef: " W21_NORMAL_B "}}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"fixture": {
			EnvRefs:    map[string]string{"A": " W21_NORMAL_A ", "EMPTY": "\t"},
			HeaderRefs: map[string]string{"C": " W21_NORMAL_C\t", "REPEATED": "W21_NORMAL_C"},
			Env:        map[string]string{"LITERAL": "synthetic-not-a-name"},
			Headers:    map[string]string{"X-Literal": "synthetic-not-a-header-ref"},
		},
	}
	got := worker21ReferencedNames(t, cfg)
	// Traces to: CA106 lines 396–397: exact multiplicity, no order contract and no literal values.
	require.ElementsMatch(t, []string{"W21_NORMAL_A", "W21_NORMAL_B", "W21_NORMAL_C"}, got)
}

// Traces to: CA106 lines 396/398: extracting the shared name walk must not
// change ResolveAll. These assertions run against the existing production API,
// not the unbound ReferencedNames helper, so the baseline really resolves values.
func Test1094ResolveAll_CARuling106PreservesExistingWalk(t *testing.T) {
	for _, tc := range []struct {
		name            string
		missingProvider bool
	}{
		{name: "all_sources"},
		{name: "missing_provider_keeps_siblings", missingProvider: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewStore(filepath.Join(t.TempDir(), "credentials.json"))
			key := make([]byte, 32)
			for i := range key {
				key[i] = byte(i + 1)
			}
			// Traces to: CA106 line 398: a real readable store witnesses unchanged resolution.
			require.NoError(t, store.UnlockWithKey(key))
			t.Cleanup(store.Close)

			want := map[string]string{
				"W21_WALK_PROVIDER": "synthetic-provider-value",
				"W21_WALK_CHANNEL":  "synthetic-channel-value",
				"W21_WALK_MAILBOX":  "synthetic-mailbox-value",
				"W21_WALK_VOICE":    "synthetic-voice-value",
				"W21_WALK_SEARCH":   "synthetic-search-value",
				"W21_WALK_MARKET":   "synthetic-market-value",
			}
			for name, value := range want {
				if tc.missingProvider && name == "W21_WALK_PROVIDER" {
					continue
				}
				// Traces to: CA106 line 398: distinct real values expose empty or hardcoded resolution.
				require.NoError(t, store.Set(name, value))
			}
			// Traces to: CA106 line 396: only configured names, not every stored credential, are resolved.
			require.NoError(t, store.Set("W21_WALK_UNUSED", "synthetic-unused-value"))

			cfg := &config.Config{
				Providers: []*config.ModelConfig{{Provider: "fixture", APIKeyRef: " W21_WALK_PROVIDER "}},
				Channels: map[string]config.ChannelInstanceConfig{
					"fixture": {TokenRef: "W21_WALK_CHANNEL", BotTokenRef: "W21_WALK_CHANNEL"},
				},
				Mailboxes: config.MailboxesConfig{"a": {"w": {PasswordRef: "W21_WALK_MAILBOX"}}},
			}
			cfg.Voice.GroqAPIKeyRef = "W21_WALK_VOICE"
			cfg.Tools.Web.Tavily.APIKeyRef = "W21_WALK_SEARCH"
			cfg.Tools.Skills.Marketplaces = []config.MarketplaceConfig{{TokenRef: "W21_WALK_MARKET"}}
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
				"fixture": {
					EnvRefs:    map[string]string{"TOKEN": "W21_WALK_MCP_ENV"},
					HeaderRefs: map[string]string{"Authorization": "W21_WALK_MCP_HEADER"},
					Env:        map[string]string{"LITERAL": "synthetic-literal-value"},
				},
			}

			got, errs := ResolveAll(cfg, store)
			if tc.missingProvider {
				// Traces to: CA106 line 396: existing missing-reference errors remain observable.
				require.Len(t, errs, 1)
				var notFound *NotFoundError
				// Traces to: CA106 line 396: preserve the specific existing missing-entry error, not a generic failure.
				require.ErrorAs(t, errs[0], &notFound)
				// Traces to: CA106 line 396: identify precisely the unavailable configured reference.
				require.Equal(t, "W21_WALK_PROVIDER", notFound.Name)
				delete(want, "W21_WALK_PROVIDER")
			} else {
				// Traces to: CA106 line 396: MCP additions belong to ReferencedNames, not a widened ResolveAll walk.
				require.Empty(t, errs)
			}
			// Traces to: CA106 lines 396/398: the complete pre-extraction names-to-values map, including siblings on error.
			require.Equal(t, want, got)
		})
	}
}
