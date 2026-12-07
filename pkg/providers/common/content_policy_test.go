package common

import "testing"

// One vocabulary for both classifiers (routing and the user's message): the
// structured code first, the provider's message second, never a word that
// happens to sit elsewhere in the body.
func TestContentPolicyRefusal_SharedVocabulary(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"error":{"code":"content_policy_violation","message":"rejected"}}`, true},
		{`{"error":{"code":"content_filter","message":"filtered"}}`, true},
		{`{"type":"error","error":{"type":"invalid_request_error","message":"Output blocked by content filtering policy"}}`, true},
		{`{"error":{"message":"Request blocked for safety reasons."}}`, true},
		{`content policy violation`, true},
		{`Your input was flagged by our moderation system.`, true},
		{`{"error":{"type":"invalid_request_error","message":"Invalid schema for function moderation"}}`, false},
		{`{"error":{"type":"invalid_request_error","message":"Unknown parameter: moderation"}}`, false},
		{`{"error":{"message":"Invalid request.","param":"tools[0].function.name","tool":"content_policy_check"}}`, false},
		{`{"error":{"code":400,"message":"Invalid value for 'safety_identifier'"}}`, false},
		{``, false},
	} {
		if got := IsContentPolicyRefusal(tc.body); got != tc.want {
			t.Errorf("IsContentPolicyRefusal(%s) = %v, want %v", tc.body, got, tc.want)
		}
	}
}

// Review round 3 (cr R3-1, sfh R3-2): an identifier is never refusal
// evidence. A tool, function or parameter name that contains a policy word
// (mcp_review_refusal, harmful_content_scan, content_policy_check), a
// structured code that only mentions one (invalid_safety_identifier), and a
// parseable JSON body with no code/type/message (whose other fields are
// never read as prose) are all ordinary rejections. Positive controls:
// OpenRouter's documented guardrail block and the known policy codes.
// Oracle: the review rows and the OpenRouter error documentation (403,
// "Request blocked by content filter: [LABEL]"), written before the change.
func TestContentPolicyRefusal_IdentifiersAreNotEvidence(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"error":{"code":403,"message":"Request blocked by content filter: [PII]"}}`, true},
		{`{"error":{"code":"content_policy_violation","message":"Request rejected: unauthorized content."}}`, true},
		// Review round 4: the structured list is the documented codes only;
		// OpenAI's moderation_blocked replaces the undocumented "moderation".
		{`{"error":{"code":"moderation_blocked","message":"flagged"}}`, true},
		{`{"error":{"type":"invalid_request_error","message":"Invalid schema for function 'mcp_review_refusal': additionalProperties must be false."}}`, false},
		{`{"error":{"type":"invalid_request_error","message":"Invalid schema for function 'harmful_content_scan': additionalProperties must be false."}}`, false},
		{`{"error":{"message":"Invalid schema for function content_policy_check"}}`, false},
		{`{"error":{"code":"invalid_safety_identifier","message":"Invalid value for safety_identifier."}}`, false},
		{`{"error":{"param":"content_policy_check"}}`, false},
		{`{"detail":{"loc":["body","tools",0,"refusal_handler"]}}`, false},
	} {
		if got := IsContentPolicyRefusal(tc.body); got != tc.want {
			t.Errorf("IsContentPolicyRefusal(%s) = %v, want %v", tc.body, got, tc.want)
		}
	}
	for _, tc := range []struct {
		code string
		want bool
	}{
		{"content_policy_violation", true},
		{"content_filter", true},
		{"moderation_blocked", true},
		{"moderation", false}, // review round 4: undocumented, so not evidence
		{"invalid_safety_identifier", false},
		{"unsafe_refusal_handler_name", false},
	} {
		if got := IsContentPolicyCode(tc.code); got != tc.want {
			t.Errorf("IsContentPolicyCode(%q) = %v, want %v", tc.code, got, tc.want)
		}
	}
}
