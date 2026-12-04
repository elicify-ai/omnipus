package common

// content_policy.go — the content-policy refusal rule, shared by every
// classifier that must agree on it: routing (pkg/providers
// FailoverError.IsRetriable — a refusal is never routed around through
// another provider), the stream error kind table (StreamProviderError.Kind)
// and the user's message (pkg/agent translate_error CodeContentPolicy). One
// rule, so a body the user is told was refused is never quietly answered by a
// fallback, and a request rejection the fallback could answer is never shown
// as a refusal.
//
// The rule (review round 4):
//
//  1. Structured evidence is authoritative. A documented policy code or type
//     (contentPolicyCodes, compared exactly) in any documented field of the
//     error decides, whatever the message says.
//  2. Prose counts only when it states a refusal decision tied to a policy
//     ("blocked by the content filter", "flagged as violating our usage
//     policy", "refused to answer"). A phrase that only names a policy
//     subsystem ("the content filtering service") is not a decision, a
//     negated decision ("was not blocked by ...") is not one, and an
//     identifier (mcp_review_refusal) is never prose.
//  3. The status exceptions: an HTTP 402, 429 or 5xx is never a refusal
//     (IsContentPolicyRejection); a stream error applies the same exceptions
//     to its numeric code and to the codes that name them
//     (StreamProviderError.Kind).
//
// Wording outside the rule walks the fallback chain: the documented trade-off.

import (
	"encoding/json"
	"regexp"
	"strings"
)

// contentPolicyCodes are the documented structured policy codes and types,
// compared exactly (case-insensitive).
var contentPolicyCodes = map[string]bool{
	// OpenRouter error_type (403): error.metadata.error_type on Chat
	// Completions, error.error_type on Anthropic Messages, top-level
	// error_type on Responses.
	// https://openrouter.ai/docs/api-reference/errors
	"content_policy_violation": true,
	"refusal":                  true,
	// OpenAI Responses error codes (response_error.code).
	// https://developers.openai.com/api/reference/resources/responses/methods/create
	// misalignment_policy_violation (HTTP 403, "match the error code rather
	// than the message text"):
	// https://developers.openai.com/api/docs/guides/safety-checks/misalignment-monitoring
	"image_content_policy_violation": true,
	"misalignment_policy_violation":  true,
	"bio_policy":                     true,
	// OpenAI image-generation error code moderation_blocked ("use error.code
	// as the stable discriminator"; it may carry moderation_details).
	// https://developers.openai.com/api/docs/guides/image-generation
	"moderation_blocked": true,
	// Azure OpenAI error.code for a filtered prompt (HTTP 400), also the
	// OpenAI Responses incomplete_details.reason the Responses normaliser
	// reports as this code.
	// https://learn.microsoft.com/en-us/azure/ai-foundry/openai/concepts/content-filter
	"content_filter": true,
}

// policySubject names a policy mechanism. It is evidence only inside a
// decision (refusalDecision), never alone.
const policySubject = `(?:content (?:polic(?:y|ies)|filters?|filtering(?: polic(?:y|ies))?|management polic(?:y|ies)|moderation)` +
	`|usage polic(?:y|ies)|acceptable use polic(?:y|ies)` +
	`|safety(?: (?:system|systems|filters?|polic(?:y|ies)|settings|guidelines|reasons))?` +
	`|moderation(?: (?:system|polic(?:y|ies)))?` +
	`|guardrails?|prompt injection|harmful content|potentially harmful)`

// determiners may stand between a decision word and its subject.
const determiners = `(?:(?:the|our|your|a|an|its|this|their|[a-z0-9]+'s)\s+){0,2}`

// refusalDecision is the prose rule: a decision word tied to a policy subject.
// Matched on lower-cased text; \b treats '_' as a word character, so the
// words inside an identifier never match.
var refusalDecision = regexp.MustCompile(
	// "blocked by the content filter", "rejected as a result of our safety
	// system", "flagged for harmful content", "blocked: prompt injection".
	`\b(?:blocked|flagged|refused|rejected|filtered|declined|stopped)\s*(?:by|for|under|due to|because of|as a result of|as|:)\s+` + determiners + policySubject + `\b` +
		// "violates our usage policies", "flagged as potentially violating our
		// usage policy", "in violation of the content policy".
		`|\b(?:violates|violated|violating|violation of)\s+` + determiners + `(?:` + policySubject + `|polic(?:y|ies)|terms of (?:service|use))\b` +
		// "content policy violation".
		`|\b(?:content|usage|safety) polic(?:y|ies) violations?\b` +
		// "your prompt was flagged", "the content filter blocked".
		`|\b(?:prompt|request|input|content|message|output|response|image|completion|text)s?\s+(?:was|were|has been|have been|is|are|got)\s+flagged\b` +
		`|\b` + policySubject + `\s+(?:has\s+|have\s+)?(?:blocked|flagged|refused|rejected)\b` +
		// "the model refused to answer".
		`|\b(?:refused|declined) to (?:answer|comply|assist|help|generate)\b`)

