package gateway

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors
//
// Epic #2181 test for spec §16 H-3a — spec
// docs/internal/specs/delegation-control-2181-spec.md §16 H-3a ("Person
// presses Run now on a task whose helper needs `bash` under Ask" →
// "Approval shows in the run's chat"), §4 US-4 row T2 / case (a) ("the
// approval request appears in that run's own chat"): the approval must be
// raised FOR the run's own chat so the run chat can answer it, and answering
// it in either chat resolves it in both with no card left pending in the
// other.
//
// PLAN (elicify-test-writing step 1)
//   - Behaviour under test: the REAL Run-now → approval → card path — the
//     TaskExecutor's StartTaskNowAs (the Board's Start Task handler entry),
//     the run's own ask-policy bash call, the production approver adapter
//     (policyApproverAdapter → approvalRegistryV2 → WSHandler broadcast),
//     and the production resolution entry (resolveAnswer, the REST approve/
//     deny route's call).
//   - Specification source: the rows above. Never the code's current output.
//   - Unit boundary: real loop, executor, launcher, stores, registry and WS
//     handler; the model is scripted; the WS connection is a captured
//     in-process conn (the same capture every gateway approval test uses).
//   - Expected values: the card's target chat — production stores it in the
//     frame's root_session_id with session_id as the acting session; the SPA
//     renders the card in root_session_id ?? session_id
//     (src/components/agents/ToolApprovalPanel.tsx "approvalChatId"). Case
//     (a): that target is the RUN session. Resolution: one entry, terminal
//     after the answer, nothing pending left for either chat.
//   - Observed failure (live): the card lands in Mia's MAIN session chat;
//     the run chat shows "Waiting for your approval - bash" with nothing to
//     answer, also after a reload.
//   - Mutations to confirm the test catches: re-pointing the frame's target
//     at the acting session; dropping the resolution broadcast.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// h3aAskBashStub is the ask-policy tool of the run: named "bash".
type h3aAskBashStub struct {
	tools.BaseTool
}

func (s *h3aAskBashStub) Name() string { return "bash" }
func (s *h3aAskBashStub) Description() string {
	return "Test-only stub named bash for the #2181 H-3a run-chat row"
}
func (s *h3aAskBashStub) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"command": map[string]any{"type": "string"},
	}}
}
func (s *h3aAskBashStub) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (s *h3aAskBashStub) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	return &tools.ToolResult{ForLLM: "bash stub executed"}
}

// TestRunNow_ApprovalTargetsTheRunChat_H3a_2181 — spec §16 H-3a / T2 / AS-1.
//
// One client on the run chat, one on the main chat; the answer goes through
// the production entry from one client and the OTHER client must receive
// tool_approval_resolved for the same approval id, with the card GONE from
// each chat's pending list (the session_state a reload or fresh fetch shows)
// — not just the frame arrival. Production's resolution entry carries no
// chat identity (resolveAnswer takes the approval id and the answering
// user), so "from the run chat" and "from the main chat" drive the same
// entry; both orders are exercised as sub-cases over independent harnesses.
func TestRunNow_ApprovalTargetsTheRunChat_H3a_2181(t *testing.T) {
	t.Run("answer from the run chat's client", func(t *testing.T) {
		driveH3aRunChatApproval(t, true)
	})
	t.Run("answer from the main chat's client", func(t *testing.T) {
		driveH3aRunChatApproval(t, false)
	})
}

