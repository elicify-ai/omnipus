package omnpkg

import (
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/stretchr/testify/require"
)

// B8R-08b / CA148: the built-in fixture comes from the existing core catalog,
// never a test-owned roster. The reason strings here are internal, not wire oracles.
func TestB8AgentReplace_Matching(t *testing.T) {
	builtinID := string(coreagent.Mia().ID)
	require.True(t, coreagent.IsCoreAgent(builtinID), "positive control: real built-in ID")
	bundle := config.AgentConfig{ID: "source", Name: "writer", Type: config.AgentTypeCustom}
	base := config.AgentConfig{ID: "w1", Name: "  WRITER  ", Type: config.AgentTypeCustom}
	two := base
	two.ID = "w2"
	different := base
	different.Name = "Reader"
	external := base
	external.Subagents = &config.SubagentsConfig{Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI}}
	otherType := base
	otherType.Type = config.AgentTypeWorker
	builtin := base
	builtin.ID, builtin.Type = builtinID, ""
	require.Equal(t, config.AgentTypeCore, builtin.ResolveType(coreagent.IsCoreAgent), "existing resolver identifies the stored built-in")
	cases := []struct {
		name      string
		live      []config.AgentConfig
		ids       []string
		notTarget map[string]string
	}{
		{name: "nameKey_case_and_space_native_custom", live: []config.AgentConfig{base}, ids: []string{"w1"}},
		{name: "different_name", live: []config.AgentConfig{different}},
		{name: "two_same_kind_same_name", live: []config.AgentConfig{base, two}, ids: []string{"w1", "w2"}},
		{name: "executor_mismatch", live: []config.AgentConfig{external}, notTarget: map[string]string{"w1": "executor_mismatch"}},
		{name: "type_mismatch", live: []config.AgentConfig{otherType}, notTarget: map[string]string{"w1": "type_mismatch"}},
		{name: "builtin_same_name", live: []config.AgentConfig{builtin}, notTarget: map[string]string{builtinID: "built_in"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before, err := json.Marshal(tc.live)
			require.NoError(t, err)
			targets, notTarget := matchAgentTargets(bundle, tc.live)
			var ids []string
			for _, target := range targets {
				ids = append(ids, target.ID)
			}
			require.Equal(t, tc.ids, ids, "complete candidate list in live order; never first-only")
			require.Equal(t, tc.notTarget, notTarget, "complete internal exclusion list")
			after, err := json.Marshal(tc.live)
			require.NoError(t, err)
			require.Equal(t, before, after, "matching must not mutate live records")
		})
	}
}

// B8R-08c / S-03a,b. This tests the real pure delta. The store-level no-op
// test separately observes zero writer calls; a delta alone does not prove that.
func TestB8AgentMerge_AssignmentDelta(t *testing.T) {
	target := config.AgentConfig{ID: "w1", Skills: []string{"old", "shared"}, Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{Servers: []config.AgentMCPServerBinding{{ID: "retained"}, {ID: "shared"}}}}}
	cases := []struct {
		name                             string
		skills, mcp, wantSkills, wantMCP []string
	}{
		{name: "nothing_added", skills: []string{"old", "shared"}, mcp: []string{"retained", "shared"}},
		{name: "only_missing_names", skills: []string{"shared", "new"}, mcp: []string{"shared", "added"}, wantSkills: []string{"new"}, wantMCP: []string{"added"}},
		{name: "duplicates_not_rebound", skills: []string{"old", "old", "shared", "shared"}, mcp: []string{"retained", "retained", "shared", "shared"}},
		{name: "new_duplicates_added_once", skills: []string{"new", "new"}, mcp: []string{"added", "added"}, wantSkills: []string{"new"}, wantMCP: []string{"added"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bundle := config.AgentConfig{ID: "source", Skills: tc.skills, Tools: &config.AgentToolsCfg{}}
			for _, id := range tc.mcp {
				bundle.Tools.MCP.Servers = append(bundle.Tools.MCP.Servers, config.AgentMCPServerBinding{ID: id})
			}
			beforeTarget, err := json.Marshal(target)
			require.NoError(t, err)
			beforeBundle, err := json.Marshal(bundle)
			require.NoError(t, err)
			skills, mcp := mergeAgentAdds(target, bundle)
			if tc.wantSkills == nil {
				require.Empty(t, skills, "exact empty skill delta")
			} else {
				require.Equal(t, tc.wantSkills, skills)
			}
			if tc.wantMCP == nil {
				require.Empty(t, mcp, "exact empty MCP delta")
			} else {
				require.Equal(t, tc.wantMCP, mcp)
			}
			afterTarget, err := json.Marshal(target)
			require.NoError(t, err)
			afterBundle, err := json.Marshal(bundle)
			require.NoError(t, err)
			require.Equal(t, beforeTarget, afterTarget, "pure delta retains target")
			require.Equal(t, beforeBundle, afterBundle, "pure delta retains bundle")
		})
	}
}
