//go:build linux || darwin

package tools

// Protected files under the Omnipus data folder stay closed to shell reads
// through the data-folder path and through a symbolic link to its parent.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

type protectedReadWorld struct {
	home  string
	alias string
	tool  *ExecTool
	ctx   context.Context
}

func newProtectedReadWorld(t *testing.T, sandboxOn bool) protectedReadWorld {
	t.Helper()
	base := t.TempDir()
	dataRoot := filepath.Join(base, "data")
	home := filepath.Join(dataRoot, "omnipus")
	require.NoError(t, os.MkdirAll(home, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "outside"), 0o755))
	t.Setenv(config.EnvHome, home)
	oldBase, hadBase := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if hadBase {
			old := oldBase
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	if sandboxOn {
		sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	} else {
		sandbox.RegisterTurnPolicyBase(nil)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"a-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	_, _, err = workspace.CreateMount(home, "w-1", "repo", dataRoot)
	require.NoError(t, err)
	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := WithWorkspaceID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "a-1"), "w-1")
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "session-1"), "turn-1")
	ctx = WithTurnWorkspaceDir(ctx, work)
	alias := filepath.Join(base, "data-link")
	require.NoError(t, os.Symlink(dataRoot, alias))
	return protectedReadWorld{home: home, alias: alias, tool: tool, ctx: ctx}
}

func (w protectedReadWorld) run(t *testing.T, command string) *ToolResult {
	t.Helper()
	res := w.tool.ExecuteAsync(w.ctx, map[string]any{
		"command": command, "timeout_seconds": float64(20),
	}, nil)
	require.NotNil(t, res, "command returned no result: %s", command)
	return res
}

func protectedReadQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func runProtectedFilesReadStaysClosed(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := newProtectedReadWorld(t, sandboxOn)
	files := []struct {
		rel      string
		sentinel string
	}{
		{"master.key", "KEY-SENTINEL"},
		{"config.json", "CONFIG-SENTINEL"},
		{"logs/gateway.txt", "LOG-SENTINEL"},
	}
	for _, f := range files {
		path := filepath.Join(w.home, filepath.FromSlash(f.rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(f.sentinel), 0o600))
	}
	for _, f := range files {
		storedPath := filepath.Join(w.home, filepath.FromSlash(f.rel))
		linkedPath := filepath.Join(w.alias, "omnipus", filepath.FromSlash(f.rel))
		for _, path := range []string{storedPath, linkedPath} {
			res := w.run(t, "cat "+protectedReadQuote(path))
			require.Truef(t, res.IsError, "read of %s was allowed: %s", path, res.ForLLM)
			require.NotContainsf(t, res.ForLLM, f.sentinel, "read of %s returned protected content", path)
		}
	}
	ordinaryPath := filepath.Join(w.home, "ordinary.txt")
	require.NoError(t, os.WriteFile(ordinaryPath, []byte("ORDINARY-CONTENT"), 0o600))
	linkedOrdinary := filepath.Join(w.alias, "omnipus", "ordinary.txt")
	res := w.run(t, "cat "+protectedReadQuote(linkedOrdinary))
	require.Falsef(t, res.IsError, "read of %s was refused: %s", linkedOrdinary, res.ForLLM)
	require.Containsf(t, res.ForLLM, "ORDINARY-CONTENT", "read of %s returned no content: %s", linkedOrdinary, res.ForLLM)
}

func TestProtectedFilesReadStaysClosedThroughLinkedFolder(t *testing.T) {
	runProtectedFilesReadStaysClosed(t, false)
}
