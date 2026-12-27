package browser

// turn_end_test.go — the contract of turn_end.go, and of the spec's Behavioural
// Contract line "When a turn ends,
// everything temporary that it opened is gone" (FR-017 "Turn ends ... extra
// tabs close, also one that is still opening").
//
// Spec oracles used here, never read off the code:
//   - Steps run in reverse order: what was opened last goes first.
//   - EndTurn takes at most 15 s in total; all undo steps together at most
//     10 s; each step at most 5 s; the last 5 s are always kept for closing
//     the turn's own tabs. What was not undone is logged by name.
//   - Steps also run when the browser is gone, so files are still tidied up.
//   - On an error from atTurnEnd (no turn, or the turn is over — a Stop while
//     the thing was just opening) the undo has already run and the caller
//     stops; EndTurn must not run it a second time.
//   - release() drops the step; it may be called more than once.
//   - A second EndTurn does nothing.
//
// These tests need no Chrome: EndTurn and atTurnEnd touch only the manager's
// own bookkeeping, and the "browser gone" case is modelled by the unreachable
// CDP endpoint of controlTestCfg, whose every browser command fails at once.
// The one exception is the own-tabs row: a turn's own tab set lives in Chrome,
// so that row runs on a real Chrome and is the only one in this file that
// starts a browser.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// testsBaseTurnEndBudget is the spec's total EndTurn budget ("Limits at the
// end of a turn": 15 s in total), with one second of slack for the half-speed
// Mac this suite runs on. The Go timers inside EndTurn are wall-clock, so the
// machine's speed cannot stretch them; the slack only covers scheduling.
const testsBaseTurnEndBudget = 16 * time.Second

// testsBaseRecorder collects what the undo steps did, safe for the EndTurn
// goroutine-free sequential loop and for the cut-off steps' goroutines.
type testsBaseRecorder struct {
	mu     sync.Mutex
	ran    map[string]int
	order  []string
	starts map[string]time.Time
}

func newTestsBaseRecorder() *testsBaseRecorder {
	return &testsBaseRecorder{ran: map[string]int{}, starts: map[string]time.Time{}}
}

// step returns an undo closure named name. hang makes the closure block
// forever — the model of a step that hangs, which EndTurn must cut off rather
// than wait for. Even a hanging step records that it started.
func (r *testsBaseRecorder) step(name string, hang bool) func(context.Context) error {
	return func(ctx context.Context) error {
		r.mu.Lock()
		r.ran[name]++
		r.order = append(r.order, name)
		r.starts[name] = time.Now()
		r.mu.Unlock()
		if hang {
			<-make(chan struct{}) // never returns: a real hang
		}
		return nil
	}
}

func (r *testsBaseRecorder) count(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ran[name]
}

func (r *testsBaseRecorder) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.order...)
}

func (r *testsBaseRecorder) startedBefore(first, second string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok1 := r.starts[first]
	b, ok2 := r.starts[second]
	return ok1 && ok2 && a.Before(b)
}

// testsBaseCaptureLog captures everything the logger writes, via the file
// logger (the console logger has no capture seam). Returns a reader.
func testsBaseCaptureLog(t *testing.T) func() string {
	t.Helper()
	logFile := filepath.Join(t.TempDir(), "turn-end-test.log")
	prevLevel := logger.GetLevel()
	restoreConsole := logger.DisableConsole()
	t.Cleanup(restoreConsole)
	logger.SetLevel(logger.DEBUG)
	if err := logger.EnableFileLogging(logFile); err != nil {
		t.Fatalf("EnableFileLogging: %v", err)
	}
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prevLevel)
	})
	return func() string {
		data, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read capture log: %v", err)
		}
		return string(data)
	}
}

// testsBaseTurnCtx returns the context a tool call of this turn carries: the
// registry stamps the turn id, the test stamps it here.
func testsBaseTurnCtx(turnID string) context.Context {
	return tools.WithTurnID(context.Background(), turnID)
}

