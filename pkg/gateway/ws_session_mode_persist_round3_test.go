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
