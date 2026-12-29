package browser

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"
)

const discoveryFailureCause = "discoveryFrameTreeStub: Page.getFrameTree discovery failed"

// discoveryFrameTreeStub is the closed transport stub for the discovery
// lifecycle: it serves Page.getFrameTree successfully until failDiscovery
// arms a genuine error for every subsequent serve, and rejects every other
// protocol command loudly so the fake-tab path can never reach the real
// transport (whose first chromedp.Run on a bare fixture context launches a
// real browser — issue #1081). Serves are recorded BEFORE any rejection, so
// even an alien command is named by the closed-surface assertion. firstServe
// closes on the stub's first serve — under this file's ordering that is the
// attach epoch's discovery — giving the test a channel-synchronized point
// (no sleep, no race winner) to arm the error strictly after the successful
// serve has executed; the receive on it is deadline-bounded (2 s, named
// failure) because it closes on the SUCCESS path only — an attach-epoch
// regression that never serves, or one whose discovery fails before arming,
// must fail with a name, not hang the package (CHECK F2).
type discoveryFrameTreeStub struct {
	mu         sync.Mutex
	failing    bool
	served     []string
	firstServe chan struct{}
	once       sync.Once
}

func newDiscoveryFrameTreeStub() *discoveryFrameTreeStub {
	return &discoveryFrameTreeStub{firstServe: make(chan struct{})}
}

// bind installs the stub on the view's runCDP seam. Must run BEFORE
// reg.Attach/rebindWatch so no watch epoch ever sees the real
// runCDPWithTimeout, and on the view the attach path actually resolves —
// pre-create it via the registry (create-or-reuse, live.go::view) exactly
// like the second-registry fixture-isolation fix in live_deadlock_test.go.
func (s *discoveryFrameTreeStub) bind(lv *LiveView) {
	lv.runCDP = func(ctx context.Context, _ time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if err := action.Do(ctx, liveInputExecutor(s.serve)); err != nil {
				return err
			}
		}
		return nil
	}
}

func (s *discoveryFrameTreeStub) serve(_ context.Context, method string, _, result any) error {
	s.mu.Lock()
	failing := s.failing
	s.served = append(s.served, method)
	s.mu.Unlock()
	if method != "Page.getFrameTree" {
		return fmt.Errorf("discoveryFrameTreeStub: unexpected protocol command %s on the fake-tab path", method)
	}
	if failing {
		return errors.New(discoveryFailureCause)
	}
	fixtureValue[*page.GetFrameTreeResult](result).FrameTree = &page.FrameTree{
		Frame: &cdp.Frame{ID: "fixture-main", LoaderID: "fixture-loader"},
	}
	s.once.Do(func() { close(s.firstServe) })
	return nil
}

// failDiscovery arms the genuine error for every subsequent serve; the next
// discovery is by construction the fresh watch epoch's.
func (s *discoveryFrameTreeStub) failDiscovery() {
	s.mu.Lock()
	s.failing = true
	s.mu.Unlock()
}

func (s *discoveryFrameTreeStub) servedMethods() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.served...)
}