func driveH3aRunChatApproval(t *testing.T, answerFromRunChat bool) {
	// The live H-3a topology: the person's Run-now run (mia) DELEGATES a
	// helper; the HELPER's ask-policy bash call is the approval that must
	// target the run's own chat. The helper session is a delegate child of
	// the run session, whose chain reaches mia's main — that chain walk is
	// exactly what today puts the card in the main chat.
	miaScript := testutil.NewScenario().
		WithToolCall("delegate", `{"action":"run","agent_id":"worker","task":"use the bash tool to write note-2181.txt with echo hi"}`).
		WithText("started the helper")
	for i := 0; i < 8; i++ {
		miaScript = miaScript.WithText("nothing further to add")
	}
	workerScript := testutil.NewScenario().
		WithToolCall("bash", `{"command":"echo hi > note-2181.txt"}`).
		WithText("done")
	for i := 0; i < 8; i++ {
		workerScript = workerScript.WithText("nothing further to add")
	}

	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	tmpDir := t.TempDir()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080, DevModeBypass: true},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: tmpDir, DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens: 4096, MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Home: tmpDir}, {ID: "worker", Home: tmpDir}},
		},
		Sandbox: config.OmnipusSandboxConfig{ToolPolicies: config.DefaultConfig().Sandbox.ToolPolicies},
	}
	al := mustAgentLoop(t, cfg, msgBus, miaScript)
	// ADR-091's launch primitive on the LOOP, exactly as gateway boot wires it
	// (gateway_boot.go::NewSteerLauncher(stg.agentLoop)) and as every pkg/agent
	// delegation fixture does: the harness's installTestSessionLauncher puts
	// the launcher on the task executor only, so wireSessionMessagingForAgent
	// left every delegate tool fail-closed ("delegate: no session launcher
	// configured") and the run's turn could never dispatch the helper.
	al.SetSteerSessionLauncher(agent.NewSteerLauncher(al))
	// The gateway's REAL main resolver on the executor — the exact pair
	// gateway_boot wires (gateway_boot.go::SetMainSessionResolver). Without it
	// assigneeMain resolves no main and the run session launches parentless,
	// so the approval card walk would land on the run chat itself (a false
	// green); with it the run is a child of mia's computed main — the live
	// topology (the walk reaches the main chat).
	if te := agent.GetTaskExecutor(al); te != nil {
		te.SetMainSessionResolver(taskMainResolver{api: &restAPI{
			agentLoop: al, homePath: config.OmnipusHomeDir(),
		}})
	}
	if inst, ok := al.GetRegistry().GetAgent("worker"); ok {
		inst.Provider = workerScript // the helper's own scripted turn
	}
	handler := newWSHandler(msgBus, al, "")

	// The ask-policy surface: bash registered, bash→ask on the shipped
	// ceiling (the shape production writes), the PRODUCTION approver adapter
	// (registry + WS broadcast), exactly as gateway boot wires it.
	al.RegisterTool(&h3aAskBashStub{})
	for _, agentID := range al.GetRegistry().ListAgentIDs() {
		inst, ok := al.GetRegistry().GetAgent(agentID)
		if !ok {
			continue
		}
		global := map[string]config.ToolPolicy{}
		for name, policy := range config.DefaultConfig().Sandbox.ToolPolicies {
			global[name] = config.ToolPolicy(policy)
		}
		global["bash"] = config.ToolPolicyAsk
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{
			GlobalPolicies: global,
			Policies:       map[string]config.ToolPolicy{},
		})
	}
	reg := newApprovalRegistryV2(64, 120*time.Second)
	handler.approvalRegV2 = reg
	// The registry's resolution listener, exactly as gateway.go wires it: one
	// pending→terminal transition broadcasts tool_approval_resolved to EVERY
	// connected client — the wire mechanism by which an answer in either chat
	// resolves the card in both.
	reg.setResolutionListener(handler.broadcastToolApprovalResolved)
	al.SetToolApprover(newPolicyApproverAdapter(reg, handler))

	// Two clients, two chats: one on the run chat, one on the main chat. Both
	// connect BEFORE the run starts. Production raises the card itself
	// (policyApproverAdapter.awaitOutcome) and announces it right after the
	// entry is registered, so a client that connects in that gap misses the
	// announcement — and a test-side re-announcement would deliver the card
	// TWICE, leaving a stale duplicate in the queue that the resolution read
	// then picks up. Connected first, each client receives the production
	// announcement exactly once, and the oracle below counts frames instead
	// of trusting first delivery. Production broadcasts fan out to every
	// connected client, so both tabs hold the card; the chats differ in which
	// chat the card TARGETS (the oracle below) and which client counts as
	// the answerer.
	wcRun := &wsConn{sendCh: make(chan []byte, 512), doneCh: make(chan struct{}), userID: "mia"}
	wcMain := &wsConn{sendCh: make(chan []byte, 512), doneCh: make(chan struct{}), userID: "mia"}
	handler.mu.Lock()
	if handler.sessions == nil {
		handler.sessions = make(map[string]*wsConn)
	}
	handler.sessions["mia-run-chat"] = wcRun
	handler.sessions["mia-main-chat"] = wcMain
	handler.mu.Unlock()

	// The person's Run now (the Board's Start Task entry).
	oneAttempt := 1
	tk := &task.Task{
		Title: "H-3a 2181 run-chat card", Prompt: "run the ask-policy tool",
		AgentID: "mia", Action: task.ActionLLM, Priority: 3,
		WorkspaceID: testHarnessWorkspaceMembershipID,
		Status:      task.StatusNext, MaxAttempts: &oneAttempt,
	}
	require.NoError(t, json.Unmarshal([]byte(`{"ask_before_approval_steps":true}`), tk))
	require.NoError(t, agent.GetTaskStore(al).Create(tk))
	stored, err := agent.GetTaskStore(al).Get(tk.ID)
	require.NoError(t, err)
	checkStoredTaskBox2305(t, stored)
	runSession, err := agent.GetTaskExecutor(al).StartTaskNowAs(context.Background(), tk.ID, nil)
	require.NoError(t, err, "SETUP: the person's Run now errored")
	require.NotEmpty(t, runSession)

	// The card, as production broadcasts it while the person's answer is
	// pending: read the tool_approval_required frame off a live connection.
	entry := func() *approvalEntry {
		require.Eventually(t, func() bool { return len(reg.pendingApprovals()) >= 1 },
			45*time.Second, 25*time.Millisecond,
			"SETUP: the helper's ask-policy bash call never raised an approval in the production registry")
		return reg.pendingApprovals()[0]
	}()
	// SETUP facts, as production actually stores them: the delegated
	// helper's subturn runs under the PARENT's session identity —
	// steer.launch subturn model, session_key = run session, label = child:
	// the ask surfaces under the RUN session's identity, and the run session
	// is itself a child of mia's main — the ParentSessionID chain whose walk
	// (approvalSessionContext) today lands the card in the MAIN chat, the
	// observed defect.
	actingSession := entry.SessionID
	require.Equal(t, runSession, actingSession,
		"SETUP: the ask must surface under the run session's identity (the delegated "+
			"helper's subturn runs under the parent session; the live topology)")
	runMeta, merr := al.GetSessionStore().GetMeta(runSession)
	require.NoError(t, merr, "SETUP: the run session meta is unreadable")
	require.NotEmpty(t, runMeta.ParentSessionID,
		"SETUP: the run session must be a child of mia's main (the chain the card walk follows)")

	// The card, as PRODUCTION announces it: exactly one tool_approval_required
	// per client for this approval, then — after the answer — exactly one
	// tool_approval_resolved. The test never announces on its own; the client
	// queue never drops a queued frame silently — on overflow it closes the
	// client (ws_conn_queue.go), which the quiet-window check below fails on —
	// so a missing frame can only end in the reader's timeout fatal, never in
	// a silent pass; a second announcement of this card is a fatal too, never
	// a skip.
	raw := h3aReadApprovalFrame(t, wcRun, entry, "the run chat", false)
	h3aReadApprovalFrame(t, wcMain, entry, "the main chat", false)
	require.Equal(t, actingSession, raw["session_id"], "the acting session is the session the ask surfaced under")
	// The two chats' ids, as the frame names them: the run chat is the run
	// session; the main chat is the frame's current target (today the walk
	// root, post-fix wherever production points the card).
	mainChatID, _ := raw["root_session_id"].(string)
	if mainChatID == "" {
		mainChatID, _ = raw["session_id"].(string)
	}
	// Instrument check: BEFORE the answer, a fresh fetch (session_state) for
	// each chat must show the card in its pending list — otherwise the
	// gone-after assertions further down would be vacuous.
	for _, f := range []struct {
		name   string
		wc     *wsConn
		chatID string
	}{{"the run chat", wcRun, runSession}, {"the main chat", wcMain, mainChatID}} {
		snap := h3aDecodePendingList(t, handler.sessionStateBytes(f.wc, f.chatID), f.name)
		found := false
		for _, p := range snap {
			if p == entry.ApprovalID {
				found = true
			}
		}
		require.True(t, found,
			"%s: the pending card must be visible to a fresh fetch BEFORE the answer (instrument check)", f.name)
	}

	// ORACLE (spec §16 H-3a, case (a) / T2 / AS-1), stated as the person sees
	// it: the RUN chat must receive an ANSWERABLE approval — the chat a person
	// opens to answer the helper's ask. Production stores the answerable
	// card's chat as the frame's root_session_id ?? session_id (the SPA renders
	// it there); a card in the main chat may additionally exist as a pointer,
	// but the run chat itself must carry the answerable one.
	targetChat := raw["root_session_id"]
	if targetChat == nil {
		targetChat = raw["session_id"]
	}
	require.Equal(t, runSession, targetChat,
		"spec §16 H-3a (case a / T2 / AS-1): the run chat must receive an ANSWERABLE approval — "+
			"a person opening the run's own chat must be able to answer the helper's ask there "+
			"(production target chat = frame root_session_id ?? session_id); got %v — live today "+
			"the answerable card renders in mia's main-session chat and the run chat shows only "+
			"\"Waiting for your approval\" with nothing to answer, also after a reload",
		targetChat)

	// RESOLUTION (answering in either chat resolves it in both): answer
	// through the production resolution entry and assert nothing is left
	// pending for either chat.
	ok, _ := reg.resolveAnswer(entry.ApprovalID, ApprovalActionApprove, false, "mia", nil, 0)
	require.True(t, ok, "the production resolution entry must settle the pending approval")
	require.Eventually(t, func() bool {
		e := reg.get(entry.ApprovalID)
		return e == nil || e.state.isTerminal()
	}, 5*time.Second, 20*time.Millisecond, "the approval entry never settled after the answer")
	require.Empty(t, reg.pendingApprovals(),
		"no card may stay pending in either chat after the answer (one approval, resolved once)")

	// The answer in one chat must resolve the card in BOTH: the production
	// resolution broadcast — wired above exactly as gateway.go wires it —
	// must reach the OTHER client, and the
	// card must be GONE from each chat's pending list (the session_state a
	// reload or a fresh fetch shows), not merely cleared on the answering
	// tab. Production's resolution entry has no chat parameter, so the
	// sub-case's answerFromRunChat chooses which client counts as the
	// answerer; the entry call is identical either way.
	answerer, other := wcRun, wcMain
	answerName, otherName := "the run chat", "the main chat"
	if !answerFromRunChat {
		answerer, other = wcMain, wcRun
		answerName, otherName = "the main chat", "the run chat"
	}
	h3aReadApprovalFrame(t, answerer, entry, "answering client, "+answerName, true)
	h3aReadApprovalFrame(t, other, entry, "OTHER client, "+otherName, true)

	// No second announcement for this approval may arrive after the answer
	// either: one shared quiet-window drain of BOTH clients at the same
	// time, fatal on any further tool_approval_required for this id or a
	// second tool_approval_resolved for it. The queue never drops a frame
	// silently — on overflow it closes the client (ws_conn_queue.go), which
	// the drain fails on — so silence here is real silence, not a lost frame.
	h3aAssertNoDuplicateAnnouncement(t, wcRun, wcMain, entry)

	// Gone from each chat's pending list — the state a reload or a fresh
	// fetch shows for that chat. The OTHER chat first, then the answering
	// chat.
	otherChatID := mainChatID
	answerChatID := runSession
	if !answerFromRunChat {
		otherChatID = runSession
		answerChatID = mainChatID
	}
	for _, f := range []struct {
		name   string
		wc     *wsConn
		chatID string
	}{{"OTHER (" + otherName + ")", other, otherChatID}, {"answering (" + answerName + ")", answerer, answerChatID}} {
		snap := h3aDecodePendingList(t, handler.sessionStateBytes(f.wc, f.chatID), f.name)
		for _, p := range snap {
			require.NotEqual(t, entry.ApprovalID, p,
				"%s chat: the answered card must be GONE from the chat's pending list — what a reload or a fresh fetch shows", f.name)
		}
	}
}

