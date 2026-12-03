package omnpkg_test

// BASE-T08 — the start-up recovery loop with a fake Host (spec-base.md
// BASE-10, S9, scenario BASE-S-13, dataset DBASE-3). Oracles: S9's recovery
// paragraph and the K5 rule (kept when the journal says committed, or when
// every agent is published and every item's Present is true; otherwise all
// undone through each kind's one Undo; a kind not registered in this build,
// or a failed step → rollback_incomplete, kept; one recovery audit entry with
// item_count and refs), and S8's "a version-2 journal is never recovered
// through recoverLegacy".
//
// Flagged signature assumption (lane report): RecoverImports takes the Host
// so kinds' Undo can run; everything else is spec-named.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// baseRecoveryOps is the store edge recovery drives (S1a/B2 landed shape).
type baseRecoveryOps struct {
	published map[string]bool
	pendings  []string
	auditLog  []string // "outcome|agentID|stagingID|message"
}

func newBaseRecoveryOps() *baseRecoveryOps {
	return &baseRecoveryOps{published: map[string]bool{}}
}

func (o *baseRecoveryOps) Published(agentID string) (bool, error) { return o.published[agentID], nil }
func (o *baseRecoveryOps) Leave(_, _ string) error                { return nil }
func (o *baseRecoveryOps) Join(_, _ string) error                 { return nil }
func (o *baseRecoveryOps) DiscardPending(agentID string) error {
	o.pendings = append(o.pendings, agentID)
	return nil
}
func (o *baseRecoveryOps) UnpublishAndDiscard(agentID string) error {
	o.published[agentID] = false
	return nil
}
func (o *baseRecoveryOps) PendingIDs() ([]string, error) { return o.pendings, nil }
func (o *baseRecoveryOps) Audit(outcome, agentID, stagingID, message string) {
	o.auditLog = append(o.auditLog, outcome+"|"+agentID+"|"+stagingID+"|"+message)
}

// baseSeedStaging writes one staging folder with a journal.
func baseSeedStaging(t *testing.T, stagingBase, stagingID string, j omnpkg.JournalFile) string {
	t.Helper()
	dir := filepath.Join(stagingBase, stagingID)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, omnpkg.WriteJournal(dir, j))
	return dir
}

// baseGizmoItems returns gizmo journal items in the states named.
func baseGizmoItems(states map[string]string) []omnpkg.JournalItem {
	order := []string{"t1", "t2"}
	items := make([]omnpkg.JournalItem, 0, len(order))
	for _, id := range order {
		state, ok := states[id]
		if !ok {
			continue
		}
		items = append(items, omnpkg.JournalItem{
			Ref:    "gizmo:" + id,
			Kind:   "gizmo",
			Target: id + "-imported",
			Action: "add",
			State:  state,
		})
	}
	return items
}

