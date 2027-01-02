package agent

// A failed turn carries a can-be-retried flag (#1604). A provider that answers
// with a server error on the final attempt is a passing failure, so the turn is
// flagged can-be-retried on the live error and on the saved entry that a reload
// reads. Every 5xx answer counts, a 501 included. Splitting provider_error out
// of the network code (notification spec, section 14.1) must not drop the flag.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestProviderErrorRetryableLiveAndSaved(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		retryable bool
	}{
		{name: "a final 503 is retryable", status: 503, body: `{"error":{"message":"service unavailable"}}`, retryable: true},
		{name: "a final 501 is retryable, like every 5xx", status: 501, body: `{"error":{"message":"not implemented"}}`, retryable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &issue1478Provider{script: func(context.Context, int) (*providers.LLMResponse, error) {
				return nil, &common.ProviderError{Status: tc.status, Body: tc.body}
			}}
			h, rr := issue1664R5Response(t, provider, true)
			rr.callLLMWithRetries()
			require.Error(t, rr.rq.ri.rf.err, "SETUP: every attempt failed")
			require.Positive(t, issue1664CallCount(provider), "SETUP: the model was called")
			require.Equal(t, agentLoopRunTurnResponseReturn, rr.handleProviderResponse(), "SETUP: the turn ends on the failure")

			var live []ErrorPayload
			h.mu.Lock()
			for _, event := range h.events {
				if event.Kind == EventKindError {
					payload, ok := event.Payload.(ErrorPayload)
					require.True(t, ok, "SETUP: an error event carries an error payload")
					live = append(live, payload)
				}
			}
			h.mu.Unlock()
			require.Len(t, live, 1, "SETUP: one live error for the failed turn")
			wire := WireLLMError(live[0])
			require.Equal(t, string(CodeProviderError), wire.Code, "SETUP: the provider answered with an error status")

			reloaded, err := session.NewUnifiedStore(h.store.BaseDir())
			require.NoError(t, err)
			closeLoopAndStoreAtCleanup(t, nil, reloaded)
			entries, err := reloaded.ReadTranscript(h.sid)
			require.NoError(t, err)
			var saved []session.TranscriptEntry
			for _, entry := range entries {
				if entry.ErrorCode != "" {
					saved = append(saved, entry)
				}
			}
			require.Len(t, saved, 1, "SETUP: the failure is saved once")
			require.Equal(t, string(CodeProviderError), saved[0].ErrorCode, "SETUP: the saved entry has the same code")

			assert.Equal(t, tc.retryable, wire.Retryable, "live error: retryable")
			assert.Equal(t, tc.retryable, saved[0].ErrorRetryable, "saved entry after a reload: retryable")
		})
	}
}
