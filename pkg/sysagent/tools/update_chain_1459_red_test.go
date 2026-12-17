package systools_test

// RED tests for epic #1459 lane C: the update_agent read-back chain.
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 13, 14, 15, 36, 43, 44; FR-006, FR-007, FR-008; dataset D-3 + D-3a; BDD-10,
// BDD-11, BDD-12, BDD-22, BDD-24 row 7 of D-3. Every expected value is written
// in this file from D-3/D-3a, never read off the output.
//
// D-3a fixture note (oracle conflict, recorded): D-3a expects
// accepts_images:false for the (openai,m1) row and true for (anthropic,m1)
// with the SAME slug m1. The embedded provider catalogue (see report) lists no
// model id under both anthropic and openai, so one slug cannot be
// image-capable on one and known-and-not-capable on the other. This fixture
// picks m1 = an anthropic catalogue model with image input (satisfying the
// (anthropic,m1) true cell, used by D-3 rows 1, 2, 5 and the before-state)
// and asserts the (openai,m1) cell the fixture can produce (null: unknown,
// no catalogue entry under openai). The conflict is reported to the lead.
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	d3M1 = "claude-fable-5" // anthropic catalogue model with image input
	d3M2 = "gpt-3.5-turbo"  // openai catalogue model, text-only
	d3M3 = "or3-unknown"    // openrouter configured row, no catalogue entry
	d3M4 = "no-such-m4"     // offered by no provider on purpose
)

func d3Row(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models}
}

// d3Deps mirrors tlPersistentDeps's persistence and tool-catalog wiring but
// keeps the EMBEDDED provider catalogue: D-3a's accepts_images facts are
// catalogue facts (claude-fable-5 image input on anthropic, gpt-3.5-turbo
// text-only on openai), so the effort fixture's one-provider catalogue swap
// (tlInstallEffortCatalog inside tlPersistentDeps) must not apply here.
func d3Deps(t *testing.T) (*systools.Deps, *config.Config) {
	t.Helper()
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
// d3M1, fallback [openai/d3M2], providers anthropic, openai (the default) and
// openrouter configured.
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

// d3RowWant is one expected chain row's facts (D-3a).
type d3RowWant struct {
	provider string
	model    string
	offered  bool
	images   *bool // nil = expects JSON null (unknown)
	warn     bool
}

func d3Bool(b bool) *bool { return &b }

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
		assert.Equal(t, w.offered, row["model_offered"], "%s row %d: model_offered (D-3a)", what, i)
		if w.images == nil {
			assert.Nil(t, row["accepts_images"], "%s row %d: accepts_images unknown (D-3a)", what, i)
		} else {
			assert.Equal(t, *w.images, row["accepts_images"], "%s row %d: accepts_images (D-3a)", what, i)
		}
		_, hasWarning := row["warning"]
		assert.Equal(t, w.warn, hasWarning, "%s row %d: warning presence (D-3a)", what, i)
	}
}

