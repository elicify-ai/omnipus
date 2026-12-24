package agent

// Failing-first tests for epic #1459: the model_chain parity rule.
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 11, 12 and 40; section 2.1 (parity includes a bare primary that two
// providers offer, shown as the runtime picks it, and keeps the prefix strip
// a labelled exception); dataset D-2;
// FR-003, FR-004 + FR-005. The oracles are D-2's written Reader and Runtime
// columns and switchCandidates (effort_pair_switch.go::switchCandidates) —
// never the reader's own output.
//
// Reader and runtime fixtures are independent (spec 2.1 rule 1): d2ReaderCase
// and d2RuntimeCase are two separately written literal tables, and neither
// derives any row from the other. A drift between them cannot hide, because
// both sides are also asserted against the D-2 table literals (test 40 pins
// the runtime lists against the Runtime column while the reader rows are
// pinned against the Reader column).
//
// Row facts (provider_configured / model_offered / accepts_images) are
// deterministic through a test-controlled provider catalogue
// (providers.SetCatalog, the tlInstallEffortCatalog precedent): D-2 does not
// pin catalogue membership, so the fixture defines it — anthropic knows m1 as
// image-capable, openai knows m2 as text-only, openrouter carries no catalogue
// model entries, and every other slug is unknown to it (FR-003: unknown
// capability is JSON null). The runtime resolver consults the catalogue only
// inside modelresolve.ProviderOffers for models that no cfg row pins or lists;
// the D-2 bare-model rows (6, 7, 8) are offered via their cfg rows' Models
// lists, so the controlled catalogue does not move any runtime expectation.
//
// Warning wording: D-2 quotes exactly two warning strings ("no model set" on
// row 4, "not paired" on row 12) and names the duplicate labels descriptively
// ("duplicate of the primary", "duplicate of an earlier fallback",
// "duplicate (case only)"). The remaining warning wordings are pinned by the
// contract's own warning examples and by spec section 4: "has no configured
// provider" for the diagnostic row 2 (AgentModelChainEntry.yaml warning),
// "is not offered by provider" for the unknown-model row 5 (same contract
// example + section 4's "warning with the model string as stored"), the
// provider-resolution explanation for the ambiguity row 7 (section 4: "a
// warning that names no secret", O-9(a)) — whose no-secret half is asserted
// negatively with a planted key reference no row may echo — and "no model
// set" for both empty-model rows 4 and 18 (US-2.4 / section 4). A nil config
// is outside the parity domain (reader-only tests live in pkg/sysagent/tools).
import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- fixture types (per D-2 row) ----

type chainD2Case struct {
	id      string
	primary string                 // model.primary ("" = unset)
	pin     string                 // model.provider
	fbs     []config.FallbackModel // modern paired fallbacks
	legacy  []string               // legacy model.fallbacks
	def     config.DefaultModel    // agents.defaults.default_model
	rows    []*config.ModelConfig  // the complete configured-provider list
}

func d2Row(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models}
}

// d2RowKeyed is d2Row whose row also carries a key REFERENCE plant (the
// row-7 fixture only): the parity oracle must never see it echoed anywhere,
// so section 4's "a warning that names no secret" has a concrete negative.
func d2RowKeyed(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models,
		APIKeyRef: "PLANT-D2-KEYREF-r7"}
}

func d2CustomRow(provider, model string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Custom: true, Protocol: "openai-compatible", APIBase: "https://d2-fixture.invalid"}
}

// d2Cfg replaces the provider list wholesale (DefaultConfig seeds template
// rows keyed by catalog ids; the parity fixtures define the full list D-2
// names and nothing else).
func d2Cfg(c chainD2Case) *config.Config {
	cfg := config.DefaultConfig()
	cfg.Providers = append([]*config.ModelConfig(nil), c.rows...)
	cfg.Agents.Defaults.DefaultModel = c.def
	return cfg
}

func d2AgentCfg(c chainD2Case) *config.AgentConfig {
	a := &config.AgentConfig{ID: c.id, Name: "D2 " + c.id, Type: config.AgentTypeCustom}
	if c.primary != "" || c.pin != "" || len(c.legacy) > 0 {
		a.Model = &config.AgentModelConfig{Primary: c.primary, Provider: c.pin, Fallbacks: c.legacy}
	}
	a.FallbackModels = c.fbs
	return a
}

