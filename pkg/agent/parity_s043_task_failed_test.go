package agent

// parity_s043_task_failed_test.go — S-043.4's missing half.
//
// Spec S-043.4: upload, login and page scripts on "ask", Auto-approve off, a
// scheduled task. Each call is refused with the existing sentence for a run
// nobody can answer; nothing was done; the task ends Failed.
// TestParity_S043_4_UnattendedTaskRun_RefusesTheFourAndAsksNobody checks the
// refusal and that nobody is asked. It does not read the task's status. This
// file does: after the scheduled run, the stored task's status is Failed
// (pkg/task status "failed").

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestParity_S043_4_ScheduledTaskEndsFailed — the scheduled run of S-043.4
// ends with the task Failed. The calls are refused with the existing sentence
// for a run nobody can answer, and nothing is asked of a person.
func TestParity_S043_4_ScheduledTaskEndsFailed(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCall("ToolSearch", `{"names":["browser_upload_file","browser_evaluate","browser_login","browser_steps"]}`).
		WithToolCalls(parityS043Calls("s043-4f")).
		WithText("blocked: the browser calls need an approval nobody can give here")
	al := newAutoTestLoop(t, provider, false, parityS043BrowserOn)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	// The scheduled run is the real task executor, which refuses to start
	// when the assigned agent cannot report (goal_claim denied). This
	// fixture's ceiling is empty, so that tool fail-closes to deny and the
	// task ends before the first turn. Production allows goal_claim. Allow
	// it here, and keep the four browser tools on "ask". One goal try and
	// one attempt: a run that does not claim done ends, it does not retry.
	// Policies are stored after the reload, or the reload would drop them.
	require.NoError(t, al.MutateConfig(func(cfg *config.Config) error {
		cfg.Planning.GoalMaxRounds = 1
		if cfg.Sandbox.ToolPolicies == nil {
			cfg.Sandbox.ToolPolicies = map[string]string{}
		}
		cfg.Sandbox.ToolPolicies["goal_claim"] = "allow"
		return nil
	}))
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	policies := map[string]config.ToolPolicy{"goal_claim": config.ToolPolicyAllow}
	for _, name := range parityS043FourNames {
		policies[name] = config.ToolPolicyAsk
	}
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})

	one := 1
	runner := createTaskWithGoal(t, al, &task.Task{
		Title: "unattended browser calls", Prompt: "run the scheduled job",
		Description: "S-043.4: a scheduled task whose browser calls nobody can approve.",
		AgentID:     "mia", Action: task.ActionLLM, Priority: 3,
		WorkspaceID: testHarnessWorkspaceMembershipID, Status: task.StatusNext,
		MaxAttempts: &one,
		Criteria:    []task.AcceptanceCriterion{proseCriterion("c1", "The scheduled run has finished.")},
	}, "The scheduled run has finished.")

	ctx := tools.WithAutoDenyAsk(context.Background(), true)
	require.NoError(t, al.taskExecutor.ExecuteTask(ctx, runner.ID, nil))
	final := waitForUnattendedRunEnd(t, al, runner.ID)

	require.Equal(t, task.StatusFailed, final.Status,
		"S-043.4: the scheduled task ends Failed; status %q, result %q", final.Status, final.Result)
	require.Empty(t, approver.requests(), "S-043.4: nobody is asked")
	for _, id := range []string{"s043-4f-upload", "s043-4f-evaluate", "s043-4f-login", "s043-4f-steps"} {
		text := toolResultText(t, provider, id)
		require.Contains(t, text,
			"This is a headless scheduled run with no operator available to approve ask-policy tools. "+
				"Do not retry; stop and report the blocker.",
			"%s: the existing sentence for a run nobody can answer; got: %s", id, text)
	}
}
