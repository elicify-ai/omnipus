package common

// plan_used_up.go — "the plan's usage limit is used up" (issue #2548), shared
// by routing (pkg/providers ClassifyError, and through it RetryCauseOf and
// FallbackChain.inPlaceRetry), the stream error kind table
// (StreamProviderError.Kind) and the user's message (pkg/agent
// translate_error CodePlanUsedUp). One rule, so the calls Omnipus makes and
// the sentence the person reads never disagree.
//
// A used-up plan is neither "too many requests right now" (waiting seconds
// does not help) nor missing credit (quota_billing: topping up is not the
// fix). The same model answers again only when the limit resets, often hours
// later, so it is asked once and not again.
//
// The rule:
//
//  1. A Retry-After of up to RetryAfterCeilingSeconds is an ordinary rate
//     limit, whatever the code or the text says.
//  2. Only an HTTP 429, or an error without a known status, can be one.
//  3. A documented code decides before any text.
//  4. Text counts only when it says that a usage limit (or a daily, weekly or
//     monthly limit) has been reached. "You exceeded your current quota" is
//     deliberately not in it: Google sends that sentence for a per-minute
//     limit, and OpenAI for missing credit (code insufficient_quota).

import (
	"encoding/json"
	"regexp"
	"strings"
)

// RetryAfterCeilingSeconds is the longest Retry-After that is waited for. A
// longer one is never an ordinary short limit.
const RetryAfterCeilingSeconds = 120

// planUsedUpCodes are the documented codes and types of a used-up plan,
// compared exactly (case-insensitive).
var planUsedUpCodes = map[string]bool{
	// Z.AI, all HTTP 429: 1308 "Usage limit reached for {number} {unit}",
	// 1310 "Weekly/Monthly Limit Exhausted", 1316 to 1321 "Usage limit reached
	// for the past 5 hours / 7 days" when extra usage is not available either.
	// https://docs.z.ai/api-reference/api-code
	"1308": true, "1310": true, "1316": true, "1317": true,
	"1318": true, "1319": true, "1320": true, "1321": true,
	// MiniMax: 2056 "usage limit exceeded" (5-hour window), 2067 "usage limit
	// reached and credit auto consumption is off".
	// https://platform.minimax.io/docs/api-reference/errorcode
	"2056": true, "2067": true,
	// ChatGPT subscription: not documented, it is what OpenAI's own Codex
	// client reads as "plan used up" (pkg/providers/images/chatgpt.go).
	"usage_limit_reached": true,
	// OpenAI: the usage limit OpenAI has assigned to the organization.
	// https://developers.openai.com/api/docs/guides/error-codes
	"organization_usage_limit_exceeded": true,
}

// codeInMessage is where the code stands on the Anthropic protocol, whose
// answers have no field for it (HTTP 429, type rate_limit_error):
//
//	Z.AI:    "[1308][Usage limit reached for 5 hour. Your limit will reset at ...][...]"
//	MiniMax: "Token Plan usage limit reached: Upgrade your Token Plan or
//	          purchase Credits for more usage. (2056)"
var codeInMessage = regexp.MustCompile(`^\s*\[(\d{4})\]|\((\d{4})\)\s*$`)

// usageLimitReached is the text rule. Matched on lower-cased text.
var usageLimitReached = regexp.MustCompile(
	// "usage limit reached", "the usage limit has been reached", "usage limit exceeded".
	`\busage limits?\s+(?:(?:has|have|is|was|been)\s+){0,2}(?:reached|exceeded|exhausted)\b` +
		// "you've hit your usage limit", "reached your weekly usage limit".
		`|\b(?:reached|hit|exceeded|exhausted)\s+(?:(?:your|the|its|this)\s+)?(?:[a-z0-9'-]+\s+){0,2}usage limits?\b` +
		// "weekly/monthly limit exhausted", "daily limit reached".
		`|\b(?:daily|weekly|monthly)\s+limit\s+(?:(?:has|is|was|been)\s+){0,2}(?:reached|exceeded|exhausted)\b`)

// shortWindow names a limit per second or per minute, which frees up by
// itself in moments.
var shortWindow = regexp.MustCompile(`\bper[ -](?:second|minute)\b|/\s*(?:sec|second|min|minute)\b|\b[rt]p[ms]\b`)

// IsPlanUsedUp reports whether a provider's HTTP answer says that the plan's
// usage limit is used up. Status 0 means no HTTP status is known;
// retryAfterSeconds is the parsed Retry-After header, 0 when there is none. A
// body that is not JSON is read as the message.
func IsPlanUsedUp(status int, body string, retryAfterSeconds int) bool {
	body = strings.TrimSpace(body)
	if !json.Valid([]byte(body)) {
		return planUsedUp(status, nil, body, retryAfterSeconds)
	}
	codes, message := errorEnvelopeFields(body)
	return planUsedUp(status, codes, message, retryAfterSeconds)
}

func planUsedUp(status int, codes []string, message string, retryAfterSeconds int) bool {
	if retryAfterSeconds > 0 && retryAfterSeconds <= RetryAfterCeilingSeconds {
		return false
	}
	if status != 0 && status != 429 {
		return false
	}
	if m := codeInMessage.FindStringSubmatch(message); m != nil && planUsedUpCodes[m[1]+m[2]] {
		return true
	}
	missingCredit := false
	for _, c := range codes {
		c = strings.ToLower(strings.TrimSpace(c))
		if planUsedUpCodes[c] {
			return true
		}
		missingCredit = missingCredit || namedBillingCodes[c]
	}
	if missingCredit {
		return false
	}
	message = strings.ToLower(message)
	return usageLimitReached.MatchString(message) && !shortWindow.MatchString(message)
}
