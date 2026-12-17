package systools_test

// RED tests for epic #1459 lane C: the full stored definition read.
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 2, 3, 35, 41, 42; FR-001, FR-002; storage table 2.3a; BDD-01, BDD-02,
// BDD-23. Oracles: FR-001's field list, table 2.3a's null/absent/default
// semantics, the CA pins of 17 Dec (subagents always present, allow_agents []
// when none, subagents.model ABSENT when not set, present-with-empty-values
// when set but empty), and the contract field shapes in AgentDetail.yaml at
// 95d7c6e7ae. Figure/role/color expectations come from the spec's named
// normaliser (pkg/coreagent WireIdentity), per table 2.3a.
import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// a1459FullAgent sets every stored field of the definition (FR-001 list).
// Planted strings are the spec datasets' obviously fake values (D-4, D-1).
func a1459FullAgent() config.AgentConfig {
	created := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	mem := false
	temp := 0.2
	tokens := 4000
	iters := 7
	return config.AgentConfig{
		ID: "full1", Name: "Full One",
		Description: "PLANT-FREE-b9 description",
		Type:        config.AgentTypeCustom, Locked: true,
		Model: &config.AgentModelConfig{Primary: "claude-fable-5", Provider: "anthropic", Fallbacks: []string{"legacy-b9"}},
		ReasoningEffort: "high",
		MaxToolIterations: iters,
		Skills:     []string{"alpha-skill"},
		SkillGrants: map[string]string{"alpha-skill": "gen-PLANT-04"},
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

func a1459Fixture(t *testing.T, a config.AgentConfig, soul, agentMD string) (*systools.Deps, *agentstore.Store) {
	t.Helper()
	d, _ := newTestDeps(t)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, soul)
	require.NoError(t, err)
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

	figure, role, color := coreagent.WireIdentity(a.Figure, a.Role, a.Color)
	assert.Equal(t, "full1", got["id"])
	assert.Equal(t, "Full One", got["name"])
	assert.Equal(t, "PLANT-FREE-b9 description", got["description"])
	assert.Equal(t, "Main", got["type"], "detail type keeps the wireAgentType values (2.3a)")
	assert.Equal(t, true, got["locked"])
	assert.Equal(t, string(figure), got["figure"])
	assert.Equal(t, string(role), got["role"])
	assert.Equal(t, string(color), got["color"])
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
	require.NotEmpty(t, conn, "the seeded MCP binding is listed")
	assert.Contains(t, conn[0], "srv-1", "connectors carry the server id (S-11)")
}

func TestGetAgent_FieldSelection_OnlyIdRevisionName(t *testing.T) {
	// BDD-02 / US-1.2. Regression coverage: behaviour that already exists on
	// the base commit is pinned, not re-derived.
	a := a1459FullAgent()
	d, _ := a1459Fixture(t, a, "soul", "")
	got := t8Read(t, d, map[string]any{"id": "full1", "fields": []any{"name"}})
	assert.Equal(t, []string{"id", "name", "revision"}, t8ReadKeys(got))
	assert.Equal(t, "Full One", got["name"])
}

func TestGetAgent_FullFieldMapping_FromStorageTable(t *testing.T) {
	// Spec test 41 (BDD-23): every row of the 2.3a table, seeded from the
	// storage schema — not from AgentFieldNames. Sparse agent: unset against
	// explicitly set, null/empty semantics per 2.3a.
	a := config.AgentConfig{ID: "sparse1", Name: "Sparse One", Type: config.AgentTypeCustom}
	d, _ := a1459Fixture(t, a, "", "")
	got := a1459ReadAll(t, d, "sparse1")

	assert.Equal(t, "", got["model"], "2.3a: empty string when unset")
	assert.Equal(t, "", got["provider"], "2.3a: empty string when unset")
	assert.Nil(t, got["reasoning_effort"], "2.3a/S-19: null when unset")
	assert.Equal(t, []any{}, got["fallback_models"], "2.3a/S-20: [] when none")
	lf, ok := got["legacy_fallbacks"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.legacy_fallbacks not implemented — required by FR-001")
	}
	assert.Equal(t, []any{}, lf, "contract: [] when none")
	assert.Equal(t, true, got["memory_enabled"], "2.3a: the effective value; unset inherits the true default")
	assert.Nil(t, got["max_tool_iterations"], "2.3a: null when 0 or negative (normalised)")
	assert.Nil(t, got["context_window_override"], "2.3a: null when unset")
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

	sub, ok := got["subagents"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.subagents not implemented — required by FR-001 (CA pin: ALWAYS present, even with no subagent settings)")
	}
	subMap, isMap := sub.(map[string]any)
	require.True(t, isMap, "subagents is an object")
	assert.Equal(t, []any{}, subMap["allow_agents"], "CA pin: allow_agents is [] when none")
	_, hasModel := subMap["model"]
	assert.False(t, hasModel, "CA pin: subagents.model is ABSENT (key missing) when not set — not null, not {}")

	a1459TimePresent(t, got, "created_at") // stamped by the store; format is the oracle, not the instant
	a1459TimeNull(t, got, "updated_at")    // never PUT-updated: null when zero (2.3a)
}

func TestGetAgent_SparseOrphanedSkillOverrides(t *testing.T) {
	// Spec test 42 (BDD-23): orphaned and ungranted skill entries kept; a
	// composite subagents.model; modern and legacy fallbacks both set (the
	// modern list replaces, never merges); unset against set.
	mem := true
	a := config.AgentConfig{
		ID: "orphan1", Name: "Orphan One", Type: config.AgentTypeCustom, MemoryEnabled: &mem,
		Skills:      []string{"alpha-skill"},
		SkillGrants: map[string]string{"alpha-skill": "gen-alpha", "orphan-grant": "gen-orphan"},
		Model:       &config.AgentModelConfig{Primary: "claude-fable-5", Provider: "anthropic", Fallbacks: []string{"legacy-b9"}},
		FallbackModels: config.FallbackModelSlice{{Provider: "openai", Model: "gpt-3.5-turbo"}},
		Subagents: &config.SubagentsConfig{
			AllowAgents: []string{"helper-1"},
			Model:       &config.AgentModelConfig{Fallbacks: []string{"sub-fb-1"}},
		},
		Tools: &config.AgentToolsCfg{
			Skills: &config.AgentSkillsCfg{Policies: map[string]config.ToolPolicy{
				"never-installed": config.ToolPolicyDeny,
				"alpha-skill":     config.ToolPolicyAsk,
			}},
		},
	}
	d, _ := a1459Fixture(t, a, "", "")
	got := a1459ReadAll(t, d, "orphan1")

	sg, ok := got["skill_grants"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001")
	}
	assert.Equal(t, map[string]any{"alpha-skill": "gen-alpha", "orphan-grant": "gen-orphan"}, sg,
		"the orphaned grant (skill no longer in skills) is kept, not dropped")

	sso, ok := got["stored_skill_overrides"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.stored_skill_overrides not implemented — required by FR-001")
	}
	assert.Equal(t, map[string]any{"never-installed": "deny", "alpha-skill": "ask"}, sso,
		"raw stored skill policies: orphaned (not installed) and ungranted entries included (2.3a)")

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
	assert.Equal(t, map[string]any{"primary": "", "provider": "", "fallbacks": []any{"sub-fb-1"}}, subModel,
		"set but empty = object present with empty values (CA pin)")
}

func TestGetAgentThroughRegistry_AllFields(t *testing.T) {
	// Spec test 35 (integration): real registry, real store, real config; the
	// six new names are selectable through the registry's ValidateFieldsArg.
	a := a1459FullAgent()
	d, _ := a1459Fixture(t, a, "soul", "")
	reg := tools.NewToolRegistry()
	reg.Register(systools.NewAgentGetTool(d))
	r := reg.Execute(tools.WithAgentID(context.Background(), "full1"), "get_agent",
		map[string]any{"id": "full1", "fields": []any{"legacy_fallbacks", "skill_grants", "stored_skill_overrides", "subagents", "created_at", "updated_at"}})
	require.False(t, r.IsError, "the six new names are selectable (FR-002): %s", r.ForLLM)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.ForLLM), &out))
	for _, name := range []string{"legacy_fallbacks", "skill_grants", "stored_skill_overrides", "subagents", "created_at", "updated_at"} {
		assert.Contains(t, out, name, "%s must be returned through the registry", name)
	}
}
