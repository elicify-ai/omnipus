package omnpkg_test

// BASE-T07b (engine half) — the write-ahead rule W1–W6 where the engine can
// observe it (spec-base.md r3 BASE-09b, S8 "Write-ahead rule", grill GB-02,
// DBASE-3 rows 9–13). The apply-side ordering (prepare journal before the
// first side effect, before-image before a replace, checkpoint after each
// side effect) runs behind the gateway loop and is the crash-point file's
// subject (pkg/gateway/packages_base_crash_test.go). At the engine boundary
// the observable W-rules are:
//
//	W4  a failed checkpoint is a step failure (the Host.Checkpoint of I2 is
//	    the loop's durability edge);
//	W6  every undo step checkpoints `undone`; a crash during undo resumes
//	    from the journal (items already undone are not re-undone); undo is
//	    idempotent, so the next start finishes a kept rollback_incomplete
//	    journal.
//
// W5 (merge additions) and the replace half of W3 are B8 surfaces — this
// landing declares the Added/TargetRevision members (the journal tests pin
// their wire names) but no kind drives them yet.

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestBaseWriteAheadCheckpointFailureIsAStepFailure(t *testing.T) {
	// W4/I2: after each side effect the loop checkpoints the item through
	// the Host; a failed checkpoint fails the step — recovery reports the
	// staging as failed (rollback_incomplete, kept), never as cleanly done.
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	j := omnpkg.JournalFile{
		State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-w4", WorkspaceID: "ws",
		Items: baseGizmoItems(map[string]string{"t1": "written", "t2": "planned"}),
	}
	baseSeedStaging(t, stagingBase, "stg-w4", j)
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)
	h.checkpointErr = errors.New("base fake host: the checkpoint write fails")
	rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Contains(t, rep.Failed, "stg-w4",
		"W4: a failed checkpoint is a step failure — the recovery does not report success")
	require.Empty(t, rep.RolledBack, "the staging is not reported as cleanly rolled back")
	got, err := omnpkg.ReadJournal(filepath.Join(stagingBase, "stg-w4"))
	require.NoError(t, err, "the journal stays readable for the next start")
	require.Equal(t, omnpkg.JournalRollbackIncomplete, got.State,
		"W4: the journal is kept as rollback_incomplete")
}

func TestBaseWriteAheadUndoResumesFromTheJournal(t *testing.T) {
	// W6: a crash during undo leaves items marked undone; the next start
	// resumes from the journal — already-undone items are NOT re-undone
	// (idempotent), the remaining written items are.
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	j := omnpkg.JournalFile{
		State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-w6", WorkspaceID: "ws",
		Items: []omnpkg.JournalItem{
			// t1 was already undone before the crash (checkpointed undone).
			{Ref: "gizmo:t1", Kind: "gizmo", Target: "t1-imported", Action: "add", State: "undone"},
			// t2's undo never ran.
			{Ref: "gizmo:t2", Kind: "gizmo", Target: "t2-imported", Action: "add", State: "written"},
		},
	}
	baseSeedStaging(t, stagingBase, "stg-w6", j)
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)
	rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Contains(t, rep.RolledBack, "stg-w6", "the resumed undo completes the rollback")
	require.Contains(t, baseGizmo.eventsOf("gizmo:t2"), "undo:gizmo:t2",
		"W6: the remaining written item is undone")
	require.Empty(t, baseGizmo.eventsOf("gizmo:t1"),
		"W6: the item the journal already marks undone is not re-undone")
	require.NoFileExists(t, filepath.Join(stagingBase, "stg-w6", omnpkg.JournalName),
		"the finished rollback deletes the journal (landed rule)")
	// W6's checkpoint-per-undo-step: the undo of t2 was checkpointed undone
	// through the Host before the journal settled.
	require.Contains(t, h.checkpoints, "gizmo:t2=undone",
		"W6: every undo step checkpoints `undone` through the Host")
}

func TestBaseWriteAheadUndoIsIdempotentAcrossStarts(t *testing.T) {
	// W6 + J3: a kept rollback_incomplete journal (a failed undo step) is
	// retried at the next start with the fault cleared; Undo is idempotent,
	// so the retry finishes the rollback.
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	j := omnpkg.JournalFile{
		State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-idem", WorkspaceID: "ws",
		Items: baseGizmoItems(map[string]string{"t1": "written", "t2": "planned"}),
	}
	dir := baseSeedStaging(t, stagingBase, "stg-idem", j)
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)

	// First start: the kind's Undo fails → rollback_incomplete, kept.
	baseGizmo.undoErr = "gizmo:t1"
	rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Contains(t, rep.Failed, "stg-idem", "the failed undo keeps the staging")
	require.FileExists(t, filepath.Join(dir, omnpkg.JournalName), "the journal is kept")

	// Second start: the fault cleared; the retry completes the rollback.
	resetBaseKinds(t)
	ops2 := newBaseRecoveryOps()
	h2 := newBaseFakeHost(t)
	rep2 := omnpkg.RecoverImports(testCtx(t), stagingBase, h2, ops2)
	require.Contains(t, rep2.RolledBack, "stg-idem",
		"W6: the retry of a kept rollback_incomplete journal finishes the rollback")
	require.Empty(t, rep2.Errors, "the retried recovery is clean")
	require.NoFileExists(t, filepath.Join(dir, omnpkg.JournalName),
		"the finished rollback deletes the journal")
}
