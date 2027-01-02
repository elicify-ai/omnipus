package providers

import (
	"context"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// Common patterns in Go HTTP error messages
var httpStatusPatterns = []*regexp.Regexp{
	regexp.MustCompile(`status[:\s]+(\d{3})`),
	regexp.MustCompile(`http[/\s]+\d*\.?\d*\s+(\d{3})`),
	// Third pattern requires a preceding error-context word (status, code, http, error, returned)
	// to avoid false positives on numbers like "context length 512" or "512 tokens remaining".
	regexp.MustCompile(`(?i)(?:status|code|http|error|returned)\s*:?\s*([3-5]\d{2})\b`),
}

// errorPattern defines a single pattern (string or regex) for error classification.
type errorPattern struct {
	substring string
	regex     *regexp.Regexp
}

func substr(s string) errorPattern { return errorPattern{substring: s} }
func rxp(r string) errorPattern    { return errorPattern{regex: regexp.MustCompile("(?i)" + r)} }

// Error patterns organized by FailoverReason, matching OpenClaw production (~40 patterns).
var (
	rateLimitPatterns = []errorPattern{
		rxp(`rate[_ ]limit`),
		substr("too many requests"),
		// No digit on either side: a port such as 42951 in a transport error is
		// not a status. Not \b, which would lose "HTTP429" and "error_429".
		rxp(`(?:^|\D)429(?:\D|$)`),
		substr("exceeded your current quota"),
		rxp(`exceeded.*quota`),
		rxp(`resource has been exhausted`),
		rxp(`resource.*exhausted`),
		substr("resource_exhausted"),
		substr("quota exceeded"),
		substr("usage limit"),
	}

	overloadedPatterns = []errorPattern{
		rxp(`overloaded_error`),
		rxp(`"type"\s*:\s*"overloaded_error"`),
		substr("overloaded"),
	}

	timeoutPatterns = []errorPattern{
		substr("timeout"),
		substr("timed out"),
		substr("deadline exceeded"),
		substr("context deadline exceeded"),
	}

	// connectionDropPatterns match transient transport/connection failures —
	// the upstream provider hung up or the socket died mid-stream. These are
	// NOT application-level rejections (4xx) and are NOT a clean end-of-stream
	// (io.EOF after a complete response). They are equivalent to a 5xx in that
	// the safe action is to retry the same request, so they are classified as
	// FailoverTimeout (the only reason the agent loop retries inline with
	// exponential backoff — pkg/agent/loop.go:4494).
	//
	// These are matched LAST among the message patterns (see classifyByMessage)
	// so that a genuinely-fatal classification (auth/format/context-overflow)
	// always wins when a message contains both a fatal phrase and a transport
	// phrase.
	//
	// IMPORTANT: only "unexpected EOF" is matched, never a bare "EOF". A clean
	// io.EOF marks normal stream completion and must not be treated as an error.
	//
	// HTTP/2 GOAWAY frames: Go's net/http emits two GOAWAY error strings.
	//   - "http2: server sent GOAWAY and closed the connection; ..." (GoAwayError.Error())
	//   - "http2: Transport received Server's graceful shutdown GOAWAY"
	// Neither is matched by the other substrings in this list, so they are
	// listed explicitly. Both indicate the upstream server reset the connection
	// and the request can be safely retried.
	connectionDropPatterns = []errorPattern{
		substr("http2: response body closed"),
		substr("http2: server sent goaway"),
		substr("http2: transport received server's graceful shutdown goaway"),
		substr("unexpected eof"),
		substr("connection reset by peer"),
		substr("broken pipe"),
		substr("stream error:"),
		substr("connection closed"),
		substr("use of closed network connection"),
		substr("server closed idle connection"),
		substr("read: connection timed out"),
		// Transport failures with no HTTP status (founder preview 2026-10-12): the
		// HTTP/2 connection died under the request, DNS or the route to the
		// provider was down. Transient: a retry is the right first move.
		substr("http2: client connection lost"),
		substr("no such host"),
		substr("connection refused"),
		substr("network is unreachable"),
		substr("streaming read error:"),
		substr("dial tcp"),
		substr("i/o timeout"),
		substr("tls handshake"),
	}

	// C-5 billing vocabulary (dataset D2) — exactly these four phrases.
	// Deliberately NOT here: `\b402\b` (status detection is classifyByStatus's
	// job — a "402" substring in unrelated text must not read as billing),
	// "credit balance" alone (matches rate-limit-adjacent prose), and
	// "plans & billing" (a substring of OpenAI's rate-limit quota prose:
	// "check your plan and billing details" is a RATE LIMIT, dataset D2's
	// B-2 negative row).
	billingPatterns = []errorPattern{
		substr("payment required"),
		substr("insufficient credits"),
		substr("insufficient balance"),
		substr("credit balance is too low"),
		substr("credit balance too low"),
	}

	authPatterns = []errorPattern{
		rxp(`invalid[_ ]?api[_ ]?key`),
		substr("incorrect api key"),
		substr("invalid token"),
		substr("authentication"),
		substr("re-authenticate"),
		substr("oauth token refresh failed"),
		substr("unauthorized"),
		substr("forbidden"),
		substr("access denied"),
		substr("expired"),
		substr("token has expired"),
		rxp(`\b401\b`),
		rxp(`\b403\b`),
		substr("no credentials found"),
		substr("no api key found"),
	}

	formatPatterns = []errorPattern{
		substr("string should match pattern"),
		substr("tool_use.id"),
		substr("tool_use_id"),
		substr("messages.1.content.1.tool_use.id"),
		substr("invalid request format"),
	}
	// contextOverflowPatterns are the routing-only overflow phrases. The
	// shared overflow codes and phrases (context_length_exceeded, "maximum
	// context length", "prompt is too long", ...) are matched as whole words
	// by common.IsContextOverflowMessage first (review round 5): an
	// identifier that contains one (lookup_context_length_exceeded) is an
	// ordinary rejection, not an overflow.
	contextOverflowPatterns = []errorPattern{
		substr("token limit"),
		substr("request too large"),
		// Vendor-specific patterns matching OpenClaw production classification.
		substr("invalidparameter"),                      // Azure/Qwen: total tokens exceed max
		substr("total tokens of image and text exceed"), // Azure multi-modal context limit
	}

	imageDimensionPatterns = []errorPattern{
		rxp(`image dimensions exceed max`),
	}

	imageSizePatterns = []errorPattern{
		rxp(`image exceeds.*mb`),
	}

	// Transient HTTP status codes that map to timeout (server-side failures).
	transientStatusCodes = map[int]bool{
		500: true, 502: true, 503: true,
		521: true, 522: true, 523: true, 524: true,
		529: true,
	}
)

// ClassifyError classifies an error into a FailoverError with reason.
// Returns nil if the error is not classifiable (unknown errors should not trigger fallback).
//
// Identity (C-16/MAJ-110): the returned FailoverError carries the caller's
// candidate provider/model when they are pinned, and — when a candidate field
// is empty (a legacy config with no pinned provider name) — the identity from
// a FailoverError already in err's own chain, because that is the attempt that
// actually failed. Without this harvest, the rebuilt FailoverError's empty
// Provider shadows the wrapped error's real identity in every errors.As walk
// (first match wins), and consumers like
// pkg/agent/task_run_loop.go::taskOperatorFixReason lose the provider name the
// operator-fix sentence must name.
func ClassifyError(err error, provider, model string) *FailoverError {
	if err == nil {
		return nil
	}
	var route *ModelRouteUnavailableError
	if errors.As(err, &route) {
		return nil // pre-request refusal, never a provider failover decision
	}

	// SDK-backed adapters normally normalize at their boundary; also accept
	// wrapped SDK errors here so their structured status is never string-parsed.
	err = normalizeSDKError(err)

	// Harvest the attempt's own identity for any candidate field the caller
	// left empty. Never overwrites a pinned candidate identity.
	var innerFE *FailoverError
	if errors.As(err, &innerFE) {
		if provider == "" {
			provider = innerFE.Provider
		}
		if model == "" {
			model = innerFE.Model
		}
	}

	// Context cancellation: user abort, never fallback.
	if errors.Is(err, context.Canceled) {
		return nil
	}

	// Context deadline exceeded: treat as timeout, always fallback.
	if errors.Is(err, context.DeadlineExceeded) {
		return &FailoverError{
			Reason:   FailoverTimeout,
			Provider: provider,
			Model:    model,
			Wrapped:  err,
		}
	}

	// A refused tool call (ADR-087) is a deterministic content fault, never
	// a transient provider fault — it must never cool down the candidate or
	// trigger failover. This MUST run before any substring matching below:
	// ToolArgumentsError's Error() no longer quotes the refused argument
	// fragment (gate r1 M24: it is value-free), but its tool name and wrapped
	// text are still not a provider-health signal, and the fragment was once
	// attacker/model-controlled text that could coincidentally contain a
	// classifier keyword ("authentication", "timeout", "rate limit", "429",
	// "503", "overloaded", …). Classifying by content instead
	// of by type would spuriously cool down (or even fail over away from) a
	// perfectly healthy candidate for a fault that has nothing to do with
	// its health. Returning nil here makes ClassifyError return "not
	// classifiable" for it, which FallbackChain.Execute treats as
	// non-retriable/non-failoverable (see the "unclassified error" branch).
	var tae *common.ToolArgumentsError
	if errors.As(err, &tae) {
		return nil
	}
	if innerFE != nil && innerFE.Reason == FailoverBadModel {
		return &FailoverError{
			Reason: FailoverBadModel, Provider: provider, Model: model,
			Status: innerFE.Status, Wrapped: err,
		}
	}

	// A stall-aborted stream (founder decision 2026-09-14) is a transient
	// transport-class fault: the provider had a live connection and went
	// mute. Classified as FailoverTimeout so the agent loop's existing
	// inline retry (the only reason it retries inline) applies, exactly like
	// a connection drop. Checked before substring matching because the
	// sentinel's wording need not contain any classifier keyword.
	// A provider that ended its response with an error after the 200 was
	// committed (OpenRouter's mid-stream error chunk, issue #1278) failed
	// transiently: nothing it streamed is an answer, and no tool ran. Same
	// class as a dropped connection, so the same inline retry applies.
	// Issue #1664 (founder decision 2026-11-07 Q3 A): a stream that ended
	// with nothing in it is a failed attempt of the same class as a call
	// that never answered — FailoverTimeout, so a configured fallback model
	// is tried and the agent loop's silent-call attempt rule applies.
	// Checked before the StreamProviderError branch that carries it.
	if errors.Is(err, common.ErrEmptyStream) {
		return &FailoverError{Reason: FailoverTimeout, Provider: provider, Model: model, Wrapped: err}
	}
	var spe *common.StreamProviderError
	if errors.As(err, &spe) {
		reason := FailoverReason("")
		switch spe.Kind() {
		case common.StreamErrorTransient:
			reason = FailoverTimeout
		case common.StreamErrorRateLimit:
			reason = FailoverRateLimit
		case common.StreamErrorBilling:
			reason = FailoverBilling
		case common.StreamErrorPlanUsedUp:
			reason = FailoverPlanUsedUp
		case common.StreamErrorAuth:
			reason = FailoverAuth
		case common.StreamErrorInvalidRequest, common.StreamErrorContentPolicy:
			reason = FailoverFormat
		case common.StreamErrorContextOverflow:
			reason = FailoverContextOverflow
		}
		if reason == "" {
			return nil // a code nothing knows: not retried blindly
		}
		return &FailoverError{Reason: reason, Provider: provider, Model: model, Wrapped: err}
	}
	if errors.Is(err, common.ErrStreamStalled) {
		return &FailoverError{
			Reason:   FailoverTimeout,
			Provider: provider,
			Model:    model,
			Wrapped:  err,
		}
	}

	// A content-policy refusal is decided by its own evidence before any
	// status or incidental word (review round 3): OpenRouter sends its
	// guardrail block as HTTP 403, and a structured refusal code wins over an
	// auth word in its message. It is a request rejection (format) that
	// FailoverError.IsRetriable never routes around.
	var policyErr *common.ProviderError
	if errors.As(err, &policyErr) && policyErr.Status > 0 && common.IsContentPolicyRejection(policyErr.Status, policyErr.Body) {
		return &FailoverError{
			Reason: FailoverFormat, Provider: provider, Model: model,
			Status: policyErr.Status, Wrapped: err,
		}
	}

	// A structured wrong-model code is authoritative on400, before any
	// incidental prose (including a model name containing "expired"/"timeout"
	// or an attachment phrase). Status-specific auth/quota/5xx paths stay put.
	var boundary *common.ProviderError
	if errors.As(err, &boundary) && boundary.Status == 400 && common.StructuredErrorCode(boundary.Body) == "model_not_found" {
		return &FailoverError{
			Reason: FailoverBadModel, Provider: provider, Model: model,
			Status: boundary.Status, Wrapped: err,
		}
	}

	msg := strings.ToLower(err.Error())

	// Image dimension/size errors: a request rejection (format). Since the
	// founder ruling of 2026-12-04 a format rejection moves to the configured
	// fallback (FailoverError.IsRetriable), whose own image limits may accept
	// the request; it is never retried in place.
	if IsImageDimensionError(msg) || IsImageSizeError(msg) {
		return &FailoverError{
			Reason:   FailoverFormat,
			Provider: provider,
			Model:    model,
			Wrapped:  err,
		}
	}

	// §7.3: the routing classifier sees the REAL boundary status + body — a
	// *common.ProviderError in the chain carries them as FIELDS (dataset D2
	// drives errors through the real HandleErrorResponse boundary), with the
	// rendered message's "status=NNN" text as the lossy fallback for errors
	// that never crossed an HTTP boundary.
	var status int
	body := msg
	var cpe *common.ProviderError
	if errors.As(err, &cpe) && cpe.Status > 0 {
		status = cpe.Status
		body = strings.ToLower(cpe.Body)
	} else {
		status = extractHTTPStatus(msg)
	}

	// A used-up plan (issue #2548), before billing and the rate limit: Z.AI's
	// codes 1316 and 1317 also say "insufficient balance", and the 429 alone
	// would call it an ordinary rate limit and retry it.
	if common.IsPlanUsedUp(status, body, retryAfterOf(err)) {
		return &FailoverError{
			Reason:   FailoverPlanUsedUp,
			Provider: provider,
			Model:    model,
			Status:   status,
			Wrapped:  err,
		}
	}

	// Try HTTP status classification.
	// For status 400, message patterns take priority because 400 can represent
	// both "bad request format" and "context overflow" depending on the provider.
	if status > 0 {
		// C-5 on the 429 path, BEFORE the rate-limit short-circuit: a
		// structured insufficient_quota / C-5-phrase quota exhaustion is
		// BILLING even on a 429 (dataset D2 row "429 structured
		// insufficient_quota"), while rate-limit quota prose must stay
		// rate_limit. Never on ≥500.
		if status == 429 && matchesBilling(body, status) {
			return &FailoverError{
				Reason:   FailoverBilling,
				Provider: provider,
				Model:    model,
				Status:   status,
				Wrapped:  err,
			}
		}
		if status == 400 {
			// Check message patterns before default to FailoverFormat for 400.
			if reason := classifyByMessage(body, status); reason != "" {
				return &FailoverError{
					Reason:   reason,
					Provider: provider,
					Model:    model,
					Status:   status,
					Wrapped:  err,
				}
			}
			if IsBadModelError(status, body, model) {
				return &FailoverError{
					Reason: FailoverBadModel, Provider: provider, Model: model,
					Status: status, Wrapped: err,
				}
			}
		}
		if reason := classifyByStatus(status); reason != "" {
			return &FailoverError{
				Reason:   reason,
				Provider: provider,
				Model:    model,
				Status:   status,
				Wrapped:  err,
			}
		}
	}

	// Message pattern matching (priority order from OpenClaw).
	if reason := classifyByMessage(msg, status); reason != "" {
		return &FailoverError{
			Reason:   reason,
			Provider: provider,
			Model:    model,
			Wrapped:  err,
		}
	}

	// A dropped connection on the send path (6b U3a): checked by type, after
	// every message pattern so a fatal phrase still wins. Same class as a
	// connection reset.
	if isDroppedSendConnection(err) {
		return &FailoverError{
			Reason:   FailoverTimeout,
			Provider: provider,
			Model:    model,
			Wrapped:  err,
		}
	}

	return nil
}

// classifyByStatus maps HTTP status codes to FailoverReason.
func classifyByStatus(status int) FailoverReason {
	switch {
	case status == 401 || status == 403:
		return FailoverAuth
	case status == 402:
		return FailoverBilling
	case status == 408:
		return FailoverTimeout
	case status == 429:
		return FailoverRateLimit
	case status == 400:
		return FailoverFormat
	case status == 404:
		// D12: a 404 (a retired model, a not-found model) routes FailoverUnknown —
		// retriable, so the configured Fallback model answers (dataset D2: the
		// routing side never reads a model_retired verdict; retirement is a
		// user-side copy concern only).
		return FailoverUnknown
	case transientStatusCodes[status]:
		return FailoverTimeout
	}
	return ""
}

// classifyByMessage matches error messages against patterns.
// Priority order matters (from OpenClaw classifyFailoverReason) — and per
// §7.3 the C-5 billing check precedes the rate-limit patterns: a quota
// EXHAUSTION must never be misread as a rate limit just because the same
// sentence also says "quota".
func classifyByMessage(msg string, status int) FailoverReason {
	// status threads the real boundary status (0 when the error never
	// crossed an HTTP boundary) into the C-5 gate — matchesBilling's ≥500
	// veto is only correct when it sees the TRUE status. Gate finding F4:
	// the catch-all used to pass 0, so billing vocabulary riding a 504/501
	// body misclassified as billing; the "never on ≥500" invariant is the
	// point of the veto.
	if matchesBilling(msg, status) {
		return FailoverBilling
	}
	if matchesAny(msg, rateLimitPatterns) {
		return FailoverRateLimit
	}
	if matchesAny(msg, overloadedPatterns) {
		return FailoverRateLimit // Overloaded treated as rate_limit
	}
	// NO second billingPatterns check here. It used to sit un-gated after
	// matchesBilling and re-match the C-5 vocabulary regardless of status —
	// the exact hole gate finding F4 closed (billing on a 504/501/505 body).
	// matchesBilling above owns the billing verdict, veto included; the C-5
	// invariant is billing vocabulary on 4xx only, never 5xx.
	if matchesAny(msg, timeoutPatterns) {
		return FailoverTimeout
	}
	if matchesAny(msg, authPatterns) {
		return FailoverAuth
	}
	if matchesAny(msg, formatPatterns) {
		return FailoverFormat
	}
	if common.IsContextOverflowMessage(msg) || matchesAny(msg, contextOverflowPatterns) {
		return FailoverContextOverflow
	}
	// Transient connection drops (mid-stream disconnects) are retried inline like
	// timeouts. Checked LAST among the message patterns so that any genuinely-fatal
	// classification (auth, bad-request format, context overflow) wins when a message
	// happens to contain both a fatal phrase and a transport-drop phrase
	// (e.g. "context_length_exceeded ... connection closed"). It remains after
	// rate-limit/overloaded/billing/timeout, which is correct — those are also
	// retriable or more specific. 4xx status codes are already resolved by
	// extractHTTPStatus before this function runs.
	if matchesAny(msg, connectionDropPatterns) {
		return FailoverTimeout
	}
	return ""
}

// extractHTTPStatus extracts an HTTP status code from an error message.
// Looks for patterns like "status: 429", "status 429", "http/1.1 429", "http 429", or standalone "429".
func extractHTTPStatus(msg string) int {
	for _, p := range httpStatusPatterns {
		if m := p.FindStringSubmatch(msg); len(m) > 1 {
			return parseDigits(m[1])
		}
	}
	return 0
}

// matchesBilling reports the C-5 billing verdict (dataset D2): an explicit
// 402 status, the structured insufficient_quota error code, or a C-5
// vocabulary phrase in the body — 4xx-only, never on a ≥500 status.
func matchesBilling(body string, status int) bool {
	if status >= 500 {
		return false
	}
	if status == 402 {
		return true
	}
	if common.StructuredErrorCode(body) == "insufficient_quota" {
		return true
	}
	return matchesAny(body, billingPatterns)
}

// IsImageDimensionError returns true if the message indicates an image dimension error.
func IsImageDimensionError(msg string) bool {
	return matchesAny(msg, imageDimensionPatterns)
}

// IsImageSizeError returns true if the message indicates an image file size error.
func IsImageSizeError(msg string) bool {
	return matchesAny(msg, imageSizePatterns)
}

// matchesAny checks if msg matches any of the patterns.
func matchesAny(msg string, patterns []errorPattern) bool {
	for _, p := range patterns {
		if p.regex != nil {
			if p.regex.MatchString(msg) {
				return true
			}
		} else if p.substring != "" {
			if strings.Contains(msg, p.substring) {
				return true
			}
		}
	}
	return false
}

// parseDigits converts a string of digits to an int.
func parseDigits(s string) int {
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}

// IsTransportFailure reports whether err reads as a transport failure between
// us and the provider (a dropped or unreachable connection): the ONE vocabulary
// the classifier's retry decision, the agent loop's inline retry and the
// translator's wording all share (connectionDropPatterns).
//
// It also accepts a dropped connection on the send path by type
// (isDroppedSendConnection), which no message pattern may match.
func IsTransportFailure(err error) bool {
	if err == nil {
		return false
	}
	return isDroppedSendConnection(err) ||
		matchesAny(strings.ToLower(err.Error()), connectionDropPatterns)
}

// isDroppedSendConnection reports a provider that accepted the connection and
// closed it before any HTTP response: the HTTP client's *url.Error wrapping
// io.EOF or io.ErrUnexpectedEOF (rendered as `Post "...": EOF`). The check is
// typed and scoped to the send error on purpose: a bare "EOF" message pattern
// would also match a clean io.EOF (normal stream completion) and the letters
// "eof" inside unrelated words.
func isDroppedSendConnection(err error) bool {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return false
	}
	return errors.Is(ue.Err, io.EOF) || errors.Is(ue.Err, io.ErrUnexpectedEOF)
}
