// stop_line_save_failure_test.go — GAP-3(b), the Stop line save-failure rule
// (Chief Architect spec check 2026-12-02 17:20Z §3b; spec §7.5/§11.2): a Stop
// line whose save fails is STILL sent live — never the silent failed Stop
// that D68 and the latch work exist to prevent — one ERROR names the session,
// the line_id and the outcome class, no retry and no fallback store, and
// nothing is persisted (after a reload the line is missing, accepted and
// logged like FR-005).
//
// §8.2's centre rule ("a failed write pushes nothing") deliberately does NOT
// carry over to the line carrier.
//
// RED on the landing-1 tree: today the stop hooks write centre entries, and a
// failed centre write pushes nothing at all — so the live-line assert fails
// (no system_line frame arrives), and the persisted-shape asserts are the
// GREEN-time controls.
package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

func TestStopLine_SaveFailure_StillSendsTheLiveLine(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = notifications.NewStore(t.TempDir())
	owner := f.newChat(t)
	forward := &eventForwardState{h: f.h, wc: f.wc}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			forward.onNotification(event)
		}
	})

	// Make every further store WRITE fail while reads stay healthy: a
	// read-only store root rejects the line's append (the chat and its
	// existing records are already on disk).
	storeRoot := f.al.GetSessionStore().BaseDir()
	require.NotEmpty(t, storeRoot, "fixture: the loop's store root resolves")
	require.NoError(t, os.Chmod(storeRoot, 0o500))
	t.Cleanup(func() { _ = os.Chmod(storeRoot, 0o700) })

	logs := captureStopLineLog(t)
	f.h.buildCancelHooks(f.wc).OnLatchExpired(agent.CancelScope{SessionID: owner},
		agent.CancelCanceller{UserID: f.wc.userID, Channel: "web"})

	// GAP-3(b): the live line is sent DESPITE the failed save.
	frames := drainStopNoticeInputs(t, f)
	require.Len(t, frames, 1, "GAP-3(b): the save failure must not swallow the live line — the person who pressed Stop learns it failed now")
	raw, ok := frames[0].([]byte)
	require.True(t, ok, "the line arrives as raw JSON bytes")
	var frame struct {
		Type      string         `json:"type"`
		SessionId string         `json:"session_id"`
		Line      map[string]any `json:"line"`
	}
	require.NoError(t, json.Unmarshal(raw, &frame))
	require.Equal(t, "system_line", frame.Type,
		"GAP-3(b): the frame is the Stop outcome system line — today a failed save pushes nothing, and today's carrier is the centre frame")
	assertStopSystemLine(t, raw, owner, "save_failure")
	// §13.2: even a save-failed line carries the frozen latch sentence verbatim.
	assert.Equal(t, stopLineLatch, frame.Line["text"],
		"§13.2 — the save-failed Stop line still carries the frozen latch sentence verbatim")
	lineID, _ := frame.Line["line_id"].(string)
	require.NotEmpty(t, lineID, "the line carries its line_id")

	// Nothing is persisted: after a reload the line is missing (accepted).
	entries, err := f.al.GetSessionStore().ReadTranscript(owner)
	require.NoError(t, err, "reads stay healthy on the read-only root")
	for _, e := range entries {
		assert.False(t, e.Type == "system" && e.SystemSubtype == "system_line",
			"GAP-3(b): a failed save persists nothing — no retry, no fallback store")
	}

	// One ERROR names the session, the line_id and the outcome class.
	captured := logs()
	assert.True(t, strings.Contains(captured, owner),
		"the ERROR names the session, log:\n%s", captured)
	assert.True(t, strings.Contains(captured, lineID),
		"the ERROR names the line_id, log:\n%s", captured)
	assert.True(t, strings.Contains(strings.ToLower(captured), "latch"),
		"the ERROR names the outcome class (latch), log:\n%s", captured)
}

// captureStopLineLog captures ERROR-level log output the way
// pkg/notifications/router_test.go::captureNotificationsLog does.
func captureStopLineLog(t *testing.T) func() string {
	t.Helper()
	logFile := filepath.Join(t.TempDir(), "stop-line.log")
	prevLevel := logger.GetLevel()
	t.Cleanup(logger.DisableConsole())
	logger.SetLevel(logger.ERROR)
	if err := logger.EnableFileLogging(logFile); err != nil {
		t.Fatalf("EnableFileLogging: %v", err)
	}
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prevLevel)
	})
	return func() string {
		data, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read captured log file: %v", err)
		}
		return string(data)
	}
}
