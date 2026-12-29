package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// S-23: the real task dispatch, approval registry, WS and HTTP answer. The
// only synthetic actor is the model; delete_task acts on a separate fixture.
func TestTaskRun_WaitsForApproval(t *testing.T) {
	for _, start := range []string{"board", "calendar-now", "agent-chat", "scheduled", "plan-member", "scheduled-helper"} {
		for _, action := range []string{"allow_once", "deny"} {
			t.Run(start+"/"+action, func(t *testing.T) { taskWaitDelete2305(t, start, action) })
		}
	}
}

func taskWaitDelete2305(t *testing.T, start, action string) {
	t.Helper()
	const callID = "approval-write" // existing model harness signals receipt for this ID
	const continuationID = "2305-after-no"
	worker, leaf := l11263Script(), l11263Script()
	h := newL11263Harness(t, true, config.ToolPolicyAsk,
		map[string]*l11263Provider{l11263Agent: worker, l11263Leaf: leaf}, func(cfg *config.Config) {
			cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
			cfg.Sandbox.ToolPolicies["get_task"] = "allow"
			offerToolLevels(cfg, "get_task")
			cfg.Gateway.Users = []config.UserConfig{{Username: "mia"}}
		})
	h.ws.notifStore = notifications.NewStore(t.TempDir())
	h.api.approvalReg = h.reg
	victim := h.createTask(t, "")
	if start == "scheduled-helper" {
		w := patchTask(t, h.api, victim.Id, fmt.Sprintf(`{"agent_id":%q}`, l11263Leaf))
		require.Equal(t, http.StatusOK, w.Code, "only the acting helper may delete its fixture task: %s", w.Body.String())
	}
	call := l11263Call(callID, "delete_task", map[string]any{"task_id": victim.Id})
	steps := []l11263ModelStep{{call: call}}
	if action == "deny" {
		steps = append(steps, l11263ModelStep{call: l11263Call(continuationID, "get_task",
			map[string]any{"task_id": victim.Id, "fields": []any{"title"}})})
	}
	actor := worker
	var releaseHelperRoot func()
	if start == "scheduled-helper" {
		leaf.steps, actor = steps, leaf
		wait := leaf.observed
		if action == "deny" {
			// Keep the root from settling before the same helper's next tool.
			done := newL11263Latch()
			wait = done.ch
			releaseHelperRoot = done.release
			t.Cleanup(done.release)
		}
		worker.steps = []l11263ModelStep{{call: l11263Delegate(l11263Leaf)}, {call: l11263Claim(), wait: wait}}
	} else {
		worker.steps = append(steps, l11263ModelStep{call: l11263Claim()})
	}
	var startingChat string
	id := startTaskWaitWithChat(t, h, start, &startingChat)
	runChat := h.awaitTaskRunSession(t, id)
	h.requireTaskOrigin(t, runChat)
	entry := awaitTaskCard2305(t, h, actor, callID, "delete_task")
	require.Equal(t, victim.Id, entry.Args["task_id"])
	if start == "scheduled-helper" {
		require.NotEqual(t, runChat, entry.SessionID, "acting helper must not be the run root")
		h.requireParent(t, entry.SessionID, runChat)
	} else {
		require.Equal(t, runChat, entry.SessionID)
	}
	shownChat := runChat
	if start == "agent-chat" {
		shownChat = startingChat
	}
	h.requireApprovalFrameTargets(t, entry, shownChat, "the card is shown in the chat for this start")
	current, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.Equal(t, task.StatusInProgress, current.Status)
	_, err = h.api.taskStore.Get(victim.Id)
	require.NoError(t, err, "before an answer the other task must still exist")
	_, completed := actor.result(callID)
	require.False(t, completed, "pending card must actually hold the destructive call")
	requireTaskNotification2305(t, h, entry, shownChat)
	answerTaskCard2305(t, h, entry.ApprovalID, action, http.StatusOK)
	result := requireToolReceipt2305(t, actor, callID)
	if action == "allow_once" {
		var reply map[string]any
		require.NoError(t, json.Unmarshal([]byte(result), &reply), "approved real delete_task result: %s", result)
		require.Equal(t, victim.Id, reply["deleted"])
		_, err = h.api.taskStore.Get(victim.Id)
		require.ErrorIs(t, err, task.ErrNotFound)
	} else {
		requireUserDenied2305(t, result)
		_, err = h.api.taskStore.Get(victim.Id)
		require.NoError(t, err, "No must leave the fixture task intact")
		var reply map[string]any
		require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, actor, continuationID)), &reply))
		require.Equal(t, victim.Id, reply["id"], "after No, the same actor can still execute another real tool")
	}
	if releaseHelperRoot != nil {
		releaseHelperRoot()
	}
	h.awaitTaskAnswered(t, id)
	h.requireOneApprovalEntryTotal(t)
	requireConsentAudit2305(t, h, entry.ApprovalID, action)
}