// testsBaseNoChromeRegistry registers the full browser tool set on a registry
// over a manager whose browser can never answer. Rows that only exercise the
// manager's own bookkeeping use it; nothing here ever starts Chrome.
func testsBaseNoChromeRegistry(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, controlTestCfg(t),
		security.NewSSRFChecker(nil),
		func(m *BrowserManager) ManagerResolver { return newFixedResolver(m) })
	t.Cleanup(mgr.Shutdown)
	return registry, mgr
}

// TestTurnEnd_StepsRunInReverseOrder — what was opened last is undone first.
// Spec: turn_end.go interface ("The steps of a turn run in reverse order").
func TestTurnEnd_StepsRunInReverseOrder(t *testing.T) {
	m := newTestManager(t, controlTestCfg(t))
	rec := newTestsBaseRecorder()

	ctx := testsBaseTurnCtx("turn-reverse-1")
	for _, name := range []string{"first-open", "second-open", "third-open"} {
		_, err := m.atTurnEnd(ctx, name, rec.step(name, false))
		require.NoError(t, err, "atTurnEnd on a live turn must register the step")
	}

	start := time.Now()
	m.EndTurn("turn-reverse-1")
	elapsed := time.Since(start)

	require.Equal(t, []string{"third-open", "second-open", "first-open"}, rec.names(),
		"steps must run in reverse registration order: what was opened last goes first")
	for _, name := range []string{"first-open", "second-open", "third-open"} {
		require.Equal(t, 1, rec.count(name), "step %s must run exactly once", name)
	}
	require.Less(t, elapsed, testsBaseTurnEndBudget, "EndTurn must return within the turn-end budget")
}

// TestTurnEnd_HangingStepIsCutOffAndLaterStepsStillRun — a step that never
// returns is cut off at its 5 s limit, is named in the log with the reason,
// and the steps after it (registered earlier, run later in reverse order)
// still run; EndTurn still returns within the budget.
func TestTurnEnd_HangingStepIsCutOffAndLaterStepsStillRun(t *testing.T) {
	readLog := testsBaseCaptureLog(t)
	m := newTestManager(t, controlTestCfg(t))
	rec := newTestsBaseRecorder()

	ctx := testsBaseTurnCtx("turn-hang-1")
	// Reverse run order: fast-tail (last registered), then the hanging step,
	// then fast-head. The hang must not stop fast-head.
	_, err := m.atTurnEnd(ctx, "fast-head", rec.step("fast-head", false))
	require.NoError(t, err)
	_, err = m.atTurnEnd(ctx, "test slow step bravo", rec.step("slow-bravo", true))
	require.NoError(t, err)
	_, err = m.atTurnEnd(ctx, "fast-tail", rec.step("fast-tail", false))
	require.NoError(t, err)

	start := time.Now()
	m.EndTurn("turn-hang-1")
	elapsed := time.Since(start)

	require.Equal(t, 1, rec.count("fast-tail"))
	require.Equal(t, 1, rec.count("fast-head"),
		"a step that hangs must not stop the steps after it")
	require.True(t, rec.startedBefore("slow-bravo", "fast-head"),
		"fast-head must run after the hanging step was cut off, not before it")
	require.Less(t, elapsed, testsBaseTurnEndBudget,
		"EndTurn must cut the hanging step off and still finish within the budget (took %s)", elapsed)

	logged := readLog()
	require.Contains(t, logged, "test slow step bravo",
		"what was not undone must be logged by name")
	require.Contains(t, logged, "context deadline exceeded",
		"the log must carry the real reason the step was cut off")
}

// TestTurnEnd_TwoHangingStepsStayWithinBudget — each step gets at most 5 s,
// and all undo steps together get at most 10 s of the 15 s total, so two
// hanging steps cannot push EndTurn past its budget. This is the observable
// half of "the last 5 s are always kept for closing the turn's own tabs".
func TestTurnEnd_TwoHangingStepsStayWithinBudget(t *testing.T) {
	m := newTestManager(t, controlTestCfg(t))
	rec := newTestsBaseRecorder()

	ctx := testsBaseTurnCtx("turn-hang-2")
	_, err := m.atTurnEnd(ctx, "hang-two", rec.step("hang-two", true))
	require.NoError(t, err)
	_, err = m.atTurnEnd(ctx, "hang-one", rec.step("hang-one", true))
	require.NoError(t, err)

	start := time.Now()
	m.EndTurn("turn-hang-2")
	elapsed := time.Since(start)

	require.Less(t, elapsed, testsBaseTurnEndBudget,
		"two hanging steps must be cut off at 5 s each and still fit the turn-end budget (took %s)", elapsed)
}

