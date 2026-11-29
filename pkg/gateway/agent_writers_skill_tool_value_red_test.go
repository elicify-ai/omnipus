//go:build goolm && stdjson

package gateway

// Test 71 — TestAgentWriters_RefuseSkillToolValue (S-133; Skills & Tools spec
// C-21 row "per-agent `Skill` tool value"; test table row 71; C-19: a per-agent
// `Skill` value is the only old-shape mark of an agent record).
//
// Oracle (spec text, never production): `Skill` has no permission of its own.
//   - REST create: tools_cfg.builtin.policies.Skill: allow is accepted and not
//     stored; ask or deny is refused.
//   - GET /agents/{id}/tools keeps reporting Skill: allow in the complete
//     builtin.policies map (a reported value, never a stored override).
//   - PUT /agents/{id}/tools and PUT /agents/{id}: a submitted Skill: allow is
//     accepted and not stored, whether or not override_names lists it; a map
//     that leaves Skill out is complete too; GET -> edit another tool -> PUT
//     works unchanged and so does a client that omits Skill; ask or deny is
//     refused.
//   - create_agent: a Skill tool change allow is a no-op, ask or deny is
//     refused. set_agent_permissions tool_policy_changes naming Skill: same.
//   - A refused value answers 400 with the fixed sentence and stores nothing;
//     no writer ever stores a Skill entry; the core-agent seeds no longer
//     write it.
//   - Package import: a package agent's Skill ask or deny is translated over
//     the skills the import keeps (each kept skill without its own override in
//     the package gets that value); allow is dropped; the imported record never
//     holds Skill; an Ask or Deny is never dropped; a new-shape package without
//     Skill imports unchanged.
//
// The sentence is copied from the spec row (C-21, "A refused value answers 400
// ..."), with the backticks around Skill that the quoted text carries; the
// quoted sibling refusals write the tool name the same way (spec C-20 and the
// C-2 PATCH row: "`<tool>` has no permission of its own.").
//
// Observation: the stored record is read as raw JSON through
// tests/helpers/agentrecord (never through a typed decoder), and the first
// subtests show that the reader sees a Skill value that really is stored, by
// the raw file and by the real store, so every "no Skill stored" claim below
// could have failed.
//
// Expected to arrive GREEN (the backend implemented the refusal before these
// rows): conformance guards, no RED proof. CHECK's mutation targets:
// config.DropSubmittedSkillToolPolicy, the Skill branches of
// agentmutation.ApplyToolPolicyChanges and SelectOverrides, the Skill
// exemption of validateSubmittedBuiltinToolPolicyMap, omnpkg.mapSkillToolPolicy,
// coreagent.denyAllThenOverride's delete of Skill, the Skill skip in
// agent_create_core.go.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/helpers/agentrecord"

	"github.com/stretchr/testify/require"
)

// swRefusal is the spec's sentence for a refused per-agent Skill value.
const swRefusal = "`Skill` has no permission of its own. Set permissions per skill on the Skills tab."

func TestAgentWriters_RefuseSkillToolValue(t *testing.T) {
	t.Run("instrument", swInstrumentRows)
	t.Run("REST create", swCreateRows)
	// No slash in a subtest name: `go test -run` splits the pattern at every slash,
	// so a name such as "PUT /agents/{id}" could not be selected on its own.
	t.Run("PUT agent tools refusals", swPutToolsRows)
	t.Run("GET, edit another tool, PUT", swRoundTripRows)
	t.Run("PUT agent", swPutAgentRows)
	t.Run("create_agent tool", swCreateAgentToolRows)
	t.Run("set_agent_permissions tool", swSetPermissionsRows)
	t.Run("package import", swImportRows)
	t.Run("seeds", swSeedRows)
}

// swInstrumentRows shows that "no Skill stored" can fail: the reader sees a
// Skill value written as a raw file and written through the real store.
func swInstrumentRows(t *testing.T) {
	t.Run("the record reader sees a Skill value written as a raw file", func(t *testing.T) {
		home := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(home, "entities", "agents"), 0o755))
		old := `{"id":"sw-old","name":"Old","tools":{"builtin":{"policies":{"Skill":"ask","read_file":"deny"}}}}`
		require.NoError(t, os.WriteFile(agentrecord.Path(home, "sw-old"), []byte(old), 0o600))
		got := agentrecord.Policies(t, home, "sw-old", agentrecord.Builtin)
		require.Equal(t, "ask", got["Skill"], "instrument: a stored Skill value must be visible to the reader")
		require.Equal(t, "deny", got["read_file"], "instrument: the reader reads the same map")
	})
	t.Run("the record reader sees a Skill value the real store writes", func(t *testing.T) {
		home := t.TempDir()
		old := config.AgentConfig{ID: "sw-old", Name: "Old", Type: config.AgentTypeCustom, Tools: &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"Skill": config.ToolPolicyAsk}},
		}}
		require.NoError(t, agentstore.New(home).Create("sw-old", &old), "instrument: the real store creates the record")
		got := agentrecord.Policies(t, home, "sw-old", agentrecord.Builtin)
		require.Equal(t, "ask", got["Skill"],
			"instrument: if the store itself dropped Skill, every writer row below would pass without proving a writer refuses it")
	})
}

// swAPI is a fresh gateway harness: one stored custom agent, "test-agent",
// written by the real store from the create seed, and the shipped, reconciled
// global ceiling that a real install always has (Skill allow included).
func swAPI(t *testing.T) *restAPI {
	t.Helper()
	api := buildExecutorTestAPI(t)
	require.NoError(t, api.agentLoop.MutateConfig(func(cfg *config.Config) error {
		cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
		config.ReconcileToolPolicyCeiling(cfg, buildKnownBuiltinToolNames())
		return nil
	}), "setup: the harness holds the shipped, reconciled global ceiling")
	return api
}

