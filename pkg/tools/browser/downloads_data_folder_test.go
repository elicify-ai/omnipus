package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// ownDataFolder gives the test a data folder of its own, so that its result does
// not depend on what lies in the one of this machine.
func ownDataFolder(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	return home
}

// finishedDownload is a download that Chrome has completed in the staging folder of
// a browser with the default profile, which lies in the data folder like the
// working folder.
type finishedDownload struct {
	d               *downloads
	it              *download
	home            string
	staging, folder string
}

func newFinishedDownload(t *testing.T, profile string) *finishedDownload {
	t.Helper()
	f := &finishedDownload{home: ownDataFolder(t)}
	work := filepath.Join(f.home, "agents", "worker")
	require.NoError(t, os.MkdirAll(work, 0o755))
	m := newTestManagerWithFakeTabs(t)
	if profile == "" {
		require.Equal(t, filepath.Join(f.home, "browser", "profiles", "default"), m.cfg.ProfileDir)
	} else {
		m.cfg.ProfileDir = profile
	}
	f.d = downloadsOf(m)
	f.staging, f.folder = f.d.staging, filepath.Join(work, downloadsFolder)
	require.NoError(t, os.MkdirAll(f.staging, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(f.staging, "guid"), []byte("the whole file"), 0o600))
	scope := turnScope{
		mgr: m, key: testKey, home: testOwner, owner: testOwner, sid: testSessionID,
		files: fileAccess{agentHome: work, restrict: true},
	}
	f.it = &download{
		guid: "guid", name: "report.csv", tabSet: scope.sid, state: downloadComplete,
		owner: &downloadOwner{ctx: context.Background(), scope: scope},
	}
	f.d.items = append(f.d.items, f.it)
	return f
}

// save puts the file into the working folder and returns what a wait tells the agent.
func (f *finishedDownload) save(t *testing.T) (answer string, failed bool) {
	t.Helper()
	f.d.save(f.it)
	res := waitForDownloads(context.Background(), f.it.owner.scope, time.Second)
	return res.ForLLM, res.IsError
}

func (f *finishedDownload) requireSaved(t *testing.T) {
	t.Helper()
	answer, failed := f.save(t)
	require.False(t, failed, answer)
	require.Contains(t, answer, "downloads/report.csv")
	require.Equal(t, []string{"report.csv"}, parityListDir(t, f.folder))
	require.Equal(t, "the whole file", string(parityReadFile(t, filepath.Join(f.folder, "report.csv"))))
	require.Empty(t, parityListDir(t, f.staging), "nothing stays in the browser profile")
}

func (f *finishedDownload) requireRefused(t *testing.T) {
	t.Helper()
	answer, failed := f.save(t)
	require.True(t, failed, answer)
	require.Contains(t, answer, `the download of "report.csv" could not be saved`)
	require.Contains(t, answer, "Nothing was saved.")
	require.NotContains(t, answer, "downloads/report.csv")
	require.Empty(t, parityListDir(t, f.folder), "nothing stays in the working folder")
}

// afterNaming runs do right after the finished file got its name in the working
// folder, while the name in the staging folder is still there.
func afterNaming(t *testing.T, do func(staged string)) {
	t.Helper()
	staged, copied, from := linkStaged, linkFile, ""
	t.Cleanup(func() { linkStaged, linkFile = staged, copied })
	linkStaged = func(path string, folder *os.Root, to string) error {
		from = path
		if err := staged(path, folder, to); err != nil {
			return err // Windows: named by linkFile
		}
		do(from)
		return nil
	}
	linkFile = func(folder *os.Root, hidden, to string) error {
		if err := copied(folder, hidden, to); err != nil {
			return err
		}
		do(from)
		return nil
	}
}

func TestDownloadInDataFolder_IsSaved(t *testing.T) {
	newFinishedDownload(t, "").requireSaved(t)
}

func TestDownloadInDataFolder_IsSavedFromAnotherDisk(t *testing.T) {
	otherDisk(t, func(string, string) error { return nil })
	newFinishedDownload(t, "").requireSaved(t)
}

// The path check gives up after 100,000 entries when it looks for a second name of
// a file. A download has only one name by then, so nothing is looked for.
func TestDownloadInDataFolder_IsSavedBesideManyFiles(t *testing.T) {
	f := newFinishedDownload(t, t.TempDir())
	for i := range 101 {
		dir := filepath.Join(f.home, "media", fmt.Sprint(i))
		require.NoError(t, os.MkdirAll(dir, 0o755))
		for j := range 1000 {
			require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprint(j)), nil, 0o600))
		}
	}
	f.requireSaved(t)
}

func TestDownloadInDataFolder_RefusedByTheCheckLeavesNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the path check can't see second names of a file on Windows")
	}
	f := newFinishedDownload(t, "")
	other := filepath.Join(f.home, "system")
	require.NoError(t, os.MkdirAll(other, 0o700))
	afterNaming(t, func(staged string) { require.NoError(t, os.Link(staged, filepath.Join(other, "third"))) })
	f.requireRefused(t)
	require.Empty(t, parityListDir(t, f.staging), "nothing stays in the browser profile")
}

// Something that can't be removed stands where the staged file was.
func TestDownloadInDataFolder_StagedNameThatStaysIsNoSuccess(t *testing.T) {
	f := newFinishedDownload(t, "")
	afterNaming(t, func(staged string) {
		require.NoError(t, os.Remove(staged))
		require.NoError(t, os.MkdirAll(filepath.Join(staged, "full"), 0o700))
	})
	f.requireRefused(t)
}
