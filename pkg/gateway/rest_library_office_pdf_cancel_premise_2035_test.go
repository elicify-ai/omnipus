package gateway

// Epic #2035 (epic #2034 landing 2) RED test T-08 — spec §4 item 7 / FR-005.
//
// FR-005: TestLibraryOfficePDF_RouteOwnsItsBudget504 must end cleanly —
// cancel the request while the slot is held, wait for the handler with a
// bounded guard, and only then release the holder. That test is real wall
// clock (~150 s in its guard path), so this file does NOT run it and does
// not rewrite it; per the RED brief it (a) pins here, fast, the runtime
// premise the rewritten guard path relies on, and (b) states the required
// change, recorded in the RED report for the GREEN step (same test author):
//
//	Change TestLibraryOfficePDF_RouteOwnsItsBudget504's guard path from
//	    case <-time.After(preview.CallTimeout + 30*time.Second):
//	        held.Release() // lets the stuck request end so the goroutine does not leak
//	        t.Fatalf(...)
//	    held.Release()
//	to the FR-005 order: build the request with a cancellable context,
//	then in the guard path cancel the request WHILE the slot is still
//	held, bounded-wait for the handler goroutine to return, and only then
//	release the holder. The normal path releases after the answer as
//	today. Assertions to keep/require: the handler goroutine always
//	returns before the test ends (no leak in either path), and the
//	measurement window still spans the route's own budget.
//
// What this file proves (2026-12-01, baseline e04061b4c): cancelling a
// route request while the office slot is held makes the handler return
// promptly (Admit selects on ctx.Done(); the route maps ConvertCancelled by
// returning without a body), leaves no goroutine behind, and leaves the
// slot machinery working for a following conversion. This passes today —
// it is the premise pin FR-005's rewrite stands on, deliberately kept as a
// fast regression guard; it is NOT the red of item 7. The red of item 7 is
// the guard-path change above, which cannot be exercised without the real
// 120 s budget (the brief forbids running it here).
//
// Round 3 (review F3): the cancel no longer races the launch — the request
// is first PROVEN queued (parked in preview.(*Service).Admit, observed via
// runtime.Stack below), and only then cancelled. Under the reviewer's
// regression (admission rejects an already-cancelled context on entry and
// stops reacting to a later cancel), the old test could still pass with the
// cancel winning the race; this one fails at the bounded wait.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Round 3 (review F3): the two runtime.Stack substrings that identify OUR
// request parked in the admission wait. handleLibraryOfficePDF's conversion
// takes Admit(ctx, true) itself on a cache miss
// (pkg/preview/office_convert.go::ConvertOffice), the office slot's capacity
// is 1 (preview.maxOfficeRuns) and this test holds it — so a goroutine whose
// stack carries both the route entry and (*Service).Admit is waiting for
// THAT held slot, not for anything else. This observation is the test-owned
// synchronization boundary the old test lacked: it cancelled immediately
// after launching the goroutine, so the cancel could win the race and the
// test exercised a request that was never queued.
//
// Round 4 (delta D3): the two frames must live in ONE goroutine block of
// the dump (blocks are separated by blank lines), not merely somewhere in
// the all-goroutine dump. Round 3's two bare strings.Contains calls over the
// whole dump also passed a dump where the frames live in TWO goroutines —
// e.g. the handler merely near admission while some UNRELATED goroutine
// sits in (*Service).Admit — which is no proof that THIS request is queued.
// The detector control test below pins the split-frame rejection.
const (
	handlerEntryFrame    = "gateway.(*restAPI).HandleLibrary"
	queuedAdmissionFrame = "pkg/preview.(*Service).Admit"
)

// goroutineQueuedAtAdmission reports whether ONE goroutine block carries
// both the route entry and the admission frame — i.e. that request is
// parked in preview.(*Service).Admit below its HandleLibrary frame.
func goroutineQueuedAtAdmission(block string) bool {
	return strings.Contains(block, handlerEntryFrame) && strings.Contains(block, queuedAdmissionFrame)
}

// dumpHasQueuedRequest splits a runtime.Stack dump into per-goroutine
// blocks (blank-line separated) and qualifies only a block carrying BOTH
// frames. A dump where the frames live in two different goroutines never
// qualifies (delta D3).
func dumpHasQueuedRequest(dump string) bool {
	for _, block := range strings.Split(dump, "\n\n") {
		if goroutineQueuedAtAdmission(block) {
			return true
		}
	}
	return false
}

// requestQueuedAtAdmission reports whether some goroutine is parked in
// preview.(*Service).Admit BELOW the route entry this test launched, on the
// SAME stack — i.e. the live request has reached the held-slot wait and is
// queued there (not merely launched, not already answered, and not a
// different goroutine's admission wait).
func requestQueuedAtAdmission() bool {
	buf := make([]byte, 2<<20) // 2 MiB: every goroutine stack of this test process
	n := runtime.Stack(buf, true)
	return dumpHasQueuedRequest(string(buf[:n]))
}

