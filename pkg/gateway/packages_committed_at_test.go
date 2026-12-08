package gateway

// packages_committed_at_test.go — the commit time of an import (epic #1094
// landing 1, founder Q139, UndoWindow): the apply records committed_at (UTC)
// with its committed journal write, every later journal write keeps it, and
// PackageImportResult.undo_until is committed_at plus UndoWindow. GET
// /packages/imports lists from the same value.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// committedAtClock is a fixed package clock in a non-UTC zone, so the tests
// also show the value is stored in UTC.
var committedAtClock = time.Date(2026, 12, 4, 19, 30, 0, 0, time.FixedZone("WIB", 7*3600))

func TestPackageApplyCommittedAt(t *testing.T) {
	t.Run("result_undo_until_is_commit_time_plus_UndoWindow", func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		packageT5.Now = func() time.Time { return committedAtClock }
		packageT5.Reload = func() (bool, error) { return true, nil }
		ws := createWorkspaceViaAPI(t, api, "Research", "notes")
		prev := stageUpload(t, api, validMainPackage(t))
		got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		var res gen.PackageImportResult
		require.NoError(t, json.Unmarshal(got.Body, &res))
		require.NotNil(t, res.UndoUntil, "a committed import says until when Undo is offered")
		require.True(t, committedAtClock.Add(omnpkg.UndoWindow).Equal(*res.UndoUntil), "undo_until=%v", res.UndoUntil)
	})

	t.Run("committed_journal_carries_committed_at_in_UTC", func(t *testing.T) {
		api, got := crashApplyAt(t, "committed")
		requireCrashStopped(t, got, "committed")
		_, j := t5OnlyJournal(t, api.homePath)
		require.Equal(t, omnpkg.JournalCommitted, j.State)
		require.NotNil(t, j.CommittedAt, "the committed write records the commit time")
		require.True(t, committedAtClock.Equal(*j.CommittedAt))
		require.Equal(t, time.UTC, j.CommittedAt.Location())
	})

	t.Run("journal_before_commit_has_no_committed_at", func(t *testing.T) {
		api, got := crashApplyAt(t, "rename")
		requireCrashStopped(t, got, "rename")
		_, j := t5OnlyJournal(t, api.homePath)
		require.NotEqual(t, omnpkg.JournalCommitted, j.State)
		require.Nil(t, j.CommittedAt, "no commit time before the import is committed")
	})

	t.Run("later_journal_writes_keep_committed_at", func(t *testing.T) {
		dir := t.TempDir()
		at := committedAtClock.UTC()
		p := &packageApplyRun{stagingID: "s", stagingDir: dir, committedAt: &at}
		for _, st := range []omnpkg.JournalState{omnpkg.JournalDone, omnpkg.JournalRolledBack, omnpkg.JournalRollbackIncomplete} {
			require.NoError(t, p.journal(st))
			j, err := omnpkg.ReadJournal(dir)
			require.NoError(t, err)
			require.Equal(t, st, j.State)
			require.NotNil(t, j.CommittedAt, "%s keeps committed_at", st)
			require.True(t, at.Equal(*j.CommittedAt))
		}
	})
}

// crashApplyAt is crashApply with the fixed clock installed after the seams
// are reset.
func crashApplyAt(t *testing.T, step string) (*restAPI, packageHTTP) {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Now = func() time.Time { return committedAtClock }
	ws := createWorkspaceViaAPI(t, api, "Research", "notes")
	packageT5.CrashAt = step
	prev := stageUpload(t, api, validMainPackage(t))
	return api, callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
}
