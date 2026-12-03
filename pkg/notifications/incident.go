// incident.go — the §14.3 incident tracker: one in-memory state machine per
// gateway process, keyed by the entry's coalesce key — (kind, provider) for
// the provider kinds, the resource for resources_low / concurrency_reduced,
// and one key for the derived provider_connections_failing (D64, D71, D73,
// D74).
//
// The tracker is pure: it reads no store and writes no entry. Each input
// returns the IncidentActions the caller applies through the router (open,
// update, re-open, resolve, restored), so the state machine is testable on
// its own and the caller decides delivery. The only side effect here is the
// WARN line on every incident start and end (§14.3, R-LOG-4). The tracker
// never writes a chat line: each turn resolves its own line (R2-MAJ-010).
package notifications

import (
	"sort"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// IncidentReopenWindow is how long after resolving a failure of the same
// kind at the same provider re-opens the same entry instead of starting a new
// episode (§14.3).
const IncidentReopenWindow = 10 * time.Minute

// MaxListedCauses is the cap on provider_connections_failing's causes; the
// rest are counted in causes_omitted (R2-MAJ-004).
const MaxListedCauses = 10

// Resource names accepted by IncidentTracker.ResourceChanged (§14.3).
const (
	ResourceMemory      = "memory"
	ResourceDisk        = "disk"
	ResourceConcurrency = "concurrency"
)

// connectionsKey is the coalesce key of provider_connections_failing (§6).
const connectionsKey = "provider_connections"

// IncidentOp is what the caller must do with one action.
type IncidentOp string

const (
	// IncidentOpen creates a new entry (a new episode; pop-up per preferences).
	IncidentOpen IncidentOp = "open"
	// IncidentUpdate refreshes the open entry (no pop-up).
	IncidentUpdate IncidentOp = "update"
	// IncidentReopen re-opens the same, recently resolved entry (unread, no pop-up).
	IncidentReopen IncidentOp = "reopen"
	// IncidentResolve resolves the open entry.
	IncidentResolve IncidentOp = "resolve"
	// IncidentRestored creates a connection_restored entry.
	IncidentRestored IncidentOp = "restored"
)

// IncidentAction is one change the caller applies through the router.
type IncidentAction struct {
	Op                IncidentOp
	Kind              string
	Key               string
	ProviderID        string
	Reason            string
	AffectedChatCount int
	Causes            []IncidentCause
	CausesOmitted     int
	// Duration is how long the resolved incident lasted (restored entries).
	Duration time.Duration
	// Limit is concurrency_reduced's {n}.
	Limit int
	// Says is the provider's last words (provider_error / quota bodies).
	Says string
}

// incident is one tracked state machine.
type incident struct {
	kind, key, provider, reason string
	says                        string
	open                        bool
	opened, resolvedAt          time.Time
	chats                       map[string]struct{}
	attempts                    int
	limit                       int
	causes                      []IncidentCause
	causesOmitted               int
}

// IncidentTracker is the one §14.3 state machine of a gateway process.
type IncidentTracker struct {
	mu        sync.Mutex
	now       func() time.Time
	incidents map[string]*incident
}

// NewIncidentTracker returns an empty tracker. now is the clock (nil: the
// wall clock); tests drive the 10-minute window through it.
func NewIncidentTracker(now func() time.Time) *IncidentTracker {
	if now == nil {
		now = time.Now
	}
	return &IncidentTracker{now: now, incidents: map[string]*incident{}}
}

// IsIncidentKind reports whether kind is produced by the incident tracker
// as an open/resolve incident (connection_restored is not: it is a record).
func IsIncidentKind(kind string) bool {
	switch kind {
	case TypeProviderUnreachable, TypeProviderError, TypeProviderQuotaExhausted, TypeProviderRateLimited,
		TypeProviderConnectionsFailing, TypeResourcesLow, TypeConcurrencyReduced:
		return true
	}
	return false
}

// ProviderIncidentKey is the coalesce key of a provider kind at a provider
// (§6 catalogue "Coalesce key" column); "" for any other kind.
func ProviderIncidentKey(kind, providerID string) string {
	switch kind {
	case TypeProviderUnreachable:
		return "provider_unreachable:" + providerID
	case TypeProviderError:
		return "provider_error:" + providerID
	case TypeProviderQuotaExhausted:
		return "provider_quota:" + providerID
	case TypeProviderRateLimited:
		return "provider_rate:" + providerID
	}
	return ""
}

// resourceKindKey maps a resource to its kind and coalesce key.
func resourceKindKey(resource string) (kind, key string) {
	switch resource {
	case ResourceMemory:
		return TypeResourcesLow, "resources:memory"
	case ResourceDisk:
		return TypeResourcesLow, "resources:disk"
	case ResourceConcurrency:
		return TypeConcurrencyReduced, "concurrency"
	}
	return "", ""
}

// Seed marks every unresolved incident entry found in the store at start-up
// as open (§14.3 "gateway restart"): no pop-up and no new entry; it resolves
// on the next success.
func (t *IncidentTracker) Seed(open []OpenIncident) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, o := range open {
		if _, exists := t.incidents[o.CoalesceKey]; exists {
			continue
		}
		t.incidents[o.CoalesceKey] = &incident{
			kind: o.Kind, key: o.CoalesceKey, provider: o.ProviderID,
			open: true, opened: o.OpenedAt, chats: map[string]struct{}{},
		}
	}
}

