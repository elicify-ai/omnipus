// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Issue #1231 rider (Team B closing sweep, 10 Dec 2026): one message sent to
// a STOPPED helper is stored as TWO user entries with the same text, 7 ms
// apart — the WebSocket chat send persists the browser entry with its client
// id first, then the revive path appends the same text again as an
// "-instruction-" transcript entry.
//
// ORACLE (never the code): the closing-sweep report
// /workspace/omnipus-coordination/closing-sweep-2026-12-10/results/
// 1231-tester-sonnet-3-2026-12-10.md (the lead's named validator report
// 1231-validator-opus-1-2026-12-10.md was not present in that directory when
// this test was written — the tester report above is the FAIL evidence the
// lead relayed) and issue #1231. Expected values, from that report:
//
//   - the person sends ONE message into a stopped helper's chat;
//   - the helper revives and runs again (lifecycle working);
//   - PASS is exactly ONE stored user entry carrying that text;
//   - the report observed TWO (ids "1dbd363c-…", a browser entry with a
//     client id, then "<sessionID>-instruction-4e482ef3-…" 7 ms later);
//   - the revived turn must also receive the text exactly once — a doubled
//     transcript would double the instruction in the model's input too.
//
// RED expectation on release f3b441f5: the stored count is 2 (the report's
// observed defect), so both counts fail with the observed number 2.
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: the composer send path into a stopped delegate
//     helper — the WebSocket chat handler's user-entry persist
//     (pkg/gateway/websocket_chat.go, the AppendTranscriptWithProvenance
//     block that carries ClientMessageID) followed by the loop's inbound
//     handling (AgentLoop.enqueueSteeringFromMessage → reviveInactiveInbound
//     → ReviveStoppedSession → appendSteeredInstruction) for a stopped
//     steered session.
//   - Unit boundary: REAL — the real AgentLoop, delegate launch, StopSession
//     stop half, lifecycle store, transcript store, and the real inbound
//     enqueue path. The browser-side half of the send is mirrored by calling
//     the SAME store API the gateway handler calls with the same entry shape
//     (spinning the full WebSocket stack would test the gateway's mux, not
//     this defect). Fakes only at the process edge: the parked model
//     provider (shared with the #2181 steer fixture) and the memory pin
//     (ruling 235).
//   - Determinism: the helper parks inside its provider call until released;
//     every wait is a condition wait (require.Eventually) on a lifecycle
//     record, a provider arrival count, or a terminal record — no sleeps.
//   - What would break this (mutations, deferred to CHECK): removing the
//     ws-side append; making appendSteeredInstruction skip its append;
//     rebuilding the revived turn's prompt from a deduplicated history.
//
// This file reuses the #2181 steer fixture helpers (same package, same
// author) for the loop/launch/stop halves; the send and both count asserts
// are this test's own.

package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// sr1231BlockingBash is a test-only tool named bash whose Execute blocks
// until its context is cancelled — a long tool call (the sweep's
// "bash sleep 600") that the stop cuts off mid-flight. It counts every
// execution so the restart-variant row can prove the interrupted call is
// NOT re-issued.
type sr1231BlockingBash struct {
	tools.BaseTool
	mu      sync.Mutex
	entered int
	release chan struct{}
	once    sync.Once
}

func newSr1231BlockingBash() *sr1231BlockingBash {
	return &sr1231BlockingBash{release: make(chan struct{})}
}

func (*sr1231BlockingBash) Name() string { return "bash" }
func (*sr1231BlockingBash) Description() string {
	return "Test-only stub named bash for the #1231 restart-variant row"
}
func (*sr1231BlockingBash) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"command": map[string]any{"type": "string"},
	}}
}
func (*sr1231BlockingBash) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (s *sr1231BlockingBash) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	s.mu.Lock()
	s.entered++
	s.mu.Unlock()
	select {
	case <-s.release:
		return &tools.ToolResult{ForLLM: "bash finished"}
	case <-ctx.Done():
		// The stop cut the call off mid-flight; the turn unwinds aborted.
		return &tools.ToolResult{ForLLM: "interrupted: context canceled"}
	}
}
func (s *sr1231BlockingBash) executions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entered
}

