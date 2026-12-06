package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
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

// CA condition (a), 2026-12-06 07:31Z: the gate tests above call the
// dispatcher (HandleMCPServers / HandleConfig) directly. This test goes
// through the PRODUCTION route registration instead: setupAndStartServices
// (gateway_boot.go) registers /api/v1/mcp-servers (rest.go
// registerAdditionalEndpoints, under withAuth) and /api/v1/config
// (buildRESTAPI, under withAuth and the config rate limiter), wraps the mux in
// the CSRF and config-snapshot middleware and serves it on a real listener.
// Every request below is a real HTTP request to that listener (wu15Boot, the
// existing real-boot harness). Nothing is called directly, and nothing in the
// chain is doubled.
//
// Two callers per write: "bearer" (a valid account token) and "no_auth" (no
// Authorization header at all: dev_mode_bypass lets that request through
// withAuth as the synthetic bypass user, carrying only the CSRF double-submit
// pair a browser would hold). Both must meet the bypass gate's fixed 503, and
// config.json, the live config and the MCP registry must stay unchanged.
//
// The account token is wu15FixtureToken because the wu15Boot SETUP control
// authenticates with it (a deliberately public fixture, never a real token).
const mcpRouteGateToken = wu15FixtureToken

func newMCPRouteGateGateway(t *testing.T) *wu15RoomHarness {
	t.Helper()
	return newMCPRouteGateGatewayWithBypass(t, true)
}

func newMCPRouteGateGatewayWithBypass(t *testing.T, bypass bool) *wu15RoomHarness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	// Deliberately public fixture credential in a disposable home, never a real token.
	hash, err := bcrypt.GenerateFromPassword([]byte(mcpRouteGateToken), bcrypt.MinCost)
	require.NoError(t, err)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			Host: "127.0.0.1", DevModeBypass: bypass,
			Users: []config.UserConfig{{Username: "route-gate-tester", Tokens: []config.TokenEntry{{Hash: config.BcryptHash(hash)}}}},
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "wu15-unpriced"}, MaxTokens: 4096},
			List: []config.AgentConfig{
				{ID: "mia", Name: "Mia", Type: config.AgentTypeCustom},
				{ID: "omnipus", Name: "Omnipus", Type: config.AgentTypeCore},
			},
		},
	}
	cfg.Performance.MaxParallelAgents = 8
	// Disabled, and its executable does not exist: no fixture step can start a process.
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		mcpBypassGateExisting: {
			Enabled: false, Type: "stdio", Command: filepath.Join(home, "mcp-executable-not-installed"),
			Args: []string{"original"},
		},
	}
	require.NoError(t, os.MkdirAll(cfg.Agents.Defaults.Home, 0o700))
	seedBindingWorkspace(t, home, wu15Workspace, "mia")
	// wu15Boot's SETUP control (GET /api/v1/workspaces/sales with the
	// bearer token, want 200) proves transport and authentication work.
	return wu15Boot(t, home, cfg)
}

// mcpRouteGateRequest sends one real HTTP request. auth "bearer" sends the
// account token; auth "no_auth" sends no Authorization header, only the CSRF
// cookie and matching header.
func mcpRouteGateRequest(t *testing.T, h *wu15RoomHarness, auth, csrf, method, path string, body any) (int, []byte) {
	t.Helper()
	var encoded []byte
	if body != nil {
		var err error
		encoded, err = json.Marshal(body)
		require.NoError(t, err, "request must encode")
	}
	req, err := http.NewRequestWithContext(context.Background(), method, h.baseURL+path, bytes.NewReader(encoded))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	switch auth {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+mcpRouteGateToken)
	case "no_auth":
		require.NotEmpty(t, csrf, "SETUP: the no_auth caller needs the CSRF pair")
		req.AddCookie(&http.Cookie{Name: middleware.CSRFCookieNameHTTP, Value: csrf})
		req.Header.Set(middleware.CSRFHeaderName, csrf)
	default:
		t.Fatalf("SETUP: unknown caller %q", auth)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	require.NoError(t, err, "real HTTP request %s %s", method, path)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, data
}

