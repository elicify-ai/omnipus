// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ws_session_mode_persist_round3_test.go — #1604 Q2 round 3 (test author):
// mutant e2 on the WebSocket path. A chat has a stored OFF; the person sends
// ON (or null) and the removal of the stored OFF fails (read-only chat
// folder). Expected: an error frame, no shell.mode_change audit event, memory
// still OFF. Skipped as root.

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestSessionModePersist_G4_FailedRemovalOfStoredOffOnFrame_ErrorFrameNoAuditStillOff(t *testing.T) {
	for _, value := range []string{"true", "null"} {
		t.Run("auto_approve_"+value, func(t *testing.T) {
			api, root := newShellModeAuditAPI(t)
			wc := &wsConn{sendCh: make(chan []byte, 4), doneCh: make(chan struct{})}
			wh := &wsHandlerReadLoop{h: &WSHandler{agentLoop: api.agentLoop}, ctx: context.Background(), wc: wc}
			store := api.agentLoop.GetSessionStore()
			meta, err := store.NewSession(session.SessionTypeChat, "test", "agent-a")
			require.NoError(t, err)
			id := meta.ID

			// SETUP: store the OFF directly (no frame, so no audit event yet).
			off := false
			require.NoError(t, api.agentLoop.SetSessionAutoApprove(id, &off))
			require.False(t, api.agentLoop.SessionAutoApprove(id), "SETUP: chat is OFF")
			before := len(shellModeChanges(t, root))
			readOnlyChatFolder(t, store.BaseDir(), id)

			wh.dispatchFrame([]byte(fmt.Sprintf(`{"type":"session_mode_update","session_id":%q,"auto_approve":%s}`, id, value)),
				wsTypeOnly{Type: "session_mode_update"})

			require.Len(t, wc.sendCh, 1, "exactly one frame must go back to the person")
			var frame map[string]any
			require.NoError(t, json.Unmarshal(<-wc.sendCh, &frame))
			assert.Equal(t, "error", frame["type"], "a failed removal must answer with an error frame, not the ack")

			v, ok := api.agentLoop.SessionModes().Get(id)
			assert.True(t, ok, "memory keeps the per-chat value")
			assert.False(t, v, "memory stays OFF")
			assert.Len(t, shellModeChanges(t, root), before, "a failed removal must not write a shell.mode_change audit event")
		})
	}
}

// G5 (spec B12, first message end to end): a NEW chat first message sent with
// auto_approve:false through the real entry point (handleChatMessageWithClientID
// then mintSession), with the global default ON. The first tool call prompts;
// the OFF is in the chat meta.json; after a RESTART on the same config and
// sessions folder the chat is still OFF and its next ask tool call prompts.
func TestSessionModePersist_G5_FirstMessageOffSurvivesRestart(t *testing.T) {
	handler, approver, probe := newFirstMessageAutoApproveHarness(t, true) // global Auto ON
	al1 := handler.agentLoop
	cfg := al1.GetConfig()
	store1 := al1.GetSessionStore()

	handler.handleChatMessageWithClientID(
		context.Background(), "g5-chat", "", "go browse", "mia", nil,
		"", "", "client-msg-g5", boolPtr(false), makeTestConn(),
	)
	select {
	case req := <-approver.calls:
		assert.Equal(t, "browser_navigate", req.ToolName, "the first turn tool call prompts")
	case <-probe.ran:
		t.Fatal("the first tool call ran without prompting: the first message auto_approve:false was not applied")
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the first prompt")
	}
	select {
	case <-probe.ran:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the approved tool to run")
	}

	offs, err := store1.ListSessionsFiltered(func(m *session.UnifiedMeta) bool { return m.AutoApproveOff })
	require.NoError(t, err)
	require.Len(t, offs, 1, "the first message must have stored exactly one OFF chat in meta.json")
	chatID := offs[0].ID

	// Restart: close the loop, build a new one on the SAME config (same sessions folder).
	al1.Close()
	msgBus := bus.NewMessageBus()
	al2 := mustAgentLoop(t, cfg, msgBus, &adr092FirstMsgTurnProvider{})
	probe2 := &adr092FirstMsgProbeTool{ran: make(chan struct{})}
	al2.RegisterTool(probe2)
	offerToolLevels(al2.GetConfig(), "browser_navigate")
	approver2 := &adr092FirstMsgApprover{calls: make(chan agent.PolicyApprovalReq, 4), approve: true}
	al2.SetToolApprover(approver2)
	runCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go al2.Run(runCtx)
	handler2 := newWSHandler(msgBus, al2, "")
	t.Cleanup(handler2.Wait)

	require.False(t, al2.SessionAutoApprove(chatID), "after the restart the chat is still OFF")

	// The next message of an existing chat carries no choice (nil); it must still prompt.
	handler2.handleChatMessageWithClientID(
		context.Background(), "g5-chat-2", chatID, "again", "mia", nil,
		"", "", "client-msg-g5b", nil, makeTestConn(),
	)
	select {
	case req := <-approver2.calls:
		assert.Equal(t, "browser_navigate", req.ToolName, "after the restart the ask tool call prompts")
	case <-probe2.ran:
		t.Fatal("after the restart the tool ran without prompting: the OFF was lost")
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the prompt after the restart")
	}
}

