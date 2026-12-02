// incident_observation.go — the agent side of the §14.3 incident tracker:
// every observed provider attempt (§14.2, call-started only) is reported to
// the gateway's tracker with its incident kind (§14.1 "Kind per class", D71),
// and every change of the measured memory state is reported for the D74
// resource kinds. The agent decides only the facts; the tracker (one per
// gateway process, pkg/notifications.IncidentTracker) decides the entries.
package agent

import (
	"sync"

	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// ProviderAttemptOutcome is one observed provider attempt as the incident
// tracker needs it. Kind is "" for a failure that raises no incident (a
// model-specific API condition, an unknown failure); a success has
// Succeeded true and no kind.
type ProviderAttemptOutcome struct {
	ProviderID string
	SessionID  string
	Succeeded  bool
	Kind       string
	Reason     string
	// Says is the provider's own words for the failure (capped), "" if none.
	Says string
}

// ProviderIncidentObserver receives every observed attempt outcome.
type ProviderIncidentObserver func(ProviderAttemptOutcome)

// SetProviderIncidentObserver installs the gateway's tracker feed; nil
// removes it. Safe to call at any time.
func (al *AgentLoop) SetProviderIncidentObserver(fn ProviderIncidentObserver) {
	if al == nil {
		return
	}
	if fn == nil {
		al.providerIncidentObserver.Store(nil)
		return
	}
	al.providerIncidentObserver.Store(&fn)
}

// reportIncidentOutcome reports one dispatched attempt (callStarted) to the
// tracker feed. A cancelled attempt is not observed (§14.1 "Not observed").
func (rt *agentLoopRunTurn) reportIncidentOutcome(providerID string, err error) {
	if rt == nil || rt.al == nil || providerID == "" {
		return
	}
	hook := rt.al.providerIncidentObserver.Load()
	if hook == nil {
		return
	}
	out := ProviderAttemptOutcome{ProviderID: providerID}
	if ts := rt.ts; ts != nil {
		out.SessionID = ts.transcriptSessionID
	}
	if err == nil {
		out.Succeeded = true
		(*hook)(out)
		return
	}
	kind, reason, observed := incidentKindFor(err)
	if !observed {
		return
	}
	out.Kind, out.Reason = kind, reason
	if says := observedRetryCause(err).says; says != "" {
		out.Says = capUTF8(says, attemptProviderSaysMaxBytes)
	}
	(*hook)(out)
}

// incidentKindFor maps a failed dispatched attempt to its incident kind
// (§14.1 "Kind per class", D71): network → provider_unreachable; api with
// code quota_billing → provider_quota_exhausted; a provider 429 →
// provider_rate_limited; an account-level 401/403 (provider_auth_failed),
// 408, 5xx or 529, or a provider error event → provider_error. Every
// model-specific API condition and an unknown failure raise no incident
// (kind ""). observed is false for a cancellation (no observation at all).
func incidentKindFor(err error) (kind, reason string, observed bool) {
	class, reason, ok := providers.ClassifyFailure(err)
	if !ok {
		return "", "", false
	}
	switch class {
	case providers.FailureClassNetwork:
		return notifications.TypeProviderUnreachable, reason, true
	case providers.FailureClassAPI:
		return apiIncidentKind(err), reason, true
	}
	return "", reason, true
}

// apiIncidentKind is the API half of incidentKindFor.
func apiIncidentKind(err error) string {
	pe := errorToProviderError(err)
	code := classifyByProviderError(pe, err.Error())
	status := 0
	if pe != nil {
		status = pe.Status
	}
	switch {
	case code == CodeQuotaBilling:
		return notifications.TypeProviderQuotaExhausted
	case status == 429:
		return notifications.TypeProviderRateLimited
	case code == CodeProviderAuthFailed:
		return notifications.TypeProviderError
	case status == 408 || status >= 500:
		return notifications.TypeProviderError
	case status == 0 && code == CodeProviderError:
		// A provider error event inside a 200 stream with a server-side code.
		return notifications.TypeProviderError
	}
	return ""
}

// MemoryState is one change of the measured memory state (D74).
type MemoryState struct {
	// High is config.MemoryPressureHigh's verdict on a measured host.
	High bool
	// ConcurrencyReduced is true while the memory cap is the binding limit
	// (applyMemoryCap); Limit is that cap.
	ConcurrencyReduced bool
	Limit              int
}

// MemoryStateObserver receives each change of MemoryState.
type MemoryStateObserver func(MemoryState)

var (
	memoryStateMu       sync.Mutex
	memoryStateObserver MemoryStateObserver
	memoryStateLast     *MemoryState
)

// SetMemoryStateObserver installs the gateway's resource feed (process-wide:
// memory is one host-wide measurement); nil removes it. The next measurement
// is reported even if unchanged, so a seeded open incident can resolve.
func SetMemoryStateObserver(fn MemoryStateObserver) {
	memoryStateMu.Lock()
	defer memoryStateMu.Unlock()
	memoryStateObserver = fn
	memoryStateLast = nil
}

// reportMemoryState reports a change of the measured memory state. Hosts
// that cannot measure memory never report (D74: no memory kinds there; the
// Settings → Performance line covers them). Admission calls this on every
// decision, so only a change is passed on — never a sample per call.
func reportMemoryState(high, measured, binding bool, limit int) {
	if !measured {
		return
	}
	state := MemoryState{High: high, ConcurrencyReduced: binding}
	if binding {
		state.Limit = limit
	}
	memoryStateMu.Lock()
	defer memoryStateMu.Unlock()
	fn := memoryStateObserver
	if fn == nil || (memoryStateLast != nil && *memoryStateLast == state) {
		return
	}
	memoryStateLast = &state
	// Called under the lock so two changes can never arrive inverted; the
	// gateway's observer only enqueues (it never blocks admission).
	fn(state)
}

// IncidentReasonWords are the §13.2 {reason} words of a network failure
// reason, used by the centre titles (§13.6); "" for a reason that never
// fills {reason}.
func IncidentReasonWords(reason string) string {
	return networkReasonWords[reason]
}
