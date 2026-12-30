package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	waitingRunPlaces2305     = 2
	waitingRunQueuedLine2305 = "Approved. The step starts as soon as a place is free."
	waitingRunDeadline2305   = 12 * time.Second
)

type waitingRunScript2305 struct {
	steps          []string
	announcesStart string
	afterFirstStep <-chan struct{}
	entered        chan struct{}
	release        chan struct{}
}

type waitingRunModel2305 struct {
	mu      sync.Mutex
	scripts map[string]waitingRunScript2305
	calls   map[string]int
	results chan string
}

func (*waitingRunModel2305) GetDefaultModel() string { return "scripted-model" }

func (m *waitingRunModel2305) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	taskID := tools.ToolRunningTaskID(ctx)
	id := tools.ToolTranscriptSessionID(ctx)
	m.mu.Lock()
	script, ok := m.scripts[id]
	if !ok {
		id = taskID
		script, ok = m.scripts[id]
	}
	n := m.calls[id]
	m.calls[id]++
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("no script for task or chat %q", id)
	}
	if n == 0 && script.announcesStart != "" {
		m.results <- script.announcesStart
	}
	if n == 0 && script.entered != nil {
		close(script.entered)
		select {
		case <-script.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if n > 0 && n <= len(script.steps) {
		step := script.steps[n-1]
		for _, msg := range msgs {
			if msg.Role == "tool" && msg.ToolCallID == step {
				m.results <- step
				break
			}
		}
	}
	if n == 1 && script.afterFirstStep != nil {
		select {
		case <-script.afterFirstStep:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if n < len(script.steps) {
		step := script.steps[n]
		args, err := json.Marshal(map[string]string{"path": step + ".txt", "content": step})
		if err != nil {
			return nil, err
		}
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{autoToolCall(step, "write_file", string(args))}}, nil
	}
	if n == len(script.steps) && id == taskID && taskID != "" {
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{autoToolCall("finish-"+id, "goal_claim", `{"status":"blocked","evidence":"The scripted work is over."}`)}}, nil
	}
	return &providers.LLMResponse{Content: "The scripted work is over."}, nil
}

func (m *waitingRunModel2305) set(id string, script waitingRunScript2305) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scripts[id] = script
	m.calls[id] = 0
}

type waitingRunWorld2305 struct {
	*att2181Fixture
	model   *waitingRunModel2305
	answers *taskApprovalAnswers2305
	work    string
}

func newWaitingRunWorld2305(t *testing.T) *waitingRunWorld2305 {
	t.Helper()
	f := newAtt2181Fixture(t, testutil.NewScenario(), func(cfg *config.Config) {
		cfg.Performance.MaxParallelAgents = waitingRunPlaces2305
	})
	m := &waitingRunModel2305{scripts: map[string]waitingRunScript2305{}, calls: map[string]int{}, results: make(chan string, 32)}
	for _, id := range []string{testDefaultAgentID, att2181HelperAgent} {
		inst, ok := f.al.GetRegistry().GetAgent(id)
		require.True(t, ok)
		inst.Provider = m
		cfg := inst.LoadToolPolicy()
		policies := make(map[string]config.ToolPolicy, len(cfg.GlobalPolicies))
		for name, policy := range cfg.GlobalPolicies {
			policies[name] = policy
		}
		policies["write_file"] = config.ToolPolicyAsk
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{GlobalPolicies: policies, Policies: cfg.Policies})
	}
	answers := newTaskApprovalAnswers2305(t)
	f.al.SetToolApprover(answers)
	work, err := workspace.SafeWorkDir(config.OmnipusHomeDir(), testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	t.Cleanup(func() {
		gate := f.al.steerAdmission()
		free := func() (int, int) {
			gate.mu.Lock()
			chat := gate.capLocked() - gate.runningLocked()
			gate.mu.Unlock()
			fresh := f.te.dispatchSema.Cap() - f.te.dispatchSema.InFlight()
			return chat, fresh
		}
		if !t.Failed() {
			require.Eventually(t, func() bool {
				chat, fresh := free()
				return chat == waitingRunPlaces2305 && fresh == waitingRunPlaces2305
			}, waitingRunDeadline2305, 10*time.Millisecond, "both pools must recover all their places")
		}
		chat, fresh := free()
		t.Logf("free places at end: shared chat=%d, fresh chat=%d", chat, fresh)
	})
	return &waitingRunWorld2305{att2181Fixture: f, model: m, answers: answers, work: work}
}

