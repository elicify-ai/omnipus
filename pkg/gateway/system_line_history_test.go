// system_line_history_test.go — T-28, the §7.5 history integrations for the
// new system-line carrier (spec a194b2d98 §7.5, §11.4 item 5; DS row S-106,
// S-55). RED on the landing-1 code: the carrier is unknown to every one of
// the four integrations today — replay dispatch falls through to the generic
// message frame, the prepared-page validator answers "unclassified historical
// frame", and the REST projection has no Message.system_line to project.
//
// Integration 1 (persist) is proven by the producer rows — the Stop-outcome
// line (stop_outcome_system_line_test.go) and the retry-record line
// (pkg/agent system_line_retry_record_test.go) append real entries; this file
// seeds the same stamped entry shape to drive integrations 2–4 through the
// real gateway handlers.
package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// validHistoryPosition is a §7.5-conforming history position: the
// pre-existing ^hp1_[A-Za-z0-9_-]{43}$ contract (47 chars total).
var validHistoryPosition = "hp1_" + strings.Repeat("A", 43)

// systemLineEntry is the §7.5 persisted entry shape: type system, stamped
// system_subtype "system_line" (the discriminator replay reads — never
// Content), carrying the line text. The typed SystemLine payload field of the
// entry is WP-0's; the dispatcher behaviour this file pins keys on the stamp.
func systemLineEntry(id, text string) session.TranscriptEntry {
	return session.TranscriptEntry{
		ID: id, Type: session.EntryTypeSystem, SystemSubtype: "system_line",
		Role: "system", Content: text, Timestamp: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC),
	}
}

func TestSystemLineHistoryContract(t *testing.T) {
	entry := systemLineEntry("sl-1", "Stop did not take effect.")

	// Integration 1: the stamped entry round-trips a real store (the persist
	// precondition every producer row relies on).
	store, err := session.NewUnifiedStore(t.TempDir() + "/sessions")
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	require.NoError(t, store.AppendTranscriptStrict(meta.ID, entry))
	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "system_line", entries[0].SystemSubtype, "persist: the stamp survives the store round-trip")

	// Integration 2: replay re-emits a SystemLineFrame and stamps
	// history_origin — never the generic message frame, never an
	// "unclassified historical frame" (S-106).
	sr := &streamReplayState{sessionID: meta.ID, historyOrigin: &generated.HistoryEntryOrigin{
		Position: validHistoryPosition, EntryId: &entry.ID,
	}}
	var frames []json.RawMessage
	require.NoError(t, sr.replayEntry(context.Background(), 0, entries[0], nil, func(f any) error {
		raw, mErr := json.Marshal(f)
		if mErr != nil {
			return mErr
		}
		frames = append(frames, raw)
		return nil
	}))
	require.Len(t, frames, 1, "replay: exactly one frame for the system line")
	var frame map[string]any
	require.NoError(t, json.Unmarshal(frames[0], &frame))
	require.Equal(t, "system_line", frame["type"],
		"§7.5 item 2: replay re-emits a SystemLineFrame for the stamped entry — today it falls through to the generic frame")
	line, ok := frame["line"].(map[string]any)
	require.True(t, ok, "replay: the frame carries the SystemLine content object")
	assert.Equal(t, "Stop did not take effect.", line["text"], "replay: the line text is the persisted text")
	assert.NotNil(t, frame["history_origin"], "§7.5: the historical copy is stamped with history_origin")

	// Integration 3: the prepared page accepts the carrier and weighs it like
	// every other frame (validateHistorySourceFrame must gain the
	// "system_line" name — today it answers "unclassified historical frame").
	rawFrame, err := json.Marshal(map[string]any{
		"type": "system_line", "session_id": meta.ID, "line": map[string]any{
			"line_id": "sl-1", "line_type": "warning",
			"text": "Stop did not take effect.", "min_level": "normal",
			"created_at": "2026-12-02T10:00:00Z",
		},
		"history_origin": map[string]any{"position": validHistoryPosition},
	})
	require.NoError(t, err)
	require.NoError(t, validateHistorySourceFrame(rawFrame),
		"§7.5 item 3: the prepared page accepts a system_line historical frame")

	// Integration 4: REST history projects the entry to Message.system_line.
	// The position must be a real §7.5 history position (brief 12 W12: "p1"
	// fails the Message schema's ^hp1_… pattern, so the projection showed the
	// placeholder message and the field assert could never see system_line).
	message, _, err := historyWireMessage(meta.ID, session.ChatHistoryEntry{Position: session.HistoryPosition(validHistoryPosition), Entry: entries[0]})
	require.NoError(t, err)
	rawMessage, err := json.Marshal(message)
	require.NoError(t, err)
	assert.Contains(t, string(rawMessage), `"system_line"`,
		"§7.5 item 4: the REST projection exposes Message.system_line — today the field does not exist")
}
