package providers

// Issue #2515 reproduction — the provider cooldown latch.
//
// Three measurements on the REAL FallbackChain.Execute + CooldownTracker,
// driven by a fake clock (same-package tests set the unexported nowFunc /
// waitFunc seams):
//
//  1. TestCooldown2515_SkipDoesNotReArm — the mechanism issue #2515 claims
//     ("a cooldown skip re-arms the cooldown") is REFUTED: repeated Executes
//     over an all-cooling chain leave ErrorCount and CooldownEnd untouched.
//
//  2. TestCooldown2515_RetryingCallerRecoversLate — the live shape: a
//     2-candidate agent whose caller retries every 2 min through an outage.
//     Trace who extends the cooldown (only real failed calls, via
//     MarkFailure inside Execute) and measure recovery: the agent stays
//     unreachable for the FULL curve step armed by the last real failure —
//     here the 1 h cap — after the provider is already healthy.
//
//  3. TestCooldown2515_SingleFlakeReArmsFullStep — the sharp end of the same
//     defect: once ErrorCount has ratcheted to 4 within the 24 h failure
//     window, ONE transient failure re-arms a 1 h cooldown (not 1 min),
//     because the count only resets on MarkSuccess or 24 h of silence.
//
//  4. TestCooldown2515_SingleCandidateNeverLatches — the comparison: the
//     single-candidate path builds a THROWAWAY tracker per call
//     (pkg/agent/loop_run_turn.go::callProviderOnce), so it never latches
//     and recovers on the first post-outage call.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// reproClock is the controllable clock both seams read.
type reproClock struct {
	mu sync.Mutex
	t  time.Time
}

func newReproClock(start time.Time) *reproClock { return &reproClock{t: start} }

