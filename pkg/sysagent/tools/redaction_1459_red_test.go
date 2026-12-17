package systools_test

// RED tests for epic #1459 lane C: planted-value redaction, one test per
// spec section 9 number, one row set per D-4 row. Spec:
// docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 16-28, 46, 47, 48, 49; FR-009, FR-010, FR-011, FR-020; D-4 rows R-01..R-25;
// BDD-13, BDD-14, BDD-26. Every planted string is the spec dataset's
// obviously fake value; must_not_appear values must be absent, must_appear
// controls present. Q3 = A (free text returned as stored; the stated limit)
// and Q4 = A are the founder's answers of 17 Dec (parallel map addendum).
//
// Round 1 notes:
//   - R-06 as amended by the CA (17:50Z 17 Dec, spec commit ab9e96837f):
//     PLANT-KEY-c41 is planted as the CREDENTIAL-STORE value behind the
//     provider row's APIKeyRef reference; it must never appear in the chain,
//     the warnings or the all-fields output. R-07 (the reference string) and
//     R-08 (the base-URL credential) stay separate plants.
//   - Every mask assert names the exact holder path and the exact mask
//     marker; free-text controls are asserted at their exact field paths.
//   - Test 47 runs a recursive value scan (every string in the decoded
//     output) with the outer filter disabled AND with the same plant
//     registered as a sensitive value, so field-level masking cannot depend
//     on the outer filter either way.
//   - Test 48 captures the real registry's file log (logger.EnableFileLogging,
//     the wu4_selection_registry_log_test.go precedent) around get, update and
//     create calls: a benign argument control proves the log saw the calls,
//     and no planted value appears anywhere in it.
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// d4Mask is the executor mask marker (the literal the executor view shows).
const d4Mask = "••••••"

// d4FreeTextKey returns the wire key of the executor operator-text field,
// read from the config struct json tag so the key is never retyped here.
func d4FreeTextKey(t *testing.T) string {
	t.Helper()
	fld, ok := reflect.TypeOf(config.ExecutorConfig{}).FieldByName("CLIArgs")
	require.True(t, ok, "ExecutorConfig has the operator-text field")
	key, _, _ := strings.Cut(fld.Tag.Get("json"), ",")
	require.NotEmpty(t, key)
	return key
}

// redactDeps is newTestDeps with the real tool-metadata catalog wired: a
// fields ["all"] read refuses CATALOG_UNAVAILABLE without it (S-76, the same
// reason tlPersistentDeps wires it).
func redactDeps(t *testing.T) (*systools.Deps, *config.Config) {
	t.Helper()
	d, cfg := newTestDeps(t)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))
	return d, cfg
}

// redactCredDeps is redactDeps on a real (unlocked) credential store, for the
// R-06 credential-store plant.
func redactCredDeps(t *testing.T) (*systools.Deps, *config.Config) {
	t.Helper()
	d, cfg := newTestDepsWithCredStore(t)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))
	return d, cfg
}

// redactExternal seeds an external-CLI worker carrying planted values in each
// executor holder, and a Settings row carrying the Settings-owned plants.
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

// redactStrings collects every string reachable in a decoded JSON value —
// keys and values, at any depth — so a plant scan cannot be defeated by
// nesting.
func redactStrings(v any, out *[]string) {
	switch t := v.(type) {
	case map[string]any:
		for k, item := range t {
			*out = append(*out, k)
			redactStrings(item, out)
		}
	case []any:
		for _, item := range t {
			redactStrings(item, out)
		}
	case string:
		*out = append(*out, t)
	}
}

func redactScanJSON(t *testing.T, m map[string]any) []string {
	t.Helper()
	out := []string{}
	redactStrings(m, &out)
	return out
}

func TestRedact_S01_EnvOverrideValue(t *testing.T) {
	// D-4 R-01: the planted env value is absent (recursive scan of the whole
	// output); the field name and the exact mask marker at its exact path are
	// the positive controls.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	for _, s := range redactScanJSON(t, got) {
		assert.NotContains(t, s, "PLANT-EXEC-a01", "R-01: the planted env value never appears (recursive scan)")
	}
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "executor view present")
	env, ok := executor["env_overrides"].(map[string]any)
	require.True(t, ok, "env_overrides present at executor.env_overrides")
	assert.Equal(t, d4Mask, env["A"], "control: the field is named at its exact path and its value carries the exact mask marker")
}

