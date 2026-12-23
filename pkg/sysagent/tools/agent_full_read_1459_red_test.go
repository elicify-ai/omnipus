package systools_test

// RED tests for epic #1459 lane C: the full stored definition read.
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 2, 3, 35, 41, 42; FR-001, FR-002; storage table 2.3a; BDD-01, BDD-02,
// BDD-23; dataset D-1 rows 1, 5, 9, 10, 11, 12. Oracles: FR-001's field list,
// table 2.3a's null/absent/default semantics, the CA pins of 17 Dec (subagents
// always present, allow_agents [] when none, subagents.model ABSENT when not
// set, present-with-empty-values when set but empty), and the contract field
// shapes in AgentDetail.yaml at 95d7c6e7ae. Figure/role/colour expectations
// are contract literals (AgentFigure.yaml, AgentColor.yaml, docs/agents.md
// create defaults) plus the CA 18 Dec role read fallback, per table 2.3a —
// never read off the normaliser the table names (checker N4, round 5).
//
// Skill-grant fixture (round 1): agentstore's CreateState REPLACES
// SkillGrants with skills.BindGrants(skillsRoot, agent.Skills), so a grant
// exists only for an installed skill folder, and its generation is whatever
// the folder's .omnipus-identity file holds. The fixtures therefore install
// every listed skill (a1459InstallSkill) with a pre-written identity file so
// the bound generation is the asserted one, and assert the persisted grants
// BEFORE the read being verified. Test 42's orphan is genuine: the skill was
// installed and bound at persist, and its folder is removed afterwards (the
// test's own temp-dir fixture) so the stored grant has no backing skill.
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// a1459FullAgent sets every stored field of the definition (FR-001 list).
// Planted strings are the spec datasets' obviously fake values (D-4, D-1);
// the name is D-1 row 5's unicode-plus-trailing-space fixture, returned
// exactly as stored (Q3 = A).
func a1459FullAgent() config.AgentConfig {
	created := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	mem := false
	temp := 0.2
	tokens := 4000
	iters := 7
	return config.AgentConfig{
		ID: "full1", Name: "Spähr ",
		Description: "PLANT-FREE-b9 description",
		Type:        config.AgentTypeCustom, Locked: true,
		Model:             &config.AgentModelConfig{Primary: "claude-fable-5", Provider: "anthropic", Fallbacks: []string{"legacy-b9"}},
		ReasoningEffort:   "high",
		MaxToolIterations: iters,
		Skills:            []string{"alpha-skill"},
		SkillGrants:       map[string]string{"alpha-skill": "gen-PLANT-04"},
		Subagents: &config.SubagentsConfig{
			AllowAgents: []string{"helper-1"},
			Model:       &config.AgentModelConfig{Primary: "sub-primary", Provider: "subprov", Fallbacks: []string{"sub-fb-1"}},
		},
		FallbackModels:        config.FallbackModelSlice{{Provider: "openai", Model: "gpt-3.5-turbo", ReasoningEffort: "low"}},
		Voice:                 "verse-fable",
		Figure:                "Robot",
		Role:                  "planner",
		Color:                 "#123456",
		MemoryEnabled:         &mem,
		Programs:              []string{"prog-1"},
		ContextWindowOverride: &tokens,
		ModelParams:           &config.AgentModelParams{Temperature: &temp},
		Tools: &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"bash": config.ToolPolicyDeny}},
			Skills:  &config.AgentSkillsCfg{Policies: map[string]config.ToolPolicy{"alpha-skill": config.ToolPolicyAsk}},
			MCP:     config.AgentMCPToolsCfg{Servers: []config.AgentMCPServerBinding{{ID: "srv-1", ToolsSpecified: true, Tools: []string{"srv1-tool"}}}},
		},
		CreatedAt: &created,
		UpdatedAt: &updated,
	}
}

// a1459InstallSkill installs one skill folder with a SKILL.md and a
// pre-written .omnipus-identity so skills.BindGrants binds exactly the
// asserted generation (agentstore replaces stored grants with the bound ones
// at persist).
func a1459InstallSkill(t *testing.T, home, slug, generation string) {
	t.Helper()
	dir := filepath.Join(home, "skills", slug)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"),
		[]byte("---\nname: "+slug+"\ndescription: full-read fixture skill\n---\n\nFixture skill body for "+slug+" (not a dataset plant).\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".omnipus-identity"), []byte(generation+"\n"), 0o644))
}

func a1459Fixture(t *testing.T, a config.AgentConfig, soul, agentMD string) (*systools.Deps, *agentstore.Store) {
	t.Helper()
	d, _ := newTestDeps(t)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))
	// Install every listed skill with its asserted generation BEFORE the
	// persist, so CreateState's binding writes the asserted grants.
	for _, slug := range a.Skills {
		if gen := a.SkillGrants[slug]; gen != "" {
			a1459InstallSkill(t, d.Home, slug, gen)
		}
	}
	// Capture the EXPECTED grants before CreateState (checker R8, round 5):
	// CreateState replaces agent.SkillGrants with the binder's output, so an
	// expectation taken from the struct after the call would compare the
	// binder with itself. The copy below is the independent expectation.
	wantGrants := make(map[string]string, len(a.SkillGrants))
	for slug, gen := range a.SkillGrants {
		wantGrants[slug] = gen
	}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, soul)
	require.NoError(t, err)
	// Independent pre-read of the bound grants (checker R8, the orphan
	// fixture's pattern): BEFORE any subject read runs, the fixture proves
	// from its own store that the binding really persisted the captured
	// expectation, so every downstream grant assertion verifies a read
	// against a captured expected state instead of trusting the binding
	// silently. Unconditional on the binder's behaviour: an empty or wrong
	// binding output fails here instead of skipping the control (the old
	// condition read the post-call struct, which the binder mutates).
	if len(wantGrants) > 0 {
		pre, err := s.ReadState(a.ID)
		require.NoError(t, err, "fixture pre-read: the persisted state is readable")
		require.Equal(t, wantGrants, pre.Agent.SkillGrants,
			"fixture pre-read: every expected grant is bound at persist with its identity-file generation")
	}
	if agentMD != "" {
		state, err := s.ReadState(a.ID)
		require.NoError(t, err)
		_, err = s.MutateStateWithAgentMD(a.ID, state.Revision, nil, nil, &agentMD)
		require.NoError(t, err)
	}
	return d, s
}

