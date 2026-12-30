//go:build linux || darwin

package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	restartPhase2305 = "OMNIPUS_TEST_2305_RESTART_PHASE"
	restartDir2305   = "OMNIPUS_TEST_2305_RESTART_DIR"
	crashTest2305    = "TestRestart_WaitingTaskFailsWithReason_TwoCards"
	recurTest2305    = "TestRestart_OrdinaryStopKeepsNextRecurrenceWithoutACard"
	rootCall2305     = "crash-root-delete"
	leafCall2305     = "crash-leaf-write"
	leafFile2305     = "restart-approval-probe.txt"
	// Two minutes leave room for the full 70-second process shutdown and a
	// separate boot before the unchanged, next stored Calendar occurrence.
	restartRecurrenceRule2305 = "FREQ=MINUTELY;INTERVAL=2"
	restartRecurrenceStep2305 = 2 * time.Minute
)

// not-wire-format: private subprocess receipt derived from live and persisted state.
type restartReceipt2305 struct {
	PID         int      `json:"PID"`
	TaskID      string   `json:"TaskID"`
	TaskDir     string   `json:"TaskDir"`
	VictimID    string   `json:"VictimID"`
	RunID       string   `json:"RunID"`
	RunChat     string   `json:"RunChat"`
	HelperChat  string   `json:"HelperChat"`
	ApprovalIDs []string `json:"ApprovalIDs"`
	FirstAt     int64    `json:"FirstAt"`
}

// S-51(7): one physical crash test
// covers both old IDs and the reason. The helper asks first in time, so
// reversing precedence to use request chronology cannot pass.
func TestRestart_WaitingTaskFailsWithReason_TwoCards(t *testing.T) {
	switch phase := os.Getenv(restartPhase2305); phase {
	case "":
		dir := t.TempDir()
		before := stopRestartChild2305(t, dir, crashTest2305, syscall.SIGKILL)
		store := task.New(before.TaskDir)
		original, err := store.Get(before.TaskID)
		require.NoError(t, err)
		require.Equal(t, task.StatusInProgress, original.Status, "the process died without settling the waiting task")
		assertOpenOccurrence2305(t, store, before.TaskID, before.FirstAt, before.RunID)
		runRestartCheck2305(t, dir, crashTest2305)
	case "start":
		startTwoWaitingCalls2305(t, restartHomeDir2305(t))
	case "verify":
		verifyTwoCrashedCards2305(t, restartHomeDir2305(t))
	default:
		t.Fatalf("unexpected restart phase %q", phase)
	}
}

