package providers

import (
	"math"
	"sync"
	"time"
)

const (
	defaultFailureWindow = 24 * time.Hour
)

// CooldownTracker manages per-provider cooldown state for the fallback chain.
// Thread-safe via sync.RWMutex. In-memory only (resets on restart).
type CooldownTracker struct {
	mu            sync.RWMutex
	entries       map[string]*cooldownEntry
	failureWindow time.Duration
	nowFunc       func() time.Time // for testing
}

type cooldownEntry struct {
	ErrorCount     int
	FailureCounts  map[FailoverReason]int
	CooldownEnd    time.Time      // standard cooldown expiry
	DisabledUntil  time.Time      // billing-specific disable expiry
	DisabledReason FailoverReason // reason for disable (billing)
	LastFailure    time.Time
}

// NewCooldownTracker creates a tracker with default 24h failure window.
func NewCooldownTracker() *CooldownTracker {
	return &CooldownTracker{
		entries:       make(map[string]*cooldownEntry),
		failureWindow: defaultFailureWindow,
		nowFunc:       time.Now,
	}
}

// MarkFailure records a failure for a provider and sets appropriate cooldown.
// Resets error counts if last failure was more than failureWindow ago.
// An error that lands while this provider+model's pause is already running
// changes nothing (#2515 rule 1) — see markFailure.
func (ct *CooldownTracker) MarkFailure(provider string, reason FailoverReason) {
	ct.markFailure(provider, reason, false)
}

// MarkFailureCause is MarkFailure with the retry cause the chain already
// computed (RetryCauseOf; FallbackChain.Execute is its caller). A lost or
// impossible connection (RetryCauseNetwork) is the machine's outage, not the
// model's failure: it arms a 1-minute pause and leaves every counter — error
// count, per-reason counts, last-failure time — exactly as it was (#2515
// rule 2), so a shared outage can no longer step a healthy model up the
// curve to a one-hour pause. Every other cause counts like MarkFailure.
func (ct *CooldownTracker) MarkFailureCause(provider string, reason FailoverReason, cause string) {
	ct.markFailure(provider, reason, cause == RetryCauseNetwork)
}

// markFailure is the one write path behind MarkFailure and MarkFailureCause;
// connectionLoss marks a failure traced to this machine's connection
// (RetryCauseNetwork) rather than to the model.
func (ct *CooldownTracker) markFailure(provider string, reason FailoverReason, connectionLoss bool) {
	ct.mu.Lock()
	defer ct.mu.Unlock()

	now := ct.nowFunc()
	entry := ct.getOrCreate(provider)

	// #2515 rule 1: while this provider+model's pause is already running, an
	// arriving error changes nothing — not the error count, not the pause
	// end, not the per-reason counts, not LastFailure. Several agents' calls
	// are in flight together and fail together during one outage; the first
	// failure of a pause speaks, the rest are the same outage arriving
	// again. "Running" is IsAvailable's own test: now strictly before
	// CooldownEnd — at the exact end the pause is over and the failure
	// counts (the billing-curve C-7 test leans on that boundary).
	if !entry.CooldownEnd.IsZero() && now.Before(entry.CooldownEnd) {
		return
	}

	// #2515 rule 2: a connection loss pauses the model for one minute and
	// touches no counter. The 24h window reset below belongs to the counting
	// path, so a connection loss can neither raise the count nor reset it,
	// and LastFailure keeps its earlier value.
	if connectionLoss {
		entry.CooldownEnd = now.Add(time.Minute)
		return
	}

	// 24h failure window reset: if no failure in failureWindow, reset counters.
	if !entry.LastFailure.IsZero() && now.Sub(entry.LastFailure) > ct.failureWindow {
		entry.ErrorCount = 0
		entry.FailureCounts = make(map[FailoverReason]int)
	}

	entry.ErrorCount++
	entry.FailureCounts[reason]++
	entry.LastFailure = now

	// C-7/D2: ONE curve for every retriable reason — billing takes the
	// standard curve like any other retriable failure. The former
	// billing-specific 5h→24h lockout is deleted outright (fields below stay
	// struct members as never-set zeros; the C-7 RED pack reads their zero
	// state).
	entry.CooldownEnd = now.Add(calculateStandardCooldown(entry.ErrorCount))
}

