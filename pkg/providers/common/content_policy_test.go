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
