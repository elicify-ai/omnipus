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
	} {
		if got := (&StreamProviderError{Code: tc.code, Message: tc.msg}).Kind(); got != tc.want {
			t.Errorf("Kind(%q, %q) = %d, want %d", tc.code, tc.msg, got, tc.want)
		}
	}
}
