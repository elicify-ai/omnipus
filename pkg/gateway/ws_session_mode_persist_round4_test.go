// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ws_session_mode_persist_round4_test.go — #1604 Q2 round 4 (test author):
// mutant q. When the mint-time Auto-approve save is refused, the first message
// must be refused for real: mintSession must stop, so no turn is dispatched.
// The failure is injected through the developer seam applyAutoApproveChoiceFn.

package gateway

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// G6: a real first message with auto_approve:false (global default ON) whose
// save is refused. Expected: the person gets the not_saved error, no turn runs
// (no approval prompt, the tool never runs), and no auto_approve_off is stored.
// With global Auto ON, a turn that ran anyway would run its tool unprompted, so
// the probe not running also shows the global default was not used.
//
// The fake stands in for the save step only (it sends the same not_saved frame
// the real step sends on failure); what is under test is that mintSession stops
// on the true it returns.
func TestSessionModePersist_G6_RefusedFirstMessageRunsNoTurn(t *testing.T) {
	handler, approver, probe := newFirstMessageAutoApproveHarness(t, true) // global Auto ON
	store := handler.agentLoop.GetSessionStore()

	orig := applyAutoApproveChoiceFn
	t.Cleanup(func() { applyAutoApproveChoiceFn = orig })
	called := 0
	applyAutoApproveChoiceFn = func(hcm *wsHandlerHandleChatMessage, _ string) bool {
		called++
		hcm.sendFirstMessageError("not_saved")
		return true
	}

	wc := makeTestConn()
	handler.handleChatMessageWithClientID(
		context.Background(), "g6-chat", "", "go browse", "mia", nil,
		"", "", "client-msg-g6", boolPtr(false), wc,
	)
	require.Equal(t, 1, called, "SETUP: the real first-message path must reach the seam exactly once")

	require.Len(t, wc.sendCh, 1, "exactly one frame goes back to the person")
	var frame map[string]any
	require.NoError(t, json.Unmarshal(<-wc.sendCh, &frame))
	assert.Equal(t, "error", frame["type"])
	assert.Equal(t, "not_saved", frame["first_message_error"])

	// No turn may run: neither a prompt nor an unprompted tool run (the latter
	// is what the global default ON would give a first turn).
	select {
	case req := <-approver.calls:
		t.Fatalf("a turn ran after the refused first message: approval requested for %s", req.ToolName)
	case <-probe.ran:
		t.Fatal("a turn ran after the refused first message: the tool ran (the global default must not be used)")
	case <-time.After(1500 * time.Millisecond):
	}

	offs, err := store.ListSessionsFiltered(func(m *session.UnifiedMeta) bool { return m.AutoApproveOff })
	require.NoError(t, err)
	assert.Empty(t, offs, "no auto_approve_off may be stored for a refused first message")

	// Round 5 (CA condition): not_saved promises no user entry was written.
	// Read every chat back from the store (not from the fake): the chat that
	// was minted before the refusal exists but holds no user entry.
	all, err := store.ListSessionsFiltered(func(*session.UnifiedMeta) bool { return true })
	require.NoError(t, err)
	require.NotEmpty(t, all, "SETUP: the refused first message minted a chat, so there is something to read")
	for _, m := range all {
		entries, rerr := store.ReadTranscript(m.ID)
		if rerr != nil {
			// A chat with no transcript file yet has no user entry.
			require.ErrorIs(t, rerr, os.ErrNotExist, "reading the transcript of %s", m.ID)
			continue
		}
		for _, e := range entries {
			assert.NotEqual(t, "user", e.Role, "no user entry may exist in chat %s after a refused first message", m.ID)
		}
	}
}
