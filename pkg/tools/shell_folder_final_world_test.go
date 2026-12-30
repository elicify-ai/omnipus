//go:build linux || darwin

package tools

// Helpers for the final rows of connected folder real names: real shell and
// file tools, disk checks, and the macOS/Linux spelling cases.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	folderMountFinalSpellingNFC = "zdj\u0119cia oma"
	folderMountFinalSpellingNFD = "zdje\u0328cia oma"
)

type folderMountFinalStoreRecord struct {
	WorkspaceID string            `json:"workspace_id"`
	Mounts      []workspace.Mount `json:"mounts,omitempty"`
}

func folderMountFinalRegisterBase(t *testing.T, home string, sandboxOn bool) {
	t.Helper()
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
}

func folderMountFinalToolAndCtx(t *testing.T, wsID, work string) (*ExecTool, context.Context) {
	t.Helper()
	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()

	execCtx := WithWorkspaceID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "agent-1"), wsID)
	execCtx = WithTurnID(WithTranscriptSessionID(execCtx, "session-1"), "turn-1")
	execCtx = WithTurnWorkspaceDir(execCtx, work)
	return tool, execCtx
}

func folderMountFinalSaveWorkspace(t *testing.T, home, wsID string) string {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: wsID, Name: "Folder Final Rows", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"agent-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err)
	return work
}

func newFolderMountFinalWorld(t *testing.T, storedName, mountName string, sandboxOn bool) folderMountNameShellWorld {
	t.Helper()
	home := t.TempDir()
	personRoot := t.TempDir()
	host := filepath.Join(personRoot, "person", storedName)
	require.NoError(t, os.MkdirAll(host, 0o755))
	outside := filepath.Join(personRoot, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))

	t.Setenv(config.EnvHome, home)
	folderMountFinalRegisterBase(t, home, sandboxOn)
	const wsID = "ws-folder-final"
	work := folderMountFinalSaveWorkspace(t, home, wsID)

	ctx := WithWorkspaceID(context.Background(), wsID)
	requestTool := NewRequestMountTool(home)
	requestRes := requestTool.Execute(ctx, map[string]any{
		"host_path": host,
		"reason":    "connected folder for final rows",
	})
	require.Falsef(t, requestRes.IsError, "request_mount for %q must succeed: %s", storedName, requestRes.ForLLM)

	resolvedHost, err := filepath.EvalSymlinks(host)
	require.NoError(t, err)
	mounts, ok := workspace.LoadMounts(home, wsID)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	require.Equalf(t, mountName, mounts[0].Name, "connected folder %q must be named %q", storedName, mountName)
	require.Equal(t, resolvedHost, mounts[0].HostPath)

	mountLink := filepath.Join(work, mountName)
	info, err := os.Lstat(mountLink)
	require.NoErrorf(t, err, "connected folder link must be at work/%s", mountName)
	require.Truef(t, info.Mode()&os.ModeSymlink != 0, "work/%s must be a symlink", mountName)
	target, err := os.Readlink(mountLink)
	require.NoError(t, err)
	require.Equal(t, resolvedHost, target)

	tool, execCtx := folderMountFinalToolAndCtx(t, wsID, work)
	return folderMountNameShellWorld{
		tool: tool, ctx: execCtx, home: home, work: work, host: resolvedHost,
		outside: outside, mountLink: mountLink,
	}
}

func newFolderMountFinalStoredWorld(t *testing.T, storedName, hostName string, sandboxOn bool) folderMountNameShellWorld {
	t.Helper()
	home := t.TempDir()
	personRoot := t.TempDir()
	host := filepath.Join(personRoot, "person", hostName)
	require.NoError(t, os.MkdirAll(host, 0o755))
	outside := filepath.Join(personRoot, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))

	resolvedHost, err := filepath.EvalSymlinks(host)
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)
	folderMountFinalRegisterBase(t, home, sandboxOn)
	const wsID = "ws-folder-final-old"
	work := folderMountFinalSaveWorkspace(t, home, wsID)

	storePath, err := workspace.MountStorePath(home, wsID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(storePath), 0o700))
	record, err := json.MarshalIndent(folderMountFinalStoreRecord{
		WorkspaceID: wsID,
		Mounts:      []workspace.Mount{{Name: storedName, HostPath: resolvedHost}},
	}, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(storePath, record, 0o600))

	mountLink := filepath.Join(work, storedName)
	require.NoError(t, os.Symlink(resolvedHost, mountLink))
	mounts, ok := workspace.LoadMounts(home, wsID)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	require.Equal(t, storedName, mounts[0].Name)
	require.Equal(t, resolvedHost, mounts[0].HostPath)

	tool, execCtx := folderMountFinalToolAndCtx(t, wsID, work)
	return folderMountNameShellWorld{
		tool: tool, ctx: execCtx, home: home, work: work, host: resolvedHost,
		outside: outside, mountLink: mountLink,
	}
}

func newFolderMountFinalBareWorld(t *testing.T, sandboxOn bool) folderMountNameShellWorld {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))

	t.Setenv(config.EnvHome, home)
	folderMountFinalRegisterBase(t, home, sandboxOn)
	const wsID = "ws-folder-final-bare"
	work := folderMountFinalSaveWorkspace(t, home, wsID)
	tool, execCtx := folderMountFinalToolAndCtx(t, wsID, work)
	return folderMountNameShellWorld{
		tool: tool, ctx: execCtx, home: home, work: work, outside: outside,
	}
}

func folderMountFinalExec(t *testing.T, w folderMountNameShellWorld, command, cwd string) *ToolResult {
	t.Helper()
	args := map[string]any{"command": command, "timeout_seconds": float64(20)}
	if cwd != "" {
		args["cwd"] = cwd
	}
	res := w.tool.ExecuteAsync(w.ctx, args, nil)
	require.NotNilf(t, res, "command returned no result: %s", command)
	return res
}

func folderMountFinalRequireTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skipf("not run: %s not found on this system (%v)", name, err)
	}
}

func folderMountFinalGitEnv() []string {
	env := append([]string{}, os.Environ()...)
	return append(env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
}

func folderMountFinalGitRun(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Env = folderMountFinalGitEnv()
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "git %v failed: %s", args, out)
}

func folderMountFinalInitGitRepo(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	folderMountFinalGitRun(t, "init", "-q", dir)
	folderMountFinalGitRun(t, "-C", dir, "config", "user.email", "folder-name-test@example.invalid")
	folderMountFinalGitRun(t, "-C", dir, "config", "user.name", "Folder Name Test")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("a\n"), 0o644))
	folderMountFinalGitRun(t, "-C", dir, "add", "keep.txt")
	folderMountFinalGitRun(t, "-C", dir, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init")
}

func folderMountFinalExactCommandPath(w folderMountNameShellWorld, commandName string) string {
	return filepath.Join(filepath.Dir(w.host), commandName)
}

func folderMountFinalExactCommand(path string) string {
	return `mkdir -p "` + path + `" && printf 'hallo' > "` + path + `/test1.txt"`
}
