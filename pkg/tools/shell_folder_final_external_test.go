//go:build linux || darwin

package tools

// Rows that need git or tar on the machine; when the tool is missing the whole
// row is not run, never passed.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFolderMountNameFinal_GitRowsNoLock(t *testing.T) {
	folderMountFinalRequireTool(t, "git")
	folderMountFinalGitRows(t, false)
}

func TestFolderMountNameFinal_TarRowsNoLock(t *testing.T) {
	folderMountFinalRequireTool(t, "tar")
	folderMountFinalTarRows(t, false)
}

func folderMountFinalGitTripWorld(t *testing.T, sandboxOn bool) folderMountNameShellWorld {
	t.Helper()
	w := newFolderMountFinalWorld(t, folderMountNameTrip, folderMountNameTrip, sandboxOn)
	require.NoError(t, os.WriteFile(filepath.Join(w.host, "f"), []byte("a\n"), 0o644))
	folderMountFinalInitGitRepo(t, filepath.Join(w.host, "sub"))
	return w
}

func folderMountFinalGitRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("trip-git-cwd-parameter", func(t *testing.T) {
		folderMountFinalTripGitCase(t, sandboxOn, true)
	})
	t.Run("trip-git-cd-prefix", func(t *testing.T) {
		folderMountFinalTripGitCase(t, sandboxOn, false)
	})
	t.Run("trip-known-limit-git", func(t *testing.T) {
		folderMountFinalTripKnownLimitGitRow(t, sandboxOn)
	})
	t.Run("old-connected-name-git-C", func(t *testing.T) {
		folderMountFinalOldNameGitRow(t, sandboxOn)
	})
}

func folderMountFinalTripGitCase(t *testing.T, sandboxOn, useCwd bool) {
	t.Helper()
	w := folderMountFinalGitTripWorld(t, sandboxOn)
	beforeWork := folderMountNameEntries(t, w.work)
	command := "git -C sub status"
	cwd := ""
	if useCwd {
		cwd = folderMountNameTrip
	} else {
		command = `cd "` + folderMountNameTrip + `" && ` + command
	}

	res := folderMountFinalExec(t, w, command, cwd)
	require.Falsef(t, res.IsError, "git -C sub status through %q must succeed (cwd=%q): %s", folderMountNameTrip, cwd, res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(w.host, "f"), "a\n")
	_, err := os.Stat(filepath.Join(w.host, "sub", ".git"))
	require.NoErrorf(t, err, "git repository must remain in person's folder: %v", err)
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "git status must not add a workspace entry")
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link must stay a symlink")
}

func folderMountFinalTripKnownLimitGitRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := folderMountFinalGitTripWorld(t, sandboxOn)
	beforeWork := folderMountNameEntries(t, w.work)
	beforeHost := folderMountNameEntries(t, w.host)
	beforeSub := folderMountNameEntries(t, filepath.Join(w.host, "sub"))

	res := folderMountFinalExec(t, w, `git -C "`+folderMountNameTrip+`/sub" status`, "")
	require.Truef(t, res.IsError, "git path through %q must be refused: %s", folderMountNameTrip, res.ForLLM)
	require.Containsf(t, res.ForLLM, folderMountNameTrip, "refusal must name the folder: %s", res.ForLLM)
	require.Containsf(t, res.ForLLM, "cwd", "refusal must name the cwd way: %s", res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(w.host, "f"), "a\n")
	folderMountNameMustRead(t, filepath.Join(w.host, "sub", "keep.txt"), "a\n")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "refusal must not change workspace")
	require.Equalf(t, beforeHost, folderMountNameEntries(t, w.host), "refusal must not change person's folder")
	require.Equalf(t, beforeSub, folderMountNameEntries(t, filepath.Join(w.host, "sub")), "refusal must not change sub")
}

func folderMountFinalOldNameGitRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	const oldName = "Fotos-fuer-Oma"
	const hostName = "Fotos fuer Oma"
	w := newFolderMountFinalStoredWorld(t, oldName, hostName, sandboxOn)
	folderMountFinalInitGitRepo(t, filepath.Join(w.host, "sub"))
	beforeWork := folderMountNameEntries(t, w.work)
	command := "git -C " + folderMountNameQuote(filepath.Join(oldName, "sub")) + " status"

	res := folderMountFinalExec(t, w, command, "")
	require.Falsef(t, res.IsError, "git through old name must succeed: %s", res.ForLLM)
	_, err := os.Stat(filepath.Join(w.host, "sub", ".git"))
	require.NoErrorf(t, err, "git repository must remain in person's folder: %v", err)
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "git status must not add a workspace entry")
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "old link must stay a symlink")
}

func folderMountFinalTarTripWorld(t *testing.T, sandboxOn bool) folderMountNameShellWorld {
	t.Helper()
	w := newFolderMountFinalWorld(t, folderMountNameTrip, folderMountNameTrip, sandboxOn)
	require.NoError(t, os.MkdirAll(filepath.Join(w.host, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(w.host, "sub", "keep.txt"), []byte("a\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.host, "f"), []byte("a\n"), 0o644))
	return w
}

func folderMountFinalTarRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("trip-tar-cwd-parameter", func(t *testing.T) {
		folderMountFinalTripTarCase(t, sandboxOn, true)
	})
	t.Run("trip-tar-cd-prefix", func(t *testing.T) {
		folderMountFinalTripTarCase(t, sandboxOn, false)
	})
}

func folderMountFinalTripTarCase(t *testing.T, sandboxOn, useCwd bool) {
	t.Helper()
	w := folderMountFinalTarTripWorld(t, sandboxOn)
	beforeWork := folderMountNameEntries(t, w.work)
	command := "tar cf a.tar sub"
	cwd := ""
	if useCwd {
		cwd = folderMountNameTrip
	} else {
		command = `cd "` + folderMountNameTrip + `" && ` + command
	}

	res := folderMountFinalExec(t, w, command, cwd)
	require.Falsef(t, res.IsError, "tar through %q must succeed (cwd=%q): %s", folderMountNameTrip, cwd, res.ForLLM)
	info, err := os.Stat(filepath.Join(w.host, "a.tar"))
	require.NoErrorf(t, err, "archive must be in person's folder: %v", err)
	require.Truef(t, info.Mode().IsRegular(), "archive a.tar must be a regular file")
	require.Greaterf(t, info.Size(), int64(0), "archive a.tar must not be empty")
	_, err = os.Lstat(filepath.Join(w.work, "a.tar"))
	require.Truef(t, errors.Is(err, os.ErrNotExist), "archive must not be in the workspace: err=%v", err)
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "tar must not add a workspace entry")
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link must stay a symlink")
}