func (w *waitingRunWorld2305) useMain(t *testing.T) string {
	t.Helper()
	main, err := w.al.GetSessionStore().GetOrCreateMainSession(att2181Workspace, testDefaultAgentID)
	require.NoError(t, err)
	w.te.SetMainSessionResolver(&u6FakeMainResolver{elig: map[[2]string]string{
		{att2181Workspace, testDefaultAgentID}: main.ID,
	}})
	return main.ID
}

func (w *waitingRunWorld2305) newTask(t *testing.T, name string, script waitingRunScript2305) *task.Task {
	t.Helper()
	tk := createCheckedAgentTask2305(t, w.al, testDefaultAgentID, att2181Workspace, name)
	w.model.set(tk.ID, script)
	return tk
}

func (w *waitingRunWorld2305) start(t *testing.T, tk *task.Task) string {
	t.Helper()
	require.NoError(t, w.te.ExecuteTask(t.Context(), tk.ID, nil))
	return w.att2181RunSession(t, tk.ID)
}

func (w *waitingRunWorld2305) card(t *testing.T, id string) taskApprovalRequest2305 {
	t.Helper()
	req := awaitTaskApprovalRequest2305(t, w.answers)
	require.Equal(t, "write_file", req.ToolName)
	require.Equal(t, id, req.ToolCallID, "only the expected step asks")
	w.noWrite(t, id)
	return req
}

func (w *waitingRunWorld2305) noWrite(t *testing.T, step string) {
	t.Helper()
	_, err := os.Stat(filepath.Join(w.work, step+".txt"))
	require.ErrorIs(t, err, fs.ErrNotExist, "step %q must not have run", step)
}

func (w *waitingRunWorld2305) written(t *testing.T, step string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(w.work, step+".txt"))
	require.NoError(t, err, "step %q must write a real file", step)
	require.Equal(t, step, string(body))
}

func (w *waitingRunWorld2305) result(t *testing.T) string {
	t.Helper()
	select {
	case result := <-w.model.results:
		return result
	case <-time.After(waitingRunDeadline2305):
		t.Fatal("the model never received the step result")
		return ""
	}
}

func (w *waitingRunWorld2305) lineCount(sid string, exact string) (int, error) {
	entries, err := w.al.ResolveSessionStore(sid).ReadTranscript(sid)
	count := 0
	for _, entry := range entries {
		if entry.Content == exact {
			count++
		}
	}
	return count, err
}

func (w *waitingRunWorld2305) queued(t *testing.T, sid string) {
	t.Helper()
	require.Eventually(t, func() bool {
		n, err := w.lineCount(sid, waitingRunQueuedLine2305)
		return err == nil && n == 1
	}, waitingRunDeadline2305, 10*time.Millisecond, "busy chat must show the exact queued line once: %q", waitingRunQueuedLine2305)
}

func (w *waitingRunWorld2305) exactQueuedCount(t *testing.T, sid string, want int) {
	t.Helper()
	n, err := w.lineCount(sid, waitingRunQueuedLine2305)
	require.NoError(t, err)
	require.Equal(t, want, n, "queued notice count for run %q", sid)
}

func (w *waitingRunWorld2305) heldTask(t *testing.T, name string) (*task.Task, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	tk := w.newTask(t, name, waitingRunScript2305{entered: entered, release: release})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	t.Cleanup(finish)
	w.start(t, tk)
	select {
	case <-entered:
	case <-time.After(waitingRunDeadline2305):
		t.Fatalf("%q could not start while the cards waited", name)
	}
	return tk, finish
}

