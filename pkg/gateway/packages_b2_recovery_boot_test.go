package gateway

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CHECK F4 (B2A-16): the stops of spec D4 run through the product's real
// start-up. Every test below builds a fresh data folder, leaves on it the disk
// and the extended journal (B2A-15) a stop at that point leaves, and calls
// runContextWithOptions.loadConfigAndProvider (b2Boot): bootRecoverImports and
// then, in the same call, the first roster load. A recovery that ran after the
// roster loaded, or not at all, shows in the roster the call returns. The same
// points through the REST fixture are in packages_b2_recovery_crash_test.go.
//
// Class: behavioural RED. The base reads only the S1a journal shape (one
// new_agent_id), so a B2 journal's list is not honoured: the imported agents
// are still on disk and in the roster after the start-up.

// b2D4Counts is how many pending records and how many renames spec D4 point
// 1-7 (before the commit point) has made for a three-agent import.
func b2D4Counts(point int) (pendings, published int) {
	if point >= 2 {
		pendings = 1
	}
	if point >= 4 {
		pendings = 3
	}
	if point >= 6 {
		published = 1
	}
	if point == 7 {
		published = 2
	}
	return pendings, published
}

// b2D4BeforeCommit leaves on home what a stop at D4 point 1-7 leaves, journal
// included (D4: 1 journal durable, no pending; 2 pending 1 exists; 4 every
// pending; 5 agent 1 joined, not renamed; 6 agent 1 renamed; 7 agents 1 and 2
// renamed, agent 3 joined, not renamed).
func b2D4BeforeCommit(t *testing.T, home string, point int) *b2RecoveryFixture {
	t.Helper()
	pendings, published := b2D4Counts(point)
	f := b2BootSeedState(t, home, []string{"worker", "worker", "worker"}, pendings, published)
	if point == 5 {
		addTeamMember(t, home, f.ws, f.itemID(0)) // joined, not renamed
	}
	if point == 7 {
		addTeamMember(t, home, f.ws, f.itemID(2)) // agent 3 joined, not renamed
	}
	f.write(t)
	return f
}

// b2EdgesNamingNone is every delegation row of ws that names none of ids, as
// canonical JSON in stored order.
func b2EdgesNamingNone(t *testing.T, home, ws string, ids ...string) []string {
	t.Helper()
	kept := []string{}
	for _, row := range b2Edges(t, home, ws) {
		names := false
		for _, id := range ids {
			if strings.Contains(row, id) {
				names = true
			}
		}
		if !names {
			kept = append(kept, row)
		}
	}
	return kept
}

// b2ItemIDs is the new_id of every item of the fixture.
func b2ItemIDs(f *b2RecoveryFixture) []string {
	ids := make([]string, 0, len(f.items))
	for i := range f.items {
		ids = append(ids, f.itemID(i))
	}
	return ids
}

// b2WantBootRecoveryAudit asserts B2A-16's one package.recovery audit entry in
// the real audit log of home: outcome and staging id as wanted.
func b2WantBootRecoveryAudit(t *testing.T, home, stagingID, outcome string) {
	t.Helper()
	entries := b2RecoveryAudit(t, home)
	require.Len(t, entries, 1, "B2A-16: one package_recovery audit entry for the recovered import; entries=%v", entries)
	require.Equal(t, "recovery", entries[0].Details["operation"])
	require.Equal(t, outcome, entries[0].Details["outcome"], "the recovery audit entry's outcome")
	require.Equal(t, stagingID, entries[0].Details["staging_id"], "the recovery audit entry names the import's staging")
}

