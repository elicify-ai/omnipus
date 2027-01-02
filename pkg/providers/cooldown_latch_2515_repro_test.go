package providers

// Issue #2515 — the provider cooldown pause after a shared outage.
//
// Tests for the behaviour decided by the Chief Architect on 2 Jan 2027:
//  1. An error that arrives while the pause for that provider+model is
//     already running changes nothing: neither the error count nor the end
//     of the pause. Every reason.
//  2. A lost or impossible connection (RetryCauseOf(err) == RetryCauseNetwork)
//     gives a pause of 1 minute. It neither raises the count nor resets it.
//     An earlier rate limit keeps its step.
//  3. Everything else keeps today's steps 1, 5, 25, 60 minutes, also a
//     server error (5xx), a deadline and a silent model. Success and 24
//     hours without an error still reset.
//
// Every test drives the REAL FallbackChain.Execute + CooldownTracker with
// fake providers, the existing nowFunc/waitFunc seams and realistic errors
// (real types/texts) so the real classifier decides the reason and cause.
//
// Watch out for the in-place retry plan: a rate limit and a network error
// are retried inside Execute before the candidate is marked. The wait seam
// returns immediately and does not advance the fake clock, so every mark
// lands at the fake-clock moment Execute was called; the pause is measured
// from that moment of marking (CooldownEnd minus the fake clock).

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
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

// reproPause is how far the armed pause lies from mark — the moment of marking
// on the fake clock (the wait seam does not advance the clock, so the marker
// and the clock read after Execute returns are the same instant).
func reproPause(ct *CooldownTracker, key string, mark time.Time) time.Duration {
	return reproCooldownEnd(ct, key).Sub(mark)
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
	// (retriable, marked) and RetryCauseOf reports RetryCauseNetwork.
	reproOutageErr = errors.New("dial tcp: lookup openrouter.ai: no such host")
)

// reproStart is the fixed fake-clock start (the live log's time zone).
func reproStart() time.Time {
	return time.Date(2027, 1, 1, 7, 1, 0, 0, time.FixedZone("+0700", 7*3600))
}

// reproTracker builds a tracker on the fake clock.
func reproTracker(clock *reproClock) *CooldownTracker {
	ct := NewCooldownTracker()
	ct.nowFunc = clock.Now
	return ct
}

// reproNoWait is the existing wait seam: waits return at once and leave the
// fake clock where it is, so the mark always lands at the call's fake time.
func reproNoWait(context.Context, time.Duration) error { return nil }

// reproChain builds the real chain over ct on the fake clock with virtual retry
// waits.
func reproChain(ct *CooldownTracker, clock *reproClock) *FallbackChain {
	chain := NewFallbackChain(ct)
	chain.nowFunc = clock.Now
	chain.waitFunc = reproNoWait
	return chain
}

