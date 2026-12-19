package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

func TestClassifyError_Nil(t *testing.T) {
	result := ClassifyError(nil, "openai", "gpt-4")
	if result != nil {
		t.Errorf("expected nil for nil error, got %+v", result)
	}
}

func TestClassifyError_ContextCanceled(t *testing.T) {
	result := ClassifyError(context.Canceled, "openai", "gpt-4")
	if result != nil {
		t.Errorf("expected nil for context.Canceled (user abort), got %+v", result)
	}
}

func TestClassifyError_ContextDeadlineExceeded(t *testing.T) {
	result := ClassifyError(context.DeadlineExceeded, "openai", "gpt-4")
	if result == nil {
		t.Fatal("expected non-nil for deadline exceeded")
	}
	if result.Reason != FailoverTimeout {
		t.Errorf("reason = %q, want timeout", result.Reason)
	}
}

func TestClassifyError_StatusCodes(t *testing.T) {
	tests := []struct {
		status int
		reason FailoverReason
	}{
		{401, FailoverAuth},
		{403, FailoverAuth},
		{402, FailoverBilling},
		{408, FailoverTimeout},
		{429, FailoverRateLimit},
		{400, FailoverFormat},
		{500, FailoverTimeout},
		{502, FailoverTimeout},
		{503, FailoverTimeout},
		{521, FailoverTimeout},
		{522, FailoverTimeout},
		{523, FailoverTimeout},
		{524, FailoverTimeout},
		{529, FailoverTimeout},
	}

	for _, tt := range tests {
		err := fmt.Errorf("API error: status: %d something went wrong", tt.status)
		result := ClassifyError(err, "test", "model")
		if result == nil {
			t.Errorf("status %d: expected non-nil", tt.status)
			continue
		}
		if result.Reason != tt.reason {
			t.Errorf("status %d: reason = %q, want %q", tt.status, result.Reason, tt.reason)
		}
	}
}

func TestClassifyError_RateLimitPatterns(t *testing.T) {
	patterns := []string{
		"rate limit exceeded",
		"rate_limit reached",
		"too many requests",
		"exceeded your current quota",
		"resource has been exhausted",
		"resource_exhausted",
		"quota exceeded",
		"usage limit reached",
	}

	for _, msg := range patterns {
		err := errors.New(msg)
		result := ClassifyError(err, "openai", "gpt-4")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil", msg)
			continue
		}
		if result.Reason != FailoverRateLimit {
			t.Errorf("pattern %q: reason = %q, want rate_limit", msg, result.Reason)
		}
	}
}

func TestClassifyError_OverloadedPatterns(t *testing.T) {
	patterns := []string{
		"overloaded_error",
		`{"type": "overloaded_error"}`,
		"server is overloaded",
	}

	for _, msg := range patterns {
		err := errors.New(msg)
		result := ClassifyError(err, "anthropic", "claude")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil", msg)
			continue
		}
		// Overloaded is treated as rate_limit
		if result.Reason != FailoverRateLimit {
			t.Errorf("pattern %q: reason = %q, want rate_limit", msg, result.Reason)
		}
	}
}

func TestClassifyError_BillingPatterns(t *testing.T) {
	// C-5 vocabulary (spec §7.3, MAJ-106): exactly these unambiguous
	// account-state phrases. "plans & billing" was deliberately dropped from
	// billingPatterns — it is a substring of OpenAI's rate-limit quota prose
	// ("check your plan and billing details" is a RATE LIMIT), not a billing
	// marker (dataset D2's B-2 negative row).
	patterns := []string{
		"payment required",
		"insufficient credits",
		"credit balance too low",
		"insufficient balance",
	}

	for _, msg := range patterns {
		err := errors.New(msg)
		result := ClassifyError(err, "openai", "gpt-4")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil", msg)
			continue
		}
		if result.Reason != FailoverBilling {
			t.Errorf("pattern %q: reason = %q, want billing", msg, result.Reason)
		}
	}

	// The dropped phrase alone carries no billing marker and no rate-limit
	// marker: ClassifyError must not read it as billing (B-2 negative).
	err := errors.New("plans & billing page")
	if result := ClassifyError(err, "openai", "gpt-4"); result != nil {
		t.Errorf("dropped phrase %q must not classify as billing, got %+v", "plans & billing page", result)
	}
}

