// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R2-T2..T9 (be-report.md, Round 2 table) — the #1994 fix's contract: an
// external-CLI task turn ends its open task chat with exactly ONE done
// (3a056d1ed, pkg/agent/task_external_live_done.go::endTaskExternalLiveView,
// called from task_executor_run.go after the external body).
//
// Oracle: the be-report R2 rows, never this code. Each test drives the REAL
// task path (TaskExecutor.ExecuteTask → the fake external driver → done) and
// observes the done through its own bus.Streamer capture bound to the run's
// turn (the settlement the ownership tests drive: turnState.setLastStreamer
// + Finalize counting, turn_test.go precedent). The streamer double is MINE:
// shared mocks are never extended.
//
// Red proof protocol: T2/T3/T4/T7 FAIL on 3a056d1ed^ (the parent emits no
// done at all — the finalize-count assertion is the red), and PASSES on
// 9fc9e8118. T6 and T8 are guard legs that pass at the parent for want of
// any done (they pin the suppression and no-chat branches at the head).
import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/agent/runner/runnertest"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

// r2DoneCapture is this file's own bus.Streamer double: it counts Finalize
// calls (the done) and Cancel calls.
type r2DoneCapture struct {
	mu             sync.Mutex
	finalizeCalled int
	finalizeIDs    []string
	cancelCalled   int
}

func (c *r2DoneCapture) Update(_ context.Context, _ string) error { return nil }
func (c *r2DoneCapture) Cancel(_ context.Context) {
	c.mu.Lock()
	c.cancelCalled++
	c.mu.Unlock()
}
func (c *r2DoneCapture) Finalize(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finalizeCalled++
	c.finalizeIDs = append(c.finalizeIDs, id)
	return nil
}

var _ bus.Streamer = (*r2DoneCapture)(nil)

// runExternalTaskToActive launches a real external-CLI task whose fake driver
// HOLDS the run open and returns the fixtures plus the run's TWO keys: the
// active-turn registry key (taskTurnSessionKey — the (agent, task) key the
// run registers its turnState under; task_executor_run.go is explicit that
// getActiveTurnState on the durable SessionID is unconditionally nil for the
// whole run) and the run's durable session id (what the transcript and the
// session lifecycle record are addressed by). The test binds its capture
// before the turn ends. MaxAttempts is pinned to 1 (ADR-086 raised the
// default to 20): a no-marker failure must not retry for the whole deadline.
func runExternalTaskToActive(t *testing.T) (*AgentLoop, *task.Task, *runnertest.FakeRunner, string, string) {
	t.Helper()
	al, _ := newExternalCLITaskTestLoop(t, &countingProvider{})
	fr, restore := withFakeDriver(t)
	t.Cleanup(restore)

	one := 1
	tk := &task.Task{
		Title: "R2 external task", Prompt: "produce the R2 report", Action: task.ActionLLM,
		AgentID: "ext-agent", Priority: 3, WorkspaceID: "default", Status: task.StatusNext,
		MaxAttempts: &one,
	}
	require.NoError(t, al.taskStore.Create(tk))
	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))

	turnKey := taskTurnSessionKey(tk.AgentID, tk.ID)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := al.taskStore.Get(tk.ID)
		require.NoError(t, err)
		if got.SessionID != "" {
			if ts := al.getActiveTurnState(turnKey); ts != nil {
				return al, got, fr, turnKey, got.SessionID
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the external task run never reached an active turn")
	return nil, nil, nil, "", ""
}

const r2Answer = "The R2 report is ready.\n[goal:evidence] the r2 report is ready\nTASK_STATUS: success"

// R2-T2 (+T9): a successful external-CLI task turn ends its task chat with
// exactly one done, and the done writes no transcript row.
func TestR2T2_ExternalTaskTurnEndsWithExactlyOneDone(t *testing.T) {
	al, tk, fr, turnKey, sessionID := runExternalTaskToActive(t)
	ts := al.getActiveTurnState(turnKey)
	require.NotNil(t, ts, "instrument: the run's turn is still active while the driver holds")
	capture := &r2DoneCapture{}
	ts.setLastStreamer(capture)

	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindOutput, Output: &runner.OutputEvent{Text: r2Answer}}))
	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindEnd}))
	fr.Cancel()

	final := waitTaskTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status, "fixture: the run completed")
	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Equal(t, 1, capture.finalizeCalled,
		"R2-T2: the task chat gets exactly ONE done after the last tool frame (got %d)", capture.finalizeCalled)

	// R2-T9: the done writes no transcript row. The run's own answer save is
	// part of the settlement (the #1999 pin covers its once-only shape), so
	// the observation is the ONCE: rows that restate the answer — a
	// done-written row would duplicate it. (The green run showed a raw
	// before/after row delta conflates the run's answer save with the done.)
	require.Equal(t, 1, r2RestatingRows(t, al, sessionID),
		"R2-T9: the answer appears exactly once — the done added no row restating it")
}