// reproNewChain builds the real chain on its own tracker and fake clock.
func reproNewChain(clock *reproClock) *FallbackChain {
	return reproChain(reproTracker(clock), clock)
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

// reproFailWith is a fake provider that always fails with err.
func reproFailWith(err error) func(context.Context, string, string) (*LLMResponse, error) {
	return func(context.Context, string, string) (*LLMResponse, error) {
		return nil, err
	}
}

// reproSingleCand is a one-candidate chain (the single-candidate path builds
// its tracker throwaway only in pkg/agent; here the chain runs on the test's
// tracker).
func reproSingleCand() []FallbackCandidate {
	return []FallbackCandidate{{Provider: "openrouter", Model: "m-a"}}
}

// Realistic provider errors — the real classifier reads the ProviderError
// status/body (not a synthetic cooldown reason).
func reproRateLimitErr() error {
	return &common.ProviderError{
		Status:      429,
		ContentType: "application/json",
		Body:        `{"error":{"message":"rate limit exceeded"}}`,
	}
}

func repro503Err() error {
	return &common.ProviderError{
		Status:      503,
		ContentType: "application/json",
		Body:        `{"error":{"message":"Service temporarily unavailable"}}`,
	}
}

// reproRequireCause pins the classification of the injected error so a test
// cannot pass or fail because the error stopped meaning what it says.
func reproRequireCause(t *testing.T, err error, want string) {
	t.Helper()
	if got := RetryCauseOf(err); got != want {
		t.Fatalf("test instrument: RetryCauseOf(%v) = %q, want %q", err, got, want)
	}
}

// TestCooldown2515_OverlappingFailuresCountOnce — decided behaviour 1.
//
// Two agents have calls running (really overlapping: each call blocks on a
// channel until both are inside the provider). Both fail with a rate limit
// at the same fake-clock instant. The first failure arms the 1-minute pause
// of error count 1; the second arrives while that pause is already running
// and must change neither the count nor the pause end.
func TestCooldown2515_OverlappingFailuresCountOnce(t *testing.T) {
	clock := newReproClock(reproStart())
	ct := reproTracker(clock)
	cands := reproSingleCand()
	key := ModelKey(cands[0].Provider, cands[0].Model)
	errRateLimit := reproRateLimitErr()
	reproRequireCause(t, errRateLimit, RetryCauseRateLimited)

	// The two calls really overlap: each blocks on the first call until both
	// agents have entered the provider, so both passed the availability check
	// before either failure was marked.
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	blockingRun := func() func(context.Context, string, string) (*LLMResponse, error) {
		var once sync.Once
		return func(context.Context, string, string) (*LLMResponse, error) {
			once.Do(func() {
				arrived <- struct{}{}
				<-release
			})
			return nil, errRateLimit
		}
	}

	chains := []*FallbackChain{reproChain(ct, clock), reproChain(ct, clock)}
	errs := make([]error, len(chains))
	var wg sync.WaitGroup
	for i, fc := range chains {
		wg.Add(1)
		go func(i int, fc *FallbackChain) {
			defer wg.Done()
			_, errs[i] = fc.Execute(context.Background(), cands, blockingRun())
		}(i, fc)
	}
	<-arrived
	<-arrived
	close(release)
	wg.Wait()

	for i, err := range errs {
		if err == nil {
			t.Fatalf("agent %d: Execute succeeded during the outage, want failure", i+1)
		}
	}
	mark := clock.Now()
	if got := ct.ErrorCount(key); got != 1 {
		t.Fatalf("ErrorCount = %d after two overlapping failures within one pause, want 1 (counted once)", got)
	}
	if got := reproPause(ct, key, mark); got != time.Minute {
		t.Fatalf("pause after two overlapping failures = %s from the mark, want 1 minute (second failure in the pause must not move the end)", got)
	}
	t.Logf("PASS: two overlapping rate-limit failures -> ErrorCount=1, pause=1m")
}

// TestCooldown2515_OutageRecoversWithinOneMinute — decided behaviour 2.
//
// A 35-minute outage, two candidates (the live pair) and a caller retrying
// every 2 minutes. Each lost connection gives a 1-minute pause and leaves
// the count where it was (0); after the last failed call the provider is
// available within 1 minute, and the first call after that succeeds.
func TestCooldown2515_OutageRecoversWithinOneMinute(t *testing.T) {
	start := reproStart()
	clock := newReproClock(start)
	chain := reproNewChain(clock)
	ct := ct_of(chain)
	reproRequireCause(t, reproOutageErr, RetryCauseNetwork)

	const outage = 35 * time.Minute
	calls := map[string]int{}
	run := reproRun(calls, func() bool { return clock.Now().Sub(start) < outage })

	tick := 2 * time.Minute
	var lastFailureAt, recoveredAt time.Time
	var lastPause time.Duration
	var lastCounts [2]int
	for ticks := 0; ticks < 60 && recoveredAt.IsZero(); ticks++ {
		res, err := chain.Execute(context.Background(), reproCands, run)
		if res != nil {
			if err != nil {
				t.Fatalf("T+%s: successful result carried an error: %v", clock.Now().Sub(start), err)
			}
			recoveredAt = clock.Now()
			break
		}
		if err == nil {
			t.Fatalf("T+%s: nil result and nil error", clock.Now().Sub(start))
		}
		var ex *FallbackExhaustedError
		if !errors.As(err, &ex) {
			t.Fatalf("T+%s: want FallbackExhaustedError, got %T: %v", clock.Now().Sub(start), err, err)
		}
		anyReal := false
		for _, a := range ex.Attempts {
			if !a.Skipped {
				anyReal = true
				break
			}
		}
		if anyReal {
			now := clock.Now()
			lastFailureAt = now
			p1 := reproPause(ct, reproKeys[0], now)
			p2 := reproPause(ct, reproKeys[1], now)
			lastPause = max(p1, p2)
			lastCounts = [2]int{ct.ErrorCount(reproKeys[0]), ct.ErrorCount(reproKeys[1])}
			t.Logf("T+%s real failure: pause k1=%s k2=%s, EC=%v", now.Sub(start), p1, p2, lastCounts)
		}
		clock.Advance(tick)
	}

	if recoveredAt.IsZero() {
		t.Fatalf("no call succeeded within the simulated window (last failure T+%s)", lastFailureAt.Sub(start))
	}
	if lastFailureAt.IsZero() {
		t.Fatal("no real failed call was observed")
	}
	if lastPause > time.Minute {
		t.Fatalf("pause after the last failed call at T+%s = %s, want at most 1 minute for a lost connection", lastFailureAt.Sub(start), lastPause)
	}
	if lastCounts != [2]int{0, 0} {
		t.Fatalf("ErrorCount after the outage = %v, want [0 0] (a lost connection neither raises nor resets the count)", lastCounts)
	}
	if got := recoveredAt.Sub(lastFailureAt); got > 2*time.Minute {
		t.Fatalf("first successful call came %s after the last failed call (T+%s), want at most the next 2-minute tick", got, recoveredAt.Sub(start))
	}
	t.Logf("PASS: outage ended T+%s, last failure T+%s, pause %s, recovery T+%s",
		start.Add(outage).Format("15:04"), lastFailureAt.Format("15:04"), lastPause, recoveredAt.Format("15:04"))
}

// TestCooldown2515_ThreeAgentsInFlightNetworkPause — decided behaviour 2, the
// live pattern. Three agents (three chains sharing ONE tracker) have calls in
// flight on both live candidates and lose the connection together; later
// (32 minutes on, as 07:29 -> 08:01 in the log) one more failure arrives.
// Every network failure gives a 1-minute pause and leaves the count alone;
// the in-flight failures neither extend the pause nor raise the count.
func TestCooldown2515_ThreeAgentsInFlightNetworkPause(t *testing.T) {
	clock := newReproClock(reproStart())
	ct := reproTracker(clock)
	reproRequireCause(t, reproOutageErr, RetryCauseNetwork)

	arrived := make(chan struct{}, 3)
	release := make(chan struct{})
	blockingRun := func() func(context.Context, string, string) (*LLMResponse, error) {
		var once sync.Once
		return func(context.Context, string, string) (*LLMResponse, error) {
			once.Do(func() {
				arrived <- struct{}{}
				<-release
			})
			return nil, reproOutageErr
		}
	}

	errs := make([]error, 3)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		fc := reproChain(ct, clock)
		wg.Add(1)
		go func(i int, fc *FallbackChain) {
			defer wg.Done()
			_, errs[i] = fc.Execute(context.Background(), reproCands, blockingRun())
		}(i, fc)
	}
	<-arrived
	<-arrived
	<-arrived
	close(release)
	wg.Wait()

	for i, err := range errs {
		if err == nil {
			t.Fatalf("agent %d: Execute succeeded during the connection loss, want failure", i+1)
		}
	}
	mark := clock.Now()
	// k1 is deterministic: all three agents passed its availability check
	// before the barrier released, so all three really called it and failed.
	if got := reproPause(ct, reproKeys[0], mark); got != time.Minute {
		t.Fatalf("%s: pause after three in-flight connection losses = %s from the mark, want 1 minute (not 25 minutes)", reproKeys[0], got)
	}
	if got := ct.ErrorCount(reproKeys[0]); got != 0 {
		t.Fatalf("%s: ErrorCount = %d after three in-flight connection losses, want 0 (network neither raises nor resets; later failures in the pause change nothing)", reproKeys[0], got)
	}
	// k2: the first agent to reach it marks the 1-minute pause; the others
	// either overlap in it or are skipped, either way it stays 1 minute / 0.
	if got := reproPause(ct, reproKeys[1], mark); got != time.Minute {
		t.Fatalf("%s: pause after the in-flight connection losses = %s from the mark, want 1 minute", reproKeys[1], got)
	}
	if got := ct.ErrorCount(reproKeys[1]); got != 0 {
		t.Fatalf("%s: ErrorCount = %d after the in-flight connection losses, want 0", reproKeys[1], got)
	}

	// Later one more failure (07:29 -> 08:01 is ~32 minutes later).
	clock.Advance(32 * time.Minute)
	if _, err := reproChain(ct, clock).Execute(context.Background(), reproCands, reproFailWith(reproOutageErr)); err == nil {
		t.Fatal("later failure: Execute succeeded, want failure")
	}
	later := clock.Now()
	for i, key := range reproKeys {
		if got := reproPause(ct, key, later); got != time.Minute {
			t.Fatalf("%s: pause after the later failure = %s from the mark, want 1 minute (want no hour latch)", key, got)
		}
		if got := ct.ErrorCount(key); got != 0 {
			t.Fatalf("%s: ErrorCount after the later failure = %d, want 0", key, got)
		}
		t.Logf("later failure: %s pause=1m EC=0 (key %d)", key, i)
	}
}

