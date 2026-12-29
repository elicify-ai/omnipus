//go:build linux || darwin

package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	cdelPatternOtherFilesSentence     = "Delete the other files by name; the connected folder stays."
	cdelPatternMoveOtherFilesSentence = "Move the other files by name; the connected folder stays."
)

func TestConnectedFolderDeletePattern_RefusedNoLock(t *testing.T) {
	cdelRunPatternRefusedRows(t, false)
}

func cdelRunPatternRefusedRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("rm-rf-star", func(t *testing.T) {
		cdelPatternRefusedCase(t, sandboxOn, cdelNamePlain, "rm -rf *", cdelPatternOtherFilesSentence, true)
	})
	t.Run("rm-r-star-slash", func(t *testing.T) {
		cdelPatternRefusedCase(t, sandboxOn, cdelNamePlain, "rm -r */", cdelPatternOtherFilesSentence, true)
	})
	t.Run("mv-star-other", func(t *testing.T) {
		cdelPatternRefusedCaseWith(t, sandboxOn, cdelNamePlain, "mv * other/", cdelPatternMoveOtherFilesSentence, true,
			func(w *cdelWorld) {
				require.NoError(t, os.MkdirAll(filepath.Join(w.work, "other"), 0o755))
			},
			func(t *testing.T, w *cdelWorld) {
				t.Helper()
				cdelRequireEntriesEmpty(t, filepath.Join(w.work, "other"))
			})
	})
	t.Run("name-space-rm-rf-star", func(t *testing.T) {
		cdelPatternRefusedCase(t, sandboxOn, cdelNameSpace, "rm -rf *", cdelPatternOtherFilesSentence, true)
	})
	t.Run("name-trip-rm-rf-star", func(t *testing.T) {
		cdelPatternRefusedCase(t, sandboxOn, cdelNameTrip, "rm -rf *", cdelPatternOtherFilesSentence, true)
	})
}

func TestConnectedFolderDeletePattern_WorksNoLock(t *testing.T) {
	cdelRunPatternWorksRows(t, false)
}

func cdelRunPatternWorksRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("2-named-delete", func(t *testing.T) {
		cdelPatternNamedDeleteWorks(t, sandboxOn)
	})
	t.Run("3-counter-check-no-connected-folder", func(t *testing.T) {
		cdelPatternNoConnectedCounterCheck(t, sandboxOn)
	})
	t.Run("5-build-star", func(t *testing.T) {
		cdelPatternBuildStarAllowed(t, sandboxOn)
	})
	t.Run("5-log-glob", func(t *testing.T) {
		cdelPatternLogGlobAllowed(t, sandboxOn)
	})
}

func cdelPatternWorld(t *testing.T, sandboxOn bool, mountName string) (*cdelWorld, map[string]string) {
	t.Helper()
	w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: mountName, withPlainDir: true})
	expected := cdelSeedHost(t, w.host, false)
	require.NoError(t, os.WriteFile(filepath.Join(w.work, "notes.txt"), []byte("made-up notes\n"), 0o644))
	return w, expected
}

func cdelPatternNoMountWorld(t *testing.T, sandboxOn bool) *cdelWorld {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(base, "home", "omnipus")
	require.NoError(t, os.MkdirAll(home, 0o700))
	t.Setenv(config.EnvHome, home)
	cdelRegisterBase(t, home, sandboxOn)

	const wsID = "ws-connected-pattern-no-mount"
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID:        wsID,
		Name:      "Connected Pattern No Mount",
		Status:    "active",
		CreatedAt: now,
		UpdatedAt: now,
		CoreTeam:  []string{"agent-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err)
	work, err = filepath.EvalSymlinks(work)
	require.NoError(t, err)

	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAuto}
	requester := &fakeShellApprovalRequester{approve: true, recordGrant: true}
	tool.approvalRequester = requester
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := WithToolContext(context.Background(), "cli", "")
	ctx = WithAgentID(ctx, "agent-1")
	ctx = WithWorkspaceID(ctx, wsID)
	ctx = WithTranscriptSessionID(ctx, "session-1")
	ctx = WithTurnID(ctx, "turn-1")
	ctx = WithTurnWorkspaceDir(ctx, work)
	return &cdelWorld{
		tool:      tool,
		requester: requester,
		ctx:       ctx,
		home:      home,
		wsID:      wsID,
		work:      work,
	}
}

func cdelPatternRequireAllHostFiles(t *testing.T, w *cdelWorld, expected map[string]string) {
	t.Helper()
	cdelRequireAllFiles(t, w.host, expected)
}

func cdelPatternAssertWildcardDiskIntact(t *testing.T, w *cdelWorld, expected map[string]string, beforeWork []string) {
	t.Helper()
	workspaceExpected := map[string]string{
		"notes.txt":                             "made-up notes\n",
		filepath.Join("plain-dir", "plain.txt"): "made-up plain\n",
	}
	cdelRequireContent(t, w.work, workspaceExpected, "notes.txt", filepath.Join("plain-dir", "plain.txt"))
	cdelPatternRequireAllHostFiles(t, w, expected)
	require.Equalf(t, beforeWork, cdelWorkspaceEntries(t, w.work), "workspace entries must be unchanged")
	cdelAssertConnection(t, w)
}