func TestClassifyError_TimeoutPatterns(t *testing.T) {
	patterns := []string{
		"request timeout",
		"connection timed out",
		"deadline exceeded",
		"context deadline exceeded",
	}

	for _, msg := range patterns {
		err := errors.New(msg)
		result := ClassifyError(err, "openai", "gpt-4")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil", msg)
			continue
		}
		if result.Reason != FailoverTimeout {
			t.Errorf("pattern %q: reason = %q, want timeout", msg, result.Reason)
		}
	}
}

func TestClassifyError_AuthPatterns(t *testing.T) {
	patterns := []string{
		"invalid api key",
		"invalid_api_key",
		"incorrect api key",
		"invalid token",
		"authentication failed",
		"re-authenticate",
		"oauth token refresh failed",
		"unauthorized access",
		"forbidden",
		"access denied",
		"expired",
		"token has expired",
		"no credentials found",
		"no api key found",
	}

	for _, msg := range patterns {
		err := errors.New(msg)
		result := ClassifyError(err, "openai", "gpt-4")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil", msg)
			continue
		}
		if result.Reason != FailoverAuth {
			t.Errorf("pattern %q: reason = %q, want auth", msg, result.Reason)
		}
	}
}

func TestClassifyError_FormatPatterns(t *testing.T) {
	patterns := []string{
		"string should match pattern",
		"tool_use.id is required",
		"invalid tool_use_id",
		"messages.1.content.1.tool_use.id must be valid",
		"invalid request format",
	}

	for _, msg := range patterns {
		err := errors.New(msg)
		result := ClassifyError(err, "anthropic", "claude")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil", msg)
			continue
		}
		if result.Reason != FailoverFormat {
			t.Errorf("pattern %q: reason = %q, want format", msg, result.Reason)
		}
	}
}

func TestClassifyError_ImageDimensionError(t *testing.T) {
	err := errors.New("image dimensions exceed max allowed 2048x2048")
	result := ClassifyError(err, "openai", "gpt-4o")
	if result == nil {
		t.Fatal("expected non-nil for image dimension error")
	}
	if result.Reason != FailoverFormat {
		t.Errorf("reason = %q, want format", result.Reason)
	}
	// Spec change (founder ruling 2026-12-04): OLD — an image dimension
	// rejection was terminal. NEW — like any provider rejection it moves to
	// the configured fallback, whose own image resize and limits may accept
	// it; with no fallback the chain still ends on this rejection.
	if !result.IsRetriable() {
		t.Error("image dimension rejection should move to the configured fallback")
	}
}

func TestClassifyError_ContextOverflowPatterns(t *testing.T) {
	patterns := []string{
		"context_length_exceeded",
		"context_window_exceeded",
		"maximum context length",
		"token limit",
		"too many tokens",
		"prompt is too long",
		"request too large",
	}

	for _, msg := range patterns {
		err := errors.New(msg)
		result := ClassifyError(err, "openai", "gpt-4")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil", msg)
			continue
		}
		if result.Reason != FailoverContextOverflow {
			t.Errorf("pattern %q: reason = %q, want context_overflow", msg, result.Reason)
		}
	}
}

func TestClassifyError_ImageSizeError(t *testing.T) {
	err := errors.New("image exceeds 20 mb limit")
	result := ClassifyError(err, "openai", "gpt-4o")
	if result == nil {
		t.Fatal("expected non-nil for image size error")
	}
	if result.Reason != FailoverFormat {
		t.Errorf("reason = %q, want format", result.Reason)
	}
}

