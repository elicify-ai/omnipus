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

	// Cancel WHILE the slot is held, before any release (FR-005's order).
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