// B2A-16: "Given the stop of spec D4 at each point 1-7 / When the gateway
// starts again / Then before the roster loads every imported agent is gone from
// disk and from the team (every import-owned artifact verified); the import's
// staging folder is removed with its journal; the roster contains none of them;
// one package_recovery audit entry says the import rolled back."
func TestPackagesB2BootRecoversBeforeRosterBeforeCommit(t *testing.T) {
	for point := 1; point <= 7; point++ {
		t.Run(fmt.Sprintf("D4_%d", point), func(t *testing.T) {
			home := b2BootHome(t, nil)
			f := b2D4BeforeCommit(t, home, point)
			foreign := b2EdgesNamingNone(t, home, f.ws, b2ItemIDs(f)...)
			require.Len(t, foreign, 1, "fixture: the foreign delegation row of W")

			rc := b2Boot(t, home)

			for i := range f.items {
				b2RequireGone(t, f, i) // record, pending record, owned files, folder, team entry, edges
			}
			require.Equal(t, []string{b2BootExistingMember}, workspaceTeam(t, home, f.ws), "W's team is as before the import")
			require.Equal(t, foreign, b2Edges(t, home, f.ws), "every delegation row that is not an import's own is unchanged")
			roster := b2RosterIDs(rc.cfg)
			for _, id := range b2ItemIDs(f) {
				require.NotContains(t, roster, id, "the first roster load holds no imported agent")
			}
			b2SettledStaging(t, home, f.staging)
			b2WantBootRecoveryAudit(t, home, f.staging, "rolled_back")
		})
	}
}

// B2A-16 (CA change 2): "... D4 points 8-9 ... Then all 3 agents are in W's team
// and the roster, byte-identical to before the start; the recovery only closes
// the journal — it never finishes forward — and removes the staging folder with
// the closed journal; one package_recovery audit entry records the import as
// done."
func TestPackagesB2BootRecoversBeforeRosterAtCommit(t *testing.T) {
	for _, point := range []int{8, 9} {
		t.Run(fmt.Sprintf("D4_%d", point), func(t *testing.T) {
			home := b2BootHome(t, nil)
			f := b2BootSeed(t, home, []string{"worker", "worker", "worker"}, 3, 3)
			if point == 8 {
				f.setJournalState(t, omnpkg.JournalStarted) // the last rename is done, the committed journal is not
			} else {
				f.setJournalState(t, omnpkg.JournalCommitted)
			}
			before := b2SurvivorImage(t, f, 0, 1, 2)

			rc := b2Boot(t, home)

			require.Equal(t, before, b2SurvivorImage(t, f, 0, 1, 2), "all three agents stay on disk and in W's team, nothing is rewritten (CA change 2: close only)")
			roster := b2RosterIDs(rc.cfg)
			for _, id := range b2ItemIDs(f) {
				require.Contains(t, roster, id, "the first roster load holds every agent the import added")
			}
			b2SettledStaging(t, home, f.staging)
			b2WantBootRecoveryAudit(t, home, f.staging, "done")
		})
	}
}

// B2A-16 (C6, DB2-1): "S1 and S2 end undone with W's team as before the import
// (S1a D7-23c/d outcome); S3 ends done with the agent present and on W's team
// (S1a D7-23e outcome)." The single-agent B2 journal is a list of one (B2A-15).
func TestPackagesB2BootSingleAgentC6(t *testing.T) {
	for _, point := range []string{"S1_join", "S2_self_row", "S3_rename_before_note"} {
		t.Run(point, func(t *testing.T) {
			published := 0
			if point == "S3_rename_before_note" {
				published = 1
			}
			home := b2BootHome(t, nil)
			f := b2BootSeedState(t, home, []string{"worker"}, 1, published)
			id := f.itemID(0)
			if published == 0 {
				addTeamMember(t, home, f.ws, id) // the join happened
			}
			if point == "S2_self_row" {
				selfRow, isEdge := f.items[0]["seeded_self_row"].(workspace.DelegationEdge)
				require.True(t, isEdge, "fixture: the seeded self row is stored")
				f.edges = append(f.edges, selfRow)
				f.saveEdges(t)
			}
			f.write(t)

			rc := b2Boot(t, home)

			b2SettledStaging(t, home, f.staging)
			if published == 1 {
				require.FileExists(t, filepath.Join(agentstore.RecordsDir(home), id+".json"),
					"the last rename is the single-agent commit")
				require.Contains(t, workspaceTeam(t, home, f.ws), id)
				require.Contains(t, b2RosterIDs(rc.cfg), id, "the agent is in the first roster")
				b2WantBootRecoveryAudit(t, home, f.staging, "done")
				return
			}
			b2RequireGone(t, f, 0)
			require.Equal(t, []string{b2BootExistingMember}, workspaceTeam(t, home, f.ws), "W's team is as before the import")
			require.NotContains(t, b2RosterIDs(rc.cfg), id, "the agent is not in the first roster")
			b2WantBootRecoveryAudit(t, home, f.staging, "rolled_back")
		})
	}
}
