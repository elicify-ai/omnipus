package tools

// Oracle (never the implementation): every task tool SUCCESS result carries the
// workspace_id of the workspace the task actually belongs to.
//   - Chief Architect decision 2026-12-04 (decisions/2026-12-04-ca-chat-task-links-owner.md,
//     02:00Z ruling): "The card links to the workspace the task tool result carries
//     (the server knows where it created the task)" — so the result must always say
//     which workspace that is, including when the agent's call names none.
//   - Team B finding Rulings (chat-task-links/finding.md, 02:0xZ): "add workspace_id
//     to the hand-built success results".
//   - session-core-spec.md C-TASK-TOOLS: an absent workspace_id argument means the
//     caller's OWN current workspace — the chat's own workspace for a chat turn — so
//     the own-workspace create lands there and its result must say so.
//
// Every case runs the real tool against a real store; the only injections are the
// harness's existing process edges (StartTaskNow dispatcher, delegation checker).
// Seeded tasks deliberately live in a workspace DIFFERENT from the turn's bound
// workspace, so an implementation that stamps the turn's workspace instead of the
// task's own fails. Written RED on release f5fa94e1d: none of the four success
// results carries workspace_id today (create own-workspace `{"task_id","status"}`,
// update `{"task_id","status","updated_fields",…}`, run `{"task_id","status",
// "session_id",…}`, delete `{"deleted":id}`).

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// successPayload asserts a SUCCESS result and returns its JSON as a map, so a
// MISSING workspace_id key stays distinguishable from an empty one.
func successPayload(t *testing.T, res *ToolResult, tool string) map[string]any {
	t.Helper()
	require.False(t, res.IsError, "%s returned an error, not a success result: %s", tool, res.ForLLM)
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &payload),
		"%s success result is not a JSON object: %s", tool, res.ForLLM)
	return payload
}

// resultWorkspaceID asserts the ruled field exists as a string and returns it.
// The require.Contains failure is the RED proof line: it names the missing
// behaviour, not a type or compile error.
func resultWorkspaceID(t *testing.T, payload map[string]any, tool string, res *ToolResult) string {
	t.Helper()
	require.Contains(t, payload, "workspace_id",
		"every %s success result must carry the workspace_id of the workspace the task actually belongs to (CA ruling 2026-12-04, finding.md Rulings); result was: %s",
		tool, res.ForLLM)
	ws, ok := payload["workspace_id"].(string)
	require.True(t, ok, "%s result workspace_id must be a JSON string, got %T: %s",
		tool, payload["workspace_id"], res.ForLLM)
	return ws
}

// resultWsCreateArgs is create_task's minimal required argument set (title,
// prompt, agent_id, criteria, dod) with NO workspace_id — the common chat call.
func resultWsCreateArgs() map[string]any {
	return map[string]any{
		"title":    "result workspace task",
		"prompt":   "do it",
		"agent_id": "worker",
		"criteria": validCriteriaArg(),
		"dod":      validDoDArg(),
	}
}

// seedResultWsTask seeds a standalone task in ws-2 (NOT the turn's workspace).
func seedResultWsTask(t *testing.T, store *task.Store, status task.Status) *task.Task {
	t.Helper()
	tk := &task.Task{
		Title: "result workspace task", Prompt: "do it", Action: task.ActionLLM,
		AgentID: "worker", WorkspaceID: "ws-2", Status: status,
	}
	require.NoError(t, store.Create(tk), "seed task")
	return tk
}

func TestCreateTaskResult_CarriesTaskWorkspaceID(t *testing.T) {
	t.Parallel()

	t.Run("own workspace: the result names the chat's workspace when the call names none", func(t *testing.T) {
		t.Parallel()
		_, store := newPlanAndTaskStores(t)
		tool := NewTaskCreateTool(store)
		tool.SetDelegationDenyChecker(func(context.Context, string) *DelegationDenial { return nil })

		// The turn is bound to the chat's own workspace (the loop binds it with
		// WithWorkspaceID); the call leaves workspace_id out, so C-TASK-TOOLS
		// puts the task there — and the result must say so.
		ctx := WithWorkspaceID(WithAgentID(context.Background(), "jim"), "ws-chat")
		res := tool.Execute(ctx, resultWsCreateArgs())
		payload := successPayload(t, res, "create_task")
		got := resultWorkspaceID(t, payload, "create_task", res)
		assert.Equal(t, "ws-chat", got,
			"create_task with no workspace_id must report the chat's own workspace (ws-chat) in its result")

		// The reported workspace is where the task ACTUALLY went, not a label.
		id, _ := payload["task_id"].(string)
		require.NotEmpty(t, id, "create_task result must still carry task_id")
		stored, err := store.Get(id)
		require.NoError(t, err, "the created task must be readable back")
		assert.Equal(t, "ws-chat", stored.WorkspaceID,
			"C-TASK-TOOLS: a create with no workspace_id lands in the caller's own workspace")
		assert.Equal(t, stored.WorkspaceID, got,
			"the result's workspace_id must be the workspace the task actually belongs to")
	})

	t.Run("explicit workspace: the result names the workspace the call named (pinned — already true, must stay)", func(t *testing.T) {
		t.Parallel()
		_, store := newPlanAndTaskStores(t)
		tool := NewTaskCreateTool(store)
		tool.SetDelegationDenyChecker(func(context.Context, string) *DelegationDenial { return nil })

		args := resultWsCreateArgs()
		args["workspace_id"] = "ws-x"
		ctx := WithWorkspaceID(WithAgentID(context.Background(), "jim"), "ws-chat")
		res := tool.Execute(ctx, args)
		payload := successPayload(t, res, "create_task")
		got := resultWorkspaceID(t, payload, "create_task", res)
		assert.Equal(t, "ws-x", got,
			"create_task into an explicit workspace must report that workspace in its result")
	})
}

