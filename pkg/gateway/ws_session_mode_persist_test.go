// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ws_session_mode_persist_test.go — RED (#1604 Q2, test author): the WS path
// that sets a chat's per-chat Auto-approve (applySessionModeChoice, shared by
// the session_mode_update frame and the first-message choice) must reach the
// chat's meta.json: OFF writes "auto_approve_off", ON or clear removes it.
// Without this the agent-level persistence exists but nobody can reach it.
//
// SPEC: docs/internal/specs/1604-q2-chat-auto-approve-off-survives-restart.md
// (row G1). Expected values come from CA ruling 241, not from the code.

package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestSessionModePersist_G1_WSPathWritesAndClearsMetaJSON(t *testing.T) {
	handler, _, _ := newFirstMessageAutoApproveHarness(t, true)
	store := handler.agentLoop.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	other, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)

	keys := func(id string) map[string]any {
		raw, rerr := os.ReadFile(filepath.Join(store.BaseDir(), id, "meta.json"))
		require.NoError(t, rerr)
		var m map[string]any
		require.NoError(t, json.Unmarshal(raw, &m))
		return m
	}

	off, on := false, true
	_, aerr := handler.applySessionModeChoice(context.Background(), "mia", meta.ID, &off, "session_mode_update")
	require.NoError(t, aerr, "the WS choice must be saved without error")
	assert.Equal(t, true, keys(meta.ID)["auto_approve_off"],
		"the WS OFF choice must be written to the chat's meta.json")
	_, otherHas := keys(other.ID)["auto_approve_off"]
	assert.False(t, otherHas, "a second chat's meta.json is not touched")

	_, aerr = handler.applySessionModeChoice(context.Background(), "mia", meta.ID, &on, "session_mode_update")
	require.NoError(t, aerr, "the WS choice must be saved without error")
	_, has := keys(meta.ID)["auto_approve_off"]
	assert.False(t, has, "the WS ON choice removes the stored OFF")

	_, aerr = handler.applySessionModeChoice(context.Background(), "mia", meta.ID, &off, "session_mode_update")
	require.NoError(t, aerr, "the WS choice must be saved without error")
	require.Equal(t, true, keys(meta.ID)["auto_approve_off"], "SETUP: OFF written again")
	_, aerr = handler.applySessionModeChoice(context.Background(), "mia", meta.ID, nil, "session_mode_update")
	require.NoError(t, aerr, "the WS choice must be saved without error")
	_, has = keys(meta.ID)["auto_approve_off"]
	assert.False(t, has, "the WS clear (null) removes the stored OFF")
}
