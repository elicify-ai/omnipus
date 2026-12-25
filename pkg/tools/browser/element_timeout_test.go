package browser

// element_timeout_test.go — elementAwareTimeout's decision table, at the seam
// and without Chrome: probeLocatorFn is swapped exactly the way dialog_test.go
// swaps handleJavaScriptDialogFn, so every branch's message and its
// NOT-contents are asserted directly. The real-page half of the same contract
// lives in element_timeout_e2e_test.go; dialogAwareTimeout's own messages are
// unchanged and remain covered by dialog_test.go.
//
// The round-2 seam returns a locatorLook (found + MEASURED visible), because
// presence alone must never be promoted into a visibility claim, and the
// probe's budget derives from the tab's own context — asserted here with
// literal bounds, never by reading the program's constant back.

import (
	"context"
	"errors"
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
func swapProbeSeam(t *testing.T, fn func(context.Context, string) (locatorLook, error)) func() {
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
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		probeCalls++
		return locatorLook{}, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		"#probe", "#probe", false)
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
// page evidence says nothing matches a PLAIN CSS locator, so the message says
// NOT FOUND and names the locator, and the stuck-tab wording is gone
// entirely.
func TestElementTimeout_ProbeAbsent_ReportsNotFound(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	restore := swapProbeSeam(t, func(_ context.Context, sel string) (locatorLook, error) {
		if sel != ".absent-1995" {
			t.Errorf("the probe must receive the selector the failed call addressed; got %q", sel)
		}
		return locatorLook{Found: false}, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		".absent-1995", ".absent-1995", false)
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

// TestElementTimeout_MarkerGone_SaysPageChanged — a lost TEMPORARY marker
// (text=/role= resolution) is page evidence about the MARKER, never about the
// caller's locator: the page may have replaced the element with an equal one
// that still matches. The message must say the page changed and point at
// retrying — never "not found".
func TestElementTimeout_MarkerGone_SaysPageChanged(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		return locatorLook{Found: false}, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		`[data-omnipus-tsel="tok-123"]`, `text="hello"`, false)
	if !ok || err == nil {
		t.Fatal("a lost marker must be rewritten with the page-changed answer")
	}
	msg := err.Error()
	if !strings.Contains(msg, "matched first is gone") {
		t.Errorf("the message must say the element found first is gone — the page changed; got %q", msg)
	}
	if !strings.Contains(msg, "try the same") {
		t.Errorf("the message must point at retrying the locator; got %q", msg)
	}
	if strings.Contains(msg, "not found") {
		t.Errorf("marker absence must never become a not-found claim about the caller's locator; got %q", msg)
	}
	if strings.Contains(msg, "stopped answering") {
		t.Errorf("the page answered (nothing matches the marker); the tab is not stuck; got %q", msg)
	}
}

// TestElementTimeout_ProbePresentVisibilityAwait_ReportsNotVisible —
// browser_wait's answer for an element the look MEASURED hidden: the message
// says it did not become visible and points at the tool that reads presence.
// It must NOT claim the categorical falsehoods the pre-round-2 wording
// carried ("it exists but is hidden", "a visibility wait can never satisfy
// it") — the look measured hidden NOW; it cannot know the element will never
// become visible.
func TestElementTimeout_ProbePresentVisibilityAwait_ReportsNotVisible(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		return locatorLook{Found: true, Visible: false}, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_wait", context.DeadlineExceeded,
		"#ghost", "#ghost", true)
	if !ok || err == nil {
		t.Fatal("a present-but-measured-hidden element must be rewritten as not visible")
	}
	msg := err.Error()
	if !strings.Contains(msg, "did not become visible") {
		t.Errorf("the truthful answer for a measured-hidden element is that it did not become "+
			"visible in time; got %q", msg)
	}
	if !strings.Contains(msg, "measured") {
		t.Errorf("the hidden claim must be earned — the message must say the look measured it; got %q", msg)
	}
	if !strings.Contains(msg, "#ghost") {
		t.Errorf("the message must name the locator the agent used; got %q", msg)
	}
	if !strings.Contains(msg, "browser_get_text") {
		t.Errorf("the message must point at the tool that reads presence instead; got %q", msg)
	}
	for _, banned := range []string{"stopped answering", "browser_handle_dialog", "re-navigate",
		"it exists but is hidden", "can never satisfy"} {
		if strings.Contains(msg, banned) {
			t.Errorf("a measured-hidden element must never carry %q — hidden NOW is not hidden forever; got %q", banned, msg)
		}
	}
}

// TestElementTimeout_ProbeSeesVisible_SaysVisibleNowAndRetries — the look
// measured the element VISIBLE after the wait failed: the honest answer is
// that the element is there and visible NOW and that trying the same wait
// again is the right step, with the stale-tab advice as the second step. The
// pre-round-2 code answered this exact state with "it exists but is hidden"
// and "a visibility wait can never satisfy it" — the misdiagnosis the review
// proved with a page that reveals the element at the deadline.
func TestElementTimeout_ProbeSeesVisible_SaysVisibleNowAndRetries(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	mgr.NoteActivation(testSessionID, "a click")
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		return locatorLook{Found: true, Visible: true}, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_wait", context.DeadlineExceeded,
		"#late", "#late", true)
	if !ok || err == nil {
		t.Fatal("a present-and-visible element must be rewritten with the retry answer")
	}
	msg := err.Error()
	if !strings.Contains(msg, "visible right now") {
		t.Errorf("the message must say the element is visible NOW; got %q", msg)
	}
	if !strings.Contains(msg, "trying the same wait again") {
		t.Errorf("the message must point at retrying the same wait; got %q", msg)
	}
	for _, want := range []string{"browser_handle_dialog", "re-navigate"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the stale-tab advice must survive as the second step (%q); got %q", want, msg)
		}
	}
	// The main diagnosis clause must never call the element hidden or
	// missing. ("Stopped answering" appears only inside the deliberately
	// appended stale-tab ADVICE, whose presence the wants above pin.)
	for _, banned := range []string{"hidden", "did not become visible", "not found"} {
		if strings.Contains(msg, banned) {
			t.Errorf("a visible element must never be called %q; got %q", banned, msg)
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
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		return locatorLook{Found: true, Visible: true}, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		"#probe", "#probe", false)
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
// when even the tiny, freshly-budgeted look gets NO answer in time on a tab
// that is still alive, the tab really is stuck, and the message must be
// EXACTLY what dialogAwareTimeout has always returned — the non-locator
// tools' contract, unchanged.
func TestElementTimeout_ProbeUnavailable_MatchesDialogAwareTimeoutByteForByte(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	mgr.NoteActivation(testSessionID, "a click")
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		return locatorLook{}, context.DeadlineExceeded
	})
	defer restore()

	got, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		"#probe", "#probe", false)
	if !ok || got == nil {
		t.Fatal("a probe that gets no answer must still be rewritten as a stuck tab")
	}
	want, _ := dialogAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded)
	if got.Error() != want.Error() {
		t.Errorf("the probe-failed message must equal dialogAwareTimeout's verbatim; got:\n%s\nwant:\n%s",
			got.Error(), want.Error())
	}
}

