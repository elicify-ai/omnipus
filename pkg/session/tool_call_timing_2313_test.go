// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package session

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2313: a measured duration (including zero) carries both keys. A known
// start alone must not imply a measured end, even on a legacy positive duration.
func TestToolCallTiming2313(t *testing.T) {
	const startedAt = `"2026-03-27T10:00:00Z"`
	cases := []struct {
		name         string
		fixture      string
		wantDuration string // Empty means the duration_ms key must be absent.
		wantMeasured bool   // False means absent, not an explicit JSON false.
	}{
		{
			name:         "measured_zero_retains_both_keys",
			fixture:      `{"id":"call-zero","tool":"read_file","status":"success","started_at":` + startedAt + `,"duration_ms":0,"duration_measured":true}`,
			wantDuration: "0",
			wantMeasured: true,
		},
		{
			name:         "measured_positive_retains_both_keys",
			fixture:      `{"id":"call-positive","tool":"read_file","status":"success","started_at":` + startedAt + `,"duration_ms":1,"duration_measured":true}`,
			wantDuration: "1",
			wantMeasured: true,
		},
		{
			name:    "unknown_terminal_end_omits_both_keys",
			fixture: `{"id":"call-unknown","tool":"read_file","status":"error","started_at":` + startedAt + `}`,
		},
		{
			name:         "legacy_positive_with_start_does_not_acquire_measured_flag",
			fixture:      `{"id":"call-legacy","tool":"read_file","status":"success","started_at":` + startedAt + `,"duration_ms":150}`,
			wantDuration: "150",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Decode the actual ToolCall type so this test also builds on the
			// base revision, which does not yet expose a measured field.
			var call ToolCall
			require.NoError(t, json.Unmarshal([]byte(tc.fixture), &call), "decode ToolCall fixture")

			checkTiming := func(t *testing.T, got ToolCall) {
				t.Helper()
				data, err := json.Marshal(got)
				require.NoError(t, err, "encode ToolCall")
				var fields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(data, &fields), "inspect encoded ToolCall keys")
				assert.Equal(t, startedAt, string(fields["started_at"]), "started_at must survive")
				if tc.wantDuration == "" {
					assert.NotContains(t, fields, "duration_ms", "unknown elapsed duration must be omitted")
				} else {
					assert.Equal(t, tc.wantDuration, string(fields["duration_ms"]), "duration_ms must be present as the exact JSON number")
				}
				if tc.wantMeasured {
					assert.Equal(t, "true", string(fields["duration_measured"]), "measured duration must carry the JSON boolean true")
				} else {
					assert.NotContains(t, fields, "duration_measured", "unmeasured duration must not acquire a measured marker")
				}
			}

			t.Run("json_round_trip", func(t *testing.T) {
				checkTiming(t, call)
			})

			t.Run("transcript_reopen", func(t *testing.T) {
				store := newTestStore(t)
				meta, err := store.NewSession(SessionTypeChat, "web", "timing-agent")
				require.NoError(t, err, "create chat session")
				require.NoError(t, store.AppendTranscript(meta.ID, TranscriptEntry{
					ID:        "timing-entry",
					Type:      EntryTypeToolCall,
					Role:      "assistant",
					AgentID:   "timing-agent",
					Timestamp: time.Date(2026, 3, 27, 10, 1, 0, 0, time.UTC),
					ToolCalls: []ToolCall{call},
				}), "append tool-call transcript entry")
				require.NoError(t, store.Close(), "close original store")

				reopened, err := NewUnifiedStore(store.BaseDir())
				require.NoError(t, err, "reopen transcript store")
				t.Cleanup(func() { assert.NoError(t, reopened.Close()) })
				entries, err := reopened.ReadTranscript(meta.ID)
				require.NoError(t, err, "read saved transcript")
				require.Len(t, entries, 1)
				require.Equal(t, "timing-entry", entries[0].ID)
				require.Len(t, entries[0].ToolCalls, 1)
				require.Equal(t, call.ID, entries[0].ToolCalls[0].ID)
				checkTiming(t, entries[0].ToolCalls[0])
			})
		})
	}
}
