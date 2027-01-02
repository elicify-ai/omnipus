package common

import (
	"strconv"
	"strings"
)

// StreamErrorKind says what kind of failure a provider reported after its 200
// was committed. It decides retry and the words the person reads: a billing or
// auth failure must not be retried (every attempt is billed and fails the same
// way) nor shown as a network fault.
type StreamErrorKind int

const (
	// StreamErrorTransient: a server-side or upstream hiccup (server_error,
	// overloaded, timeout, 5xx, a dropped upstream). Safe to retry.
	StreamErrorTransient StreamErrorKind = iota
	// StreamErrorRateLimit: 429 / rate_limit. Left to the fallback chain.
	StreamErrorRateLimit
	// StreamErrorBilling: 402 / insufficient credit or quota.
	StreamErrorBilling
	// StreamErrorAuth: 401 / 403 / invalid or missing credentials.
	StreamErrorAuth
	// StreamErrorInvalidRequest: 400 / 422 / the provider rejects the request.
	StreamErrorInvalidRequest
	// StreamErrorContentPolicy: moderation / content policy.
	StreamErrorContentPolicy
	// StreamErrorOther: a code this table does not know. Not retried.
	StreamErrorOther
	// StreamErrorContextOverflow: the conversation is too long for the model
	// (context_length_exceeded, "maximum context length"). Recovered by
	// shortening the conversation, never by another model.
	StreamErrorContextOverflow
	// StreamErrorPlanUsedUp: the plan's usage limit is used up
	// (plan_used_up.go). Not retried: it lasts until the limit resets.
	StreamErrorPlanUsedUp
)

// Kind classifies the error by the used-up-plan rule (plan_used_up.go) and the
// content-policy rule (content_policy.go) first, then by the provider's own
// code, then by its message. An empty or generic code ("", "error",
// "incomplete_stream") is transient: nothing says otherwise.
//
// Order (review round 4): the status exceptions — a numeric 402, 429 or 5xx,
// and the named codes that mean the same (a billing quota code, a rate-limit
// code, a named server code) — keep their meaning before any policy
// evidence, as an HTTP 402/429/5xx does; then a documented policy code or
// type; then a refusal decision in the message; then everything else.
func (e *StreamProviderError) Kind() StreamErrorKind {
	code := strings.ToLower(strings.TrimSpace(e.Code))
	if code == "null" || code == "0" {
		code = "" // a JSON null that reached here as text, or a numeric 0, is an absent code
	}
	// The request was valid, so another attempt can succeed. Decided by code
	// alone: the message can quote another error, which can hold any word.
	if code == StreamCodeSchemaEnforcementFailed {
		return StreamErrorTransient
	}
	msg := strings.ToLower(e.Message)
	n, numErr := strconv.Atoi(code)
	numeric := numErr == nil
	// Before the status exceptions: a provider's own number such as Z.AI's
	// 1308 is not an HTTP status, although it is above 500. A stream error
	// carries no Retry-After.
	if planUsedUp(streamCodeStatus(code, n, numeric), []string{code, e.ErrorType}, e.Message, 0) {
		return StreamErrorPlanUsedUp
	}
	if k, ok := statusExceptionKind(code, n, numeric); ok {
		return k
	}
	if IsContentPolicyCode(code) || IsContentPolicyCode(e.ErrorType) || IsContentPolicyMessage(e.Message) {
		return StreamErrorContentPolicy
	}
	// A typed overflow (OpenRouter's error.error_type, e.g. on an
	// Anthropic-protocol stream whose own type is invalid_request_error) is
	// as authoritative as an overflow code.
	if IsContextOverflowCode(e.ErrorType) {
		return StreamErrorContextOverflow
	}
	if numeric {
		switch {
		case n == 401 || n == 403:
			return StreamErrorAuth
		case (n == 400 || n == 413 || n == 422) && IsContextOverflowMessage(e.Message):
			return StreamErrorContextOverflow
		case n == 400 || n == 404 || n == 413 || n == 422:
			return StreamErrorInvalidRequest
		case n == 408 || n == 409:
			return StreamErrorTransient
		}
	}
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(code, w) || strings.Contains(msg, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("insufficient_quota", "insufficient_credit", "insufficient credit", "billing", "payment required", "out of credit", "credit balance"):
		return StreamErrorBilling
	case has("invalid_api_key", "authentication", "unauthorized", "permission_denied", "permission_error", "invalid api key", "forbidden"):
		return StreamErrorAuth
	case has("rate_limit", "rate limit", "too many requests"):
		return StreamErrorRateLimit
	case IsContextOverflowCode(code) || IsContextOverflowMessage(e.Message):
		return StreamErrorContextOverflow
	case has("invalid_request", "invalid request", "unprocessable", "bad request", "context_length", "unsupported"):
		return StreamErrorInvalidRequest
	}
	switch code {
	case "", "error", "incomplete_stream":
		return StreamErrorTransient
	}
	if has("disconnected", "overloaded", "unavailable", "timed out", "timeout", "upstream", "internal server error", "temporarily") {
		return StreamErrorTransient
	}
	return StreamErrorOther
}

// namedServerCodes, namedBillingCodes and namedRateLimitCodes are the stream
// codes that name a status exception (5xx, 402, 429).
var (
	namedServerCodes = map[string]bool{
		"server_error": true, "internal_error": true, "api_error": true, "overloaded": true, "overloaded_error": true,
		"timeout": true, "upstream_error": true, "service_unavailable": true, "unavailable": true, "bad_gateway": true,
		"gateway_timeout": true, "provider_error": true,
	}
	namedBillingCodes   = map[string]bool{"insufficient_quota": true, "insufficient_credit": true, "insufficient_credits": true, "billing_error": true, "payment_required": true}
	namedRateLimitCodes = map[string]bool{"rate_limit_exceeded": true, "rate_limit_error": true, "rate_limited": true}
)

// IsServerFault reports whether the provider itself named a server fault in
// the stream: a numeric 408 or 5xx code, or a named server code. The provider
// answered, so the failure is a provider answer, not a broken connection. A
// stream that ended without such a code (an empty or generic code, an
// incomplete stream, a disconnect) is not one. Kind still files both as
// transient: the retry rules do not change.
func (e *StreamProviderError) IsServerFault() bool {
	if e == nil {
		return false
	}
	code := strings.ToLower(strings.TrimSpace(e.Code))
	if n, err := strconv.Atoi(code); err == nil {
		return n == 408 || n >= 500
	}
	return namedServerCodes[code]
}

// streamCodeStatus is the HTTP status a stream error's code stands for: the
// code itself when it is one, the status a named code means, else 0 (unknown).
func streamCodeStatus(code string, n int, numeric bool) int {
	switch {
	case numeric && n >= 400 && n <= 599:
		return n
	case namedBillingCodes[code]:
		return 402
	case namedRateLimitCodes[code]:
		return 429
	case namedServerCodes[code]:
		return 500
	}
	return 0
}

// statusExceptionKind reports the kind of a stream error whose code is a
// status exception: a numeric 402, 429 or 5xx, or a code that names one.
// These keep their meaning whatever the message says (content_policy.go,
// rule 3).
func statusExceptionKind(code string, n int, numeric bool) (StreamErrorKind, bool) {
	switch {
	case numeric && n == 402, namedBillingCodes[code]:
		return StreamErrorBilling, true
	case numeric && n == 429, namedRateLimitCodes[code]:
		return StreamErrorRateLimit, true
	case numeric && n >= 500, namedServerCodes[code]:
		return StreamErrorTransient, true
	}
	return 0, false
}