func startTwoWaitingCalls2305(t *testing.T, dir string) {
	t.Helper()
	startGate, gate := newL11263Latch(), newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Leaf))
	root.steps[0].wait = startGate.ch
	leaf := l11263Script(l11263Call(leafCall2305, "write_file", map[string]any{"path": leafFile2305, "content": "Approved fixture content\n"}))
	h, _ := bootRestartGateway2305(t, dir, root, leaf)
	victim := createRestartTask2305(t, h, "Only this disposable task is a delete target")
	root.mu.Lock()
	root.steps = append(root.steps, l11263ModelStep{
		call: l11263Call(rootCall2305, "delete_task", map[string]any{"task_id": victim}), wait: gate.ch,
	})
	root.mu.Unlock()
	id := createRestartTask2305(t, h, "Run the restart approval probe")
	at := armRestartRecurring2305(t, h, id, "FREQ=DAILY") // No second timed fire during restart assertions.
	chat := h.awaitTaskRunSession(t, id)
	// Use the existing persisted chat choice before any tool runs. This row
	// tests restart recovery, not whether the new task field is recognized.
	auto := false
	require.NoError(t, h.api.agentLoop.SetSessionAutoApprove(chat, &auto))
	startGate.release()
	leafCard := awaitTaskCard2305(t, h, leaf, leafCall2305, "write_file")
	awaitL11263Receipt2305(t, root, "delegate-"+l11263Leaf)
	helper := l11263DelegateSession(t, root, l11263Leaf)
	h.requireParent(t, helper, chat)
	require.NotEqual(t, helper, chat)
	require.Equal(t, helper, leafCard.SessionID)
	requireCrashPending2305(t, h, helper, leafCall2305, "write_file")
	gate.release()
	rootCard := awaitRestartCard2305(t, h, root, rootCall2305)
	require.Equal(t, chat, rootCard.SessionID)
	require.Equal(t, "delete_task", rootCard.ToolName)
	require.Equal(t, victim, rootCard.Args["task_id"])
	requireCrashPending2305(t, h, chat, rootCall2305, "delete_task")
	require.True(t, h.reg.isPending(leafCard.ApprovalID), "the earlier helper call must still be waiting when the root asks")
	require.Len(t, h.reg.pendingApprovals(), 2)
	require.NotEqual(t, leafCard.ApprovalID, rootCard.ApprovalID)
	requireCrashEffectsAbsent2305(t, h, victim)
	writeRestartReady2305(t, dir, h, id, at, func(m *restartReceipt2305) {
		m.VictimID, m.HelperChat = victim, helper
		m.ApprovalIDs = []string{leafCard.ApprovalID, rootCard.ApprovalID}
	})
	select {} // The owned parent sends actual SIGKILL; no Stop or graceful cleanup.
}

func verifyTwoCrashedCards2305(t *testing.T, dir string) {
	t.Helper()
	m := readRestartReady2305(t, dir)
	require.NotEqual(t, m.PID, os.Getpid(), "verification is a second process")
	gate := newL11263Latch()
	delegate := l11263Delegate(l11263Leaf)
	delegate.ID = "restart-fresh-delegate"
	root := l11263Script(delegate, l11263Claim())
	root.steps[1].wait = gate.ch
	worker := newRestartTaskScript2305(root, m)
	h, _ := bootRestartGateway2305(t, dir, worker, l11263Script())
	t.Cleanup(gate.release)
	current, err := h.api.taskStore.Get(m.TaskID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, current.Status)
	require.Zero(t, current.AttemptCount, "S-51: interruption of this first run consumes no attempt")
	runs, err := h.api.taskStore.ListRuns(m.TaskID)
	require.NoError(t, err)
	require.Len(t, runs, 1, "no automatic replay of this recurring occurrence")
	require.Equal(t, m.RunID, runs[0].RunID)
	require.Equal(t, task.StatusFailed, runs[0].Status)
	require.False(t, runs[0].IsOpen())
	require.Len(t, m.ApprovalIDs, 2)
	require.Empty(t, h.reg.pendingApprovals(), "neither old card may be pending after boot")
	for _, id := range m.ApprovalIDs {
		answerTaskCard2305(t, h, id, "allow_once", http.StatusNotFound)
	}
	requireCrashEffectsAbsent2305(t, h, m.VictimID)
	const want = `Omnipus restarted before this task was finished, so the task was stopped. Start it again to run it from the beginning. It was waiting for your approval to use "delete_task".`
	require.Equal(t, want, current.Result, "S-51: name only the first pending tool in chat order, not the earliest request by timestamp")

	h.startCalendar(t, m.TaskID)
	raw := requireToolReceipt2305(t, root, delegate.ID)
	var receipt gen.DelegateSessionResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &receipt), "the new run must really start a helper: %s", raw)
	newRun := awaitFreshRestartRun2305(t, h, m)
	worker.requireRunChat(t, newRun.SessionID)
	require.NotEmpty(t, receipt.SessionId)
	require.NotEqual(t, m.HelperChat, receipt.SessionId, "Run now must start a fresh helper")
	require.NotEqual(t, newRun.SessionID, receipt.SessionId, "the helper must have its own chat")
	h.requireParent(t, receipt.SessionId, newRun.SessionID)
	helper, err := h.api.agentLoop.GetSessionLifecycleStore().Load(receipt.SessionId)
	require.NoError(t, err)
	require.Equal(t, delegate.ID, helper.Origin.CallID, "the stored helper belongs to this post-boot delegate call")
	gate.release()
}

