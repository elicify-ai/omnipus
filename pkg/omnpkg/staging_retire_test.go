package omnpkg_test

// staging_retire_test.go — RetireFinishedStaging, the one retention rule
// FinishApply, Sweep and start-up recovery share (epic #1094 spec B8 D8-14,
// B8R-30). Helpers are in staging_retention_test.go.

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestRetireFinishedStaging(t *testing.T) {
	// The one rule FinishApply, Sweep and start-up recovery share.
	now := time.Date(2026, 12, 4, 6, 0, 0, 0, time.UTC)
	t.Run("inside the window: kept, trimmed to journal and private", func(t *testing.T) {
		dir := t.TempDir()
		fillStagedImport(t, dir, retainedJournal("a", now.Add(-time.Minute), omnpkg.JournalDone, omnpkg.UndoPerson))
		kept, err := omnpkg.RetireFinishedStaging(dir, now)
		require.NoError(t, err)
		require.True(t, kept)
		requirePresent(t, filepath.Join(dir, omnpkg.JournalName), "journal kept")
		requirePresent(t, filepath.Join(dir, filepath.FromSlash(retainedPrivateFile)), "private kept")
		requireAbsent(t, filepath.Join(dir, omnpkg.StagedPackageName), "package removed")
		requireAbsent(t, filepath.Join(dir, omnpkg.StagedPayloadDir), "payload removed")
	})
	t.Run("window ended: removed", func(t *testing.T) {
		dir := t.TempDir()
		fillStagedImport(t, dir, retainedJournal("a", now.Add(-omnpkg.UndoWindow), omnpkg.JournalDone, omnpkg.UndoPerson))
		kept, err := omnpkg.RetireFinishedStaging(dir, now)
		require.NoError(t, err)
		require.False(t, kept)
		requireAbsent(t, dir, "the folder goes at the end of the window")
	})
	t.Run("no journal: removed", func(t *testing.T) {
		dir := t.TempDir()
		kept, err := omnpkg.RetireFinishedStaging(dir, now)
		require.NoError(t, err)
		require.False(t, kept)
		requireAbsent(t, dir, "nothing to undo")
	})
}
