package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The CA's MCP write-gate spec (2026-12-05, CA key) requires all four
// write branches to return 503 under dev_mode_bypass, without mutation; GET
// remains available. The private test-author brief adds the stdio-body row.
// Calls enter the real dispatcher with the config snapshot that the outer
// authentication chain supplies. They do NOT pre-wrap it in the missing gate.
const (
	mcpBypassGateRoot     = "/api/v1/mcp-servers"
	mcpBypassGateExisting = "existing"
	mcpBypassGateTool     = "mcp_existing_echo"
	// Unreachable loopback, as in the existing MCP CRUD tests: no external
	// service or paid model is used, even while the gate is unfixed.
	mcpBypassGateURL = "https://127.0.0.1:1/mcp"
)

func newMCPBypassGateAPI(t *testing.T, bypass bool) *restAPI {
	t.Helper()
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	home := t.TempDir()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080, DevModeBypass: bypass},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: home, DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096,
		}},
	}
	coverFixedSkillRow(cfg)
	// Keep the initial server disabled so fixture construction cannot execute
	// anything. The test endpoint still probes disabled servers explicitly.
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		mcpBypassGateExisting: {
			Enabled: false, Type: "stdio", Command: filepath.Join(home, "mcp-executable-not-installed"),
			Args: []string{"original"},
		},
	}
	encoded, err := json.Marshal(cfg)
	require.NoError(t, err, "fixture config must encode")
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), encoded, 0o600))

	api := &restAPI{
		agentLoop:       mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{}),
		homePath:        home,
		mcpRegistry:     tools.NewMCPRegistry(),
		builtinRegistry: tools.NewBuiltinRegistry(),
	}
	// A nonempty registry ensures an accidental eviction is observable. This
	// is the existing synthetic MCP-tool fixture, not a mocked REST handler,
	// config writer, reconciliation function or authorization middleware.
	collisions := api.mcpRegistry.RegisterServerTools(mcpBypassGateExisting,
		[]tools.Tool{&registryMCPTestTool{name: mcpBypassGateTool}}, api.builtinRegistry)
	require.Empty(t, collisions, "fixture MCP registration must have no collisions")
	require.Len(t, api.mcpRegistry.Describe(), 1, "registry observation must start nonempty")
	api.agentLoop.SetCentralMCPRegistries(api.mcpRegistry, api.builtinRegistry)
	return api
}

func mcpBypassGateHTTPCreate() gen.McpServerCreate {
	endpoint := mcpBypassGateURL
	return gen.McpServerCreate{
		Name: "added-http", Transport: gen.McpServerCreateTransportHttp, Url: &endpoint,
	}
}

func mcpBypassGatePatch() gen.McpServerUpdate {
	args := []string{"replacement"}
	return gen.McpServerUpdate{Args: &args}
}

func mcpBypassGateCall(t *testing.T, api *restAPI, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var encoded []byte
	if body != nil {
		var err error
		encoded, err = json.Marshal(body)
		require.NoError(t, err, "request must encode")
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(encoded))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, api.agentLoop.GetConfig()))
	w := httptest.NewRecorder()
	api.HandleMCPServers(w, r)
	return w
}

// not-wire-format: private observation of disk, live config and registry.
// Encoding the live config BEFORE the call avoids aliasing its mutable maps.
type mcpBypassGateSnapshot struct {
	disk     []byte
	live     []byte
	registry []tools.MCPEntry
}

func mcpBypassGateTakeSnapshot(t *testing.T, api *restAPI) mcpBypassGateSnapshot {
	t.Helper()
	disk, err := os.ReadFile(filepath.Join(api.homePath, "config.json"))
	require.NoError(t, err, "must observe persisted config")
	live, err := json.Marshal(api.agentLoop.GetConfig())
	require.NoError(t, err, "must snapshot live config without map aliasing")
	return mcpBypassGateSnapshot{disk: disk, live: live, registry: api.mcpRegistry.Describe()}
}

func mcpBypassGateAssertUnchanged(t *testing.T, api *restAPI, before mcpBypassGateSnapshot) {
	t.Helper()
	after := mcpBypassGateTakeSnapshot(t, api)
	assert.Equal(t, before.disk, after.disk, "bypass-blocked request must leave config.json byte-identical")
	assert.Equal(t, before.live, after.live, "bypass-blocked request must leave the entire live config unchanged")
	assert.Equal(t, before.registry, after.registry, "bypass-blocked request must neither add nor evict MCP registry entries")
}

