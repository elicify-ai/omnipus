package agent

// parity_s043_task_failed_test.go: S-043.4 scheduled-task half, box off.
//
// New expectation (#2305 point 8, spec-rows-change-6): with the Ask me before
// steps that need approval box off and Auto off globally, a scheduled task
// run runs as under Auto: all four browser calls on ask run without a card;
// the script claims the goal (behavior criterion on browser_evaluate, no
// model judge), and the task ends Done. Old test name:
// TestParity_S043_4_ScheduledTaskEndsFailed. The old Failed expectation is
// gone: the old script never claimed the goal, so Failed would prove nothing
// about the four calls running.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// TestParity_S043_4_BoxOff_ScheduledTaskEndsDone: the scheduled run with the
// box off runs all four browser calls once each without asking anybody, and
// with the goal claimed met ends Done.
func TestParity_S043_4_BoxOff_ScheduledTaskEndsDone(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls(parityS043Calls("s043-4f")).
		WithToolCalls([]providers.ToolCall{autoToolCall("s043-4f-claim", "goal_claim",
			`{"status":"met","evidence":"all four browser calls ran"}`)}).
		WithText("done")
	al := newAutoTestLoop(t, provider, false, parityS043BrowserOn)
	legacy6AllowGoalClaim(t, al)
	stubs := installAutoStubs(t, al, "mia", parityS043FourNames)
	parityS043SetStubSchemas(stubs)
	legacy6SetS043Policies(t, al)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)

	one := 1
	criteria := []task.AcceptanceCriterion{behaviorCriterion("the page was evaluated", "browser_evaluate")}
	tk := &task.Task{
		ID: "s043-4f-task", Title: "unattended browser calls", Prompt: "run the scheduled job",
		Description: "S-043.4: a scheduled task with the box off whose browser calls run without a card.",
		AgentID:     "mia", Action: task.ActionLLM, Priority: 3,
		WorkspaceID: testHarnessWorkspaceMembershipID, Status: task.StatusNext,
		MaxAttempts: &one, Criteria: criteria,
	}
	legacy6CreateTaskWithGoal(t, al, tk, criteria)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	final := waitForUnattendedRunEnd(t, al, tk.ID)

	require.Equal(t, task.StatusDone, final.Status,
		"S-043.4 box off: the scheduled task ends Done once the script claims the goal; status %q, result %q",
		final.Status, final.Result)
	require.Empty(t, approver.requests(), "S-043.4 box off: nobody is asked")
	for _, name := range parityS043FourNames {
		require.Equal(t, int32(1), stubs[name].calls.Load(),
			"%s runs exactly once with the box off (S-043.4 box off)", name)
	}
	for _, id := range []string{"s043-4f-upload", "s043-4f-evaluate", "s043-4f-login", "s043-4f-steps"} {
		text := toolResultText(t, provider, id)
		require.NotContains(t, text, legacy6HeadlessRefusalSentence,
			"%s: the old headless refusal sentence must not reach the model; got: %s", id, text)
		require.NotContains(t, text, "nobody can answer an approval in this run",
			"%s: the old nobody-can-answer sentence must not reach the model; got: %s", id, text)
	}
}