func TestUpdateTaskResult_CarriesTaskWorkspaceID(t *testing.T) {
	t.Parallel()
	store := task.New(t.TempDir())
	tk := seedResultWsTask(t, store, task.StatusNext)
	tool := NewTaskUpdateTool(store)

	// The turn is bound to ws-chat while the task lives in ws-2: the result must
	// name the TASK's workspace, never the turn's. update_task takes an optional
	// workspace_id as a scope assertion only; the call here leaves it out.
	ctx := WithWorkspaceID(WithAgentID(context.Background(), "worker"), "ws-chat")
	res := tool.Execute(ctx, map[string]any{"task_id": tk.ID, "title": "renamed"})
	payload := successPayload(t, res, "update_task")
	got := resultWorkspaceID(t, payload, "update_task", res)
	assert.Equal(t, "ws-2", got,
		"update_task's result must carry the task's own workspace (ws-2), not the turn's (ws-chat)")

	updated, err := store.Get(tk.ID)
	require.NoError(t, err, "the updated task must be readable back")
	assert.Equal(t, updated.WorkspaceID, got,
		"the result's workspace_id must be the workspace the task actually belongs to")
}

func TestRunTaskResult_CarriesTaskWorkspaceID(t *testing.T) {
	t.Parallel()

	t.Run("fresh dispatch", func(t *testing.T) {
		t.Parallel()
		store := task.New(t.TempDir())
		tk := seedResultWsTask(t, store, task.StatusNext)
		tool := NewTaskRunTool(store)
		tool.SetDelegationDenyChecker(func(context.Context, string, string) *DelegationDenial { return nil })
		tool.SetStartTaskNow(func(context.Context, string) (string, error) { return "sess-1", nil })

		// run_task's arguments never carry a workspace. The turn is bound to the
		// task's own workspace — the only shape FR-048 lets run (a task in
		// another workspace is refused before any dispatch), so this IS the
		// success result whose workspace the ruling covers.
		ctx := WithWorkspaceID(context.Background(), "ws-2")
		res := tool.Execute(ctx, map[string]any{"task_id": tk.ID})
		payload := successPayload(t, res, "run_task")
		got := resultWorkspaceID(t, payload, "run_task", res)
		assert.Equal(t, "ws-2", got,
			"run_task's success result must carry the task's own workspace (ws-2)")
	})

	t.Run("already running (the idempotent re-dispatch result)", func(t *testing.T) {
		t.Parallel()
		store := task.New(t.TempDir())
		tk := seedResultWsTask(t, store, task.StatusInProgress)
		tool := NewTaskRunTool(store)
		tool.SetDelegationDenyChecker(func(context.Context, string, string) *DelegationDenial { return nil })
		tool.SetStartTaskNow(func(context.Context, string) (string, error) { return "sess-2", nil })

		// Same FR-048 shape: the turn runs a task of its own workspace.
		ctx := WithWorkspaceID(context.Background(), "ws-2")
		res := tool.Execute(ctx, map[string]any{"task_id": tk.ID})
		payload := successPayload(t, res, "run_task")
		got := resultWorkspaceID(t, payload, "run_task", res)
		assert.Equal(t, "ws-2", got,
			"the already-running run_task result must carry the task's own workspace (ws-2) too")
		assert.Equal(t, "already running", payload["note"],
			"fixture sanity: this must be the already-running re-dispatch result, not a fresh dispatch")
	})
}

func TestDeleteTaskResult_CarriesTaskWorkspaceID(t *testing.T) {
	t.Parallel()
	store := task.New(t.TempDir())
	tk := seedResultWsTask(t, store, task.StatusNext)
	tool := NewTaskDeleteTool(store)

	// delete_task's arguments never carry a workspace and the task is removed by
	// the call, so the result is the only place its workspace is ever named.
	ctx := WithWorkspaceID(WithAgentID(context.Background(), "worker"), "ws-chat")
	res := tool.Execute(ctx, map[string]any{"task_id": tk.ID})
	payload := successPayload(t, res, "delete_task")
	got := resultWorkspaceID(t, payload, "delete_task", res)
	assert.Equal(t, "ws-2", got,
		"delete_task's result must carry the deleted task's own workspace (ws-2), not the turn's (ws-chat)")
	assert.Equal(t, tk.ID, payload["deleted"],
		"fixture sanity: the delete result must still carry the deleted task's id")
}
