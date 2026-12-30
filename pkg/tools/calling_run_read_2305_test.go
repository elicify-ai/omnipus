package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// Order 57 / repair handoff point 2: unreadable ancestry is not absent ancestry.
const callingRunReadRefusal2305 = "could not tell whether the calling run asks before steps that need approval, so no task was created"

func TestCreateTask2305_CallingRunReadErrorCreatesNothing(t *testing.T) {
	f := newT8CreateFixture(t)
	readFailure := errors.New("test ancestry reader unavailable")
	calls := 0
	f.tool.SetCallingTaskRunFn(func(ctx context.Context) (string, error) {
		calls++
		require.Empty(t, ToolRunningTaskID(ctx), "the ancestry lookup must decide without a direct task ID")
		return "", readFailure
	})
	asks := map[string]any{"ask_before_approval_steps": false}
	result := f.create(asks)
	require.Equal(t, 1, calls, "the fixture must reach the failing ancestry reader")
	require.True(t, result.IsError)
	require.Equal(t, "create_task failed: "+callingRunReadRefusal2305, result.ForLLM)
	all, err := task.New(f.store.Dir()).List(task.Filter{})
	require.NoError(t, err)
	require.Empty(t, all, "the refused create must not persist a task")

	f.tool.SetCallingTaskRunFn(func(context.Context) (string, error) { return "", nil })
	created := f.created(f.create(asks))
	require.False(t, created.AskBeforeApprovalSteps, "absence without error is not a refusal")
	require.Equal(t, 1, f.count(), "only the control request creates a task")
}

func TestPlanCorrect2305_CallingRunReadErrorCommitsNothing(t *testing.T) {
	f := newParkedPlan(t)
	f.addMember(t, "m-done", task.StatusDone, []task.AcceptanceCriterion{proseCriterion("parses ints")})
	spy := &correctionSpy{}
	tool := f.tool(spy)
	readFailure := errors.New("test ancestry reader unavailable")
	calls := 0
	tool.SetCallingTaskRunFn(func(ctx context.Context) (string, error) {
		calls++
		require.Empty(t, ToolRunningTaskID(ctx), "the ancestry lookup must decide without a direct task ID")
		return "", readFailure
	})
	args := map[string]any{
		"plan_id":              f.planID,
		"verb":                 "append",
		"falsified_assumption": "the parser handles floats",
		"tail_members":         []any{tailMemberArg("handle floats", "floats parse")},
	}
	beforePlan, err := f.planStore.Get(f.planID)
	require.NoError(t, err)
	beforeTasks, err := task.New(f.taskStore.Dir()).List(task.Filter{})
	require.NoError(t, err)
	result := tool.Execute(supervisorCtx(), args)
	require.Equal(t, 1, calls, "the fixture must reach the failing ancestry reader")
	require.True(t, result.IsError)
	require.Equal(t, "plan_correct failed: "+callingRunReadRefusal2305, result.ForLLM)
	require.Empty(t, spy.calls, "no correction reached the commit boundary")
	afterPlan, err := f.planStore.Get(f.planID)
	require.NoError(t, err)
	require.Equal(t, beforePlan, afterPlan)
	afterTasks, err := task.New(f.taskStore.Dir()).List(task.Filter{})
	require.NoError(t, err)
	require.Equal(t, beforeTasks, afterTasks, "no successor or other task was persisted")

	tool.SetCallingTaskRunFn(func(context.Context) (string, error) { return "", nil })
	require.False(t, tool.Execute(supervisorCtx(), args).IsError, "absence without error is not a refusal")
	require.Len(t, spy.calls, 1, "only the control request reaches the commit boundary")
}
