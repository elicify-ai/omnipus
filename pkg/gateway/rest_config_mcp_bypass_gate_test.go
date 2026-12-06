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

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Oracle: the CA's 2026-12-06 01:20Z MCP write-gate ruling and the F1
// test-author brief. PUT /config must refuse an MCP patch under bypass BEFORE
// writing anything, but must not gate unrelated or bypass-off writes. The
// literal error is the existing bypass gate's specified fixed response.
const configMCPBypassGateRefusal = `{"error":"this action is disabled while dev_mode_bypass is active"}`

// The generic config contract accepts an arbitrary object (OpenAPI /config
// PUT); these maps are request inputs, not new handwritten wire-format types.
func configMCPBypassGateBody(mcp any) map[string]any {
	return map[string]any{"tools": map[string]any{"mcp": mcp}}
}

func configMCPBypassGatePut(t *testing.T, api *restAPI, body any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	require.NoError(t, err, "F1 request must encode")
	r := httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(encoded))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, api.agentLoop.GetConfig()))
	w := httptest.NewRecorder()
	api.HandleConfig(w, r)
	return w
}

func configMCPBypassGateAssertRefused(t *testing.T, api *restAPI, body any) {
	t.Helper()
	before := mcpBypassGateTakeSnapshot(t, api)
	w := configMCPBypassGatePut(t, api, body)
	t.Logf("F1_STATUS expected=503 actual=%d", w.Code)
	// Nonfatal assertions let RED observe the fixed error and all three
	// no-mutation invariants even when the missing gate returns HTTP 200.
	assert.Equal(t, http.StatusServiceUnavailable, w.Code,
		"CA F1: bypass-on MCP config patch must return 503 before any write")
	assert.JSONEq(t, configMCPBypassGateRefusal, w.Body.String(),
		"CA F1: refusal must use only the existing fixed bypass error")
	mcpBypassGateAssertUnchanged(t, api, before)
}

func configMCPBypassGateStoredConfig(t *testing.T, api *restAPI) config.Config {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(api.homePath, "config.json"))
	require.NoError(t, err, "must observe persisted config")
	var stored config.Config
	require.NoError(t, json.Unmarshal(raw, &stored), "persisted config must decode")
	return stored
}

