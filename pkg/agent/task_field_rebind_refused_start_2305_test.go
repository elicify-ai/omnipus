package agent

// Row C1 for the open point on a task whose chat is bound but whose first
// start was refused before any run opened: the box changed before the next
// start counts for that run in both directions (spec § "The new field on a
// task"). The second start must not fail with "the earlier runs of the task
// could not be read".

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestTaskField_RefusedStartBoxChange_CountsFromNextRun(t *testing.T) {
	for _, asks := range []bool{true, false} {
		name := "box-becomes-on"
		if !asks {
			name = "box-becomes-off"
		}
		t.Run(name, func(t *testing.T) {
			al, _ := newRunTaskPolicyLoop(t, nil)
			scenario := testutil.NewScenario().
				WithToolCalls([]providers.ToolCall{autoToolCall("c1-bash", "bash", `{"command":"ls /data"}`)}).
				WithToolCalls([]providers.ToolCall{autoToolCall("c1-claim", "goal_claim", `{"status":"blocked","evidence":"c1 done"}`)}).
				WithText("blocked: done")
			one := 1
			tk := &task.Task{
				ID: "t-2305-rebind-refused-" + name, AgentID: rtAssignee, WorkspaceID: testWS,
				Title: "rebind after refused start", Prompt: "rebind after refused start",
				Action: task.ActionLLM, Status: task.StatusNext, MaxAttempts: &one,
				Criteria: []task.AcceptanceCriterion{proseCriterion("c1", "rebind after refused start")},
			}
			stored := createTaskWithGoal(t, al, tk, "rebind after refused start")
			store := GetTaskStore(al)
			setBox := func(box bool) {
				_, err := store.Update(stored.ID, task.Patch{AskBeforeApprovalSteps: &box})
				require.NoError(t, err)
			}
			setBox(!asks)

			inst, ok := al.GetRegistry().GetAgent(rtAssignee)
			require.True(t, ok)
			inst.Provider = scenario
			stub := &att2181AskBashStub{}
			al.RegisterTool(stub)
			global := map[string]config.ToolPolicy{}
			for toolName, policy := range config.DefaultConfig().Sandbox.ToolPolicies {
				global[toolName] = config.ToolPolicy(policy)
			}
			global["bash"] = config.ToolPolicyAsk
			inst.StoreToolPolicy(&tools.ToolPolicyCfg{
				GlobalPolicies: global,
				Policies:       map[string]config.ToolPolicy{},
			})
			answers := newTaskApprovalAnswers2305(t)
			al.SetToolApprover(answers)

			wl := &m9cLauncher{inner: NewSteerLauncher(al), dispatchErr: fmt.Errorf("launch: %w", ErrExecutorDraining)}
			al.taskExecutor.SetSessionLauncher(wl)
			// StartTaskNow is the dispatcher: its caller commits In Progress
			// before dispatch and rolls that status back on a transient refusal.
			active, next := task.StatusInProgress, task.StatusNext
			_, err := store.Update(stored.ID, task.Patch{Status: &active})
			require.NoError(t, err)
			_, err = al.taskExecutor.StartTaskNow(context.Background(), stored.ID)
			require.ErrorIs(t, err, ErrExecutorDraining, "the first start is refused before any run opens")
			emptyStarted := ""
			_, err = store.Update(stored.ID, task.Patch{Status: &next, StartedAt: &emptyStarted})
			require.NoError(t, err)
			bound, err := store.Get(stored.ID)
			require.NoError(t, err)
			require.NotEmpty(t, bound.SessionID, "the refused start bound the task chat")
			_, runErr := store.OpenRunForSession(stored.ID, bound.SessionID)
			require.ErrorIs(t, runErr, task.ErrRunNotFound, "no run is open after the refused start")

			setBox(asks)
			wl.dispatchErr = nil
			_, err = store.Update(stored.ID, task.Patch{Status: &active})
			require.NoError(t, err)
			chat, err := al.taskExecutor.StartTaskNow(context.Background(), stored.ID)
			require.NoError(t, err,
				"the second start after the box changed must start the task (the earlier runs of the task could not be read must not refuse it)")
			require.Equal(t, bound.SessionID, chat, "the second start uses the bound chat")

			if asks {
				req := awaitTaskApprovalRequest2305(t, answers)
				require.Equal(t, chat, req.SessionID, "the card belongs to the run chat")
				require.Equal(t, "bash", req.ToolName)
				require.Equal(t, "c1-bash", req.ToolCallID)
				require.Equal(t, rtAssignee, req.AgentID)
				require.Equal(t, "ls /data", req.Args["command"])
				require.False(t, stub.wasCalled2181(), "bash must not run before the person says yes")
				req.answer <- true
				require.Eventually(t, func() bool { return stub.wasCalled2181() },
					10*time.Second, 10*time.Millisecond, "bash runs after the person says yes")
			} else {
				require.Eventually(t, func() bool { return stub.wasCalled2181() },
					10*time.Second, 10*time.Millisecond, "the cleared box runs the ask step unasked")
				select {
				case extra := <-answers.requests:
					t.Fatalf("the cleared box must raise no approval card, got %s (%s)", extra.ToolCallID, extra.ToolName)
				default:
				}
			}

			var final *task.Task
			require.Eventually(t, func() bool {
				cur, getErr := store.Get(stored.ID)
				if getErr != nil {
					return false
				}
				final = cur
				return task.IsTerminal(cur.Status)
			}, 20*time.Second, 10*time.Millisecond, "the blocked claim must end the task")
			require.Equal(t, task.StatusFailed, final.Status)
			joinGoalFixtureRuns(t, al)
		})
	}
}