// A reconnect, notification, or recovered old turn must not consume the new
// run's script. Keep the actual transcript observed at the provider edge.
type restartTaskScript2305 struct {
	*l11263Provider
	before restartReceipt2305
	first  sync.Once
	chat   chan string
}

func newRestartTaskScript2305(script *l11263Provider, before restartReceipt2305) *restartTaskScript2305 {
	return &restartTaskScript2305{l11263Provider: script, before: before, chat: make(chan string, 1)}
}

func (p *restartTaskScript2305) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	sid := tools.ToolTranscriptSessionID(ctx)
	if tools.ToolRunningTaskID(ctx) != p.before.TaskID || sid == "" || sid == p.before.RunChat {
		return &providers.LLMResponse{Content: "Restart notification observed."}, nil
	}
	p.first.Do(func() { p.chat <- sid })
	return p.l11263Provider.Chat(ctx, msgs, defs, model, opts)
}

func (p *restartTaskScript2305) requireRunChat(t *testing.T, sid string) {
	t.Helper()
	select {
	case observed := <-p.chat:
		require.Equal(t, sid, observed, "the new persisted run drove the post-boot tool script")
	default:
		t.Fatal("the post-boot tool script never saw a fresh task chat")
	}
}

func awaitFreshRestartRun2305(t *testing.T, h *l11263Harness, before restartReceipt2305) task.TaskRun {
	t.Helper()
	var runs []task.TaskRun
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var err error
		runs, err = h.api.taskStore.ListRuns(before.TaskID)
		if !assert.NoError(c, err) || !assert.Len(c, runs, 2) {
			return
		}
		for _, r := range runs {
			if r.RunID != before.RunID {
				assert.NotEmpty(c, r.SessionID)
				return
			}
		}
		c.Errorf("there is no new persisted run for %s", before.TaskID)
	}, 10*time.Second, 10*time.Millisecond, "exactly one additional task run must be stored with a linked chat")
	old, fresh := separateRestartRuns2305(t, runs, before.RunID)
	require.False(t, old.IsOpen())
	require.Equal(t, before.RunChat, old.SessionID)
	require.Equal(t, task.RunKindManual, fresh.Kind, "starting again is a manual run, not a calendar replay")
	require.NotEmpty(t, fresh.SessionID)
	require.NotEqual(t, before.RunChat, fresh.SessionID, "starting again creates a fresh run chat")
	h.requireTaskOrigin(t, fresh.SessionID)
	meta, err := h.api.agentLoop.GetSessionStore().GetMeta(fresh.SessionID)
	require.NoError(t, err)
	require.Equal(t, before.TaskID, meta.TaskID)
	return fresh
}

