// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// RED tests — Skills & Tools redesign (#1963, epic #1519 page F), round 23.
// The C-2 read model (the value the next write stores) applies to the
// agent Tools tab's skill rows (GET /agents/{id}/tools) too: a granted
// installed skill with no stored global value shows the completed value,
// an unrecognised stored value still reads deny, and a known-builtins
// record that cannot be parsed fails the reader like the write path.
//
// Oracles: skills-tools-redesign-spec.md a6fff3715 — C-2 read model (lines
// 135-139: the complete stored maps, completed for installed skills at
// their C-2 default), R5-02 (line 438: a shipped built-in whose folder is
// installed later counts as new and gets the new-release Allow),
// ST-Q3 B (line 3526: Self-heal default Ask — the Ask default is explicitly
// not a built-in's), FR-098 / C-3 (an unrecognised stored value reads as
// Deny on every reader, and the completion never overwrites it) — plus the
// team-lead ruling Q1 A (2026-12-01): every reader shows the value the
// next write would store, writes nothing, and an unparseable
// known-builtins record makes the reader fail like the write path.
//
// Failability (round-23 brief):
//   - A1/A2/A5 below are RED on d489fd0c0 (before the R3 change): the old
//     reader fell back to ask and let the decision function fail closed to
//     deny, and never read the known-builtins record.
//   - A4 (unrecognised stored value) is GREEN on d489fd0c0 by design — the
//     deny reading predates the change. Its failability is the described
//     one-line mutant (see the test's comment); running that mutant is
//     CHECK's mutation probe (elicify-test-writing step 4 items 2-3 are
//     CHECK's; deferred, never claimed here).
//
// Why the grants are seeded through the agent store and not through
// PUT /agents/{id}: the REST write path persists config.json through
// config.UpdateConfigFile, whose self-heal would itself store the completed
// value at the grant — closing the exact no-stored-value window these
// tests exist to pin, green-by-construction on the old code. The direct
// store write is the urvPrepare pattern
// (unrecognised_permission_reads_deny_red_test.go::urvPrepare); the R3 rows
// read the durable record (rest_tool_registry.go state.Agent), so the
// grant lands where the reader reads it. No config.json write of any kind
// happens after the skill folders are installed.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"

	"github.com/stretchr/testify/require"
)

// writeSkillFolderFixture installs one skill as a plain folder under
// <home>/skills (the shape every D6 fixture uses): a built-in's folder
// arriving while Omnipus runs, or a custom skill with no install record.
func writeSkillFolderFixture(t *testing.T, home, name, display string) {
	t.Helper()
	dir := filepath.Join(home, "skills", name)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	body := "---\nname: " + name + "\ndescription: " + display + " helper.\nmetadata:\n  display_name: " + display + "\n---\nBody."
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644))
}

// editStoredConfigFixture hand-edits config.json the way an operator's
// editor would (urvEdit's pattern): one read-mutate-atomic-write, with no
// product writer involved and therefore no self-heal, so what the test
// stores is what stays on disk.
func editStoredConfigFixture(t *testing.T, api *restAPI, mutate func(doc map[string]any)) {
	t.Helper()
	raw, err := os.ReadFile(api.configPath())
	require.NoError(t, err, "fixture: read config.json")
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "fixture: parse config.json")
	mutate(doc)
	out, err := json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(api.configPath(), out, 0o600), "fixture: write config.json")
}

// storeSkillTrustFixture stores sandbox.skill_trust = allow: the S-74
// fixture's stated assumption (the folder skills here are unverified, and
// under trust Allow an unverified skill's load "follows the skill's own
// permission only", C-3). Reported as a spec gap with the Part H pack.
func storeSkillTrustFixture(t *testing.T, api *restAPI) {
	t.Helper()
	editStoredConfigFixture(t, api, func(doc map[string]any) {
		sandbox, _ := doc["sandbox"].(map[string]any)
		if sandbox == nil {
			sandbox = map[string]any{}
			doc["sandbox"] = sandbox
		}
		sandbox["skill_trust"] = "allow"
	})
}

// storeRawSkillPolicyFixture stores one raw sandbox.skill_policies value by
// hand — the only way an unrecognised word ("allow_all") gets on disk
// (every product write refuses it, FR-098's Given).
func storeRawSkillPolicyFixture(t *testing.T, api *restAPI, key, value string) {
	t.Helper()
	editStoredConfigFixture(t, api, func(doc map[string]any) {
		sandbox, _ := doc["sandbox"].(map[string]any)
		if sandbox == nil {
			sandbox = map[string]any{}
			doc["sandbox"] = sandbox
		}
		policies, _ := sandbox["skill_policies"].(map[string]any)
		if policies == nil {
			policies = map[string]any{}
			sandbox["skill_policies"] = policies
		}
		policies[key] = value
	})
}

