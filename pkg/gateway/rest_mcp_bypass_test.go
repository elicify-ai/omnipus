package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Supply the config snapshot for tests that call the dispatcher directly.
func serveMCPServersWithSnapshot(api *restAPI, w http.ResponseWriter, r *http.Request) {
	api.configSnapshotMiddleware(http.HandlerFunc(api.HandleMCPServers)).ServeHTTP(w, r)
}

func TestMCPServers_RealMux_DevModeBypass(t *testing.T) {
	const (
		path     = "/api/v1/mcp-servers"
		bearer   = "mcp-test-bearer"
		seedBody = `{"name":"existing","transport":"stdio","command":"/nonexistent-mcp-test-bin"}`
		addBody  = `{"name":"new-server","transport":"stdio","command":"/nonexistent-mcp-test-bin"}`
	)
	api := newTestRestAPIWithHome(t)
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	handler := api.configSnapshotMiddleware(mux)
	request := func(route bypassGatedRoute, bearer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
		if route.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	t.Setenv("OMNIPUS_BEARER_TOKEN", bearer)
	w := request(bypassGatedRoute{http.MethodPost, path, seedBody}, bearer)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.NotEmpty(t, readPersistedMCPServer(t, api.homePath, "existing"))
	before, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	servers := api.agentLoop.MCPServersSnapshot()

	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	require.NoError(t, api.agentLoop.MutateConfig(func(cfg *config.Config) error {
		cfg.Gateway.DevModeBypass = true
		return nil
	}))
	for _, route := range []bypassGatedRoute{
		{http.MethodPost, path, addBody},
		{http.MethodPatch, path + "/existing", `{"command":"/nonexistent-mcp-updated-bin"}`},
		{http.MethodPost, path + "/existing/test", ""},
		{http.MethodDelete, path + "/existing", ""},
	} {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			w := request(route, "")
			assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
			assert.JSONEq(t, `{"error":"this action is disabled while dev_mode_bypass is active"}`, w.Body.String())
			after, err := os.ReadFile(api.configPath())
			require.NoError(t, err)
			assert.Equal(t, before, after, "stored config changed")
			assert.Equal(t, servers, api.agentLoop.MCPServersSnapshot(), "live MCP config changed")
		})
	}
	for _, readPath := range []string{path, path + "/existing/tools"} {
		t.Run(http.MethodGet+" "+readPath, func(t *testing.T) {
			w := request(bypassGatedRoute{http.MethodGet, readPath, ""}, "")
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
		})
	}
}

// U8: the four MCP write routes must fail closed when the config snapshot
// middleware has not put a config into the request context. The live config
// keeps dev_mode_bypass off, so the 503 can only come from the missing snapshot;
// withAuth authenticates the bearer token against the live config, then
// requireAdminAuthz's RequireNotBypass sees no snapshot and refuses before the
// handler runs. Every route returns 503 and writes nothing.
func TestMCPServers_RealMux_MissingConfigSnapshot_Refused(t *testing.T) {
	const (
		path     = "/api/v1/mcp-servers"
		bearer   = "mcp-missing-snapshot-bearer"
		seedBody = `{"name":"existing","transport":"stdio","command":"/nonexistent-mcp-test-bin"}`
		addBody  = `{"name":"new-server","transport":"stdio","command":"/nonexistent-mcp-test-bin"}`
	)
	api := newTestRestAPIWithHome(t)
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})

	t.Setenv("OMNIPUS_BEARER_TOKEN", bearer)
	seedReq := httptest.NewRequest(http.MethodPost, path, strings.NewReader(seedBody))
	seedReq.Header.Set("Content-Type", "application/json")
	seedReq.Header.Set("Authorization", "Bearer "+bearer)
	seedRec := httptest.NewRecorder()
	api.configSnapshotMiddleware(mux).ServeHTTP(seedRec, seedReq)
	require.Equal(t, http.StatusCreated, seedRec.Code, seedRec.Body.String())
	require.NotEmpty(t, readPersistedMCPServer(t, api.homePath, "existing"))

	before, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	liveBefore, err := json.Marshal(api.agentLoop.GetConfig())
	require.NoError(t, err)
	servers := api.agentLoop.MCPServersSnapshot()

	// No configSnapshotMiddleware on these requests: the context has no config
	// snapshot, even though the live config has dev_mode_bypass=false.
	for _, route := range []bypassGatedRoute{
		{http.MethodPost, path, addBody},
		{http.MethodPatch, path + "/existing", `{"enabled":false}`},
		{http.MethodPost, path + "/existing/test", ""},
		{http.MethodDelete, path + "/existing", ""},
	} {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			r := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
			if route.body != "" {
				r.Header.Set("Content-Type", "application/json")
			}
			r.Header.Set("Authorization", "Bearer "+bearer)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)

			assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
			assert.JSONEq(t, `{"error":"this action is disabled while dev_mode_bypass is active"}`, w.Body.String())
			after, err := os.ReadFile(api.configPath())
			require.NoError(t, err)
			assert.True(t, bytes.Equal(before, after), "stored config changed")
			liveAfter, err := json.Marshal(api.agentLoop.GetConfig())
			require.NoError(t, err)
			assert.True(t, bytes.Equal(liveBefore, liveAfter), "live config changed")
			assert.Equal(t, servers, api.agentLoop.MCPServersSnapshot(), "live MCP config changed")
		})
	}
}

