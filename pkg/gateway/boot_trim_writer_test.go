package gateway

// The boot cache-trim sweep's WaitGroup membership (TempDir-cleanup family
// #1644/#1695, CHECK 1 finding F5). The sweep is ctx-unaware
// (TrimAllEligible runs to completion), and per profile it CREATES a sibling
// .chrome.lock file and REMOVES the allow-listed cache directories, so a
// sweep the drain does not join keeps writing into the home after the drain
// returned.
//
// The fixture HOLDS the REAL pool's boot sweep at its entry (the
// bootCacheTrimScheduleFn seam, same shape as the primer test's
// primeUnknownWindowsFn), delivers the drain's cancel while it is held,
// then releases it so the whole real walk over every planted profile runs
// AFTER the cancel. The verdict is event order, not elapsed time:
//
//   - while the sweep is held, a drain that has returned is a proven
//     violation (the sweep cannot have finished);
//   - after release, the sweep's completion must precede the drain's return
//     in the process-wide event sequence (bootStampEvent, the same oracle as
//     the preprovision download test);
//   - the home must be quiescent afterwards.
//
// CHECK 4 finding R3 (2026-11-08): the previous fixture raced a REAL
// 1200-profile walk against the REAL 10 s drain budget and asserted the join
// from the budget-bounded return. On a heavily loaded runner the walk took
// ~13 s, the bounded drain gave up by design ("did not stop within the
// shutdown budget; continuing"), and the test failed although the join was
// intact — it measured CPU speed, not the join. The drain here runs under a
// test-owned context with no wall-clock deadline, so it returns only when
// the join completes; the budget's own semantics are pinned separately by
// TestStopBootWritersOnCleanup_BudgetStartsAtCleanup.
import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

// trimKillProfiles is the planted-profile count. The gate, not the count,
// keeps the sweep in flight across the drain's cancel; the count keeps the
// released walk long enough that an unjoined drain also loses the
// post-release event-order race and leaves writes for the quiescence check.
const trimKillProfiles = 1200

// trimHangGuard bounds the waits below that only a genuinely broken boot or
// drain can exceed. It is a hang guard, never a verdict: no assertion
// compares elapsed time against it.
const trimHangGuard = 2 * time.Minute

// gatedBootTrimPool wraps the REAL *browser.BrowserPool handed to the boot
// cache-trim schedule. Its FIRST TrimAllEligible (the boot sweep, FR-072
// trigger 2) signals entry, waits for the test's release, runs the REAL
// sweep, and stamps its completion in the process-wide event order before
// signalling done. Later calls (scheduled sweeps) pass straight through.
type gatedBootTrimPool struct {
	browserCacheTrimScheduler
	realPool bool // the wrapped scheduler is the real pool; written before entered closes

	once    sync.Once
	entered chan struct{}
	release chan struct{}
	done    chan struct{}

	trimmed   int            // profiles the released real sweep trimmed; written before done closes
	doneStamp bootEventStamp // the sweep's completion in the event order; written before done closes
}

func (g *gatedBootTrimPool) TrimAllEligible() []browser.TrimResult {
	first := false
	g.once.Do(func() { first = true })
	if !first {
		return g.browserCacheTrimScheduler.TrimAllEligible()
	}
	close(g.entered)
	<-g.release
	results := g.browserCacheTrimScheduler.TrimAllEligible()
	g.trimmed = len(results)
	g.doneStamp = bootStampEvent()
	close(g.done)
	return results
}

