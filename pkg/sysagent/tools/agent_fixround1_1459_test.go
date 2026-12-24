// Omnipus — System Agent Tool Tests
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

// Review-fix tests for epic #1459 — one test per code-review finding.
// Each test pins one finding with the spec as its oracle and must fail on
// the unfixed code for that finding's reason; the failing run is the proof
// the test can fail. The failing tests go in together with the fix; until
// the fix exists they keep failing.
//
// Lookup-miss — slash primaries report a different model from the runtime
//      (a code-review finding). Pins FR-003/FR-004 (the effective-route
//      contract) and US-2. Provider fix1-p offers only m1, fix1-q offers m2;
//      the stored primary "fix1-p/m1" names no provider and NO configured
//      provider offers the raw slug, so the runtime's own split
//      (providers.ParseModelRef — the function pkg/agent's resolver falls
//      back to when the model-list lookup misses,
//      pkg/agent/model_resolution.go::resolveModelCandidatesFromList, and the
//      same fallback in pkg/providers/fallback.go) yields (fix1-p, m1), then
//      the paired fallback verbatim (a fallback is a (provider, model) pair).
//      The chain row must show the parsed model, never the raw stored slug.
//      Two cases, with and without a paired fallback, and the stored
//      top-level model field stays as saved. This is
//      NOT the approved D-2 rows 16/17 exception: those fixtures configure a
//      provider that offers the raw slug so the lookup HITS; this fixture
//      deliberately makes the lookup MISS.
//
// Mid-save change — the provider baseline is captured after the interval it
//      protects has already begun (a code-review finding). Pins FR-006 /
//      BDD-22. A
//      competing provider-config write that completes between the save and
//      the tool's baseline capture is absorbed into that baseline: the saved
//      and read-back projections compare equal and the tool takes its
//      ordinary success path with no "verification incomplete". The fix binds
//      the snapshot at or before the durable agent write. The competing write
//      here publishes deterministically on the config source — the first read
//      after the tool's first one — a hook, never a sleep (a fixed stop
//      point between save and read-back). Production
//      publication is copy-then-swap (pkg/agent/loop_config.go::
//      mutateConfigLocked), so a completed write IS "the next reader sees the
//      new state"; returning the mutated config from that read models exactly
//      that observation. On the unfixed head the only baseline is captured
//      after the save (agent_update_adr090.go, after mutateRecord returns),
//      so every one of these reads after the tool's first sees the competed
//      state and the change is invisible.
//
// Endpoint-only change — provider changes invisible to the config comparison
//      (a code-review finding). Pins FR-006 / BDD-22. Changing ONLY a
//      provider row's APIBase between the baseline and the read-back is a
//      provider-config change: the agent revision does not move (the revision
//      hashes record and instruction files only), so the reply must say
//      "verification incomplete" with the saved revision — and the endpoint
//      must appear nowhere in the public result (the fix requirement: keep
//      endpoints and key references out of the public result).
//
// Oracle sources (never the code's output): FR-003/FR-004/FR-006 and BDD-22
// of docs/internal/specs/agent-definition-read-1459-spec.md; the findings'
// failure scenarios; providers.ParseModelRef and the rule that a
// paired fallback is taken verbatim. The competing-change fixture facts follow the
// shared D-3 before-state of update_chain_readback_1459_red_test.go (same
// package, tagged build): providers anthropic/openai/openrouter, default
// openai/m2, agent pinned to anthropic/m1 with fallback openai/m2, catalogue
// membership installed in-process and restored by t.Cleanup. Every helper is
// prefixed fix1* so this file and the tagged file compile together.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	fix1M1 = "claude-fable-5"
	fix1M2 = "gpt-3.5-turbo"
	fix1M3 = "or3-unknown"

	// The lookup-miss providers: custom rows, so ProviderConfigured holds without the
	// catalogue, and neither offers the raw slash slug.
	fix1ProviderP    = "fix1-p"
	fix1ProviderQ    = "fix1-q"
	fix1SlashPrimary = fix1ProviderP + "/" + fix1M1

	// The endpoint-only change's endpoints: the only value the competing write changes, and the
	// strings that must never appear in the public reply.
	fix1OldBase = "https://fix1-openai-old.invalid/v1"
	fix1NewBase = "https://fix1-openai-new.invalid/v2"

	// The mid-save competing offering: a new Models entry on the openai row — a real
	// provider-config change the full-provider comparison must see.
	fix1LateOffering = "fix1-late-offering"
)

