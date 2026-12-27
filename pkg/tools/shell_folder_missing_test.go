//go:build linux

package tools

// A shell command that creates a file in a connected folder is allowed while
// the folder exists. When the folder is no longer on disk, or its place is a
// link whose target is missing, the command is refused and no file is created.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFolderNames_ConnectedFolderNoLongerExists(t *testing.T) {
	t.Setenv("TMPDIR", "")
	folderNamesClearBase(t, false)
	const folderName = "My Folder (1)"

	t.Run("present", func(t *testing.T) {
		w := folderNamesOpen(t, false, "data", folderName)
		file := filepath.Join(w.mount, "f")
		got := folderNamesMissingRun(t, w, file)
		if got.blocked || got.effect != "created" || folderNamesRefusedText(got.text) {
			t.Errorf("folder present: got blocked=%v effect=%s text=%s; want the file created",
				got.blocked, got.effect, got.text)
		}
		folderNamesMissingExists(t, file)
	})

	t.Run("removed", func(t *testing.T) {
		w := folderNamesOpen(t, false, "data", folderName)
		require.NoError(t, os.Remove(w.mount))
		file := filepath.Join(w.mount, "f")
		got := folderNamesMissingRun(t, w, file)
		if !got.blocked || got.effect != "absent" || !folderNamesRefusedText(got.text) {
			t.Errorf("folder removed: got blocked=%v effect=%s text=%s; want a refused command with the file absent",
				got.blocked, got.effect, got.text)
		}
		folderNamesMissingAbsent(t, file)
		folderNamesMissingAbsent(t, w.mount)
		folderNamesMissingEmptyDir(t, filepath.Dir(w.mount))
	})

	t.Run("missing-link-target", func(t *testing.T) {
		w := folderNamesOpen(t, false, "data", folderName)
		target := filepath.Join(w.outside, "missing-target")
		require.NoError(t, os.Remove(w.mount))
		require.NoError(t, os.Symlink(target, w.mount))
		file := filepath.Join(w.mount, "f")
		got := folderNamesMissingRun(t, w, file)
		if !got.blocked || got.effect != "absent" || !folderNamesRefusedText(got.text) {
			t.Errorf("folder place is a link to a missing target: got blocked=%v effect=%s text=%s; want a refused command with the file absent",
				got.blocked, got.effect, got.text)
		}
		folderNamesMissingAbsent(t, file)
		folderNamesMissingAbsent(t, target)
		link, err := os.Readlink(w.mount)
		require.NoError(t, err)
		if link != target {
			t.Errorf("link target is %s; want %s", link, target)
		}
		folderNamesMissingEmptyDir(t, w.outside)
	})
}

func folderNamesMissingRun(t *testing.T, w folderNamesWorld, file string) folderNamesOutcome {
	t.Helper()
	res := w.exec("touch " + folderNamesSingle(file))
	_, err := os.Lstat(file)
	effect := "absent"
	if err == nil {
		effect = "created"
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cannot inspect %s: %v", file, err)
	}
	return folderNamesFrom(res, effect)
}

func folderNamesMissingAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("path %s must stay absent (err=%v)", path, err)
	}
}

func folderNamesMissingExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("file %s was not created: %v", path, err)
	}
}

func folderNamesMissingEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	if len(entries) != 0 {
		t.Errorf("unexpected files in %s: %v", dir, entries)
	}
}
