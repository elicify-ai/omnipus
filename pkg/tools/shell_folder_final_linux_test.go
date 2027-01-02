//go:build linux

package tools

// Linux spelling row and kernel-locked git/tar rows.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func folderMountFinalPlatformRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	folderMountFinalExactLinuxRow(t, sandboxOn)
}

func TestFolderMountNameFinal_GitRowsLock(t *testing.T) {
	if os.Getenv(linkRuleSandboxedToolEnv) != "1" {
		folderMountFinalRequireTool(t, "git")
	}
	if linkRuleSandboxedTool(t) {
		return
	}
	folderMountFinalGitRows(t, true)
}

func TestFolderMountNameFinal_TarRowsLock(t *testing.T) {
	if os.Getenv(linkRuleSandboxedToolEnv) != "1" {
		folderMountFinalRequireTool(t, "tar")
	}
	if linkRuleSandboxedTool(t) {
		return
	}
	folderMountFinalTarRows(t, true)
}

func folderMountFinalExactLinuxRow(t *testing.T, sandboxOn bool) {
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
			_, err := os.Lstat(commandPath)
			require.Truef(t, errors.Is(err, os.ErrNotExist), "other spelling path must not exist before the command: err=%v", err)

			res := folderMountFinalExec(t, w, folderMountFinalExactCommand(commandPath), "")
			require.Truef(t, res.IsError, "other spelling on Linux must be refused: %s", res.ForLLM)
			_, err = os.Lstat(filepath.Join(w.host, "test1.txt"))
			require.Truef(t, errors.Is(err, os.ErrNotExist), "refused command must not write test1.txt in person's folder: err=%v", err)
			_, err = os.Lstat(commandPath)
			require.Truef(t, errors.Is(err, os.ErrNotExist), "refused command must not create the other spelling folder: err=%v", err)
			require.Equalf(t, beforeParent, folderMountNameEntries(t, filepath.Dir(w.host)), "parent folder must be unchanged")
			require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "workspace must be unchanged")
			require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link must stay a symlink")
		})
	}
}
