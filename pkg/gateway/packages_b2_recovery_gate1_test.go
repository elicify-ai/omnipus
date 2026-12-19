package gateway

// Gate round 1, finding D4 (silent-failure review, finding 1): after the live
// undo deleted a published agent's record but could not remove its files (or
// the process stopped between the two), the next start's recovery treats the
// id as never published and discards it as a pending — DiscardPending
// removes the whole agents/<id>/ folder, including files a person put there.
// The live undo keeps those files (rest_packages_apply.go::removeImportedFiles
// returns nil while the folder still holds entries), and the docs promise them:
// docs/export-import.md, "If an import of several agents fails": "Files you
// put in an agent's folder are kept." The restart the rollback_incomplete
// answer asks for must not take them away.
//
// Oracle (spec rows, export-import-b1-spec.md addition for slice B2):
//   B2A-16 — at start every unfinished journal is settled: not every listed
//            agent published means the whole import is undone as in B2A-18;
//   B2A-18 — the undo runs in reverse order and "an agent a person already
//            deleted counts as removed";
//   docs   — a person's files in the agent's folder are kept.
//
// Journal-settle decision (asked of the test author by the brief): the import
// settles **rolled_back**. B2A-16 makes "every listed agent published" the
// only close-as-done case; agent 1's record is already gone, so the import is
// undone, and B2A-18's "counts as removed" makes that undo complete — keeping
// the person's files is the promised outcome of a clean undo (the live undo
// reports exactly that as success), not a failed step, so the journal is not
// rollback_incomplete. If the fix instead reports the kept folder as a failed
// step, that is a design choice to settle with the team lead, not a silent
// re-pointing of this row.
//
// The fixture uses the recovery harness (b2RecoverySeed) and the product's
// real boot recovery (recoverImportsBeforeRoster) — no new seam.
import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestPackagesB2RecoveryKeepsAPersonsFilesInADiscardedFolder(t *testing.T) {
	// Two agents: agent 1 pending and then published (its real record, roster
	// entry, team entry and self-row), agent 2 a genuine never-published
	// pending. The journal names both, state started.
	f := b2RecoverySeed(t, 2, 2, 1)
	publishedID := f.itemID(0)

	// The live undo's half-done state: the cascade deleted the record (the
	// store's DeleteState keeps AGENT.md, removes the SOUL bytes), and the
	// import's own file removal never ran. A person has put notes.txt in the
	// folder since.
	store := agentstore.New(f.home)
	rev, err := store.PeekRevision(publishedID)
	require.NoError(t, err, "fixture: the published record is readable")
	_, err = store.DeleteState(publishedID, rev)
	require.NoError(t, err, "fixture: the record is deleted the way the cascade leaves it")
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.home), publishedID+".json"),
		"fixture: the published record is gone, so recovery sees the id as not published")
	require.FileExists(t, filepath.Join(f.home, "agents", publishedID, "AGENT.md"),
		"fixture: the import's own AGENT.md is still in the folder")

	notes := filepath.Join(f.home, "agents", publishedID, "notes.txt")
	const notesBody = "a person's notes"
	b2ForeignFile(t, notes, notesBody)
	before, err := os.ReadFile(notes)
	require.NoError(t, err, "fixture: notes.txt is readable before the start")

	audit := b2RecordAudit(t)
	f.boot(t)

	after, err := os.ReadFile(notes)
	require.NoError(t, err,
		"D4: a person's notes.txt survives the recovery of an import whose agent record was already removed — "+
			"DiscardPending removed the whole folder the live undo keeps (docs: Files you put in an agent's folder are kept)")
	require.Equal(t, string(before), string(after), "D4: notes.txt is byte-identical")

	// The control: a genuinely never-published pending agent is still removed
	// whole — the sweep and the discard keep their bite (B2A-17's sweep keeps
	// only named pendings; this one is named, and its undo discards it).
	b2RequireGone(t, f, 1)

	// The import settled (the decision above): the staging folder is gone and
	// the recovery audit entry closed the import as rolled back.
	b2SettledStaging(t, f.api.homePath, f.staging)
	b2WantRecoveryAudit(t, *audit, f.staging, string(omnpkg.JournalRolledBack))
}
