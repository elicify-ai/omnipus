package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// runForNotice runs one task to its end, as a Calendar fire if calendar is set,
// and returns the task and its one notification.
func runForNotice(t *testing.T, worker providers.LLMProvider, calendar bool) (*task.Task, TaskNotificationEvent) {
	t.Helper()
	al := newNativeTaskCompletionTestLoop(t, worker)
	tk := newCompletionContractTask(t, al, "native-agent", "read the account")
	one := 1
	only := &one
	_, err := al.taskStore.Update(tk.ID, task.Patch{MaxAttempts: &only})
	require.NoError(t, err)
	if calendar {
		t2AttachRecurringTrigger(t, al, tk.ID)
		_, err = al.taskStore.SpawnReset(tk.ID)
		require.NoError(t, err)
	}
	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	var final *task.Task
	require.Eventually(t, func() bool {
		cur, getErr := al.taskStore.Get(tk.ID)
		if getErr != nil || cur.Status != task.StatusFailed {
			return false
		}
		runs, listErr := al.taskStore.ListRuns(tk.ID)
		if listErr != nil || len(runs) != 1 {
			return false
		}
		run := runs[0]
		if run.TaskID != tk.ID || run.SessionID != cur.SessionID ||
			run.IsOpen() || run.Status != task.StatusFailed {
			return false
		}
		final = cur
		return true
	}, 60*time.Second, 20*time.Millisecond, "the task and its own closed run are failed")
	require.Equal(t, task.StatusFailed, final.Status)
	outcomes := t2WaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1)
	return final, outcomes[0]
}

var bothFailedKinds = []struct {
	name     string
	calendar bool
	want     generated.NotificationKind
}{
	{"task_failed", false, generated.NotificationKindTaskFailed},
	{"schedule_failed", true, generated.NotificationKindScheduleFailed},
}

// An agent that reports itself that it cannot go on: the notification gets its
// reason, and only that, next to the neutral sentence.
func TestTaskNotification_AgentReportsWithAReason(t *testing.T) {
	const reason = "the login \"Main account\" is not approved for this task.\nApprove it in the Calendar entry."
	for _, kind := range bothFailedKinds {
		for status, prefix := range map[string]string{
			tools.GoalClaimStatusBlocked:       "Blocked: ",
			tools.GoalClaimStatusWaitingOnUser: "Needs the operator: ",
		} {
			t.Run(kind.name+"_"+status, func(t *testing.T) {
				final, notice := runForNotice(t, newClaimingWorker(
					workerTurn{claim: status, evidence: reason, content: "I stop here."}), kind.calendar)
				require.Equal(t, prefix+reason, final.Result, "the task's result keeps its form")
				require.Equal(t, kind.want, notice.Kind)
				require.Equal(t, reason, notice.AgentReason)
				require.Equal(t, NotificationCauseSentence(errors.New("anything")), notice.Cause)
			})
		}
	}
}

func TestTaskNotification_AgentReportsWithoutAReason(t *testing.T) {
	for _, kind := range bothFailedKinds {
		t.Run(kind.name, func(t *testing.T) {
			_, notice := runForNotice(t, newClaimingWorker(
				workerTurn{claim: tools.GoalClaimStatusBlocked, evidence: "  ", content: "I stop here."}), kind.calendar)
			require.Equal(t, kind.want, notice.Kind)
			require.Empty(t, notice.AgentReason)
			require.NotEmpty(t, notice.Cause)
		})
	}
}

func TestTaskNotification_ProgramErrorShowsNoRawText(t *testing.T) {
	const raw = "quux handler exploded at 0x7f"
	for _, kind := range bothFailedKinds {
		t.Run(kind.name, func(t *testing.T) {
			_, notice := runForNotice(t,
				&failingWorker{err: func() error { return errors.New(raw) }}, kind.calendar)
			require.Equal(t, kind.want, notice.Kind)
			require.Empty(t, notice.AgentReason)
			require.NotEmpty(t, notice.Cause)
			require.NotContains(t, notice.Cause, "quux")
		})
	}
}

// Another writer ends the task first; then the run's own completion write, with
// the agent's reason, loses. That reason does not belong to the other outcome.
func TestTaskNotification_AnotherWriterKeepsTheNeutralSentence(t *testing.T) {
	al, tk, log, release := u1lScheduledRunHeldAtGate(t)
	u1lWaitScheduledRunInFlight(t, al, tk.ID)
	res := tools.NewTaskUpdateTool(al.taskStore).Execute(
		tools.WithAgentID(context.Background(), tk.AgentID),
		map[string]any{"task_id": tk.ID, "status": "failed", "result": "ended from another chat"})
	require.False(t, res.IsError, res.ForLLM)
	stored, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)

	applied := al.taskExecutor.completeTaskWithResult(stored, stored.SessionID, task.StatusInProgress, false,
		"Blocked: my own reason", nil, runEndReason{agent: "my own reason"})
	require.False(t, applied)
	close(release)
	u1lWaitRunClosed(t, al, tk.ID)

	outcomes := t2WaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1)
	require.Equal(t, generated.NotificationKindScheduleFailed, outcomes[0].Kind)
	require.Empty(t, outcomes[0].AgentReason)
	require.NotContains(t, outcomes[0].Cause, "another chat")
	require.NotEmpty(t, outcomes[0].Cause)
}

// A worker that reports with the marker lines: the reason is its summary, not
// the evidence line and not the whole answer.
func TestTaskNotification_MarkerReason(t *testing.T) {
	al, _ := newExternalCLITaskTestLoop(t, newClaimingWorker())
	worker := &task.Task{ID: "t", AgentID: "ext-agent"}
	for name, tc := range map[string]struct{ answer, want string }{
		"summary":    {"stuck\n[goal:evidence] tried twice\nTASK_STATUS: failure\nTASK_SUMMARY: no write access", "no write access"},
		"no summary": {"stuck, and here is everything I did\nTASK_STATUS: failure", ""},
	} {
		t.Run(name, func(t *testing.T) {
			claim, err := al.taskExecutor.resolveRunClaim(worker, "", tc.answer, nil)
			require.NoError(t, err)
			require.Equal(t, tools.GoalClaimStatusBlocked, claim.status)
			require.Equal(t, tc.want, claim.reason)
		})
	}
}
