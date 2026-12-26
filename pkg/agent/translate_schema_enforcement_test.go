package agent

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// Issue #2333: Anthropic ended the answer with stop reason
// schema_enforcement_failed on every attempt. That does not say which tool or
// output was wrong, so the person reads the general sentence: never "check your
// internet connection", never a tool named as the cause. What is known stays in
// the Verbose chat detail.
func TestTranslateTurnError_SchemaEnforcementFailedNamesNoCause(t *testing.T) {
	cause := &common.StreamProviderError{Code: "schema_enforcement_failed", Message: "none of its tool calls ran and it is not added to the agent's conversation history"}
	for name, err := range map[string]error{
		"one model": fmt.Errorf("LLM call failed: %w", cause),
		"fallback chain exhausted": fmt.Errorf("LLM call failed: %w", &providers.FallbackExhaustedError{
			Attempts: []providers.FallbackAttempt{{Provider: "anthropic", Model: "claude-opus-5-6", Error: cause}},
		}),
	} {
		t.Run(name, func(t *testing.T) {
			got := TranslateTurnError(err)
			assert.Equal(t, "provider_error", string(got.Code))
			require.NotEmpty(t, got.Message)
			assert.Equal(t, generated.LLMErrorUserMessages["provider_error"], got.Message)
			assert.Contains(t, got.Detail, "schema_enforcement_failed")
			assert.Contains(t, got.Detail, "none of its tool calls ran and it is not added to the agent's conversation history")

			// The saved record keeps got.Retryable; the live frame derives it
			// from the code. Both must say the same.
			live := WireLLMError(ErrorPayload{Code: string(got.Code), Message: got.Message, Detail: got.Detail})
			assert.Equal(t, live.Retryable, got.Retryable)
			require.NotNil(t, live.Detail)
			assert.Contains(t, *live.Detail, "schema_enforcement_failed")
		})
	}
}
