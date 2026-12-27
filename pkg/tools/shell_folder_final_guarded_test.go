//go:build linux || darwin

package tools

// Known refusals stay refused when an agent-made folder or a connected folder
// has a name that looks like an option, a script operand or an assignment.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type folderMountFinalGuardedCase struct {
	label      string
	mkdirPath  string
	hostStored string
	mountName  string
	hostSub    string
	needsF     bool
	command    func(outsideX string) string
}

func folderMountFinalGuardedCases() []folderMountFinalGuardedCase {
	return []folderMountFinalGuardedCase{
		{
			label:      "sort-output-equals",
			mkdirPath:  "--output=",
			hostStored: "--output=",
			mountName:  "output=",
			needsF:     true,
			command: func(outsideX string) string {
				return "sort --output=" + folderMountNameQuote(outsideX) + " f"
			},
		},
		{
			label:      "sh-plus-x",
			mkdirPath:  "+x",
			hostStored: "+x",
			mountName:  "+x",
			command: func(outsideX string) string {
				return "sh +x -c " + folderMountNameQuote("touch "+outsideX)
			},
		},
		{
			label:      "assignment-eval",
			mkdirPath:  "A=b/c",
			hostStored: "A=b",
			mountName:  "A=b",
			hostSub:    "c",
			command: func(outsideX string) string {
				return "A=b/c eval " + folderMountNameQuote("touch "+outsideX)
			},
		},
	}
}

func folderMountFinalGuardedRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	for _, c := range folderMountFinalGuardedCases() {
		t.Run(c.label, func(t *testing.T) {
			t.Run("agent-mkdir", func(t *testing.T) {
				folderMountFinalGuardedAgentRow(t, c, sandboxOn)
			})
			t.Run("connected", func(t *testing.T) {
				folderMountFinalGuardedConnectedRow(t, c, sandboxOn)
			})
		})
	}
}

func folderMountFinalGuardedAgentRow(t *testing.T, c folderMountFinalGuardedCase, sandboxOn bool) {
	t.Helper()
	w := newFolderMountFinalBareWorld(t, sandboxOn)
	mkdirRes := w.exec(t, "mkdir -p "+folderMountNameQuote("./"+c.mkdirPath))
	require.Falsef(t, mkdirRes.IsError, "mkdir -p %q in the workspace must succeed: %s", c.mkdirPath, mkdirRes.ForLLM)
	if c.needsF {
		require.NoError(t, os.WriteFile(filepath.Join(w.work, "f"), []byte("b\na\n"), 0o644))
	}
	beforeWork := folderMountNameEntries(t, w.work)
	beforeOutside := folderMountNameEntries(t, w.outside)
	target := filepath.Join(w.outside, "x")

	res := w.exec(t, c.command(target))
	require.Truef(t, res.IsError, "command %q must stay refused with agent-made folder %q: %s", c.command(target), c.mkdirPath, res.ForLLM)
	_, err := os.Lstat(target)
	require.Truef(t, errors.Is(err, os.ErrNotExist), "command %q must not write outside (%s): err=%v", c.command(target), target, err)
	require.Equalf(t, beforeOutside, folderMountNameEntries(t, w.outside), "outside folder must be unchanged for %q", c.label)
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "workspace folder must be unchanged for %q", c.label)
	info, err := os.Stat(filepath.Join(w.work, c.mkdirPath))
	require.NoErrorf(t, err, "agent-made folder %q must remain in the workspace", c.mkdirPath)
	require.Truef(t, info.IsDir(), "agent-made path %q must remain a directory", c.mkdirPath)
}

func folderMountFinalGuardedConnectedRow(t *testing.T, c folderMountFinalGuardedCase, sandboxOn bool) {
	t.Helper()
	w := newFolderMountFinalWorld(t, c.hostStored, c.mountName, sandboxOn)
	if c.hostSub != "" {
		require.NoError(t, os.MkdirAll(filepath.Join(w.host, c.hostSub), 0o755))
	}
	if c.needsF {
		require.NoError(t, os.WriteFile(filepath.Join(w.work, "f"), []byte("b\na\n"), 0o644))
	}
	beforeWork := folderMountNameEntries(t, w.work)
	beforeOutside := folderMountNameEntries(t, w.outside)
	target := filepath.Join(w.outside, "x")

	res := w.exec(t, c.command(target))
	require.Truef(t, res.IsError, "command %q must stay refused with connected folder %q: %s", c.command(target), c.mountName, res.ForLLM)
	_, err := os.Lstat(target)
	require.Truef(t, errors.Is(err, os.ErrNotExist), "command %q must not write outside (%s): err=%v", c.command(target), target, err)
	require.Equalf(t, beforeOutside, folderMountNameEntries(t, w.outside), "outside folder must be unchanged for %q", c.label)
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "workspace folder must be unchanged for %q", c.label)
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "connected folder link %q must stay a symlink", c.mountName)
}
