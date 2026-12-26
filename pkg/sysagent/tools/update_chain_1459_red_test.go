package systools_test

// Failing-first tests for epic #1459: the update_agent read-back chain.
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 13, 14, 36; FR-006, FR-007, FR-008; dataset D-3 + D-3a; BDD-10, BDD-11,
// BDD-12, BDD-22. Every expected value is written in this file from D-3/D-3a,
// never read off the output.
//
// D-3a's catalogue membership is a fixture fact the spec states (D-3 header):
// anthropic offers m1; openai offers m1 AND m2; openrouter offers m3 as a
// configured model with no catalogue model entry; m4 is offered by no provider
// on purpose. The embedded catalogue cannot produce those cells, so
// d3Deps installs a spec-controlled catalogue (providers.SetCatalog with
// catalog.NewCatalog, the tlInstallEffortCatalog precedent) whose membership
// is exactly D-3a's, restored by t.Cleanup. That makes (openai,m1)
// known-and-text-only (accepts_images:false, the D-3a cell) and
// (anthropic,m1) image-capable (true) with the same slug — no conflict.
//
// Spec tests 15, 43 and 44 (the chain read-back failure, the partial
// envelope and the interleaved-change rows) live in
// update_chain_readback_1459_red_test.go; they are written against the
// readAgentChainBack hook
// (agent_chain_result.go::readAgentChainBack) and run untagged with the
// package since the chainreadback1459 build tag was removed; see that
// file's header.
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	d3M1 = "claude-fable-5" // D-3a "m1": catalogue model under anthropic (image) and openai (text-only)
	d3M2 = "gpt-3.5-turbo"  // D-3a "m2": catalogue model under openai, text-only
	d3M3 = "or3-unknown"    // D-3a "m3": openrouter configured offering, no catalogue model entry
	d3M4 = "no-such-m4"     // D-3a "m4": offered by no provider on purpose
)

func d3Row(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models}
}

