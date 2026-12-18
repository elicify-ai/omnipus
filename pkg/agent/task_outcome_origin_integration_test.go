// task_outcome_origin_integration_test.go — brief-15 test T2 (gate round-1
// finding F2, spec test row T-37): the §8.1 task-outcome contract proven
// through the REAL executor entry and completion write, not through
// captureTaskOrigin/publishTaskOutcome helpers.
//
// Oracle (notifications spec, frozen at 8c23aef87, §8.1 "Task outcome source"):
//  1. Run history is best-effort: openRun logs ERROR and returns nil, and
//     execution continues; a failed close is logged and the run stays
//     stranded open. "Task and schedule notifications therefore do not hang
//     off emitRunStatus" — exactly ONE outcome still reaches the hook.
//  2. The dispatch origin is ONE immutable value captured at the entry:
//     "a task edit can replace Trigger … and an execution keeps the class it
//     was launched with".
//  3. The outcome is published "only when [completeTaskWithResult] reports
//     applied; its conditional status update is the duplicate suppression, so
//     a second close … never notifies twice".
//  4. "The target carries run_id only when a run record exists … no run_id is
//     invented."
//  5. Classification by the CAPTURED origin: run kind scheduled AND trigger
//     once/recurring at dispatch → schedule kind; "Manual runs
//     (TaskRunKindManual: Run now, StartOccurrenceRun): finished and failed
//     only".
//
// Every test polls until the OUTCOME itself is on the hook before asserting:
// the terminal status write lands several fs writes BEFORE publishTaskOutcome
// in the applied branch, so terminal alone does not prove the outcome was
// published. The only fixture at the process edge is the worker's provider
// (and, where a case must act on a genuinely in-flight run, a one-shot gate
// held at the worker's first model call — the same "only the external
// provider is held" shape the trigger fixtures use). Everything else is
// production: the real launcher wiring, task store, run store, Judge and
// completion write.
package agent

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// t2OutcomeKinds are the §8.1 terminal kinds; task_started is a different
// kind and never counts as an outcome.
var t2OutcomeKinds = map[generated.NotificationKind]bool{
	generated.NotificationKindTaskFinished:     true,
	generated.NotificationKindTaskFailed:       true,
	generated.NotificationKindScheduleFinished: true,
	generated.NotificationKindScheduleFailed:   true,
}

// t2EventLog records every TaskNotificationEvent the loop publishes — the
// hook the gateway installs its real producers on, so what the test sees is
// what the centre would have received.
type t2EventLog struct {
	mu     sync.Mutex
	events []TaskNotificationEvent
}

func (l *t2EventLog) record(ev TaskNotificationEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, ev)
}

func (l *t2EventLog) outcomes() []TaskNotificationEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []TaskNotificationEvent
	for _, ev := range l.events {
		if t2OutcomeKinds[ev.Kind] {
			out = append(out, ev)
		}
	}
	return out
}

// snapshot copies every recorded event under the lock (N6): the notification
// hook records from the run's own goroutine, so a bare range over events is
// a data race the race detector flags when the run ends just after the read.
func (l *t2EventLog) snapshot() []TaskNotificationEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]TaskNotificationEvent(nil), l.events...)
}

// t2WaitOutcome polls until at least want outcomes are on the hook and
// returns them: the applied branch writes the terminal status several writes
// BEFORE publishTaskOutcome, so waiting on terminal status alone races the
// publication.
func t2WaitOutcome(t *testing.T, log *t2EventLog, want int) []TaskNotificationEvent {
	t.Helper()
	var out []TaskNotificationEvent
	require.Eventually(t, func() bool {
		out = log.outcomes()
		return len(out) >= want
	}, 15*time.Second, 10*time.Millisecond,
		"§8.1: the applied completion must publish its outcome to the hook")
	return out
}

// t2GateProvider holds the inner worker's FIRST model call until release, so
// the test can act on a genuinely in-flight run (run record open, origin
// captured) with no sleep deciding the ordering.
type t2GateProvider struct {
	providers.LLMProvider // embedded: every other interface method is the worker's
	release               <-chan struct{}
	gate                  sync.Once
}

func (g *t2GateProvider) Chat(
	ctx context.Context, msgs []providers.Message, toolDefs []providers.ToolDefinition,
	model string, options map[string]any,
) (*providers.LLMResponse, error) {
	g.gate.Do(func() { <-g.release })
	return g.LLMProvider.Chat(ctx, msgs, toolDefs, model, options)
}

