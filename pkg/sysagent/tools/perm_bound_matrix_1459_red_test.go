package systools_test

// RED tests for epic #1459 lane C: the permission rule (Q4 = A), the result
// size bound (FR-019) and the Q3/Q4 matrix (both A). Spec:
// docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests 32,
// 34, 45, 52; FR-015, FR-019; BDD-19, BDD-24; section 18.1 tables for
// options A. Oracles: the shipped rule "every agent may read any agent"
// (docs/agents.md, FR-015 option A) and the bound contract
// (ResultBoundChars/CutChars, FR-019: not widened, refusal asks for fewer
// fields).
//
// Round 1 notes:
//   - Test 52's matrix is the real 18.1 caller classes (Omnipus, an ordinary
//     main, a native worker, a system agent) — each a real record and a real
//     WithAgentID caller — by self/other by the six 18.1 field groups
//     (instructions, identity text, model and effort leaves, executor view,
//     permissions and connectors, ids and computed). The executor view exists
//     only on an external-CLI worker (agentExecutorView returns nil without
//     an executor block), so that group is asserted on the worker-target
//     cells and the other five on every cell.
//   - Test 34's at-the-bound case is CONSTRUCTED: the projected shape for
//     fields ["soul"] is {id, revision, soul} (identity keys plus the one
//     selected field), the revision is read back first, and the padding is
//     adjusted until the bound's own measure (utf8.RuneCount of the compact
//     JSON) is exactly ResultBoundChars — accepted; one character more is
//     cut at CutChars with the contract marker.
//   - Test 45 adds the escaping-expansion refusal: three quote-heavy free
//     text fields, each cut to CutChars, whose ESCAPED encoding still exceeds
//     the bound after the cut — refused, proving the bound counts encoded
//     characters, not raw ones.
//   - Tests 32 and the shipped parts of 34/45 are labelled regression guards:
//     already-green on the base commit, never counted as RED proof.
import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func matrixFixture(t *testing.T) (*systools.Deps, *agentstore.Store) {
	t.Helper()
	d, _ := newTestDeps(t)
	s := agentstore.New(d.Home)
	target := config.AgentConfig{ID: "target1", Name: "Target One", Type: config.AgentTypeCustom,
		Description: "target description"}
	_, err := s.CreateState("target1", &target, "target soul text")
	require.NoError(t, err)
	// The real 18.1 caller classes, each with its own record: the one system
	// agent Omnipus, a system agent (Judge), an ordinary main and a native
	// external-CLI worker (whose record carries the executor view).
	omni := config.AgentConfig{ID: string(coreagent.IDOmnipus), Name: "Omnipus", Type: config.AgentTypeCore}
	_, err = s.CreateState(string(coreagent.IDOmnipus), &omni, "omnipus soul text")
	require.NoError(t, err)
	judge := config.AgentConfig{ID: string(coreagent.IDJudge), Name: "Judge", Type: config.AgentTypeCore}
	_, err = s.CreateState(string(coreagent.IDJudge), &judge, "judge soul text")
	require.NoError(t, err)
	main := config.AgentConfig{ID: "main-custom", Name: "Main Custom", Type: config.AgentTypeCustom}
	_, err = s.CreateState("main-custom", &main, "main soul text")
	require.NoError(t, err)
	worker := config.AgentConfig{ID: "worker-native", Name: "Worker Native", Type: config.AgentTypeWorker,
		Subagents: &config.SubagentsConfig{Executor: &config.ExecutorConfig{
			Kind: config.ExecutorKindExternalCLI, CLI: "codex",
			EnvOverrides: map[string]string{"W": "worker-env-value"},
		}}}
	_, err = s.CreateState("worker-native", &worker, "worker soul text")
	require.NoError(t, err)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))
	return d, s
}

