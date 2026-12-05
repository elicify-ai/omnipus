package common

import "testing"

// Review round 4: one explicit rule for "was this a content-policy refusal?".
//
//  1. Structured evidence is authoritative: a documented policy code or type,
//     read from every documented field — error.code, error.type, OpenRouter's
//     error.metadata.error_type (Chat Completions), error.error_type
//     (Anthropic Messages) and the top-level error_type (Responses).
//  2. Prose counts only when it states a refusal decision tied to a policy
//     ("blocked by the content filter", "flagged as violating our usage
//     policy", "refused to answer") — never a phrase that only names a policy
//     subsystem ("the content filtering service").
//
// Oracle: OpenRouter's error reference (error_type refusal and
// content_policy_violation, both 403; the guardrail example "Request blocked:
// prompt injection patterns detected"), the OpenAI Responses error-code enum
// (image_content_policy_violation, misalignment_policy_violation, bio_policy),
// the image-generation error code moderation_blocked, and the review rows (sfh R4-1/R4-2, pta R4-1/R4-2),
// written before the change.
func TestContentPolicyRule_StructuredFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"chat completions metadata.error_type refusal", `{"error":{"code":403,"message":"The request was declined.","metadata":{"error_type":"refusal"}}}`, true},
		{"chat completions metadata.error_type content_policy_violation", `{"error":{"code":403,"message":"The request was declined.","metadata":{"error_type":"content_policy_violation","provider_name":"Google"}}}`, true},
		{"anthropic messages error.error_type", `{"type":"error","error":{"type":"permission_error","message":"The request was declined.","error_type":"refusal"}}`, true},
		{"responses top-level error_type", `{"id":"resp_1","status":"failed","error_type":"content_policy_violation","error":{"code":"invalid_prompt","message":"The request was declined."}}`, true},
		{"openai image_content_policy_violation", `{"error":{"code":"image_content_policy_violation","message":"The image could not be processed."}}`, true},
		{"openai misalignment_policy_violation", `{"error":{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"The request could not be completed."}}`, true},
		{"openai bio_policy", `{"error":{"code":"bio_policy","message":"The request could not be completed."}}`, true},
		{"openai moderation_blocked", `{"error":{"code":"moderation_blocked","message":"The request could not be completed."}}`, true},
		// Controls: a non-policy type, metadata the rule never reads as prose
		// (flagged_input is the user's own text), an undocumented code.
		{"permission_denied type", `{"error":{"code":403,"message":"Forbidden: this API key cannot use this model.","metadata":{"error_type":"permission_denied"}}}`, false},
		{"metadata prose is not read", `{"error":{"code":403,"message":"Forbidden: this API key cannot use this model.","metadata":{"error_type":"permission_denied","reasons":["refusal"],"flagged_input":"blocked by content filter"}}}`, false},
		{"undocumented code moderation", `{"error":{"code":"moderation","message":"The request could not be completed."}}`, false},
	} {
		if got := IsContentPolicyRefusal(tc.body); got != tc.want {
			t.Errorf("%s: IsContentPolicyRefusal(%s) = %v, want %v", tc.name, tc.body, got, tc.want)
		}
	}
}

func TestContentPolicyRule_DecisionNotTopic(t *testing.T) {
	for _, tc := range []struct {
		message string
		want    bool
	}{
		// A topic is not a decision.
		{"This API key cannot use the content filtering service.", false},
		{"Invalid API key for the content filter service.", false},
		{"You exceeded your current quota for content filtering.", false},
		{"Invalid safety settings: unknown category HARM_CATEGORY_X.", false},
		{"Harmful content scanning is not enabled for this project.", false},
		{"The moderation system is temporarily unavailable.", false},
		{"Usage policy acknowledgement is required before using this model.", false},
		{"dial tcp 10.0.0.1:443: connect: connection refused", false},
		// A decision tied to a policy is a refusal.
		{"Request blocked by content filter: [PII]", true},
		{"Request blocked: prompt injection patterns detected", true},
		{"Output blocked by content filtering policy", true},
		{"Request blocked for safety reasons.", true},
		{"Your request was rejected as a result of our safety system.", true},
		{"Invalid prompt: your prompt was flagged as potentially violating our usage policy.", true},
		{"Your input was flagged by our moderation system.", true},
		{"This request violates our usage policies.", true},
		{"content policy violation", true},
		{"The model refused to answer this request.", true},
	} {
		if got := IsContentPolicyMessage(tc.message); got != tc.want {
			t.Errorf("IsContentPolicyMessage(%q) = %v, want %v", tc.message, got, tc.want)
		}
	}
}

// Review round 4 (pta R4-5): an identifier that contains an overflow code is
// not an overflow, exactly as for the policy vocabulary.
func TestContextOverflowRule_IdentifiersAreNotEvidence(t *testing.T) {
	for _, tc := range []struct {
		message string
		want    bool
	}{
		{"Invalid schema for function lookup_context_length_exceeded", false},
		{"Unknown parameter: context_window_exceeded_policy", false},
		{"context_length_exceeded", true},
		{"This model's maximum context length is 8192 tokens.", true},
		{"prompt is too long: 210000 tokens > 200000 maximum", true},
	} {
		if got := IsContextOverflowMessage(tc.message); got != tc.want {
			t.Errorf("IsContextOverflowMessage(%q) = %v, want %v", tc.message, got, tc.want)
		}
	}
}

