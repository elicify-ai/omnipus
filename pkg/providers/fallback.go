package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// defaultPerCandidateTimeout is used when no explicit per-candidate timeout is
// configured and the parent context has no deadline (or its deadline is already
// past). It matches the HTTP provider default request timeout.
const defaultPerCandidateTimeout = 120 * time.Second

// minCandidateBudget is the floor applied to the fair-split per-candidate budget
// when many candidates are competing for a small parent deadline. Without a floor,
// an early candidate in a large chain could receive a sub-second slice.
// Set to 5 seconds — enough for a fast provider to respond before the next
// candidate in line gets its turn.
const minCandidateBudget = 5 * time.Second

// FallbackChain orchestrates model fallback across multiple candidates.
type FallbackChain struct {
	cooldown            *CooldownTracker
	perCandidateTimeout time.Duration // 0 means pass parent ctx unchanged (legacy behavior, NewFallbackChain)

	// nowFunc and waitFunc are the §7.4 test seams (same-package tests
	// set them directly): nowFunc pins the wall clock for durations;
	// waitFunc replaces the context-cancellable retry wait. Both nil in
	// production (time.Now / select-on-ctx).
	nowFunc  func() time.Time
	waitFunc func(ctx context.Context, d time.Duration) error
}

// WithCooldown returns a shallow copy of the chain whose cooldown tracker is
// replaced by ct, keeping perCandidateTimeout and the test seams (all other
// fields are pointers/funcs — safe to copy by value). The root
// single-candidate path (pkg/agent loop_run_turn.go::callProviderOnce, gate
// finding F1) uses a THROWAWAY tracker: today's plain path marks nothing, and
// a shared-tracker MarkFailure would cooldown-skip the only candidate on a
// LATER turn — an all-skipped exhaustion whose generic message would replace
// the real error exactly when the user retries.
func (fc *FallbackChain) WithCooldown(ct *CooldownTracker) *FallbackChain {
	if ct == nil {
		ct = NewCooldownTracker()
	}
	cp := *fc
	cp.cooldown = ct
	return &cp
}

// WithoutPerCandidateTimeout returns a shallow copy of the chain with the
// per-candidate budget DISABLED: candidateBudget passes the parent ctx
// through unchanged, exactly as the plain (non-chain) path passes the turn
// ctx to the provider. §7.4 gate finding F1 routes single-candidate root
// turns through Execute — whose per-candidate budget (120 s default) would
// otherwise clamp a turn ctx that carries its own, longer deadline
// (JUDGE-FR-049: the Judge turn's operator-configured 420 s was clipped to
// 120 s — the exact UAT E-14 defect FR-049 exists to prevent). A
// single-candidate chain has no other candidates competing for the budget,
// so there is nothing to split fairly and the turn's own deadline governs;
// the §7.4 in-place retry loop, its fresh-per-call budget rule and the C-10
// zero-stream guard are budget-independent and keep running (a retry wait is
// bounded by the turn ctx itself, cancellable per C-12).
func (fc *FallbackChain) WithoutPerCandidateTimeout() *FallbackChain {
	cp := *fc
	cp.perCandidateTimeout = 0
	return &cp
}

func (fc *FallbackChain) now() time.Time {
	if fc.nowFunc != nil {
		return fc.nowFunc()
	}
	return time.Now()
}

func (fc *FallbackChain) since(t time.Time) time.Duration {
	if fc.nowFunc != nil {
		return fc.nowFunc().Sub(t)
	}
	return time.Since(t)
}

// WithRetryWait returns a shallow copy of the chain whose in-place retry
// waits go through wait instead of the wall clock. It is the cross-package
// test seam for the issue #1280 retry plan (waits of up to 40 s): a test
// substitutes a recorder or an immediate return. Production never calls it.
func (fc *FallbackChain) WithRetryWait(wait func(ctx context.Context, d time.Duration) error) *FallbackChain {
	cp := *fc
	cp.waitFunc = wait
	return &cp
}