// ProviderFailure is one observed failed attempt that raises an incident.
type ProviderFailure struct {
	// Kind is one of the four provider kinds (§14.1 "Kind per class").
	Kind       string
	ProviderID string
	// Reason is the §14.1 failure reason (FailureReason.yaml).
	Reason string
	// ChatID is the session the attempt ran in; distinct ids are the
	// entry's affected_chat_count.
	ChatID string
	// Says is the provider's own (masked, capped) words, "" if none.
	Says string
}

// ProviderFailed records one observed failure and returns the actions to
// apply. A kind other than the four provider kinds is ignored.
func (t *IncidentTracker) ProviderFailed(f ProviderFailure) []IncidentAction {
	key := ProviderIncidentKey(f.Kind, f.ProviderID)
	if key == "" || f.ProviderID == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := t.failLocked(f.Kind, key, f.ProviderID, f.Reason, f.ChatID)
	if inc := t.incidents[key]; inc != nil && f.Says != "" {
		inc.says = f.Says
		out[0].Says = f.Says
	}
	if f.Kind == TypeProviderUnreachable {
		out = append(out, t.derivedLocked()...)
	}
	return out
}

// ProviderSucceeded records a successful attempt at providerID (any model):
// every open incident at that provider resolves, with one
// connection_restored record, and the derived incident is re-evaluated.
func (t *IncidentTracker) ProviderSucceeded(providerID string) []IncidentAction {
	if providerID == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []IncidentAction
	var longest time.Duration
	for _, key := range t.sortedKeysLocked() {
		inc := t.incidents[key]
		if !inc.open || inc.provider != providerID || ProviderIncidentKey(inc.kind, providerID) != key {
			continue
		}
		d := t.resolveLocked(inc)
		if d > longest {
			longest = d
		}
		out = append(out, IncidentAction{Op: IncidentResolve, Kind: inc.kind, Key: key, ProviderID: providerID})
	}
	if len(out) == 0 {
		return nil
	}
	out = append(out, IncidentAction{
		Op: IncidentRestored, Kind: TypeConnectionRestored, Key: "restored:" + providerID,
		ProviderID: providerID, Duration: longest,
	})
	return append(out, t.derivedLocked()...)
}

// ResourceChanged records a resource transition: active true opens (or
// updates) the resource's incident, false resolves it. limit is
// concurrency_reduced's {n}. Resources write no restored record.
func (t *IncidentTracker) ResourceChanged(resource string, active bool, limit int) []IncidentAction {
	kind, key := resourceKindKey(resource)
	if key == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	inc := t.incidents[key]
	if !active {
		if inc == nil || !inc.open {
			return nil
		}
		t.resolveLocked(inc)
		return []IncidentAction{{Op: IncidentResolve, Kind: kind, Key: key}}
	}
	out := t.failLocked(kind, key, "", "", "")
	t.incidents[key].limit = limit
	for i := range out {
		out[i].Limit = limit
	}
	return out
}

// failLocked opens, re-opens or updates one incident.
func (t *IncidentTracker) failLocked(kind, key, providerID, reason, chatID string) []IncidentAction {
	now := t.now()
	inc := t.incidents[key]
	if inc != nil && inc.open {
		inc.attempts++
		if reason != "" {
			inc.reason = reason
		}
		if chatID != "" {
			inc.chats[chatID] = struct{}{}
		}
		return []IncidentAction{t.actionLocked(IncidentUpdate, inc)}
	}
	op := IncidentOpen
	if inc != nil && !inc.resolvedAt.IsZero() && now.Sub(inc.resolvedAt) <= IncidentReopenWindow {
		op = IncidentReopen
	}
	inc = &incident{
		kind: kind, key: key, provider: providerID, reason: reason,
		open: true, opened: now, chats: map[string]struct{}{}, attempts: 1,
	}
	if chatID != "" {
		inc.chats[chatID] = struct{}{}
	}
	t.incidents[key] = inc
	fields := map[string]any{"kind": kind, "provider": providerID, "reason": reason, "episode": string(op)}
	if res := resourceOfKey(key); res != "" {
		fields = map[string]any{"kind": kind, "resource": res}
	}
	logger.WarnCF("notifications", incidentLogLine(kind, true), fields)
	return []IncidentAction{t.actionLocked(op, inc)}
}