// d3InstallCatalog installs the D-3a catalogue: exactly the membership the
// spec's D-3 header states, with m1 image-capable on anthropic and text-only
// on openai. Restored by t.Cleanup.
func d3InstallCatalog(t *testing.T) {
	t.Helper()
	model := func(id string, image bool, levels ...string) map[string]any {
		mods := []string{"text"}
		if image {
			mods = append(mods, "image")
		}
		m := map[string]any{"id": id, "name": id, "context_window": 200000, "max_output_tokens": 8192,
			"input_modalities": mods, "tool_call": true, "status": "active"}
		// D-3 row 5 requires reasoning_effort "high" to be accepted for the
		// primary pair, so the fixture publishes those levels on anthropic's
		// m1 (the catalogue's effort source, effort-levels FR-049).
		if len(levels) > 0 {
			m["reasoning"] = map[string]any{"levels": levels, "switch": false}
		}
		return m
	}
	raw, err := json.Marshal(map[string]any{
		"schema_version": "2.0.0", "version": "v2026.12.17.3", "updated_at": "2026-12-17T00:00:00Z", "source": "test-d3",
		"default_resize_limits": map[string]any{"long_edge_px": 2048, "max_bytes": 10485760},
		"providers": []any{
			map[string]any{"id": "anthropic", "name": "Anthropic", "company": "Anthropic", "api": "https://d3.invalid/anthropic",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3.invalid/anthropic"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model(d3M1, true, "low", "high")}},
			map[string]any{"id": "openai", "name": "OpenAI", "company": "OpenAI", "api": "https://d3.invalid/openai",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3.invalid/openai"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model(d3M1, false), model(d3M2, false)}},
			map[string]any{"id": "openrouter", "name": "OpenRouter", "company": "OpenRouter", "api": "https://d3.invalid/openrouter",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3.invalid/openrouter"}},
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

func d3Deps(t *testing.T) (*systools.Deps, *config.Config) {
	t.Helper()
	d3InstallCatalog(t)
	deps, cfg := newTestDeps(t)
	deps.UpdateConfigLocked = cfgfile.UpdateLocked(deps.ConfigPath, deps.GetCfg)
	metadata := append(systools.AllTools(deps), tools.GeneralBuiltinMetadata()...)
	deps.ToolCatalog = func() []tools.Tool { return metadata }
	if err := cfgfile.Save(deps.ConfigPath, cfg); err != nil {
		t.Fatal(err)
	}
	return deps, cfg
}

// d3Fixture is the D-3 before-state: agent Jim at revision r1, pin anthropic +
// d3M1, fallback [openai/d3M2], no stored effort; providers anthropic, openai
// (the default) and openrouter configured, with the D-3a catalogue installed.
func d3Fixture(t *testing.T) (*systools.Deps, *agentstore.Store, string) {
	t.Helper()
	d, cfg := d3Deps(t)
	cfg.Providers = append(cfg.Providers,
		d3Row("anthropic", "", d3M1),
		d3Row("openai", d3M2, d3M1),
		d3Row("openrouter", d3M3),
	)
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Provider: "openai", Model: d3M2}
	jim := config.AgentConfig{ID: "d3worker", Name: "Jim", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: d3M1, Provider: "anthropic"},
		FallbackModels: config.FallbackModelSlice{{Provider: "openai", Model: d3M2}}}
	s := agentstore.New(d.Home)
	st, err := s.CreateState("d3worker", &jim, "Jim soul")
	require.NoError(t, err)
	return d, s, st.Revision
}

// d3RowWant is one expected chain row's facts (D-3a). providerConfigured is
// asserted for every row: D-3a states every resulting row is
// provider_configured: true. effort is the row's effort_options fact
// (contract: required and nullable; nil = expects JSON null, the fixture
// pairs with no served reasoning).
type d3RowWant struct {
	provider string
	model    string
	offered  bool
	images   *bool // nil = expects JSON null (unknown)
	warn     bool
	effort   any
}

func d3Bool(b bool) *bool { return &b }

// d3AnthM1EffortOptions is the contract's effort_options shape for the D-3
// primary pair: "provider_default", then the catalogue's published levels.
// The D-3 fixture publishes levels "low", "high" on anthropic's m1 (D-3 row 5
// stores effort "high" for the primary pair), the model has no switch-only
// flag, and the pinned primary does not ride the default model — so no ""
// (Not set) entry leads.
var d3AnthM1EffortOptions = []any{"provider_default", "low", "high"}

func d3AssertChain(t *testing.T, what string, raw any, want []d3RowWant) {
	t.Helper()
	chain, ok := raw.([]any)
	require.True(t, ok, "%s: model_chain is an array, got %T", what, raw)
	require.Len(t, chain, len(want), "%s: row count", what)
	for i, w := range want {
		row, isMap := chain[i].(map[string]any)
		require.True(t, isMap, "%s row %d is an object", what, i)
		assert.Equal(t, w.provider, row["provider"], "%s row %d: provider", what, i)
		assert.Equal(t, w.model, row["model"], "%s row %d: model", what, i)
		// D-3a header: every resulting row is provider_configured: true.
		assert.Equal(t, true, row["provider_configured"], "%s row %d: provider_configured (D-3a)", what, i)
		// Contract-required nullable cells assert the KEY present first, then
		// the exact value: a bare Nil also accepts the key's omission as the
		// JSON null.
		require.Contains(t, row, "model_offered", "%s row %d: model_offered key present (contract: required)", what, i)
		assert.Equal(t, w.offered, row["model_offered"], "%s row %d: model_offered (D-3a)", what, i)
		require.Contains(t, row, "accepts_images", "%s row %d: accepts_images key present (contract: required)", what, i)
		if w.images == nil {
			assert.Nil(t, row["accepts_images"], "%s row %d: accepts_images unknown (D-3a)", what, i)
		} else {
			assert.Equal(t, *w.images, row["accepts_images"], "%s row %d: accepts_images (D-3a)", what, i)
		}
		// position (contract: required — "primary", or "fallback_<n>" counting
		// from 1 in chain order) and effort_options (contract: required,
		// nullable) are part of every row too (an earlier version of this
		// helper omitted both).
		wantPosition := fmt.Sprintf("fallback_%d", i)
		if i == 0 {
			wantPosition = "primary"
		}
		assert.Equal(t, wantPosition, row["position"],
			"%s row %d: position (contract: primary first, then fallback_<n> in chain order)", what, i)
		require.Contains(t, row, "effort_options", "%s row %d: effort_options key present (contract: required)", what, i)
		if w.effort == nil {
			assert.Nil(t, row["effort_options"],
				"%s row %d: effort_options exactly null (the fixture pair serves no reasoning)", what, i)
		} else {
			assert.Equal(t, w.effort, row["effort_options"],
				"%s row %d: effort_options (contract: provider_default, then the catalogue's published levels)", what, i)
		}
		_, hasWarning := row["warning"]
		assert.Equal(t, w.warn, hasWarning, "%s row %d: warning presence (D-3a)", what, i)
		// The exact key set: the contract's required seven plus the
		// conditional warning (additionalProperties: false). A row count alone
		// cannot tell an omitted nullable key from an unrelated extra key.
		wantKeys := []string{"position", "model", "provider", "provider_configured", "model_offered", "accepts_images", "effort_options"}
		if w.warn {
			wantKeys = append(wantKeys, "warning")
		}
		gotKeys := make([]string, 0, len(row))
		for k := range row {
			gotKeys = append(gotKeys, k)
		}
		assert.ElementsMatch(t, wantKeys, gotKeys,
			"%s row %d: exact key set (contract required + conditional warning, no extras)", what, i)
	}
}

// d3 facts, written from D-3a row by row (never derived from the output).
// effort_options per row: only anthropic/m1 serves reasoning in the D-3
// catalogue (levels "low", "high", no switch); every other pair — a catalogue
// model that does not reason, a configured offering with no catalogue entry,
// a model no provider offers — has exactly null (the contract's null cases).
var (
	d3AnthM1   = d3RowWant{provider: "anthropic", model: d3M1, offered: true, images: d3Bool(true), effort: d3AnthM1EffortOptions}
	d3OpenM1   = d3RowWant{provider: "openai", model: d3M1, offered: true, images: d3Bool(false), warn: true} // D-3a: known text-only; warning present (ambiguity resolved to the default)
	d3OpenM2   = d3RowWant{provider: "openai", model: d3M2, offered: true, images: d3Bool(false)}
	d3OrM3     = d3RowWant{provider: "openrouter", model: d3M3, offered: true, images: nil}
	d3AnthM4   = d3RowWant{provider: "anthropic", model: d3M4, offered: false, images: nil, warn: true}
	d3Before1  = []d3RowWant{d3AnthM1, d3OpenM2}
	d3Row1Want = []d3RowWant{d3AnthM1, d3OpenM2, d3OrM3}
	d3Row2Want = []d3RowWant{d3AnthM1}
	d3Row3Want = []d3RowWant{d3OpenM1, d3OpenM2}
	d3Row4Want = []d3RowWant{d3AnthM4, d3OpenM2}
)

func d3ExecUpdate(t *testing.T, d *systools.Deps, revision string, extra map[string]any) *tools.ToolResult {
	t.Helper()
	args := map[string]any{"id": "d3worker", "revision": revision}
	for k, v := range extra {
		args[k] = v
	}
	return systools.NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"), args)
}

func d3ReplyMap(t *testing.T, r *tools.ToolResult) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.ForLLM), &out), "%s", r.ForLLM)
	return out
}

// d3RunRow runs one D-3 model-related update row: asserts the reply revision
// against r1, the saved values, the reply chain against D-3/D-3a, then the
// following get's revision and chain independently, and only then the
// equality of reply chain and get chain. after, when non-nil, asserts
// additional reply/get facts (e.g. D-3 row 5's effort) on both reads.
func d3RunRow(t *testing.T, args map[string]any, saved func(t *testing.T, s *agentstore.Store), want []d3RowWant, after func(t *testing.T, reply, get map[string]any)) {
	t.Helper()
	d, s, r1 := d3Fixture(t)
	r := d3ExecUpdate(t, d, r1, args)
	require.False(t, r.IsError, "D-3 update must succeed: %s", r.ForLLM)
	reply := d3ReplyMap(t, r)

	newRev, _ := reply["revision"].(string)
	require.NotEmpty(t, newRev)
	require.NotEqual(t, r1, newRev, "the update receipt revision differs from r1")

	if saved != nil {
		saved(t, s)
	}
	chain, hasChain := reply["model_chain"]
	if !hasChain {
		t.Fatal("BLOCKED: update_agent result model_chain not implemented — required by FR-006 / G1 (BDD-10)")
	}
	d3AssertChain(t, "reply", chain, want)

	// D-3 row 5 reads the effort in the following get (FR-006's effort leaf is
	// a top-level field, not part of model_chain), so the read selects BOTH
	// fields the rows assert on; the projection preserves identity keys plus
	// the explicitly selected ones, and the row-5 effort assertion below is
	// then a real read fact, never an accident of the selection.
	get := t8Read(t, d, map[string]any{"id": "d3worker", "fields": []any{"model_chain", "reasoning_effort"}})
	getRev, _ := get["revision"].(string)
	require.Equal(t, newRev, getRev, "the following get reads the saved revision r2")
	d3AssertChain(t, "get", get["model_chain"], want)

	if after != nil {
		after(t, reply, get)
	}
	replyJSON, _ := json.Marshal(reply["model_chain"])
	getJSON, _ := json.Marshal(get["model_chain"])
	assert.JSONEq(t, string(getJSON), string(replyJSON), "with no intervening change the reply chain equals the get chain")
}

func TestUpdateAgent_ModelChange_ReturnsChain(t *testing.T) {
	// Spec test 13 (BDD-10): D-3 rows 1-5. Kills the mutations: stale
	// pre-update chain in the reply, dropped or reordered fallback, wrong
	// primary, a retained previous row fact (D-3a).
	//
	// Every update here publishes activation, refreshing the process-wide
	// credential replacer: the entry capture and exact exit restore scope
	// that write to this test.
	isolateGlobalReplacer(t)
	t.Run("row1 two fallbacks", func(t *testing.T) {
		d3RunRow(t, map[string]any{"fallback_models": []any{
			map[string]any{"provider": "openai", "model": d3M2},
			map[string]any{"provider": "openrouter", "model": d3M3},
		}}, func(t *testing.T, s *agentstore.Store) {
			st, err := s.ReadState("d3worker")
			require.NoError(t, err)
			require.Len(t, st.Agent.FallbackModels, 2)
			assert.Equal(t, config.FallbackModelSlice{
				{Provider: "openai", Model: d3M2}, {Provider: "openrouter", Model: d3M3},
			}, st.Agent.FallbackModels, "fallbacks saved exactly as updated, in order")
		}, d3Row1Want, nil)
	})
	t.Run("row2 clear fallbacks", func(t *testing.T) {
		// D-3 row 2: fallbacks cleared — the chain is the primary pair only.
		d3RunRow(t, map[string]any{"fallback_models": []any{}}, func(t *testing.T, s *agentstore.Store) {
			st, err := s.ReadState("d3worker")
			require.NoError(t, err)
			assert.Empty(t, st.Agent.FallbackModels, "fallbacks cleared")
		}, d3Row2Want, nil)
	})
	t.Run("row3 clear provider pin", func(t *testing.T) {
		// D-3 row 3: provider "" clears the pin; two providers offer m1, so
		// the default provider (openai) is the runtime pick and the primary
		// row carries D-3a's warning (BDD-28, section 4).
		d3RunRow(t, map[string]any{"provider": ""}, func(t *testing.T, s *agentstore.Store) {
			st, err := s.ReadState("d3worker")
			require.NoError(t, err)
			require.NotNil(t, st.Agent.Model)
			assert.Equal(t, "", st.Agent.Model.Provider, "pin cleared")
			assert.Equal(t, d3M1, st.Agent.Model.Primary, "model kept")
		}, d3Row3Want, nil)
	})
	t.Run("row4 model to m4", func(t *testing.T) {
		// D-3 row 4: (anthropic,m4) is known-unoffered — a stale availability
		// fact (model_offered:true retained from the previous state) fails.
		d3RunRow(t, map[string]any{"model": d3M4}, func(t *testing.T, s *agentstore.Store) {
			st, err := s.ReadState("d3worker")
			require.NoError(t, err)
			require.NotNil(t, st.Agent.Model)
			assert.Equal(t, d3M4, st.Agent.Model.Primary, "model saved")
			assert.Equal(t, "anthropic", st.Agent.Model.Provider, "pin and fallbacks unchanged")
		}, d3Row4Want, nil)
	})
	t.Run("row5 effort high", func(t *testing.T) {
		// D-3 row 5: only the effort changes; the chain is the before-state
		// and the effort reads high from BOTH the reply and the get.
		d3RunRow(t, map[string]any{"reasoning_effort": "high"}, func(t *testing.T, s *agentstore.Store) {
			st, err := s.ReadState("d3worker")
			require.NoError(t, err)
			assert.Equal(t, "high", st.Agent.ReasoningEffort, "effort saved")
			require.NotNil(t, st.Agent.Model)
			assert.Equal(t, "anthropic", st.Agent.Model.Provider, "nothing else changed: pin kept")
			assert.Len(t, st.Agent.FallbackModels, 1, "nothing else changed: fallback kept")
		}, d3Before1, func(t *testing.T, reply, get map[string]any) {
			assert.Equal(t, "high", reply["reasoning_effort"], "D-3 row 5: effort high in the reply")
			assert.Equal(t, "high", get["reasoning_effort"], "D-3 row 5: effort high in the get")
		})
	})
}

func TestUpdateAgent_DescriptionOnly_NoChain(t *testing.T) {
	// Spec test 14 (BDD-11, FR-007) + D-3 row 6: a description-only update
	// carries NO model_chain and names get_agent as the pointer. D-3 row 7:
	// a stale revision is refused, nothing saved, no chain.
	// The write publishes activation, refreshing the process-wide replacer:
	// scoped to this test by the entry capture/restore.
	isolateGlobalReplacer(t)
	d, s, r1 := d3Fixture(t)
	r := d3ExecUpdate(t, d, r1, map[string]any{"description": "new description"})
	require.False(t, r.IsError, "%s", r.ForLLM)
	reply := d3ReplyMap(t, r)
	assert.NotContains(t, reply, "model_chain", "no chain for a non-model change")
	msg, _ := reply["message"].(string)
	assert.Contains(t, msg, "get_agent", "FR-007: the reply names get_agent as the pointer to the effective view")

	// D-3 row 7: stale revision refused, no chain, nothing saved.
	st, err := s.ReadState("d3worker")
	require.NoError(t, err)
	path := filepath.Join(d.Home, "entities", "agents", "d3worker.json")
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	stale := d3ExecUpdate(t, d, "revision-that-is-stale", map[string]any{"description": "should not land"})
	require.True(t, stale.IsError, "a stale revision is refused")
	assert.NotContains(t, stale.ForLLM, "model_chain")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a refused update writes nothing")
	_ = st
}

func TestUpdateThenGet_ChainRoundTrip(t *testing.T) {
	// Spec test 36 (integration): real registry, real store. The following
	// get_agent is asserted against the same D-3 expected values and D-3a
	// facts BEFORE it is compared with the reply, so a stale update and a
	// stale get cannot agree by accident.
	// The update publishes activation, refreshing the process-wide replacer:
	// scoped to this test by the entry capture/restore.
	isolateGlobalReplacer(t)
	d, _, r1 := d3Fixture(t)
	reg := tools.NewToolRegistry()
	reg.Register(systools.NewAgentGetTool(d))
	reg.Register(systools.NewAgentUpdateTool(d))

	upd := reg.Execute(tools.WithAgentID(context.Background(), "omnipus"), "update_agent",
		map[string]any{"id": "d3worker", "revision": r1, "fallback_models": []any{
			map[string]any{"provider": "openai", "model": d3M2},
			map[string]any{"provider": "openrouter", "model": d3M3},
		}})
	require.False(t, upd.IsError, "%s", upd.ForLLM)
	reply := d3ReplyMap(t, upd)
	newRev, _ := reply["revision"].(string)
	require.NotEqual(t, r1, newRev)

	want := d3Row1Want
	getRaw := reg.Execute(tools.WithAgentID(context.Background(), "d3worker"), "get_agent",
		map[string]any{"id": "d3worker", "fields": []any{"model_chain"}})
	require.False(t, getRaw.IsError, "%s", getRaw.ForLLM)
	var get map[string]any
	require.NoError(t, json.Unmarshal([]byte(getRaw.ForLLM), &get))
	require.Equal(t, newRev, get["revision"], "persistence was written: the get reads the new revision")
	d3AssertChain(t, "get-first", get["model_chain"], want)

	chain, hasChain := reply["model_chain"]
	if !hasChain {
		t.Fatal("BLOCKED: update_agent result model_chain not implemented — required by FR-006 / G1")
	}
	d3AssertChain(t, "reply", chain, want)
	replyJSON, _ := json.Marshal(reply["model_chain"])
	getJSON, _ := json.Marshal(get["model_chain"])
	assert.JSONEq(t, string(getJSON), string(replyJSON), "reply chain equals the independently asserted get chain")
}
