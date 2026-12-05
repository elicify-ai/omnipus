package providers

// Review round 5 (cr R5-1, sfh R5-1, pta B1): a refusal reported inside an
// Anthropic Messages stream (`event: error`) carries its documented type in
// error.error_type (OpenRouter: refusal / content_policy_violation, native
// type invalid_request_error). Through the REAL Anthropic adapter and SDK
// stream and the real fallback chain it stops the chain — with and without
// the opening usage — and keeps the usage it knows; credential and overload
// errors keep their routing.
//
// cr/sfh/pta R5-2: an HTTP 400 whose message only contains an overflow code
// inside an identifier is an ordinary rejection (the fallback answers); the
// structured overflow code and real overflow messages stay overflows.
//
// Oracle: https://openrouter.ai/docs/api-reference/errors (Anthropic
// Messages: error.error_type on the SSE error event), the Anthropic stream
// error event shape, and the review rows, written before the change.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	anthropicprovider "github.com/elicify-ai/omnipus/pkg/providers/anthropic"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

const anthropicMessageStart = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude-sonnet-5-5\",\"stop_reason\":null,\"usage\":{\"input_tokens\":9,\"output_tokens\":0}}}\n\n"

func anthropicErrorEvent(data string) string { return "event: error\ndata: " + data + "\n\n" }

// anthropicStreamServer answers every request with the scripted SSE events.
func anthropicStreamServer(t *testing.T, events ...string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.Join(events, "")))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// anthropicStreamChain runs the two-candidate chain with the real Anthropic
// adapter streaming for the primary; it returns the candidates asked and the
// primary's error.
func anthropicStreamChain(t *testing.T, url string) ([]string, error) {
	t.Helper()
	p := anthropicprovider.NewProviderWithBaseURL("test-token", url)
	var calls []string
	var captured error
	run := func(ctx context.Context, provider, model string) (*LLMResponse, error) {
		calls = append(calls, provider+"/"+model)
		if provider == "anthropic" {
			_, captured = p.ChatStream(ctx, []Message{{Role: "user", Content: "hi"}}, nil, model, map[string]any{"max_tokens": 256}, nil, nil)
			return nil, captured
		}
		return &LLMResponse{Content: "fallback"}, nil
	}
	chain := NewFallbackChain(NewCooldownTracker()).WithRetryWait(func(context.Context, time.Duration) error { return nil })
	_, _ = chain.Execute(context.Background(), formatRulingCandidates(), run)
	return calls, captured
}

func TestRefusalRule_AnthropicStreamTypedRefusal(t *testing.T) {
	for _, errorType := range []string{"refusal", "content_policy_violation"} {
		for _, withUsage := range []bool{true, false} {
			name := errorType + "/without-usage"
			if withUsage {
				name = errorType + "/with-usage"
			}
			t.Run(name, func(t *testing.T) {
				events := []string{anthropicErrorEvent(`{"type":"error","error":{"type":"invalid_request_error","message":"The request was declined.","error_type":"` + errorType + `"}}`)}
				if withUsage {
					events = append([]string{anthropicMessageStart}, events...)
				}
				calls, err := anthropicStreamChain(t, anthropicStreamServer(t, events...))
				if len(calls) != 1 {
					t.Errorf("chain calls = %v, want only the primary (a refusal is never routed around)", calls)
				}
				var spe *common.StreamProviderError
				if !errors.As(err, &spe) {
					t.Fatalf("the adapter returned %T %v, want a *common.StreamProviderError", err, err)
				}
				if spe.Kind() != common.StreamErrorContentPolicy {
					t.Errorf("Kind = %d (code %q, error_type %q), want content policy", spe.Kind(), spe.Code, spe.ErrorType)
				}
				fe := ClassifyError(err, "anthropic", "claude-sonnet-5-5")
				if fe == nil || fe.Reason != FailoverFormat || fe.IsRetriable() {
					t.Errorf("ClassifyError = %+v, want a non-retriable refusal", fe)
				}
				if withUsage && (spe.Usage == nil || spe.Usage.PromptTokens != 9) {
					t.Errorf("usage = %+v, want the opening usage (9 input tokens) kept", spe.Usage)
				}
			})
		}
	}
}