func mcpBypassGateAssertRejected(t *testing.T, api *restAPI, method, path string, body any) {
	t.Helper()
	before := mcpBypassGateTakeSnapshot(t, api)
	w := mcpBypassGateCall(t, api, method, path, body)
	// Nonfatal so RED also checks every no-mutation assertion, rather than
	// stopping at the first missing 503.
	assert.Equal(t, http.StatusServiceUnavailable, w.Code,
		"bypass-on %s %s must return 503 before dispatch; body=%s", method, path, w.Body.String())
	mcpBypassGateAssertUnchanged(t, api, before)
}

func mcpBypassGateStoredServers(t *testing.T, api *restAPI) map[string]config.MCPServerConfig {
	t.Helper()
	encoded, err := os.ReadFile(filepath.Join(api.homePath, "config.json"))
	require.NoError(t, err, "must read persisted MCP servers")
	var cfg config.Config
	require.NoError(t, json.Unmarshal(encoded, &cfg), "persisted config must decode")
	return cfg.Tools.MCP.Servers
}

func TestMCPBypassGate_PostAddBypassOnReturns503WithoutSideEffects(t *testing.T) {
	api := newMCPBypassGateAPI(t, true)
	mcpBypassGateAssertRejected(t, api, http.MethodPost, mcpBypassGateRoot, mcpBypassGateHTTPCreate())
}

func TestMCPBypassGate_PatchBypassOnReturns503WithoutSideEffects(t *testing.T) {
	api := newMCPBypassGateAPI(t, true)
	mcpBypassGateAssertRejected(t, api, http.MethodPatch,
		mcpBypassGateRoot+"/"+mcpBypassGateExisting, mcpBypassGatePatch())
}

func TestMCPBypassGate_DeleteBypassOnReturns503WithoutSideEffects(t *testing.T) {
	api := newMCPBypassGateAPI(t, true)
	mcpBypassGateAssertRejected(t, api, http.MethodDelete, mcpBypassGateRoot+"/"+mcpBypassGateExisting, nil)
}

func TestMCPBypassGate_PostTestBypassOnReturns503WithoutSideEffects(t *testing.T) {
	api := newMCPBypassGateAPI(t, true)
	mcpBypassGateAssertRejected(t, api, http.MethodPost,
		mcpBypassGateRoot+"/"+mcpBypassGateExisting+"/test", nil)
}

// Characterization test: the brief explicitly asks for the existing bypass-off
// status, read from addMCPServer's jsonCreated call before any test execution.
func TestMCPBypassGate_PostAddBypassOffPreserves201(t *testing.T) {
	api := newMCPBypassGateAPI(t, false)
	want := api.agentLoop.MCPServersSnapshot()
	want["added-http"] = config.MCPServerConfig{Enabled: true, Type: "http", URL: mcpBypassGateURL}
	w := mcpBypassGateCall(t, api, http.MethodPost, mcpBypassGateRoot, mcpBypassGateHTTPCreate())
	require.Equal(t, http.StatusCreated, w.Code, "bypass-off add retains 201; body=%s", w.Body.String())
	assert.Equal(t, want, mcpBypassGateStoredServers(t, api), "add must persist exactly the requested server")
	assert.Equal(t, want, api.agentLoop.MCPServersSnapshot(), "add must also update the live server configuration")
	var response gen.McpServer
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, "added-http", response.Id, "created response identifies the submitted server")
	assert.Equal(t, gen.McpServerTransportHttp, response.Transport)
}

// Characterization test: patchMCPServer ends with jsonOK, not a new auth refusal.
func TestMCPBypassGate_PatchBypassOffPreserves200(t *testing.T) {
	api := newMCPBypassGateAPI(t, false)
	want := api.agentLoop.MCPServersSnapshot()
	entry := want[mcpBypassGateExisting]
	entry.Args = []string{"replacement"}
	want[mcpBypassGateExisting] = entry
	w := mcpBypassGateCall(t, api, http.MethodPatch,
		mcpBypassGateRoot+"/"+mcpBypassGateExisting, mcpBypassGatePatch())
	require.Equal(t, http.StatusOK, w.Code, "bypass-off patch retains 200; body=%s", w.Body.String())
	assert.Equal(t, want, mcpBypassGateStoredServers(t, api), "patch must persist the change and preserve omitted fields")
	assert.Equal(t, want, api.agentLoop.MCPServersSnapshot(), "patch must update live arguments too")
	var response gen.McpServer
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.NotNil(t, response.Args, "patch response must include changed arguments")
	assert.Equal(t, []string{"replacement"}, *response.Args)
}

