// rest_mcp_removal_test.go: removing an MCP server takes the agents'
// assignments and permission keys for it with it, in the same save; a failed
// save removes nothing; a same-named server added afterwards starts without
// any assignment.

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

func readConfigDocument(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	return doc
}

func writeConfigDocument(t *testing.T, path string, doc map[string]any) {
	t.Helper()
	out, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, out, 0o600))
}

func removalPoliciesOf(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	sandbox, _ := doc["sandbox"].(map[string]any)
	policies, _ := sandbox["tool_policies"].(map[string]any)
	return policies
}

func serversOf(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	tools, _ := doc["tools"].(map[string]any)
	mcp, _ := tools["mcp"].(map[string]any)
	servers, _ := mcp["servers"].(map[string]any)
	return servers
}

func createRemovalAgent(t *testing.T, store *agentstore.Store, id string, servers []config.AgentMCPServerBinding, policies map[string]config.ToolPolicy) {
	t.Helper()
	cfg := &config.AgentConfig{Name: strings.ToUpper(id)}
	cfg.Tools = &config.AgentToolsCfg{
		Builtin: config.AgentBuiltinToolsCfg{Policies: policies},
		MCP:     config.AgentMCPToolsCfg{Servers: servers},
	}
	require.NoError(t, store.Create(id, cfg))
}

func recordOf(t *testing.T, store *agentstore.Store, id string) *config.AgentConfig {
	t.Helper()
	rec, err := store.Get(id)
	require.NoError(t, err)
	return rec
}

// TestDeleteMCPServer_RemovesAgentAssignmentsAndPolicies: removing a server
// strips its assignment and permission entries from the agents bound to it,
// leaves the agent bound to another server alone, and a server added again
// under the same name starts with no agent assigned.
func TestDeleteMCPServer_RemovesAgentAssignmentsAndPolicies(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	configPath := api.configPath()
	store := agentstore.New(api.homePath)

	addServer := func(name string) {
		cmd := "/nonexistent-mcp-removal-bin"
		transport := generated.McpServerCreateTransportStdio
		body, err := json.Marshal(generated.McpServerCreate{Name: name, Transport: transport, Command: &cmd})
		require.NoError(t, err)
		w := httptest.NewRecorder()
		serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", bytes.NewReader(body)))
		require.Equal(t, http.StatusCreated, w.Code, "POST %s: %s", name, w.Body.String())
	}

	addServer("mail")
	addServer("mail2")

	// An exact single-tool key for mail, as the Settings permission editor
	// writes one.
	doc := readConfigDocument(t, configPath)
	policies := removalPoliciesOf(t, doc)
	require.NotNil(t, policies, "adding a server must have seeded its global key")
	policies["mcp_mail_list"] = "deny"
	writeConfigDocument(t, configPath, doc)

	createRemovalAgent(t, store, "agent-a",
		[]config.AgentMCPServerBinding{{ID: "mail"}},
		map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk, "mcp_mail_list": config.ToolPolicyDeny})
	createRemovalAgent(t, store, "agent-b",
		[]config.AgentMCPServerBinding{{ID: "mail2"}},
		map[string]config.ToolPolicy{"mcp_mail2_*": config.ToolPolicyDeny})

	w := httptest.NewRecorder()
	serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodDelete, "/api/v1/mcp-servers/mail", nil))
	require.Equal(t, http.StatusOK, w.Code, "DELETE: %s", w.Body.String())

	doc = readConfigDocument(t, configPath)
	servers := serversOf(t, doc)
	require.NotContains(t, servers, "mail", "the server entry must be gone")
	require.Contains(t, servers, "mail2", "the other server must stay")
	policies = removalPoliciesOf(t, doc)
	require.NotContains(t, policies, "mcp_mail_*", "the removed server's wildcard key must be gone")
	require.NotContains(t, policies, "mcp_mail_list", "the removed server's single-tool key must be gone")
	require.Contains(t, policies, "mcp_mail2_*", "the other server's key must stay")

	agentA := recordOf(t, store, "agent-a")
	require.NotNil(t, agentA.Tools)
	require.Empty(t, agentA.Tools.MCP.Servers, "the assignment must be gone")
	require.Empty(t, agentA.Tools.Builtin.Policies, "the permission entries must be gone")
	agentB := recordOf(t, store, "agent-b")
	require.NotNil(t, agentB.Tools)
	require.Len(t, agentB.Tools.MCP.Servers, 1)
	require.Equal(t, "mail2", agentB.Tools.MCP.Servers[0].ID, "the other agent's assignment must stay")
	require.Equal(t, map[string]config.ToolPolicy{"mcp_mail2_*": config.ToolPolicyDeny}, agentB.Tools.Builtin.Policies)

	// A server added again under the same name starts with no agent assigned.
	addServer("mail")
	doc = readConfigDocument(t, configPath)
	require.Contains(t, serversOf(t, doc), "mail")
	agentA = recordOf(t, store, "agent-a")
	require.NotNil(t, agentA.Tools)
	require.Empty(t, agentA.Tools.MCP.Servers, "the re-added server must not inherit the old assignment")
	require.Empty(t, agentA.Tools.Builtin.Policies, "the re-added server must not inherit the old permission entries")

	t.Run("overlapping names", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		store := seedOverlappingServers(t, api, "google")
		w := httptest.NewRecorder()
		serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodDelete, "/api/v1/mcp-servers/google", nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.NotContains(t, serversOf(t, readConfigDocument(t, api.configPath())), "google")
		requireOverlappingVerdict(t, api, store, "google")
	})
}

