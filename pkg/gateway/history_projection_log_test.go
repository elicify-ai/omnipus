package gateway

// Issue #2094 fix round 1 (code-review + silent-failure findings): the
// projection-failure log must never carry stored values. A saved result's
// ref rides its read-error prefix ("tool_result_store: read <ref>: ..."),
// so the log's cause is a fixed, closed-set classification — never
// dependency error text.

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// TestHistoryProjectionLog_NeverCarriesStoredValues: a stored _ref result
// whose read fails must fail the page with projection_error, and the
// error-level log must name a safe classification — the stored ref (a
// synthetic canary, short and overlong) appears in no log line.
func TestHistoryProjectionLog_NeverCarriesStoredValues(t *testing.T) {
	work := t.TempDir()
	sessions := filepath.Join(work, "sessions")
	store, err := session.NewUnifiedStore(sessions)
	require.NoError(t, err)
	sid := "hist-canary-leak"
	_, err = store.GetOrCreateScheduledSession(sid, "mia")
	require.NoError(t, err)

	shortCanary := "PRIVATE_RECORD_CANARY"
	longCanary := "PRIVATE_RECORD_CANARY_OVERLONG_" + strings.Repeat("x", 300)
	resultsDir := filepath.Join(work, "tool_results", sid)
	require.NoError(t, os.MkdirAll(resultsDir, 0o755))
	// The short canary fails as a directory at the ref's path: the open
	// succeeds, the read fails, and readByRef copies the stored ref into its
	// error prefix — deterministic on every supported platform, no permission
	// tricks. The overlong canary needs no fixture at all: its own name
	// exceeds the filesystem's per-file limit, so the open itself fails and
	// readByRef wraps that error with the stored ref verbatim — the exact
	// production path an oversized saved ref takes.
	require.NoError(t, os.Mkdir(filepath.Join(resultsDir, shortCanary+".json"), 0o755))
	require.NoError(t, store.AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID: "canary-row", Role: "user", Content: "row with stored refs", AgentID: "mia",
		Timestamp:      time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC),
		ViewMembership: session.ViewMembershipChat,
		ToolCalls: []session.ToolCall{
			{ID: "call-canary-1", Tool: "read_result", Status: "success", Result: map[string]any{"_ref": true, "ref": shortCanary}},
			{ID: "call-canary-2", Tool: "read_result", Status: "success", Result: map[string]any{"_ref": true, "ref": longCanary}},
		},
	}), "seed stored _ref results whose refs are the canaries")

	deps := historyPageProjectionDeps{ToolStore: newToolResultStore(work), TerminalAsk: loadTerminalAskRecord(store, sid), Home: work}
	req, err := newHistoryPageRequest(sid, session.ChatHistoryPageOptions{Limit: 40, MinRows: 20}, deps)
	require.NoError(t, err)
	req.keep = historyKeepBody

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	_, err = req.Read(context.Background(), store)
	require.Error(t, err, "the unreadable stored refs must fail the page preparation")
	var unavailable *session.ChatHistoryUnavailableError
	require.ErrorAs(t, err, &unavailable, "the production wrap for a projection-layer failure")
	require.Equal(t, "projection_error", unavailable.Reason)

	historyHTTPFailure(context.Background(), httptest.NewRecorder(), sid, err)

	require.Contains(t, logs.String(), "rest: history projection failure", "the projection ERR is written")
	require.NotContains(t, logs.String(), shortCanary, "the stored short canary must appear in no log line")
	require.NotContains(t, logs.String(), longCanary, "the stored overlong canary must appear in no log line")
}

// TestHistoryProjectionLog_FormatCheckClassNamesFrameType: a stored frame the
// heal cannot repair (parent_call_id lost — a required schema field the label
// heal does not touch) fails the page with projection_error, and the REST
// error log names the frame type in its closed-set class — a wire enum value,
// never the frame's content.
func TestHistoryProjectionLog_FormatCheckClassNamesFrameType(t *testing.T) {
	work := t.TempDir()
	sessions := filepath.Join(work, "sessions")
	store, err := session.NewUnifiedStore(sessions)
	require.NoError(t, err)
	sid := "hist-frame-class"
	_, err = store.GetOrCreateScheduledSession(sid, "mia")
	require.NoError(t, err)

	// The poisoned value doubles as the leak canary: the class may name the
	// frame TYPE, never any frame content.
	poison := "POISONED_PARENT_CALL_9f2b1c"
	broken := generated.SubagentStartFrame{
		Type:         string(generated.WsFrameTypeSubagentStart),
		SessionId:    sid,
		SpanId:       "span_call-broken",
		ParentCallId: "", // required, minLength 1 — unhealable
		TaskLabel:    poison,
	}
	require.NoError(t, store.AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID:             "call-broken:start",
		Type:           session.EntryTypeSystem,
		SystemSubtype:  session.SystemSubtypeSubagentStart,
		AgentID:        "mia",
		Timestamp:      time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC),
		ViewMembership: session.ViewMembershipChat,
		SubagentStart:  &broken,
	}), "seed a stored frame that fails its schema check in a way the heal does not repair")

	deps := historyPageProjectionDeps{ToolStore: newToolResultStore(work), TerminalAsk: loadTerminalAskRecord(store, sid), Home: work}
	req, err := newHistoryPageRequest(sid, session.ChatHistoryPageOptions{Limit: 40, MinRows: 20}, deps)
	require.NoError(t, err)

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	w := httptest.NewRecorder()

	_, err = req.Read(context.Background(), store)
	require.Error(t, err, "the unhealable frame must fail the page preparation")
	historyHTTPFailure(context.Background(), w, sid, err)

	require.Contains(t, w.Body.String(), historyUnavailableCopy, "the client copy is the could-not-load one")
	require.Contains(t, logs.String(), "rest: history projection failure", "the projection ERR is written")
	require.Contains(t, logs.String(), `class="subagent_start frame failed its format check"`,
		"the format-check failure is classified with its frame type — a wire enum value, not content")
	require.NotContains(t, logs.String(), poison, "no frame content reaches the log")
}
