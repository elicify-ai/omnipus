//go:build linux || darwin

package tools

// Shell and file-tool rows for connected folder names in the final set.

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func folderMountFinalRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("trip-sed", func(t *testing.T) {
		folderMountFinalTripSedRow(t, sandboxOn)
	})
	t.Run("trip-known-limit-sed", func(t *testing.T) {
		folderMountFinalTripKnownLimitSedRow(t, sandboxOn)
	})
	t.Run("guard-stays-refused", func(t *testing.T) {
		folderMountFinalGuardedRows(t, sandboxOn)
	})
	t.Run("old-connected-name", func(t *testing.T) {
		folderMountFinalOldNameRows(t, sandboxOn)
	})
	t.Run("write-file-relative", func(t *testing.T) {
		folderMountFinalWriteFileRow(t, sandboxOn)
	})
	folderMountFinalPlatformRows(t, sandboxOn)
}

func folderMountFinalTripFixture(t *testing.T, sandboxOn bool) folderMountNameShellWorld {
	t.Helper()
	w := newFolderMountFinalWorld(t, folderMountNameTrip, folderMountNameTrip, sandboxOn)
	require.NoError(t, os.MkdirAll(filepath.Join(w.host, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(w.host, "sub", "f"), []byte("a\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.host, "f"), []byte("a\n"), 0o644))
	return w
}

func folderMountFinalTripSedRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("cwd-parameter", func(t *testing.T) {
		folderMountFinalTripSedCase(t, sandboxOn, true)
	})
	t.Run("cd-prefix", func(t *testing.T) {
		folderMountFinalTripSedCase(t, sandboxOn, false)
	})
}

// folderMountFinalSed uses each platform's in-place form without making a backup.
func folderMountFinalSed(target string) string {
	if runtime.GOOS == "darwin" {
		return `sed -i '' -e 's/a/b/' ` + target
	}
	return "sed -i s/a/b/ " + target
}

func folderMountFinalTripSedCase(t *testing.T, sandboxOn, useCwd bool) {
	t.Helper()
	w := folderMountFinalTripFixture(t, sandboxOn)
	beforeWork := folderMountNameEntries(t, w.work)
	command := folderMountFinalSed("sub/f")
	cwd := ""
	if useCwd {
		cwd = folderMountNameTrip
	} else {
		command = `cd "` + folderMountNameTrip + `" && ` + command
	}

	res := folderMountFinalExec(t, w, command, cwd)
	require.Falsef(t, res.IsError, "sed through %q must succeed (cwd=%q): %s", folderMountNameTrip, cwd, res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(w.host, "sub", "f"), "b\n")
	folderMountNameMustRead(t, filepath.Join(w.host, "f"), "a\n")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "sed must not add a workspace entry")
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link must stay a symlink")
}

func folderMountFinalTripKnownLimitSedRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := folderMountFinalTripFixture(t, sandboxOn)
	beforeWork := folderMountNameEntries(t, w.work)
	beforeHost := folderMountNameEntries(t, w.host)
	beforeSub := folderMountNameEntries(t, filepath.Join(w.host, "sub"))

	res := folderMountFinalExec(t, w, folderMountFinalSed(`"`+folderMountNameTrip+`/f"`), "")
	require.Truef(t, res.IsError, "sed path through %q must be refused: %s", folderMountNameTrip, res.ForLLM)
	require.Containsf(t, res.ForLLM, folderMountNameTrip, "refusal must name the folder: %s", res.ForLLM)
	require.Containsf(t, res.ForLLM, "cwd", "refusal must name the cwd way: %s", res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(w.host, "f"), "a\n")
	folderMountNameMustRead(t, filepath.Join(w.host, "sub", "f"), "a\n")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "refusal must not change workspace")
	require.Equalf(t, beforeHost, folderMountNameEntries(t, w.host), "refusal must not change person's folder")
	require.Equalf(t, beforeSub, folderMountNameEntries(t, filepath.Join(w.host, "sub")), "refusal must not change sub")
}

func folderMountFinalOldNameRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	const oldName = "Fotos-fuer-Oma"
	const hostName = "Fotos fuer Oma"
	t.Run("create", func(t *testing.T) {
		w := newFolderMountFinalStoredWorld(t, oldName, hostName, sandboxOn)
		beforeWork := folderMountNameEntries(t, w.work)
		command := "mkdir -p " + folderMountNameQuote(filepath.Join(oldName, "newdir"))
		res := folderMountFinalExec(t, w, command, "")
		require.Falsef(t, res.IsError, "create through old name must succeed: %s", res.ForLLM)
		info, err := os.Stat(filepath.Join(w.host, "newdir"))
		require.NoErrorf(t, err, "new folder must be in person's folder: %v", err)
		require.Truef(t, info.IsDir(), "newdir must be a directory")
		require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "create must not add a workspace entry")
		require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "old link must stay a symlink")
	})
	t.Run("write", func(t *testing.T) {
		w := newFolderMountFinalStoredWorld(t, oldName, hostName, sandboxOn)
		beforeWork := folderMountNameEntries(t, w.work)
		command := "printf written > " + folderMountNameQuote(filepath.Join(oldName, "written.txt"))
		res := folderMountFinalExec(t, w, command, "")
		require.Falsef(t, res.IsError, "write through old name must succeed: %s", res.ForLLM)
		folderMountNameMustRead(t, filepath.Join(w.host, "written.txt"), "written")
		require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "write must not add a workspace entry")
		require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "old link must stay a symlink")
	})
	t.Run("copy", func(t *testing.T) {
		w := newFolderMountFinalStoredWorld(t, oldName, hostName, sandboxOn)
		require.NoError(t, os.WriteFile(filepath.Join(w.host, "source.txt"), []byte("source"), 0o644))
		beforeWork := folderMountNameEntries(t, w.work)
		command := "cp " + folderMountNameQuote(filepath.Join(oldName, "source.txt")) + " " +
			folderMountNameQuote(filepath.Join(oldName, "copied.txt"))
		res := folderMountFinalExec(t, w, command, "")
		require.Falsef(t, res.IsError, "copy through old name must succeed: %s", res.ForLLM)
		folderMountNameMustRead(t, filepath.Join(w.host, "copied.txt"), "source")
		require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "copy must not add a workspace entry")
		require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "old link must stay a symlink")
	})
	t.Run("delete", func(t *testing.T) {
		w := newFolderMountFinalStoredWorld(t, oldName, hostName, sandboxOn)
		require.NoError(t, os.WriteFile(filepath.Join(w.host, "remove.txt"), []byte("gone"), 0o644))
		beforeWork := folderMountNameEntries(t, w.work)
		command := "rm " + folderMountNameQuote(filepath.Join(oldName, "remove.txt"))
		res := folderMountFinalExec(t, w, command, "")
		require.Falsef(t, res.IsError, "delete through old name must succeed: %s", res.ForLLM)
		_, err := os.Lstat(filepath.Join(w.host, "remove.txt"))
		require.Truef(t, errors.Is(err, os.ErrNotExist), "deleted file must be gone from person's folder: err=%v", err)
		require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "delete must not change workspace entries")
		require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "old link must stay a symlink")
	})
}

func folderMountFinalWriteFileRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := newFolderMountFinalWorld(t, folderMountNameFotosNFC, folderMountNameFotosNFC, sandboxOn)
	beforeWork := folderMountNameEntries(t, w.work)
	write := NewWriteFileTool(w.work, true)
	res := write.Execute(w.ctx, map[string]any{
		"path":      "Fotos f\u00fcr Oma/x.txt",
		"content":   "relative write",
		"overwrite": false,
	})
	require.Falsef(t, res.IsError, "write_file with relative connected folder path must succeed: %s", res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(w.host, "x.txt"), "relative write")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "write_file must not add a workspace folder")
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link must stay a symlink")
}