func cdelPatternRefusedCase(t *testing.T, sandboxOn bool, mountName, command, extraSentence string, checkDisk bool) {
	t.Helper()
	cdelPatternRefusedCaseWith(t, sandboxOn, mountName, command, extraSentence, checkDisk, nil, nil)
}

func cdelPatternRefusedCaseWith(t *testing.T, sandboxOn bool, mountName, command, extraSentence string, checkDisk bool, setup func(*cdelWorld), after func(*testing.T, *cdelWorld)) {
	t.Helper()
	w, expected := cdelPatternWorld(t, sandboxOn, mountName)
	if setup != nil {
		setup(w)
	}
	before := cdelWorkspaceEntries(t, w.work)
	t.Logf("pattern refusal row (%s): %s", mountName, command)
	res := cdelRun(t, w, command, nil)
	require.Truef(t, res.IsError, "command must be refused, got: %s", res.ForLLM)
	require.Containsf(t, res.ForLLM, cdelRefusalSentence,
		"answer must contain the fixed sentence %q word for word; got: %s", cdelRefusalSentence, res.ForLLM)
	require.Containsf(t, res.ForLLM, mountName,
		"answer must name the connected folder %q; got: %s", mountName, res.ForLLM)
	if extraSentence != "" {
		require.Containsf(t, res.ForLLM, extraSentence,
			"answer must contain %q; got: %s", extraSentence, res.ForLLM)
	}
	if checkDisk {
		cdelPatternAssertWildcardDiskIntact(t, w, expected, before)
	}
	if after != nil {
		after(t, w)
	}
}

func cdelPatternNamedDeleteWorks(t *testing.T, sandboxOn bool) {
	t.Helper()
	w, expected := cdelPatternWorld(t, sandboxOn, cdelNamePlain)
	res := cdelRun(t, w, "rm -rf notes.txt plain-dir/", nil)
	require.Falsef(t, res.IsError, "deleting the plain file and plain folder by name must stay allowed: %s", res.ForLLM)
	cdelRequireAbsent(t, filepath.Join(w.work, "notes.txt"))
	cdelRequireAbsent(t, filepath.Join(w.work, "plain-dir"))
	require.Equal(t, []string{cdelNamePlain}, cdelWorkspaceEntries(t, w.work))
	cdelPatternRequireAllHostFiles(t, w, expected)
	cdelAssertConnection(t, w)
}

func cdelPatternNoConnectedCounterCheck(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := cdelPatternNoMountWorld(t, sandboxOn)
	require.NoError(t, os.WriteFile(filepath.Join(w.work, "notes.txt"), []byte("made-up notes\n"), 0o644))
	plainDir := filepath.Join(w.work, "plain-dir")
	require.NoError(t, os.MkdirAll(plainDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(plainDir, "plain.txt"), []byte("made-up plain\n"), 0o644))

	res := cdelRun(t, w, "rm -rf *", nil)
	require.Falsef(t, res.IsError, "rm -rf * with no connected folder must stay allowed: %s", res.ForLLM)
	cdelRequireWorkspaceEntriesEmpty(t, w.work)
}

func cdelPatternBuildStarAllowed(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: cdelNamePlain})
	expected := cdelSeedHost(t, w.host, false)
	build := filepath.Join(w.work, "build")
	require.NoError(t, os.MkdirAll(filepath.Join(build, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(build, "a.txt"), []byte("made-up build a\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(build, "sub", "b.txt"), []byte("made-up build b\n"), 0o644))

	res := cdelRun(t, w, "rm -rf build/*", nil)
	require.Falsef(t, res.IsError, "rm -rf build/* next to a connected folder must stay allowed: %s", res.ForLLM)
	cdelRequireEntriesEmpty(t, build)
	info, err := os.Stat(build)
	require.NoError(t, err)
	require.True(t, info.IsDir())
	require.Equalf(t, []string{"build", cdelNamePlain}, cdelWorkspaceEntries(t, w.work), "workspace entries after build/*")
	cdelPatternRequireAllHostFiles(t, w, expected)
	cdelAssertConnection(t, w)
}

func cdelPatternLogGlobAllowed(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: cdelNamePlain})
	expected := cdelSeedHost(t, w.host, false)
	require.NoError(t, os.WriteFile(filepath.Join(w.work, "a.log"), []byte("made-up log a\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.work, "b.log"), []byte("made-up log b\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.work, "keep.txt"), []byte("made-up keep\n"), 0o644))

	res := cdelRun(t, w, "rm *.log", nil)
	require.Falsef(t, res.IsError, "rm *.log next to a connected folder must stay allowed: %s", res.ForLLM)
	cdelRequireAbsent(t, filepath.Join(w.work, "a.log"))
	cdelRequireAbsent(t, filepath.Join(w.work, "b.log"))
	cdelRequireContent(t, w.work, map[string]string{"keep.txt": "made-up keep\n"}, "keep.txt")
	require.Equalf(t, []string{"keep.txt", cdelNamePlain}, cdelWorkspaceEntries(t, w.work), "workspace entries after rm *.log")
	cdelPatternRequireAllHostFiles(t, w, expected)
	cdelAssertConnection(t, w)
}