func a1459ReadAll(t *testing.T, d *systools.Deps, id string) map[string]any {
	t.Helper()
	return t8Read(t, d, map[string]any{"id": id, "fields": []any{"all"}})
}

func a1459Time(t *testing.T, m map[string]any, key string, seeded time.Time) {
	t.Helper()
	got, ok := m[key]
	if !ok {
		t.Fatalf("BLOCKED: AgentDetail.%s not implemented — required by FR-001 / 2.3a (created_at, updated_at rows)", key)
	}
	s, isStr := got.(string)
	require.True(t, isStr, "%s must be a date-time string, got %T", key, got)
	parsed, err := time.Parse(time.RFC3339, s)
	require.NoError(t, err, "%s must parse as RFC3339, got %q", key, s)
	assert.True(t, parsed.Equal(seeded), "%s = %s, want seeded %s", key, s, seeded.Format(time.RFC3339))
}

// a1459TimePresent asserts presence and RFC3339 format only (the store
// stamps the value; the exact instant is not a spec oracle).
func a1459TimePresent(t *testing.T, m map[string]any, key string) {
	t.Helper()
	got, ok := m[key]
	if !ok {
		t.Fatalf("BLOCKED: AgentDetail.%s not implemented — required by FR-001 / 2.3a", key)
	}
	s, isStr := got.(string)
	require.True(t, isStr, "%s must be a date-time string, got %T", key, got)
	_, err := time.Parse(time.RFC3339, s)
	require.NoError(t, err, "%s must parse as RFC3339, got %q", key, s)
}

func a1459TimeNull(t *testing.T, m map[string]any, key string) {
	t.Helper()
	got, ok := m[key]
	if !ok {
		t.Fatalf("BLOCKED: AgentDetail.%s not implemented — required by FR-001 / 2.3a", key)
	}
	require.Nil(t, got, "%s must be JSON null when not set (2.3a)", key)
}

func TestGetAgent_AllReturnsEveryStoredField(t *testing.T) {
	a := a1459FullAgent()
	d, _ := a1459Fixture(t, a, "PLANT-FREE-b9 soul line", "PLANT-FREE-b9 agent md")
	got := a1459ReadAll(t, d, "full1")

	assert.Equal(t, "full1", got["id"])
	// D-1 row 5: the unicode name with a trailing space is returned exactly
	// as stored — no trim, no normalisation (Q3 = A).
	assert.Equal(t, "Spähr ", got["name"])
	assert.Equal(t, "PLANT-FREE-b9 description", got["description"])
	assert.Equal(t, "Main", got["type"], "detail type keeps the wireAgentType values (2.3a)")
	assert.Equal(t, true, got["locked"])
	// Identity literals (checker N4 round 5: expected values from the
	// contract, never from the normaliser the spec names).
	assert.Equal(t, "Robot", got["figure"],
		"figure: a stored enum value is preserved — AgentFigure.yaml lists Robot exactly (2.3a)")
	// role read fallback: spec agent-definition-read-1459-spec.md line 139 (WireIdentity defaults supplied); CA ruling 18 Dec
	assert.Equal(t, "general", got["role"],
		"role: the stored value is outside the closed role set, so the read supplies the fallback (CA 18 Dec)")
	assert.Equal(t, "#8E9196", got["color"],
		"color: a stored value outside the ten is returned as the default (Pewter) on read — AgentColor.yaml, no stored rewrite")
	assert.Equal(t, "verse-fable", got["voice"])
	assert.Equal(t, "claude-fable-5", got["model"], "stored value, not the inherited default")
	assert.Equal(t, "anthropic", got["provider"])
	assert.Equal(t, "high", got["reasoning_effort"])
	assert.Equal(t, float64(7), got["max_tool_iterations"])
	assert.Equal(t, float64(4000), got["context_window_override"])
	assert.Equal(t, false, got["memory_enabled"], "the explicit false, not the default")
	assert.Equal(t, "PLANT-FREE-b9 soul line", got["soul"])
	assert.Equal(t, "PLANT-FREE-b9 agent md", got["agent_md"])
	assert.Equal(t, []any{"alpha-skill"}, got["skills"])
	assert.Equal(t, []any{"prog-1"}, got["programs"])
	assert.Equal(t, map[string]any{"bash": "deny"}, got["stored_overrides"])
	assert.Equal(t, map[string]any{"temperature": 0.2}, got["model_params"])

	fbs, ok := got["fallback_models"].([]any)
	require.True(t, ok, "fallback_models is an array")
	require.Len(t, fbs, 1)
	fb0, _ := fbs[0].(map[string]any)
	assert.Equal(t, map[string]any{"provider": "openai", "model": "gpt-3.5-turbo", "reasoning_effort": "low"}, fb0)

	// The six new fields (FR-001; CA pins of 17 Dec). Each missing key fails
	// loudly with what is missing, never a silent skip.
	lf, ok := got["legacy_fallbacks"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.legacy_fallbacks not implemented — required by FR-001 (legacy model.fallbacks as unpaired entries, replaced not merged)")
	}
	assert.Equal(t, []any{"legacy-b9"}, lf, "legacy list as stored; the modern list replaces it, no merge")

	sg, ok := got["skill_grants"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001 (S-13: names and generation tokens only)")
	}
	// The fixture installed alpha-skill with .omnipus-identity = gen-PLANT-04,
	// so the bound (and persisted) grant is exactly this value.
	assert.Equal(t, map[string]any{"alpha-skill": "gen-PLANT-04"}, sg)

	sso, ok := got["stored_skill_overrides"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.stored_skill_overrides not implemented — required by FR-001 (raw tools.skills.policies, its own row)")
	}
	assert.Equal(t, map[string]any{"alpha-skill": "ask"}, sso)

	sub, ok := got["subagents"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.subagents not implemented — required by FR-001 (allow_agents, model; always present per CA 17 Dec)")
	}
	subMap, isMap := sub.(map[string]any)
	require.True(t, isMap, "subagents is an object, got %T", sub)
	assert.Equal(t, []any{"helper-1"}, subMap["allow_agents"])
	subModel, hasModel := subMap["model"]
	require.True(t, hasModel, "subagents.model present when set (CA pin: set = object present)")
	assert.Equal(t, map[string]any{"primary": "sub-primary", "provider": "subprov", "fallbacks": []any{"sub-fb-1"}}, subModel)

	a1459Time(t, got, "created_at", time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC))
	a1459Time(t, got, "updated_at", time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC))

	conn, ok := got["connectors"].([]any)
	require.True(t, ok, "connectors is an array")
	// The connector entry is the contract's binding OBJECT ({id, tools} —
	// AgentMCPBinding.yaml; S-11 ids and tool names only), not a string list:
	// a map-key Contains on the object rejects the correct record. The exact
	// stored binding is asserted whole (checker round-2 connector finding).
	assert.Equal(t, []any{map[string]any{"id": "srv-1", "tools": []any{"srv1-tool"}}}, conn,
		"connectors carry the exact stored binding object (S-11: id and tool names, nothing else)")
}

