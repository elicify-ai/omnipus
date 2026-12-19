package gateway

// Issue #2094 — a delegation whose explicit task label exceeds the
// SubagentStartFrame wire cap (100 UTF-16 units, maxLength in
// contracts/components/schemas/SubagentStartFrame.yaml) used to be stored
// verbatim; the over-cap record failed replay schema validation and ONE
// invalid frame failed the WHOLE history page (HTTP 500 "session storage
// failed", forever). These tests pin the three parts of the fix: the stored
// label self-heals on read (RED-1), the explicit label is clamped at the
// replay reconstruction (write-side twin of pkg/agent's clamp), and a
// projection failure is classified and logged as one — never as a storage
// failure (RED-3).

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// TestHistoryPage_LongStoredSubagentStartLabel_ServableSpanRow (issue #2094
// RED-1): a transcript already carrying an over-cap subagent_start label —
// the shape the pre-fix writer persisted, seeded verbatim here — must yield a
// servable history page whose span row carries the clamped label. The real
// weigher runs: the page is prepared and schema-validated exactly as a REST
// read prepares it.
func TestHistoryPage_LongStoredSubagentStartLabel_ServableSpanRow(t *testing.T) {
	work := t.TempDir()
	sessions := filepath.Join(work, "sessions")
	store, err := session.NewUnifiedStore(sessions)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	sid := "hist-label-clamp-poisoned"
	_, err = store.GetOrCreateScheduledSession(sid, "mia")
	require.NoError(t, err)

	// 175 characters past the 100-unit cap, multi-byte on purpose: a byte-wise
	// cut would corrupt the frame mid-rune, the clamp must not.
	longLabel := strings.Repeat("羽", 175)
	childID, agentID := "child-poisoned", "mia"
	poisoned := generated.SubagentStartFrame{
		Type:           string(generated.WsFrameTypeSubagentStart),
		SessionId:      sid,
		ChildSessionId: &childID,
		AgentId:        &agentID,
		SpanId:         "span_call-poison",
		ParentCallId:   "call-poison",
		TaskLabel:      longLabel,
	}
	require.NoError(t, store.AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID:             "call-poison:start",
		Type:           session.EntryTypeSystem,
		SystemSubtype:  session.SystemSubtypeSubagentStart,
		AgentID:        agentID,
		Timestamp:      time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC),
		ViewMembership: session.ViewMembershipChat,
		SubagentStart:  &poisoned,
	}), "seed the poisoned persisted frame exactly as steer_frames.go wrote it")

	deps := historyPageProjectionDeps{
		ToolStore:   newToolResultStore(work),
		TerminalAsk: loadTerminalAskRecord(store, sid),
		Home:        work,
	}
	req, err := newHistoryPageRequest(sid, session.ChatHistoryPageOptions{Limit: 40, MinRows: 20}, deps)
	require.NoError(t, err)
	req.keep = historyKeepBody

	// Capture the history warnings: a row the projection cannot serve is
	// replaced by the D4 placeholder with a history_item_placeholder warning —
	// the self-healed row must be served as itself, not degraded.
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	prepared, err := req.Read(context.Background(), store)
	require.NoError(t, err, "the stored over-cap label must self-heal on read — one bad frame must not fail the whole page")

	// keep = historyKeepBody releases every carrier copy except the encoded
	// REST body — the artifact a chat open actually receives.
	body := string(prepared.encodedResponse)
	require.NotEmpty(t, body, "the history page must be servable")
	require.Contains(t, body, "subagent_start", "the page must include the delegation span row")
	require.Contains(t, body, strings.Repeat("羽", 100), "the servable label is the 100-rune clamp")
	require.NotContains(t, body, strings.Repeat("羽", 101), "no over-cap label may reach the wire")
	require.NotContains(t, logs.String(), "history_item_placeholder",
		"the self-healed row is served as itself — no placeholder degradation")
	// The heal repairs the frame, so no projection failure is logged at all —
	// and no stored label text reaches the log either way.
	require.NotContains(t, logs.String(), longLabel, "no stored label text reaches the log")
}

