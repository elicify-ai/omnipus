package gateway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// #2181 F-O1D-1, B4 case (b): a task run started from a person's chat raises
// its helper's card in THAT person chat, not in the run's own chat. While the
// card waits, the run's goal loop must hold exactly as in case (a): no new
// goal turn (zero model calls) and no try spent, and the run stays live.
func TestTaskRunApprovalHold2181_CaseB_CardInPersonChat_SpendsNoTries(t *testing.T) {
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Leaf: leaf})
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	endGate := make(chan struct{})
	root := &holdScriptRoot{
		pending: func() bool { return len(h.reg.pendingApprovals()) > 0 },
		release: leaf.observed,
		first:   []providers.ToolCall{l11263Delegate(l11263Leaf)},
		claim:   l11263Claim(),
		endGate: endGate,
	}
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = root
	turns := countParentTurns(t, h, root.release)

	created := h.createTask(t, "")
	caller := l11263Script(l11263Call("start-task", "run_task", map[string]any{"task_id": created.Id}))
	mia, ok := h.api.agentLoop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	mia.Provider = caller
	h.startPump(t)
	// The person's chat, in the production chat fixture shape (as in
	// TestL11263B_ChatRunTask_AsksOnce_InChatOrigin).
	chatMeta, err := h.api.agentLoop.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	wsID := testHarnessWorkspaceMembershipID
	require.NoError(t, h.api.agentLoop.GetSessionStore().SetMeta(chatMeta.ID, session.MetaPatch{WorkspaceID: &wsID}))
	require.NoError(t, h.api.agentLoop.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: chatMeta.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindChat}, AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, OwnerScopeKind: session.OwnerScopeHuman,
	}))
	h.ws.handleChatMessage(context.Background(), chatMeta.ID, chatMeta.ID, "Run the task", "mia",
		nil, "", testHarnessWorkspaceMembershipID, h.tab)
	var result string
	var gotResult bool
	require.Eventually(t, func() bool {
		result, gotResult = caller.result("start-task")
		return gotResult
	}, 15*time.Second, 10*time.Millisecond, "SETUP: the person's chat turn really runs run_task")
	var receipt map[string]any
	require.NoError(t, json.Unmarshal([]byte(result), &receipt), "%s", result)
	runSession, _ := receipt["session_id"].(string)
	require.NotEmpty(t, runSession, "SETUP: run_task dispatched a run")

	entry := h.awaitOneAskApprovalFor(t, "write_file")
	require.Equal(t, l11263Leaf, entry.AgentID, "SETUP: the card is the delegated helper's")
	h.requireApprovalFrameTargets(t, entry, chatMeta.ID, "SETUP: B4 case (b): the helper's card is raised in the person chat")
	// Baselines while the card is pending and the parent's first turn has not
	// ended: its closing model call (call 2) is held at endGate.
	require.Eventually(t, func() bool { return root.count() == 2 }, 10*time.Second, 10*time.Millisecond,
		"SETUP: the parent's closing call of its first turn has started while the card waits")
	rootCalls, rootTurns := root.count(), turns.n()
	require.Equal(t, 1, rootTurns, "SETUP: the parent is still in its first turn when the card is pending")
	require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id), "SETUP: no goal try is spent before the card is pending")
	close(endGate) // the parent ends its first turn now, with the card still waiting

	// A fixed window, not an event wait: "the card is still waiting" is an
	// ongoing state with no event that ends it, so the hold is checked over a
	// span far longer than the fake parent needs to spend tries (CA ruling
	// #cross-team 1583489720610983968).
	deadline := time.Now().Add(holdHoldTime)
	for time.Now().Before(deadline) {
		require.Equal(t, rootTurns, turns.n(), "F-O1D-1 case (b): while the card waits in the person chat, the parent starts no new goal turn")
		require.Equal(t, rootCalls, root.count(), "F-O1D-1 case (b): and makes no model call")
		require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id), "F-O1D-1 case (b): no goal try is spent while the card waits")
		current, err := h.api.taskStore.Get(created.Id)
		require.NoError(t, err)
		require.Equal(t, task.StatusInProgress, current.Status, "F-O1D-1 case (b): the run stays live while the card waits")
		require.Equal(t, runSession, current.SessionID, "F-O1D-1 case (b): the run is not restarted in a new session")
		time.Sleep(50 * time.Millisecond)
	}
}