// grantInstalledSkillsFixture grants installed skills to the agent through
// the agent store (urvPrepare's pattern), bypassing the REST write path so
// no config.json write closes the completion window. The R3 rows read the
// durable record (state.Agent), so the grant lands where the reader reads.
func grantInstalledSkillsFixture(t *testing.T, api *restAPI, agentID string, keys ...string) {
	t.Helper()
	_, err := agentstore.New(api.homePath).Update(agentID, func(a *config.AgentConfig) error {
		a.Skills = append(a.Skills, keys...)
		return nil
	})
	require.NoError(t, err, "fixture: grant %v to %s", keys, agentID)
}

// getAgentToolsRaw GETs /agents/{id}/tools and returns the recorder, for
// the tests that assert a failure status.
func getAgentToolsRaw(t *testing.T, api *restAPI, agentID string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/agents/"+agentID+"/tools", nil)
	r = withAdminRole(r)
	w := httptest.NewRecorder()
	api.HandleAgentToolsRegistry(w, r, agentID)
	return w
}

// findSkillEntry locates one skill's row in the decoded skills array.
func findSkillEntry(t *testing.T, skills []any, key string) map[string]any {
	t.Helper()
	for _, s := range skills {
		entry, ok := s.(map[string]any)
		require.True(t, ok, "C-4 skill entry is an object: %T", s)
		if entry["key"] == key {
			return entry
		}
	}
	t.Fatalf("no skills row for %q in %v", key, skills)
	return nil
}

// requireUnchangedFixtureFiles asserts the readers wrote nothing: config.json
// is byte-identical and the known-builtins record still does (or does not)
// exist with the same bytes.
func requireUnchangedFixtureFiles(t *testing.T, api *restAPI, beforeConfig []byte, beforeRecord []byte, recordExisted bool, what string) {
	t.Helper()
	after, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	require.True(t, bytes.Equal(beforeConfig, after),
		"%s: config.json must be byte-identical — the readers write nothing (ruling Q1 A)", what)
	recordPath := filepath.Join(api.homePath, "system", "known-builtin-skills.json")
	afterRecord, err := os.ReadFile(recordPath)
	if !recordExisted {
		require.ErrorIs(t, err, os.ErrNotExist, "%s: the known-builtins record must not appear: %v", what, err)
		return
	}
	require.NoError(t, err, "%s: the known-builtins record must stay readable", what)
	require.True(t, bytes.Equal(beforeRecord, afterRecord),
		"%s: the known-builtins record must be byte-identical — the readers write nothing", what)
}

// snapshotFixtureFiles reads config.json and the known-builtins record (a
// missing record is fine and reported) before the reader runs.
func snapshotFixtureFiles(t *testing.T, api *restAPI) (configBytes, recordBytes []byte, recordExisted bool) {
	t.Helper()
	cfg, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	record, err := os.ReadFile(filepath.Join(api.homePath, "system", "known-builtin-skills.json"))
	return cfg, record, err == nil
}

// TestAgentToolsRows_LaterInstalledBuiltinCompletesAllow — round 23, A1.
// A shipped built-in (deep-research, pkg/skills/embedded) installed and
// granted while the API runs, with no stored global value: the Tools tab
// shows global_policy allow and effective_policy allow — the value the
// next write stores (R5-02/ST-Q10 A via the ruling Q1 A) — with no
// override, and the GET writes nothing (neither config.json nor the
// known-builtins record).
func TestAgentToolsRows_LaterInstalledBuiltinCompletesAllow(t *testing.T) {
	api := buildExecutorTestAPI(t)
	storeSkillTrustFixture(t, api) // fixture trust assumption, before any skill exists
	grantInstalledSkillsFixture(t, api, "test-agent", "deep-research")
	// The folders arrive after the last config write: the no-stored-value
	// window this test pins.
	writeSkillFolderFixture(t, api.homePath, "deep-research", "Deep Research")

	beforeConfig, beforeRecord, recordExisted := snapshotFixtureFiles(t, api)
	w := getAgentToolsRaw(t, api, "test-agent")
	require.Equal(t, http.StatusOK, w.Code, "GET tools failed: %s", w.Body.String())
	var resp struct {
		SkillEntries []any `json:"skill_entries"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "body: %s", w.Body.String())

	entry := findSkillEntry(t, resp.SkillEntries, "deep-research")
	require.Equal(t, "allow", entry["global_policy"],
		"R5-02/Q1 A: a later-installed built-in with no stored value shows the new-release Allow as its global value: %v", entry)
	require.Equal(t, "allow", entry["effective_policy"],
		"Q1 A: the effective value follows the completed global, not the decision function's fail-closed deny: %v", entry)
	require.Nil(t, entry["configured_policy"], "no override exists: %v", entry)
	require.Equal(t, true, entry["granted"], "the granted skill reports granted:true")

	requireUnchangedFixtureFiles(t, api, beforeConfig, beforeRecord, recordExisted, "GET tools (later-installed built-in)")
}

// TestAgentToolsRows_NonBuiltinNoStoredValueCompletesAsk — round 23, A2.
// An installed skill that is not a built-in (notes-helper: no embedded
// catalog entry, no install record), granted, with no stored value:
// global_policy ask and effective_policy ask (ST-Q3 B via the ruling) —
// before this change the effective value was the decision function's deny.
func TestAgentToolsRows_NonBuiltinNoStoredValueCompletesAsk(t *testing.T) {
	api := buildExecutorTestAPI(t)
	storeSkillTrustFixture(t, api)
	grantInstalledSkillsFixture(t, api, "test-agent", "notes-helper")
	writeSkillFolderFixture(t, api.homePath, "notes-helper", "Notes Helper")

	beforeConfig, beforeRecord, recordExisted := snapshotFixtureFiles(t, api)
	w := getAgentToolsRaw(t, api, "test-agent")
	require.Equal(t, http.StatusOK, w.Code, "GET tools failed: %s", w.Body.String())
	var resp struct {
		SkillEntries []any `json:"skill_entries"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "body: %s", w.Body.String())

	entry := findSkillEntry(t, resp.SkillEntries, "notes-helper")
	require.Equal(t, "ask", entry["global_policy"],
		"ST-Q3 B/Q1 A: a non-built-in with no stored value shows ask as its global value: %v", entry)
	require.Equal(t, "ask", entry["effective_policy"],
		"Q1 A: the effective value is ask, not the decision function's deny: %v", entry)
	require.Nil(t, entry["configured_policy"], "no override exists: %v", entry)

	requireUnchangedFixtureFiles(t, api, beforeConfig, beforeRecord, recordExisted, "GET tools (non-built-in)")
}