// IsContentPolicyCode reports whether a structured error code or type is a
// documented content-policy refusal code.
func IsContentPolicyCode(code string) bool {
	return contentPolicyCodes[strings.ToLower(strings.TrimSpace(code))]
}

// IsContentPolicyMessage reports whether a provider's message (the message
// text only, not a whole response body) states a content-policy refusal
// decision. A decision negated by one of the two words just before it ("was
// not blocked by the content filter", "isn't blocked", "never flagged") is
// not one; a negation elsewhere in the message vetoes nothing.
func IsContentPolicyMessage(message string) bool {
	lower := strings.ToLower(message)
	for _, m := range refusalDecision.FindAllStringIndex(lower, -1) {
		if !negatedBefore(lower[:m[0]]) {
			return true
		}
	}
	return false
}

// negatedBefore reports whether the last two words of text negate what
// follows them.
func negatedBefore(text string) bool {
	words := strings.Fields(text)
	if len(words) > 2 {
		words = words[len(words)-2:]
	}
	for _, w := range words {
		w = strings.Trim(w, ".,;:!?()\"'")
		switch {
		case w == "not", w == "never", w == "no", w == "cannot", strings.HasSuffix(w, "n't"), strings.HasSuffix(w, "n’t"):
			return true
		}
	}
	return false
}

// IsContentPolicyRefusal reports whether an error body is a content-policy
// refusal: a documented policy code or type in any structured field first,
// then the provider's own message. Of a JSON body only those members are read
// — never another field (a param, a tool name, OpenRouter's flagged_input,
// which is the user's own text). A body that is not JSON is read as the
// message.
func IsContentPolicyRefusal(body string) bool {
	body = strings.TrimSpace(body)
	if body == "" {
		return false
	}
	if !json.Valid([]byte(body)) {
		return IsContentPolicyMessage(body)
	}
	codes, message := errorEnvelopeFields(body)
	for _, c := range codes {
		if IsContentPolicyCode(c) {
			return true
		}
	}
	return IsContentPolicyMessage(message)
}

// IsContentPolicyRejection reports whether a provider rejection with this
// HTTP status and body is a content-policy refusal. Policy evidence wins over
// a client-error status (400, 403, 413, 422, ...); a payment (402) or
// rate-limit (429) status keeps its own meaning, and a server error (5xx) is
// never a refusal. Status 0 means no HTTP status is known.
func IsContentPolicyRejection(status int, body string) bool {
	switch {
	case status == 402, status == 429:
		return false
	case status != 0 && (status < 400 || status > 499):
		return false
	}
	return IsContentPolicyRefusal(body)
}

// containsPhrase reports whether text contains phrase as whole words: the
// characters on either side are not letters, digits or underscores.
func containsPhrase(text, phrase string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], phrase)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(phrase)
		if (start == 0 || !isWordByte(text[start-1])) && (end == len(text) || !isWordByte(text[end])) {
			return true
		}
		from = start + 1
	}
}

func isWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// errorEnvelopeFields reads the structured codes and the message of a
// provider error body. Codes: error.code, error.type, error.error_type
// (OpenRouter, Anthropic Messages), error.metadata.error_type (OpenRouter,
// Chat Completions) and the top-level error_type (OpenRouter, Responses) —
// or code/type at the top level when there is no error object. Message:
// error.message (or detail), or {"error":"text"}.
func errorEnvelopeFields(body string) (codes []string, message string) {
	var top map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &top) != nil {
		return nil, ""
	}
	codes = append(codes, jsonScalar(top["error_type"]))
	fields := top
	if raw, has := top["error"]; has {
		var inner map[string]json.RawMessage
		if json.Unmarshal(raw, &inner) == nil {
			fields = inner
		} else {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				return codes, text
			}
		}
	}
	codes = append(codes, jsonScalar(fields["code"]), jsonScalar(fields["type"]), jsonScalar(fields["error_type"]))
	var metadata map[string]json.RawMessage
	if json.Unmarshal(fields["metadata"], &metadata) == nil {
		codes = append(codes, jsonScalar(metadata["error_type"]))
	}
	message = jsonScalar(fields["message"])
	if message == "" {
		message = jsonScalar(fields["detail"])
	}
	return codes, message
}

// jsonScalar renders a JSON string or number as text; anything else is "".
func jsonScalar(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}