// Unlike the crash row, the first model call is held without requesting any
// tool. The next recurrence must be the exact next Calendar instant, not a
// boot-time redo of the interrupted turn or a manual run.
func TestRestart_OrdinaryStopKeepsNextRecurrenceWithoutACard(t *testing.T) {
	switch phase := os.Getenv(restartPhase2305); phase {
	case "":
		dir := t.TempDir()
		before := stopRestartChild2305(t, dir, recurTest2305, syscall.SIGTERM)
		runRestartCheck2305(t, dir, recurTest2305)
		t.Logf("ordinary shutdown and next scheduled occurrence verified for %s", before.TaskID)
	case "start":
		dir := restartHomeDir2305(t)
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, syscall.SIGTERM)
		defer signal.Stop(stop)
		provider := newRestartHeldTask2305()
		h, shutdown := bootRestartGatewayWithDrain2305(t, dir, provider, nil, true)
		id := createRestartTask2305(t, h, "Keep the next planned execution")
		provider.taskID.Store(&id)
		at := armRestartRecurring2305(t, h, id, restartRecurrenceRule2305)
		opened := provider.awaitEntry(t, cancelTestTurnStartDeadline)
		requireNoRestartCards2305(t, h.reg)
		m := writeRestartReady2305(t, dir, h, id, at, nil)
		require.Equal(t, m.RunChat, opened.chat, "the held request belongs to the original run")
		current, err := h.api.taskStore.Get(id)
		require.NoError(t, err)
		next, ok := task.TriggerNextOccurrence(current.Trigger, at)
		require.True(t, ok, "the original schedule has a next date before any restart")
		require.Equal(t, time.UnixMilli(at).Add(restartRecurrenceStep2305).UnixMilli(), next)
		require.Equal(t, syscall.SIGTERM, <-stop, "the parent stops the whole process, not the task")
		require.EqualValues(t, 1, provider.inFlight.Load(), "the original model request is still open when SIGTERM arrives")
		require.EqualValues(t, 1, provider.calls.Load(), "the original model was called only once when SIGTERM arrives")
		t.Log("ordinary SIGTERM received while the original model request was open")
		shutdown()
		runs, err := h.api.taskStore.ListRuns(id)
		require.NoError(t, err)
		require.Len(t, runs, 1, "no second run may start during shutdown")
		require.Equal(t, m.RunID, runs[0].RunID)
	case "verify":
		verifyNextRecurrence2305(t, restartHomeDir2305(t))
	default:
		t.Fatalf("unexpected restart phase %q", phase)
	}
}

type restartModelEntry2305 struct {
	chat string
	at   time.Time
}

// Track only the task's calls. The main-chat restart notice can call this
// provider too; it is not a replay of the scheduled occurrence.
type restartHeldTask2305 struct {
	taskID   atomic.Pointer[string]
	calls    atomic.Int32
	inFlight atomic.Int32
	entered  chan restartModelEntry2305
}

func newRestartHeldTask2305() *restartHeldTask2305 {
	return &restartHeldTask2305{entered: make(chan restartModelEntry2305, 1)}
}

func (*restartHeldTask2305) GetDefaultModel() string { return "restart-held-task-fixture" }

