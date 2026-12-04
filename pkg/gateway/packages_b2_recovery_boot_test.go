package gateway

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CHECK F4 (B2-S-100, 101, 101a): the stops of spec D4 run through the product's
// real start-up. Every test below builds a fresh data folder, leaves on it the
// disk and the operation record a stop at that point leaves, and calls
// runContextWithOptions.loadConfigAndProvider (b2Boot): bootRecoverImports and
// then, in the same call, the first roster load. A recovery that ran after the
// roster loaded, or not at all, shows in the roster the call returns. The same
// points through the REST fixture are in packages_b2_recovery_crash_test.go.
//
// Class: behavioural RED. The base boots S1a staging journals only, so a B2
// record is still applying after the start-up and the imported agents are still
// on disk and in the roster.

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

// b2D4BeforeCommit leaves on home what a stop at D4 point 1-7 leaves, record
// included (D4: 1 T1 durable, no pending; 2 pending 1 without its T2 note; 3 T2
// of agent 1; 4 every pending and T2; 5 agent 1 joined, not renamed; 6 agent 1
// renamed, no T3 note; 7 agents 1 and 2 renamed with their notes, agent 3
// joined, not renamed).
func b2D4BeforeCommit(t *testing.T, home string, point int) *b2RecoveryFixture {
	t.Helper()
	pendings, published := b2D4Counts(point)
	f := b2BootSeedState(t, home, []string{"worker", "worker", "worker"}, pendings, published)
	switch point {
	case 2:
		delete(f.items[0], "revision") // pending 1 exists, its T2 note does not
	case 5:
		addTeamMember(t, home, f.ws, f.itemID(0)) // joined, not renamed
	case 6:
		delete(f.items[0], "published") // renamed, T3 note not written
	case 7:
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

// B2-S-100: "Given the crash seam stops the gateway at each D4 point 1-7 / When
// the gateway starts again / Then before the roster loads every imported agent is
// gone from disk and from the team (every import-owned artifact verified); the
// record reads undone with reason_code: gateway_stopped; the roster contains none
// of them; one package_recovery audit entry exists."
func TestPackagesB2BootRecoversBeforeRosterBeforeCommit(t *testing.T) {
	for point := 1; point <= 7; point++ {
		t.Run(fmt.Sprintf("D4_%d", point), func(t *testing.T) {
			home := b2BootHome(t, nil)
			f := b2D4BeforeCommit(t, home, point)
			_, published := b2D4Counts(point)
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
			got := f.read(t)
			require.Equal(t, "undone", got["state"])
			undo, ok := got["undo"].(map[string]any)
			require.True(t, ok, "the record carries the undo")
			require.Equal(t, "gateway_stopped", undo["reason_code"])
			want := []string{"not_added", "not_added", "not_added"}
			for i := 0; i < published; i++ {
				want[i] = "removed"
			}
			require.Equal(t, want, b2Outcomes(t, got), "D4 table: an agent that was renamed is removed, any other was never added")
			entries := b2RecoveryAudit(t, home)
			require.Len(t, entries, 1, "one package_recovery audit entry for the recovered import")
			require.Equal(t, "recovery", entries[0].Details["operation"])
		})
	}
}

// B2-S-101: "... D4 points 8-10 ... Then all 3 agents are in W's team and the
// roster; the record reads done with "The import finished when Omnipus started
// again." and activation pending."
func TestPackagesB2BootRecoversBeforeRosterAtCommit(t *testing.T) {
	for _, point := range []int{8, 9, 10} {
		t.Run(fmt.Sprintf("D4_%d", point), func(t *testing.T) {
			home := b2BootHome(t, nil)
			f := b2BootSeedState(t, home, []string{"worker", "worker", "worker"}, 3, 3)
			if point == 8 {
				delete(f.items[2], "published") // the last rename is done, T3 and T4 are not
				f.write(t)
			} else {
				f.commit(t)
			}
			before := b2SurvivorImage(t, f, 0, 1, 2)

			rc := b2Boot(t, home)

			require.Equal(t, before, b2SurvivorImage(t, f, 0, 1, 2), "all three agents stay on disk and in W's team, nothing is rewritten")
			roster := b2RosterIDs(rc.cfg)
			for _, id := range b2ItemIDs(f) {
				require.Contains(t, roster, id, "the first roster load holds every agent the import added")
			}
			got := f.read(t)
			require.Equal(t, "done", got["state"])
			require.Equal(t, []string{"added", "added", "added"}, b2Outcomes(t, got))
			result, ok := got["result"].(map[string]any)
			require.True(t, ok, "a recovered record carries its result")
			require.Equal(t, true, result["recovered"])
			require.Equal(t, "pending", result["activation"])
			require.Len(t, result["created"], 3)
			warnings, ok := result["warnings"].([]any)
			require.True(t, ok, "the result lists its warnings")
			require.Len(t, warnings, 1, "DB2-27: no warning that only the original run could know is repeated")
			warning, ok := warnings[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, "import_recovered", warning["code"])
			require.Equal(t, "The import finished when Omnipus started again.", warning["message"])
			entries := b2RecoveryAudit(t, home)
			require.Len(t, entries, 1, "one package_recovery audit entry for the recovered import")
			require.Equal(t, "recovery", entries[0].Details["operation"])
		})
	}
}

// B2-S-101a: "S1 and S2 end undone with W's team as before the import (S1a
// D7-23c/d outcome); S3 ends done with the agent present and on W's team (S1a
// D7-23e outcome)."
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
				f.edges = append(f.edges, f.items[0]["seeded_self_row"].(workspace.DelegationEdge))
				f.saveEdges(t)
			}
			delete(f.items[0], "published")
			f.write(t)

			rc := b2Boot(t, home)

			got := f.read(t)
			if published == 1 {
				require.Equal(t, "done", got["state"], "the last rename is the single-agent commit, T4 is not needed")
				require.FileExists(t, filepath.Join(agentstore.RecordsDir(home), id+".json"))
				require.Contains(t, workspaceTeam(t, home, f.ws), id)
				require.Contains(t, b2RosterIDs(rc.cfg), id, "the agent is in the first roster")
				require.Equal(t, []string{"added"}, b2Outcomes(t, got))
				return
			}
			b2RequireGone(t, f, 0)
			require.Equal(t, "undone", got["state"])
			require.Equal(t, []string{"not_added"}, b2Outcomes(t, got))
			require.Equal(t, []string{b2BootExistingMember}, workspaceTeam(t, home, f.ws), "W's team is as before the import")
			require.NotContains(t, b2RosterIDs(rc.cfg), id, "the agent is not in the first roster")
		})
	}
}
