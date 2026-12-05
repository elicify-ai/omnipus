package omnpkg_test

// recovery_retain_test.go — epic #1094, spec B8 D8-14 and B8R-30 (founder
// Q139 A): an import that crashed after its commit and is finished to done by
// start-up recovery keeps its Undo. Its staging folder keeps journal.json and
// private/ for omnpkg.UndoWindow, the package and payload/ are deleted, and
// ListUndoableImports still lists it. A journal without a commit time (written
// before committed_at existed) is removed whole, as before.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// publishedRecoveryOps reports every agent as published and every re-join as
// done: the crash happened after the commit, so recovery only closes the
// journal. Any undo step fails the test.
type publishedRecoveryOps struct{ t *testing.T }

func (o publishedRecoveryOps) Published(string) (bool, error) { return true, nil }
func (o publishedRecoveryOps) Leave(string, string) error {
	o.t.Fatal("a committed import must not be undone by recovery")
	return nil
}
func (o publishedRecoveryOps) Join(string, string) error { return nil }
func (o publishedRecoveryOps) DiscardPending(string) error {
	o.t.Fatal("a committed import must not be undone by recovery")
	return nil
}
func (o publishedRecoveryOps) UnpublishAndDiscard(string) error {
	o.t.Fatal("a committed import must not be undone by recovery")
	return nil
}
func (o publishedRecoveryOps) Audit(string, string, string, string, []string) {}
func (o publishedRecoveryOps) PendingIDs() ([]string, error)                  { return nil, nil }

// crashedAfterCommit writes a staging folder as an apply leaves it when the
// process dies right after the committed journal write: journal, package,
// payload/ and private/.
func crashedAfterCommit(t *testing.T, base, id string, ids []string, committedAt *time.Time) string {
	t.Helper()
	dir := filepath.Join(base, id)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "payload", "omnipus"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, omnpkg.StagingPrivateDir), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, omnpkg.StagedPackageName), []byte("zip"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "payload", "omnipus", "a.txt"), []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, omnpkg.StagingPrivateDir, "before-1"), []byte("b"), 0o600))
	j := omnpkg.NewImportJournal(omnpkg.JournalCommitted, id, "ws1", ids)
	j.CommittedAt = committedAt
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	return dir
}

func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	require.NoError(t, err)
	out := make([]string, 0, len(des))
	for _, de := range des {
		out = append(out, de.Name())
	}
	return out
}

func TestRecoveryFinishedImportKeepsUndo(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   string
		ids  []string
	}{
		{"list_of_two_agents", "11111111-1111-4111-8111-111111111111", []string{"a1", "a2"}},
		{"one_agent", "22222222-2222-4222-8222-222222222222", []string{"a1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			at := time.Now().UTC().Add(-time.Hour)
			dir := crashedAfterCommit(t, base, tc.id, tc.ids, &at)

			rep := omnpkg.RecoverImports(context.Background(), base, publishedRecoveryOps{t: t})
			require.Empty(t, rep.Errors)
			require.Equal(t, []string{tc.id}, rep.Finished)

			require.ElementsMatch(t, []string{omnpkg.JournalName, omnpkg.StagingPrivateDir}, entryNames(t, dir),
				"journal and private/ stay for the undo window; package and payload/ are gone")
			j, err := omnpkg.ReadJournal(dir)
			require.NoError(t, err)
			require.Equal(t, omnpkg.JournalDone, j.State)

			list, skipped, err := omnpkg.ListUndoableImports(base, time.Now())
			require.NoError(t, err)
			require.Empty(t, skipped)
			require.Len(t, list, 1)
			require.Equal(t, tc.id, list[0].ID)
			require.Equal(t, omnpkg.ImportListCommitted, list[0].State)
		})
	}

	t.Run("no_commit_time_removed_whole", func(t *testing.T) {
		base := t.TempDir()
		id := "33333333-3333-4333-8333-333333333333"
		dir := crashedAfterCommit(t, base, id, []string{"a1", "a2"}, nil)

		rep := omnpkg.RecoverImports(context.Background(), base, publishedRecoveryOps{t: t})
		require.Empty(t, rep.Errors)
		_, err := os.Stat(dir)
		require.ErrorIs(t, err, os.ErrNotExist, "a journal without committed_at cannot be undone, so nothing is kept")
	})
}
