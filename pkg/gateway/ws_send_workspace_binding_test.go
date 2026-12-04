// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Server side of a chat send that names a workspace other than the chat's
// own (the #2054 "Mark & ask" question). Both tests drive the real WebSocket
// message-frame decoder (wsHandlerReadLoop.handleMessageFrame), not the check
// function on its own.

package gateway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	wsBindWorkspaceA = "01JXSENDWORKSPACEAAAAAAAAA1"
	wsBindWorkspaceB = "01JXSENDWORKSPACEBBBBBBBBB2"
)

// wsBindSessionInB creates two workspaces on disk and one chat bound to
// workspace B, returning the handler, the bus and the chat's id.
func wsBindSessionInB(t *testing.T) (*WSHandler, *bus.MessageBus, string) {
	t.Helper()
	msgBus := bus.NewMessageBus()
	handler, _ := newTestWSHandlerForModelName(t, msgBus)
	home := t.TempDir()
	handler.home = home
	writeDelegationTestWorkspaceRecord(t, home, wsBindWorkspaceA, true)
	writeDelegationTestWorkspaceRecord(t, home, wsBindWorkspaceB, false)

	handler.handleChatMessage(context.Background(), "chat-b", "", "first message in B", "mia", nil, "", wsBindWorkspaceB, makeTestConn())
	var sessionID string
	select {
	case msg := <-msgBus.InboundChan():
		sessionID = msg.SessionID
	case <-time.After(2 * time.Second):
		t.Fatal("instrument: the first message in B never reached the bus")
	}
	require.NotEmpty(t, sessionID)
	meta, err := handler.agentLoop.ResolveSessionStore(sessionID).GetMeta(sessionID)
	require.NoError(t, err)
	require.Equal(t, wsBindWorkspaceB, meta.WorkspaceID, "instrument: the chat is bound to workspace B")
	return handler, msgBus, sessionID
}

// wsBindSendFrame sends one message frame through the real frame decoder and
// returns the error-frame messages the connection received.
func wsBindSendFrame(t *testing.T, h *WSHandler, sessionID string, metadata map[string]any) []string {
	t.Helper()
	wc := makeTestConn()
	agentID := "mia"
	clientID := "mark-ask-client-message"
	var sessionPtr *string // nil = a new chat with no session yet
	if sessionID != "" {
		sessionPtr = &sessionID
	}
	frame := generated.MessageFrame{
		Type:            string(generated.WsFrameTypeMessage),
		Content:         "File: report.docx\nPlace: paragraph 3\nMarked content: ...\nRequest: explain this",
		SessionId:       sessionPtr,
		AgentId:         &agentID,
		ClientMessageId: &clientID,
		Metadata:        metadata,
	}
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	reader := &wsHandlerReadLoop{h: h, ctx: context.Background(), wc: wc, chatID: "chat-mark-ask"}
	require.Equal(t, wsHandlerReadLoopNext, reader.handleMessageFrame(raw), "instrument: the frame reached the chat pipeline")
	var refusals []string
	for count := len(wc.sendCh); count > 0; count-- {
		var out map[string]any
		require.NoError(t, json.Unmarshal(<-wc.sendCh, &out))
		if out["type"] == string(generated.WsFrameTypeError) {
			msg, _ := out["message"].(string)
			refusals = append(refusals, msg)
		}
	}
	return refusals
}

// A message frame that names workspace A for a chat bound to workspace B is
// refused: no turn starts, the chat keeps workspace B, and the sender gets the
// "cannot change workspace" error.
func TestSend_RefusesSessionOfAnotherWorkspace(t *testing.T) {
	h, msgBus, sessionID := wsBindSessionInB(t)

	refusals := wsBindSendFrame(t, h, sessionID, map[string]any{"workspace_id": wsBindWorkspaceA})

	select {
	case msg := <-msgBus.InboundChan():
		t.Fatalf("a send naming another workspace started a turn: %+v", msg)
	case <-time.After(300 * time.Millisecond):
	}
	require.Len(t, refusals, 1, "exactly one visible refusal")
	assert.Equal(t, session.ErrWorkspaceImmutable.Error(), refusals[0])
	meta, err := h.agentLoop.ResolveSessionStore(sessionID).GetMeta(sessionID)
	require.NoError(t, err)
	assert.Equal(t, wsBindWorkspaceB, meta.WorkspaceID, "the chat keeps workspace B")
}

// Characterization, not a desired-behaviour oracle: a frame that names NO
// workspace (what the SPA sends for a saved chat whose metadata it has not
// loaded, outbound-lifecycle.ts::outboundWorkspaceId) is accepted and runs in
// the chat's own workspace B. The server cannot know which file's workspace
// the text came from, because that id is never on the wire.
func TestSend_OmittedWorkspaceRunsInSessionWorkspace(t *testing.T) {
	h, msgBus, sessionID := wsBindSessionInB(t)

	refusals := wsBindSendFrame(t, h, sessionID, nil)

	select {
	case msg := <-msgBus.InboundChan():
		assert.Equal(t, sessionID, msg.SessionID)
	case <-time.After(2 * time.Second):
		t.Fatal("a send with no workspace_id was not admitted")
	}
	assert.Empty(t, refusals)
	meta, err := h.agentLoop.ResolveSessionStore(sessionID).GetMeta(sessionID)
	require.NoError(t, err)
	assert.Equal(t, wsBindWorkspaceB, meta.WorkspaceID)
}

const wsBindUnknownWorkspace = "01JXSENDWORKSPACEZZZZZZZZZ9"

// RED today (desired behaviour): a send on an EXISTING chat bound to workspace
// B that names a workspace which does not exist on the server must be refused
// with the "cannot change workspace" error and must not be admitted. Today the
// M4 drop in validateFrameIDs clears the unknown id to "" before
// session.ValidateWorkspaceReuse runs, so the send is silently accepted and
// runs in B.
func TestSend_UnknownWorkspaceIDOnExistingSessionIsRefused(t *testing.T) {
	h, msgBus, sessionID := wsBindSessionInB(t)

	refusals := wsBindSendFrame(t, h, sessionID, map[string]any{"workspace_id": wsBindUnknownWorkspace})

	select {
	case msg := <-msgBus.InboundChan():
		t.Fatalf("a send naming an unknown workspace on an existing chat was admitted (runs in the chat's own workspace): %+v", msg)
	case <-time.After(300 * time.Millisecond):
	}
	require.Len(t, refusals, 1, "exactly one visible refusal")
	assert.Equal(t, session.ErrWorkspaceImmutable.Error(), refusals[0])
}

// GREEN guard (M4 stays): the same send on a NEW chat (no session yet) drops
// the unknown id (cleared to "", default resolved later) and is admitted.
func TestSend_UnknownWorkspaceIDOnNewChatFallsBackToDefault(t *testing.T) {
	h, msgBus, _ := wsBindSessionInB(t)

	refusals := wsBindSendFrame(t, h, "", map[string]any{"workspace_id": wsBindUnknownWorkspace})

	var sid string
	select {
	case msg := <-msgBus.InboundChan():
		sid = msg.SessionID
	case <-time.After(2 * time.Second):
		t.Fatal("a new chat naming an unknown workspace was not admitted")
	}
	assert.Empty(t, refusals)
	require.NotEmpty(t, sid)
	meta, err := h.agentLoop.ResolveSessionStore(sid).GetMeta(sid)
	require.NoError(t, err)
	// M4 clears the id to "" (the default is resolved later, not stamped on
	// the meta); what must never happen is stamping the bogus id.
	assert.Empty(t, meta.WorkspaceID, "unknown id dropped, never stamped on the new chat")
}