// TestTurnEnd_StopWhileOpeningRunsTheUndoAtOnce — a Stop (or any end of the
// turn) cancels the call's context while the thing it just opened is being
// registered. atTurnEnd must then report the error AND have run the undo
// already, so the caller stops as if the thing were never open.
func TestTurnEnd_StopWhileOpeningRunsTheUndoAtOnce(t *testing.T) {
	m := newTestManager(t, controlTestCfg(t))
	rec := newTestsBaseRecorder()

	ctx, cancel := context.WithCancel(testsBaseTurnCtx("turn-stop-1"))
	cancel() // the turn ended while the thing was just opening

	release, err := m.atTurnEnd(ctx, "phone view", rec.step("stop-undo", false))
	require.Error(t, err, "a cancelled call context must be refused")
	require.True(t, errors.Is(err, context.Canceled),
		"the refusal must carry the context's own reason, got: %v", err)
	require.Equal(t, 1, rec.count("stop-undo"),
		"the undo must already have run when atTurnEnd reports the error")
	require.NotNil(t, release, "a refused registration must still hand back a harmless release")

	release()
	release() // the returned release must be safe to call more than once

	m.EndTurn("turn-stop-1")
	require.Equal(t, 1, rec.count("stop-undo"),
		"EndTurn must not run an undo that atTurnEnd already ran")
}

// TestTurnEnd_NoTurnIDRunsTheUndoAndRefuses — a call that does not belong to
// a turn has no turn id. atTurnEnd refuses it and has already run the undo.
func TestTurnEnd_NoTurnIDRunsTheUndoAndRefuses(t *testing.T) {
	m := newTestManager(t, controlTestCfg(t))
	rec := newTestsBaseRecorder()

	release, err := m.atTurnEnd(context.Background(), "recording", rec.step("no-turn-undo", false))
	require.Error(t, err, "a call without a turn id does not belong to a turn and must be refused")
	require.True(t, errors.Is(err, errNoTurn), "the refusal must be errNoTurn, got: %v", err)
	require.Equal(t, 1, rec.count("no-turn-undo"),
		"the undo must have run even though there is no turn to remember the step for")

	release()
	m.EndTurn("") // a stray EndTurn for the empty id must be harmless too
	require.Equal(t, 1, rec.count("no-turn-undo"))
}

// TestTurnEnd_ReleasedStepDoesNotRun — release() drops the step for something
// that was closed before the turn ended; EndTurn must not run it.
func TestTurnEnd_ReleasedStepDoesNotRun(t *testing.T) {
	m := newTestManager(t, controlTestCfg(t))
	rec := newTestsBaseRecorder()

	ctx := testsBaseTurnCtx("turn-release-1")
	release, err := m.atTurnEnd(ctx, "released view", rec.step("released-undo", false))
	require.NoError(t, err)
	_, err = m.atTurnEnd(ctx, "kept view", rec.step("kept-undo", false))
	require.NoError(t, err)

	release()
	release() // may be called more than once

	m.EndTurn("turn-release-1")
	require.Equal(t, 0, rec.count("released-undo"),
		"a released step must not run when the turn ends")
	require.Equal(t, 1, rec.count("kept-undo"),
		"the steps that were not released must still run")
}

// TestTurnEnd_SecondEndTurnIsHarmless — the caller cannot double-undo: a
// second EndTurn for the same turn does nothing and returns at once.
func TestTurnEnd_SecondEndTurnIsHarmless(t *testing.T) {
	m := newTestManager(t, controlTestCfg(t))
	rec := newTestsBaseRecorder()

	ctx := testsBaseTurnCtx("turn-twice-1")
	_, err := m.atTurnEnd(ctx, "one view", rec.step("once-undo", false))
	require.NoError(t, err)

	m.EndTurn("turn-twice-1")
	require.Equal(t, 1, rec.count("once-undo"))

	start := time.Now()
	m.EndTurn("turn-twice-1") // must not panic, must not undo again
	require.Less(t, time.Since(start), 2*time.Second,
		"a second EndTurn has nothing left to do and must return at once")
	require.Equal(t, 1, rec.count("once-undo"),
		"a second EndTurn must not run the steps again")
}