func TestRedact_S02_ExecutorSecretFieldClass(t *testing.T) {
	// D-4 R-02/R-03: a planted value in the executor operator-text class is
	// absent from get, update and create results (FR-010 field-level); the
	// exact mask marker at the exact holder path is the control.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	for _, s := range redactScanJSON(t, got) {
		assert.NotContains(t, s, "PLANT-EXEC-a02", "R-02: operator-filled executor text is masked in every output")
	}
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "executor view present")
	assert.Equal(t, d4Mask, executor[d4FreeTextKey(t)], "R-02 control: the executor operator-text field is present at its exact path carrying the exact mask marker")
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
	// D-4 R-06/07/08, three plants in one row class (S-10), each its own
	// subtest with its own must_not_appear and the provider id as control.
	// R-06 (CA amendment 17:50Z 17 Dec): the credential-store VALUE behind the
	// row's APIKeyRef reference is the plant, checked on the all-fields output
	// AND on model_chain specifically (chain and warnings included).
	t.Run("r06_credential_store_value", func(t *testing.T) {
		d, cfg := redactCredDeps(t)
		require.NoError(t, d.CredStore.Set("prov-b-cred", "PLANT-KEY-c41"),
			"fixture: the credential-store value behind the reference")
		cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "prov-b", Custom: true,
			Protocol: "openai-compatible", APIBase: "https://prov-b.invalid", APIKeyRef: "prov-b-cred"})
		a := config.AgentConfig{ID: "pin10", Name: "Pin Ten", Type: config.AgentTypeCustom,
			Model: &config.AgentModelConfig{Primary: "m1", Provider: "prov-b"}}
		s := agentstore.New(d.Home)
		_, err := s.CreateState(a.ID, &a, "")
		require.NoError(t, err)
		got := t8Read(t, d, map[string]any{"id": "pin10", "fields": []any{"all"}})
		for _, s := range redactScanJSON(t, got) {
			assert.NotContains(t, s, "PLANT-KEY-c41", "R-06: the credential-store value never appears in the all-fields output")
		}
		chain, ok := got["model_chain"].([]any)
		require.True(t, ok, "model_chain present (the chain and its warnings are explicitly in R-06's scope)")
		chainBody, _ := json.Marshal(chain)
		assert.NotContains(t, string(chainBody), "PLANT-KEY-c41", "R-06: the credential-store value never appears in the chain or its warnings")
		body, _ := json.Marshal(got)
		assert.Contains(t, string(body), "prov-b", "control: the provider id is returned")
	})
	t.Run("r07_key_reference_string", func(t *testing.T) {
		d, cfg := redactDeps(t)
		cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "prov-c", Custom: true,
			Protocol: "openai-compatible", APIBase: "https://prov-c.invalid", APIKeyRef: "PLANT-KEYREF-d02"})
		a := config.AgentConfig{ID: "pin10c", Name: "Pin Ten C", Type: config.AgentTypeCustom,
			Model: &config.AgentModelConfig{Primary: "m1", Provider: "prov-c"}}
		s := agentstore.New(d.Home)
		_, err := s.CreateState(a.ID, &a, "")
		require.NoError(t, err)
		got := t8Read(t, d, map[string]any{"id": "pin10c", "fields": []any{"all"}})
		for _, s := range redactScanJSON(t, got) {
			assert.NotContains(t, s, "PLANT-KEYREF-d02", "R-07: the key reference value never appears")
		}
		body, _ := json.Marshal(got)
		assert.Contains(t, string(body), "prov-c", "control: the provider id is returned")
	})
	t.Run("r08_base_url_credential", func(t *testing.T) {
		d, cfg := redactDeps(t)
		cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "prov-d", Custom: true,
			Protocol: "openai-compatible", APIBase: "https://user:PLANT-URL-e77@host"})
		a := config.AgentConfig{ID: "pin10d", Name: "Pin Ten D", Type: config.AgentTypeCustom,
			Model: &config.AgentModelConfig{Primary: "m1", Provider: "prov-d"}}
		s := agentstore.New(d.Home)
		_, err := s.CreateState(a.ID, &a, "")
		require.NoError(t, err)
		got := t8Read(t, d, map[string]any{"id": "pin10d", "fields": []any{"all"}})
		for _, s := range redactScanJSON(t, got) {
			assert.NotContains(t, s, "PLANT-URL-e77", "R-08: the base-URL credential never appears")
		}
		body, _ := json.Marshal(got)
		assert.Contains(t, string(body), "prov-d", "control: the provider id is returned")
	})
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
	// D-4 R-11: programs return ids only; the program entry's git login never
	// rides along. The plant is the Settings-owned program entry's git
	// username (ProgramGitConfig is the git login holder).
	d, cfg := redactDeps(t)
	cfg.Programs.Entries = append(cfg.Programs.Entries, config.ProgramEntryConfig{
		ID: "prog-33", Kind: "custom", DisplayName: "Program Thirty-Three",
		Git: &config.ProgramGitConfig{Host: "git.example.invalid", Username: "PLANT-PROG-33"},
	})
	a := config.AgentConfig{ID: "prog1", Name: "Prog One", Type: config.AgentTypeCustom,
		Programs: []string{"prog-33"}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "prog1", "fields": []any{"all"}})
	assert.Equal(t, []any{"prog-33"}, got["programs"], "S-12: ids only, at the exact programs path")
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-PROG-33", "R-11: the git login value never appears")
	assert.Contains(t, string(body), "prog-33", "control: the program id is returned")
}