// d2InstallTestCatalog swaps in the fixture's catalogue for the duration of
// one test (restored by t.Cleanup), so every row fact is a fixture fact and
// never depends on the shipped snapshot.
func d2InstallTestCatalog(t *testing.T) {
	t.Helper()
	model := func(id string, image bool) map[string]any {
		mods := []string{"text"}
		if image {
			mods = append(mods, "image")
		}
		return map[string]any{"id": id, "name": id, "context_window": 128000, "max_output_tokens": 8192,
			"input_modalities": mods, "tool_call": true, "status": "active"}
	}
	raw, err := json.Marshal(map[string]any{
		"schema_version": "2.0.0", "version": "v2026.12.17", "updated_at": "2026-12-17T00:00:00Z", "source": "test",
		"default_resize_limits": map[string]any{"long_edge_px": 2048, "max_bytes": 10485760},
		"providers": []any{
			map[string]any{"id": "anthropic", "name": "Anthropic", "company": "Anthropic", "api": "https://d2.invalid/anthropic",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d2.invalid/anthropic"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model("m1", true)}},
			map[string]any{"id": "openai", "name": "OpenAI", "company": "OpenAI", "api": "https://d2.invalid/openai",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d2.invalid/openai"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model("m2", false)}},
			map[string]any{"id": "openrouter", "name": "OpenRouter", "company": "OpenRouter", "api": "https://d2.invalid/openrouter",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d2.invalid/openrouter"}},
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

// ---- runtime side: the existing runtime resolver as the oracle, inputs per spec 2.1's table ----

func d2RuntimePairs(t *testing.T, c chainD2Case) [][2]string {
	t.Helper()
	cfg := d2Cfg(c)
	a := d2AgentCfg(c)
	defaults := &cfg.Agents.Defaults
	inst := &AgentInstance{FallbackModels: modelresolve.AgentFallbackModels(a)}
	cands := switchCandidates(cfg, modelresolve.AgentPrimaryProvider(a, defaults), modelresolve.AgentPrimaryModel(a, defaults), inst)
	out := make([][2]string, 0, len(cands))
	for _, cand := range cands {
		out = append(out, [2]string{cand.Provider, cand.Model})
	}
	return out
}

// ---- reader side: get_agent model_chain through the real tool ----

func d2ReaderRows(t *testing.T, c chainD2Case) []map[string]any {
	t.Helper()
	cfg := d2Cfg(c)
	a := d2AgentCfg(c)
	d := &systools.Deps{Home: t.TempDir(), GetCfg: func() *config.Config { return cfg }}
	_, err := agentstore.New(d.Home).CreateState(a.ID, a, "")
	require.NoError(t, err)
	r := systools.NewAgentGetTool(d).Execute(tools.WithAgentID(context.Background(), a.ID),
		map[string]any{"id": a.ID, "fields": []any{"model_chain"}})
	require.False(t, r.IsError, "%s", r.ForLLM)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.ForLLM), &out))
	raw, ok := out["model_chain"].([]any)
	require.True(t, ok, "model_chain missing from get_agent output: %v", out)
	rows := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, isMap := item.(map[string]any)
		require.True(t, isMap, "chain row is an object, got %T", item)
		rows = append(rows, m)
	}
	return rows
}

// ---- READER fixture table: D-2 rows written out row by row (spec 2.1 rule
// 1). Each literal is this side's own copy of the D-2 row; the runtime table
// below is written separately and is never derived from these. ----

func d2ReaderCase(n int) chainD2Case {
	id := fmt.Sprintf("d2rd%d", n)
	switch n {
	case 1:
		// D-2 row 1: pin anthropic m1, fallbacks openai/m2 + openrouter/m3.
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "m2"}, {Provider: "openrouter", Model: "m3"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1"), d2Row("openai", "m2"), d2Row("openrouter", "m3")}}
	case 2:
		// D-2 row 2: unconfigured provider acme is a diagnostic row, not an exclusion.
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "acme", Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 3:
		// D-2 row 3: no fallbacks.
		return chainD2Case{id: id, primary: "m1", pin: "anthropic", rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 4:
		// D-2 row 4: provider pin without a model, no default model.
		return chainD2Case{id: id, pin: "openai", rows: []*config.ModelConfig{d2Row("openai", "m2")}}
	case 5:
		// D-2 row 5: unknown model on a configured provider.
		return chainD2Case{id: id, primary: "no-such", pin: "openai", rows: []*config.ModelConfig{d2Row("openai", "m2")}}
	case 6:
		// D-2 row 6: bare m1 offered by exactly one provider, which is the default.
		return chainD2Case{id: id, primary: "m1", def: config.DefaultModel{Provider: "openai", Model: "m2"},
			rows: []*config.ModelConfig{d2Row("openai", "m2", "m1")}}
	case 7:
		// D-2 row 7: bare m1 offered by two providers, default provider set (O-9(a) B).
		// The two offering rows carry a key-reference plant (d2RowKeyed), so the
		// row's "warning that names no secret" (section 4) has a negative.
		return chainD2Case{id: id, primary: "m1", def: config.DefaultModel{Provider: "openai", Model: "d0"},
			rows: []*config.ModelConfig{d2RowKeyed("openai", "d0", "m1"), d2RowKeyed("anthropic", "a0", "m1")}}
	case 8:
		// D-2 row 8: bare m1 offered by exactly one provider P, default D is another.
		return chainD2Case{id: id, primary: "m1", def: config.DefaultModel{Provider: "openai", Model: "d0"},
			rows: []*config.ModelConfig{d2Row("anthropic", "a0", "m1"), d2Row("openai", "d0")}}
	case 9:
		// D-2 row 9: fallback duplicates the primary.
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "anthropic", Model: "m1"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 10:
		// D-2 row 10: fallback duplicates an earlier fallback.
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "m2"}, {Provider: "openai", Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1"), d2Row("openai", "m2")}}
	case 11:
		// D-2 row 11: case-only duplicate (the dedup key lowercases the slug).
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "GPT-Y"}, {Provider: "openai", Model: "gpt-y"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1"), d2Row("openai", "m2")}}
	case 12:
		// D-2 row 12: fallback model with no provider (unpaired).
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 13:
		// D-2 row 13: legacy model.fallbacks only (unpaired entries).
		return chainD2Case{id: id, primary: "m1", pin: "anthropic", legacy: []string{"m2"},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 14:
		// D-2 row 14: modern paired list and legacy list both set (modern replaces).
		return chainD2Case{id: id, primary: "m1", pin: "anthropic", legacy: []string{"m9"},
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1"), d2Row("openai", "m2")}}
	case 15:
		// D-2 row 15: slash inside a pinned slug is data.
		return chainD2Case{id: id, primary: "z-ai/glm-5.2", pin: "openrouter",
			rows: []*config.ModelConfig{d2Row("openrouter", "z-ai/glm-5.2")}}
	case 16:
		// D-2 row 16: unpinned slug starting with its provider prefix (O-9(b) A).
		return chainD2Case{id: id, primary: "p/m1", rows: []*config.ModelConfig{d2CustomRow("p", "p/m1")}}
	case 17:
		// D-2 row 17: the same prefixed slug with a paired fallback.
		return chainD2Case{id: id, primary: "p/m1",
			fbs:  []config.FallbackModel{{Provider: "q", Model: "m2"}},
			rows: []*config.ModelConfig{d2CustomRow("p", "p/m1"), d2CustomRow("q", "m2")}}
	case 18:
		// D-2 row 18: empty primary, no default, one paired fallback.
		return chainD2Case{id: id,
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("openai", "m2")}}
	}
	panic("unknown D-2 reader row")
}

// ---- RUNTIME fixture table: written separately from the reader table (spec
// 2.1 rule 1). Same D-2 rows, independently stated. ----

func d2RuntimeCase(n int) chainD2Case {
	id := fmt.Sprintf("d2rt%d", n)
	switch n {
	case 1:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "m2"}, {Provider: "openrouter", Model: "m3"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1"), d2Row("openai", "m2"), d2Row("openrouter", "m3")}}
	case 2:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "acme", Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 3:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic", rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 4:
		return chainD2Case{id: id, pin: "openai", rows: []*config.ModelConfig{d2Row("openai", "m2")}}
	case 5:
		return chainD2Case{id: id, primary: "no-such", pin: "openai", rows: []*config.ModelConfig{d2Row("openai", "m2")}}
	case 6:
		return chainD2Case{id: id, primary: "m1", def: config.DefaultModel{Provider: "openai", Model: "m2"},
			rows: []*config.ModelConfig{d2Row("openai", "m2", "m1")}}
	case 7:
		return chainD2Case{id: id, primary: "m1", def: config.DefaultModel{Provider: "openai", Model: "d0"},
			rows: []*config.ModelConfig{d2RowKeyed("openai", "d0", "m1"), d2RowKeyed("anthropic", "a0", "m1")}}
	case 8:
		return chainD2Case{id: id, primary: "m1", def: config.DefaultModel{Provider: "openai", Model: "d0"},
			rows: []*config.ModelConfig{d2Row("anthropic", "a0", "m1"), d2Row("openai", "d0")}}
	case 9:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "anthropic", Model: "m1"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 10:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "m2"}, {Provider: "openai", Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1"), d2Row("openai", "m2")}}
	case 11:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "GPT-Y"}, {Provider: "openai", Model: "gpt-y"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1"), d2Row("openai", "m2")}}
	case 12:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic",
			fbs:  []config.FallbackModel{{Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 13:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic", legacy: []string{"m2"},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1")}}
	case 14:
		return chainD2Case{id: id, primary: "m1", pin: "anthropic", legacy: []string{"m9"},
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("anthropic", "m1"), d2Row("openai", "m2")}}
	case 15:
		return chainD2Case{id: id, primary: "z-ai/glm-5.2", pin: "openrouter",
			rows: []*config.ModelConfig{d2Row("openrouter", "z-ai/glm-5.2")}}
	case 16:
		return chainD2Case{id: id, primary: "p/m1", rows: []*config.ModelConfig{d2CustomRow("p", "p/m1")}}
	case 17:
		return chainD2Case{id: id, primary: "p/m1",
			fbs:  []config.FallbackModel{{Provider: "q", Model: "m2"}},
			rows: []*config.ModelConfig{d2CustomRow("p", "p/m1"), d2CustomRow("q", "m2")}}
	case 18:
		return chainD2Case{id: id,
			fbs:  []config.FallbackModel{{Provider: "openai", Model: "m2"}},
			rows: []*config.ModelConfig{d2Row("openai", "m2")}}
	}
	panic("unknown D-2 runtime row")
}

// ---- pair helpers ----

func d2RowPair(row map[string]any) [2]string {
	p, _ := row["provider"].(string)
	m, _ := row["model"].(string)
	return [2]string{p, m}
}

func d2RowPairs(rows []map[string]any) [][2]string {
	out := make([][2]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, d2RowPair(row))
	}
	return out
}

// d2Exclusion returns the documented exclusion reason of a reader row, or
// "": duplicate (incl. case-only), unpaired, empty model — the three
// documented classes (spec section 2.1, "Excluded rows (duplicate, unpaired,
// empty model)"). The quoted D-2 warning strings ("no model set", "not
// paired") and the descriptive duplicate labels are the class markers. An
// unconfigured provider is a diagnostic row, never an exclusion (FR-004).
func d2Exclusion(row map[string]any) string {
	w, _ := row["warning"].(string)
	switch {
	case strings.Contains(w, "duplicate"):
		return "duplicate"
	case strings.Contains(w, "not paired"):
		return "unpaired"
	case strings.Contains(w, "no model set"):
		return "empty model"
	}
	return ""
}

// d2Routable drops only labelled exclusion rows (spec 2.1 rule 3: never a
// silent filter — every dropped row must carry its label).
func d2Routable(t *testing.T, rows []map[string]any) [][2]string {
	t.Helper()
	out := make([][2]string, 0, len(rows))
	for _, row := range rows {
		if d2Exclusion(row) != "" {
			continue
		}
		out = append(out, d2RowPair(row))
	}
	return out
}

func assertPairsEqual(t *testing.T, what string, got, want [][2]string) {
	t.Helper()
	require.Len(t, got, len(want), "%s: row count", what)
	for i := range want {
		assert.Equal(t, want[i], got[i], "%s: pair %d", what, i)
	}
}

// TestModelChainParity_SwitchCandidates is spec test 11 (BDD-05/06/28): for
// D-2 rows 1-15 and 18 the reader's routable rows equal switchCandidates'
// ordered list exactly; rows 16 and 17 are the O-9(b) labelled exception,
// asserted as exact separate lists (they are NOT required equal).
func TestModelChainParity_SwitchCandidates(t *testing.T) {
	d2InstallTestCatalog(t)
	parity := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 18}
	for _, n := range parity {
		t.Run(fmt.Sprintf("row%d", n), func(t *testing.T) {
			rows := d2ReaderRows(t, d2ReaderCase(n))
			runtime := d2RuntimePairs(t, d2RuntimeCase(n))
			got := d2Routable(t, rows)
			assertPairsEqual(t, fmt.Sprintf("D-2 row %d parity", n), got, runtime)
		})
	}

	t.Run("row16_prefix_strip_labelled_exception", func(t *testing.T) {
		// O-9(b) settled A: the reader shows the slug as stored (p, p/m1);
		// the runtime strips the provider prefix (p, m1). Both lists are
		// asserted exactly; they are deliberately NOT equal (follow-up F-1).
		rows := d2ReaderRows(t, d2ReaderCase(16))
		assertPairsEqual(t, "D-2 row 16 reader", d2RowPairs(rows), [][2]string{{"p", "p/m1"}})
		assertPairsEqual(t, "D-2 row 16 runtime", d2RuntimePairs(t, d2RuntimeCase(16)), [][2]string{{"p", "m1"}})
	})
	t.Run("row17_prefix_retained_with_fallbacks", func(t *testing.T) {
		// D-2 row 17: with a paired fallback the runtime retains the prefix;
		// both complete lists agree here (the difference from row 16 is F-1).
		rows := d2ReaderRows(t, d2ReaderCase(17))
		assertPairsEqual(t, "D-2 row 17 reader", d2RowPairs(rows), [][2]string{{"p", "p/m1"}, {"q", "m2"}})
		assertPairsEqual(t, "D-2 row 17 runtime", d2RuntimePairs(t, d2RuntimeCase(17)), [][2]string{{"p", "p/m1"}, {"q", "m2"}})
	})
}

// TestModelChainParity_ExclusionsOneToOne is spec test 12: for the
// duplicate (incl. case-only) and unpaired rows and both empty-model rows,
// every reader exclusion carries its documented reason and matches exactly
// one runtime omission (FR-003). Runtime totals are the D-2 Runtime
// column: row 11 keeps the primary plus the FIRST-stored spelling of the
// case-insensitively unique fallback (the spec's storage-to-output table:
// the later one is the duplicate), so its ordered runtime list has 2 pairs,
// not 1.
func TestModelChainParity_ExclusionsOneToOne(t *testing.T) {
	d2InstallTestCatalog(t)
	for _, tc := range []struct {
		n          int
		slug       string
		reason     string
		runtimeLen int
	}{
		{4, "empty_model", "empty model", 0}, {9, "dup_primary", "duplicate", 1},
		{10, "dup_fallback", "duplicate", 2}, {11, "dup_case_only", "duplicate", 2},
		{12, "unpaired", "unpaired", 1}, {13, "legacy_unpaired", "unpaired", 1},
		{18, "empty_primary", "empty model", 1},
	} {
		t.Run(fmt.Sprintf("row%d_%s", tc.n, tc.slug), func(t *testing.T) {
			rows := d2ReaderRows(t, d2ReaderCase(tc.n))
			runtime := d2RuntimePairs(t, d2RuntimeCase(tc.n))
			require.Len(t, runtime, tc.runtimeLen, "runtime omission count (D-2 Runtime column)")
			excluded := 0
			var reasons []string
			for _, row := range rows {
				if r := d2Exclusion(row); r != "" {
					excluded++
					reasons = append(reasons, r)
					assert.Equal(t, tc.reason, r, "exclusion row %v carries its documented reason", d2RowPair(row))
				}
			}
			assert.Equal(t, len(rows)-len(d2Routable(t, rows)), excluded, "no row dropped silently")
			assert.Equal(t, tc.runtimeLen, len(rows)-excluded,
				"each exclusion reason matches exactly one runtime omission: %d reader rows, %d excluded (%v), %d runtime", len(rows), excluded, reasons, tc.runtimeLen)
		})
	}
}

// d2Fact is one row-fact cell: d2Skip = D-2 pins no fact for this cell (the
// row's comment names why); d2Yes/d2No = exact boolean; d2Null = JSON null
// (unknown, FR-003).
type d2Fact int

const (
	d2Skip d2Fact = iota
	d2Yes
	d2No
	d2Null
)

// d2Want is one expected reader row: the D-2 Reader column pair plus the row
// facts the contract (AgentModelChainEntry.yaml) and the fixture catalogue
// pin. Every cell of every row is set: a cell is an exact boolean, JSON null
// (the contract's unknown), or — for provider — an exact string or JSON null
// ("null when it cannot be resolved"; the contract marks provider required
// AND nullable). There is no skip: a cell D-2 does not pin is still
// determined by the contract + fixture (see the per-row comments).
// position is the contract's required key ("primary" or "fallback_<n>").
// providerNull asserts the key PRESENT and the value exactly JSON null — the
// strict unresolvable-provider shape (rows 12/13's unpaired fallbacks and
// row 18's empty primary; see the row-18 comment for the contract's null
// shape).
// warnSub/warnAlso are required warning substrings (a D-2-quoted string, a
// contract warning example, or a spec-section-4 requirement); warnNot are
// substrings the warning (and the whole row) must NOT carry (the no-secret
// negative); warnNone is the contract's "warning absent otherwise" rule for
// usable entries — asserted as actual map-KEY absence, not a failed string
// type assertion.
type d2Want struct {
	position     string
	model        string
	provider     string
	providerNull bool     // expect the provider key PRESENT with exactly JSON null
	configured   d2Fact   // provider_configured (contract: non-nullable boolean)
	offered      d2Fact   // model_offered (null when not known)
	images       d2Fact   // accepts_images per the fixture catalogue
	warnSub      string   // warning must contain this
	warnAlso     string   // a second required substring (distinguishes the labels)
	warnNot      []string // substrings the row must never carry (no-secret rule)
	warnNone     bool     // the contract: warning key ABSENT when the entry is usable
}

// d2RuntimeWant is the D-2 Runtime column, written out row by row: the
// ordered lists the runtime oracle (switchCandidates) must produce.
var d2RuntimeWant = map[int][][2]string{
	1:  {{"anthropic", "m1"}, {"openai", "m2"}, {"openrouter", "m3"}},
	2:  {{"anthropic", "m1"}, {"acme", "m2"}},
	3:  {{"anthropic", "m1"}},
	4:  {},
	5:  {{"openai", "no-such"}},
	6:  {{"openai", "m1"}},
	7:  {{"openai", "m1"}},
	8:  {{"anthropic", "m1"}},
	9:  {{"anthropic", "m1"}},
	10: {{"anthropic", "m1"}, {"openai", "m2"}},
	11: {{"anthropic", "m1"}, {"openai", "GPT-Y"}},
	12: {{"anthropic", "m1"}},
	13: {{"anthropic", "m1"}},
	14: {{"anthropic", "m1"}, {"openai", "m2"}},
	15: {{"openrouter", "z-ai/glm-5.2"}},
	16: {{"p", "m1"}},
	17: {{"p", "p/m1"}, {"q", "m2"}},
	18: {{"openai", "m2"}},
}

// TestModelChainParity_ExpectedPairsFromFixtures is spec test 40: the reader
// rows are asserted against the D-2 READER column (fixture-derived pairs,
// order, counts and row facts — reader-versus-reader equality alone is not
// an oracle), and every runtime list is asserted against the D-2 RUNTIME
// column, so neither side can drift with the other. Row 7 is O-9(a) settled
// B: the reader shows the pair the runtime picks (default provider openai,
// m1), equal to switchCandidates, with no routing change.
func TestModelChainParity_ExpectedPairsFromFixtures(t *testing.T) {
	d2InstallTestCatalog(t)
	for _, tc := range []struct {
		n    int
		want []d2Want
	}{
		{1, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
			{position: "fallback_1", model: "m2", provider: "openai", configured: d2Yes, offered: d2Yes, images: d2No, warnNone: true},
			{position: "fallback_2", model: "m3", provider: "openrouter", configured: d2Yes, offered: d2Yes, images: d2Null, warnNone: true},
		}},
		{2, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
			// Diagnostic row (BDD-06): not an exclusion; the unknown facts
			// stay unknown (the contract's null-when-not-known rule). The
			// warning wording is the contract's own example for this class:
			// "has no configured provider — will never be used".
			{position: "fallback_1", model: "m2", provider: "acme", configured: d2No, offered: d2Null, images: d2Null, warnSub: "no configured provider"},
		}},
		{3, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
		}},
		{4, []d2Want{
			// D-2 row 4 pins the pair (openai,"") with the quoted warning
			// "no model set": the row shows the pinned provider even though
			// the model is empty. provider_configured is the contract's
			// non-nullable boolean and the fixture configures openai, so it
			// is true; openai's offered set (its cfg Models list and its
			// catalogue entry) does not contain "", and the provider is
			// known, so model_offered is known-false, not unknown; the image
			// capability of an empty model is unknown (null).
			{position: "primary", model: "", provider: "openai", configured: d2Yes, offered: d2No, images: d2Null, warnSub: "no model set"},
		}},
		{5, []d2Want{
			// "is not offered by provider" is the contract's warning example
			// for this class; section 4 adds "warning with the model string
			// as stored" (the warning carries no-such). The image capability
			// of an unoffered model is unknown (null).
			{position: "primary", model: "no-such", provider: "openai", configured: d2Yes, offered: d2No, images: d2Null, warnSub: "is not offered by provider", warnAlso: "no-such"},
		}},
		{6, []d2Want{
			{position: "primary", model: "m1", provider: "openai", configured: d2Yes, offered: d2Yes, images: d2Null, warnNone: true},
		}},
		{7, []d2Want{
			// O-9(a) settled B: the ambiguity-resolved primary. Section 4
			// requires the row's warning to explain the resolution "and name
			// no secret": the warning must exist, must be about the provider
			// resolution ("provider" is the class marker both the pre-change
			// reader's wording and the sibling D-3a wording carry), and must
			// never echo the key-reference plant the offering rows carry.
			{position: "primary", model: "m1", provider: "openai", configured: d2Yes, offered: d2Yes, images: d2Null,
				warnSub: "provider", warnNot: []string{"PLANT-D2-KEYREF-r7"}},
		}},
		{8, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
		}},
		// Rows 9-11: the duplicate-labelled rows carry their exclusion label
		// AND the full fact set: FR-003 requires provider, provider_configured,
		// model_offered and accepts_images on EVERY row, and the fixture
		// catalogue determines each value (anthropic m1 image-capable; openai
		// m2 text-only; GPT-Y/gpt-y unknown to openai).
		{9, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
			{position: "fallback_1", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnSub: "duplicate", warnAlso: "primary"},
		}},
		{10, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
			{position: "fallback_1", model: "m2", provider: "openai", configured: d2Yes, offered: d2Yes, images: d2No, warnNone: true},
			{position: "fallback_2", model: "m2", provider: "openai", configured: d2Yes, offered: d2Yes, images: d2No, warnSub: "duplicate", warnAlso: "fallback"},
		}},
		{11, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
			// Section 4: an unknown model on a configured provider warns with
			// the contract's class wording AND the model string AS STORED;
			// S-08 adds "the chain must never echo anything else", so the
			// row must not carry the other spelling either.
			{position: "fallback_1", model: "GPT-Y", provider: "openai", configured: d2Yes, offered: d2No, images: d2Null, warnSub: "is not offered by provider", warnAlso: "GPT-Y", warnNot: []string{"gpt-y"}},
			{position: "fallback_2", model: "gpt-y", provider: "openai", configured: d2Yes, offered: d2No, images: d2Null, warnSub: "duplicate", warnAlso: "case"},
		}},
		{12, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
			// D-2 row 12 quotes the warning "not paired". The unpaired
			// fallback has no provider: the contract's provider is JSON null
			// ("null when it cannot be resolved"), provider_configured is the
			// non-nullable false (no provider is configured), and no provider
			// can be asked about the model, so offered and images stay null.
			{position: "fallback_1", model: "m2", providerNull: true, configured: d2No, offered: d2Null, images: d2Null, warnSub: "not paired"},
		}},
		{13, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
			// D-2 row 13: "row 2 unpaired" — the same exclusion class and
			// null-provider shape as row 12's fallback.
			{position: "fallback_1", model: "m2", providerNull: true, configured: d2No, offered: d2Null, images: d2Null, warnSub: "not paired"},
		}},
		{14, []d2Want{
			{position: "primary", model: "m1", provider: "anthropic", configured: d2Yes, offered: d2Yes, images: d2Yes, warnNone: true},
			{position: "fallback_1", model: "m2", provider: "openai", configured: d2Yes, offered: d2Yes, images: d2No, warnNone: true},
		}},
		{15, []d2Want{
			{position: "primary", model: "z-ai/glm-5.2", provider: "openrouter", configured: d2Yes, offered: d2Yes, images: d2Null, warnNone: true},
		}},
		{16, []d2Want{
			{position: "primary", model: "p/m1", provider: "p", configured: d2Yes, offered: d2Yes, images: d2Null, warnNone: true},
		}},
		{17, []d2Want{
			{position: "primary", model: "p/m1", provider: "p", configured: d2Yes, offered: d2Yes, images: d2Null, warnNone: true},
			{position: "fallback_1", model: "m2", provider: "q", configured: d2Yes, offered: d2Yes, images: d2Null, warnNone: true},
		}},
		{18, []d2Want{
			// D-2 row 18 pins the pair's model side as the empty string plus a
			// warning; US-2.4 and section 4 pin the empty-model warning's
			// meaning: "no model set". The provider is pinned to EXACTLY JSON
			// null: the contract wins (AgentModelChainEntry.yaml marks
			// provider required AND nullable — "null when it cannot be
			// resolved"), so the strict oracle is present-and-null, never
			// "null or empty" and never an empty string. The spec's
			// storage-to-output table states it directly: "row 18: null per
			// contract (was empty string)". With no
			// provider, provider_configured is the non-nullable false and no
			// provider can be asked, so offered and images stay null.
			{position: "primary", model: "", providerNull: true, configured: d2No, offered: d2Null, images: d2Null, warnSub: "no model set"},
			{position: "fallback_1", model: "m2", provider: "openai", configured: d2Yes, offered: d2Yes, images: d2No, warnNone: true},
		}},
	} {
		t.Run(fmt.Sprintf("row%d", tc.n), func(t *testing.T) {
			rows := d2ReaderRows(t, d2ReaderCase(tc.n))
			require.Len(t, rows, len(tc.want), "D-2 row %d: reader row count", tc.n)
			for i, want := range tc.want {
				row := rows[i]
				assert.Equal(t, want.model, row["model"], "D-2 row %d row %d: model", tc.n, i)
				switch {
				case want.providerNull:
					// An unresolvable provider is a REQUIRED key carrying
					// exactly JSON null (the contract: provider is required
					// AND nullable) — never an invented provider, never an
					// omitted key. The key-presence predicate first: a bare
					// Nil alone passes while the key is missing (the
					// presence-first discipline for every null fact).
					_, hasProvider := row["provider"]
					assert.True(t, hasProvider, "D-2 row %d row %d: the provider key is present (contract-required, nullable)", tc.n, i)
					assert.Nil(t, row["provider"], "D-2 row %d row %d: provider must be exactly JSON null (nothing to resolve)", tc.n, i)
				default:
					assert.Equal(t, want.provider, row["provider"], "D-2 row %d row %d: provider", tc.n, i)
				}
				if want.position != "" {
					assert.Equal(t, want.position, row["position"], "D-2 row %d row %d: position (FR-003 chain order)", tc.n, i)
				}
				switch want.configured {
				case d2Yes:
					assert.Equal(t, true, row["provider_configured"], "D-2 row %d row %d: provider_configured", tc.n, i)
				case d2No:
					assert.Equal(t, false, row["provider_configured"], "D-2 row %d row %d: provider_configured", tc.n, i)
				case d2Null:
					_, hasCfg := row["provider_configured"]
					assert.True(t, hasCfg, "D-2 row %d row %d: the provider_configured key is present (contract-required)", tc.n, i)
					assert.Nil(t, row["provider_configured"], "D-2 row %d row %d: provider_configured must be JSON null", tc.n, i)
				}
				switch want.offered {
				case d2Yes:
					assert.Equal(t, true, row["model_offered"], "D-2 row %d row %d: model_offered", tc.n, i)
				case d2No:
					assert.Equal(t, false, row["model_offered"], "D-2 row %d row %d: model_offered", tc.n, i)
				case d2Null:
					// Required AND nullable: the KEY first, then the exact
					// null — a missing key is not an unknown (the same
					// presence-first discipline).
					_, hasOffered := row["model_offered"]
					assert.True(t, hasOffered, "D-2 row %d row %d: the model_offered key is present (contract-required, nullable)", tc.n, i)
					assert.Nil(t, row["model_offered"], "D-2 row %d row %d: model_offered must be JSON null (unknown)", tc.n, i)
				}
				switch want.images {
				case d2Yes:
					assert.Equal(t, true, row["accepts_images"], "D-2 row %d row %d: accepts_images (fixture catalogue)", tc.n, i)
				case d2No:
					assert.Equal(t, false, row["accepts_images"], "D-2 row %d row %d: accepts_images (fixture catalogue)", tc.n, i)
				case d2Null:
					_, hasImages := row["accepts_images"]
					assert.True(t, hasImages, "D-2 row %d row %d: the accepts_images key is present (contract-required, nullable)", tc.n, i)
					assert.Nil(t, row["accepts_images"], "D-2 row %d row %d: accepts_images must be JSON null (unknown, FR-003)", tc.n, i)
				}
				// Contract-required AND nullable key on every row
				// (AgentModelChainEntry.yaml): the key must be present, and this
				// fixture's catalogue publishes no reasoning levels, so the
				// contract's value here is JSON null ("the model does not
				// reason") — a present-but-array value fails this assertion
				// exactly like a missing key does.
				opts, hasEffort := row["effort_options"]
				assert.True(t, hasEffort, "D-2 row %d row %d: effort_options must be present (contract-required key)", tc.n, i)
				assert.Nil(t, opts, "D-2 row %d row %d: effort_options must be JSON null (fixture catalogue: no reasoning support on any D-2 pair)", tc.n, i)
				w, hasWarning := row["warning"].(string)
				if want.warnSub != "" {
					require.True(t, hasWarning, "D-2 row %d row %d: a warning must be present", tc.n, i)
					assert.Contains(t, w, want.warnSub, "D-2 row %d row %d: warning", tc.n, i)
				}
				if want.warnAlso != "" {
					require.True(t, hasWarning, "D-2 row %d row %d: a warning must be present", tc.n, i)
					assert.Contains(t, w, want.warnAlso, "D-2 row %d row %d: warning second required substring", tc.n, i)
				}
				if len(want.warnNot) > 0 {
					rowBody, err := json.Marshal(row)
					require.NoError(t, err)
					for _, not := range want.warnNot {
						assert.NotContains(t, string(rowBody), not, "D-2 row %d row %d: the row must never carry this secret/reference (section 4: names no secret)", tc.n, i)
					}
				}
				if want.warnNone {
					// The contract says the warning is ABSENT otherwise, so a
					// usable entry must not carry the warning KEY at all: a
					// failed string type-assertion alone would also "pass"
					// with a null, numeric or object warning value (what must
					// be absent is the map key itself).
					assert.NotContains(t, row, "warning", "D-2 row %d row %d: the entry is usable, so the warning key is absent (contract: absent otherwise)", tc.n, i)
				}
			}
			// The D-2 Runtime column, pinned independently: the runtime
			// oracle produces exactly this ordered list for this row.
			assertPairsEqual(t, fmt.Sprintf("D-2 row %d runtime (Runtime column)", tc.n),
				d2RuntimePairs(t, d2RuntimeCase(tc.n)), d2RuntimeWant[tc.n])
		})
	}

	t.Run("row16_and_17_runtime_exact", func(t *testing.T) {
		// The two labelled-exception rows' runtime lists, pinned separately
		// (O-9(b): both complete lists asserted exactly).
		assertPairsEqual(t, "D-2 row 16 runtime (Runtime column)",
			d2RuntimePairs(t, d2RuntimeCase(16)), [][2]string{{"p", "m1"}})
		assertPairsEqual(t, "D-2 row 17 runtime (Runtime column)",
			d2RuntimePairs(t, d2RuntimeCase(17)), [][2]string{{"p", "p/m1"}, {"q", "m2"}})
	})
}
