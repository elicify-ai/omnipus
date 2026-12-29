package browser

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// otherDisk makes every folder a disk of its own: a file can't be linked or
// renamed into another folder. inFolder sees each attempt inside one folder first
// and may refuse it.
func otherDisk(t *testing.T, inFolder func(step, to string) error) {
	t.Helper()
	staged, link, rename := linkStaged, linkFile, renameFile
	t.Cleanup(func() { linkStaged, linkFile, renameFile = staged, link, rename })
	linkStaged = func(from string, folder *os.Root, to string) error {
		return &os.LinkError{Op: "link", Old: from, New: to, Err: errors.New("another disk")}
	}
	act := func(step string, inside func(folder *os.Root, from, to string) error) func(folder *os.Root, from, to string) error {
		return func(folder *os.Root, from, to string) error {
			if err := inFolder(step, filepath.Join(folder.Name(), to)); err != nil {
				return err
			}
			return inside(folder, from, to)
		}
	}
	linkFile, renameFile = act("link", link), act("rename", rename)
}

// stagedReport returns a complete download, whose it is, and the folder it goes to.
func stagedReport(t *testing.T) (staged string, owner *downloadOwner, folder string) {
	t.Helper()
	ownDataFolder(t)
	home := t.TempDir()
	staged = filepath.Join(t.TempDir(), "guid")
	require.NoError(t, os.WriteFile(staged, []byte("the whole file"), 0o600))
	owner = &downloadOwner{ctx: context.Background(), scope: turnScope{files: fileAccess{agentHome: home, restrict: true}}}
	return staged, owner, filepath.Join(home, downloadsFolder)
}

func TestDownloadToAnotherDisk_NameAppearsOnlyWithTheWholeFile(t *testing.T) {
	staged, owner, folder := stagedReport(t)
	named := 0
	otherDisk(t, func(_, to string) error {
		named++
		require.NoFileExists(t, to, "the name is there although the file is not")
		for _, name := range parityListDir(t, folder) {
			require.True(t, strings.HasPrefix(name, "."), "%s can be seen before the file is complete", name)
			require.Equal(t, "the whole file", string(parityReadFile(t, filepath.Join(folder, name))))
		}
		return nil
	})
	path, size, err := moveToDownloads(owner, staged, "report.csv")
	require.NoError(t, err)
	require.Equal(t, 1, named, "the copy got its name in one step")
	require.Equal(t, "downloads/report.csv", path)
	require.EqualValues(t, len("the whole file"), size)
	require.Equal(t, []string{"report.csv"}, parityListDir(t, folder), "no hidden copy stays")
	require.Equal(t, "the whole file", string(parityReadFile(t, filepath.Join(folder, "report.csv"))))
}

// Somebody else takes the name while the file is being copied.
func TestDownloadToAnotherDisk_NeverOverwrites(t *testing.T) {
	staged, owner, folder := stagedReport(t)
	first := true
	otherDisk(t, func(_, to string) error {
		if first {
			first = false
			return os.WriteFile(to, []byte("not ours"), 0o600)
		}
		return nil
	})
	path, _, err := moveToDownloads(owner, staged, "report.csv")
	require.NoError(t, err)
	require.Equal(t, "downloads/report (1).csv", path)
	require.Equal(t, "not ours", string(parityReadFile(t, filepath.Join(folder, "report.csv"))))
	require.Equal(t, "the whole file", string(parityReadFile(t, filepath.Join(folder, "report (1).csv"))))
	require.Len(t, parityListDir(t, folder), 2, "no hidden copy stays")
}

func TestDownloadToAnotherDisk_FailureLeavesNothing(t *testing.T) {
	staged, owner, folder := stagedReport(t)
	broken := errors.New("the disk broke")
	otherDisk(t, func(string, string) error { return broken })
	_, _, err := moveToDownloads(owner, staged, "report.csv")
	require.ErrorIs(t, err, broken)
	require.Empty(t, parityListDir(t, folder))
}

// Some disks know no links at all.
func TestDownloadToAnotherDisk_WithoutLinks(t *testing.T) {
	staged, owner, folder := stagedReport(t)
	require.NoError(t, os.MkdirAll(folder, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "report.csv"), []byte("old"), 0o600))
	otherDisk(t, func(step, to string) error {
		if step == "link" {
			return &fs.PathError{Op: step, Path: to, Err: errors.New("no links here")}
		}
		return nil
	})
	path, _, err := moveToDownloads(owner, staged, "report.csv")
	require.NoError(t, err)
	require.Equal(t, "downloads/report (1).csv", path)
	require.Equal(t, "old", string(parityReadFile(t, filepath.Join(folder, "report.csv"))))
	require.Equal(t, "the whole file", string(parityReadFile(t, filepath.Join(folder, "report (1).csv"))))
	require.Len(t, parityListDir(t, folder), 2, "no hidden copy stays")
}

func TestDownloadToAnotherDisk_FromARealPage(t *testing.T) {
	otherDisk(t, func(string, string) error { return nil }) // first, so that it ends after the browser
	ownDataFolder(t)
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#export")
	require.False(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, "downloads/report.csv")
	folder := filepath.Join(home, "downloads")
	require.Equal(t, []string{"report.csv"}, parityListDir(t, folder))
	require.Equal(t, browserpages.ExportCSVBody, string(parityReadFile(t, filepath.Join(folder, "report.csv"))))
}