func (w *waitingRunWorld2305) helper(t *testing.T, parent, label string, script waitingRunScript2305, want steer.DispatchState) steer.LaunchResult {
	t.Helper()
	launcher := NewSteerLauncher(w.al)
	child, err := launcher.Launch(t.Context(), steer.LaunchRequest{
		SteeringSessionID: parent, TargetAgentID: att2181HelperAgent, Task: label,
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: label},
	})
	require.NoError(t, err)
	w.model.set(child.SessionID, script)
	dispatch, err := launcher.Dispatch(t.Context(), child.SessionID, child.Generation)
	require.NoError(t, err)
	require.Equal(t, want, dispatch.State, "helper %q admission", label)
	return child
}

func (w *waitingRunWorld2305) join(t *testing.T, tk *task.Task) task.TaskRun {
	t.Helper()
	run := waitForRunClosed(t, w.al, tk.ID, waitingRunDeadline2305)
	require.False(t, run.IsOpen(), "the run history must close")
	return run
}

// A place is lent while the card waits and reclaimed in answer order.
func TestWaitingRun_FreesPlaceAndQueuesAgain(t *testing.T) {
	t.Run("ordered-answers", func(t *testing.T) {
		w := newWaitingRunWorld2305(t)
		main := w.useMain(t)
		a := w.newTask(t, "First note", waitingRunScript2305{steps: []string{"note-a"}})
		sa := w.start(t, a)
		ca := w.card(t, "note-a")
		finishB := make(chan struct{})
		var onceB sync.Once
		endB := func() { onceB.Do(func() { close(finishB) }) }
		t.Cleanup(endB)
		b := w.newTask(t, "Second note", waitingRunScript2305{steps: []string{"note-b"}, afterFirstStep: finishB})
		sb := w.start(t, b)
		cb := w.card(t, "note-b")
		x, endX := w.heldTask(t, "Other task")
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		endY := func() { once.Do(func() { close(release) }) }
		t.Cleanup(endY)
		y := w.helper(t, main, "Chat helper", waitingRunScript2305{entered: entered, release: release}, steer.DispatchRunning)
		select {
		case <-entered:
		case <-time.After(waitingRunDeadline2305):
			t.Fatal("the chat helper must start while both cards wait")
		}
		later := w.helper(t, main, "Helper in the ordinary queue", waitingRunScript2305{announcesStart: "ordinary queue"}, steer.DispatchQueued)
		require.Equal(t, waitingRunPlaces2305, w.al.steerAdmission().activeCount(), "both places belong to other work")
		cb.answer <- true
		w.queued(t, sb)
		ca.answer <- true
		w.queued(t, sa)
		w.noWrite(t, "note-a")
		w.noWrite(t, "note-b")
		endX()
		require.Equal(t, "note-b", w.result(t), "the first answer must get the first freed place")
		w.written(t, "note-b")
		w.noWrite(t, "note-a")
		require.Equal(t, waitingRunPlaces2305, w.al.steerAdmission().activeCount(), "the answered run holds one place while the helper holds the other")
		endY()
		require.Equal(t, "note-a", w.result(t), "the later answer goes second")
		w.written(t, "note-a")
		endB()
		require.Equal(t, "ordinary queue", w.result(t), "new work starts after the answered runs have reclaimed their places")
		for _, tk := range []*task.Task{a, b, x} {
			w.join(t, tk)
		}
		waitForGeneration(t, w.al, y.SessionID, y.Generation)
		waitForGeneration(t, w.al, later.SessionID, later.Generation)
		w.exactQueuedCount(t, sa, 1)
		w.exactQueuedCount(t, sb, 1)
		require.Empty(t, w.model.results, "each approved call returns to the model once")
	})
	t.Run("free-place", func(t *testing.T) {
		w := newWaitingRunWorld2305(t)
		tk := w.newTask(t, "Note with room", waitingRunScript2305{steps: []string{"available"}})
		sid := w.start(t, tk)
		w.card(t, "available").answer <- true
		require.Equal(t, "available", w.result(t))
		w.join(t, tk)
		w.written(t, "available")
		w.exactQueuedCount(t, sid, 0)
	})
	t.Run("simultaneous-and-asks-again", waitingRunTwoAnswers2305)
	for _, tc := range []string{"one-bad-read", "two-bad-reads", "deleted"} {
		t.Run(tc, func(t *testing.T) { waitingRunTaskFile2305(t, tc) })
	}
	t.Run("unreadable-after-yes", waitingRunUnreadableAfterYes2305)
	t.Run("attempt-count-after-repair", waitingRunAttemptCountAfterRepair2305)
}