func TestConfigMCPBypassGate_RefusesMCPPatches(t *testing.T) {
	// All executable inputs point into this fresh, empty directory. No real
	// server, network service or paid model is needed on the unfixed tree.
	command := filepath.Join(t.TempDir(), "mcp-f1-executable-not-installed")
	stdio := config.MCPServerConfig{
		Enabled: true, Type: "stdio", Command: command, Args: []string{"--f1-probe"},
	}
	cases := []struct {
		name        string
		reason      string
		body        map[string]any
		foldedInput bool
	}{
		{
			name:   "enable_mcp",
			reason: "required a: a global enable write must not bypass the MCP gate",
			body:   configMCPBypassGateBody(map[string]any{"enabled": true}),
		},
		{
			name:   "add_stdio_server",
			reason: "required b: nested command and args can define a process-starting server",
			body:   configMCPBypassGateBody(map[string]any{"servers": map[string]any{"x": stdio}}),
		},
		{
			name:   "literal_dotted_command",
			reason: "brief: reject the named dotted path even though today's writer stores the literal key",
			body:   map[string]any{"tools.mcp.servers.x.command": command},
		},
		{
			name:   "partly_dotted_command",
			reason: "flattening can start below tools, not only at the root",
			body:   map[string]any{"tools": map[string]any{"mcp.servers.x.command": command}},
		},
		{
			name:   "nested_existing_args",
			reason: "an args-only nested patch is protected even without command or enabled in the input",
			body: configMCPBypassGateBody(map[string]any{
				"servers": map[string]any{mcpBypassGateExisting: map[string]any{"args": []string{"replacement"}}},
			}),
		},
		{
			name:   "mixed_unrelated_and_mcp",
			reason: "atomic refusal: neither preview_enabled nor MCP may be written, regardless of map iteration order",
			body: map[string]any{
				"gateway": map[string]any{"preview_enabled": false},
				"tools":   map[string]any{"mcp": map[string]any{"enabled": true}},
			},
		},
		{
			name:   "ascii_folded_keys",
			reason: "JSON field binding ignores ASCII case; a case-sensitive path check is insufficient",
			body: map[string]any{"TOOLS": map[string]any{"MCP": map[string]any{
				"SERVERS": map[string]any{"x": map[string]any{
					"ENABLED": true, "TYPE": "stdio", "COMMAND": command, "ARGS": []string{"--f1-probe"},
				}},
			}}},
			foldedInput: true,
		},
		{
			name:   "unicode_long_s_servers",
			reason: "U+017F LONG S in servers binds like ASCII s; lowercasing alone is not JSON folding",
			body: configMCPBypassGateBody(map[string]any{
				"ſervers": map[string]any{"x": stdio},
			}),
			foldedInput: true,
		},
		{
			name:   "unicode_long_s_args",
			reason: "a Unicode-folded server field must not evade subtree protection",
			body: configMCPBypassGateBody(map[string]any{
				"servers": map[string]any{"x": map[string]any{
					"enabled": true, "type": "stdio", "command": command, "argſ": []string{"--f1-probe"},
				}},
			}),
			foldedInput: true,
		},
		{
			name:   "server_enabled",
			reason: "an enabled-only server patch must be protected without relying on command or args",
			body: configMCPBypassGateBody(map[string]any{
				"servers": map[string]any{mcpBypassGateExisting: map[string]any{"enabled": true}},
			}),
		},
		{
			name:   "server_url",
			reason: "a URL-only server patch is protected, not just stdio commands",
			body: configMCPBypassGateBody(map[string]any{"servers": map[string]any{
				mcpBypassGateExisting: map[string]any{"url": mcpBypassGateURL},
			}}),
		},
		{
			name:   "remove_server_null",
			reason: "brief: a null server-removal input is a protected destructive write, not an absent path",
			body: configMCPBypassGateBody(map[string]any{
				"servers": map[string]any{mcpBypassGateExisting: nil},
			}),
		},
		{
			name:   "clear_servers_null",
			reason: "a null servers collection must not escape a walker that visits objects only",
			body:   configMCPBypassGateBody(map[string]any{"servers": nil}),
		},
		{
			name:   "clear_mcp_null",
			reason: "replacing the entire MCP section with null still touches the protected subtree",
			body:   configMCPBypassGateBody(nil),
		},
		{
			name:   "empty_mcp_object",
			reason: "one-level config merge can replace the existing MCP section even when no leaf is named",
			body:   configMCPBypassGateBody(map[string]any{}),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Log(tc.reason)
			api := newMCPBypassGateAPI(t, true)
			if tc.foldedInput {
				// Check the input instrument, not the guard: the configured JSON
				// decoder must really bind these spellings to the intended server.
				encoded, err := json.Marshal(tc.body)
				require.NoError(t, err)
				var bound config.Config
				require.NoError(t, json.Unmarshal(encoded, &bound))
				require.Equal(t, map[string]config.MCPServerConfig{"x": stdio}, bound.Tools.MCP.Servers,
					"folded input must bind to actual MCP fields, not just an unknown JSON key")
			}
			configMCPBypassGateAssertRefused(t, api, tc.body)
		})
	}
}

func TestConfigMCPBypassGate_UnrelatedBypassOnAcceptedAndWritten(t *testing.T) {
	// Preview's explicit false is observable on disk and in the live pointer;
	// the fixture omits it. Isolate its documented env override, not the gate.
	t.Setenv("OMNIPUS_GATEWAY_PREVIEW_ENABLED", "")
	api := newMCPBypassGateAPI(t, true)
	require.Nil(t, api.agentLoop.GetConfig().Gateway.PreviewEnabled, "control starts without an explicit preview setting")
	w := configMCPBypassGatePut(t, api, map[string]any{
		"gateway": map[string]any{"preview_enabled": false},
	})
	t.Logf("F1_STATUS expected=200 actual=%d", w.Code)
	require.Equal(t, http.StatusOK, w.Code,
		"CA F1 required c: bypass must not block an unrelated config write; body=%s", w.Body.String())
	stored := configMCPBypassGateStoredConfig(t, api)
	require.NotNil(t, stored.Gateway.PreviewEnabled, "accepted preview value must be persisted explicitly")
	assert.Equal(t, false, *stored.Gateway.PreviewEnabled, "persist exactly the submitted preview setting")
	live := api.agentLoop.GetConfig()
	require.NotNil(t, live.Gateway.PreviewEnabled, "accepted preview setting must reach live config")
	assert.Equal(t, false, *live.Gateway.PreviewEnabled, "live config must use the submitted preview setting")
	assert.Equal(t, true, live.Gateway.DevModeBypass, "control must remain in bypass mode")
}