// sleepCtx waits d, cancellable through ctx (C-12: Stop ends the wait
// within ~1 s and no further attempt is made). Returns ctx.Err() on
// cancellation, nil when the full wait elapsed.
func (fc *FallbackChain) sleepCtx(ctx context.Context, d time.Duration) error {
	if fc.waitFunc != nil {
		return fc.waitFunc(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// FallbackCandidate represents one model/provider to try.
type FallbackCandidate struct {
	Provider string
	Model    string
}

// FallbackResult contains the successful response and metadata about all attempts.
type FallbackResult struct {
	Response *LLMResponse
	Provider string
	Model    string
	Attempts []FallbackAttempt
	// Retries is how many in-place retries the ANSWERING candidate needed
	// before it answered (issue #1280: the "reconnected after N retries"
	// note). Zero when its first call answered.
	Retries int
}

// FallbackAttempt records one attempt in the fallback chain.
type FallbackAttempt struct {
	Provider string
	Model    string
	Error    error
	Reason   FailoverReason
	Duration time.Duration
	Skipped  bool // true if skipped due to cooldown
	// Calls is how many provider calls this candidate received (issue #1280).
	Calls int
	// RetryPlan is true when the issue #1280 retry plan governed THIS
	// recorded failure (the candidate was the last one the chain could
	// try and its failure was a connection, overload or mid-answer
	// failure). The agent loop must not retry such an exhaustion again.
	// A later failure the plan does not govern — a deadline, a silence
	// stall — leaves the flag false, so the loop's own timeout recovery
	// (which owns those classes) still runs.
	RetryPlan bool
}

// NewFallbackChain creates a new fallback chain with the given cooldown tracker.
// Each candidate inherits the parent context deadline (legacy behavior).
// Use NewFallbackChainWithTimeout to give each candidate its own budget.
func NewFallbackChain(cooldown *CooldownTracker) *FallbackChain {
	if cooldown == nil {
		panic("cooldown must not be nil")
	}
	return &FallbackChain{cooldown: cooldown}
}

// NewFallbackChainWithTimeout creates a fallback chain that gives each candidate
// its own timeout budget so a primary timeout does not strand later candidates.
//
// perCandidateTimeout is the maximum time allowed for a single candidate attempt.
// When the parent context still has remaining budget, each candidate gets at most
// (remaining / candidatesLeft), capped by perCandidateTimeout if both apply.
// When the parent deadline is already exhausted, each candidate gets a fresh
// context derived from context.WithoutCancel(parent) with a deadline of
// perCandidateTimeout, while still observing user cancellation on the original ctx.
// Pass 0 for perCandidateTimeout to use the default (120s).
func NewFallbackChainWithTimeout(cooldown *CooldownTracker, perCandidateTimeout time.Duration) *FallbackChain {
	if cooldown == nil {
		panic("cooldown must not be nil")
	}
	if perCandidateTimeout <= 0 {
		perCandidateTimeout = defaultPerCandidateTimeout
	}
	return &FallbackChain{cooldown: cooldown, perCandidateTimeout: perCandidateTimeout}
}

// candidateBudget computes the context and cancel function to use for one attempt.
//
// It returns an attemptCtx that:
//   - Observes user cancellation from the original ctx (context.Canceled propagates).
//   - Has its own deadline so an exhausted parent deadline does not kill the attempt
//     in ~1ms.
//
// budget is derived as follows:
//  1. If fc.perCandidateTimeout <= 0 (field not set; only possible via NewFallbackChain):
//     returns ctx unchanged — no per-candidate deadline is applied (legacy pass-through).
//  2. If the parent ctx has a live (positive) remaining deadline:
//     budget = max(remaining/candidatesLeft, minCandidateBudget)
//     If fc.perCandidateTimeout > 0: budget = min(budget, fc.perCandidateTimeout)
//  3. If the parent ctx has no deadline, or the deadline is already past:
//     budget = fc.perCandidateTimeout (always positive here; 0 is handled in case 1)
//
// The caller MUST call the returned cancel func immediately after the attempt
// returns to release resources (do not defer inside a loop).
func (fc *FallbackChain) candidateBudget(
	ctx context.Context,
	candidatesLeft int,
	candidate FallbackCandidate,
) (attemptCtx context.Context, attemptCancel context.CancelFunc) {
	pct := fc.perCandidateTimeout
	if pct <= 0 {
		// perCandidateTimeout not set — pass ctx through unchanged (legacy behavior).
		return ctx, func() {}
	}
	// Issue #1485: a caller-attached resolver replaces the static cap for
	// THIS candidate — the request-size-scaled default, or the model's
	// explicit request_timeout. A non-positive answer keeps the static cap.
	if resolve := attemptTimeoutFrom(ctx); resolve != nil {
		if d := resolve(candidate.Provider, candidate.Model); d > 0 {
			pct = d
		}
	}

	var budget time.Duration
	deadline, hasDeadline := ctx.Deadline()
	remaining := time.Until(deadline)

	if hasDeadline && remaining > 0 {
		// Parent still has live budget: split fairly, apply floor, cap at perCandidateTimeout.
		budget = remaining / time.Duration(candidatesLeft)

		// Floor: prevent early candidates from receiving a sub-second slice when many
		// candidates compete for a small remaining budget. Only apply the floor when
		// the per-candidate cap (pct) is itself >= minCandidateBudget — if the operator
		// explicitly chose a tight pct (e.g. 50ms), respect it rather than overriding
		// with a 5-second floor they did not request.
		if budget < minCandidateBudget && pct >= minCandidateBudget {
			budget = minCandidateBudget
		}
		if budget > pct {
			budget = pct
		}

		if budget <= remaining {
			// The budget fits within the parent's remaining time — attach directly.
			return context.WithTimeout(ctx, budget)
		}
		// The floor raised budget above the parent's remaining time. Detach from the
		// parent deadline so this candidate gets its full floor budget, but preserve
		// user cancellation via AfterFunc bridge (same pattern as exhausted-parent).
	} else {
		budget = pct
	}

	// Parent has no deadline, is already exhausted, or the floor raised the budget
	// above what remains — give a fresh budget detached from the parent deadline.
	// We detach from the expired/short parent deadline by starting from WithoutCancel,
	// then bridge user cancellation manually via context.AfterFunc.
	base := context.WithoutCancel(ctx)
	attemptCtx, attemptCancel = context.WithTimeout(base, budget)

	// Bridge: if the original ctx is canceled by the user, cancel attemptCtx too.
	stopBridge := context.AfterFunc(ctx, attemptCancel)
	outerCancel := attemptCancel
	attemptCancel = func() {
		stopBridge()
		outerCancel()
	}
	return attemptCtx, attemptCancel
}

// ResolvedRef is the typed result of a model_list lookup. The provider
// builder / candidate builder use it to construct FallbackCandidate with
// the correct Provider and Model fields sourced from the SAME matched
// ModelConfig — never mixing the prefix of one entry's Model with another
// entry's Provider.
//
// Field invariants:
//   - Model: the canonical wire form (e.g. "openrouter/z-ai/glm-5.2" or
//     "z-ai/glm-5.2" verbatim when the matched entry has Provider set).
//   - Provider: the matched entry's Provider field (e.g. "openrouter").
//     Empty when the lookup produced no match.
type ResolvedRef struct {
	Model    string
	Provider string
}

// ResolveCandidates parses model config into a deduplicated candidate list.
func ResolveCandidates(cfg ModelConfig, defaultProvider string) []FallbackCandidate {
	return ResolveCandidatesWithLookup(cfg, defaultProvider, nil)
}

func ResolveCandidatesWithLookup(
	cfg ModelConfig,
	defaultProvider string,
	lookup func(raw string) (ResolvedRef, bool),
) []FallbackCandidate {
	seen := make(map[string]bool)
	var candidates []FallbackCandidate

	addCandidate := func(raw string, kind string) {
		candidateRaw := strings.TrimSpace(raw)
		if lookup != nil {
			if resolved, ok := lookup(candidateRaw); ok {
				// Use the matched entry's Provider as the candidate's
				// Provider — this is the fix for the seeded-agent bug where
				// mc.Model == "z-ai/glm-5.2" (vendor namespace, not a
				// configured provider) used to leak as Provider: "zai" into
				// the candidate. The matched entry's Provider is the
				// configured provider (e.g. "openrouter") that owns the
				// credentials.
				//
				// When resolved.Provider is empty (legacy entry that didn't
				// set the Provider field), apply the ensureProtocol heuristic
				// to the model: bare slugs (no "/") get an implicit "openai/"
				// prefix so downstream consumers that rely on
				// ParseModelRef's slash-based provider inference see a
				// non-empty provider. Slash-prefixed models (e.g.
				// "openai/gpt-4o") are split on the first "/" and the
				// prefix becomes the candidate's Provider.
				//
				// Strip the provider prefix from Model when it equals the
				// resolved Provider (canonical "openrouter/foo" → "foo").
				// Keep the full string when the prefix is a vendor namespace
				// that doesn't match resolved.Provider (e.g. mc.Model =
				// "z-ai/glm-5.2", resolved.Provider = "openrouter" → Model
				// stays "z-ai/glm-5.2"). This preserves dedup against the
				// same model expressed as a literal slash-form string.
				provider := resolved.Provider
				if provider == "" {
					// Legacy entry: no Provider set. Apply ensureProtocol
					// and parse the model as if it were a wire-format string.
					modelWithPrefix := ensureProtocol(resolved.Model)
					ref := ParseModelRef(modelWithPrefix, defaultProvider)
					if ref == nil {
						return
					}
					provider = ref.Provider
					// stripProviderPrefix in this case would split the
					// re-prepended prefix right back off — but we want the
					// final Model to be the bare slug, not the prefixed
					// form. So we use ref.Model directly.
					key := ModelKey(provider, ref.Model)
					if seen[key] {
						return
					}
					seen[key] = true
					candidates = append(candidates, FallbackCandidate{
						Provider: provider,
						Model:    ref.Model,
					})
					return
				}
				model := stripProviderPrefix(resolved.Model, provider)
				key := ModelKey(provider, model)
				if seen[key] {
					return
				}
				seen[key] = true
				candidates = append(candidates, FallbackCandidate{
					Provider: provider,
					Model:    model,
				})
				return
			} else if kind == "fallback" && candidateRaw != "" && !strings.Contains(candidateRaw, "/") {
				// Lookup didn't recognize this fallback slug and it has no
				// provider prefix to anchor on — the next LLM call will
				// likely fail with a confusing 404 unless the defaultProvider
				// is a passthrough that accepts arbitrary slugs. Emit a WARN
				// so an operator auditing the config load can spot the typo
				// before it bites at runtime. Without this, a typo'd fallback
				// silently routes through defaultProvider and the agent loop
				// surfaces the failure several stack frames later with no
				// breadcrumb pointing to the bad config value
				// (silent-failure-A #4). Scoped to fallbacks only — the
				// primary is the operator's deliberate choice and shouldn't
				// spam the log on every miss.
				logger.WarnCF(
					"providers.fallback",
					"addCandidate: lookup did not resolve fallback slug; using defaultProvider passthrough",
					map[string]any{
						"raw":             candidateRaw,
						"defaultProvider": defaultProvider,
					},
				)
			}
		}

		// No matched entry in cfg.Providers — fall back to ParseModelRef
		// with defaultProvider. This is the legacy path for entries that
		// predate the model_list (e.g. a literal "claude-sonnet-4-6" with
		// no slash). For slash-prefixed entries the slash is treated as
		// the provider per ParseModelRef's contract.
		ref := ParseModelRef(candidateRaw, defaultProvider)
		if ref == nil {
			return
		}
		key := ModelKey(ref.Provider, ref.Model)
		if seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, FallbackCandidate{
			Provider: ref.Provider,
			Model:    ref.Model,
		})
	}

	// Primary first.
	addCandidate(cfg.Primary, "primary")

	// Then fallbacks.
	for _, fb := range cfg.Fallbacks {
		addCandidate(fb, "fallback")
	}

	return candidates
}

// Execute runs the fallback chain for text/chat requests.
// It tries each candidate in order, respecting cooldowns and error classification.
//
// Behavior:
//   - Candidates in cooldown are skipped (logged as skipped attempt).
//   - context.Canceled on the original ctx aborts immediately (user abort, no fallback).
//   - Non-retriable errors (format) abort immediately.
//   - Retriable errors (including per-candidate DeadlineExceeded) trigger fallback.
//   - Success marks provider as good (resets cooldown).
//   - If all fail, returns aggregate error with all attempts.
//
// When the chain was built with NewFallbackChainWithTimeout, each candidate
// receives its own fresh deadline so an exhausted parent context deadline (from
// the primary timing out) does not kill fallback candidates in ~1ms.
func (fc *FallbackChain) Execute(
	ctx context.Context,
	candidates []FallbackCandidate,
	run func(ctx context.Context, provider, model string) (*LLMResponse, error),
) (*FallbackResult, error) {
	if len(candidates) == 0 {
		return nil, fmt.Errorf("fallback: no candidates configured")
	}

	result := &FallbackResult{
		Attempts: make([]FallbackAttempt, 0, len(candidates)),
	}

	// uncooledLeft tracks candidates not yet skipped due to cooldown, used to
	// compute fair per-candidate budget splits.
	uncooledLeft := len(candidates)

	for i, candidate := range candidates {
		// Check original context for user cancellation before each attempt.
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, context.Canceled
		}

		// Check cooldown (per provider/model, not just provider).
		// This allows multi-key failover where different keys use different model names.
		cooldownKey := ModelKey(candidate.Provider, candidate.Model)
		if !fc.cooldown.IsAvailable(cooldownKey) {
			uncooledLeft--
			remaining := fc.cooldown.CooldownRemaining(cooldownKey)
			result.Attempts = append(result.Attempts, FallbackAttempt{
				Provider: candidate.Provider,
				Model:    candidate.Model,
				Skipped:  true,
				Reason:   FailoverRateLimit,
				Error: fmt.Errorf(
					"%s in cooldown (%s remaining)",
					cooldownKey,
					remaining.Round(time.Second),
				),
			})
			continue
		}

		// §7.4 per-candidate retry loop (C-8/MAJ-101): a rate-limit-class
		// failure retries THIS candidate in place up to 3 TOTAL calls
		// (attempt numbers 2..3); every other retriable reason — billing
		// included (C-7/D2: billing never waits it out) — goes straight to
		// the mark+fallback path exactly as before. The candidate is
		// marked failed at most ONCE, after its last failure (never per
		// attempt), and a candidate skipped by the C-9 ceiling or the D14
		// cap is never marked (A-4).
		candStart := fc.now()
		// C-10 across candidates: a candidate that failed after its attempt
		// already streamed visible bytes ends the chain. The next candidate
		// would answer into the same live bubble and transcript entry after
		// text the user has already seen, so the failure is concluded here
		// exactly as for a single candidate.
		streamedThenFailed := false

		for attemptNo := 1; ; attemptNo++ {
			// Fresh per-candidate budget per CALL — a retry is a new call
			// with its own fair slice, not a share of the first call's.
			left := uncooledLeft
			if left < 1 {
				left = 1
			}
			attemptCtx, attemptCancel := fc.candidateBudget(ctx, left, candidate)
			attemptCtx = withAttemptPosition(attemptCtx, AttemptPosition{Candidate: i, RetryRound: attemptNo - 1})
			resp, err := run(attemptCtx, candidate.Provider, candidate.Model)
			attemptCancel() // release resources immediately; do not defer inside the loop

			if err == nil {
				// Success.
				fc.cooldown.MarkSuccess(cooldownKey)
				result.Response = resp
				result.Provider = candidate.Provider
				result.Model = candidate.Model
				result.Retries = attemptNo - 1
				return result, nil
			}

			// User abort on the ORIGINAL ctx: abort immediately, no fallback.
			if errors.Is(ctx.Err(), context.Canceled) {
				result.Attempts = append(result.Attempts, FallbackAttempt{
					Provider: candidate.Provider,
					Model:    candidate.Model,
					Error:    err,
					Duration: fc.since(candStart),
				})
				return nil, context.Canceled
			}

			// The chain ctx is done but NOT with a user cancel: the attempt's
			// error may be a bridge artifact. candidateBudget's detached-floor
			// path bridges the parent being done into attemptCancel — a parent
			// DEADLINE therefore surfaces on the attempt as "context canceled",
			// which ClassifyError maps to nil and would return as an
			// unclassified error (a wrong turn_canceled verdict). The chain
			// ctx inherits the parent deadline, so its Err() carries the true
			// identity: record it on the attempt and classify it (a parent
			// deadline → FailoverTimeout → retriable → mark+move on).
			if ctxErr := ctx.Err(); ctxErr != nil {
				err = ctxErr
			}

			// Classify the error.
			failErr := ClassifyError(err, candidate.Provider, candidate.Model)

			if failErr == nil {
				// Unclassifiable error: do not fallback, return immediately.
				result.Attempts = append(result.Attempts, FallbackAttempt{
					Provider: candidate.Provider,
					Model:    candidate.Model,
					Error:    err,
					Duration: fc.since(candStart),
				})
				return nil, &UnclassifiedAttemptError{Provider: candidate.Provider, Model: candidate.Model, Err: err}
			}

			// Non-retriable error: abort immediately.
			if !failErr.IsRetriable() {
				result.Attempts = append(result.Attempts, FallbackAttempt{
					Provider: candidate.Provider,
					Model:    candidate.Model,
					Error:    failErr,
					Reason:   failErr.Reason,
					Duration: fc.since(candStart),
				})
				return nil, failErr
			}

			// Retriable error.

			// §7.4 C-10: bytes of THIS attempt already streamed to the user
			// (the caller's ctx-carried check; pkg/agent wires the single-
			// candidate attempt's own counter). An in-place retry would
			// duplicate visible and persisted content, so the rate-limit
			// branch is bypassed and the candidate falls through to the
			// mark-and-move-on path — with a single candidate that concludes
			// exhaustion carrying the real error. Providers normally fail
			// BEFORE any bytes flow, so this is a defensive bound.
			c10Streamed := false
			if fn := streamedBytesFrom(ctx); fn != nil && fn() > 0 {
				c10Streamed = true
			}
			// §7.4 C-8 (earlier candidates) / issue #1280 plan (last candidate):
			// decide whether THIS candidate is called again in place.
			plan := fc.inPlaceRetry(ctx, candidates, i, attemptNo, err, failErr, c10Streamed)
			if plan.skip {
				result.Attempts = append(result.Attempts,
					fc.skippedAttempt(candidate, err, failErr, candStart, attemptNo, plan.planCandidate))
				break
			}
			if plan.retry {
				if obs := retryObserverFrom(ctx); obs != nil {
					sentAt := fc.now()
					obs(RetryInfo{
						Provider:    candidate.Provider,
						Model:       candidate.Model,
						Attempt:     attemptNo + 1,
						MaxAttempts: plan.maxAttempts,
						Reason:      plan.reason,
						SentAt:      sentAt,
						RetryAt:     sentAt.Add(plan.wait),
						Err:         err,
					})
				}
				if werr := fc.sleepCtx(ctx, plan.wait); werr != nil {
					// C-12: Stop ends the wait promptly; no further attempt
					// is made and the candidate is not marked (exhaustion
					// was never concluded).
					result.Attempts = append(result.Attempts, FallbackAttempt{
						Provider:  candidate.Provider,
						Model:     candidate.Model,
						Error:     err,
						Reason:    failErr.Reason,
						Duration:  fc.since(candStart),
						Calls:     attemptNo,
						RetryPlan: plan.planCandidate,
					})
					return nil, context.Canceled
				}
				continue
			}

			// Cap reached (or a non-rate-limit retriable reason): mark the
			// candidate failed ONCE and move to the next candidate. RetryPlan
			// is plan.planCandidate — whether the plan governed THIS final
			// failure — never a sticky execution-wide flag: a plan-retried
			// candidate whose LATER call fails with a class the plan does not
			// govern (a deadline, a silence stall) must leave the flag false,
			// or the agent loop would skip the timeout recovery that owns
			// those classes.
			// A rejected request (format, founder ruling 2026-12-04) says
			// nothing about the candidate's health: it moves on without a
			// cooldown, so the next request tries it first again and one bad
			// request never pushes other conversations off the pair.
			if failErr.Reason != FailoverFormat {
				// #2515: pass the tracker the cause it cannot see itself — a
				// lost or impossible connection (RetryCauseNetwork) is an
				// outage, not a model failure, so it pauses the pair for one
				// minute instead of stepping the failure curve toward a
				// one-hour pause.
				fc.cooldown.MarkFailureCause(cooldownKey, failErr.Reason, RetryCauseOf(err))
			}
			result.Attempts = append(result.Attempts, FallbackAttempt{
				Provider:  candidate.Provider,
				Model:     candidate.Model,
				Error:     failErr,
				Reason:    failErr.Reason,
				Duration:  fc.since(candStart),
				Calls:     attemptNo,
				RetryPlan: plan.planCandidate,
			})
			streamedThenFailed = c10Streamed
			break
		}
		if streamedThenFailed {
			return nil, &FallbackExhaustedError{Attempts: result.Attempts}
		}

		// Every candidate that reached the attempt loop consumes one slot
		// of the fair budget split — marked, skipped-without-mark or not
		// (cooldown skips decrement earlier, before the loop).
		uncooledLeft--

		// If this was the last candidate, return aggregate error.
		if i == len(candidates)-1 {
			return nil, &FallbackExhaustedError{Attempts: result.Attempts}
		}
	}

	// All candidates were skipped (all in cooldown).
	return nil, &FallbackExhaustedError{Attempts: result.Attempts}
}

// skippedAttempt builds the A-4/D14 skip record: recorded for observability,
// never marked. retryPlan says whether the #1280 plan governed the skipped
// failure; Reason is the real class of the last failed call (failErr is
// non-nil whenever the skip was decided — inPlaceRetry dereferences it), never
// a hardcoded rate-limit label: since the plan took over, a skip is no longer
// rate-limit-only (an over-ceiling Retry-After on a 503 or an exhausted wait
// budget reach it too). lastErr is the raw error of that call; calls is how
// many calls the candidate made.
func (fc *FallbackChain) skippedAttempt(
	candidate FallbackCandidate, lastErr error, failErr *FailoverError,
	candStart time.Time, calls int, retryPlan bool,
) FallbackAttempt {
	return FallbackAttempt{
		Provider:  candidate.Provider,
		Model:     candidate.Model,
		Error:     lastErr,
		Reason:    failErr.Reason,
		Skipped:   true,
		Duration:  fc.since(candStart),
		Calls:     calls,
		RetryPlan: retryPlan,
	}
}

// ExecuteImage runs the fallback chain for image/vision requests.
// Simpler than Execute: no cooldown checks (image endpoints have different rate limits).
// Image dimension/size errors abort immediately (non-retriable).
//
// When the chain was built with NewFallbackChainWithTimeout, each candidate
// receives its own fresh deadline (same logic as Execute).
func (fc *FallbackChain) ExecuteImage(
	ctx context.Context,
	candidates []FallbackCandidate,
	run func(ctx context.Context, provider, model string) (*LLMResponse, error),
) (*FallbackResult, error) {
	if len(candidates) == 0 {
		return nil, fmt.Errorf("image fallback: no candidates configured")
	}

	result := &FallbackResult{
		Attempts: make([]FallbackAttempt, 0, len(candidates)),
	}

	remaining := len(candidates)

	for i, candidate := range candidates {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, context.Canceled
		}

		left := remaining
		if left < 1 {
			left = 1
		}
		attemptCtx, attemptCancel := fc.candidateBudget(ctx, left, candidate)
		remaining--

		start := time.Now()
		resp, err := run(attemptCtx, candidate.Provider, candidate.Model)
		elapsed := time.Since(start)
		attemptCancel() // release resources immediately; do not defer inside the loop

		if err == nil {
			result.Response = resp
			result.Provider = candidate.Provider
			result.Model = candidate.Model
			return result, nil
		}

		// User abort on the ORIGINAL ctx: abort immediately, no fallback.
		if errors.Is(ctx.Err(), context.Canceled) {
			result.Attempts = append(result.Attempts, FallbackAttempt{
				Provider: candidate.Provider,
				Model:    candidate.Model,
				Error:    err,
				Duration: elapsed,
			})
			return nil, context.Canceled
		}

		// Image dimension/size errors are non-retriable.
		errMsg := strings.ToLower(err.Error())
		if IsImageDimensionError(errMsg) || IsImageSizeError(errMsg) {
			result.Attempts = append(result.Attempts, FallbackAttempt{
				Provider: candidate.Provider,
				Model:    candidate.Model,
				Error:    err,
				Reason:   FailoverFormat,
				Duration: elapsed,
			})
			return nil, &FailoverError{
				Reason:   FailoverFormat,
				Provider: candidate.Provider,
				Model:    candidate.Model,
				Wrapped:  err,
			}
		}

		// Any other error: record and try next.
		result.Attempts = append(result.Attempts, FallbackAttempt{
			Provider: candidate.Provider,
			Model:    candidate.Model,
			Error:    err,
			Duration: elapsed,
		})

		if i == len(candidates)-1 {
			return nil, &FallbackExhaustedError{Attempts: result.Attempts}
		}
	}

	return nil, &FallbackExhaustedError{Attempts: result.Attempts}
}