func TestGetAgent_FieldSelection_OnlyIdRevisionName(t *testing.T) {
	// BDD-02 / US-1.2. Regression coverage: behaviour that already exists on
	// the base commit is pinned, not re-derived. D-1 row 5 adds the exact-name
	// rule: the unicode name with the trailing space resolves BY NAME only
	// byte-exact (FR-014, BDD-03's exact-match rule).
	a := a1459FullAgent()
	d, _ := a1459Fixture(t, a, "soul", "")
	got := t8Read(t, d, map[string]any{"id": "full1", "fields": []any{"name"}})
	assert.Equal(t, []string{"id", "name", "revision"}, t8ReadKeys(got))
	assert.Equal(t, "Spähr ", got["name"], "the D-1 row 5 name, exactly as stored")

	// Positive control: the exact stored name (unicode + trailing space)
	// resolves to the agent.
	byName := t8Read(t, d, map[string]any{"name": "Spähr ", "fields": []any{"name"}})
	assert.Equal(t, "full1", byName["id"], "the exact stored name resolves to the agent")
	assert.Equal(t, "Spähr ", byName["name"], "the name comes back exactly as stored")

	// Negative controls: no trim, no case-fold, no normalisation — each wrong
	// spelling is AGENT_NOT_FOUND (the exact-name rule), never a fuzzy match.
	for _, wrong := range []string{"Spähr", " spähr ", "SPÄHR ", "SpaHR ", " Spähr "} {
		r := systools.NewAgentGetTool(d).Execute(context.Background(), map[string]any{"name": wrong, "fields": []any{"name"}})
		require.True(t, r.IsError, "a name that is not byte-exact (%q) must not resolve", wrong)
		assert.Contains(t, r.ForLLM, "AGENT_NOT_FOUND", "the wrong spelling %q is refused as AGENT_NOT_FOUND, not matched fuzzily", wrong)
	}
}

