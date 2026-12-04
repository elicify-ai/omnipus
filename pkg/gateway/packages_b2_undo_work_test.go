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

// B2-S-065 (r7, Q1 B): one unreadable item among readable ones makes agent 1
// removed with why not_checked; what could not be read is left byte-identical.
func TestPackagesB2UncheckableAgentRemovedAndReported(t *testing.T) {
	t.Run("session_identity_file_invalid_D3_row_9", func(t *testing.T) {
		var broken, body string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			b2UseChat(t, r.api, "b2-other-agent", false) // a readable session naming another agent
			store := r.api.agentLoop.GetSessionStore()
			require.NotNil(t, store)
			broken = filepath.Join(store.BaseDir(), "b2-broken-session", "meta.json")
			body = b2PlantBroken(t, broken)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit, "not_checked")
		require.Equal(t, body, string(fileBytes(t, broken)), "the unreadable identity file is left as it was")
		b2RequireWorkCounts(t, row, b2WorkExpect(nil)) // the readable session names another agent: nothing of agent 1's was found
	})
	t.Run("task_file_invalid_D3_row_18", func(t *testing.T) {
		var broken, body string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			b2UseTask(t, r.api, r.ws, "b2-other-agent", false) // a readable task of another agent
			broken = filepath.Join(r.api.homePath, "tasks", "b2-broken.json")
			body = b2PlantBroken(t, broken)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit, "not_checked")
		require.Equal(t, body, string(fileBytes(t, broken)), "the unreadable task file is left as it was")
		b2RequireWorkCounts(t, row, b2WorkExpect(nil)) // the readable task belongs to another agent: nothing of agent 1's was found
	})
	t.Run("workspace_record_invalid_D3_row_19", func(t *testing.T) {
		var broken, body string
		r, audit := b2UsedRun(t, 2, nil, func(t *testing.T, r *b2UndoRun, id string) {
			broken = filepath.Join(r.api.homePath, "workspaces", "b2-broken.json")
			body = b2PlantBroken(t, broken)
		})
		_, row := b2RequireRemovedWithWork(t, r, audit, "not_checked")
		require.Equal(t, body, string(fileBytes(t, broken)), "the unreadable workspace record is left as it was")
		b2RequireWorkCounts(t, row, b2WorkExpect(nil))
	})
	t.Run("other_workspace_delegation_store_invalid_D3_row_20", func(t *testing.T) {
		var v, path string
		r, audit := b2UsedRun(t, 2, func(t *testing.T, r *b2UndoRun) {
			v = createWorkspaceViaAPI(t, r.api, "Other", "")
		}, func(t *testing.T, r *b2UndoRun, id string) {
			path = b2DelegationRecord(t, r.api.homePath, v, "malformed")
		})
		id, row := b2RequireRemovedWithWork(t, r, audit, "not_checked")
		require.Equal(t, "{", string(fileBytes(t, path)), "V's delegation file is byte-identical")
		require.Contains(t, b2LeftInPlace(r.wire(t), id), "delegation_not_edited")
		b2RequireWorkCounts(t, row, b2WorkExpect(nil))
	})
}

// B2-S-065 row 21 (D3 row 21): an unlistable carry-forward folder stops the
// removal before the record; Finish clean-up retries it.
func TestPackagesB2UnlistableCarryForwardStopsBeforeRecord(t *testing.T) {
	var v, obstacle string
	r, _ := b2UsedRun(t, 2, func(t *testing.T, r *b2UndoRun) {
		v = createWorkspaceViaAPI(t, r.api, "Other", "")
	}, func(t *testing.T, r *b2UndoRun, id string) {
		// A regular file where V's carry-forward folder belongs cannot be listed.
		obstacle = filepath.Join(r.api.homePath, "workspaces", v, ".omnipus", "carry-forward")
		b2ForeignFile(t, obstacle, "a file where the summary folder should be")
	})
	er := requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rollback_incomplete")
	require.Equal(t, b2ApplyID, packageDetail(er, "import_id"))
	id := r.ids(t)[0]
	doc := r.doc(t)
	require.Equal(t, "needs_attention", doc["state"])
	require.Equal(t, []string{"still_present", "not_added"}, b2Outcomes(t, doc))
	require.Equal(t, []string{"agent"}, b2Remaining(r.wire(t), id), "the removal stopped before the record")
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".json"), "the record is still there")

	require.NoError(t, os.Remove(obstacle))
	got := b2FinishCleanup(t, r.api, b2ApplyID)
	require.Equal(t, http.StatusOK, got.Code, "Finish clean-up; body=%s", got.Body)
	after := r.doc(t)
	require.Equal(t, "undone", after["state"])
	require.Equal(t, []string{"removed", "not_added"}, b2Outcomes(t, after))
	b2RequireAgentGone(t, r.api, r.ws, id)
}

