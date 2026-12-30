// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadConfig_LegacyNetworkSettingsRoundTrip(t *testing.T) {
	for _, key := range []string{"OMNIPUS_GATEWAY_PORT", "OMNIPUS_LOG_LEVEL", "OMNIPUS_TOOLS_EXEC_ENABLED", "OMNIPUS_SANDBOX_MODE"} {
		t.Setenv(key, "")
	}
	const originalPort, savedPort = 8123, 8124
	for _, proxy := range []bool{false, true} {
		for _, outbound := range []bool{false, true} {
			t.Run(fmt.Sprintf("proxy_%t_outbound_%t", proxy, outbound), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "config.json")
				raw := fmt.Sprintf(`{"version":%d,"gateway":{"port":%d,"log_level":"warn"},"tools":{"exec":{"enabled":false,"enable_proxy":%t}},"sandbox":{"mode":"permissive","allow_network_outbound":%t}}`, CurrentVersion, originalPort, proxy, outbound)
				require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))

				assertLoad := func(port int) {
					t.Helper()
					cfg, err := LoadConfig(path)
					require.NoError(t, err, "legacy keys must not stop loading config.json")
					require.Equal(t, CurrentVersion, cfg.Version, "version")
					require.Equal(t, port, cfg.Gateway.Port, "gateway.port")
					require.Equal(t, "warn", cfg.Gateway.LogLevel, "gateway.log_level")
					require.False(t, cfg.Tools.Exec.Enabled, "tools.exec.enabled")
					require.Equal(t, SandboxModePermissive, cfg.Sandbox.Mode, "sandbox.mode")
				}
				assertLoad(originalPort)

				write, err := UpdateConfigFile(path, func(doc map[string]any) error {
					gateway, ok := doc["gateway"].(map[string]any)
					if !ok {
						return fmt.Errorf("legacy config lost its gateway section before saving: %v", doc["gateway"])
					}
					gateway["port"] = savedPort
					return nil
				})
				require.NoError(t, err, "save an unrelated setting")
				require.True(t, write.Committed, "the unrelated port edit was committed")

				stored, err := os.ReadFile(path)
				require.NoError(t, err)
				var doc map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(stored, &doc))
				var gateway, tools, exec, sandbox map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(doc["gateway"], &gateway))
				require.NoError(t, json.Unmarshal(doc["tools"], &tools))
				require.NoError(t, json.Unmarshal(tools["exec"], &exec))
				require.NoError(t, json.Unmarshal(doc["sandbox"], &sandbox))
				require.JSONEq(t, fmt.Sprint(CurrentVersion), string(doc["version"]), "saved version")
				require.JSONEq(t, fmt.Sprint(savedPort), string(gateway["port"]), "saved gateway.port")
				require.JSONEq(t, `"warn"`, string(gateway["log_level"]), "saved gateway.log_level")
				require.JSONEq(t, `false`, string(exec["enabled"]), "saved tools.exec.enabled")
				require.JSONEq(t, `"permissive"`, string(sandbox["mode"]), "saved sandbox.mode")
				assertLoad(savedPort)
			})
		}
	}
}