func TestGetAgent_FullFieldMapping_FromStorageTable(t *testing.T) {
	// Spec test 41 (BDD-23): every row of the 2.3a table, seeded from the
	// storage schema — not from AgentFieldNames. Sparse agent: unset against
	// explicitly set, null/empty semantics per 2.3a. The workspace path is
	// S-15/R-18: seeded here (the plant) and excluded from every output.
	a := config.AgentConfig{ID: "sparse1", Name: "Sparse One", Type: config.AgentTypeCustom,
		Home: "PLANT-PATH-a18"}
	d, _ := a1459Fixture(t, a, "", "")
	got := a1459ReadAll(t, d, "sparse1")
	// Round 6 (checker place 5, staging): the assertions below run in per-cell
	// subtests so one missing-feature failure cannot hide the next cell's
	// verdict — the nullable-key checks after the earlier stops were dead
	// predicates, and dead predicates are not coverage. The fatals stay
	// fatals: none is converted to a skip and no assertion is removed.
	t.Run("unset rows", func(t *testing.T) {
		assert.Equal(t, "", got["model"], "2.3a: empty string when unset")
		assert.Equal(t, "", got["provider"], "2.3a: empty string when unset")
		// Nullable keys are required: presence first, then the exact null — a
		// bare Nil also accepts the key's omission (checker N2, round 5).
		require.Contains(t, got, "reasoning_effort", "2.3a/S-19: the nullable effort key is present")
		assert.Nil(t, got["reasoning_effort"], "2.3a/S-19: null when unset")
		assert.Equal(t, []any{}, got["fallback_models"], "2.3a/S-20: [] when none")
		assert.Equal(t, map[string]any{}, got["model_params"], "2.3a: model_params is an empty object when unset (contract owner confirms)")
		lf, ok := got["legacy_fallbacks"]
		if !ok {
			t.Fatal("BLOCKED: AgentDetail.legacy_fallbacks not implemented — required by FR-001")
		}
		assert.Equal(t, []any{}, lf, "contract: [] when none")
	})
	t.Run("nullable normalised keys", func(t *testing.T) {
		assert.Equal(t, true, got["memory_enabled"], "2.3a: the effective value; unset inherits the true default")
		require.Contains(t, got, "max_tool_iterations", "2.3a: the normalised cap key is present")
		assert.Nil(t, got["max_tool_iterations"], "2.3a: null when 0 or negative (normalised)")
		require.Contains(t, got, "context_window_override", "2.3a: the nullable window-override key is present")
		assert.Nil(t, got["context_window_override"], "2.3a: null when unset")
	})
	t.Run("skill fields", func(t *testing.T) {
		sg, ok := got["skill_grants"]
		if !ok {
			t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001")
		}
		assert.Equal(t, map[string]any{}, sg, "contract: empty object when none")
		sso, ok := got["stored_skill_overrides"]
		if !ok {
			t.Fatal("BLOCKED: AgentDetail.stored_skill_overrides not implemented — required by FR-001")
		}
		assert.Equal(t, map[string]any{}, sso, "contract: empty object when none")
	})
	t.Run("workspace excluded", func(t *testing.T) {
		// R-18 / S-15: the stored workspace path is never returned — the field
		// is absent (Q2 = A: derived from the id) and the plant appears nowhere.
		_, hasWorkspace := got["workspace"]
		assert.False(t, hasWorkspace, "S-15: the workspace field stays out of every output")
		raw, err := json.Marshal(got)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "PLANT-PATH-a18", "R-18: the planted workspace path never appears in the all-fields output")
	})
	t.Run("subagents pins", func(t *testing.T) {
		sub, ok := got["subagents"]
		if !ok {
			t.Fatal("BLOCKED: AgentDetail.subagents not implemented — required by FR-001 (CA pin: ALWAYS present, even with no subagent settings)")
		}
		subMap, isMap := sub.(map[string]any)
		require.True(t, isMap, "subagents is an object")
		assert.Equal(t, []any{}, subMap["allow_agents"], "CA pin: allow_agents is [] when none")
		_, hasModel := subMap["model"]
		assert.False(t, hasModel, "CA pin: subagents.model is ABSENT (key missing) when not set — not null, not {}")
	})

	// Round 3 (checker R8): the exact STORED value of every held name this
	// sparse fixture can pin. The unset forms are 2.3a's own semantics (""
	// when unset, [] / {} when none, null when normalised away); the visual
	// defaults are the spec's named normaliser (WireIdentity, 2.3a).
	t.Run("stored values and defaults", func(t *testing.T) {
		assert.Equal(t, "Sparse One", got["name"], "2.3a: name as stored")
		assert.Equal(t, "", got["description"], "2.3a: empty string when unset")
		assert.Equal(t, "Main", got["type"], "2.3a: the wireAgentType detail value")
		assert.Equal(t, false, got["locked"], "2.3a: stored value (unset = false)")
		// Identity default literals are the oracle (checker N4 round 5: the
		// production-derived triple that sat here was deleted in favour of these
		// contract literals — same property, independent source). The sparse
		// fixture stores no figure, role or colour, so 2.3a ("defaults are
		// supplied") reads the documented defaults: figure "Omnipus"
		// (AgentFigure.yaml: "Default Omnipus, applied by the server when omitted
		// on create or missing in stored config"), role "general"
		// (docs/agents.md, create defaults "Omnipus", "general", "#8E9196"),
		// colour Pewter "#8E9196" (AgentColor.yaml: a stored value outside the
		// ten canonical hexes is returned as the default (Pewter) on read).
		assert.Equal(t, "Omnipus", got["figure"], "2.3a: the documented default figure when none is stored")
		assert.Equal(t, "general", got["role"], "2.3a: the documented default role when none is stored")
		assert.Equal(t, "#8E9196", got["color"], "AgentColor.yaml: the Pewter default when no colour is stored")
		assert.Equal(t, "", got["voice"], "2.3a: empty string when unset")
		assert.Equal(t, []any{}, got["skills"], "2.3a: [] when none")
		assert.Equal(t, []any{}, got["stale_skill_grants"], "no skills, so no stale grants — the exact empty array")
		assert.Equal(t, []any{}, got["programs"], "2.3a: program ids, [] when none")
		assert.Equal(t, []any{}, got["connectors"], "2.3a/CA pin: connectors [] when no binding")
		assert.Equal(t, map[string]any{}, got["stored_overrides"], "2.3a: the raw stored policy map, {} when none")
	})
	t.Run("tool permissions", func(t *testing.T) {
		sperms, ok := got["skill_permissions"].([]any)
		require.True(t, ok, "skill_permissions is an array")
		assert.Equal(t, []any{}, sperms, "C-23: one row per usable skill — none, so the exact empty array")
		perms, ok := got["tool_permissions"].([]any)
		require.True(t, ok, "tool_permissions is an array")
		// The required bash row is found and counted EXACTLY (checker N3): a scan
		// that only checks the row "if found" passes an empty or bash-less array,
		// so the row's absence is a failure here, and there is exactly one.
		bashRows := 0
		for _, row := range perms {
			m, isMap := row.(map[string]any)
			if !isMap {
				continue
			}
			if name, _ := m["tool"].(string); name == "bash" {
				bashRows++
				// The derivable cell of a policy-less agent: bash has no stored
				// key, so its override is exactly null ("the stored value of the
				// tool's exact key, else null") — the key present, the value
				// exactly null, never a bare Nil that accepts omission.
				require.Contains(t, m, "override", "bash row: override key present (contract: required)")
				assert.Nil(t, m["override"], "bash's override is exactly JSON null with no stored key")
				// The complete row key set (contract AgentToolPermission.yaml:
				// required tool/effective/override, description present unless
				// effective is deny, additionalProperties: false). The effective
				// value itself rides the fixture ceiling, which is not a spec
				// fact — the stated limit, never invented; the contract's enum
				// and the key set ARE facts.
				eff, isStr := m["effective"].(string)
				require.True(t, isStr, "bash row: effective is a string, got %T", m["effective"])
				assert.Contains(t, []any{"allow", "ask", "deny"}, eff,
					"bash row: effective is one of the contract's enum values")
				wantRowKeys := []string{"tool", "effective", "override"}
				if eff != "deny" {
					wantRowKeys = append(wantRowKeys, "description")
				}
				gotRowKeys := make([]string, 0, len(m))
				for k := range m {
					gotRowKeys = append(gotRowKeys, k)
				}
				assert.ElementsMatch(t, wantRowKeys, gotRowKeys,
					"bash row: the complete key set (required three, description unless deny, no extras)")
			}
		}
		assert.Equal(t, 1, bashRows, "exactly one bash permission row exists in the array (checker N3: not a find-if-present scan)")
	})
	// The one chain row of a model-less agent with no default model (the
	// fixture's default pair is the zero value, FR-040): model "", provider
	// exactly JSON null (the CA ruling: ca-ruling-row18-null-1459-2026-12-17.md
	// — the contract's required-and-nullable provider, the same unresolvable
	// shape as D-2 row 18's primary), provider_configured the non-nullable
	// false, nothing askable about offered/images/effort — all three exactly
	// null — and the section-4 warning, whose oracle is the same substring the
	// parity file uses ("no model set"; the spec's table cell is shorthand for
	// the full sentence). Only the provider cell asserts its key PRESENCE
	// separately; the offered/images/effort cells are bare-Nil here, and what
	// guarantees their presence is the exact KEY SET asserted below — the
	// required seven plus the conditional warning, no extras, no omissions
	// (checker N3: a bare Len cannot tell an omitted nullable key from an
	// unrelated extra key; an omitted key breaks that ElementsMatch).
	t.Run("sparse chain row", func(t *testing.T) {
		sparseChain, ok := got["model_chain"].([]any)
		require.True(t, ok, "model_chain is an array")
		require.Len(t, sparseChain, 1, "one entry: the primary")
		sparseRow, isRow := sparseChain[0].(map[string]any)
		require.True(t, isRow, "model_chain entries are objects")
		assert.Equal(t, "primary", sparseRow["position"], "the model-less row is the primary")
		assert.Equal(t, "", sparseRow["model"], "2.3a/section 4: empty string when no model is set")
		_, hasProvider := sparseRow["provider"]
		assert.True(t, hasProvider, "provider key present (contract: required)")
		assert.Nil(t, sparseRow["provider"], "provider exactly null (CA row-18 ruling, contract wins)")
		assert.Equal(t, false, sparseRow["provider_configured"], "nothing configured: the non-nullable false")
		assert.Nil(t, sparseRow["model_offered"], "nothing askable: exactly null")
		assert.Nil(t, sparseRow["accepts_images"], "nothing askable: exactly null")
		assert.Nil(t, sparseRow["effort_options"], "no model, so no effort options: exactly null")
		sparseWarn, hasWarn := sparseRow["warning"].(string)
		assert.True(t, hasWarn, "the no-model warning is present")
		assert.Contains(t, sparseWarn, "no model set", "section 4 'no default model and no agent model': the warning says no model set")
		// The exact key set (checker N3): a Len(...,8) is a count, not a key
		// assertion — an omitted nullable key plus an unrelated extra key keeps
		// eight entries and passes a bare-Nil check. The contract's required
		// seven keys plus the present warning is the whole legal set
		// (additionalProperties: false).
		sparseRowKeys := make([]string, 0, len(sparseRow))
		for k := range sparseRow {
			sparseRowKeys = append(sparseRowKeys, k)
		}
		assert.ElementsMatch(t,
			[]string{"position", "model", "provider", "provider_configured", "model_offered", "accepts_images", "effort_options", "warning"},
			sparseRowKeys, "the model-less row carries exactly the contract's key set — no omitted required key, no extras")
	})
	t.Run("computed presence", func(t *testing.T) {
		// The remaining computed fields have no stored fixture value and no
		// spec-pinned fact (existing computed fields, "unchanged" per 2.3a):
		// presence/type is the stated limit for them.
		assert.Contains(t, got, "activation_status", "activation_status present")
		_, ok := got["editable_fields"].([]any)
		require.True(t, ok, "editable_fields is an array")
		_, ok = got["has_main_chat"].(bool)
		require.True(t, ok, "has_main_chat is a boolean")
		_, ok = got["runnable"].(bool)
		require.True(t, ok, "runnable is a boolean")
		assert.NotContains(t, got, "executor", "no executor view without an executor block")
		assert.NotContains(t, got, "program_warning", "no program warning without an executor run risk")

		a1459TimePresent(t, got, "created_at") // stamped by the store; format is the oracle, not the instant
		a1459TimeNull(t, got, "updated_at")    // never PUT-updated: null when zero (2.3a)
	})
}

