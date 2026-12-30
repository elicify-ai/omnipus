package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

const placementWorkspace = testHarnessWorkspaceMembershipID

// A command rule card opens in the chat that started the task; its request
// still belongs to the run. The card, notification and sidebar agree.
func TestApprovalCardPlaceShellOpensStartingChat(t *testing.T) {
	pinNoKernelSandboxFor2181(t)
	const call, command = "approval-shell", "echo placement-check"
	worker := l11263Script(l11263Call(call, "bash", map[string]any{"command": command}), l11263Claim())
	h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: worker}, placementShellRule)
	id := createPlacementTask(t, h)
	store := h.api.agentLoop.GetSessionStore()
	personMain, err := store.GetOrCreateMainSession(placementWorkspace, "mia")
	require.NoError(t, err)
	runMain, err := store.GetOrCreateMainSession(placementWorkspace, l11263Agent)
	require.NoError(t, err)
	require.Equal(t, map[string]bool{personMain.ID: false, runMain.ID: false}, placementSidebar(t, h, personMain.ID, runMain.ID))

	chat, run := startPlacementTaskFromChat(t, h, id)
	entry := placementEntry(t, h, worker, call, "bash", run)
	require.Equal(t, command, entry.Args["command"])
	require.Equal(t, "rule_ask", entry.Args["adr092_kind"], "the specific command rule must be what asks")
	placementLive(t, h, entry, chat, placementWorkspace, false)
	placementNotification(t, h, notifications.TypeApprovalRequested, "approval:"+entry.ApprovalID, chat, placementWorkspace)
	require.Equal(t, map[string]bool{personMain.ID: true, runMain.ID: false}, placementSidebar(t, h, personMain.ID, runMain.ID))

	placementAnswer(t, h, entry.ApprovalID, "allow_once", http.StatusOK)
	require.Equal(t, "placement-check", strings.TrimSpace(placementReceipt(t, worker, call)))
	placementResolved(t, h, entry, chat)
	h.awaitTaskAnswered(t, id)
}

// Reloading either chat leaves the same untimed card in the starting chat.
func TestApprovalCardPlaceReloadKeepsUntimedCardInStartingChat(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: worker})
	id := createPlacementTask(t, h)
	chat, run := startPlacementTaskFromChat(t, h, id)
	entry := placementEntry(t, h, worker, "approval-write", "write_file", run)
	t.Run("starting-chat", func(t *testing.T) {
		placementLive(t, h, entry, chat, placementWorkspace, false)
		placementSnapshot(t, h, chat, entry, chat, placementWorkspace)
	})
	t.Run("run-chat", func(t *testing.T) {
		placementSnapshot(t, h, run, entry, chat, placementWorkspace)
	})
	placementAnswer(t, h, entry.ApprovalID, "deny", http.StatusOK)
	h.awaitTaskAnswered(t, id)
}

// Deleting the starting chat moves the same waiting card to the run; it can
// still release the original call without executing a second one.
func TestApprovalCardPlaceDeletedChatFallsBackToRun(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: worker})
	id := createPlacementTask(t, h)
	chat, run := startPlacementTaskFromChat(t, h, id)
	entry := placementEntry(t, h, worker, "approval-write", "write_file", run)
	placementLive(t, h, entry, chat, placementWorkspace, false)
	h.awaitTurnSettled(t, chat)
	open := placementPage()
	placementAttachedCard(t, h, open, "open-page", run, entry, chat, placementWorkspace)

	resp := httptest.NewRecorder()
	h.api.HandleSessions(resp, withUser(httptest.NewRequest(http.MethodDelete, "/api/v1/sessions/"+chat, nil), "mia"))
	require.Equal(t, http.StatusOK, resp.Code, "delete the original chat: %s", resp.Body.String())
	resp = httptest.NewRecorder()
	h.api.HandleSessions(resp, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+chat, nil), "mia"))
	require.Equal(t, http.StatusNotFound, resp.Code, "the original chat must no longer exist")
	require.True(t, h.reg.isPending(entry.ApprovalID), "deleting the chat does not answer the run's request")
	placementSnapshot(t, h, run, entry, run, placementWorkspace)
	placementAttachedCard(t, h, open, "open-page", run, entry, run, placementWorkspace)
	placementAnswer(t, h, entry.ApprovalID, "allow_once", http.StatusOK)
	require.Equal(t, "File written: "+l11263File+"\nlink: omnipus://file/"+placementWorkspace+"/"+l11263File,
		placementReceipt(t, worker, "approval-write"), "Yes releases the original write")
	placementResolved(t, h, entry, run)
	h.awaitTaskAnswered(t, id)
	h.requireOneApprovalEntryTotal(t)
}

