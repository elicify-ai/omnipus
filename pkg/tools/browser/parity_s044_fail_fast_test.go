package browser

// parity_s044_fail_fast_test.go — FR-044 / S-044.1, this author's rows (REST).
// Each cause in FR-044's table gets one call and must fail within its time
// and with its message. S-044.2 (an unknown option refused by name, M-65) is
// another author's row.
//
//	FR-044's table:
//	| Unreadable selector, unknown key, wrong option, several matches,
//	|   path refused, permission, not supported here | 1 second |
//	| Unknown host name, refused address | 6 seconds (one name look-up) |
//	| Element absent | 8 seconds (time for late content) |
//	| Tab does not answer | 30 seconds, and only this case may be called that |
//
// The permission cause has no policy layer in this package (the compositor
// lives in the engine), so its one-second bound is measured on the engine's
// own permission refusal — S-022.3 and S-022.4 (pkg/agent) carry the timing
// and name this file. Not silently dropped: the row is answered where the
// layer lives.
//
// Planted mistake per row is named above each test.

import (
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParity_S044_1_FastCausesOneSecond — the seven 1-second causes that this
// package can drive: unreadable selector, unknown key, wrong option, several
// matches, path refused, not supported here. (The seventh, permission, is
// measured in pkg/agent — see the file comment.)
//
// Planted mistake that turns it red: any of these causes waits for the page
// timeout instead of failing at once, or answers with the wrong message.
func TestParity_S044_1_FastCausesOneSecond(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)

	// Unreadable selector: M-52 within 1 second.
	parityNavigate(t, registry, pages.MainURL("/a"))
	started := time.Now()
	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "a:bogus("})
	require.True(t, res.IsError, "an unreadable selector must be refused; got: %s", res.ForLLM)
	require.Less(t, time.Since(started), time.Second,
		"an unreadable selector is a fast cause (FR-044: at most 1 second); took %s", time.Since(started))
	require.Contains(t, res.ForLLM, "can't read the selector",
		"M-52 names the problem (spec §Messages); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "a:bogus(",
		"M-52 names the selector; got: %s", res.ForLLM)

	// Unknown key: M-17 within 1 second.
	started = time.Now()
	res = parityExec(t, registry, "browser_press_key", map[string]any{"key": "Entr"})
	require.True(t, res.IsError, "an unknown key must be refused; got: %s", res.ForLLM)
	require.Less(t, time.Since(started), time.Second,
		"an unknown key is a fast cause (FR-044: at most 1 second); took %s", time.Since(started))
	require.Contains(t, res.ForLLM, `the key "Entr" is unknown`,
		"M-17 names the key (spec §Messages); got: %s", res.ForLLM)

	// Wrong entry in a dropdown on the page: M-68 within 1 second. The call
	// itself is well-formed — the DROPDOWN is the one without the entry, and
	// that case is M-68 ("has no value"); M-65 ("there is no option or
	// value") stays for a call that names an unknown option of its own (FR-044's split).
	parityNavigate(t, registry, pages.MainURL("/form"))
	started = time.Now()
	res = parityExec(t, registry, "browser_select_option",
		map[string]any{"selector": "#f-country", "value": "Violet"})
	require.True(t, res.IsError, "a wrong option must be refused; got: %s", res.ForLLM)
	require.Less(t, time.Since(started), time.Second,
		"a wrong option is a fast cause (FR-044: at most 1 second); took %s", time.Since(started))
	require.Contains(t, res.ForLLM, `has no value "Violet"`,
		"M-68 says the dropdown on the page has no such entry; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "there is no option or value",
		"the wrong-entry case is M-68, never M-65's unknown-option wording (A27); got: %s", res.ForLLM)

	// Several matches: M-29 within 1 second.
	parityNavigate(t, registry, pages.MainURL("/delete"))
	started = time.Now()
	res = parityExec(t, registry, "browser_click", map[string]any{"text": "Delete"})
	require.True(t, res.IsError, "several matches must be refused; got: %s", res.ForLLM)
	require.Less(t, time.Since(started), time.Second,
		"several matches are a fast cause (FR-044: at most 1 second); took %s", time.Since(started))
	require.Contains(t, res.ForLLM, "elements match",
		"M-29 names the number of matches (spec §Messages); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "nothing was done",
		"M-29 promises nothing was done (spec §Messages); got: %s", res.ForLLM)

	// Path refused: M-01 within 1 second.
	started = time.Now()
	res = parityExec(t, registry, "browser_upload_file",
		map[string]any{"selector": "#photo", "path": "/nonexistent-2306.png"})
	require.True(t, res.IsError, "a refused path must be refused; got: %s", res.ForLLM)
	require.Less(t, time.Since(started), time.Second,
		"a refused path is a fast cause (FR-044: at most 1 second); took %s", time.Since(started))
	require.Contains(t, res.ForLLM, "can't be used",
		"M-01 names the file check's refusal (spec §Messages); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "No file was attached.",
		"M-01's fixed ending (spec §Messages); got: %s", res.ForLLM)

	// Not supported here: M-47 within 1 second. The parity manager has no
	// live-view coordinator attached, so video cannot work here — the same
	// refusal a live view switched off must give (FR-026).
	started = time.Now()
	res = parityExec(t, registry, "browser_screenshot",
		map[string]any{"record": "start", "video": true})
	require.True(t, res.IsError, "video without a live view must be refused; got: %s", res.ForLLM)
	require.Less(t, time.Since(started), time.Second,
		"not supported here is a fast cause (FR-044: at most 1 second); took %s", time.Since(started))
	require.Contains(t, res.ForLLM, "video needs the live view, which is not available here:",
		"M-47's fixed part (spec §Messages); got: %s", res.ForLLM)
}

