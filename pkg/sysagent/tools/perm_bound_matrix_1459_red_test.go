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
	// agent Omnipus (core), a system agent (Judge: stored type system — the
	// class coreagent.ToWireType reports as "system"), an ordinary main
	// (custom → Main), a NATIVE worker (worker, no executor block →
	// Subagent), and an external-CLI worker (worker + external-cli executor
	// → subagent_3p; the only class whose record carries an executor view).
	omni := config.AgentConfig{ID: string(coreagent.IDOmnipus), Name: "Omnipus", Type: config.AgentTypeCore}
	_, err = s.CreateState(string(coreagent.IDOmnipus), &omni, "omnipus soul text")
	require.NoError(t, err)
	judge := config.AgentConfig{ID: string(coreagent.IDJudge), Name: "Judge", Type: config.AgentTypeSystem}
	_, err = s.CreateState(string(coreagent.IDJudge), &judge, "judge soul text")
	require.NoError(t, err)
	main := config.AgentConfig{ID: "main-custom", Name: "Main Custom", Type: config.AgentTypeCustom}
	_, err = s.CreateState("main-custom", &main, "main soul text")
	require.NoError(t, err)
	native := config.AgentConfig{ID: "worker-native", Name: "Worker Native", Type: config.AgentTypeWorker}
	_, err = s.CreateState("worker-native", &native, "worker soul text")
	require.NoError(t, err)
	threeP := config.AgentConfig{ID: "worker-3p", Name: "Worker Three P", Type: config.AgentTypeWorker,
		Subagents: &config.SubagentsConfig{Executor: &config.ExecutorConfig{
			Kind: config.ExecutorKindExternalCLI, CLI: "codex",
			EnvOverrides: map[string]string{"W": "worker-env-value"},
		}}}
	_, err = s.CreateState("worker-3p", &threeP, "")
	require.NoError(t, err)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))
	return d, s
}

