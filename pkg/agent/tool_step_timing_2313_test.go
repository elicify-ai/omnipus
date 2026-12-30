package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2313 F6: the execution sample supplied at admission, not the receipt's
// write time, survives both kinds of settlement and a transcript reopen.
func TestToolStepTiming2313_PreservesExecutionStartThroughSettlementAndReopen(t *testing.T) {
	for _, status := range []string{"success", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			f := newUAT6cTranscriptFixture(t)
			ex := f.execution()
			ex.rx.ctx = context.Background()
			ex.rx.rr.rq.ri.cfg = &config.Config{}
			events := NewEventBus()
			t.Cleanup(events.Close)
			ex.rx.rr.rq.ri.rf.rt.al.eventBus = events
			sub := events.Subscribe(0)

			// A precise fixture sample distinct from the archive write time.
			start := time.Date(2026, time.November, 2, 4, 36, 49, 123456789, time.UTC)
			if status == "cancelled" {
				// Cancellation measures from a real execution sample. Its
				// exact duration is observed from the live end, not predicted.
				start = time.Now()
			}
			call := providers.ToolCall{ID: string(uat6cCall), Name: "bash"}
			started, stopped := ex.startCall(call, start)
			require.True(t, started, "the real start boundary must admit the call")
			require.False(t, stopped)
			require.Equal(t, EventKindToolExecStart, uat6cReceive(t, sub.C, "live start").Kind)
			assertToolStepTiming2313Receipt(t, f, "admitted", "running", start, 0)

			var durationMS int64
			if status == "cancelled" {
				require.True(t, f.ts.requestHardAbort(), "the real hard abort must accept cancellation")
				end := uat6cReceive(t, sub.C, "live cancelled end")
				require.Equal(t, EventKindToolExecEnd, end.Kind)
				payload, ok := end.Payload.(ToolExecEndPayload)
				require.True(t, ok, "unexpected cancelled-end payload: %T", end.Payload)
				require.Equal(t, uat6cCall, payload.ToolCallID)
				require.True(t, payload.Cancelled)
				durationMS = payload.Duration.Milliseconds()
			} else {
				// The existing fixture supplies the normal completion's result
				// and 30s execution duration, but deliberately supplies no start.
				ex.tcRecord = uat6cCompletedCall("success")
				durationMS = 30_000
				require.NoError(t, ex.recordAdmittedTranscript(), "settle the real admitted receipt")
			}
			assertToolStepTiming2313Receipt(t, f, "settled", status, start, durationMS)
			f.reopen(t)
			assertToolStepTiming2313Receipt(t, f, "reopened", status, start, durationMS)
			assert.Equal(t, 1, f.rawCallCount(t), "settlement must not append another tool_call source")
		})
	}
}

func assertToolStepTiming2313Receipt(t *testing.T, f *uat6cTranscriptFixture, stage, status string, start time.Time, durationMS int64) {
	t.Helper()
	calls := toolCallsFor(t, f.store, f.sid, uat6cCall)
	require.Len(t, calls, 1, "%s: one transcript receipt for the admitted call", stage)
	assert.Equal(t, status, calls[0].Status, "%s: receipt status", stage)
	assert.Equal(t, durationMS, calls[0].DurationMS, "%s: matching duration_ms", stage)

	// Check the observable JSON contract without requiring a new Go field to
	// compile on the RED base. Missing and null both fail as a missing start.
	encoded, err := json.Marshal(calls[0])
	require.NoError(t, err)
	var receipt struct {
		StartedAt *time.Time `json:"started_at"`
	}
	require.NoError(t, json.Unmarshal(encoded, &receipt), "%s: decode receipt timing", stage)
	if assert.NotNil(t, receipt.StartedAt, "%s: started_at must contain the supplied start %s", stage, start.Format(time.RFC3339Nano)) {
		assert.Equal(t, start.UTC().Format(time.RFC3339Nano), receipt.StartedAt.UTC().Format(time.RFC3339Nano),
			"%s: started_at must preserve the exact execution sample", stage)
	}
}