// UnclassifiedAttemptError is a candidate's failure the chain could not
// classify, so it stopped there. It names the candidate, so the final line
// can name the provider (notifications spec §13.8 row A3, R-4).
type UnclassifiedAttemptError struct {
	Provider string
	Model    string
	Err      error
}

func (e *UnclassifiedAttemptError) Error() string {
	return fmt.Sprintf("fallback: unclassified error from %s/%s: %v", e.Provider, e.Model, e.Err)
}

func (e *UnclassifiedAttemptError) Unwrap() error { return e.Err }

// FallbackExhaustedError indicates all fallback candidates were tried and failed.
type FallbackExhaustedError struct {
	Attempts []FallbackAttempt
}

func (e *FallbackExhaustedError) Error() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "fallback: all %d candidates failed:", len(e.Attempts))
	for i, a := range e.Attempts {
		if a.Skipped {
			fmt.Fprintf(&sb, "\n  [%d] %s/%s: skipped (cooldown)", i+1, a.Provider, a.Model)
		} else {
			fmt.Fprintf(&sb, "\n  [%d] %s/%s: %v (reason=%s, %s)",
				i+1, a.Provider, a.Model, a.Error, a.Reason, a.Duration.Round(time.Millisecond))
		}
	}
	return sb.String()
}