func TestGetAgent_PermissionRule_MainReadsOther(t *testing.T) {
	// Spec test 32 (BDD-19, Q4 = A, founder 17 Dec): an ordinary main reads
	// another agent's FULL definition — the shipped rule stays, including the
	// instructions group.
	//
	// characterization test (regression guard): already-green on the base
	// commit; never counted as RED proof for the round.
	d, _ := matrixFixture(t)
	r := systools.NewAgentGetTool(d).Execute(tools.WithAgentID(context.Background(), "main-custom"),
		map[string]any{"id": "target1", "fields": []any{"all"}})
	require.False(t, r.IsError, "Q4 A: another agent's full read is allowed: %s", r.ForLLM)
	body := r.ForLLM
	assert.Contains(t, body, "target soul text", "the instructions group is in the full read")
	assert.Contains(t, body, "target description", "identity text group present")
}

func TestGetAgent_ResultBound_TruncatesLongSoul(t *testing.T) {
	// Spec test 34 (FR-019, BDD-24): a long soul is cut at 8,000 characters
	// with truncated_fields naming it; a result exactly at the 48,000 bound
	// is returned whole; one character more is cut; escaping expansion does
	// not bypass the cut.
	//
	// The 60,000-cut, the escaping-cut and the structured refusal are
	// characterization tests (regression guards, already-green on the base
	// commit). The exactly-at-the-bound and one-above cases are constructed
	// against the bound contract (round 1).
	d, _ := redactDeps(t)
	s := agentstore.New(d.Home)

	long := strings.Repeat("a", 60000)
	longAgent := config.AgentConfig{ID: "long1", Name: "Long One", Type: config.AgentTypeCustom}
	_, err := s.CreateState("long1", &longAgent, long)
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "long1", "fields": []any{"all"}})
	soul, _ := got["soul"].(string)
	require.NotEmpty(t, soul)
	// The field contract cuts to the first CutChars characters and appends
	// the fixed marker "…[cut: 8,000 of <length> characters]" (fieldselect
	// cutText); the expected value below is the input transformed by that
	// contract, never the observed output.
	wantSoul := strings.Repeat("a", tools.CutChars) + "…[cut: 8,000 of 60,000 characters]"
	assert.Equal(t, wantSoul, soul, "the text is cut at the 8,000-character bound with the contract marker")
	truncated, _ := got["truncated_fields"].([]any)
	assert.Contains(t, truncated, "soul", "truncated_fields names the cut field")

	// Escaping expansion: quotes and newlines multiply the encoded length;
	// the CUT still holds (the bound counts encoded characters after cut).
	escapy := `{"q":"` + strings.Repeat("\\\"\n", 6000) + `"}`
	escAgent := config.AgentConfig{ID: "esc1", Name: "Esc One", Type: config.AgentTypeCustom}
	_, err = s.CreateState("esc1", &escAgent, escapy)
	require.NoError(t, err)
	gotEsc := t8Read(t, d, map[string]any{"id": "esc1", "fields": []any{"all"}})
	soulEsc, _ := gotEsc["soul"].(string)
	require.NotEmpty(t, soulEsc)
	escRunes := []rune(escapy)
	wantEsc := string(escRunes[:tools.CutChars]) + "…[cut: 8,000 of 18,008 characters]"
	assert.Equal(t, wantEsc, soulEsc, "escaping expansion does not bypass the cut")

	// Exactly at the bound, CONSTRUCTED: the projected shape for
	// fields ["soul"] is {id, revision, soul}; the revision is read back
	// first and the padding adjusted until the bound's own measure
	// (utf8.RuneCount of the compact JSON) is exactly ResultBoundChars.
	exactAtBound(t, s, d, 0)
	// One character above the bound: the field is cut at CutChars with the
	// contract marker, and truncated_fields names it.
	exactAtBound(t, s, d, 1)
}

