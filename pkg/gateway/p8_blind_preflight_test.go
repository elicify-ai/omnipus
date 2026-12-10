//go:build goolm && stdjson && !windows

package gateway

// P8 design rev 3 §8.2 T-GW-1–3: real offers, REST answer, gate, store and shell.
import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

func TestP8GatewayBlindPreflight(t *testing.T) {
	t.Run("T-GW-1_combined_offers_times_but_file_only_does_not", func(t *testing.T) {
		for _, row := range []struct {
			kind               string
			actions, durations []string
		}{
			{"blind_preflight", []string{"allow_once", "allow_for", "deny", "cancel"}, []string{"1h", "3h", "1d"}},
			{"fs_preflight_blind", []string{"allow_once", "deny", "cancel"}, []string{}},
		} {
			entry := &approvalEntry{ToolName: "bash", Args: map[string]any{"adr092_kind": row.kind, "command": `echo "$X"`}}
			actions, durations := offeredActions(entry)
			require.Equal(t, row.actions, actions, row.kind)
			require.Equal(t, row.durations, durations, row.kind)
		}
	})
	t.Run("T-GW-2_prefix_input_records_nothing_and_carries_three_hours", func(t *testing.T) {
		api, reg := newTestRestAPIWithApprovalReg(t)
		args := map[string]any{"adr092_kind": "blind_preflight", "command": `echo "$X"`}
		entry, accepted := reg.requestApproval("p8-call", "bash", args, "p8-agent", "p8-chat", "p8-turn")
		require.True(t, accepted)
		response := postToolApprovalRaw(t, api, entry.ApprovalID, `{"action":"allow_for","duration":"3h","scope":"prefix"}`)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		outcome := <-entry.resultCh
		require.True(t, outcome.Approved)
		require.Equal(t, 3*time.Hour, outcome.AllowFor)
		store := api.agentLoop.ApprovalGrants()
		require.False(t, store.IsAllowed("p8-chat", "p8-agent", "bash", args), "T-GW-2: gateway must never turn a blind network answer into an exact command grant")
		require.False(t, tools.BashPrefixGrantCheck(store, "p8-chat", "p8-agent", "bash", args))
		require.Empty(t, store.AllPathGrants())
		require.False(t, store.HasNetworkGrant("p8-chat", "p8-agent"), "the shell, not the gateway, records network authority")
		// Direct recorder assertion also catches a future prefix-recording branch.
		end, _, err := api.recordTimedAllowance(entry, gen.ToolApprovalActionRequestScopePrefix, 3*time.Hour)
		require.NoError(t, err)
		require.True(t, end.IsZero(), "shell-owned duration must have no gateway record/end")
	})
	t.Run("T-GW-3_real_gate_answer_shell_expiry_and_agent_isolation", func(t *testing.T) {
		h := newTimedCardHarness(t)
		cfg := h.api.agentLoop.GetConfig()
		cfg.Sandbox.AutoApprove = true
		cfg.Sandbox.ToolPolicies["bash"] = "ask"
		// Registered agents resolve their live snapshot, not cfg's mutable map.
		for _, id := range []string{"test-agent", "peer-agent"} {
			instance, ok := h.api.agentLoop.GetRegistry().GetAgent(id)
			require.True(t, ok)
			instance.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{"bash": config.ToolPolicyAsk}, GlobalPolicies: map[string]config.ToolPolicy{"bash": config.ToolPolicyAsk}})
		}
		gate := &agent.ShellPermissionGate{Loop: h.api.agentLoop}
		work, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		tool, err := tools.NewExecToolWithDeps(work, true, cfg, tools.ExecToolDeps{ShellMode: gate, ApprovalRequester: gate, ApprovalGrants: h.api.agentLoop.ApprovalGrants()})
		require.NoError(t, err)
		base, installed := sandbox.RegisteredTurnPolicyBase()
		t.Cleanup(func() {
			if installed {
				sandbox.RegisterTurnPolicyBase(&base)
			} else {
				sandbox.RegisterTurnPolicyBase(nil)
			}
		})
		sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: h.api.homePath, Model: sandbox.FilesystemModelOpen})
		elapsed := time.Duration(0)
		security.SetApprovalGrantStoreClock(h.api.agentLoop.ApprovalGrants(), func() time.Time { return time.Unix(0, 0).Add(elapsed) }, func() time.Duration { return elapsed })
		ctx := tools.WithToolCallID(tools.WithTurnID(context.Background(), "p8-turn"), "p8-call")
		for _, row := range []struct {
			session, agent, kind, body string
			elapsed                    time.Duration
		}{
			{"p8-chat-a", "test-agent", "blind_preflight", `{"action":"allow_for","duration":"1h"}`, 0},
			{"p8-chat-a", "test-agent", "fs_preflight_blind", `{"action":"allow_once"}`, 59 * time.Minute},
			{"p8-chat-b", "test-agent", "fs_preflight_blind", `{"action":"allow_once"}`, 59 * time.Minute},
			{"p8-chat-c", "peer-agent", "blind_preflight", `{"action":"allow_once"}`, 59 * time.Minute},
			{"p8-chat-a", "test-agent", "blind_preflight", `{"action":"allow_once"}`, 61 * time.Minute},
		} {
			elapsed = row.elapsed
			callCtx := tools.WithAgentID(tools.WithTranscriptSessionID(ctx, row.session), row.agent)
			require.Equal(t, tools.ShellModeAuto, gate.ResolveShellMode(callCtx, row.agent, row.session), "instrument: real loop must actually select Auto")
			p8DriveGatewayShell(t, h, tool, callCtx, row.kind, row.body)
		}
		require.False(t, h.api.agentLoop.ApprovalGrants().HasNetworkGrant("p8-chat-a", "test-agent"))
		require.Empty(t, h.api.agentLoop.ApprovalGrants().AllPathGrants())
	})
}

func p8DriveGatewayShell(t *testing.T, h *timedCardHarness, tool *tools.ExecTool, parent context.Context, kind, body string) {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan *tools.ToolResult, 1)
	finished := make(chan struct{})
	go func() { defer close(finished); done <- tool.Execute(ctx, map[string]any{"command": `echo "$X"`}) }()
	defer func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("shell runner did not join after cancellation")
		}
	}()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	answered := false
	for {
		select {
		case result := <-done:
			require.True(t, answered, "command must not run before a real posted answer")
			require.False(t, result.IsError, result.ForLLM)
			require.NotNil(t, result.ExitCode)
			require.Equal(t, 0, *result.ExitCode)
			return
		case <-deadline.C:
			t.Fatal("UNVERIFIED: gateway shell path did not complete or produce its pending card")
		case <-tick.C:
			entries := h.reg.pendingApprovals()
			if len(entries) == 0 {
				continue
			}
			require.False(t, answered, "T-GW-3: command asked a second time after its one answer")
			require.Len(t, entries, 1)
			entry := entries[0]
			require.Equal(t, kind, entry.Args["adr092_kind"])
			require.Equal(t, `echo "$X"`, entry.Args["command"])
			response := postToolApprovalRaw(t, h.api, entry.ApprovalID, body)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			answered = true
		}
	}
}
