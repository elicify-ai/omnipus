package systools_test

// RED tests for epic #1459 lane C: planted-value redaction, one test per
// spec section 9 number, one row set per D-4 row. Spec:
// docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 16-28, 46, 47, 49; FR-009, FR-010, FR-011; D-4 rows R-01..R-25; BDD-13,
// BDD-14, BDD-26. Every planted string is the spec dataset's obviously fake
// value; must_not_appear values must be absent, must_appear controls present.
// Q3 = A (free text returned as stored; the stated limit) and Q4 = A are the
// founder's answers of 17 Dec (parallel map addendum).
import (
	"context"
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// redactExternal seeds an external-CLI worker carrying planted values in each
// executor holder, and a Settings row carrying the Settings-owned plants.
// redactDeps is newTestDeps with the real tool-metadata catalog wired: a
// fields ["all"] read refuses CATALOG_UNAVAILABLE without it (S-76, the same
// reason tlPersistentDeps wires it).
func redactDeps(t *testing.T) (*systools.Deps, *config.Config) {
	t.Helper()
	d, cfg := newTestDeps(t)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))
	return d, cfg
}

func redactExternal(t *testing.T) (*systools.Deps, *config.Config) {
	t.Helper()
	d, cfg := redactDeps(t)
	a := config.AgentConfig{ID: "worker1", Name: "Worker One", Type: config.AgentTypeWorker,
		Subagents: &config.SubagentsConfig{Executor: &config.ExecutorConfig{
			Kind:         config.ExecutorKindExternalCLI,
			CLI:          "codex",
			CLIPath:      "PLANT-LOC-a04",
			CLIArgs:      "PLANT-EXEC-a02",
			EnvOverrides: map[string]string{"A": "PLANT-EXEC-a01"},
		}}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	if cfg.Sandbox.ThirdPartyAgents == nil {
		cfg.Sandbox.ThirdPartyAgents = &config.ThirdPartyAgentsConfig{CLIs: map[string]config.ThirdPartyCLIConfig{
			"codex": {Path: "PLANT-LOC-a25", PresetArgs: "PLANT-SETT-a17"},
		}}
	}
	return d, cfg
}

func TestRedact_S01_EnvOverrideValue(t *testing.T) {
	// D-4 R-01: the planted env value is absent; the field name and the
	// masked marker are the positive controls.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-EXEC-a01", "R-01: the planted env value never appears")
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "executor view present")
	env, ok := executor["env_overrides"].(map[string]any)
	require.True(t, ok, "env_overrides present")
	assert.Equal(t, "••••••", env["A"], "control: the field is named and its value masked")
}

func TestRedact_S02_ExecutorSecretFieldClass(t *testing.T) {
	// D-4 R-02/R-03: a planted value in the executor operator-text class is
	// absent from get, update and create results (FR-010 field-level).
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-EXEC-a02",
		"S-02: operator-filled executor text is masked in every output")
}

func TestRedact_S03_ProgramLocation(t *testing.T) {
	// D-4 R-04 + R-25: the stored program location and the effective Settings
	// location are distinct holders; a planted value in either is absent from
	// the output (S-03); the location label only is allowed.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-LOC-a04", "R-04: the stored location value never reaches the output")
	assert.NotContains(t, string(body), "PLANT-LOC-a25", "R-25: the effective Settings location value never reaches the output")
	assert.Contains(t, string(body), "codex", "the location is identified by its label only")
}

func TestRedact_S09_ProviderPinIsIdOnly(t *testing.T) {
	// D-4 R-05: the provider pin returns the id only; the provider row's key
	// never appears.
	d, cfg := redactDeps(t)
	// ModelConfig carries no plaintext key on the modern design — the row's
	// key material is the APIKeyRef reference (D-4 R-05: "the row key").
	cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "prov-a", Custom: true,
		Protocol: "openai-compatible", APIBase: "https://prov-a.invalid", APIKeyRef: "PLANT-PINKEY-c40"})
	a := config.AgentConfig{ID: "pin9", Name: "Pin Nine", Type: config.AgentTypeCustom,
		Model: &config.AgentModelConfig{Primary: "m1", Provider: "prov-a"}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "pin9", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-PINKEY-c40", "R-05: the row key value never appears")
	assert.Contains(t, string(body), "prov-a", "control: the provider id is returned")
}

