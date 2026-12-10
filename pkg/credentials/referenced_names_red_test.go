package credentials

// #1094 worker21: names-only enumeration requested by B4 R4.
// Traces to: /workspace/logs/1094/spec-b4-connectors.md lines 264 and 877;
// /workspace/logs/1094/spec-base.md line 1399;
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md
// ruling 103 point 6 (line 378).
//
// ReferencedNames does not exist at 3bc5a1f53. The ONE unbound test-only
// function below makes every leaf fail BLOCKED, rather than making the entire
// package uncompilable or substituting a fake implementation. After the real
// export lands, a NEW test file can bind it in init:
// worker21ReferencedNamesImplementation = ReferencedNames
// None of these input/output assertions needs to change. Until that binding
// exists, these leaves are missing-implementation evidence, not behavior proof.

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

var worker21ReferencedNamesImplementation func(*config.Config) ([]string, error)

func worker21ReferencedNames(t *testing.T, cfg *config.Config) []string {
	t.Helper()
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264;
	// CA ruling 103 point 6 (line 378): the real export is required.
	if worker21ReferencedNamesImplementation == nil {
		t.Fatal("BLOCKED: credentials.ReferencedNames not implemented at 3bc5a1f53 — required by /workspace/logs/1094/spec-b4-connectors.md line 264 and CA ruling 103 point 6; bind this test to the real export, never a fake")
	}
	got, err := worker21ReferencedNamesImplementation(cfg)
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264:
	// configured names are enumerated without resolving stored values.
	require.NoError(t, err)
	return got
}