// Stopping the starting chat does not answer or cancel a running task's card.
func TestApprovalCardPlaceStopDoesNotWithdrawTaskCard(t *testing.T) {
	hold := newL11263Latch()
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: worker})
	t.Cleanup(hold.release)
	id := createPlacementTask(t, h)
	caller := l11263Script(placementRunCall(id))
	caller.finalGate = hold.ch
	chat := openPlacementChat(t, h, placementWorkspace)
	h.startPump(t)
	sendPlacementChat(t, h, caller, chat, placementWorkspace)
	run := placementRunFromReceipt(t, h, id, caller)
	entry := placementEntry(t, h, worker, "approval-write", "write_file", run)
	placementLive(t, h, entry, chat, placementWorkspace, false)

	_, cascaded, outcome, _, err := h.ws.requestScopedStop(h.tab, chat, false)
	require.NoError(t, err)
	require.True(t, outcome.Fired, "Stop must reach the running chat turn (cascade=%t)", cascaded)
	require.True(t, h.reg.isPending(entry.ApprovalID), "the task request still waits for an answer")
	placementSnapshot(t, h, chat, entry, chat, placementWorkspace)
	placementAnswer(t, h, entry.ApprovalID, "deny", http.StatusOK)
	h.awaitTaskAnswered(t, id)
}

func newPlacementHarness(t *testing.T, models map[string]*l11263Provider, configure ...func(*config.Config)) *l11263Harness {
	t.Helper()
	h := newL11263Harness(t, false, config.ToolPolicyAsk, models, append([]func(*config.Config){func(cfg *config.Config) {
		cfg.Gateway.Users = []config.UserConfig{{Username: "mia"}}
	}}, configure...)...)
	configurePlacementGateway(t, h)
	return h
}

func configurePlacementGateway(t *testing.T, h *l11263Harness) {
	t.Helper()
	h.api.approvalReg = h.reg
	h.tab.userID = "mia"
	h.ws.notifStore = notifications.NewStore(t.TempDir())
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
}

func placementShellRule(cfg *config.Config) {
	cfg.Sandbox.ToolPolicies["bash"] = "allow"
	cfg.Sandbox.CommandRules = []shellrule.Rule{{Binary: "echo", Action: shellrule.ActionAsk}}
}

func createPlacementTask(t *testing.T, h *l11263Harness) string {
	t.Helper()
	id := h.createTask(t, "").Id
	enablePlacementTaskApprovals(t, h, id)
	return id
}

func enablePlacementTaskApprovals(t *testing.T, h *l11263Harness, id string) {
	t.Helper()
	resp := patchTask(t, h.api, id, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, resp.Code, "turn on approvals for this task: %s", resp.Body.String())
	stored, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.True(t, stored.AskBeforeApprovalSteps, "the task must be set to ask before steps that need approval")
}

func openPlacementChat(t *testing.T, h *l11263Harness, ws string) string {
	t.Helper()
	al := h.api.agentLoop
	chat, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	require.NoError(t, al.GetSessionStore().SetMeta(chat.ID, session.MetaPatch{WorkspaceID: &ws}))
	require.NoError(t, al.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: chat.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindChat}, AgentID: "mia",
		WorkspaceID: ws, OwnerScopeKind: session.OwnerScopeHuman,
	}))
	return chat.ID
}

func sendPlacementChat(t *testing.T, h *l11263Harness, caller *l11263Provider, chat, ws string) {
	t.Helper()
	instance, ok := h.api.agentLoop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	instance.Provider = caller
	h.ws.handleChatMessage(context.Background(), chat, chat, "Please do the work.", "mia", nil, "", ws, h.tab)
}

