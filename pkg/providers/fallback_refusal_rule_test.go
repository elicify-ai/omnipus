package providers

// Review round 4: the explicit refusal rule at the routing boundary — the
// real HTTP classifier, the real Chat Completions stream parser, the real
// Responses normaliser and the real fallback chain.
//
//   - Structured evidence is authoritative, read from every documented field
//     (pta R4-1: OpenRouter error.metadata.error_type and error.error_type;
//     sfh R4-1: OpenAI image_content_policy_violation and
//     misalignment_policy_violation), whatever the message says.
//   - Prose counts only when it states a refusal decision (sfh R4-2,
//     pta R4-2): an auth or billing error that only names a policy subsystem
//     keeps its routing.
//   - The status exceptions stay (pta R4-4): a policy-looking 402, 429 or 5xx
//     keeps its billing, rate-limit or server-error routing.
//
// Oracle: https://openrouter.ai/docs/api-reference/errors (error_type
// refusal / content_policy_violation, 403; mid-stream error chunk with
// metadata.error_type), the OpenAI Responses error-code enum
// (https://developers.openai.com/api/reference/resources/responses/methods/create)
// and the misalignment guide (403, code misalignment_policy_violation),
// written before the change.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/openai/openai-go/v3/responses"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/openai_compat"
	"github.com/elicify-ai/omnipus/pkg/providers/openai_responses_common"
)

// chainCalls runs the two-candidate chain with the primary failing with err
// and returns the candidates asked. A rate limit is retried on the same
// candidate first (established behaviour); the wait is skipped.
func chainCalls(err error) []string {
	r := &formatRulingRun{errs: map[string]error{"anthropic/claude-sonnet-5-5": err}}
	chain := NewFallbackChain(NewCooldownTracker()).WithRetryWait(func(context.Context, time.Duration) error { return nil })
	_, _ = chain.Execute(context.Background(), formatRulingCandidates(), r.run)
	return r.calls
}

// checkChainCalls: a refusal asks only the primary; anything else ends on the
// configured fallback.
func checkChainCalls(t *testing.T, calls []string, stop bool) {
	t.Helper()
	if stop {
		if len(calls) != 1 {
			t.Errorf("chain calls = %v, want only the primary (a refusal is never routed around)", calls)
		}
		return
	}
	if len(calls) < 2 || calls[len(calls)-1] != "openai-chatgpt/gpt-6.2-sol" {
		t.Errorf("chain calls = %v, want the fallback asked", calls)
	}
}

func TestRefusalRule_HTTP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		stop   bool
		reason FailoverReason
	}{
		// Typed refusals with neutral wording: stop.
		{"chat completions metadata.error_type refusal", 403, `{"error":{"code":403,"message":"The request was declined.","metadata":{"error_type":"refusal"}}}`, true, FailoverFormat},
		{"chat completions metadata.error_type content_policy_violation", 403, `{"error":{"code":403,"message":"The request was declined.","metadata":{"error_type":"content_policy_violation"}}}`, true, FailoverFormat},
		{"anthropic messages error.error_type refusal", 403, `{"type":"error","error":{"type":"permission_error","message":"The request was declined.","error_type":"refusal"}}`, true, FailoverFormat},
		{"anthropic messages error.error_type content_policy_violation", 403, `{"type":"error","error":{"type":"permission_error","message":"The request was declined.","error_type":"content_policy_violation"}}`, true, FailoverFormat},
		{"openai misalignment_policy_violation 403", 403, `{"error":{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"The request could not be completed."}}`, true, FailoverFormat},
		{"openai image_content_policy_violation, request-error wording", 400, `{"error":{"type":"invalid_request_error","code":"image_content_policy_violation","message":"Invalid image: the request could not be processed."}}`, true, FailoverFormat},
		// A topic is not a decision: credential and billing errors fall back.
		{"credential 403 with typed permission_denied and flagged_input", 403, `{"error":{"code":403,"message":"Forbidden: this API key cannot use this model.","metadata":{"error_type":"permission_denied","flagged_input":"blocked by content filter"}}}`, false, FailoverAuth},
		{"403 naming the content filtering service", 403, `{"error":{"code":403,"message":"This API key cannot use the content filtering service."}}`, false, FailoverAuth},
		{"401 invalid_api_key naming the content filter", 401, `{"error":{"code":"invalid_api_key","type":"invalid_request_error","message":"Invalid API key for the content filter service."}}`, false, FailoverAuth},
		// Opposite control: a policy code with incidental auth wording stops.
		{"policy code with auth wording", 403, `{"error":{"code":"content_policy_violation","message":"Invalid API key or unauthorized content."}}`, true, FailoverFormat},
		// Review round 6 (cr FINAL-1, pta N1, sfh FINAL-2): a "No" in an
		// earlier clause does not veto the decision.
		{"decision after a No", 400, `{"error":{"type":"invalid_request_error","message":"No response: blocked by the content filter"}}`, true, FailoverFormat},
		// P7 follow-up (the round-7 tracked item): a negated mention does not
		// state a refusal — an ordinary rejection that falls back.
		{"negated mention is not a refusal", 400, `{"error":{"type":"invalid_request_error","message":"The request was not blocked by our content filter."}}`, false, FailoverFormat},
		// Its opposite: a decision stated after a negated clause still stops.
		{"decision after a negated clause", 400, `{"error":{"type":"invalid_request_error","message":"Not a valid key, and the request was blocked by the content filter."}}`, true, FailoverFormat},
		// Fix round 1 (CR-1, SFH-1, PTA-1): "cannot … without violating …"
		// states a refusal — only the primary is called.
		{"cannot-without refusal", 400, `{"error":{"type":"invalid_request_error","message":"The request cannot be completed without violating our content policy."}}`, true, FailoverFormat},
		// PTA-N1: a negated first match, then a real refusal later in the same
		// message — the refusal stops the chain, only the primary is called.
		{"decision after a negated mention", 400, `{"error":{"type":"invalid_request_error","message":"Your request was not blocked by our content filter, but was flagged by our moderation system."}}`, true, FailoverFormat},
		// Status exceptions: policy-looking 402, 429, 5xx keep their routing.
		{"policy-looking 402", 402, `{"error":{"code":"content_policy_violation","message":"Request blocked by content filter."}}`, false, FailoverBilling},
		{"policy-looking 429", 429, `{"error":{"code":"content_policy_violation","message":"Request blocked by content filter."}}`, false, FailoverRateLimit},
		{"policy-looking 503", 503, `{"error":{"code":"content_policy_violation","message":"Request blocked by content filter."}}`, false, FailoverTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &common.ProviderError{Status: tc.status, Body: tc.body}
			fe := ClassifyError(err, "openrouter", "m")
			if fe == nil || fe.Reason != tc.reason {
				t.Fatalf("ClassifyError = %+v, want reason %s", fe, tc.reason)
			}
			if got := !fe.IsRetriable(); got != tc.stop {
				t.Errorf("stop = %v, want %v", got, tc.stop)
			}
			checkChainCalls(t, chainCalls(err), tc.stop)
		})
	}
}