// exactAtBound seeds an agent whose projected {id, revision, soul} output is
// exactly ResultBoundChars encoded characters plus delta soul characters, and
// asserts the bound contract: delta 0 is returned whole with no
// truncated_fields; delta 1 is cut at CutChars with the contract marker.
func exactAtBound(t *testing.T, s *agentstore.Store, d *systools.Deps, delta int) {
	t.Helper()
	id := fmt.Sprintf("bound%d", delta)
	agent := config.AgentConfig{ID: id, Name: "Bound " + fmt.Sprint(delta), Type: config.AgentTypeCustom}
	_, err := s.CreateState(id, &agent, "")
	require.NoError(t, err)
	// revision is always in the projection (BDD-02) but is not a selectable
	// field name, so the fixture reads a selectable field and takes the
	// revision from the returned shape.
	revRead := t8Read(t, d, map[string]any{"id": id, "fields": []any{"name"}})
	rev, _ := revRead["revision"].(string)
	require.NotEmpty(t, rev, "fixture: the stored revision is readable")
	probe := func(pad int) int {
		m := map[string]any{"id": id, "revision": rev, "soul": strings.Repeat("b", pad)}
		b, err := json.Marshal(m)
		require.NoError(t, err)
		return utf8.RuneCount(b)
	}
	pad := tools.ResultBoundChars - probe(0)
	for probe(pad) < tools.ResultBoundChars {
		pad++
	}
	for probe(pad) > tools.ResultBoundChars {
		pad--
	}
	require.Equal(t, tools.ResultBoundChars, probe(pad),
		"construction (%s): the projected output shape is exactly %d encoded characters", id, tools.ResultBoundChars)
	require.NoError(t, s.Delete(id), "fixture: reseed with the measured soul")
	_, err = s.CreateState(id, &agent, strings.Repeat("b", pad+delta))
	require.NoError(t, err)

	got := t8Read(t, d, map[string]any{"id": id, "fields": []any{"soul"}})
	soul, _ := got["soul"].(string)
	require.NotEmpty(t, soul)
	if delta == 0 {
		assert.Contains(t, got, "soul", "a result at the bound is returned")
		assert.NotContains(t, got, "truncated_fields", "exactly at the bound: returned whole, nothing cut")
		return
	}
	// The marker groups the length in thousands ("8,000", "60,000" — the two
	// contract literals above), so the constructed expectation groups too.
	want := strings.Repeat("b", tools.CutChars) + "…[cut: 8,000 of " + commaInt(pad+delta) + " characters]"
	assert.Equal(t, want, soul, "one encoded character above the bound: the field is cut at CutChars with the contract marker")
	truncated, _ := got["truncated_fields"].([]any)
	assert.Contains(t, truncated, "soul", "truncated_fields names the cut field")
}

// commaInt renders n with thousands separators — the marker's own format
// ("8,000", "60,000" in the two contract literals this file asserts).
func commaInt(n int) string {
	digits := fmt.Sprint(n)
	var b strings.Builder
	pre := len(digits) % 3
	if pre == 0 {
		pre = 3
	}
	b.WriteString(digits[:pre])
	for rest := digits[pre:]; rest != ""; rest = rest[3:] {
		b.WriteByte(',')
		b.WriteString(rest[:3])
	}
	return b.String()
}

