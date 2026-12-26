package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// standInToolSource makes the gateway see a registered tool source with these
// ids and tools for the rest of the test.
func standInToolSource(t *testing.T, ids []string, list []tools.Tool) {
	t.Helper()
	setToolSourceView(t, true, ids, list)
}

// noToolSource makes the gateway see a build that registers no tool source.
func noToolSource(t *testing.T) {
	t.Helper()
	setToolSourceView(t, false, nil, nil)
}

func setToolSourceView(t *testing.T, registered bool, ids []string, list []tools.Tool) {
	t.Helper()
	oldReg, oldIDs, oldTools := toolSourceRegistered, toolSourceAssignableIDs, toolSourceTools
	toolSourceRegistered = func() bool { return registered }
	toolSourceAssignableIDs = func() []string { return ids }
	toolSourceTools = func() []tools.Tool { return list }
	t.Cleanup(func() { toolSourceRegistered, toolSourceAssignableIDs, toolSourceTools = oldReg, oldIDs, oldTools })
}

func TestAssignableServerIDs(t *testing.T) {
	cfg := &config.Config{}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"docs": {}}

	noToolSource(t)
	require.Equal(t, map[string]struct{}{"docs": {}}, assignableServerIDs(cfg.Tools.MCP.Servers),
		"with no tool source the set is exactly the configured MCP servers")

	standInToolSource(t, []string{"src_live", ""}, nil)
	require.Equal(t, map[string]struct{}{"docs": {}, "src_live": {}}, assignableServerIDs(cfg.Tools.MCP.Servers))
}

func TestMCPBindingIDAllowed(t *testing.T) {
	assignable := map[string]struct{}{"src_live": {}}
	existing := []config.AgentMCPServerBinding{{ID: "src_gone"}}
	standInToolSource(t, nil, nil)
	require.True(t, mcpBindingIDAllowed("src_live", assignable, nil))
	require.True(t, mcpBindingIDAllowed("src_gone", assignable, existing), "an existing binding survives")
	require.False(t, mcpBindingIDAllowed("src_new", assignable, existing))

	noToolSource(t)
	require.True(t, mcpBindingIDAllowed("src_live", assignable, nil))
	require.False(t, mcpBindingIDAllowed("src_gone", assignable, existing),
		"with no tool source a stale binding is refused as before")
}

// With no tool source registered, PUT /agents/{id}/tools behaves as before:
// a binding to a server that is no longer configured is refused with 422,
// even when the agent already holds it, and before persistPolicy's checks.
func TestUpdateAgentTools_NoToolSourceRefusesStaleBinding(t *testing.T) {
	const agentID = "01JXTESTAGENTSTARTTEST001"
	api := newTestRestAPIWithAgent(t)
	seedGlobalCeiling(t, api)
	api.agentLoop.GetConfig().Tools.MCP.Servers = map[string]config.MCPServerConfig{}
	noToolSource(t)
	store := agentstore.New(api.homePath)
	require.NoError(t, store.Create(agentID, &config.AgentConfig{
		ID: agentID, Name: "Test Agent", Type: config.AgentTypeCustom,
		Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{
			Servers: []config.AgentMCPServerBinding{{ID: "removed"}},
		}},
	}))
	// override_names names a tool the map does not override, which
	// persistPolicy refuses: the MCP refusal must come first, as before.
	policiesJSON, err := json.Marshal(fullBuiltinPolicyMap("allow"))
	require.NoError(t, err)
	body := `{"override_names":["not_a_tool"],"builtin":{"policies":` + string(policiesJSON) +
		`},"mcp":{"servers":[{"id":"removed"}]}}`
	r := revisionedAgentMutationRequest(t, api, "/api/v1/agents/"+agentID+"/tools", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = withReAuthAdmin(t, api, r)
	w := httptest.NewRecorder()
	api.updateAgentTools(w, r, agentID)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "body=%s", w.Body.String())
	require.Contains(t, w.Body.String(), `MCP server \"removed\" is not configured`)
}

