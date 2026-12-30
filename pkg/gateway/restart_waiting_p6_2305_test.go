//go:build (linux || darwin) && goolm && stdjson

package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	p62305TaskID    = "s51-restart-2305"
	p62305Victim    = "s51-victim-2305"
	p62305Worker    = "s51-worker"
	p62305CallID    = "s51-delete-call"
	p62305Reason    = "Omnipus restarted before this task was finished, so the task was stopped. Start it again to run it from the beginning."
	p62305Waiting   = ` It was waiting for your approval to use "delete_task".`
	p62305OldReason = "interrupted: gateway restarted while task was running"
)

// #2305 row 13 / S-51: package 6 alone. Cross a physical process boundary;
// the transcript inputs are saved before the crash, not injected into recovery.
func TestP62305RestartTaskReasonWithoutPackage5(t *testing.T) {
	p62305RestartCases(t, []string{"once_legacy_reason", "once_new_reason_with_suffix", "crash_no_pending", "crash_helper_pending", "crash_running_shell"}, false)
}

// The five end-to-end live-card cases are due WITH package 5. No Yes is sent
// to the live process; a Yes for the fresh process's stale ID must return 404.
func TestP62305RestartWaitingTaskDueWithPackage5(t *testing.T) {
	p62305RestartCases(t, []string{"recurring_crash", "recurring_shutdown", "once_crash", "once_shutdown", "once_person_stop"}, true)
}

func p62305RestartCases(t *testing.T, rows []string, liveCard bool) {
	t.Helper()
	if mode := os.Getenv("OMNIPUS_P62305_TEST_MODE"); mode != "" {
		dir := os.Getenv("OMNIPUS_P62305_TEST_DIR")
		require.NotEmpty(t, dir)
		row := os.Getenv("OMNIPUS_P62305_TEST_ROW")
		require.Contains(t, rows, row, "subprocess must run the same package split")
		switch mode {
		case "run":
			p62305Run(t, dir, row, liveCard)
		case "reboot":
			p62305Reboot(t, dir, row)
		default:
			t.Fatalf("unexpected isolated subprocess phase %q", mode)
		}
		return
	}
	rootTest := t.Name()
	for _, row := range rows {
		t.Run(row, func(t *testing.T) {
			dir := t.TempDir()
			p62305StopProcess(t, dir, row, rootTest)
			out, err := p62305Child(t, dir, row, "reboot", rootTest).CombinedOutput()
			t.Logf("fresh boot child:\n%s", out)
			require.NoError(t, err, "fresh process must satisfy S-51")
			require.Contains(t, string(out), "--- PASS: "+rootTest+" (", "instrument: child ran the intended test")
		})
	}
}

// not-wire-format: private subprocess receipt, not a gateway response.
// Keep the existing keys explicit for the writers and reader of ready.json.
type p62305Receipt struct {
	PID        int    `json:"PID"`
	Attempts   int    `json:"Attempts"`
	RunID      string `json:"RunID"`
	SessionID  string `json:"SessionID"`
	TaskDir    string `json:"TaskDir"`
	ApprovalID string `json:"ApprovalID"`
}

