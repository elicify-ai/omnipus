package browser

// parity_s018_kept_test.go — FR-018 and FR-019 (rows 18 and 19), the kept
// rows this branch re-proves: S-018.1, S-018.2 and S-019.1.
//
// Spec oracle (FR-018): "An element that is not there MUST be reported as
// not found, never as a tab that stopped answering. clear: true MUST leave
// the field empty before typing." (FR-019): "With the browser switched off
// in the settings, no browser tool is offered (including the two new ones
// and upload), there is no live view, and nothing starts Chrome for
// browsing."
//
// RED shape: these are kept rows — #1995 and #1302 landed them, and the
// spec's "Existing tests that change" table says they run again here. They
// are written as acceptance rows so the re-run is one suite; if one is
// green today it is green because the kept behaviour holds, and the run
// that proves it is the developer's red run.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParity_S018_1_MissingElementIsNotFound: on /a, reading a selector that
// does not exist — and clicking text that does not exist — is reported as
// NOT FOUND within 9 s, never as a tab that stopped answering.
func TestParity_S018_1_MissingElementIsNotFound(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	start := time.Now()
	res := parityExec(t, registry, "browser_get_text", map[string]any{"selector": ".absent-1995"})
	elapsed := time.Since(start)
	text := refusalOf(t, res)
	require.Contains(t, text, "not found",
		"reported as not found (M-53's kind); got: %s", text)
	require.NotContains(t, strings.ToLower(text), "stopped answering",
		"never \"stopped answering\"; got: %s", text)
	require.LessOrEqual(t, elapsed, 9*time.Second,
		"M-53 within 9 s (spec S-018.1); took %s", elapsed)

	start = time.Now()
	res = parityExec(t, registry, "browser_click", map[string]any{"text": "Nothing here"})
	elapsed = time.Since(start)
	text = refusalOf(t, res)
	require.Contains(t, text, "not found", "got: %s", text)
	require.NotContains(t, strings.ToLower(text), "stopped answering", "got: %s", text)
	require.LessOrEqual(t, elapsed, 9*time.Second, "took %s", elapsed)
}

// TestParity_S018_2_ClearLeavesTheFieldEmpty: on /keys the field holds
// "hello"; typing `new` with clear: true leaves exactly `new`.
func TestParity_S018_2_ClearLeavesTheFieldEmpty(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/keys"))

	res := parityExec(t, registry, "browser_type",
		map[string]any{"selector": "#in", "text": "new", "clear": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	read := parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#in"})
	require.False(t, read.IsError, "got: %s", read.ForLLM)
	text, _ := decodeJSON(t, read.ForLLM)["text"].(string)
	require.Equal(t, "new", strings.TrimSpace(text),
		"clear: true leaves the field empty before typing — exactly %q remains", "new")
}

// TestParity_S019_1_OffMeansOff: with the browser switched off in the
// settings, none of the 20 browser tools is offered and nothing starts
// Chrome.
//
// This is a coverage-map tripwire, not a behavioural proof. The switch is
// enforced outside this package. The direct behavioural tests are:
//   - pkg/agent/browser_disabled_switch_test.go::TestBrowserDisabled_OffMeansNoToolsAndNoBrowser:
//     no tools or managers, no factory, a disabled pool launch gate, and a
//     BrowserResolveBrowsingDisabled refusal on the panel's lazy lookup.
//   - pkg/gateway/browser_ws_test.go::TestBrowserWS_BrowserDisabled_SendsErrorAndCloses:
//     open the live-view WebSocket while browsing is off, receive the complete
//     refusal, and require an actual close rather than a read timeout.
//
// TestBrowserDisabled_RuntimeFlipLiveNoHalfState also covers switching off
// while running. Those tests, not source-text matches here, prove off means off.
func TestParity_S019_1_OffMeansOff(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "agent", "browser_disabled_switch_test.go"))
	require.NoError(t, err, "the #1302 wiring suite must exist for S-019.1's mapping")
	src := string(raw)
	require.Contains(t, src, "func TestBrowserDisabled_OffMeansNoToolsAndNoBrowser",
		"the R1 wiring test (no tools, no browser, every lazy path closed) must exist")
	require.Contains(t, src, "func TestBrowserDisabled_RuntimeFlipLiveNoHalfState",
		"the R6 wiring test (the switch applies live with no half state) must exist")
	require.Contains(t, src, "BrowserResolveBrowsingDisabled",
		"the wiring suite must assert the panel's typed browsing-disabled refusal")
	require.Contains(t, src, "BrowserManagerForKey",
		"the wiring suite must assert the lazy path refuses (no Chrome on first use)")
}
