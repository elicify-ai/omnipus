package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// #2181 F-O1D-1: a task run whose context ends while an approval card in its
// helper tree waits leaves the hold at once and ends the task with no attempt
// used. It must not go on to another goal turn (no model call), and it must
// not hang on the card that is still waiting (CA ruling #cross-team
// 1583496364761813088: test the ctx exit at unit level).
func TestTaskRunApprovalHold2181_CancelledContext_EndsWithoutGoalTurn(t *testing.T) {
	provider := &countingProvider{}
	al := newNativeTaskCompletionTestLoop(t, provider)
	te := al.taskExecutor
	const taskSessionID = "task-2181-ctx-hold"
	tk := &task.Task{
		Title: "ctx hold", Prompt: "x", Action: task.ActionLLM, AgentID: "native-agent",
		WorkspaceID: "default", Priority: 3, Status: task.StatusInProgress, SessionID: taskSessionID,
	}
	require.NoError(t, al.taskStore.Create(tk))
	// The task's paired goal record (GOAL-FR-012), so "no attempt used" can
	// be read off its try count (CHECK C1-O4).
	g, err := goal.New(generated.GoalOwnerKindTask, tk.ID, generated.GoalSourceTaskExplicit, tk.Prompt, "",
		nil, newFloorDoD(), config.DefaultGoalMaxRounds, time.Now().UTC())
	require.NoError(t, err, "SETUP: goal.New")
	require.NoError(t, tools.GoalStoreForTasks(al.taskStore).Create(g), "SETUP: the paired goal record is stored beside the task store, where the task run reads it")
	before, err := tools.GoalStoreForTasks(al.taskStore).GetByOwner(generated.GoalOwnerKindTask, tk.ID)
	require.NoError(t, err, "SETUP: the paired goal record is found by its task")
	require.Equal(t, 0, before.Round, "SETUP: no try is used before the hold")
	run := te.openRun(tk.ID, nil, task.RunKindManual, taskSessionID)
	require.NotNil(t, run, "SETUP: the run record opens")

	// A card waits in the run's tree for the whole test.
	endWait := approvalWaits.begin(taskSessionID)
	defer endWait()
	waiting, _ := approvalWaits.anyWaiting(te.runTreeSessionIDs(taskSessionID))
	require.True(t, waiting, "SETUP: the card waits in the run's tree")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	type outcome struct {
		held bool
		cur  *task.Task
		ok   bool
	}
	done := make(chan outcome, 1)
	go func() {
		held := te.holdWhileTreeApprovalWaits(ctx, tk, taskSessionID)
		cur, ok := te.afterApprovalHold(ctx, tk, taskSessionID, run)
		done <- outcome{held: held, cur: cur, ok: ok}
	}()
	var got outcome
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("F-O1D-1 ctx exit: the hold or its follow-up did not return within 5 s of a cancelled context while the card waits")
	}

	require.True(t, got.held, "SETUP: the run did hold for the waiting card")
	require.False(t, got.ok, "F-O1D-1 ctx exit: a cancelled run does not go on to another goal turn")
	require.Nil(t, got.cur, "F-O1D-1 ctx exit: no task is handed back for a further turn")
	require.Equal(t, 0, provider.calls, "F-O1D-1 ctx exit: no model call")
	final, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, final.Status, "F-O1D-1 ctx exit: the task ends (Failed, no attempt used), it is not left in progress")
	require.Equal(t, 0, final.AttemptCount, "C1-O4: no task attempt is used by the cancelled run")
	after, err := tools.GoalStoreForTasks(al.taskStore).GetByOwner(generated.GoalOwnerKindTask, tk.ID)
	require.NoError(t, err)
	require.Equal(t, 0, after.Round, "C1-O4: the goal's try count stays 0, no try is spent")
	still, _ := approvalWaits.anyWaiting([]string{taskSessionID})
	require.True(t, still, "the card itself still waits: the run ended, the person's card was not answered for them")
}