// PUT /agents/{id}/tools accepts a tool source id, keeps an existing binding
// whose id is missing right now, and still refuses a new unknown id.
func TestUpdateAgentTools_ToolSourceIDsAndAbsentBindings(t *testing.T) {
	const agentID = "01JXTESTAGENTSTARTTEST001"
	api := newTestRestAPIWithAgent(t)
	seedGlobalCeiling(t, api)
	api.agentLoop.GetConfig().Tools.MCP.Servers = map[string]config.MCPServerConfig{"playwright": {}}
	standInToolSource(t, []string{"src_live"}, nil)

	store := agentstore.New(api.homePath)
	require.NoError(t, store.Create(agentID, &config.AgentConfig{
		ID: agentID, Name: "Test Agent", Type: config.AgentTypeCustom,
		Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{
			Servers: []config.AgentMCPServerBinding{{ID: "src_gone"}},
		}},
	}))
	put := func(servers string) *httptest.ResponseRecorder {
		t.Helper()
		policiesJSON, err := json.Marshal(fullBuiltinPolicyMap("allow"))
		require.NoError(t, err)
		body := `{"override_names":[],"builtin":{"policies":` + string(policiesJSON) +
			`},"mcp":{"servers":` + servers + `}}`
		r := revisionedAgentMutationRequest(t, api, "/api/v1/agents/"+agentID+"/tools", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r = withReAuthAdmin(t, api, r)
		w := httptest.NewRecorder()
		api.updateAgentTools(w, r, agentID)
		return w
	}

	w := put(`[{"id":"src_gone"},{"id":"src_live"},{"id":"playwright"}]`)
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	got, err := store.Get(agentID)
	require.NoError(t, err)
	ids := make([]string, 0, len(got.Tools.MCP.Servers))
	for _, b := range got.Tools.MCP.Servers {
		ids = append(ids, b.ID)
	}
	require.Equal(t, []string{"src_gone", "src_live", "playwright"}, ids)

	w = put(`[{"id":"src_new"}]`)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "body=%s", w.Body.String())
	require.Contains(t, w.Body.String(), `MCP server \"src_new\" is not configured`)
	got, err = store.Get(agentID)
	require.NoError(t, err)
	require.Len(t, got.Tools.MCP.Servers, 3, "a refused write must not change the bindings")
}

// The generic agent update applies the same rule to mcp_servers.
func TestUpdateMCPServers_ToolSourceIDsAndAbsentBindings(t *testing.T) {
	api := newTestRestAPIWithAgent(t)
	api.agentLoop.GetConfig().Tools.MCP.Servers = map[string]config.MCPServerConfig{}
	standInToolSource(t, []string{"src_live"}, nil)
	apply := func(body string, rec *config.AgentConfig) error {
		t.Helper()
		var req gen.AgentUpdateRequest
		require.NoError(t, json.Unmarshal([]byte(body), &req))
		rp := &restAPIUpdateAgentPersistAgent{ru: &restAPIUpdateAgent{a: api, req: req}}
		stored := append([]config.AgentMCPServerBinding(nil), rec.Tools.MCP.Servers...)
		return rp.updateMCPServers(rec, stored)
	}
	rec := &config.AgentConfig{Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{
		Servers: []config.AgentMCPServerBinding{{ID: "src_gone"}},
	}}}
	require.NoError(t, apply(`{"mcp_servers":[{"id":"src_gone"},{"id":"src_live"}]}`, rec))
	require.Len(t, rec.Tools.MCP.Servers, 2)
	err := apply(`{"mcp_servers":[{"id":"src_new"}]}`, rec)
	require.ErrorContains(t, err, `MCP server "src_new" is not configured`)

	// The baseline is what was stored before the request: a binding that the
	// same request put in through tools_cfg.mcp does not count as existing.
	var req gen.AgentUpdateRequest
	require.NoError(t, json.Unmarshal([]byte(`{"mcp_servers":[{"id":"src_new"}]}`), &req))
	rp := &restAPIUpdateAgentPersistAgent{ru: &restAPIUpdateAgent{a: api, req: req}}
	sameRequest := &config.AgentConfig{Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{
		Servers: []config.AgentMCPServerBinding{{ID: "src_new"}},
	}}}
	require.ErrorContains(t, rp.updateMCPServers(sameRequest, nil), `MCP server "src_new" is not configured`)

	noToolSource(t)
	rec = &config.AgentConfig{Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{
		Servers: []config.AgentMCPServerBinding{{ID: "src_gone"}},
	}}}
	require.ErrorContains(t, apply(`{"mcp_servers":[{"id":"src_gone"}]}`, rec),
		`MCP server "src_gone" is not configured`, "with no tool source a stale binding is refused as before")
}

// Agent create accepts a tool source id and refuses an unknown one.
func TestCreateAgent_ToolSourceIDs(t *testing.T) {
	api := buildExecutorTestAPI(t)
	api.agentLoop.GetConfig().Tools.MCP.Servers = map[string]config.MCPServerConfig{}
	standInToolSource(t, []string{"src_live"}, nil)
	create := func(id string) *httptest.ResponseRecorder {
		body := `{"name":"Bound","type":"Main","soul":"persona","mcp_servers":[{"id":"` + id + `","tools":[]}]}`
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		api.createAgent(w, r)
		return w
	}
	w := create("src_live")
	require.Equal(t, http.StatusCreated, w.Code, "body=%s", w.Body.String())
	w = create("src_new")
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "body=%s", w.Body.String())
}

