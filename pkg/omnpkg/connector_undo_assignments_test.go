package omnpkg_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// TestConnectorUndoAssignments: undoing an added connector takes the agents'
// assignments with it; when the save fails both the connector and the
// assignment stay.
func TestConnectorUndoAssignments(t *testing.T) {
	setup := func(t *testing.T) (*credHost, *agentstore.Store, omnpkg.JournalItem) {
		t.Helper()
		h := newCredHost(t)
		items, err := planAndWrite(t, h, stdioRecord("github"))
		require.NoError(t, err)
		h.Config.Sandbox.ToolPolicies = map[string]string{"mcp_github_*": "ask", "mcp_github2_*": "ask"}
		// The fake Host keeps its config in memory; the stored file is what
		// tells the removal which servers exist.
		raw, err := json.Marshal(map[string]any{"tools": map[string]any{"mcp": map[string]any{"servers": map[string]any{"github": map[string]any{}}}}})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(h.Home(), "config.json"), raw, 0o600))
		store := agentstore.New(h.Home())
		require.NoError(t, store.Create("agent-a", &config.AgentConfig{Name: "A", Tools: &config.AgentToolsCfg{
			MCP: config.AgentMCPToolsCfg{Servers: []config.AgentMCPServerBinding{{ID: "github"}}},
		}}))
		return h, store, *items[0]
	}
	bindings := func(t *testing.T, store *agentstore.Store) int {
		t.Helper()
		rec, err := store.Get("agent-a")
		require.NoError(t, err)
		return len(rec.Tools.MCP.Servers)
	}

	t.Run("saved", func(t *testing.T) {
		h, store, item := setup(t)
		require.NoError(t, connectorKindUnderTest(t).Undo(context.Background(), h, item))
		require.NotContains(t, h.Config.Tools.MCP.Servers, "github")
		require.Equal(t, map[string]string{"mcp_github2_*": "ask"}, h.Config.Sandbox.ToolPolicies)
		require.Zero(t, bindings(t, store))
	})
	t.Run("not saved", func(t *testing.T) {
		h, store, item := setup(t)
		h.ConfigPersistence = omnpkg.PersistenceNone
		require.Error(t, connectorKindUnderTest(t).Undo(context.Background(), h, item))
		require.Equal(t, 1, bindings(t, store))
	})
	for _, saved := range []bool{true, false} {
		t.Run(fmt.Sprintf("overlapping names, saved %v", saved), func(t *testing.T) {
			h, _, item := setup(t)
			raw := []byte(`{"tools":{"mcp":{"servers":{"github":{},"github_search":{}}}}}`)
			require.NoError(t, os.WriteFile(filepath.Join(h.Home(), "config.json"), raw, 0o600))
			h.Config.Tools.MCP.Servers["github_search"] = config.MCPServerConfig{}
			h.Config.Sandbox.ToolPolicies = map[string]string{"mcp_github_*": "ask"}
			store := agentstore.New(h.Home())
			require.NoError(t, store.Create("agent-b", &config.AgentConfig{Name: "B", Tools: &config.AgentToolsCfg{
				Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"mcp_github_*": config.ToolPolicyDeny}},
			}}))
			key := "mcp_github_search_*"
			if !saved {
				h.ConfigPersistence = omnpkg.PersistenceNone
				key = "mcp_github_*"
			}
			err := connectorKindUnderTest(t).Undo(context.Background(), h, item)
			rec, getErr := store.Get("agent-b")
			require.NoError(t, getErr)
			require.Equal(t, map[string]config.ToolPolicy{key: config.ToolPolicyDeny}, rec.Tools.Builtin.Policies)
			if !saved {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, map[string]string{key: "ask"}, h.Config.Sandbox.ToolPolicies)
		})
	}
}
