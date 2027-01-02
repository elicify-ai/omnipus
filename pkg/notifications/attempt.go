package notifications

import "time"

// ProviderAttempt is one finished provider attempt as the agent observed it
// (notifications spec §14.2): successes too, so an incident can end. It
// carries no raw provider text: ProviderSays is masked by the agent before
// the attempt is handed over (§15.1).
type ProviderAttempt struct {
	// ProviderID is the provider's id, for example "openrouter"; an attempt
	// without one is ignored.
	ProviderID string
	// OK is true for a successful attempt.
	OK bool
	// Class is the §14.1 failure class ("network", "api" or "unknown");
	// "" when OK.
	Class string
	// Reason is the §14.1 failure reason (FailureReason contract); "" when OK.
	Reason string
	// Code is the attempt's LLMError code: "quota_billing", "plan_used_up",
	// "rate_limited", "provider_auth_failed", "provider_error" or "network"; "" when OK.
	Code string
	// Status is the HTTP status of the provider's answer; 0 when there was
	// none (a connection failure, or an error event inside a 200 stream).
	Status int
	// ChatID is the session the attempt ran in; distinct ids are the
	// entry's affected_chat_count.
	ChatID string
	// At is when the attempt finished.
	At time.Time
	// ProviderSays is the provider's own words, already masked; "" if none.
	ProviderSays string
}

// Failure classes and LLMError codes IncidentKindFor reads. They mirror
// providers.FailureClass* and the LLMError code enum; this package imports
// neither so that pkg/agent can import it.
const (
	attemptClassNetwork    = "network"
	attemptClassAPI        = "api"
	attemptCodeQuota       = "quota_billing"
	attemptCodePlanUsedUp  = "plan_used_up"
	attemptCodeRateLimited = "rate_limited"
	attemptCodeAuthFailed  = "provider_auth_failed"
	attemptCodeStreamError = "provider_error"
)

// IncidentKindFor is the one place that decides which §14.1 incident kind a
// failed attempt belongs to: provider_quota_exhausted (missing credit or a
// used-up plan), provider_rate_limited (any other 429), provider_error (408,
// 5xx, a rejected key, or an error event inside a 200 stream) or
// provider_unreachable (no answer at all). It returns ""
// for a successful attempt and for a failure that opens no incident, such
// as an ordinary request rejection.
func IncidentKindFor(a ProviderAttempt) string {
	if a.OK {
		return ""
	}
	switch {
	case a.Code == attemptCodeQuota, a.Code == attemptCodePlanUsedUp:
		return TypeProviderQuotaExhausted
	case a.Status == 429 || a.Code == attemptCodeRateLimited:
		return TypeProviderRateLimited
	case a.Status == 408 || a.Status >= 500:
		return TypeProviderError
	case a.Class == attemptClassNetwork:
		return TypeProviderUnreachable
	case a.Class == attemptClassAPI && a.Code == attemptCodeAuthFailed:
		return TypeProviderError
	case a.Class == attemptClassAPI && a.Status == 0 && a.Code == attemptCodeStreamError:
		return TypeProviderError
	}
	return ""
}