func TestClassifyError_ConnectionDropPatterns(t *testing.T) {
	// Each of these is a transient mid-stream transport failure and must be
	// retriable via FailoverTimeout (the only reason the agent loop retries
	// inline — pkg/agent/loop.go:4494).
	patterns := []string{
		"streaming read error: http2: response body closed",
		"unexpected EOF",
		"read tcp 10.0.0.1:443: read: connection reset by peer",
		"write tcp: broken pipe",
		"stream error: stream ID 7; INTERNAL_ERROR",
		"connection closed before response was received",
		"use of closed network connection",
		"http: server closed idle connection",
		"read: connection timed out",
	}

	for _, msg := range patterns {
		err := errors.New(msg)
		result := ClassifyError(err, "openai", "gpt-4")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil (transient drop must classify)", msg)
			continue
		}
		if result.Reason != FailoverTimeout {
			t.Errorf("pattern %q: reason = %q, want timeout", msg, result.Reason)
		}
		if !result.IsRetriable() {
			t.Errorf("pattern %q: expected retriable", msg)
		}
	}
}

func TestClassifyError_ConnectionDropTriggersInlineRetry(t *testing.T) {
	// Regression guard: the original CI failure was a mid-stream
	// "http2: response body closed" classified as nil, which the loop treats as
	// non-retriable and breaks on with zero retries. The loop only retries inline
	// when Reason == FailoverTimeout (loop.go:4494), so assert exactly that.
	err := errors.New("streaming read error: http2: response body closed")
	result := ClassifyError(err, "openrouter", "z-ai/glm-5-turbo")
	if result == nil {
		t.Fatal("http2 body-closed drop must not classify as nil")
	}
	if result.Reason != FailoverTimeout {
		t.Errorf("reason = %q, want timeout (only reason the loop retries inline)", result.Reason)
	}
}

// TestClassifyError_Status404Routing covers both 404 forms after the D12
// decision (provider-messages spec): the bare "404 No endpoints found" form —
// no error-context word before the number — still extracts no status and
// matches no message pattern → nil, the loop breaks without retry (its
// "genuinely-fatal routing error" premise is intact). The explicit
// "status: 404" form now routes FailoverUnknown (retriable) so the chain
// falls back to the configured Fallback model on a retired-model 404
// instead of aborting ("every 404 now falls back ... intended", spec D12).
func TestClassifyError_Status404Routing(t *testing.T) {
	// Bare form: still fatal (nil) — no status extraction, no pattern match.
	err := errors.New("404 No endpoints found for z-ai/glm-5-turbo")
	result := ClassifyError(err, "openrouter", "z-ai/glm-5-turbo")
	if result != nil {
		t.Errorf("bare 404 form must stay fatal (nil), got %+v", result)
	}

	// Explicit "status: 404" form: retriable FailoverUnknown (D12) so the
	// chain falls back instead of aborting.
	err2 := errors.New("status: 404 model not found")
	result2 := ClassifyError(err2, "openrouter", "z-ai/glm-5-turbo")
	if result2 == nil {
		t.Fatalf("status:404 must classify FailoverUnknown (D12), got nil")
	}
	if result2.Reason != FailoverUnknown {
		t.Errorf("status:404 reason = %q, want unknown (retriable, D12)", result2.Reason)
	}
}

// TestClassifyError_GoAwayPatternsClassifiedAsTimeout verifies that HTTP/2
// GOAWAY error strings are classified as FailoverTimeout (retriable). These
// were previously unmatched by connectionDropPatterns, causing ClassifyError to
// return nil → the agent loop treated them as terminal → 0-token turns.
func TestClassifyError_GoAwayPatternsClassifiedAsTimeout(t *testing.T) {
	goawayPatterns := []string{
		// net/http GoAwayError.Error() non-graceful form.
		`http2: server sent GOAWAY and closed the connection; LastStreamID=5, ErrCode=INTERNAL_ERROR, debug=""`,
		// net/http GoAwayError.Error() graceful-shutdown form (load-balancer recycle).
		"http2: Transport received Server's graceful shutdown GOAWAY",
		// Wrapped in the openai_compat "streaming read error:" prefix.
		`streaming read error: http2: server sent GOAWAY and closed the connection; LastStreamID=0, ErrCode=INTERNAL_ERROR, debug=""`,
	}
	for _, msg := range goawayPatterns {
		err := errors.New(msg)
		result := ClassifyError(err, "openrouter", "z-ai/glm-5-turbo")
		if result == nil {
			t.Errorf("GOAWAY pattern %q: expected non-nil (must classify as FailoverTimeout)", msg)
			continue
		}
		if result.Reason != FailoverTimeout {
			t.Errorf("GOAWAY pattern %q: reason = %q, want %q", msg, result.Reason, FailoverTimeout)
		}
		if !result.IsRetriable() {
			t.Errorf("GOAWAY pattern %q: expected retriable", msg)
		}
	}
}