func placementRunCall(id string) providers.ToolCall {
	return l11263Call("start-placement-task", "run_task", map[string]any{"task_id": id})
}

func startPlacementTaskFromChat(t *testing.T, h *l11263Harness, id string) (chat, run string) {
	t.Helper()
	chat = openPlacementChat(t, h, placementWorkspace)
	caller := l11263Script(placementRunCall(id))
	h.startPump(t)
	sendPlacementChat(t, h, caller, chat, placementWorkspace)
	return chat, placementRunFromReceipt(t, h, id, caller)
}

func placementRunFromReceipt(t *testing.T, h *l11263Harness, id string, caller *l11263Provider) string {
	t.Helper()
	var started map[string]any
	result := placementReceipt(t, caller, "start-placement-task")
	require.NoError(t, json.Unmarshal([]byte(result), &started), "the chat must start the task: %s", result)
	require.Equal(t, id, started["task_id"])
	run := h.awaitTaskRunSession(t, id)
	require.Equal(t, run, started["session_id"], "the receipt names the new run's chat")
	h.requireTaskOrigin(t, run)
	return run
}

func placementReceipt(t *testing.T, model *l11263Provider, call string) string {
	t.Helper()
	var value string
	require.Eventually(t, func() bool {
		var seen bool
		value, seen = model.result(call)
		return seen
	}, 15*time.Second, 10*time.Millisecond, "the result for %q must return to the asking model", call)
	return value
}

func placementEntry(t *testing.T, h *l11263Harness, model *l11263Provider, call, tool, acting string) *approvalEntry {
	t.Helper()
	var pending []*approvalEntry
	require.Eventually(t, func() bool {
		pending = h.reg.pendingApprovals()
		_, answered := model.result(call)
		return len(pending) > 0 || answered
	}, 15*time.Second, 10*time.Millisecond, "the %s call must ask instead of returning without a card", tool)
	result, answered := model.result(call)
	require.False(t, answered, "the call must wait for an answer: %s", result)
	require.Len(t, pending, 1, "there must be exactly one waiting request")
	entry := pending[0]
	require.Equal(t, call, entry.ToolCallID)
	require.Equal(t, tool, entry.ToolName)
	require.Equal(t, acting, entry.SessionID, "the request belongs to the session that made the call")
	return entry
}

func placementFrame(t *testing.T, wc *wsConn, kind string) map[string]any {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case raw := <-wc.sendCh:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			if frame["type"] == kind {
				return frame
			}
		case <-deadline.C:
			t.Fatalf("no %s frame arrived", kind)
		}
	}
}

func placementFields(t *testing.T, card map[string]any, entry *approvalEntry, shownChat, ws string) {
	t.Helper()
	require.Equal(t, entry.ApprovalID, card["approval_id"])
	require.Equal(t, entry.SessionID, card["session_id"], "the card keeps the session that asked")
	require.Equal(t, ws, card["workspace_id"], "the card uses the workspace of the chat where it is shown")
	if shownChat == entry.SessionID {
		require.NotContains(t, card, "root_session_id", "the asking chat is the destination when there is no separate shown chat")
	} else {
		require.Equal(t, shownChat, card["root_session_id"], "the card belongs in the expected chat")
	}
}

func placementLive(t *testing.T, h *l11263Harness, entry *approvalEntry, shownChat, ws string, timed bool) {
	t.Helper()
	card := placementFrame(t, h.tab, "tool_approval_required")
	placementFields(t, card, entry, shownChat, ws)
	require.Equal(t, entry.ToolCallID, card["tool_call_id"])
	require.Equal(t, entry.ToolName, card["tool_name"])
	if timed {
		ms, ok := card["expires_in_ms"].(float64)
		require.True(t, ok, "an ordinary chat card must carry its time limit")
		require.Positive(t, ms)
	} else {
		require.NotContains(t, card, "expires_in_ms", "task cards have no time limit")
	}
}

func placementResolved(t *testing.T, h *l11263Harness, entry *approvalEntry, shownChat string) {
	t.Helper()
	frame := placementFrame(t, h.tab, "tool_approval_resolved")
	require.Equal(t, entry.ApprovalID, frame["approval_id"])
	require.Equal(t, entry.SessionID, frame["session_id"])
	if shownChat == entry.SessionID {
		require.NotContains(t, frame, "root_session_id", "resolution uses the run chat after the original chat is deleted")
	} else {
		require.Equal(t, shownChat, frame["root_session_id"], "resolution clears the card in the chat where it was shown")
	}
	require.Equal(t, "approved", frame["state"])
}