func startTaskWait2305(t *testing.T, h *l11263Harness, start string) string {
	t.Helper()
	return startTaskWaitWithChat(t, h, start, nil)
}

func startTaskWaitWithChat(t *testing.T, h *l11263Harness, start string, startingChat *string) string {
	t.Helper()
	if start == "plan-member" {
		return h.startPlan(t).Id
	}
	created := h.createTask(t, "")
	switch start {
	case "board":
		h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
		h.startBoard(t, created)
	case "calendar-now":
		h.startCalendar(t, created.Id)
	case "agent-chat":
		setting := patchTask(t, h.api, created.Id, `{"ask_before_approval_steps":true}`)
		require.Equal(t, http.StatusOK, setting.Code, "turn on approvals for this task: %s", setting.Body.String())
		h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
		caller := l11263Script(l11263Call("2305-start", "run_task", map[string]any{"task_id": created.Id}))
		chat := startChatModel2305(t, h, caller, false)
		if startingChat != nil {
			*startingChat = chat
		}
		var started map[string]any
		require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, caller, "2305-start")), &started))
		require.Equal(t, h.awaitTaskRunSession(t, created.Id), started["session_id"], "real caller started the observed run")
	case "scheduled", "scheduled-helper":
		s := agent.NewTaskTriggerScheduler(filepath.Join(t.TempDir(), "jobs.json"), h.api.taskStore, h.api.taskExecutor)
		h.api.agentLoop.SetTaskTriggerScheduler(s)
		require.NoError(t, s.Start())
		t.Cleanup(s.Stop)
		armLoginTask2305(t, h, created.Id, s)
	default:
		t.Fatalf("unknown real task start %q", start)
	}
	return created.Id
}

func startChatModel2305(t *testing.T, h *l11263Harness, caller *l11263Provider, autoOff bool) string {
	t.Helper()
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Provider = caller
	h.startPump(t)
	al := h.api.agentLoop
	chat, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	wsID := testHarnessWorkspaceMembershipID
	require.NoError(t, al.GetSessionStore().SetMeta(chat.ID, session.MetaPatch{WorkspaceID: &wsID}))
	require.NoError(t, al.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: chat.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindChat}, AgentID: "mia",
		WorkspaceID: wsID, OwnerScopeKind: session.OwnerScopeHuman,
	}))
	if autoOff {
		enabled := false
		require.NoError(t, al.SetSessionAutoApprove(chat.ID, &enabled))
	}
	h.ws.handleChatMessage(context.Background(), chat.ID, chat.ID, "Run the scripted task", "mia", nil, "", wsID, h.tab)
	return chat.ID
}

func awaitTaskCard2305(t *testing.T, h *l11263Harness, actor *l11263Provider, callID, tool string) *approvalEntry {
	t.Helper()
	var pending []*approvalEntry
	require.Eventually(t, func() bool {
		pending = h.reg.pendingApprovals()
		_, completed := actor.result(callID)
		return len(pending) != 0 || completed
	}, 15*time.Second, 10*time.Millisecond, "neither the card nor the tool result arrived (check dispatch)")
	result, completed := actor.result(callID)
	require.False(t, completed, "%s had to wait for approval, but returned immediately: %s", tool, result)
	require.Len(t, pending, 1, "exactly one pending card")
	require.Equal(t, callID, pending[0].ToolCallID)
	require.Equal(t, tool, pending[0].ToolName)
	return pending[0]
}