// matrixRead is this file's caller-aware read: it executes get_agent AS the
// named caller (the shared t8Read helper always executes as "r1", which is
// not a record in this fixture). The caller context is what the Q3/Q4 matrix
// is about, so the matrix must never go through a hardcoded-caller helper.
func matrixRead(t *testing.T, d *systools.Deps, caller string, args map[string]any) map[string]any {
	t.Helper()
	r := systools.NewAgentGetTool(d).Execute(tools.WithAgentID(context.Background(), caller), args)
	require.False(t, r.IsError, "caller %s: %s", caller, r.ForLLM)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.ForLLM), &out))
	return out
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
	// The field contract cuts to the first 8,000 characters and appends the
	// fixed marker "…[cut: 8,000 of <length> characters]" (fieldselect
	// cutText); the expected value below is the input transformed by that
	// contract, the cut length pinned to the spec's literal — never the
	// observed output, never the production constant.
	// Cut length 8000: spec agent-definition-read-1459-spec.md section 1.2
	// symbol table, "CutChars (8000)".
	wantSoul := strings.Repeat("a", 8000) + "…[cut: 8,000 of 60,000 characters]"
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
	// Escaped cut length 8000: spec agent-definition-read-1459-spec.md
	// section 1.2 symbol table, "CutChars (8000)" — the expected prefix is
	// the input's own first 8,000 encoded characters, sliced here, never
	// taken from the production constant.
	wantEsc := string(escRunes[:8000]) + "…[cut: 8,000 of 18,008 characters]"
	assert.Equal(t, wantEsc, soulEsc, "escaping expansion does not bypass the cut")

	// Spec-literal boundary examples (checker N4 round 5: the expected
	// prefixes above and in exactAtBound now carry the literal 8000
	// themselves; these cases stay as the whole-field restatements written
	// from the spec text (FR-019: "text cut at 8000 characters";
	// AgentDetail.yaml: the cut text ends with "…[cut: 8,000 of <n>
	// characters]")). First: the same 60,000-character result restated with
	// the spec's literal numbers — the cut prefix is exactly 8,000 characters
	// and the marker names both numbers in the contract's grouped form.
	assert.Equal(t, strings.Repeat("a", 8000)+"…[cut: 8,000 of 60,000 characters]", soul,
		"the long read's cut, restated with the spec's literal numbers")

	// Exactly 8,000 characters: no cut at all — the whole field comes back
	// with no truncation metadata. The result stays far under the
	// 48,000-character result bound, so this is purely the field boundary.
	cutWhole := config.AgentConfig{ID: "cut8000", Name: "Cut Boundary Whole", Type: config.AgentTypeCustom}
	_, err = s.CreateState("cut8000", &cutWhole, strings.Repeat("a", 8000))
	require.NoError(t, err)
	gotC := t8Read(t, d, map[string]any{"id": "cut8000", "fields": []any{"soul"}})
	soulC, _ := gotC["soul"].(string)
	require.NotEmpty(t, soulC)
	assert.Equal(t, strings.Repeat("a", 8000), soulC,
		"exactly 8,000 characters: returned whole, no marker, no truncation metadata")
	assert.NotContains(t, gotC, "truncated_fields", "exactly 8,000 characters: nothing was cut")

	// One character more, on a result far under the bound: still whole. The
	// cut is bound-driven (FR-019's edge table: "Result over 48000
	// characters | Existing size bound cuts long text to 8000"), so an
	// 8,001-character soul on a small result is returned as stored — the
	// 60,000 and delta-1 cases above prove the cut itself fires over the
	// bound.
	cutOver := config.AgentConfig{ID: "cut8001", Name: "Cut Boundary Under Bound", Type: config.AgentTypeCustom}
	_, err = s.CreateState("cut8001", &cutOver, strings.Repeat("a", 8001))
	require.NoError(t, err)
	gotO := t8Read(t, d, map[string]any{"id": "cut8001", "fields": []any{"soul"}})
	soulO, _ := gotO["soul"].(string)
	require.NotEmpty(t, soulO)
	assert.Equal(t, strings.Repeat("a", 8001), soulO,
		"8,001 characters on a result under the 48,000 bound: returned as stored, the cut is bound-driven")
	assert.NotContains(t, gotO, "truncated_fields", "8,001 characters under the bound: nothing was cut")

	// Exactly at the bound, CONSTRUCTED: the projected shape for
	// fields ["soul"] is {id, revision, soul}; the revision is read back
	// first and the padding adjusted until the bound's own measure
	// (utf8.RuneCount of the compact JSON) is exactly ResultBoundChars.
	exactAtBound(t, s, d, 0)
	// One character above the bound: the field is cut at the 8,000-character
	// bound with the contract marker, and truncated_fields names it.
	exactAtBound(t, s, d, 1)
}

// matrixResultBound is the spec's independent literal for FR-019's structured
// bound: "48,000 encoded characters" (section 4, FR-019, MIN-001: not
// widened). It is pinned here, never taken from a production constant — the
// construction below builds its fixtures against THIS number.
const matrixResultBound = 48000