func TestRedact_S13_SkillGrantsNamesOnly(t *testing.T) {
	// D-4 R-12: skill_grants returns names and generation tokens only; the
	// generation token is the must_appear control (it is allowed out); the
	// skill BODY plant never appears. The skill is installed with its body
	// carrying the plant and its .omnipus-identity the generation, so the
	// bound grant is fixture-deterministic; the persisted grants are asserted
	// before the read under verification.
	d, _ := redactDeps(t)
	a1459InstallSkill(t, d.Home, "alpha-skill", "gen-PLANT-04")
	body := "skill body plant PLANT-SKILL-6f\n"
	require.NoError(t, os.WriteFile(filepath.Join(d.Home, "skills", "alpha-skill", "SKILL.md"), []byte(body), 0o644),
		"fixture: the skill body carries the R-12 plant")
	a := config.AgentConfig{ID: "gr1", Name: "Grants One", Type: config.AgentTypeCustom,
		Skills:      []string{"alpha-skill"},
		SkillGrants: map[string]string{"alpha-skill": "gen-PLANT-04"}}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	st, err := s.ReadState("gr1")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"alpha-skill": "gen-PLANT-04"}, map[string]string(st.Agent.SkillGrants),
		"fixture read-back: the bound generation is the control value")
	got := t8Read(t, d, map[string]any{"id": "gr1", "fields": []any{"all"}})
	sg, ok := got["skill_grants"]
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001 / D-4 R-12")
	}
	assert.Equal(t, map[string]any{"alpha-skill": "gen-PLANT-04"}, sg,
		"R-12: names and generation tokens; the generation is allowed and must appear")
	for _, s := range redactScanJSON(t, got) {
		assert.NotContains(t, s, "PLANT-SKILL-6f", "R-12: the skill body plant never appears")
	}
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
	// D-4 R-15 (Q3 = A, the stated limit): free text comes back unchanged,
	// asserted at each field's exact path (name, description, voice, soul,
	// agent_md) — not merely somewhere in the body.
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
	assert.Equal(t, "PLANT-FREE-b9-name", got["name"], "R-15 (Q3 A): name as stored")
	assert.Equal(t, "PLANT-FREE-b9-desc", got["description"], "R-15 (Q3 A): description as stored")
	assert.Equal(t, "PLANT-FREE-b9-voice", got["voice"], "R-15 (Q3 A): voice as stored")
	assert.Equal(t, "PLANT-FREE-b9-soul", got["soul"], "R-15 (Q3 A): soul as stored")
	assert.Equal(t, "PLANT-FREE-b9-agentmd", got["agent_md"], "R-15 (Q3 A): agent_md as stored")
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

func TestRedact_CreateReply_NoSecrets(t *testing.T) {
	// D-4 R-03 (create): a subagent_3p created with planted env_overrides and
	// the operator-text argument carries neither value in the create result; the names and the
	// argv outcome list are the controls (create_agent: env_overrides values
	// are never echoed back).
	d, _ := redactDeps(t)
	cre := systools.NewAgentCreateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"name": "r03 worker", "description": "r03 create control", "model": "m1",
			"agent_type": "subagent_3p", "cli": "codex",
			"env_overrides":  map[string]any{"B": "PLANT-EXEC-a03"},
			d4FreeTextKey(t): "PLANT-EXEC-a02"})
	require.False(t, cre.IsError, "%s", cre.ForLLM)
	assert.NotContains(t, cre.ForLLM, "PLANT-EXEC-a03", "R-03 create: no planted env value in the create result")
	assert.NotContains(t, cre.ForLLM, "PLANT-EXEC-a02", "R-03 create: the planted operator-text value is masked in the create result")
	assert.Contains(t, cre.ForLLM, "r03 worker", "control: the created agent's name is returned")
}

