package gateway

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// B2A-18 and B2A-21: every published agent is removed through the landed
// cascade, whatever a person did with it meanwhile — changed, used in a chat,
// in a task, in a team or a delegation line — with its work: the chats only it
// took part in, its task assignments, its delegation lines and team entries;
// a chat shared with another agent stays. The undone answer names the removed
// agent with the cascade's counts, and the audit entry carries the same IDs and
// counts. There is no why: the cascade runs the same way for every published
// agent.
func TestPackagesB2UsedAgentRemovedWithWork(t *testing.T) {
	t.Run("session_and_uploads", func(t *testing.T) {
		var dir, upload string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			dir = b2UseChat(t, r.api, id, false)
			// Uploads live at the session home the shared store was opened with:
			// its cascade delete removes Dir(store.BaseDir())/uploads/<session id>
			// (pkg/session/unified.go::uploadsRoot), which in this fixture is the
			// parent of the sessions directory, not api.homePath. The fixture
			// plants and asserts at the same root the live store deletes.
			store := r.api.agentLoop.GetSessionStore()
			require.NotNil(t, store, "fixture: the live shared session store")
			upload = filepath.Join(filepath.Dir(filepath.Clean(store.BaseDir())), "uploads", filepath.Base(dir), "b2.txt")
			b2ForeignFile(t, upload, "an upload")
		})
		_, row := b2RequireRemovedWithWork(t, r, audit)
		require.NoDirExists(t, dir, "the session whose only agent was removed is deleted")
		require.NoFileExists(t, upload, "with its uploads")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"sessions_deleted": 1}))
	})
	t.Run("session_shared_with_another_agent", func(t *testing.T) {
		var dir string
		var before map[string]string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			dir = b2UseChat(t, r.api, id, true)
			before = b2TreeImage(t, dir)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit)
		require.Equal(t, before, b2TreeImage(t, dir), "the shared session is byte-identical")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"sessions_kept_shared": 1}))
	})
	t.Run("edge_from_another_agent_in_W", func(t *testing.T) {
		// The import's own self-row is dropped first (a person deleted it), so
		// the one line the removal counts is the foreign edge: whether the
		// import's own self-row is counted in delegation_lines_removed is not
		// stated by the spec (disputes D9).
		//
		// CHECK F2: the pause is inside agent 2's publication, so agent 2 has
		// already joined and W also holds agent 2's own self-row (b2PauseGraph
		// asserts that graph before any edit). Agent 2 is never published: its
		// own join compensation removes its team entry and its self-row, so
		// the workspace ends as the rows that name neither import agent, plus
		// the unrelated row: nothing else, and byte-identical.
		var want []string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			home := r.api.homePath
			agent2, before := b2PauseGraph(t, r, id)
			b2DropSelfRow(t, home, r.ws, id)
			b2AddEdge(t, home, r.ws, b2Edge("b2-agent-x", id))
			b2AddEdge(t, home, r.ws, b2Edge("b2-agent-p", "b2-agent-q"))
			rows := b2DelegationRows(t, home, r.ws)
			require.Len(t, b2RowsNaming(rows, id), 1, "fixture: one line names agent 1, the foreign edge")
			require.Len(t, b2RowsNaming(rows, agent2), 1, "fixture: agent 2's own self-row is still in W at the pause")
			unrelated := b2RowsNaming(rows, "b2-agent-p")
			require.Len(t, unrelated, 1, "fixture: one unrelated element")
			want = append(b2RowsWithout(b2RowsWithout(before, id), agent2), unrelated...)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit)
		require.Equal(t, want, b2DelegationRows(t, r.api.homePath, r.ws),
			"every element that names neither imported agent is byte-identical, and no element names agent 1 or agent 2")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"delegation_lines_removed": 1}))
	})
	t.Run("task_assigned", func(t *testing.T) {
		var path string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			path = b2UseTask(t, r.api, r.ws, id, false)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit)
		doc := b2JSON(t, fileBytes(t, path))
		require.Empty(t, doc["agent_id"], "the task stays, with no assignee")
		require.Equal(t, "B2 task", doc["title"])
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"tasks_unassigned": 1}))
	})
	t.Run("task_created_by_the_agent", func(t *testing.T) {
		var path string
		var before []byte
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			path = b2UseTask(t, r.api, r.ws, id, true)
			before = fileBytes(t, path)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit)
		require.Equal(t, string(before), string(fileBytes(t, path)), "a task it only created is unchanged")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"tasks_unassigned": 0}))
	})
	t.Run("member_of_another_workspace", func(t *testing.T) {
		var v string
		r, audit := b2UsedRun(t, 2, func(t *testing.T, r *b2UndoRun) {
			v = createWorkspaceViaAPI(t, r.api, "Other", "")
		}, func(t *testing.T, r *b2UndoRun, id string) {
			addTeamMember(t, r.api.homePath, v, id)
			require.Contains(t, workspaceTeam(t, r.api.homePath, v), id, "fixture: agent 1 is on V's team")
		})
		id, row := b2RequireRemovedWithWork(t, r, audit)
		require.NotContains(t, workspaceTeam(t, r.api.homePath, v), id, "agent 1 is no longer on V's core_team")
		// The spec does not say how workspaces_updated counts the import's own team
		// entry (disputes D23); V's record was certainly updated, so at least one.
		b2RequireWorkCounts(t, row, b2WorkExpect(nil))
		require.GreaterOrEqual(t, b2WorkCount(t, row, "workspaces_updated"), float64(1), "V's record was updated")
	})
	t.Run("edge_in_another_workspace", func(t *testing.T) {
		var v string
		var want []string
		r, audit := b2UsedRun(t, 2, func(t *testing.T, r *b2UndoRun) {
			v = createWorkspaceViaAPI(t, r.api, "Other", "")
		}, func(t *testing.T, r *b2UndoRun, id string) {
			require.NoError(t, workspace.SaveDelegation(r.api.homePath, v, []workspace.DelegationEdge{
				b2Edge("b2-agent-x", id), b2Edge("b2-agent-p", "b2-agent-q")}))
			want = b2RowsWithout(b2DelegationRows(t, r.api.homePath, v), id)
			require.Len(t, want, 1, "fixture: one unrelated element")
		})
		_, row := b2RequireRemovedWithWork(t, r, audit)
		require.Equal(t, want, b2DelegationRows(t, r.api.homePath, v), "every other element is byte-identical")
		// The landed cascade counts the agent's own self-row in the import
		// workspace as well (disputes D9 resolved by the cascade's own counting):
		// the one foreign line in V plus the self-row in W.
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"delegation_lines_removed": 2}))
	})
	t.Run("carry_forward_summary", func(t *testing.T) {
		// The landed cascade deletes the agent's carry-forward summary in every
		// workspace (Step 2b) without counting it (the CA ruling: list only the
		// cascade's own counts), so the disk is the evidence here.
		var v, own, sibling string
		r, audit := b2UsedRun(t, 2, func(t *testing.T, r *b2UndoRun) {
			v = createWorkspaceViaAPI(t, r.api, "Other", "")
		}, func(t *testing.T, r *b2UndoRun, id string) {
			own = b2SummaryPath(r.api.homePath, v, id)
			sibling = b2SummaryPath(r.api.homePath, v, "b2-agent-p")
			b2ForeignFile(t, own, "the agent's summary")
			b2ForeignFile(t, sibling, "another agent's summary")
		})
		_, _ = b2RequireRemovedWithWork(t, r, audit)
		require.NoFileExists(t, own, "the agent's carry-forward summary is deleted")
		require.Equal(t, "another agent's summary", string(fileBytes(t, sibling)), "other agents' summaries stay")
	})
	t.Run("extra_file_in_own_folder", func(t *testing.T) {
		// The cascade removes the record and the agent's SOUL bytes and keeps
		// every unrelated file in the folder, so a person's notes.txt and the
		// folder itself stay (re-pointing table: files a person put in the
		// folder follow the normal delete).
		var notes string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			notes = filepath.Join(r.api.homePath, "agents", id, "notes.txt")
			b2ForeignFile(t, notes, "a person's notes")
		})
		id, row := b2RequireRemovedWithWork(t, r, audit)
		require.Equal(t, "a person's notes", string(fileBytes(t, notes)), "notes.txt is byte-identical")
		require.DirExists(t, filepath.Join(r.api.homePath, "agents", id), "the folder is kept")
		b2RequireWorkCounts(t, row, b2WorkExpect(nil)) // no chat, task or team use was planted
	})
	t.Run("unused_published_agent_also_goes_through_the_cascade", func(t *testing.T) {
		// No light path: an unused published agent is removed by the same
		// cascade and is named with the cascade's zero counts (B2A-18/21).
		r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2})
		requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
		ids := r.ids(t)
		rows := r.removedRows(t)
		require.Len(t, rows, 1, "the answer names the one published agent: %v", rows)
		require.Equal(t, ids[0], rows[0]["new_id"])
		require.NotContains(t, rows[0], "why", "B2A-18: no why")
		b2RequireWorkCounts(t, rows[0], b2WorkExpect(nil))
		b2RequireAgentGone(t, r.api, r.ws, ids[0])
	})
}
