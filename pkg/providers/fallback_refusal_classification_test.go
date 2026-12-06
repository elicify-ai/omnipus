package providers

// Review round 2 (sfh-R2-1 = cr R2-2 = pta R2-1): whether a provider
// rejection is a content-policy refusal (stop: never routed around through
// another provider) or an ordinary request rejection (continue to the
// configured fallback, founder ruling 2026-12-04) is decided from the
// provider's structured error code/type first, then from the provider's own
// message — never from a word anywhere in the body (a tool or parameter name
// is not a refusal). Oracle: the provider error shapes (OpenAI/OpenRouter
// {"error":{"code","type","message"}}, Anthropic {"type":"error","error":
// {"type","message"}}, Azure code content_filter, plain-text bodies, and the
// Chat Completions stream error event with a numeric code), written before
// the change.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/openai_compat"
)

func TestRefusalClassification_HTTPRejections(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		stop   bool
		status int            // 0 means 400
		reason FailoverReason // "" means FailoverFormat
	}{
		// Refusals: stop.
		{"structured code", `{"error":{"code":"content_policy_violation","message":"Your request was rejected."}}`, true, 0, ""},
		{"azure content filter code", `{"error":{"code":"content_filter","message":"The response was filtered due to the prompt triggering Azure OpenAI's content management policy."}}`, true, 0, ""},
		{"message only: safety reasons", `{"error":{"message":"Request blocked for safety reasons."}}`, true, 0, ""},
		{"anthropic envelope, message names the policy", `{"type":"error","error":{"type":"invalid_request_error","message":"Output blocked by content filtering policy"}}`, true, 0, ""},
		{"plain-text body", `Your input was flagged by our moderation system.`, true, 0, ""},
		// Ordinary rejections: continue to the fallback.
		{"tool named moderation", `{"error":{"type":"invalid_request_error","message":"Invalid schema for function moderation"}}`, false, 0, ""},
		{"parameter named moderation", `{"error":{"type":"invalid_request_error","message":"Unknown parameter: moderation"}}`, false, 0, ""},
		{"parameter named safety_identifier", `{"error":{"type":"invalid_request_error","message":"Invalid value for 'safety_identifier': expected a string."}}`, false, 0, ""},
		{"policy word outside the message", `{"error":{"type":"invalid_request_error","message":"Invalid request.","param":"tools[0].function.name","tool":"content_policy_check"}}`, false, 0, ""},
		{"the live binding 400", formatRulingBody, false, 0, ""},
		// Review round 3 (sfh R3-1, pta R3-1): recognised policy evidence
		// wins over the status. OpenRouter documents its guardrail block as
		// HTTP 403; a structured refusal code wins over an incidental auth
		// word in its message. A credential 403 with no policy evidence still
		// moves to the fallback.
		{"403 content filter (OpenRouter guardrail)", `{"error":{"code":403,"message":"Request blocked by content filter: [PII]"}}`, true, 403, ""},
		{"refusal code with an auth word in its text", `{"error":{"code":"content_policy_violation","message":"Request rejected: unauthorized content detected."}}`, true, 0, ""},
		{"credential 403", `{"error":{"code":403,"message":"Forbidden: this API key cannot use this model."}}`, false, 403, FailoverAuth},
		// Review round 3 (cr R3-1, sfh R3-2): identifiers are not evidence.
		{"function name containing refusal", `{"error":{"type":"invalid_request_error","message":"Invalid schema for function 'mcp_review_refusal': additionalProperties must be false."}}`, false, 0, ""},
		{"function name containing harmful", `{"error":{"type":"invalid_request_error","message":"Invalid schema for function 'harmful_content_scan': additionalProperties must be false."}}`, false, 0, ""},
		{"function name content_policy_check in the message", `{"error":{"message":"Invalid schema for function content_policy_check"}}`, false, 0, ""},
		{"code mentioning safety", `{"error":{"code":"invalid_safety_identifier","message":"Invalid value for safety_identifier."}}`, false, 0, ""},
		{"unknown envelope", `{"error":{"param":"content_policy_check"}}`, false, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, wantReason := tc.status, tc.reason
			if status == 0 {
				status = 400
			}
			if wantReason == "" {
				wantReason = FailoverFormat
			}
			fe := ClassifyError(&common.ProviderError{Status: status, Body: tc.body}, "openrouter", "m")
			if fe == nil || fe.Reason != wantReason {
				t.Fatalf("ClassifyError = %+v, want reason %s", fe, wantReason)
			}
			if got := !fe.IsRetriable(); got != tc.stop {
				t.Errorf("stop = %v, want %v for %s", got, tc.stop, tc.body)
			}
			r := &formatRulingRun{errs: map[string]error{"anthropic/claude-sonnet-5-5": &common.ProviderError{Status: status, Body: tc.body}}}
			_, err := NewFallbackChain(NewCooldownTracker()).Execute(context.Background(), formatRulingCandidates(), r.run)
			wantCalls := 2
			if tc.stop {
				wantCalls = 1
			}
			if len(r.calls) != wantCalls {
				t.Errorf("chain calls = %v (err %v), want %d", r.calls, err, wantCalls)
			}
		})
	}
}