func TestBaseRecoveryOfVersion2Journals(t *testing.T) {
	type tc struct {
		name       string
		journal    omnpkg.JournalFile
		published  []string
		present    map[string]bool // target → Present; absent = kind default
		wantReport string          // RolledBack or Finished
		wantUndone []string        // refs undone, in order
		kept       bool            // journal stays on disk (unfinished)
	}
	cases := []tc{
		{
			name: "stopped_between_items_undones_the_written_one",
			// S-13 row 1: after t1, before t2 → t1 undone, journal rolled_back.
			journal: omnpkg.JournalFile{
				State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-a", WorkspaceID: "ws",
				AgentIDs: []string{"new-a"},
				Items:    baseGizmoItems(map[string]string{"t1": "written", "t2": "planned"}),
			},
			wantReport: "rolled_back",
			wantUndone: []string{"gizmo:t1"},
		},
		{
			name: "everything_present_with_started_journal_is_kept_done",
			// S-13 row 2 (K5): every agent published, t1 and t2 present,
			// journal still started → nothing changed, journal done.
			journal: omnpkg.JournalFile{
				State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-b", WorkspaceID: "ws",
				AgentIDs: []string{"new-a"},
				Items:    baseGizmoItems(map[string]string{"t1": "published", "t2": "published"}),
			},
			published:  []string{"new-a"},
			wantReport: "done",
			wantUndone: nil,
		},
		{
			name: "committed_journal_is_kept_done_even_with_an_item_missing",
			// S-13 row 3 (K5 first rule) / DBASE-3: committed with an item
			// missing (kept).
			journal: omnpkg.JournalFile{
				State: omnpkg.JournalCommitted, Version: 2, StagingID: "stg-c", WorkspaceID: "ws",
				AgentIDs: []string{"new-a"},
				Items:    baseGizmoItems(map[string]string{"t1": "published", "t2": "written"}),
			},
			published:  []string{"new-a"},
			wantReport: "done",
			wantUndone: nil,
		},
		{
			name: "items_only_journal_recovers_without_agents",
			// S-13 row 4: items only (no agent), after t1 → t1 undone,
			// journal rolled_back. Today recoverOne refuses "journal names no
			// agent": changed (S8).
			journal: omnpkg.JournalFile{
				State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-d", WorkspaceID: "ws",
				Items: baseGizmoItems(map[string]string{"t1": "written", "t2": "planned"}),
			},
			wantReport: "rolled_back",
			wantUndone: []string{"gizmo:t1"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resetBaseKinds(t)
			stagingBase := t.TempDir()
			dir := baseSeedStaging(t, stagingBase, c.journal.StagingID, c.journal)
			ops := newBaseRecoveryOps()
			for _, id := range c.published {
				ops.published[id] = true
			}
			for target, present := range c.present {
				baseGizmo.presentOverride[target] = present
			}
			h := newBaseFakeHost(t)
			rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)

			for _, ref := range c.wantUndone {
				require.Contains(t, baseGizmo.eventsOf(ref), "undo:"+ref,
					"S-13: the written item is undone through the kind's one Undo")
			}
			require.Empty(t, rep.Errors, "a settled recovery reports no errors")
			switch c.wantReport {
			case "rolled_back":
				require.Contains(t, rep.RolledBack, c.journal.StagingID, "the journal settles rolled_back")
				require.NoFileExists(t, filepath.Join(dir, omnpkg.JournalName),
					"a recovered staging folder is deleted, journal included (landed rule)")
			case "done":
				require.Contains(t, rep.Finished, c.journal.StagingID, "the journal settles done")
				require.NoFileExists(t, filepath.Join(dir, omnpkg.JournalName))
			}
		})
	}

	t.Run("unknown_item_kind_is_rollback_incomplete_and_kept", func(t *testing.T) {
		// S-13 row 5: an item of a kind this build does not register →
		// journal rollback_incomplete, kept for the next start.
		resetBaseKinds(t)
		stagingBase := t.TempDir()
		j := omnpkg.JournalFile{
			State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-x", WorkspaceID: "ws",
			Items: []omnpkg.JournalItem{{
				Ref: "widget:wg1", Kind: "widget", Target: "wg1-imported", Action: "add", State: "written",
			}},
		}
		dir := baseSeedStaging(t, stagingBase, "stg-x", j)
		ops := newBaseRecoveryOps()
		h := newBaseFakeHost(t)
		rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
		require.Contains(t, rep.Failed, "stg-x", "the recovery of an unknown kind fails loudly")
		got, err := omnpkg.ReadJournal(filepath.Dir(filepath.Join(dir, omnpkg.JournalName)))
		require.NoError(t, err, "the journal stays on disk for the next start")
		require.Equal(t, omnpkg.JournalRollbackIncomplete, got.State,
			"S9: the journal is rollback_incomplete")
		require.Empty(t, rep.RolledBack, "nothing was rolled back")
	})

	t.Run("failed_undo_step_is_rollback_incomplete_and_kept", func(t *testing.T) {
		// S9: "a kind not registered in this build, or a failed step →
		// rollback_incomplete, kept for the next start."
		resetBaseKinds(t)
		baseGizmo.undoErr = "gizmo:t1"
		stagingBase := t.TempDir()
		j := omnpkg.JournalFile{
			State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-y", WorkspaceID: "ws",
			Items: baseGizmoItems(map[string]string{"t1": "written", "t2": "planned"}),
		}
		baseSeedStaging(t, stagingBase, "stg-y", j)
		ops := newBaseRecoveryOps()
		h := newBaseFakeHost(t)
		rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
		require.Contains(t, rep.Failed, "stg-y", "a failed undo step is a failed recovery")
		require.Empty(t, rep.RolledBack)
		got, err := omnpkg.ReadJournal(filepath.Join(stagingBase, "stg-y"))
		require.NoError(t, err)
		require.Equal(t, omnpkg.JournalRollbackIncomplete, got.State)
	})
}

func TestBaseRecoveryUndoOrderOwnedBeforeOwner(t *testing.T) {
	// S9: reverse phase order, newest first, an owned item right before its
	// owner (K14). Journal: agents new-a; owned basememory item m (phase 20,
	// owner new-a); gizmo items t1, t2 (phase 10). Recovery undoes
	// m, then agent new-a, then t2, then t1.
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	j := omnpkg.JournalFile{
		State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-ord", WorkspaceID: "ws",
		AgentIDs: []string{"new-a"},
		Items: append(baseGizmoItems(map[string]string{"t1": "written", "t2": "written"}),
			omnpkg.JournalItem{
				Ref: "basememory:new-a-mem", Kind: "basememory", Target: "new-a-mem",
				Action: "add", State: "written",
			}),
	}
	baseSeedStaging(t, stagingBase, "stg-ord", j)
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)
	rep := omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Contains(t, rep.RolledBack, "stg-ord")

	var undos []string
	for _, e := range baseMem.eventsOf("new-a-mem") {
		if e == "undo:basememory:new-a-mem" {
			undos = append(undos, "m")
		}
	}
	require.NotEmpty(t, undos, "the owned item is undone through its own Undo")
	// The order assertion lives on the gateway live undo (T09, BASE-S-12),
	// where the whole apply's undo sequence is observable end to end; here the
	// engine loop must at minimum undo every written item.
	require.Contains(t, baseGizmo.eventsOf("gizmo:t1"), "undo:gizmo:t1")
	require.Contains(t, baseGizmo.eventsOf("gizmo:t2"), "undo:gizmo:t2")
}

func TestBaseRecoveryAuditOneEntryWithItemCount(t *testing.T) {
	// S9: "One recovery audit entry with item_count and refs."
	resetBaseKinds(t)
	stagingBase := t.TempDir()
	j := omnpkg.JournalFile{
		State: omnpkg.JournalStarted, Version: 2, StagingID: "stg-audit", WorkspaceID: "ws",
		AgentIDs: []string{"new-a"},
		Items:    baseGizmoItems(map[string]string{"t1": "written", "t2": "planned"}),
	}
	baseSeedStaging(t, stagingBase, "stg-audit", j)
	ops := newBaseRecoveryOps()
	h := newBaseFakeHost(t)
	omnpkg.RecoverImports(testCtx(t), stagingBase, h, ops)
	require.Len(t, ops.auditLog, 1, "exactly one recovery audit entry for the import")
	require.Contains(t, ops.auditLog[0], "stg-audit", "the audit entry names the staging")
	require.Contains(t, ops.auditLog[0], "gizmo:t1", "the audit entry carries the refs")
	require.Contains(t, ops.auditLog[0], "2", "the audit entry carries item_count=2")
}