func TestClassifyError_CleanEOFNotMisclassified(t *testing.T) {
	// A clean io.EOF marks normal stream completion. It must NOT be classified
	// as an error (the bare "EOF" substring is deliberately not in the
	// connection-drop set; only "unexpected EOF" matches).
	if result := ClassifyError(io.EOF, "openai", "gpt-4"); result != nil {
		t.Errorf("clean io.EOF must not classify as an error, got %+v", result)
	}
	if result := ClassifyError(errors.New("EOF"), "openai", "gpt-4"); result != nil {
		t.Errorf("bare \"EOF\" must not classify as an error, got %+v", result)
	}
}

func TestClassifyError_FatalErrorsUnaffectedByDropPatterns(t *testing.T) {
	// Confirm genuinely-fatal classifications are unchanged after adding the
	// connection-drop set.
	tests := []struct {
		msg    string
		reason FailoverReason
	}{
		{"invalid api key", FailoverAuth},
		{"status: 401 unauthorized", FailoverAuth},
		{"status: 403 forbidden", FailoverAuth},
		{"context_length_exceeded", FailoverContextOverflow},
		{"maximum context length", FailoverContextOverflow},
		{"string should match pattern", FailoverFormat},
	}
	for _, tt := range tests {
		result := ClassifyError(errors.New(tt.msg), "openai", "gpt-4")
		if result == nil {
			t.Errorf("pattern %q: expected non-nil", tt.msg)
			continue
		}
		if result.Reason != tt.reason {
			t.Errorf("pattern %q: reason = %q, want %q", tt.msg, result.Reason, tt.reason)
		}
	}
}

func TestClassifyError_UnknownError(t *testing.T) {
	err := errors.New("some completely random error")
	result := ClassifyError(err, "openai", "gpt-4")
	if result != nil {
		t.Errorf("expected nil for unknown error, got %+v", result)
	}
}

func TestClassifyError_ProviderModelPropagation(t *testing.T) {
	err := errors.New("rate limit exceeded")
	result := ClassifyError(err, "my-provider", "my-model")
	if result == nil {
		t.Fatal("expected non-nil")
	}
	if result.Provider != "my-provider" {
		t.Errorf("provider = %q, want my-provider", result.Provider)
	}
	if result.Model != "my-model" {
		t.Errorf("model = %q, want my-model", result.Model)
	}
}

func TestFailoverError_IsRetriable(t *testing.T) {
	tests := []struct {
		reason    FailoverReason
		retriable bool
	}{
		{FailoverAuth, true},
		{FailoverRateLimit, true},
		{FailoverBilling, true},
		{FailoverTimeout, true},
		{FailoverOverloaded, true},
		// Spec change (founder ruling 2026-12-04): OLD — format was terminal
		// (rule 4). NEW — a provider rejection moves to the configured
		// fallback; only a content-policy refusal stays terminal
		// (fallback_format_ruling_test.go).
		{FailoverFormat, true},
		{FailoverContextOverflow, false},
		// Spec change (founder Q70, 2026-10-24): OLD — bad_model was terminal
		// and absent from this table. NEW — bad_model falls back to the
		// backup model like a rate limit (rule 1); overflow stays terminal.
		{FailoverBadModel, true},
		{FailoverUnknown, true},
	}

	for _, tt := range tests {
		fe := &FailoverError{Reason: tt.reason}
		if fe.IsRetriable() != tt.retriable {
			t.Errorf("IsRetriable(%q) = %v, want %v", tt.reason, fe.IsRetriable(), tt.retriable)
		}
	}
}