// t2AttachRecurringTrigger gives tk a real recurring trigger through the real
// store Update (the §8.1 "task edit can replace Trigger" write path). A
// trigger awaiting its first occurrence parks the task at inbox exactly as
// production's own applyTrigger does.
func t2AttachRecurringTrigger(t *testing.T, al *AgentLoop, taskID string) {
	t.Helper()
	trig := &task.Trigger{
		Type: task.TriggerRecurring,
		Config: task.TriggerConfig{
			Rrule:     strP("FREQ=DAILY;COUNT=3"),
			DtstartMs: int64P(time.Now().Add(time.Hour).UnixMilli()),
			Tz:        strP("UTC"),
		},
	}
	updated, err := al.taskStore.Update(taskID, task.Patch{Trigger: &trig})
	require.NoError(t, err, "fixture: attach the recurring trigger")
	require.NotNil(t, updated.Trigger, "fixture: the task carries its trigger")
	require.Equal(t, task.TriggerRecurring, updated.Trigger.Type)
}

// t2RunDayFile is the run store's day file for taskID at now (partition by
// write time; pkg/task/run_store.go::runsDayFilePath).
func t2RunDayFile(t *testing.T, al *AgentLoop, taskID string) string {
	t.Helper()
	return filepath.Join(al.taskStore.Dir(), taskID, "runs",
		time.Now().UTC().Format("2006-01-02")+".jsonl")
}

// t2WaitTerminal polls the REAL terminal signal — the task store's terminal
// status AND the session's mirrored final status (the lifecycle mirror of
// the task's outcome) — with a deadline generous enough for loaded machines
// and -race runs. The shared completion-contract helper caps that wait at
// 5 s, and a loaded machine outruns it: the judge writes the terminal status
// just after the deadline, failing a correct run. Nothing here relaxes any
// assertion — every caller still pins the exact terminal state it expects.
func t2WaitTerminal(t *testing.T, al *AgentLoop, taskID string) *task.Task {
	t.Helper()
	var got *task.Task
	require.Eventually(t, func() bool {
		cur, err := al.taskStore.Get(taskID)
		if err != nil {
			return false
		}
		if !task.IsTerminal(cur.Status) {
			return false
		}
		if cur.SessionID == "" {
			got = cur
			return true
		}
		sessStore := al.GetSessionStore()
		if sessStore == nil {
			got = cur
			return true
		}
		wantStatus := session.StatusArchived
		if cur.Status == task.StatusFailed {
			wantStatus = session.StatusFailed
		}
		meta, merr := sessStore.GetMeta(cur.SessionID)
		if merr == nil && meta.Status == wantStatus {
			got = cur
			return true
		}
		// Terminal, but the session's final status write hasn't landed yet —
		// keep polling rather than returning early.
		return false
	}, 60*time.Second, 20*time.Millisecond,
		"the task reaches its real terminal signal (store status + mirrored session status) within 60 s — generous for load and -race")
	return got
}

// TestTaskOutcomeIntegration_RunOpenFails_OneOutcomeNoRunID_T2 — §8.1 rule 1
// and rule 4: openRun fails, execution completes, and exactly ONE task_finished
// outcome is published with NO invented run id.
func TestTaskOutcomeIntegration_RunOpenFails_OneOutcomeNoRunID_T2(t *testing.T) {
	al := newNativeTaskCompletionTestLoop(t, newClaimingWorker(turnClaimMet("the work is verified")))
	bindMetSoftTierJudge(t, al)
	tk := newCompletionContractTask(t, al, "native-agent", "run-open-failure task")

	// The natural fault, at exactly the run-record seam: the day file path
	// exists as a DIRECTORY, so OpenRun's record write fails while every
	// other store write (task create/update, goal record) stays intact.
	dayFile := t2RunDayFile(t, al, tk.ID)
	require.NoError(t, os.MkdirAll(dayFile, 0o700), "fixture: the day file path is a directory")

	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil),
		"the dispatch is accepted even though its run record cannot open")

	final := t2WaitTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status, "the execution completes normally")

	outcomes := t2WaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1,
		"§8.1: run-history open failure does not lose the outcome and does not duplicate it")
	require.Equal(t, generated.NotificationKindTaskFinished, outcomes[0].Kind)
	require.Equal(t, tk.ID, outcomes[0].TaskID)
	require.Empty(t, outcomes[0].RunID,
		"§8.1 rule 4: no run_id is invented for a run whose record never opened")
	runs, err := al.taskStore.ListRuns(tk.ID)
	require.NoError(t, err)
	require.Empty(t, runs, "fixture truth: the run record really never opened")
}

