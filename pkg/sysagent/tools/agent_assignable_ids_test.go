package systools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

// set_agent_permissions keeps a binding the agent already has even when its
// id is not in the inventory right now (an id the source cannot reach), and
// still refuses a new id that is not in it.
func TestSetAgentPermissions_KeepsExistingBindingToAnAbsentID(t *testing.T) {
	deps, _ := newTestDeps(t)
	withSource := testInventory(nil, map[string][]string{"src_live": {"send"}})()
	withSource.KeepUnverifiedBindings = true
	deps.AgentConfigInventory = func() systools.AgentConfigInventory { return withSource }
	store := agentstore.New(deps.Home)
	if err := store.Create("writer", &config.AgentConfig{ID: "writer", Name: "Writer",
		Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{
			Servers: []config.AgentMCPServerBinding{{ID: "src_gone", Tools: []string{"read"}, ToolsSpecified: true}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	tool := systools.NewAgentPermissionsTool(deps)

	result := tool.Execute(context.Background(), map[string]any{
		"id":       "writer",
		"revision": currentAgentRevision(t, deps, "writer"),
		"mcp_servers": []any{
			map[string]any{"id": "src_gone", "tools": []any{"read"}},
			map[string]any{"id": "src_live", "tools": []any{"send"}},
		},
	})
	if result.IsError {
		t.Fatalf("expected success, got error: %s", result.ForLLM)
	}
	ag, err := store.Get("writer")
	if err != nil {
		t.Fatal(err)
	}
	if ag.Tools == nil || len(ag.Tools.MCP.Servers) != 2 || ag.Tools.MCP.Servers[0].ID != "src_gone" {
		t.Fatalf("MCP servers=%v, want src_gone kept and src_live added", ag.Tools)
	}

	result = tool.Execute(context.Background(), map[string]any{
		"id":          "writer",
		"revision":    currentAgentRevision(t, deps, "writer"),
		"mcp_servers": []any{map[string]any{"id": "src_new"}},
	})
	if !result.IsError {
		t.Fatalf("expected an error for a new unknown id, got success: %s", result.ForLLM)
	}
	if _, msg := toolErrorCode(t, result.ForLLM); !strings.Contains(msg, "src_new") {
		t.Errorf("message=%q, want it to name the unknown id", msg)
	}
}

// Without a tool source (the inventory does not keep unverified bindings), a
// binding the agent already holds to an unconfigured id is refused as before.
func TestSetAgentPermissions_NoToolSourceRefusesStaleBinding(t *testing.T) {
	deps, _ := newTestDeps(t)
	deps.AgentConfigInventory = testInventory(nil, map[string][]string{"mail": {"inbox_read"}})
	store := agentstore.New(deps.Home)
	if err := store.Create("writer", &config.AgentConfig{ID: "writer", Name: "Writer",
		Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{
			Servers: []config.AgentMCPServerBinding{{ID: "removed"}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	result := systools.NewAgentPermissionsTool(deps).Execute(context.Background(), map[string]any{
		"id":          "writer",
		"revision":    currentAgentRevision(t, deps, "writer"),
		"mcp_servers": []any{map[string]any{"id": "removed"}},
	})
	if !result.IsError {
		t.Fatalf("expected the stale binding to be refused, got success: %s", result.ForLLM)
	}
	if _, msg := toolErrorCode(t, result.ForLLM); !strings.Contains(msg, "removed") {
		t.Errorf("message=%q, want it to name the unconfigured server", msg)
	}
}
