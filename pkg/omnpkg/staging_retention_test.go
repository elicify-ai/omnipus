package omnpkg_test

// staging_retention_test.go — a finished import keeps what "Undo this
// import" needs for UndoWindow (epic #1094 spec B8 D8-14, B8R-30, B8-R3-10;
// Q139 A): FinishApply and Sweep keep the journal and the run's private/
// folder of a committed import (the package and payload/ go at once, no
// upload slot is held), a complete person undo drops private/ and keeps the
// journal, and the folder is removed once the window has ended.

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const retainedPrivateFile = "private/before-1.json"

// fillStagedImport writes what an import leaves in its staging folder: the
// package, the unpacked payload, the run's private folder and the journal.
func fillStagedImport(t *testing.T, dir string, j omnpkg.JournalFile) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, omnpkg.StagedPackageName), []byte("package"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, omnpkg.StagedPayloadDir, "omnipus"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, omnpkg.StagedPayloadDir, "omnipus", "x.txt"), []byte("x"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "private"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, filepath.FromSlash(retainedPrivateFile)), []byte("{}"), 0o600))
	require.NoError(t, omnpkg.WriteJournal(dir, j))
}

func requirePresent(t *testing.T, path, why string) {
	t.Helper()
	_, err := os.Stat(path)
	require.NoError(t, err, why)
}

func requireAbsent(t *testing.T, path, why string) {
	t.Helper()
	_, err := os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist, why)
}

func listedIDs(t *testing.T, base string, now time.Time) map[string]omnpkg.ImportSummary {
	t.Helper()
	list, skipped, err := omnpkg.ListUndoableImports(base, now)
	require.NoError(t, err)
	require.Empty(t, skipped)
	out := map[string]omnpkg.ImportSummary{}
	for _, s := range list {
		out[s.ID] = s
	}
	return out
}

func retainedJournal(id string, at time.Time, state omnpkg.JournalState, policy string) omnpkg.JournalFile {
	return omnpkg.JournalFile{
		State: state, StagingID: id, AgentIDs: []string{testSourceID},
		UndoPolicy: policy, CommittedAt: &at,
	}
}

