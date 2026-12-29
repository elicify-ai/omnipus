//go:build darwin

package tools

// macOS spelling row and kernel-locked rows.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func folderMountFinalPlatformRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	folderMountFinalExactMacRow(t, sandboxOn)
}

func TestFolderMountNameDarwin_FinalRowsLock(t *testing.T) {
	runMacFolderSandbox(t, func(t *testing.T) {
		folderMountFinalRows(t, true)
	})
}

func TestFolderMountNameDarwin_FinalGitRowsLock(t *testing.T) {
	runMacFolderSandbox(t, func(t *testing.T) {
		folderMountFinalRequireTool(t, "git")
		folderMountFinalGitRows(t, true)
	})
}

func TestFolderMountNameDarwin_FinalTarRowsLock(t *testing.T) {
	runMacFolderSandbox(t, func(t *testing.T) {
		folderMountFinalRequireTool(t, "tar")
		folderMountFinalTarRows(t, true)
	})
}

func folderMountFinalExactMacRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	cases := []struct {
		label, stored, command string
	}{
		{"stored-letter-mark-command-one", folderMountFinalSpellingNFD, folderMountFinalSpellingNFC},
		{"stored-one-command-letter-mark", folderMountFinalSpellingNFC, folderMountFinalSpellingNFD},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			w := newFolderMountFinalWorld(t, c.stored, folderMountFinalSpellingNFC, sandboxOn)
			commandPath := folderMountFinalExactCommandPath(w, c.command)
			beforeParent := folderMountNameEntries(t, filepath.Dir(w.host))
			beforeWork := folderMountNameEntries(t, w.work)

			res := folderMountFinalExec(t, w, folderMountFinalExactCommand(commandPath), "")
			require.Falsef(t, res.IsError, "macOS spelling alias must work: %s", res.ForLLM)
			folderMountNameMustRead(t, filepath.Join(w.host, "test1.txt"), "hallo")
			infoStored, err := os.Stat(w.host)
			require.NoError(t, err)
			infoCommand, err := os.Stat(commandPath)
			require.NoError(t, err)
			require.Truef(t, os.SameFile(infoStored, infoCommand), "macOS must treat both spellings as one folder")
			require.Equalf(t, beforeParent, folderMountNameEntries(t, filepath.Dir(w.host)), "parent folder must be unchanged")
			require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "workspace must be unchanged")
			require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link must stay a symlink")
		})
	}
}