// TestMessageToStoppedHelper_StoredOnce_1231 — issue #1231: one send, one
// stored user entry, one delivery into the revived turn's request.
func TestMessageToStoppedHelper_StoredOnce_1231(t *testing.T) {
	// Given: a running delegate helper that has been stopped (its stop
	// landed; the record is LifecycleStopped with the fence cleared).
	al, prov, parentID := newSR2181Loop(t, 2 /* parks: the helper's first turn and the revived turn */, false)
	sr2181Launch(t, al, parentID)
	prov.awaitEntered2181(t, 1, "the helper's first turn")
	sr2181StopHalf(t, al, parentID)
	sr2181AwaitLanded(t, al)

	// When: the person sends ONE message into the helper's chat. Two halves,
	// exactly as the production send path writes them:
	//   (1) the browser half — the same store call and entry shape the
	//       WebSocket chat handler's persist block uses (ClientMessageID set,
	//       id NOT an "-instruction-" id);
	//   (2) the loop half — the real inbound enqueue, which for a stopped
	//       steered session revives the helper with the text as its
	//       instruction.
	const msg1231 = `r1231-msg-one: just reply "ok" and stop.`
	store := al.GetSessionStore()
	require.NotNil(t, store, "SETUP: no session store wired")
	browserEntry := session.TranscriptEntry{
		ID:              "r1231-browser-entry-1",
		Role:            "user",
		AgentID:         sr2181HelperID,
		Content:         msg1231,
		Timestamp:       time.Now().UTC(),
		ClientMessageID: "r1231-client-1",
	}
	require.NoError(t, store.AppendTranscriptWithProvenance(sr2181HelperSession, browserEntry, "r1231-user"),
		"SETUP: the browser-side user entry did not persist")
	require.NoError(t, al.enqueueSteeringFromMessage(bus.InboundMessage{
		Channel:       "webchat",
		ChatID:        "chat-" + sr2181HelperSession,
		Content:       msg1231,
		SessionID:     sr2181HelperSession,
		SessionKey:    "agent:" + sr2181HelperID + ":session:" + sr2181HelperSession,
		GatewayUserID: "r1231-user",
	}), "SETUP: the send was refused before reaching the revive path")

	// The helper revives and runs again (the report: lifecycle "working").
	prov.awaitEntered2181(t, 2, "the revived turn")
	prov.releaseAll()
	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		return err == nil && rec.Terminal()
	}, 20*time.Second, 20*time.Millisecond, "the helper never reached a terminal state after the send")

	// Then: exactly ONE stored user entry carries the text. The report's
	// defect is TWO (browser entry + "-instruction-" entry).
	entries, err := store.ReadTranscript(sr2181HelperSession)
	require.NoError(t, err)
	stored := 0
	instructionIDs := []string{}
	for _, e := range entries {
		if e.Role == "user" && e.Content == msg1231 {
			stored++
			if strings.Contains(e.ID, "-instruction-") {
				instructionIDs = append(instructionIDs, e.ID)
			}
		}
	}
	require.Equal(t, 1, stored,
		"the one sent message is stored as %d user entries (want exactly 1) — issue #1231 stores it "+
			"twice: the WebSocket browser entry and the revive path's \"-instruction-\" append; "+
			"duplicate instruction ids seen: %v", stored, instructionIDs)

	// And: the revived turn's provider request carries the text exactly once
	// — a doubled transcript would reach the model twice too. The revived
	// turn is the second Chat arrival; its request was recorded at entry.
	reqs := prov.AllRequests()
	require.GreaterOrEqual(t, len(reqs), 2, "SETUP: the revived turn's provider request was not recorded")
	revivedReq := reqs[1]
	delivered := 0
	for _, m := range revivedReq {
		if m.Role == "user" && strings.Contains(m.Content, msg1231) {
			delivered++
		}
	}
	require.Equal(t, 1, delivered,
		"the revived turn's provider request carries the sent text %d times (want exactly 1) — "+
			"the doubled storage reaches the model as a doubled instruction", delivered)
}

