// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

// RED tests — Skills & Tools redesign (#1963, epic #1519 page F), round 23.
// get_agent's skill_permissions rows (C-9, S-74's reader) apply the C-2
// read model too: a granted installed skill with no stored global value
// reports the value the next write stores, an unrecognised stored value
// still reads deny, and a known-builtins record that cannot be parsed
// fails the tool like the write path.
//
// Oracles: skills-tools-redesign-spec.md a6fff3715 — C-2 read model (lines
// 135-139), R5-02 (line 438), ST-Q3 B (line 3526), FR-098 / C-3 (an
// unrecognised stored value reads as Deny; the completion never overwrites
// it) — plus the team-lead ruling Q1 A (2026-12-01): every reader shows
// the value the next write would store, writes nothing, and an unparseable
// known-builtins record makes the reader fail (here: a tool error) like
// the write path.
//
// Failability (round-23 brief):
//   - A3/A5 below are RED on d489fd0c0 (before the R4 change): the old
//     reader let the decision function fail closed to deny for a skill
//     with no stored value, and never read the known-builtins record.
//   - A4 (unrecognised stored value) is GREEN on d489fd0c0 by design — the
//     deny reading predates the change. Its failability is the described
//     one-line mutant in the test's comment; running it is CHECK's
//     mutation probe (elicify-test-writing step 4 items 2-3 are CHECK's;
//     deferred, never claimed here).
//
// Fixture shape: the S-74 pattern (agent_get_skill_permissions_red_test.go)
// — grants through agentstore.Create, globals through cfgfile.Save, both
// read back from disk by an independent reader. cfgfile.Save runs no
// self-heal, so what a test stores is what stays on disk, and no config
// write happens after the skill folders are installed: the no-stored-value
// window these tests pin stays open for the reader.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"

	"github.com/stretchr/testify/require"
)

// cfgfileSaveForCompletion names the test-side seeding writer (cfgfile.Save)
// at the call site: one atomic write of the whole struct, with no conversion
// and no self-heal — what the test stores is what stays on disk.
func cfgfileSaveForCompletion(path string, cfg *config.Config) error {
	return cfgfile.Save(path, cfg)
}

// writeCompletionSkillFixture installs one skill as a plain folder under
// <home>/skills (the D6 fixture shape): a built-in's folder arriving while
// Omnipus runs, or a custom skill with no install record.
func writeCompletionSkillFixture(t *testing.T, home, name, display string) {
	t.Helper()
	dir := filepath.Join(home, "skills", name)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	body := "---\nname: " + name + "\ndescription: " + display + " helper.\nmetadata:\n  display_name: " + display + "\n---\nBody."
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644))
}

// storeCompletionGlobalsFixture stores the fixture's global sandbox values
// through cfgfile.Save and reads the file back, so a Given that landed
// where nothing reads it fails here, never as a green about get_agent.
// policies may be nil (no stored skill values at all).
func storeCompletionGlobalsFixture(t *testing.T, cfg *config.Config, cfgPath string, policies map[string]string) {
	t.Helper()
	if policies != nil {
		cfg.Sandbox.SkillPolicies = policies
	}
	cfg.Sandbox.SkillTrust = config.SkillTrustAllow // the S-74 fixture's stated assumption (unverified folder skills)
	require.NoError(t, cfgfileSaveForCompletion(cfgPath, cfg))
	raw, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	var stored struct {
		Sandbox struct {
			SkillPolicies map[string]string `json:"skill_policies"`
			SkillTrust    string            `json:"skill_trust"`
		} `json:"sandbox"`
	}
	require.NoError(t, json.Unmarshal(raw, &stored))
	for k, v := range policies {
		require.Equal(t, v, stored.Sandbox.SkillPolicies[k], "fixture: the raw value of %s is stored verbatim in config.json", k)
	}
	require.Equal(t, "allow", stored.Sandbox.SkillTrust, "fixture: the trust assumption is stored in config.json")
}

// createGrantedAgentFixture creates the agent through the store with its
// grants and no overrides of its own (the S-74 fixture pattern, minus the
// override), so the rows come from the grants alone.
func createGrantedAgentFixture(t *testing.T, home, agentID string, skills ...string) {
	t.Helper()
	ac := config.AgentConfig{ID: agentID, Name: "Mia", Type: config.AgentTypeCustom,
		Tools: coreagent.NewCustomAgentToolsCfg(), Skills: skills}
	require.NoError(t, agentstore.New(home).Create(agentID, &ac))
	raw, err := os.ReadFile(filepath.Join(home, "entities", "agents", agentID+".json"))
	require.NoError(t, err, "fixture: the agent record must exist")
	require.NotContains(t, string(raw), "\"override\"", "fixture: the agent holds no skill override of its own")
}

