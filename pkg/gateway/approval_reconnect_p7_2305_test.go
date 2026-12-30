package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// S-24/S-37 Go half: real timer, task dispatch, WS live and snapshot codecs,
// and HTTP answer. The companion client test consumes the same contract.
func TestApprovalReconnect_NoTimeLimit(t *testing.T) {
	for _, kind := range []string{"scheduled", "plan-member", "scheduled-helper"} {
		t.Run(kind, func(t *testing.T) {
			root, worker, caller := l11263Script(), l11263Script(), l11263Script()
			scripts := map[string]*l11263Provider{l11263Agent: worker}
			if kind == "scheduled-helper" {
				root = l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
				root.steps[1].wait = worker.observed
				scripts[l11263Agent], scripts[l11263Leaf] = root, worker
			}
			h := newL11263Harness(t, true, config.ToolPolicyAsk,
				scripts, func(cfg *config.Config) {
					cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
					cfg.Gateway.Users = []config.UserConfig{{Username: "mia"}}
				})
			h.api.approvalReg = h.reg
			h.ws.notifStore = notifications.NewStore(t.TempDir())
			require.Equal(t, 10*time.Minute, defaultToolApprovalTimeout, "S-24: the ordinary chat default")
			const controlLifetime = 2 * time.Second // exercise the real expiry path without an eleven-minute sleep
			h.reg.timeout = controlLifetime
			victim := h.createTask(t, "")
			if kind == "scheduled-helper" {
				w := patchTask(t, h.api, victim.Id, fmt.Sprintf(`{"agent_id":%q}`, l11263Leaf))
				require.Equal(t, http.StatusOK, w.Code, "assign the target to the helper that will delete it: %s", w.Body.String())
				assigned, err := h.api.taskStore.Get(victim.Id)
				require.NoError(t, err)
				require.Equal(t, l11263Leaf, assigned.AgentID)
			}
			worker.steps = []l11263ModelStep{
				{call: l11263Call("approval-write", "delete_task", map[string]any{"task_id": victim.Id})},
				{call: l11263Claim()},
			}
			caller.steps = []l11263ModelStep{{call: l11263Write()}}
			id := startTaskWait2305(t, h, kind)
			chat := h.awaitTaskRunSession(t, id)
			entry := awaitTaskCard2305(t, h, worker, "approval-write", "delete_task")
			acting := chat
			if kind == "scheduled-helper" {
				// The card proves the helper started; its parent may still be
				// receiving the launch result in its own model turn.
				awaitL11263Receipt2305(t, root, "delegate-"+l11263Leaf)
				acting = l11263DelegateSession(t, root, l11263Leaf)
				h.requireParent(t, acting, chat)
			}
			live := receive2305ApprovalFrame(t, h.tab, "tool_approval_required")
			require.Equal(t, entry.ApprovalID, live["approval_id"])
			require.Equal(t, acting, live["session_id"])
			if acting != chat {
				require.Equal(t, chat, live["root_session_id"])
			}
			require.NotContains(t, live, "expires_in_ms", "task live frame must omit the timer, not send zero or null")

			chatID := startChatModel2305(t, h, caller, true)
			chatLive := receive2305ApprovalFrame(t, h.tab, "tool_approval_required")
			require.Equal(t, chatID, chatLive["session_id"])
			require.Equal(t, "write_file", chatLive["tool_name"])
			timedID, _ := chatLive["approval_id"].(string)
			require.NotEmpty(t, timedID)
			require.NotEqual(t, entry.ApprovalID, timedID)
			ms, hasTimeout := chatLive["expires_in_ms"].(float64)
			require.True(t, hasTimeout)
			require.Positive(t, ms, "chat card is the positive timer control")
			require.LessOrEqual(t, ms, float64(controlLifetime.Milliseconds()), "the control uses the shortened real timer")

			resolved := receive2305ApprovalFrame(t, h.tab, "tool_approval_resolved")
			require.Equal(t, timedID, resolved["approval_id"], "only the control card expires")
			require.Equal(t, "denied_timeout", resolved["state"], "the registry timer fired; no manual cancellation")
			pending := reconnect2305Snapshot(t, h, chat)
			require.Len(t, pending, 1, "fresh server snapshot: only the task card survives")
			require.Contains(t, pending, entry.ApprovalID, "the actual task card stays answerable")
			card := pending[entry.ApprovalID]
			require.Equal(t, "approval-write", card["tool_call_id"])
			require.Equal(t, acting, card["session_id"])
			require.NotContains(t, card, "expires_in_ms", "no countdown value may cross the wire")
			current, err := h.api.taskStore.Get(id)
			require.NoError(t, err)
			require.Equal(t, task.StatusInProgress, current.Status)
			_, err = h.api.taskStore.Get(victim.Id)
			require.NoError(t, err, "task work stays blocked even past the chat timer")
			answerTaskCard2305(t, h, entry.ApprovalID, "allow_once", http.StatusOK)
			result := requireToolReceipt2305(t, worker, "approval-write")
			var reply map[string]any
			require.NoError(t, json.Unmarshal([]byte(result), &reply), "approved delete_task result: %s", result)
			require.NotContains(t, reply, "error", "approved delete_task must not report a refusal: %s", result)
			require.Equal(t, victim.Id, reply["deleted"], "approved delete_task must report deleting this fixture task: %s", result)
			h.awaitTaskAnswered(t, id)
			_, err = h.api.taskStore.Get(victim.Id)
			require.ErrorIs(t, err, task.ErrNotFound, "the same card's Yes releases the actual step")
			require.Empty(t, reconnect2305Snapshot(t, h, chat), "resolved card cannot be resurrected in a fresh snapshot")
		})
	}
}

