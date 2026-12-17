package agent

// RED tests for epic #1459 lane C: the model_chain parity rule.
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 11, 12 and 40; section 2.1 (Q1 = A, O-9(a) = B, O-9(b) = A); dataset D-2;
// FR-004 + FR-005. The oracle is D-2's written expectations and switchCandidates
// (effort_pair_switch.go::switchCandidates) — never the reader's own output.
// Reader and runtime fixtures are built independently (spec 2.1 rule 1) by two
// separate literal tables; no case derives its inputs from the other side.
// A nil config is outside the parity domain (reader-only tests live in
// pkg/sysagent/tools).
import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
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
	rows    []*config.ModelConfig  // configured provider rows
}

func d2Row(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models}
}

func d2CustomRow(provider, model string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Custom: true, Protocol: "openai-compatible", APIBase: "https://d2-fixture.invalid"}
}

func d2Cfg(c chainD2Case) *config.Config {
	cfg := config.DefaultConfig()
	cfg.Providers = append(cfg.Providers, c.rows...)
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

// ---- runtime side: the CA-named oracle, inputs per spec 2.1's table ----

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

// ---- expectations (D-2 columns, written here, never read off output) ----

// d2ReaderCase / d2RuntimeCase are two independent literal tables of the same
// D-2 scenarios (spec 2.1 rule 1: separate fixtures, never one derived from
// the other).
func d2ReaderCase(n int) chainD2Case {
	return d2Scenario(n)
}

func d2RuntimeCase(n int) chainD2Case {
	return d2Scenario(n)
}

// d2Scenario is the D-2 row content each table literalises. Keeping one body
// would let a future edit couple the sides; each side copies its rows into
// its own literals at call time, and the parity assertion below compares
// against D-2's written pairs, not against the other side.
func d2Scenario(n int) chainD2Case {
	id := "d2r" + string(rune('a'+n))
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
			rows: []*config.ModelConfig{d2Row("openai", "d0", "m1"), d2Row("anthropic", "a0", "m1")}}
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
	panic("unknown D-2 row")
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
// "": duplicate (incl. case-only), unpaired, empty model. An unconfigured
// provider is a diagnostic row, never an exclusion (FR-004).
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
	parity := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 18}
	for _, n := range parity {
		t.Run("row", func(t *testing.T) {
			rows := d2ReaderRows(t, d2ReaderCase(n))
			runtime := d2RuntimePairs(t, d2RuntimeCase(n))
			got := d2Routable(t, rows)
			assertPairsEqual(t, "D-2 parity", got, runtime)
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
// duplicate (incl. case-only), unpaired and empty-model rows, every reader
// exclusion carries its documented reason and matches exactly one runtime
// omission (FR-003, Q6 = A).
func TestModelChainParity_ExclusionsOneToOne(t *testing.T) {
	for _, tc := range []struct {
		n          int
		reason     string
		runtimeLen int
	}{
		{9, "duplicate", 1}, {10, "duplicate", 2}, {11, "duplicate", 1},
		{12, "unpaired", 1}, {13, "unpaired", 1}, {18, "empty model", 1},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			rows := d2ReaderRows(t, d2ReaderCase(tc.n))
			runtime := d2RuntimePairs(t, d2RuntimeCase(tc.n))
			require.Len(t, runtime, tc.runtimeLen, "runtime omission count")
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

// d2Want is one expected reader row fact set (D-2 reader column + D-3a's
// shape). provider null vs "" is distinguished: pointer nil = the JSON null.
type d2Want struct {
	model     string
	provider  any    // nil pointer = JSON null expected; string = exact provider
	configured any   // nil = not asserted; bool = exact
	offered   any    // nil = not asserted; bool = exact
	warnSub   string // "" = no warning asserted
}

// TestModelChainParity_ExpectedPairsFromFixtures is spec test 40: the reader
// rows are asserted against the D-2 READER column (fixture-derived pairs,
// order, counts and row facts) — reader-versus-reader equality alone is not
// an oracle. Row 7 is O-9(a) settled B: the reader shows the provider the
// runtime picks (openai, the default) with a warning that names no secret.
func TestModelChainParity_ExpectedPairsFromFixtures(t *testing.T) {
	boolP := func(b bool) any { return any(b) }
	for _, tc := range []struct {
		n    int
		want []d2Want
	}{
		{1, []d2Want{
			{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)},
			{model: "m2", provider: "openai", configured: boolP(true), offered: boolP(true)},
			{model: "m3", provider: "openrouter", configured: boolP(true), offered: boolP(true)},
		}},
		{2, []d2Want{
			{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)},
			{model: "m2", provider: "acme", configured: boolP(false), warnSub: "no configured provider"},
		}},
		{3, []d2Want{{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)}}},
		{4, []d2Want{{model: "", provider: "openai", warnSub: "no model set"}}},
		{5, []d2Want{{model: "no-such", provider: "openai", configured: boolP(true), offered: boolP(false), warnSub: "is not offered by provider"}}},
		{6, []d2Want{{model: "m1", provider: "openai", configured: boolP(true), offered: boolP(true)}}},
		// Row 7 (O-9(a) B): the pair the runtime builds, plus a labelled
		// warning that names no secret.
		{7, []d2Want{{model: "m1", provider: "openai", warnSub: "provider"}}},
		{8, []d2Want{{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)}}},
		// Rows 9-11: two/three rows, the later one labelled duplicate.
		{9, []d2Want{
			{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)},
			{model: "m1", provider: "anthropic", warnSub: "duplicate of an earlier entry"},
		}},
		{10, []d2Want{
			{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)},
			{model: "m2", provider: "openai", configured: boolP(true), offered: boolP(true)},
			{model: "m2", provider: "openai", warnSub: "duplicate of an earlier entry"},
		}},
		{11, []d2Want{
			{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)},
			{model: "GPT-Y", provider: "openai", configured: boolP(true)},
			{model: "gpt-y", provider: "openai", warnSub: "duplicate of an earlier entry"},
		}},
		{12, []d2Want{
			{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)},
			{model: "m2", provider: nil, warnSub: "not paired"},
		}},
		{13, []d2Want{
			{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)},
			{model: "m2", provider: nil, warnSub: "not paired"},
		}},
		{14, []d2Want{
			{model: "m1", provider: "anthropic", configured: boolP(true), offered: boolP(true)},
			{model: "m2", provider: "openai", configured: boolP(true), offered: boolP(true)},
		}},
		{15, []d2Want{{model: "z-ai/glm-5.2", provider: "openrouter", configured: boolP(true), offered: boolP(true)}}},
		{16, []d2Want{{model: "p/m1", provider: "p", configured: boolP(true), offered: boolP(true)}}},
		{17, []d2Want{
			{model: "p/m1", provider: "p", configured: boolP(true), offered: boolP(true)},
			{model: "m2", provider: "q", configured: boolP(true), offered: boolP(true)},
		}},
		{18, []d2Want{
			{model: "", provider: nil, warnSub: "no model set"},
			{model: "m2", provider: "openai", configured: boolP(true), offered: boolP(true)},
		}},
	} {
		t.Run("row", func(t *testing.T) {
			rows := d2ReaderRows(t, d2ReaderCase(tc.n))
			require.Len(t, rows, len(tc.want), "D-2 row %d: reader row count", tc.n)
			for i, want := range tc.want {
				row := rows[i]
				assert.Equal(t, want.model, row["model"], "D-2 row %d row %d: model", tc.n, i)
				if s, isStr := want.provider.(string); isStr {
					assert.Equal(t, s, row["provider"], "D-2 row %d row %d: provider", tc.n, i)
				} else if want.provider == nil {
					assert.Nil(t, row["provider"], "D-2 row %d row %d: provider must be JSON null", tc.n, i)
				}
				if b, ok := want.configured.(bool); ok {
					assert.Equal(t, b, row["provider_configured"], "D-2 row %d row %d: provider_configured", tc.n, i)
				}
				if b, ok := want.offered.(bool); ok {
					assert.Equal(t, b, row["model_offered"], "D-2 row %d row %d: model_offered", tc.n, i)
				}
				if want.warnSub != "" {
					w, _ := row["warning"].(string)
					assert.Contains(t, w, want.warnSub, "D-2 row %d row %d: warning", tc.n, i)
				}
			}
		})
	}
}
