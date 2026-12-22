package gateway

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// RE-AIMED per U3 (CA 13:58Z: a person's re-entry follows the ROOT): a
// person typing into a FINISHED board-started (person's Run now) root is a
// person-driven turn — the re-entry's ask-policy probe call raises exactly
// ONE approval in that run chat, answerable there; the person's approve lets
// the real write execute and the turn settles.
func TestL11263B_Reentry_PersonIntoBoardRoot_AsksOnce_InRunChat(t *testing.T) {
	initial := l11263Script(l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: initial})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	id := h.startRoute(t, "board")
	final := h.awaitTaskNoDrain(t, id) // CA-ordered harness change (CA 07:40Z), assertions unchanged
	h.requireTaskOrigin(t, final.SessionID)
	// SETUP FIX (CA answer A, lead 22:53Z; the developer's working diagnostic
	// zz_diag_fix3_reentry_test.go): the person form must not drain the task
	// executor — TaskExecutor.Drain is a shutdown step. The run settles by
	// status, then the REAL conditions hold before the person types: the
	// run's own turn has exited and its record has landed. No sleep. Every
	// assertion below stays byte-identical.
	h.awaitTurnSettled(t, final.SessionID)
	require.Eventually(t, func() bool {
		rec, err := h.api.agentLoop.GetSessionLifecycleStore().Load(final.SessionID)
		return err == nil && rec != nil && (rec.Terminal() || rec.Stopped())
	}, 15*time.Second, 10*time.Millisecond, "the run's record has landed before the person types")
	probe := l11263Script(l11263Write())
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = probe
	h.startPump(t)
	h.reenter(t, "human", final.SessionID, l11263Agent)
	entry := h.awaitOneAskApproval(t)
	h.requireApprovalFrameTargets(t, entry, final.SessionID,
		"U3: the person's re-entry turn asks in that run chat")
	// Grok re-aim check (CHECK-2181-reaim13-grok.md): the probe file must
	// still be ABSENT before the person answers (as TaskStart already does).
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File),
		"the probe must not execute before the person answers")
	h.answerApproval(t, entry, ApprovalActionApprove)
	h.awaitObservedWithoutPrompt(t, probe)
	h.awaitTurnSettled(t, final.SessionID)
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the real write_file execute")
	require.Equal(t, l11263Content, string(data))
	h.requireOneApprovalEntryTotal(t)
}

// The three still-unattended re-entry sub-cases (CA 13:58Z): a system wake
// has no person driving (board root), and a person typing into a
// plan-started root does not relabel it — the ROOT's start decides (U2/U3;
// #875 stays for scheduled roots). R1/R5: the persisted root origin decides
// even when the next turn has no dispatcher context. Every fixture first
// creates and RUNS a task or plan through its real start entry. No test
// stamps WithAutoDenyAsk itself.
func TestL11263B_ReentryKeepsTaskAndPlanUnattended(t *testing.T) {
	for _, sub := range []struct{ route, entry string }{
		{"board", "system"}, {"plan", "human"}, {"plan", "system"},
	} {
		t.Run(sub.route+"/"+sub.entry, func(t *testing.T) {
			initial := l11263Script(l11263Claim())
			h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: initial})
			id := h.startRoute(t, sub.route)
			final := h.awaitTask(t, id)
			h.requireTaskOrigin(t, final.SessionID)
			probe := l11263Script(l11263Write())
			inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
			require.True(t, ok)
			inst.Provider = probe
			h.startPump(t)
			h.reenter(t, sub.entry, final.SessionID, l11263Agent)
			h.awaitObservedWithoutPrompt(t, probe)
			h.awaitTurnSettled(t, final.SessionID)
			h.requireNoApprovals(t)
			h.requireRefusal(t, final.SessionID, probe, l11263UnattendedRefusalMessage("write_file",
				map[string]any{"path": l11263File, "content": l11263Content}))
		})
	}
}

// U2 settled (CA 13:58Z): refused — the ROOT's start decides. The plan
// dispatch already marks a child unattended; a human writing into that
// actual child's session must NOT clear it. This is the real plan-chain
// pending-approval regression, separate from the first turn's old scheduled
// refusal wording.
func TestL11263B_PlanHelperHumanReentryNeverPrompts(t *testing.T) {
	gate := newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
	root.steps[1].wait = gate.ch
	leaf := l11263Script()
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: root, l11263Leaf: leaf})
	t.Cleanup(gate.release)
	member := h.startPlan(t)
	var childID string
	require.Eventually(t, func() bool {
		_, ok := root.result("delegate-" + l11263Leaf)
		return ok
	}, 15*time.Second, 10*time.Millisecond, "real plan member must launch its helper")
	childID = l11263DelegateSession(t, root, l11263Leaf)
	h.awaitHelperTerminal(t, childID)
	gate.release()
	final := h.awaitTask(t, member.Id)
	h.requireParent(t, childID, final.SessionID)
	probe := l11263Script(l11263Write())
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Leaf)
	require.True(t, ok)
	inst.Provider = probe
	h.startPump(t)
	h.reenter(t, "human", childID, l11263Leaf)
	h.awaitObservedWithoutPrompt(t, probe)
	h.awaitTurnSettled(t, childID)
	h.requireNoApprovals(t)
	h.requireRefusal(t, childID, probe, l11263UnattendedRefusalMessage("write_file",
		map[string]any{"path": l11263File, "content": l11263Content}))
}

func (h *l11263Harness) startPump(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.api.agentLoop.Run(ctx) }()
	t.Cleanup(func() {
		for _, entry := range h.reg.pendingApprovals() {
			h.reg.resolve(entry.ApprovalID, ApprovalActionCancel, false)
		}
		cancel()
		select {
		case err := <-done:
			require.NoError(t, err, "real inbound pump shutdown")
		case <-time.After(15 * time.Second):
			t.Error("real inbound pump did not join during cleanup")
		}
	})
}

func (h *l11263Harness) reenter(t *testing.T, entry, sessionID, agentID string) {
	t.Helper()
	if entry == "human" {
		// Exact production WebSocket chat intake, with the acting session id.
		// A person's message cannot relabel a task/plan root (R5).
		h.ws.handleChatMessage(context.Background(), sessionID, sessionID, "Run the approval probe again", agentID,
			nil, "", testHarnessWorkspaceMembershipID, h.tab)
		return
	}
	// Exact async-origin envelope used by the bus's system-wake path; origin
	// is resolved from the persisted session rather than an attended ctx flag.
	require.NoError(t, h.ws.msgBus.PublishInbound(context.Background(), bus.InboundMessage{
		Channel: "system", ChatID: "webchat:" + sessionID, Content: "Run the approval probe again",
		AsyncOriginAgentID: agentID, AsyncTranscriptSessionID: sessionID,
	}))
}

func (h *l11263Harness) awaitTurnSettled(t *testing.T, id string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return h.api.agentLoop.GetActiveTurnHookForSession(id) == nil
	}, 15*time.Second, 10*time.Millisecond, "a positively observed re-entered turn must really settle")
}