// Characterization test: deleteMCPServer answers jsonOK with the removed id.
func TestMCPBypassGate_DeleteBypassOffPreserves200(t *testing.T) {
	api := newMCPBypassGateAPI(t, false)
	w := mcpBypassGateCall(t, api, http.MethodDelete, mcpBypassGateRoot+"/"+mcpBypassGateExisting, nil)
	require.Equal(t, http.StatusOK, w.Code, "bypass-off delete retains 200; body=%s", w.Body.String())
	want := map[string]config.MCPServerConfig{}
	assert.Equal(t, want, mcpBypassGateStoredServers(t, api), "delete must remove the persisted server")
	assert.Equal(t, want, api.agentLoop.MCPServersSnapshot(), "delete must remove the live configured server")
	var response map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, map[string]string{"status": "removed", "id": mcpBypassGateExisting}, response)
}

// Characterization test: the existing failed-connect branch intentionally uses
// HTTP 200 with success=false and this fixed diagnostic, not a validation 4xx.
func TestMCPBypassGate_PostTestBypassOffPreserves200(t *testing.T) {
	api := newMCPBypassGateAPI(t, false)
	before := mcpBypassGateTakeSnapshot(t, api)
	w := mcpBypassGateCall(t, api, http.MethodPost,
		mcpBypassGateRoot+"/"+mcpBypassGateExisting+"/test", nil)
	require.Equal(t, http.StatusOK, w.Code, "bypass-off test retains 200; body=%s", w.Body.String())
	var response gen.McpServerTestResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, gen.McpServerTestResponse{
		Success: false,
		Message: "connection failed: the server did not start or did not answer. Check its command, arguments and environment; details are in the server log.",
	}, response, "failed connection must retain the exact existing response")
	mcpBypassGateAssertUnchanged(t, api, before)
}

func TestMCPBypassGate_GetListBypassOnReturns200(t *testing.T) {
	api := newMCPBypassGateAPI(t, true)
	before := mcpBypassGateTakeSnapshot(t, api)
	w := mcpBypassGateCall(t, api, http.MethodGet, mcpBypassGateRoot, nil)
	require.Equal(t, http.StatusOK, w.Code, "the write gate must not block GET; body=%s", w.Body.String())
	var response []gen.McpServer
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	command := filepath.Join(api.homePath, "mcp-executable-not-installed")
	args, names, enabled := []string{"original"}, []string{mcpBypassGateTool}, false
	assert.Equal(t, []gen.McpServer{{
		Id: mcpBypassGateExisting, Name: mcpBypassGateExisting,
		Transport: gen.McpServerTransportStdio, Status: gen.McpServerStatusDisconnected,
		Command: &command, Args: &args, Enabled: &enabled, ToolCount: 1, Tools: &names,
	}}, response, "bypass-on GET must return the complete unchanged seeded list")
	mcpBypassGateAssertUnchanged(t, api, before)
}

// OPEN (brief requirement 4): no injectable MCP-connect/process-start observer
// exists on this dispatcher or the concrete managers it constructs. This test
// proves the required 503 and unchanged config/registry for a stdio command
// body, NOT that no process-start attempt occurred. The executable path is
// deliberately absent, so the unfixed RED run cannot launch an arbitrary child.
// Do not infer direct process-start coverage from this row or add product hooks.
func TestMCPBypassGate_StdioBodyBypassOnReturns503WithoutConfigOrRegistryChanges(t *testing.T) {
	api := newMCPBypassGateAPI(t, true)
	command := filepath.Join(api.homePath, "mcp-executable-not-installed")
	body := gen.McpServerCreate{
		Name: "added-stdio", Transport: gen.McpServerCreateTransportStdio, Command: &command,
	}
	mcpBypassGateAssertRejected(t, api, http.MethodPost, mcpBypassGateRoot, body)
}