// getCompletionSkillRows runs the real get_agent tool for one agent and
// returns its skill_permissions rows keyed by skill.
func getCompletionSkillRows(t *testing.T, deps *systools.Deps, agentID string) map[string]map[string]any {
	t.Helper()
	get := systools.NewAgentGetTool(deps)
	res := get.Execute(context.Background(), map[string]any{
		"id":     agentID,
		"fields": []any{"skill_permissions"},
	})
	require.False(t, res.IsError,
		"C-9: skill_permissions must be a selectable get_agent field; got: %s", res.ForLLM)
	rows, ok := parseSuccess(t, res.ForLLM)["skill_permissions"].([]any)
	require.True(t, ok, "the result carries the skill_permissions list: %s", res.ForLLM)
	out := map[string]map[string]any{}
	for _, r := range rows {
		row, rowIsObject := r.(map[string]any)
		require.True(t, rowIsObject, "each skill_permissions row is an object: %v", r)
		name, nameIsString := row["skill"].(string)
		require.True(t, nameIsString, "each skill_permissions row names its skill as a string: %v", row)
		out[name] = row
	}
	return out
}

// completionRecordPath is the known-builtins record's path under a home.
func completionRecordPath(home string) string {
	return filepath.Join(home, "system", "known-builtin-skills.json")
}

// requireNothingWrittenByReader asserts the reader wrote nothing: config.json
// is byte-identical and the known-builtins record still does (or does not)
// exist (ruling Q1 A).
func requireNothingWrittenByReader(t *testing.T, cfgPath, home string, beforeConfig, beforeRecord []byte, recordExisted bool, what string) {
	t.Helper()
	after, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	require.True(t, bytes.Equal(beforeConfig, after),
		"%s: config.json must be byte-identical — the reader writes nothing", what)
	record, err := os.ReadFile(completionRecordPath(home))
	if !recordExisted {
		require.ErrorIs(t, err, os.ErrNotExist, "%s: the known-builtins record must not appear: %v", what, err)
		return
	}
	require.NoError(t, err, "%s: the known-builtins record must stay readable", what)
	require.True(t, bytes.Equal(beforeRecord, record),
		"%s: the known-builtins record must be byte-identical — the reader writes nothing", what)
}

// snapshotCompletionFiles reads config.json and the record before the reader
// runs; a missing record is fine and reported.
func snapshotCompletionFiles(t *testing.T, cfgPath, home string) (configBytes, recordBytes []byte, recordExisted bool) {
	t.Helper()
	cfg, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	record, err := os.ReadFile(completionRecordPath(home))
	return cfg, record, err == nil
}

// TestGetAgentSkillRows_LaterInstalledBuiltinCompletesAllow — round 23, A3
// (built-in half). A shipped built-in (deep-research, pkg/skills/embedded)
// installed and granted with no stored global value: get_agent reports
// effective allow with override null — the value the next write stores
// (R5-02/ST-Q10 A via ruling Q1 A) — and the reader writes nothing.
//
// RED on d489fd0c0: the old reader let the decision function fail closed
// to deny (MergeStoredPolicyLayers of two empty entries).
func TestGetAgentSkillRows_LaterInstalledBuiltinCompletesAllow(t *testing.T) {
	deps, cfgPath := newTestDepsWithRealSave(t)
	t.Setenv("OMNIPUS_HOME", deps.Home)
	storeCompletionGlobalsFixture(t, deps.GetCfg(), cfgPath, nil)
	writeCompletionSkillFixture(t, deps.Home, "deep-research", "Deep Research")
	createGrantedAgentFixture(t, deps.Home, "mia", "deep-research")

	beforeConfig, beforeRecord, recordExisted := snapshotCompletionFiles(t, cfgPath, deps.Home)
	rows := getCompletionSkillRows(t, deps, "mia")
	require.Len(t, rows, 1, "one row for the one granted skill: %v", rows)
	require.Equal(t, "allow", rows["deep-research"]["effective"],
		"R5-02/Q1 A: a later-installed built-in with no stored value reports effective allow: %v", rows["deep-research"])
	require.Nil(t, rows["deep-research"]["override"], "no override exists: %v", rows["deep-research"])

	requireNothingWrittenByReader(t, cfgPath, deps.Home, beforeConfig, beforeRecord, recordExisted, "get_agent skill_permissions (later-installed built-in)")
}