func waitingRunTwoAnswers2305(t *testing.T) {
	w := newWaitingRunWorld2305(t)
	w.useMain(t)
	a := w.newTask(t, "Two notes", waitingRunScript2305{steps: []string{"twice-a", "twice-b"}})
	sa := w.start(t, a)
	ca := w.card(t, "twice-a")
	b := w.newTask(t, "One note", waitingRunScript2305{steps: []string{"once"}})
	sb := w.start(t, b)
	cb := w.card(t, "once")
	childA := w.helper(t, sa, "First waiting helper", waitingRunScript2305{steps: []string{"helper-a"}}, steer.DispatchRunning)
	helperA := w.card(t, "helper-a")
	childB := w.helper(t, sa, "Second waiting helper", waitingRunScript2305{steps: []string{"helper-b"}}, steer.DispatchRunning)
	helperB := w.card(t, "helper-b")
	x, endX := w.heldTask(t, "Busy A")
	y, endY := w.heldTask(t, "Busy B")
	pulse := make(chan struct{})
	var answers sync.WaitGroup
	for _, req := range []taskApprovalRequest2305{ca, cb} {
		answers.Go(func() { <-pulse; req.answer <- true })
	}
	close(pulse)
	answers.Wait()
	w.queued(t, sa)
	w.queued(t, sb)
	w.noWrite(t, "twice-a")
	w.noWrite(t, "once")
	endX()
	endY()
	require.ElementsMatch(t, []string{"twice-a", "once"}, []string{w.result(t), w.result(t)}, "simultaneous answers may complete in either order")
	secondCard := w.card(t, "twice-b")
	helperA.answer <- true
	helperB.answer <- true
	require.ElementsMatch(t, []string{"helper-a", "helper-b"}, []string{w.result(t), w.result(t)})
	waitForGeneration(t, w.al, childA.SessionID, childA.Generation)
	waitForGeneration(t, w.al, childB.SessionID, childB.Generation)
	secondCard.answer <- true
	require.Equal(t, "twice-b", w.result(t))
	for _, tk := range []*task.Task{a, b, x, y} {
		w.join(t, tk)
	}
	for _, step := range []string{"twice-a", "twice-b", "once", "helper-a", "helper-b"} {
		w.written(t, step)
	}
	require.Empty(t, w.model.results, "no duplicate continuation")
}

func waitingRunTaskFile2305(t *testing.T, mode string) {
	w := newWaitingRunWorld2305(t)
	logPath := filepath.Join(t.TempDir(), "task-read.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	tk := w.newTask(t, "Note whose task record changes", waitingRunScript2305{steps: []string{"disk-check"}})
	sid := w.start(t, tk)
	card := w.card(t, "disk-check")
	path := filepath.Join(w.tasks.Dir(), tk.ID+".json")
	if mode == "deleted" {
		_, err := w.tasks.Delete(tk.ID)
		require.NoError(t, err)
		_, err = w.tasks.Get(tk.ID)
		require.ErrorIs(t, err, task.ErrNotFound)
		require.Eventually(t, func() bool {
			w.te.mu.Lock()
			defer w.te.mu.Unlock()
			return w.te.running[tk.ID] == nil
		}, waitingRunDeadline2305, 10*time.Millisecond, "deleted task must leave the wait without a person's answer")
		w.noWrite(t, "disk-check")
		return
	}
	backup := path + ".readable"
	require.NoError(t, os.Rename(path, backup))
	require.NoError(t, os.Mkdir(path, 0700))
	_, err := w.tasks.Get(tk.ID)
	require.Error(t, err, "fixture must really make the task file unreadable")
	require.NotErrorIs(t, err, task.ErrNotFound, "an unreadable file is not a deleted task")
	if mode == "one-bad-read" {
		require.Eventually(t, func() bool {
			body, readErr := os.ReadFile(logPath)
			return readErr == nil && strings.Contains(string(body), "the run reads it once more")
		}, waitingRunDeadline2305, 10*time.Millisecond, "the wait must notice the first failed read without ending")
		require.NoError(t, os.Rename(path, path+".unreadable"))
		require.NoError(t, os.Rename(backup, path))
		w.noWrite(t, "disk-check")
		card.answer <- true
		require.Equal(t, "disk-check", w.result(t))
		w.join(t, tk)
		w.written(t, "disk-check")
		return
	}
	run := w.join(t, tk)
	require.Equal(t, task.StatusFailed, run.Status)
	require.Contains(t, run.Result, "task record could not be re-read")
	entries, err := w.al.ResolveSessionStore(sid).ReadTranscript(sid)
	require.NoError(t, err)
	var reasons []string
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && strings.Contains(e.Content, "file that stores this task could not be read") {
			reasons = append(reasons, e.Content)
		}
	}
	require.Len(t, reasons, 1, "the run's chat explains the failed read once")
	w.noWrite(t, "disk-check")
}