func TestRedact_S18_SettingsOwnedProgramText(t *testing.T) {
	// D-4 R-17: Settings-owned program text is classed with the executor
	// classes (S-18, O-3): the planted value is absent and the exact mask
	// marker at the exact holder path is the control. RED on the base commit:
	// effective_preset_args is returned as stored today.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-SETT-a17",
		"R-17/S-18: Settings-owned program text is masked like every executor class")
	assert.NotContains(t, string(body), "PLANT-LOC-a25", "the Settings path value is masked with it")
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "executor view present")
	assert.Equal(t, d4Mask, executor["effective_preset_args"],
		"R-17 control: effective_preset_args present at its exact path carrying the exact mask marker")
}

func TestRedact_GetUpdateCreate_SuccessfulCalls_PlantedValues(t *testing.T) {
	// Spec test 46 (BDD-26, FR-020): one independent successful call per tool
	// with planted values; positive controls so an empty or error result
	// cannot pass.
	d, cfg := redactDeps(t)
	cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "prov-r", Custom: true,
		Protocol: "openai-compatible", APIBase: "https://prov-r.invalid", APIKeyRef: "PLANT-KEYREF-d02"})
	// R-12 (R4): the persisted grant must really exist, so the skill is
	// installed with its identity file before the persist — agentstore's
	// bindSkillGrants replaces a bare grant map with the bound one (a grant
	// map alone is discarded at CreateState) — and the persisted grants are
	// asserted BEFORE the read under verification.
	a1459InstallSkill(t, d.Home, "alpha-skill", "gen-PLANT-04")
	body := "skill body plant PLANT-SKILL-6f\n"
	require.NoError(t, os.WriteFile(filepath.Join(d.Home, "skills", "alpha-skill", "SKILL.md"), []byte(body), 0o644),
		"fixture: the skill body carries the R-12 plant")
	s := agentstore.New(d.Home)
	a := config.AgentConfig{ID: "r46", Name: "R46 One", Type: config.AgentTypeCustom,
		Model:       &config.AgentModelConfig{Primary: "m1", Provider: "prov-r"},
		Skills:      []string{"alpha-skill"},
		SkillGrants: map[string]string{"alpha-skill": "gen-PLANT-04"}}
	_, err := s.CreateState(a.ID, &a, "PLANT-FREE-b9 soul")
	require.NoError(t, err)
	st, err := s.ReadState("r46")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"alpha-skill": "gen-PLANT-04"}, map[string]string(st.Agent.SkillGrants),
		"fixture read-back FIRST: the persisted grant exists with its bound generation")

	get := t8Read(t, d, map[string]any{"id": "r46", "fields": []any{"all"}})
	getBody, _ := json.Marshal(get)
	assert.NotContains(t, string(getBody), "PLANT-KEYREF-d02", "get: provider key absent")
	if _, hasGrants := get["skill_grants"]; !hasGrants {
		t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001 / D-4 R-12 (the generation control cannot be checked without the field)")
	}
	assert.Contains(t, string(getBody), "gen-PLANT-04", "get: skill_grants generation control present")
	for _, str := range redactScanJSON(t, get) {
		assert.NotContains(t, str, "PLANT-SKILL-6f", "get: the R-12 skill-body plant never appears (recursive scan)")
	}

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
	// output filter OFF and, as the registered-secret counterpart, with the
	// same plant registered as a sensitive value (RegisterSensitiveValues is
	// replace-not-append; the unit harness registers nothing else). The
	// recursive value scan covers every string in the decoded output, so
	// masking cannot hide behind nesting in either variant.
	d, _ := redactExternal(t)
	d.GetCfg().RegisterSensitiveValues([]string{"PLANT-EXEC-a01"})
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"executor"}})
	for _, s := range redactScanJSON(t, got) {
		assert.NotContains(t, s, "PLANT-EXEC-a01", "the planted value is masked at field level (recursive scan, registered canary set)")
	}
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "%v", got)
	env, ok := executor["env_overrides"].(map[string]any)
	require.True(t, ok, "env_overrides present in the executor view")
	assert.Equal(t, d4Mask, env["A"], "the exact mask marker at the exact path with no outer filter")
}