func TestMCPBypassGate_RealRouteRegistrationRefusesWritesAndMCPConfigPatch(t *testing.T) {
	h := newMCPRouteGateGateway(t)
	require.True(t, h.api.agentLoop.GetConfig().Gateway.DevModeBypass, "SETUP: the booted gateway runs with dev_mode_bypass on")

	// Positive control through the same route, and the source of the CSRF
	// cookie: an unauthenticated GET is admitted under bypass (so the write
	// refusals below are the gate, not a missing route or a 401) and a safe
	// request without a CSRF cookie is issued one.
	listReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, h.baseURL+mcpBypassGateRoot, nil)
	require.NoError(t, err)
	listResp, err := (&http.Client{Timeout: 30 * time.Second}).Do(listReq)
	require.NoError(t, err)
	listBody, err := io.ReadAll(listResp.Body)
	require.NoError(t, err)
	require.NoError(t, listResp.Body.Close())
	require.Equal(t, http.StatusOK, listResp.StatusCode, "control: unauthenticated GET under bypass reaches the list: %s", listBody)
	var listed []gen.McpServer
	require.NoError(t, json.Unmarshal(listBody, &listed))
	require.Len(t, listed, 1, "control: the real route serves the seeded server")
	require.Equal(t, mcpBypassGateExisting, listed[0].Id)
	csrf := ""
	for _, c := range listResp.Cookies() {
		if c.Name == middleware.CSRFCookieNameHTTP || c.Name == middleware.CSRFCookieName {
			csrf = c.Value
		}
	}
	require.NotEmpty(t, csrf, "SETUP: the safe GET must issue a CSRF cookie")

	stdioCommand := filepath.Join(h.home, "mcp-executable-not-installed")
	writes := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"post_add", http.MethodPost, mcpBypassGateRoot, mcpBypassGateHTTPCreate()},
		{"post_add_stdio", http.MethodPost, mcpBypassGateRoot, gen.McpServerCreate{
			Name: "added-stdio", Transport: gen.McpServerCreateTransportStdio, Command: &stdioCommand,
		}},
		{"patch", http.MethodPatch, mcpBypassGateRoot + "/" + mcpBypassGateExisting, mcpBypassGatePatch()},
		{"delete", http.MethodDelete, mcpBypassGateRoot + "/" + mcpBypassGateExisting, nil},
		{"post_test", http.MethodPost, mcpBypassGateRoot + "/" + mcpBypassGateExisting + "/test", nil},
		// PUT is the only config write verb (HandleConfig); the body touches tools.mcp.
		{"put_config_tools_mcp", http.MethodPut, "/api/v1/config", configMCPBypassGateBody(map[string]any{
			"servers": map[string]any{"route-probe": map[string]any{
				"enabled": true, "type": "stdio", "command": stdioCommand, "args": []string{"--route-probe"},
			}},
		})},
	}
	for _, auth := range []string{"bearer", "no_auth"} {
		for _, wr := range writes {
			t.Run(auth+"/"+wr.name, func(t *testing.T) {
				before := mcpBypassGateTakeSnapshot(t, h.api)
				status, body := mcpRouteGateRequest(t, h, auth, csrf, wr.method, wr.path, wr.body)
				t.Logf("ROUTE_GATE %s %s %s status=%d", auth, wr.method, wr.path, status)
				assert.Equal(t, http.StatusServiceUnavailable, status,
					"bypass-on %s %s through the real route must be refused with 503; body=%s", wr.method, wr.path, body)
				assert.JSONEq(t, configMCPBypassGateRefusal, string(body),
					"the refusal must be the bypass gate's fixed error")
				mcpBypassGateAssertUnchanged(t, h.api, before)
			})
		}
	}

	// PATCH is not a config verb: the real route answers 405 and writes nothing.
	t.Run("patch_config_is_not_a_write_verb", func(t *testing.T) {
		before := mcpBypassGateTakeSnapshot(t, h.api)
		status, body := mcpRouteGateRequest(t, h, "bearer", csrf, http.MethodPatch, "/api/v1/config",
			configMCPBypassGateBody(map[string]any{"servers": map[string]any{}}))
		assert.Equal(t, http.StatusMethodNotAllowed, status, "body=%s", body)
		mcpBypassGateAssertUnchanged(t, h.api, before)
	})

	// Control, last because it writes: under the same bypass, a config PUT
	// that does not touch tools.mcp passes the same route, so the 503 above
	// is specific to tools.mcp and not a blanket refusal of PUT /config.
	t.Run("control_put_config_without_mcp_is_written", func(t *testing.T) {
		status, body := mcpRouteGateRequest(t, h, "bearer", csrf, http.MethodPut, "/api/v1/config",
			map[string]any{"tools": map[string]any{"filter_min_length": 37}})
		require.Equal(t, http.StatusOK, status, "control: a non-MCP config PUT under bypass is accepted; body=%s", body)
		assert.Equal(t, 37, h.api.agentLoop.GetConfig().Tools.FilterMinLength, "control: the accepted write took effect")
		assert.Equal(t, map[string]config.MCPServerConfig{mcpBypassGateExisting: {
			Enabled: false, Type: "stdio", Command: stdioCommand, Args: []string{"original"},
		}}, h.api.agentLoop.MCPServersSnapshot(), "control: MCP servers stay exactly as seeded")
	})
}

