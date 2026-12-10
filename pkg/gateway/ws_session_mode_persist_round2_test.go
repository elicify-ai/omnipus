// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ws_session_mode_persist_round2_test.go — #1604 Q2 fix round 2 (test author):
// a failed save of the per-chat Auto-approve OFF on the WebSocket paths.
//
// SPEC: docs/internal/specs/1604-q2-chat-auto-approve-off-survives-restart.md
// (rows G2, G3). The save is forced to fail by making the chat's own folder
// read-only (the store writes meta.json atomically inside that folder), which
// needs a non-root user; both tests skip as root.

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// readOnlyChatFolder makes the chat's folder unwritable so a meta.json write
// fails, and proves the setup works by trying a write the same way the store
// does (a new file in that folder).
func readOnlyChatFolder(t *testing.T, base, id string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("running as root: folder permissions do not bind, cannot force a failed save")
	}
	dir := filepath.Join(base, id)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	probe := filepath.Join(dir, "probe.tmp")
	if f, err := os.Create(probe); err == nil {
		f.Close()
		_ = os.Remove(probe)
		t.Fatalf("SETUP: the chat folder is still writable")
	}
}

// G2: session_mode_update with auto_approve=false whose save fails: the person
// gets an error frame (not the session_mode_updated ack), NO shell.mode_change
// audit event is written, and the in-memory value is unchanged.
func TestSessionModePersist_G2_FailedSaveOnFrame_ErrorFrameNoAuditMemoryUnchanged(t *testing.T) {
	api, root := newShellModeAuditAPI(t)
	wc := &wsConn{sendCh: make(chan []byte, 4), doneCh: make(chan struct{})}
	wh := &wsHandlerReadLoop{h: &WSHandler{agentLoop: api.agentLoop}, ctx: context.Background(), wc: wc}
	store := api.agentLoop.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "test", "agent-a")
	require.NoError(t, err)
	id := meta.ID
	readOnlyChatFolder(t, store.BaseDir(), id)

	wh.dispatchFrame([]byte(fmt.Sprintf(`{"type":"session_mode_update","session_id":%q,"auto_approve":false}`, id)),
		wsTypeOnly{Type: "session_mode_update"})

	require.Len(t, wc.sendCh, 1, "exactly one frame must go back to the person")
	var frame map[string]any
	require.NoError(t, json.Unmarshal(<-wc.sendCh, &frame))
	assert.Equal(t, "error", frame["type"], "a failed save must answer with an error frame, not the ack")

	_, ok := api.agentLoop.SessionModes().Get(id)
	assert.False(t, ok, "a failed save must leave the in-memory value unchanged (still unset)")
	assert.True(t, api.agentLoop.SessionAutoApprove(id), "the chat still follows the global default (ON)")
	assert.Empty(t, shellModeChanges(t, root), "a failed save must not write a shell.mode_change audit event")
}

// G3: the first message of a new chat carries auto_approve=false and the save
// fails. The message is refused: applyMintTimeAutoApproveChoice reports the
// rejection (true), the first-send error frame says not_saved, memory is
// unchanged and nothing is audited. This drives the mint-time step directly
// (the minted chat folder cannot be made read-only from outside before the
// mint); that mintSession stops on a true result is read from the code, not
// run here.
func TestSessionModePersist_G3_FailedSaveOnFirstMessage_MessageRefused(t *testing.T) {
	api, root := newShellModeAuditAPI(t)
	wc := &wsConn{sendCh: make(chan []byte, 4), doneCh: make(chan struct{})}
	store := api.agentLoop.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "test", "agent-a")
	require.NoError(t, err)
	id := meta.ID
	readOnlyChatFolder(t, store.BaseDir(), id)

	off := false
	hcm := &wsHandlerHandleChatMessage{
		h:               &WSHandler{agentLoop: api.agentLoop},
		ctx:             context.Background(),
		targetAgentID:   "agent-a",
		autoApprove:     &off,
		firstMessage:    true,
		clientMessageID: "cm-1",
		wc:              wc,
	}
	rejected := hcm.applyMintTimeAutoApproveChoice(id)
	assert.True(t, rejected, "a failed save of the first message's Auto-approve choice must refuse the message")

	require.Len(t, wc.sendCh, 1, "exactly one frame must go back to the person")
	var frame map[string]any
	require.NoError(t, json.Unmarshal(<-wc.sendCh, &frame))
	assert.Equal(t, "error", frame["type"])
	assert.Equal(t, "not_saved", frame["first_message_error"])

	_, ok := api.agentLoop.SessionModes().Get(id)
	assert.False(t, ok, "a failed save must leave the in-memory value unchanged")
	assert.Empty(t, shellModeChanges(t, root), "a failed save must not write a shell.mode_change audit event")
}