func requireToolReceipt2305(t *testing.T, actor *l11263Provider, callID string) string {
	t.Helper()
	var result string
	require.Eventually(t, func() bool {
		var delivered bool
		result, delivered = actor.result(callID)
		return delivered
	}, 15*time.Second, 10*time.Millisecond, "the real tool must finish and deliver %s to the model", callID)
	return result
}

func requireTaskNotification2305(t *testing.T, h *l11263Harness, entry *approvalEntry, chat string) {
	t.Helper()
	var cards []notifications.Notification
	require.Eventually(t, func() bool {
		items, err := h.ws.notifStore.ListForUser("mia")
		require.NoError(t, err)
		cards = cards[:0]
		for _, item := range items {
			if item.Type == notifications.TypeApprovalRequested {
				cards = append(cards, item)
			}
		}
		return len(cards) != 0
	}, 5*time.Second, 10*time.Millisecond, "the notification must be stored, not just broadcast")
	require.Len(t, cards, 1, "one approval notification, not merely a WS broadcast")
	require.Equal(t, "approval:"+entry.ApprovalID, cards[0].CoalesceKey)
	require.Equal(t, chat, cards[0].SessionID, "notification opens the same chat as the card")
}

func answerTaskCard2305(t *testing.T, h *l11263Harness, id, action string, status int) {
	t.Helper()
	resp := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tool-approvals/"+id, strings.NewReader(fmt.Sprintf(`{"action":%q}`, action)))
	h.api.HandleToolApprovals(resp, withUser(r, "mia"))
	require.Equal(t, status, resp.Code, "answer for %s: %s", id, resp.Body.String())
	if status == http.StatusOK {
		var reply gen.ToolApprovalResponse
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &reply))
		require.Equal(t, id, reply.ApprovalId)
		require.EqualValues(t, action, reply.Action)
	}
}

func requireUserDenied2305(t *testing.T, result string) {
	t.Helper()
	var denial map[string]any
	require.NoError(t, json.Unmarshal([]byte(result), &denial), "No must reach the model as a denial: %s", result)
	require.Equal(t, "permission_denied", denial["error"])
	require.Equal(t, "user", denial["reason"], "the refusal is a person's No, not the unattended or timer refusal")
}