// TestTrimSweep_JoinedBeforeHomeRemoval kills the writer mutant that drops
// the cache-trim goroutine from the boot WaitGroup, with the REAL pool and
// the REAL sweep: the drain must return only after the sweep it cancelled
// has finished walking every profile, so the home is unchanged afterwards.
func TestTrimSweep_JoinedBeforeHomeRemoval(t *testing.T) {
	home, _ := bootFixture(t)
	bootEditedPlan(t, home)
	// Hermetic: this test needs the REAL pool and the REAL trim sweep, but
	// not the managed-Chromium fetch the same boot kicks off — on a networked
	// machine that would start a real download into the very home the
	// assertions below watch. The swap is this test's only transport effect
	// and is restored on cleanup.
	oldTransport := http.DefaultTransport
	http.DefaultTransport = bootDownloadTransport(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("trim-sweep instrument forbids external request: " + r.URL.Host)
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	profileRoot := filepath.Join(home, "browser", "profiles")
	for i := 0; i < trimKillProfiles; i++ {
		profile := filepath.Join(profileRoot, "ws-tw"+fmt.Sprintf("%04d", i))
		cache := filepath.Join(profile, "Default", "Cache")
		require.NoError(t, os.MkdirAll(cache, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(cache, "blob"), []byte("cache-bytes"), 0o600))
	}

	gate := &gatedBootTrimPool{entered: make(chan struct{}), release: make(chan struct{}), done: make(chan struct{})}
	oldSchedule := bootCacheTrimScheduleFn
	bootCacheTrimScheduleFn = func(ctx context.Context, pool browserCacheTrimScheduler) {
		_, gate.realPool = pool.(*browser.BrowserPool)
		gate.browserCacheTrimScheduler = pool
		runBrowserCacheTrimSchedule(ctx, gate)
	}
	// Registered first so it runs LAST: the seam is restored only after the
	// cleanup drain below has joined the goroutine that read it.
	t.Cleanup(func() { bootCacheTrimScheduleFn = oldSchedule })

	rc := &runContextWithOptions{ctx: context.Background(), homePath: home, configPath: filepath.Join(home, "config.json"), allowEmptyStartup: true}
	err, stop := rc.loadConfigAndProvider()
	require.NoError(t, err)
	require.False(t, stop)
	rc.provider = &restMockProvider{}
	err, stop = rc.initializeAgentLoop()
	require.NoError(t, err)
	require.False(t, stop)
	stopBootWritersOnCleanup(t, rc)
	// Registered after the drain cleanup so it runs BEFORE it: a failing
	// assertion never leaves the sweep held for the cleanup drain to wait on.
	t.Cleanup(func() {
		select {
		case <-gate.release:
		default:
			close(gate.release)
		}
	})

	select {
	case <-gate.entered:
	case <-time.After(trimHangGuard):
		t.Fatal("instrument: the boot cache-trim sweep never started")
	}
	require.True(t, gate.realPool, "instrument: the boot cache-trim schedule must be handed the REAL *browser.BrowserPool")

	// The drain's budget is injected: a context with no wall-clock deadline,
	// so the drain returns only when the join completes, whatever the
	// machine's load. Production's bounded budget is not what this test
	// proves.
	drainCtx, drainCancel := context.WithCancel(context.Background())
	defer drainCancel()
	drainReturned := make(chan struct{})
	var drainStamp bootEventStamp
	go func() {
		rc.stopBootBackgroundWriters(drainCtx)
		drainStamp = bootStampEvent()
		close(drainReturned)
	}()

	// The drain's first act is the cancel: once it is delivered the sweep is
	// provably in flight ACROSS the cancel (entered, held, not finished).
	select {
	case <-rc.bootBackgroundCtx.Done():
	case <-time.After(trimHangGuard):
		t.Fatal("instrument: the boot drain never delivered its cancel")
	}
	// A correct drain is joined on the held sweep here; a trim-dropping
	// drain is back as soon as the other writers exit. While the sweep is
	// held it cannot have finished, so ANY return now is the proven
	// violation — no threshold is part of the verdict.
	select {
	case <-drainReturned:
		t.Fatal("boot drain returned while the boot cache-trim sweep was still held: the sweep was not joined by the boot WaitGroup")
	case <-time.After(250 * time.Millisecond):
		// still waiting on the held sweep — the join is holding it
	}
	close(gate.release)

	select {
	case <-drainReturned:
	case <-time.After(trimHangGuard):
		t.Fatal("boot drain never returned after the held cache-trim sweep was released")
	}
	select {
	case <-gate.done:
	case <-time.After(trimHangGuard):
		t.Fatal("the released boot cache-trim sweep never finished")
	}
	switch callerReturnedBeforeBodyClosed(drainStamp, gate.doneStamp) {
	case joinLegal:
		// joined: the sweep finished before the drain returned.
	case joinInverted:
		t.Fatal("boot drain returned before the released cache-trim sweep finished walking: the sweep was cancelled but NOT joined")
	default:
		t.Fatalf("the join oracle is missing event-order evidence (drain stamped: %v, sweep stamped: %v); missing evidence fails, it is never accepted",
			drainStamp.set, gate.doneStamp.set)
	}
	require.Equal(t, trimKillProfiles, gate.trimmed,
		"the released REAL sweep must walk and trim every planted profile after the cancel (it is ctx-unaware)")

	select {
	case <-rc.bootBackgroundDone:
	default:
		t.Fatal("boot background writers were not joined by the teardown drain")
	}
	// Post-drain the home must be EXACTLY as the drain left it. On the
	// unjoined mutant the remaining profiles' locks and cache removals land
	// here and fail this line.
	watchHomeQuiescent(t, home, homeTree(t, home))
}
