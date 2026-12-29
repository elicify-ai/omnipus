// mcp_remove_assignment_test.go: remove_mcp_server takes the agents'
// assignments and permission entries for the server with it, in the same
// save; a server that is not there changes nothing.

package systools_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/require"
)

func seedRemovalAgents(t *testing.T, home string) *agentstore.Store {
	t.Helper()
	store := agentstore.New(home)
	mk := func(id string, servers []config.AgentMCPServerBinding, policies map[string]config.ToolPolicy) {
		cfg := &config.AgentConfig{Name: id}
		cfg.Tools = &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: policies},
			MCP:     config.AgentMCPToolsCfg{Servers: servers},
		}
		require.NoError(t, store.Create(id, cfg))
	}
	mk("agent-a", []config.AgentMCPServerBinding{{ID: "mail"}},
		map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk})
	mk("agent-b", []config.AgentMCPServerBinding{{ID: "mail2"}},
		map[string]config.ToolPolicy{"mcp_mail2_*": config.ToolPolicyDeny})
	return store
}

func removalRecord(t *testing.T, store *agentstore.Store, id string) *config.AgentConfig {
	t.Helper()
	rec, err := store.Get(id)
	require.NoError(t, err)
	return rec
}

func onDiskDocument(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	return doc
}

// TestMCPRemoveTool_RemovesAgentAssignmentsAndPolicies: removing mail strips
// the mail assignment and mail's permission keys from the agent bound to it,
// while the agent bound to mail2 keeps everything.
func TestMCPRemoveTool_RemovesAgentAssignmentsAndPolicies(t *testing.T) {
	deps, cfg := newTestDepsWithCredStore(t)
	ctx := context.Background()
	add := systools.NewMCPAddTool(deps)
	remove := systools.NewMCPRemoveTool(deps)

	for _, name := range []string{"mail", "mail2"} {
		res := add.Execute(ctx, systools.WithCurrentRevisionForTest(add, map[string]any{
			"name":    name,
			"command": "npx",
		}))
		require.NotContains(t, res.ForLLM, "\"error\"", "add %s must succeed: %s", name, res.ForLLM)
	}

	store := seedRemovalAgents(t, deps.Home)

	res := remove.Execute(ctx, systools.WithCurrentRevisionForTest(remove, map[string]any{
		"name":    "mail",
		"confirm": true,
	}))
	require.NotContains(t, res.ForLLM, "\"error\"", "remove must succeed: %s", res.ForLLM)

	doc := onDiskDocument(t, deps.ConfigPath)
	toolsSection, _ := doc["tools"].(map[string]any)
	mcp, _ := toolsSection["mcp"].(map[string]any)
	servers, _ := mcp["servers"].(map[string]any)
	require.NotContains(t, servers, "mail", "the server entry must be gone")
	require.Contains(t, servers, "mail2", "the other server must stay")
	sandbox, _ := doc["sandbox"].(map[string]any)
	policies, _ := sandbox["tool_policies"].(map[string]any)
	require.NotContains(t, policies, "mcp_mail_*", "the removed server's global key must be gone")
	require.Contains(t, policies, "mcp_mail2_*", "the other server's global key must stay")
	require.NotContains(t, cfg.Tools.MCP.Servers, "mail", "the typed config must lose the server")

	agentA := removalRecord(t, store, "agent-a")
	require.NotNil(t, agentA.Tools)
	require.Empty(t, agentA.Tools.MCP.Servers, "the assignment must be gone")
	require.Empty(t, agentA.Tools.Builtin.Policies, "the permission entries must be gone")
	agentB := removalRecord(t, store, "agent-b")
	require.NotNil(t, agentB.Tools)
	require.Len(t, agentB.Tools.MCP.Servers, 1)
	require.Equal(t, "mail2", agentB.Tools.MCP.Servers[0].ID, "the other agent's assignment must stay")
	require.Equal(t, map[string]config.ToolPolicy{"mcp_mail2_*": config.ToolPolicyDeny}, agentB.Tools.Builtin.Policies)
}

// TestMCPRemoveTool_MissingServerLeavesRecordsUntouched: removing a server
// that does not exist answers NOT_FOUND and changes no agent record.
func TestMCPRemoveTool_MissingServerLeavesRecordsUntouched(t *testing.T) {
	deps, _ := newTestDepsWithCredStore(t)
	ctx := context.Background()
	remove := systools.NewMCPRemoveTool(deps)
	store := seedRemovalAgents(t, deps.Home)

	res := remove.Execute(ctx, systools.WithCurrentRevisionForTest(remove, map[string]any{
		"name":    "mail",
		"confirm": true,
	}))
	require.Contains(t, res.ForLLM, "MCP_SERVER_NOT_FOUND",
		"a missing server must be refused: %s", res.ForLLM)

	agentA := removalRecord(t, store, "agent-a")
	require.NotNil(t, agentA.Tools)
	require.Len(t, agentA.Tools.MCP.Servers, 1, "a refusal must not strip assignments")
	require.Equal(t, map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk}, agentA.Tools.Builtin.Policies)
}

// TestMCPRemoveTool_AgentsNotRefreshedIsReported: the removal is saved, but
// the running agents could not be refreshed; the result must say both.
func TestMCPRemoveTool_AgentsNotRefreshedIsReported(t *testing.T) {
	failure := errors.New("scripted refresh failure")
	for name, breakRefresh := range map[string]func(deps *systools.Deps){
		"config not taken in": func(deps *systools.Deps) {
			deps.MutateConfigContext = func(context.Context, func(*config.Config) error) error { return failure }
		},
		"agent not rebuilt": func(deps *systools.Deps) {
			deps.UpsertAgentFastFunc = func(string) error { return failure }
		},
		"reload not finished": func(deps *systools.Deps) {
			deps.ReloadFunc = func() error { return nil }
			deps.WaitForPendingReloadFunc = func() error { return failure }
		},
	} {
		t.Run(name, func(t *testing.T) {
			deps, _ := newTestDepsWithCredStore(t)
			ctx := context.Background()
			add := systools.NewMCPAddTool(deps)
			res := add.Execute(ctx, systools.WithCurrentRevisionForTest(add, map[string]any{"name": "mail", "command": "npx"}))
			require.False(t, res.IsError, res.ForLLM)
			store := seedRemovalAgents(t, deps.Home)
			deps.ReconcileMCP = func(context.Context) error { return nil }
			breakRefresh(deps)

			remove := systools.NewMCPRemoveTool(deps)
			res = remove.Execute(ctx, systools.WithCurrentRevisionForTest(remove, map[string]any{"name": "mail", "confirm": true}))
			require.False(t, res.IsError, "the removal is saved: %s", res.ForLLM)
			out := parseToolJSON(t, res.ForLLM)
			require.Equal(t, true, out["removed"])
			require.Contains(t, out["note"], "could not be refreshed")
			require.Contains(t, out["note"], failure.Error())
			require.Equal(t, "saved but not working", out["outcome"], res.ForLLM)
			require.Empty(t, removalRecord(t, store, "agent-a").Tools.MCP.Servers)
		})
	}
}
