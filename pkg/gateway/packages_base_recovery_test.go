package gateway

// BASE-T10 — boot recovery seams with the test kind; B2 journals unchanged
// (spec-base.md BASE-10, S9, scenarios BASE-S-13/14, dataset DBASE-3).
// Oracles: the S-13 examples table (before the roster loads; one recovery
// audit entry with item_count) and S-14 (a B2 journal recovers exactly as
// TestPackagesB2RecoveryBeforeCommit's D4_7 row does).
//
// Journals are seeded by hand the way a stop mid-import leaves them (the
// landed harness does the same: the journal is internal, not a wire type).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// baseJournalDoc builds the journal document a stop at the named point leaves.
func baseJournalDoc(state string, agentIDs []string, items []map[string]any) map[string]any {
	doc := map[string]any{
		"state":        state,
		"version":      2,
		"staging_id":   "base-stg",
		"workspace_id": "ws-base",
	}
	if len(agentIDs) > 0 {
		doc["new_agent_ids"] = agentIDs
	}
	if len(items) > 0 {
		doc["items"] = items
	}
	return doc
}

func baseJournalItem(ref, kind, target, state string) map[string]any {
	return map[string]any{
		"ref": ref, "kind": kind, "target": target, "action": "add", "state": state,
	}
}

// baseSeedV2Staging writes a v2 journal into the API fixture's staging folder.
func baseSeedV2Staging(t *testing.T, home string, doc map[string]any) string {
	t.Helper()
	dir := b2JournalPath(home, "base-stg")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	b2PutJSON(t, filepath.Join(dir, omnpkg.JournalName), doc)
	return dir
}

// basePublishedAgent leaves a published agent record on the disk (the state a
// committed import's survivors have).
func basePublishedAgent(t *testing.T, home, id string) {
	t.Helper()
	path := filepath.Join(home, "entities", "agents", id+".json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	b2PutJSON(t, path, mainRecord(id, "Recovered", ""))
}

func TestBaseBootRecoveryOfVersion2Journals(t *testing.T) {
	t.Run("stopped_between_items_undones_the_written_one", func(t *testing.T) {
		// S-13 row 1: after t1, before t2 → t1 undone, journal rolled_back.
		resetBaseGWKinds(t)
		baseGWSeqReset(t)
		api := packageAPI(t)
		usePackageSeams(t)
		audit := b2RecordAudit(t)
		baseSeedV2Staging(t, api.homePath, baseJournalDoc("started", []string{"new-a"}, []map[string]any{
			baseJournalItem("gizmo:t1", "gizmo", "t1-imported", "written"),
			baseJournalItem("gizmo:t2", "gizmo", "t2-imported", "planned"),
		}))
		b2Boot(t, api.homePath)
		require.Equal(t, []string{"undo:gizmo:t1"}, baseUndoEvents(),
			"S-13: the written item is undone through the kind's one Undo; the planned one needs no undo")
		b2SettledStaging(t, api.homePath, "base-stg")
		b2WantRecoveryAudit(t, *audit, "base-stg", "rolled_back")
	})

	t.Run("everything_present_with_started_journal_closes_done", func(t *testing.T) {
		// S-13 row 2 (K5): every agent published, t1 and t2 present, journal
		// still started → nothing changed, journal done.
		resetBaseGWKinds(t)
		baseGWSeqReset(t)
		api := packageAPI(t)
		usePackageSeams(t)
		audit := b2RecordAudit(t)
		basePublishedAgent(t, api.homePath, "new-a")
		baseSeedV2Staging(t, api.homePath, baseJournalDoc("started", []string{"new-a"}, []map[string]any{
			baseJournalItem("gizmo:t1", "gizmo", "t1-imported", "published"),
			baseJournalItem("gizmo:t2", "gizmo", "t2-imported", "published"),
		}))
		b2Boot(t, api.homePath)
		require.Empty(t, baseUndoEvents(), "S-13: nothing is undone when everything is present")
		require.FileExists(t, filepath.Join(api.homePath, "entities", "agents", "new-a.json"),
			"S-13: the published agent stays")
		b2SettledStaging(t, api.homePath, "base-stg")
		b2WantRecoveryAudit(t, *audit, "base-stg", "done")
	})

	t.Run("committed_journal_closes_done", func(t *testing.T) {
		// S-13 row 3: after committed → nothing changed, journal done.
		resetBaseGWKinds(t)
		baseGWSeqReset(t)
		api := packageAPI(t)
		usePackageSeams(t)
		basePublishedAgent(t, api.homePath, "new-a")
		baseSeedV2Staging(t, api.homePath, baseJournalDoc("committed", []string{"new-a"}, []map[string]any{
			baseJournalItem("gizmo:t1", "gizmo", "t1-imported", "published"),
		}))
		b2Boot(t, api.homePath)
		require.Empty(t, baseUndoEvents(), "S-13: a committed import is kept (K5)")
		b2SettledStaging(t, api.homePath, "base-stg")
	})

	t.Run("items_only_journal_recovers", func(t *testing.T) {
		// S-13 row 4 / S8: items only (no agent), after t1 → t1 undone,
		// journal rolled_back. Today recovery refuses "journal names no
		// agent": changed.
		resetBaseGWKinds(t)
		baseGWSeqReset(t)
		api := packageAPI(t)
		usePackageSeams(t)
		baseSeedV2Staging(t, api.homePath, baseJournalDoc("started", nil, []map[string]any{
			baseJournalItem("gizmo:t1", "gizmo", "t1-imported", "written"),
		}))
		b2Boot(t, api.homePath)
		require.Equal(t, []string{"undo:gizmo:t1"}, baseUndoEvents(),
			"S-13: an items-only journal recovers through the kind's Undo")
		b2SettledStaging(t, api.homePath, "base-stg")
	})

	t.Run("unknown_item_kind_is_rollback_incomplete_and_kept", func(t *testing.T) {
		// S-13 row 5: an item of a kind this build does not register →
		// journal rollback_incomplete, kept for the next start.
		resetBaseGWKinds(t)
		baseGWSeqReset(t)
		api := packageAPI(t)
		usePackageSeams(t)
		dir := baseSeedV2Staging(t, api.homePath, baseJournalDoc("started", nil, []map[string]any{
			baseJournalItem("widget:wg1", "widget", "wg1-imported", "written"),
		}))
		b2Boot(t, api.homePath)
		require.Empty(t, baseUndoEvents(), "no kind can undo the unknown item")
		require.DirExists(t, dir, "S-13: the staging stays for the next start")
		j, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State, "S-13: the journal is rollback_incomplete")
	})

	t.Run("one_audit_entry_carries_item_count_and_refs", func(t *testing.T) {
		// S9: one recovery audit entry with item_count and refs.
		resetBaseGWKinds(t)
		baseGWSeqReset(t)
		api := packageAPI(t)
		usePackageSeams(t)
		audit := b2RecordAudit(t)
		baseSeedV2Staging(t, api.homePath, baseJournalDoc("started", []string{"new-a"}, []map[string]any{
			baseJournalItem("gizmo:t1", "gizmo", "t1-imported", "written"),
			baseJournalItem("gizmo:t2", "gizmo", "t2-imported", "planned"),
		}))
		b2Boot(t, api.homePath)
		b2WantRecoveryAudit(t, *audit, "base-stg", "rolled_back")
		raw, err := json.Marshal((*audit)[len(*audit)-1])
		require.NoError(t, err)
		require.Contains(t, string(raw), "gizmo:t1", "S9: the audit entry carries the refs")
		require.Contains(t, string(raw), "gizmo:t2", "S9: the audit entry carries every ref")
	})
}