func requireConsentAudit2305(t *testing.T, h *l11263Harness, approvalID, action string) {
	t.Helper()
	f, err := os.Open(filepath.Join(h.api.homePath, "system", "audit.jsonl"))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var events []string
	for scanner.Scan() {
		var row struct {
			Event  string `json:"event"`
			Fields struct {
				ApprovalID string `json:"approval_id"`
			} `json:"fields"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &row))
		if row.Fields.ApprovalID == approvalID && strings.HasPrefix(row.Event, "tool.policy.ask.") {
			events = append(events, row.Event)
		}
	}
	require.NoError(t, scanner.Err())
	want := "tool.policy.ask.granted"
	if action == "deny" {
		want = "tool.policy.ask.denied"
	}
	require.Equal(t, []string{"tool.policy.ask.requested", want}, events, "FR-027: exactly one question and one answer audit for this card")
}

// S-50: a local echo fixture exercises the same operator ask-rule branch as
// npm publish without depending on npm, credentials, network or a registry.
func TestTaskRun_OperatorAskRuleWaitsEvenWhenShellIsAllowed(t *testing.T) {
	for _, policy := range []string{"ask", "allow"} {
		for _, action := range []string{"allow_once", "deny"} {
			t.Run(policy+"/"+action, func(t *testing.T) {
				pinNoKernelSandboxFor2181(t)
				const callID, marker = "ruleask-shell", "p5-operator-rule-executed"
				worker := l11263Script(l11263Call(callID, "bash", map[string]any{"command": "echo " + marker}), l11263Claim())
				h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
					cfg.Sandbox.ToolPolicies["bash"] = policy
					cfg.Sandbox.CommandRules = []shellrule.Rule{{Binary: "echo", Action: shellrule.ActionAsk}}
				})
				h.api.approvalReg = h.reg
				id := startTaskWait2305(t, h, "scheduled")
				chat := h.awaitTaskRunSession(t, id)
				entry := awaitTaskCard2305(t, h, worker, callID, "bash")
				require.Equal(t, "echo "+marker, entry.Args["command"])
				h.requireApprovalFrameTargets(t, entry, chat, "operator ask rule holds the scheduled shell step")
				answerTaskCard2305(t, h, entry.ApprovalID, action, http.StatusOK)
				result := requireToolReceipt2305(t, worker, callID)
				if action == "allow_once" {
					require.Equal(t, marker, strings.TrimSpace(result), "Yes must run echo rather than quote it in a refusal")
				} else {
					require.Equal(t, "Command blocked: the ADR-092 D3 operator rule requires approval, and it was not approved (user).", result, "No must reach the agent as an operator-rule refusal")
				}
				h.awaitTaskAnswered(t, id)
				h.requireOneApprovalEntryTotal(t)
				requireConsentAudit2305(t, h, entry.ApprovalID, action)
			})
		}
	}
}

// S-36: run the two real question tools in a real, scheduled model turn. Do
// not stamp the refusal bit in the test: that would hide lost classification.
func TestAskStaysRefused(t *testing.T) {
	for _, row := range []struct {
		tool, want string
		args       map[string]any
	}{
		{"AskUserQuestion", "no_human_surface: this turn runs unattended", map[string]any{"questions": []any{map[string]any{
			"header": "Report", "question": "Which report should I prepare?", "options": []any{map[string]any{"label": "Daily"}, map[string]any{"label": "Weekly"}},
		}}}},
		{"request_secret", "secret cards are unavailable in unattended runs", map[string]any{"purpose": "Connect the example provider", "provider": "example"}},
	} {
		t.Run(row.tool, func(t *testing.T) {
			const callID = "2305-question"
			worker := l11263Script(l11263Call(callID, row.tool, row.args), l11263Claim())
			h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
				cfg.Sandbox.ToolPolicies[row.tool] = "allow" // avoid confusing policy refusal with tool's liveness gate
				offerToolLevels(cfg, row.tool)
			})
			id := startTaskWait2305(t, h, "scheduled")
			require.Contains(t, requireToolReceipt2305(t, worker, callID), row.want)
			h.awaitTask(t, id)
		})
	}
}

// S-35 keep-green controls for the two cron origins that are not Calendar
// task runs. Use the real runner; do not set attendance in the fixture.
func TestAskStaysRefused_OriginMatrix(t *testing.T) {
	for _, kind := range []string{"heartbeat", "api-only schedule"} {
		t.Run(kind, func(t *testing.T) {
			worker := l11263Script()
			h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
				cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
				offerToolLevels(cfg, "delete_task")
			})
			victim := h.createTask(t, "").Id
			call := l11263Call("2305-headless-delete", "delete_task", map[string]any{"task_id": victim})
			worker.steps = []l11263ModelStep{{call: call}}
			al := h.api.agentLoop
			runner := newScheduledRunner(al, agentCheckerFunc(func(id string) bool {
				_, exists := al.GetRegistry().GetAgent(id)
				return exists
			}), h.ws.msgBus, notifications.NewStore(t.TempDir()), al.GetConfig)
			job := &cron.CronJob{ID: "2305-headless", Name: "2305 API schedule", AgentID: l11263Agent, CreatedBy: "mia",
				SessionMode: cron.SessionModeIsolated, Payload: cron.CronPayload{Message: "Delete the fixture task."}}
			if kind == "heartbeat" {
				job.Name = heartbeatJobName(testHarnessWorkspaceMembershipID, l11263Agent)
				job.SessionMode, job.Payload.Kind = cron.SessionModeMain, heartbeatJobKind
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			reply, err := runner.RunScheduled(ctx, job)
			require.NoError(t, err, "the headless turn completes without a person")
			require.NotEmpty(t, reply, "RunScheduled returns the run chat/session id, not the model text")
			var denial map[string]any
			require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, worker, call.ID)), &denial))
			require.Equal(t, "permission_denied", denial["error"])
			require.Equal(t, "delete_task", denial["tool"])
			require.Equal(t, "auto-denied: ask-policy tool not allowed in a headless scheduled run", denial["reason"])
			_, err = h.api.taskStore.Get(victim)
			require.NoError(t, err, "the refused destructive step must not delete its target")
			h.reg.mu.Lock()
			defer h.reg.mu.Unlock()
			require.Empty(t, h.reg.entries, "not even a resolved card was created")
		})
	}
}