// TestGetAgentSkillRows_NonBuiltinNoStoredValueCompletesAsk — round 23, A3
// (non-built-in half). An installed skill that is not a built-in
// (notes-helper), granted, with no stored value: effective ask (ST-Q3 B via
// ruling Q1 A), override null — before this change it was deny.
func TestGetAgentSkillRows_NonBuiltinNoStoredValueCompletesAsk(t *testing.T) {
	deps, cfgPath := newTestDepsWithRealSave(t)
	t.Setenv("OMNIPUS_HOME", deps.Home)
	storeCompletionGlobalsFixture(t, deps.GetCfg(), cfgPath, nil)
	writeCompletionSkillFixture(t, deps.Home, "notes-helper", "Notes Helper")
	createGrantedAgentFixture(t, deps.Home, "mia", "notes-helper")

	beforeConfig, beforeRecord, recordExisted := snapshotCompletionFiles(t, cfgPath, deps.Home)
	rows := getCompletionSkillRows(t, deps, "mia")
	require.Len(t, rows, 1, "one row for the one granted skill: %v", rows)
	require.Equal(t, "ask", rows["notes-helper"]["effective"],
		"ST-Q3 B/Q1 A: a non-built-in with no stored value reports effective ask: %v", rows["notes-helper"])
	require.Nil(t, rows["notes-helper"]["override"], "no override exists: %v", rows["notes-helper"])

	requireNothingWrittenByReader(t, cfgPath, deps.Home, beforeConfig, beforeRecord, recordExisted, "get_agent skill_permissions (non-built-in)")
}

// TestGetAgentSkillRows_UnrecognisedStoredGlobalReadsDeny — round 23, A4
// (R4 side). A stored unrecognised global value ("allow_all", stored by
// hand because no product write accepts it) still reads deny on
// get_agent's row, and the raw word is still on disk afterwards: the
// completion must never overwrite it (FR-098/C-3, ruling Q1 A).
//
// Failability: this passes on d489fd0c0 (the deny reading predates the
// change). The one-line mutant it kills: in
// pkg/config/skill_permissions.go::ReconcileSkillPolicyMaps drop the
// missing-only guard (`if _, ok := outPolicies[key]; !ok`) so the
// completion overwrites stored keys — the stored value's deny reading is
// then replaced by the classify value (plan is a current built-in the
// record's seed knows: ask) and the assertions below fail. Running the
// mutant is CHECK's probe.
func TestGetAgentSkillRows_UnrecognisedStoredGlobalReadsDeny(t *testing.T) {
	deps, cfgPath := newTestDepsWithRealSave(t)
	t.Setenv("OMNIPUS_HOME", deps.Home)
	storeCompletionGlobalsFixture(t, deps.GetCfg(), cfgPath, map[string]string{"plan": "allow_all"})
	writeCompletionSkillFixture(t, deps.Home, "plan", "Plan")
	createGrantedAgentFixture(t, deps.Home, "mia", "plan")

	beforeConfig, beforeRecord, recordExisted := snapshotCompletionFiles(t, cfgPath, deps.Home)
	rows := getCompletionSkillRows(t, deps, "mia")
	require.Len(t, rows, 1, "one row for the one granted skill: %v", rows)
	require.Equal(t, "deny", rows["plan"]["effective"],
		"FR-098: the unrecognised stored value reads deny as the effective value: %v", rows["plan"])
	require.Nil(t, rows["plan"]["override"], "no override exists: %v", rows["plan"])

	after, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	require.Contains(t, string(after), "allow_all",
		"the raw stored word is still on disk — neither reader nor completion rewrites it")
	requireNothingWrittenByReader(t, cfgPath, deps.Home, beforeConfig, beforeRecord, recordExisted, "get_agent skill_permissions (unrecognised stored value)")
}

// TestGetAgentSkillRows_UnparseableKnownBuiltinsRecord — round 23, A5 (my
// judgment, both readers; this is the R4 side). A known-builtins record
// that cannot be parsed makes the tool fail (a tool error), the same as
// GET /security/permissions and the write path (ruling Q1 A).
//
// RED on d489fd0c0: the old reader never read the record and answered
// success.
func TestGetAgentSkillRows_UnparseableKnownBuiltinsRecord(t *testing.T) {
	deps, _ := newTestDepsWithRealSave(t)
	t.Setenv("OMNIPUS_HOME", deps.Home)
	writeCompletionSkillFixture(t, deps.Home, "deep-research", "Deep Research")
	createGrantedAgentFixture(t, deps.Home, "mia", "deep-research")
	require.NoError(t, os.MkdirAll(filepath.Join(deps.Home, "system"), 0o755))
	require.NoError(t, os.WriteFile(completionRecordPath(deps.Home),
		[]byte("{not json"), 0o600), "fixture: store an unparseable known-builtins record")

	get := systools.NewAgentGetTool(deps)
	res := get.Execute(context.Background(), map[string]any{
		"id":     "mia",
		"fields": []any{"skill_permissions"},
	})
	require.True(t, res.IsError,
		"Q1 A: an unparseable known-builtins record fails the reader like the write path; got: %s", res.ForLLM)
	// The tool's client-facing error names the failed read with its fixed
	// failure text; the cause's own words ("skillperm: parse known-builtin-
	// skills.json: …") go to the server log, never into the model's answer
	// (the tool's sanitised server-failure contract). The oracle is the
	// failure and what it names, not the internal wording.
	require.Contains(t, res.ForLLM, "could not read the agent's skill permissions",
		"the tool error names the read that failed: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "SKILL_STATUS_UNAVAILABLE",
		"the failure is the skill-read server failure, not an unrelated refusal: %s", res.ForLLM)
}
