//go:build linux || darwin

package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const placementRestartTest = "TestApprovalCardPlaceRestartUsesFreshCard"

// A restart ends the waiting run and removes its card. The next run asks with
// a new card in the same starting chat or in the run chat, depending on who
// starts it again.
func TestApprovalCardPlaceRestartUsesFreshCard(t *testing.T) {
	switch phase := os.Getenv(restartPhase2305); phase {
	case "":
		for _, starter := range []string{"chat", "board"} {
			t.Run(starter, func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), starter)
				require.NoError(t, os.Mkdir(dir, 0o700))
				before := stopRestartChild2305(t, dir, placementRestartTest, syscall.SIGKILL)
				stored, err := task.New(before.TaskDir).Get(before.TaskID)
				require.NoError(t, err)
				require.Equal(t, task.StatusInProgress, stored.Status, "the process stopped before answering the card")
				runRestartCheck2305(t, dir, placementRestartTest)
			})
		}
	case "start":
		startPlacementBeforeRestart(t, restartHomeDir2305(t))
	case "verify":
		verifyPlacementAfterRestart(t, restartHomeDir2305(t))
	default:
		t.Fatalf("unexpected process phase %q", phase)
	}
}

func startPlacementBeforeRestart(t *testing.T, dir string) {
	t.Helper()
	worker := l11263Script(l11263Write(), l11263Claim())
	h := bootPlacementProcess(t, dir, worker)
	id := createPlacementTask(t, h)
	chat := openPlacementChat(t, h, placementWorkspace)
	caller := l11263Script(placementRunCall(id))
	sendPlacementChat(t, h, caller, chat, placementWorkspace)
	run := placementRunFromReceipt(t, h, id, caller)
	entry := placementEntry(t, h, worker, "approval-write", "write_file", run)
	requireCrashPending2305(t, h, run, "approval-write", "write_file")
	h.awaitTurnSettled(t, chat)
	runs, err := h.api.taskStore.ListRuns(id)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.True(t, runs[0].IsOpen())
	require.Equal(t, run, runs[0].SessionID)
	t8WriteReplayReceipt(t, filepath.Join(dir, "ready.json"), restartReceipt2305{
		PID: os.Getpid(), TaskID: id, TaskDir: h.api.taskStore.Dir(),
		RunID: runs[0].RunID, RunChat: run, HelperChat: chat, ApprovalIDs: []string{entry.ApprovalID},
	})
	select {} // The test process waits for the parent to stop it without cleanup.
}

func verifyPlacementAfterRestart(t *testing.T, dir string) {
	t.Helper()
	before := readRestartReady2305(t, dir)
	require.NotEqual(t, before.PID, os.Getpid(), "the verification runs in a newly started process")
	require.Len(t, before.ApprovalIDs, 1)
	write := l11263Write()
	write.ID = "restart-fresh-placement-write"
	worker := l11263Script(write, l11263Claim())
	scoped := newRestartTaskScript2305(worker, before)
	h := bootPlacementProcess(t, dir, scoped)
	stored, err := h.api.taskStore.Get(before.TaskID)
	require.NoError(t, err)
	require.Equal(t, task.StatusFailed, stored.Status, "a waiting task cannot continue by itself after restart")
	runs, err := h.api.taskStore.ListRuns(before.TaskID)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, before.RunID, runs[0].RunID)
	require.Equal(t, task.StatusFailed, runs[0].Status)
	require.False(t, runs[0].IsOpen())
	require.Empty(t, h.reg.pendingApprovals())
	for _, attached := range []string{before.HelperChat, before.RunChat} {
		h.ws.emitSessionState(h.tab, attached)
		require.Equal(t, []any{}, placementFrame(t, h.tab, "session_state")["pending_approvals"], "the old card is gone from both chats")
	}
	placementAnswer(t, h, before.ApprovalIDs[0], "allow_once", http.StatusNotFound)

	var fromTool, shown string
	if filepath.Base(dir) == "chat" {
		call := placementRunCall(before.TaskID)
		call.ID = "restart-fresh-placement-start"
		caller := l11263Script(call)
		sendPlacementChat(t, h, caller, before.HelperChat, placementWorkspace)
		raw := placementReceipt(t, caller, call.ID)
		var started map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &started), "the new run_task must succeed: %s", raw)
		require.Equal(t, before.TaskID, started["task_id"])
		require.IsType(t, "", started["session_id"], "the new run_task receipt must name a chat: %s", raw)
		fromTool = started["session_id"].(string)
		require.NotEmpty(t, fromTool)
		require.NotEqual(t, before.RunChat, fromTool, "run_task must not reuse the stopped chat")
		shown = before.HelperChat
	} else {
		h.startCalendar(t, before.TaskID)
	}
	run := awaitFreshRestartRun2305(t, h, before).SessionID
	if fromTool != "" {
		require.Equal(t, run, fromTool, "the new tool receipt must name the persisted new run's chat")
	} else {
		shown = run
	}
	entry := placementEntry(t, h, worker, write.ID, "write_file", run)
	scoped.requireRunChat(t, run)
	require.NotEqual(t, before.ApprovalIDs[0], entry.ApprovalID, "starting again cannot reuse the old approval")
	placementLive(t, h, entry, shown, placementWorkspace, false)
	placementSnapshot(t, h, run, entry, shown, placementWorkspace)
	placementAnswer(t, h, entry.ApprovalID, "deny", http.StatusOK)
	h.awaitTaskAnswered(t, before.TaskID)
}

