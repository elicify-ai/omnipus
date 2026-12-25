package agent

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// Issue #2333: Anthropic ended the answer with stop reason
// schema_enforcement_failed on every attempt. The person reads what went wrong
// and what to do, never "check your internet connection" or "we can't tell
// why"; the provider's own code stays in the Verbose chat detail.
func TestTranslateTurnError_SchemaEnforcementFailedIsUnderstandable(t *testing.T) {
	cause := &common.StreamProviderError{Code: "schema_enforcement_failed", Message: "the reply was discarded; none of its tool calls ran (tools: answer_request)"}
	for name, err := range map[string]error{
		"one model": fmt.Errorf("LLM call failed: %w", cause),
		"fallback chain exhausted": fmt.Errorf("LLM call failed: %w", &providers.FallbackExhaustedError{
			Attempts: []providers.FallbackAttempt{{Provider: "anthropic", Model: "claude-opus-5-6", Error: cause}},
		}),
	} {
		t.Run(name, func(t *testing.T) {
			got := TranslateTurnError(err)
			assert.Equal(t, CodeToolArgs, got.Code)
			assert.Equal(t, "The model filled in a tool’s arguments incorrectly. Retry — Verbose chat shows which tool and what went wrong.", got.Message)
			assert.Contains(t, got.Detail, "schema_enforcement_failed")
			assert.Contains(t, got.Detail, "none of its tool calls ran (tools: answer_request)")
		})
	}
}