// h3aDecodePendingList decodes the pending-approval ids out of a session_state
// payload (the reload/fresh-fetch view of a chat's cards).
func h3aDecodePendingList(t *testing.T, b []byte, label string) []string {
	t.Helper()
	require.NotNil(t, b, "%s: a fresh fetch must return a session_state payload", label)
	var snap struct {
		PendingApprovals []struct {
			ApprovalID string `json:"approval_id"`
		} `json:"pending_approvals"`
	}
	require.NoError(t, json.Unmarshal(b, &snap), "%s: session_state payload must decode", label)
	ids := make([]string, 0, len(snap.PendingApprovals))
	for _, p := range snap.PendingApprovals {
		ids = append(ids, p.ApprovalID)
	}
	return ids
}

// h3aFrameWaitTimeout bounds one wanted approval frame: long enough for a
// loaded machine, short enough that a missing broadcast fails loudly instead
// of hanging.
const h3aFrameWaitTimeout = 10 * time.Second

// h3aReadApprovalFrame reads frames off one client's queue in arrival order
// until the wanted approval frame for this approval arrives, and returns it.
// Frames of every other type are skipped (the run streams conversation
// traffic this oracle does not read). Any OTHER approval-typed frame is a
// fatal, never a skip: a tool_approval_required where the resolution was
// wanted is a second announcement of the same card (or a stale duplicate read
// in place of the answer); a tool_approval_resolved before the card is an
// impossible ordering; any approval frame naming a different id is
// cross-card contamination.
func h3aReadApprovalFrame(t *testing.T, wc *wsConn, entry *approvalEntry, label string, wantResolved bool) map[string]any {
	t.Helper()
	wantType := "tool_approval_required"
	if wantResolved {
		wantType = "tool_approval_resolved"
	}
	for {
		var b []byte
		select {
		case b = <-wc.sendCh:
		case <-time.After(h3aFrameWaitTimeout):
			t.Fatalf("%s: no %s frame for approval %s arrived — %s",
				label, wantType, entry.ApprovalID,
				"the card was never announced to a connected client, or an answer in one chat left the other chat's card pending")
		}
		var frame map[string]any
		require.NoError(t, json.Unmarshal(b, &frame), "%s: the queued frame must decode as JSON", label)
		gotType, _ := frame["type"].(string)
		switch gotType {
		case wantType:
			require.Equal(t, entry.ApprovalID, frame["approval_id"],
				"%s: the %s frame must name this approval", label, wantType)
			return frame
		case "tool_approval_required", "tool_approval_resolved":
			t.Fatalf("%s: got %q for approval %v where %q for approval %s was wanted — "+
				"a second delivery of an approval frame must fail the test, never be skipped",
				label, gotType, frame["approval_id"], wantType, entry.ApprovalID)
		default:
			// Any other frame type is outside this oracle; skip it.
		}
	}
}

