// incident.go — the §14.3 incident tracker: one in-memory state machine per
// gateway process, keyed by the entry's coalesce key: (kind, provider) for
// the provider kinds, the resource for resources_low and concurrency_reduced,
// and one key for the derived provider_connections_failing (D64, D71, D73,
// D74).
//
// The tracker reads no store and writes no entry. Each input returns the
// IncidentActions the caller applies through the router (open, update,
// re-open, resolve, restored), so the state machine can be tested on its own
// and the caller decides delivery. Its only side effect is the WARN line on
// every incident start and end (§14.3, FR-L2-7, R-LOG-4). It never writes a
// chat line: each turn resolves its own line (FR-L2-4).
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
// rest are counted in causes_omitted (§7.1).
const MaxListedCauses = 10

// Resource names accepted by IncidentTracker.ResourceChanged (§14.3).
const (
	ResourceMemory      = "memory"
	ResourceDisk        = "disk"
	ResourceConcurrency = "concurrency"
)

// Coalesce keys of the derived and resource incidents (§6).
const (
	ConnectionsIncidentKey = "provider_connections"
	MemoryIncidentKey      = "resources:memory"
	DiskIncidentKey        = "resources:disk"
	ConcurrencyIncidentKey = "concurrency"
)

// Incident log lines (§14.3; FR-L2-7 for the resource kinds).
const (
	LogProviderIncidentStarted = "provider incident started"
	LogProviderIncidentEnded   = "provider incident ended"
	LogResourceIncidentStarted = "resource incident started"
	LogResourceIncidentEnded   = "resource incident ended"
)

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
	Op   IncidentOp
	Kind string
	Key  string
	// ProviderID is the provider's id and Provider its display name; both
	// are empty for the resource kinds and the derived incident.
	ProviderID        string
	Provider          string
	Reason            string
	AffectedChatCount int
	// Causes name each failing provider by its display name (§7.1).
	Causes        []IncidentCause
	CausesOmitted int
	// Duration is how long the resolved incident lasted (restored entries).
	Duration time.Duration
	// Limit is concurrency_reduced's {n}.
	Limit int
	// Says is the provider's last words, already masked (provider_error and
	// provider_quota_exhausted bodies).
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
	mu          sync.Mutex
	now         func() time.Time
	displayName func(providerID string) string
	incidents   map[string]*incident
}

// NewIncidentTracker returns an empty tracker. now is the clock (nil: the
// wall clock); tests drive the 10-minute window through it. displayName maps
// a provider id to the name people see (nil: the id itself); the gateway
// passes providers.DisplayName.
func NewIncidentTracker(now func() time.Time, displayName func(string) string) *IncidentTracker {
	if now == nil {
		now = time.Now
	}
	if displayName == nil {
		displayName = func(id string) string { return id }
	}
	return &IncidentTracker{now: now, displayName: displayName, incidents: map[string]*incident{}}
}

// IsIncidentKind reports whether kind is opened and resolved by the incident
// tracker (connection_restored is not: it is a record).
func IsIncidentKind(kind string) bool {
	switch kind {
	case TypeProviderUnreachable, TypeProviderError, TypeProviderQuotaExhausted, TypeProviderRateLimited,
		TypeProviderConnectionsFailing, TypeResourcesLow, TypeConcurrencyReduced:
		return true
	}
	return false
}

// ProviderIncidentKey is the coalesce key of a provider kind at a provider
// (§6 "Coalesce key" column); "" for any other kind.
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
		return TypeResourcesLow, MemoryIncidentKey
	case ResourceDisk:
		return TypeResourcesLow, DiskIncidentKey
	case ResourceConcurrency:
		return TypeConcurrencyReduced, ConcurrencyIncidentKey
	}
	return "", ""
}

// resourceOfKey returns the resource whose incident has coalesce key key, or
// "" for any other incident.
func resourceOfKey(key string) string {
	switch key {
	case MemoryIncidentKey:
		return ResourceMemory
	case DiskIncidentKey:
		return ResourceDisk
	case ConcurrencyIncidentKey:
		return ResourceConcurrency
	}
	return ""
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
	// Reason is the §14.1 failure reason (FailureReason contract).
	Reason string
	// ChatID is the session the attempt ran in; distinct ids are the
	// entry's affected_chat_count.
	ChatID string
	// Says is the provider's own words, already masked and capped; "" if none.
	Says string
}