func (c *reproClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *reproClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// reproCooldownEnd reads the unexported CooldownEnd of one key (same package).
func reproCooldownEnd(ct *CooldownTracker, key string) time.Time {
	ct.mu.RLock()
	defer ct.mu.RUnlock()
	e := ct.entries[key]
	if e == nil {
		return time.Time{}
	}
	return e.CooldownEnd
}

var (
	// The live agent's two candidates (gateway log, 2027-01-01).
	reproCands = []FallbackCandidate{
		{Provider: "openrouter", Model: "deepseek/deepseek-v4.1-flash"},
		{Provider: "openrouter", Model: "~deepseek/deepseek-flash-latest"},
	}
	reproKeys = []string{
		ModelKey("openrouter", "deepseek/deepseek-v4.1-flash"),
		ModelKey("openrouter", "~deepseek/deepseek-flash-latest"),
	}
	// dial tcp: lookup … no such host — the connection-drop vocabulary an
	// internet outage produces; ClassifyError maps it to FailoverTimeout
	// (retriable, marked), and the last candidate runs the #1280 plan.
	reproOutageErr = errors.New("dial tcp: lookup openrouter.ai: no such host")
)

// reproNewChain builds the real chain on a fake clock with virtual retry
// waits (the waits elapse instantly; the caller's cadence advances the clock).
func reproNewChain(clock *reproClock) *FallbackChain {
	ct := NewCooldownTracker()
	ct.nowFunc = clock.Now
	chain := NewFallbackChain(ct)
	chain.nowFunc = clock.Now
	chain.waitFunc = func(ctx context.Context, d time.Duration) error { return nil }
	return chain
}

// reproRun is the fake provider: fails with the outage error while fail()
// says so, succeeds otherwise. calls counts real provider calls per key.
func reproRun(calls map[string]int, fail func() bool) func(context.Context, string, string) (*LLMResponse, error) {
	return func(_ context.Context, provider, model string) (*LLMResponse, error) {
		calls[ModelKey(provider, model)]++
		if fail() {
			return nil, reproOutageErr
		}
		return &LLMResponse{Content: "ok"}, nil
	}
}

func TestCooldown2515_SkipDoesNotReArm(t *testing.T) {
	clock := newReproClock(time.Date(2027, 1, 1, 7, 1, 0, 0, time.FixedZone("+0700", 7*3600)))
	chain := reproNewChain(clock)
	outage := true
	calls := map[string]int{}
	run := reproRun(calls, func() bool { return outage })

	// Two real failing Executes (2 min apart) latch both candidates.
	for i := 0; i < 2; i++ {
		if _, err := chain.Execute(context.Background(), reproCands, run); err == nil {
			t.Fatalf("real-phase Execute %d: want exhaustion during outage, got success", i)
		}
		clock.Advance(2 * time.Minute)
	}
	k1 := reproKeys[0]
	ecBefore := ct_errorCount(chain, k1)
	cd1Before, cd2Before := reproCooldownEnd(ct_of(chain), k1), reproCooldownEnd(ct_of(chain), reproKeys[1])
	t.Logf("after 2 real failures: k1 EC=%d CD=%v k2 CD=%v", ecBefore, cd1Before, cd2Before)

	// Five Executes while both candidates cool (10 s apart — the armed step
	// is 5 min, so all five stay strictly inside the cooldown window): per
	// issue #2515 these skips would re-arm a longer cooldown; they must not
	// touch the entry at all.
	for i := 0; i < 5; i++ {
		_, err := chain.Execute(context.Background(), reproCands, run)
		var exhausted *FallbackExhaustedError
		if !errors.As(err, &exhausted) {
			t.Fatalf("skip-phase Execute %d: want FallbackExhaustedError, got %v", i, err)
		}
		for _, a := range exhausted.Attempts {
			if !a.Skipped {
				t.Fatalf("skip-phase Execute %d: %s/%s was really called (Calls=%d)", i, a.Provider, a.Model, a.Calls)
			}
		}
		clock.Advance(10 * time.Second)
	}
	if got := ct_errorCount(chain, k1); got != ecBefore {
		t.Fatalf("skip phase moved ErrorCount %d -> %d: the issue's claimed mechanism exists after all", ecBefore, got)
	}
	if cd1After, cd2After := reproCooldownEnd(ct_of(chain), k1), reproCooldownEnd(ct_of(chain), reproKeys[1]); !cd1After.Equal(cd1Before) || !cd2After.Equal(cd2Before) {
		t.Fatalf("skip phase moved a CooldownEnd: k1 %v -> %v, k2 %v -> %v", cd1Before, cd1After, cd2Before, cd2After)
	}
	t.Logf("PASS: 5 skip-only Executes left EC=%d and both CooldownEnds untouched", ecBefore)
}

func TestCooldown2515_RetryingCallerRecoversLate(t *testing.T) {
	start := time.Date(2027, 1, 1, 7, 1, 0, 0, time.FixedZone("+0700", 7*3600))
	clock := newReproClock(start)
	chain := reproNewChain(clock)
	const outageEnds = 35 * time.Minute // the outage window, from the first tick
	calls := map[string]int{}
	run := reproRun(calls, func() bool { return clock.Now().Sub(start) < outageEnds })

	tick := 2 * time.Minute
	var recoveredAt time.Time
	var lastRealFailure time.Time
	healthySkipped := 0
	prevCD := map[string]time.Time{reproKeys[0]: {}, reproKeys[1]: {}}
	for ticks := 0; ticks < 60 && recoveredAt.IsZero(); ticks++ {
		preCalls := map[string]int{reproKeys[0]: calls[reproKeys[0]], reproKeys[1]: calls[reproKeys[1]]}
		res, err := chain.Execute(context.Background(), reproCands, run)
		now := clock.Now()
		min := now.Sub(start).Round(time.Second)
		k1, k2 := ct_errorCount(chain, reproKeys[0]), ct_errorCount(chain, reproKeys[1])
		t.Logf("T+%03s k1: calls=%d EC=%d CD=+%s | k2: calls=%d EC=%d CD=+%s | %v",
			min, calls[reproKeys[0]], k1, reproCooldownEnd(ct_of(chain), reproKeys[0]).Sub(start).Round(time.Second),
			calls[reproKeys[1]], k2, reproCooldownEnd(ct_of(chain), reproKeys[1]).Sub(start).Round(time.Second),
			func() string {
				if res != nil {
					return fmt.Sprintf("SUCCESS via %s", res.Provider)
				}
				return "exhausted"
			}())
		// Who extends: a key's CooldownEnd may only move on a tick that
		// REALLY called that key and failed (MarkFailure inside Execute).
		// MarkSuccess also moves CooldownEnd — backwards, to zero — so only
		// an EXTENSION (cd after the previous value) counts as a mark; the
		// success tick must not stamp lastRealFailure.
		movedKeys := 0
		for _, key := range reproKeys {
			cd := reproCooldownEnd(ct_of(chain), key)
			extended := cd.After(prevCD[key])
			if extended {
				movedKeys++
				if calls[key]-preCalls[key] == 0 {
					t.Fatalf("T+%s: %s CooldownEnd EXTENDED with ZERO real calls this tick — a hidden marking path", min, key)
				}
				lastRealFailure = now
			}
			prevCD[key] = cd
		}
		if res == nil && err == nil {
			t.Fatalf("T+%s: exhausted without an error", min)
		}
		if res == nil && now.Sub(start) > outageEnds {
			healthySkipped++
		}
		if res != nil {
			recoveredAt = now
		}
		clock.Advance(tick)
	}
	if recoveredAt.IsZero() {
		t.Fatalf("caller never recovered within 120 simulated minutes")
	}
	healthy := start.Add(outageEnds)
	t.Logf("outage window: %s..%s; last real failure: T+%s; recovery: T+%s (= last failure + %s); all-skipped ticks while healthy: %d",
		start.Format("15:04"), healthy.Format("15:04"),
		lastRealFailure.Sub(start).Round(time.Second), recoveredAt.Sub(start).Round(time.Second),
		recoveredAt.Sub(lastRealFailure).Round(time.Second), healthySkipped)
	// The full 1 h cap armed by the 4th consecutive failure governs recovery:
	// the provider was healthy from outageEnds on, yet the agent stayed
	// unreachable until lastRealFailure + time.Hour.
	if got := recoveredAt.Sub(lastRealFailure); got != time.Hour {
		t.Fatalf("recovery came %s after the last real failure, want the full 1 h cap", got)
	}
	// Hand-derived: last real failure at T+34 arms 60 min -> T+94; the
	// provider turned healthy at T+35 -> 59 min of avoidable lockout, every
	// one of those ticks a pure skip.
	if got := recoveredAt.Sub(healthy); got != 59*time.Minute {
		t.Fatalf("recovery came %s after the provider turned healthy, want 59m", got)
	}
	if healthySkipped != 29 {
		t.Fatalf("%d ticks were all-skipped while the provider was healthy (T+36..T+92), want 29", healthySkipped)
	}
}

func TestCooldown2515_SingleFlakeReArmsFullStep(t *testing.T) {
	start := time.Date(2027, 1, 1, 7, 1, 0, 0, time.FixedZone("+0700", 7*3600))
	clock := newReproClock(start)
	chain := reproNewChain(clock)
	calls := map[string]int{}
	// The provider is down until downUntil (a big value during the warm-up),
	// healthy after. A blip must outlast the last candidate's in-place retry
	// plan (~77 s of scheduled waits) to mark BOTH candidates — a shorter
	// one is absorbed by the plan unmarked. 2 min is the live-shaped blip.
	downUntil := start.Add(10 * 365 * 24 * time.Hour)
	run := func(_ context.Context, provider, model string) (*LLMResponse, error) {
		calls[ModelKey(provider, model)]++
		if clock.Now().Before(downUntil) {
			return nil, reproOutageErr
		}
		return &LLMResponse{Content: "ok"}, nil
	}
	// Four consecutive real failures, each after the previous cooldown fully
	// elapsed — the outage shape that walks the curve 1→5→25→60 min.
	for i := 0; i < 4; i++ {
		if _, err := chain.Execute(context.Background(), reproCands, run); err == nil {
			t.Fatalf("warm-up Execute %d: want failure", i)
		}
		// Advance exactly past the step the last mark armed (1, 5, 25, 60 min).
		switch i {
		case 0:
			clock.Advance(time.Minute)
		case 1:
			clock.Advance(5 * time.Minute)
		case 2:
			clock.Advance(25 * time.Minute)
		default:
			clock.Advance(time.Hour)
		}
	}
	k1 := reproKeys[0]
	if got := ct_errorCount(chain, k1); got != 4 {
		t.Fatalf("warm-up: EC=%d, want 4", got)
	}
	// The provider blips once — 2 minutes, both candidates — at the moment
	// both entries just became available again (the 1 h step from warm-up 4
	// fully elapsed). The provider is healthy from the blip's end on.
	downUntil = clock.Now().Add(2 * time.Minute)
	before1, before2 := reproCooldownEnd(ct_of(chain), k1), reproCooldownEnd(ct_of(chain), reproKeys[1])
	if _, err := chain.Execute(context.Background(), reproCands, run); err == nil {
		t.Fatalf("blip Execute: want failure")
	}
	after1, after2 := reproCooldownEnd(ct_of(chain), k1), reproCooldownEnd(ct_of(chain), reproKeys[1])
	t.Logf("2 min blip on a recovered provider: k1 CD %v -> %v (armed %s), k2 CD %v -> %v (armed %s)",
		before1.Sub(start), after1.Sub(start), after1.Sub(before1),
		before2.Sub(start), after2.Sub(start), after2.Sub(before2))
	if got := after1.Sub(before1); got != time.Hour {
		t.Fatalf("one blip re-armed k1 by %s, want the full 1 h step (ErrorCount=%d never decayed)", got, ct_errorCount(chain, k1))
	}
	if got := after2.Sub(before2); got != time.Hour {
		t.Fatalf("one blip re-armed k2 by %s, want the full 1 h step", got)
	}
	// And the healthy caller is locked out for that whole hour: two ticks
	// later every Execute still skips, although the blip ended 2 min in.
	clock.Advance(4 * time.Minute)
	_, err := chain.Execute(context.Background(), reproCands, run)
	var exhausted *FallbackExhaustedError
	if !errors.As(err, &exhausted) {
		t.Fatalf("want all-skipped exhaustion 4 min after the blip started (2 min after it ended), got %v", err)
	}
	for _, a := range exhausted.Attempts {
		if !a.Skipped {
			t.Fatalf("post-blip Execute really called %s/%s (Calls=%d)", a.Provider, a.Model, a.Calls)
		}
	}
	t.Logf("PASS: a 2-minute blip locks the multi-candidate agent out for a further full hour (ErrorCount ratcheted to %d)", ct_errorCount(chain, k1))
}

func TestCooldown2515_SingleCandidateNeverLatches(t *testing.T) {
	start := time.Date(2027, 1, 1, 7, 1, 0, 0, time.FixedZone("+0700", 7*3600))
	clock := newReproClock(start)
	root := NewFallbackChainWithTimeout(NewCooldownTracker(), 120*time.Second)
	root.nowFunc = clock.Now
	root.waitFunc = func(ctx context.Context, d time.Duration) error { return nil }
	const outageEnds = 5 * time.Minute
	calls := map[string]int{}
	run := reproRun(calls, func() bool { return clock.Now().Sub(start) < outageEnds })
	single := reproCands[:1]

	var recoveredAt time.Time
	for ticks := 0; ticks < 20 && recoveredAt.IsZero(); ticks++ {
		// Exactly what pkg/agent/loop_run_turn.go::callProviderOnce does for a
		// one-candidate agent: a THROWAWAY tracker per call, marks discarded.
		chain := root.WithCooldown(NewCooldownTracker())
		chain.nowFunc = clock.Now
		chain.waitFunc = root.waitFunc
		res, err := chain.Execute(context.Background(), single, run)
		t.Logf("T+%03s calls=%d -> %v", clock.Now().Sub(start).Round(time.Second),
			calls[reproKeys[0]], func() string {
				if res != nil {
					return "SUCCESS"
				}
				return "failed: " + err.Error()
			}())
		if res != nil {
			recoveredAt = clock.Now()
		}
		clock.Advance(2 * time.Minute)
	}
	if got := recoveredAt.Sub(start); got != 6*time.Minute {
		t.Fatalf("single-candidate agent recovered at T+%s, want T+6m (first post-outage tick)", got)
	}
	if n := len(ct_of(root).entries); n != 0 {
		t.Fatalf("root tracker latched %d entries through the throwaway path; want 0", n)
	}
	t.Logf("PASS: the single-candidate path never latches; recovery == outage end + one tick")
}

// ct_of returns the tracker behind a chain (same-package test accessor).
func ct_of(chain *FallbackChain) *CooldownTracker { return chain.cooldown }

// ct_errorCount reads one key's ErrorCount through the chain's tracker.
func ct_errorCount(chain *FallbackChain, key string) int { return chain.cooldown.ErrorCount(key) }