func TestConfigMCPServers_RealMux_DevModeBypass(t *testing.T) {
	const (
		path   = "/api/v1/config"
		bearer = "mcp-config-test-bearer"
		server = `{"enabled":false,"servers":{"existing":{"type":"stdio","command":"/nonexistent-mcp-test-bin","enabled":false}}}`
	)
	api := newTestRestAPIWithHome(t)
	mux := http.NewServeMux()
	mux.HandleFunc(path, api.withAuth(withRateLimit(configLimiter, api.HandleConfig)))
	handler := api.configSnapshotMiddleware(mux)
	put := func(body, bearer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	t.Setenv("OMNIPUS_BEARER_TOKEN", bearer)
	w := put(`{"tools":{"mcp":`+server+`}}`, bearer)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotEmpty(t, readPersistedMCPServer(t, api.homePath, "existing"))
	require.Contains(t, api.agentLoop.MCPServersSnapshot(), "existing")

	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	_, err := config.UpdateConfigFile(api.configPath(), func(doc map[string]any) error {
		ensureMap(doc, "gateway")["dev_mode_bypass"] = true
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, api.agentLoop.MutateConfig(func(cfg *config.Config) error {
		cfg.Gateway.DevModeBypass = true
		return nil
	}))
	before, err := os.ReadFile(api.configPath())
	require.NoError(t, err)
	liveBefore, err := json.Marshal(api.agentLoop.GetConfig())
	require.NoError(t, err)
	servers := api.agentLoop.MCPServersSnapshot()

	// U7: two kinds of refusal for the parent `tools` key.
	//   - Clearing `tools` under any key case (`tools`, `TOOLS`, `Tools`) is
	//     refused by touchesMCPConfig (case-folded nil tools key) + RejectIfBypass
	//     -> 503 and nothing written.
	//   - Replacing `tools` with a list or a string has no tools.mcp path and a
	//     non-nil tools value, so touchesMCPConfig does not match; the write is
	//     refused later by checkConfigEffectUnchanged, whose decodeConfigEffect
	//     fails on the merged config -> 400 "this write does not decode: ...",
	//     and nothing is written.
	for _, tt := range []struct {
		name          string
		body          string
		status        int
		bypassRefusal bool
	}{
		{"nested servers and allowed sibling", `{"tools":{"mcp":{"servers":{}},"filter_min_length":27}}`, http.StatusServiceUnavailable, true},
		{"case folded", `{"TOOLS":{"MCP":{"enabled":false}}}`, http.StatusServiceUnavailable, true},
		{"dotted descendant", `{"tools.mcp.enabled":false}`, http.StatusServiceUnavailable, true},
		{"parent cleared", `{"tools":null}`, http.StatusServiceUnavailable, true},
		{"parent cleared upper case", `{"TOOLS":null}`, http.StatusServiceUnavailable, true},
		{"parent cleared mixed case", `{"Tools":null}`, http.StatusServiceUnavailable, true},
		{"credential sibling", `{"tools":{"mcp":{}},"providers":[]}`, http.StatusServiceUnavailable, true},
		{"parent replaced by list", `{"tools":[]}`, http.StatusBadRequest, false},
		{"parent replaced by string", `{"tools":"disabled"}`, http.StatusBadRequest, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := put(tt.body, "")
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			if tt.bypassRefusal {
				assert.JSONEq(t, `{"error":"this action is disabled while dev_mode_bypass is active"}`, rec.Body.String())
			} else {
				var refusal map[string]string
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &refusal))
				assert.Contains(t, refusal["error"], "this write does not decode:")
			}
			after, err := os.ReadFile(api.configPath())
			require.NoError(t, err)
			assert.True(t, bytes.Equal(before, after), "stored config changed")
			liveAfter, err := json.Marshal(api.agentLoop.GetConfig())
			require.NoError(t, err)
			assert.True(t, bytes.Equal(liveBefore, liveAfter), "live config changed")
		})
	}

	w = put(`{"tools":{"filter_min_length":27}}`, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, 27, api.agentLoop.GetConfig().Tools.FilterMinLength)
	assert.Equal(t, servers, api.agentLoop.MCPServersSnapshot())
}

