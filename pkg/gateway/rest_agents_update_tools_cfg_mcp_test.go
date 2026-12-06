package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// tools_cfg.mcp with "tools": [] binds none of the server's tools, and a
// binding with no tool list binds all of them. Saved and read back, each must
// keep its meaning: the empty list must not read back as all tools, and the
// absent list must not read back as none.
func TestUpdateAgent_ToolsCfgMCPEmptyToolListSurvivesSave(t *testing.T) {
	const agentID = "01JXTESTAGENTSTARTTEST001"
	api := newTestRestAPIWithAgent(t)
	seedGlobalCeiling(t, api)
	api.agentLoop.GetConfig().Tools.MCP.Servers = map[string]config.MCPServerConfig{"docs": {}}
	store := agentstore.New(api.homePath)
	require.NoError(t, store.Create(agentID, &config.AgentConfig{
		ID: agentID, Name: "Test Agent", Type: config.AgentTypeCustom,
	}))

	// savedBinding sends one tools_cfg.mcp binding and returns it as saved,
	// through a JSON round trip.
	savedBinding := func(binding string) config.AgentMCPServerBinding {
		t.Helper()
		body := `{"tools_cfg":{"mcp":{"servers":[` + binding + `]}}}`
		r := revisionedAgentMutationRequest(t, api, "/api/v1/agents/"+agentID, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.updateAgent(w, r, agentID)
		require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
		got, err := store.Get(agentID)
		require.NoError(t, err)
		require.Len(t, got.Tools.MCP.Servers, 1)
		raw, err := json.Marshal(got.Tools.MCP.Servers[0])
		require.NoError(t, err)
		var back config.AgentMCPServerBinding
		require.NoError(t, json.Unmarshal(raw, &back))
		return back
	}

	none := savedBinding(`{"id":"docs","tools":[]}`)
	require.True(t, none.ToolsSpecified, "an empty tool list must survive a save as none, not read back as all tools")
	require.NotNil(t, none.Tools)
	require.Empty(t, none.Tools)

	all := savedBinding(`{"id":"docs"}`)
	require.False(t, all.ToolsSpecified, "a binding with no tool list must survive a save as all tools, not read back as none")
	require.Nil(t, all.Tools)
}