// d3 facts, written from D-3a row by row (never derived from the output).
var (
	d3AnthM1   = d3RowWant{provider: "anthropic", model: d3M1, offered: true, images: d3Bool(true)}
	d3OpenM1   = d3RowWant{provider: "openai", model: d3M1, offered: true, images: nil, warn: true} // D-3a false-cell conflict: see file comment
	d3OpenM2   = d3RowWant{provider: "openai", model: d3M2, offered: true, images: d3Bool(false)}
	d3OrM3     = d3RowWant{provider: "openrouter", model: d3M3, offered: true, images: nil}
	d3AnthM4   = d3RowWant{provider: "anthropic", model: d3M4, offered: false, images: nil, warn: true}
	d3Before1  = []d3RowWant{d3AnthM1, d3OpenM2}
	d3Row1Want = []d3RowWant{d3AnthM1, d3OpenM2, d3OrM3}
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

// d3RunRow runs one D-3 model-related update row: asserts the reply against
// D-3/D-3a, the saved values, the revision relationship, and only then the
// equality of reply chain and a following get chain.
func d3RunRow(t *testing.T, args map[string]any, saved func(t *testing.T, s *agentstore.Store), want []d3RowWant) {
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

	get := t8Read(t, d, map[string]any{"id": "d3worker", "fields": []any{"model_chain"}})
	getRev, _ := get["revision"].(string)
	require.Equal(t, newRev, getRev, "the following get reads the saved revision r2")
	d3AssertChain(t, "get", get["model_chain"], want)

	replyJSON, _ := json.Marshal(reply["model_chain"])
	getJSON, _ := json.Marshal(get["model_chain"])
	assert.JSONEq(t, string(getJSON), string(replyJSON), "with no intervening change the reply chain equals the get chain")
}

func TestUpdateAgent_ModelChange_ReturnsChain(t *testing.T) {
	// Spec test 13 (BDD-10): D-3 rows 1-5. Kills the mutations: stale
	// pre-update chain in the reply, dropped or reordered fallback, wrong
	// primary, a retained previous row fact (D-3a).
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
		}, d3Row1Want)
	})
	t.Run("row2 clear fallbacks", func(t *testing.T) {
		d3RunRow(t, map[string]any{"fallback_models": []any{}}, func(t *testing.T, s *agentstore.Store) {
			st, err := s.ReadState("d3worker")
			require.NoError(t, err)
			assert.Empty(t, st.Agent.FallbackModels, "fallbacks cleared")
		}, d3Before1)
	})
	t.Run("row3 clear provider pin", func(t *testing.T) {
		// provider "" clears the pin; two providers offer m1, so the default
		// provider (openai) is the runtime pick and the primary row carries a
		// warning that names no secret (BDD-28, section 4, D-3 row 3).
		d3RunRow(t, map[string]any{"provider": ""}, func(t *testing.T, s *agentstore.Store) {
			st, err := s.ReadState("d3worker")
			require.NoError(t, err)
			require.NotNil(t, st.Agent.Model)
			assert.Equal(t, "", st.Agent.Model.Provider, "pin cleared")
			assert.Equal(t, d3M1, st.Agent.Model.Primary, "model kept")
		}, d3Row3Want)
	})
	t.Run("row4 model to m4", func(t *testing.T) {
		d3RunRow(t, map[string]any{"model": d3M4}, func(t *testing.T, s *agentstore.Store) {
			st, err := s.ReadState("d3worker")
			require.NoError(t, err)
			require.NotNil(t, st.Agent.Model)
			assert.Equal(t, d3M4, st.Agent.Model.Primary, "model saved")
			assert.Equal(t, "anthropic", st.Agent.Model.Provider, "pin and fallbacks unchanged")
		}, d3Row4Want)
	})
	t.Run("row5 effort high", func(t *testing.T) {
		d, s, r1 := d3Fixture(t)
		r := d3ExecUpdate(t, d, r1, map[string]any{"reasoning_effort": "high"})
		require.False(t, r.IsError, "%s", r.ForLLM)
		reply := d3ReplyMap(t, r)
		assert.Equal(t, "high", reply["reasoning_effort"], "D-3 row 5: effort high in the reply")
		st, err := s.ReadState("d3worker")
		require.NoError(t, err)
		assert.Equal(t, "high", st.Agent.ReasoningEffort, "effort saved")
		get := t8Read(t, d, map[string]any{"id": "d3worker", "fields": []any{"reasoning_effort", "model_chain"}})
		assert.Equal(t, "high", get["reasoning_effort"], "effort high in the get")
		require.Contains(t, reply, "model_chain", "BLOCKED: update_agent result model_chain not implemented — required by FR-006")
		d3AssertChain(t, "reply", reply["model_chain"], d3Before1)
	})
}

func TestUpdateAgent_DescriptionOnly_NoChain(t *testing.T) {
	// Spec test 14 (BDD-11, FR-007) + D-3 row 6: a description-only update
	// carries NO model_chain and names get_agent as the pointer. D-3 row 7:
	// a stale revision is refused, nothing saved, no chain.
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

func TestUpdateAgent_ReadBackFailure_Partial(t *testing.T) {
	// Spec test 15 (BDD-12, FR-008): when the chain read-back fails after a
	// saved write, the final public tool result is the explicit partial
	// envelope (saved id and revision, persistence status, actual activation
	// status, changed fields, explicit partial outcome, missing verification)
	// — never "failed: nothing saved".
	//
	// BLOCKED in RED: the metadata read-back seam exists
	// (FailAgentMetadataReadBackForTest over readAgentMetadataBack), but no
	// equivalent seam exists for the chain read-back path. The seam is the
	// missing implementation this test needs.
	t.Fatal("BLOCKED: no test seam to fail update_agent's chain read-back — required by FR-008 / spec section 9 test 15 (an equivalent of FailAgentMetadataReadBackForTest for the chain read-back is not implemented)")
}

func TestUpdateAgent_ReadBackError_PartialEnvelope(t *testing.T) {
	// Spec test 43 (BDD-12): the exact envelope through ChangeErrorResult on
	// the final public result. Blocked in RED for the same seam reason as
	// test 15; the carrier itself (an explicit partial outcome naming the
	// missing verification) is also not implemented yet.
	t.Fatal("BLOCKED: no test seam to fail update_agent's chain read-back and no ChangeErrorResult partial envelope — required by FR-008 / spec section 9 test 43")
}

func TestUpdateAgent_InterleavedChange_VerificationIncomplete(t *testing.T) {
	// Spec test 44 (BDD-22, FR-006): an agent change and a provider-config
	// change between save and read-back are answered with "verification
	// incomplete" and the saved revision, deterministically (no sleeps).
	//
	// BLOCKED in RED: the interleaving needs a hook between update_agent's
	// save and its chain read-back (a deterministic test hook like
	// FailAgentMetadataReadBackForTest's style). No such hook exists, and a
	// sleep-based race would be neither deterministic nor allowed.
	t.Fatal("BLOCKED: no deterministic interleaving hook between update_agent's save and its read-back — required by FR-006 / BDD-22 / spec section 9 test 44")
}

func TestUpdateThenGet_ChainRoundTrip(t *testing.T) {
	// Spec test 36 (integration): real registry, real store. The following
	// get_agent is asserted against the same D-3 expected values and D-3a
	// facts BEFORE it is compared with the reply, so a stale update and a
	// stale get cannot agree by accident.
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