func receive2305ApprovalFrame(t *testing.T, wc *wsConn, kind string) map[string]any {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case raw := <-wc.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame["type"] == kind {
				return frame
			}
		case <-deadline:
			t.Fatalf("no %s frame reached the connection", kind)
		}
	}
}

func reconnect2305Snapshot(t *testing.T, h *l11263Harness, chat string) map[string]map[string]any {
	t.Helper()
	wc := &wsConn{userID: h.tab.userID, sendCh: make(chan []byte, 8), doneCh: make(chan struct{})}
	h.ws.emitSessionState(wc, chat)
	frame := receive2305ApprovalFrame(t, wc, "session_state")
	rows, ok := frame["pending_approvals"].([]any)
	require.True(t, ok, "snapshot carries a real pending approval list, even when empty")
	byID := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		card, ok := row.(map[string]any)
		require.True(t, ok, "each pending item is a card object")
		id, _ := card["approval_id"].(string)
		require.NotEmpty(t, id)
		require.NotContains(t, byID, id, "snapshot does not duplicate pending cards")
		byID[id] = card
	}
	return byID
}

// S-27/D3: run-group input comes from real dispatch, not an invented
// registry field. The independent chat counter uses the existing unit seam.
func TestApprovalLimit_ChatsAndRunsApart(t *testing.T) {
	t.Run("chat-boundary", func(t *testing.T) {
		const limit = 64 // S-27 and D3
		reg := newApprovalRegistryV2(limit, 10*time.Minute)
		for n := 0; n < limit; n++ {
			e, accepted := reg.requestApproval("chat-call", "write_file", nil, "mia", "chat", "chat-turn")
			require.True(t, accepted, "chat %d must be admitted", n+1)
			t.Cleanup(func() { reg.resolve(e.ApprovalID, ApprovalActionCancel, false) })
			if n == limit-2 || n == limit-1 {
				require.Len(t, reg.pendingApprovals(), n+1)
			}
		}
		extra, accepted := reg.requestApproval("chat-65", "write_file", nil, "mia", "chat", "chat-turn")
		require.False(t, accepted, "chat 65 is refused")
		select {
		case denial := <-extra.resultCh:
			require.False(t, denial.Approved)
			require.Equal(t, "saturated", denial.Reason)
		default:
			t.Fatal("saturation must deliver a denial at once, not leave a waiting call")
		}
		require.Len(t, reg.pendingApprovals(), limit, "synthetic denial must not become a queued card")
	})
	t.Run("task-group", taskApprovalCapacity2305)
}

func taskApprovalCapacity2305(t *testing.T) {
	const limit = 64 // S-27 and point 2
	model := l11263Script()
	h := newL11263Harness(t, true, config.ToolPolicyAsk,
		map[string]*l11263Provider{l11263Agent: model}, func(cfg *config.Config) {
			cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
			cfg.Performance.MaxParallelAgents = limit + 2 // not testing dispatcher capacity
		})
	victim := h.createTask(t, "").Id
	for i := 1; i <= limit+1; i++ {
		model.steps = append(model.steps, l11263ModelStep{
			call: l11263Call(fmt.Sprintf("task-cap-%d", i), "delete_task", map[string]any{"task_id": victim}),
		})
	}
	start := func(i int) string {
		t.Helper()
		id := h.createTask(t, "").Id
		require.NoError(t, h.api.taskExecutor.ExecuteTask(context.Background(), id, nil), "fixture dispatch for task %d", i)
		return h.awaitTaskRunSession(t, id)
	}
	for i := 1; i <= limit; i++ {
		sid := start(i)
		callID := fmt.Sprintf("task-cap-%d", i)
		require.Eventually(t, func() bool {
			_, finished := model.result(callID)
			return len(h.reg.pendingApprovals()) >= i || finished
		}, 10*time.Second, 10*time.Millisecond, "task %d must reach its approval decision", i)
		result, finished := model.result(callID)
		require.False(t, finished, "task %d must wait, not return: %s", i, result)
		pending := h.reg.pendingApprovals()
		require.Len(t, pending, i)
		matched := 0
		for _, entry := range pending {
			if entry.ToolCallID == callID {
				require.Equal(t, sid, entry.SessionID, "each admitted request comes from its own task")
				matched++
			}
		}
		require.Equal(t, 1, matched, "the current task is represented exactly once")
	}
	for i := 1; i <= limit; i++ {
		_, accepted := h.reg.requestApproval(fmt.Sprintf("chat-cap-%d", i), "write_file", nil, "mia", "chat", "turn")
		require.True(t, accepted, "chat %d must fit even while the task group is full", i)
		require.Len(t, h.reg.pendingApprovals(), limit+i)
	}
	start(limit + 1)
	var refused map[string]any
	require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, model, "task-cap-65")), &refused))
	require.Equal(t, "saturated", refused["reason"], "task 65 is refused by the approval registry, not the dispatcher")
	chat65, accepted := h.reg.requestApproval("chat-cap-65", "write_file", nil, "mia", "chat", "turn")
	require.False(t, accepted, "chat 65 is also refused")
	select {
	case denial := <-chat65.resultCh:
		require.Equal(t, "saturated", denial.Reason)
	default:
		t.Fatal("the chat refusal must not wait")
	}
	require.Len(t, h.reg.pendingApprovals(), 2*limit, "neither refusal becomes a pending card")
	_, err := h.api.taskStore.Get(victim)
	require.NoError(t, err, "none of the queued or saturated calls executed")
}
