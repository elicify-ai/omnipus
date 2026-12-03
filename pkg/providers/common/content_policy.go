package common

// content_policy.go — the content-policy refusal vocabulary, shared by every
// classifier that must agree on it: routing (pkg/providers
// FailoverError.IsRetriable — a refusal is never routed around through
// another provider), the stream error kind table (StreamProviderError.Kind)
// and the user's message (pkg/agent translate_error CodeContentPolicy). One
// vocabulary, so a body the user is told was refused is never quietly
// answered by a fallback, and a request rejection the fallback could answer is
// never shown as a refusal.
//
// Evidence is either a known policy code (an exact match, never a code that
// merely contains a policy word: invalid_safety_identifier is a parameter
// error) or a refusal phrase in the provider's own message, matched as whole
// words: a function or parameter name (mcp_review_refusal,
// content_policy_check) is never a phrase. Recognised policy evidence wins
// over the status (OpenRouter sends its guardrail block as HTTP 403).

import (
	"encoding/json"
	"strings"
)

// contentPolicyCodes are the structured codes and types providers use for a
// moderation refusal, compared exactly (case-insensitive).
var contentPolicyCodes = map[string]bool{
	"content_policy_violation":     true,
	"content_policy":               true,
	"content_filter":               true,
	"content_filtered":             true,
	"policy_violation":             true,
	"moderation":                   true,
	"moderation_blocked":           true,
	"refusal":                      true,
	"safety":                       true,
	"prohibited_content":           true,
	"responsibleaipolicyviolation": true,
}

// contentPolicyPhrases name a refusal in a provider's message. Each is
// matched as whole words (see containsPhrase), so the words inside an
// identifier never match.
var contentPolicyPhrases = []string{
	"content policy", "content policies", "content filter", "content filtering", "content management policy",
	"usage policy", "usage policies", "policy violation", "violates our", "violating our",
	"safety system", "safety reasons", "safety filter", "safety filters", "safety policy", "safety settings",
	"safety guidelines", "due to safety",
	"flagged by", "flagged as", "was flagged", "flagged for",
	"moderation system", "moderation policy", "blocked by moderation", "failed moderation",
	"harmful content", "potentially harmful",
}

// IsContentPolicyCode reports whether a structured error code or type is a
// known content-policy refusal code.
func IsContentPolicyCode(code string) bool {
	return contentPolicyCodes[strings.ToLower(strings.TrimSpace(code))]
}

// IsContentPolicyMessage reports whether a provider's message (the message
// text only, not a whole response body) names a content-policy refusal.
func IsContentPolicyMessage(message string) bool {
	message = strings.ToLower(message)
	for _, phrase := range contentPolicyPhrases {
		if containsPhrase(message, phrase) {
			return true
		}
	}
	return false
}

// IsContentPolicyRefusal reports whether an error body is a content-policy
// refusal: the structured error code or type first, then the provider's own
// message. Of a JSON body only those members are read — never another field
// (a param or tool name). A body that is not JSON is read as the message.
func IsContentPolicyRefusal(body string) bool {
	body = strings.TrimSpace(body)
	if body == "" {
		return false
	}
	if !json.Valid([]byte(body)) {
		return IsContentPolicyMessage(body)
	}
	code, typ, message := errorEnvelopeFields(body)
	return IsContentPolicyCode(code) || IsContentPolicyCode(typ) || IsContentPolicyMessage(message)
}

// IsContentPolicyRejection reports whether a provider rejection with this
// HTTP status and body is a content-policy refusal. Policy evidence wins over
// a client-error status (400, 403, 422, ...); a payment (402) or rate-limit
// (429) status keeps its own meaning, and a server error (5xx) is never a
// refusal. Status 0 means no HTTP status is known.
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

// errorEnvelopeFields reads the code, type and message of a provider error
// body: {"error":{"code","type","message"}} (OpenAI, OpenRouter, Gemini),
// {"type":"error","error":{"type","message"}} (Anthropic), {"error":"text"},
// or the same members at the top level. Missing members are "".
func errorEnvelopeFields(body string) (code, typ, message string) {
	var top map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &top) != nil {
		return "", "", ""
	}
	fields := top
	if raw, has := top["error"]; has {
		var inner map[string]json.RawMessage
		if json.Unmarshal(raw, &inner) == nil {
			fields = inner
		} else {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				return "", "", text
			}
		}
	}
	code, typ = jsonScalar(fields["code"]), jsonScalar(fields["type"])
	message = jsonScalar(fields["message"])
	if message == "" {
		message = jsonScalar(fields["detail"])
	}
	return code, typ, message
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
