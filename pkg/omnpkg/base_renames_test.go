package omnpkg_test

// BASE-T06 — the rename map (spec-base.md BASE-08, S7, scenarios
// BASE-S-15/16, dataset DBASE-4). Oracles: S7's exact behaviour (a skill in
// the map is replaced by its new slug, counts as installed, gives
// skill_renamed when changed; an MCP assignment in the map is kept with the
// new id and its tools list unchanged; other assignments are dropped with
// mcp_binding_dropped as today; empty maps give today's result exactly) and
// the landed rules the spec re-states (DBASE-4 rows).

import (
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// baseRecordWithSkillsAndServers returns a record whose skills and MCP
// servers the test names (BASE-S-15's given).
func baseRecordWithSkillsAndServers(skills []string, servers []map[string]any) map[string]any {
	rec := baseRecord(testSourceID)
	rec["skills"] = skills
	rec["tools"] = map[string]any{"mcp": map[string]any{"servers": servers}}
	return rec
}

func mustRecord(t *testing.T, plan *omnpkg.AgentPlan) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(plan.Record, &doc), "the mapped record decodes")
	return doc
}

func skillsOf(t *testing.T, doc map[string]any) []string {
	t.Helper()
	raw, ok := doc["skills"].([]any)
	require.True(t, ok, "the record keeps its skills list")
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		s, ok := v.(string)
		require.True(t, ok)
		out = append(out, s)
	}
	return out
}

func serversOf(t *testing.T, doc map[string]any) []map[string]any {
	t.Helper()
	tools, ok := doc["tools"].(map[string]any)
	require.True(t, ok, "the record keeps its tools")
	mcp, ok := tools["mcp"].(map[string]any)
	require.True(t, ok, "the record keeps tools.mcp")
	servers, ok := mcp["servers"].([]any)
	require.True(t, ok, "the record keeps tools.mcp.servers")
	out := make([]map[string]any, 0, len(servers))
	for _, v := range servers {
		out = append(out, mustMap(t, v, "server"))
	}
	return out
}

