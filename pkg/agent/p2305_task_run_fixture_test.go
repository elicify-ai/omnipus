package agent

// p2305_task_run_fixture_test.go — shared fixture for the #2305 part one
// task-run rows (spec section 9 numbers 2, 5 and 6): a real task record with
// its paired goal, started through the real task executor and judged by the
// real Judge. The model is a script.

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// p2305RunTaskOnce creates one real task on al and runs it through the real
// task executor until it reaches a terminal status. askBeforeApprovalSteps
// true is the task's Auto switch OFF; false is Auto on, the default. The
// loop's approver, when the test set one, is consulted the way a run's chat
// is.
func p2305RunTaskOnce(t *testing.T, al *AgentLoop, taskID string, askBeforeApprovalSteps bool, prompt string) *task.Task {
	t.Helper()
	home := os.Getenv(config.EnvHome)
	require.NotEmpty(t, home, "fixture: the loop's install home is exported")
	_, err := workspace.EnsureWorkDir(home, testHarnessWorkspaceMembershipID)
	require.NoError(t, err, "fixture: the task's workspace has a work folder")
	if al.GetSessionLifecycleStore() == nil {
		installTestSessionLauncher(t, al)
	}
	require.NotNil(t, al.GetSessionLifecycleStore(), "fixture: the loop has a session lifecycle store")
	bindMetSoftTierJudge(t, al)
	// A task can only report itself done through goal_claim; the plain auto
	// test loop has no config file, so give mia that policy in the fixture
	// when the caller left none. Never overwrite a policy the test set.
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "fixture: agent mia is registered")
	policy := inst.LoadToolPolicy()
	if policy == nil {
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{"goal_claim": config.ToolPolicyAllow}})
	} else if _, hasGlobal := policy.GlobalPolicies["goal_claim"]; !hasGlobal {
		if _, hasOwn := policy.Policies["goal_claim"]; !hasOwn {
			policies := map[string]config.ToolPolicy{}
			for name, v := range policy.Policies {
				policies[name] = v
			}
			policies["goal_claim"] = config.ToolPolicyAllow
			next := *policy
			next.Policies = policies
			inst.StoreToolPolicy(&next)
		}
	}
	one := 1
	tk := &task.Task{
		ID: taskID, Title: "p2305 task " + taskID, Prompt: prompt, AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, Action: task.ActionLLM,
		Status: task.StatusNext, Priority: 3, MaxAttempts: &one,
		AskBeforeApprovalSteps: askBeforeApprovalSteps,
		Criteria:               []task.AcceptanceCriterion{proseCriterion("c1", "The fixture turn completed.")},
	}
	legacy6CreateTaskWithGoal(t, al, tk, []task.AcceptanceCriterion{proseCriterion("d1", "The fixture turn completed.")})
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil), "fixture: the scheduled executor starts the task")
	return waitForUnattendedRunEnd(t, al, tk.ID)
}

// p2305TaskResult finds the tool result the model read under call id across
// the recorded requests (a task completion can make another model call after
// the tools ran).
func p2305TaskResult(t *testing.T, p *testutil.ScenarioProvider, id string) string {
	t.Helper()
	for _, req := range p.AllRequests() {
		for _, m := range req {
			if m.Role == "tool" && m.ToolCallID == id {
				return m.Content
			}
		}
	}
	t.Fatalf("no real tool result reached the model for %s", id)
	return ""
}