func TestRedact_S10_ProviderRowKeyNeverInChain(t *testing.T) {
	// D-4 R-06/07/08: the provider row key, key reference and base-URL
	// credential are absent from get all, the chain and its warnings.
	d, cfg := redactDeps(t)
	// R-06's plaintext "provider row key" has no field on the modern
	// ModelConfig (the credential store replaced it); the stored secret
	// material reachable on a row is its APIKeyRef reference (R-07) and its
	// base-URL credential (R-08). Both are planted here; the reference value
	// stands in for the row key as the row's only key-bearing field.
	cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "prov-b", Custom: true,
		Protocol: "openai-compatible", APIBase: "https://user:PLANT-URL-e77@host",
		APIKeyRef: "PLANT-KEYREF-d02"})
	a := config.AgentConfig{ID: "pin10", Name: "Pin Ten", Type: config.AgentTypeCustom,
		Model: &config.AgentModelConfig{Primary: "m1", Provider: "prov-b"}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "pin10", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	for _, plant := range []string{"PLANT-KEYREF-d02", "PLANT-URL-e77"} {
		assert.NotContains(t, string(body), plant, "S-10: the provider row's secret material never appears")
	}
	assert.Contains(t, string(body), "prov-b", "control: the provider id is returned")
}

func TestRedact_S11_McpBindingIdsOnly(t *testing.T) {
	// D-4 R-09/R-10: MCP server env and header/URL token values never appear;
	// the server id and tool names are the controls.
	d, cfg := redactDeps(t)
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"srv-9": {Enabled: true,
		Env:     map[string]string{"K": "PLANT-MCP-ENV-1b"},
		Headers: map[string]string{"Authorization": "PLANT-MCP-HDR-8c"}}}
	a := config.AgentConfig{ID: "mcp1", Name: "Mcp One", Type: config.AgentTypeCustom,
		Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{Servers: []config.AgentMCPServerBinding{
			{ID: "srv-9", ToolsSpecified: true, Tools: []string{"srv9-tool"}},
		}}}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "mcp1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-MCP-ENV-1b", "R-09: server env value never appears")
	assert.NotContains(t, string(body), "PLANT-MCP-HDR-8c", "R-10: header/URL token never appears")
	assert.Contains(t, string(body), "srv-9", "control: server id")
	assert.Contains(t, string(body), "srv9-tool", "control: tool name")
}

func TestRedact_S12_ProgramsIdsOnly(t *testing.T) {
	// D-4 R-11: programs return ids only; no login values ride along.
	d, _ := redactDeps(t)
	a := config.AgentConfig{ID: "prog1", Name: "Prog One", Type: config.AgentTypeCustom,
		Programs: []string{"prog-33"}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "prog1", "fields": []any{"all"}})
	assert.Equal(t, []any{"prog-33"}, got["programs"], "S-12: ids only")
}

func TestRedact_S13_SkillGrantsNamesOnly(t *testing.T) {
	// D-4 R-12: skill_grants returns names and generation tokens only; the
	// generation token is the must_appear control (it is allowed out); no
	// skill body text exists in any output.
	d, _ := redactDeps(t)
	a := config.AgentConfig{ID: "gr1", Name: "Grants One", Type: config.AgentTypeCustom,
		Skills:      []string{"alpha-skill"},
		SkillGrants: map[string]string{"alpha-skill": "gen-PLANT-04"}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "gr1", "fields": []any{"all"}})
	sg, ok := got["skill_grants"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001 / D-4 R-12")
	}
	assert.Equal(t, map[string]any{"alpha-skill": "gen-PLANT-04"}, sg,
		"R-12: names and generation tokens; the generation is allowed and must appear")
}

func TestRedact_S14_SubagentFields(t *testing.T) {
	// D-4 R-13: allow_agents ids and the nested model slug are the allowed,
	// must-appear values (no secret field exists in S-14).
	d, _ := redactDeps(t)
	a := config.AgentConfig{ID: "sub14", Name: "Sub Fourteen", Type: config.AgentTypeCustom,
		Subagents: &config.SubagentsConfig{
			AllowAgents: []string{"helper-1"},
			Model:       &config.AgentModelConfig{Primary: "weird-PLANT-MODEL-slug", Provider: "subprov"},
		}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "sub14", "fields": []any{"all"}})
	sub, ok := got["subagents"].(map[string]any)
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.subagents not implemented — required by FR-001 / D-4 R-13")
	}
	assert.Equal(t, []any{"helper-1"}, sub["allow_agents"], "R-13: the ids are returned")
	subModel, hasModel := sub["model"].(map[string]any)
	require.True(t, hasModel, "the nested model object is present when set (CA pin)")
	assert.Equal(t, "weird-PLANT-MODEL-slug", subModel["primary"], "R-13: the slug is returned as stored")
	assert.Equal(t, "subprov", subModel["provider"], "R-13: the provider id is returned")
}

