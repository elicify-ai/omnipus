package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// Waiting for an answer in the person's chat must not consume a task try.
func TestTaskRunApprovalHold2181_CaseB_CardInPersonChat_SpendsNoTries(t *testing.T) {
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Leaf: leaf})
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	endGate := make(chan struct{})
	root := &holdScriptRoot{
		pending:      func() bool { return len(h.reg.pendingApprovals()) > 0 },
		release:      leaf.observed,
		first:        []providers.ToolCall{l11263Delegate(l11263Leaf)},
		claim:        l11263Claim(),
		endGate:      endGate,
		gateEntered:  make(chan struct{}),
		gateReturned: make(chan struct{}),
	}
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = root
	turns := countParentTurns(t, h, root.release)

	created := h.createTask(t, "")
	setting := patchTask(t, h.api, created.Id, `{"ask_before_approval_steps":true}`)
	require.Equal(t, http.StatusOK, setting.Code, "turn on approvals for this task: %s", setting.Body.String())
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
	waiting, err := h.api.agentLoop.GetSessionStore().GetMeta(entry.SessionID)
	require.NoError(t, err)
	require.Equal(t, runSession, waiting.ParentSessionID, "the request belongs to the helper of this run")
	h.requireApprovalFrameTargets(t, entry, chatMeta.ID, "the helper card is shown in the person's chat")
	// Baselines while the card is pending and the parent's first turn has not
	// ended: its closing model call (call 2) is held at endGate — and the
	// test now ASSERTS that premise, state-based, before it reads anything:
	// call 2 has begun and is parked at the gate, has not returned, and the
	// parent's first turn has not ended (no turn_end on the bus). Without
	// this the lost hold was invisible (the assertions happened not to
	// depend on the order; see #1125 addition 8).
	require.Eventually(t, func() bool { return root.count() == 2 }, 10*time.Second, 10*time.Millisecond,
		"SETUP: the parent's closing call of its first turn has started while the card waits")
	requireParentTurnHeld(t, root, turns, "SETUP")
	rootCalls, rootTurns := root.count(), turns.n()
	require.Equal(t, 1, rootTurns, "SETUP: the parent is still in its first turn when the card is pending")
	require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id), "SETUP: no goal try is spent before the card is pending")
	// The same premise once more, now that the baselines are read: a turn
	// that ended in between must be red too, not silently accepted.
	requireParentTurnHeld(t, root, turns, "SETUP: after the baselines")
	close(endGate) // the parent ends its first turn now, with the card still waiting

	// A fixed window, not an event wait: "the card is still waiting" is an
	// ongoing state with no event that ends it, so the hold is checked over a
	// span long enough for an unblocked run to spend a try.
	deadline := time.Now().Add(holdHoldTime)
	for time.Now().Before(deadline) {
		require.Equal(t, rootTurns, turns.n(), "while the card waits in the person chat, the parent starts no new goal turn")
		require.Equal(t, rootCalls, root.count(), "and makes no model call")
		require.Equal(t, 0, holdGoalTriesUsed(t, h, created.Id), "no goal try is spent while the card waits")
		current, err := h.api.taskStore.Get(created.Id)
		require.NoError(t, err)
		require.Equal(t, task.StatusInProgress, current.Status, "the run stays live while the card waits")
		require.Equal(t, runSession, current.SessionID, "the run is not restarted in a new session")
		time.Sleep(50 * time.Millisecond)
	}
}

// requireParentTurnHeld asserts case B's held premise, state-based - the
// parent's closing call (call 2) has begun and is parked at endGate, has not
// returned, and the parent's first turn has not ended yet (no turn_end on the
// bus), all while the card waits. It uses only what the script (gateEntered/
// gateReturned) and holdTurnCounter (snapshot) already know: no sleep, no
// reading of internal app state, no extended limit. It runs once before the
// baselines are read and once directly before close(endGate), so a turn that
// ended in between is red too.
func requireParentTurnHeld(t *testing.T, root *holdScriptRoot, turns *holdTurnCounter, label string) {
	t.Helper()
	require.Eventually(t, root.gateEnteredClosed, holdEndBound, 10*time.Millisecond,
		label+": the parent's call 2 is parked at endGate - the hold is real, the call has begun and not returned")
	require.False(t, root.gateReturnedClosed(),
		label+": the parent's call 2 has not returned while the card waits")
	_, ends, _ := turns.snapshot()
	require.Equal(t, 0, ends, label+": the parent's first turn has not ended while the card waits (no turn_end yet)")
}
