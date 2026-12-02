package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// B2A-18 and B2A-19: a failure while publishing agent 3 of 5 undoes the whole
// import — published agents 1-2 through the cascade, pendings 3-5 discarded —
// leaving nothing of any of the five, and answers 500 import_rolled_back with
// details.staging_id. The package_import audit entry carries the same two
// removed agents with the same counts (B2A-21).
func TestPackagesB2PublishFailureUndoesAllFive(t *testing.T) {
	r := b2RunUndo(t, b2UndoOpts{count: 5, failAt: 3,
		prepare: func(t *testing.T, r *b2UndoRun) { r.audit = b2RecordAudit(t) }})
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	require.Equal(t, r.staging, packageDetail(er, "staging_id"), "B2A-19: details.staging_id")
	for _, id := range r.ids(t) {
		b2RequireAgentGone(t, r.api, r.ws, id)
	}
	require.Len(t, r.calls, 3, "publication stopped at the failing third agent")
	b2SettledStaging(t, r.api.homePath, r.staging)
	// B2A-21: the undone answer names the two published agents with the
	// cascade's counts; the never-added agents are not named.
	rows := r.removedRows(t)
	require.Len(t, rows, 2, "the answer names exactly the published agents: %v", rows)
	require.Equal(t, r.ids(t)[0], rows[0]["new_id"], "manifest order: agent 1 first")
	require.Equal(t, r.ids(t)[1], rows[1]["new_id"], "agent 2 second")
	for _, row := range rows {
		b2RequireWorkCounts(t, row, b2WorkExpect(nil))
	}
	// The audit entry carries the same IDs and counts, and no content.
	require.NotNil(t, r.audit, "the run recorded its audit entries")
	imports := b2AuditKinds(*r.audit, "import")
	require.Len(t, imports, 1, "one package_import audit entry for the failed import")
	entry := imports[0]
	require.Equal(t, "rolled_back", entry.fields["outcome"], "the entry's outcome")
	require.Equal(t, r.staging, entry.fields["staging_id"], "the entry names the import's staging")
	auditRows, err := b2DecodeAuditWork(entry.fields["removed_with_work"])
	require.NoError(t, err, "the entry carries the removed agents; fields=%v", entry.fields)
	require.Len(t, auditRows, 2, "the entry names both published agents")
	for i, want := range r.ids(t)[:2] {
		require.Equal(t, want, auditRows[i]["new_id"], "audit row %d names the removed agent in order", i)
		for _, key := range b2WorkCounters {
			require.EqualValues(t, rows[i][key], auditRows[i][key], "the entry carries the same %s count as the answer", key)
		}
	}
}

// b2PendingPhaseRun applies a bundle whose agent 2 cannot get its pending
// record: the pending name was taken when the journal first became durable, so
// the store's own create refuses it (no fault seam involved). B2A-15 writes the
// journal before the first pending create, so plant also runs then, with the
// ordered IDs from the journal.
func b2PendingPhaseRun(t *testing.T, count int, plant func(t *testing.T, api *restAPI, ids []string)) *b2UndoRun {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	r := &b2UndoRun{api: api}
	packageT5.Reload = func() (bool, error) { r.reloads++; return true, nil }
	r.ws = createWorkspaceViaAPI(t, api, "Destination", "")
	names := make([]string, count)
	for i := range names {
		names[i] = fmt.Sprintf("Agent %d", i+1)
	}
	prev := b2Preview(t, api, names...)
	r.staging = prev.StagingId
	b2OnFirstJournal(t, api, r.staging, func(doc map[string]any) {
		ids := b2JournalIDs(t, doc)
		require.Len(t, ids, count, "the journal lists every agent before the first create (B2A-15)")
		// The pending phase never reaches a publication, so the run's journal
		// capture is this first durable journal: r.ids reads it from here.
		r.journalDocs = append(r.journalDocs, doc)
		b2PlantPending(t, api, ids[1])
		plant(t, api, ids)
	})
	r.got = callPackageApply(t, api, r.staging, b2ApplyBody(t, r.ws))
	return r
}

// B2A-13 and B2A-18: the pending create of agent 2 fails after the journal was
// durable and agent 1 was created — a step failure that undoes the whole
// import: pending 1 discarded, nothing left, the answer 500 import_rolled_back.
func TestPackagesB2PendingPhaseFailureUndoes(t *testing.T) {
	r := b2PendingPhaseRun(t, 3, func(*testing.T, *restAPI, []string) {})
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	require.Equal(t, r.staging, packageDetail(er, "staging_id"), "B2A-19: details.staging_id")
	require.Zero(t, r.reloads, "no reload ran: nothing was published")
	for _, id := range r.ids(t) {
		b2RequireAgentGone(t, r.api, r.ws, id)
	}
	b2SettledStaging(t, r.api.homePath, r.staging)
}