// Controls: a credential error and an overload reported the same way keep
// their routing — the fallback is asked.
func TestRefusalRule_AnthropicStreamControls(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		reason     FailoverReason
	}{
		{"authentication_error", `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, FailoverAuth},
		{"overloaded_error", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, ""},
		{"permission_error with error_type permission_denied", `{"type":"error","error":{"type":"permission_error","message":"This API key cannot use this model.","error_type":"permission_denied"}}`, FailoverAuth},
	} {
		for _, withUsage := range []bool{true, false} {
			t.Run(tc.name+map[bool]string{true: "/with-usage", false: "/without-usage"}[withUsage], func(t *testing.T) {
				events := []string{anthropicErrorEvent(tc.data)}
				if withUsage {
					events = append([]string{anthropicMessageStart}, events...)
				}
				calls, err := anthropicStreamChain(t, anthropicStreamServer(t, events...))
				if len(calls) < 2 || calls[len(calls)-1] != "openai-chatgpt/gpt-6.2-sol" {
					t.Errorf("chain calls = %v, want the fallback asked", calls)
				}
				fe := ClassifyError(err, "anthropic", "claude-sonnet-5-5")
				if fe == nil || !fe.IsRetriable() || (tc.reason != "" && fe.Reason != tc.reason) {
					t.Errorf("ClassifyError = %+v, want retriable (reason %q)", fe, tc.reason)
				}
			})
		}
	}
}

func TestRefusalRule_HTTPOverflowIdentifier(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		overflow bool
	}{
		{"identifier lookup_context_length_exceeded", `{"error":{"type":"invalid_request_error","message":"Invalid schema for function lookup_context_length_exceeded"}}`, false},
		{"identifier check_context_window_exceeded", `{"error":{"type":"invalid_request_error","message":"Invalid schema for function check_context_window_exceeded"}}`, false},
		// Controls: the structured code and real overflow messages.
		{"structured code", `{"error":{"code":"context_length_exceeded","message":"Too long."}}`, true},
		{"openai message", `{"error":{"type":"invalid_request_error","message":"This model's maximum context length is 8192 tokens. However, your messages resulted in 9000 tokens."}}`, true},
		{"anthropic message", `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &common.ProviderError{Status: 400, Body: tc.body}
			fe := ClassifyError(err, "openrouter", "m")
			if fe == nil {
				t.Fatal("ClassifyError = nil")
			}
			if got := fe.Reason == FailoverContextOverflow; got != tc.overflow {
				t.Fatalf("ClassifyError reason = %s, want overflow=%v", fe.Reason, tc.overflow)
			}
			checkChainCalls(t, chainCalls(err), tc.overflow)
		})
	}
}

// Review round 6 (sfh FINAL-1): a context overflow reported only in
// OpenRouter's canonical error.error_type on an Anthropic-protocol stream
// (native type invalid_request_error, neutral message) is a context
// overflow — non-retriable, so the chain stops and the turn shortens the
// conversation — with and without the opening usage.
// Oracle: https://openrouter.ai/docs/api-reference/errors (error_type
// context_length_exceeded, 400; error.error_type on the Anthropic Messages
// SSE error event), written before the change.
func TestRefusalRule_AnthropicStreamTypedOverflow(t *testing.T) {
	for _, withUsage := range []bool{true, false} {
		t.Run(map[bool]string{true: "with-usage", false: "without-usage"}[withUsage], func(t *testing.T) {
			events := []string{anthropicErrorEvent(`{"type":"error","error":{"type":"invalid_request_error","message":"The request was rejected.","error_type":"context_length_exceeded"}}`)}
			if withUsage {
				events = append([]string{anthropicMessageStart}, events...)
			}
			calls, err := anthropicStreamChain(t, anthropicStreamServer(t, events...))
			if len(calls) != 1 {
				t.Errorf("chain calls = %v, want only the primary (an overflow is shortened, not routed)", calls)
			}
			var spe *common.StreamProviderError
			if !errors.As(err, &spe) {
				t.Fatalf("the adapter returned %T %v, want a *common.StreamProviderError", err, err)
			}
			if spe.Kind() != common.StreamErrorContextOverflow {
				t.Errorf("Kind = %d (code %q, error_type %q), want context overflow", spe.Kind(), spe.Code, spe.ErrorType)
			}
			fe := ClassifyError(err, "anthropic", "claude-sonnet-5-5")
			if fe == nil || fe.Reason != FailoverContextOverflow || fe.IsRetriable() {
				t.Errorf("ClassifyError = %+v, want a non-retriable context overflow", fe)
			}
		})
	}
}
