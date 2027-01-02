package tools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2305 part one §2: every management tool of the family asks under Auto,
// except create_workspace and disable_channel, which run. Explicit
// registration is essential here: ClassifyAutoApprove's unknown-name fallback
// also asks and could fake a green.
func TestL1WU2AutoAskList_ManagementToolsAreExplicitAndOnlyDeleteAsks(t *testing.T) {
	table := AutoApproveClassTable()
	t.Run("known_read_positive_control", func(t *testing.T) {
		class, present := table["read_file"]
		require.True(t, present)
		assert.Equal(t, AutoRuns, class)
		assert.True(t, ClassifyAutoApprove(context.Background(), "read_file", nil, nil).Run)
	})
	for _, name := range []string{
		"create_agent", "update_agent", "delete_agent",
		"create_workspace", "update_workspace", "delete_workspace",
		"install_skill",
		"add_mcp_server", "remove_mcp_server", "configure_provider",
		"enable_channel", "disable_channel", "configure_channel",
		"connect_channel", "connect_mailbox", "set_agent_permissions",
		"remove_secret", "select_secret_version", "set_config",
	} {
		t.Run(name, func(t *testing.T) {
			class, present := table[name]
			assert.True(t, present, "FR-021: %s must be on the explicit table, not just the unknown-name fallback", name)
			wantRun := name == "create_workspace" || name == "disable_channel"
			wantClass, wantVerdict := AutoAsks, AutoVerdictClassAsks
			if wantRun {
				wantClass, wantVerdict = AutoRuns, AutoVerdictClassRuns
			}
			assert.Equal(t, wantClass, class)
			verdict := ClassifyAutoApprove(context.Background(), name, nil, map[string]any{})
			assert.Equal(t, wantRun, verdict.Run, "#2305 §2: every management tool asks under Auto except create_workspace and disable_channel")
			assert.Equal(t, wantVerdict, verdict.Class)
		})
	}
}
