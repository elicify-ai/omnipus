package gateway

// Oracles: FIX-ROUND-2.md C1/C2/R1; DECISION-arch-r2-contract.md.
// The carrier is serialized, not accessed via a field missing before generation:
// absent implementation is a timestamp assertion, never a compiler-only RED.
import (
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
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
