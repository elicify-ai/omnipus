package agent

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
)

// parityLoginLiveAudit reads the real audit file without closing its writer.
// Every read is fresh, so later turns and the final password sweep see all
// entries written since an earlier read. The logger flushes each entry itself.
func parityLoginLiveAudit(t *testing.T, al *AgentLoop) func() []map[string]any {
	t.Helper()
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: t.TempDir(), RetentionDays: 90})
	require.NoError(t, err, "fixture: open the audit log")
	t.Cleanup(func() { require.NoError(t, logger.Close(), "fixture: close the audit log after the test") })
	al.auditLogger = logger
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "fixture: the agent is registered")
	inst.Tools.SetAuditLogger(logger)
	return func() []map[string]any {
		data, err := os.ReadFile(logger.Path())
		require.NoError(t, err, "the live audit file reads back")
		var rows []map[string]any
		for _, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var row map[string]any
			require.NoError(t, json.Unmarshal([]byte(line), &row), "the audit entry is valid JSON")
			rows = append(rows, row)
		}
		return rows
	}
}