// TestAgentToolsRows_UnrecognisedStoredGlobalReadsDeny — round 23, A4 (R3
// side). A stored unrecognised global value ("allow_all", stored by hand
// because no product write accepts it) still reads deny on the Tools tab —
// global and effective — and the raw word is still on disk afterwards: the
// completion must never overwrite it (FR-098/C-3, ruling Q1 A).
//
// Failability: this passes on d489fd0c0 (the deny reading predates the
// change). The one-line mutant it kills: in
// pkg/config/skill_permissions.go::ReconcileSkillPolicyMaps drop the
// missing-only guard (`if _, ok := outPolicies[key]; !ok`) so the
// completion overwrites stored keys — the stored value's deny reading is
// then replaced by the classify value (plan is a current built-in the
// record knows: ask) and the assertions below fail. Running the mutant is
// CHECK's probe.
func TestAgentToolsRows_UnrecognisedStoredGlobalReadsDeny(t *testing.T) {
	api := buildExecutorTestAPI(t)
	storeSkillTrustFixture(t, api)
	storeRawSkillPolicyFixture(t, api, "plan", "allow_all")
	grantInstalledSkillsFixture(t, api, "test-agent", "plan")
	writeSkillFolderFixture(t, api.homePath, "plan", "Plan")

	beforeConfig, beforeRecord, recordExisted := snapshotFixtureFiles(t, api)
	w := getAgentToolsRaw(t, api, "test-agent")
	require.Equal(t, http.StatusOK, w.Code, "GET tools failed: %s", w.Body.String())
	var resp struct {
		SkillEntries []any `json:"skill_entries"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "body: %s", w.Body.String())

	entry := findSkillEntry(t, resp.SkillEntries, "plan")
	require.Equal(t, "deny", entry["global_policy"],
		"FR-098: the unrecognised stored value reads deny as the global value: %v", entry)
	require.Equal(t, "deny", entry["effective_policy"],
		"FR-098: the unrecognised stored value reads deny as the effective value: %v", entry)
	require.Nil(t, entry["configured_policy"], "no override exists: %v", entry)

	after, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	require.Contains(t, string(after), "allow_all",
		"the raw stored word is still on disk — neither reader nor completion rewrites it")
	requireUnchangedFixtureFiles(t, api, beforeConfig, beforeRecord, recordExisted, "GET tools (unrecognised stored value)")
}

// TestAgentToolsRows_UnparseableKnownBuiltinsRecordAnswers500 — round 23,
// A5 (my judgment, both readers; this is the R3 side). A known-builtins
// record that cannot be parsed makes the reader fail with 500, the same as
// GET /security/permissions and the write path (ruling Q1 A): a read that
// silently guessed would disagree with the very next write.
//
// RED on d489fd0c0: the old reader never read the record and answered 200.
func TestAgentToolsRows_UnparseableKnownBuiltinsRecordAnswers500(t *testing.T) {
	api := buildExecutorTestAPI(t)
	grantInstalledSkillsFixture(t, api, "test-agent", "deep-research")
	writeSkillFolderFixture(t, api.homePath, "deep-research", "Deep Research")
	require.NoError(t, os.MkdirAll(filepath.Join(api.homePath, "system"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "system", "known-builtin-skills.json"),
		[]byte("{not json"), 0o600), "fixture: store an unparseable known-builtins record")

	w := getAgentToolsRaw(t, api, "test-agent")
	require.Equal(t, http.StatusInternalServerError, w.Code,
		"Q1 A: an unparseable known-builtins record fails the reader like the write path; got %d body: %s", w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "could not read the skill permissions",
		"the failure names what could not be read (the cause's words live in the server log, rest_client_errors.go)")
}