func TestFailoverError_ErrorString(t *testing.T) {
	fe := &FailoverError{
		Reason:   FailoverRateLimit,
		Provider: "openai",
		Model:    "gpt-4",
		Status:   429,
		Wrapped:  errors.New("too many requests"),
	}
	s := fe.Error()
	if s == "" {
		t.Error("expected non-empty error string")
	}
}

func TestFailoverError_Unwrap(t *testing.T) {
	inner := errors.New("inner error")
	fe := &FailoverError{Reason: FailoverTimeout, Wrapped: inner}
	if fe.Unwrap() != inner {
		t.Error("Unwrap should return wrapped error")
	}
}

func TestExtractHTTPStatus(t *testing.T) {
	tests := []struct {
		msg  string
		want int
	}{
		{"status: 429 rate limited", 429},
		{"status 401 unauthorized", 401},
		{"http/1.1 502 bad gateway", 502},
		{"error 429", 429},
		{"no status code here", 0},
		{"random number 12345", 0},
	}

	for _, tt := range tests {
		got := extractHTTPStatus(tt.msg)
		if got != tt.want {
			t.Errorf("extractHTTPStatus(%q) = %d, want %d", tt.msg, got, tt.want)
		}
	}
}

func TestIsImageDimensionError(t *testing.T) {
	if !IsImageDimensionError("image dimensions exceed max 4096x4096") {
		t.Error("should match image dimensions exceed max")
	}
	if IsImageDimensionError("normal error message") {
		t.Error("should not match normal error")
	}
}

func TestIsImageSizeError(t *testing.T) {
	if !IsImageSizeError("image exceeds 20 mb") {
		t.Error("should match image exceeds mb")
	}
	if IsImageSizeError("normal error message") {
		t.Error("should not match normal error")
	}
}

// TestClassifyError_ToolArgumentsErrorNeverClassifiedByFragmentContent keeps
// the ADR-087 Finding #8 invariant: a refused tool call must not trigger
// provider cooldown/failover. Founder ruling 2026-10-20, M24 (security W1),
// deliberately changed the diagnostic: it names the tool, byte size, parser
// stop offset and cutoff/malformed state, but never quotes the refused
// payload. The fixture must therefore KEEP trap words in its input while
// proving they are ABSENT from the error, not require the old leak.
// ClassifyError must still return nil for any reachable ToolArgumentsError.
func TestClassifyError_ToolArgumentsErrorNeverClassifiedByFragmentContent(t *testing.T) {
	const sentinel = "M24-CLASSIFIER-PRIVATE-SENTINEL"
	fragment := `{"note":"` + sentinel + ` authentication timeout 429 rate limit 503 overloaded`
	_, err := common.DecodeToolCallArguments(json.RawMessage(fragment), "write_file")
	if err == nil {
		t.Fatal("expected DecodeToolCallArguments to refuse the fragment")
	}

	msg := strings.ToLower(err.Error())
	for _, trap := range []string{"authentication", "timeout", "429", "rate limit", "503", "overloaded"} {
		if !strings.Contains(fragment, trap) {
			t.Errorf("test input lost classifier trap word %q", trap)
		}
		if strings.Contains(msg, trap) {
			t.Errorf("value-free diagnostic leaked payload trap word %q (M24 forbids quoting)", trap)
		}
	}
	if strings.Contains(msg, strings.ToLower(sentinel)) {
		t.Error("value-free diagnostic leaked the planted payload sentinel")
	}
	for _, want := range []string{
		"invalid tool arguments", `tool "write_file"`, "cut off before the end",
		fmt.Sprintf("%d bytes", len(fragment)),
		fmt.Sprintf("parsing stopped at byte %d", len(fragment)),
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("value-free diagnostic lacks %q: %s", want, msg)
		}
	}

	// Positive instrument: the very same text is a classifier trap when it
	// arrives as an ordinary, untyped provider error. A classifier that
	// simply returns nil for everything must not satisfy this test.
	if ClassifyError(errors.New(fragment), "openai", "gpt-4") == nil {
		t.Error("untyped trap control was not classified; the fixture must exercise a real classifier trap")
	}

	result := ClassifyError(err, "openai", "gpt-4")
	if result != nil {
		t.Errorf("ClassifyError(*ToolArgumentsError) = %+v, want nil — "+
			"a refused tool call must never be classified as a retriable/failoverable provider fault", result)
	}
	// The typed short-circuit must also survive an outer wrapper containing
	// classifier-like text, independently of the decoder's no-echo guard.
	wrapped := fmt.Errorf("authentication timeout 429 rate limit 503 overloaded: %w", err)
	if result := ClassifyError(wrapped, "openai", "gpt-4"); result != nil {
		t.Errorf("wrapped ToolArgumentsError classified as %+v, want nil regardless of wrapper text", result)
	}
}

