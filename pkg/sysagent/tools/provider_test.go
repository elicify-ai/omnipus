// Omnipus — System Agent Tools
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

// newProviderTestDeps builds a Deps wired to an in-memory config + an unlocked
// credential store, recording whether ReloadFunc was triggered.
func newProviderTestDeps(t *testing.T, cfg *config.Config) (*Deps, *credentials.Store, *bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_MASTER_KEY", strings.Repeat("0", 64))
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, credentials.Unlock(store))
	t.Cleanup(store.Close)
	path := filepath.Join(home, "config.json")
	require.NoError(t, cfgfile.Save(path, cfg))
	reloaded := false
	deps := &Deps{
		Home: home, ConfigPath: path,
		GetCfg:             func() *config.Config { return cfg },
		MutateConfig:       func(fn func(*config.Config) error) error { return fn(cfg) },
		UpdateConfigLocked: cfgfile.UpdateLocked(path, func() *config.Config { return cfg }),
		CredStore:          store,
		ReloadFunc:         func() error { reloaded = true; return nil },
		// FR-031: configure_provider checks the saved entry with a model
		// listing. Unit tests never reach a real provider endpoint; a test of
		// the check itself replaces this stub or points api_base at a local server.
		ListProviderModels: func(context.Context, catalog.Protocol, string, string, providers.URLChecker) ([]string, error) {
			return nil, errors.New("model listing disabled in this unit test")
		},
	}
	return deps, store, &reloaded
}

// unmarshalProviderResult is a package-internal helper to parse a tool result
// body as a generic map. Used only by the internal (package systools) provider tests.
func unmarshalProviderResult(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("result body is not valid JSON: %v\nbody: %s", err, body)
	}
	return m
}

// D2-A adaptation: selecting a previously stored bound version must wire every
// matching provider row so the reference is resolvable, not orphaned.
func TestProviderConfigure_WiresAPIKeyRef(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "openrouter", Model: "openrouter/auto"},            // seed, empty ref
		{Provider: "openrouter", Model: "z-ai/glm", Name: "z-ai/glm"}, // seed, empty ref
	}}
	deps, store, reloaded := newProviderTestDeps(t, cfg)

	ref := IssueProviderReferenceForTest(t, deps, "openrouter", "https://openrouter.ai/api/v1", "sk-or-test")
	res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name":        "openrouter",
		"api_key_ref": ref,
		"api_base":    "https://openrouter.ai/api/v1",
	}))
	require.False(t, res.IsError, "configure should succeed: %s", res.ForLLM)

	v, err := store.Get(ref)
	require.NoError(t, err)
	require.Equal(t, "sk-or-test", v, "the selected prior card value remains readable")

	for _, p := range cfg.Providers {
		require.Equal(t, ref, p.APIKeyRef, "every entry now references the key")
		require.Equal(t, "https://openrouter.ai/api/v1", p.APIBase, "api_base wired")
	}
	require.True(t, *reloaded, "reload triggered so the provider becomes live")
}

// Q1-A translation: replacement selects an explicit new bound version and keeps
// the prior reference/value unchanged; selection never overwrites a value.
func TestProviderConfigure_SelectsNewVersionWithoutOverwritingExistingRef(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "anthropic", Model: "anthropic/claude", APIKeyRef: "ANTHROPIC_API_KEY"},
	}}
	deps, store, _ := newProviderTestDeps(t, cfg)
	require.NoError(t, store.Set("ANTHROPIC_API_KEY", "old"))

	ref := IssueProviderReferenceForTest(t, deps, "anthropic", "", "new-key")
	res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name": "anthropic", "api_key_ref": ref,
	}))
	require.False(t, res.IsError)

	old, err := store.Get("ANTHROPIC_API_KEY")
	require.NoError(t, err)
	require.Equal(t, "old", old, "D2-A: old stored values are never overwritten by selection")
	value, err := store.Get(ref)
	require.NoError(t, err)
	require.Equal(t, "new-key", value)
	require.Equal(t, ref, cfg.Providers[0].APIKeyRef, "explicitly approved new bound version selected")
}

