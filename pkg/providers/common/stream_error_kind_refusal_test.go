package common

import "testing"

// Review round 2 (cr R2-2 / pta R2-1): a numeric 400 or 422 stream error whose
// message is a content-policy refusal is a refusal, not an ordinary request
// rejection; the numeric code says only "the request was refused". An
// ordinary numeric 400 stays a request rejection, and a word that is only a
// field or tool name is not a refusal. Oracle: the Chat Completions stream
// error event ({"error":{"code":400,"message":...}}), written before the
// change.
func TestStreamErrorKind_NumericRefusal(t *testing.T) {
	for _, tc := range []struct {
		code, msg string
		want      StreamErrorKind
	}{
		{"400", "Request blocked by content policy", StreamErrorContentPolicy},
		{"422", "Your prompt was flagged as violating our usage policies.", StreamErrorContentPolicy},
		{"400", "Request blocked for safety reasons.", StreamErrorContentPolicy},
		{"400", "Invalid 'messages[1].content': expected a string.", StreamErrorInvalidRequest},
		{"400", "Invalid schema for function moderation", StreamErrorInvalidRequest},
		{"invalid_request_error", "Unknown parameter: moderation", StreamErrorInvalidRequest},
		{"invalid_request_error", "Invalid value for 'safety_identifier'", StreamErrorInvalidRequest},
		// Review round 3 (sfh R3-1, pta R3-1): policy evidence wins over the
		// status. OpenRouter sends its guardrail block as a numeric 403; a
		// structured refusal code wins over an incidental auth word in its
		// text. A 403 with no policy evidence stays an auth failure.
		{"403", "Request blocked by content filter: [PII]", StreamErrorContentPolicy},
		{"content_policy_violation", "Request contains forbidden content.", StreamErrorContentPolicy},
		{"403", "Forbidden: this API key cannot use this model.", StreamErrorAuth},
		// Review round 3 (cr R3-1, sfh R3-2): an identifier in the message or
		// a code that only mentions a policy word is not a refusal.
		{"400", "Invalid schema for function 'mcp_review_refusal': additionalProperties must be false.", StreamErrorInvalidRequest},
		{"400", "Invalid schema for function 'harmful_content_scan': additionalProperties must be false.", StreamErrorInvalidRequest},
		{"400", "Invalid schema for function content_policy_check", StreamErrorInvalidRequest},
		{"invalid_safety_identifier", "Invalid request: safety_identifier must be a string.", StreamErrorInvalidRequest},
		// Fix round 1 (CR-1, SFH-1, PTA-1): "cannot … without violating …" is
		// a refusal in a stream error too; "without" does not negate it.
		{"invalid_request_error", "The request cannot be completed without violating our content policy.", StreamErrorContentPolicy},
		{"400", "I cannot answer without violating our content policy.", StreamErrorContentPolicy},
		// PTA-N1: a negated first match does not hide a real refusal later in
		// the same message.
		{"400", "Your request was not blocked by our content filter, but was flagged by our moderation system.", StreamErrorContentPolicy},
	} {
		if got := (&StreamProviderError{Code: tc.code, Message: tc.msg}).Kind(); got != tc.want {
			t.Errorf("Kind(%q, %q) = %d, want %d", tc.code, tc.msg, got, tc.want)
		}
	}
}