func placementPage() *wsConn {
	return &wsConn{userID: "mia", sendCh: make(chan []byte, 512), doneCh: make(chan struct{})}
}

func placementAttach(t *testing.T, h *l11263Harness, wc *wsConn, connection, attached string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h.ws.handleAttachSession(ctx, connection, attached, nil, wc)
	frame := placementFrame(t, wc, "session_state")
	require.Equal(t, attached, frame["session_id"], "the snapshot must come from this attachment")
	require.Equal(t, "snapshot", placementFrame(t, wc, "catch_up_complete")["mode"])
	return frame
}

func placementSnapshot(t *testing.T, h *l11263Harness, attached string, entry *approvalEntry, shownChat, ws string) {
	t.Helper()
	placementAttachedCard(t, h, placementPage(), "reload-"+attached, attached, entry, shownChat, ws)
}

func placementAttachedCard(t *testing.T, h *l11263Harness, wc *wsConn, connection, attached string, entry *approvalEntry, shownChat, ws string) {
	t.Helper()
	frame := placementAttach(t, h, wc, connection, attached)
	cards, ok := frame["pending_approvals"].([]any)
	require.True(t, ok, "the attached page must receive the waiting card")
	require.Len(t, cards, 1, "the snapshot must not duplicate the waiting card")
	card, ok := cards[0].(map[string]any)
	require.True(t, ok)
	placementFields(t, card, entry, shownChat, ws)
	require.Equal(t, entry.ToolCallID, card["tool_call_id"])
	require.NotContains(t, card, "expires_in_ms", "reloading does not give a task card a time limit")
}

func placementAnswer(t *testing.T, h *l11263Harness, approvalID, action string, status int) {
	t.Helper()
	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tool-approvals/"+approvalID, strings.NewReader(fmt.Sprintf(`{"action":%q}`, action)))
	h.api.HandleToolApprovals(resp, withUser(req, "mia"))
	require.Equal(t, status, resp.Code, "answer for this card: %s", resp.Body.String())
	if status != http.StatusOK {
		return
	}
	var reply gen.ToolApprovalResponse
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &reply))
	require.Equal(t, approvalID, reply.ApprovalId)
	require.Equal(t, action, string(reply.Action))
}

func placementNotification(t *testing.T, h *l11263Harness, kind, key, chat, ws string) {
	t.Helper()
	var matches []notifications.Notification
	require.Eventually(t, func() bool {
		items, err := h.ws.notifStore.ListForUser("mia")
		if err != nil {
			return false
		}
		matches = matches[:0]
		for _, n := range items {
			if n.Type == kind {
				matches = append(matches, n)
			}
		}
		return len(matches) > 0
	}, 5*time.Second, 10*time.Millisecond, "the notification must reach the person's inbox")
	require.Len(t, matches, 1)
	n := matches[0]
	require.Equal(t, key, n.CoalesceKey)
	require.Equal(t, chat, n.SessionID)
	require.Equal(t, ws, n.WorkspaceID)
	require.NotNil(t, n.Target)
	require.Equal(t, notifications.ScreenChat, n.Target.Screen)
	require.Equal(t, chat, n.Target.SessionID, "the notification opens the chat that shows the card")
}

func placementSidebar(t *testing.T, h *l11263Harness, ids ...string) map[string]bool {
	t.Helper()
	resp := httptest.NewRecorder()
	h.api.HandleSessions(resp, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/sessions?type=main", nil), "mia"))
	require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body.String())
	var page gen.SessionPage
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &page))
	marks := make(map[string]bool, len(ids))
	for _, id := range ids {
		for _, row := range page.Sessions {
			if row.Id == id {
				require.NotNil(t, row.NeedsAttention, "the sidebar must report whether %q needs attention", id)
				marks[id] = *row.NeedsAttention
			}
		}
		require.Contains(t, marks, id, "the sidebar must include both chats being compared")
	}
	return marks
}