func TestConfigMCPBypassGate_MCPBypassOffAcceptedAndWritten(t *testing.T) {
	api := newMCPBypassGateAPI(t, false)
	wantServers := map[string]config.MCPServerConfig{
		"control": {
			Enabled: false, Type: "stdio", Command: filepath.Join(api.homePath, "mcp-f1-executable-not-installed"),
			Args: []string{"--control"},
		},
	}
	w := configMCPBypassGatePut(t, api, configMCPBypassGateBody(map[string]any{
		"enabled": true, "servers": wantServers,
	}))
	t.Logf("F1_STATUS expected=200 actual=%d", w.Code)
	require.Equal(t, http.StatusOK, w.Code,
		"CA F1 required d: bypass-off MCP writes must remain available; body=%s", w.Body.String())
	stored := configMCPBypassGateStoredConfig(t, api)
	assert.Equal(t, true, stored.Tools.MCP.Enabled, "persist the submitted global enable")
	assert.Equal(t, wantServers, stored.Tools.MCP.Servers, "persist the complete submitted server map")
	live := api.agentLoop.GetConfig()
	assert.Equal(t, true, live.Tools.MCP.Enabled, "apply the submitted global enable live")
	assert.Equal(t, wantServers, live.Tools.MCP.Servers, "apply the complete submitted server map live")
	assert.Equal(t, false, live.Gateway.DevModeBypass, "control must remain outside bypass mode")
}

// T1/T2/T3 oracles: the 2026-12-06 round-3 test-author brief and Sonnet's
// re-review. These pin the already-fixed tree: no new observed RED or
// production mutation is claimed by this author. Existing F1 rows above are
// preserved verbatim; independent CHECK owns the mutation probes.
func TestConfigMCPBypassGate_T1_NonObjectToolsRefused(t *testing.T) {
	// Verify the folded spelling through real JSON field binding, separately
	// from the gate. A null value alone could not distinguish an ignored key.
	var bound config.Config
	require.NoError(t, json.Unmarshal([]byte(`{"toolſ":{"mcp":{"enabled":true}}}`), &bound))
	require.Equal(t, true, bound.Tools.MCP.Enabled,
		"instrument: U+017F tools spelling must bind to actual config, not an unknown key")

	for _, tc := range []struct {
		name  string
		key   string
		value any
	}{
		{name: "null", key: "tools", value: nil},
		{name: "array", key: "tools", value: []any{}},
		{name: "string", key: "tools", value: "x"},
		{name: "unicode_folded_tools", key: "toolſ", value: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newMCPBypassGateAPI(t, true)
			require.Equal(t, true, api.agentLoop.GetConfig().Gateway.DevModeBypass,
				"instrument: T1 refusal must run under bypass")
			require.Len(t, mcpBypassGateStoredServers(t, api), 1,
				"instrument: destructive replacement must have a stored server to remove")
			before := mcpBypassGateTakeSnapshot(t, api)
			w := configMCPBypassGatePut(t, api, map[string]any{tc.key: tc.value})
			t.Logf("T1_ROW %s expected=503 actual=%d", tc.name, w.Code)
			assert.Equal(t, http.StatusServiceUnavailable, w.Code,
				"T1: non-object tools under bypass must return exactly 503; body=%s", w.Body.String())
			assert.JSONEq(t, configMCPBypassGateRefusal, w.Body.String(),
				"T1: non-object tools must use the existing fixed bypass error")
			mcpBypassGateAssertUnchanged(t, api, before)
		})
	}
}

