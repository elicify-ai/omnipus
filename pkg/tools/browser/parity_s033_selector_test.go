package browser

// parity_s033_selector_test.go — FR-033 "a selector the browser cannot
// read", scenarios S-033.1 and S-033.2.
//
// Spec oracle (FR-033): "A selector the browser cannot read MUST fail within
// 1 second and name the ways that work (M-52)."
//
// M-52: `the browser can't read the selector <selector>. Use text, or role
// with name; :has-text("…") works only at the end.`
//
// RED note: today an unreadable selector surfaces as the library's raw
// query error (and browser_wait waits out its whole timeout first). The
// tests demand M-52's words and the 1-second bound, so both fail today on
// message and timing.
//
// Trap named by the spec: `:has-text("…")` IS valid at the END of a
// selector — the refusal must be about the genuinely unreadable forms here
// (:contains in the middle of a selector, `##x`), never fire on a working
// :has-text selector.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParity_S033_1_UnreadableSelectorFailsFast: click with
// `selector: div:contains("x")` fails within 1 s with M-52 naming the
// selector and the ways that work.
func TestParity_S033_1_UnreadableSelectorFailsFast(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	start := time.Now()
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": `div:contains("x")`})
	elapsed := time.Since(start)

	wantRefusal(t, res, "browser_click",
		`the browser can't read the selector div:contains("x")`,
		"Use text, or role with name",
		`:has-text`)

	require.LessOrEqual(t, elapsed, 1*time.Second,
		"M-52 must come within 1 s (spec FR-033); took %s", elapsed)
}

// TestParity_S033_2_WaitRefusesFastNotAfterTimeout: wait with
// `selector: ##x` fails with M-52 within 1 s — not after timeout_ms.
func TestParity_S033_2_WaitRefusesFastNotAfterTimeout(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	start := time.Now()
	res := parityExec(t, registry, "browser_wait",
		map[string]any{"selector": `##x`, "timeout_ms": 30000})
	elapsed := time.Since(start)

	wantRefusal(t, res, "browser_wait",
		`the browser can't read the selector ##x`,
		"Use text, or role with name")

	require.LessOrEqual(t, elapsed, 1*time.Second,
		"M-52 must come within 1 s, not after timeout_ms (spec S-033.2); took %s", elapsed)
}

// TestParity_S033_3_TypeMidHasTextRefusedFast: `:has-text("…")` in the
// MIDDLE of a selector (`#coupon, label:has-text("Coupon") + input`) is
// unreadable — browser_type fails with M-52 within 1 s (seen before the change:
// 30 s of waiting and a wrong "tab never
// answered"). The trap the file names holds: :has-text at the END of a
// selector works — only the middle form is refused here.
func TestParity_S033_3_TypeMidHasTextRefusedFast(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	start := time.Now()
	res := parityExec(t, registry, "browser_type",
		map[string]any{"selector": `#coupon, label:has-text("Coupon") + input`, "text": "x"})
	elapsed := time.Since(start)

	wantRefusal(t, res, "browser_type",
		`the browser can't read the selector #coupon, label:has-text("Coupon") + input`,
		"Use text, or role with name",
		`:has-text`)

	require.LessOrEqual(t, elapsed, 1*time.Second,
		"M-52 must come within 1 s (spec FR-033); took %s", elapsed)
}
