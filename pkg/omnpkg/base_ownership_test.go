package omnpkg_test

// BASE-T07a — ownership O1–O3 and undo policy U1–U3 (spec-base.md r3
// BASE-09a, S8 "Ownership" and "Undo policy", scenarios S-12b/S-12c, grill
// GB-01). Oracles:
//
//	O1  the store keeps a marker equal to the item's Identity → owned, even
//	    while the journal still says planned (crash between the create and
//	    its checkpoint);
//	O3  no marker, planned, and the content at the target still has the
//	    journal's pre-minted fingerprint → owned;
//	U1  automatic undo removes/restores every OWNED item whether or not it
//	    was edited since the import (CA ruling 1: ownership, not content,
//	    decides);
//	U3  an item that is not owned is never touched and never reported as
//	    removed.
//
// The rules are observable at the recovery boundary (J3 runs the U1
// automatic policy): which items the kinds' Undo actually acted on. The
// kinds enforce ownership themselves — baseKind.Undo refuses to touch an
// item ownedByImport rejects — so a loop that calls Undo on non-owned items
// still never removes one, and a loop that fails to call Undo on owned
// items leaves the import half-undone and fails these tests.
//
// U2 (person policy) is declared but pending founder Q2 — nothing in this
// landing exercises it (Part 2.5), so nothing asserts it.
//
// Structural assumption (lane report): ownership is judged with the data
// the ItemKind interface can carry (Identity/Fingerprint/state on the item,
// the store's own marker and content inside the kind). If BE1's loop needs
// another kind method to probe the store, the rebase adds it to the fake
// kinds mechanically — the assertions here are outcome-level and survive
// that shape.

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// baseOwnershipJournal seeds one staging folder with the given gizmo items
// and returns the staging directory.
func baseOwnershipJournal(t *testing.T, stagingBase, stagingID string, items []omnpkg.JournalItem) string {
	t.Helper()
	j := omnpkg.JournalFile{
		State:     omnpkg.JournalStarted,
		Version:   2,
		StagingID: stagingID,
		Items:     items,
	}
	return baseSeedStaging(t, stagingBase, stagingID, j)
}

func TestBaseOwnershipO1MarkerOwnedWhilePlanned(t *testing.T) {
	// O1: the store keeps the marker (the create happened), the journal
	// still says planned (the checkpoint was lost to a crash) → the item is
	// owned and a rollback undoes it. A wrong marker or no marker is NOT
	// owned through O1 (U3 keeps it).
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	baseOwnershipJournal(t, stagingBase, "stg-o1", []omnpkg.JournalItem{
		{Ref: "gizmo:t1", Kind: "gizmo", Target: "t1-imported", Action: "add",
			Identity: "gen-t1", Fingerprint: "fp-t1-imported", State: "planned"},
	})
	baseGizmo.seedMarker("gizmo:t1", "gen-t1") // the store kept the import's marker
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)
	rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Contains(t, rep.RolledBack, "stg-o1", "the rollback completes")
	require.Contains(t, baseGizmo.eventsOf("gizmo:t1"), "undo:gizmo:t1",
		"O1: the marker-matched item is owned and is undone despite state planned")

	t.Run("a_marker_that_does_not_match_is_not_owned", func(t *testing.T) {
		// Someone else's item under the planned name (GB-01's example): the
		// store's marker differs from the journal's Identity → not owned →
		// never touched (U3).
		resetBaseKinds(t)
		stagingBase := t.TempDir()
		baseOwnershipJournal(t, stagingBase, "stg-o1x", []omnpkg.JournalItem{
			{Ref: "gizmo:t9", Kind: "gizmo", Target: "t9-imported", Action: "add",
				Identity: "gen-t9", Fingerprint: "fp-t9", State: "planned"},
		})
		baseGizmo.seedMarker("gizmo:t9", "someone-elses-marker")
		ops := newBaseRecoveryOps()
		h := newBaseFakeHost(t)
		rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
		require.Contains(t, rep.RolledBack, "stg-o1x", "the rollback itself still completes")
		require.NotContains(t, baseGizmo.eventsOf("gizmo:t9"), "undo:gizmo:t9",
			"U3: the kind never touches an item whose marker is not the import's")
	})
}