// TestLibraryOfficePDF_QueuedDetector_RequiresBothFramesInOneGoroutineBlock
// is the detector control for the round-4 premise (delta D3, fed synthetic
// blocks so it never depends on live scheduling): one goroutine carrying
// both frames qualifies; the frames split across two goroutines do NOT —
// the shape round 3's whole-dump oracle wrongly accepted; the admission
// frame alone does not either.
func TestLibraryOfficePDF_QueuedDetector_RequiresBothFramesInOneGoroutineBlock(t *testing.T) {
	combined := "goroutine 7 [select]:\n" +
		"main.proc()\n\t/x.go:1 +0x1\n" +
		"github.com/elicify-ai/omnipus/" + queuedAdmissionFrame + "(...)\n\t/y.go:2 +0x2\n" +
		"github.com/elicify-ai/omnipus/" + handlerEntryFrame + "(...)\n\t/z.go:3 +0x3\n"
	require.True(t, dumpHasQueuedRequest(combined),
		"instrument: one goroutine parked in preview.(*Service).Admit below its HandleLibrary frame must qualify (delta D3)")

	split := "goroutine 7 [chan receive]:\n" +
		"github.com/elicify-ai/omnipus/" + handlerEntryFrame + "(...)\n\t/z.go:3 +0x3\n\n" +
		"goroutine 9 [select]:\n" +
		"github.com/elicify-ai/omnipus/" + queuedAdmissionFrame + "(...)\n\t/y.go:2 +0x2\n"
	require.False(t, dumpHasQueuedRequest(split),
		"instrument: the two frames living in TWO goroutine blocks must NOT qualify — a handler merely near admission beside an unrelated Admit waiter is not THIS request parked at the held slot (delta D3)")

	admitOnly := "goroutine 9 [select]:\n" +
		"github.com/elicify-ai/omnipus/" + queuedAdmissionFrame + "(...)\n\t/y.go:2 +0x2\n"
	require.False(t, dumpHasQueuedRequest(admitOnly),
		"instrument: the admission frame alone must NOT qualify — the route entry must be on the same stack (delta D3)")
}

func TestLibraryOfficePDF_CancelWhileSlotHeld_HandlerReturnsBeforeRelease(t *testing.T) {
	f := newOfficePdfFixture(t)
	// Route existence is probed with a NON-stall file: a stall input on a
	// free slot would run the route's own 120 s budget (that is the
	// real-program CI job's row, not this test's).
	f.seed(t, "follow.docx", officePdfData(t, "after the cancel"))
	requireRouteExists(t, f.get(t, "follow.docx"))

	f.seed(t, "cancel.docx", officePdfStallData(t))
	svc := officePdfSharedStallOffice(t, f)
	held, err := svc.Admit(context.Background(), true)
	require.NoError(t, err, "instrument: the slot is free; the test takes it to model a busy office slot")

	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/library/"+f.wsID+"/office-pdf?path="+url.QueryEscape("cancel.docx"), nil).WithContext(ctx)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		f.api.HandleLibrary(w, req)
		done <- w
	}()

	// Round 3 (review F3): prove the request is QUEUED — parked in
	// preview.(*Service).Admit waiting for the held office slot — BEFORE
	// cancelling, so the cancel below cannot win a launch race. Round 4
	// (delta D3): "queued" means BOTH frames on ONE goroutine stack (see
	// requestQueuedAtAdmission). Then confirm the handler has not already
	// returned: nothing else can free the slot, so a returned handler here
	// means the request never queued.
	require.Eventually(t, requestQueuedAtAdmission, 10*time.Second, 5*time.Millisecond,
		"the request must be provably parked in preview.(*Service).Admit below its HandleLibrary frame (one goroutine stack) waiting for the held office slot before the cancel (spec §4 item 7 / FR-005 cancels an ALREADY-QUEUED request; without this observation the test exercises a request cancelled before it ever waited, and split-frame snapshots prove nothing — delta D3)")
	select {
	case <-done:
		t.Fatal("the handler returned before the cancel — the request was never queued at the held slot; the queued-cancel premise is broken (F3)")
	default:
	}

	// Cancel WHILE the slot is held and the request is queued in admission,
	// before any release (FR-005's order).
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the handler did not return within 10s of the request being cancelled while the slot was held — FR-005's cancel-then-bounded-wait-then-release order cannot work (spec item 7)")
	}
	// The holder is still held here: the release below is the FIRST one, so
	// the handler returned without it. (The cancelled case writes no
	// response body by design — the client went away — so nothing is
	// asserted about the recorder.)

	// No goroutine is left running: the count settles back to the baseline.
	settleDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(settleDeadline) && runtime.NumGoroutine() > before+2 {
		time.Sleep(50 * time.Millisecond)
	}
	require.LessOrEqual(t, runtime.NumGoroutine(), before+2,
		"no goroutine may be left running after the cancelled request's handler returns (spec §5 T-08)")

	// Only now is the holder released — and the machinery still works.
	held.Release()
	follow := f.getWithin(t, "follow.docx", 5*time.Second)
	requireRouteExists(t, follow)
	require.Equal(t, http.StatusOK, follow.Code, "%s", follow.Body.String())
	require.True(t, strings.HasPrefix(follow.Body.String(), "%PDF-"),
		"after a cancelled waiter the slot machinery still serves a following conversion")
}