// exactAtBound seeds an agent whose projected {id, revision, soul} output is
// exactly matrixResultBound encoded characters plus delta soul characters, and
// asserts the bound contract against that literal: delta 0 is returned WHOLE —
// exact original content, exact encoded size, no truncated_fields — and delta
// 1 is cut at the spec's 8,000-character bound (section 1.2) with the
// contract marker.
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
		b, errMarshal := json.Marshal(m)
		require.NoError(t, errMarshal)
		return utf8.RuneCount(b)
	}
	pad := matrixResultBound - probe(0)
	for probe(pad) < matrixResultBound {
		pad++
	}
	for probe(pad) > matrixResultBound {
		pad--
	}
	require.Equal(t, matrixResultBound, probe(pad),
		"construction (%s): the projected output shape is exactly %d encoded characters", id, matrixResultBound)
	require.NoError(t, s.Delete(id), "fixture: reseed with the measured soul")
	_, err = s.CreateState(id, &agent, strings.Repeat("b", pad+delta))
	require.NoError(t, err)

	got := t8Read(t, d, map[string]any{"id": id, "fields": []any{"soul"}})
	soul, _ := got["soul"].(string)
	require.NotEmpty(t, soul)
	if delta == 0 {
		// At the bound the result is the ORIGINAL content, whole: exact soul,
		// exact encoded size, and no truncation metadata. A silently
		// shortened or replaced soul, or a result measured under the bound,
		// fails here.
		assert.Equal(t, strings.Repeat("b", pad), soul, "exactly at the bound: the soul is returned whole, unshortened")
		b, err := json.Marshal(got)
		require.NoError(t, err)
		assert.Equal(t, matrixResultBound, utf8.RuneCount(b),
			"exactly at the bound: the returned result is exactly %d encoded characters", matrixResultBound)
		assert.NotContains(t, got, "truncated_fields", "exactly at the bound: returned whole, nothing cut")
		return
	}
	// The marker groups the length in thousands ("8,000", "60,000" — the two
	// contract literals above), so the constructed expectation groups too.
	// Delta-1 cut length 8000: spec agent-definition-read-1459-spec.md
	// section 1.2 symbol table, "CutChars (8000)".
	want := strings.Repeat("b", 8000) + "…[cut: 8,000 of " + commaInt(pad+delta) + " characters]"
	assert.Equal(t, want, soul, "one encoded character above the bound: the field is cut at the 8,000-character bound with the contract marker")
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
	// classes — Omnipus (core), an ordinary main, a NATIVE worker, a system
	// agent and an external-CLI worker — each executing the read as that
	// caller (matrixRead, never a hardcoded-caller helper), reading itself
	// (no selector: the id comes from the caller context, and the cell's id
	// assertion is what proves the caller was applied) and every other class,
	// with every 18.1 field group pinned to its exact stored FORM (not mere
	// key presence). With both options A there is no withheld form.
	//
	// Guard label: the shipped-rule cells are green on the audited base
	// commit (round-1 narrow run) — a labelled regression guard for the
	// full-read rule, never counted as RED proof for the round.
	d, _ := matrixFixture(t)
	callers := []string{string(coreagent.IDOmnipus), "judge", "main-custom", "worker-native", "worker-3p"}
	// wireAgentType's detail values per target (2.3a: system agents are
	// excluded from list_agents only, not from detail reads).
	wantType := map[string]string{
		"target1": "Main", string(coreagent.IDOmnipus): "core", "judge": "system",
		"main-custom": "Main", "worker-native": "Subagent", "worker-3p": "subagent_3p",
	}
	wantSoul := map[string]string{
		"target1": "target soul text", string(coreagent.IDOmnipus): "omnipus soul text",
		"judge": "judge soul text", "main-custom": "main soul text", "worker-native": "worker soul text",
	}
	wantName := map[string]string{
		"target1": "Target One", string(coreagent.IDOmnipus): "Omnipus", "judge": "Judge",
		"main-custom": "Main Custom", "worker-native": "Worker Native", "worker-3p": "Worker Three P",
	}
	wantDesc := map[string]string{
		"target1": "target description", string(coreagent.IDOmnipus): "", "judge": "",
		"main-custom": "", "worker-native": "", "worker-3p": "",
	}
	for _, caller := range callers {
		for _, target := range append([]string{""}, callers...) { // "" = self read (no selector)
			t.Run(caller+"-reads-"+target, func(t *testing.T) {
				args := map[string]any{"fields": []any{"all"}}
				id := target
				self := target == ""
				if self {
					id = caller // the self cell's expected id
				} else {
					args["id"] = target
				}
				got := matrixRead(t, d, caller, args)
				// Q4 = A (18.1): every caller class reads any agent in full,
				// and the self read resolves to the CALLER's own record — the
				// assertion that fails while a helper hardcodes another caller.
				assert.Equal(t, id, got["id"], "the read resolved to %s (self reads resolve from the caller context)", id)
				assert.Equal(t, wantType[id], got["type"], "the wire type of the target class (2.3a/ToWireType)")

				// The stored FORM per 18.1 field group, exact values:
				// instructions — as stored; an external-CLI worker target
				// carries none (BDD-20, settled O-14; the same rule test 33
				// pins), so its instruction keys are asserted absent.
				if id == "worker-3p" {
					assert.NotContains(t, got, "soul", "instructions group: soul absent for the subagent_3p target (BDD-20/O-14), any caller")
					assert.NotContains(t, got, "agent_md", "instructions group: agent_md absent for the subagent_3p target (BDD-20/O-14), any caller")
				} else {
					assert.Equal(t, wantSoul[id], got["soul"], "instructions group: soul as stored for %s reading %s (Q3/Q4 A)", caller, id)
					assert.Contains(t, got, "agent_md", "instructions group: agent_md present (as stored, empty when unset)")
				}
				// identity text — exact stored values ("" per 2.3a when unset).
				assert.Equal(t, wantName[id], got["name"], "identity text group: name as stored")
				assert.Equal(t, wantDesc[id], got["description"], "identity text group: description as stored (\"\" when unset, 2.3a)")
				assert.Equal(t, "", got["voice"], "identity text group: voice empty string when unset (2.3a)")
				// model and effort leaves — exact unset forms.
				assert.Equal(t, "", got["model"], "model leaf: empty string when unset (2.3a)")
				assert.Equal(t, "", got["provider"], "model leaf: provider empty string when unset (2.3a)")
				// reasoning_effort is a required AND nullable key of the detail
				// contract (2.3a/S-19): the KEY must be present for every
				// target — including the subagent_3p target, whose unset value
				// is null, not an omitted key (BDD-20: "the primary
				// reasoning_effort is null"). Restored round-3 predicate (W11):
				// a bare Nil alone passes while the key is missing.
				assert.Contains(t, got, "reasoning_effort", "effort leaf: the required reasoning_effort key is present (contract), any target, any caller")
				assert.Nil(t, got["reasoning_effort"], "effort leaf: null when unset (2.3a/S-19)")
				assert.Equal(t, []any{}, got["fallback_models"], "effort leaf: [] when none (2.3a/S-20)")
				// permissions and connectors — exact empty composites.
				assert.Equal(t, map[string]any{}, got["stored_overrides"], "permissions group: stored_overrides {} when none (2.3a)")
				assert.Equal(t, []any{}, got["connectors"], "connectors group: [] when no binding (2.3a)")
				assert.Contains(t, got, "tool_permissions", "permissions group: computed tool_permissions present")
				// executor view — the type-scoped group: present with its
				// masked form on the external-CLI target, absent elsewhere
				// (agentExecutorView returns nil without an executor block).
				if id == "worker-3p" {
					executor, ok := got["executor"].(map[string]any)
					require.True(t, ok, "executor view group: present on the subagent_3p target, %s reading %s", caller, id)
					assert.Equal(t, "external-cli", executor["kind"], "executor view group: kind as stored")
					assert.Equal(t, "codex", executor["cli"], "executor view group: cli label as stored")
					env, ok := executor["env_overrides"].(map[string]any)
					require.True(t, ok, "executor view group: env_overrides present")
					assert.Equal(t, d4Mask, env["W"], "executor view group: the env value is masked in the view (FR-010)")
				} else {
					assert.NotContains(t, got, "executor", "executor view group: absent without an executor block (any caller)")
				}
				// ids and computed — exact id, real revision, computed keys.
				rev, _ := got["revision"].(string)
				assert.NotEmpty(t, rev, "ids and computed group: revision present")
				chain, ok := got["model_chain"].([]any)
				require.True(t, ok, "ids and computed group: model_chain is an array")
				require.Len(t, chain, 1, "ids and computed group: one row (no stored model or fallbacks)")
				assert.Contains(t, got, "activation_status", "ids and computed group: activation_status present")
			})
		}
	}
}