// G7 (QC1 row, CA design 17 Dec 2026): the founder rule that a chat keeps its
// own Auto-approve choice across a gateway restart, observed the way a person
// meets it — for BOTH chat kinds, the Omnipus main session and a normal chat.
// Set the chat to ask-first (auto_approve=false) while the global default is
// ON, restart the gateway on the same sessions folder (the seam G5 uses),
// then a screen that reconnects afterwards receives the chat's STORED setting
// in its session_state frame (never the global default), and the approver is
// called for the first tool call that needs approval. This row proves the
// stored setting (persistence and the frame) and that the approval is asked
// for; it does not hold the call pending, so it does not claim exactly one
// prompt or that the tool runs only after the approval.
// SPEC: docs/internal/specs/1604-q2-chat-auto-approve-off-survives-restart.md
// (B2, B12) plus the reconnect rule stated in
// ws_session_state_automode_test.go (ADR-092 review finding D). Expected
// values come from the founder rule and that spec, never from this code.
func TestSessionModePersist_G7_StoredOffAfterRestartReachesScreenAndStillPrompts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mainChat bool
	}{
		{name: "main_session", mainChat: true},
		{name: "normal_chat", mainChat: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, _, _ := newFirstMessageAutoApproveHarness(t, true) // global Auto ON
			al1 := handler.agentLoop
			cfg := al1.GetConfig()
			store1 := al1.GetSessionStore()

			// The chat under test. The main_session case is the chat kind the
			// restart repro used: SessionTypeMain under its computed
			// main-session id (owned here by the harness's registered agent).
			var sessionID string
			if tc.mainChat {
				mainMeta, err := store1.GetOrCreateMainSession(testHarnessWorkspaceMembershipID, "mia")
				require.NoError(t, err)
				sessionID = mainMeta.ID
			} else {
				meta, err := store1.NewSession(session.SessionTypeChat, "webchat", "mia")
				require.NoError(t, err)
				sessionID = meta.ID
			}

			// The person sets this chat to ask-first over the WebSocket path
			// (applySessionModeChoice, shared by the session_mode_update frame
			// and the first-message choice); the global default stays ON.
			off := false
			handler.applySessionModeChoice(context.Background(), "mia", sessionID, &off, "session_mode_update")
			require.False(t, al1.SessionAutoApprove(sessionID), "SETUP: the chat is ask-first before the restart")

			// Restart the gateway: close the loop, build a new one on the SAME
			// config (same sessions folder) — the seam G5 uses.
			al1.Close()
			msgBus := bus.NewMessageBus()
			al2 := mustAgentLoop(t, cfg, msgBus, &adr092FirstMsgTurnProvider{})
			probe2 := &adr092FirstMsgProbeTool{ran: make(chan struct{})}
			al2.RegisterTool(probe2)
			offerToolLevels(al2.GetConfig(), "browser_navigate")
			approver2 := &adr092FirstMsgApprover{calls: make(chan agent.PolicyApprovalReq, 4), approve: true}
			al2.SetToolApprover(approver2)
			runCtx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			go al2.Run(runCtx)
			handler2 := newWSHandler(msgBus, al2, "")
			t.Cleanup(handler2.Wait)

			// The chat still resolves to its own ask-first choice. An assert,
			// not a require: when this is wrong the screen assertion below is
			// the one a person meets, and both failures must be reported.
			assert.False(t, al2.SessionAutoApprove(sessionID),
				"after the restart the chat must still resolve ask-first (false), not the global default (true)")

			// A screen that reconnects after the restart receives the chat's
			// STORED setting in its session_state frame.
			wc := &wsConn{sendCh: make(chan []byte, 4), doneCh: make(chan struct{})}
			handler2.emitSessionState(wc, sessionID)
			mod, present, sid := readSessionStateModifier(t, wc.sendCh)
			require.NotNil(t, sid)
			assert.Equal(t, sessionID, *sid, "the frame must be this chat's snapshot, not another's")
			require.True(t, present, "after the restart the session_state frame must still carry the chat's own Auto-approve setting")
			require.NotNil(t, mod)
			assert.False(t, *mod, "the frame must carry the chat's stored ask-first (false), never the global default (true)")

			// The first tool call that needs approval still asks: exactly one
			// prompt, and the tool runs only after it.
			handler2.handleChatMessageWithClientID(
				context.Background(), "g7-"+tc.name, sessionID, "go browse", "mia", nil,
				"", "", "client-msg-g7-"+tc.name, nil, makeTestConn(),
			)
			select {
			case req := <-approver2.calls:
				assert.Equal(t, "browser_navigate", req.ToolName, "after the restart the ask tool call prompts")
			case <-probe2.ran:
				t.Fatal("after the restart the tool ran without prompting: the chat's ask-first setting did not survive")
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for the prompt after the restart")
			}
			select {
			case <-probe2.ran:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for the approved tool to run")
			}
			// The scripted provider issues exactly one tool call per turn, so
			// one prompt was consumed above and nothing else may remain.
			require.Empty(t, approver2.calls,
				"exactly one prompt: the turn's single tool call must be the only one that asked")
		})
	}
}