// ProviderFailed records one observed failure and returns the actions to
// apply. A kind other than the four provider kinds, or a failure with no
// provider id, is ignored.
func (t *IncidentTracker) ProviderFailed(f ProviderFailure) []IncidentAction {
	key := ProviderIncidentKey(f.Kind, f.ProviderID)
	if key == "" || f.ProviderID == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := t.failLocked(f.Kind, key, f.ProviderID, f.Reason, f.ChatID)
	if f.Says != "" {
		t.incidents[key].says = f.Says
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
		if d := t.resolveLocked(inc); d > longest {
			longest = d
		}
		out = append(out, IncidentAction{
			Op: IncidentResolve, Kind: inc.kind, Key: key,
			ProviderID: providerID, Provider: t.displayName(providerID),
		})
	}
	if len(out) == 0 {
		return nil
	}
	out = append(out, IncidentAction{
		Op: IncidentRestored, Kind: TypeConnectionRestored, Key: "restored:" + providerID,
		ProviderID: providerID, Provider: t.displayName(providerID), Duration: longest,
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
	if !active {
		inc := t.incidents[key]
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

// MemoryState is one change of the measured memory state (D74), as the
// admission side reports it.
type MemoryState struct {
	// High is config.MemoryPressureHigh's verdict on a measured host.
	High bool
	// ConcurrencyReduced is true while the memory cap is the binding limit;
	// Limit is that cap.
	ConcurrencyReduced bool
	Limit              int
}

// MemoryChanged feeds one memory-state change: resources_low (memory) opens
// on pressure, concurrency_reduced while the memory cap binds (§14.3, D74).
func (t *IncidentTracker) MemoryChanged(s MemoryState) []IncidentAction {
	out := t.ResourceChanged(ResourceMemory, s.High, 0)
	return append(out, t.ResourceChanged(ResourceConcurrency, s.ConcurrencyReduced, s.Limit)...)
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
	if res := resourceOfKey(key); res != "" {
		logger.WarnCF("notifications", LogResourceIncidentStarted, map[string]any{"kind": kind, "resource": res})
	} else {
		logger.WarnCF("notifications", LogProviderIncidentStarted, map[string]any{
			"kind": kind, "provider": t.displayName(providerID), "provider_id": providerID,
			"reason": reason, "episode": string(op),
		})
	}
	return []IncidentAction{t.actionLocked(op, inc)}
}

// resolveLocked closes inc, logs the end line and returns its duration.
func (t *IncidentTracker) resolveLocked(inc *incident) time.Duration {
	now := t.now()
	d := now.Sub(inc.opened)
	inc.open, inc.resolvedAt = false, now
	duration := d.Round(time.Millisecond).String()
	if res := resourceOfKey(inc.key); res != "" {
		logger.WarnCF("notifications", LogResourceIncidentEnded,
			map[string]any{"kind": inc.kind, "resource": res, "duration": duration})
		return d
	}
	logger.WarnCF("notifications", LogProviderIncidentEnded, map[string]any{
		"kind": inc.kind, "provider": t.displayName(inc.provider), "provider_id": inc.provider,
		"duration": duration, "attempts": inc.attempts, "affected_chat_count": len(inc.chats),
	})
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
	derived := t.incidents[ConnectionsIncidentKey]
	if len(failing) < 2 {
		if derived == nil || !derived.open {
			return nil
		}
		d := t.resolveLocked(derived)
		return []IncidentAction{
			{Op: IncidentResolve, Kind: TypeProviderConnectionsFailing, Key: ConnectionsIncidentKey},
			{Op: IncidentRestored, Kind: TypeConnectionRestored, Key: "restored:" + ConnectionsIncidentKey, Duration: d},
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
		causes = append(causes, IncidentCause{Provider: t.displayName(inc.provider), Reason: reason})
	}
	omitted := len(failing) - len(causes)
	if derived != nil && derived.open {
		if causesEqual(derived.causes, causes) && derived.causesOmitted == omitted {
			return nil
		}
		derived.causes, derived.causesOmitted = causes, omitted
		return []IncidentAction{t.actionLocked(IncidentUpdate, derived)}
	}
	out := t.failLocked(TypeProviderConnectionsFailing, ConnectionsIncidentKey, "", "", "")
	derived = t.incidents[ConnectionsIncidentKey]
	derived.causes, derived.causesOmitted = causes, omitted
	out[0].Causes, out[0].CausesOmitted = causes, omitted
	return out
}

// actionLocked describes inc's current state as one action.
func (t *IncidentTracker) actionLocked(op IncidentOp, inc *incident) IncidentAction {
	a := IncidentAction{
		Op: op, Kind: inc.kind, Key: inc.key, ProviderID: inc.provider, Reason: inc.reason,
		AffectedChatCount: len(inc.chats), Causes: inc.causes, CausesOmitted: inc.causesOmitted,
		Limit: inc.limit, Says: inc.says,
	}
	if inc.provider != "" {
		a.Provider = t.displayName(inc.provider)
	}
	return a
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
