//go:build !windows

package tools

// Issue #2305: "cd <name> && git …" in one plainly written folder name that
// exists and has its own git history runs through the real shell tool, from a
// start in the workspace and from a start in a connected folder. The commit
// really runs and is there afterwards. A real push with cwd set to a project
// folder in a connected folder also runs and the commit arrives.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
)

func gitCdRun2305(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "fixture: git %s in %s failed: %v\n%s", strings.Join(args, " "), dir, err, out)
	return string(out)
}

func gitCdRepo2305(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	gitCdRun2305(t, dir, "init", "-q", "-b", "main", ".")
	gitCdRun2305(t, dir, "config", "user.email", "fixture@example.invalid")
	gitCdRun2305(t, dir, "config", "user.name", "Fixture")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "staged.txt"), []byte("x\n"), 0o600))
	gitCdRun2305(t, dir, "add", "staged.txt")
}

func TestBash_GitCdFolder_2305_S44_Commit(t *testing.T) {
	f := newBashMountCWDFixture(t, false)
	f.tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	f.tool.approvalGrants = security.NewApprovalGrantStore()
	require.NoError(t, sandbox.ProtectRepoWorkdir(f.workDir))
	t.Cleanup(func() { sandbox.UnprotectRepoWorkdir(f.workDir) })
	ctx := WithTurnID(WithTranscriptSessionID(f.ctx, "session-1"), "turn-1")
	startDir := filepath.Join(f.mountRoot, "start")

	for _, row := range []struct {
		name    string
		dir     string
		command string
		args    map[string]any
	}{
		{
			name:    "start_in_the_workspace",
			dir:     filepath.Join(f.workDir, "my-project"),
			command: "cd my-project && git commit -m x",
			args:    map[string]any{"command": "cd my-project && git commit -m x"},
		},
		{
			name:    "start_in_a_connected_folder",
			dir:     filepath.Join(startDir, "project"),
			command: "cd project && git commit -m x",
			args:    map[string]any{"command": "cd project && git commit -m x", "cwd": startDir},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			gitCdRepo2305(t, row.dir)
			res := f.tool.Execute(ctx, row.args)
			require.NotNil(t, res)
			require.False(t, res.IsError, "bash refused %q: %s", row.command, res.ForLLM)
			got := strings.TrimSpace(gitCdRun2305(t, row.dir, "log", "-1", "--pretty=%s"))
			require.Equal(t, "x", got, "the commit command %q must really run and be there", row.command)
		})
	}

	t.Run("push_with_cwd_in_a_connected_folder", func(t *testing.T) {
		pushDir := filepath.Join(startDir, "push-project")
		gitCdRepo2305(t, pushDir)
		gitCdRun2305(t, pushDir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
			"commit", "-q", "-m", "push fixture")
		before := strings.TrimSpace(gitCdRun2305(t, pushDir, "rev-parse", "HEAD"))
		bare := filepath.Join(t.TempDir(), "remote.git")
		gitCdRun2305(t, filepath.Dir(bare), "init", "-q", "--bare", bare)
		gitCdRun2305(t, pushDir, "remote", "add", "origin", bare)
		res := f.tool.Execute(ctx, map[string]any{
			"command": "git push origin main",
			"cwd":     pushDir,
		})
		require.NotNil(t, res)
		require.False(t, res.IsError, "bash refused git push with cwd %s: %s", pushDir, res.ForLLM)
		arrived := strings.TrimSpace(gitCdRun2305(t, filepath.Dir(bare), "--git-dir", bare, "rev-parse", "refs/heads/main"))
		require.Equal(t, before, arrived, "the pushed commit must arrive in the bare repository")
	})
}