func TestConfigMCPServers_ConditionalBypassGuard(t *testing.T) {
	const (
		path     = "/api/v1/config"
		event    = "gateway.admin_route_blocked_by_bypass_gate"
		mcpWrite = `{"tools":{"mcp":{"enabled":false},"filter_min_length":27}}`
	)
	for _, tt := range []struct {
		name           string
		body           string
		bypassSnapshot bool
		reason         string
	}{
		{"mcp_missing_snapshot", mcpWrite, false, "config_put_tools_mcp_config_snapshot_missing"},
		{"mcp_bypass_on", mcpWrite, true, "config_put_tools_mcp_dev_mode_bypass_on"},
		{"non_mcp_missing_snapshot", `{"tools":{"filter_min_length":27}}`, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api := newTestRestAPIWithHomeDevModeBypass(t, tt.bypassSnapshot)
			before, err := os.ReadFile(api.configPath())
			require.NoError(t, err)
			liveBefore, err := json.Marshal(api.agentLoop.GetConfig())
			require.NoError(t, err)
			logs := captureSlogWarn(t)
			r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(tt.body))
			w := httptest.NewRecorder()
			handler := http.Handler(http.HandlerFunc(api.HandleConfig))
			if tt.bypassSnapshot {
				handler = api.configSnapshotMiddleware(handler)
			}
			handler.ServeHTTP(w, r)

			after, err := os.ReadFile(api.configPath())
			require.NoError(t, err)
			if tt.reason == "" {
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				var stored config.Config
				require.NoError(t, json.Unmarshal(after, &stored))
				assert.Equal(t, 27, stored.Tools.FilterMinLength)
				assert.Equal(t, 27, api.agentLoop.GetConfig().Tools.FilterMinLength)
				assert.NotContains(t, logs.String(), event)
				return
			}

			if assert.Equal(t, http.StatusServiceUnavailable, w.Code) {
				assert.JSONEq(t, `{"error":"this action is disabled while dev_mode_bypass is active"}`, w.Body.String())
			}
			assert.True(t, bytes.Equal(before, after), "stored config changed")
			liveAfter, err := json.Marshal(api.agentLoop.GetConfig())
			require.NoError(t, err)
			assert.True(t, bytes.Equal(liveBefore, liveAfter), "live config changed")

			var entries []map[string]any
			for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				if line != "" {
					var entry map[string]any
					require.NoError(t, json.Unmarshal([]byte(line), &entry))
					entries = append(entries, entry)
				}
			}
			warning := findEvent(entries, event)
			require.NotNil(t, warning, "the config refusal must warn")
			assert.Equal(t, "WARN", warning["level"])
			assert.Equal(t, path, warning["path"])
			assert.Equal(t, r.RemoteAddr, warning["remote_addr"])
			assert.Equal(t, tt.reason, warning["reason"])
		})
	}
}
