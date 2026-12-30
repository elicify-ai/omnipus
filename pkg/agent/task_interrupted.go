// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// InterruptedTaskResult is the result text written on a task whose run the
// gateway stopping or crashing cut off. The start-up adds one sentence when it
// can name the step that waited (interruptedTaskResultFor).
//
// The text is also a mark: a one-time trigger fire the dead process had
// started is still owed its rerun (TaskTriggerScheduler.StartAfterPhysicalBoot),
// and this is how it is told apart from a run that really failed. Compare a
// saved result with isInterruptedTaskResult, not with this constant.
const InterruptedTaskResult = "Omnipus restarted before this task was finished, so the task was stopped. " +
	"Start it again to run it from the beginning."

// earlierInterruptedTaskResult is the text older versions saved. A one-time
// task interrupted by the update itself still carries it.
const earlierInterruptedTaskResult = "interrupted: gateway restarted while task was running"

// The sentence about the waiting step: these two around the tool's name.
const (
	waitedForToolPrefix = ` It was waiting for your approval to use "`
	waitedForToolSuffix = `".`
)

// interruptedTaskResultFor is the interrupted result, naming the tool whose
// approval was waiting. An empty name adds nothing.
func interruptedTaskResultFor(waitingTool string) string {
	if waitingTool == "" {
		return InterruptedTaskResult
	}
	return InterruptedTaskResult + waitedForToolPrefix + waitingTool + waitedForToolSuffix
}

// isInterruptedTaskResult reports whether a saved result is the mark of an
// interrupted run: with or without the sentence about the waiting step, or the
// text of an older version.
func isInterruptedTaskResult(result string) bool {
	if result == InterruptedTaskResult || result == earlierInterruptedTaskResult {
		return true
	}
	tool, named := strings.CutPrefix(result, InterruptedTaskResult+waitedForToolPrefix)
	return named && strings.HasSuffix(tool, waitedForToolSuffix)
}

// abandonedRunResult closes a TaskRun the dead process had opened.
const abandonedRunResult = "Omnipus restarted before this run was finished, so it was stopped."

// earlierAbandonedRunResult still marks runs already saved with the older wording.
const earlierAbandonedRunResult = "abandoned: gateway restarted mid-execution"

// boundRunInterrupted distinguishes a retired run from a new binding: the
// task's result can still describe the interruption after a new run is bound.
func (te *TaskExecutor) boundRunInterrupted(t *task.Task) (bool, error) {
	if t.Status != task.StatusInProgress || t.SessionID == "" || !isInterruptedTaskResult(t.Result) {
		return false, nil
	}
	runs, err := te.store.ListRuns(t.ID)
	if err != nil {
		return false, fmt.Errorf("read task %q run history before starting: %w", t.ID, err)
	}
	for _, run := range runs {
		if run.SessionID == t.SessionID {
			return run.Status == task.StatusFailed &&
				(run.Result == abandonedRunResult || run.Result == earlierAbandonedRunResult || isInterruptedTaskResult(run.Result)), nil
		}
	}
	return false, nil
}

// ReconcileInterruptedTasks resets every task left `in_progress` by a crashed
// or abandoned previous gateway process to `failed`, so a crash does not
// strand a task in a running state forever. Idempotent; safe when the tasks
// dir is absent.
//
// It must run at physical boot BEFORE anything in this process can claim a
// task (the gateway calls it before it starts the schedulers): every
// in_progress task it sees then belongs to the dead process. Run any later
// and it would fail a run this process had already started — for example
// the owed rerun of a crashed one-time trigger (6b review I2).
//
// ADR-050 RD10 / task-run-history-spec.md §3.5 removed the stuck-run reaper
// (operator decision 2026-07-20: "a run stays in_progress until closed" — no
// liveness-aware background sweep). A TaskRun opened by the crashed process
// is never told its task was reset here, so for each task reset this also
// best-effort closes that task's own open TaskRun(s) to `failed`, bounding
// the orphaned-run gap to "next restart" (MED-#M2 in the ADR).
func ReconcileInterruptedTasks(store *task.Store) {
	reconcileInterruptedTasks(store, func(string) string { return "" })
}

// ReconcileInterruptedTasksAtBoot is ReconcileInterruptedTasks with access to
// the chats of the dead process: a task whose run, or a helper of it, waited
// for an approval names that step in its result. lifecycles is only read.
func ReconcileInterruptedTasksAtBoot(al *AgentLoop, lifecycles *session.LifecycleStore) {
	chats := al.GetSessionStore()
	reconcileInterruptedTasks(GetTaskStore(al), func(taskSessionID string) string {
		return toolWaitingAtRestart(chats, lifecycles, taskSessionID)
	})
}