// TestParity_S044_1_SixSecondCauses — unknown host name (M-49) and refused
// address (M-50), each within 6 seconds, and never reported as the other
// (FR-031).
//
// Planted mistake: either cause waits for the page timeout, or a refused
// address is reported as name-not-found.
func TestParity_S044_1_SixSecondCauses(t *testing.T) {
	registry, _ := parityRegistry(t)

	started := time.Now()
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": "http://no-such-host-2306.invalid/"})
	require.True(t, res.IsError, "an unknown host must be refused; got: %s", res.ForLLM)
	require.Less(t, time.Since(started), 6*time.Second,
		"an unknown host name is a 6-second cause (FR-044); took %s", time.Since(started))
	require.Contains(t, res.ForLLM, "does not exist (name not found)",
		"M-49's fixed part (spec §Messages); got: %s", res.ForLLM)

	started = time.Now()
	res = parityExec(t, registry, "browser_navigate",
		map[string]any{"url": "http://127.0.0.2:9/x"})
	require.True(t, res.IsError, "a refused address must be refused; got: %s", res.ForLLM)
	require.Less(t, time.Since(started), 6*time.Second,
		"a refused address is a 6-second cause (FR-044); took %s", time.Since(started))
	require.Contains(t, res.ForLLM, "refused by the address protection",
		"M-50's fixed part (spec §Messages); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "does not exist",
		"a refused address is never reported as name-not-found (FR-031); got: %s", res.ForLLM)
}

// TestParity_S044_1_ElementAbsentEightSeconds — an element that is really
// absent is refused within 8 seconds, with M-53's own words and its own
// measure of the time it waited.
//
// Planted mistake: the lookup waits for the page timeout (15 s here), or the
// refusal does not say how long it waited.
func TestParity_S044_1_ElementAbsentEightSeconds(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/a"))

	started := time.Now()
	res := parityExec(t, registry, "browser_click", map[string]any{"text": "nothing-here-2306"})
	took := time.Since(started)
	require.True(t, res.IsError, "an absent element must be refused; got: %s", res.ForLLM)
	require.Less(t, took, 10*time.Second,
		"an absent element is an 8-second cause (FR-044); the 2 s slack is this harness's own overhead, and the tool's own count is checked next")
	require.Contains(t, res.ForLLM, "not found after",
		"M-53 says after how long it gave up (spec §Messages); got: %s", res.ForLLM)
	// The tool's own count may carry decimals (a real wait like "7.4 s"),
	// so the number is read as a float (S-044.1 element absent).
	m := regexp.MustCompile(`not found after ([0-9]+(?:\.[0-9]+)?) s`).FindStringSubmatch(res.ForLLM)
	require.NotNil(t, m, "M-53 carries its own wait time; got: %s", res.ForLLM)
	seconds, err := strconv.ParseFloat(m[1], 64)
	require.NoError(t, err)
	require.LessOrEqual(t, seconds, 8.0,
		"the tool's own count must be within the 8-second bound (FR-044); got: %s s in: %s", m[1], res.ForLLM)
}

// TestParity_S044_1_TabDoesNotAnswerThirtySeconds — a tab that does not
// answer is reported within 30 seconds, and the refusal is the one case that
// may be called that. This test runs last in the file and on its own browser:
// the busy loop leaves the tab useless.
//
// Planted mistake: a busy page is reported as some other failure (a selector
// problem, a refused address), or the call hangs past 30 seconds.
func TestParity_S044_1_TabDoesNotAnswerThirtySeconds(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/a"))

	started := time.Now()
	res := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "while(true){}"})
	took := time.Since(started)
	require.True(t, res.IsError, "a tab that does not answer must be refused; got: %s", res.ForLLM)
	require.Less(t, took, 31*time.Second,
		"a tab that does not answer is a 30-second cause (FR-044); took %s", took)
	require.Contains(t, res.ForLLM, "stopped answering",
		"the tab-stopped-answering refusal (A27, the text of #1995) — the one case that may say it (FR-044); got: %s", res.ForLLM)
}