// MarkSuccess resets all counters and cooldowns for a provider.
func (ct *CooldownTracker) MarkSuccess(provider string) {
	ct.mu.Lock()
	defer ct.mu.Unlock()

	entry := ct.entries[provider]
	if entry == nil {
		return
	}

	entry.ErrorCount = 0
	entry.FailureCounts = make(map[FailoverReason]int)
	entry.CooldownEnd = time.Time{}
	entry.DisabledUntil = time.Time{}
	entry.DisabledReason = ""
}

// IsAvailable returns true if the provider is not in cooldown or disabled.
func (ct *CooldownTracker) IsAvailable(provider string) bool {
	ct.mu.RLock()
	defer ct.mu.RUnlock()

	entry := ct.entries[provider]
	if entry == nil {
		return true
	}

	now := ct.nowFunc()

	// Billing disable takes precedence (longer cooldown).
	if !entry.DisabledUntil.IsZero() && now.Before(entry.DisabledUntil) {
		return false
	}

	// Standard cooldown.
	if !entry.CooldownEnd.IsZero() && now.Before(entry.CooldownEnd) {
		return false
	}

	return true
}

// CooldownRemaining returns how long until the provider becomes available.
// Returns 0 if already available.
func (ct *CooldownTracker) CooldownRemaining(provider string) time.Duration {
	ct.mu.RLock()
	defer ct.mu.RUnlock()

	entry := ct.entries[provider]
	if entry == nil {
		return 0
	}

	now := ct.nowFunc()
	var remaining time.Duration

	if !entry.DisabledUntil.IsZero() && now.Before(entry.DisabledUntil) {
		d := entry.DisabledUntil.Sub(now)
		if d > remaining {
			remaining = d
		}
	}

	if !entry.CooldownEnd.IsZero() && now.Before(entry.CooldownEnd) {
		d := entry.CooldownEnd.Sub(now)
		if d > remaining {
			remaining = d
		}
	}

	// Report at whole-second granularity, rounded UP: the observable
	// remaining reads as the exact curve step the mark set (60 s reads as
	// 60 s, not 59.999…s), whatever the microsecond drift between the mark
	// and the read. Internal availability checks read CooldownEnd directly
	// and are unaffected.
	if remaining > 0 {
		// Whole-second ceil (durationcheck-clean): add just under a second,
		// then truncate onto the second grid. floor((ns+999999999)/1e9)*1e9
		// == ceil(ns/1e9) seconds — the same value the Duration-division
		// idiom produced, without a Duration×Duration multiplication.
		remaining += time.Second - 1
		remaining -= remaining % time.Second
	}
	return remaining
}

// ErrorCount returns the current error count for a provider.
func (ct *CooldownTracker) ErrorCount(provider string) int {
	ct.mu.RLock()
	defer ct.mu.RUnlock()

	entry := ct.entries[provider]
	if entry == nil {
		return 0
	}
	return entry.ErrorCount
}

// FailureCount returns the failure count for a specific reason.
func (ct *CooldownTracker) FailureCount(provider string, reason FailoverReason) int {
	ct.mu.RLock()
	defer ct.mu.RUnlock()

	entry := ct.entries[provider]
	if entry == nil {
		return 0
	}
	return entry.FailureCounts[reason]
}

func (ct *CooldownTracker) getOrCreate(provider string) *cooldownEntry {
	entry := ct.entries[provider]
	if entry == nil {
		entry = &cooldownEntry{
			FailureCounts: make(map[FailoverReason]int),
		}
		ct.entries[provider] = entry
	}
	return entry
}

// calculateStandardCooldown computes standard exponential backoff.
// Formula from OpenClaw: min(1h, 1min * 5^min(n-1, 3))
//
//	1 error  → 1 min
//	2 errors → 5 min
//	3 errors → 25 min
//	4+ errors → 1 hour (cap)
func calculateStandardCooldown(errorCount int) time.Duration {
	n := max(1, errorCount)
	exp := min(n-1, 3)
	ms := 60_000 * int(math.Pow(5, float64(exp)))
	ms = min(3_600_000, ms) // cap at 1 hour
	return time.Duration(ms) * time.Millisecond
}
