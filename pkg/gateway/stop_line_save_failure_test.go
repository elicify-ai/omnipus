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
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestStopLine_SaveFailure_StillSendsTheLiveLine(t *testing.T) {
	f := newStopHelperApprovalFixture(t)
	f.h.notifStore = notifications.NewStore(t.TempDir())
	owner := f.newChat(t)
	// I-b ruling (brief 12 W9): hub-only delivery — the fixture's connection
	// must be bound to the chat's session hub to receive the live line.
	bindTestConnToSession(f.h, owner, owner, f.wc)
	forward := &eventForwardState{h: f.h, wc: f.wc}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			forward.onNotification(event)
		}
	})

	// Make every further store WRITE to the chat's transcript fail while
	// reads stay healthy: seed one entry so <BaseDir>/<owner>/transcript.jsonl
	// exists, then chmod 0o400 THAT FILE — every append now fails with EACCES.
	// (A read-only store ROOT does nothing: appends into an existing session
	// folder never touch the root, so the save would sail through and the
	// premise would be untested — the developer's W2 finding, verified.)
	require.NoError(t, f.al.GetSessionStore().AppendTranscriptStrict(owner, session.TranscriptEntry{
		ID: "seed-before-save-failure", Type: session.EntryTypeMessage, Role: "user",
		Content:   "fixture seed so the transcript file exists",
		Timestamp: time.Now().UTC(),
	}), "fixture: the seed entry persists")
	storeRoot := f.al.GetSessionStore().BaseDir()
	require.NotEmpty(t, storeRoot, "fixture: the loop's store root resolves")
	transcript := filepath.Join(storeRoot, owner, "transcript.jsonl")
	require.FileExists(t, transcript, "fixture: the seed created the chat's transcript file")
	require.NoError(t, os.Chmod(transcript, 0o400), "fixture: the transcript file goes read-only")
	t.Cleanup(func() { _ = os.Chmod(transcript, 0o644) })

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

	// Nothing is persisted: after a reload the line is missing (accepted) —
	// the transcript only carries the seed.
	entries, err := f.al.GetSessionStore().ReadTranscript(owner)
	require.NoError(t, err, "reads stay healthy on the write-failing file")
	for _, e := range entries {
		assert.False(t, e.Type == "system" && e.SystemSubtype == "system_line",
			"GAP-3(b): a failed save persists nothing — no retry, no fallback store")
	}

	// One ERROR names the session, the line_id and the outcome class.
	captured := logs()
	assert.Contains(t, captured, "ERROR",
		"the failed save logs at ERROR level, log:\n%s", captured)
	assert.True(t, strings.Contains(captured, owner),
		"the ERROR names the session, log:\n%s", captured)
	assert.True(t, strings.Contains(captured, lineID),
		"the ERROR names the line_id, log:\n%s", captured)
	assert.True(t, strings.Contains(strings.ToLower(captured), "latch"),
		"the ERROR names the outcome class (latch), log:\n%s", captured)
}

// captureStopLineLog captures slog output by swapping the default handler,
// as stop_notice_empty_session_test.go does: publishStopLine reports a
// failed save through slog, not the pkg/logger file logger (brief 11 W2 —
// the first capture rode the wrong logging path and saw nothing).
func captureStopLineLog(t *testing.T) func() string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() string { return buf.String() }
}