func p62305Boot(t *testing.T, dir string, provider providers.LLMProvider) (*agent.AgentLoop, *services) {
	t.Helper()
	home := filepath.Join(dir, "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	t.Setenv("HOME", home)
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	cfg := config.DefaultConfig()
	cfg.Gateway.Host, cfg.Gateway.Port = "127.0.0.1", 0
	cfg.Planning.GoalMaxRounds, cfg.Planning.TaskMaxAttempts = 1, 1
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "test-model"}
	cfg.Agents.List = []config.AgentConfig{{ID: p62305Worker, Name: "S51 fixture worker", Type: config.AgentTypeCustom}}
	cfg.Sandbox.AutoApprove, cfg.Sandbox.AuditLog = true, true
	cfg.Sandbox.ToolPolicies["delete_task"], cfg.Sandbox.ToolPolicies["write_file"] = "ask", "allow"
	offerToolLevels(cfg, "delete_task", "write_file", "goal_claim")
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	al := mustAgentLoop(t, cfg, mb, provider)
	rs, err := setupAndStartServices(context.Background(), cfg, credentials.SecretBundle{}, al, mb, home,
		newUnlockedStore(t, home), &SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
	require.NoError(t, err, "instrument: gateway startup")
	t.Cleanup(func() { t8StopServicesOnce(rs) })
	require.NotNil(t, rs.TaskTrigger)
	require.NotNil(t, rs.restAPIRef.approvalReg)
	return al, rs
}

func p62305PrefixStep() providers.ToolCall {
	return l11263Call("s51-first-step", "write_file", map[string]any{"path": "s51-step.txt", "content": "S51 first step", "overwrite": true})
}

func p62305PrepareTask(t *testing.T, al *agent.AgentLoop, rs *services, row string) {
	t.Helper()
	store := agent.GetTaskStore(al)
	pending := &task.Task{ID: p62305TaskID, Title: "S51 restart task", Prompt: "Run the two fixture steps.",
		Action: task.ActionLLM, AgentID: p62305Worker, WorkspaceID: testHarnessWorkspaceMembershipID, Status: task.StatusInbox,
		Criteria: []task.AcceptanceCriterion{{Kind: task.KindProse, Text: "Record the first step.", Author: task.CriterionAuthor{Kind: task.AuthorKindUser, ID: "fixture-person"}}}}
	require.NoError(t, store.Create(pending))
	victim := &task.Task{ID: p62305Victim, Title: "S51 deletion target sentinel", Action: task.ActionLLM,
		AgentID: p62305Worker, WorkspaceID: testHarnessWorkspaceMembershipID, Status: task.StatusInbox}
	require.NoError(t, store.Create(victim))
	require.NoError(t, rs.restAPIRef.syncTaskGoalRecord(pending, true, pending.Criteria, true))
	// Use a genuine future fire, then dispatch only after the real time edge.
	at := time.Now().Truncate(time.Second).Add(2 * time.Second).UnixMilli()
	trigger := &task.Trigger{Type: task.TriggerOnce, Config: task.TriggerConfig{AtMs: &at}}
	if !strings.HasPrefix(row, "once_") {
		rule, tz := "FREQ=DAILY", "UTC"
		trigger = &task.Trigger{Type: task.TriggerRecurring, Config: task.TriggerConfig{DtstartMs: &at, Rrule: &rule, Tz: &tz}}
	}
	updated, err := store.Update(p62305TaskID, task.Patch{Trigger: &trigger})
	require.NoError(t, err)
	rs.TaskTrigger.OnTaskUpserted(updated)
	require.Eventually(t, func() bool { return time.Now().UnixMilli() >= at }, cancelTestTurnStartDeadline, 5*time.Millisecond)
	rs.TaskTrigger.RunDueJobs(time.Now())
	rs.TaskTrigger.WaitForLane()
}

// In the P6-only rows, block the model edge after the real first tool result
// until cancellation. A countdown must not end the task ahead of the crash.
// The subprocess deadline still bounds the fixture if it never reaches ready.
type p62305HoldingProvider struct{ *l11263Provider }

func (p p62305HoldingProvider) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	response, err := p.l11263Provider.Chat(ctx, msgs, defs, model, opts)
	if err != nil || len(response.ToolCalls) != 0 {
		return response, err
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func p62305Run(t *testing.T, dir, row string, liveCard bool) {
	t.Helper()
	stopping, unregister := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer unregister()
	withoutLiveCard := !liveCard
	script := l11263Script(p62305PrefixStep(), l11263Call(p62305CallID, "delete_task", map[string]any{"task_id": p62305Victim}))
	var provider providers.LLMProvider = script
	if withoutLiveCard {
		script = l11263Script(p62305PrefixStep())
		provider = p62305HoldingProvider{script}
	}
	al, rs := p62305Boot(t, dir, provider)
	store := agent.GetTaskStore(al)
	p62305PrepareTask(t, al, rs, row)
	var entry *approvalEntry
	var settledText string
	ready := func() bool {
		if withoutLiveCard {
			_, observed := script.result("s51-first-step")
			return observed
		}
		if result, alreadySettled := script.result(p62305CallID); alreadySettled {
			settledText = result
			return true // fail immediately below: this is not a pending card
		}
		for _, p := range rs.restAPIRef.approvalReg.pendingApprovals() {
			if p.ToolCallID == p62305CallID {
				entry = p
				return true
			}
		}
		return false
	}
	require.Eventually(t, ready, cancelTestTurnStartDeadline, 10*time.Millisecond, "instrument: scheduled turn must reach its model hold or pending card (live-card row: %t)", liveCard)
	first, ok := script.result("s51-first-step")
	require.True(t, ok)
	require.Contains(t, first, "File written: s51-step.txt")
	current, err := store.Get(p62305TaskID)
	require.NoError(t, err)
	p62305SeedCrashTranscript(t, al, row, current.SessionID)
	if !withoutLiveCard {
		require.NotNil(t, entry, "BLOCKED: scheduled delete_task must wait, not settle before restart — required by #2305 S-23/S-51 (package 5); actual result: %s", settledText)
		require.Equal(t, "delete_task", entry.ToolName)
		require.Equal(t, p62305Victim, entry.Args["task_id"])
		require.Equal(t, current.SessionID, entry.SessionID)
		// Confirm the pending state is durable BEFORE stopping the process.
		require.Eventually(t, func() bool {
			entries, readErr := al.GetSessionStore().ReadTranscript(entry.SessionID)
			if readErr != nil {
				return false
			}
			for _, e := range entries {
				for _, c := range e.ToolCalls {
					if c.ID == p62305CallID && c.Tool == "delete_task" && c.Status == "pending" {
						return true
					}
				}
			}
			return false
		}, cancelTestTurnStartDeadline, 10*time.Millisecond, "pending tool name must be on disk before the cut")
	}
	require.Equal(t, task.StatusInProgress, current.Status)
	runs, err := store.ListRuns(p62305TaskID)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Nil(t, runs[0].EndedAt)
	require.Equal(t, task.RunKindScheduled, runs[0].Kind)
	_, err = store.Get(p62305Victim)
	require.NoError(t, err, "nothing has been deleted while waiting")
	receipt := p62305Receipt{PID: os.Getpid(), Attempts: current.AttemptCount, RunID: runs[0].RunID, SessionID: current.SessionID, TaskDir: store.Dir()}
	if entry != nil {
		receipt.ApprovalID = entry.ApprovalID
	}
	if row == "once_person_stop" {
		p62305Post(t, rs.restAPIRef, p62305TaskID, "stop", http.StatusOK)
	}
	t8WriteReplayReceipt(t, filepath.Join(dir, "ready.json"), receipt)
	<-stopping.Done() // SIGKILL never reaches this point; SIGTERM is an ordinary shutdown.

	t8StoppedServices.Store(rs, struct{}{}) // this stop is the only one; the cleanup must not repeat it
	runGracefulShutdown(rs, al, provider, shutdownBudget{total: 15 * time.Second, margin: 5 * time.Second}, backgroundStopsOf(rs))
}

// Reproduce just the durable crash input described in §4 point 1. No fake
// recovery function, approval ID or live shell command is used here. The task
// is running for real; the helper case also creates and dispatches a real child.
func p62305SeedCrashTranscript(t *testing.T, al *agent.AgentLoop, row, root string) {
	t.Helper()
	if row != "crash_helper_pending" && row != "crash_running_shell" {
		return
	}
	require.NotEmpty(t, root)
	store := al.GetSessionStore()
	require.NotNil(t, store)
	read := func(id string) []session.ToolCall {
		t.Helper()
		entries, err := store.ReadTranscript(id)
		require.NoError(t, err)
		var all []session.ToolCall
		for _, entry := range entries {
			all = append(all, entry.ToolCalls...)
		}
		return all
	}
	const callID = "s51-durable-crash-input"
	acting, tool, status := root, "bash", "running"
	if row == "crash_helper_pending" {
		launcher := agent.NewSteerLauncher(al)
		res, err := launcher.Launch(context.Background(), steer.LaunchRequest{
			SteeringSessionID: root, TargetAgentID: p62305Worker, Task: "Remain in this isolated helper turn.",
			Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "s51-durable-helper"},
		})
		require.NoError(t, err)
		acting, tool, status = res.SessionID, "delete_task", "pending"
		require.NotEqual(t, root, acting)
		meta, err := store.GetMeta(acting)
		require.NoError(t, err)
		require.Equal(t, root, meta.ParentSessionID, "the actual persisted edge leads to this task")
		dispatched, err := launcher.Dispatch(context.Background(), acting, res.Generation)
		require.NoError(t, err)
		require.Equal(t, steer.DispatchRunning, dispatched.State, "instrument: child admission ran rather than queued")
		require.Eventually(t, func() bool {
			rec, err := al.GetSessionLifecycleStore().Load(acting)
			return err == nil && rec.State == session.LifecycleRunning
		}, cancelTestTurnStartDeadline, 10*time.Millisecond, "helper must actually be running before the crash")
	}
	for _, c := range read(root) {
		require.NotEqual(t, "pending", c.Status, "root has no pending call that could satisfy the helper oracle")
	}
	_, err := store.AppendTranscriptAddressed(acting, session.TranscriptEntry{
		ID: callID, Type: session.EntryTypeToolCall, AgentID: p62305Worker, Timestamp: time.Now(),
		ToolCalls: []session.ToolCall{{ID: callID, Tool: tool, Status: status}},
	})
	require.NoError(t, err)
	seen := false
	for _, c := range read(acting) {
		if c.ID == callID {
			require.Equal(t, tool, c.Tool)
			require.Equal(t, status, c.Status)
			seen = true
		}
	}
	require.True(t, seen, "the named input was read back from disk before SIGKILL")
}

func p62305Post(t *testing.T, api *restAPI, id, action string, status int) {
	t.Helper()
	w := httptest.NewRecorder()
	api.HandleTasks(w, withAdminRole(httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+id+"/"+action, strings.NewReader(`{}`))))
	require.Equal(t, status, w.Code, "%s on the real task route: %s", action, w.Body)
}