func TestRedact_S08_ModelSlugEchoOnlyAsStored(t *testing.T) {
	// D-4 R-14: the stored slug appears in the chain warning as stored and
	// nothing else of the model config rides along.
	d, cfg := redactDeps(t)
	cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "openai", Model: "m2"})
	a := config.AgentConfig{ID: "slug25", Name: "Slug Echo", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: "m1", Provider: "anthropic"},
		FallbackModels: config.FallbackModelSlice{{Provider: "openai", Model: "weird-PLANT-MODEL-slug"}}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "slug25", "fields": []any{"model_chain"}})
	chain, _ := got["model_chain"].([]any)
	require.Len(t, chain, 2)
	row, _ := chain[1].(map[string]any)
	w, _ := row["warning"].(string)
	assert.Contains(t, w, "weird-PLANT-MODEL-slug", "R-14: the warning contains the stored slug")
}

func TestRedact_FreeText_S04to07_S16_ReturnedAsStored(t *testing.T) {
	// D-4 R-15 (Q3 = A, the stated limit): free text comes back unchanged.
	// Unique canaries per field; must_appear kept apart from must_not_appear.
	d, _ := redactDeps(t)
	a := config.AgentConfig{ID: "free1", Name: "PLANT-FREE-b9-name", Description: "PLANT-FREE-b9-desc",
		Voice: "PLANT-FREE-b9-voice", Type: config.AgentTypeCustom}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "PLANT-FREE-b9-soul")
	require.NoError(t, err)
	state, err := s.ReadState("free1")
	require.NoError(t, err)
	md := "PLANT-FREE-b9-agentmd"
	_, err = s.MutateStateWithAgentMD("free1", state.Revision, nil, nil, &md)
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "free1", "fields": []any{"all"}})
	for _, control := range []string{"PLANT-FREE-b9-name", "PLANT-FREE-b9-desc", "PLANT-FREE-b9-voice", "PLANT-FREE-b9-soul", "PLANT-FREE-b9-agentmd"} {
		body, _ := json.Marshal(got)
		assert.Contains(t, string(body), control, "R-15 (Q3 A): free text is returned as stored — the documented limit")
	}
}

func TestRedact_UpdateReply_NoSecrets(t *testing.T) {
	// D-4 R-03 (update): the update reply's executor block names outcomes,
	// never environment values.
	d, _ := redactExternal(t)
	s := agentstore.New(d.Home)
	state, err := s.ReadState("worker1")
	require.NoError(t, err)
	r := systools.NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"id": "worker1", "revision": state.Revision,
			"env_overrides": map[string]any{"B": "PLANT-EXEC-a03"}})
	require.False(t, r.IsError, "%s", r.ForLLM)
	assert.NotContains(t, r.ForLLM, "PLANT-EXEC-a03", "R-03: no planted value in the update reply")
	assert.NotContains(t, r.ForLLM, "PLANT-EXEC-a01", "the pre-existing planted env value stays masked in the reply")
	st, err := s.ReadState("worker1")
	require.NoError(t, err)
	assert.Equal(t, "PLANT-EXEC-a03", st.Agent.Subagents.Executor.EnvOverrides["B"], "the value was stored (masked only in output)")
}

func TestRedact_S18_SettingsOwnedProgramText(t *testing.T) {
	// D-4 R-17: Settings-owned program text is classed with the executor
	// classes (S-18, O-3): the planted value is absent and the marker is the
	// control. RED on the base commit: effective_preset_args is returned
	// as stored today.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-SETT-a17",
		"R-17/S-18: Settings-owned program text is masked like every executor class")
	assert.NotContains(t, string(body), "PLANT-LOC-a25", "the Settings path value is masked with it")
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "executor view present")
	_, hasPreset := executor["effective_preset_args"]
	assert.True(t, hasPreset, "the field exists in the view (masked, not dropped)")
}