// h3aAssertNoDuplicateAnnouncement drains BOTH clients' queues together for
// one shared quiet window after the answer and fails on any further
// tool_approval_required for this approval — a resolved card may not be
// re-announced either — or a second tool_approval_resolved for it: the
// comment above promises exactly one of each per client. Watching both
// clients in one select over the same deadline means a late frame in either
// chat cannot slip past while the other chat's window is open; the shared
// window is at least as long as the two former windows together (1500 ms).
// Silence is proof only while each client is still connected: a closed
// doneCh (ws_conn_queue.go closes a client whose queue overflows) is a
// fatal with that client's label, checked both in the select and again when
// the window ends. When the deadline fires, any frame already waiting in
// either queue is drained through the same check before returning, so a
// ready deadline cannot hide a duplicate that arrived at the same moment.
func h3aAssertNoDuplicateAnnouncement(t *testing.T, runWC, mainWC *wsConn, entry *approvalEntry) {
	t.Helper()
	deadline := time.NewTimer(1500 * time.Millisecond)
	defer deadline.Stop()
	check := func(b []byte, label string) {
		var frame map[string]any
		require.NoError(t, json.Unmarshal(b, &frame), "%s: the queued frame must decode as JSON", label)
		if frame["approval_id"] != entry.ApprovalID {
			return
		}
		gotType, _ := frame["type"].(string)
		switch gotType {
		case "tool_approval_required":
			t.Fatalf("%s: a SECOND tool_approval_required for approval %s arrived after the answer — the card was announced twice",
				label, entry.ApprovalID)
		case "tool_approval_resolved":
			t.Fatalf("%s: a SECOND tool_approval_resolved for approval %s arrived after the answer — the card was resolved twice",
				label, entry.ApprovalID)
		}
	}
	closed := func(label string) {
		t.Fatalf("%s: the client connection closed during the quiet window — silence on a closed connection is not proof", label)
	}
	checkClosed := func() {
		select {
		case <-runWC.doneCh:
			closed("the run chat")
		default:
		}
		select {
		case <-mainWC.doneCh:
			closed("the main chat")
		default:
		}
	}
	drain := func() bool {
		select {
		case b := <-runWC.sendCh:
			check(b, "the run chat")
			return true
		case b := <-mainWC.sendCh:
			check(b, "the main chat")
			return true
		default:
			return false
		}
	}
	for {
		select {
		case b := <-runWC.sendCh:
			check(b, "the run chat")
		case b := <-mainWC.sendCh:
			check(b, "the main chat")
		case <-runWC.doneCh:
			closed("the run chat")
		case <-mainWC.doneCh:
			closed("the main chat")
		case <-deadline.C:
			for drain() {
			}
			checkClosed()
			return
		}
	}
}