func p62305ReadReceipt(t *testing.T, dir string) p62305Receipt {
	t.Helper()
	var receipt p62305Receipt
	data, err := os.ReadFile(filepath.Join(dir, "ready.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &receipt))
	require.NotEmpty(t, receipt.TaskDir)
	return receipt
}

func p62305Reboot(t *testing.T, dir, row string) {
	t.Helper()
	before := p62305ReadReceipt(t, dir)
	require.NotEqual(t, before.PID, os.Getpid(), "instrument: different gateway process")
	wantsReplay := strings.HasPrefix(row, "once_") && row != "once_person_stop"
	wantsSuffix := row == "recurring_crash" || row == "once_crash" || row == "crash_helper_pending"
	want := p62305Reason
	if wantsSuffix {
		want += p62305Waiting
	}
	if marker := p62305ReplayMarker(row); marker != "" {
		want = marker
	}
	// Observe the boot-settled reason before an immediate once replay can
	// overwrite it. This hook only reads — it never reconciles the task.
	bootObserved := false
	SetBeforeStartSchedulersHookForTest(func(al *agent.AgentLoop) {
		bootObserved = true
		stored, err := agent.GetTaskStore(al).Get(p62305TaskID)
		require.NoError(t, err)
		assert.Equal(t, task.StatusFailed, stored.Status)
		assert.Equal(t, before.Attempts, stored.AttemptCount, "interruption doesn't spend an attempt")
		if row == "once_person_stop" {
			assert.Equal(t, task.CancelReasonStoppedByUser, stored.CancelReason)
			assert.NotContains(t, stored.Result, p62305Reason)
		} else {
			assert.Equal(t, want, stored.Result, "FR-031 exact reason at physical boot; an absent or settled card adds no suffix")
		}
	})
	defer SetBeforeStartSchedulersHookForTest(nil)
	provider := l11263Script(p62305PrefixStep(), l11263Claim())
	al, rs := p62305Boot(t, dir, provider)
	require.True(t, bootObserved)
	store := agent.GetTaskStore(al)
	if before.ApprovalID != "" {
		w := httptest.NewRecorder()
		rs.restAPIRef.HandleToolApprovals(w, withAdminRole(httptest.NewRequest(http.MethodPost, "/api/v1/tool-approvals/"+before.ApprovalID, strings.NewReader(`{"action":"allow_once"}`))))
		assert.Equal(t, http.StatusNotFound, w.Code, "answering the old card after restart must get 404: %s", w.Body)
	}
	rs.TaskTrigger.RunDueJobs(time.Now())
	rs.TaskTrigger.WaitForLane()
	if !wantsReplay && row != "once_person_stop" {
		runs, err := store.ListRuns(p62305TaskID)
		require.NoError(t, err)
		require.Len(t, runs, 1, "the interrupted recurring occurrence does not replay")
		if row == "crash_helper_pending" || row == "crash_running_shell" {
			// These fixtures isolate the crash transcript oracle. Run now is
			// exercised by the unseeded recurring rows, not by a revived helper.
			p62305AssertRuns(t, store, before, 1)
			p62305AssertVictimUnchanged(t, store)
			return
		}
		p62305Post(t, rs.restAPIRef, p62305TaskID, "runs", http.StatusAccepted)
	}
	if row == "once_person_stop" {
		rs.TaskTrigger.RunRecoverySweep()
		rs.TaskTrigger.WaitForLane()
		t8StopServicesOnce(rs)
		agent.GetTaskExecutor(al).Drain(10 * time.Second)
		p62305AssertRuns(t, store, before, 1)
		_, repeated := provider.result("s51-first-step")
		assert.False(t, repeated, "a person's Stop cannot become a boot replay")
	} else {
		require.Eventually(t, func() bool {
			runs, err := store.ListRuns(p62305TaskID)
			return err == nil && len(runs) == 2 && runs[0].EndedAt != nil && runs[1].EndedAt != nil
		}, cancelTestTurnStartDeadline, 10*time.Millisecond, "must settle exactly one fresh run")
		rs.TaskTrigger.RunDueJobs(time.Now())
		rs.TaskTrigger.WaitForLane()
		p62305AssertRuns(t, store, before, 2)
		first, didRun := provider.result("s51-first-step")
		assert.True(t, didRun, "fresh run must start from the first step")
		assert.Contains(t, first, "File written: s51-step.txt")
	}
	p62305AssertVictimUnchanged(t, store)
}

func p62305AssertVictimUnchanged(t *testing.T, store *task.Store) {
	t.Helper()
	victim, err := store.Get(p62305Victim)
	require.NoError(t, err, "the unapproved deletion must never have run")
	assert.Equal(t, "S51 deletion target sentinel", victim.Title)
}

func p62305AssertRuns(t *testing.T, store *task.Store, before p62305Receipt, count int) {
	t.Helper()
	runs, err := store.ListRuns(p62305TaskID)
	require.NoError(t, err)
	require.Len(t, runs, count)
	old := 0
	for _, run := range runs {
		require.NotNil(t, run.EndedAt)
		if run.RunID == before.RunID {
			old++
			assert.Equal(t, task.StatusFailed, run.Status)
			assert.Equal(t, before.SessionID, run.SessionID)
		}
	}
	assert.Equal(t, 1, old, "the abandoned run is preserved, not replaced by the retry")
}

func p62305Child(t *testing.T, dir, row, mode, rootTest string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+rootTest+"$", "-test.v", "-test.count=1")
	cmd.Dir = dir
	// Empty inherited environment: fixtures must not touch the operator's home
	// or use any configured provider, credential, service or session.
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir,
		"OMNIPUS_P62305_TEST_MODE=" + mode, "OMNIPUS_P62305_TEST_DIR=" + dir, "OMNIPUS_P62305_TEST_ROW=" + row}
	return cmd
}