// TestCooldown2515_RateLimitNetworkRateLimitPauses — decided behaviour 2 and 3.
//
// Rate limit, lost connection, rate limit, each failure after the previous
// pause has ended: pauses 1, 1, 5 minutes. The network loss keeps the
// earlier rate-limit count (1) without raising it, so the next rate limit
// steps to count 2 -> 5 minutes.
func TestCooldown2515_RateLimitNetworkRateLimitPauses(t *testing.T) {
	clock := newReproClock(reproStart())
	ct := reproTracker(clock)
	chain := reproChain(ct, clock)
	waits := 0
	chain.waitFunc = func(context.Context, time.Duration) error {
		waits++
		return nil
	}
	cands := reproSingleCand()
	key := ModelKey(cands[0].Provider, cands[0].Model)

	rateLimit := reproRateLimitErr()
	network := reproOutageErr
	reproRequireCause(t, rateLimit, RetryCauseRateLimited)
	reproRequireCause(t, network, RetryCauseNetwork)

	steps := []struct {
		name      string
		err       error
		wantPause time.Duration
		wantCount int
	}{
		{"rate limit", rateLimit, time.Minute, 1},
		{"lost connection", network, time.Minute, 1},
		{"rate limit again", rateLimit, 5 * time.Minute, 2},
	}
	for i, s := range steps {
		waitsBefore := waits
		if _, err := chain.Execute(context.Background(), cands, reproFailWith(s.err)); err == nil {
			t.Fatalf("step %d (%s): Execute succeeded, want failure", i+1, s.name)
		}
		if waits == waitsBefore {
			t.Fatalf("step %d (%s): no in-place retry wait ran — the error did not reach the retry plan before marking", i+1, s.name)
		}
		mark := clock.Now()
		pause := reproPause(ct, key, mark)
		if pause != s.wantPause {
			t.Fatalf("step %d (%s): pause = %s from the mark, want %s", i+1, s.name, pause, s.wantPause)
		}
		if got := ct.ErrorCount(key); got != s.wantCount {
			t.Fatalf("step %d (%s): ErrorCount = %d, want %d", i+1, s.name, got, s.wantCount)
		}
		clock.Advance(pause + time.Second) // next failure arrives after this pause ended
		t.Logf("step %d (%s): pause=%s EC=%d", i+1, s.name, pause, ct.ErrorCount(key))
	}
}