// A failed discovery on the current rebound watch is an operator diagnostic,
// not a viewer status. A successful discovery must not produce that diagnostic.
func TestLiveDocumentDiscoveryErrorOnCurrentWatchIsLoggedNotSent(t *testing.T) {
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		m := newTestManagerWithFakeTabs(t)
		t.Cleanup(m.Shutdown)
		// This fixture opens fake tabs; host memory is outside its routing contract.
		m.memoryPressureFn = func(int) (bool, bool) { return false, true }
		reg := newLiveViewRegistry(m)
		t.Cleanup(reg.Shutdown)

		// reg is this test's second registry (newLiveViewRegistry overwrote the
		// fixture's tabs-changed callback), so the stub must go on the view the
		// attach path actually resolves: pre-create it here, bind the seam, then
		// Attach reuses the same view (live.go::view is create-or-reuse).
		stub := newDiscoveryFrameTreeStub()
		lv := reg.view(testSessionID)
		stub.bind(lv)

		_, err := m.Session(testSessionID) // tab 0
		require.NoError(t, err)
		tab1, err := m.OpenTab(testSessionID) // tab 1, becomes active
		require.NoError(t, err)
		require.True(t, tab1.Active)
		tab1Ctx, err := m.Session(testSessionID)
		require.NoError(t, err)

		statuses := make(chan string, 4)
		controlledByOther, err := reg.Attach(testSessionID, "viewer1", func(message string) { statuses <- message }, nil, nil)
		require.NoError(t, err)
		require.False(t, controlledByOther)
		t.Cleanup(func() { reg.Detach(testSessionID, "viewer1") })

		// Sanity: attach bound the view to the active tab — the stubbed instance
		// is the one the attach-time document watch uses.
		lv.mu.Lock()
		require.Equal(t, tab1Ctx, lv.tabCtx, "sanity: the live view must be bound to the active tab before the close")
		lv.mu.Unlock()

		// The attach epoch's discovery runs asynchronously; wait for its exact
		// serve on the stub's channel — this serve has executed when the receive
		// returns, so arming below can never retroactively fail it. The deadline
		// bounds the SETUP phase (CHECK F2): firstServe closes on the success
		// path only, so a regression that stops the attach epoch from ever
		// serving (watch not installed, serve dropped) — or one whose attach-time
		// discovery errors before this test arms — fails here with a name in ~2 s
		// instead of hanging the package for go test's 10-minute timeout.
		select {
		case <-stub.firstServe:
		case <-time.After(2 * time.Second):
			t.Fatalf("attach-time discovery never served; served=%v", stub.servedMethods())
		}

		// A successful frame discovery has NO emission path at all (its status
		// sources are the discovery error that did not happen and a death
		// broadcast that cannot fire before any context is canceled), so this
		// no-event assertion is structural, not a timed window.
		synctest.Wait()
		require.Empty(t, statuses, "a successful frame discovery on a current watch must not emit a status")
		require.Zero(t, countDocumentDiagnostics(t, logs, documentDiagnosticContains(discoveryFailureCause)), "successful discovery must not produce a failure diagnostic")

		// Arm the genuine discovery failure. The attach epoch serves its
		// discovery exactly once and has already served, so the next discovery is
		// by construction the fresh epoch's.
		stub.failDiscovery()

		// Close the ACTIVE tab — the real production path (BrowserManager.CloseTab
		// → notifyTabsChanged → onTabsChanged → rebindWatch(survivor,
		// initializePicture=false)) installs a new CURRENT watch epoch whose
		// discovery now fails. No capture session exists on this manager, so the
		// error takes initialize's no-capture emission arm instead of the
		// documented silent return.
		_, _, err = m.CloseTab(testSessionID, 1)
		require.NoError(t, err)
		survivorCtx, err := m.Session(testSessionID)
		require.NoError(t, err)
		require.NotEqual(t, tab1Ctx, survivorCtx, "sanity: the survivor must be a different tab context than the closed one")

		synctest.Wait()
		require.Empty(t, statuses, "the current watch's discovery failure must not reach the viewer")
		require.Equal(t, 1, countDocumentDiagnostics(t, logs, documentDiagnosticContains(discoveryFailureCause)), "the rebound watch's discovery cause must be logged exactly once")

		// Attribution + closed surface: the whole lifecycle served exactly two
		// protocol commands through the stub — the attach epoch's successful
		// discovery and the fresh epoch's failing one — so the diagnostic
		// traces to the production discovery path executing the genuine error,
		// not to any other command or a parallel emitter.
		served := stub.servedMethods()
		require.Len(t, served, 2, "the fake-tab lifecycle must serve exactly attach+rebind frame discovery: %v", served)
		for _, method := range served {
			require.Equal(t, "Page.getFrameTree", method,
				"the fake-tab lifecycle must not reach any protocol command beyond frame discovery: %v", served)
		}

		// View ownership: the production rebind moved the view onto the surviving
		// tab, so the erroring epoch is the current one and the closed tab's
		// obsolete epoch stays silent — suppression semantics intact, never
		// asserted to surface.
		lv.mu.Lock()
		require.Equal(t, survivorCtx, lv.tabCtx, "the view must follow the surviving tab — the erroring epoch is the current one")
		lv.mu.Unlock()
	})
}

// A failure during the attach epoch logs the actual discovery error, even
// without a capture, but does not publish an error status to that attachment.
func TestLiveDocumentDiscoveryErrorOnAttachEpochIsLoggedNotSent(t *testing.T) {
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		m := newTestManagerWithFakeTabs(t)
		t.Cleanup(m.Shutdown)
		// Same fixture contract as the rebind-epoch test: fake tabs, no host memory claim.
		m.memoryPressureFn = func(int) (bool, bool) { return false, true }
		reg := newLiveViewRegistry(m)
		t.Cleanup(reg.Shutdown)

		// Second-registry trap (audited pattern, live_deadlock_test.go): pre-create
		// the view, bind the stub on ITS seam, then Attach reuses the same view.
		stub := newDiscoveryFrameTreeStub()
		lv := reg.view(testSessionID)
		stub.bind(lv)
		stub.failDiscovery() // armed BEFORE Attach: the first discovery is the failing one.

		_, err := m.Session(testSessionID) // tab 0, active
		require.NoError(t, err)

		statuses := make(chan string, 4)
		controlledByOther, err := reg.Attach(testSessionID, "viewer1", func(message string) { statuses <- message }, nil, nil)
		require.NoError(t, err)
		require.False(t, controlledByOther)
		t.Cleanup(func() { reg.Detach(testSessionID, "viewer1") })

		synctest.Wait()
		require.Empty(t, statuses, "the attach epoch's discovery failure must not reach the viewer")
		require.Equal(t, 1, countDocumentDiagnostics(t, logs, documentDiagnosticContains(discoveryFailureCause)), "the attach epoch's discovery cause must be logged exactly once")

		// Attribution + closed surface: the whole lifecycle served exactly one
		// protocol command — the attach epoch's failing discovery — so the
		// diagnostic traces to the real attach path (Attach →
		// installDocumentWatchLocked → initialize), never a parallel emitter or
		// an earlier arm.
		served := stub.servedMethods()
		require.Len(t, served, 1, "the attach epoch must serve exactly one frame discovery: %v", served)
		require.Equal(t, "Page.getFrameTree", served[0],
			"the attach epoch must not reach any protocol command beyond frame discovery: %v", served)

		// Watch ownership sanity: the attach must have installed the document
		// watch synchronously — the failing epoch is the live view's own current
		// watch, not a detached one.
		lv.mu.Lock()
		require.NotNil(t, lv.documentWatch, "sanity: attach must install the document watch synchronously")
		lv.mu.Unlock()
	})
}
