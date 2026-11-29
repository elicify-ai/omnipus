package gateway

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// B2-S-060: a failure while publishing agent 3 of 5 withdraws agents 1-2,
// discards pendings 3-5 and leaves nothing of any of the five.
func TestPackagesB2PublishFailureUndoesAllFive(t *testing.T) {
	r := b2RunUndo(t, b2UndoOpts{count: 5, failAt: 3})
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	require.Equal(t, b2ApplyID, packageDetail(er, "import_id"), "B2-S-060: details.import_id")
	doc := r.doc(t)
	require.Equal(t, "undone", doc["state"])
	require.Equal(t, []string{"removed", "removed", "not_added", "not_added", "not_added"}, b2Outcomes(t, doc))
	for _, id := range r.ids(t) {
		b2RequireAgentGone(t, r.api, r.ws, id)
	}
	require.Len(t, r.calls, 3, "publication stopped at the failing third agent")
	require.Equal(t, 1, r.reloads, "one reload ran")
	require.Empty(t, r.atReload, "the reload ran after agents 1 and 2 were withdrawn")
	undo := r.undo(t)
	require.Equal(t, "step_failed", undo["reason_code"])
	message, _ := undo["reason_message"].(string)
	require.Contains(t, message, "Agent 3", "the reason names the agent that could not be added")
	require.Contains(t, message, "could not be added")
	b2RequireNoRemovedWork(t, undo)
}

// b2PendingPhaseRun applies a bundle whose agent 2 cannot get its pending
// record: the pending name was taken when the operation record first became
// durable, so the store's own create refuses it (no fault seam involved).
// plant also runs then, with the new IDs of every item.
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
	r.staging = b2Preview(t, api, names...).StagingId
	b2OnFirstRecord(t, api, func(doc map[string]any) {
		ids := make([]string, count)
		for i := range ids {
			ids[i] = b2DocItemID(t, doc, i)
		}
		b2PlantPending(t, api, ids[1])
		plant(t, api, ids)
	})
	r.got = callPackageApply(t, api, r.staging, b2ApplyIDBody(t, r.ws))
	return r
}

// B2-S-061: the pending create of agent 2 fails. Pending 1 is discarded, no
// reload ran, the answer is 500 import_rolled_back.
func TestPackagesB2PendingPhaseFailureUndoes(t *testing.T) {
	r := b2PendingPhaseRun(t, 3, func(*testing.T, *restAPI, []string) {})
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	require.Equal(t, b2ApplyID, packageDetail(er, "import_id"))
	require.Zero(t, r.reloads, "no reload ran: nothing was published")
	for _, id := range r.ids(t) {
		b2RequireAgentGone(t, r.api, r.ws, id)
	}
	doc := r.doc(t)
	require.Equal(t, "undone", doc["state"])
	require.Equal(t, []string{"not_added", "not_added", "not_added"}, b2Outcomes(t, doc))
}

// B2-S-063 (r4, r7; RED for Q1 B): a changed agent is removed anyway, listed
// as removed with its work and why changed. Change precedes use.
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
			ids, doc := r.ids(t), r.doc(t)
			require.Equal(t, "undone", doc["state"])
			require.Equal(t, []string{"removed", "not_added"}, b2Outcomes(t, doc))
			row := b2RemovedWork(t, r.undo(t), ids[0], "changed")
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

// B2-S-067: agent 1 is deleted by a person after its publication. Its outcome
// is deleted_elsewhere, the import ends undone, and the byte-identical AGENT.md
// the import wrote (the ordinary delete keeps it) goes with the then-empty
// folder.
func TestPackagesB2AgentDeletedBeforeUndo(t *testing.T) {
	r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2, hook: func(t *testing.T, r *b2UndoRun, published []string) {
		b2OrdinaryDelete(t, r.api, r.ws, published[0])
	}})
	requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	ids, doc := r.ids(t), r.doc(t)
	require.Equal(t, "undone", doc["state"])
	require.Equal(t, []string{"deleted_elsewhere", "not_added"}, b2Outcomes(t, doc))
	require.NoFileExists(t, filepath.Join(r.api.homePath, "agents", ids[0], "AGENT.md"), "the AGENT.md the import wrote is removed")
	require.NoDirExists(t, filepath.Join(r.api.homePath, "agents", ids[0]), "with the then-empty folder")
	b2RequireAgentGone(t, r.api, r.ws, ids[0])
	require.Empty(t, b2LeftInPlace(r.wire(t), ids[0]), "nothing the import did not write is left")
}