// TestCooldown2515_503FourTimesSteps — decided behaviour 3 (guard, green today).
//
// A server error (5xx) keeps today's curve: four failures, each after the
// previous pause, give 1, 5, 25, 60 minutes and error counts 1..4.
func TestCooldown2515_503FourTimesSteps(t *testing.T) {
	clock := newReproClock(reproStart())
	ct := reproTracker(clock)
	chain := reproChain(ct, clock)
	cands := reproSingleCand()
	key := ModelKey(cands[0].Provider, cands[0].Model)
	err503 := repro503Err()
	reproRequireCause(t, err503, RetryCauseOverloaded)

	wants := []time.Duration{time.Minute, 5 * time.Minute, 25 * time.Minute, time.Hour}
	for i, want := range wants {
		if _, err := chain.Execute(context.Background(), cands, reproFailWith(err503)); err == nil {
			t.Fatalf("failure %d: Execute succeeded, want failure", i+1)
		}
		mark := clock.Now()
		if got := reproPause(ct, key, mark); got != want {
			t.Fatalf("503 failure %d: pause = %s from the mark, want %s", i+1, got, want)
		}
		if got := ct.ErrorCount(key); got != i+1 {
			t.Fatalf("503 failure %d: ErrorCount = %d, want %d", i+1, got, i+1)
		}
		clock.Advance(want + time.Second)
	}
}