// TestProviderConfigure_AppendsEntryForNewProvider adds a referenced entry when
// the provider has no config entry yet.
func TestProviderConfigure_AppendsEntryForNewProvider(t *testing.T) {
	// Seed an EXPLICIT empty providers list (round 21, item 4, TEST-STALE):
	// under the C-19 named-operation contract, configure_provider on a file
	// without a providers key "writes the default list with its one change,
	// because that is the only stored form of 'the defaults, with this
	// provider changed'" (spec a6fff3715, "Defaults are written only by the
	// operation that changes them"), so the pre-branch expectation of exactly
	// one stored row measured the old whole-struct save. An explicitly stored
	// empty list "stays empty when loaded, so configure_provider appends only
	// its one row there, as today" (same paragraph) — the scenario that keeps
	// this test's Len-1 property exact.
	cfg := &config.Config{Providers: []*config.ModelConfig{}}
	deps, store, _ := newProviderTestDeps(t, cfg)

	ref := IssueProviderReferenceForTest(t, deps, "cohere", "", "sk-co")
	res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name": "cohere", "api_key_ref": ref,
	}))
	require.False(t, res.IsError)

	require.Len(t, cfg.Providers, 1)
	require.Equal(t, "cohere", cfg.Providers[0].Provider)
	require.Equal(t, ref, cfg.Providers[0].APIKeyRef)
	v, err := store.Get(ref)
	require.NoError(t, err)
	require.Equal(t, "sk-co", v)
}

// ---- test_provider ----

// TestProviderTest_ConfiguredKeyResolves verifies that test_provider returns "ok"
// when the provider's API key is stored in the credential store.
// This checks key resolution, NOT a live network call.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderTest_ConfiguredKeyResolves(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "anthropic", Model: "anthropic/claude-3-5-haiku", APIKeyRef: "anthropic_API_KEY"},
	}}
	deps, store, _ := newProviderTestDeps(t, cfg)
	require.NoError(t, store.Set("anthropic_API_KEY", "sk-ant-test"))

	res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{
		"name": "anthropic",
	})
	require.False(t, res.IsError, "test_provider should succeed: %s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	require.Equal(t, "anthropic", m["name"])
	require.Equal(t, "ok", m["status"], "expected status=ok when key resolves")
}

// TestProviderTest_NotConfigured verifies that test_provider returns status=error
// (not an IsError result) when no API key is stored.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderTest_NotConfigured(t *testing.T) {
	cfg := &config.Config{} // no providers, no keys
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{
		"name": "openai",
	})
	// test_provider returns a structured status body in both ok/error cases.
	// It must NOT set IsError — that would indicate a tool-level failure, not a
	// provider connectivity issue.
	require.False(
		t,
		res.IsError,
		"test_provider should return success envelope even when key is missing: %s",
		res.ForLLM,
	)

	m := unmarshalProviderResult(t, res.ForLLM)
	require.Equal(t, "openai", m["name"])
	require.Equal(t, "error", m["status"], "expected status=error when no key configured")
}

// TestProviderTest_LocalProviderNoKeyRequired verifies that test_provider reports
// "ok" for a local provider (e.g. ollama) without an API key.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderTest_LocalProviderNoKeyRequired(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{
		"name": "ollama",
	})
	require.False(t, res.IsError, "test_provider for local provider should not fail: %s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	// Local providers (ollama, llamacpp, lmstudio) do not require API keys —
	// the tool skips the key-resolution check for them.
	require.Equal(t, "ok", m["status"], "local provider should be ok without API key")
}

// TestProviderTest_MissingName verifies that test_provider rejects a missing name
// with an INVALID_INPUT error.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderTest_MissingName(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{})
	require.True(t, res.IsError, "expected IsError for missing name")

	m := unmarshalProviderResult(t, res.ForLLM)
	errBlock, _ := m["error"].(map[string]any)
	require.Equal(t, "INVALID_INPUT", errBlock["code"])
}

// TestProviderTest_Differentiation verifies that a configured provider and an
// unconfigured one return different statuses — proves the tool is not hardcoded.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderTest_Differentiation(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "groq", Model: "groq/mixtral-8x7b", APIKeyRef: "groq_API_KEY"},
	}}
	deps, store, _ := newProviderTestDeps(t, cfg)
	require.NoError(t, store.Set("groq_API_KEY", "sk-groq-test"))

	configured := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{"name": "groq"})
	unconfigured := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{"name": "mistral"})

	require.False(t, configured.IsError)
	require.False(t, unconfigured.IsError)

	mc := unmarshalProviderResult(t, configured.ForLLM)
	mu := unmarshalProviderResult(t, unconfigured.ForLLM)

	// The two providers must return different statuses.
	if mc["status"] == mu["status"] {
		t.Errorf("configured and unconfigured provider returned same status=%q — differentiation failed",
			mc["status"])
	}
}

// ---- list_providers ----

// TestProviderList_Empty verifies list_providers returns an empty list when no providers are configured.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderList_Empty(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewProviderListTool(deps).Execute(context.Background(), nil)
	require.False(t, res.IsError, "list_providers should succeed: %s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	providers, _ := m["providers"].([]any)
	require.Empty(t, providers, "expected empty providers list")
}

