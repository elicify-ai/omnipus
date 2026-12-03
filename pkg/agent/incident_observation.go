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

// incidentTrackerHolder creates the loop's tracker on first use, so every
// construction path of an AgentLoop has one without a constructor change.
type incidentTrackerHolder struct {
	once    sync.Once
	tracker *notifications.IncidentTracker
}

// IncidentTracker returns the loop's §14.3 incident tracker: one per agent
// loop, which is one per gateway process. The agent feeds it every observed
// provider attempt; the gateway seeds it at start-up and feeds it the
// resource transitions (D73, D74).
func (al *AgentLoop) IncidentTracker() *notifications.IncidentTracker {
	if al == nil {
		return nil
	}
	al.incidents.once.Do(func() { al.incidents.tracker = notifications.NewIncidentTracker(nil) })
	return al.incidents.tracker
}

// IncidentActionSink applies the tracker's actions (the gateway's centre
// router). It must not block: it is called on the turn's path.
type IncidentActionSink func([]notifications.IncidentAction)

// SetIncidentActionSink installs the sink for the actions the agent-fed
// observations produce; nil removes it. Without a sink the tracker still
// runs and logs its WARN lines; its entries are simply not delivered.
func (al *AgentLoop) SetIncidentActionSink(fn IncidentActionSink) {
	if al == nil {
		return
	}
	if fn == nil {
		al.incidentSink.Store(nil)
		return
	}
	al.incidentSink.Store(&fn)
}

// reportIncidentOutcome feeds one dispatched attempt (callStarted) to the
// tracker and hands the resulting actions to the sink. A cancelled attempt
// is not observed (§14.1 "Not observed"); a failure of no incident kind
// changes nothing.
func (rt *agentLoopRunTurn) reportIncidentOutcome(providerID string, err error) {
	if rt == nil || rt.al == nil {
		return
	}
	if providerID == "" && rt.ts != nil && rt.ts.agent != nil {
		// An unpinned primary answers for the agent's configured provider,
		// as callWithEffort names it.
		providerID = rt.ts.agent.PrimaryEffortProvider
	}
	if providerID == "" {
		// No provider identity to key an incident on (§14.3 keys by
		// provider); the §14.2 WARN line still records the attempt.
		return
	}
	tracker := rt.al.IncidentTracker()
	var actions []notifications.IncidentAction
	if err == nil {
		actions = tracker.ProviderSucceeded(providerID)
	} else {
		kind, reason, observed := incidentKindFor(err)
		if !observed || kind == "" {
			return
		}
		failure := notifications.ProviderFailure{Kind: kind, ProviderID: providerID, Reason: reason}
		if ts := rt.ts; ts != nil {
			failure.ChatID = ts.transcriptSessionID
		}
		if says := observedRetryCause(err).says; says != "" {
			failure.Says = capUTF8(says, attemptProviderSaysMaxBytes)
		}
		actions = tracker.ProviderFailed(failure)
	}
	if len(actions) == 0 {
		return
	}
	if sink := rt.al.incidentSink.Load(); sink != nil {
		(*sink)(actions)
	}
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
	// memoryStateGen counts installs, so a release removes only the
	// observer its own install put in place.
	memoryStateGen uint64
)

// SetMemoryStateObserver installs the gateway's resource feed (process-wide:
// memory is one host-wide measurement); nil removes it. The next measurement
// is reported even if unchanged, so a seeded open incident can resolve.
//
// release removes this observer only while it is still the installed one: a
// tracker that stops after a newer tracker installed its own observer must
// not remove the newer one. Calling release more than once is harmless.
func SetMemoryStateObserver(fn MemoryStateObserver) (release func()) {
	memoryStateMu.Lock()
	defer memoryStateMu.Unlock()
	memoryStateGen++
	gen := memoryStateGen
	memoryStateObserver = fn
	memoryStateLast = nil
	return func() {
		memoryStateMu.Lock()
		defer memoryStateMu.Unlock()
		if memoryStateGen != gen {
			return
		}
		memoryStateGen++
		memoryStateObserver = nil
		memoryStateLast = nil
	}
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
