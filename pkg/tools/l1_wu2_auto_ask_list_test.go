package tools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2305 §1: explicit registration is essential here:
// ClassifyAutoApprove's unknown-name fallback also asks and could fake a green.
func TestL1WU2AutoAskList_ManagementToolsAreExplicitAndOnlyDeleteAsks(t *testing.T) {
	table := AutoApproveClassTable()
	t.Run("known_read_positive_control", func(t *testing.T) {
		class, present := table["read_file"]
		require.True(t, present)
		assert.Equal(t, AutoRuns, class)
		assert.True(t, ClassifyAutoApprove(context.Background(), "read_file", nil, nil).Run)
	})
	for _, name := range []string{"delete_agent", "edit_skill", "remove_mcp_server", "add_mcp_server",
		"configure_provider", "enable_channel", "configure_channel", "connect_channel", "set_channel_outbound", "connect_mailbox",
		"set_agent_permissions", "remove_secret", "select_secret_version", "environment_setup"} {
		t.Run(name, func(t *testing.T) {
			class, present := table[name]
			assert.True(t, present, "FR-021: %s must be on the explicit table, not just the unknown-name fallback", name)
			wantRun := name != "delete_agent"
			wantClass, wantVerdict := AutoAsks, AutoVerdictClassAsks
			if wantRun {
				wantClass, wantVerdict = AutoRuns, AutoVerdictClassRuns
			}
			assert.Equal(t, wantClass, class)
			verdict := ClassifyAutoApprove(context.Background(), name, nil, map[string]any{})
			assert.Equal(t, wantRun, verdict.Run, "#2305 §1: only delete_agent needs approval among these tools")
			assert.Equal(t, wantVerdict, verdict.Class)
		})
	}
}
