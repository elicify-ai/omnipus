// l2s1_llmerror_shapes_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1; main spec
// §7.4 LLMError row and §11.4 item 4 trust rule; G4; FR-051, FR-056).
//
// The wire LLMError shape step 1 changes (read off §7.4, not the code):
// new optional provider_says (the provider's own message, extracted §13.3,
// masked §15.1, persisted and replayed); new optional failure_class
// (network | api, absent for non-provider codes and unknown); facts gains
// optional http_status and host; and the trust flag provider_message (bool)
// is REPLACED by message_assembled (bool) — greenfield, no alias.
//
// RED on this base (G4): the wire still carries the boolean
// provider_message and none of the new fields. The builder's output is read
// as raw JSON (a map), so the file compiles whatever the generated type
// carries.
package agent

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestL2S1LLMErrorWireShapes(t *testing.T) {
	t.Run("provider_error_payload_carries_new_fields", func(t *testing.T) {
		wire := WireLLMError(ErrorPayload{
			Code:    "provider_error",
			Stage:   "turn",
			Message: "OpenRouter answered with an error.",
			ProviderError: &ProviderError{
				Status: 502,
				Body:   `{"error":{"message":"upstream overloaded"}}`,
			},
		})
		raw, err := json.Marshal(wire)
		require.NoError(t, err)
		var frame map[string]any
		require.NoError(t, json.Unmarshal(raw, &frame))

		assert.Contains(t, frame, "provider_says",
			"§7.4: the provider's own message is carried, extracted and masked, persisted and replayed")
		assert.Contains(t, frame, "failure_class",
			"§7.4: failure_class (network | api) rides a provider failure")
		assert.Contains(t, frame, "message_assembled",
			"§7.4/§11.4 item 4: the trust flag is message_assembled — set only by the assembly function")
		assert.NotContains(t, frame, "provider_message",
			"§7.4/G4: provider_message is REPLACED, no alias — the old flag must not ride the wire")
		if fc, ok := frame["failure_class"].(string); ok {
			assert.Equal(t, "api", fc, "§7.4: an HTTP status >= 400 failure is api class")
		}
		facts, _ := frame["facts"].(map[string]any)
		require.NotNil(t, facts, "§7.4: facts carry the safe technical fields")
		assert.Contains(t, facts, "http_status", "§7.4: facts gains http_status (technical details render it at Verbose/Debug only)")
	})

	t.Run("non_provider_code_has_no_failure_class", func(t *testing.T) {
		wire := WireLLMError(ErrorPayload{
			Code:    "turn_timed_out",
			Stage:   "turn",
			Message: "The reply took longer than its time limit.",
		})
		raw, err := json.Marshal(wire)
		require.NoError(t, err)
		var frame map[string]any
		require.NoError(t, json.Unmarshal(raw, &frame))

		assert.NotContains(t, frame, "failure_class",
			"§7.4: failure_class is absent for non-provider codes")
		assert.Contains(t, frame, "message_assembled",
			"§7.4/§11.4 item 4: the assembly's trust flag rides any assembled catalogue variant, provider-related or not")
	})
}
