package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// madeFolder returns a working folder that holds made/notes with the text "one".
func madeFolder(t *testing.T) (policy fspolicy.FSPolicy, notes string) {
	t.Helper()
	work := t.TempDir()
	notes = filepath.Join(work, "made", "notes")
	require.NoError(t, os.MkdirAll(filepath.Dir(notes), 0o755))
	require.NoError(t, os.WriteFile(notes, []byte("one"), 0o600))
	return confinedPolicy(t, work), notes
}

func writeHandle(t *testing.T, policy fspolicy.FSPolicy, path string) *PathHandle {
	t.Helper()
	handle, err := ResolvePath(context.Background(), policy, "test", "", FSOpWrite, path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = handle.Close() })
	return handle
}

func TestPathHandle_OpenAppendAddsToTheEnd(t *testing.T) {
	policy, notes := madeFolder(t)
	handle := writeHandle(t, policy, "made/notes")
	file, err := handle.OpenAppend()
	require.NoError(t, err)
	require.NoError(t, handle.Close(), "the file stays usable without the handle")
	_, err = file.WriteString(" two")
	require.NoError(t, err)
	require.NoError(t, file.Close())
	content, err := os.ReadFile(notes)
	require.NoError(t, err)
	require.Equal(t, "one two", string(content))

	_, err = writeHandle(t, policy, "made/missing").OpenAppend()
	require.ErrorIs(t, err, os.ErrNotExist, "it makes no file")
}

func TestPathHandle_RemoveTakesAFileAndOnlyAnEmptyFolder(t *testing.T) {
	policy, notes := madeFolder(t)
	require.Error(t, writeHandle(t, policy, "made").Remove())
	require.FileExists(t, notes, "a folder with a file in it stays")
	require.NoError(t, writeHandle(t, policy, "made/notes").Remove())
	require.NoFileExists(t, notes)
	require.NoError(t, writeHandle(t, policy, "made").Remove())
	require.NoDirExists(t, filepath.Dir(notes))
}

// The folder becomes a link to somewhere else after the check.
func TestPathHandle_DoesNotFollowASwappedFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a special right on Windows")
	}
	for name, use := range map[string]func(*PathHandle) error{
		"open to append": func(h *PathHandle) error {
			file, err := h.OpenAppend()
			if err == nil {
				_, err = file.WriteString("added")
				return errors.Join(err, file.Close())
			}
			return err
		},
		"remove": (*PathHandle).Remove,
	} {
		t.Run(name, func(t *testing.T) {
			policy, notes := madeFolder(t)
			handle := writeHandle(t, policy, "made/notes")
			elsewhere := filepath.Join(t.TempDir(), "notes")
			require.NoError(t, os.WriteFile(elsewhere, []byte("not ours"), 0o600))
			require.NoError(t, os.RemoveAll(filepath.Dir(notes)))
			require.NoError(t, os.Symlink(filepath.Dir(elsewhere), filepath.Dir(notes)))

			require.Error(t, use(handle))
			content, err := os.ReadFile(elsewhere)
			require.NoError(t, err)
			require.Equal(t, "not ours", string(content))
		})
	}
}

func TestPathHandle_AppendAndRemoveRefuseReadersAndSkills(t *testing.T) {
	policy, notes := madeFolder(t)
	for name, tc := range map[string]struct {
		mark func(*PathHandle)
		want error
	}{
		"only reads":     {func(h *PathHandle) { h.readOnly = true }, ErrHandleReadOnly},
		"a skill change": {func(h *PathHandle) { h.skillWrite = &skillWriteTarget{} }, ErrCarveOut},
		"a skill folder": {func(h *PathHandle) { h.skillsWriteAudit = &skillsWriteAuditFields{} }, ErrCarveOut},
	} {
		t.Run(name, func(t *testing.T) {
			handle := writeHandle(t, policy, "made/notes")
			tc.mark(handle)
			_, err := handle.OpenAppend()
			require.ErrorIs(t, err, tc.want)
			require.ErrorIs(t, handle.Remove(), tc.want)
			_, err = handle.OpenFolder()
			require.ErrorIs(t, err, tc.want)
			require.FileExists(t, notes)
		})
	}
}

// The folder is opened once and stays that folder when its path leads elsewhere.
func TestPathHandle_OpenFolderStaysOnTheFolder(t *testing.T) {
	policy, notes := madeFolder(t)
	handle := writeHandle(t, policy, "made")
	folder, err := handle.OpenFolder()
	require.NoError(t, err)
	defer folder.Close()
	require.NoError(t, handle.Close(), "the folder stays usable without the handle")
	content, err := folder.ReadFile("notes")
	require.NoError(t, err)
	require.Equal(t, "one", string(content))
	if runtime.GOOS == "windows" {
		return // an open folder can't be renamed there
	}
	aside := filepath.Dir(notes) + "-before"
	require.NoError(t, os.Rename(filepath.Dir(notes), aside))
	require.NoError(t, os.Mkdir(filepath.Dir(notes), 0o755))
	require.NoError(t, folder.WriteFile("new", nil, 0o600))
	require.FileExists(t, filepath.Join(aside, "new"))
	require.NoFileExists(t, filepath.Join(filepath.Dir(notes), "new"))
}

// The folder became a link to somewhere else before it was opened.
func TestPathHandle_OpenFolderRefusesASwappedFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a special right on Windows")
	}
	policy, notes := madeFolder(t)
	handle := writeHandle(t, policy, "made")
	require.NoError(t, os.RemoveAll(filepath.Dir(notes)))
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Dir(notes)))
	_, err := handle.OpenFolder()
	require.Error(t, err)
}

// Reading is possible outside the working folder too, but such a folder is not opened.
func TestPathHandle_OpenFolderRefusesAFolderFoundForReading(t *testing.T) {
	policy, _ := madeFolder(t)
	handle, err := ResolvePath(context.Background(), policy, "test", "", FSOpRead, t.TempDir())
	require.NoError(t, err)
	defer handle.Close()
	folder, err := handle.OpenFolder()
	if err == nil {
		require.NoError(t, folder.Close())
	}
	require.ErrorIs(t, err, ErrOutsideScope)
}
