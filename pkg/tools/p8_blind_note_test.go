//go:build !windows

package tools

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// #2305 FR-009: ordinary commands show no card, with or without a network need.
func TestP8BlindCardNoteHasOnlyNetworkSentences(t *testing.T) {
	for _, row := range []struct {
		name, command string
	}{
		{"visible_host", `curl "$X" https://example.com`},
		{"no_visible_host", `echo "$X"`},
	} {
		t.Run("blind_preflight/"+row.name, func(t *testing.T) {
			tool, ctx, human := p8BlindFixture(t, 0)
			perm, refused := tool.enforceShellPermissionMode(ctx, row.command)
			require.Nil(t, refused)
			require.NotNil(t, perm)
			require.Empty(t, human.requests)
		})
	}
	t.Run("fs_preflight_blind/no_network_required", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		perm, refused := tool.enforceShellPermissionMode(ctx, "echo local-only")
		require.Nil(t, refused)
		require.NotNil(t, perm)
		require.Empty(t, human.requests)
		require.Empty(t, tool.approvalGrants.EndFor(nil, "bash"))
	})
}
