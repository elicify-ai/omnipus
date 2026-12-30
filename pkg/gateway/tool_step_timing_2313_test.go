package gateway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2313 F6: the admitted start is a saved call fact, not the transcript
// timestamp or a value inferred from a recorded duration.
func TestSavedToolStepTiming2313_HistoryAndReplayPreserveAdmittedTiming(t *testing.T) {
	const (
		sid      = "timing-2313-session"
		entryID  = "timing-2313-owner"
		callID   = "timing-2313-call"
		position = "hp1_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		measured = 375 // Nonzero saved elapsed milliseconds, not a wall-clock tolerance.
	)
	admitted := time.Date(2026, time.December, 30, 8, 15, 0, 123456789, time.UTC)
	written := admitted.Add(3 * time.Second) // Neither admission nor completion.

	// DurationMS is not presence-aware: a measured zero and an unknown
	// terminal end cannot be distinguished. Leave that terminal case to a
	// follow-up storage/wire contract decision; running has no result at all.
	for _, tc := range []struct {
		name       string
		status     string
		startedAt  *time.Time
		durationMS int64
		frames     int
	}{
		{"measured", "success", &admitted, measured, 2},
		{"legacy_duration_without_start", "success", nil, measured, 2},
		{"running_without_end", "running", &admitted, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := session.ChatHistoryEntry{
				Position: position,
				Entry: session.TranscriptEntry{
					ID: entryID, Type: session.EntryTypeToolCall, Role: "assistant",
					Timestamp: written, AgentID: "mia", ViewMembership: session.ViewMembershipChat,
					ToolCalls: []session.ToolCall{{
						ID: callID, Tool: "read_file", Status: tc.status,
						StartedAt: tc.startedAt, DurationMS: tc.durationMS,
					}},
				},
			}

			// Inspect the bytes returned by the real REST history projection,
			// not the stored ToolCall or a test-defined output struct.
			_, encoded, historyErr := historyWireMessage(sid, source)
			require.NoError(t, historyErr, "build REST history message")
			var history struct {
				ID        string                       `json:"id"`
				Position  string                       `json:"history_position"`
				ToolCalls []map[string]json.RawMessage `json:"tool_calls"`
			}
			require.NoError(t, json.Unmarshal(encoded, &history))
			require.Equal(t, entryID, history.ID)
			require.Equal(t, position, history.Position)
			require.Len(t, history.ToolCalls, 1, "REST history must retain the saved call")
			call := history.ToolCalls[0]
			require.Equal(t, `"`+callID+`"`, string(call["id"]))
			assert.Equal(t, `"`+tc.status+`"`, string(call["status"]))
			assertSavedToolStepStart2313(t, "REST history", call, tc.startedAt)
			if tc.frames == 1 {
				assert.NotContains(t, call, "duration_ms", "REST history must not invent a running call's elapsed time")
			} else {
				assert.Equal(t, "375", string(call["duration_ms"]), "REST history must preserve measured elapsed milliseconds")
			}

			// Replay the same source through the actual entry emitter and its
			// start/result builders, with the same origin used by history replay.
			sr := &streamReplayState{sessionID: sid, entries: []session.TranscriptEntry{source.Entry}}
			sr.prepareReplay()
			sr.historyOrigin = historyFactOrigin(&source)
			var frames []map[string]json.RawMessage
			replayErr := sr.replayEntry(context.Background(), 0, source.Entry, nil, func(frame any) error {
				raw, err := json.Marshal(frame)
				if err != nil {
					return err
				}
				var object map[string]json.RawMessage
				if err := json.Unmarshal(raw, &object); err != nil {
					return err
				}
				frames = append(frames, object)
				return nil
			})
			require.NoError(t, replayErr, "marshal emitted replay frames")
			require.Len(t, frames, tc.frames, "running calls emit only a start; completed calls emit a start and result")
			for i, frame := range frames {
				kind := "tool_call_start"
				if i == 1 {
					kind = "tool_call_result"
				}
				require.Equal(t, `"`+kind+`"`, string(frame["type"]))
				require.Equal(t, `"`+sid+`"`, string(frame["session_id"]), "%s session", kind)
				require.Equal(t, `"`+callID+`"`, string(frame["call_id"]), "%s call", kind)
				var origin struct {
					EntryID  string `json:"entry_id"`
					Position string `json:"position"`
				}
				require.NoError(t, json.Unmarshal(frame["history_origin"], &origin), "%s history origin", kind)
				assert.Equal(t, entryID, origin.EntryID, "%s must belong to the REST owner", kind)
				assert.Equal(t, position, origin.Position, "%s must belong to the same saved occurrence", kind)
				assertSavedToolStepStart2313(t, kind, frame, tc.startedAt)
				if i == 0 {
					assert.NotContains(t, frame, "duration_ms", "a replay start is not a completion")
				} else {
					assert.Equal(t, `"success"`, string(frame["status"]))
					assert.Equal(t, "375", string(frame["duration_ms"]), "replay result must preserve measured elapsed milliseconds")
				}
			}
		})
	}
}

func assertSavedToolStepStart2313(t *testing.T, carrier string, object map[string]json.RawMessage, want *time.Time) {
	t.Helper()
	raw, present := object["started_at"]
	if want == nil {
		assert.False(t, present, "%s: legacy started_at must be omitted, got %s", carrier, raw)
		return
	}
	if !assert.True(t, present, "%s: missing started_at, want admitted start %s", carrier, want.Format(time.RFC3339Nano)) {
		return
	}
	var got *time.Time
	if assert.NoError(t, json.Unmarshal(raw, &got), "%s: started_at is not an RFC3339 timestamp", carrier) &&
		assert.NotNil(t, got, "%s: started_at must not be null", carrier) {
		assert.True(t, want.Equal(*got), "%s: started_at = %s, want exact admitted start %s",
			carrier, got.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
	}
}