// TestDeleteMCPServer_FailedSave_KeepsAssignmentsAndPolicies: when the config
// save fails, the server, the assignments and the permission entries are all
// still there.
func TestDeleteMCPServer_FailedSave_KeepsAssignmentsAndPolicies(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	configPath := api.configPath()
	store := agentstore.New(api.homePath)

	cmd := "/nonexistent-mcp-removal-bin"
	transport := generated.McpServerCreateTransportStdio
	body, err := json.Marshal(generated.McpServerCreate{Name: "mail", Transport: transport, Command: &cmd})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", bytes.NewReader(body)))
	require.Equal(t, http.StatusCreated, w.Code, "POST: %s", w.Body.String())

	createRemovalAgent(t, store, "agent-a",
		[]config.AgentMCPServerBinding{{ID: "mail"}},
		map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk})

	hook := cpWatch(t, configPath, filepath.Join(api.homePath, "credentials.json"))
	hook.FailNextConfigWrite(errors.New("injected write failure"), nil)

	w = httptest.NewRecorder()
	serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodDelete, "/api/v1/mcp-servers/mail", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code,
		"a failed save must not answer success: %s", w.Body.String())

	doc := readConfigDocument(t, configPath)
	require.Contains(t, serversOf(t, doc), "mail", "the server must survive the failed save")
	require.Contains(t, removalPoliciesOf(t, doc), "mcp_mail_*", "the global key must survive the failed save")
	agentA := recordOf(t, store, "agent-a")
	require.NotNil(t, agentA.Tools)
	require.Len(t, agentA.Tools.MCP.Servers, 1, "the assignment must survive the failed save")
	require.Equal(t, "mail", agentA.Tools.MCP.Servers[0].ID)
	require.Equal(t, map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk}, agentA.Tools.Builtin.Policies)
}

// TestDeleteMCPServer_MissingServerLeavesRecordsUntouched: removing a server
// that does not exist answers 404 and changes no agent record.
func TestDeleteMCPServer_MissingServerLeavesRecordsUntouched(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	store := agentstore.New(api.homePath)

	createRemovalAgent(t, store, "agent-a",
		[]config.AgentMCPServerBinding{{ID: "mail"}},
		map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk})

	w := httptest.NewRecorder()
	serveMCPServersWithSnapshot(api, w, httptest.NewRequest(http.MethodDelete, "/api/v1/mcp-servers/mail", nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	agentA := recordOf(t, store, "agent-a")
	require.NotNil(t, agentA.Tools)
	require.Len(t, agentA.Tools.MCP.Servers, 1, "a 404 must not strip assignments")
	require.Equal(t, map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk}, agentA.Tools.Builtin.Policies)
}