// resolveLocked closes inc, logs the end line and returns its duration.
func (t *IncidentTracker) resolveLocked(inc *incident) time.Duration {
	now := t.now()
	d := now.Sub(inc.opened)
	inc.open, inc.resolvedAt = false, now
	fields := map[string]any{
		"kind": inc.kind, "provider": inc.provider, "duration_ms": d.Milliseconds(),
		"attempts": inc.attempts, "affected_chat_count": len(inc.chats),
	}
	if res := resourceOfKey(inc.key); res != "" {
		fields = map[string]any{"kind": inc.kind, "resource": res, "duration_ms": d.Milliseconds()}
	}
	logger.WarnCF("notifications", incidentLogLine(inc.kind, false), fields)
	return d
}

// derivedLocked re-evaluates provider_connections_failing: open while at
// least two distinct providers have an open provider_unreachable incident,
// with up to MaxListedCauses causes (earliest incident first, then provider
// id) and the rest counted; resolved with a restored record below two.
func (t *IncidentTracker) derivedLocked() []IncidentAction {
	var failing []*incident
	for _, inc := range t.incidents {
		if inc.open && inc.kind == TypeProviderUnreachable {
			failing = append(failing, inc)
		}
	}
	sort.Slice(failing, func(i, j int) bool {
		if !failing[i].opened.Equal(failing[j].opened) {
			return failing[i].opened.Before(failing[j].opened)
		}
		return failing[i].provider < failing[j].provider
	})
	derived := t.incidents[connectionsKey]
	if len(failing) < 2 {
		if derived == nil || !derived.open {
			return nil
		}
		d := t.resolveLocked(derived)
		return []IncidentAction{
			{Op: IncidentResolve, Kind: TypeProviderConnectionsFailing, Key: connectionsKey},
			{Op: IncidentRestored, Kind: TypeConnectionRestored, Key: "restored:" + connectionsKey, Duration: d},
		}
	}
	causes := make([]IncidentCause, 0, MaxListedCauses)
	for _, inc := range failing {
		if len(causes) == MaxListedCauses {
			break
		}
		reason := inc.reason
		if reason == "" {
			// A seeded incident (§14.3 restart) carries no observed reason.
			reason = "unknown"
		}
		causes = append(causes, IncidentCause{Provider: inc.provider, Reason: reason})
	}
	omitted := len(failing) - len(causes)
	if derived != nil && derived.open {
		if causesEqual(derived.causes, causes) && derived.causesOmitted == omitted {
			return nil
		}
		derived.causes, derived.causesOmitted = causes, omitted
		return []IncidentAction{t.actionLocked(IncidentUpdate, derived)}
	}
	out := t.failLocked(TypeProviderConnectionsFailing, connectionsKey, "", "", "")
	derived = t.incidents[connectionsKey]
	derived.causes, derived.causesOmitted = causes, omitted
	out[0].Causes, out[0].CausesOmitted = causes, omitted
	return out
}

// actionLocked describes inc's current state as one action.
func (t *IncidentTracker) actionLocked(op IncidentOp, inc *incident) IncidentAction {
	return IncidentAction{
		Op: op, Kind: inc.kind, Key: inc.key, ProviderID: inc.provider, Reason: inc.reason,
		AffectedChatCount: len(inc.chats), Causes: inc.causes, CausesOmitted: inc.causesOmitted,
		Limit: inc.limit, Says: inc.says,
	}
}

// sortedKeysLocked returns the tracked keys in a stable order.
func (t *IncidentTracker) sortedKeysLocked() []string {
	keys := make([]string, 0, len(t.incidents))
	for k := range t.incidents {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// resourceOfKey returns the resource whose incident has coalesce key key, or
// "" for a provider incident. A resource incident's start and end WARN lines
// carry kind and resource (plus the duration at the end) in place of the
// provider fields (D73/D74, Chief Architect 2026-12-02 21:40Z).
func resourceOfKey(key string) string {
	for _, res := range []string{ResourceMemory, ResourceDisk, ResourceConcurrency} {
		if _, k := resourceKindKey(res); k == key {
			return res
		}
	}
	return ""
}

// incidentLogLine is the WARN message of an incident's start or end: the
// §14.3 "provider incident started" / "provider incident ended" lines for
// the provider kinds, and the same lines named "resource" for the resource
// kinds.
func incidentLogLine(kind string, started bool) string {
	resource := kind == TypeResourcesLow || kind == TypeConcurrencyReduced
	switch {
	case resource && started:
		return "resource incident started"
	case resource:
		return "resource incident ended"
	case started:
		return "provider incident started"
	}
	return "provider incident ended"
}

func causesEqual(a, b []IncidentCause) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// sortOpenIncidents orders seeds earliest first, then by key.
func sortOpenIncidents(in []OpenIncident) {
	sort.Slice(in, func(i, j int) bool {
		if !in[i].OpenedAt.Equal(in[j].OpenedAt) {
			return in[i].OpenedAt.Before(in[j].OpenedAt)
		}
		return in[i].CoalesceKey < in[j].CoalesceKey
	})
}
