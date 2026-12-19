package gateway

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// Unknown selections are refused before their IDs enter diagnostic logs.
func TestPackageExportUnknownAgentsRefusedWithoutLogging(t *testing.T) {
	usePackageSeams(t)
	api := packageSecurityAPI(t)
	seedListedAgent(t, api, config.AgentConfig{ID: specSourceID, Name: "Export control", Type: "custom"})
	control := callPackageExport(t, api, `{"agent_ids":["`+specSourceID+`"]}`)
	require.Equal(t, http.StatusOK, control.Code, "known-agent export reaches the real resolver; body=%s", control.Body)
	require.NotEmpty(t, control.Body, "known-agent control returns bundle bytes")

	for _, tc := range []struct {
		name string
		id   string
	}{
		{"unknown_uuid", "70707070-7070-4070-8070-707070707070"},
		{"unknown_crlf", "unknown-export-agent\r\nforged-export-log-line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := b6CaptureRecoveryLog(t)
			encodedID, err := json.Marshal(tc.id)
			require.NoError(t, err)
			// Use the very value scanned below, including its escaped CRLF,
			// to prove the Debug-enabled capture could observe a leak.
			slog.Debug("export log capture control", "agent_ids", []string{tc.id})
			before := capture()
			require.Contains(t, before, `"level":"DEBUG"`)
			require.Contains(t, before, string(encodedID), "capture sees the exact supplied ID")
			require.Equal(t, 2, strings.Count(before, "\n"), "one helper control and one Debug control, no forged line")

			got := callPackageExport(t, api, `{"agent_ids":[`+string(encodedID)+`]}`)
			requirePackageStatus(t, got, http.StatusNotFound, "agent_not_found")
			after := capture()
			require.True(t, strings.HasPrefix(after, before), "capture is append-only")
			requestLog := strings.TrimPrefix(after, before)
			require.NotContains(t, requestLog, tc.id, "refused agent ID never reaches slog")
			require.NotContains(t, requestLog, string(encodedID), "JSON escaping cannot hide a logged ID")
			for _, fragment := range strings.Split(tc.id, "\r\n") {
				require.NotContains(t, requestLog, fragment, "neither half of a CRLF ID is logged")
			}
			require.Equal(t, "", requestLog, "unknown-agent refusal emits no diagnostic or additional physical log line")
		})
	}
}

// Preserve the real test home: these security fixtures are evidence, not
// t.TempDir scratch. Existing route, loop, audit and log fixtures stay real.
func packageSecurityAPI(t *testing.T) *restAPI {
	t.Helper()
	home, err := os.MkdirTemp("", "package-security-")
	require.NoError(t, err)
	t.Logf("preserved security fixture home: %s", home)
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", packageTestBearer)
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096,
		}},
	}
	coverFixedSkillRow(cfg)
	loop := mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})
	require.Empty(t, repairAndValidateToolPolicyCoverage(cfg), "real boot ceiling is complete")
	api := &restAPI{agentLoop: loop, homePath: home, allowedOrigin: "http://localhost:3000"}
	wirePackageAuditLogger(t, api)
	return api
}