// TestElementTimeout_ProbeScriptError_NamesTheCause — the page ANSWERED, with
// a script error: the cause must reach the message, never swallowed into the
// stuck-tab or not-found wording. This is the distinction the pre-round-2
// code did not make: every probe failure became "the tab stopped answering".
func TestElementTimeout_ProbeScriptError_NamesTheCause(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	probeErr := errors.New("cdp: Runtime.evaluate: TypeError: Cannot read properties of undefined")
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		return locatorLook{}, probeErr
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		"#probe", "#probe", false)
	if !ok || err == nil {
		t.Fatal("a probe script error must be rewritten with the cause named")
	}
	msg := err.Error()
	if !strings.Contains(msg, "the final check") {
		t.Errorf("the message must say the FINAL CHECK failed, not the tab; got %q", msg)
	}
	if !strings.Contains(msg, probeErr.Error()) {
		t.Errorf("the cause must be in the message verbatim; got %q", msg)
	}
	if !strings.Contains(msg, "retry") {
		t.Errorf("the message must point at retrying; got %q", msg)
	}
	for _, banned := range []string{"stopped answering", "not found"} {
		if strings.Contains(msg, banned) {
			t.Errorf("a page that answers with an error has ANSWERED — never %q; got %q", banned, msg)
		}
	}
}