// CA addition (2026-12-06 08:47Z): the opposite direction through the same real
// route registration. With dev_mode_bypass OFF and a valid login, an MCP server
// add must succeed and really change the saved config, the live config and the
// live MCP registry. Without this row, a gate that refused every MCP write for
// everyone would still pass the refusal rows above.
//
// The http body is the one used above (mcpBypassGateHTTPCreate), with its URL
// pointed at the existing in-process MCP test server (issue1296MCPServer, an
// httptest listener on loopback, network edge only), so the real reconcile can
// connect and the registry change is observable. An unreachable URL would
// leave the registry unchanged even on a correct add.
func TestMCPBypassGate_RealRouteBypassOffAddSucceedsAndChangesConfigAndRegistry(t *testing.T) {
	connector := issue1296MCPServer(t)
	h := newMCPRouteGateGatewayWithBypass(t, false)
	require.False(t, h.api.agentLoop.GetConfig().Gateway.DevModeBypass, "SETUP: the booted gateway runs with dev_mode_bypass off")
	// SETUP: production (gateway.go, the Run path) wires the central registries
	// into the agent loop BEFORE it calls setupAndStartServices, with the same
	// MCPRegistry it hands to that boot; wu15Boot calls setupAndStartServices
	// alone, so the test does that one wiring step itself, with the very
	// registries the booted REST API reads. No server is live yet, so wiring it
	// after boot changes nothing that has already happened.
	h.al.SetCentralMCPRegistries(h.api.mcpRegistry, h.api.builtinRegistry)

	seeded := h.api.agentLoop.MCPServersSnapshot()
	require.Equal(t, map[string]config.MCPServerConfig{mcpBypassGateExisting: {
		Enabled: false, Type: "stdio", Command: filepath.Join(h.home, "mcp-executable-not-installed"), Args: []string{"original"},
	}}, seeded, "SETUP: only the disabled seeded server exists")
	require.Equal(t, seeded, mcpBypassGateStoredServers(t, h.api), "SETUP: saved config holds only the seeded server")
	require.Empty(t, h.api.mcpRegistry.Describe(), "SETUP: the live MCP registry starts empty (seeded server is disabled)")
	diskBefore, err := os.ReadFile(filepath.Join(h.api.homePath, "config.json"))
	require.NoError(t, err)

	body := mcpBypassGateHTTPCreate()
	body.Url = &connector.URL
	status, data := mcpRouteGateRequest(t, h, "bearer", "", http.MethodPost, mcpBypassGateRoot, body)
	t.Logf("ROUTE_GATE_OFF bearer POST %s status=%d", mcpBypassGateRoot, status)
	require.Equal(t, http.StatusCreated, status, "bypass off, valid login: the add must succeed through the real route; body=%s", data)
	var created gen.McpServer
	require.NoError(t, json.Unmarshal(data, &created))
	assert.Equal(t, "added-http", created.Id, "created response identifies the submitted server")

	want := map[string]config.MCPServerConfig{
		mcpBypassGateExisting: seeded[mcpBypassGateExisting],
		"added-http":          {Enabled: true, Type: "http", URL: connector.URL},
	}
	diskAfter, err := os.ReadFile(filepath.Join(h.api.homePath, "config.json"))
	require.NoError(t, err)
	assert.NotEqual(t, diskBefore, diskAfter, "the saved config file must change")
	assert.Equal(t, want, mcpBypassGateStoredServers(t, h.api), "the saved config must hold the added server")
	assert.Equal(t, want, h.api.agentLoop.MCPServersSnapshot(), "the live config must hold the added server")

	registered := map[string]int{}
	for _, entry := range h.api.mcpRegistry.Describe() {
		registered[entry.ServerID]++
	}
	assert.Equal(t, map[string]int{"added-http": 2}, registered,
		"the live MCP registry must gain exactly the two tools of the added server")
}
