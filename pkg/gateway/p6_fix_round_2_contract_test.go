package gateway

// Oracles: FIX-ROUND-2.md C1/C2/R1; DECISION-arch-r2-contract.md.
// The carrier is serialized, not accessed via a field missing before generation:
// absent implementation is a timestamp assertion, never a compiler-only RED.
import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// This oracle is never sent on the wire. Embedding keeps the previous exact
// Position/EntryId/TurnId expectations; writtenAt is from the input record.
// JSON equality also checks the new timestamp before generated Go fields exist.
type p6OriginExpectation struct { // not-wire-format: test-only expected origin + independent source time
	generated.HistoryEntryOrigin
	writtenAt time.Time
}

func p6AssertOrigin(t *testing.T, want p6OriginExpectation, actual *generated.HistoryEntryOrigin) {
	t.Helper()
	require.NotNil(t, actual, "origin belongs to an actual persisted source")
	raw, err := json.Marshal(want.HistoryEntryOrigin)
	require.NoError(t, err)
	var expected map[string]any
	require.NoError(t, json.Unmarshal(raw, &expected))
	if !want.writtenAt.IsZero() {
		expected["timestamp"] = want.writtenAt.Format(time.RFC3339Nano)
	}
	wantJSON, err := json.Marshal(expected)
	require.NoError(t, err)
	gotJSON, err := json.Marshal(actual)
	require.NoError(t, err)
	require.JSONEq(t, string(wantJSON), string(gotJSON), "C2: complete origin, including its own record timestamp; never a neighbour or the clock")
}

func TestP6R2_HistoryOriginUsesOwnRecordTimeAndOmitsZero(t *testing.T) {
	times := []time.Time{
		time.Date(2026, 12, 5, 8, 12, 34, 123000000, time.FixedZone("source", -5*3600)),
		time.Date(2026, 11, 30, 1, 2, 3, 456000000, time.UTC),
		{},
	}
	for i, at := range times {
		// Interleave distinct source records so a neighbouring-record cache or
		// the clock cannot accidentally satisfy both non-zero assertions.
		entry := session.ChatHistoryEntry{Position: "hp1_YvQFCTMrQsctCFsEqZbhszZnSmFhtNsVbeVqGuqj3yg", Entry: session.TranscriptEntry{ID: "p6-r2-source-id", TurnID: "p6-r2-recorded-turn", Timestamp: at}}
		raw, err := json.Marshal(historyFactOrigin(&entry))
		require.NoError(t, err)
		var origin map[string]any
		require.NoError(t, json.Unmarshal(raw, &origin))
		require.Equal(t, "hp1_YvQFCTMrQsctCFsEqZbhszZnSmFhtNsVbeVqGuqj3yg", origin["position"], "instrument: real origin builder and serialization ran")
		require.Equal(t, "p6-r2-source-id", origin["entry_id"])
		require.Equal(t, "p6-r2-recorded-turn", origin["turn_id"])
		if at.IsZero() {
			assert.NotContains(t, origin, "timestamp", "C2: a zero source time is omitted, not filled from the last record or the clock")
			continue
		}
		value, ok := origin["timestamp"].(string)
		if !assert.True(t, ok, "C2: source %d needs its own non-zero timestamp on the origin (regeneration + writer required)", i) {
			continue
		}
		parsed, parseErr := time.Parse(time.RFC3339Nano, value)
		if assert.NoError(t, parseErr, "C2: generated timestamp must serialize as date-time") {
			assert.True(t, parsed.Equal(at), "C2: source %d expected its own instant %s, got %s", i, at.Format(time.RFC3339Nano), value)
		}
		assert.NoError(t, validateFixtureAgainstAsyncAPISchema(t, "HistoryEntryOrigin", raw), "C1/C2: emitted origin also fits the real inline contract")
	}
}

func TestP6R2_ActualHubErrorFramesSatisfyReplayErrorSchema(t *testing.T) {
	for _, tc := range []struct{ name, extra string }{
		{"short", ""},
		// One character beyond the old maximum, before the completion heading.
		{"long", strings.Repeat("x", 4097)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newP6CompletionFixture(t, "webchat", 7, tc.extra)
			f.complete()
			saved := p6SavedCompletion(t, f)
			require.Equal(t, "error", saved.Status)
			var notices [][]byte
			for {
				select {
				case raw := <-f.frames:
					var frame map[string]any
					require.NoError(t, json.Unmarshal(raw, &frame))
					if frame["type"] == "replay_error" && frame["entry_id"] == saved.ID {
						require.Equal(t, saved.Content, frame["message"], "R1: no truncation before the actual hub")
						require.GreaterOrEqual(t, frame["seq"], float64(1), "instrument: this is the numbered hub payload, not a pre-hub event")
						notices = append(notices, raw)
					}
				default:
					goto drained
				}
			}
		drained:
			require.Len(t, notices, 1, "R1: one actual hub completion notice")
			if tc.extra != "" {
				require.Greater(t, len(saved.Content), 4096, "instrument: actual failed-child output exceeds the old schema maximum")
				require.Contains(t, saved.Content, p6CompletionMarker+tc.extra, "R1: the full real child output survives")
			}
			// Saved as a raw-byte test input for the browser parser regression;
			// this log contains only this test's own synthetic command output.
			t.Logf("P6_R2_HUB_RAW_%s=%s", tc.name, notices[0])
			assert.NoError(t, validateFixtureAgainstAsyncAPISchema(t, "ReplayErrorFrame", notices[0]), "C1/R1: real numbered error frame, including long output, must satisfy the AsyncAPI schema")
		})
	}
}
