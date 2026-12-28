package browser

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// The working folder's downloads/ becomes a link to another folder while a file is
// being saved, and stays one: the agent hears that nothing was saved, nothing ever
// lies in the other folder, and no file is left in the first one.
func TestDownloadInDataFolder_FolderReplacedWhileSaving(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a special right on Windows")
	}
	for _, tc := range []struct {
		name                 string
		apart, noLinks, late bool
	}{
		{name: "before the name"},
		{name: "after the name", late: true},
		{name: "another disk, before the name", apart: true},
		{name: "another disk, after the name", apart: true, late: true},
		{name: "a disk without links, before the name", apart: true, noLinks: true},
		{name: "a disk without links, after the name", apart: true, noLinks: true, late: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFinishedDownload(t, "")
			elsewhere, aside := t.TempDir(), f.folder+"-before"
			replaced := 0
			around := func(give func() error) error {
				replace := func() {
					replaced++
					require.NoError(t, os.Rename(f.folder, aside))
					require.NoError(t, os.Symlink(elsewhere, f.folder))
				}
				if !tc.late {
					replace()
				}
				err := give()
				if tc.late {
					replace()
				}
				require.Empty(t, parityListDir(t, elsewhere), "right after the step")
				return err
			}
			if tc.apart {
				otherDisk(t, func(step, _ string) error {
					if tc.noLinks && step == "link" {
						return os.ErrInvalid
					}
					return nil
				})
			}
			staged, link, rename := linkStaged, linkFile, renameFile
			t.Cleanup(func() { linkStaged, linkFile, renameFile = staged, link, rename })
			switch {
			case !tc.apart:
				linkStaged = func(from string, folder *os.Root, to string) error {
					return around(func() error { return staged(from, folder, to) })
				}
			case !tc.noLinks:
				linkFile = func(folder *os.Root, from, to string) error {
					return around(func() error { return link(folder, from, to) })
				}
			default:
				renameFile = func(folder *os.Root, from, to string) error {
					return around(func() error { return rename(folder, from, to) })
				}
			}
			answer, failed := f.save(t)
			require.Equal(t, 1, replaced)
			require.True(t, failed, answer)
			require.Contains(t, answer, "Nothing was saved.")
			require.Empty(t, parityListDir(t, elsewhere))
			require.Empty(t, parityListDir(t, aside))
			require.Empty(t, parityListDir(t, f.staging))
		})
	}
}

// The other folder has a file with the same name: it is not taken for the download.
func TestDownloadInDataFolder_AnotherFileOfThatNameIsNotTheDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a special right on Windows")
	}
	f := newFinishedDownload(t, "")
	inside := filepath.Join(filepath.Dir(f.folder), "other")
	require.NoError(t, os.MkdirAll(inside, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(inside, "report.csv"), []byte("not ours"), 0o600))
	afterNaming(t, func(string) {
		require.NoError(t, os.Rename(f.folder, f.folder+"-before"))
		require.NoError(t, os.Symlink("other", f.folder))
	})
	answer, failed := f.save(t)
	require.True(t, failed, answer)
	require.Contains(t, answer, "Nothing was saved.")
	require.Empty(t, parityListDir(t, f.folder+"-before"))
	require.Equal(t, "not ours", string(parityReadFile(t, filepath.Join(inside, "report.csv"))))
}

// On a disk without links somebody else takes the name in the last moment.
func TestDownloadToAnotherDisk_WithoutLinksNeverOverwrites(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows can't rename to a free name in one step")
	}
	staged, owner, folder := stagedReport(t)
	first := true
	otherDisk(t, func(step, to string) error {
		if step == "link" {
			return os.ErrInvalid
		}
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

// The way for systems that can't rename to a free name in one step.
func TestRenameOverEmpty(t *testing.T) {
	place := t.TempDir()
	folder, err := os.OpenRoot(place)
	require.NoError(t, err)
	defer folder.Close()
	require.NoError(t, folder.WriteFile("hidden", []byte("the whole file"), 0o600))
	require.NoError(t, folder.WriteFile("taken", []byte("not ours"), 0o600))

	require.ErrorIs(t, renameOverEmpty(folder, "hidden", "taken"), os.ErrExist)
	require.Equal(t, "not ours", string(parityReadFile(t, filepath.Join(place, "taken"))))
	require.NoError(t, renameOverEmpty(folder, "hidden", "free"))
	require.Equal(t, "the whole file", string(parityReadFile(t, filepath.Join(place, "free"))))
	require.ElementsMatch(t, []string{"free", "taken"}, parityListDir(t, place))
}
