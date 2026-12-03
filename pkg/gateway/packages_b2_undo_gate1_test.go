package gateway

// Gate round 1, finding D5 (silent-failure review, finding 2): when the undo's
// delete cascade has already deleted an agent's chats and then reports a
// cleanup failure (the record deliberately stays, FR-037), removePublished
// throws the cascade result away — the 500 import_rollback_incomplete details
// and the CLI line report only the leftover agent_record and never say that
// chats were deleted.
//
// Oracle (spec rows, export-import-b1-spec.md addition for slice B2):
//   B2A-19 — the failed apply answers 500 import_rollback_incomplete with
//            details.leftovers (and details.staging_id);
//   B2A-21 — the undone forms and the CLI name each agent removed with its
//            work and the cascade's counts, and "the package_import audit
//            entry carries the same IDs and counts and no content". B2A-21
//            does not make the counts conditional on the undo finishing: the
//            chats named are already gone, and an answer that hides them
//            tells the person the agent's chats are still there.
//
// The cleanup failure is planted the FR-037 way, with no permission tricks and
// no new seam: the agent's carry-forward pair path (workspaces/<ws>/.omnipus/
// carry-forward/<id>.md) holds a NON-EMPTY directory, which os.Remove refuses,
// so cascadeDeleteAgentCarryForwardFiles returns a warning after the session
// step has already deleted the fixture's one chat — exactly the failure shape
// RunAgentDeleteCascade documents (a non-file at the pair path is reported,
// never erased).
import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/stretchr/testify/require"
)

func TestPackagesB2UndoIncompleteKeepsTheCascadeCounts(t *testing.T) {
	var pairDir string
	r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
		// The work the cascade destroys before it fails: one chat only this
		// agent took part in.
		b2UseChat(t, r.api, id, false)
		// The cleanup failure: a non-empty directory at the carry-forward pair
		// path. os.Remove refuses it, the cascade warns (FR-037) and keeps the
		// record for retry — after the chat above is already gone.
		pairDir = b2SummaryPath(r.api.homePath, r.ws, id)
		b2ForeignFile(t, filepath.Join(pairDir, "blocked.md"), "a blocked summary file")
	})

	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rollback_incomplete")
	require.Equal(t, r.staging, packageDetail(er, "staging_id"), "B2A-19: details.staging_id")
	require.Equal(t, "remove", packageDetail(er, "failed_step"), "the undo stopped at the published agent's removal")
	id := r.ids(t)[0]
	require.Equal(t, id, packageDetail(er, "agent_id"), "the stopped step names the agent")

	// The leftover is truthful: the record really is still there (the cascade
	// keeps it for retry, FR-037).
	require.Contains(t, b2DetailStrings(t, r, "leftovers"), "agent_record",
		"B2A-19: the incomplete undo names what could not be removed")
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".json"),
		"the cascade kept the record for retry, so the leftover names the truth")

	// The defect: the counts of the work already destroyed survive the failure.
	row := b2RemovedWork(t, r, id) // fails on the base: the agent is missing from removed_with_work
	b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"sessions_deleted": 1}))
	require.DirExists(t, pairDir, "fixture: the pair path held a directory, so the cascade warned (CleanupFailed)")

	// The audit entry carries the same IDs and counts and no content (B2A-21),
	// in the incomplete shape this run answers with. The outcome word itself is
	// pinned by the existing audit rows; this check is the IDs-and-counts rule.
	b2RequireWorkAuditIncomplete(t, *audit, r.staging, id, row, "a blocked summary file")
}

// b2DetailStrings lists one string array of the answer's details map.
func b2DetailStrings(t *testing.T, r *b2UndoRun, key string) []string {
	t.Helper()
	doc := r.answer(t)
	details, _ := doc["details"].(map[string]any)
	raw, _ := details[key].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		s, ok := v.(string)
		require.True(t, ok, "details.%s is a list of strings: %v", key, details[key])
		out = append(out, s)
	}
	return out
}

// b2RequireWorkAuditIncomplete is b2CheckWorkAudit's rule for an undo that
// ended import_rollback_incomplete: exactly one import-kind entry carries
// removed_with_work, it names the staging, its row is the answer's row (IDs
// and the five counts), and no field carries planted content. It leaves the
// outcome word to b2WantRecoveryAudit's siblings, which pin it per shape.
func b2RequireWorkAuditIncomplete(t *testing.T, entries []b2AuditEntry, stagingID, id string, row map[string]any, planted ...string) {
	t.Helper()
	var carrying []b2AuditEntry
	for _, e := range entries {
		if _, ok := e.fields["removed_with_work"]; ok {
			carrying = append(carrying, e)
		}
	}
	require.Len(t, carrying, 1, "exactly one audit entry carries removed_with_work: %v", entries)
	entry := carrying[0]
	require.Equal(t, "import", entry.kind, "the entry is the package_import event")
	require.Equal(t, stagingID, entry.fields["staging_id"], "the entry names the import's staging")
	rows, err := b2DecodeAuditWork(entry.fields["removed_with_work"])
	require.NoError(t, err, "the entry's removed_with_work decodes (IDs and counts, no why)")
	require.Len(t, rows, 1, "the entry lists the one agent removed with its work: %v", rows)
	require.Equal(t, id, rows[0]["new_id"], "the entry names the agent")
	for _, key := range b2WorkCounters {
		require.Equal(t, row[key], rows[0][key], "the entry's %s equals the answer row's (the same IDs and counts)", key)
	}
	for key, value := range entry.fields {
		for _, content := range append(append([]string{}, b2WorkContent...), planted...) {
			require.NotContains(t, value, content, "the audit field %s carries content (IDs and counts only)", key)
		}
	}
}