// TestProviderList_Populated verifies list_providers returns all configured providers
// and never leaks API keys.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderList_Populated(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "openrouter", Model: "openrouter/auto", APIKeyRef: "openrouter_API_KEY"},
		{Provider: "groq", Model: "groq/mixtral-8x7b", APIKeyRef: "groq_API_KEY"},
	}}
	deps, store, _ := newProviderTestDeps(t, cfg)
	require.NoError(t, store.Set("openrouter_API_KEY", "sk-or-secret"))
	require.NoError(t, store.Set("groq_API_KEY", "sk-groq-secret"))

	res := NewProviderListTool(deps).Execute(context.Background(), nil)
	require.False(t, res.IsError, "list_providers should succeed: %s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	providers, _ := m["providers"].([]any)
	require.Len(t, providers, 2, "expected 2 providers")

	// Build name set for assertions.
	names := map[string]bool{}
	for _, p := range providers {
		pm, _ := p.(map[string]any)
		name, _ := pm["name"].(string)
		names[name] = true
	}
	require.True(t, names["openrouter"], "openrouter not in list")
	require.True(t, names["groq"], "groq not in list")

	// Critical security check: API keys must NEVER appear in the response body.
	if strings.Contains(res.ForLLM, "sk-or-secret") || strings.Contains(res.ForLLM, "sk-groq-secret") {
		t.Error("list_providers response contains a plaintext API key — credential leak!")
	}
}

// TestProviderList_Differentiation verifies that two different provider configurations
// produce different list outputs — proves the tool is not hardcoded.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderList_Differentiation(t *testing.T) {
	cfg1 := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "anthropic", Model: "anthropic/claude-3-5-haiku"},
	}}
	deps1, _, _ := newProviderTestDeps(t, cfg1)
	res1 := NewProviderListTool(deps1).Execute(context.Background(), nil)

	cfg2 := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "anthropic", Model: "anthropic/claude-3-5-haiku"},
		{Provider: "openrouter", Model: "openrouter/auto"},
	}}
	deps2, _, _ := newProviderTestDeps(t, cfg2)
	res2 := NewProviderListTool(deps2).Execute(context.Background(), nil)

	m1 := unmarshalProviderResult(t, res1.ForLLM)
	m2 := unmarshalProviderResult(t, res2.ForLLM)
	p1, _ := m1["providers"].([]any)
	p2, _ := m2["providers"].([]any)

	if len(p1) == len(p2) {
		t.Errorf("both configs returned %d providers — differentiation test failed (expected 1 vs 2)", len(p1))
	}
}

// ---- list_models ----

// TestListModels_NoProviderConfigured verifies list_models reports a warning
// when no provider has an API key, and returns an empty models slice.
// This test avoids any live network call.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestListModels_NoProviderConfigured(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "openai", Model: "openai/gpt-4o"}, // no APIKeyRef, no key
	}}
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewModelsListTool(deps).Execute(context.Background(), nil)
	require.False(t, res.IsError, "list_models with no keys should not IsError: %s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	models, _ := m["models"].([]any)
	require.Empty(t, models, "expected empty models list when no keys configured")

	// A warning explaining why must be present.
	warnings, _ := m["warnings"].([]any)
	require.NotEmpty(t, warnings, "expected a warning when provider has no API key")
}

// TestListModels_ResponseShape verifies list_models response always includes the
// required fields: models, default_model, and total.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestListModels_ResponseShape(t *testing.T) {
	cfg := &config.Config{} // no providers at all
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewModelsListTool(deps).Execute(context.Background(), nil)
	require.False(t, res.IsError)

	m := unmarshalProviderResult(t, res.ForLLM)

	// These fields must always be present in the response shape.
	if _, ok := m["models"]; !ok {
		t.Error("response missing 'models' field")
	}
	if _, ok := m["total"]; !ok {
		t.Error("response missing 'total' field")
	}
	if _, ok := m["default_model"]; !ok {
		t.Error("response missing 'default_model' field")
	}
	total, _ := m["total"].(float64)
	models, _ := m["models"].([]any)
	if int(total) != len(models) {
		t.Errorf("total=%v does not match len(models)=%d", total, len(models))
	}
}

// ---- configure_provider: api_base validation ----

