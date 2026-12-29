package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// A plan with a starting chat shows its member's card in that chat. A
// plan without a starting chat shows the card in the member run.
func TestApprovalCardPlacePlanFollowsStarter(t *testing.T) {
	for _, starter := range []string{"chat", "board", "no-chat"} {
		t.Run(starter, func(t *testing.T) {
			fromChat := starter == "chat"
			worker := l11263Script(l11263Write(), l11263Claim())
			h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
				offerToolLevels(cfg, "create_plan", "execute_plan")
				cfg.Sandbox.ToolPolicies["create_plan"] = "allow"
			})
			h.startPump(t)
			var chat, planID string
			if fromChat {
				chat = openPlacementChat(t, h, placementWorkspace)
				caller := l11263Script(l11263Call("make-plan", "create_plan", map[string]any{
					"workspace_id": placementWorkspace, "owner_agent_id": "mia", "title": "Prepare a note",
					"rationale": "One member can write and check the note.",
					"dod":       []any{map[string]any{"kind": "prose", "text": "The note is ready."}},
				}))
				sendPlacementChat(t, h, caller, chat, placementWorkspace)
				planID = placementReceiptID(t, caller, "make-plan", "plan_id")
				h.awaitTurnSettled(t, chat)
			} else {
				body := fmt.Sprintf(`{"workspace_id":%q,"title":"Prepare a note","owner_agent_id":"mia","dod":%s}`, placementWorkspace, validDoDJSON)
				resp := postPlan(t, h.api, placementWorkspace, body)
				require.Equal(t, http.StatusCreated, resp.Code, "create the plan: %s", resp.Body.String())
				var created gen.Plan
				require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &created))
				planID = created.Id
			}
			member := h.createTask(t, planID)
			enablePlacementTaskApprovals(t, h, member.Id)
			if fromChat {
				caller := l11263Script(l11263Call("start-plan", "execute_plan", map[string]any{"plan_id": planID}))
				sendPlacementChat(t, h, caller, chat, placementWorkspace)
				require.Equal(t, planID, placementReceiptID(t, caller, "start-plan", "plan_id"))
			} else if starter == "no-chat" {
				instance, ok := h.api.agentLoop.GetRegistry().GetAgent("mia")
				require.True(t, ok)
				result := instance.Tools.Execute(toolsContextL11263(placementWorkspace), "execute_plan", map[string]any{"plan_id": planID})
				require.NotNil(t, result)
				require.False(t, result.IsError, "start the plan without a chat: %s", result.ForLLM)
			} else {
				resp := postPlanAction(t, h.api, planID, "approve")
				require.Equal(t, http.StatusOK, resp.Code, "approve the plan: %s", resp.Body.String())
			}
			stored, err := h.api.planStore.Get(planID)
			require.NoError(t, err)
			require.Equal(t, chat, stored.OriginSessionID)
			if starter == "board" {
				require.Nil(t, stored.InitiatedBy, "the plan was started from the board")
			} else {
				require.NotNil(t, stored.InitiatedBy, "the plan was started by its owner")
				require.Equal(t, "mia", stored.InitiatedBy.AgentID)
			}
			h.pe.Tick(context.Background())
			run := h.awaitTaskRunSession(t, member.Id)
			shown := run
			if fromChat {
				shown = chat
			}
			entry := placementEntry(t, h, worker, "approval-write", "write_file", run)
			placementLive(t, h, entry, shown, placementWorkspace, false)
			placementSnapshot(t, h, run, entry, shown, placementWorkspace)
			placementAnswer(t, h, entry.ApprovalID, "deny", http.StatusOK)
			h.awaitTaskAnswered(t, member.Id)
		})
	}
}