// B2-S-068: the workspace is deleted after agent 1 is published and then agent
// 2's join fails. The undo removes agent 1 and treats its missing team entry
// as done.
func TestPackagesB2WorkspaceDeletedDuringPublish(t *testing.T) {
	r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2, hook: func(t *testing.T, r *b2UndoRun, _ []string) {
		home := r.api.homePath
		require.NoError(t, os.Remove(filepath.Join(home, "workspaces", r.ws+".json")))
		require.NoError(t, os.RemoveAll(filepath.Join(home, "workspaces", r.ws)))
		path, err := workspace.DelegationStorePath(home, r.ws)
		require.NoError(t, err)
		if rmErr := os.Remove(path); rmErr != nil {
			require.True(t, os.IsNotExist(rmErr), "fixture: remove the delegation record: %v", rmErr)
		}
	}})
	requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	ids, doc := r.ids(t), r.doc(t)
	require.Equal(t, "undone", doc["state"], "the missing team entry counts as done")
	require.Equal(t, []string{"removed", "not_added"}, b2Outcomes(t, doc))
	for _, id := range ids {
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".json"))
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".pending"))
		require.NoDirExists(t, filepath.Join(r.api.homePath, "agents", id))
	}
}

// B2-S-069 (r4): the undo is idempotent and keeps proven outcomes. A
// needs_attention record whose agent 2 is already removed and whose agent 1 is
// a never-published item with only its emptied folder left ends undone with
// agent 2 still removed and agent 1 not_added; running it again, on the same
// record bytes over a disk that is already clean, writes to no store, leaves
// undone and changes no outcome. Both settling paths are covered.
func TestPackagesB2UndoIsIdempotent(t *testing.T) {
	for _, via := range []string{"finish_cleanup", "restart"} {
		t.Run(via, func(t *testing.T) {
			f := b2RecoverySeed(t, 2, 2, 2)
			b2Erase(t, f, 1, "")
			b2Erase(t, f, 0, "folder")
			delete(f.items[0], "published")
			folder := filepath.Join(f.api.homePath, "agents", f.itemID(0))
			require.DirExists(t, folder, "fixture: only agent 1's emptied folder remains")
			f.items[0]["outcome"], f.items[1]["outcome"] = "still_present", "removed"
			f.doc["state"] = "needs_attention"
			f.doc["undo"] = map[string]any{"reason_code": "step_failed", "reason_message": "B2 Worker 2 could not be added.",
				"remaining": []any{map[string]any{"new_id": f.itemID(0), "name": f.items[0]["final_name"], "what": "agent_folder"}}}
			f.write(t)

			b2Settle(t, f, via)
			first := f.read(t)
			require.Equal(t, "undone", first["state"])
			require.Equal(t, []string{"not_added", "removed"}, b2Outcomes(t, first), "agent 2 keeps removed; agent 1 never published: not_added")
			require.NoDirExists(t, folder)

			f.write(t) // the same needs_attention bytes again; every artifact is already absent
			before := b2WriteImage(t, f.api.homePath)
			b2Settle(t, f, via)
			second := f.read(t)
			require.Equal(t, "undone", second["state"])
			require.Equal(t, b2Outcomes(t, first), b2Outcomes(t, second), "no outcome changes on a repeat")
			require.Equal(t, before, b2WriteImage(t, f.api.homePath), "the repeat writes to no store")
		})
	}
}
