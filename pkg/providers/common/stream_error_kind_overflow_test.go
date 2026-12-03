package common

import "testing"

// Review round 3 (sfh R3-3): a context overflow reported inside a 200 stream
// is a context overflow, not an ordinary request rejection, so the turn
// shortens the conversation instead of asking the fallback. Rate-limit token
// wording and an ordinary 400 are controls. Oracle: the OpenAI
// context_length_exceeded code and its "maximum context length" message,
// written before the change.
func TestStreamErrorKind_ContextOverflow(t *testing.T) {
	for _, tc := range []struct {
		code, msg string
		want      StreamErrorKind
	}{
		{"400", "maximum context length exceeded", StreamErrorContextOverflow},
		{"context_length_exceeded", "This model's maximum context length is 8192 tokens.", StreamErrorContextOverflow},
		{"429", "Too many tokens per minute.", StreamErrorRateLimit},
		{"rate_limit_exceeded", "Too many tokens per minute.", StreamErrorRateLimit},
		{"400", "Invalid 'messages[1].content': expected a string.", StreamErrorInvalidRequest},
	} {
		if got := (&StreamProviderError{Code: tc.code, Message: tc.msg}).Kind(); got != tc.want {
			t.Errorf("Kind(%q, %q) = %d, want %d", tc.code, tc.msg, got, tc.want)
		}
	}
}