func TestConfigMCPBypassGate_T1_WebOnlyBypassOnAcceptedAndWritten(t *testing.T) {
	// WebToolsConfig documents this environment override. Isolate only that
	// input, never the bypass setting or the gate being tested.
	t.Setenv("OMNIPUS_TOOLS_WEB_FORMAT", "")
	api := newMCPBypassGateAPI(t, true)
	require.Equal(t, "", api.agentLoop.GetConfig().Tools.Web.Format,
		"instrument: control starts without the submitted web format")
	w := configMCPBypassGatePut(t, api, map[string]any{
		"tools": map[string]any{"web": map[string]any{"format": "markdown"}},
	})
	t.Logf("T1_WEB_STATUS expected=200 actual=%d", w.Code)
	require.Equal(t, http.StatusOK, w.Code,
		"T1 control: web-only object write under bypass remains accepted; body=%s", w.Body.String())
	stored := configMCPBypassGateStoredConfig(t, api)
	assert.Equal(t, "markdown", stored.Tools.Web.Format, "T1 control: persist exactly the submitted web format")
	live := api.agentLoop.GetConfig()
	assert.Equal(t, "markdown", live.Tools.Web.Format, "T1 control: apply exactly the submitted web format live")
	assert.Equal(t, true, live.Gateway.DevModeBypass, "T1 control: accepted write must remain under bypass")
}

// Characterization test, explicitly requested by T1: the bypass-off null-tools
// request currently reaches updateConfig's ordinary successful write/readback
// path (200). Pin only that status, not new MCP-state or process semantics.
func TestConfigMCPBypassGate_T1_NullToolsBypassOffCharacterization(t *testing.T) {
	api := newMCPBypassGateAPI(t, false)
	require.Equal(t, false, api.agentLoop.GetConfig().Gateway.DevModeBypass,
		"instrument: null-tools characterization must run outside bypass")
	w := configMCPBypassGatePut(t, api, map[string]any{"tools": nil})
	t.Logf("T1_NULL_OFF_CHARACTERIZATION expected=200 actual=%d", w.Code)
	require.Equal(t, http.StatusOK, w.Code,
		"T1 characterization only: preserve the existing bypass-off null-tools status; body=%s", w.Body.String())
}

func TestConfigMCPBypassGate_T2_MissingSnapshotRefused(t *testing.T) {
	api := newMCPBypassGateAPI(t, false)
	require.Equal(t, false, api.agentLoop.GetConfig().Gateway.DevModeBypass,
		"instrument: missing snapshot, not an active bypass flag, must cause this refusal")
	before := mcpBypassGateTakeSnapshot(t, api)
	encoded, err := json.Marshal(configMCPBypassGateBody(map[string]any{"enabled": true}))
	require.NoError(t, err, "T2 request must encode")
	r := httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(encoded))
	r.Header.Set("Content-Type", "application/json")
	// Do not use configMCPBypassGatePut: it injects the snapshot deliberately
	// omitted here. Enter the real dispatcher without pre-wrapping its gate.
	require.Nil(t, r.Context().Value(ctxkey.ConfigContextKey{}),
		"instrument: T2 request must carry no config snapshot")
	w := httptest.NewRecorder()
	api.HandleConfig(w, r)
	t.Logf("T2_STATUS expected=503 actual=%d", w.Code)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code,
		"T2: MCP config write with no snapshot must fail closed with exactly 503; body=%s", w.Body.String())
	assert.JSONEq(t, configMCPBypassGateRefusal, w.Body.String(),
		"T2: missing snapshot must use the existing fixed bypass error")
	mcpBypassGateAssertUnchanged(t, api, before)
}

// The T3 brief requires an ungated GET. The exact existing 200 comes from
// listMCPServerTools; the complete response shape comes from its contract.
func TestMCPBypassGate_T3_GetServerToolsBypassOnPreserves200(t *testing.T) {
	api := newMCPBypassGateAPI(t, true)
	before := mcpBypassGateTakeSnapshot(t, api)
	w := mcpBypassGateCall(t, api, http.MethodGet,
		mcpBypassGateRoot+"/"+mcpBypassGateExisting+"/tools", nil)
	t.Logf("T3_TOOLS_GET_STATUS expected=200 actual=%d", w.Code)
	require.Equal(t, http.StatusOK, w.Code,
		"T3: server-tools GET must remain readable under bypass; body=%s", w.Body.String())
	assert.JSONEq(t, `{"tools":["`+mcpBypassGateTool+`"]}`, w.Body.String(),
		"T3: GET must return the complete seeded server tool list, not a gate refusal or empty response")
	mcpBypassGateAssertUnchanged(t, api, before)
}