// TestProviderConfigure_APIBaseIsStored verifies that configure_provider stores
// the api_base value in the config entry.
//
// INFERRED: spec §3.14 notes "api_base URL-format validation if missing" —
// this test confirms the field is persisted (format validation is a production gap).
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderConfigure_APIBaseIsStored(t *testing.T) {
	// Explicit empty providers list — see
	// TestProviderConfigure_AppendsEntryForNewProvider: on a file without the
	// key, configure_provider writes the default list with its one change
	// (spec, "Defaults are written only by the operation that changes them"),
	// so the Len-1 assertion needs the explicitly-empty seed, which stays
	// empty under the load and receives only the configured row.
	cfg := &config.Config{Providers: []*config.ModelConfig{}}
	deps, _, _ := newProviderTestDeps(t, cfg)

	ref := IssueProviderReferenceForTest(t, deps, "openai", "https://api.openai.com/v1", "sk-test")
	res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name":        "openai",
		"api_key_ref": ref,
		"api_base":    "https://api.openai.com/v1",
	}))
	require.False(t, res.IsError, "configure with valid api_base should succeed: %s", res.ForLLM)

	// Verify api_base was wired into the config entry.
	require.Len(t, cfg.Providers, 1)
	require.Equal(t, "https://api.openai.com/v1", cfg.Providers[0].APIBase,
		"api_base should be persisted in config entry")
}

// TestProviderConfigure_CloudProviderRequiresAPIKey verifies that configure_provider
// rejects a cloud provider call with no api_key_ref.
//
// Traces to: docs/internal/specs/tool-test-plan-2026-06.md §3.14
func TestProviderConfigure_CloudProviderRequiresAPIKeyReference(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	// anthropic is a cloud provider — a stored api_key_ref is required.
	res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name": "anthropic",
		// no api_key_ref
	}))
	require.True(t, res.IsError, "cloud provider without api_key_ref should fail: %s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	errBlock, _ := m["error"].(map[string]any)
	require.Equal(t, "INVALID_INPUT", errBlock["code"])
}

// ---- configure_provider: api_base URL validation (BUG FIX) ----

// TestProviderConfigure_APIBaseValidation verifies that configure_provider validates
// the api_base parameter when non-empty: scheme-less URLs and non-http(s) schemes
// must be rejected with INVALID_INPUT; valid https URLs must be accepted; empty
// api_base must pass through (meaning "use provider default").
//
// Traces to: bug report "configure_provider stores api_base with no validation"
func TestProviderConfigure_APIBaseValidation(t *testing.T) {
	cases := []struct {
		name      string
		apiBase   string
		wantError bool
		wantCode  string
	}{
		{
			name:      "valid https URL accepted",
			apiBase:   "https://openrouter.ai/api/v1",
			wantError: false,
		},
		{
			name:      "valid http URL accepted",
			apiBase:   "http://localhost:11434/v1",
			wantError: false,
		},
		{
			name:      "empty api_base allowed (use provider default)",
			apiBase:   "",
			wantError: false,
		},
		{
			name:      "scheme-less host rejected",
			apiBase:   "api.openai.com",
			wantError: true,
			wantCode:  "INVALID_INPUT",
		},
		{
			name:      "scheme-less host with path rejected",
			apiBase:   "api.openai.com/v1",
			wantError: true,
			wantCode:  "INVALID_INPUT",
		},
		{
			name:      "ftp scheme rejected",
			apiBase:   "ftp://api.example.com/v1",
			wantError: true,
			wantCode:  "INVALID_INPUT",
		},
		{
			name:      "bare hostname without scheme rejected",
			apiBase:   "localhost:8080",
			wantError: true,
			wantCode:  "INVALID_INPUT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			deps, _, _ := newProviderTestDeps(t, cfg)

			args := map[string]any{
				"name":        "openai",
				"api_key_ref": IssueProviderReferenceForTest(t, deps, "openai", tc.apiBase, "sk-test"),
			}
			if tc.apiBase != "" {
				args["api_base"] = tc.apiBase
			}

			res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), args))

			if tc.wantError {
				require.True(t, res.IsError,
					"api_base=%q should be rejected; got: %s", tc.apiBase, res.ForLLM)
				m := unmarshalProviderResult(t, res.ForLLM)
				errBlock, _ := m["error"].(map[string]any)
				require.Equal(t, tc.wantCode, errBlock["code"],
					"error code must be %s for api_base=%q", tc.wantCode, tc.apiBase)
			} else {
				require.False(t, res.IsError,
					"api_base=%q should be accepted; got: %s", tc.apiBase, res.ForLLM)
			}
		})
	}
}

// ---- test_provider: honest-about-no-network-call regression coverage ----