func (p *restartHeldTask2305) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	id := p.taskID.Load()
	if id == nil || tools.ToolRunningTaskID(ctx) != *id {
		return &providers.LLMResponse{Content: "Restart notification observed."}, nil
	}
	p.inFlight.Add(1)
	defer p.inFlight.Add(-1)
	if p.calls.Add(1) == 1 {
		p.entered <- restartModelEntry2305{chat: tools.ToolTranscriptSessionID(ctx), at: time.Now()}
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (p *restartHeldTask2305) awaitEntry(t *testing.T, timeout time.Duration) restartModelEntry2305 {
	t.Helper()
	select {
	case entry := <-p.entered:
		return entry
	case <-time.After(timeout):
		t.Fatal("the real scheduler did not deliver the task to its held model")
		return restartModelEntry2305{}
	}
}

func requireRecoveredOrdinaryRun2305(t *testing.T, store *task.Store, m restartReceipt2305) {
	t.Helper()
	runs, err := store.ListRuns(m.TaskID)
	require.NoError(t, err)
	require.Len(t, runs, 1, "boot must not create another record of the old occurrence")
	old := runs[0]
	require.Equal(t, m.RunID, old.RunID)
	require.Equal(t, m.RunChat, old.SessionID)
	require.False(t, old.IsOpen(), "the restarted process must close the original run before the next date")
	require.Equal(t, task.StatusFailed, old.Status)
	require.Equal(t, task.RunKindScheduled, old.Kind)
	require.NotNil(t, old.OccurrenceMs)
	require.Equal(t, m.FirstAt, *old.OccurrenceMs)
	current, err := store.Get(m.TaskID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, current.Status)
	require.Zero(t, current.AttemptCount, "restart consumes no attempt")
	const reason = "Omnipus restarted before this task was finished, so the task was stopped. Start it again to run it from the beginning."
	require.Equal(t, reason, current.Result, "the task gives the base restart reason without naming an approval")
}

func verifyNextRecurrence2305(t *testing.T, dir string) {
	t.Helper()
	m := readRestartReady2305(t, dir)
	require.NotEqual(t, m.PID, os.Getpid(), "verification is a second process")
	next := time.UnixMilli(m.FirstAt).Add(restartRecurrenceStep2305)
	provider := newRestartHeldTask2305()
	provider.taskID.Store(&m.TaskID)
	h, _ := bootRestartGateway2305(t, dir, provider, nil)
	require.True(t, time.Now().Before(next), "instrument: reboot must finish before the next Calendar instant")
	requireRecoveredOrdinaryRun2305(t, h.api.taskStore, m)
	requireNoRestartCards2305(t, h.reg)
	require.Zero(t, provider.calls.Load(), "boot must not replay the prior occurrence")
	t.Log("new process recovered the original failed run before the next Calendar date")
	entry := provider.awaitEntry(t, time.Until(next)+cancelTestTurnStartDeadline)
	require.False(t, entry.at.Before(next), "the task's model was not called before the next date")
	require.EqualValues(t, 1, provider.calls.Load(), "only the next scheduled occurrence reaches the model")
	runs, err := h.api.taskStore.ListRuns(m.TaskID)
	require.NoError(t, err)
	require.Len(t, runs, 2)
	old, newer := separateRestartRuns2305(t, runs, m.RunID)
	require.False(t, old.IsOpen())
	require.Equal(t, task.RunKindScheduled, newer.Kind)
	require.Equal(t, task.StatusInProgress, newer.Status)
	require.True(t, newer.IsOpen(), "the new execution is held in the real turn, not a skipped row")
	require.NotNil(t, newer.OccurrenceMs)
	require.Equal(t, next.UnixMilli(), *newer.OccurrenceMs, "neither a rerun of the previous occurrence nor a later occurrence counts")
	started, err := time.Parse(time.RFC3339, newer.StartedAt)
	require.NoError(t, err)
	require.False(t, started.Before(next), "a boot-time run labeled with a future occurrence is not a timed delivery")
	require.NotEmpty(t, newer.SessionID)
	require.NotEqual(t, m.RunChat, newer.SessionID)
	require.Equal(t, newer.SessionID, entry.chat, "the fresh run's chat made the only model request")
	requireNoRestartCards2305(t, h.reg)
	t.Log("one fresh run reached the model at the original next Calendar date, without a card")
}

func restartHomeDir2305(t *testing.T) string {
	t.Helper()
	dir := os.Getenv(restartDir2305)
	require.True(t, filepath.IsAbs(dir), "child needs an absolute, test-owned directory")
	require.Equal(t, dir, os.Getenv("TMPDIR"), "child scratch is contained in the test directory")
	return dir
}

func restartCommand2305(ctx context.Context, dir, testName, phase string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+regexp.QuoteMeta(testName)+"$", "-test.v", "-test.count=1", "-test.timeout=3m") // #nosec G204 -- owned test-binary self-exec, no shell
	cmd.Env = []string{restartPhase2305 + "=" + phase, restartDir2305 + "=" + dir, "HOME=" + dir, "TMPDIR=" + dir}
	return cmd
}