// reconcileInterruptedTasks asks waitingTool, per task, for the tool whose
// approval waited in the run of that session ("" when there is none).
func reconcileInterruptedTasks(store *task.Store, waitingTool func(taskSessionID string) string) {
	if store == nil {
		return
	}
	tasks, err := store.List(task.Filter{Status: task.StatusInProgress})
	if err != nil {
		slog.Error("task: reconcile interrupted tasks: list failed", "error", err)
		return
	}
	reset := 0
	for i := range tasks {
		result := interruptedTaskResultFor(waitingTool(tasks[i].SessionID))
		if err := recoverInterruptedTask(store, tasks[i].ID, result); err != nil {
			slog.Error("task: reconcile interrupted tasks: reset failed", "id", tasks[i].ID, "error", err)
			continue
		}
		reset++
	}
	if reset > 0 {
		slog.Info("task: reconcile interrupted tasks: reset in_progress→failed on boot", "count", reset)
	}
}

// toolWaitingAtRestart names the tool whose approval waited when the previous
// process died, read from what the chats hold: the chat of the run first, then
// its helpers in the order they were started. Only the first one is named.
// A chat that cannot be read names nothing; the task still ends.
func toolWaitingAtRestart(chats *session.UnifiedStore, lifecycles *session.LifecycleStore, taskSessionID string) string {
	if chats == nil || taskSessionID == "" {
		return ""
	}
	if tool := firstPendingTool(chats, taskSessionID); tool != "" {
		return tool
	}
	helpers, err := CollectDescendantSessionIDs(lifecycles, taskSessionID)
	if err != nil {
		slog.Warn("task: reconcile interrupted tasks: helpers read incompletely, a waiting step may go unnamed",
			"session_id", taskSessionID, "error", err)
	}
	started := make([]*session.UnifiedMeta, 0, len(helpers))
	for _, id := range helpers {
		meta, err := chats.GetMeta(id)
		if err != nil {
			slog.Warn("task: reconcile interrupted tasks: helper chat unreadable, its waiting step goes unnamed",
				"session_id", id, "error", err)
			continue
		}
		started = append(started, meta)
	}
	slices.SortStableFunc(started, func(a, b *session.UnifiedMeta) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, helper := range started {
		if tool := firstPendingTool(chats, helper.ID); tool != "" {
			return tool
		}
	}
	return ""
}

// firstPendingTool names the first call of a chat that still waits for an
// approval. A later record with the same id settles an earlier one
// (settleAskToolCallTranscript appends when it cannot replace the waiting one).
func firstPendingTool(chats *session.UnifiedStore, sessionID string) string {
	entries, err := chats.ReadTranscript(sessionID)
	if err != nil {
		slog.Warn("task: reconcile interrupted tasks: chat unreadable, its waiting step goes unnamed",
			"session_id", sessionID, "error", err)
		return ""
	}
	var waiting []session.ToolCall
	for i := range entries {
		for _, call := range entries[i].ToolCalls {
			waiting = slices.DeleteFunc(waiting, func(w session.ToolCall) bool { return w.ID == call.ID })
			if call.Status == toolCallStatusPending && call.Tool != "" {
				waiting = append(waiting, call)
			}
		}
	}
	if len(waiting) == 0 {
		return ""
	}
	return waiting[0].Tool
}

// recoverInterruptedTask turns one dead in_progress claim into failed with
// result (interruptedTaskResultFor), closes the task's open runs and ends its
// paired goal record. The caller has established that the claim belongs to a
// dead process.
func recoverInterruptedTask(store *task.Store, taskID, result string) error {
	failed := task.StatusFailed
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := store.Update(taskID, task.Patch{
		Status:      &failed,
		Result:      &result,
		CompletedAt: &now,
	}); err != nil {
		return err
	}
	closeAbandonedRuns(store, taskID)
	// GOAL-FR-015/FR-027/FR-028 (review finding C1): this reset is a real
	// terminal write, so its paired goal record must end with it, exactly as
	// the judged and user-driven endings do. Left unhooked, a crash-and-
	// restart left every in-flight task's goal record ACTIVE, and the next
	// run of that task would skip Goal.Reactivate and inherit the dead run's
	// counters and criterion statuses. CancelReason is empty (not a user
	// Stop), so the record ends `exhausted`.
	tools.TerminateTaskGoalRecord(
		tools.GoalStoreForTasks(store), taskID, task.StatusFailed, "", result)
	return nil
}

// closeAbandonedRuns closes every currently-open TaskRun of taskID to
// `failed`. Best-effort and non-fatal: a task with zero runs is not an error,
// and any store failure is logged at Warn rather than aborting the boot pass
// for the remaining tasks.
func closeAbandonedRuns(store *task.Store, taskID string) {
	runs, err := store.ListRuns(taskID)
	if err != nil {
		slog.Warn("task: reconcile interrupted tasks: list runs failed, leaving any open run untouched",
			"task_id", taskID, "error", err)
		return
	}
	closed := 0
	for _, run := range runs {
		if !run.IsOpen() {
			continue
		}
		if cErr := store.CloseRun(taskID, run.RunID, task.StatusFailed, abandonedRunResult); cErr != nil {
			slog.Warn("task: reconcile interrupted tasks: close orphaned run failed",
				"task_id", taskID, "run_id", run.RunID, "error", cErr)
			continue
		}
		closed++
	}
	if closed > 0 {
		slog.Info("task: reconcile interrupted tasks: closed orphaned in_progress run(s) on boot",
			"task_id", taskID, "count", closed)
	}
}