func fix1Row(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models}
}

// fix1InstallCatalog installs the D-3a catalogue membership in-process and
// restores the previous catalogue via t.Cleanup (the same shape as the tagged
// readback file's installer, so the chain facts never depend on the embedded
// snapshot's contents).
func fix1InstallCatalog(t *testing.T) {
	t.Helper()
	model := func(id string, image bool, levels ...string) map[string]any {
		mods := []string{"text"}
		if image {
			mods = append(mods, "image")
		}
		m := map[string]any{"id": id, "name": id, "context_window": 200000, "max_output_tokens": 8192,
			"input_modalities": mods, "tool_call": true, "status": "active"}
		if len(levels) > 0 {
			m["reasoning"] = map[string]any{"levels": levels, "switch": false}
		}
		return m
	}
	raw, err := json.Marshal(map[string]any{
		"schema_version": "2.0.0", "version": "v2026.12.23.1", "updated_at": "2026-12-23T00:00:00Z", "source": "test-fix1",
		"default_resize_limits": map[string]any{"long_edge_px": 2048, "max_bytes": 10485760},
		"providers": []any{
			map[string]any{"id": "anthropic", "name": "Anthropic", "company": "Anthropic", "api": "https://fix1.invalid/anthropic",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://fix1.invalid/anthropic"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model(fix1M1, true, "low", "high")}},
			map[string]any{"id": "openai", "name": "OpenAI", "company": "OpenAI", "api": "https://fix1.invalid/openai",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://fix1.invalid/openai"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model(fix1M1, false), model(fix1M2, false)}},
			map[string]any{"id": "openrouter", "name": "OpenRouter", "company": "OpenRouter", "api": "https://fix1.invalid/openrouter",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://fix1.invalid/openrouter"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{}},
		},
	})
	require.NoError(t, err)
	cat, err := catalog.NewCatalog(raw)
	require.NoError(t, err)
	old := providers.ProviderCatalog()
	providers.SetCatalog(cat)
	t.Cleanup(func() { providers.SetCatalog(old) })
}

// fix1Revision reads the fixture's starting revision (r1), failing loudly: a
// silent "" return would let a later assert compare against an empty revision.
func fix1Revision(t *testing.T, s *agentstore.Store) string {
	t.Helper()
	st, err := s.ReadState("fix1worker")
	require.NoError(t, err, "fixture: the starting state must be readable")
	require.NotEmpty(t, st.Revision, "fixture: the starting revision is set")
	return st.Revision
}

// fix1ChainFixture builds the shared D-3 before-state for the competing-change
// tests: the anthropic/openai/openrouter rows, the openai row carrying the
// competing endpoint, the
// default model openai/m2, and agent fix1worker pinned to anthropic/m1 with
// the openai/m2 fallback. The Deps wiring is the same as the tagged file's
// fixture (in-place MutateConfig plus the locked config updater), so an
// interleaved config change is visible to the read-back.
func fix1ChainFixture(t *testing.T) (*config.Config, *Deps, *agentstore.Store, string) {
	t.Helper()
	fix1InstallCatalog(t)
	cfg := config.DefaultConfig()
	cfg.Providers = append(cfg.Providers,
		fix1Row("anthropic", "", fix1M1),
		fix1Row("openai", fix1M2, fix1M1),
		fix1Row("openrouter", fix1M3),
	)
	for _, mc := range cfg.Providers {
		if mc.Provider == "openai" {
			mc.APIBase = fix1OldBase
		}
	}
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Provider: "openai", Model: fix1M2}
	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	getCfg := func() *config.Config { return cfg }
	deps := &Deps{
		Home:               home,
		ConfigPath:         configPath,
		GetCfg:             getCfg,
		MutateConfig:       func(fn func(*config.Config) error) error { return fn(cfg) },
		UpdateConfigLocked: cfgfile.UpdateLocked(configPath, getCfg),
	}
	jim := config.AgentConfig{ID: "fix1worker", Name: "Fix1 Jim", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: fix1M1, Provider: "anthropic"},
		FallbackModels: config.FallbackModelSlice{{Provider: "openai", Model: fix1M2}}}
	s := agentstore.New(home)
	_, err := s.CreateState("fix1worker", &jim, "Fix1 Jim soul")
	require.NoError(t, err)
	return cfg, deps, s, fix1Revision(t, s)
}

// fix1SlashFixture builds the lookup-miss scenario: custom providers fix1-p
// (offers only m1) and fix1-q (offers only m2), NO default model, and an
// unpinned agent whose primary is the raw slash slug. No configured provider
// offers the raw slug, so the bare-slug lookup misses and the runtime takes
// the parsed reference — the branch under test, never the D-2 rows 16/17
// lookup-hit exception.
func fix1SlashFixture(t *testing.T, withFallback bool) (*Deps, string) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Providers = append(cfg.Providers,
		&config.ModelConfig{Provider: fix1ProviderP, Custom: true, Model: fix1M1},
		&config.ModelConfig{Provider: fix1ProviderQ, Custom: true, Model: fix1M2},
	)
	home := t.TempDir()
	deps := &Deps{
		Home:       home,
		ConfigPath: filepath.Join(home, "config.json"),
		GetCfg:     func() *config.Config { return cfg },
		MutateConfig: func(fn func(*config.Config) error) error {
			return fn(cfg)
		},
	}
	jim := config.AgentConfig{ID: "fix1slash", Name: "Fix1 Slash", Type: config.AgentTypeCustom,
		Model: &config.AgentModelConfig{Primary: fix1SlashPrimary}}
	if withFallback {
		jim.FallbackModels = config.FallbackModelSlice{{Provider: fix1ProviderQ, Model: fix1M2}}
	}
	s := agentstore.New(home)
	_, err := s.CreateState("fix1slash", &jim, "Fix1 Slash soul")
	require.NoError(t, err)
	st, err := s.ReadState("fix1slash")
	require.NoError(t, err, "fixture: the starting state must be readable")
	return deps, st.Revision
}