// TestProviderTest_NoFakeLatencyField is a regression test for the bug where
// test_provider's success response carried a hardcoded "latency_ms": 0 that
// read as a real connection-latency measurement despite the tool making zero
// network calls (it only checks whether the credential store resolves an
// API key ref). The field must be gone entirely — not zero, absent — so no
// caller can mistake it for a measurement.
func TestProviderTest_NoFakeLatencyField(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "anthropic", Model: "anthropic/claude-3-5-haiku", APIKeyRef: "anthropic_API_KEY"},
	}}
	deps, store, _ := newProviderTestDeps(t, cfg)
	require.NoError(t, store.Set("anthropic_API_KEY", "sk-ant-test"))

	res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{
		"name": "anthropic",
	})
	require.False(t, res.IsError, "test_provider should succeed: %s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	if _, present := m["latency_ms"]; present {
		t.Errorf("test_provider response still contains latency_ms — this tool makes no network call "+
			"and never measured anything: %s", res.ForLLM)
	}
}

// TestProviderTest_DescriptionDiscloseNoNetworkCall proves the tool's own
// Description() text — the only signal an LLM caller has before invoking it
// — explicitly discloses that it performs no live connectivity check, so a
// revoked/expired/wrong key is not mistaken for "ok" meaning "reachable".
func TestProviderTest_DescriptionDiscloseNoNetworkCall(t *testing.T) {
	deps, _, _ := newProviderTestDeps(t, &config.Config{})
	desc := NewProviderTestTool(deps).Description()

	if strings.Contains(strings.ToLower(desc), "test a provider connection") {
		t.Errorf("Description() still uses the old misleading phrasing implying a live connection test: %q", desc)
	}
	if !strings.Contains(desc, "Does NOT contact the provider") {
		t.Errorf("Description() must explicitly disclose that no network call is made: %q", desc)
	}
	if !strings.Contains(desc, "list_models") {
		t.Errorf("Description() should point callers wanting a real connectivity check at list_models: %q", desc)
	}
}

// TestProviderTest_DescriptionDisclosesLocalAlwaysOK is a regression test:
// the description must state that local providers always report ok
// without a key, and that a failed check is a normal result (status=error),
// not a tool-level error.
func TestProviderTest_DescriptionDisclosesLocalAlwaysOK(t *testing.T) {
	deps, _, _ := newProviderTestDeps(t, &config.Config{})
	desc := NewProviderTestTool(deps).Description()

	if !strings.Contains(desc, "always report ok") {
		t.Errorf("Description() must disclose that local providers always report ok without a key: %q", desc)
	}
	if !strings.Contains(desc, "status=\"error\"") {
		t.Errorf("Description() must disclose that a failed check is a normal result carrying status=error, "+
			"not a tool error: %q", desc)
	}
}

// ---- catalog membership replaces the hardcoded cloud/local allow-lists ----

// TestProviderConfigure_WideCatalogProviderConfigures is a regression test:
// the ~10-name hardcoded cloudProviders allow-list rejected ~200 real
// catalog providers by omission (the api_key-required gate simply never
// fired for them, which was itself a bug — but before this fix, a caller
// following the OLD map's vocabulary had no way to know these ids were even
// valid providers at all, since nothing validated membership). This proves
// two providers absent from the old hardcoded map — xai and togetherai —
// are recognized as real, known catalog providers and configure normally.
func TestProviderConfigure_WideCatalogProviderConfigures(t *testing.T) {
	for _, name := range []string{"xai", "togetherai"} {
		t.Run(name, func(t *testing.T) {
			// Explicit empty providers list — see
			// TestProviderConfigure_AppendsEntryForNewProvider: on a file
			// without the key, configure_provider writes the default list
			// with its one change (spec, "Defaults are written only by the
			// operation that changes them"); the explicit empty list keeps
			// this test's one-stored-row assertion exact.
			cfg := &config.Config{Providers: []*config.ModelConfig{}}
			deps, store, _ := newProviderTestDeps(t, cfg)

			ref := IssueProviderReferenceForTest(t, deps, name, "", "sk-test-"+name)
			res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
				"name":        name,
				"api_key_ref": ref,
			}))
			require.False(t, res.IsError, "%s should be a known catalog provider and configure: %s", name, res.ForLLM)

			v, err := store.Get(ref)
			require.NoError(t, err)
			require.Equal(t, "sk-test-"+name, v)

			require.Len(t, cfg.Providers, 1)
			require.Equal(t, name, cfg.Providers[0].Provider)
		})
	}
}