// TestTaskOutcomeIntegration_RunCloseFails_OneOutcomeRunIDCarried_T2 — §8.1
// rules 1 and 4, the close half: the run opens, its close write fails, and the
// one task_finished outcome still carries the REALLY opened run id, while the
// run history honestly shows the stranded open record.
func TestTaskOutcomeIntegration_RunCloseFails_OneOutcomeRunIDCarried_T2(t *testing.T) {
	release := make(chan struct{})
	worker := newClaimingWorker(turnClaimMet("the work is verified"))
	al := newNativeTaskCompletionTestLoop(t, &t2GateProvider{LLMProvider: worker, release: release})
	bindMetSoftTierJudge(t, al)
	tk := newCompletionContractTask(t, al, "native-agent", "run-close-failure task")

	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))

	// Hold the worker at its first model call until the run record is really
	// open (openRun happened at the goroutine's entry, before the agent run).
	var runID string
	require.Eventually(t, func() bool {
		runs, err := al.taskStore.ListRuns(tk.ID)
		if err != nil || len(runs) != 1 || !runs[0].IsOpen() {
			return false
		}
		runID = runs[0].RunID
		return true
	}, 15*time.Second, 10*time.Millisecond, "fixture: the run record is open while the worker is held")

	// Break ONLY the close write: the atomic record write creates its temp
	// file in the runs directory, so a read-only runs directory fails the
	// close with a real EACCES while reads (ListRuns, the fold) keep working.
	// N6: that premise is a file-permission fact — 0o550 yields a real
	// EACCES only for a non-root writer (root bypasses file permissions), so
	// as root the fixture refuses to pretend (team-lead-accepted exception;
	// CI runs non-root).
	if os.Geteuid() == 0 {
		t.Skip("fixture premise (0o550 makes the runs directory read-only) does not hold for root")
	}
	runsDir := filepath.Dir(t2RunDayFile(t, al, tk.ID))
	require.NoError(t, os.Chmod(runsDir, 0o550), "fixture: the runs directory is made read-only")
	t.Cleanup(func() { _ = os.Chmod(runsDir, 0o700) })

	close(release)
	final := t2WaitTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status, "the close failure does not fail the task")

	outcomes := t2WaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1,
		"§8.1: a failed run close still notifies exactly once")
	require.Equal(t, generated.NotificationKindTaskFinished, outcomes[0].Kind)
	require.Equal(t, runID, outcomes[0].RunID,
		"§8.1 rule 4: the target carries the really opened run id")

	runs, err := al.taskStore.ListRuns(tk.ID)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.True(t, runs[0].IsOpen(),
		"fixture truth: the close really failed — the run record is stranded open, not silently closed")
}

// TestTaskOutcomeIntegration_DuplicateCompletion_NoExtraOutcome_T2 — §8.1
// rule 3: a second completeTaskWithResult against an already-terminal task is
// dropped by the conditional status write and notifies nothing.
func TestTaskOutcomeIntegration_DuplicateCompletion_NoExtraOutcome_T2(t *testing.T) {
	const evidence = "the duplicate-suppression work is verified"
	al := newNativeTaskCompletionTestLoop(t, newClaimingWorker(turnClaimMet(evidence)))
	bindMetSoftTierJudge(t, al)
	tk := newCompletionContractTask(t, al, "native-agent", "duplicate-completion task")

	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	final := t2WaitTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status)
	t2WaitOutcome(t, log, 1)

	// A late duplicate close, through the REAL completion API with the
	// run-loop caller's own expectation (in_progress): the task is already
	// done, so the conditional write must conflict and drop it. The duplicate
	// completes (and would publish) synchronously, so after it returns the
	// outcome count is final.
	stored, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	applied := al.taskExecutor.completeTaskWithResult(
		stored, stored.SessionID, task.StatusInProgress, true, "late duplicate completion", nil)
	require.False(t, applied, "§8.1 rule 3: the duplicate completion is not applied")

	outcomes := log.outcomes()
	require.Len(t, outcomes, 1,
		"§8.1 rule 3: a second close never notifies twice")
	after, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, task.StatusDone, after.Status, "the duplicate overwrites nothing")
	require.Equal(t, evidence, after.Result,
		"the authoritative first outcome's result survives the duplicate")
}

