package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B2A-17: "The orphan-pending sweep keeps every pending agent named in any
// unfinished journal's list." The keep branch had no assertion (CHECK round-2
// delta): the traceability row named only the settlement test
// TestPackagesB2LegacyJournalAndOwnedPending, whose journal's recovery
// completes, so its sweep decision is never exercised.
//
// This test drives the branch through the product's real recovery (no new
// seam): the boot recovery of an unfinished three-agent journal FAILS again,
// so every listed pending is still on disk when the orphan sweep runs. The
// sweep must keep the two pendings the journal still names — record, owned
// folder and owned-file bytes — and remove the one pending no journal names.
//
// Why the failure is a listed ID that agentstore.ValidateAgentID rejects and
// not the RecoveryLeave seam the other recovery tests use:
// omnpkg.rollbackRecovered runs the discard even when the leave fails
// (pkg/omnpkg/recovery.go), so a leave-failed recovery leaves no pending on
// disk and the sweep's keep decision has no observable effect — such a test
// cannot fail on a sweep that ignores the journal list. The recovery undo's
// discard is not seamed (packageRecoveryOps.DiscardPending calls the real
// store), so the one reachable recovery failure that leaves named pendings
// intact is one that fails before any undo runs: Published refuses an invalid
// ID before its Stat, and recovery records the failed import and returns.
// The spec fixes the outcome (keep), not the failure cause. Wiring
// packageT5.DiscardPending into the recovery ops would be a production change
// and is not a test's to make.
//
// The test proves only B2A-17's first sentence: keep across the sweep, the
// unlisted orphan removed, the journal still present and unfinished. It does
// not prove a later boot retries or settles (no second boot here), and says
// nothing about pre-B2 journals (TestPackagesB2LegacyJournalAndOwnedPending).
// The journal state value below is the engine's failed-settlement state
// (B2A-16 keeps a failed import's journal for the next start); the
// spec-sourced core of that assertion is presence and non-terminal state.
func TestPackagesB2RecoveryFailedKeepsJournalPendings(t *testing.T) {
	f := b2RecoverySeed(t, 3, 3, 0) // three real pendings; the journal names all three

	// The journal's boot recovery fails on this listed ID: ValidateAgentID
	// rejects it (only [A-Za-z0-9] with single [-_.] separators is allowed),
	// packageRecoveryOps.Published refuses it before any Stat, and the
	// recovery records the failed import before any undo runs.
	const unreachableID = "../b2-not-an-agent-id"
	f.doc["new_agent_ids"] = []string{f.itemID(0), f.itemID(1), unreachableID}
	f.write(t) // agent 3's pending record is on disk but no journal names it now

	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.home), f.itemID(2)+".pending"),
		"fixture: the third pending record exists before the start-up")

	// Owned-file bytes before the start, so a kept agent is proved untouched,
	// not merely present.
	owned := map[string][]byte{}
	for _, i := range []int{0, 1} {
		for _, name := range []string{"SOUL.md", "AGENT.md"} {
			raw, err := os.ReadFile(filepath.Join(f.home, "agents", f.itemID(i), name))
			require.NoError(t, err, "fixture: owned file of agent %d readable", i+1)
			owned[f.itemID(i)+"/"+name] = raw
		}
	}

	f.boot(t)

	// B2A-17: every pending agent the unfinished journal names survives the
	// sweep — pending record, owned folder, byte-exact owned files.
	for _, i := range []int{0, 1} {
		id := f.itemID(i)
		require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.home), id+".pending"),
			"B2A-17: the sweep keeps pending agent %d, named by the unfinished journal", i+1)
		for _, name := range []string{"SOUL.md", "AGENT.md"} {
			raw, err := os.ReadFile(filepath.Join(f.home, "agents", id, name))
			require.NoError(t, err, "kept agent %d's owned folder is intact", i+1)
			require.Equal(t, owned[id+"/"+name], raw, "the sweep did not touch kept agent %d's %s", i+1, name)
		}
	}

	// The sweep still bites: the pending no journal names is an orphan and is
	// removed with its owned folder.
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.home), f.itemID(2)+".pending"),
		"B2A-17: the pending no unfinished journal names is removed by the orphan sweep")
	require.NoDirExists(t, filepath.Join(f.home, "agents", f.itemID(2)),
		"the orphan's owned folder is removed with it")

	// The failed import's journal is still present, not closed: the recovery
	// failed again, so the import stays unfinished for the next start.
	raw, err := os.ReadFile(b2JournalPath(f.home, f.staging))
	require.NoError(t, err, "the failed import's journal is still present")
	var j omnpkg.JournalFile
	require.NoError(t, json.Unmarshal(raw, &j), "the journal is readable")
	require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State,
		"the failed recovery left the journal unfinished for the next start")
}