// TestProviderConfigure_LegacyAliasIdsRejected is a regression test:
// "bedrock" and "gemini" were accepted by the old hardcoded
// cloudProviders map even though neither is a real catalog id (the real ids
// are "amazon-bedrock" and "google") — so a caller using the tool's own
// implied vocabulary got a fabricated "connected" status for a provider
// that then failed everywhere else (e.g. list_models: "no API base URL
// configured"). Both must now be rejected outright as unknown ids, and the
// real catalog ids must be accepted.
func TestProviderConfigure_LegacyAliasIdsRejected(t *testing.T) {
	cases := []struct {
		name      string
		wantError bool
	}{
		{"bedrock", true},
		{"gemini", true},
		{"amazon-bedrock", false},
		{"google", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			deps, _, _ := newProviderTestDeps(t, cfg)

			ref := "unselected-control-ref"
			if !tc.wantError {
				ref = IssueProviderReferenceForTest(t, deps, tc.name, "https://catalogue.wu4b.invalid/v1", "sk-test")
			}
			res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
				"name":        tc.name,
				"api_key_ref": ref, "api_base": "https://catalogue.wu4b.invalid/v1",
			}))
			if tc.wantError {
				require.True(t, res.IsError, "%q is not a real catalog id and must be rejected: %s", tc.name, res.ForLLM)
				m := unmarshalProviderResult(t, res.ForLLM)
				errBlock, _ := m["error"].(map[string]any)
				require.Equal(t, "UNKNOWN_PROVIDER", errBlock["code"])
			} else {
				require.False(t, res.IsError, "%q is the real catalog id and must be accepted: %s", tc.name, res.ForLLM)
			}
		})
	}
}

// TestProviderConfigure_UnknownProviderRejected verifies a name that is not
// in the catalog at all (never was, under any alias) is rejected.
func TestProviderConfigure_UnknownProviderRejected(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name":        "totally-not-a-real-provider",
		"api_key_ref": "unselected-control-ref",
	}))
	require.True(t, res.IsError)
	m := unmarshalProviderResult(t, res.ForLLM)
	errBlock, _ := m["error"].(map[string]any)
	require.Equal(t, "UNKNOWN_PROVIDER", errBlock["code"])
}

// ---- configure_provider no longer fabricates status/models, and
// surfaces a reload failure instead of swallowing it ----

// TestProviderConfigure_NoFakeStatusFields is a regression test:
// the response previously carried a hardcoded status:"connected" and
// models_available:[] despite Execute making zero network calls. Neither
// field must appear any more.
func TestProviderConfigure_NoFakeStatusFields(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	ref := IssueProviderReferenceForTest(t, deps, "anthropic", "", "sk-ant-test")
	res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name": "anthropic", "api_key_ref": ref,
	}))
	require.False(t, res.IsError, "%s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	if _, present := m["status"]; present {
		t.Errorf("configure_provider response still contains a fabricated 'status' field: %s", res.ForLLM)
	}
	if _, present := m["models_available"]; present {
		t.Errorf("configure_provider response still contains a fabricated 'models_available' field: %s", res.ForLLM)
	}
	require.Equal(t, true, m["api_key_stored"], "api_key_stored reflects the already stored selected reference")
	require.Equal(t, "anthropic", m["name"])
}

// TestProviderConfigure_PublishWarningOnReloadFailure is a regression test:
// a ReloadFunc error was previously discarded with `_ =
// t.deps.ReloadFunc()`, so a caller had no way to know the provider was not
// actually live yet. It must now surface as publish_warning, mirroring
// create_agent/update_agent/delete_agent, while the call still reports
// success (the key really was stored).
func TestProviderConfigure_PublishWarningOnReloadFailure(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)
	deps.ReloadFunc = func() error { return fmt.Errorf("reload boom") }

	ref := IssueProviderReferenceForTest(t, deps, "anthropic", "", "sk-ant-test")
	res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name": "anthropic", "api_key_ref": ref,
	}))
	require.False(t, res.IsError, "a reload failure must not turn a real success into a tool error: %s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	warning, _ := m["publish_warning"].(string)
	require.NotEmpty(t, warning, "expected publish_warning naming the reload failure")
	require.Contains(t, warning, "reload boom")
}

// TestProviderConfigure_DescriptionDisclosesSavedEntryCheck replaces the
// former "Does NOT contact the provider" oracle: omnipus-system-agent FR-031
// makes configure_provider check the SAVED entry with a model listing, so the
// description must say what is checked and what is not proved.
func TestProviderConfigure_DescriptionDisclosesSavedEntryCheck(t *testing.T) {
	deps, _, _ := newProviderTestDeps(t, &config.Config{})
	desc := NewProviderConfigureTool(deps).Description()

	for _, want := range []string{"check the SAVED entry", "model list", "does not prove that a chosen model runs"} {
		if !strings.Contains(desc, want) {
			t.Errorf("Description() must state %q: %q", want, desc)
		}
	}
	if strings.Contains(desc, "Does NOT contact the provider") {
		t.Errorf("Description() still claims no contact although the saved entry is checked: %q", desc)
	}
	if !strings.Contains(desc, "amazon-bedrock") || !strings.Contains(desc, "google") {
		t.Errorf("Description() should name the correct catalog ids for the two known alias traps: %q", desc)
	}
}