// b2RecordAuditSnapshot is removed: every subtest arms b2RecordAudit before
// the boot and passes the pointer to b2WantRecoveryAudit, exactly as the
// landed recovery tests do.

// TestBaseB2JournalsRecoverExactlyAsBefore — BASE-S-14.
func TestBaseB2JournalsRecoverExactlyAsBefore(t *testing.T) {
	t.Run("three_agents_two_published_rolls_back_like_D4_7", func(t *testing.T) {
		// The landed D4_7 setup through the landed fixture: three agents,
		// two published — every B2 assertion must hold unchanged (S9 last
		// row: every B2 recovery test passes except the declared re-points).
		pendings, published := b2D4Counts(7)
		f := b2RecoverySeed(t, 3, pendings, published)
		audit := b2RecordAudit(t)
		addTeamMember(t, f.api.homePath, f.ws, f.itemID(2)) // agent 3 joined, not renamed
		f.boot(t)
		for i := range f.items {
			b2RequireGone(t, f, i) // record, pending record, owned files, folder, team entry, edges
		}
		require.Equal(t, []string{"b2-existing-member"}, workspaceTeam(t, f.api.homePath, f.ws),
			"W's team is as before the import")
		b2SettledStaging(t, f.api.homePath, f.staging)
		b2WantRecoveryAudit(t, *audit, f.staging, "rolled_back")
	})

	t.Run("s1a_journal_recovers_as_before", func(t *testing.T) {
		// DBASE-3 row 1: the S1a journal (one new_agent_id, no list) keeps
		// its landed single-agent recovery outcome and the record is removed.
		// r3 J4 keeps the recoverLegacy helper optional — this test pins the
		// outcome through the seeded journal document only.
		resetBaseGWKinds(t)
		baseGWSeqReset(t)
		api := packageAPI(t)
		usePackageSeams(t)
		dir := b2JournalPath(api.homePath, "s1a-stg")
		require.NoError(t, os.MkdirAll(dir, 0o700))
		b2PutJSON(t, filepath.Join(dir, omnpkg.JournalName), map[string]any{
			"state":        "started",
			"new_agent_id": "s1a-agent",
		})
		b2Boot(t, api.homePath)
		b2SettledStaging(t, api.homePath, "s1a-stg")
		require.Empty(t, baseUndoEvents(), "the S1a path names no kind")
	})
}
