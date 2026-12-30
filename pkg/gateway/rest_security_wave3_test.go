// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func TestSandboxConfig_OmitsLegacyNetworkSettings(t *testing.T) {
	t.Setenv("OMNIPUS_SANDBOX_MODE", "")
	api := newTestRestAPIWithHome(t)
	writeConfig(t, api.configPath(), map[string]any{
		"sandbox": map[string]any{"mode": "permissive", "allow_network_outbound": true},
		"tools":   map[string]any{"exec": map[string]any{"enable_proxy": true}},
	})
	cfg, err := config.LoadConfig(api.configPath())
	require.NoError(t, err)
	api.agentLoop.SwapWrittenConfig(cfg)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/security/sandbox-config", nil)
	api.HandleSandboxConfig(w, r)

	require.Equal(t, http.StatusOK, w.Code, "sandbox-config: %s", w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "permissive", body["mode"], "the surviving sandbox mode still comes from saved config")
	// The exec switch was never part of Sandbox GET. Its absence here is
	// checked for completeness; the pending-restart test exercises its old surface.
	for _, key := range []string{`"enable_proxy"`, `"allow_network_outbound"`, `"tools.exec.enable_proxy"`, `"sandbox.allow_network_outbound"`} {
		assert.NotContains(t, w.Body.String(), key, "sandbox-config exposed retired field %s", key)
	}
}

func TestPendingRestart_OmitsLegacyNetworkSettings(t *testing.T) {
	isolateStartupRestartEnvironment(t)
	fixture := func(port int, legacy bool) map[string]any {
		return map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": port},
			"sandbox": map[string]any{"allow_network_outbound": legacy},
			"tools":   map[string]any{"exec": map[string]any{"enable_proxy": legacy}},
		}
	}
	api := newPendingRestartAPI(t, fixture(8123, false), fixture(8124, true))
	w := callPendingRestart(t, api)
	require.Equal(t, http.StatusOK, w.Code, "pending-restart: %s", w.Body.String())
	diffs := b2Diffs(t, w.Body.Bytes())
	port := b2Find(diffs, "gateway.port")
	require.NotNil(t, port, "positive control: a real restart-gated Port edit must be listed")
	assert.Equal(t, float64(8123), port["applied_value"], "Port before restart")
	assert.Equal(t, float64(8124), port["persisted_value"], "Port after restart")
	for _, key := range []config.ConfigKey{"tools.exec.enable_proxy", "sandbox.allow_network_outbound"} {
		assert.NotContains(t, RestartGatedKeys, key, "removed key still has a restart gate")
		assert.Nil(t, b2Find(diffs, string(key)), "pending-restart exposed retired key %s", key)
	}
}