// TestMessageToStoppedHelper_InterruptedToolCall_1231 — the restart variant
// (CA ruling 10 Dec 22:25Z, relayed by the lead; the sweep's #1231 record
// "Replying to a revived helper stores the message twice … Needs a test",
// closing-sweep-2026-12-10/shard-02.tsv + unsure-all.tsv; the lead's named
// restart-variant validator file was not present in closing-sweep results/
// when this row was written — the relayed ruling text is the oracle).
//
// Given: a helper STOPPED while its last turn sat INSIDE a long tool call
// (the blocking bash stub stands in for a cut-off bash sleep 600).
// When: one message revives it.
// Then (the ruling's three observables):
//  1. the revived turn's provider request carries the NEW message as the
//     latest user input;
//  2. the request carries NO instruction to re-run the old call (the old
//     command text appears nowhere);
//  3. the helper does not issue the old tool call again (exactly one
//     execution — the interrupted one).
func TestMessageToStoppedHelper_InterruptedToolCall_1231(t *testing.T) {
	al, prov, parentID := newSR2181Loop(t, 0 /* parks: the blocking stub holds the first turn instead */, false)

	// The helper's own scripted provider: turn 1 issues the long bash call;
	// the revived turn only ANSWERS the new message.
	script := testutil.NewScenario().
		WithToolCall("bash", `{"command":"sleep 600"}`).
		WithText("answering the new message only")
	inst, ok := al.GetRegistry().GetAgent(sr2181HelperID)
	require.True(t, ok, "SETUP: helper agent not registered")
	inst.Provider = script

	// The blocking bash stub and an explicit bash allow (the shipped ceiling
	// ships bash ask on a fresh install; attendance's ceiling-preserving
	// shape, with allow so the call runs instead of parking on an approval).
	stub := newSr1231BlockingBash()
	al.RegisterTool(stub)
	for _, agentID := range al.GetRegistry().ListAgentIDs() {
		agi, ok := al.GetRegistry().GetAgent(agentID)
		if !ok {
			continue
		}
		global := map[string]config.ToolPolicy{}
		for name, policy := range config.DefaultConfig().Sandbox.ToolPolicies {
			global[name] = config.ToolPolicy(policy)
		}
		global["bash"] = config.ToolPolicyAllow
		agi.StoreToolPolicy(&tools.ToolPolicyCfg{
			GlobalPolicies: global,
			Policies:       map[string]config.ToolPolicy{},
		})
	}

	sr2181Launch(t, al, parentID)
	require.Eventually(t, func() bool { return stub.executions() >= 1 },
		15*time.Second, 20*time.Millisecond,
		"SETUP: the helper never entered the long bash call")

	// Stop: the call is cut off mid-flight and the record lands stopped.
	sr2181StopHalf(t, al, parentID)
	sr2181AwaitLanded(t, al)
	require.Equal(t, 1, stub.executions(), "SETUP: the interrupted call executed more than once")

	// One message revives it — the same two halves as the composer send.
	const msg1231b = `r1231-msg-two: never mind the sleep, just reply "done".`
	store := al.GetSessionStore()
	require.NoError(t, store.AppendTranscriptWithProvenance(sr2181HelperSession, session.TranscriptEntry{
		ID:              "r1231-browser-entry-2",
		Role:            "user",
		AgentID:         sr2181HelperID,
		Content:         msg1231b,
		Timestamp:       time.Now().UTC(),
		ClientMessageID: "r1231-client-2",
	}, "r1231-user"), "SETUP: the browser-side user entry did not persist")
	require.NoError(t, al.enqueueSteeringFromMessage(bus.InboundMessage{
		Channel:       "webchat",
		ChatID:        "chat-" + sr2181HelperSession,
		Content:       msg1231b,
		SessionID:     sr2181HelperSession,
		SessionKey:    "agent:" + sr2181HelperID + ":session:" + sr2181HelperSession,
		GatewayUserID: "r1231-user",
	}), "SETUP: the send was refused before reaching the revive path")

	require.Eventually(t, func() bool {
		rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
		return err == nil && rec.Terminal()
	}, 20*time.Second, 20*time.Millisecond, "the revived turn never finished")

	// Observable 3: the old call was NOT re-issued.
	require.Equal(t, 1, stub.executions(),
		"the interrupted bash call ran %d times (want exactly 1) — the revived turn must answer the "+
			"new message, never resume or re-run the tool call the stop cut off", stub.executions())

	// Observables 1+2 on the revived turn's request (the helper's newest).
	// Observable 1 skips the loop's injected "## Current Time" scaffolding
	// line: every request carries it as the literal last user message, so
	// the ruling's "latest user input" can only mean the latest CONTENT
	// input — pinning the scaffolding's position would make the row
	// unpassable after the fix (round 10 showed exactly that failure shape).
	reqs := script.AllRequests()
	require.GreaterOrEqual(t, len(reqs), 2, "SETUP: the revived turn's provider request was not recorded")
	revivedReq := reqs[len(reqs)-1]
	lastContentUser := ""
	for _, m := range revivedReq {
		if m.Role == "user" && !strings.HasPrefix(m.Content, "## Current Time") {
			lastContentUser = m.Content
		}
	}
	require.Contains(t, lastContentUser, msg1231b,
		"the revived turn's latest content user input = %q, want it to carry the new message — "+
			"observable 1 (CA ruling): the revived turn answers the new message", lastContentUser)
	for _, m := range revivedReq {
		require.NotContains(t, m.Content, "sleep 600",
			"the revived turn's request carries the old command — observable 2: no instruction to "+
				"re-run the interrupted call (CA ruling)")
	}

	// And the revived run still ends healthy, answering only the new message.
	rec, err := al.GetSessionLifecycleStore().Load(sr2181HelperSession)
	require.NoError(t, err)
	require.NotEqual(t, session.LifecycleFailed, rec.State,
		"the revived run ended failed — FR-016 posture")
	require.Equal(t, "answering the new message only", lastTurnText2181(t, al),
		"the revived turn's final answer is not the reply to the new message")
	_ = prov // the loop provider serves only the parent here; parks unused
}

// lastTurnText2181 returns the helper's last non-empty assistant entry.
func lastTurnText2181(t *testing.T, al *AgentLoop) string {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sr2181HelperSession)
	require.NoError(t, err)
	last := ""
	for _, e := range entries {
		if e.Role == "assistant" && e.Content != "" {
			last = e.Content
		}
	}
	return last
}