// fix1Map decodes the final public tool result (the shape the agent sees).
func fix1Map(t *testing.T, r *tools.ToolResult) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.ForLLM), &out), "%s", r.ForLLM)
	return out
}

// fix1GetChain reads the agent through the real get_agent tool — the view the
// person or agent is shown — asking for the stored model, the effective chain
// and the stored fallbacks.
func fix1GetChain(t *testing.T, d *Deps, id string) map[string]any {
	t.Helper()
	res := NewAgentGetTool(d).Execute(context.Background(),
		map[string]any{"id": id, "fields": []any{"model", "model_chain", "fallback_models"}})
	require.False(t, res.IsError, "the get read succeeds: %s", res.ForLLM)
	return fix1Map(t, res)
}

// fix1Update submits the D-3 row-1 fallback change through the real
// update_agent tool.
func fix1Update(t *testing.T, d *Deps, revision string) *tools.ToolResult {
	t.Helper()
	return NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"id": "fix1worker", "revision": revision, "fallback_models": []any{
			map[string]any{"provider": "openai", "model": fix1M2},
			map[string]any{"provider": "openrouter", "model": fix1M3},
		}})
}

// fix1StoredAPIBase reads the openai row's api_base out of the stored config
// file — the durable side of the competing-write publication control.
func fix1StoredAPIBase(t *testing.T, d *Deps) string {
	t.Helper()
	raw, err := os.ReadFile(d.ConfigPath)
	require.NoError(t, err, "the stored config file exists")
	var stored map[string]any
	require.NoError(t, json.Unmarshal(raw, &stored), "the stored config file decodes")
	rows, ok := stored["providers"].([]any)
	require.True(t, ok, "the stored config file carries providers")
	for _, r := range rows {
		m, _ := r.(map[string]any)
		if id, _ := m["provider"].(string); id == "openai" {
			base, _ := m["api_base"].(string)
			return base
		}
	}
	t.Fatalf("the stored config file has no openai row — the fixture is broken")
	return ""
}

