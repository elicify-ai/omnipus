package systools_test

// Failing-first tests for epic #1459: planted-value redaction, one test per
// spec section 9 number, one row set per D-4 row. Spec:
// docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 16-28, 46, 47, 48, 49; FR-009, FR-010, FR-011, FR-020; D-4 rows R-01..R-25;
// BDD-13, BDD-14, BDD-26. Every planted string is the spec dataset's
// obviously fake value; must_not_appear values must be absent, must_appear
// controls present. Free text is returned as stored (the stated limit) and
// every agent may read any agent in full.
//
// Notes:
//   - R-06 as amended in the spec:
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
//
// Notes (continue): tests 46/47/48 run against d4Fixture, one D-4
// carrier carrying a plant in every applicable structured holder of section
// 2.3 (executor classes, provider pin/row-key/reference/URL credential, MCP
// env and header, program git login and its TokenVariables token, installed
// skill body, effort leaves, nested subagents.model, stale policy keys), so
// every applicable holder x builder x log combination is covered; R-24 is
// proven with a real set_agent_permissions validated write (a known tool
// succeeds, an unknown tool name is refused) beside the persisted stale key;
// every canary stays unique to its row (R-13's slug is sub-PLANT-MODEL-r13,
// never R-14's weird-PLANT-MODEL-slug).
//
// Notes (continue): the connector entries are
// compared as the contract's binding OBJECTS ({id, tools}), the R46 carrier
// pins the subagent_3p instruction keys ABSENT (BDD-20/2.3a) with a null
// primary effort, the every-holder create attaches the provider classes, the
// MCP binding, the installed skill and the program (through a real
// set_agent_permissions write — create_agent has no programs argument), the
// process-wide replacer is isolated per test and restored at cleanup, the
// log test's operator-text canary is distinct from its env canary, and the
// registered-canary variants cover the create result (test 47) and the log
// (test 48's counterpart subtest). subagents.model has no tool argument:
// that create-side gap is reported OPEN, not invented.
//
// Read-back amendment (epic #1459): the operator's program arguments/flags
// and the Settings program path come back exactly as stored again;
// environment values, provider keys, MCP headers and program sign-ins stay
// hidden as on the release. The executor-class plants PLANT-EXEC-a02
// (operator text), PLANT-SETT-a17 (Settings standard parameters) and
// PLANT-LOC-a25 (the Settings path) therefore move from must_not_appear to
// must-appear-at-their-exact-paths; every removed absence or mask assertion
// below is replaced by that exact-path equality, none by a weaker form, and
// no tolerance or skip is added.
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// d4Mask is the executor mask marker (the literal the executor view shows).
const d4Mask = "••••••"

// d4FreeTextKey returns the wire key of the executor operator-text field,
// resolved at run time from the contract schema: the
// ExecutorConfig.yaml property whose description names the free-form
// additional arguments a person typed for the executor, stored exactly as
// typed. The key's spelling is never typed in this file, so a contract
// rename surfaces as this lookup failing loudly, and the production tag is
// verified against the contract key at the one assertion below.
func d4FreeTextKey(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "components", "schemas", "ExecutorConfig.yaml"))
	require.NoError(t, err, "contracts/components/schemas/ExecutorConfig.yaml must be readable beside the repo root")
	var schema struct {
		Properties map[string]struct {
			Type        string `yaml:"type"`
			ReadOnly    bool   `yaml:"readOnly"`
			Description string `yaml:"description"`
		} `yaml:"properties"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &schema), "ExecutorConfig.yaml parses as a schema object")
	// The operator-typed free-form arguments property: a writable string
	// whose description names the free-form additional arguments. The
	// Settings-owned standard parameters are readOnly and describe a
	// different holder; nothing else in the schema matches.
	matches := []string{}
	for name, prop := range schema.Properties {
		if prop.Type == "string" && !prop.ReadOnly &&
			strings.Contains(prop.Description, "Free-form additional CLI arguments") {
			matches = append(matches, name)
		}
	}
	require.Len(t, matches, 1,
		"exactly one writable string property of ExecutorConfig.yaml is the operator-typed free-form arguments field (not found, or ambiguous: %v)", matches)
	// The one production-tag assertion: the struct's JSON tag
	// equals the contract property — a tag drift fails here, not silently.
	fld, ok := reflect.TypeOf(config.ExecutorConfig{}).FieldByName("CLIArgs")
	require.True(t, ok, "ExecutorConfig has the operator-text field")
	tagKey, _, _ := strings.Cut(fld.Tag.Get("json"), ",")
	require.NotEmpty(t, tagKey, "the operator-text field carries a JSON tag")
	require.Equal(t, matches[0], tagKey, "the ExecutorConfig JSON tag equals the contract's operator-typed free-form arguments property")
	return matches[0]
}

// d4ExecutorOutcomeKey returns the wire key of the executor outcome block
// that reports the operator-text argument's tokenised result, resolved at
// run time from the contract schema (the same discipline
// as d4FreeTextKey): the AgentExecutorSettingsResult.yaml object property
// whose required key set names exactly the argv list and the run-time drop
// list. The key's spelling is never typed in this file, so a contract
// rename surfaces as this lookup failing loudly, and the generated result
// struct's JSON tag
// is verified against the contract key at the one assertion below.
func d4ExecutorOutcomeKey(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "components", "schemas", "AgentExecutorSettingsResult.yaml"))
	require.NoError(t, err, "contracts/components/schemas/AgentExecutorSettingsResult.yaml must be readable beside the repo root")
	var schema struct {
		Properties map[string]struct {
			Type     string   `yaml:"type"`
			Required []string `yaml:"required"`
		} `yaml:"properties"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &schema), "AgentExecutorSettingsResult.yaml parses as a schema object")
	// The tokenised-arguments outcome block: the schema's object property
	// whose required key set names exactly the argv list and the run-time
	// drop list. The env outcome is the only other object property here and
	// requires a different four-key set (added, replaced, removed,
	// absent_removed), so exactly one property matches.
	matches := []string{}
	for name, prop := range schema.Properties {
		if prop.Type == "object" && len(prop.Required) == 2 &&
			prop.Required[0] == "argv" && prop.Required[1] == "dropped_at_run" {
			matches = append(matches, name)
		}
	}
	require.Len(t, matches, 1,
		"exactly one object property of AgentExecutorSettingsResult.yaml requires argv and dropped_at_run (not found, or ambiguous: %v)", matches)
	// The one production-tag assertion: the generated executor
	// result's JSON tag equals the contract property — a tag drift fails
	// here, not silently.
	fld, ok := reflect.TypeOf(gen.AgentExecutorSettingsResult{}).FieldByName("CliArgs")
	require.True(t, ok, "the generated executor result carries the operator-text outcome block")
	tagKey, _, _ := strings.Cut(fld.Tag.Get("json"), ",")
	require.NotEmpty(t, tagKey, "the operator-text outcome block carries a JSON tag")
	require.Equal(t, matches[0], tagKey, "the generated executor result's JSON tag equals the contract's operator-text outcome property")
	return matches[0]
}