func TestGetAgent_StructuredResultRefusal(t *testing.T) {
	// Spec test 45 (BDD-24, FR-019): structured data still over 48,000
	// encoded characters after text truncation is REFUSED with an ask for
	// fewer fields; the limit is not widened and nothing is silently dropped.
	// The many-fallbacks case is a characterization test (regression guard).
	d, _ := redactDeps(t)
	s := agentstore.New(d.Home)
	models := make(config.FallbackModelSlice, 0, 1200)
	for i := 0; i < 1200; i++ {
		models = append(models, config.FallbackModel{Provider: "openai", Model: "fallback-model-with-a-fairly-long-name"})
	}
	big := config.AgentConfig{ID: "big1", Name: "Big One", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: "m1", Provider: "anthropic"},
		FallbackModels: models}
	_, err := s.CreateState("big1", &big, "")
	require.NoError(t, err)
	r := systools.NewAgentGetTool(d).Execute(context.Background(), map[string]any{"id": "big1", "fields": []any{"all"}})
	require.True(t, r.IsError, "a structured result over the bound refuses; got success")
	assert.Contains(t, r.ForLLM, "fewer fields", "the refusal asks for fewer fields")

	// Escaping-expansion refusal (round 1): three quote-heavy free-text
	// fields, each cut to CutChars, whose ESCAPED encoding still exceeds the
	// bound after the cut — the bound counts encoded characters, not raw
	// ones, so the cut cannot rescue the result and the refusal names fewer
	// fields.
	quotes := strings.Repeat("\"", 9000) // 9,000 raw runes; each escapes to two encoded characters
	esc := config.AgentConfig{ID: "escbig1", Name: "Esc Big One", Type: config.AgentTypeCustom,
		Description: quotes, Voice: quotes}
	_, err = s.CreateState("escbig1", &esc, quotes)
	require.NoError(t, err)
	rEsc := systools.NewAgentGetTool(d).Execute(context.Background(), map[string]any{"id": "escbig1", "fields": []any{"all"}})
	require.True(t, rEsc.IsError, "escaping expansion past the bound still refuses after the cut; got success")
	assert.Contains(t, rEsc.ForLLM, "fewer fields", "the escaping-expansion refusal asks for fewer fields")
}

func TestGetAgent_Q3Q4Matrix(t *testing.T) {
	// Spec test 52 (FR-015, section 18.1, Q3 = A and Q4 = A): the REAL caller
	// classes — Omnipus, an ordinary main, a native worker, a system agent —
	// each reading itself and another agent, with every 18.1 field group
	// present (six groups; the executor view only exists on an external-CLI
	// worker target). With both options A there is no withheld form.
	//
	// Guard label: green on the audited base commit (round-1 narrow run) —
	// a labelled regression guard for the shipped full-read rule, never
	// counted as RED proof for the round.
	d, _ := matrixFixture(t)
	callers := []string{string(coreagent.IDOmnipus), "judge", "main-custom", "worker-native"}
	for _, caller := range callers {
		targets := []string{caller}
		if caller != "worker-native" {
			targets = append(targets, "worker-native") // every class also reads the worker (other)
		} else {
			targets = append(targets, "target1") // the worker also reads a native agent (other)
		}
		for _, target := range targets {
			t.Run(caller+"-reads-"+target, func(t *testing.T) {
				got := t8Read(t, d, map[string]any{"id": target, "fields": []any{"all"}})
				// Q4 = A (18.1): every caller class reads any agent in full.
				// The stored FORM is type-scoped: an external-CLI worker
				// target carries no instructions text (BDD-20, settled
				// O-14; the same rule test 33 pins), so its instructions
				// keys are asserted absent, not present.
				instructionsAbsent := target == "worker-native"
				groups := []struct {
					label  string
					keys   []string
					absent bool
				}{
					{"instructions", []string{"soul", "agent_md"}, instructionsAbsent},
					{"identity text", []string{"name", "description", "voice"}, false},
					{"model and effort leaves", []string{"model", "provider", "reasoning_effort", "fallback_models"}, false},
					{"permissions and connectors", []string{"stored_overrides", "connectors", "tool_permissions"}, false},
					{"ids and computed", []string{"id", "revision", "model_chain", "activation_status"}, false},
				}
				if target == "worker-native" {
					groups = append(groups, struct {
						label  string
						keys   []string
						absent bool
					}{"executor view", []string{"executor"}, false})
				}
				for _, group := range groups {
					for _, key := range group.keys {
						if group.absent {
							assert.NotContains(t, got, key, "%s group: %s absent for the external-CLI target %s (BDD-20/O-14: type-scoped stored form, any caller)", group.label, key, target)
							continue
						}
						assert.Contains(t, got, key, "%s group: %s present for %s reading %s (Q3/Q4 A: full, as stored)", group.label, key, caller, target)
					}
				}
			})
		}
	}
}
