package common

// content_policy.go — the content-policy refusal vocabulary, shared by every
// classifier that must agree on it: routing (pkg/providers
// FailoverError.IsRetriable — a refusal is never routed around through
// another provider), the stream error kind table (StreamProviderError.Kind)
// and the user's message (pkg/agent translate_error CodeContentPolicy). One
// vocabulary, so a body the user is told was refused is never quietly
// answered by a fallback, and a request rejection the fallback could answer is
// never shown as a refusal.

import (
	"encoding/json"
	"strings"
)

// contentPolicyCodeTokens name a moderation refusal inside a provider's
// structured error code or type ("content_policy_violation",
// "content_filter", "moderation", ...). Identifiers, so a token match is
// specific.
var contentPolicyCodeTokens = []string{
	"content_policy", "content_filter", "moderation", "safety", "prohibited_content", "refusal",
}

// contentPolicyPhrases name a refusal in a provider's own message. Phrases,
// never a bare "moderation" or "safety": those words also name tools and
// request parameters ("Invalid schema for function moderation",
// "safety_identifier"), which are ordinary request rejections.
var contentPolicyPhrases = []string{
	"content policy", "content_policy", "content filter", "content_filter", "content management policy",
	"usage policies", "usage policy", "policy violation", "violates our",
	"safety system", "safety reasons", "safety filter", "safety policy", "safety settings", "safety guidelines", "due to safety",
	"flagged by", "flagged as", "was flagged", "flagged for",
	"moderation system", "moderation policy", "blocked by moderation", "failed moderation",
	"harmful", "refused to", "refusal",
}

// IsContentPolicyCode reports whether a structured error code or type names
// a content-policy refusal.
func IsContentPolicyCode(code string) bool {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		return false
	}
	for _, token := range contentPolicyCodeTokens {
		if strings.Contains(code, token) {
			return true
		}
	}
	return false
}

// IsContentPolicyMessage reports whether a provider's message (the message
// text only, not a whole response body) names a content-policy refusal.
func IsContentPolicyMessage(message string) bool {
	message = strings.ToLower(message)
	for _, phrase := range contentPolicyPhrases {
		if strings.Contains(message, phrase) {
			return true
		}
	}
	return false
}

// IsContentPolicyRefusal reports whether an error body is a content-policy
// refusal: the structured error code or type first, then the provider's own
// message. A body that is not a JSON error envelope (plain text, or a JSON
// shape with none of those fields) is read as the message.
func IsContentPolicyRefusal(body string) bool {
	body = strings.TrimSpace(body)
	if body == "" {
		return false
	}
	code, typ, message, ok := errorEnvelopeFields(body)
	if !ok {
		return IsContentPolicyMessage(body)
	}
	return IsContentPolicyCode(code) || IsContentPolicyCode(typ) || IsContentPolicyMessage(message)
}

// errorEnvelopeFields reads the code, type and message of a provider error
// body: {"error":{"code","type","message"}} (OpenAI, OpenRouter, Gemini),
// {"type":"error","error":{"type","message"}} (Anthropic), {"error":"text"},
// or the same members at the top level. ok is false when the body is not a
// JSON object or carries none of them.
func errorEnvelopeFields(body string) (code, typ, message string, ok bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &top) != nil {
		return "", "", "", false
	}
	fields := top
	if raw, has := top["error"]; has {
		var inner map[string]json.RawMessage
		if json.Unmarshal(raw, &inner) == nil {
			fields = inner
		} else {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				return "", "", text, true
			}
		}
	}
	code, typ = jsonScalar(fields["code"]), jsonScalar(fields["type"])
	message = jsonScalar(fields["message"])
	if message == "" {
		message = jsonScalar(fields["detail"])
	}
	if code == "" && typ == "" && message == "" {
		return "", "", "", false
	}
	return code, typ, message, true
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