// TestCooldown2515_DeadlineFourTimesSteps — decided behaviour 3 (guard, green
// today). A deadline keeps the 1, 5, 25, 60 minute steps.
func TestCooldown2515_DeadlineFourTimesSteps(t *testing.T) {
	clock := newReproClock(reproStart())
	ct := reproTracker(clock)
	chain := reproChain(ct, clock)
	cands := reproSingleCand()
	key := ModelKey(cands[0].Provider, cands[0].Model)
	deadline := context.DeadlineExceeded
	reproRequireCause(t, deadline, "")

	wants := []time.Duration{time.Minute, 5 * time.Minute, 25 * time.Minute, time.Hour}
	for i, want := range wants {
		if _, err := chain.Execute(context.Background(), cands, reproFailWith(deadline)); err == nil {
			t.Fatalf("failure %d: Execute succeeded, want failure", i+1)
		}
		mark := clock.Now()
		if got := reproPause(ct, key, mark); got != want {
			t.Fatalf("deadline failure %d: pause = %s from the mark, want %s", i+1, got, want)
		}
		if got := ct.ErrorCount(key); got != i+1 {
			t.Fatalf("deadline failure %d: ErrorCount = %d, want %d", i+1, got, i+1)
		}
		clock.Advance(want + time.Second)
	}
}

// TestCooldown2515_SilentModelFourTimesSteps — decided behaviour 3 (guard,
// green today). A silent model (stream stall) keeps the 1, 5, 25, 60 minute
// steps.
func TestCooldown2515_SilentModelFourTimesSteps(t *testing.T) {
	clock := newReproClock(reproStart())
	ct := reproTracker(clock)
	chain := reproChain(ct, clock)
	cands := reproSingleCand()
	key := ModelKey(cands[0].Provider, cands[0].Model)
	stalled := common.ErrStreamStalled
	reproRequireCause(t, stalled, "")

	wants := []time.Duration{time.Minute, 5 * time.Minute, 25 * time.Minute, time.Hour}
	for i, want := range wants {
		if _, err := chain.Execute(context.Background(), cands, reproFailWith(stalled)); err == nil {
			t.Fatalf("failure %d: Execute succeeded, want failure", i+1)
		}
		mark := clock.Now()
		if got := reproPause(ct, key, mark); got != want {
			t.Fatalf("silent-model failure %d: pause = %s from the mark, want %s", i+1, got, want)
		}
		if got := ct.ErrorCount(key); got != i+1 {
			t.Fatalf("silent-model failure %d: ErrorCount = %d, want %d", i+1, got, i+1)
		}
		clock.Advance(want + time.Second)
	}
}

