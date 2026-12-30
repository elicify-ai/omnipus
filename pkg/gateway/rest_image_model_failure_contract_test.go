//go:build !windows

package gateway

import (
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// T-34: test the enum and required kind through the real wire union.
// This table is the contract oracle; the provider enum inventory is separate.
func TestLaneB22310ImageModelFailureFrameRequiresOneOfSevenKinds(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		missing    bool
		valid      bool
	}{
		{"not_set_up", "not_set_up", false, true},
		{"sign_in_again", "sign_in_again", false, true},
		{"no_credit", "no_credit", false, true},
		{"plan_used_up", "plan_used_up", false, true},
		{"refused", "refused", false, true},
		{"connection_dropped", "connection_dropped", false, true},
		{"other", "other", false, true},
		{"eighth_kind", "eighth_kind", false, false},
		{"missing_kind", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := generated.ImageFailed{Error: "image_failed", Kind: tc.kind, Reason: "No picture was made.",
				Message: "Do not retry without asking.", Tool: "create_image"}
			raw, err := json.Marshal(payload)
			require.NoError(t, err)
			var obj map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &obj))
			if tc.missing {
				delete(obj, "kind")
			}
			frame := buildToolCallResultFrame(t, obj)
			validation := validateFixtureAgainstAsyncAPISchema(t, "ToolCallResultFrame", frame)
			if tc.valid {
				require.NoError(t, validation)
			} else {
				require.Error(t, validation, "an invalid image_failed payload must not fall through to a generic result shape")
			}
		})
	}
}
