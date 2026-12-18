package generated

import (
	"fmt"
	"os"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Oracle: DECISION-fc.md D1 and D4 T1. These are literal contract fixtures,
// not values obtained from the bash implementation. The start is optional
// for saved legacy results, but, when present, is a positive integer.
func TestContract_BashSessionResult(t *testing.T) {
	_ = initSchemas(t)
	raw, err := os.ReadFile(asyncapiFilePath)
	require.NoError(t, err, "read the real AsyncAPI contract")
	var contract map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &contract))
	components, ok := contract["components"].(map[string]any)
	require.True(t, ok, "instrument: AsyncAPI has components")
	schemas, ok := components["schemas"].(map[string]any)
	require.True(t, ok, "instrument: AsyncAPI has component schemas")
	require.Contains(t, schemas, "FileExistsRefusal", "instrument: this search can see an existing tool-result schema")
	if _, exists := schemas["BashSessionResult"]; !exists {
		t.Fatal("BLOCKED: BashSessionResult schema not implemented — required by DECISION-fc.md D1/D4 T1")
	}

	const schema = "BashSessionResult"
	pass := []struct {
		name    string
		fixture map[string]any
	}{
		{"dispatch_with_start", map[string]any{"sessionId": "session-dispatch", "status": "running", "startedAt": 1_800_000_000}},
		{"legacy_without_start", map[string]any{"sessionId": "session-legacy", "status": "running"}},
		{"done_with_exit_and_output", map[string]any{"sessionId": "session-done", "status": "done", "exitCode": 2, "output": "failed\n"}},
		// D1: minimum 1, then minimum+1. No maximum is specified.
		{"start_at_minimum", map[string]any{"sessionId": "s", "status": "r", "startedAt": 1}},
		{"start_above_minimum", map[string]any{"sessionId": "ss", "status": "rr", "startedAt": 2}},
		// D1 deliberately keeps status open, rather than an enum.
		{"unrecognised_nonempty_status", map[string]any{"sessionId": "session-future", "status": "future-status"}},
	}
	for _, tc := range pass {
		t.Run(tc.name, func(t *testing.T) {
			mustPassAsyncAPI(t, schema, tc.fixture)
		})
	}

	reject := []struct {
		name    string
		fixture map[string]any
		keyword string
	}{
		{"missing_session_id", map[string]any{"status": "running"}, "/required"},
		{"empty_session_id", map[string]any{"sessionId": "", "status": "running"}, "/properties/sessionId/minLength"},
		{"missing_status", map[string]any{"sessionId": "s"}, "/required"},
		{"empty_status", map[string]any{"sessionId": "s", "status": ""}, "/properties/status/minLength"},
		{"zero_start", map[string]any{"sessionId": "s", "status": "running", "startedAt": 0}, "/properties/startedAt/minimum"},
		{"negative_start", map[string]any{"sessionId": "s", "status": "running", "startedAt": -1}, "/properties/startedAt/minimum"},
		{"fractional_start", map[string]any{"sessionId": "s", "status": "running", "startedAt": 1.5}, "/properties/startedAt/type"},
		{"string_start", map[string]any{"sessionId": "s", "status": "running", "startedAt": "1800000000"}, "/properties/startedAt/type"},
		{"null_start", map[string]any{"sessionId": "s", "status": "running", "startedAt": nil}, "/properties/startedAt/type"},
		// Fix round 1, CHECK C6: integer is not number or numeric string.
		{"fractional_exit_code", map[string]any{"sessionId": "s", "status": "done", "exitCode": 1.5}, "/properties/exitCode/type"},
		{"string_exit_code", map[string]any{"sessionId": "s", "status": "done", "exitCode": "1"}, "/properties/exitCode/type"},
		{"reserved_error_key", map[string]any{"sessionId": "s", "status": "running", "error": "failure"}, "/additionalProperties"},
		{"unknown_key", map[string]any{"sessionId": "s", "status": "running", "unknown": true}, "/additionalProperties"},
		{"unused_sessions_key", map[string]any{"sessionId": "s", "status": "running", "sessions": []any{}}, "/additionalProperties"},
	}
	for _, tc := range reject {
		t.Run(tc.name, func(t *testing.T) {
			mustFailAsyncAPI(t, schema, tc.fixture, "D1 requires rejection at "+tc.keyword)
			// Check the specific constraint too: a fixture rejected for some
			// unrelated reason must not count as evidence for this boundary.
			err := validateAgainstAsyncAPISchema(t, schema, tc.fixture)
			var validationError *jsonschema.ValidationError
			require.ErrorAs(t, err, &validationError, "must be a schema-validation error, not a loader failure")
			require.Contains(t, fmt.Sprintf("%#v", validationError), tc.keyword, "D1's specified constraint must reject the fixture")
		})
	}
}