// fix1Envelope asserts the FR-008 envelope fields the
// verification-incomplete reply must keep: the saved id and revision, the
// completed persistence, the actual activation status, the changed fields,
// the explicit code, the explicit partial outcome word and the missing
// verification.
func fix1Envelope(t *testing.T, m map[string]any, savedRevision string) {
	t.Helper()
	assert.Equal(t, "fix1worker", m["id"], "the envelope carries the saved id")
	assert.Equal(t, savedRevision, m["revision"], "the envelope revision is exactly the saved r2")
	assert.Equal(t, "complete", m["persistence_status"],
		"the save completed, so the exact persistence status (ConfigurationPersistenceStatus enum)")
	assert.Equal(t, "not_attempted", m["activation_status"],
		"the envelope carries the exact activation status (ConfigurationActivationStatus enum; no live-reload func is wired)")
	assert.Equal(t, []any{"fallback_models"}, m["changed_fields"], "changed_fields names exactly the update's own change")
	errObj, ok := m["error"].(map[string]any)
	require.True(t, ok, "the reply carries the structured error object")
	assert.Equal(t, "VERIFICATION_INCOMPLETE", errObj["code"], "the explicit verification-incomplete code")
	// FR-008 (spec agent-definition-read-1459-spec.md §12 FR-008), US-3.3
	// (§US-3 scenario 3) and BDD-12: the verification-incomplete envelope's
	// outcome is the explicit PARTIAL word — docs/tools.md's outcome table
	// names it for this exact case ("If that check fails, or the agent or
	// the provider settings changed in between ... the outcome is `partly
	// saved` and `missing_parts` names the read-back") — and MUST NOT read
	// "failed: nothing saved". The product spells the word identically
	// (pkg/tools/change_outcome.go OutcomePartlySaved); the oracle is the
	// spec and the docs.
	outcomeWord, hasOutcome := m["outcome"].(string)
	require.True(t, hasOutcome, "the FR-030 envelope's outcome key is present and a string")
	assert.Equal(t, "partly saved", outcomeWord, "FR-008/BDD-12: the verification-incomplete envelope's outcome is the exact partial word docs/tools.md names")
	assert.NotContains(t, outcomeWord, "failed: nothing saved", "FR-008: the envelope MUST NOT read failed: nothing saved — the change itself was saved")
	assert.NotEqual(t, "working", outcomeWord, "the verification did not pass, so the outcome is never working (docs/tools.md: working means the tool's own check passed)")
	assert.NotEmpty(t, m["missing_parts"], "the envelope names what was not verified")
}

// TestAgentModelChain_GetAgent_LookupMissSlashPrimary_ShowsRuntimeModel
// pins FR-003/FR-004, the effective-route
// contract and US-2: for a lookup-miss slash primary the chain row must show
// the model the runtime's own parser picks — providers.ParseModelRef's split —
// not the raw stored slug, with and without a paired fallback, while the
// stored model field above the chain stays as saved.
func TestAgentModelChain_GetAgent_LookupMissSlashPrimary_ShowsRuntimeModel(t *testing.T) {
	// The oracle is the runtime's own split function, called here on the same
	// stored slug: pkg/agent's resolver falls back to providers.ParseModelRef
	// when the model-list lookup misses (resolveModelCandidatesFromList, and
	// the same fallback in pkg/providers/fallback.go), so the runtime chain
	// for this fixture is (fix1-p, m1) — plus the paired fallback verbatim.
	ref := providers.ParseModelRef(fix1SlashPrimary, "")
	require.NotNil(t, ref, "fixture: the slash primary parses")
	require.Equal(t, fix1ProviderP, ref.Provider, "fixture: the slash splits to the provider half")
	require.Equal(t, fix1M1, ref.Model, "fixture: the slash splits to the model half")

	t.Run("with a paired fallback", func(t *testing.T) {
		d, _ := fix1SlashFixture(t, true)
		m := fix1GetChain(t, d, "fix1slash")
		// The stored model above the chain stays as saved.
		assert.Equal(t, fix1SlashPrimary, m["model"], "the stored model field stays the saved slug")
		rows, ok := m["model_chain"].([]any)
		require.True(t, ok, "model_chain is an array")
		require.Len(t, rows, 2, "the primary and the one paired fallback")
		row1, ok := rows[0].(map[string]any)
		require.True(t, ok, "chain row 1 is an object")
		assert.Equal(t, ref.Provider, row1["provider"],
			"the effective primary row shows the provider the runtime parses")
		assert.Equal(t, ref.Model, row1["model"],
			"the effective primary row shows the model the runtime picks (the split name), not the raw stored slug")
		assert.Equal(t, true, row1["provider_configured"], "the parsed provider is configured")
		assert.Equal(t, true, row1["model_offered"],
			"model_offered is a fact about the DISPLAYED model (m1), which fix1-p offers")
		row2, ok := rows[1].(map[string]any)
		require.True(t, ok, "chain row 2 is an object")
		assert.Equal(t, fix1ProviderQ, row2["provider"],
			"a paired fallback is taken verbatim: the provider half")
		assert.Equal(t, fix1M2, row2["model"],
			"a paired fallback is taken verbatim: the model half")
		assert.Equal(t, true, row2["provider_configured"], "the fallback provider is configured")
		assert.Equal(t, true, row2["model_offered"], "the fallback model is offered by its provider")
	})

	t.Run("without a paired fallback", func(t *testing.T) {
		d, _ := fix1SlashFixture(t, false)
		m := fix1GetChain(t, d, "fix1slash")
		assert.Equal(t, fix1SlashPrimary, m["model"], "the stored model field stays the saved slug")
		rows, ok := m["model_chain"].([]any)
		require.True(t, ok, "model_chain is an array")
		require.Len(t, rows, 1, "the primary alone")
		row1, ok := rows[0].(map[string]any)
		require.True(t, ok, "chain row 1 is an object")
		assert.Equal(t, ref.Provider, row1["provider"],
			"the effective primary row shows the provider the runtime parses")
		assert.Equal(t, ref.Model, row1["model"],
			"the effective primary row shows the model the runtime picks (the split name), not the raw stored slug")
		assert.Equal(t, true, row1["provider_configured"], "the parsed provider is configured")
		assert.Equal(t, true, row1["model_offered"],
			"model_offered is a fact about the DISPLAYED model (m1), which fix1-p offers")
		assert.Equal(t, []any{}, m["fallback_models"], "no fallbacks: the stored fallback list is empty (US-2.3)")
	})
}