// Unwrap returns the slice of attempted errors for errors.Is / errors.As
// traversal (Wave 1, ADR-051 §RD5 + Go 1.20 multi-error convention).
// The agent-loop's errorToProviderError helper walks this chain looking
// for a *FailoverError (most specific) — Unwrap exposing the whole slice
// means errors.As works regardless of which attempt the classifier is
// pointed at. Returns nil when there are no attempts.
func (e *FallbackExhaustedError) Unwrap() []error {
	if e == nil || len(e.Attempts) == 0 {
		return nil
	}
	out := make([]error, 0, len(e.Attempts))
	for _, a := range e.Attempts {
		if a.Error != nil {
			out = append(out, a.Error)
		}
	}
	return out
}

// LastProviderError walks the attempts (most-recent first, the one the
// chain actually emitted when it gave up) and returns the deepest
// *FailoverError found. Returns nil when no attempt produced a
// classifiable provider error — the chain may have exhausted itself
// entirely on cooldown skips, in which case the caller cannot derive a
// status from the chain.
//
// Used by runTurn (loop.go) to populate ErrorPayload.ProviderError via
// the agent package's errorToProviderError — gives the classifier at the
// two choke points the real provider status, not a stringified message.
func (e *FallbackExhaustedError) LastProviderError() *FailoverError {
	if e == nil || len(e.Attempts) == 0 {
		return nil
	}
	for i := len(e.Attempts) - 1; i >= 0; i-- {
		var fe *FailoverError
		if errors.As(e.Attempts[i].Error, &fe) {
			return fe
		}
	}
	return nil
}