// Starting the task in a second chat keeps its card in the chat that created
// it. The displayed workspace follows that chat, not the run.
func TestApprovalCardPlaceCreationChatWins(t *testing.T) {
	for _, moved := range []bool{false, true} {
		name := "same-workspace"
		if moved {
			name = "stored-chat-in-another-workspace"
		}
		t.Run(name, func(t *testing.T) {
			worker := l11263Script(l11263Write(), l11263Claim())
			h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
				offerToolLevels(cfg, "create_task")
				cfg.Sandbox.ToolPolicies["create_task"] = "allow"
			})
			var chatA, id string
			shownWorkspace := placementWorkspace
			store := h.api.agentLoop.GetSessionStore()
			if moved {
				// Exercise a stored origin in another workspace without moving
				// a conversation or assuming create_task saves foreign origins.
				shownWorkspace = "ws-placement-origin"
				seedWorkspaceFileWithTeam(t, h.api.homePath, shownWorkspace, []string{"mia"})
				chatA = openPlacementChat(t, h, shownWorkspace)
				var criteria, dod []task.AcceptanceCriterion
				require.NoError(t, json.Unmarshal([]byte(validCriteriaJSON), &criteria))
				require.NoError(t, json.Unmarshal([]byte(validDoDJSON), &dod))
				stored := &task.Task{
					Title: "Write a note", Prompt: "Write one line.", WorkspaceID: placementWorkspace,
					AgentID: l11263Agent, OriginSessionID: chatA, Status: task.StatusNext, Criteria: criteria,
				}
				require.NoError(t, h.api.taskStore.Create(stored))
				require.NoError(t, h.api.syncTaskGoalRecord(stored, true, dod, true))
				id = stored.ID
				enablePlacementTaskApprovals(t, h, id)
				persisted, err := h.api.taskStore.Get(id)
				require.NoError(t, err)
				require.Equal(t, placementWorkspace, persisted.WorkspaceID)
				require.Equal(t, chatA, persisted.OriginSessionID)
				h.startPump(t)
			} else {
				chatA, id = createPlacementTaskInChat(t, h)
			}
			shownMain, err := store.GetOrCreateMainSession(shownWorkspace, "mia")
			require.NoError(t, err)
			runMain, err := store.GetOrCreateMainSession(placementWorkspace, l11263Agent)
			require.NoError(t, err)
			require.Equal(t, map[string]bool{shownMain.ID: false, runMain.ID: false}, placementSidebar(t, h, shownMain.ID, runMain.ID))

			chatB := openPlacementChat(t, h, placementWorkspace)
			require.NotEqual(t, chatA, chatB)
			caller := l11263Script(placementRunCall(id))
			sendPlacementChat(t, h, caller, chatB, placementWorkspace)
			run := placementRunFromReceipt(t, h, id, caller)
			entry := placementEntry(t, h, worker, "approval-write", "write_file", run)
			placementLive(t, h, entry, chatA, shownWorkspace, false)
			placementSnapshot(t, h, chatB, entry, chatA, shownWorkspace)
			placementNotification(t, h, notifications.TypeApprovalRequested, "approval:"+entry.ApprovalID, chatA, shownWorkspace)
			require.Equal(t, map[string]bool{shownMain.ID: true, runMain.ID: false}, placementSidebar(t, h, shownMain.ID, runMain.ID))
			placementAnswer(t, h, entry.ApprovalID, "deny", http.StatusOK)
			h.awaitTaskAnswered(t, id)
		})
	}
}

func createPlacementTaskInChat(t *testing.T, h *l11263Harness) (chat, id string) {
	t.Helper()
	chat = openPlacementChat(t, h, placementWorkspace)
	caller := l11263Script(l11263Call("make-task", "create_task", map[string]any{
		"workspace_id": placementWorkspace, "title": "Write a note", "prompt": "Write one line.", "agent_id": l11263Agent,
		"criteria": []any{map[string]any{"kind": "prose", "text": "The note has one line."}},
		"dod":      []any{map[string]any{"kind": "prose", "text": "The note is saved."}},
	}))
	h.startPump(t)
	sendPlacementChat(t, h, caller, chat, placementWorkspace)
	id = placementReceiptID(t, caller, "make-task", "task_id")
	h.awaitTurnSettled(t, chat)
	stored, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.Equal(t, chat, stored.OriginSessionID, "creating the task records the first chat")
	advanceTaskToNext(t, h.api, id)
	enablePlacementTaskApprovals(t, h, id)
	return chat, id
}

func placementReceiptID(t *testing.T, model *l11263Provider, call, key string) string {
	t.Helper()
	result := placementReceipt(t, model, call)
	var receipt map[string]any
	require.NoError(t, json.Unmarshal([]byte(result), &receipt), "the call must succeed: %s", result)
	id, ok := receipt[key].(string)
	require.True(t, ok, "the receipt must name %s", key)
	require.NotEmpty(t, id, "the receipt must name %s", key)
	return id
}

// A chat's timed card and a task's waiting card can coexist. Answering the
// timed card must leave the older card waiting for its own answer.
func TestApprovalCardPlaceTimedAnswerLeavesTaskCard(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: worker})
	id := createPlacementTask(t, h)
	gate := newL11263Latch()
	t.Cleanup(gate.release)
	caller := l11263Script(placementRunCall(id), l11263Call("chat-write", "write_file", map[string]any{
		"path": "chat-note.txt", "content": "a chat note",
	}))
	caller.steps[1].wait = gate.ch
	chat := openPlacementChat(t, h, placementWorkspace)
	h.startPump(t)
	sendPlacementChat(t, h, caller, chat, placementWorkspace)
	run := placementRunFromReceipt(t, h, id, caller)
	waiting := placementEntry(t, h, worker, "approval-write", "write_file", run)
	placementLive(t, h, waiting, chat, placementWorkspace, false)
	gate.release()
	var timed *approvalEntry
	require.Eventually(t, func() bool {
		for _, pending := range h.reg.pendingApprovals() {
			if pending.ToolCallID == "chat-write" {
				timed = pending
				return true
			}
		}
		return false
	}, 15*time.Second, 10*time.Millisecond, "the chat must also ask before its write")
	require.Equal(t, chat, timed.SessionID)
	require.NotEqual(t, waiting.ApprovalID, timed.ApprovalID)
	placementLive(t, h, timed, chat, placementWorkspace, true)
	placementAnswer(t, h, timed.ApprovalID, "allow_once", http.StatusOK)
	require.Equal(t, "File written: chat-note.txt\nlink: omnipus://file/"+placementWorkspace+"/chat-note.txt", placementReceipt(t, caller, "chat-write"))
	placementResolved(t, h, timed, chat)
	require.True(t, h.reg.isPending(waiting.ApprovalID))
	placementSnapshot(t, h, chat, waiting, chat, placementWorkspace)
	placementAnswer(t, h, waiting.ApprovalID, "deny", http.StatusOK)
	h.awaitTaskAnswered(t, id)
}
