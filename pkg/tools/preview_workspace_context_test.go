package tools

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreviewWorkspaceFollowsResolvedFolder(t *testing.T) {
	scope := WithWorkspaceID(t.Context(), "message-workspace")
	t.Run("resolved", func(t *testing.T) {
		ctx := WithResolvedTurnWorkspace(scope, t.TempDir(), "folder-workspace")
		require.Equal(t, "folder-workspace", previewWorkspaceID(ctx), "the preview belongs to the workspace supplying its working folder")
	})
	t.Run("fallback", func(t *testing.T) {
		ctx := WithResolvedTurnWorkspace(scope, t.TempDir(), "")
		require.Equal(t, "message-workspace", previewWorkspaceID(ctx), "without a resolved workspace the preview keeps the message workspace")
	})
}

func TestResolvedTurnWorkspacePreservesConversationScope(t *testing.T) {
	for _, tc := range []struct{ name, scope string }{
		{"without_workspace", ""},
		{"with_workspace", "message-workspace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.scope != "" {
				ctx = WithWorkspaceID(ctx, tc.scope)
			}
			work := t.TempDir()
			ctx = WithResolvedTurnWorkspace(ctx, work, "folder-workspace")
			require.Equal(t, tc.scope, ToolWorkspaceID(ctx), "the conversation scope does not change with the working folder")
			require.Equal(t, "folder-workspace", previewWorkspaceID(ctx))
			require.Equal(t, work, TurnWorkspaceDir(ctx))
		})
	}
}