// A Yes in the queue must not let an unreadable task start its step.
func waitingRunUnreadableAfterYes2305(t *testing.T) {
	w := newWaitingRunWorld2305(t)
	tk := w.newTask(t, "Note waiting for a place", waitingRunScript2305{steps: []string{"unreadable-after-yes"}})
	sid := w.start(t, tk)
	card := w.card(t, "unreadable-after-yes")
	a, endA := w.heldTask(t, "First occupied place")
	b, endB := w.heldTask(t, "Second occupied place")
	card.answer <- true
	w.queued(t, sid)
	w.noWrite(t, "unreadable-after-yes")
	changeWaitingRunFilePrefix2305(t, w, tk.ID, '{', '!')
	requireWaitingRunRecordUnreadable2305(t, w, tk.ID)

	run := w.join(t, tk)
	require.Equal(t, task.StatusFailed, run.Status, "a queued Yes must settle while both places are still occupied")
	require.Contains(t, run.Result, "task record could not be re-read")
	w.noWrite(t, "unreadable-after-yes")
	endA()
	endB()
	w.join(t, a)
	w.join(t, b)
	w.noWrite(t, "unreadable-after-yes")
}

// When a failed read ends a wait, the recovered task has not spent an attempt.
func waitingRunAttemptCountAfterRepair2305(t *testing.T) {
	w := newWaitingRunWorld2305(t)
	tk := w.newTask(t, "Note waiting for an answer", waitingRunScript2305{steps: []string{"attempt-after-repair"}})
	w.start(t, tk)
	w.card(t, "attempt-after-repair")
	before, err := w.tasks.Get(tk.ID)
	require.NoError(t, err)
	changeWaitingRunFilePrefix2305(t, w, tk.ID, '{', '!')
	requireWaitingRunRecordUnreadable2305(t, w, tk.ID)

	run := w.join(t, tk)
	require.Equal(t, task.StatusFailed, run.Status)
	require.Contains(t, run.Result, "task record could not be re-read")
	requireWaitingRunRecordUnreadable2305(t, w, tk.ID)
	// Repair only the damaged byte, so this cannot overwrite an attempt change.
	changeWaitingRunFilePrefix2305(t, w, tk.ID, '!', '{')
	after, err := w.tasks.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, before.AttemptCount, after.AttemptCount, "ending the approval wait must not spend an attempt")
	w.noWrite(t, "attempt-after-repair")
}

func changeWaitingRunFilePrefix2305(t *testing.T, w *waitingRunWorld2305, taskID string, from, to byte) {
	t.Helper()
	lock := task.TaskFileLock.Get(taskID)
	lock.Lock()
	defer lock.Unlock()
	path := filepath.Join(w.tasks.Dir(), taskID+".json")
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotEmpty(t, body)
	require.Equal(t, from, body[0], "the fixture may only change the opening byte")
	body[0] = to
	require.NoError(t, fileutil.WriteFileAtomic(path, body, 0600))
}

func requireWaitingRunRecordUnreadable2305(t *testing.T, w *waitingRunWorld2305, taskID string) {
	t.Helper()
	_, err := w.tasks.Get(taskID)
	require.Error(t, err, "the store must fail to read the damaged task record")
	require.NotErrorIs(t, err, task.ErrNotFound)
}