func stopRestartChild2305(t *testing.T, dir, testName string, sig syscall.Signal) restartReceipt2305 {
	t.Helper()
	budget := 55 * time.Second
	if sig == syscall.SIGTERM {
		// Allow the real shutdown budget after receipt, without crossing the next date.
		budget = 25*time.Second + omnipusShutdownTimeout + 5*time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	cmd := restartCommand2305(ctx, dir, testName, "start")
	log, err := os.Create(filepath.Join(dir, "start-process.log"))
	require.NoError(t, err)
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	require.NoError(t, cmd.Start())
	joined := false
	defer func() {
		if !joined {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			output, readErr := os.ReadFile(log.Name())
			t.Logf("initial process log (read error %v):\n%s", readErr, output)
		}
	}()
	require.Eventually(t, func() bool {
		_, statErr := os.Stat(filepath.Join(dir, "ready.json"))
		return statErr == nil
	}, 25*time.Second, 10*time.Millisecond, "initial process never established a real running fixture; see child log")
	m := readRestartReady2305(t, dir)
	require.Equal(t, cmd.Process.Pid, m.PID, "the receipt must belong to this owned process")
	require.NoError(t, cmd.Process.Signal(sig))
	waitErr := cmd.Wait()
	joined = true
	output, err := os.ReadFile(log.Name())
	require.NoError(t, err)
	if sig == syscall.SIGTERM {
		require.NoError(t, waitErr, "SIGTERM must take the graceful path and exit normally:\n%s", output)
		require.Contains(t, string(output), "ordinary SIGTERM received while the original model request was open")
		require.Contains(t, string(output), "shutdown: complete")
		require.Contains(t, string(output), "--- PASS: "+testName+" (", "the child had to finish the shutdown assertions")
		t.Log("ordinary SIGTERM: model request open at signal; shutdown completed; process exit 0")
	} else {
		var exitErr *exec.ExitError
		require.ErrorAs(t, waitErr, &exitErr, "the owned child must really die from SIGKILL:\n%s", output)
		status, ok := exitErr.Sys().(syscall.WaitStatus)
		require.True(t, ok && status.Signaled(), "normal exit or in-process Stop is not a crash")
		require.Equal(t, syscall.SIGKILL, status.Signal())
	}
	return m
}

func runRestartCheck2305(t *testing.T, dir, testName string) {
	t.Helper()
	budget := 100 * time.Second
	if testName == recurTest2305 {
		budget = restartRecurrenceStep2305 + 30*time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	output, err := restartCommand2305(ctx, dir, testName, "verify").CombinedOutput()
	require.NoError(t, err, "post-restart assertions failed:\n%s", output)
	require.Contains(t, string(output), "--- PASS: "+testName+" (", "zero exit without the named test is not a result")
	if testName == recurTest2305 {
		t.Log("new process verified both recovery before the next date and exactly one on-time fresh run")
	}
}

func bootRestartGateway2305(t *testing.T, dir string, worker, leaf providers.LLMProvider) (*l11263Harness, func()) {
	t.Helper()
	return bootRestartGatewayWithDrain2305(t, dir, worker, leaf, false)
}

func bootRestartGatewayWithDrain2305(t *testing.T, dir string, worker, leaf providers.LLMProvider, fullDrain bool) (*l11263Harness, func()) {
	t.Helper()
	home := filepath.Join(dir, "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	t.Setenv(config.EnvHome, home)
	cfg := &config.Config{
		Gateway:  config.GatewayConfig{Host: "127.0.0.1", Port: 0},
		Planning: config.PlanningConfig{GoalMaxRounds: 1, TaskMaxAttempts: 1},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{Home: filepath.Join(home, "agents"),
			DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096, MaxToolIterations: 10}},
		Sandbox: config.DefaultConfig().Sandbox,
	}
	for _, id := range []string{l11263Agent, l11263Leaf} {
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: id, Name: id, Type: config.AgentTypeCustom})
	}
	for name, policy := range map[string]string{"delegate": "allow", "delete_task": "ask", "write_file": "ask", "goal_claim": "allow"} {
		cfg.Sandbox.ToolPolicies[name] = policy
	}
	offerToolLevels(cfg, "delegate", "delete_task", "write_file", "goal_claim")
	ensureTestWorkspaceMembership(t, cfg)
	seedDefaultDelegationGraph(t, testHarnessAgentIDs(cfg))
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	fallback := l11263Script()
	al, err := agent.NewAgentLoop(cfg, mb, fallback)
	require.NoError(t, err)
	for id, p := range map[string]providers.LLMProvider{l11263Agent: worker, l11263Leaf: leaf} {
		inst, ok := al.GetRegistry().GetAgent(id)
		require.True(t, ok, "fixture agent %s", id)
		if p != nil {
			inst.Provider = p
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	running, err := setupAndStartServices(ctx, cfg, credentials.SecretBundle{}, al, mb, home, newUnlockedStore(t, home),
		&SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
	require.NoError(t, err, "physical gateway service boot must complete")
	t.Cleanup(cancel)
	runCtx, stopRun := context.WithCancel(ctx)
	loopDone := make(chan error, 1)
	go func() { loopDone <- al.Run(runCtx) }()
	stopped := false
	shutdown := func() {
		if stopped {
			return
		}
		stopped = true
		stopRun()
		if fullDrain {
			omnipusGracefulShutdown(running, al, fallback, cfg)
		} else {
			// Preserve the shorter cleanup for the crash row and the verifier.
			runGracefulShutdown(running, al, fallback, shutdownBudget{total: 15 * time.Second, margin: 10 * time.Second}, backgroundStopsOf(running))
		}
		select {
		case loopErr := <-loopDone:
			require.NoError(t, loopErr, "real agent loop must exit cleanly")
		case <-time.After(5 * time.Second):
			t.Error("agent loop did not exit after graceful shutdown")
		}
	}
	t.Cleanup(shutdown)
	require.NotNil(t, running.TaskTrigger)
	api := running.restAPIRef
	require.NotNil(t, api)
	require.NotNil(t, api.approvalReg)
	workDir, err := workspace.EnsureWorkDir(home, testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	return &l11263Harness{api: api, reg: api.approvalReg, workDir: workDir}, shutdown
}

func createRestartTask2305(t *testing.T, h *l11263Harness, title string) string {
	t.Helper()
	owner := task.CriterionAuthor{Kind: task.AuthorKindUser, ID: "fixture-person"}
	tk := &task.Task{Title: title, Prompt: title, Action: task.ActionLLM, AgentID: l11263Agent,
		WorkspaceID: testHarnessWorkspaceMembershipID, Status: task.StatusInbox,
		Criteria: []task.AcceptanceCriterion{{Kind: task.KindProse, Text: "Record the fixture work.", Author: owner}}}
	require.NoError(t, h.api.taskStore.Create(tk))
	dod := []task.AcceptanceCriterion{{Kind: task.KindProse, Text: "The fixture has a recorded result.", Author: owner}}
	require.NoError(t, h.api.syncTaskGoalRecord(tk, true, dod, true))
	return tk.ID
}

func armRestartRecurring2305(t *testing.T, h *l11263Harness, id, rule string) int64 {
	t.Helper()
	at := time.Now().Add(4 * time.Second).Truncate(time.Second).UnixMilli() // Future, whole-second RRULE anchor.
	// Use the person-side PATCH to persist and register the recurring trigger.
	response := patchTask(t, h.api, id, `{"trigger":{"type":"recurring","config":{"rrule":`+strconv.Quote(rule)+`,"dtstart_ms":`+strconv.FormatInt(at, 10)+`,"tz":"UTC"}}}`)
	require.Equal(t, http.StatusOK, response.Code, "register Calendar trigger: %s", response.Body.String())
	return at
}

func awaitRestartCard2305(t *testing.T, h *l11263Harness, actor *l11263Provider, callID string) *approvalEntry {
	t.Helper()
	var found *approvalEntry
	require.Eventually(t, func() bool {
		for _, e := range h.reg.pendingApprovals() {
			if e.ToolCallID == callID {
				found = e
				return true
			}
		}
		_, completed := actor.result(callID)
		return completed
	}, cancelTestTurnStartDeadline, 10*time.Millisecond, "the real root call neither asked nor returned")
	result, completed := actor.result(callID)
	require.False(t, completed, "call %s returned without waiting: %s", callID, result)
	require.NotNil(t, found)
	return found
}

func requireCrashPending2305(t *testing.T, h *l11263Harness, sid, callID, tool string) {
	t.Helper()
	entries, err := h.api.agentLoop.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	var calls []session.ToolCall
	for _, row := range entries {
		for _, call := range row.ToolCalls {
			if string(call.ID) == callID {
				calls = append(calls, call)
			}
		}
	}
	require.Len(t, calls, 1, "the real acting chat must store the pending call before SIGKILL: %s", tool)
	require.Equal(t, tool, calls[0].Tool)
	require.Equal(t, "pending", calls[0].Status)
}

func requireNoRestartCards2305(t *testing.T, reg *approvalRegistryV2) {
	t.Helper()
	reg.mu.Lock()
	count := len(reg.entries)
	reg.mu.Unlock()
	require.Zero(t, count, "the held model must never cause an approval, even a settled one")
}

func readRestartReady2305(t *testing.T, dir string) restartReceipt2305 {
	t.Helper()
	var m restartReceipt2305
	raw, err := os.ReadFile(filepath.Join(dir, "ready.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &m))
	require.Equal(t, filepath.Join(dir, "home", "tasks"), m.TaskDir, "receipt must refer to the private task store")
	return m
}

func writeRestartReady2305(t *testing.T, dir string, h *l11263Harness, id string, at int64, attach func(*restartReceipt2305)) restartReceipt2305 {
	t.Helper()
	store := h.api.taskStore
	current, err := store.Get(id)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, current.Status)
	run := assertOpenOccurrence2305(t, store, id, at, "")
	require.Equal(t, current.SessionID, run.SessionID)
	m := restartReceipt2305{PID: os.Getpid(), TaskID: id, TaskDir: store.Dir(), RunID: run.RunID,
		RunChat: run.SessionID, FirstAt: at}
	if attach != nil {
		attach(&m)
	}
	t8WriteReplayReceipt(t, filepath.Join(dir, "ready.json"), m)
	return m
}

func assertOpenOccurrence2305(t *testing.T, store *task.Store, id string, at int64, runID string) task.TaskRun {
	t.Helper()
	runs, err := store.ListRuns(id)
	require.NoError(t, err)
	require.Len(t, runs, 1, "exactly one original execution, not a skipped occurrence")
	run := runs[0]
	if runID != "" {
		require.Equal(t, runID, run.RunID, "after crash, the same original run remains open on disk")
	}
	require.NotEmpty(t, run.RunID)
	require.NotEmpty(t, run.SessionID)
	require.Equal(t, task.RunKindScheduled, run.Kind)
	require.Equal(t, task.StatusInProgress, run.Status)
	require.True(t, run.IsOpen(), "the original run must be genuinely active at the interruption")
	require.NotNil(t, run.OccurrenceMs)
	require.Equal(t, at, *run.OccurrenceMs)
	return run
}

func separateRestartRuns2305(t *testing.T, runs []task.TaskRun, original string) (task.TaskRun, task.TaskRun) {
	t.Helper()
	require.Len(t, runs, 2)
	if runs[1].RunID == original {
		runs[0], runs[1] = runs[1], runs[0]
	}
	require.Equal(t, original, runs[0].RunID, "original occurrence retained")
	require.NotEmpty(t, runs[1].RunID)
	require.NotEqual(t, original, runs[1].RunID, "next occurrence must have a new run identity")
	return runs[0], runs[1]
}

func requireCrashEffectsAbsent2305(t *testing.T, h *l11263Harness, victim string) {
	t.Helper()
	_, err := h.api.taskStore.Get(victim)
	require.NoError(t, err, "unapproved delete must leave the fixture task alone")
	_, err = os.Stat(filepath.Join(h.workDir, leafFile2305))
	require.ErrorIs(t, err, os.ErrNotExist, "unapproved helper write must leave no fixture file")
}