// The Chat Completions stream parser keeps metadata.error_type, so a typed
// refusal inside a 200 stream stops the chain; status exceptions and topics
// keep their routing; an overflow identifier is an ordinary rejection.
func TestRefusalRule_Stream(t *testing.T) {
	for _, tc := range []struct {
		name   string
		event  string
		stop   bool
		reason FailoverReason
	}{
		{"numeric 403 with metadata.error_type refusal", `{"error":{"code":403,"message":"The request was declined.","metadata":{"error_type":"refusal"}},"choices":[{"index":0,"delta":{"content":""},"finish_reason":"error"}]}`, true, FailoverFormat},
		{"numeric 403 with metadata.error_type content_policy_violation", `{"error":{"code":403,"message":"The request was declined.","metadata":{"error_type":"content_policy_violation"}}}`, true, FailoverFormat},
		{"numeric 403 credential with permission_denied", `{"error":{"code":403,"message":"Forbidden: this API key cannot use this model.","metadata":{"error_type":"permission_denied"}}}`, false, FailoverAuth},
		{"insufficient_quota naming content filtering", `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota for content filtering."}}`, false, FailoverBilling},
		{"named server_error with decision prose", `{"error":{"code":"server_error","message":"Request blocked by content filter: upstream failure."}}`, false, FailoverTimeout},
		{"numeric 402 with decision prose", `{"error":{"code":402,"message":"Request blocked by content filter."}}`, false, FailoverBilling},
		{"numeric 429 with decision prose", `{"error":{"code":429,"message":"Request blocked by content filter."}}`, false, FailoverRateLimit},
		{"numeric 400 overflow identifier", `{"error":{"code":400,"message":"Invalid schema for function lookup_context_length_exceeded"}}`, false, FailoverFormat},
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
				if provider == "anthropic" { // the primary streams the error on every attempt
					_, captured = p.ChatStream(ctx, []Message{{Role: "user", Content: "hi"}}, nil, model, nil, nil, nil)
					return nil, captured
				}
				return &LLMResponse{Content: "fallback"}, nil
			}
			chain := NewFallbackChain(NewCooldownTracker()).WithRetryWait(func(context.Context, time.Duration) error { return nil })
			_, _ = chain.Execute(context.Background(), formatRulingCandidates(), run)
			var spe *common.StreamProviderError
			if !errors.As(captured, &spe) {
				t.Fatalf("premise: the stream parser returned %T %v, want a *common.StreamProviderError", captured, captured)
			}
			fe := ClassifyError(captured, "openrouter", "m")
			if fe == nil || fe.Reason != tc.reason {
				t.Fatalf("ClassifyError(%v) = %+v, want reason %s", captured, fe, tc.reason)
			}
			checkChainCalls(t, calls, tc.stop)
		})
	}
}

// sfh R4-1: the documented OpenAI policy codes reach the router through the
// real Responses normaliser (a `response.failed` response) and stop the
// chain, with neutral and with request-error wording.
func TestRefusalRule_ResponsesFailedCodes(t *testing.T) {
	for _, code := range []string{"image_content_policy_violation", "misalignment_policy_violation", "bio_policy"} {
		for _, message := range []string{"The request could not be completed.", "Invalid request: the image could not be processed."} {
			t.Run(code+"/"+message, func(t *testing.T) {
				raw, err := json.Marshal(map[string]any{
					"id": "resp_1", "object": "response", "status": "failed",
					"error":  map[string]any{"code": code, "message": message},
					"output": []any{},
				})
				if err != nil {
					t.Fatal(err)
				}
				var resp responses.Response
				if err := json.Unmarshal(raw, &resp); err != nil {
					t.Fatalf("fixture: %v", err)
				}
				_, perr := openai_responses_common.ParseResponseFromStruct(&resp)
				var spe *common.StreamProviderError
				if !errors.As(perr, &spe) || spe.Code != code {
					t.Fatalf("premise: normaliser returned %T %v, want a stream error with code %s", perr, perr, code)
				}
				fe := ClassifyError(perr, "openai-chatgpt", "m")
				if fe == nil || fe.Reason != FailoverFormat || fe.IsRetriable() {
					t.Fatalf("ClassifyError = %+v, want a non-retriable format (refusal) failure", fe)
				}
				checkChainCalls(t, chainCalls(perr), true)
			})
		}
	}
}
