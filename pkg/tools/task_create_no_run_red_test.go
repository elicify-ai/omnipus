package tools

// task_create_no_run_red_test.go — P3 (#2084, folded in by the founder; the
// Mac finding is coordination/task-links-2084/mac-p3-p5/README.md "P3").
//
// Seen on the Mac: one "create a task, no schedule" request ended with the
// task running by itself (Board: In Progress, "Delegated to Mia") and three
// tasks of the same title.
//
// Oracles (docs/tasks.md, never the implementation):
//   - :113 — trigger {"type":"manual","config":{}}: "No schedule. The task
//     runs when someone starts it".
//   - :141 — "Agent-created tasks in the agent's own workspace begin in Next
//     — unless the create carries a schedule (a trigger other than manual)".
//   - :143 — In Progress: "You start it, or a plan reaches it".
//
// The store/tool path honours that contract at this head (the first test pins
// it and is expected GREEN — the Mac's auto-run was not a store dispatch).
// The provable defect is the tool's own MODEL-FACING trigger description,
// which tells the model the opposite of the documented contract and steers
// the post-create run the Mac saw: the second test fails on it.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// TestCreateTask_UnscheduledCreate_LandsInNextAndStartsNoRun pins the
// documented create contract: an unscheduled create_task in the agent's own
// workspace lands in Next and starts no run (no run session, one task).
// Expected GREEN at this head — it pins the store behaviour while the fix
// targets the model-facing guidance below.
func TestCreateTask_UnscheduledCreate_LandsInNextAndStartsNoRun(t *testing.T) {
	f := newT8CreateFixture(t)
	args := map[string]any{
		"title":    "TL-01 one-off",
		"prompt":   "do it once",
		"agent_id": "worker",
		"criteria": validCriteriaArg(),
		"dod":      validDoDArg(),
	}
	res := f.tool.Execute(WithWorkspaceID(WithAgentID(context.Background(), "jim"), "ws-1"), args)
	require.False(t, res.IsError, "create_task refused: %s", res.ForLLM)
	var out struct {
		TaskID string `json:"task_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &out))
	got, err := f.store.Get(out.TaskID)
	require.NoError(t, err)
	assert.Equal(t, task.StatusNext, got.Status,
		"an unscheduled own-workspace create lands in Next (docs/tasks.md:141)")
	assert.Empty(t, got.SessionID,
		"no run session at create — the task runs when someone starts it (docs/tasks.md:113)")
	all, err := f.store.List(task.Filter{})
	require.NoError(t, err)
	assert.Len(t, all, 1, "one create call makes one task")
}

// TestCreateTask_TriggerParamDescription_MatchesTheDocumentedContract is the
// RED test: the tool's model-facing `trigger` parameter description must not
// instruct an immediate run — docs/tasks.md:113 defines a manual/omitted
// trigger as "No schedule. The task runs when someone starts it", and :141
// lands such a create in Next. The description shipped today says the
// opposite ("omit or manual to run it now"), which is the steering behind the
// Mac's self-started run.
func TestCreateTask_TriggerParamDescription_MatchesTheDocumentedContract(t *testing.T) {
	props, ok := (&TaskCreateTool{}).Parameters()["properties"].(map[string]any)
	require.True(t, ok)
	trigger, ok := props["trigger"].(map[string]any)
	require.True(t, ok, "create_task advertises a trigger parameter")
	desc, ok := trigger["description"].(string)
	require.True(t, ok, "the trigger parameter carries a description")
	assert.NotContains(t, desc, "run it now",
		"the trigger guidance contradicts docs/tasks.md:113/141 (manual is NO schedule; the task runs when someone starts it) — "+
			"a model following it starts a run the request never asked for (P3)")
}