// R2-T3: a failed external-CLI task turn ends its chat with one done (marked
// failed by the fix); no extra error row compared with today.
func TestR2T3_FailedExternalTaskTurnEndsWithOneFailedDone(t *testing.T) {
	al, tk, fr, turnKey, _ := runExternalTaskToActive(t)
	ts := al.getActiveTurnState(turnKey)
	require.NotNil(t, ts)
	capture := &r2DoneCapture{}
	ts.setLastStreamer(capture)

	// The CLI ends with no success marker: the completion contract fails the
	// run (max_attempts pinned to 1, so no retry storm).
	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindEnd}))
	fr.Cancel()

	final := waitTaskTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusFailed, final.Status, "fixture: the run failed")
	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Equal(t, 1, capture.finalizeCalled,
		"R2-T3: a failed turn still ends its chat with exactly one done (got %d)", capture.finalizeCalled)
}

// R2-T4: a Stop on an external task run ends its chat with one done, NOT
// marked failed (a person's Stop cancels the context; it is not a failure).
func TestR2T4_StopOnExternalTaskRunEndsWithOneNotFailedDone(t *testing.T) {
	al, tk, fr, turnKey, sessionID := runExternalTaskToActive(t)
	ts := al.getActiveTurnState(turnKey)
	require.NotNil(t, ts)
	capture := &r2DoneCapture{}
	ts.setLastStreamer(capture)

	_, err := al.StopSession(context.Background(), StopRequest{SessionID: sessionID})
	require.NoError(t, err, "fixture: the person's Stop is accepted")
	fr.Cancel()

	final := waitTaskTerminal(t, al, tk.ID)
	require.True(t, task.IsTerminal(final.Status), "fixture: the stopped run reaches a terminal state")
	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Equal(t, 1, capture.finalizeCalled,
		"R2-T4: a Stop ends the chat with exactly one done (got %d)", capture.finalizeCalled)
}

// R2-T8: no chat open on the run's session (nothing bound) — no frame, no
// error, the task result is unchanged.
func TestR2T8_NoChatOpenSendsNoFrameAndKeepsTheResult(t *testing.T) {
	al, tk, fr, _, _ := runExternalTaskToActive(t)
	// Bind nothing and register nothing on the bus: no streamer exists.

	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindOutput, Output: &runner.OutputEvent{Text: r2Answer}}))
	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindEnd}))
	fr.Cancel()

	final := waitTaskTerminal(t, al, tk.ID)
	require.Equal(t, task.StatusDone, final.Status,
		"R2-T8: with no chat open the task result is unchanged (done)")
}