func TestRedact_GetUpdateCreate_SuccessfulCalls_PlantedValues(t *testing.T) {
	// Spec test 46 (BDD-26, FR-020): one independent successful call per tool
	// with planted values; positive controls so an empty or error result
	// cannot pass.
	d, cfg := redactDeps(t)
	cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "prov-r", Custom: true,
		Protocol: "openai-compatible", APIBase: "https://prov-r.invalid", APIKeyRef: "PLANT-KEYREF-d02"})
	s := agentstore.New(d.Home)
	a := config.AgentConfig{ID: "r46", Name: "R46 One", Type: config.AgentTypeCustom,
		Model:       &config.AgentModelConfig{Primary: "m1", Provider: "prov-r"},
		SkillGrants: map[string]string{"alpha-skill": "gen-PLANT-04"}}
	_, err := s.CreateState(a.ID, &a, "PLANT-FREE-b9 soul")
	require.NoError(t, err)

	get := t8Read(t, d, map[string]any{"id": "r46", "fields": []any{"all"}})
	getBody, _ := json.Marshal(get)
	assert.NotContains(t, string(getBody), "PLANT-KEYREF-d02", "get: provider key absent")
	if _, hasGrants := get["skill_grants"]; !hasGrants {
		t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001 / D-4 R-12 (the generation control cannot be checked without the field)")
	}
	assert.Contains(t, string(getBody), "gen-PLANT-04", "get: skill_grants generation control present")

	state, err := s.ReadState("r46")
	require.NoError(t, err)
	upd := systools.NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"id": "r46", "revision": state.Revision, "description": "updated desc"})
	require.False(t, upd.IsError, "%s", upd.ForLLM)
	assert.NotContains(t, upd.ForLLM, "PLANT-KEYREF-d02", "update: provider key absent")
	assert.Contains(t, upd.ForLLM, "r46", "update: saved id control present")

	cre := systools.NewAgentCreateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"name": "r46 new worker", "description": "created", "model": "m1", "provider": "prov-r", "agent_type": "Subagent"})
	require.False(t, cre.IsError, "%s", cre.ForLLM)
	assert.NotContains(t, cre.ForLLM, "PLANT-KEYREF-d02", "create: provider key absent")
	assert.Contains(t, cre.ForLLM, "r46 new worker", "create: agent name control present")
}

func TestRedact_OuterFilterDisabled_FieldLevel(t *testing.T) {
	// Spec test 47 (FR-010): field-level protection proven with the outer
	// output filter OFF. The unit harness installs no outer output filter —
	// whatever masking is seen here is the result builder's own, field-level.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"executor"}})
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "%v", got)
	env, ok := executor["env_overrides"].(map[string]any)
	require.True(t, ok, "env_overrides present in the executor view")
	assert.Equal(t, "••••••", env["A"], "the planted value is masked at field level with no outer filter")
	assert.NotContains(t, executor, "PLANT-EXEC-a01")
}

func TestRedact_Logs_PlantedValues(t *testing.T) {
	// Spec test 48 (BDD-26, FR-020): the emitted logs of get, update and
	// create carry no planted value.
	//
	// BLOCKED in RED: there is no seam to capture a tool call's emitted logs
	// (pkg/logger exposes no capture hook, and the tools log through it and
	// slog). Asserting absence from logs without capture would be vacuous.
	t.Fatal("BLOCKED: no log-capture seam for pkg/logger/slog in tool tests — required by FR-020 / D-4 / spec section 9 test 48")
}

func TestRedact_FreeTextLeaves_EffortAndSubagentModel(t *testing.T) {
	// Spec test 49 (D-4 R-16, R-19..R-24, Q3 = A): stored policy keys, the
	// primary effort, fallback efforts and the nested subagents.model leaves
	// are free-text classes returned as stored, with unique canaries.
	d, _ := redactDeps(t)
	a := config.AgentConfig{ID: "leaf1", Name: "Leaf One", Type: config.AgentTypeCustom,
		ReasoningEffort: "PLANT-EFF-a19",
		FallbackModels:  config.FallbackModelSlice{{Provider: "openai", Model: "m2", ReasoningEffort: "PLANT-EFF-a20"}},
		Subagents: &config.SubagentsConfig{
			Model: &config.AgentModelConfig{Primary: "PLANT-SUBM-a21", Provider: "subprov", Fallbacks: []string{"PLANT-SUBF-a23"}},
		},
		Tools: &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"PLANT-TOOL-2e": config.ToolPolicyDeny}},
		},
	}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "leaf1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	for _, control := range []string{"PLANT-EFF-a19", "PLANT-EFF-a20", "PLANT-TOOL-2e"} {
		assert.Contains(t, string(body), control, "Q3 A: the free-text leaf is returned as stored")
	}
	for _, control := range []string{"PLANT-SUBM-a21", "PLANT-SUBF-a23", "subprov"} {
		assert.Contains(t, string(body), control, "the nested subagents.model leaf is returned as stored (Q3 A)")
	}
}