// B2A-18: a changed agent is removed anyway, through the same cascade as any
// published agent (no why, no light path). Change precedes use.
func TestPackagesB2ChangedAgentIsRemovedAnyway(t *testing.T) {
	cases := []struct {
		name string
		edit func(t *testing.T, api *restAPI, id string)
		chat bool
	}{
		{"prompt_edit", b2EditPrompt, false},
		{"settings_only", b2EditSettings, false},
		{"prompt_and_session", b2EditPrompt, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var chat string
			r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2, hook: func(t *testing.T, r *b2UndoRun, published []string) {
				require.Equal(t, []string{r.calls[0]}, published, "the pause is after agent 1's publication")
				tc.edit(t, r.api, published[0])
				if tc.chat {
					chat = b2UseChat(t, r.api, published[0], false)
				}
			}})
			requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
			ids := r.ids(t)
			row := b2RemovedWork(t, r, ids[0])
			require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), ids[0]+".json"))
			require.NoFileExists(t, filepath.Join(r.api.homePath, "agents", ids[0], "SOUL.md"))
			b2RequireOnNoTeam(t, r.api.homePath, ids[0])
			if tc.chat {
				require.NoDirExists(t, chat, "the session naming only agent 1 is deleted with it")
				require.EqualValues(t, 1, b2WorkCount(t, row, "sessions_deleted"))
			} else {
				require.EqualValues(t, 0, b2WorkCount(t, row, "sessions_deleted"))
			}
		})
	}
}

// B2A-18: agent 1 is deleted by a person after its publication. It counts as
// removed: the undo completes, the answer names it with the cascade's counts,
// and nothing of agent 1 remains in the stores.
func TestPackagesB2AgentDeletedBeforeUndo(t *testing.T) {
	r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2, hook: func(t *testing.T, r *b2UndoRun, published []string) {
		b2OrdinaryDelete(t, r.api, r.ws, published[0])
	}})
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	require.Equal(t, r.staging, packageDetail(er, "staging_id"), "B2A-19: details.staging_id")
	ids := r.ids(t)
	row := b2RemovedWork(t, r, ids[0])
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), ids[0]+".json"),
		"the person's delete removed the record and the undo keeps it removed")
	b2RequireAgentGone(t, r.api, r.ws, ids[0])
	require.EqualValues(t, 0, b2WorkCount(t, row, "sessions_deleted"), "no session of the deleted agent was left to remove")
}

// B2A-18: the workspace is deleted after agent 1 is published and then agent
// 2's join fails. The undo removes agent 1 and treats its missing team entry as
// a done team step: the whole import still ends undone.
func TestPackagesB2WorkspaceDeletedDuringPublish(t *testing.T) {
	r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2, hook: func(t *testing.T, r *b2UndoRun, _ []string) {
		home := r.api.homePath
		require.NoError(t, os.Remove(filepath.Join(home, "workspaces", r.ws+".json")))
		require.NoError(t, os.RemoveAll(filepath.Join(home, "workspaces", r.ws)))
		path, err := workspace.DelegationStorePath(home, r.ws)
		require.NoError(t, err)
		if rmErr := os.Remove(path); rmErr != nil {
			require.True(t, errors.Is(rmErr, os.ErrNotExist), "fixture: remove the delegation record: %v", rmErr)
		}
	}})
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	require.Equal(t, r.staging, packageDetail(er, "staging_id"), "B2A-19: details.staging_id")
	for _, id := range r.ids(t) {
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".json"))
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".pending"))
		require.NoDirExists(t, filepath.Join(r.api.homePath, "agents", id))
	}
}

// B2A-18 and B2A-16: the undo is idempotent. The fixture is the disk and the
// journal a stop during an undo leaves: agent 2 already withdrawn, agent 1 with
// only its emptied folder left, journal rollback_incomplete (B2A-16 keeps it
// for the next start). The first boot finishes the undo; running the undo again
// (a second boot over the settled home) writes to no store, removes nothing
// further and writes no second recovery audit entry.
func TestPackagesB2UndoIsIdempotent(t *testing.T) {
	f := b2RecoverySeed(t, 2, 2, 2)
	audit := b2RecordAudit(t)
	b2Erase(t, f, 1, "")
	b2Erase(t, f, 0, "folder")
	delete(f.items[0], "published")
	folder := filepath.Join(f.api.homePath, "agents", f.itemID(0))
	require.DirExists(t, folder, "fixture: only agent 1's emptied folder remains")
	f.setJournalState(t, omnpkg.JournalRollbackIncomplete)

	f.boot(t)
	b2SettledStaging(t, f.api.homePath, f.staging)
	require.NoDirExists(t, folder, "the emptied folder goes with the finished undo")
	for i := range f.items {
		b2RequireGone(t, f, i)
	}
	b2WantRecoveryAudit(t, *audit, f.staging, "rolled_back")

	before := b2WriteImage(t, f.api.homePath)
	f.boot(t)
	require.Equal(t, before, b2WriteImage(t, f.api.homePath),
		"B2A-18: running the undo again changes nothing")
	b2WantRecoveryAudit(t, *audit, f.staging, "rolled_back")
}