// LastStructuredError walks the attempts (most-recent first) and returns
// the deepest *common.ProviderError found. This is the broader accessor
// than LastProviderError: it returns the underlying structured error
// (Status/Body/Err) regardless of whether the wrapping is a FailoverError
// or another shape. The agent package's ProviderErrorFromFailover uses
// this to recover the full body bytes for the classifier's substring
// match, even when the chain wrapped in a non-FailoverError. Returns nil
// when no attempt produced a classifiable structured error.
func (e *FallbackExhaustedError) LastStructuredError() *common.ProviderError {
	if e == nil || len(e.Attempts) == 0 {
		return nil
	}
	for i := len(e.Attempts) - 1; i >= 0; i-- {
		var pe *common.ProviderError
		if errors.As(e.Attempts[i].Error, &pe) {
			return pe
		}
	}
	return nil
}

// stripProviderPrefix removes the "<provider>/" prefix from model when it
// matches provider. Returns model unchanged when the prefix doesn't match
// (vendor namespace case) or model has no slash. Case-insensitive on the
// provider portion so "OpenRouter/foo" matches provider="openrouter".
func stripProviderPrefix(model, provider string) string {
	model = strings.TrimSpace(model)
	provider = strings.TrimSpace(provider)
	if model == "" || provider == "" {
		return model
	}
	prefix := provider + "/"
	if len(model) > len(prefix) && strings.EqualFold(model[:len(prefix)], prefix) {
		return model[len(prefix):]
	}
	return model
}

// ensureProtocol applies the historical protocol-prefix heuristic to a model
// string. Bare slugs (no "/") get an implicit "openai/" prefix; already
// slash-prefixed strings pass through unchanged. Used to bridge legacy
// provider entries that do not set the Provider field — downstream code
// (CreateProviderFromConfig, the candidate builder) expects a slash-form
// model when no Provider is set.
//
// New code should set Provider explicitly on every entry so this helper
// is never reached; it exists for backward compatibility with pre-wire
// configs.
func ensureProtocol(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	if strings.Contains(model, "/") {
		return model
	}
	return "openai/" + model
}