// TestHistoryPage_SupplementaryLabel_WithinBothValidatorsCaps (round 1,
// code-review + silent-failure finding 2): the browser's generated Zod
// schema counts UTF-16 code units (z.string().max(100) reads .length), the
// server schema counts runes. A stored label of supplementary characters
// (each 2 UTF-16 units) must self-heal to a value BOTH validators accept —
// at most 100 UTF-16 units and at most 100 runes, never a split surrogate.
func TestHistoryPage_SupplementaryLabel_WithinBothValidatorsCaps(t *testing.T) {
	work := t.TempDir()
	sessions := filepath.Join(work, "sessions")
	store, err := session.NewUnifiedStore(sessions)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	sid := "hist-label-clamp-astral"
	_, err = store.GetOrCreateScheduledSession(sid, "mia")
	require.NoError(t, err)

	longLabel := strings.Repeat("𠮷", 175) // U+20BB7: 1 rune, 2 UTF-16 units each
	childID, agentID := "child-astral", "mia"
	poisoned := generated.SubagentStartFrame{
		Type:           string(generated.WsFrameTypeSubagentStart),
		SessionId:      sid,
		ChildSessionId: &childID,
		AgentId:        &agentID,
		SpanId:         "span_call-astral",
		ParentCallId:   "call-astral",
		TaskLabel:      longLabel,
	}
	require.NoError(t, store.AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID:             "call-astral:start",
		Type:           session.EntryTypeSystem,
		SystemSubtype:  session.SystemSubtypeSubagentStart,
		AgentID:        agentID,
		Timestamp:      time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC),
		ViewMembership: session.ViewMembershipChat,
		SubagentStart:  &poisoned,
	}), "seed the supplementary-character stored frame exactly as steer_frames.go wrote it")

	deps := historyPageProjectionDeps{
		ToolStore:   newToolResultStore(work),
		TerminalAsk: loadTerminalAskRecord(store, sid),
		Home:        work,
	}
	req, err := newHistoryPageRequest(sid, session.ChatHistoryPageOptions{Limit: 40, MinRows: 20}, deps)
	require.NoError(t, err)
	req.keep = historyKeepBody

	prepared, err := req.Read(context.Background(), store)
	require.NoError(t, err, "the stored supplementary-character label must self-heal on read")

	body := string(prepared.encodedResponse)
	require.Contains(t, body, strings.Repeat("𠮷", 50), "the served label is the 100-UTF-16-unit clamp (50 supplementary characters)")
	require.NotContains(t, body, strings.Repeat("𠮷", 51), "no label over 100 UTF-16 units may reach the wire — z.string().max(100) would drop the frame")
}

// TestResolveTaskLabel_ExplicitLabelClampedToWireCap (issue #2094, write-side
// twin): resolveTaskLabel reconstructs a span label on replay from a spawn
// call's parameters; an explicit label longer than the wire cap must be
// clamped to the 100-unit cap on a rune boundary. The task-text fallback
// keeps its 60-rune shortening.
func TestResolveTaskLabel_ExplicitLabelClampedToWireCap(t *testing.T) {
	long := strings.Repeat("a", 175)
	got := resolveTaskLabel(session.ToolCall{Tool: "delegate", Parameters: map[string]any{"label": long}})
	require.LessOrEqual(t, len([]rune(got)), 100, "an explicit label is clamped to the SubagentStartFrame wire cap")
	require.Equal(t, strings.Repeat("a", 100), got, "the clamp keeps the first 100 runes")

	multi := strings.Repeat("羽", 120)
	got = resolveTaskLabel(session.ToolCall{Tool: "delegate", Parameters: map[string]any{"label": multi}})
	require.Equal(t, strings.Repeat("羽", 100), got, "the clamp cuts on a rune boundary")

	got = resolveTaskLabel(session.ToolCall{Tool: "delegate", Parameters: map[string]any{"task": long}})
	require.Equal(t, strings.Repeat("a", 60), got, "the task-text fallback keeps its 60-rune shortening")
}

