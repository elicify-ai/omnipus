//go:build linux || darwin

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func cdelPreApprovalRefusedRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("rm-r-slash", func(t *testing.T) {
		opts := cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}
		cdelPreApprovalRefusedCase(t, sandboxOn, opts, nil, func(*cdelWorld) string {
			return "rm -rf photos/"
		}, nil)
	})
	t.Run("real-path", func(t *testing.T) {
		opts := cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}
		cdelPreApprovalRefusedCase(t, sandboxOn, opts, nil, func(w *cdelWorld) string {
			return "rm -rf " + cdelQuote(w.host+"/")
		}, nil)
	})
	t.Run("pattern", func(t *testing.T) {
		opts := cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk, withPlainDir: true}
		cdelPreApprovalRefusedCase(t, sandboxOn, opts, nil, func(*cdelWorld) string {
			return "rm -rf *"
		}, nil)
	})
	t.Run("cwd", func(t *testing.T) {
		opts := cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}
		makeSub := func(w *cdelWorld) {
			require.NoError(t, os.MkdirAll(filepath.Join(w.work, "sub"), 0o755))
		}
		cdelPreApprovalRefusedCase(t, sandboxOn, opts, makeSub, func(*cdelWorld) string {
			return "rm -rf ../photos/"
		}, func(*cdelWorld) map[string]any {
			return map[string]any{"cwd": "sub"}
		})
	})
}

func cdelPreApprovalRefusedCase(t *testing.T, sandboxOn bool, opts cdelOptions, setup func(*cdelWorld), build func(*cdelWorld) string, extra func(*cdelWorld) map[string]any) {
	t.Helper()
	w := cdelNewWorld(t, sandboxOn, opts)
	expected := cdelSeedHost(t, w.host, false)
	if setup != nil {
		setup(w)
	}
	before := cdelWorkspaceEntries(t, w.work)
	command := build(w)
	var extraArgs map[string]any
	if extra != nil {
		extraArgs = extra(w)
	}
	res := RefuseBeforeApproval(w.ctx, w.tool, cdelToolArgs(command, extraArgs))
	require.NotNilf(t, res, "RefuseBeforeApproval must refuse %q", command)
	cdelAssertRefusedIntact(t, w, res, expected, before)
}

func cdelPreApprovalAllowedRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("rm-rf-star-inside", func(t *testing.T) {
		opts := cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}
		w := cdelNewWorld(t, sandboxOn, opts)
		expected := cdelSeedHost(t, w.host, false)
		before := cdelWorkspaceEntries(t, w.work)
		res := RefuseBeforeApproval(w.ctx, w.tool, cdelToolArgs("rm -rf photos/*", nil))
		require.Nilf(t, res, "RefuseBeforeApproval must accept deleting inside the connected folder, got: %v", res)
		cdelRequireAllFiles(t, w.host, expected)
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work), "workspace entries must be unchanged")
	})
	t.Run("build-star", func(t *testing.T) {
		opts := cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}
		w := cdelNewWorld(t, sandboxOn, opts)
		expected := cdelSeedHost(t, w.host, false)
		build := filepath.Join(w.work, "build")
		require.NoError(t, os.MkdirAll(filepath.Join(build, "sub"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(build, "a.txt"), []byte("made-up build a\n"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(build, "sub", "b.txt"), []byte("made-up build b\n"), 0o644))
		before := cdelWorkspaceEntries(t, w.work)
		res := RefuseBeforeApproval(w.ctx, w.tool, cdelToolArgs("rm -rf build/*", nil))
		require.Nilf(t, res, "RefuseBeforeApproval must accept deleting build contents, got: %v", res)
		cdelRequireContent(t, build, map[string]string{
			"a.txt":                       "made-up build a\n",
			filepath.Join("sub", "b.txt"): "made-up build b\n",
		}, "a.txt", filepath.Join("sub", "b.txt"))
		cdelRequireAllFiles(t, w.host, expected)
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work), "workspace entries must be unchanged")
	})
}
