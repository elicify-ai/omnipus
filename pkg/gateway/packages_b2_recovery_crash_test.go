package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// B2A-16: a stop at each D4 point 1-7 is undone at the next start, before the
// roster loads: every import-owned artifact is gone (the agents with their
// work), the import's staging folder is removed with its journal as in S1a, and
// one package_recovery audit entry says the import rolled back.
func TestPackagesB2RecoveryBeforeCommit(t *testing.T) {
	for point := 1; point <= 7; point++ {
		t.Run(fmt.Sprintf("D4_%d", point), func(t *testing.T) {
			pendings, published := b2D4Counts(point)
			f := b2RecoverySeed(t, 3, pendings, published)
			audit := b2RecordAudit(t)
			var chat string
			if point == 5 {
				addTeamMember(t, f.api.homePath, f.ws, f.itemID(0)) // joined, not renamed
			}
			if point == 7 {
				addTeamMember(t, f.api.homePath, f.ws, f.itemID(2)) // agent 3 joined, not renamed
				chat = b2UseChat(t, f.api, f.itemID(0), false)      // a chat naming published agent 1
			}
			foreign := b2EdgesNamingNone(t, f.api.homePath, f.ws, b2ItemIDs(f)...)
			require.Len(t, foreign, 1, "fixture: the foreign delegation row of W")
			f.boot(t)
			for i := range f.items {
				b2RequireGone(t, f, i) // record, pending record, owned files, folder, team entry, edges
			}
			if chat != "" {
				require.NoDirExists(t, chat, "B2A-18: the chat naming only the removed agent is deleted with its work")
			}
			require.Equal(t, []string{"b2-existing-member"}, workspaceTeam(t, f.api.homePath, f.ws), "W's team is as before the import")
			require.Equal(t, foreign, b2Edges(t, f.api.homePath, f.ws), "every delegation row that is not an import's own is unchanged")
			b2SettledStaging(t, f.api.homePath, f.staging)
			b2WantRecoveryAudit(t, *audit, f.staging, "rolled_back")
		})
	}
}

// B2A-16 (CA change 2): a stop at D4 points 8-9 leaves every agent published;
// start-up recovery only closes the journal — it never finishes forward. All
// three agents stay on disk and in W's team byte-identically, the staging
// folder is removed with the closed journal, and one recovery audit entry
// records the import as done.
func TestPackagesB2RecoveryAtCommit(t *testing.T) {
	for _, point := range []int{8, 9} {
		t.Run(fmt.Sprintf("D4_%d", point), func(t *testing.T) {
			f := b2RecoverySeed(t, 3, 3, 3)
			audit := b2RecordAudit(t)
			if point == 8 {
				f.setJournalState(t, omnpkg.JournalStarted) // the last rename is done, the committed journal is not
			} else {
				f.setJournalState(t, omnpkg.JournalCommitted)
			}
			before := b2SurvivorImage(t, f, 0, 1, 2)
			f.boot(t)
			require.Equal(t, before, b2SurvivorImage(t, f, 0, 1, 2), "all three agents stay, nothing is rewritten (CA change 2: close only)")
			b2SettledStaging(t, f.api.homePath, f.staging)
			b2WantRecoveryAudit(t, *audit, f.staging, "done")
		})
	}
}

// B2A-16 (C6, DB2-1): one agent keeps S1a's outcome. The single-agent B2
// journal (a list of one, B2A-15) settles as S1a settles a pre-B2 journal:
// the crash points S1-S2 end undone, S3 (the last rename) ends done.
func TestPackagesB2SingleAgentC6(t *testing.T) {
	for _, point := range []string{"S1_join", "S2_self_row", "S3_rename_before_note"} {
		t.Run(point, func(t *testing.T) {
			published := 0
			if point == "S3_rename_before_note" {
				published = 1
			}
			f := b2RecoverySeed(t, 1, 1, published)
			audit := b2RecordAudit(t)
			if published == 0 {
				addTeamMember(t, f.api.homePath, f.ws, f.itemID(0)) // the join happened
			}
			if point == "S2_self_row" {
				selfRow, isEdge := f.items[0]["seeded_self_row"].(workspace.DelegationEdge)
				require.True(t, isEdge, "fixture: the seeded self row is stored")
				f.edges = append(f.edges, selfRow)
				f.saveEdges(t)
			}
			f.boot(t)
			b2SettledStaging(t, f.api.homePath, f.staging)
			if published == 1 {
				require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), f.itemID(0)+".json"),
					"the last rename is the single-agent commit")
				require.Contains(t, workspaceTeam(t, f.api.homePath, f.ws), f.itemID(0))
				b2WantRecoveryAudit(t, *audit, f.staging, "done")
			} else {
				b2RequireGone(t, f, 0)
				require.Equal(t, []string{"b2-existing-member"}, workspaceTeam(t, f.api.homePath, f.ws), "W's team is as before the import")
				b2WantRecoveryAudit(t, *audit, f.staging, "rolled_back")
			}
		})
	}
}

// b2UndoingFixture is the disk and journal a crashed undo leaves: five agents,
// agents 1-2 published, agent 2 withdrawn (renamed back to pending) or already
// discarded, pendings 3-5 discarded, journal rollback_incomplete (B2A-16 keeps
// it for the next start).
func b2UndoingFixture(t *testing.T, point string) *b2RecoveryFixture {
	t.Helper()
	f := b2RecoverySeed(t, 5, 5, 2)
	if point != "D4_12_undoing" {
		for _, i := range []int{2, 3, 4} {
			b2Erase(t, f, i, "") // the reverse-order undo already discarded pendings 5, 4 and 3
		}
		id := f.itemID(1)
		records := agentstore.RecordsDir(f.api.homePath)
		require.NoError(t, os.Rename(filepath.Join(records, id+".json"), filepath.Join(records, id+".pending")))
		if point == "D4_11b_discarded" {
			require.NoError(t, os.Remove(filepath.Join(records, id+".pending")))
			for _, name := range []string{"SOUL.md", "AGENT.md"} {
				require.NoError(t, os.Remove(filepath.Join(f.api.homePath, "agents", id, name)))
			}
			require.NoError(t, os.Remove(filepath.Join(f.api.homePath, "agents", id)))
		}
	}
	f.setJournalState(t, omnpkg.JournalRollbackIncomplete)
	return f
}

// B2A-16: a stop during the undo is continued at the next start and ends with
// every agent of the import gone — the undo runs in reverse order and continues
// past failures — and one recovery audit entry says the import rolled back.
func TestPackagesB2RecoveryDuringUndo(t *testing.T) {
	for _, point := range []string{"D4_11_withdrawn", "D4_11b_discarded", "D4_12_undoing"} {
		t.Run(point, func(t *testing.T) {
			f := b2UndoingFixture(t, point)
			audit := b2RecordAudit(t)
			f.boot(t)
			for i := range f.items {
				b2RequireGone(t, f, i)
			}
			b2SettledStaging(t, f.api.homePath, f.staging)
			b2WantRecoveryAudit(t, *audit, f.staging, "rolled_back")
		})
	}
}