// TestTaskOutcomeIntegration_ManualRunNowOfCalendarTask_OrdinaryOutcome_T2 —
// §8.1 classification, manual half: StartOccurrenceRun (the Calendar
// per-occurrence Run-now) on a task that carries a recurring trigger is a
// MANUAL run (TaskRunKindManual), so its outcome is task_finished — never the
// schedule kind, and no task_started (starting it is the user's own action).
func TestTaskOutcomeIntegration_ManualRunNowOfCalendarTask_OrdinaryOutcome_T2(t *testing.T) {
	al := newNativeTaskCompletionTestLoop(t, newClaimingWorker(turnClaimMet("the run-now work is verified")))
	bindMetSoftTierJudge(t, al)
	tk := newCompletionContractTask(t, al, "native-agent", "calendar run-now task")
	t2AttachRecurringTrigger(t, al, tk.ID)

	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)

	occurrenceMs := time.Now().Add(2 * time.Hour).UnixMilli()
	require.NoError(t, al.taskExecutor.StartOccurrenceRun(context.Background(), tk.ID, &occurrenceMs),
		"the Calendar Run-now entry dispatches the task")

	final := t2WaitTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status)

	runs, err := al.taskStore.ListRuns(tk.ID)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, task.RunKindManual, runs[0].Kind,
		"§8.1: every StartOccurrenceRun launch is a manual run")
	require.NotNil(t, runs[0].OccurrenceMs)
	require.Equal(t, occurrenceMs, *runs[0].OccurrenceMs, "the occurrence is the calendar join key")

	outcomes := t2WaitOutcome(t, log, 1)
	for _, ev := range log.snapshot() {
		require.NotEqual(t, generated.NotificationKindTaskStarted, ev.Kind,
			"§8.1: manual runs publish finished/failed only — starting one is the user's own action")
	}
	require.Len(t, outcomes, 1)
	require.Equal(t, generated.NotificationKindTaskFinished, outcomes[0].Kind,
		"§8.1: a manual Run-now of a Calendar task is an ordinary task outcome, not the schedule kind")
	require.Equal(t, runs[0].RunID, outcomes[0].RunID, "§8.1 rule 4: the opened run id rides the outcome")
}

// TestTaskOutcomeIntegration_TriggerEditedMidRun_OriginalClassification_T2 —
// §8.1 rule 2: the dispatch origin is one immutable value. A task whose
// trigger is cleared WHILE its Calendar run is in flight still classifies by
// the origin it was launched with — schedule_finished, never re-derived from
// the now-triggerless task.
func TestTaskOutcomeIntegration_TriggerEditedMidRun_OriginalClassification_T2(t *testing.T) {
	release := make(chan struct{})
	worker := newClaimingWorker(turnClaimMet("the scheduled work is verified"))
	al := newNativeTaskCompletionTestLoop(t, &t2GateProvider{LLMProvider: worker, release: release})
	bindMetSoftTierJudge(t, al)
	tk := newCompletionContractTask(t, al, "native-agent", "trigger-edited-mid-run task")
	t2AttachRecurringTrigger(t, al, tk.ID)

	log := &t2EventLog{}
	al.SetTaskNotificationHook(log.record)

	// The Calendar fire shape, exactly as the scheduler drives it: the reset
	// that clears the awaiting-occurrence park (applyTrigger left the task at
	// inbox), then the real triggered dispatch.
	_, err := al.taskStore.SpawnReset(tk.ID)
	require.NoError(t, err, "fixture: the scheduler's re-fire reset")
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))

	// Hold until the run is open AND its origin is captured (capture follows
	// openRun in the same goroutine), so the edit below cannot race it.
	var runID string
	require.Eventually(t, func() bool {
		runs, rerr := al.taskStore.ListRuns(tk.ID)
		if rerr != nil || len(runs) != 1 || !runs[0].IsOpen() {
			return false
		}
		te := al.taskExecutor
		te.origins.mu.Lock()
		origin, captured := te.origins.m[tk.ID]
		te.origins.mu.Unlock()
		if !captured || origin.kind != task.RunKindScheduled || origin.trigger != task.TriggerRecurring {
			return false
		}
		runID = runs[0].RunID
		return true
	}, 15*time.Second, 10*time.Millisecond,
		"fixture: the Calendar run is in flight with its origin captured")

	// The mid-run edit, through the real store write that §8.1 names: the
	// trigger is cleared while the run executes.
	nilTrig := (*task.Trigger)(nil)
	updated, err := al.taskStore.Update(tk.ID, task.Patch{Trigger: &nilTrig})
	require.NoError(t, err, "the real edit applies mid-run")
	require.Nil(t, updated.Trigger, "fixture truth: the task no longer carries any trigger")

	close(release)
	final := t2WaitTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status)

	outcomes := t2WaitOutcome(t, log, 1)
	require.Len(t, outcomes, 1)
	require.Equal(t, generated.NotificationKindScheduleFinished, outcomes[0].Kind,
		"§8.1 rule 2: the execution keeps the class it was launched with — the mid-run trigger edit does not re-classify the outcome")
	require.Equal(t, runID, outcomes[0].RunID, "§8.1 rule 4: the opened run id rides the outcome")
}