// Issue #1278 follow-up: transport failures with no HTTP status that the
// founder's preview logged as "unclassified error from openrouter" and that
// therefore never retried: they are transient transport faults like a dropped
// connection.
func TestClassifyError_TransportFailuresAreTimeoutClass(t *testing.T) {
	for _, msg := range []string{
		`failed to send request: Post "https://openrouter.ai/api/v1/chat/completions": http2: client connection lost`,
		`failed to send request: Post "https://openrouter.ai/api/v1/chat/completions": dial tcp: lookup openrouter.ai: no such host`,
		`dial tcp 104.18.2.115:443: connect: connection refused`,
		`dial tcp: network is unreachable`,
	} {
		fe := ClassifyError(errors.New(msg), "openrouter", "deepseek/deepseek-v4.1-flash")
		if fe == nil || fe.Reason != FailoverTimeout {
			t.Errorf("%q classified as %+v, want FailoverTimeout", msg, fe)
		}
	}
}

func TestClassifyError_MidStreamProviderErrorIsTimeoutClass(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", &common.StreamProviderError{Code: "server_error", Message: "Provider disconnected unexpectedly"})
	fe := ClassifyError(err, "openrouter", "m")
	if fe == nil || fe.Reason != FailoverTimeout {
		t.Errorf("classified as %+v, want FailoverTimeout", fe)
	}
}

// R2-S1-03: a mid-stream provider error is classified by its OWN code. Billing
// and auth failures are not transient (a retry is billed and fails the same
// way); only server-side/upstream/overloaded errors retry inline.
func TestClassifyError_MidStreamErrorFollowsItsCode(t *testing.T) {
	for _, tc := range []struct {
		code, msg string
		want      FailoverReason
	}{
		{"server_error", "Provider disconnected unexpectedly", FailoverTimeout},
		{"overloaded_error", "Overloaded", FailoverTimeout},
		{"402", "Insufficient credits", FailoverBilling},
		{"insufficient_quota", "quota", FailoverBilling},
		{"401", "invalid key", FailoverAuth},
		{"authentication_error", "invalid x-api-key", FailoverAuth},
		{"429", "slow down", FailoverRateLimit},
		{"invalid_request_error", "bad field", FailoverFormat},
	} {
		err := fmt.Errorf("wrapped: %w", &common.StreamProviderError{Code: tc.code, Message: tc.msg})
		fe := ClassifyError(err, "openrouter", "m")
		if fe == nil || fe.Reason != tc.want {
			t.Errorf("code %q classified as %+v, want %s", tc.code, fe, tc.want)
		}
	}
	// A code nothing knows is not retried blindly.
	err := &common.StreamProviderError{Code: "some_new_code", Message: "odd"}
	if fe := ClassifyError(err, "openrouter", "m"); fe != nil && fe.Reason == FailoverTimeout {
		t.Errorf("an unknown mid-stream code was retried as a timeout: %+v", fe)
	}
}