// ---- list_providers reports a real status and sees Provider-field-only entries ----

// TestProviderList_StatusReflectsCredentialPresence is a regression test:
// Status was a hardcoded literal "configured" for every entry
// regardless of whether a key was actually stored. It must now be
// key_present when the credential resolves and no_credentials otherwise.
func TestProviderList_StatusReflectsCredentialPresence(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "anthropic", Model: "anthropic/claude", APIKeyRef: "anthropic_API_KEY"},
		{Provider: "openrouter", Model: "openrouter/auto"}, // no ref at all
	}}
	deps, store, _ := newProviderTestDeps(t, cfg)
	require.NoError(t, store.Set("anthropic_API_KEY", "sk-ant"))

	res := NewProviderListTool(deps).Execute(context.Background(), nil)
	require.False(t, res.IsError, "%s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	providers, _ := m["providers"].([]any)
	require.Len(t, providers, 2)

	status := map[string]string{}
	for _, p := range providers {
		pm, _ := p.(map[string]any)
		name, _ := pm["name"].(string)
		s, _ := pm["status"].(string)
		status[name] = s
		if _, present := pm["models_available"]; present {
			t.Errorf("list_providers entry for %q still carries the fabricated models_available field", name)
		}
	}
	require.Equal(t, "key_present", status["anthropic"], "anthropic has a resolvable key")
	require.Equal(t, "no_credentials", status["openrouter"], "openrouter has no ref at all")
}

// TestProviderList_SeesProviderFieldOnlyEntry is a regression test:
// an entry written by configure_provider for a brand-new provider
// carries an explicit Provider field but a bare (non-slash) Model field —
// providerFromModelRef(m.Model) alone can't see it and used to skip it
// entirely. list_providers must use providerNameOf (Provider-field-first)
// so a provider configured this way is not invisible to its own sibling
// tool.
func TestProviderList_SeesProviderFieldOnlyEntry(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "cohere", Model: "cohere"}, // bare Model, exactly what configure_provider writes
	}}
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewProviderListTool(deps).Execute(context.Background(), nil)
	require.False(t, res.IsError, "%s", res.ForLLM)

	m := unmarshalProviderResult(t, res.ForLLM)
	providers, _ := m["providers"].([]any)
	require.Len(t, providers, 1, "provider with a bare Model field must still be visible")
	pm, _ := providers[0].(map[string]any)
	require.Equal(t, "cohere", pm["name"])
}

// TestProviderConfigureThenList_EndToEnd is a regression test: a
// provider configured via configure_provider (which appends a
// Provider-field-only entry for a brand-new provider) must be visible
// afterwards via list_providers — this was the original defect: success,
// then absent from its own sibling list.
func TestProviderConfigureThenList_EndToEnd(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	ref := IssueProviderReferenceForTest(t, deps, "xai", "", "sk-xai-test")
	configureRes := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
		"name": "xai", "api_key_ref": ref,
	}))
	require.False(t, configureRes.IsError, "%s", configureRes.ForLLM)

	listRes := NewProviderListTool(deps).Execute(context.Background(), nil)
	require.False(t, listRes.IsError, "%s", listRes.ForLLM)
	m := unmarshalProviderResult(t, listRes.ForLLM)
	providers, _ := m["providers"].([]any)
	names := map[string]bool{}
	for _, p := range providers {
		pm, _ := p.(map[string]any)
		name, _ := pm["name"].(string)
		names[name] = true
	}
	require.True(t, names["xai"], "xai configured via configure_provider must appear in list_providers")
}

// ---- list_models description discloses the live network call ----

// TestListModels_DescriptionDisclosesLiveCall is a regression test:
// the description previously read like a config read even though Execute
// issues a real HTTP GET per configured provider. It must now disclose the
// live call, the warnings field, and that it doubles as the connectivity
// check test_provider points callers to.
func TestListModels_DescriptionDisclosesLiveCall(t *testing.T) {
	deps, _, _ := newProviderTestDeps(t, &config.Config{})
	desc := NewModelsListTool(deps).Description()

	if !strings.Contains(desc, "live") {
		t.Errorf("Description() must disclose that this makes a live call: %q", desc)
	}
	if !strings.Contains(desc, "warnings") {
		t.Errorf("Description() must document the warnings response field: %q", desc)
	}
	if !strings.Contains(desc, "default_model") {
		t.Errorf("Description() must document the default_model response field: %q", desc)
	}
	if !strings.Contains(desc, "test_provider") {
		t.Errorf("Description() should cross-reference test_provider, which points callers here: %q", desc)
	}
}