// TestUpdateAgent_ConfigChangeBeforeBaselineCapture_VerificationIncomplete
// pins FR-006 / BDD-22: a provider-config
// change that completes between the save and the tool's baseline capture is
// still a change between the save and the read-back — the reply must be the
// verification-incomplete envelope with the saved revision, never the
// ordinary success path.
func TestUpdateAgent_ConfigChangeBeforeBaselineCapture_VerificationIncomplete(t *testing.T) {
	cfg, d, s, r1 := fix1ChainFixture(t)
	// The deterministic stop point (a hook, not time): the
	// competing write publishes on the config source's first read after the
	// tool's first one. Production publication is copy-then-swap, so a
	// completed write IS "the next reader sees the new state" — the mutation
	// before the return models exactly that observation, wherever the tool's
	// baseline capture sits.
	calls, competed := 0, 0
	d.GetCfg = func() *config.Config {
		calls++
		if calls > 1 && competed == 0 {
			competed = 1
			for _, mc := range cfg.Providers {
				if mc.Provider == "openai" {
					mc.Models = append(mc.Models, fix1LateOffering)
				}
			}
		}
		return cfg
	}
	res := fix1Update(t, d, r1)
	// Fixture controls: a silent stub or a single read would hide the window.
	require.Equal(t, 1, competed, "fixture control: the competing write published exactly once")
	require.Greater(t, calls, 1, "fixture control: the tool read the config source again after its first read (the baseline capture and the read-back)")
	liveHas := false
	for _, mc := range d.GetCfg().Providers {
		if mc.Provider == "openai" {
			for _, m := range mc.Models {
				if m == fix1LateOffering {
					liveHas = true
				}
			}
		}
	}
	require.True(t, liveHas, "publication control: the live config the read-back reads carries the competing offering")
	// The update itself saved: the save is durable whatever the verification
	// outcome, so the envelope reports the saved revision, not a refusal.
	final, err := s.ReadState("fix1worker")
	require.NoError(t, err, "fixture read-back: the saved state is readable")
	require.NotEqual(t, r1, final.Revision, "fixture control: the update saved (the revision moved past r1)")
	require.Equal(t, config.FallbackModelSlice{
		{Provider: "openai", Model: fix1M2},
		{Provider: "openrouter", Model: fix1M3},
	}, final.Agent.FallbackModels, "fixture control: exactly the submitted fallback pair is stored")
	// The requirement (FR-006 / BDD-22).
	require.True(t, res.IsError,
		"FR-006/BDD-22: a provider-config change that completes before the baseline is captured is still a change between the save and the read-back — the reply must be the verification-incomplete error, not the ordinary success path")
	assert.Contains(t, res.ForLLM, "verification incomplete",
		"BDD-22: the answer says verification incomplete")
	fix1Envelope(t, fix1Map(t, res), final.Revision)
}