func TestBaseOwnershipO3PlannedMatchingContentIsOwned(t *testing.T) {
	// O3: no marker, planned, and the content at the target still has the
	// journal's pre-minted fingerprint → owned (crash between create and
	// checkpoint, marker-less store).
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	baseOwnershipJournal(t, stagingBase, "stg-o3", []omnpkg.JournalItem{
		{Ref: "gizmo:t3", Kind: "gizmo", Target: "t3-imported", Action: "add",
			Fingerprint: "fp-t3", State: "planned"},
	})
	baseGizmo.seedContent("t3-imported", "fp-t3") // the create happened; content unchanged
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)
	rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Contains(t, rep.RolledBack, "stg-o3", "the rollback completes")
	require.Contains(t, baseGizmo.eventsOf("gizmo:t3"), "undo:gizmo:t3",
		"O3: planned with matching content is owned and is undone")

	t.Run("planned_with_other_content_is_not_owned", func(t *testing.T) {
		// Planned, no marker, and the content at the target has someone
		// else's fingerprint ("exists" from an earlier failed import) → not
		// owned → never touched (U3).
		resetBaseKinds(t)
		stagingBase := t.TempDir()
		baseOwnershipJournal(t, stagingBase, "stg-o3x", []omnpkg.JournalItem{
			{Ref: "gizmo:t4", Kind: "gizmo", Target: "t4-imported", Action: "add",
				Fingerprint: "fp-t4", State: "planned"},
		})
		baseGizmo.seedContent("t4-imported", "someone-elses-content")
		ops := newBaseRecoveryOps()
		h := newBaseFakeHost(t)
		rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
		require.Contains(t, rep.RolledBack, "stg-o3x")
		require.NotContains(t, baseGizmo.eventsOf("gizmo:t4"), "undo:gizmo:t4",
			"U3: the import never removes an item it cannot prove it owns")
	})
}

func TestBaseOwnershipU1EditedIsStillUndone(t *testing.T) {
	// U1 (CA ruling 1): automatic undo removes every owned item even if it
	// was edited after the import. Ownership is the marker/state rule, not a
	// content comparison — the GB-01 bug (confusing an edited item with a
	// different item) makes this test fail.
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	j := omnpkg.JournalFile{
		State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-u1",
		Items: []omnpkg.JournalItem{{
			Ref: "gizmo:t1", Kind: "gizmo", Target: "t1-imported", Action: "add",
			Identity: "gen-t1", Fingerprint: "fp-t1", State: "published",
		}},
	}
	baseSeedStaging(t, stagingBase, "stg-u1", j)
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)
	// The person edits the imported gizmo before the crash/recovery.
	baseGizmo.EditTarget("t1-imported")
	rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Contains(t, rep.RolledBack, "stg-u1", "the rollback completes")
	require.Contains(t, baseGizmo.eventsOf("gizmo:t1"), "undo:gizmo:t1",
		"U1: an owned, edited item is still removed (ownership decides, not content)")
}

func TestBaseOwnershipU2PersonPolicyDeclaredButUnused(t *testing.T) {
	// r3 I4 / Part 2.5: UndoPerson is declared and pending founder Q2 — the
	// constant exists (a forward declaration the interface commit carries)
	// and the automatic policy is what recovery uses. Nothing else asserts
	// person-undo behaviour in this landing.
	require.Equal(t, "automatic", omnpkg.UndoAutomatic, "S8: the automatic policy constant")
	require.Equal(t, "person", omnpkg.UndoPerson, "S8: the person policy constant is declared (pending Q2)")
}

func TestBaseOwnershipRecoveryUsesAutomaticPolicy(t *testing.T) {
	// J3: start-up recovery runs the U1 automatic policy — an item owned by
	// state (O2) is undone at boot, which the edited-elsewhere variant makes
	// explicit: content comparison would keep it, ownership removes it.
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	baseOwnershipJournal(t, stagingBase, "stg-auto", []omnpkg.JournalItem{
		{Ref: "gizmo:t5", Kind: "gizmo", Target: "t5-imported", Action: "add",
			Fingerprint: "fp-t5", State: "written"},
	})
	// The content at the target differs from what the import wrote (edited
	// between the write and the crash).
	baseGizmo.seedContent("t5-imported", "edited-by-someone")
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)
	rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Contains(t, rep.RolledBack, "stg-auto", "the automatic policy rolls the import back")
	require.Contains(t, baseGizmo.eventsOf("gizmo:t5"), "undo:gizmo:t5",
		"U1: state-owned items are undone at boot even when their content changed")
}