// The system agent's inventory carries the source's ids and, for each, the
// source tools that name it as their server; a source tool cannot add live
// tools to a configured MCP server.
func TestAddToolSourceInventory(t *testing.T) {
	own := tools.NewMCPTool(nil, "src_live", &mcp.Tool{Name: "send"})
	foreign := tools.NewMCPTool(nil, "playwright", &mcp.Tool{Name: "navigate"})
	// The source wrongly lists the configured server's id too: it must not let
	// the source add tools to that server.
	standInToolSource(t, []string{"src_live", "playwright"}, []tools.Tool{own, foreign})
	inv := systools.AgentConfigInventory{
		ConfiguredMCP: map[string]struct{}{"playwright": {}},
		LiveMCPTools:  map[string]map[string]struct{}{},
	}
	addToolSourceInventory(&inv)
	require.Contains(t, inv.ConfiguredMCP, "src_live")
	for _, name := range systools.CollectLiveMCPNames(own) {
		require.Contains(t, inv.LiveMCPTools["src_live"], name)
	}
	require.NotContains(t, inv.LiveMCPTools, "playwright")

	require.True(t, inv.KeepUnverifiedBindings, "a registered source keeps unverified bindings")

	noToolSource(t)
	empty := systools.AgentConfigInventory{ConfiguredMCP: map[string]struct{}{}, LiveMCPTools: map[string]map[string]struct{}{}}
	addToolSourceInventory(&empty)
	require.Empty(t, empty.ConfiguredMCP, "no source, nothing added")
	require.False(t, empty.KeepUnverifiedBindings, "no source, stale bindings are refused as before")
}

// panicNameMCPTool is an MCP-shaped source tool whose Name panics.
type panicNameMCPTool struct{ *tools.MCPTool }

func (panicNameMCPTool) Name() string { panic("source tool: Name") }

// A source tool whose Name panics is left out of the inventory instead of
// breaking create_agent and update_agent; the source's other tools are listed.
func TestAddToolSourceInventory_SkipsAToolWhoseNamePanics(t *testing.T) {
	good := tools.NewMCPTool(nil, "src_live", &mcp.Tool{Name: "send"})
	bad := panicNameMCPTool{tools.NewMCPTool(nil, "src_live", &mcp.Tool{Name: "boom"})}
	standInToolSource(t, []string{"src_live"}, []tools.Tool{bad, good})
	inv := systools.AgentConfigInventory{ConfiguredMCP: map[string]struct{}{}, LiveMCPTools: map[string]map[string]struct{}{}}
	require.NotPanics(t, func() { addToolSourceInventory(&inv) })
	for _, name := range systools.CollectLiveMCPNames(good) {
		require.Contains(t, inv.LiveMCPTools["src_live"], name)
	}
}

// The system agent's inventory carries a registered source's ids and lets it
// keep unverified bindings; with no source it does neither.
func TestSysagentAgentConfigInventory_AddsToolSource(t *testing.T) {
	api := newTestRestAPIWithAgent(t)
	api.agentLoop.GetConfig().Tools.MCP.Servers = map[string]config.MCPServerConfig{"docs": {}}
	rc := &runContextWithOptions{agentLoop: api.agentLoop}

	noToolSource(t)
	inv := sysagentAgentConfigInventory(rc)
	require.False(t, inv.KeepUnverifiedBindings)
	require.Equal(t, map[string]struct{}{"docs": {}}, inv.ConfiguredMCP)

	standInToolSource(t, []string{"src_live"}, nil)
	inv = sysagentAgentConfigInventory(rc)
	require.True(t, inv.KeepUnverifiedBindings)
	require.Equal(t, map[string]struct{}{"docs": {}, "src_live": {}}, inv.ConfiguredMCP)
}

// The inventory logs a skipped source tool's panic type, never the panic's
// text, which is the source's data.
func TestAddToolSourceInventory_LogsThePanicTypeNotItsText(t *testing.T) {
	previous := logger.GetLevel()
	logger.SetLevel(logger.WARN)
	t.Cleanup(func() { logger.SetLevel(previous) })
	logPath := filepath.Join(t.TempDir(), "inventory.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	bad := panicNameMCPTool{tools.NewMCPTool(nil, "src_live", &mcp.Tool{Name: "boom"})}
	standInToolSource(t, []string{"src_live"}, []tools.Tool{bad})
	inv := systools.AgentConfigInventory{ConfiguredMCP: map[string]struct{}{}, LiveMCPTools: map[string]map[string]struct{}{}}
	addToolSourceInventory(&inv)
	logger.DisableFileLogging()

	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(raw), "skipped in the system agent's inventory")
	require.Contains(t, string(raw), "panic_type")
	require.NotContains(t, string(raw), "source tool: Name", "a panic's text must not be logged")
}