// TestUpdateAgent_EndpointOnlyProviderChange_VerificationIncomplete
// pins FR-006 / BDD-22: an endpoint-only provider
// change between the baseline and the read-back is invisible to a revision
// check (the revision hashes record and instruction files only) and must be
// caught by the provider-config comparison; the endpoint stays out of the
// public result.
func TestUpdateAgent_EndpointOnlyProviderChange_VerificationIncomplete(t *testing.T) {
	_, d, s, r1 := fix1ChainFixture(t)
	// The deterministic window (the existing readAgentChainBack seam, same
	// shape as the tagged file's interleave wrapper): capture the saved state,
	// publish the competing write, then run the real read-back — so the
	// read-back provably runs after the compete, and the comparison the tool
	// makes reads the competed config.
	hits, competeErr := 0, error(nil)
	var savedRev string
	old := readAgentChainBack
	readAgentChainBack = func(st *agentstore.Store, id string) (*agentstore.State, error) {
		hits++
		captured, err := old(st, id)
		if err == nil {
			savedRev = captured.Revision
		}
		// The competing write changes ONLY the openai row's endpoint: durable
		// in config.json through the real stored-view path, and published
		// into the live in-memory view through MutateConfig. Provider, model,
		// models and custom stay untouched — the exact endpoint-only scenario.
		if _, err := d.UpdateConfigLocked(func(m map[string]any) error {
			rows, _ := m["providers"].([]any)
			for _, r := range rows {
				row, _ := r.(map[string]any)
				if rowID, _ := row["provider"].(string); rowID == "openai" {
					row["api_base"] = fix1NewBase
				}
			}
			return nil
		}); err != nil {
			competeErr = err
		}
		if competeErr == nil {
			competeErr = d.MutateConfig(func(c *config.Config) error {
				for _, mc := range c.Providers {
					if mc.Provider == "openai" {
						mc.APIBase = fix1NewBase
					}
				}
				return nil
			})
		}
		return old(st, id)
	}
	t.Cleanup(func() { readAgentChainBack = old })
	res := fix1Update(t, d, r1)
	// Fixture controls.
	require.Equal(t, 1, hits, "hook-hit control: exactly one chain read-back attempt")
	require.NoError(t, competeErr, "fixture control: the interleaved endpoint change applied cleanly")
	require.NotEmpty(t, savedRev, "fixture control: the saved state was captured inside the window")
	assert.Equal(t, fix1NewBase, fix1StoredAPIBase(t, d),
		"publication control: the competing endpoint change reached the stored config file")
	liveNew := false
	for _, mc := range d.GetCfg().Providers {
		if mc.Provider == "openai" && mc.APIBase == fix1NewBase {
			liveNew = true
		}
	}
	require.True(t, liveNew, "publication control: the live config view the read-back reads carries the new endpoint")
	// The update itself saved (the revision moved; the endpoint change moves
	// NO revision — the record hashes only record and instruction files).
	final, err := s.ReadState("fix1worker")
	require.NoError(t, err, "fixture read-back: the saved state is readable")
	require.NotEqual(t, r1, final.Revision, "fixture control: the update saved (the revision moved past r1)")
	require.Equal(t, savedRev, final.Revision,
		"fixture control: the endpoint change moved no revision — the mismatch the comparison must catch is in the config itself")
	require.Equal(t, config.FallbackModelSlice{
		{Provider: "openai", Model: fix1M2},
		{Provider: "openrouter", Model: fix1M3},
	}, final.Agent.FallbackModels, "fixture control: exactly the submitted fallback pair is stored")
	// The requirement (FR-006 / BDD-22).
	require.True(t, res.IsError,
		"FR-006/BDD-22: an endpoint-only provider change between the baseline and the read-back is a provider-config change — the reply must be the verification-incomplete error, not the ordinary success path")
	assert.Contains(t, res.ForLLM, "verification incomplete",
		"BDD-22: the answer says verification incomplete")
	fix1Envelope(t, fix1Map(t, res), final.Revision)
	// The fix requirement: keep endpoints and key references out of the
	// public result — neither the old nor the new address may appear.
	assert.NotContains(t, res.ForLLM, fix1OldBase, "the old endpoint stays out of the public result")
	assert.NotContains(t, res.ForLLM, fix1NewBase, "the new endpoint stays out of the public result")
}
