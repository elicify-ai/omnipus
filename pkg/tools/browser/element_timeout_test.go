package browser

// element_timeout_test.go — elementAwareTimeout's decision table, at the seam
// and without Chrome: probeLocatorFn is swapped exactly the way dialog_test.go
// swaps handleJavaScriptDialogFn, so every branch's message and its
// NOT-contents are asserted directly. The real-page half of the same contract
// lives in element_timeout_e2e_test.go; dialogAwareTimeout's own messages are
// unchanged and remain covered by dialog_test.go.

import (
	"context"
	"strings"
	"testing"
	"time"
)

// newElementTimeoutManager is the Chrome-free manager the diagnosis tests run
// against: one fake session, no pending dialog unless the test seeds one.
func newElementTimeoutManager(t *testing.T) *BrowserManager {
	t.Helper()
	mgr := newDialogManager(t)
	fakeSession(t, mgr, testSessionID)
	return mgr
}

// swapProbeSeam replaces the page-check seam for the duration of a test.
func swapProbeSeam(t *testing.T, fn func(context.Context, string) (bool, error)) func() {
	t.Helper()
	prev := probeLocatorFn
	probeLocatorFn = fn
	restore := func() { probeLocatorFn = prev }
	t.Cleanup(restore)
	return restore
}

// TestElementTimeout_DialogRecorded_NamesDialogAndSkipsProbe — a RECORDED
// dialog is the answer; the probe must never run against a renderer that
// dialog has wedged, because the probe could only burn its own budget getting
// no answer.
func TestElementTimeout_DialogRecorded_NamesDialogAndSkipsProbe(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	seedDialogOnActiveTab(t, mgr, testSessionID, &PendingDialog{Type: "confirm", Message: "Leave site?"})

	probeCalls := 0
	restore := swapProbeSeam(t, func(context.Context, string) (bool, error) {
		probeCalls++
		return false, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		context.Background(), "#probe", "#probe", false)
	if !ok || err == nil {
		t.Fatal("a recorded dialog must be rewritten, not passed through")
	}
	msg := err.Error()
	for _, want := range []string{"browser_handle_dialog", "confirm", "Leave site?"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the confirmed-dialog message must name %q; got %q", want, msg)
		}
	}
	if strings.Contains(msg, "not found") {
		t.Errorf("an open dialog must never be reported as a missing element; got %q", msg)
	}
	if probeCalls != 0 {
		t.Errorf("a recorded dialog must be reported WITHOUT probing the renderer it wedges; probe ran %d times", probeCalls)
	}
}

// TestElementTimeout_ProbeAbsent_ReportsNotFound — the issue #1995 branch:
// page evidence says nothing matches, so the message says NOT FOUND and names
// the locator, and the stuck-tab wording is gone entirely.
func TestElementTimeout_ProbeAbsent_ReportsNotFound(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	restore := swapProbeSeam(t, func(_ context.Context, sel string) (bool, error) {
		if sel != ".absent-1995" {
			t.Errorf("the probe must receive the selector the failed call addressed; got %q", sel)
		}
		return false, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		context.Background(), ".absent-1995", ".absent-1995", false)
	if !ok || err == nil {
		t.Fatal("a probe-confirmed absent element must be rewritten as not found")
	}
	msg := err.Error()
	if !strings.Contains(msg, `element ".absent-1995" not found`) {
		t.Errorf("the message must say NOT FOUND and name the locator the agent used; got %q", msg)
	}
	for _, banned := range []string{"stopped answering", "browser_handle_dialog", "re-navigate", "may have an open dialog"} {
		if strings.Contains(msg, banned) {
			t.Errorf("a missing element must never carry the stuck-tab wording %q; got %q", banned, msg)
		}
	}
}

// TestElementTimeout_ProbePresentVisibilityAwait_ReportsNotVisible —
// browser_wait's truthful answer (R2): the element EXISTS but never satisfied
// a visibility wait.
func TestElementTimeout_ProbePresentVisibilityAwait_ReportsNotVisible(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	restore := swapProbeSeam(t, func(context.Context, string) (bool, error) { return true, nil })
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_wait", context.DeadlineExceeded,
		context.Background(), "#ghost", "#ghost", true)
	if !ok || err == nil {
		t.Fatal("a present-but-hidden element must be rewritten as not visible")
	}
	msg := err.Error()
	if !strings.Contains(msg, "did not become visible") {
		t.Errorf("the truthful answer for an element that exists but is hidden is that it did not "+
			"become visible in time; got %q", msg)
	}
	if !strings.Contains(msg, "#ghost") {
		t.Errorf("the message must name the locator the agent used; got %q", msg)
	}
	if !strings.Contains(msg, "browser_get_text") {
		t.Errorf("the message must point at the tool that reads presence instead; got %q", msg)
	}
	for _, banned := range []string{"stopped answering", "browser_handle_dialog", "re-navigate"} {
		if strings.Contains(msg, banned) {
			t.Errorf("a hidden element must never carry the stuck-tab wording %q; got %q", banned, msg)
		}
	}
}