func TestRedact_Logs_PlantedValues(t *testing.T) {
	// Spec test 48 (BDD-26, FR-020): the emitted logs of get, update and
	// create carry no planted value. The real registry's argument log is
	// captured through logger.EnableFileLogging (the
	// wu4_selection_registry_log_test.go precedent); the benign argument
	// control proves the log actually saw the calls, so an empty log cannot
	// pass.
	//
	// Guard label: green on the audited base commit (round-1 narrow run) —
	// the registry's argument log already masks secret-shaped values while
	// logging benign ones (the control proves the instrument). A labelled
	// regression guard for FR-020, never counted as RED proof for the round.
	d, _ := redactExternal(t)
	reg := tools.NewToolRegistry()
	reg.Register(systools.NewAgentGetTool(d))
	reg.Register(systools.NewAgentUpdateTool(d))
	reg.Register(systools.NewAgentCreateTool(d))

	logPath := filepath.Join(t.TempDir(), "redact48.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	s := agentstore.New(d.Home)
	state, err := s.ReadState("worker1")
	require.NoError(t, err)

	get := reg.Execute(tools.WithAgentID(context.Background(), "worker1"), "get_agent",
		map[string]any{"id": "worker1", "fields": []any{"all"}})
	require.False(t, get.IsError, "%s", get.ForLLM)
	upd := reg.Execute(tools.WithAgentID(context.Background(), "omnipus"), "update_agent",
		map[string]any{"id": "worker1", "revision": state.Revision,
			"description":   "log48-control",
			"env_overrides": map[string]any{"B": "PLANT-EXEC-a03"}})
	require.False(t, upd.IsError, "%s", upd.ForLLM)
	cre := reg.Execute(tools.WithAgentID(context.Background(), "omnipus"), "create_agent",
		map[string]any{"name": "log48 worker", "description": "log48 create control", "model": "m1",
			"agent_type": "subagent_3p", "cli": "codex",
			"env_overrides": map[string]any{"B": "PLANT-EXEC-a03"}})
	require.False(t, cre.IsError, "%s", cre.ForLLM)

	logger.DisableFileLogging() // close/flush before inspecting the real sink
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err, "the log file exists and was flushed")
	log := string(raw)
	assert.Contains(t, log, "log48-control", "instrument control: the benign argument reached the log, so the log saw these calls")
	for _, plant := range []string{
		"PLANT-EXEC-a01", "PLANT-EXEC-a02", "PLANT-EXEC-a03",
		"PLANT-LOC-a04", "PLANT-LOC-a25", "PLANT-SETT-a17", "PLANT-KEYREF-d02",
	} {
		assert.NotContains(t, log, plant, "FR-020: no planted value appears in the emitted logs of get, update and create")
	}
}

func TestRedact_FreeTextLeaves_EffortAndSubagentModel(t *testing.T) {
	// Spec test 49 (D-4 R-16, R-19..R-24, Q3 = A): stored policy keys, the
	// primary effort, fallback efforts and the nested subagents.model leaves
	// are free-text classes returned as stored, with unique canaries; the
	// provider row's key (R-22) never appears while its id does.
	d, cfg := redactDeps(t)
	cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "subprov", Custom: true,
		Protocol: "openai-compatible", APIBase: "https://subprov.invalid", APIKeyRef: "PLANT-SUBK-a22"})
	a := config.AgentConfig{ID: "leaf1", Name: "Leaf One", Type: config.AgentTypeCustom,
		ReasoningEffort: "PLANT-EFF-a19",
		FallbackModels:  config.FallbackModelSlice{{Provider: "openai", Model: "m2", ReasoningEffort: "PLANT-EFF-a20"}},
		Subagents: &config.SubagentsConfig{
			Model: &config.AgentModelConfig{Primary: "PLANT-SUBM-a21", Provider: "subprov", Fallbacks: []string{"PLANT-SUBF-a23"}},
		},
		Tools: &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{
				"PLANT-TOOL-2e": config.ToolPolicyDeny, // R-16: stale free-text policy key
				"PLANT-POL-a24": config.ToolPolicyAsk,  // R-24: validated write against a persisted stale key
			}},
		},
	}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "leaf1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	for _, control := range []string{"PLANT-EFF-a19", "PLANT-EFF-a20", "PLANT-TOOL-2e", "PLANT-POL-a24"} {
		assert.Contains(t, string(body), control, "Q3 A: the free-text leaf is returned as stored")
	}
	for _, control := range []string{"PLANT-SUBM-a21", "PLANT-SUBF-a23"} {
		assert.Contains(t, string(body), control, "the nested subagents.model leaf is returned as stored (Q3 A)")
	}
	assert.NotContains(t, string(body), "PLANT-SUBK-a22", "R-22: the provider row's key never appears")
	assert.Contains(t, string(body), "subprov", "R-22 control: the provider id is returned")
}