func p62305StopProcess(t *testing.T, dir, row, rootTest string) {
	t.Helper()
	log, err := os.Create(filepath.Join(dir, "first-process.log"))
	require.NoError(t, err)
	defer log.Close()
	cmd := p62305Child(t, dir, row, "run", rootTest)
	cmd.Stdout, cmd.Stderr = log, log
	require.NoError(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	joined := false
	defer func() {
		if !joined {
			_ = cmd.Process.Kill()
			<-done
		}
		data, err := os.ReadFile(log.Name())
		if err != nil {
			t.Errorf("read child transcript: %v", err)
		} else {
			t.Logf("first boot child:\n%s", data)
		}
	}()
	ready := filepath.Join(dir, "ready.json")
	ticks := time.NewTicker(10 * time.Millisecond)
	defer ticks.Stop()
	deadline := time.NewTimer(cancelTestTurnStartDeadline + 3*time.Second) // child arms a real future fire first
	defer deadline.Stop()
	awaiting := true
	for awaiting {
		select {
		case err := <-done:
			joined = true
			t.Fatalf("first gateway exited before its live checkpoint (exit: %v); child log distinguishes setup failure from package-5 BLOCKED", err)
		case <-deadline.C:
			t.Fatal("first gateway did not publish its live task/card checkpoint")
		case <-ticks.C:
			_, err := os.Stat(ready)
			if err == nil {
				awaiting = false
			} else {
				require.ErrorIs(t, err, os.ErrNotExist)
			}
		}
	}
	before := p62305ReadReceipt(t, dir)
	require.Equal(t, cmd.Process.Pid, before.PID)
	ordinary := strings.HasSuffix(row, "_shutdown") || row == "once_person_stop"
	if ordinary {
		require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	} else {
		require.NoError(t, cmd.Process.Kill())
	}
	wait := <-done
	joined = true
	if ordinary {
		require.NoError(t, wait, "SIGTERM must take the graceful path")
	} else {
		var exit *exec.ExitError
		require.ErrorAs(t, wait, &exit)
		status, ok := exit.Sys().(syscall.WaitStatus)
		require.True(t, ok)
		require.True(t, status.Signaled())
		require.Equal(t, syscall.SIGKILL, status.Signal())
	}
	if marker := p62305ReplayMarker(row); marker != "" {
		// Compatibility input only: keep the actual started once job on disk,
		// but present the literal settled result to the next physical boot.
		store := task.New(before.TaskDir)
		tk, err := store.Get(p62305TaskID)
		require.NoError(t, err)
		require.Equal(t, task.StatusInProgress, tk.Status)
		failed := task.StatusFailed
		_, err = store.Update(p62305TaskID, task.Patch{Status: &failed, Result: &marker})
		require.NoError(t, err)
		require.NoError(t, store.CloseRun(p62305TaskID, before.RunID, failed, marker), "seed interrupted result for real run %s", before.RunID)
	}
}

func p62305ReplayMarker(row string) string {
	switch row {
	case "once_legacy_reason":
		return p62305OldReason
	case "once_new_reason_with_suffix":
		return p62305Reason + p62305Waiting
	default:
		return ""
	}
}