// Review round 4 (sfh R4-2, pta R4-4, rule 3): the status exceptions — 402,
// 429 and 5xx, and the codes that name them (a billing quota code, a rate
// limit code, a named server code) — keep their meaning before any prose; a
// topic in an auth or billing error keeps its routing; a policy code with
// incidental auth wording is still a refusal.
func TestStreamErrorKind_StatusExceptionsAndTopics(t *testing.T) {
	for _, tc := range []struct {
		code, msg string
		want      StreamErrorKind
	}{
		{"402", "Request blocked by content filter.", StreamErrorBilling},
		{"429", "Request blocked by content filter.", StreamErrorRateLimit},
		{"503", "Request blocked by content filter.", StreamErrorTransient},
		{"server_error", "Request blocked by content filter: upstream failure.", StreamErrorTransient},
		{"insufficient_quota", "You exceeded your current quota for content filtering.", StreamErrorBilling},
		{"insufficient_quota", "Request blocked by content filter: quota exhausted.", StreamErrorBilling},
		{"rate_limit_exceeded", "Request blocked by content filter: too many requests.", StreamErrorRateLimit},
		{"403", "This API key cannot use the content filtering service.", StreamErrorAuth},
		{"invalid_api_key", "Invalid API key for the content filter service.", StreamErrorAuth},
		{"content_policy_violation", "Invalid API key or unauthorized content.", StreamErrorContentPolicy},
		{"403", "Request blocked by content filter: [PII]", StreamErrorContentPolicy},
		{"400", "Invalid schema for function lookup_context_length_exceeded", StreamErrorInvalidRequest},
		{"400", "maximum context length exceeded", StreamErrorContextOverflow},
	} {
		if got := (&StreamProviderError{Code: tc.code, Message: tc.msg}).Kind(); got != tc.want {
			t.Errorf("Kind(%q, %q) = %d, want %d", tc.code, tc.msg, got, tc.want)
		}
	}
}

// Review round 6 (cr FINAL-1, pta N1, sfh FINAL-2): the round-5 negation
// guard is removed, so the prose rule is its round-4 self again. A decision
// is a refusal wherever a "no" or "not" sits in the message — including a
// "No" in an earlier clause. Negated wording is a tracked follow-up.
func TestContentPolicyRule_DecisionAfterANo(t *testing.T) {
	for _, tc := range []struct {
		message string
		want    bool
	}{
		{"No response: blocked by the content filter", true},
		{"Request was blocked by the content filter.", true},
		{"No response: request blocked by content filter.", true},
		{"Not a valid key, and the request was blocked by the content filter.", true},
	} {
		if got := IsContentPolicyMessage(tc.message); got != tc.want {
			t.Errorf("IsContentPolicyMessage(%q) = %v, want %v", tc.message, got, tc.want)
		}
	}
}

// P7 follow-up (the round-7 tracked item): a message that only MENTIONS a
// block in negated form does not state a refusal decision, so it is not a
// refusal — "the request was not blocked by our policy, but …" walks the
// fallback chain instead of stopping it. The negation counts only where it
// negates the decision itself: a negator (not, never, no, without, cannot, a
// contraction ending n't) followed by nothing but auxiliary verbs directly
// before the decision word. A negator earlier in the sentence never counts —
// TestContentPolicyRule_DecisionAfterANo stays exactly as round 7 pinned it
// ("No response: blocked by …", "Not a valid key, and the request was
// blocked …"). Oracle: providers-and-models.md's rule as written — the
// message "counts only when it states that the request was refused"; a
// negated mention states the opposite. Rows written before the change.
func TestContentPolicyRule_NegatedMentionIsNotADecision(t *testing.T) {
	for _, tc := range []struct {
		message string
		want    bool
	}{
		// Negated directly on the decision: a mention, not a refusal.
		{"The request was not blocked by our content filter.", false},
		{"the request was not blocked by our policy, but failed validation", false},
		{"Your message was not flagged by our moderation system.", false},
		{"The prompt is not in violation of the content policy.", false},
		{"No content policy violation was found in your request.", false},
		{"It wasn't blocked by the safety system.", false},
		{"The request has not been blocked by the content filter.", false},
		{"The request cannot be blocked by the content filter.", false},
		{"The model has not refused to answer.", false},
		{"The request was never blocked by our usage policies.", false},
		// A positive decision stays a refusal, negator elsewhere or none.
		{"No response: blocked by the content filter", true},
		{"No reason given: request blocked by the content filter.", true},
		{"Not a valid key, and the request was blocked by the content filter.", true},
		{"The request was not malicious; the content filter blocked it anyway.", true},
		{"Your request was flagged for harmful content.", true},
		// Fix round 1 (CR-1, SFH-1, PTA-1): "cannot … without violating …"
		// states a refusal — completing the request would violate the policy —
		// so "without" is not a negator. Each shape must stop the chain.
		{"The request cannot be completed without violating our content policy.", true},
		{"I cannot answer without violating our content policy.", true},
		{"The assistant can't proceed without violating our usage policy.", true},
		{"There is no way to answer this without violating our safety system.", true},
		// PTA-N1: a skipped (negated) first match followed by a real refusal
		// later in the same message is still a refusal.
		{"Your request was not blocked by our content filter, but was flagged by our moderation system.", true},
	} {
		if got := IsContentPolicyMessage(tc.message); got != tc.want {
			t.Errorf("IsContentPolicyMessage(%q) = %v, want %v", tc.message, got, tc.want)
		}
	}
}