// TestCooldown2515_RateLimitReachesOneHour — decided behaviour 3 (guard, green
// today). Repeated rate limits, each after the previous pause ended, walk
// 1, 5, 25, 60 minutes and stay capped at 60 minutes.
func TestCooldown2515_RateLimitReachesOneHour(t *testing.T) {
	clock := newReproClock(reproStart())
	ct := reproTracker(clock)
	chain := reproChain(ct, clock)
	cands := reproSingleCand()
	key := ModelKey(cands[0].Provider, cands[0].Model)
	rateLimit := reproRateLimitErr()
	reproRequireCause(t, rateLimit, RetryCauseRateLimited)

	wants := []struct {
		pause time.Duration
		count int
	}{
		{time.Minute, 1},
		{5 * time.Minute, 2},
		{25 * time.Minute, 3},
		{time.Hour, 4},
		{time.Hour, 5},
	}
	for i, w := range wants {
		if _, err := chain.Execute(context.Background(), cands, reproFailWith(rateLimit)); err == nil {
			t.Fatalf("rate limit %d: Execute succeeded, want failure", i+1)
		}
		mark := clock.Now()
		if got := reproPause(ct, key, mark); got != w.pause {
			t.Fatalf("rate limit %d: pause = %s from the mark, want %s", i+1, got, w.pause)
		}
		if got := ct.ErrorCount(key); got != w.count {
			t.Fatalf("rate limit %d: ErrorCount = %d, want %d", i+1, got, w.count)
		}
		clock.Advance(w.pause + time.Second)
	}
}

// TestCooldown2515_SkipDoesNotReArm keeps the original refutation of the
// issue's stated mechanism: pure cooldown skips never touch the tracker.
func TestCooldown2515_SkipDoesNotReArm(t *testing.T) {
	clock := newReproClock(reproStart())
	chain := reproNewChain(clock)
	outage := true
	calls := map[string]int{}
	run := reproRun(calls, func() bool { return outage })

	// Two real failing Executes (2 min apart) arm the pause on both
	// candidates. The skip phase follows immediately after the second mark,
	// inside that pause (1 min after the #2515 repair; 5 min today).
	for i := 0; i < 2; i++ {
		if i > 0 {
			clock.Advance(2 * time.Minute)
		}
		if _, err := chain.Execute(context.Background(), reproCands, run); err == nil {
			t.Fatalf("real-phase Execute %d: want exhaustion during outage, got success", i)
		}
	}
	k1 := reproKeys[0]
	ecBefore := ct_errorCount(chain, k1)
	cd1Before, cd2Before := reproCooldownEnd(ct_of(chain), k1), reproCooldownEnd(ct_of(chain), reproKeys[1])
	t.Logf("after 2 real failures: k1 EC=%d CD=%v k2 CD=%v", ecBefore, cd1Before, cd2Before)

	// Five Executes while both candidates are in their pause (10 s apart, all
	// inside the 1-minute pause armed by the second failure): per issue #2515
	// these skips would re-arm a longer cooldown; they must not touch the
	// entry at all.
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

// TestCooldown2515_SingleCandidateNeverLatches — the comparison: the
// single-candidate path builds a THROWAWAY tracker per call
// (pkg/agent/loop_run_turn.go::callProviderOnce), so it never latches and
// recovers on the first post-outage call.
func TestCooldown2515_SingleCandidateNeverLatches(t *testing.T) {
	start := reproStart()
	clock := newReproClock(start)
	root := NewFallbackChainWithTimeout(NewCooldownTracker(), 120*time.Second)
	root.nowFunc = clock.Now
	root.waitFunc = reproNoWait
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
