package omnpkg_test

// import_list_test.go — GET /packages/imports (epic #1094 landing 1, CA
// ruling on wireframe Q2; contract 093d3dd87 PackageImportSummary):
// ListUndoableImports reads the finished-import journals under the staging
// root and lists those still inside UndoWindow, newest first.

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const (
	listID1 = "11111111-1111-4111-8111-111111111111"
	listID2 = "22222222-2222-4222-8222-222222222222"
	listID3 = "33333333-3333-4333-8333-333333333333"
	listID4 = "44444444-4444-4444-8444-444444444444"
	listID5 = "55555555-5555-4555-8555-555555555555"
	listID6 = "66666666-6666-4666-8666-666666666666"
	listID7 = "77777777-7777-4777-8777-777777777777"
)

func writeListJournal(t *testing.T, base, id string, j omnpkg.JournalFile) {
	t.Helper()
	dir := filepath.Join(base, id)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, omnpkg.WriteJournal(dir, j))
}

func committedJournal(id string, at time.Time, state omnpkg.JournalState, policy string) omnpkg.JournalFile {
	j := omnpkg.NewImportJournal(state, id, "", []string{"agent-new-1", "agent-new-2"})
	j.Version = omnpkg.JournalVersionItems
	j.UndoPolicy = policy
	at = at.UTC()
	j.CommittedAt = &at
	j.Items = []omnpkg.JournalItem{
		{Ref: "skill:notes", Kind: omnpkg.ElementTypeSkill, State: omnpkg.ItemStatePublished},
		{Ref: "skill:todo", Kind: omnpkg.ElementTypeSkill, State: omnpkg.ItemStateWritten},
		{Ref: "skill:same", Kind: omnpkg.ElementTypeSkill, State: omnpkg.ItemStateUnchanged},
		{Ref: "connector:gh", Kind: omnpkg.ElementTypeConnector, State: omnpkg.ItemStateRefused},
		{Ref: "connector:ln", Kind: omnpkg.ElementTypeConnector, State: omnpkg.ItemStateKept},
	}
	return j
}

