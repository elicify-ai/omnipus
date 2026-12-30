package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// A restored chat without an earlier lifecycle record still shows the card for a task it starts.
func Test2181Frozen_LegacyChatNoRecord_RunTaskAsksInChat(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	// Use the normal parent chat for the run.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	created := h.createTask(t, "")
	setting := patchTask(t, h.api, created.Id, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, setting.Code, "turn on approvals for this task: %s", setting.Body.String())
	caller := l11263Script(l11263Call("start-task", "run_task", map[string]any{"task_id": created.Id}))
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Provider = caller
	h.startPump(t)

	// The person's legacy chat: a real webchat session with the workspace
	// stamped on its meta and NO lifecycle record — the person typed there,
	// whatever predates the record store.
	chatMeta, err := h.api.agentLoop.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	wsID := testHarnessWorkspaceMembershipID
	require.NoError(t, h.api.agentLoop.GetSessionStore().SetMeta(chatMeta.ID, session.MetaPatch{WorkspaceID: &wsID}))
	_, loadErr := h.api.agentLoop.GetSessionLifecycleStore().Load(chatMeta.ID)
	require.ErrorIs(t, loadErr, session.ErrLifecycleNotFound,
		"instrument: the legacy chat has no lifecycle record before the person's message")

	h.ws.handleChatMessage(context.Background(), chatMeta.ID, chatMeta.ID, "Run the task", "mia",
		nil, "", testHarnessWorkspaceMembershipID, h.tab)

	// The person's turn really executes run_task (dispatch, never a refusal).
	var result string
	var gotResult bool
	require.Eventually(t, func() bool {
		result, gotResult = caller.result("start-task")
		return gotResult
	}, 15*time.Second, 10*time.Millisecond, "the person's chat turn must really execute run_task")
	var receipt map[string]any
	require.NoError(t, json.Unmarshal([]byte(result), &receipt), "%s", result)
	require.NotEmpty(t, receipt["session_id"], "run_task must dispatch from the legacy chat, not return a policy refusal")
	runSession, _ := receipt["session_id"].(string)

	// The first message records the origin of the restored chat.
	rec, err := h.api.agentLoop.GetSessionLifecycleStore().Load(chatMeta.ID)
	require.NoError(t, err, "admission must have created the legacy chat's root record")
	require.NotNil(t, rec.Origin)
	require.Equal(t, session.OriginKindChat, rec.Origin.Kind,
		"instrument: the admitted record carries the chat origin the walk reads")

	// The ask lands in the legacy chat itself — one approval, the person
	// answers it there, and the real write lands.
	entry := h.awaitOneAskApproval(t)
	require.Equal(t, runSession, entry.SessionID, "the request belongs to the task run")
	h.requireApprovalFrameTargets(t, entry, chatMeta.ID,
		"the legacy chat's approval is answerable in that chat")
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File),
		"the probe must not execute before the person answers")
	h.awaitApprovalWaits(t, entry)
	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	require.Equal(t, runSession, final.SessionID, "the run that asked is the run that finishes")
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the real write_file execute")
	require.Equal(t, l11263Content, string(data))
	// The audit surface agrees: the person was ASKED, never auto-denied.
	require.Empty(t, l1AskDeniedSessionIDs(t, h, "write_file"),
		"the legacy chat's call was asked and answered by the person — no task-run auto-deny audit row may exist")
	h.requireOneApprovalEntryTotal(t)
}