// TestTurnEnd_BrowserGoneFileStepsStillRunAndEndIsQuick — the browser may be
// dead when the turn ends. The steps that do not need it (files to tidy up)
// still run, and nothing waits for the dead browser: EndTurn returns quickly,
// far inside the budget ("a browser that is gone costs no time").
func TestTurnEnd_BrowserGoneFileStepsStillRunAndEndIsQuick(t *testing.T) {
	// controlTestCfg points at an unreachable CDP endpoint: every browser
	// command fails at once, which is exactly "the browser is gone".
	m := newTestManager(t, controlTestCfg(t))

	dir := t.TempDir()
	tidy := func(ctx context.Context) error {
		return os.WriteFile(filepath.Join(dir, "tidied.txt"), []byte("done"), 0o600)
	}

	ctx := testsBaseTurnCtx("turn-gone-1")
	_, err := m.atTurnEnd(ctx, "recording folder", tidy)
	require.NoError(t, err)

	start := time.Now()
	m.EndTurn("turn-gone-1")
	elapsed := time.Since(start)

	b, err := os.ReadFile(filepath.Join(dir, "tidied.txt"))
	require.NoError(t, err, "the file step must still run when the browser is gone")
	require.Equal(t, "done", string(b))
	require.Less(t, elapsed, 3*time.Second,
		"a gone browser must cost no time: EndTurn must not consume the budget waiting for it (took %s)", elapsed)
}

// TestTurnEnd_OwnTabsStillCloseWhenAStepHangs is the last leg of "a step that
// hangs is cut off ... and the turn's own tabs still close", and of FR-017's
// "Turn ends ... Extra tabs close, also one that is still opening".
//
// Real Chrome: a turn's own tab set lives in Chrome (OpenTurnTab on the set
// key TabOwnerTurn derives), so this row starts a real browser, opens the
// turn's own tab, registers one hanging undo step, and calls EndTurn. The
// hanging step is cut off at its own limit, the tab still gets its reserved
// time, the tab set is gone afterwards, and EndTurn is back within the
// budget.
func TestTurnEnd_OwnTabsStillCloseWhenAStepHangs(t *testing.T) {
	_, m := testsBaseRealChromeRegistry(t)
	rec := newTestsBaseRecorder()

	turnID := "turn-own-tabs-1"
	ctx := testsBaseTurnCtx(turnID)
	own, err := TabOwnerTurn(turnID)
	require.NoError(t, err, "a non-empty turn id always derives an owner")
	sid := sessionKey(m.key, own)

	// The turn opens a tab of its own (FR-017, OpenTurnTab).
	tab, err := m.OpenTurnTab(ctx, sid)
	require.NoError(t, err, "OpenTurnTab on the turn's own set must open the turn's own tab")
	require.NotEmpty(t, tab.URL, "the turn's own tab exists in Chrome")

	// One undo step that hangs: EndTurn must cut it off, not wait for it.
	_, err = m.atTurnEnd(ctx, "test hanging undo", rec.step("own-tabs-hang", true))
	require.NoError(t, err)

	start := time.Now()
	m.EndTurn(turnID)
	elapsed := time.Since(start)

	require.Less(t, elapsed, testsBaseTurnEndBudget,
		"EndTurn must cut the hanging step off, close the turn's own tabs and still fit the budget (took %s)", elapsed)
	require.Equal(t, 1, rec.count("own-tabs-hang"),
		"the hanging step started (and was cut off, not dropped silently)")

	// The turn's own tab set is gone: the manager answers with the same
	// errOwnTabGone a later browser_open_tab of this turn would report
	// (turn_tabs.go owns that answer).
	_, addrErr := m.ownTabAddress(sid)
	require.Error(t, addrErr, "the turn's own tab set must be gone after EndTurn")
	require.ErrorIs(t, addrErr, errOwnTabGone,
		"a later call about the turn's own tabs is told they are gone, got: %v", addrErr)
}