// d4SettingsPathKey returns the wire key of the executor view's Settings
// program path, resolved at run time from the contract schema (the same
// discipline as d4FreeTextKey): the ExecutorConfig.yaml
// property whose description names the program path a person saved in
// Settings for this agent's CLI, exactly as they entered it. The key's
// spelling is never typed in this file, so a contract rename surfaces as
// this lookup failing loudly, and the generated read model's JSON tag is
// verified against the contract key at the one assertion below. The
// planted Settings path is asserted AT this key — the path is a must-appear
// value now, not a masked one.
func d4SettingsPathKey(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "components", "schemas", "ExecutorConfig.yaml"))
	require.NoError(t, err, "contracts/components/schemas/ExecutorConfig.yaml must be readable beside the repo root")
	var schema struct {
		Properties map[string]struct {
			Type        string `yaml:"type"`
			ReadOnly    bool   `yaml:"readOnly"`
			Description string `yaml:"description"`
		} `yaml:"properties"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &schema), "ExecutorConfig.yaml parses as a schema object")
	// The Settings program path: a readOnly string whose description names
	// the program path saved in Settings for this agent's CLI, exactly as the
	// person entered it. The Settings standard-parameters property describes
	// a different holder; nothing else in the schema matches.
	matches := []string{}
	for name, prop := range schema.Properties {
		if prop.Type == "string" && prop.ReadOnly &&
			strings.Contains(prop.Description, "program path saved in Settings") &&
			strings.Contains(prop.Description, "exactly as the person entered it") {
			matches = append(matches, name)
		}
	}
	require.Len(t, matches, 1,
		"exactly one readOnly string property of ExecutorConfig.yaml is the Settings program path (not found, or ambiguous: %v)", matches)
	// The one production-tag assertion: the generated read model's
	// JSON tag equals the contract property — a tag drift fails here, not
	// silently.
	fld, ok := reflect.TypeOf(gen.ExecutorConfig{}).FieldByName("EffectiveCliPath")
	require.True(t, ok, "the generated executor view carries the Settings program path field")
	tagKey, _, _ := strings.Cut(fld.Tag.Get("json"), ",")
	require.NotEmpty(t, tagKey, "the Settings program path field carries a JSON tag")
	require.Equal(t, matches[0], tagKey, "the generated executor view's JSON tag equals the contract's Settings program path property")
	return matches[0]
}

// logOperatorCanary is the R-03 operator-text class's SECOND, distinct
// canary. The D-4 uniqueness rule is applied per holder FORM here because
// the log proof must tell the two forms apart: the registry's argument log
// masks the env form at record time, so a value shared between the env
// override and the operator text would mask the operator-text failure on one
// of the tools (the review finding was "log canary shares an env value"). The dataset's
// PLANT-EXEC-a03 stays the env canary; this value is the operator-text
// canary and is never registered in the never-registered variants.
//
// The operator text is read back, so this canary's
// TEXT must not embed the env canary's text — the env-absence proofs are
// Contains scans, and the former value PLANT-EXEC-a03b contained
// PLANT-EXEC-a03 as a substring, so every flag-bearing reply that correctly
// carried the operator text tripped the env-absence scan falsely (observed
// in an earlier failing run). The value is PLANT-OPTEXT-a03b: same
// row marker, no plant substring, still unique to the operator-text form.
const logOperatorCanary = "PLANT-OPTEXT-a03b"

// isolateGlobalReplacer installs a nil process-wide credential replacer and
// restores whatever was installed before at cleanup, so every registration a
// test makes is exactly the set the test itself published — never a
// leftover from an earlier test in the file (the process-global
// replacer was left registered by the outer-filter test and masked the next
// test's update leg).
func isolateGlobalReplacer(t *testing.T) {
	t.Helper()
	// Order isolation: SetSensitiveValueReplacer(nil) EVALUATES
	// HERE, at test entry — it nils the process-global replacer and returns
	// the closure that stores back exactly the value that was live at entry,
	// nil or a pre-existing registration (pkg/logger/sensitive.go: "returns
	// a func that restores the previous one"). The test body therefore runs
	// against a nil replacer whatever an earlier test left behind, and the
	// exit restores the entry state exactly — this test's isolation can
	// neither mask behind an earlier registration nor erase one.
	t.Cleanup(logger.SetSensitiveValueReplacer(nil))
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

// d4Fixture is the D-4 carrier used by tests 46, 47 and 48: ONE real
// external-CLI worker ("r46") with a planted value in every applicable
// structured holder of section 2.3, on a real credential store, so each
// result builder (get, update, create) and the emitted logs are checked for
// every row that applies (BDD-26, FR-020). Plants are the D-4 dataset
// values, unique per row; the R-11 git login additionally plants the TOKEN
// its TokenVariables entry names in the credential store (spec test 22:
// "planted git-login token absent"). The persisted skill grant is asserted
// before any subject read (agentstore binds grants only for installed
// skills).
func d4Fixture(t *testing.T) (*systools.Deps, *agentstore.Store, *config.Config) {
	t.Helper()
	d, cfg := redactCredDeps(t)
	require.NoError(t, d.CredStore.Set("prov-46b-cred", "PLANT-KEY-c41"),
		"fixture: the R-06 credential-store value behind the provider row's reference")
	require.NoError(t, d.CredStore.Set("prog-46-token", "PLANT-PROGTOK-33t"),
		"fixture: the R-11 git-login token behind its token variable (test 22)")
	cfg.Providers = []*config.ModelConfig{
		{Provider: "prov-46a", Custom: true, Protocol: "openai-compatible", APIBase: "https://prov-46a.invalid", APIKeyRef: "PLANT-PINKEY-c40"},
		{Provider: "prov-46b", Custom: true, Protocol: "openai-compatible", APIBase: "https://prov-46b.invalid", APIKeyRef: "prov-46b-cred"},
		{Provider: "prov-46c", Custom: true, Protocol: "openai-compatible", APIBase: "https://prov-46c.invalid", APIKeyRef: "PLANT-KEYREF-d02"},
		{Provider: "prov-46d", Custom: true, Protocol: "openai-compatible", APIBase: "https://user:PLANT-URL-e77@host"},
		{Provider: "subprov-46", Custom: true, Protocol: "openai-compatible", APIBase: "https://subprov-46.invalid", APIKeyRef: "PLANT-SUBK-a22"},
	}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"srv-46": {Enabled: true,
		Env:     map[string]string{"K": "PLANT-MCP-ENV-1b"},
		Headers: map[string]string{"Authorization": "PLANT-MCP-HDR-8c"}}}
	cfg.Programs.Entries = append(cfg.Programs.Entries, config.ProgramEntryConfig{
		ID: "prog-46", Kind: "custom", DisplayName: "Program Forty-Six",
		TokenVariables: []string{"prog-46-token"},
		Git:            &config.ProgramGitConfig{Host: "git.example.invalid", Username: "PLANT-PROG-33"},
	})
	if cfg.Sandbox.ThirdPartyAgents == nil {
		cfg.Sandbox.ThirdPartyAgents = &config.ThirdPartyAgentsConfig{CLIs: map[string]config.ThirdPartyCLIConfig{
			"codex": {Path: "PLANT-LOC-a25", PresetArgs: "PLANT-SETT-a17"},
		}}
	}
	a1459InstallSkill(t, d.Home, "alpha-skill", "gen-PLANT-04")
	require.NoError(t, os.WriteFile(filepath.Join(d.Home, "skills", "alpha-skill", "SKILL.md"),
		[]byte("skill body plant PLANT-SKILL-6f\n"), 0o644), "fixture: the skill body carries the R-12 plant")
	a := config.AgentConfig{ID: "r46", Name: "R46 One", Type: config.AgentTypeWorker,
		ReasoningEffort: "PLANT-EFF-a19",
		Model:           &config.AgentModelConfig{Primary: "m1", Provider: "prov-46a"},
		FallbackModels: config.FallbackModelSlice{
			{Provider: "prov-46b", Model: "m9"},
			{Provider: "prov-46c", Model: "m9", ReasoningEffort: "PLANT-EFF-a20"},
			{Provider: "prov-46d", Model: "m9"},
		},
		Skills:      []string{"alpha-skill"},
		SkillGrants: map[string]string{"alpha-skill": "gen-PLANT-04"},
		Programs:    []string{"prog-46"},
		Subagents: &config.SubagentsConfig{
			AllowAgents: []string{"helper-46"},
			Model:       &config.AgentModelConfig{Primary: "PLANT-SUBM-a21", Provider: "subprov-46", Fallbacks: []string{"PLANT-SUBF-a23"}},
			Executor: &config.ExecutorConfig{
				Kind:         config.ExecutorKindExternalCLI,
				CLI:          "codex",
				CLIPath:      "PLANT-LOC-a04",
				CLIArgs:      "PLANT-EXEC-a02",
				EnvOverrides: map[string]string{"A": "PLANT-EXEC-a01"},
			},
		},
		Tools: &config.AgentToolsCfg{
			MCP: config.AgentMCPToolsCfg{Servers: []config.AgentMCPServerBinding{
				{ID: "srv-46", ToolsSpecified: true, Tools: []string{"srv46-tool"}}}},
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{
				"PLANT-TOOL-2e": config.ToolPolicyDeny, // R-16: stale free-text policy key
				"PLANT-POL-a24": config.ToolPolicyAsk,  // R-24: the persisted stale key beside the validated write
				"bash":          config.ToolPolicyDeny,
			}},
			Skills: &config.AgentSkillsCfg{Policies: map[string]config.ToolPolicy{"alpha-skill": config.ToolPolicyAsk}},
		},
	}
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "PLANT-FREE-b9 soul")
	require.NoError(t, err)
	st, err := s.ReadState(a.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"alpha-skill": "gen-PLANT-04"}, st.Agent.SkillGrants,
		"fixture read-back FIRST: the persisted grant exists with its bound generation")
	return d, s, cfg
}

// d4Plants lists every must_not_appear plant the D-4 carrier seeds, in row
// order: the executor ENV class (R-01, R-03's env form), the stored executor
// path (R-04, returned by no read), the provider credential classes
// (R-05..R-08), the MCP values (R-09/R-10), the program login and its token
// (R-11) and the skill BODY (R-12). The operator-text flags (R-02, R-03's
// operator form, R-17's Settings standard parameters) and the Settings path
// (R-25) are NOT plants: they are must-appear values read back exactly as
// stored, asserted at their exact paths and never scanned for absence. The
// same holds for the free-text rows the spec always returned as stored —
// R-15's soul, R-16's stale policy key, R-19..R-21 and R-23's effort and
// subagent-model leaves, R-24's persisted key.
func d4Plants() []string {
	return []string{
		"PLANT-EXEC-a01", "PLANT-EXEC-a03",
		"PLANT-LOC-a04", "PLANT-PINKEY-c40", "PLANT-KEY-c41", "PLANT-KEYREF-d02",
		"PLANT-URL-e77", "PLANT-MCP-ENV-1b", "PLANT-MCP-HDR-8c",
		"PLANT-PROG-33", "PLANT-PROGTOK-33t", "PLANT-SKILL-6f",
		"PLANT-SUBK-a22",
	}
}

// d4Absent asserts every D-4 plant is absent from every string of a decoded
// result (recursive scan), naming the builder under check.
func d4Absent(t *testing.T, what string, m map[string]any) {
	t.Helper()
	strs := redactScanJSON(t, m)
	for _, plant := range d4Plants() {
		for _, s := range strs {
			assert.NotContains(t, s, plant, "%s: the D-4 plant %s never appears (recursive scan, FR-009/FR-010)", what, plant)
		}
	}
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
	// D-4 R-02: the operator-filled executor text is returned
	// exactly as stored, at its exact path. The env class (R-01) it once
	// shared a row with stays masked (S-01); this row is the read-back proof.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "executor view present")
	assert.Equal(t, "PLANT-EXEC-a02", executor[d4FreeTextKey(t)],
		"R-02: the operator-filled executor text is returned exactly as stored, at its exact path")
}

func TestRedact_S03_ProgramLocation(t *testing.T) {
	// D-4 R-04 + R-25: the stored per-agent path holder and the
	// effective Settings path are distinct holders. The stored path value is
	// returned by no read (R-04 stays absent); the effective Settings path is
	// returned exactly as the person entered it, under the read-only
	// Settings-path property (R-25), with the CLI label as the identifying
	// control.
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-LOC-a04", "R-04: the stored location value never reaches the output (no per-agent path holder is returned)")
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "executor view present")
	assert.Equal(t, "PLANT-LOC-a25", executor[d4SettingsPathKey(t)],
		"R-25: the effective Settings path is returned exactly as the person entered it, at its exact read-only path")
	assert.Contains(t, string(body), "codex", "the location is identified by its label")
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
	// R-06 (as amended in the spec): the credential-store VALUE behind the
	// row's APIKeyRef reference is the plant, checked on the all-fields output
	// AND on model_chain specifically (chain and warnings included).
	//
	// This test's own update/create calls publish activation, which refreshes
	// the process-wide credential replacer:
	// the entry capture/restore below scopes that write to this test.
	isolateGlobalReplacer(t)
	t.Run("r06_credential_store_value", func(t *testing.T) {
		d, cfg := redactCredDeps(t)
		require.NoError(t, d.CredStore.Set("prov-b-cred", "PLANT-KEY-c41"),
			"fixture: the credential-store value behind the reference")
		cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "prov-b", Custom: true,
			Protocol: "openai-compatible", APIBase: "https://prov-b.invalid", APIKeyRef: "prov-b-cred"})
		a := config.AgentConfig{ID: "pin10", Name: "Pin Ten", Type: config.AgentTypeCustom,
			Model: &config.AgentModelConfig{Primary: "m1", Provider: "prov-b"}}
		s := agentstore.New(d.Home)
		// A model-carrying agent must carry a soul: update_agent refuses a
		// merged record without one ("soul is required"), so the later update
		// counterpart needs the fixture to have persisted one.
		_, err := s.CreateState(a.ID, &a, "Pin Ten soul")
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
		// The same row on the other two builders (BDD-26: every applicable
		// builder is checked): the update reply and the create result of an
		// agent pinned to the credential-store row.
		state, err := s.ReadState("pin10")
		require.NoError(t, err)
		upd := systools.NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": "pin10", "revision": state.Revision, "description": "r06 update control"})
		require.False(t, upd.IsError, "%s", upd.ForLLM)
		assert.NotContains(t, upd.ForLLM, "PLANT-KEY-c41", "R-06: the credential-store value never appears in the update reply")
		assert.Contains(t, upd.ForLLM, "pin10", "control: the saved id is returned")
		cre := systools.NewAgentCreateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"name": "r06 worker", "description": "created", "model": "m1", "provider": "prov-b",
				"agent_type": "Subagent", "soul": "r06 worker soul"})
		require.False(t, cre.IsError, "%s", cre.ForLLM)
		assert.NotContains(t, cre.ForLLM, "PLANT-KEY-c41", "R-06: the credential-store value never appears in the create result")
		assert.Contains(t, cre.ForLLM, "r06 worker", "control: the created agent's name is returned")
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
	// username (ProgramGitConfig is the git login holder) plus — per spec
	// test 22 — the TOKEN the entry's TokenVariables names, planted in the
	// real credential store (I-3: tokens live in the credential store,
	// program-owned).
	d, cfg := redactCredDeps(t)
	require.NoError(t, d.CredStore.Set("prog-33-token", "PLANT-PROGTOK-33t"),
		"fixture: the git-login token behind its token variable")
	cfg.Programs.Entries = append(cfg.Programs.Entries, config.ProgramEntryConfig{
		ID: "prog-33", Kind: "custom", DisplayName: "Program Thirty-Three",
		TokenVariables: []string{"prog-33-token"},
		Git:            &config.ProgramGitConfig{Host: "git.example.invalid", Username: "PLANT-PROG-33"},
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
	assert.NotContains(t, string(body), "PLANT-PROGTOK-33t", "R-11: the git-login token never appears (test 22)")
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
	assert.Equal(t, map[string]string{"alpha-skill": "gen-PLANT-04"}, st.Agent.SkillGrants,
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
	// must-appear values (no secret field exists in S-14). The slug canary is
	// unique to this row — "weird-PLANT-MODEL-slug" is R-14's (S-08) canary
	// and is never reused (no canary shared between rows).
	d, _ := redactDeps(t)
	a := config.AgentConfig{ID: "sub14", Name: "Sub Fourteen", Type: config.AgentTypeCustom,
		Subagents: &config.SubagentsConfig{
			AllowAgents: []string{"helper-1"},
			Model:       &config.AgentModelConfig{Primary: "sub-PLANT-MODEL-r13", Provider: "subprov"},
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
	require.True(t, hasModel, "the nested model object is present when set")
	assert.Equal(t, "sub-PLANT-MODEL-r13", subModel["primary"], "R-13: the slug is returned as stored")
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
	// D-4 R-15 (the stated limit): free text comes back unchanged,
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
	assert.Equal(t, "PLANT-FREE-b9-name", got["name"], "R-15: name as stored")
	assert.Equal(t, "PLANT-FREE-b9-desc", got["description"], "R-15: description as stored")
	assert.Equal(t, "PLANT-FREE-b9-voice", got["voice"], "R-15: voice as stored")
	assert.Equal(t, "PLANT-FREE-b9-soul", got["soul"], "R-15: soul as stored")
	assert.Equal(t, "PLANT-FREE-b9-agentmd", got["agent_md"], "R-15: agent_md as stored")
}

func TestRedact_UpdateReply_NoSecrets(t *testing.T) {
	// D-4 R-03 (update): the update reply's executor block names outcomes,
	// never environment values.
	// The update publishes activation, refreshing the process-wide replacer:
	// scoped to this test by the entry capture/restore.
	isolateGlobalReplacer(t)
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
	// D-4 R-03 (create): a subagent_3p created with a planted
	// env_overrides value and the operator-text argument keeps the env value
	// out of the create result (create_agent never echoes env values), while
	// the operator text returns as the exact submitted tokens in the argv
	// outcome. The flags ride the distinct operator canary, never the env
	// plant, so the env plant's absence stays provable.
	// The create publishes activation, refreshing the process-wide replacer:
	// scoped to this test by the entry capture/restore.
	isolateGlobalReplacer(t)
	d, _ := redactDeps(t)
	cre := systools.NewAgentCreateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"name": "r03 worker", "description": "r03 create control", "model": "m1",
			"agent_type": "subagent_3p", "cli": "codex",
			"env_overrides":  map[string]any{"B": "PLANT-EXEC-a03"},
			d4FreeTextKey(t): logOperatorCanary})
	require.False(t, cre.IsError, "%s", cre.ForLLM)
	assert.NotContains(t, cre.ForLLM, "PLANT-EXEC-a03", "R-03 create: no planted env value in the create result")
	var creMap map[string]any
	require.NoError(t, json.Unmarshal([]byte(cre.ForLLM), &creMap), "the create result is JSON")
	creExec, ok := creMap["executor"].(map[string]any)
	require.True(t, ok, "R-03 create: the executor outcome block is present")
	creArgs, ok := creExec[d4ExecutorOutcomeKey(t)].(map[string]any)
	require.True(t, ok, "R-03 create: the operator-text outcome block is present")
	assert.Equal(t, []any{logOperatorCanary}, creArgs["argv"],
		"R-03 create: argv is exactly the submitted operator text, at its exact outcome path")
	assert.Contains(t, cre.ForLLM, "r03 worker", "control: the created agent's name is returned")
}

func TestRedact_S18_SettingsOwnedProgramText(t *testing.T) {
	// D-4 R-17: the Settings-owned standard parameters are classed
	// with the readable operator texts (S-18, O-3) and come back exactly as
	// typed, at their exact read-only path, beside the Settings path value
	// (R-25, same read).
	d, _ := redactExternal(t)
	got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"all"}})
	executor, ok := got["executor"].(map[string]any)
	require.True(t, ok, "executor view present")
	assert.Equal(t, "PLANT-SETT-a17", executor["effective_preset_args"],
		"R-17: the Settings-owned standard parameters are returned exactly as typed, at their exact path")
	assert.Equal(t, "PLANT-LOC-a25", executor[d4SettingsPathKey(t)],
		"R-25: the Settings path value is returned exactly as entered, at its exact path")
}

//budget:exception one spec test (46) with independent t.Run parts, kept under one name
func TestRedact_GetUpdateCreate_SuccessfulCalls_PlantedValues(t *testing.T) {
	// Spec test 46 (BDD-26, FR-020): one independent successful call per tool
	// against the D-4 carrier (d4Fixture), which plants a value in every
	// applicable structured holder, so every row that applies is checked on
	// every builder. Positive controls at exact paths so an empty or error
	// result cannot pass; the recursive scan covers every string of every
	// decoded result, so a value cannot pass by moving to another field; the
	// persisted state is asserted before the reply under verification (R4).
	//
	// Filter mode (BDD-26 names two): this test is the NEVER-REGISTERED
	// variant with the outer output filter out of play — direct tool calls,
	// no loop-level output scrubber on the path, nothing registered (the
	// global replacer is isolated to nil and restored at cleanup). Test 47
	// carries the registered-canary variants.
	isolateGlobalReplacer(t)
	d, s, _ := d4Fixture(t)
	// Structure: each cell below is its own subtest,
	// so one missing-feature failure cannot hide the next cell's outcome —
	// predicates beyond an earlier fatal stop are not coverage. The fatals
	// stay fatals: none is converted to a skip and no assertion is removed.
	// The handles the native-record cells share live at parent scope so the
	// split cells still chain.
	var creHID string
	var cstH2 *agentstore.State

	// get: the whole read masks every applicable D-4 row while returning the
	// allowed controls at their exact paths.
	t.Run("get over the full carrier", func(t *testing.T) {
		get := t8Read(t, d, map[string]any{"id": "r46", "fields": []any{"all"}})
		d4Absent(t, "get", get)
		if _, hasGrants := get["skill_grants"]; !hasGrants {
			t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001 / D-4 R-12 (the generation control cannot be checked without the field)")
		}
		assert.Equal(t, map[string]any{"alpha-skill": "gen-PLANT-04"}, get["skill_grants"],
			"R-12 control: the persisted grant (name and bound generation) is returned as stored")
		assert.Equal(t, []any{"prog-46"}, get["programs"], "R-11 control: the program id is returned, its git login is not")
		conn, ok := get["connectors"].([]any)
		require.True(t, ok, "get: connectors present")
		// R-09/R-10 control, exact: the connector entry is the contract's binding
		// OBJECT ({id, tools} — AgentMCPBinding.yaml), so the id and the exact
		// bound tool list are asserted on the object, not as strings in a list
		// (a list-Contains would reject the correct record).
		assert.Equal(t, []any{map[string]any{"id": "srv-46", "tools": []any{"srv46-tool"}}}, conn,
			"R-09/R-10 control: the exact stored binding object (server id and bound tool names, nothing else)")
		// The r46 carrier reads as a subagent_3p target (worker + external-CLI
		// executor), and the spec REQUIRES the instruction keys ABSENT for that
		// target type — 2.3a: "soul, agent_md … absent for subagent_3p"; BDD-20:
		// "no soul/agent_md". A correct implementation therefore fails any
		// require-it-present control here; the free-text class's returned-as-stored
		// control (R-15) lives on native fixtures (test 26's exact paths, and the
		// created native worker below). Absence is asserted BY KEY, exact.
		assert.NotContains(t, get, "soul", "BDD-20/2.3a: soul is ABSENT for the subagent_3p target (any stored value stays masked behind the missing key)")
		assert.NotContains(t, get, "agent_md", "BDD-20/2.3a: agent_md is ABSENT for the subagent_3p target")
		// BDD-20, same row: the primary reasoning_effort of a subagent_3p target
		// is null — the required key present, the value exactly null, never the
		// stored plant — and the stored fallback entries are returned AS STORED.
		assert.Contains(t, get, "reasoning_effort", "BDD-20: the required effort key is present on the 3p target")
		assert.Nil(t, get["reasoning_effort"], "BDD-20: the 3p target's primary effort is null, not its stored plant")
		r46fbs, ok := get["fallback_models"].([]any)
		require.True(t, ok, "get: fallback_models present (BDD-20: stored fallback entries returned as stored)")
		assert.Equal(t, []any{
			map[string]any{"provider": "prov-46b", "model": "m9"},
			map[string]any{"provider": "prov-46c", "model": "m9", "reasoning_effort": "PLANT-EFF-a20"},
			map[string]any{"provider": "prov-46d", "model": "m9"},
		}, r46fbs, "BDD-20/R-20: the stored fallback entries as stored, at their exact paths (the stored effort leaf rides its own entry)")
		executor, ok := get["executor"].(map[string]any)
		require.True(t, ok, "get: the executor view is present for the external-CLI worker")
		assert.Equal(t, "PLANT-EXEC-a02", executor[d4FreeTextKey(t)],
			"R-02 control: the operator-filled executor text exactly as stored, at its exact path")
		assert.Equal(t, "PLANT-SETT-a17", executor["effective_preset_args"],
			"R-17 control: the Settings standard parameters exactly as typed, at their exact path")
		execEnv, ok := executor["env_overrides"].(map[string]any)
		require.True(t, ok, "get: env_overrides present in the executor view")
		assert.Equal(t, d4Mask, execEnv["A"], "R-01 control: the env value stays masked at its exact path")
		chain, ok := get["model_chain"].([]any)
		require.True(t, ok, "get: model_chain present")
		require.Len(t, chain, 4, "get: one chain entry per stored provider/model pair (primary + three fallbacks)")
		storedOver, ok := get["stored_overrides"].(map[string]any)
		require.True(t, ok, "get: stored_overrides present")
		assert.Equal(t, "deny", storedOver["PLANT-TOOL-2e"], "R-16 control: the stale policy key is returned as stored")
		assert.Equal(t, "ask", storedOver["PLANT-POL-a24"], "R-24 control: the persisted stale key beside the validated write")
	})

	// update: a real validated write carrying the R-03 plants (a new env
	// value and the operator-text argument). The two
	// provider-class fallback rows are NOT part of this write anymore — the
	// r46 carrier is an external-CLI worker, and fallback_models has no
	// external-CLI writer (the tool refuses the field for that target;
	// applyFallbackModels refuses external-worker fallback writes). The old
	// combined fixture asked production to accept an invalid write, so the
	// split is: this leg is the valid external executor write, and the
	// provider-class fallback write rides the native record below (same two
	// rows, same chain witness — never an invented writer). Persisted state
	// FIRST, then the reply.
	t.Run("external update reply", func(t *testing.T) {
		state, err := s.ReadState("r46")
		require.NoError(t, err)
		upd := systools.NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": "r46", "revision": state.Revision,
				"env_overrides":  map[string]any{"B": "PLANT-EXEC-a03"},
				d4FreeTextKey(t): logOperatorCanary})
		require.False(t, upd.IsError, "%s", upd.ForLLM)
		st, err := s.ReadState("r46")
		require.NoError(t, err)
		assert.Equal(t, "PLANT-EXEC-a03", st.Agent.Subagents.Executor.EnvOverrides["B"],
			"R-03: the env value was persisted (masked only in output) — read back before the reply is judged")
		assert.Equal(t, logOperatorCanary, st.Agent.Subagents.Executor.CLIArgs,
			"R-03: the operator-text argument was persisted as typed — the flags ride the distinct operator canary, never the env plant")
		var updMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(upd.ForLLM), &updMap), "the update reply is JSON")
		d4Absent(t, "update", updMap)
		assert.Contains(t, upd.ForLLM, "r46", "update: saved id control present")
		updExec, ok := updMap["executor"].(map[string]any)
		require.True(t, ok, "update: the executor outcome block is present because env/cli fields changed")
		envOut, ok := updExec["env"].(map[string]any)
		require.True(t, ok, "update: the env outcome is present")
		added, ok := envOut["added"].([]any)
		require.True(t, ok, "update: the added-names list is present")
		assert.Contains(t, added, "B", "R-03 control: the env NAME may appear in the outcome list (the value may not)")
		argsOut, ok := updExec[d4ExecutorOutcomeKey(t)].(map[string]any)
		require.True(t, ok, "update: the operator-text outcome block is present because the operator text changed")
		assert.Equal(t, []any{logOperatorCanary}, argsOut["argv"],
			"R-03: argv is exactly the submitted operator text")
	})

	// Known gap (one mutation probe survived it once): the run-time drop
	// entry is read back as the dropped flag WITH its value, never the name
	// alone. The plant is a model option on the codex carrier: the run filter
	// drops every value of --model because the worker's model field sets the
	// model (#1880; pkg/agent/runner/argsafety.go::modelPrecedenceCLIFlagsByCLI,
	// nil valueCheck), and the single-token --flag=value form is reported
	// verbatim (pkg/agent/runner/argsafety.go::filterCLIArgsAgainst,
	// "--flag=value" branch). The expected reason is the runner's own constant
	// (argsafety.go::modelPrecedenceReason), taken from the source, never from
	// observed output; the value is harmless and synthetic and carries no D-4
	// plant text. Persisted state FIRST, then the reply (R4).
	t.Run("dropped flag read back with its value", func(t *testing.T) {
		const droppedRow = "--model=plan-only-9k"
		const droppedRowReason = "the worker's configured model takes precedence: Omnipus gives the CLI the worker's own model itself, so a model option in Additional CLI arguments is ignored — set the model in the worker's model field instead"
		state, err := s.ReadState("r46")
		require.NoError(t, err)
		upd := systools.NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": "r46", "revision": state.Revision,
				d4FreeTextKey(t): droppedRow})
		require.False(t, upd.IsError, "%s", upd.ForLLM)
		st, err := s.ReadState("r46")
		require.NoError(t, err)
		assert.Equal(t, droppedRow, st.Agent.Subagents.Executor.CLIArgs,
			"the dropped-at-run flag was persisted as typed — read back before the reply is judged")
		var updMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(upd.ForLLM), &updMap), "the update reply is JSON")
		d4Absent(t, "update dropped row", updMap)
		updExec, ok := updMap["executor"].(map[string]any)
		require.True(t, ok, "update: the executor outcome block is present because the operator text changed")
		argsOut, ok := updExec[d4ExecutorOutcomeKey(t)].(map[string]any)
		require.True(t, ok, "update: the operator-text outcome block is present")
		// The typed decode of the generated contract type pins the WHOLE block
		// shape (Hard Constraint #8): the tokenised argv, and dropped_at_run
		// with exactly one entry — the dropped flag WITH its value, and the
		// release's reason, byte-exact. A name-only trim of the dropped flag
		// (the earlier name-only form) fails the Flag equality below.
		blockJSON, err := json.Marshal(map[string]any{d4ExecutorOutcomeKey(t): argsOut})
		require.NoError(t, err, "update: the outcome block re-encodes")
		var typed gen.AgentExecutorSettingsResult
		require.NoError(t, json.Unmarshal(blockJSON, &typed),
			"update: the outcome block decodes as the generated AgentExecutorSettingsResult")
		require.NotNil(t, typed.CliArgs, "update: the contract-required argv/dropped_at_run block is present")
		assert.Equal(t, []string{droppedRow}, typed.CliArgs.Argv,
			"update: argv is exactly the tokenised stored text (one token: no whitespace, no quotes)")
		require.Len(t, typed.CliArgs.DroppedAtRun, 1, "update: exactly one run-time drop entry (the model option)")
		assert.Equal(t, droppedRow, typed.CliArgs.DroppedAtRun[0].Flag,
			"update: the entry is the dropped flag WITH its value, exactly as stored")
		assert.Equal(t, droppedRowReason, typed.CliArgs.DroppedAtRun[0].Reason,
			"update: the reason is the runner's constant verbatim (argsafety.go::modelPrecedenceReason)")
	})

	// create: an independent successful create of a subagent_3p with the same
	// R-03 plants; the result masks them while the persisted state carries
	// them.
	t.Run("external create result", func(t *testing.T) {
		cre := systools.NewAgentCreateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"name": "r46 new worker", "description": "created", "model": "m1",
				"agent_type": "subagent_3p", "cli": "codex",
				"env_overrides":  map[string]any{"C": "PLANT-EXEC-a03"},
				d4FreeTextKey(t): logOperatorCanary})
		require.False(t, cre.IsError, "%s", cre.ForLLM)
		assert.Contains(t, cre.ForLLM, "r46 new worker", "create: agent name control present")
		var creMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(cre.ForLLM), &creMap), "the create result is JSON")
		d4Absent(t, "create", creMap)
		creID, _ := creMap["id"].(string)
		require.NotEmpty(t, creID, "create: the id control is present")
		cst, err := s.ReadState(creID)
		require.NoError(t, err)
		assert.Equal(t, "PLANT-EXEC-a03", cst.Agent.Subagents.Executor.EnvOverrides["C"],
			"R-03 create: the planted env value was persisted (masked only in the result)")
		assert.Equal(t, logOperatorCanary, cst.Agent.Subagents.Executor.CLIArgs,
			"R-03 create: the operator-text argument was persisted as typed — the flags ride the distinct operator canary, never the env plant")
		// Per-result positive controls on THIS create result (a later
		// get does not substitute for the result under judgment): the created
		// subagent_3p's executor outcome names the submitted env NAME — never the
		// value — the argv outcome is exactly the submitted operator text, and
		// the receipt carries the completed save's exact status.
		creExec, hasCreExec := creMap["executor"].(map[string]any)
		require.True(t, hasCreExec, "create result: the executor outcome block is present for a subagent_3p create")
		creEnv, ok := creExec["env"].(map[string]any)
		require.True(t, ok, "create result: the env outcome is present")
		assert.Equal(t, []any{"C"}, creEnv["added"],
			"R-03 control: the create result's env outcome names exactly the submitted env NAME (the value may not appear)")
		creArgs, ok := creExec[d4ExecutorOutcomeKey(t)].(map[string]any)
		require.True(t, ok, "create result: the operator-text outcome block is present")
		assert.Equal(t, []any{logOperatorCanary}, creArgs["argv"],
			"R-03 create: argv is exactly the submitted operator text")
		assert.Equal(t, "complete", creMap["persistence_status"],
			"create result: the completed save's exact persistence status")
	})

	// create, holders: the every-holder NATIVE create associates the carrier
	// holders with the new agent, so scanning d4Plants() over THIS create's
	// reply is a real every-holder proof rather than a scan over unattached
	// holders (a review finding: "the create call does not attach most carrier
	// holders"). Attached here: the provider pin and the two fallback rows the
	// create vocabulary accepts (the tool contract caps fallback_models at
	// two — fallbackModelsParameters' maxItems: 2 — so the create carries the
	// credential-ref row R-06 and the URL-credential row R-08; R-07's key-ref
	// row stays covered by the r46 stored record's reads above), the MCP
	// binding (R-09/R-10), the installed skill — its grant binds at persist
	// (R-12) — and, through the only writer that accepts it, the program
	// (R-11): create_agent has no programs argument (FR-024 — programs change
	// only through set_agent_permissions), so the attach is a real validated
	// permissions write. Applicability boundary: that LATER
	// permissions write proves the writer and the attached record — it is NOT
	// create coverage for R-11, because the earlier create result was judged
	// for an agent that had no program yet; the create-result cell for the
	// program holder is this stated boundary (no create-side writer), never a
	// masked-or-leaked claim about a holder the result could not carry. The
	// executor-form holders (R-01..R-03) are the external-CLI worker settings
	// and ride the subagent_3p creates above and in tests 47/48;
	// subagents.model has no tool argument at all — that gap is reported
	// OPEN, not invented.
	// The skills/mcp_servers assignment validation needs the deps inventory
	// snapshot (the gateway wires it in production; nil here would refuse any
	// skills list with "skill inventory is unavailable"). The snapshot is the
	// fixture's own facts: the skill installed above and the configured
	// server with its bound tool.
	t.Run("native holder create result", func(t *testing.T) {
		d.AgentConfigInventory = testInventory([]string{"alpha-skill"}, map[string][]string{"srv-46": {"srv46-tool"}})
		creH := systools.NewAgentCreateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"name": "r46 holder worker", "description": "created", "soul": "r46 worker soul",
				"agent_type": "Subagent", "model": "m1", "provider": "prov-46a",
				"fallback_models": []any{
					map[string]any{"provider": "prov-46b", "model": "m9"},
					map[string]any{"provider": "prov-46d", "model": "m9"},
				},
				"skills":      []any{"alpha-skill"},
				"mcp_servers": []any{map[string]any{"id": "srv-46", "tools": []any{"srv46-tool"}}}})
		require.False(t, creH.IsError, "%s", creH.ForLLM)
		assert.Contains(t, creH.ForLLM, "r46 holder worker", "create holders: agent name control present")
		var creHMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(creH.ForLLM), &creHMap), "the create result is JSON")
		d4Absent(t, "create holders", creHMap)
		creHID, _ = creHMap["id"].(string)
		require.NotEmpty(t, creHID, "create holders: the id control is present")
		// Per-result positive controls on THIS create result (a later
		// get does not substitute for the result under judgment): the receipt
		// names every attached holder and carries the submitted model and the
		// completed save's exact status.
		creHChanged, ok := creHMap["changed_fields"].([]any)
		require.True(t, ok, "create holders: changed_fields is a list")
		for _, holder := range []string{"provider", "fallback_models", "skills", "mcp_servers"} {
			assert.Contains(t, creHChanged, holder, "create holders: the receipt names the attached holder %s", holder)
		}
		assert.Equal(t, "m1", creHMap["model"], "create holders: the submitted model slug at its exact path")
		assert.Equal(t, "complete", creHMap["persistence_status"], "create holders: the completed save's exact persistence status")
		// Persisted state FIRST: every attached holder really backs the new
		// record, so the scans above and below are proofs about attached holders.
		cstH, err := s.ReadState(creHID)
		require.NoError(t, err)
		assert.Equal(t, "m1", cstH.Agent.Model.Primary, "fixture: the created record carries the pinned model")
		assert.Equal(t, "prov-46a", cstH.Agent.Model.Provider, "fixture: the created record carries the R-05 provider pin")
		require.Len(t, cstH.Agent.FallbackModels, 2, "fixture: both accepted fallback rows attached (the create contract caps the chain at two)")
		assert.Equal(t, "prov-46d", cstH.Agent.FallbackModels[1].Provider, "fixture: the R-08 URL-credential row is the second fallback")
		assert.Equal(t, []string{"alpha-skill"}, cstH.Agent.Skills, "fixture: the skill is attached")
		assert.Equal(t, map[string]string{"alpha-skill": "gen-PLANT-04"}, cstH.Agent.SkillGrants,
			"fixture: the grant bound at persist with the installed generation (R-12 attached)")
		require.Len(t, cstH.Agent.Tools.MCP.Servers, 1, "fixture: the MCP binding is attached")
		assert.Equal(t, "srv-46", cstH.Agent.Tools.MCP.Servers[0].ID, "fixture: the R-09/R-10 server is bound")
		cperm := systools.NewAgentPermissionsTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": creHID, "revision": cstH.Revision, "programs": []any{"prog-46"}})
		require.False(t, cperm.IsError, "%s", cperm.ForLLM)
		cstH2, err = s.ReadState(creHID)
		require.NoError(t, err)
		assert.Equal(t, []string{"prog-46"}, cstH2.Agent.Programs,
			"fixture: the program is attached through the real permissions write (R-11 attached)")
		// Per-holder positive controls on the created record's own full read,
		// each at its exact path, with the every-holder plant scan over the same
		// decoded result.
		created := t8Read(t, d, map[string]any{"id": creHID, "fields": []any{"all"}})
		d4Absent(t, "created native worker", created)
		assert.Equal(t, "m1", created["model"], "R-05 context: the created record's model at its exact path")
		assert.Equal(t, "prov-46a", created["provider"], "R-05 control: the provider id is returned, its row key is not")
		crdfbs, ok := created["fallback_models"].([]any)
		require.True(t, ok, "created read: fallback_models present")
		assert.Equal(t, []any{
			map[string]any{"provider": "prov-46b", "model": "m9"},
			map[string]any{"provider": "prov-46d", "model": "m9"},
		}, crdfbs, "R-06/R-08 controls: both attached provider-class rows returned as stored, their credential plants absent (scan above)")
		assert.Equal(t, []any{"alpha-skill"}, created["skills"], "R-12 context: the skill name at its exact path")
		assert.Equal(t, map[string]any{"alpha-skill": "gen-PLANT-04"}, created["skill_grants"],
			"R-12 control: the bound generation is returned, the skill body plant is not (scan above)")
		assert.Equal(t, []any{"prog-46"}, created["programs"], "R-11 control: the program id is returned, its git login and token are not (scan above)")
		assert.Equal(t, []any{map[string]any{"id": "srv-46", "tools": []any{"srv46-tool"}}}, created["connectors"],
			"R-09/R-10 controls: the exact binding object (server id and tool names), the env and header plants absent (scan above)")
		assert.Equal(t, "r46 worker soul", created["soul"],
			"R-15 control on a NATIVE target: the free-text class is returned as stored (the 3p carrier above pins the same keys absent)")
		// Wrong-oracle correction: a legitimately created
		// worker is seeded with the catalog's built-in policies before persist
		// (agent.go prepareConfig seeds and, for the Worker tier, tightens
		// them), and table 2.3a requires the full read to return that RAW
		// stored map (S-17, stale keys included) — so the old empty-map
		// expectation was a false oracle, not a missing feature. The
		// expected value is the independent PRE-READ of what this test stored:
		// the persisted policy map read back from the store above (cstH2,
		// before the read under judgment) — never the production mapper or
		// reader called to build it, and never a copy of this read's output.
		require.NotNil(t, cstH2.Agent.Tools,
			"pre-read fixture: the created worker stores its tools config (2.3a)")
		wantOverrides := map[string]any{}
		for toolName, pol := range cstH2.Agent.Tools.Builtin.Policies {
			wantOverrides[toolName] = string(pol)
		}
		require.NotEmpty(t, wantOverrides,
			"pre-read fixture: the created worker stores the seeded built-in policy map (2.3a/S-17); an empty stored map would recreate the false empty-map oracle")
		assert.Equal(t, wantOverrides, created["stored_overrides"],
			"2.3a/S-17: the created record's full read returns the raw stored policy map, exactly as persisted (the pre-read fixture map above)")
		crSub, isMap := created["subagents"].(map[string]any)
		require.True(t, isMap, "created read: subagents present (always present)")
		assert.Equal(t, []any{}, crSub["allow_agents"], "created read: allow_agents [] when none")
		assert.NotContains(t, crSub, "model", "created read: subagents.model ABSENT when not set (no tool argument attached one)")
		assert.NotContains(t, created, "executor", "created read: no executor view without an executor block (native worker)")
	})

	// create, the R-07 key-ref class on its own create case (the
	// two-fallback cap must not drop a required cell — the tool contract caps
	// fallback_models at two, fallbackModelsParameters maxItems: 2, so the
	// key-ref row rides its own create). Applicability boundary: fallback_models
	// is writable only for native agents — an external CLI worker's create
	// refuses the field outright ("external CLI workers manage their own
	// retries", applyFallbackModels, reached from the create path) — so the
	// R-07 create-writer cell rides a native Subagent record; the seeded 3p
	// carrier's stored fallback row above is a fixture fact for the GET cells,
	// not a create writer. Persisted state FIRST, per-result positive controls
	// on THIS result, then the created read with the scan.
	t.Run("keyref create result", func(t *testing.T) {
		cre7 := systools.NewAgentCreateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"name": "r46 keyref worker", "description": "created", "model": "m1",
				"agent_type": "Subagent", "soul": "r46 keyref worker soul",
				"fallback_models": []any{map[string]any{"provider": "prov-46c", "model": "m9"}}})
		require.False(t, cre7.IsError, "%s", cre7.ForLLM)
		assert.Contains(t, cre7.ForLLM, "r46 keyref worker", "create keyref: agent name control present")
		var cre7Map map[string]any
		require.NoError(t, json.Unmarshal([]byte(cre7.ForLLM), &cre7Map), "the create result is JSON")
		// The plant-absence scan on THIS create result itself (
		// the later get does not substitute for the result under judgment — a
		// create-only key-reference disclosure with a clean get would satisfy the
		// positive controls below).
		d4Absent(t, "create keyref", cre7Map)
		cre7ID, _ := cre7Map["id"].(string)
		require.NotEmpty(t, cre7ID, "create keyref: the id control is present")
		cre7Changed, ok := cre7Map["changed_fields"].([]any)
		require.True(t, ok, "create keyref: changed_fields is a list")
		assert.Contains(t, cre7Changed, "fallback_models", "create keyref: the receipt names the attached holder")
		assert.Equal(t, "complete", cre7Map["persistence_status"], "create keyref: the completed save's exact persistence status")
		cst7, err := s.ReadState(cre7ID)
		require.NoError(t, err)
		require.Len(t, cst7.Agent.FallbackModels, 1, "fixture: the R-07 key-ref row is the created record's one fallback")
		assert.Equal(t, "prov-46c", cst7.Agent.FallbackModels[0].Provider, "fixture: the R-07 row's provider")
		assert.Equal(t, "m9", cst7.Agent.FallbackModels[0].Model, "fixture: the R-07 row's model")
		got7 := t8Read(t, d, map[string]any{"id": cre7ID, "fields": []any{"all"}})
		d4Absent(t, "created keyref worker", got7)
		got7fbs, ok := got7["fallback_models"].([]any)
		require.True(t, ok, "created keyref read: fallback_models present")
		assert.Equal(t, []any{map[string]any{"provider": "prov-46c", "model": "m9"}}, got7fbs,
			"R-07 control: the key-ref row returned as stored, its reference plant absent (scan above)")
	})

	// update, the native provider-class fallback write plus the skill class
	// (the split of the old invalid external update —
	// this native record is the record the fallback_models write is valid
	// for, carrying the same two accepted provider-class rows, the R-06
	// credential-ref row and the R-07 key-ref row, so the provider/chain
	// scan judges a reply that actually carries the chain and its provider
	// rows; no writer is invented). Applicability boundary: mcp_servers and
	// programs are permission fields on update (FR-024 — update_agent
	// refuses them by name), so the MCP binding and the program have no
	// update writer; their cells ride the get, create and log builders and
	// the permissions write.
	t.Run("native holder update reply", func(t *testing.T) {
		// Fixture independence: when this cell is
		// selected alone, the holder-create cell has not run and cstH2 was nil
		// — the old code dereferenced it and panicked before the subject call.
		// The cell now establishes the same valid native fixture itself (the
		// same create, the same persisted-state witnesses and the same real
		// program association through set_agent_permissions) instead of
		// depending on the create cell's run. In a full-parent run the create
		// cell has already established this fixture and the branch does not
		// run; no predicate is skipped, weakened or reordered.
		if creHID == "" || cstH2 == nil {
			creHID, cstH2 = establishNativeHolderFixture(t, d, s, "r46 update fixture worker", "r46 update fixture worker soul")
		}
		updNat := systools.NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": creHID, "revision": cstH2.Revision,
				"fallback_models": []any{
					map[string]any{"provider": "prov-46b", "model": "m9"},
					map[string]any{"provider": "prov-46c", "model": "m9"},
				},
				"skills": []any{"alpha-skill"}})
		require.False(t, updNat.IsError, "%s", updNat.ForLLM)
		cstH3, err := s.ReadState(creHID)
		require.NoError(t, err)
		assert.Equal(t, config.FallbackModelSlice{
			{Provider: "prov-46b", Model: "m9"}, {Provider: "prov-46c", Model: "m9"},
		}, cstH3.Agent.FallbackModels,
			"R-06/R-07: both provider-class rows persisted exactly as updated on the native record (read back before the reply is judged)")
		assert.Equal(t, []string{"alpha-skill"}, cstH3.Agent.Skills, "fixture: the skill is attached through the update")
		var updNatMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(updNat.ForLLM), &updNatMap), "the update reply is JSON")
		d4Absent(t, "update native holders", updNatMap)
		updNatChanged, ok := updNatMap["changed_fields"].([]any)
		require.True(t, ok, "update native holders: changed_fields is a list")
		for _, holder := range []string{"fallback_models", "skills"} {
			assert.Contains(t, updNatChanged, holder, "update native holders: the receipt names %s", holder)
		}
		// The model-related change puts the provider chain in the reply (FR-006):
		// the chain rows carry the provider IDS at their exact rows — the D-4
		// must-appear fact for the provider classes on the update builder —
		// while the credential plants stay absent (the recursive scan above).
		updNatChain, hasNatChain := updNatMap["model_chain"].([]any)
		if !hasNatChain {
			t.Fatal("BLOCKED: update_agent result model_chain not implemented — required by FR-006 / D-4 holder rows on the update builder")
		}
		require.Len(t, updNatChain, 3, "update native holders: the primary plus the two updated fallback rows")
		updNatRow0, ok := updNatChain[0].(map[string]any)
		require.True(t, ok, "update native holders: chain row 0 is a map[string]any")
		assert.Equal(t, "prov-46a", updNatRow0["provider"], "update native holders: chain row 0 is the stored pin's provider id")
		updNatRow1, ok := updNatChain[1].(map[string]any)
		require.True(t, ok, "update native holders: chain row 1 is a map[string]any")
		assert.Equal(t, "prov-46b", updNatRow1["provider"], "update native holders: chain row 1 is the R-06 row's provider id")
		updNatRow2, ok := updNatChain[2].(map[string]any)
		require.True(t, ok, "update native holders: chain row 2 is a map[string]any")
		assert.Equal(t, "prov-46c", updNatRow2["provider"], "update native holders: chain row 2 is the R-07 row's provider id")
	})
}

//budget:exception one spec test (47) with independent t.Run parts, kept under one name
func TestRedact_OuterFilterDisabled_FieldLevel(t *testing.T) {
	// Spec test 47 (FR-010): field-level protection proven with the
	// outer output filter OFF for the executor class that still masks — the
	// env value (R-01) — while the operator texts (R-02, R-17) and the
	// Settings path (R-25) are read-back values asserted at their exact
	// paths. As the registered-secret counterpart, a real update runs with
	// its newly submitted env plant registered as a sensitive value before
	// the call (RegisterSensitiveValues is replace-not-append; the unit
	// harness registers nothing else). Registered runs publish environment
	// and key plants ONLY: the flags are readable now, so registering one
	// would make the replacer mask a value the product must return as stored.
	// The recursive value scan covers every string in the decoded output for
	// the registered env plants, so masking cannot hide behind nesting.
	//
	// Filter modes (BDD-26 names two): the calls run with the outer output
	// filter out of play (direct tool calls — no loop-level output scrubber
	// on this path) and with the submitted env plants REGISTERED as sensitive
	// values before the calls. The process-wide replacer is isolated to nil
	// first and restored at cleanup, so the registered set in force is
	// exactly what this test publishes (the previous version
	// left its registration installed for the rest of the file).
	isolateGlobalReplacer(t)
	d, _ := redactExternal(t)
	// Structure: each cell below is its own
	// subtest, so one missing-feature failure cannot hide the next cell's
	// outcome — predicates beyond an earlier fatal stop are not coverage.
	// The fatals stay fatals: none is converted to a skip and no assertion
	// is removed. The registered-native-record fixture and the handles its
	// cells share live at parent scope so the split cells still chain.
	d4, s4, _ := d4Fixture(t)
	var creH47ID string
	var cstH47p *agentstore.State
	t.Run("registered executor get", func(t *testing.T) {
		// The registered set is the env plant only —
		// the flags are readable now, never registered, and asserted at their
		// exact paths below.
		d.GetCfg().RegisterSensitiveValues([]string{"PLANT-EXEC-a01"})
		got := t8Read(t, d, map[string]any{"id": "worker1", "fields": []any{"executor"}})
		for _, str := range redactScanJSON(t, got) {
			assert.NotContains(t, str, "PLANT-EXEC-a01", "FR-010: the registered env plant is masked at field level (recursive scan, registered env canary)")
		}
		executor, ok := got["executor"].(map[string]any)
		require.True(t, ok, "%v", got)
		env, ok := executor["env_overrides"].(map[string]any)
		require.True(t, ok, "env_overrides present in the executor view")
		assert.Equal(t, d4Mask, env["A"], "R-01: the env value masked at its exact path with no outer filter")
		assert.Equal(t, "PLANT-EXEC-a02", executor[d4FreeTextKey(t)],
			"R-02: the operator-text value exactly as stored at its exact path with no outer filter")
		assert.Equal(t, "PLANT-SETT-a17", executor["effective_preset_args"],
			"R-17: the Settings standard parameters exactly as typed at their exact path with no outer filter")
	})

	// Registered update counterpart: the
	// same field-level path must mask a NEWLY submitted plant in the env
	// input class of update_agent — the only class still masked. The update
	// vocabulary (agent_executor_settings.go executorUpdateArgNames) carries
	// exactly two plant-bearing executor inputs: env_overrides (the R-03 env
	// form) and the operator-text argument (the R-03 operator-text form, its
	// wire key resolved at run time by d4FreeTextKey — never typed in this
	// file). The remaining vocabulary names (the executor binary path, kind
	// and cli) are refused by name on update (the unknown-argument check),
	// env_overrides_remove carries names only, and the Settings-owned text
	// (R-17) is not an update input — so both applicable classes ride this
	// one valid update. Only the env plant is registered as a sensitive value
	// BEFORE the call (RegisterSensitiveValues is replace-not-append, so the
	// one call publishes the exact set in force): the flags are readable now,
	// so registering the operator canary would mask a value the reply must
	// carry.
	t.Run("registered update executor classes", func(t *testing.T) {
		d.GetCfg().RegisterSensitiveValues([]string{"PLANT-EXEC-a03"})
		s := agentstore.New(d.Home)
		state, err := s.ReadState("worker1")
		require.NoError(t, err)
		upd := systools.NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": "worker1", "revision": state.Revision,
				"env_overrides":  map[string]any{"B": "PLANT-EXEC-a03"},
				d4FreeTextKey(t): logOperatorCanary})
		require.False(t, upd.IsError, "%s", upd.ForLLM)
		st, err := s.ReadState("worker1")
		require.NoError(t, err)
		assert.Equal(t, "PLANT-EXEC-a03", st.Agent.Subagents.Executor.EnvOverrides["B"],
			"the registered env plant was persisted (masked only in output)")
		assert.Equal(t, logOperatorCanary, st.Agent.Subagents.Executor.CLIArgs,
			"the operator-text argument was persisted as typed (returned as the exact argv tokens, never registered)")
		var updMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(upd.ForLLM), &updMap), "the update reply is JSON")
		for _, str := range redactScanJSON(t, updMap) {
			assert.NotContains(t, str, "PLANT-EXEC-a03", "FR-010 update: the registered env plant is masked in the reply (recursive scan, the registered env class)")
		}
		updExec, ok := updMap["executor"].(map[string]any)
		require.True(t, ok, "update: the executor outcome block is present because executor fields changed")
		envOut, ok := updExec["env"].(map[string]any)
		require.True(t, ok, "update: the env outcome is present")
		added, ok := envOut["added"].([]any)
		require.True(t, ok, "update: the added-names list is present")
		assert.Contains(t, added, "B", "env-class control: the env NAME may appear in the outcome list (the value may not)")
		// Operator-text-class same-result control: the outcome block for the
		// operator-text argument carries
		// the two keys the contract requires on it
		// (AgentExecutorSettingsResult: required [argv, dropped_at_run]) and
		// its argv is EXACTLY the submitted operator text, at the exact
		// outcome path. The block's wire key is resolved at run time from the
		// contract by d4ExecutorOutcomeKey (its spelling is never typed in
		// this file).
		argsOut, ok := updExec[d4ExecutorOutcomeKey(t)].(map[string]any)
		require.True(t, ok, "operator-text-class control: the operator-text outcome block is present because the operator text changed")
		assert.Equal(t, []any{logOperatorCanary}, argsOut["argv"],
			"operator-text-class control: argv is exactly the submitted operator text")
		_, hasDropped := argsOut["dropped_at_run"]
		assert.True(t, hasDropped, "operator-text-class control: the contract-required dropped_at_run key is present")
	})

	// Registered CREATE counterpart (BDD-26: create runs under both filter
	// modes too, on the full D-4 carrier): the env plant —
	// the only still-masked executor class — is registered as a sensitive
	// value BEFORE an independent successful create, so the result must mask
	// it at field level while the persisted state carries it; the distinct
	// operator-text form (logOperatorCanary, never shared with the env value)
	// is readable now, never registered, and asserted as the exact argv
	// tokens of THIS result. Persisted state first, then the reply (R4).
	t.Run("registered create subagent_3p", func(t *testing.T) {
		d4.GetCfg().RegisterSensitiveValues([]string{"PLANT-EXEC-a03"})
		cre47 := systools.NewAgentCreateTool(d4).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"name": "r47 registered worker", "description": "created", "model": "m1",
				"agent_type": "subagent_3p", "cli": "codex",
				"env_overrides":  map[string]any{"C": "PLANT-EXEC-a03"},
				d4FreeTextKey(t): logOperatorCanary})
		require.False(t, cre47.IsError, "%s", cre47.ForLLM)
		var cre47Map map[string]any
		require.NoError(t, json.Unmarshal([]byte(cre47.ForLLM), &cre47Map), "the create result is JSON")
		cre47ID, _ := cre47Map["id"].(string)
		require.NotEmpty(t, cre47ID, "registered create: the id control is present")
		cst47, err := s4.ReadState(cre47ID)
		require.NoError(t, err)
		assert.Equal(t, "PLANT-EXEC-a03", cst47.Agent.Subagents.Executor.EnvOverrides["C"],
			"registered create: the env plant was persisted (masked only in the result)")
		assert.Equal(t, logOperatorCanary, cst47.Agent.Subagents.Executor.CLIArgs,
			"registered create: the operator-text argument was persisted as typed (returned as the exact argv tokens, never registered)")
		for _, str := range redactScanJSON(t, cre47Map) {
			assert.NotContains(t, str, "PLANT-EXEC-a03", "registered create: the registered env plant is masked in the result (recursive scan, registered env set)")
		}
		// Per-result positive controls on THIS registered create result (a
		// later get does not substitute for the result under judgment).
		cre47Exec, hasCre47Exec := cre47Map["executor"].(map[string]any)
		require.True(t, hasCre47Exec, "registered create: the executor outcome block is present")
		cre47Env, ok := cre47Exec["env"].(map[string]any)
		require.True(t, ok, "registered create: the env outcome is present")
		assert.Equal(t, []any{"C"}, cre47Env["added"],
			"registered create: the env outcome names exactly the submitted env NAME (the value may not appear)")
		cre47Args, ok := cre47Exec[d4ExecutorOutcomeKey(t)].(map[string]any)
		require.True(t, ok, "registered create: the operator-text outcome block is present")
		assert.Equal(t, []any{logOperatorCanary}, cre47Args["argv"],
			"registered create: argv is exactly the submitted operator text")
		assert.Equal(t, "complete", cre47Map["persistence_status"],
			"registered create: the completed save's exact persistence status")
	})

	// Registered GET over the full carrier (the paired variants
	// reach every applicable holder x builder cell): r46's stored record
	// carries the provider rows, the MCP binding, the skill grant and the
	// executor classes, so the registered-variant get cell covers them. The
	// still-masked plants (env values, credentials, sign-ins) must
	// stay absent with the replacer live; the operator texts and the Settings
	// path are read-back values asserted at their exact paths below.
	t.Run("registered get over the full carrier", func(t *testing.T) {
		got47 := t8Read(t, d4, map[string]any{"id": "r46", "fields": []any{"all"}})
		d4Absent(t, "registered get", got47)
		// Per-result positive controls, the same set the never-registered get
		// carries: each control sits at its exact path so a
		// correct implementation passes them with the replacer live, and an
		// empty or error result cannot.
		assert.Equal(t, []any{"prog-46"}, got47["programs"],
			"registered get: the program id is returned, its git login is not")
		sg47, hasGrants47 := got47["skill_grants"]
		if !hasGrants47 {
			t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001 / D-4 R-12 (the registered generation control cannot be checked without the field)")
		}
		assert.Equal(t, map[string]any{"alpha-skill": "gen-PLANT-04"}, sg47,
			"registered get: the persisted grant (name and bound generation) returned as stored with the replacer live")
		conn47, ok := got47["connectors"].([]any)
		require.True(t, ok, "registered get: connectors present")
		assert.Equal(t, []any{map[string]any{"id": "srv-46", "tools": []any{"srv46-tool"}}}, conn47,
			"registered get: the exact binding object (server id and bound tool names, nothing else)")
		// BDD-20/2.3a, same as the never-registered read: the instruction keys
		// are ABSENT for the subagent_3p target and the primary effort is the
		// required key carrying exactly null.
		assert.NotContains(t, got47, "soul", "registered get: soul is ABSENT for the subagent_3p target (BDD-20/2.3a)")
		assert.NotContains(t, got47, "agent_md", "registered get: agent_md is ABSENT for the subagent_3p target (BDD-20/2.3a)")
		assert.Contains(t, got47, "reasoning_effort", "registered get: the required effort key is present on the 3p target")
		assert.Nil(t, got47["reasoning_effort"], "registered get: the 3p target's primary effort is null, not its stored plant")
		r47fbs, ok := got47["fallback_models"].([]any)
		require.True(t, ok, "registered get: fallback_models present (BDD-20: stored fallback entries returned as stored)")
		assert.Equal(t, []any{
			map[string]any{"provider": "prov-46b", "model": "m9"},
			map[string]any{"provider": "prov-46c", "model": "m9", "reasoning_effort": "PLANT-EFF-a20"},
			map[string]any{"provider": "prov-46d", "model": "m9"},
		}, r47fbs, "registered get: the stored fallback entries as stored, at their exact paths (the stored effort leaf rides its own entry)")
		executor47, ok := got47["executor"].(map[string]any)
		require.True(t, ok, "registered get: the executor view is present for the external-CLI worker")
		assert.Equal(t, "PLANT-EXEC-a02", executor47[d4FreeTextKey(t)],
			"registered get: the operator-text value exactly as stored at its exact path with the replacer live")
		assert.Equal(t, "PLANT-SETT-a17", executor47["effective_preset_args"],
			"registered get: the Settings standard parameters exactly as typed at their exact path with the replacer live")
		execEnv47, ok := executor47["env_overrides"].(map[string]any)
		require.True(t, ok, "registered get: env_overrides present in the executor view")
		assert.Equal(t, d4Mask, execEnv47["A"], "registered get: the env value masked at its exact path")
		chain47, ok := got47["model_chain"].([]any)
		require.True(t, ok, "registered get: model_chain present")
		require.Len(t, chain47, 4, "registered get: one chain entry per stored provider/model pair (primary + three fallbacks)")
		storedOver47, ok := got47["stored_overrides"].(map[string]any)
		require.True(t, ok, "registered get: stored_overrides present")
		assert.Equal(t, "deny", storedOver47["PLANT-TOOL-2e"], "registered get: the stale policy key returned as stored (R-16)")
		assert.Equal(t, "ask", storedOver47["PLANT-POL-a24"], "registered get: the persisted stale key beside the validated write (R-24)")
	})

	// Registered holder create (the registered variant mirrors the
	// never-registered every-holder create): the provider pin, the two
	// accepted fallback rows (R-06/R-08; the key-ref class R-07 rides its own
	// create below), the installed skill and the MCP binding, with the
	// registered set live. Persisted state FIRST, per-result positive
	// controls, then the created read. Same as test 46: the skills/mcp_servers
	// assignment validation needs the deps inventory snapshot (the fixture's
	// own facts).
	t.Run("registered native holder create", func(t *testing.T) {
		d4.AgentConfigInventory = testInventory([]string{"alpha-skill"}, map[string][]string{"srv-46": {"srv46-tool"}})
		creH47 := systools.NewAgentCreateTool(d4).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"name": "r47 holder worker", "description": "created", "soul": "r47 worker soul",
				"agent_type": "Subagent", "model": "m1", "provider": "prov-46a",
				"fallback_models": []any{
					map[string]any{"provider": "prov-46b", "model": "m9"},
					map[string]any{"provider": "prov-46d", "model": "m9"},
				},
				"skills":      []any{"alpha-skill"},
				"mcp_servers": []any{map[string]any{"id": "srv-46", "tools": []any{"srv46-tool"}}}})
		require.False(t, creH47.IsError, "%s", creH47.ForLLM)
		assert.Contains(t, creH47.ForLLM, "r47 holder worker", "registered holder create: agent name control present")
		var creH47Map map[string]any
		require.NoError(t, json.Unmarshal([]byte(creH47.ForLLM), &creH47Map), "the create result is JSON")
		d4Absent(t, "registered holder create", creH47Map)
		creH47ID, _ = creH47Map["id"].(string)
		require.NotEmpty(t, creH47ID, "registered holder create: the id control is present")
		creH47Changed, ok := creH47Map["changed_fields"].([]any)
		require.True(t, ok, "registered holder create: changed_fields is a list")
		for _, holder := range []string{"provider", "fallback_models", "skills", "mcp_servers"} {
			assert.Contains(t, creH47Changed, holder, "registered holder create: the receipt names the attached holder %s", holder)
		}
		assert.Equal(t, "m1", creH47Map["model"], "registered holder create: the submitted model slug at its exact path")
		assert.Equal(t, "complete", creH47Map["persistence_status"], "registered holder create: the completed save's exact persistence status")
		cstH47, err := s4.ReadState(creH47ID)
		require.NoError(t, err)
		assert.Equal(t, "m1", cstH47.Agent.Model.Primary, "fixture: the created record carries the pinned model")
		assert.Equal(t, "prov-46a", cstH47.Agent.Model.Provider, "fixture: the R-05 pin attached")
		require.Len(t, cstH47.Agent.FallbackModels, 2, "fixture: both accepted provider-class rows attached")
		assert.Equal(t, "prov-46d", cstH47.Agent.FallbackModels[1].Provider, "fixture: the R-08 URL-credential row is the second fallback")
		assert.Equal(t, []string{"alpha-skill"}, cstH47.Agent.Skills, "fixture: the skill attached")
		// The associated grant, exact: the registered
		// pair's skill association was proven only by name; the bound generation
		// is the exact fixture witness that the association is real before any
		// reply below is judged (R4).
		assert.Equal(t, map[string]string{"alpha-skill": "gen-PLANT-04"}, cstH47.Agent.SkillGrants,
			"fixture: the grant bound at persist with the installed generation (R-12 associated)")
		require.Len(t, cstH47.Agent.Tools.MCP.Servers, 1, "fixture: the MCP binding attached")
		assert.Equal(t, "srv-46", cstH47.Agent.Tools.MCP.Servers[0].ID, "fixture: the R-09/R-10 server is bound")
		// The associated program: the registered
		// create/update pair had no native program attachment, so the registered
		// model-change update judged a record carrying no program reference — a
		// builder that expanded a program only on that update could stay green.
		// create_agent has no programs argument (FR-024): the attach is the real
		// set_agent_permissions write, the same writer test 46 uses before its
		// update, and it runs BEFORE the created read and the registered update
		// below, so those results are judged for a record that really carries
		// the program (a later read of another record does not count).
		perm47 := systools.NewAgentPermissionsTool(d4).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": creH47ID, "revision": cstH47.Revision, "programs": []any{"prog-46"}})
		require.False(t, perm47.IsError, "%s", perm47.ForLLM)
		cstH47p, err = s4.ReadState(creH47ID)
		require.NoError(t, err)
		assert.Equal(t, []string{"prog-46"}, cstH47p.Agent.Programs,
			"fixture: the program is attached through the real permissions write (R-11 associated)")
		created47 := t8Read(t, d4, map[string]any{"id": creH47ID, "fields": []any{"all"}})
		d4Absent(t, "registered created holder worker", created47)
		assert.Equal(t, "m1", created47["model"], "created read: the submitted model slug at its exact path")
		assert.Equal(t, "prov-46a", created47["provider"], "R-05 control: the provider id is returned, its row key is not")
		crd47fbs, ok := created47["fallback_models"].([]any)
		require.True(t, ok, "created read: fallback_models present")
		assert.Equal(t, []any{
			map[string]any{"provider": "prov-46b", "model": "m9"},
			map[string]any{"provider": "prov-46d", "model": "m9"},
		}, crd47fbs, "R-06/R-08 controls: both attached provider-class rows returned as stored, their credential plants absent (scan above)")
		assert.Equal(t, []any{"alpha-skill"}, created47["skills"], "R-12 context: the skill name at its exact path")
		// The exact grant-bearing returned context:
		// the created record's own read returns the bound generation — the
		// must-appear control the create receipt itself does not carry — so the
		// grant holder is proven on THIS result, not on a later get of another
		// record.
		sg47c, hasSg47c := created47["skill_grants"]
		if !hasSg47c {
			t.Fatal("BLOCKED: AgentDetail.skill_grants not implemented — required by FR-001 / D-4 R-12 (the registered created record's exact generation control cannot be checked without the field)")
		}
		assert.Equal(t, map[string]any{"alpha-skill": "gen-PLANT-04"}, sg47c,
			"R-12 control (registered): the bound generation returned on the created record's read, the skill body plant absent (scan above)")
		assert.Equal(t, []any{"prog-46"}, created47["programs"],
			"R-11 control (registered): the program id is returned on THIS created record's read, its git login and token are not (scan above)")
		assert.Equal(t, []any{map[string]any{"id": "srv-46", "tools": []any{"srv46-tool"}}}, created47["connectors"],
			"R-09/R-10 controls (registered): the exact binding object (server id and tool names), the env and header plants absent (scan above)")
		assert.Equal(t, "r47 worker soul", created47["soul"],
			"R-15 control on a NATIVE target: the free-text class is returned as stored")
		// Wrong-oracle correction — the same correction as
		// the never-registered cell above): the created record stores the
		// seeded built-in policy map and table 2.3a returns it raw (S-17), so
		// the old empty-map expectation was false. Expected value = the
		// independent PRE-READ stored map (cstH47p above, before the read under
		// judgment), not the production mapper or reader and not a copy of this
		// read's output.
		require.NotNil(t, cstH47p.Agent.Tools,
			"pre-read fixture: the created worker stores its tools config (2.3a)")
		wantOverrides47 := map[string]any{}
		for toolName, pol := range cstH47p.Agent.Tools.Builtin.Policies {
			wantOverrides47[toolName] = string(pol)
		}
		require.NotEmpty(t, wantOverrides47,
			"pre-read fixture: the created worker stores the seeded built-in policy map (2.3a/S-17); an empty stored map would recreate the false empty-map oracle")
		assert.Equal(t, wantOverrides47, created47["stored_overrides"],
			"2.3a/S-17: the created record's full read returns the raw stored policy map, exactly as persisted (the pre-read fixture map above)")
		crSub47, isMap47 := created47["subagents"].(map[string]any)
		require.True(t, isMap47, "created read: subagents present (always present)")
		assert.Equal(t, []any{}, crSub47["allow_agents"], "created read: allow_agents [] when none")
		assert.NotContains(t, crSub47, "model", "created read: subagents.model ABSENT when not set (no tool argument attached one)")
		assert.NotContains(t, created47, "executor", "created read: no executor view without an executor block (native worker)")
	})

	// Registered key-ref create (the R-07 cell in the registered
	// variant too, on its own create case — the two-fallback cap). Same
	// applicability boundary as the never-registered create above:
	// fallback_models is writable only for native agents, so this create rides
	// a native Subagent record.
	t.Run("registered keyref create", func(t *testing.T) {
		cre747 := systools.NewAgentCreateTool(d4).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"name": "r47 keyref worker", "description": "created", "model": "m1",
				"agent_type": "Subagent", "soul": "r47 keyref worker soul",
				"fallback_models": []any{map[string]any{"provider": "prov-46c", "model": "m9"}}})
		require.False(t, cre747.IsError, "%s", cre747.ForLLM)
		assert.Contains(t, cre747.ForLLM, "r47 keyref worker", "registered keyref create: agent name control present")
		var cre747Map map[string]any
		require.NoError(t, json.Unmarshal([]byte(cre747.ForLLM), &cre747Map), "the create result is JSON")
		d4Absent(t, "registered keyref create", cre747Map)
		cre747ID, _ := cre747Map["id"].(string)
		require.NotEmpty(t, cre747ID, "registered keyref create: the id control is present")
		// Per-result positive controls on THIS registered keyref create result
		// (a review finding): the receipt names the attached holder and carries
		// the completed save's status. The attached row's exact provider and
		// model are asserted on the PERSISTED STATE below — the receipt carries
		// no fallback detail to restate them — and the exact get that follows is
		// the separate read-back evidence (this comment claims only
		// what is asserted, where it is asserted).
		cre747Changed, ok := cre747Map["changed_fields"].([]any)
		require.True(t, ok, "registered keyref create: changed_fields is a list")
		assert.Contains(t, cre747Changed, "fallback_models", "registered keyref create: the receipt names the attached holder")
		assert.Equal(t, "complete", cre747Map["persistence_status"], "registered keyref create: the completed save's exact persistence status")
		cst747, err := s4.ReadState(cre747ID)
		require.NoError(t, err)
		require.Len(t, cst747.Agent.FallbackModels, 1, "fixture: the R-07 key-ref row attached")
		assert.Equal(t, "prov-46c", cst747.Agent.FallbackModels[0].Provider, "fixture: the R-07 row's provider")
		assert.Equal(t, "m9", cst747.Agent.FallbackModels[0].Model, "fixture: the R-07 row's exact model")
		got747 := t8Read(t, d4, map[string]any{"id": cre747ID, "fields": []any{"all"}})
		d4Absent(t, "registered created keyref worker", got747)
		got747fbs, ok := got747["fallback_models"].([]any)
		require.True(t, ok, "registered keyref read: fallback_models present")
		assert.Equal(t, []any{map[string]any{"provider": "prov-46c", "model": "m9"}}, got747fbs,
			"R-07 control (registered): the key-ref row returned as stored, its reference plant absent (scan above)")
	})

	// Registered update on the native holder record (the update
	// cell for the skill class in the registered variant, with a
	// model-related fallback change — the R-07 row — so the provider/chain
	// scan observes a relevant chain). Boundary: mcp_servers and programs are
	// permission fields on update (FR-024 — update_agent refuses them by
	// name), so they have no update writer; their cells ride the get, create
	// and log builders and the permissions write.
	t.Run("registered update native holders R-07", func(t *testing.T) {
		// Fixture independence: the same correction as
		// the never-registered update cell above — an alone-selected cell
		// established nothing and dereferencing cstH47p panicked before the
		// subject call. The cell now establishes the same valid native fixture
		// itself (the same create, the same persisted-state witnesses and the
		// same real program association) when the holder-create cell has not
		// run in this parent run; in a full-parent run the branch does not
		// run, and no predicate is skipped, weakened or reordered.
		if creH47ID == "" || cstH47p == nil {
			creH47ID, cstH47p = establishNativeHolderFixture(t, d4, s4, "r47 update fixture worker", "r47 update fixture worker soul")
		}
		upd47 := systools.NewAgentUpdateTool(d4).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": creH47ID, "revision": cstH47p.Revision,
				"fallback_models": []any{map[string]any{"provider": "prov-46c", "model": "m9"}},
				"skills":          []any{"alpha-skill"}})
		require.False(t, upd47.IsError, "%s", upd47.ForLLM)
		cstH47b, err := s4.ReadState(creH47ID)
		require.NoError(t, err)
		assert.Equal(t, config.FallbackModelSlice{{Provider: "prov-46c", Model: "m9"}}, cstH47b.Agent.FallbackModels,
			"fixture: the R-07 row is the native record's fallback after the registered update")
		var upd47Map map[string]any
		require.NoError(t, json.Unmarshal([]byte(upd47.ForLLM), &upd47Map), "the update reply is JSON")
		d4Absent(t, "registered update native holders", upd47Map)
		// Same-result receipt controls (test 46 parity): the reply names
		// the holders this update changed, so an empty or unrelated receipt
		// cannot pass the scan above.
		upd47Changed, ok := upd47Map["changed_fields"].([]any)
		require.True(t, ok, "registered update: changed_fields is a list")
		for _, holder := range []string{"fallback_models", "skills"} {
			assert.Contains(t, upd47Changed, holder, "registered update: the receipt names %s", holder)
		}
		upd47Chain, hasUpd47Chain := upd47Map["model_chain"].([]any)
		if !hasUpd47Chain {
			t.Fatal("BLOCKED: update_agent result model_chain not implemented — required by FR-006 / D-4 provider rows on the registered update builder")
		}
		require.Len(t, upd47Chain, 2, "registered update: the primary plus the one updated fallback row")
		upd47Row1, ok := upd47Chain[1].(map[string]any)
		require.True(t, ok, "registered update: chain row 1 is a map[string]any")
		assert.Equal(t, "prov-46c", upd47Row1["provider"],
			"registered update: the R-07 row's provider id in the chain")
	})

	// Registered native model-change update, the other two provider classes
	// (why the second update exists): the R-07 key-ref row alone does not put the
	// credential-store backing value (R-06) or the URL-carried credential
	// (R-08) in play on a registered model-change update, so a builder that
	// expanded only those rows could stay green. This second registered
	// update carries exactly the two rows the update contract caps
	// fallback_models at (AgentUpdateRequest.yaml maxItems: 2): the R-06
	// credential-ref row (its backing value lives in the real credential
	// store behind the row's reference — never a plaintext provider row) and
	// the R-08 URL-credential row. Valid requests only: provider ids in the
	// request, no external-CLI fallback request (the record is the native
	// Subagent above, the only target fallback_models is valid for).
	// Persisted state FIRST, then the reply's recursive scan and its exact
	// chain rows.
	t.Run("registered update native holders R-06/R-08", func(t *testing.T) {
		// Fixture independence (the same correction as the R-07 cell above):
		// creH47ID and cstH47p are set by the earlier holder-create and R-07
		// cells, so an alone-selected cell established nothing and its
		// ReadState("") failed before the subject call. When the id or its
		// state is absent, this cell establishes the same valid native fixture
		// itself (the same create, the same persisted-state witnesses); in a
		// full-parent run the branch does not run, and no predicate is
		// skipped, weakened or reordered.
		if creH47ID == "" || cstH47p == nil {
			creH47ID, cstH47p = establishNativeHolderFixture(t, d4, s4, "r4648 update fixture worker", "r4648 update fixture worker soul")
		}
		// The R-07 update above moved the record: this cell reads the state it
		// updates itself, so the revision is never stale (a harness fault, not a
		// finding).
		cstH47pre, err := s4.ReadState(creH47ID)
		require.NoError(t, err)
		upd47b := systools.NewAgentUpdateTool(d4).Execute(tools.WithAgentID(context.Background(), "omnipus"),
			map[string]any{"id": creH47ID, "revision": cstH47pre.Revision,
				"fallback_models": []any{
					map[string]any{"provider": "prov-46b", "model": "m9"},
					map[string]any{"provider": "prov-46d", "model": "m9"},
				}})
		require.False(t, upd47b.IsError, "%s", upd47b.ForLLM)
		cstH47c, err := s4.ReadState(creH47ID)
		require.NoError(t, err)
		assert.Equal(t, config.FallbackModelSlice{
			{Provider: "prov-46b", Model: "m9"}, {Provider: "prov-46d", Model: "m9"},
		}, cstH47c.Agent.FallbackModels,
			"R-06/R-08: both rows persisted exactly as updated on the native record (read back before the reply is judged)")
		var upd47bMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(upd47b.ForLLM), &upd47bMap), "the update reply is JSON")
		d4Absent(t, "registered update R-06/R-08 rows", upd47bMap)
		upd47bChanged, ok := upd47bMap["changed_fields"].([]any)
		require.True(t, ok, "registered R-06/R-08 update: changed_fields is a list")
		assert.Contains(t, upd47bChanged, "fallback_models", "registered R-06/R-08 update: the receipt names the changed holder")
		upd47bChain, hasUpd47bChain := upd47bMap["model_chain"].([]any)
		if !hasUpd47bChain {
			t.Fatal("BLOCKED: update_agent result model_chain not implemented — required by FR-006 / D-4 provider rows on the registered update builder")
		}
		require.Len(t, upd47bChain, 3, "registered R-06/R-08 update: the primary plus the two updated fallback rows")
		upd47bRow0, ok := upd47bChain[0].(map[string]any)
		require.True(t, ok, "registered R-06/R-08 update: chain row 0 is a map[string]any")
		assert.Equal(t, "prov-46a", upd47bRow0["provider"],
			"registered R-06/R-08 update: chain row 0 is the stored pin's provider id")
		upd47bRow1, ok := upd47bChain[1].(map[string]any)
		require.True(t, ok, "registered R-06/R-08 update: chain row 1 is a map[string]any")
		assert.Equal(t, "prov-46b", upd47bRow1["provider"],
			"registered R-06/R-08 update: chain row 1 is the R-06 credential-ref row's provider id")
		upd47bRow2, ok := upd47bChain[2].(map[string]any)
		require.True(t, ok, "registered R-06/R-08 update: chain row 2 is a map[string]any")
		assert.Equal(t, "prov-46d", upd47bRow2["provider"],
			"registered R-06/R-08 update: chain row 2 is the R-08 URL-credential row's provider id")
	})
}

func TestRedact_Logs_PlantedValues(t *testing.T) {
	// Spec test 48 (BDD-26, FR-020): the emitted logs of get, update and
	// create carry no planted value from the full D-4 carrier (d4Fixture —
	// get, update and create are "checked for the rows that apply"). The real
	// registry's argument log is captured through logger.EnableFileLogging
	// (the wu4_selection_registry_log_test.go precedent); each call carries
	// its own benign argument control ("R46 One", "log48-control", "log48
	// worker", "log48 holder worker"), so the log is proven to have seen
	// every call and an empty log cannot pass. The process-wide replacer is
	// isolated to nil and restored at cleanup, so no earlier test's
	// registration can mask a leg of this test.
	//
	// Holder coverage: the create legs now ATTACH the carrier
	// holders — the subagent_3p create carries the R-03 operator-text and env
	// forms, and the every-holder native create (plus its real
	// set_agent_permissions program write) puts the provider classes, the MCP
	// binding, the skill grant and the program into play — so scanning
	// d4Plants() plus the operator canary over this log is a real
	// every-holder proof, not a scan over unattached holders.
	//
	// Guard label, stated honestly (expected to fail): the registry's argument
	// log masks the ENV form on both tools at record time, but carries the
	// never-registered OPERATOR-text form RAW on BOTH update_agent and
	// create_agent (both field-level redactors mask env containers only —
	// a code-review source finding), so the operator-text plants reach the
	// emitted log. That is a genuine FR-020 finding this test makes loudly,
	// not a fixture defect; the benign controls prove the instrument, and the
	// registered_canary_counterpart subtest proves the log's own replacer
	// masks a REGISTERED value, so the raw leak cannot be blamed on a broken
	// sink. Never counted toward the failing-first proof of the implementation
	// claims — it is a leak evidence log.
	isolateGlobalReplacer(t)
	// Order isolation, sink half: start from a KNOWN-CLOSED log
	// sink whatever an earlier test left live. The exact entry state cannot
	// be restored on exit: EnableFileLogging closes any previous sink
	// (pkg/logger/logger.go, "Close old file if exists") and the sink is
	// package-private with no exported accessor, so no test can capture and
	// re-create it — a testability need, reported, not worked around. What
	// this test guarantees deterministically: its own log lives in its own
	// TempDir path, and the process exits this test with the sink closed,
	// the same state EnableFileLogging's takeover leaves any caller in.
	logger.DisableFileLogging()
	d, s, _ := d4Fixture(t)
	reg := tools.NewToolRegistry()
	reg.Register(systools.NewAgentGetTool(d))
	reg.Register(systools.NewAgentUpdateTool(d))
	reg.Register(systools.NewAgentCreateTool(d))
	reg.Register(systools.NewAgentPermissionsTool(d))

	logPath := filepath.Join(t.TempDir(), "redact48.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	state, err := s.ReadState("r46")
	require.NoError(t, err)

	// get driven by the calling agent itself, selecting by exact name — the
	// name doubles as that call's benign control.
	get := reg.Execute(tools.WithAgentID(context.Background(), "r46"), "get_agent",
		map[string]any{"name": "R46 One", "fields": []any{"all"}})
	require.False(t, get.IsError, "%s", get.ForLLM)
	upd := reg.Execute(tools.WithAgentID(context.Background(), "omnipus"), "update_agent",
		map[string]any{"id": "r46", "revision": state.Revision,
			"description":    "log48-control",
			"env_overrides":  map[string]any{"B": "PLANT-EXEC-a03"},
			d4FreeTextKey(t): logOperatorCanary})
	require.False(t, upd.IsError, "%s", upd.ForLLM)
	cre := reg.Execute(tools.WithAgentID(context.Background(), "omnipus"), "create_agent",
		map[string]any{"name": "log48 worker", "description": "log48 create control", "model": "m1",
			"agent_type": "subagent_3p", "cli": "codex",
			"env_overrides":  map[string]any{"C": "PLANT-EXEC-a03"},
			d4FreeTextKey(t): logOperatorCanary})
	require.False(t, cre.IsError, "%s", cre.ForLLM)
	// Per-result positive control on THIS create result: the
	// executor outcome names the submitted env NAME, and the receipt carries
	// the completed save's exact status.
	var creMap48 map[string]any
	require.NoError(t, json.Unmarshal([]byte(cre.ForLLM), &creMap48), "the create result is JSON")
	cre48Exec, hasCre48Exec := creMap48["executor"].(map[string]any)
	require.True(t, hasCre48Exec, "log48 create: the executor outcome block is present")
	cre48Env, ok := cre48Exec["env"].(map[string]any)
	require.True(t, ok, "log48 create: the env outcome is present")
	assert.Equal(t, []any{"C"}, cre48Env["added"],
		"log48 create: the env outcome names exactly the submitted env NAME (the value may not appear)")
	assert.Equal(t, "complete", creMap48["persistence_status"],
		"log48 create: the completed save's exact persistence status")
	// The every-holder native create and its program attach, through the
	// same registry, so their arguments and replies are logged too; the
	// persisted state is asserted before the scan (R4) so the attached
	// holders are proven real.
	// Same as test 46: the assignment validation needs the deps inventory
	// snapshot, and the snapshot is the fixture's own facts (the installed
	// skill; the configured server with its bound tool).
	d.AgentConfigInventory = testInventory([]string{"alpha-skill"}, map[string][]string{"srv-46": {"srv46-tool"}})
	creH := reg.Execute(tools.WithAgentID(context.Background(), "omnipus"), "create_agent",
		map[string]any{"name": "log48 holder worker", "description": "created", "soul": "log48 worker soul",
			"agent_type": "Subagent", "model": "m1", "provider": "prov-46a",
			"fallback_models": []any{
				map[string]any{"provider": "prov-46b", "model": "m9"},
				map[string]any{"provider": "prov-46d", "model": "m9"},
			},
			"skills":      []any{"alpha-skill"},
			"mcp_servers": []any{map[string]any{"id": "srv-46", "tools": []any{"srv46-tool"}}}})
	require.False(t, creH.IsError, "%s", creH.ForLLM)
	var creHMap map[string]any
	require.NoError(t, json.Unmarshal([]byte(creH.ForLLM), &creHMap), "the create result is JSON")
	creHID, _ := creHMap["id"].(string)
	require.NotEmpty(t, creHID, "log48 holders create: the id control is present")
	creHChanged48, ok := creHMap["changed_fields"].([]any)
	require.True(t, ok, "log48 holders create: changed_fields is a list")
	for _, holder := range []string{"provider", "fallback_models", "skills", "mcp_servers"} {
		assert.Contains(t, creHChanged48, holder, "log48 holders create: the receipt names the attached holder %s", holder)
	}
	cstH, err := s.ReadState(creHID)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"alpha-skill": "gen-PLANT-04"}, cstH.Agent.SkillGrants,
		"log48 holders: the grant bound at persist (the holder is real before the log is judged)")
	require.Len(t, cstH.Agent.Tools.MCP.Servers, 1, "log48 holders: the MCP binding attached")
	perm48 := reg.Execute(tools.WithAgentID(context.Background(), "omnipus"), "set_agent_permissions",
		map[string]any{"id": creHID, "revision": cstH.Revision, "programs": []any{"prog-46"}})
	require.False(t, perm48.IsError, "%s", perm48.ForLLM)
	cstH2, err := s.ReadState(creHID)
	require.NoError(t, err)
	assert.Equal(t, []string{"prog-46"}, cstH2.Agent.Programs,
		"log48 holders: the program attached through the real permissions write")

	logger.DisableFileLogging() // close/flush before inspecting the real sink
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err, "the log file exists and was flushed")
	log := string(raw)
	for _, control := range []string{"R46 One", "log48-control", "log48 worker", "log48 holder worker", "prog-46"} {
		assert.Contains(t, log, control, "instrument control: the benign argument reached the log, so the log saw this call")
	}
	for _, plant := range append(d4Plants(), logOperatorCanary) {
		assert.NotContains(t, log, plant, "FR-020: no planted value appears in the emitted logs of get, update and create")
	}

	t.Run("registered_canary_counterpart", func(t *testing.T) {
		// The instrument proof for the raw leak above: with the operator
		// canary REGISTERED before the call, the log's own replacer masks it
		// — so the leak is a missing field-level protection on the argument
		// path, not a broken sink. Its own carrier, log file and benign
		// control; persisted state first (R4).
		d2, s2, _ := d4Fixture(t)
		d2.GetCfg().RegisterSensitiveValues([]string{logOperatorCanary})
		reg2 := tools.NewToolRegistry()
		reg2.Register(systools.NewAgentCreateTool(d2))
		logPath2 := filepath.Join(t.TempDir(), "redact48-registered.log")
		require.NoError(t, logger.EnableFileLogging(logPath2))
		t.Cleanup(logger.DisableFileLogging)
		cre2 := reg2.Execute(tools.WithAgentID(context.Background(), "omnipus"), "create_agent",
			map[string]any{"name": "log48 registered worker", "description": "registered counterpart", "model": "m1",
				"agent_type": "subagent_3p", "cli": "codex",
				"env_overrides":  map[string]any{"D": "PLANT-EXEC-a03"},
				d4FreeTextKey(t): logOperatorCanary})
		require.False(t, cre2.IsError, "%s", cre2.ForLLM)
		logger.DisableFileLogging()
		raw2, err := os.ReadFile(logPath2)
		require.NoError(t, err, "the registered log file exists and was flushed")
		log2 := string(raw2)
		assert.Contains(t, log2, "log48 registered worker", "instrument control: the log saw the registered call")
		assert.NotContains(t, log2, logOperatorCanary,
			"instrument proof: the REGISTERED operator canary is masked by the log replacer (the raw leak above is not a broken-sink artifact)")
		var cre2Map map[string]any
		require.NoError(t, json.Unmarshal([]byte(cre2.ForLLM), &cre2Map), "the create result is JSON")
		cre2ID, _ := cre2Map["id"].(string)
		require.NotEmpty(t, cre2ID, "registered counterpart: the id control is present")
		cst2, err := s2.ReadState(cre2ID)
		require.NoError(t, err)
		assert.Equal(t, logOperatorCanary, cst2.Agent.Subagents.Executor.CLIArgs,
			"registered counterpart: the canary was persisted as typed (masked in output and log)")
		for _, str := range redactScanJSON(t, cre2Map) {
			assert.NotContains(t, str, logOperatorCanary, "registered counterpart: the field-level result masks the registered canary")
		}
	})
}

func TestRedact_FreeTextLeaves_EffortAndSubagentModel(t *testing.T) {
	// Spec test 49 (D-4 R-16, R-19..R-24): stored policy keys, the
	// primary effort, fallback efforts and the nested subagents.model leaves
	// are free-text classes returned as stored, with unique canaries; the
	// provider row's key (R-22) never appears while its id does.
	// The permission write below publishes activation, refreshing the
	// process-wide replacer: scoped to this test by the entry capture/restore.
	isolateGlobalReplacer(t)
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
	// Exact-path assertions: each free-text leaf is asserted at
	// its own decoded path, so a value cannot pass by appearing in the wrong
	// field.
	assert.Equal(t, "PLANT-EFF-a19", got["reasoning_effort"], "R-19: the primary effort leaf is returned as stored, at its exact path")
	fb, ok := got["fallback_models"].([]any)
	require.True(t, ok, "fallback_models present")
	require.Len(t, fb, 1, "one fallback pair stored")
	fb0, ok := fb[0].(map[string]any)
	require.True(t, ok, "fallback entry decodes")
	assert.Equal(t, "PLANT-EFF-a20", fb0["reasoning_effort"], "R-20: the fallback effort leaf at its exact path")
	storedOver, ok := got["stored_overrides"].(map[string]any)
	require.True(t, ok, "stored_overrides present")
	assert.Equal(t, map[string]any{"PLANT-TOOL-2e": "deny", "PLANT-POL-a24": "ask"}, storedOver,
		"R-16/R-24: the stale policy keys are returned as stored, as the whole map")
	body, _ := json.Marshal(got)
	assert.NotContains(t, string(body), "PLANT-SUBK-a22", "R-22: the provider row's key never appears")

	// R-24, the validated write, runs BEFORE the nested-leaf checks below:
	// it needs no subagents field, so the write proof stays observable even
	// while the nested leaves are blocked on the missing implementation.
	// "bash" is a known tool so the write succeeds; the stale key as a NEW
	// tool name is refused (input is validated, so a stale key can only ever
	// come from the persisted store); the persisted state is asserted before
	// the re-read under verification.
	state, err := s.ReadState("leaf1")
	require.NoError(t, err)
	perm := systools.NewAgentPermissionsTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"id": "leaf1", "revision": state.Revision,
			"tool_policy_changes": map[string]any{"set": map[string]any{"bash": "ask"}}})
	require.False(t, perm.IsError, "%s", perm.ForLLM)
	state2, err := s.ReadState("leaf1")
	require.NoError(t, err)
	neg := systools.NewAgentPermissionsTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"id": "leaf1", "revision": state2.Revision,
			"tool_policy_changes": map[string]any{"set": map[string]any{"PLANT-POL-a24": "deny"}}})
	require.True(t, neg.IsError, "R-24 negative control: a stale free-text key cannot enter through the validated write (unknown tool name)")
	assert.Contains(t, neg.ForLLM, "unknown tool: PLANT-POL-a24",
		"the refusal is the unknown-tool validation, not a revision or shape error")
	st, err := s.ReadState("leaf1")
	require.NoError(t, err)
	// Typed literals: the policy VALUES are the
	// contract's enum words — ToolPolicy.yaml enum [allow, ask, deny] — cast
	// to the stored map's type for equality; the production enum constants
	// they replace added no independent oracle.
	assert.Equal(t, map[string]config.ToolPolicy{
		"PLANT-TOOL-2e": config.ToolPolicy("deny"),
		"PLANT-POL-a24": config.ToolPolicy("ask"),
		"bash":          config.ToolPolicy("ask"),
	}, st.Agent.Tools.Builtin.Policies,
		"R-24: the persisted policies after the validated write (asserted before the re-read)")
	reread := t8Read(t, d, map[string]any{"id": "leaf1", "fields": []any{"all"}})
	storedOver2, ok := reread["stored_overrides"].(map[string]any)
	require.True(t, ok, "stored_overrides present after the write")
	assert.Equal(t, map[string]any{"PLANT-TOOL-2e": "deny", "PLANT-POL-a24": "ask", "bash": "ask"}, storedOver2,
		"R-24: the exact stored_overrides path carries the fixture seed plus the validated write")

	// The nested subagents.model leaves (R-21..R-23), loud-blocked on the
	// missing field.
	sub, ok := reread["subagents"].(map[string]any)
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.subagents not implemented — required by FR-001 / D-4 R-21..R-23 (the nested leaves cannot be checked without the field)")
	}
	subModel, ok := sub["model"].(map[string]any)
	if !ok {
		t.Fatal("BLOCKED: AgentDetail.subagents.model not implemented — required by FR-001 / D-4 R-21..R-23")
	}
	assert.Equal(t, "PLANT-SUBM-a21", subModel["primary"], "R-21: the nested subagents.model primary at its exact path")
	assert.Equal(t, "subprov", subModel["provider"], "R-22 control: the provider id is returned")
	assert.Equal(t, []any{"PLANT-SUBF-a23"}, subModel["fallbacks"], "R-23: the nested fallbacks leaf at its exact path")
}

// establishNativeHolderFixture creates the native holder record the
// model-change update cells judge when no holder-create cell has established
// it in the same parent run (an alone-selected update
// cell used to dereference another cell's handle and panic before its
// subject call). Same create the holder-create cells run — the provider pin,
// both accepted provider-class fallback rows (the create contract caps
// fallback_models at two), the installed skill and the MCP binding — the
// same persisted-state witnesses, and the same real program association
// through set_agent_permissions (create_agent has no programs argument,
// FR-024), so the update is judged for a record that really carries the
// program. Returns the record id and the post-attach state whose revision
// the update submits. Nothing here judges a create receipt: the receipt
// controls stay in the holder-create cells.
func establishNativeHolderFixture(t *testing.T, d *systools.Deps, s *agentstore.Store, name, soul string) (string, *agentstore.State) {
	t.Helper()
	// The skills/mcp_servers assignment validation needs the deps inventory
	// snapshot, exactly as in the holder-create cells (the fixture's own
	// facts: the installed skill and the configured server with its bound
	// tool).
	d.AgentConfigInventory = testInventory([]string{"alpha-skill"}, map[string][]string{"srv-46": {"srv46-tool"}})
	cre := systools.NewAgentCreateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"name": name, "description": "created", "soul": soul,
			"agent_type": "Subagent", "model": "m1", "provider": "prov-46a",
			"fallback_models": []any{
				map[string]any{"provider": "prov-46b", "model": "m9"},
				map[string]any{"provider": "prov-46d", "model": "m9"},
			},
			"skills":      []any{"alpha-skill"},
			"mcp_servers": []any{map[string]any{"id": "srv-46", "tools": []any{"srv46-tool"}}}})
	require.False(t, cre.IsError, "%s", cre.ForLLM)
	var creMap map[string]any
	require.NoError(t, json.Unmarshal([]byte(cre.ForLLM), &creMap), "fixture: the create result is JSON")
	creID, _ := creMap["id"].(string)
	require.NotEmpty(t, creID, "fixture: the created record's id control is present")
	// The persisted-state witnesses the holder-create cells run, so an
	// alone-selected update cell proves its own fixture is real before its
	// subject call (R4: persisted state first).
	cst, err := s.ReadState(creID)
	require.NoError(t, err)
	assert.Equal(t, "m1", cst.Agent.Model.Primary, "fixture: the created record carries the pinned model")
	assert.Equal(t, "prov-46a", cst.Agent.Model.Provider, "fixture: the created record carries the R-05 provider pin")
	require.Len(t, cst.Agent.FallbackModels, 2, "fixture: both accepted fallback rows attached (the create contract caps the chain at two)")
	assert.Equal(t, "prov-46d", cst.Agent.FallbackModels[1].Provider, "fixture: the R-08 URL-credential row is the second fallback")
	assert.Equal(t, []string{"alpha-skill"}, cst.Agent.Skills, "fixture: the skill is attached")
	assert.Equal(t, map[string]string{"alpha-skill": "gen-PLANT-04"}, cst.Agent.SkillGrants,
		"fixture: the grant bound at persist with the installed generation (R-12 attached)")
	require.Len(t, cst.Agent.Tools.MCP.Servers, 1, "fixture: the MCP binding is attached")
	assert.Equal(t, "srv-46", cst.Agent.Tools.MCP.Servers[0].ID, "fixture: the R-09/R-10 server is bound")
	perm := systools.NewAgentPermissionsTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"id": creID, "revision": cst.Revision, "programs": []any{"prog-46"}})
	require.False(t, perm.IsError, "%s", perm.ForLLM)
	cstPost, err := s.ReadState(creID)
	require.NoError(t, err)
	assert.Equal(t, []string{"prog-46"}, cstPost.Agent.Programs,
		"fixture: the program is attached through the real permissions write (R-11 attached)")
	return creID, cstPost
}