func TestStagingRetainsCommittedImportForUndoWindow(t *testing.T) {
	t.Run("FinishApply keeps the journal and private folder, listed until the window ends", func(t *testing.T) {
		clk := newClock()
		base := t.TempDir()
		reg := omnpkg.NewStagingRegistry(base, clk.Now)
		id, err := reg.Reserve()
		require.NoError(t, err)
		require.NoError(t, reg.MarkReady(id))
		dir, err := reg.Dir(id)
		require.NoError(t, err)
		require.NoError(t, reg.BeginApply(id))
		committed := clk.Now()
		fillStagedImport(t, dir, retainedJournal(id, committed, omnpkg.JournalDone, omnpkg.UndoPerson))

		require.NoError(t, reg.FinishApply(id))
		st, err := reg.State(id)
		require.NoError(t, err)
		require.Equal(t, omnpkg.StagingDone, st)
		requirePresent(t, filepath.Join(dir, omnpkg.JournalName), "the journal stays for Undo")
		requirePresent(t, filepath.Join(dir, filepath.FromSlash(retainedPrivateFile)), "the before-images stay for Undo")
		requireAbsent(t, filepath.Join(dir, omnpkg.StagedPackageName), "the package goes at once")
		requireAbsent(t, filepath.Join(dir, omnpkg.StagedPayloadDir), "the payload goes at once")

		got := listedIDs(t, base, clk.Now())
		require.Contains(t, got, id, "the committed import is listed after FinishApply")
		require.Equal(t, committed.Add(omnpkg.UndoWindow), got[id].UndoUntil)
		require.Equal(t, omnpkg.ImportListCommitted, got[id].State)

		require.Empty(t, reg.Sweep(), "a finished import is not an unfinished one")
		requirePresent(t, filepath.Join(dir, omnpkg.JournalName), "Sweep inside the window keeps the journal")
		for i := 0; i < omnpkg.MaxStagedImports; i++ {
			_, err := reg.Reserve()
			require.NoError(t, err, "a finished import holds no upload slot (upload %d)", i+1)
		}

		clk.Set(committed.Add(omnpkg.UndoWindow - time.Second))
		reg.Sweep()
		requirePresent(t, filepath.Join(dir, omnpkg.JournalName), "one second before the window ends it is kept")
		require.Contains(t, listedIDs(t, base, clk.Now()), id)

		clk.Set(committed.Add(omnpkg.UndoWindow))
		reg.Sweep()
		requireAbsent(t, dir, "the folder is removed once the window has ended")
		require.NotContains(t, listedIDs(t, base, clk.Now()), id)
	})

	t.Run("after a restart a retained import is kept until the window ends", func(t *testing.T) {
		clk := newClock()
		base := t.TempDir()
		id := "8b1f3a52-6d0e-4c1a-9f57-2f8e0c4d9a11"
		dir := filepath.Join(base, id)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		committed := clk.Now().Add(-time.Hour)
		fillStagedImport(t, dir, retainedJournal(id, committed, omnpkg.JournalDone, omnpkg.UndoPerson))

		reg := omnpkg.NewStagingRegistry(base, clk.Now)
		require.Empty(t, reg.Sweep(), "a retained import is not reported as unfinished")
		requirePresent(t, filepath.Join(dir, omnpkg.JournalName), "kept inside the window")
		requirePresent(t, filepath.Join(dir, filepath.FromSlash(retainedPrivateFile)), "before-images kept inside the window")
		requireAbsent(t, filepath.Join(dir, omnpkg.StagedPayloadDir), "a leftover payload is removed")
		require.Contains(t, listedIDs(t, base, clk.Now()), id)
		for i := 0; i < omnpkg.MaxStagedImports; i++ {
			_, err := reg.Reserve()
			require.NoError(t, err, "a retained import holds no upload slot (upload %d)", i+1)
		}

		clk.Set(committed.Add(omnpkg.UndoWindow))
		reg.Sweep()
		requireAbsent(t, dir, "removed once the window has ended")
	})

	t.Run("a complete person undo drops the private folder and keeps the journal", func(t *testing.T) {
		clk := newClock()
		base := t.TempDir()
		id := "3c9d7e21-0a4b-4f6c-8e2d-1b5a7c9e0f33"
		dir := filepath.Join(base, id)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		committed := clk.Now().Add(-2 * time.Hour)
		fillStagedImport(t, dir, retainedJournal(id, committed, omnpkg.JournalRolledBack, omnpkg.UndoPerson))

		reg := omnpkg.NewStagingRegistry(base, clk.Now)
		require.Empty(t, reg.Sweep())
		requirePresent(t, filepath.Join(dir, omnpkg.JournalName), "the undone import stays readable")
		requireAbsent(t, filepath.Join(dir, "private"), "B8R-30: after a complete undo the private folder goes")
		got := listedIDs(t, base, clk.Now())
		require.Contains(t, got, id)
		require.Equal(t, omnpkg.ImportListUndone, got[id].State)

		clk.Set(committed.Add(omnpkg.UndoWindow))
		reg.Sweep()
		requireAbsent(t, dir, "removed once the window has ended")
	})

	t.Run("an automatic rollback is not retained", func(t *testing.T) {
		clk := newClock()
		base := t.TempDir()
		reg := omnpkg.NewStagingRegistry(base, clk.Now)
		id, err := reg.Reserve()
		require.NoError(t, err)
		require.NoError(t, reg.MarkReady(id))
		dir, err := reg.Dir(id)
		require.NoError(t, err)
		require.NoError(t, reg.BeginApply(id))
		fillStagedImport(t, dir, retainedJournal(id, clk.Now(), omnpkg.JournalRolledBack, omnpkg.UndoAutomatic))
		require.NoError(t, reg.FinishApply(id))
		requireAbsent(t, dir, "nothing to undo: the folder goes at once")
	})

	t.Run("a finished import without a commit time is not retained", func(t *testing.T) {
		clk := newClock()
		base := t.TempDir()
		reg := omnpkg.NewStagingRegistry(base, clk.Now)
		id, err := reg.Reserve()
		require.NoError(t, err)
		require.NoError(t, reg.MarkReady(id))
		dir, err := reg.Dir(id)
		require.NoError(t, err)
		require.NoError(t, reg.BeginApply(id))
		fillStagedImport(t, dir, omnpkg.JournalFile{State: omnpkg.JournalDone, StagingID: id, AgentIDs: []string{testSourceID}})
		require.NoError(t, reg.FinishApply(id))
		requireAbsent(t, dir, "no commit time, no Undo: the folder goes at once")
	})
}