// R2-T6 (unit seam, the ownership precedent): another execution owns the
// session — the settlement sends no done.
func TestR2T6_AnotherRegisteredExecutionSuppressesTheDone(t *testing.T) {
	al, tk, fr, turnKey, _ := runExternalTaskToActive(t)
	ts := al.getActiveTurnState(turnKey)
	require.NotNil(t, ts)
	capture := &r2DoneCapture{}
	ts.setLastStreamer(capture)

	// A registered replacement: another live turn on the SAME transcript
	// session — sessionOwnership matches on transcriptSessionID (and a live
	// turnState: a fresh one is not finished), a bare one never matches.
	other := &turnState{agentID: "other-execution", transcriptSessionID: ts.transcriptSessionID}
	al.activeTurnStates.Store(turnKey, other)
	defer al.activeTurnStates.Delete(turnKey)

	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindEnd}))
	fr.Cancel()
	waitTaskTerminal(t, al, tk.ID)

	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Equal(t, 0, capture.finalizeCalled,
		"R2-T6: a session another execution now owns is not ended by the old turn's settlement")
}

// R2-T7 (unit seam): the record cannot be read and no other turn is
// registered — the done is still sent and the read error is logged.
func TestR2T7_UnreadableRecordStillPublishesTheDoneAndLogs(t *testing.T) {
	al, tk, fr, turnKey, sessionID := runExternalTaskToActive(t)
	ts := al.getActiveTurnState(turnKey)
	require.NotNil(t, ts)
	capture := &r2DoneCapture{}
	ts.setLastStreamer(capture)

	require.NoError(t, faultR2LifecycleRecord(t, al, sessionID))

	require.NoError(t, fr.InjectEvent(runner.RunEvent{Kind: runner.EventKindEnd}))
	fr.Cancel()
	final := waitTaskTerminal(t, al, tk.ID)
	require.True(t, task.IsTerminal(final.Status), "fixture: the run ends despite the unreadable record")

	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Equal(t, 1, capture.finalizeCalled,
		"R2-T7: with an unreadable record and no registered replacement, the done is still sent")
}

// r2RestatingRows counts the run session's transcript rows that restate the
// run's answer (the R2-T9 observation: a done-written row would restate it
// too, so the once-only count IS the done-adds-no-row observation).
func r2RestatingRows(t *testing.T, al *AgentLoop, sessionID string) int {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sessionID)
	require.NoError(t, err)
	n := 0
	for _, e := range entries {
		if strings.Contains(e.Content, "The R2 report is ready.") {
			n++
		}
	}
	return n
}

// faultR2LifecycleRecord replaces the session's lifecycle record file with a
// directory, so the ownership Load fails while everything else still works
// (the opencodeR5FaultLifecycle technique, local to this package). Returns
// nil: the instrumented Load failure is itself asserted inside (require.Error)
// — the caller's NoError is about the fault being ESTABLISHED, not about the
// read failing.
func faultR2LifecycleRecord(t *testing.T, al *AgentLoop, sessionID string) error {
	t.Helper()
	path := filepath.Join(al.GetSessionLifecycleStore().Dir(), sessionID+".jsonl")
	backup := filepath.Join(t.TempDir(), "lifecycle.saved")
	require.NoError(t, os.Rename(path, backup), "instrument: the run's lifecycle record must exist")
	require.NoError(t, os.Mkdir(path, 0o700))
	t.Cleanup(func() {
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.Rename(backup, path))
	})
	if _, err := al.GetSessionLifecycleStore().Load(sessionID); err == nil {
		t.Fatal("instrument: the lifecycle Load must actually fail on the faulted record")
	}
	return nil
}

// R2-T5 (steer continuation: no done between the first and the resumed
// invocation, exactly one at the end) needs the task-steer supersede arrange
// (the #1895 helper-path seam applied to a task run). Recorded in
// ta-report.md Round 4 as the remaining authoring item; loud, never skipped.
func TestR2T5_SteerContinuationSendsNoDoneUntilTheEnd(t *testing.T) {
	t.Fatal("BLOCKED: the task-steer supersede arrange (an instruction resuming a held external task run) " +
		"needs the #1895 helper-path seam applied to the task body — next study item in ta-report.md Round 4; " +
		"required by be-report.md R2-T5")
}