func TestGetAgent_MaxToolIterations_NegativeNormalised(t *testing.T) {
	// D-1 row 12 (BDD-23): normalised values — a negative stored iteration
	// cap reads as null, exactly like 0 (2.3a: null when 0 or negative).
	a := config.AgentConfig{ID: "sparse2", Name: "Sparse Two", Type: config.AgentTypeCustom,
		MaxToolIterations: -3}
	d, _ := a1459Fixture(t, a, "", "")
	got := a1459ReadAll(t, d, "sparse2")
	// 2.3a's normalised row returns the KEY (required) carrying exactly null:
	// a bare Nil would also accept the key's omission as the null (checker N2).
	require.Contains(t, got, "max_tool_iterations", "2.3a: the normalised cap key is present")
	assert.Nil(t, got["max_tool_iterations"], "2.3a: a negative stored cap is normalised to null")
}

func TestGetAgent_SparseOrphanedSkillOverrides(t *testing.T) {
	// Spec test 42 (BDD-23): orphaned and ungranted skill entries kept; a
	// set-but-empty subagents.model (CA pin); modern and legacy fallbacks both
	// set (the modern list replaces, never merges).
	//
	// The orphan is genuine: both skills are installed and bound at persist
	// (fixture read-back asserted first), and then the second skill's folder
	// is removed from the test's own temp fixture, so its stored grant has no
	// backing skill. The full read keeps both entries ("no lost entries").
	mem := true
	a := config.AgentConfig{
		ID: "orphan1", Name: "Orphan One", Type: config.AgentTypeCustom, MemoryEnabled: &mem,
		Skills:         []string{"alpha-skill", "gone-skill"},
		SkillGrants:    map[string]string{"alpha-skill": "gen-alpha", "gone-skill": "gen-gone-1"},
		Model:          &config.AgentModelConfig{Primary: "claude-fable-5", Provider: "anthropic", Fallbacks: []string{"legacy-b9"}},
		FallbackModels: config.FallbackModelSlice{{Provider: "openai", Model: "gpt-3.5-turbo"}},
		Subagents: &config.SubagentsConfig{
			AllowAgents: []string{"helper-1"},
			Model:       &config.AgentModelConfig{}, // set but empty (CA pin)
		},
		Tools: &config.AgentToolsCfg{
			Skills: &config.AgentSkillsCfg{Policies: map[string]config.ToolPolicy{
				"never-installed": config.ToolPolicyDeny, // ungranted: no grant, no folder
				"alpha-skill":     config.ToolPolicyAsk,
				"gone-skill":      config.ToolPolicyAsk, // its grant becomes orphaned
			}},
		},
	}
	d, s := a1459Fixture(t, a, "", "")

	// Fixture read-back FIRST: the persisted grants are the bound ones.
	st, err := s.ReadState("orphan1")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"alpha-skill": "gen-alpha", "gone-skill": "gen-gone-1"},
		st.Agent.SkillGrants, "fixture: both skills bound at persist with their identity-file generations")

	// Genuine orphan: the skill was bound at persist; its folder is removed
	// afterwards (the test's own temp fixture — nothing outside it is touched).
	require.NoError(t, os.RemoveAll(filepath.Join(d.Home, "skills", "gone-skill")))

	got := a1459ReadAll(t, d, "orphan1")

	sg, ok := got["skill_grants"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001")
	}
	assert.Equal(t, map[string]any{"alpha-skill": "gen-alpha", "gone-skill": "gen-gone-1"}, sg,
		"BDD-23: the orphaned grant is kept, not dropped — no lost entries")

	sso, ok := got["stored_skill_overrides"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.stored_skill_overrides not implemented — required by FR-001")
	}
	assert.Equal(t, map[string]any{"never-installed": "deny", "alpha-skill": "ask", "gone-skill": "ask"}, sso,
		"raw stored skill policies: ungranted (never-installed) and orphaned (gone-skill) entries included (2.3a)")

	lf, ok := got["legacy_fallbacks"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.legacy_fallbacks not implemented — required by FR-001")
	}
	assert.Equal(t, []any{"legacy-b9"}, lf, "legacy strings as stored; modern list replaces them at run time, never merged")
	fbs, isArr := got["fallback_models"].([]any)
	require.True(t, isArr)
	require.Len(t, fbs, 1, "the modern paired list is the fallback_models field")

	sub, isMap := got["subagents"].(map[string]any)
	require.True(t, isMap, "BLOCKED: AgentDetail.subagents not implemented — required by FR-001")
	subModel, hasModel := sub["model"]
	require.True(t, hasModel, "set-but-empty subagents.model is present (CA pin)")
	assert.Equal(t, map[string]any{"primary": "", "provider": "", "fallbacks": []any{}}, subModel,
		"set but empty = object present with empty values, fallbacks [] (CA pin)")
}