func worker21RequireReferenceSet(t *testing.T, want, got []string) {
	t.Helper()
	// R4 requires membership, not sorting or duplicate multiplicity.
	set := func(names []string) map[string]bool {
		out := make(map[string]bool, len(names))
		for _, name := range names {
			out[name] = true
		}
		return out
	}
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264:
	// every referenced credential name, never a secret value or field name.
	require.Equal(t, set(want), set(got))
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264.
// Given distinct provider references, When enumerated, Then each input has
// its own exact names. A constant/empty answer cannot satisfy both leaves.
func Test1094ReferencedNames_ProvidersDifferentInputs(t *testing.T) {
	for _, tc := range []struct {
		name string
		refs []string
	}{
		{name: "provider_a", refs: []string{"W21_PROVIDER_A"}},
		{name: "providers_b_c", refs: []string{"W21_PROVIDER_B", "W21_PROVIDER_C"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			for _, ref := range tc.refs {
				cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "fixture", APIKeyRef: ref})
			}
			worker21RequireReferenceSet(t, tc.refs, worker21ReferencedNames(t, cfg))
		})
	}
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264.
// Given each channel reference already walked by ResolveAll, including a
// disabled channel, Then it protects that credential name from deletion.
func Test1094ReferencedNames_EveryChannelRef(t *testing.T) {
	// Explicit inputs, not production enumeration used as its own oracle.
	fields := []string{
		"TokenRef", "BotTokenRef", "AppTokenRef", "AppSecretRef", "EncryptKeyRef",
		"VerificationTokenRef", "ClientSecretRef", "AccessTokenRef", "CryptoPassphraseRef",
		"ChannelSecretRef", "ChannelAccessTokenRef", "SecretRef", "WebhookURLRef",
		"ServiceAccountJSONRef", "PasswordRef", "NickServPasswordRef", "SASLPasswordRef",
	}
	for _, field := range fields {
		t.Run(field, func(t *testing.T) {
			inst := config.ChannelInstanceConfig{Type: "fixture", Enabled: false}
			ref := "W21_CHANNEL_" + field
			reflect.ValueOf(&inst).Elem().FieldByName(field).SetString(ref)
			cfg := &config.Config{Channels: map[string]config.ChannelInstanceConfig{"fixture": inst}}
			worker21RequireReferenceSet(t, []string{ref}, worker21ReferencedNames(t, cfg))
		})
	}
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264.
// Given nested agent/workspace mailbox pairs, Then all password refs survive.
func Test1094ReferencedNames_NestedMailboxes(t *testing.T) {
	cfg := &config.Config{Mailboxes: config.MailboxesConfig{
		"agent_a": {
			"workspace_a": {PasswordRef: "W21_MAIL_A_A"},
			"workspace_b": {PasswordRef: "W21_MAIL_A_B"},
		},
		"agent_b": {"workspace_a": {PasswordRef: "W21_MAIL_B_A"}},
	}}
	worker21RequireReferenceSet(t,
		[]string{"W21_MAIL_A_A", "W21_MAIL_A_B", "W21_MAIL_B_A"},
		worker21ReferencedNames(t, cfg))
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264:
// build from the existing shared nonChannelRefsFor enumeration, not a second
// hand-maintained subset that forgets voice, search or marketplaces.
func Test1094ReferencedNames_SharedNonChannelRefs(t *testing.T) {
	t.Run("voice", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Voice.ElevenLabsAPIKeyRef = "W21_VOICE_ELEVEN"
		cfg.Voice.GroqAPIKeyRef = "W21_VOICE_GROQ"
		worker21RequireReferenceSet(t, []string{"W21_VOICE_ELEVEN", "W21_VOICE_GROQ"}, worker21ReferencedNames(t, cfg))
	})
	t.Run("marketplaces", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Tools.Skills.Marketplaces = []config.MarketplaceConfig{
			{Name: "one", Type: config.MarketplaceTypeClawHub, AuthTokenRef: "W21_MARKET_AUTH"},
			{Name: "two", Type: config.MarketplaceTypeGitHub, TokenRef: "W21_MARKET_TOKEN"},
		}
		worker21RequireReferenceSet(t, []string{"W21_MARKET_AUTH", "W21_MARKET_TOKEN"}, worker21ReferencedNames(t, cfg))
	})
	for _, tc := range []struct {
		name string
		set  func(*config.WebToolsConfig, string)
	}{
		{"brave", func(w *config.WebToolsConfig, r string) { w.Brave.APIKeyRef = r }},
		{"tavily", func(w *config.WebToolsConfig, r string) { w.Tavily.APIKeyRef = r }},
		{"perplexity", func(w *config.WebToolsConfig, r string) { w.Perplexity.APIKeyRef = r }},
		{"glm_search", func(w *config.WebToolsConfig, r string) { w.GLMSearch.APIKeyRef = r }},
		{"baidu_search", func(w *config.WebToolsConfig, r string) { w.BaiduSearch.APIKeyRef = r }},
		{"exa", func(w *config.WebToolsConfig, r string) { w.Exa.APIKeyRef = r }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			ref := "W21_SEARCH_" + tc.name
			tc.set(&cfg.Tools.Web, ref)
			worker21RequireReferenceSet(t, []string{ref}, worker21ReferencedNames(t, cfg))
		})
	}
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md lines 264 and 877.
// Given disabled MCP entries, Then refs count regardless of runtime state;
// map keys and literal values are not credential names.
func Test1094ReferencedNames_MCPEnvAndHeaderRefs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		server config.MCPServerConfig
		want   []string
	}{
		{
			name: "stdio_env",
			server: config.MCPServerConfig{
				Command: "fixture", Enabled: false,
				EnvRefs: map[string]string{"TOKEN": "W21_MCP_ENV"},
				Env:     map[string]string{"LITERAL": "synthetic-env-value-not-a-name"},
			},
			want: []string{"W21_MCP_ENV"},
		},
		{
			name: "http_headers",
			server: config.MCPServerConfig{
				Type: "http", URL: "https://example.invalid/mcp", Enabled: false,
				HeaderRefs: map[string]string{"Authorization": "W21_MCP_HEADER"},
				Headers:    map[string]string{"X-Literal": "synthetic-header-value-not-a-name"},
			},
			want: []string{"W21_MCP_HEADER"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"fixture": tc.server}
			worker21RequireReferenceSet(t, tc.want, worker21ReferencedNames(t, cfg))
		})
	}
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264:
// it NEVER resolves a value. No store is created or unlocked for this call.
func Test1094ReferencedNames_NamesOnlyWithoutResolution(t *testing.T) {
	const ref = "W21_NAMES_ONLY"
	const syntheticValue = "synthetic-value-must-never-be-returned"
	t.Setenv(ref, syntheticValue)
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "fixture_a", APIKeyRef: ref},
		{Provider: "fixture_b", APIKeyRef: "W21_NOT_STORED"},
	}}
	before, err := json.Marshal(cfg)
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264:
	// capture a full input baseline to detect resolution into the config.
	require.NoError(t, err)
	got := worker21ReferencedNames(t, cfg)
	worker21RequireReferenceSet(t, []string{ref, "W21_NOT_STORED"}, got)
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264: names only.
	require.NotContains(t, got, syntheticValue)
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264:
	// enumeration is not InjectFromConfig; it never resolves or injects values.
	require.Equal(t, syntheticValue, os.Getenv(ref))
	after, err := json.Marshal(cfg)
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264.
	require.NoError(t, err)
	// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264: names, not resolved config.
	require.Equal(t, before, after)
}

// Traces to: /workspace/logs/1094/spec-b4-connectors.md line 264.
// Given no references, Then display names, command text and ordinary env/header
// values are not mistaken for references. No nil-vs-empty slice contract.
func Test1094ReferencedNames_NoReferences(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{{Provider: "not_a_ref"}}}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"not_a_ref_either": {Command: "fixture", Env: map[string]string{"TOKEN": "literal-only"}},
	}
	worker21RequireReferenceSet(t, nil, worker21ReferencedNames(t, cfg))
}
