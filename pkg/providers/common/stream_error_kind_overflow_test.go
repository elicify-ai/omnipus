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

// P7 follow-up (reported by the round-7 developer without a test): a status
// exception keeps its meaning even when the typed overflow rides beside it —
// HTTP 429 with OpenRouter's error.error_type context_length_exceeded stays a
// rate limit. The status exceptions are checked before the typed error_type
// (the round-4 order in stream_error_kind.go::Kind; content_policy.go rule 3).
// Oracle: providers-and-models.md — the status exceptions "keep their own
// meaning", and the overflow-via-error_type rule covers a streamed error with
// no status exception. The docs and the code agree on this order; written
// before the change (coverage of existing behaviour, mutation-proven).
func TestStreamErrorKind_StatusExceptionBeforeTypedOverflow(t *testing.T) {
	for _, tc := range []struct {
		code, msg, errorType string
		want                 StreamErrorKind
	}{
		{"429", "Number of request tokens has exceeded your per-minute rate limit.", "context_length_exceeded", StreamErrorRateLimit},
		{"rate_limit_error", "This request has hit the rate limit.", "context_length_exceeded", StreamErrorRateLimit},
		{"402", "Credit balance too low.", "context_length_exceeded", StreamErrorBilling},
		{"503", "The server is overloaded.", "context_length_exceeded", StreamErrorTransient},
		// Control: without a status exception the typed overflow decides.
		{"invalid_request_error", "The request body is too large.", "context_length_exceeded", StreamErrorContextOverflow},
	} {
		if got := (&StreamProviderError{Code: tc.code, Message: tc.msg, ErrorType: tc.errorType}).Kind(); got != tc.want {
			t.Errorf("Kind(%q, %q, error_type %q) = %d, want %d", tc.code, tc.msg, tc.errorType, got, tc.want)
		}
	}
}