// TestElementTimeout_TabGone_SaysSo — no live tab behind the session (closed,
// crashed, stopped): there is nothing left to check, and the message says
// that — never the stuck-tab text, which would send the agent answering
// dialogs on a tab that does not exist.
func TestElementTimeout_TabGone_SaysSo(t *testing.T) {
	// A manager with NO session entry: the bootstrapped Chrome-free manager
	// of the dialog tests, minus the fake session.
	mgr := newDialogManager(t)
	probeCalls := 0
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		probeCalls++
		return locatorLook{Found: false}, nil
	})
	defer restore()

	err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		"#probe", "#probe", false)
	if !ok || err == nil {
		t.Fatal("a gone tab must be rewritten with the tab-gone answer")
	}
	msg := err.Error()
	if !strings.Contains(msg, "tab went away") {
		t.Errorf("the message must say the tab went away; got %q", msg)
	}
	if strings.Contains(msg, "stopped answering") {
		t.Errorf("a tab that does not exist is not a tab that stopped answering; got %q", msg)
	}
	if probeCalls != 0 {
		t.Errorf("the probe must not run against a tab that is not there; ran %d times", probeCalls)
	}
}

// TestElementTimeout_NonTimeout_PassesThroughWithoutProbe — a real, specific
// failure is never rewritten, and the probe never runs for one.
func TestElementTimeout_NonTimeout_PassesThroughWithoutProbe(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	probeCalls := 0
	restore := swapProbeSeam(t, func(context.Context, string) (locatorLook, error) {
		probeCalls++
		return locatorLook{}, nil
	})
	defer restore()

	if err, ok := elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.Canceled,
		"#probe", "#probe", false); ok || err != nil {
		t.Errorf("a non-timeout error must pass through untouched; got (%v, %v)", err, ok)
	}
	if probeCalls != 0 {
		t.Errorf("the probe must not run for a non-timeout error; ran %d times", probeCalls)
	}
}

// TestElementTimeout_ProbeBudgetIsItsOwn — the look's budget, pinned with
// LITERAL bounds (2.9s–3.1s), never by reading elementProbeTimeout back: a
// future edit that doubles the cap fails here instead of moving its own
// oracle. The deadline is carried by a context derived from the tab's own
// context, so a caller whose wait budget already expired cannot shrink it —
// the real-page half of that assertion is TestElementTimeout_E2E_PageLimit-
// ExpiresBeforeTheWait.
func TestElementTimeout_ProbeBudgetIsItsOwn(t *testing.T) {
	mgr := newElementTimeoutManager(t)
	var gotBudget time.Duration
	budgetSeen := false
	restore := swapProbeSeam(t, func(ctx context.Context, _ string) (locatorLook, error) {
		if deadline, ok := ctx.Deadline(); ok {
			gotBudget = time.Until(deadline)
			budgetSeen = true
		}
		return locatorLook{Found: false}, nil
	})
	defer restore()

	_, _ = elementAwareTimeout(mgr, testSessionID, "browser_get_text", context.DeadlineExceeded,
		"#probe", "#probe", false)

	if !budgetSeen {
		t.Fatal("the probe must run with a bounded context")
	}
	// LITERAL three-second pin (±100ms of scheduling tolerance). Change the
	// shipped cap only together with this number and the documented limit.
	if gotBudget > 3100*time.Millisecond || gotBudget < 2900*time.Millisecond {
		t.Errorf("the look must carry its own three-second budget (literal pin), got %s — "+
			"a caller-sized budget would double a dead tab's wait", gotBudget)
	}
}