// a1459AllFieldNames is the selectable-name list this file's own independent
// literal (the contract-owner-approved 32 pinned names plus the six #1459
// names in contract order at 95d7c6e7ae — the same list docs_field_table
// holds, written here separately so neither derives from the other nor from
// production).
func a1459AllFieldNames() []string {
	return []string{
		"name", "description", "type", "locked", "figure", "role", "color", "voice",
		"model", "provider", "reasoning_effort", "fallback_models", "model_chain", "model_params",
		"max_tool_iterations", "context_window_override", "memory_enabled",
		"soul", "agent_md", "skills", "stale_skill_grants", "tool_permissions", "skill_permissions", "stored_overrides",
		"connectors", "executor", "runnable", "program_warning", "programs",
		"activation_status", "editable_fields", "has_main_chat",
		// #1459, contract order (AgentDetail.yaml at 95d7c6e7ae):
		"legacy_fallbacks", "skill_grants", "stored_skill_overrides", "subagents",
		"created_at", "updated_at",
	}
}

func TestGetAgentThroughRegistry_AllFields(t *testing.T) {
	// Spec test 35 (integration): real registry, real store, real config; the
	// registry call selects ALL held names (not only the six new ones) and
	// every table value is mapped to its exact fixture value — presence alone
	// is not the oracle (a key present with the wrong value must fail).
	// Computed fields (no fixture value of their own) are pinned to presence
	// and their documented type; the type-scoped absentees are pinned absent.
	a := a1459FullAgent()
	d, _ := a1459Fixture(t, a, "registry soul line", "registry agent md")
	// The D-3a catalogue (fixture-controlled, restored by cleanup) decides
	// the chain's offered/image/effort facts, and the fixture config's
	// explicit provider ROWS (one per provider+model pair, config.ModelConfig's
	// shape) decide provider_configured and the exact-pair resolution — so
	// every model_chain cell below is a fixture fact, never read off the
	// output.
	d3InstallCatalog(t)
	d.GetCfg().Providers = append(d.GetCfg().Providers,
		&config.ModelConfig{Provider: "anthropic", Model: "claude-fable-5"},
		&config.ModelConfig{Provider: "openai", Model: "gpt-3.5-turbo"})
	reg := tools.NewToolRegistry()
	reg.Register(systools.NewAgentGetTool(d))
	names := a1459AllFieldNames()
	args := map[string]any{"id": "full1", "fields": []any{}}
	for _, n := range names {
		cur, ok := args["fields"].([]any)
		require.True(t, ok, "expected args[fields] to be a []any")
		args["fields"] = append(cur, n)
	}
	r := reg.Execute(tools.WithAgentID(context.Background(), "full1"), "get_agent", args)
	require.False(t, r.IsError, "every held name is selectable through the registry (FR-002): %s", r.ForLLM)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.ForLLM), &out))

	// Stored values, exact (2.3a mapping of the full-field fixture).
	assert.Equal(t, "full1", out["id"])
	assert.Equal(t, "Spähr ", out["name"], "registry read: D-1 row 5 name exact")
	assert.Equal(t, "PLANT-FREE-b9 description", out["description"], "registry read: description exact")
	assert.Equal(t, "Main", out["type"], "registry read: detail wire type")
	assert.Equal(t, true, out["locked"], "registry read: locked exact")
	assert.Equal(t, "verse-fable", out["voice"], "registry read: voice exact")
	assert.Equal(t, "claude-fable-5", out["model"], "registry read: stored primary exact")
	assert.Equal(t, "anthropic", out["provider"], "registry read: stored pin exact")
	assert.Equal(t, "high", out["reasoning_effort"], "registry read: effort exact")
	assert.Equal(t, float64(7), out["max_tool_iterations"], "registry read: iterations exact")
	assert.Equal(t, float64(4000), out["context_window_override"], "registry read: window override exact")
	assert.Equal(t, false, out["memory_enabled"], "registry read: the explicit false, not the default")
	assert.Equal(t, "registry soul line", out["soul"], "registry read: soul exact")
	assert.Equal(t, "registry agent md", out["agent_md"], "registry read: agent_md exact")
	assert.Equal(t, []any{"alpha-skill"}, out["skills"], "registry read: skills exact")
	assert.Equal(t, []any{"prog-1"}, out["programs"], "registry read: program ids exact")
	assert.Equal(t, map[string]any{"bash": "deny"}, out["stored_overrides"], "registry read: stored overrides exact")
	assert.Equal(t, map[string]any{"temperature": 0.2}, out["model_params"], "registry read: model params exact")

	// Identity literals, same oracle as the direct read above (checker N4
	// round 5: contract sources, never the normaliser call).
	assert.Equal(t, "Robot", out["figure"],
		"registry read: figure — a stored enum value is preserved (AgentFigure.yaml lists Robot exactly, 2.3a)")
	// role read fallback: spec agent-definition-read-1459-spec.md line 139 (WireIdentity defaults supplied); CA ruling 18 Dec
	assert.Equal(t, "general", out["role"],
		"registry read: role — the stored value is outside the closed role set, read fallback (CA 18 Dec)")
	assert.Equal(t, "#8E9196", out["color"],
		"registry read: colour — a stored value outside the ten is returned as the default (Pewter) on read (AgentColor.yaml)")

	fbs, ok := out["fallback_models"].([]any)
	require.True(t, ok, "registry read: fallback_models is an array")
	require.Len(t, fbs, 1)
	fb0, _ := fbs[0].(map[string]any)
	assert.Equal(t, map[string]any{"provider": "openai", "model": "gpt-3.5-turbo", "reasoning_effort": "low"}, fb0,
		"registry read: the paired fallback with its effort exact")

	// The six new names, exact (2.3a rows).
	assert.Equal(t, []any{"legacy-b9"}, out["legacy_fallbacks"], "registry read: legacy list exact")
	assert.Equal(t, map[string]any{"alpha-skill": "gen-PLANT-04"}, out["skill_grants"], "registry read: bound grants exact")
	assert.Equal(t, map[string]any{"alpha-skill": "ask"}, out["stored_skill_overrides"], "registry read: raw skill policies exact")
	sub, isMap := out["subagents"].(map[string]any)
	require.True(t, isMap, "registry read: subagents is an object")
	assert.Equal(t, []any{"helper-1"}, sub["allow_agents"], "registry read: allow_agents exact")
	subModel, hasModel := sub["model"]
	require.True(t, hasModel, "registry read: subagents.model present when set")
	assert.Equal(t, map[string]any{"primary": "sub-primary", "provider": "subprov", "fallbacks": []any{"sub-fb-1"}}, subModel,
		"registry read: composite subagents.model exact")
	a1459Time(t, out, "created_at", time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC))
	a1459Time(t, out, "updated_at", time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC))

	// The remaining held names through the registry: stored shape where the
	// fixture pins it, presence/type for computed fields, absent for the
	// type-scoped ones.
	conn, ok := out["connectors"].([]any)
	require.True(t, ok, "registry read: connectors is an array")
	// The binding OBJECT ({id, tools} per AgentMCPBinding.yaml), exact — a
	// map-key Contains would reject the correct record (round-3 fix).
	assert.Equal(t, []any{map[string]any{"id": "srv-1", "tools": []any{"srv1-tool"}}}, conn,
		"registry read: the exact stored binding object (S-11)")
	sso := out["stale_skill_grants"]
	assert.Equal(t, []any{}, sso, "registry read: no stale grants on a live bound skill")
	assert.Contains(t, out, "tool_permissions", "registry read: computed tool_permissions present")
	assert.Contains(t, out, "skill_permissions", "registry read: computed skill_permissions present")
	_, hasRev := out["revision"]
	require.True(t, hasRev, "registry read: revision present")
	chain, ok := out["model_chain"].([]any)
	require.True(t, ok, "registry read: model_chain is an array")
	// Exact whole rows (round 3, checker R8): the pairs are the D-2
	// pinned-pair rule applied to the stored record (pin anthropic +
	// claude-fable-5, then the one paired fallback openai + gpt-3.5-turbo);
	// provider_configured comes from the fixture's explicit provider rows,
	// model_offered/accepts_images from the D-3a catalogue installed above
	// (m1-capable anthropic entry is image-capable; openai's gpt-3.5-turbo
	// is text-only); the primary's effort_options are the contract's
	// "provider_default" + the catalogue's published levels (no switch, and
	// the stored primary does not ride the default); the fallback model does
	// not reason, so its effort_options are null; both entries are usable,
	// so the warning key is absent on both (contract: absent otherwise).
	assert.Equal(t, []any{
		map[string]any{"position": "primary", "model": "claude-fable-5", "provider": "anthropic",
			"provider_configured": true, "model_offered": true, "accepts_images": true,
			"effort_options": []any{"provider_default", "low", "high"}},
		map[string]any{"position": "fallback_1", "model": "gpt-3.5-turbo", "provider": "openai",
			"provider_configured": true, "model_offered": true, "accepts_images": false,
			"effort_options": nil},
	}, chain, "registry read: the exact effective chain (pairs, facts and effort options per the contract, D-2's rule and the fixture)")
	// tool_permissions: the stored explicit policy passes through the
	// strictest-wins compositor — deny on either side beats everything, so
	// the bash row is exact regardless of the ceiling (its description is
	// omitted on deny, per the row contract). The OTHER rows ride the
	// fixture ceiling, which is not a spec fact: they stay unpinned (the
	// stated limit), not derived from production.
	perms, ok := out["tool_permissions"].([]any)
	require.True(t, ok, "registry read: tool_permissions is an array")
	assert.Contains(t, perms, map[string]any{"tool": "bash", "effective": "deny", "override": "deny"},
		"registry read: the bash permission row is exact (stored deny in, deny out)")
	// skill_permissions: the stored override is the fixture's exact stored
	// value at its exact row. The effective side is computed from the
	// PERSISTED settings completion (a chain outside this fixture's stored
	// values), so only the override is pinned here — the stated limit.
	sperms, ok := out["skill_permissions"].([]any)
	require.True(t, ok, "registry read: skill_permissions is an array")
	alphaOverride := ""
	for _, row := range sperms {
		m, isMap := row.(map[string]any)
		if !isMap {
			continue
		}
		if name, _ := m["skill"].(string); name == "alpha-skill" {
			alphaOverride, _ = m["override"].(string)
		}
	}
	assert.Equal(t, "ask", alphaOverride,
		"registry read: the alpha-skill row carries the exact stored override (ask)")
	// The remaining computed fields have no stored fixture value and no
	// spec-pinned fact (existing computed fields, "unchanged" per 2.3a):
	// presence/type is the stated limit for them, never invented values.
	assert.Contains(t, out, "activation_status", "registry read: activation_status present")
	_, ok = out["editable_fields"].([]any)
	require.True(t, ok, "registry read: editable_fields is an array")
	_, ok = out["has_main_chat"].(bool)
	require.True(t, ok, "registry read: has_main_chat is a boolean")
	_, ok = out["runnable"].(bool)
	require.True(t, ok, "registry read: runnable is a boolean")
	// Type-scoped absentees for a Main with no executor and no warning.
	assert.NotContains(t, out, "executor", "registry read: no executor view without an executor block")
	assert.NotContains(t, out, "program_warning", "registry read: no program warning without an executor run risk")
	assert.NotContains(t, out, "workspace", "registry read: workspace stays out (S-15)")
	for _, name := range names {
		if name == "executor" || name == "program_warning" {
			continue // type-scoped: pinned absent above for this target
		}
		assert.Contains(t, out, name, "%s must be returned through the registry", name)
	}
}
