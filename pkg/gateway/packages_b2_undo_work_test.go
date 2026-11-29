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

// B2-S-064 (r7, Q1 B): every use source makes agent 1 removed with its work,
// why used, and exactly the removals the spec lists for that source.
func TestPackagesB2UsedAgentRemovedWithWork(t *testing.T) {
	t.Run("session_and_uploads_D3_row_6", func(t *testing.T) {
		var dir, upload string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			dir = b2UseChat(t, r.api, id, false)
			upload = filepath.Join(r.api.homePath, "uploads", filepath.Base(dir), "b2.txt")
			b2ForeignFile(t, upload, "an upload")
		})
		_, row := b2RequireRemovedWithWork(t, r, audit, "used")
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
		_, row := b2RequireRemovedWithWork(t, r, audit, "used")
		require.Equal(t, before, b2TreeImage(t, dir), "the shared session is byte-identical")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"sessions_kept_shared": 1}))
	})
	t.Run("edge_from_another_agent_in_W_D3_row_7", func(t *testing.T) {
		// The import's own self-row is dropped first (a person deleted it), so
		// the one line the removal counts is the foreign edge: whether the
		// import's own self-row is counted in delegation_lines_removed is not
		// stated by the spec (disputes D9).
		//
		// CHECK F2: the pause is inside agent 2's publication, so agent 2 has
		// already joined and W also holds agent 2's own self-row (b2PauseGraph
		// asserts that graph before any edit). Agent 2 is never published: its
		// own join compensation removes its team entry and its self-row, so
		// the record ends as the rows that name neither import agent, plus the
		// unrelated row: nothing else, and byte-identical.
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
		_, row := b2RequireRemovedWithWork(t, r, audit, "used")
		require.Equal(t, want, b2DelegationRows(t, r.api.homePath, r.ws),
			"every element that names neither imported agent is byte-identical, and no element names agent 1 or agent 2")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"delegation_lines_removed": 1}))
	})
	t.Run("task_assigned_D3_row_12", func(t *testing.T) {
		var path string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			path = b2UseTask(t, r.api, r.ws, id, false)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit, "used")
		doc := b2JSON(t, fileBytes(t, path))
		require.Empty(t, doc["agent_id"], "the task stays, with no assignee")
		require.Equal(t, "B2 task", doc["title"])
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"tasks_unassigned": 1}))
	})
	t.Run("task_created_by_the_agent_D3_row_13", func(t *testing.T) {
		var path string
		var before []byte
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			path = b2UseTask(t, r.api, r.ws, id, true)
			before = fileBytes(t, path)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit, "used")
		require.Equal(t, string(before), string(fileBytes(t, path)), "a task it only created is unchanged")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"tasks_unassigned": 0}))
	})
	t.Run("member_of_another_workspace_D3_row_14", func(t *testing.T) {
		var v string
		r, audit := b2UsedRun(t, 2, func(t *testing.T, r *b2UndoRun) {
			v = createWorkspaceViaAPI(t, r.api, "Other", "")
		}, func(t *testing.T, r *b2UndoRun, id string) {
			addTeamMember(t, r.api.homePath, v, id)
			require.Contains(t, workspaceTeam(t, r.api.homePath, v), id, "fixture: agent 1 is on V's team")
		})
		id, row := b2RequireRemovedWithWork(t, r, audit, "used")
		require.NotContains(t, workspaceTeam(t, r.api.homePath, v), id, "agent 1 is no longer on V's core_team")
		// The spec does not say how workspaces_updated counts the import's own team
		// entry (disputes D23); V's record was certainly updated, so at least one.
		b2RequireWorkCounts(t, row, b2WorkExpect(nil))
		require.GreaterOrEqual(t, b2WorkCount(t, row, "workspaces_updated"), float64(1), "V's record was updated")
	})
	t.Run("edge_in_another_workspace_D3_row_15", func(t *testing.T) {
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
		_, row := b2RequireRemovedWithWork(t, r, audit, "used")
		require.Equal(t, want, b2DelegationRows(t, r.api.homePath, v), "every other element is byte-identical")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"delegation_lines_removed": 1}))
	})
	t.Run("carry_forward_summary_D3_row_16", func(t *testing.T) {
		var v, own, sibling string
		r, audit := b2UsedRun(t, 2, func(t *testing.T, r *b2UndoRun) {
			v = createWorkspaceViaAPI(t, r.api, "Other", "")
		}, func(t *testing.T, r *b2UndoRun, id string) {
			own = b2SummaryPath(r.api.homePath, v, id)
			sibling = b2SummaryPath(r.api.homePath, v, "b2-agent-p")
			b2ForeignFile(t, own, "the agent's summary")
			b2ForeignFile(t, sibling, "another agent's summary")
		})
		_, row := b2RequireRemovedWithWork(t, r, audit, "used")
		require.NoFileExists(t, own, "the summary file is deleted")
		require.Equal(t, "another agent's summary", string(fileBytes(t, sibling)), "other agents' summaries stay")
		b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{"summaries_removed": 1}))
	})
	t.Run("extra_file_in_own_folder_D3_row_17", func(t *testing.T) {
		var notes string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			notes = filepath.Join(r.api.homePath, "agents", id, "notes.txt")
			b2ForeignFile(t, notes, "a person's notes")
		})
		id, row := b2RequireRemovedWithWork(t, r, audit, "used")
		require.Equal(t, "a person's notes", string(fileBytes(t, notes)), "notes.txt is byte-identical")
		require.DirExists(t, filepath.Join(r.api.homePath, "agents", id), "the folder is kept")
		require.Equal(t, []string{"files"}, b2LeftInPlace(r.wire(t), id))
		b2RequireWorkCounts(t, row, b2WorkExpect(nil)) // the used source is the file, not a chat, task or summary
	})
	t.Run("positive_control_no_use_takes_the_light_path", func(t *testing.T) {
		r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2})
		requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
		require.Equal(t, []string{"removed", "not_added"}, b2Outcomes(t, r.doc(t)))
		b2RequireNoRemovedWork(t, r.undo(t))
	})
}