// ---- nil-CredStore safety + test_provider UNKNOWN_PROVIDER parity ----
//
// configure_provider and test_provider both called t.deps.CredStore.Get(ref)
// unguarded, unlike list_providers (which already guarded it). Deps.CredStore
// is nil in some test/scaffolding contexts, and configure_provider{name:
// "ollama"} with no api_key (legal for a local provider) still reaches the
// unguarded Get — a real, reachable nil-deref, not just a theoretical one.

// TestProviderConfigure_NilCredStoreLocalProviderNoPanic is the exact
// reachable scenario: a local provider configured with no api_key skips the
// CredStore.Set call entirely but still falls into the api_key_stored
// resolution branch, which used to deref a nil CredStore unconditionally.
func TestProviderConfigure_NilCredStoreLocalProviderNoPanic(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)
	deps.CredStore = nil // simulate an unwired test/scaffolding Deps

	require.NotPanics(t, func() {
		res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
			"name": "ollama",
		}))
		require.False(t, res.IsError, "configure_provider for a local provider should not fail: %s", res.ForLLM)
		m := unmarshalProviderResult(t, res.ForLLM)
		require.Equal(t, false, m["api_key_stored"], "no key was provided and CredStore is nil, so nothing resolves")
	})
}

// TestProviderConfigure_NilCredStoreWithAPIKeyNoPanic covers the same nil
// CredStore with an api_key supplied — the Set call is guarded separately
// from the Get-based api_key_stored resolution this fix targets, but the
// whole call path must still not panic.
func TestProviderConfigure_NilCredStoreWithReferenceRefusesWithoutPanic(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)
	deps.CredStore = nil

	require.NotPanics(t, func() {
		res := NewProviderConfigureTool(deps).Execute(context.Background(), WithCurrentRevisionForTest(NewProviderConfigureTool(deps), map[string]any{
			"name": "ollama", "api_key_ref": "unavailable-reference.v1",
		}))
		require.True(t, res.IsError, "unavailable reference must refuse, not panic or claim selection")
		require.Empty(t, cfg.Providers)
	})
}

// TestProviderTest_NilCredStoreNoPanic verifies test_provider does not panic
// when CredStore is nil, for both a local provider (no key needed, must
// report ok) and a cloud provider (no key resolves, must report error, not
// an IsError tool failure).
func TestProviderTest_NilCredStoreNoPanic(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)
	deps.CredStore = nil

	require.NotPanics(t, func() {
		res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{"name": "ollama"})
		require.False(t, res.IsError, "%s", res.ForLLM)
		m := unmarshalProviderResult(t, res.ForLLM)
		require.Equal(t, "ok", m["status"], "local provider should still be ok with a nil CredStore")
	})

	require.NotPanics(t, func() {
		res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{"name": "openai"})
		require.False(t, res.IsError, "%s", res.ForLLM)
		m := unmarshalProviderResult(t, res.ForLLM)
		require.Equal(t, "error", m["status"], "cloud provider with nil CredStore must report error, not panic")
	})
}

// TestProviderTest_UnknownProviderRejected is a regression test: test_provider
// used to discard catalogProviderLocality's `known` return value, so a
// typo'd/unknown provider name fell through to a generic "credentials not
// found" message instead of the clear UNKNOWN_PROVIDER error
// configure_provider already gives for the identical case.
func TestProviderTest_UnknownProviderRejected(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{
		"name": "totally-not-a-real-provider",
	})
	require.True(t, res.IsError, "expected an UNKNOWN_PROVIDER tool error, got success: %s", res.ForLLM)
	m := unmarshalProviderResult(t, res.ForLLM)
	errBlock, _ := m["error"].(map[string]any)
	require.Equal(t, "UNKNOWN_PROVIDER", errBlock["code"])
}

// TestProviderTest_LegacyAliasRejected proves test_provider now agrees with
// configure_provider on the "bedrock"/"gemini" legacy-alias case (the real
// catalog ids are "amazon-bedrock"/"google") instead of silently reporting a
// generic credentials-not-found error for an id that was never real.
func TestProviderTest_LegacyAliasRejected(t *testing.T) {
	cfg := &config.Config{}
	deps, _, _ := newProviderTestDeps(t, cfg)

	res := NewProviderTestTool(deps).Execute(context.Background(), map[string]any{"name": "bedrock"})
	require.True(t, res.IsError, "expected UNKNOWN_PROVIDER for legacy alias 'bedrock': %s", res.ForLLM)
	m := unmarshalProviderResult(t, res.ForLLM)
	errBlock, _ := m["error"].(map[string]any)
	require.Equal(t, "UNKNOWN_PROVIDER", errBlock["code"])
}