// TestElementTimeout_ProbePresentPresenceAwait_KeepsStuckTabAdvice — the
// stale-state case the R3 note describes: the element IS on the page, only
// presence was awaited, so the deadline is stale tab state. Today's recovery
// advice stands verbatim (verb, wedge wording, re-navigate, the last-action
// note), prefixed with the evidence that the element is there.
func TestElementTimeout_ProbePresentPresenceAwait_KeepsStuckTabAdvice(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	mgr.NoteActivation(testSessionID, "a click")
	restore := swapProbeSeam(t, func(context.Context, string) (bool, error) { return true, nil })
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		context.Background(), "#probe", "#probe", false)
	if !ok || err == nil {
		t.Fatal("a present element under a failed presence wait must be rewritten with the stale-state advice")
	}
	msg := err.Error()
	if !strings.Contains(msg, `element "#probe" IS on the page`) {
		t.Errorf("the message must say the element is present — the deadline is stale state, not a "+
			"missing element; got %q", msg)
	}
	for _, want := range []string{"browser_handle_dialog", "wedged", "re-navigate", "after a click"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the recovery advice must survive verbatim (%q); got %q", want, msg)
		}
	}
}

// TestElementTimeout_ProbeUnavailable_MatchesDialogAwareTimeoutByteForByte —
// when even the tiny probe gets no answer, the tab really is stuck, and the
// message must be EXACTLY what dialogAwareTimeout has always returned — the
// non-locator tools' contract, unchanged.
func TestElementTimeout_ProbeUnavailable_MatchesDialogAwareTimeoutByteForByte(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	mgr.NoteActivation(testSessionID, "a click")
	restore := swapProbeSeam(t, func(context.Context, string) (bool, error) {
		return false, context.DeadlineExceeded
	})
	defer restore()

	got, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		context.Background(), "#probe", "#probe", false)
	if !ok || got == nil {
		t.Fatal("a probe that gets no answer must still be rewritten as a stuck tab")
	}
	want, _ := dialogAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded)
	if got.Error() != want.Error() {
		t.Errorf("the probe-failed message must equal dialogAwareTimeout's verbatim; got:\n%s\nwant:\n%s",
			got.Error(), want.Error())
	}
}

// TestElementTimeout_NonTimeout_PassesThroughWithoutProbe — a real, specific
// failure is never rewritten, and the probe never runs for one.
func TestElementTimeout_NonTimeout_PassesThroughWithoutProbe(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	probeCalls := 0
	restore := swapProbeSeam(t, func(context.Context, string) (bool, error) {
		probeCalls++
		return false, nil
	})
	defer restore()

	if err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.Canceled,
		context.Background(), "#probe", "#probe", false); ok || err != nil {
		t.Errorf("a non-timeout error must pass through untouched; got (%v, %v)", err, ok)
	}
	if probeCalls != 0 {
		t.Errorf("the probe must not run for a non-timeout error; ran %d times", probeCalls)
	}
}

// TestElementTimeout_ProbeBudgetIsItsOwn — R3's bound, pinned at the seam:
// the probe's context carries elementProbeTimeout, NOT the caller's wait
// budget, so a dead tab costs wait + a small constant, never a second wait.
func TestElementTimeout_ProbeBudgetIsItsOwn(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	var gotBudget time.Duration
	budgetSeen := false
	restore := swapProbeSeam(t, func(ctx context.Context, _ string) (bool, error) {
		if deadline, ok := ctx.Deadline(); ok {
			gotBudget = time.Until(deadline)
			budgetSeen = true
		}
		return false, nil
	})
	defer restore()

	_, _ = elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		context.Background(), "#probe", "#probe", false)

	if !budgetSeen {
		t.Fatal("the probe must run with a bounded context")
	}
	if gotBudget > elementProbeTimeout+100*time.Millisecond || gotBudget < elementProbeTimeout-100*time.Millisecond {
		t.Errorf("the probe must carry its own %s budget, got %s — a caller-sized budget would double "+
			"a dead tab's wait", elementProbeTimeout, gotBudget)
	}
}