func TestListUndoableImports(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	t.Run("lists_finished_imports_inside_the_window_newest_first", func(t *testing.T) {
		base := t.TempDir()
		writeListJournal(t, base, listID1, committedJournal(listID1, now.Add(-48*time.Hour), omnpkg.JournalDone, ""))
		writeListJournal(t, base, listID2, committedJournal(listID2, now.Add(-1*time.Hour), omnpkg.JournalCommitted, ""))
		writeListJournal(t, base, listID3, committedJournal(listID3, now.Add(-2*time.Hour), omnpkg.JournalRolledBack, omnpkg.UndoPerson))
		writeListJournal(t, base, listID4, committedJournal(listID4, now.Add(-3*time.Hour), omnpkg.JournalRollingBack, omnpkg.UndoPerson))
		writeListJournal(t, base, listID5, committedJournal(listID5, now.Add(-4*time.Hour), omnpkg.JournalRollbackIncomplete, omnpkg.UndoPerson))

		got, skipped, err := omnpkg.ListUndoableImports(base, now)
		require.NoError(t, err)
		require.Empty(t, skipped)
		ids := make([]string, 0, len(got))
		for _, s := range got {
			ids = append(ids, s.ID)
		}
		require.Equal(t, []string{listID2, listID3, listID4, listID5, listID1}, ids, "newest first")
		byID := map[string]omnpkg.ImportSummary{}
		for _, s := range got {
			byID[s.ID] = s
		}
		require.Equal(t, omnpkg.ImportListCommitted, byID[listID1].State, "done is committed")
		require.Equal(t, omnpkg.ImportListCommitted, byID[listID2].State)
		require.Equal(t, omnpkg.ImportListPartlyUndone, byID[listID3].State, "O-77/O-80: a finished person undo with a kept item")
		require.Equal(t, omnpkg.ImportListApplying, byID[listID4].State, "a person undo is running")
		require.Equal(t, omnpkg.ImportListApplying, byID[listID5].State, "an incomplete person undo is finished at the next start")
		require.Equal(t, now.Add(-48*time.Hour), byID[listID1].ImportedAt)
		require.Equal(t, now.Add(-48*time.Hour).Add(omnpkg.UndoWindow), byID[listID1].UndoUntil)
		require.Equal(t, map[string]int{"agent": 2, "skill": 2, "connector": 1}, byID[listID1].Counts,
			"added or changed items per type: no unchanged, no refused")
	})

	t.Run("ruling_45_a_failed_undo_that_changed_nothing_stays_committed", func(t *testing.T) {
		base := t.TempDir()
		// The person pressed Undo, the policy was recorded, but the undo
		// stopped before rolling_back was written: nothing was changed.
		writeListJournal(t, base, listID1, committedJournal(listID1, now.Add(-time.Hour), omnpkg.JournalDone, omnpkg.UndoPerson))
		got, _, err := omnpkg.ListUndoableImports(base, now)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Equal(t, omnpkg.ImportListCommitted, got[0].State, "Undo can be pressed again")
	})

	t.Run("leaves_out_what_is_not_an_undoable_import", func(t *testing.T) {
		base := t.TempDir()
		// Past the window (exactly at undo_until it is over).
		writeListJournal(t, base, listID1, committedJournal(listID1, now.Add(-omnpkg.UndoWindow), omnpkg.JournalDone, ""))
		// A failed apply rolled back automatically.
		writeListJournal(t, base, listID2, committedJournal(listID2, now.Add(-time.Hour), omnpkg.JournalRolledBack, omnpkg.UndoAutomatic))
		// An apply still running or never committed.
		writeListJournal(t, base, listID3, committedJournal(listID3, now.Add(-time.Hour), omnpkg.JournalCommitting, ""))
		started := omnpkg.NewImportJournal(omnpkg.JournalStarted, listID4, "", []string{"x"})
		writeListJournal(t, base, listID4, started)
		// A journal without a commit time (written before landing 1).
		old := omnpkg.NewImportJournal(omnpkg.JournalDone, listID5, "", []string{"x"})
		writeListJournal(t, base, listID5, old)
		// An upload that was never applied (no journal) and a stray file.
		require.NoError(t, os.MkdirAll(filepath.Join(base, listID6), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(base, "stray.txt"), []byte("x"), 0o600))
		// A folder whose name is not a staging ID.
		writeListJournal(t, base, "not-a-staging-id", committedJournal("x", now.Add(-time.Hour), omnpkg.JournalDone, ""))

		got, skipped, err := omnpkg.ListUndoableImports(base, now)
		require.NoError(t, err)
		require.Equal(t, []omnpkg.ImportSummary{{
			ID:         listID1,
			ImportedAt: now.Add(-omnpkg.UndoWindow),
			UndoUntil:  now,
			State:      omnpkg.ImportListExpired,
			Counts:     map[string]int{"agent": 2, "skill": 2, "connector": 1},
		}}, got, "O-79/O-80/O-81: at undo_until only the expired import remains listed; every other fixture stays excluded")
		require.Empty(t, skipped)
	})

	t.Run("an_unreadable_journal_is_reported_not_listed", func(t *testing.T) {
		base := t.TempDir()
		writeListJournal(t, base, listID1, committedJournal(listID1, now.Add(-time.Hour), omnpkg.JournalDone, ""))
		require.NoError(t, os.MkdirAll(filepath.Join(base, listID7), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(base, listID7, omnpkg.JournalName), []byte("{not json"), 0o600))
		got, skipped, err := omnpkg.ListUndoableImports(base, now)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Len(t, skipped, 1)
		require.Equal(t, listID7, skipped[0].ID)
		require.Error(t, skipped[0].Err)
	})

	t.Run("no_staging_root_is_an_empty_list", func(t *testing.T) {
		got, skipped, err := omnpkg.ListUndoableImports(filepath.Join(t.TempDir(), "absent"), now)
		require.NoError(t, err)
		require.Empty(t, got)
		require.Empty(t, skipped)
	})

	t.Run("committed_at_round_trips_in_the_journal", func(t *testing.T) {
		dir := t.TempDir()
		j := committedJournal(listID1, now, omnpkg.JournalDone, "")
		require.NoError(t, omnpkg.WriteJournal(dir, j))
		back, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.NotNil(t, back.CommittedAt)
		require.True(t, now.Equal(*back.CommittedAt))
	})
}