// swCeilingMap is a complete built-in policy map made of the live global
// ceiling's own values (so every inherited echo equals the ceiling), with the
// Skill key set to skill, or absent when skill is empty.
func swCeilingMap(api *restAPI, skill string) map[string]string {
	ceiling := api.agentLoop.GetConfig().Sandbox.ToolPolicies
	out := make(map[string]string, len(ceiling))
	for name := range buildKnownBuiltinToolNames() {
		out[name] = ceiling[name]
	}
	delete(out, "Skill")
	if skill != "" {
		out["Skill"] = skill
	}
	return out
}

// swRecordFiles lists the agent record files (*.json) of a home, sorted.
func swRecordFiles(t *testing.T, home string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(home, "entities", "agents"))
	require.NoError(t, err, "instrument: the agent record folder must be readable")
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

func swRecordBytes(t *testing.T, home, id string) []byte {
	t.Helper()
	raw, err := os.ReadFile(agentrecord.Path(home, id))
	require.NoError(t, err, "instrument: the record of %s must be readable", id)
	return raw
}

func swConfigBytes(t *testing.T, home string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "config.json"))
	require.NoError(t, err, "instrument: config.json must be readable")
	return raw
}

// swRequireNoSkill fails when the stored record of id holds a Skill key under
// tools.builtin.policies.
func swRequireNoSkill(t *testing.T, home, id, what string) {
	t.Helper()
	stored := agentrecord.Policies(t, home, id, agentrecord.Builtin)
	_, has := stored["Skill"]
	require.Falsef(t, has,
		"%s: agent %s holds a per-agent Skill value (%v) under tools.builtin.policies; no writer stores one (C-21)\nrecord: %s",
		what, id, stored["Skill"], agentrecord.Raw(t, home, id))
}

// swRequireRefusal checks a REST refusal: 400 and the spec's sentence, exactly.
func swRequireRefusal(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, w.Code, "%s: ask or deny for Skill must answer 400 (C-21 row): %s", what, w.Body.String())
	var er gen.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &er), "%s: the 400 body must be an ErrorResponse: %s", what, w.Body.String())
	require.Equal(t, swRefusal, er.Error, "%s: the 400 carries the spec's sentence", what)
}

// swCompleteMap is a complete built-in policy map for the create and update
// writers: every static tool named, "deny" as scaffolding (not a verdict), the
// Skill key set to skill, or absent when skill is empty.
func swCompleteMap(skill string) map[string]string {
	full := fullBuiltinPolicyMap("deny")
	delete(full, "Skill")
	if skill != "" {
		full["Skill"] = skill
	}
	return full
}

func swToolsCfg(policies map[string]string) map[string]any {
	return map[string]any{"builtin": map[string]any{"policies": policies}}
}

// swInstallSkill installs a skill the loader lists: <home>/skills/<slug>/SKILL.md
// (the frontmatter shape installPlanSkillFixture uses).
func swInstallSkill(t *testing.T, home, slug string) {
	t.Helper()
	dir := filepath.Join(home, "skills", slug)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	body := "---\nname: " + slug + "\ndescription: Fixture skill " + slug + "\nmetadata:\n  display_name: " + slug + "\n---\nBody."
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644))
}

// swCreatedID reads the id out of a 201 REST create answer.
func swCreatedID(t *testing.T, w *httptest.ResponseRecorder, what string) string {
	t.Helper()
	require.Equal(t, http.StatusCreated, w.Code, "%s: the create must succeed: %s", what, w.Body.String())
	id := decodeAgentResp(t, w.Body.Bytes()).Id
	require.NotEmpty(t, id, "%s: the answer names the new agent", what)
	return id
}

// swCreate posts a REST create of a Main agent; extra is merged into the body.
func swCreate(t *testing.T, api *restAPI, name string, extra map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{"type": "Main", "name": name, "soul": "A test colleague."}
	for k, v := range extra {
		body[k] = v
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.createAgent(w, r)
	return w
}

// swGetTools reads GET /agents/{id}/tools as a decoded object.
func swGetTools(t *testing.T, api *restAPI, id string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	api.HandleAgentToolsRegistry(w, withAdminRole(httptest.NewRequest(http.MethodGet, "/api/v1/agents/"+id+"/tools", nil)), id)
	require.Equal(t, http.StatusOK, w.Code, "GET tools of %s: %s", id, w.Body.String())
	var view map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view), "GET body: %s", w.Body.String())
	return view
}

// swDig walks nested objects and fails when a step is missing or not an object.
func swDig(t *testing.T, root map[string]any, keys ...string) map[string]any {
	t.Helper()
	node := root
	for _, key := range keys {
		child, ok := node[key].(map[string]any)
		require.Truef(t, ok, "the body has no object at %v (stopped at %q): %v", keys, key, node)
		node = child
	}
	return node
}

// swPutTools sends PUT /agents/{id}/tools with the real revision and admin gates.
func swPutTools(t *testing.T, api *restAPI, id string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	r := revisionedAgentMutationRequest(t, api, "/api/v1/agents/"+id+"/tools", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.updateAgentTools(w, withAdminRole(r), id)
	return w
}

// swPutAgent sends PUT /agents/{id} with the real revision and admin gates
// (the request path grantPlanSkill already uses).
func swPutAgent(t *testing.T, api *restAPI, id string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	r := revisionedAgentMutationRequest(t, api, "/api/v1/agents/"+id, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.updateAgent(w, withAdminRole(r), id)
	return w
}
