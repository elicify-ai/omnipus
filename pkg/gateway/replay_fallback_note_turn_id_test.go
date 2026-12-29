package gateway

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// The replayed fallback note carries the turn it was saved with, so the
// client can show the note once per turn and model pair after a reconnect.
// A note saved without a turn leaves turn_id off the wire entirely
// (ProviderFallbackNote.turn_id is optional).
func TestReplayFallbackNote_TurnIDFromSavedEntry(t *testing.T) {
	base := session.TranscriptEntry{
		ID: "entry-fbnote-turn", Type: session.EntryTypeProviderFallback, Role: "system",
		Content:          "Answered by the Fallback model (model-fallback) because model-a was unavailable.",
		Timestamp:        time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC),
		Model:            "model-fallback",
		UnavailableModel: "model-a",
		UnavailableCode:  "rate_limited",
	}

	t.Run("saved turn is replayed", func(t *testing.T) {
		entry := base
		entry.TurnID = "turn-7f3a"
		note := buildReplayFallbackNote("sess-turn-id", entry)
		require.NotNil(t, note.TurnId, "a note saved with a turn must replay its turn_id")
		require.Equal(t, "turn-7f3a", *note.TurnId)

		raw, err := json.Marshal(note)
		require.NoError(t, err)
		var wire map[string]any
		require.NoError(t, json.Unmarshal(raw, &wire))
		require.Equal(t, "turn-7f3a", wire["turn_id"])
	})

	t.Run("note saved without a turn has no turn_id field", func(t *testing.T) {
		note := buildReplayFallbackNote("sess-turn-id", base)
		require.Nil(t, note.TurnId)

		raw, err := json.Marshal(note)
		require.NoError(t, err)
		var wire map[string]any
		require.NoError(t, json.Unmarshal(raw, &wire))
		_, present := wire["turn_id"]
		require.False(t, present, "turn_id must be absent, not empty, when the saved note has no turn: %s", raw)
	})
}