// B2-S-140 (r7, Q1 B): the work removal reuses the normal delete's steps and
// keeps its safety rules. The reason of the removal is accepted as changed or
// used: the fixture edits AGENT.md, an owned file, and the spec states used in
// this row while its precedence rule says an owned file that differs is
// changed (disputes D10).
func TestPackagesB2WorkRemovalKeepsTheSafetyRules(t *testing.T) {
	var v, ownChat, upload, sharedChat, taskPath, summary, notes, agentMD, vDelegation, vBefore string
	var sharedBefore map[string]string
	var wKeep []string
	r, audit := b2UsedRun(t, 3, func(t *testing.T, r *b2UndoRun) {
		v = createWorkspaceViaAPI(t, r.api, "Other", "")
	}, func(t *testing.T, r *b2UndoRun, id string) {
		home := r.api.homePath
		// CHECK F2: the pause is inside agent 2's publication, so W also holds
		// agent 2's own self-row (asserted first, before any edit). Agent 2 is
		// never published: its join compensation removes its team entry and its
		// self-row, so W ends as the rows naming neither agent, plus the
		// unrelated row.
		agent2, before := b2PauseGraph(t, r, id)
		ownChat = b2UseChat(t, r.api, id, false)
		upload = filepath.Join(home, "uploads", filepath.Base(ownChat), "b2.txt")
		b2ForeignFile(t, upload, "an upload")
		sharedChat = b2UseChat(t, r.api, id, true) // asserts, through the live store, that two agents are named
		sharedBefore = b2TreeImage(t, sharedChat)
		taskPath = b2UseTask(t, r.api, r.ws, id, false)
		addTeamMember(t, home, v, id)
		b2AddEdge(t, home, r.ws, b2Edge(id, "b2-agent-y"))
		b2AddEdge(t, home, r.ws, b2Edge("b2-agent-p", "b2-agent-q"))
		rows := b2DelegationRows(t, home, r.ws)
		require.Len(t, b2RowsNaming(rows, id), 2, "fixture: two lines name agent 1 in W: its own self-row and the edge agent 1 -> Y")
		require.Len(t, b2RowsNaming(rows, agent2), 1, "fixture: agent 2's own self-row is still in W at the pause")
		unrelated := b2RowsNaming(rows, "b2-agent-p")
		require.Len(t, unrelated, 1, "fixture: one unrelated element in W")
		wKeep = append(b2RowsWithout(b2RowsWithout(before, id), agent2), unrelated...)
		path, err := workspace.DelegationStorePath(home, v)
		require.NoError(t, err)
		vDelegation = path
		vBefore = fmt.Sprintf(`{"workspace_id":%q,"delegation":[{"from_agent":"b2-agent-x","to_agent":%q,"modes":["direct"],"depth":2},`+
			`{"from_agent":"b2-agent-x","to_agent":"b2-agent-z","modes":["direct"],"depth":5,"future_permission":"preserve"}]}`, v, id)
		b2ForeignFile(t, vDelegation, vBefore)
		summary = b2SummaryPath(home, v, id)
		b2ForeignFile(t, summary, "the agent's summary")
		notes = filepath.Join(home, "agents", id, "notes.txt")
		b2ForeignFile(t, notes, "a person's notes")
		agentMD = filepath.Join(home, "agents", id, "AGENT.md")
		require.NoError(t, os.WriteFile(agentMD, []byte("an edited AGENT.md"), 0o600))
	})
	home := r.api.homePath
	id, row := b2RequireRemovedWithWork(t, r, audit, "used", "changed")
	require.NoDirExists(t, ownChat, "its own chat is deleted")
	require.NoFileExists(t, upload, "with its uploads")
	require.Equal(t, sharedBefore, b2TreeImage(t, sharedChat), "the shared chat is byte-identical")
	task := b2JSON(t, fileBytes(t, taskPath))
	require.Empty(t, task["agent_id"], "the task exists, unassigned")
	require.Equal(t, "B2 task", task["title"])
	require.Equal(t, wKeep, b2DelegationRows(t, home, r.ws),
		"in W the edge naming agent 1 is removed and every other element is byte-identical; nothing names agent 2, which was never published")
	require.Equal(t, vBefore, string(fileBytes(t, vDelegation)), "V's delegation record (incomplete) is byte-identical")
	require.NoFileExists(t, summary, "the summary in V is deleted")
	require.Equal(t, "a person's notes", string(fileBytes(t, notes)))
	require.Equal(t, "an edited AGENT.md", string(fileBytes(t, agentMD)), "the edited AGENT.md is byte-identical")
	require.DirExists(t, filepath.Join(home, "agents", id), "the folder is kept")
	left := b2LeftInPlace(r.wire(t), id)
	require.Contains(t, left, "files")
	require.Contains(t, left, "delegation_not_edited", "X -> agent 1 stays in V and is reported")
	b2RequireWorkCounts(t, row, b2WorkExpect(map[string]int{
		"sessions_deleted": 1, "sessions_kept_shared": 1, "tasks_unassigned": 1, "summaries_removed": 1}))
	// W: the edge agent 1 -> Y is certainly counted; whether the import's own self-row is
	// counted too is not stated (disputes D9), so one or two. V is not edited, so its line
	// X -> agent 1 is not counted: three or more would be a miscount.
	lines := b2WorkCount(t, row, "delegation_lines_removed")
	require.GreaterOrEqual(t, lines, float64(1), "the edge agent 1 -> Y in W is counted")
	require.LessOrEqual(t, lines, float64(2), "only W's two lines naming agent 1 can be counted; V's record was not edited")
}

// B2-S-140 (the seam log).
func TestPackagesB2WorkRemovalOrderAndReuse(t *testing.T) {
	t.Fatal("BLOCKED: no seam records the steps of RemoveImportedAgentWithWork, and the function is not implemented — required by B2-S-140 / DB2-35; to assert once present: the log reads sessions, tasks, workspaces, summaries, DeleteState in that order (row 140's order, which is also RunAgentDeleteCascade's), and records no call of cascadeCleanAgentWorkspaceReferences, leaveWorkspaceLocked or LoadDelegation (disputes D10: DB2-35's prose lists carry-forward before the strict step)")
}

// B2-S-140 (variant: the task step fails).
func TestPackagesB2WorkRemovalTaskStepFailure(t *testing.T) {
	t.Fatal("BLOCKED: no fault seam makes the task step of the work removal fail (the existing seams cover no task store, and a chmod-based fault does not hold for a root test runner) — required by B2-S-140 variant; to assert once present: no DeleteState call, agent 1 still_present agent, 500 import_rollback_incomplete, Finish clean-up then completes it (undone, agent 1 removed)")
}