// streamErrorServer answers every request with a Chat Completions stream
// that carries only an error event, as an OpenAI-compatible router sends a
// refusal before any text.
func streamErrorServer(t *testing.T, event string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", event)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// A captured numeric stream-400 refusal stops the chain; an ordinary numeric
// 400 stream error next to it continues to the fallback. Both run through the
// real Chat Completions stream parser.
func TestRefusalClassification_NumericStreamError(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event string
		stop  bool
	}{
		{"numeric 400 refusal", `{"error":{"code":400,"message":"Request blocked by content policy"}}`, true},
		{"numeric 422 refusal", `{"error":{"code":422,"message":"Your prompt was flagged as violating our usage policies."}}`, true},
		{"numeric 400 ordinary", `{"error":{"code":400,"message":"Invalid 'messages[1].content': expected a string."}}`, false},
		// Review round 3: policy evidence wins over a numeric 403; a 403
		// without it stays an auth failure that falls back; identifiers in
		// the message or a code that only mentions a policy word continue.
		{"numeric 403 content filter", `{"error":{"code":403,"message":"Request blocked by content filter: [PII]"}}`, true},
		{"refusal code with an auth word", `{"error":{"code":"content_policy_violation","message":"Request contains forbidden content."}}`, true},
		{"numeric 403 credential", `{"error":{"code":403,"message":"Forbidden: this API key cannot use this model."}}`, false},
		{"function name containing refusal", `{"error":{"code":400,"message":"Invalid schema for function 'mcp_review_refusal': additionalProperties must be false."}}`, false},
		{"function name containing harmful", `{"error":{"code":400,"message":"Invalid schema for function 'harmful_content_scan': additionalProperties must be false."}}`, false},
		{"function name content_policy_check", `{"error":{"code":400,"message":"Invalid schema for function content_policy_check"}}`, false},
		{"code mentioning safety", `{"error":{"code":"invalid_safety_identifier","message":"Invalid request: safety_identifier must be a string."}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := openai_compat.NewProvider("key", streamErrorServer(t, tc.event), "")
			if err != nil {
				t.Fatal(err)
			}
			var calls []string
			var captured error
			run := func(ctx context.Context, provider, model string) (*LLMResponse, error) {
				calls = append(calls, provider+"/"+model)
				if len(calls) == 1 {
					_, captured = p.ChatStream(ctx, []Message{{Role: "user", Content: "hi"}}, nil, model, nil, nil, nil)
					return nil, captured
				}
				return &LLMResponse{Content: "fallback"}, nil
			}
			_, _ = NewFallbackChain(NewCooldownTracker()).Execute(context.Background(), formatRulingCandidates(), run)
			var spe *common.StreamProviderError
			if !errors.As(captured, &spe) {
				t.Fatalf("control: the stream parser returned %T %v, want a *common.StreamProviderError", captured, captured)
			}
			wantCalls := 2
			if tc.stop {
				wantCalls = 1
			}
			if len(calls) != wantCalls {
				t.Errorf("chain calls = %v for stream error code %q message %q, want %d", calls, spe.Code, spe.Message, wantCalls)
			}
		})
	}
}

// Review round 3 (sfh R3-3): a context overflow reported inside a 200 stream
// (numeric 400 with the overflow message, or the context_length_exceeded
// code) classifies as context overflow through the real Chat Completions
// stream parser: never retriable, so the chain stops and the turn shortens
// the conversation instead of asking the fallback.
func TestRefusalClassification_StreamContextOverflow(t *testing.T) {
	for _, event := range []string{
		`{"error":{"code":400,"message":"maximum context length exceeded"}}`,
		`{"error":{"code":"context_length_exceeded","message":"This model's maximum context length is 8192 tokens."}}`,
	} {
		p, err := openai_compat.NewProvider("key", streamErrorServer(t, event), "")
		if err != nil {
			t.Fatal(err)
		}
		var calls []string
		var captured error
		run := func(ctx context.Context, provider, model string) (*LLMResponse, error) {
			calls = append(calls, provider+"/"+model)
			if len(calls) == 1 {
				_, captured = p.ChatStream(ctx, []Message{{Role: "user", Content: "hi"}}, nil, model, nil, nil, nil)
				return nil, captured
			}
			return &LLMResponse{Content: "fallback"}, nil
		}
		_, _ = NewFallbackChain(NewCooldownTracker()).Execute(context.Background(), formatRulingCandidates(), run)
		var spe *common.StreamProviderError
		if !errors.As(captured, &spe) {
			t.Fatalf("control: the stream parser returned %T %v, want a *common.StreamProviderError", captured, captured)
		}
		fe := ClassifyError(captured, "openrouter", "m")
		if fe == nil || fe.Reason != FailoverContextOverflow {
			t.Errorf("ClassifyError(%s) = %+v, want context overflow", event, fe)
		}
		if len(calls) != 1 {
			t.Errorf("chain calls = %v for %s, want 1 (the turn shortens, the fallback is not asked)", calls, event)
		}
	}
}