func bootPlacementProcess(t *testing.T, dir string, worker providers.LLMProvider) *l11263Harness {
	t.Helper()
	home := filepath.Join(dir, "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	t.Setenv(config.EnvHome, home)
	cfg := &config.Config{
		Gateway:  config.GatewayConfig{Host: "127.0.0.1", Port: 0, Users: []config.UserConfig{{Username: "mia"}}},
		Planning: config.PlanningConfig{GoalMaxRounds: 1, TaskMaxAttempts: 1},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{Home: filepath.Join(home, "agents"),
			DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096, MaxToolIterations: 10}},
		Sandbox: config.DefaultConfig().Sandbox,
	}
	for _, id := range []string{"mia", l11263Agent} {
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: id, Name: id, Type: config.AgentTypeCustom})
	}
	for name, policy := range map[string]string{"run_task": "allow", "write_file": "ask", "goal_claim": "allow"} {
		cfg.Sandbox.ToolPolicies[name] = policy
	}
	offerToolLevels(cfg, "run_task", "write_file", "goal_claim")
	ensureTestWorkspaceMembership(t, cfg)
	seedDefaultDelegationGraph(t, testHarnessAgentIDs(cfg))
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	fallback := l11263Script()
	al, err := agent.NewAgentLoop(cfg, mb, fallback)
	require.NoError(t, err)
	inst, ok := al.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = worker
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	running, err := setupAndStartServices(ctx, cfg, credentials.SecretBundle{}, al, mb, home, newUnlockedStore(t, home),
		&SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
	require.NoError(t, err)
	loopDone := make(chan error, 1)
	go func() { loopDone <- al.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		runGracefulShutdown(running, al, fallback, shutdownBudget{total: 15 * time.Second, margin: 10 * time.Second}, backgroundStopsOf(running))
		select {
		case err := <-loopDone:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("the conversation loop did not exit after shutdown")
		}
	})
	channel, ok := running.ChannelManager.GetChannel("webchat")
	require.True(t, ok)
	webchat, ok := channel.(*webchatChannel)
	require.True(t, ok)
	ws := webchat.wsHandler
	require.NotNil(t, ws)
	api := running.restAPIRef
	require.NotNil(t, api)
	require.NotNil(t, api.approvalReg)
	tab := &wsConn{userID: "mia", sendCh: make(chan []byte, 256), doneCh: make(chan struct{})}
	ws.mu.Lock()
	ws.sessions["restart-tab"] = tab
	ws.mu.Unlock()
	return &l11263Harness{api: api, reg: api.approvalReg, ws: ws, tab: tab}
}