func TestBaseRenameMap(t *testing.T) {
	resetBaseKinds(t)

	t.Run("renamed_skill_and_server_stay_assigned", func(t *testing.T) {
		// BASE-S-15 exactly.
		rec, err := json.Marshal(baseRecordWithSkillsAndServers(
			[]string{"notes"},
			[]map[string]any{{"id": "github", "tools": []any{"a"}}},
		))
		require.NoError(t, err)
		target := newFakeTarget()
		plan, err := omnpkg.MapAgentForImport(rec, testSourceID, target, omnpkg.ImportRenames{
			Skills:     map[string]string{"notes": "notes-imported"},
			Connectors: map[string]string{"github": "github-imported"},
		})
		require.NoError(t, err)
		doc := mustRecord(t, plan)
		require.Equal(t, []string{"notes-imported"}, skillsOf(t, doc),
			"S-15: the skill is replaced by its new slug")
		require.NotEmpty(t, warningsOf(plan, "skill_renamed"), "S-15: skill_renamed is listed")
		renamed := warningsOf(plan, "skill_renamed")[0]
		require.Equal(t, []string{"notes", "notes-imported"}, renamed.Items,
			"S7: skill_renamed items are old, new")
		servers := serversOf(t, doc)
		require.Len(t, servers, 1, "S-15: the in-map assignment is kept")
		require.Equal(t, "github-imported", servers[0]["id"], "S-15: kept with the new id")
		require.Equal(t, []any{"a"}, servers[0]["tools"], "S-15: its tools list is unchanged")
		require.Empty(t, warningsOf(plan, "mcp_binding_dropped"),
			"S-15: no mcp_binding_dropped for an in-map server")
	})

	t.Run("skill_in_map_but_unchanged_gives_no_warning", func(t *testing.T) {
		rec, err := json.Marshal(baseRecordWithSkillsAndServers(
			[]string{"notes"}, []map[string]any{}))
		require.NoError(t, err)
		plan, err := omnpkg.MapAgentForImport(rec, testSourceID, newFakeTarget(),
			omnpkg.ImportRenames{Skills: map[string]string{"notes": "notes"}})
		require.NoError(t, err)
		require.Equal(t, []string{"notes"}, skillsOf(t, mustRecord(t, plan)),
			"S7: an unchanged skill keeps its slug")
		require.Empty(t, warningsOf(plan, "skill_renamed"),
			"S7: skill_renamed is given when changed, not when identical")
	})

	t.Run("skill_not_in_map_keeps_the_landed_rules", func(t *testing.T) {
		rec, err := json.Marshal(baseRecordWithSkillsAndServers(
			[]string{"writing", "vanisher"}, []map[string]any{}))
		require.NoError(t, err)
		target := newFakeTarget()
		target.installedSkills["writing"] = true // installed
		// "vanisher" is not installed
		plan, err := omnpkg.MapAgentForImport(rec, testSourceID, target, omnpkg.ImportRenames{})
		require.NoError(t, err)
		doc := mustRecord(t, plan)
		require.Contains(t, skillsOf(t, doc), "writing", "DBASE-4: an installed skill not in the map keeps the landed rule")
		require.NotContains(t, skillsOf(t, doc), "vanisher", "DBASE-4: an uninstalled skill not in the map keeps the landed rule")
		require.NotEmpty(t, warningsOf(plan, "skill_bound_local"), "the landed installed-skill warning stays")
		require.NotEmpty(t, warningsOf(plan, "skill_dropped"), "the landed dropped-skill warning stays")
		require.Empty(t, warningsOf(plan, "skill_renamed"), "nothing was renamed")
	})

	t.Run("server_not_in_map_is_dropped_with_the_landed_warning", func(t *testing.T) {
		rec, err := json.Marshal(baseRecordWithSkillsAndServers(
			[]string{}, []map[string]any{{"id": "gitlab", "tools": []any{"b"}}}))
		require.NoError(t, err)
		plan, err := omnpkg.MapAgentForImport(rec, testSourceID, newFakeTarget(), omnpkg.ImportRenames{
			Connectors: map[string]string{"github": "github-imported"}, // not gitlab
		})
		require.NoError(t, err)
		require.Empty(t, serversOf(t, mustRecord(t, plan)),
			"DBASE-4: a server not in the map is dropped as today")
		require.NotEmpty(t, warningsOf(plan, "mcp_binding_dropped"), "the landed dropped warning stays")
	})

	t.Run("server_in_map_without_tools_is_kept", func(t *testing.T) {
		rec, err := json.Marshal(baseRecordWithSkillsAndServers(
			[]string{}, []map[string]any{{"id": "github"}}))
		require.NoError(t, err)
		plan, err := omnpkg.MapAgentForImport(rec, testSourceID, newFakeTarget(), omnpkg.ImportRenames{
			Connectors: map[string]string{"github": "github-imported"},
		})
		require.NoError(t, err)
		servers := serversOf(t, mustRecord(t, plan))
		require.Len(t, servers, 1, "DBASE-4: kept with the new id")
		require.Equal(t, "github-imported", servers[0]["id"])
		require.Empty(t, warningsOf(plan, "mcp_binding_dropped"))
	})

	t.Run("map_keys_match_case_insensitively_for_skills", func(t *testing.T) {
		// DBASE-4: "Notes" in the record with map key "notes". S7: the map
		// key is the lower-case bundle slug, so a record whose skill is
		// stored capitalised is renamed by the lower-case key.
		rec, err := json.Marshal(baseRecordWithSkillsAndServers(
			[]string{"Notes"}, []map[string]any{}))
		require.NoError(t, err)
		plan, err := omnpkg.MapAgentForImport(rec, testSourceID, newFakeTarget(),
			omnpkg.ImportRenames{Skills: map[string]string{"notes": "notes-imported"}})
		require.NoError(t, err)
		require.Equal(t, []string{"notes-imported"}, skillsOf(t, mustRecord(t, plan)),
			"DBASE-4: the lower-case map key matches the record's skill")
		require.NotEmpty(t, warningsOf(plan, "skill_renamed"))
	})

	t.Run("empty_maps_give_the_landed_result_exactly", func(t *testing.T) {
		// BASE-S-16: empty maps change nothing — every landed rule applies
		// untouched on a landed-shaped fixture.
		rec, err := json.Marshal(baseRecordWithSkillsAndServers(
			[]string{"writing"}, []map[string]any{{"id": "github", "tools": []any{"a"}}}))
		require.NoError(t, err)
		target := newFakeTarget()
		target.installedSkills["writing"] = true
		plan, err := omnpkg.MapAgentForImport(rec, testSourceID, target, omnpkg.ImportRenames{})
		require.NoError(t, err)
		doc := mustRecord(t, plan)
		require.Equal(t, []string{"writing"}, skillsOf(t, doc), "the installed skill is kept")
		require.Empty(t, serversOf(t, doc), "the unmapped server is dropped")
		require.NotEmpty(t, warningsOf(plan, "skill_bound_local"))
		require.NotEmpty(t, warningsOf(plan, "mcp_binding_dropped"))
		require.Empty(t, warningsOf(plan, "skill_renamed"), "nothing renamed with empty maps")
	})
}
