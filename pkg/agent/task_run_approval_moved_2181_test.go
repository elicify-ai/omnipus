package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// #2181 CHECK C1-O1 (CA ruling #cross-team 1583535390445543534, Q-D A): a
// run held for a waiting approval whose task another writer changes stands
// down without another turn, closes its run record and frees the task's run
// slot. A task moved out of in progress (here back to next) keeps that
// writer's status and the run closes Failed with the stated reason; a task
// another writer ended (here Done) closes the run with the task's own status.

const holdEngagedLog = "an approval in the helper tree is waiting for a person"

// approvalWaitingWorker answers its first call in plain text (no claim) after
// raising an approval wait in the run's own chat, so the run's loop holds
// instead of spending a try. Later calls are counted only.
type approvalWaitingWorker struct {
	mu      sync.Mutex
	al      *AgentLoop
	taskID  string
	calls   int
	endWait func()
}

func (p *approvalWaitingWorker) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.calls == 1 {
		if cur, err := p.al.taskStore.Get(p.taskID); err == nil && cur.SessionID != "" {
			p.endWait = approvalWaits.begin(cur.SessionID)
		}
	}
	return &providers.LLMResponse{Content: "Working on it; an approval is waiting."}, nil
}

func (*approvalWaitingWorker) GetDefaultModel() string { return "approval-waiting-worker" }

func (p *approvalWaitingWorker) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *approvalWaitingWorker) settle() {
	p.mu.Lock()
	end := p.endWait
	p.endWait = nil
	p.mu.Unlock()
	if end != nil {
		end()
	}
}

// startHeldTaskRun starts a real task run whose first turn leaves an approval
// waiting, and returns once the run's loop is holding for it.
func startHeldTaskRun(t *testing.T) (*AgentLoop, *approvalWaitingWorker, *task.Task) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "run.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	worker := &approvalWaitingWorker{}
	al := newNativeTaskCompletionTestLoop(t, worker)
	tk := newCompletionContractTask(t, al, "native-agent", "approval hold, task changed by another writer")
	worker.al, worker.taskID = al, tk.ID
	t.Cleanup(worker.settle)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(logPath)
		return err == nil && strings.Contains(string(data), holdEngagedLog)
	}, 15*time.Second, 10*time.Millisecond, "SETUP: the run's loop holds for the waiting approval")
	require.Equal(t, 1, worker.count(), "SETUP: one turn ran before the hold")
	require.True(t, al.taskExecutor.holdsRun(tk.ID), "SETUP: the run holds the task's run slot while it waits")
	return al, worker, tk
}

// onlyRun returns the task's one run record.
func onlyRun(t *testing.T, al *AgentLoop, taskID string) *task.TaskRun {
	t.Helper()
	runs, err := al.taskStore.ListRuns(taskID)
	require.NoError(t, err)
	require.Len(t, runs, 1, "one run record for the one run")
	return &runs[0]
}

func requireRunStandsDown(t *testing.T, al *AgentLoop, worker *approvalWaitingWorker, taskID string) *task.TaskRun {
	t.Helper()
	worker.settle() // the person answers the card
	require.Eventually(t, func() bool { return !al.taskExecutor.holdsRun(taskID) }, 15*time.Second, 10*time.Millisecond,
		"C1-O1: the run frees the task's run slot once it stands down")
	run := onlyRun(t, al, taskID)
	require.False(t, run.IsOpen(), "C1-O1: the run record is closed, not left open for good")
	require.Equal(t, 1, worker.count(), "C1-O1: no further turn after the task was changed")
	return run
}

func TestTaskRunApprovalHold2181_TaskMovedToNextDuringHold_RunClosedFailedSlotFreed(t *testing.T) {
	al, worker, tk := startHeldTaskRun(t)
	next := task.StatusNext
	_, err := al.taskStore.Update(tk.ID, task.Patch{Status: &next})
	require.NoError(t, err, "another writer moves the task back to next while the approval waits")

	run := requireRunStandsDown(t, al, worker, tk.ID)
	require.Equal(t, task.StatusFailed, run.Status, "C1-O1: the run closes Failed")
	require.Equal(t, "the task was moved out of in progress while an approval waited", run.Result,
		"C1-O1: the run's result says why it ended")
	cur, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusNext, cur.Status, "the other writer's status stands")
	// CHECK commit 5 OPEN-3: closing the moved run uses no task attempt and no
	// goal try. The goal record is the one the run activated, bound to the
	// run's session, in the store the run spends tries in.
	require.Equal(t, 0, cur.AttemptCount, "OPEN-3: no task attempt is used by the run closed after the move")
	g, err := resolveGoalRecordStore().GetByOwner(generated.GoalOwnerKindTask, tk.ID)
	require.NoError(t, err, "the task's paired goal record is readable")
	require.Equal(t, cur.SessionID, g.ActiveSessionID, "SETUP: the run bound the goal to its own session")
	require.Equal(t, 0, g.Round, "OPEN-3: the goal's try count stays 0, no try is spent")
}

func TestTaskRunApprovalHold2181_TaskEndedDoneDuringHold_RunClosedDoneSlotFreed(t *testing.T) {
	al, worker, tk := startHeldTaskRun(t)
	done := task.StatusDone
	// CHECK commit 5 OPEN-2: the other writer also sets a result, so the run's
	// closing result is checked against a real value, never "" against "".
	const otherResult = "finished by another writer while the approval waited"
	result := otherResult
	_, err := al.taskStore.Update(tk.ID, task.Patch{Status: &done, Result: &result})
	require.NoError(t, err, "another writer ends the task Done, with its result, while the approval waits")

	run := requireRunStandsDown(t, al, worker, tk.ID)
	cur, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusDone, cur.Status, "the other writer's outcome stands")
	require.Equal(t, task.StatusDone, run.Status, "the run closes with the task's own status")
	require.Equal(t, otherResult, cur.Result, "OPEN-2: the other writer's result stands on the task")
	require.Equal(t, otherResult, run.Result, "OPEN-2: the run closes with exactly the task's own result")
}
