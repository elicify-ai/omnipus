package browser

// parity_s008_wait_test.go — FR-008 "Wait until gone" acceptance tests (spec
// §FR-008, scenarios S-008.1 to S-008.4).
//
// Oracles come from the spec's scenario table:
//   S-008.1  wait text:"Loading" state:"gone" → success after 1 to 1.5 s,
//            was_there: true
//   S-008.2  wait text:"Nothing like this" state:"gone" → success at once,
//            was_there: false
//   S-008.3  wait text:"Stuck" state:"gone" timeout_ms:2000 → M-20 after
//            2 to 2.5 s
//   S-008.4  /downloads, "Slow" running; wait state:"download"
//            timeout_ms:2000 → after 2 to 2.5 s, not an error: finished
//            false, downloads_running names it; a second wait to its end
//            finds the file
//
// M-20: "<element> is still visible after <n> ms."
//
// `state` is a NEW browser_wait argument (today's wait only waits for an
// element to APPEAR); until it exists the tests die loudly with BLOCKED
// naming FR-008 — never a skip.
//
// Timing windows: the spec's bounds are 1–1.5 s and 2–2.5 s. The assertions
// take the spec's window plus one poll interval of slack (0.1 s at the start,
// 0.2 s at the end) and state that in the failure message — a wider window
// would swallow a wait that starts late or polls too slowly.

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// TestParity_S008_1_WaitGone_WasThereTrue: "Loading" disappears after one
// second; the wait succeeds inside 1 to 1.5 s and reports was_there: true
// (spec S-008.1).
func TestParity_S008_1_WaitGone_WasThereTrue(t *testing.T) {
	registry, mgr := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/loader"))

	needParam(t, registry, "browser_wait", "state", "FR-008/S-008.1")
	// The fixture's one-second timer starts during page load, before navigate
	// returns. Use that page's clock origin, not the later wait-call time.
	tabCtx, cancel := context.WithTimeout(parityOwnTabCtx(t, mgr), mgr.PageTimeout())
	defer cancel()
	originMS, err := chromedp.Run(tabCtx, chromedp.Evaluate[float64]("performance.timeOrigin"))
	require.NoError(t, err, "read the real page's time origin")
	require.Positive(t, originMS, "the page has a real time origin")
	visible, err := chromedp.Run(tabCtx, chromedp.Evaluate[bool](
		"document.getElementById('loading').getClientRects().length > 0"))
	require.NoError(t, err, "read the real loader before waiting")
	require.True(t, visible, "the loader is still visible when the wait starts")
	pageStart := time.UnixMilli(int64(originMS))
	callStart := time.Now()
	res := parityExec(t, registry, "browser_wait",
		map[string]any{"text": "Loading", "state": "gone"})
	elapsed := time.Since(pageStart)
	t.Logf("loader page-to-return=%s; wait-call=%s", elapsed, time.Since(callStart))

	require.NotNil(t, res)
	require.False(t, res.IsError, "waiting for the gone loader must succeed; got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	require.Equal(t, true, m["was_there"], "was_there is true: the loader WAS there before it went (spec S-008.1)")
	require.Equal(t, true, m["gone"], "the wait reports that the loader is gone (spec S-008.1)")
	require.GreaterOrEqual(t, elapsed, 900*time.Millisecond,
		"the wait returns only after the loader really went (spec window 1–1.5 s + one poll interval), measured from the page's start; took %s", elapsed)
	require.LessOrEqual(t, elapsed, 1700*time.Millisecond,
		"the wait returns inside the spec window (1–1.5 s + one poll interval), measured from the page's start; took %s", elapsed)
	visible, err = chromedp.Run(tabCtx, chromedp.Evaluate[bool](
		"document.getElementById('loading').getClientRects().length > 0"))
	require.NoError(t, err, "read the real loader after waiting")
	require.False(t, visible, "the loader really is gone when the wait returns")
}

// TestParity_S008_2_WaitGone_NeverThere_SuccessAtOnce: waiting for something
// that was never on the page succeeds at once with was_there: false (spec
// S-008.2).
func TestParity_S008_2_WaitGone_NeverThere_SuccessAtOnce(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/loader"))

	needParam(t, registry, "browser_wait", "state", "FR-008/S-008.2")
	start := time.Now()
	res := parityExec(t, registry, "browser_wait",
		map[string]any{"text": "Nothing like this", "state": "gone"})
	elapsed := time.Since(start)

	require.NotNil(t, res)
	require.False(t, res.IsError, "waiting for a never-present text must succeed at once; got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	require.Equal(t, false, m["was_there"], "was_there is false: nothing like this was ever there (spec S-008.2)")
	require.Less(t, elapsed, time.Second, "success comes at once, not after a timeout; took %s", elapsed)
}

// TestParity_S008_3_WaitGone_TimeoutNamesStillVisible: "Stuck" never goes;
// after the 2,000 ms budget the wait is refused with M-20, arriving after
// 2 to 2.5 s (spec S-008.3).
func TestParity_S008_3_WaitGone_TimeoutNamesStillVisible(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/loader"))

	needParam(t, registry, "browser_wait", "state", "FR-008/S-008.3")
	start := time.Now()
	res := parityExec(t, registry, "browser_wait",
		map[string]any{"text": "Stuck", "state": "gone", "timeout_ms": 2000})
	elapsed := time.Since(start)

	wantRefusal(t, res, "browser_wait", "is still visible after")
	require.GreaterOrEqual(t, elapsed, 1900*time.Millisecond,
		"the refusal comes only after the full budget (spec window 2–2.5 s + one poll interval); took %s", elapsed)
	require.LessOrEqual(t, elapsed, 2600*time.Millisecond,
		"the refusal comes inside the spec window (2–2.5 s + one poll interval); took %s", elapsed)
}

// TestParity_S008_4_WaitDownloadRunning_NotAnError_SecondWaitFindsTheFile:
// "Slow" is running; a 2,000 ms wait is NOT an error — finished is false and
// downloads_running names the download — and a second wait to its end finds
// the file (spec S-008.4). RED on a tree whose download wait turns a running
// download into an error, or that answers at once without waiting.
func TestParity_S008_4_WaitDownloadRunning_NotAnError_SecondWaitFindsTheFile(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-008/S-008.4")
	parityNavigate(t, registry, srv.MainURL("/downloads"))
	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#slow"})
	require.False(t, res.IsError, "clicking Slow must succeed; got: %s", res.ForLLM)

	start := time.Now()
	res = parityExec(t, registry, "browser_wait",
		map[string]any{"state": "download", "timeout_ms": 2000})
	elapsed := time.Since(start)

	require.NotNil(t, res)
	require.False(t, res.IsError, "a running download is not an error (spec S-008.4); got: %s", res.ForLLM)
	require.GreaterOrEqual(t, elapsed, 1900*time.Millisecond,
		"the wait holds the full budget while the download runs (spec window 2–2.5 s + one poll interval); took %s", elapsed)
	require.LessOrEqual(t, elapsed, 2600*time.Millisecond,
		"the wait returns inside the spec window (2–2.5 s + one poll interval); took %s", elapsed)
	m := decodeJSON(t, res.ForLLM)
	require.Equal(t, false, m["finished"], "finished is false: the download still runs (spec S-008.4)")
	require.Contains(t, res.ForLLM, "slow.csv",
		"downloads_running names the running download (spec S-008.4); got: %s", res.ForLLM)

	// The second wait runs to the download's end (the Slow stream takes about
	// half a minute) and names the file.
	res, _ = parityWaitDownloadEnd(t, registry,
		map[string]any{"state": "download", "timeout_ms": 45000})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the second wait to the end must succeed; got: %s", res.ForLLM)
	m = decodeJSON(t, res.ForLLM)
	require.Equal(t, true, m["finished"], "the download has ended (spec S-008.4)")
	require.Contains(t, res.ForLLM, "slow.csv", "the second wait names the file (spec S-008.4)")
	require.FileExists(t, filepath.Join(home, "downloads", "slow.csv"),
		"the file is in the downloads folder (spec S-008.4)")
	require.NoFileExists(t, filepath.Join(home, "downloads", "report.csv"),
		"only the Slow download ran; nothing else was saved")
}