// TestResolveTaskLabel_TaskFallbackFitsUTF16UnitsAndRunes (review round 2,
// R2-1/F2): the replay task fallback is cut to 60 runes — but 60
// supplementary characters are 120 UTF-16 code units, and the browser's
// z.string().max(100) counts UTF-16 units, so the reconstructed live frame
// is dropped client-side. The fallback must satisfy the same wire cap as the
// explicit label: at most 100 UTF-16 units AND at most 100 runes, on a
// whole-rune cut.
func TestResolveTaskLabel_TaskFallbackFitsUTF16UnitsAndRunes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		taskRunes int
	}{
		{"60_supplementary_run_is_120_units", 60},
		{"51_supplementary_run_is_102_units", 51},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := strings.Repeat("𠮷", tc.taskRunes) // U+20BB7: 1 rune, 2 UTF-16 units each
			got := resolveTaskLabel(session.ToolCall{Tool: "delegate", Parameters: map[string]any{"task": task}})
			require.LessOrEqual(t, labelUTF16Units(got), 100, "the reconstructed label fits the browser's UTF-16 count")
			require.LessOrEqual(t, len([]rune(got)), 100, "the reconstructed label fits the server's rune count")
			require.Equal(t, strings.Repeat("𠮷", 50), got,
				"the 60-rune fallback is then cut to 100 UTF-16 units (50 whole supplementary characters)")
			require.Equal(t, []rune(got), utf16.Decode(utf16.Encode([]rune(got))), "no surrogate pair is split")
		})
	}
	// At or under the bound the fallback is unchanged.
	require.Equal(t, strings.Repeat("𠮷", 50),
		resolveTaskLabel(session.ToolCall{Tool: "delegate", Parameters: map[string]any{"task": strings.Repeat("𠮷", 50)}}),
		"50 supplementary characters are exactly 100 UTF-16 units — kept whole")
}

// labelUTF16Units counts UTF-16 code units the way the browser's
// z.string().max(100) does (JavaScript string length): one unit per BMP
// rune, two per supplementary rune.
func labelUTF16Units(s string) int {
	return len(utf16.Encode([]rune(s)))
}

// TestHistoryProjectionFailure_ClassifiedAndCauseLogged (issue #2094 RED-3):
// a projection-layer failure must reach the client as "history could not be
// loaded" with reason projection_error, and the server log must name the
// sanitized cause — never the "session storage failure" line that sends an
// operator off to check disk space.
func TestHistoryProjectionFailure_ClassifiedAndCauseLogged(t *testing.T) {
	work := t.TempDir()
	sessions := filepath.Join(work, "sessions")
	store, err := session.NewUnifiedStore(sessions)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	sid := "hist-label-clamp-classify"
	_, err = store.GetOrCreateScheduledSession(sid, "mia")
	require.NoError(t, err)
	require.NoError(t, store.AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID: "seed-row", Role: "user", Content: "row", Timestamp: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC),
	}), "seed one row so the weigher really runs")

	// The exact production chain: the gateway's weigher fails projection-side
	// (here: the poisoned-frame refusal, verbatim), and the session store wraps
	// it into ChatHistoryUnavailableError{projection_error}.
	_, err = store.ReadChatHistoryPage(context.Background(), sid, session.ChatHistoryPageOptions{
		Limit: 40, MinRows: 20,
		Weigh: func(ctx context.Context, p session.ChatHistoryPage) (session.ChatHistoryWeight, error) {
			return session.ChatHistoryWeight{}, historyProjectionError(errors.New("invalid prepared historical frame"))
		},
	})
	require.Error(t, err, "the failing weigher must fail the read")
	var unavailable *session.ChatHistoryUnavailableError
	require.ErrorAs(t, err, &unavailable, "the production wrap for a projection-layer failure")
	require.Equal(t, "projection_error", unavailable.Reason)

	state := historyStateForError(err)
	require.NotNil(t, state.Reason)
	require.Equal(t, "projection_error", *state.Reason)
	require.NotNil(t, state.Message)
	require.Equal(t, historyUnavailableCopy, *state.Message, "projection_error carries the could-not-load copy, not the storage copy")

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	w := httptest.NewRecorder()
	historyHTTPFailure(context.Background(), w, sid, err)

	require.Contains(t, w.Body.String(), historyUnavailableCopy, "the client copy is the could-not-load one")
	require.NotContains(t, logs.String(), "session storage failure", "a projection failure must not log as a storage failure")
	// Round 1 (code-review + silent-failure findings): the log names a fixed,
	// closed-set class — never dependency error text, whose wrapper prefixes
	// can embed stored values (a saved result's ref rides its read error).
	require.Contains(t, logs.String(), `class="unclassified projection failure"`,
		"unrecognized cause text logs the generic class, never the text itself")
	require.NotContains(t, logs.String(), "invalid prepared historical frame",
		"the cause text itself is never logged")
}
