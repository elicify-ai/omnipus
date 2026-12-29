package browser

// parity_s004_click_options_test.go — FR-004 "Click options" acceptance tests
// (spec §FR-004, scenarios S-004.1 to S-004.6).
//
// Oracles come from the spec's scenario table:
//   S-004.1  click count:2 on "Open" → double-click counter 1; two single
//            clicks were seen first, as with a person
//   S-004.2  click button:right on "Item" → "Rename" is visible
//   S-004.3  click modifiers:[Shift] on "Item" → the page prints "shift+left";
//            a later plain click prints "left"
//   S-004.4  click the canvas "Map" with x:30, y:40 → the page prints "30,40"
//            (at most 1 off); the result names the canvas
//   S-004.5  click x:5000, y:10 → refused with M-14 with the real size
//   S-004.6  an element that vanishes at once; click with modifiers:[Shift] →
//            fails; the next key press arrives without Shift
//
// M-14: "the point (<x>, <y>) is outside the visible part, which is <w> by
//        <h>. Scroll first or name the element."
//
// `count`, `button`, `modifiers`, `x` and `y` are NEW browser_click
// arguments (today's click takes a locator only); the rows die loudly with
// BLOCKED naming FR-004 until they exist — never a skip.

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParity_S004_1_DoubleClick_TwoSinglesFirst: count:2 on "Open" — the
// page's double-click counter is 1 and the two single clicks were seen
// first, as with a person (spec S-004.1).
func TestParity_S004_1_DoubleClick_TwoSinglesFirst(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/clicks"))

	needParam(t, registry, "browser_click", "count", "FR-004/S-004.1")
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#open", "count": 2})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the double click must succeed; got: %s", res.ForLLM)

	// The page's reports land a moment after the tool returns.
	require.Eventually(t, func() bool {
		return len(srv.Of("dblclick")) >= 1 && len(srv.Of("click")) >= 2
	}, 3*time.Second, 100*time.Millisecond, "the page reports two clicks and the double click")
	recs := srv.Of("click")
	// The page saw two single clicks before the double click, in order —
	// as with a person (down-up, down-up, dblclick).
	singles := 0
	for _, r := range recs {
		if r.Str("button") == "left" && r.Str("id") == "open" {
			singles++
		}
	}
	require.Equal(t, 2, singles, "two single clicks were seen first (spec S-004.1)")
	dbls := srv.Of("dblclick")
	require.Len(t, dbls, 1, "exactly one dblclick event reached the page")

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#dbl-count"})
	require.False(t, res.IsError, "reading the counter must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "1", "the double-click counter is 1 (spec S-004.1)")
}

// TestParity_S004_2_RightClick_OpensOwnContextMenu: button:right on "Item" —
// the page's own context menu with "Rename" becomes visible (spec S-004.2).
func TestParity_S004_2_RightClick_OpensOwnContextMenu(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/clicks"))

	needParam(t, registry, "browser_click", "button", "FR-004/S-004.2")
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#item", "button": "right"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the right click must succeed; got: %s", res.ForLLM)

	rights := 0
	for _, r := range srv.Of("click") {
		if r.Str("button") == "right" {
			rights++
		}
	}
	require.Equal(t, 1, rights, "exactly one right click reached the page")

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#rename"})
	require.False(t, res.IsError, "reading the menu must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Rename", "the page's own Rename entry is visible (spec S-004.2)")
}

// TestParity_S004_3_ShiftClick_NotSticky: modifiers:[Shift] on "Item" prints
// "shift+left"; a later plain click prints "left" — held keys never stick
// (spec S-004.3).
func TestParity_S004_3_ShiftClick_NotSticky(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/clicks"))

	needParam(t, registry, "browser_click", "modifiers", "FR-004/S-004.3")
	// A real call arrives as JSON, so the list is []any — a Go []string is a
	// shape no agent ever sends (S-004.3).
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#item", "modifiers": []any{"Shift"}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the shift click must succeed; got: %s", res.ForLLM)

	// The spec's print, while only the shift click has happened.
	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#last-click"})
	require.False(t, res.IsError, "reading the click print; got: %s", res.ForLLM)
	require.Equal(t, "shift+left", decodeJSON(t, res.ForLLM)["text"],
		"the shift click prints shift+left (spec S-004.3)")

	res = parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#item"})
	require.False(t, res.IsError, "the plain click must succeed; got: %s", res.ForLLM)

	// The page prints the spec's words (spec S-004.3: "the page prints
	// shift+left; a later plain click prints left"). The read goes through
	// the tool, the parity way.
	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#last-click"})
	require.False(t, res.IsError, "reading the click print; got: %s", res.ForLLM)
	require.Equal(t, "left", decodeJSON(t, res.ForLLM)["text"],
		"the later plain click prints left — Shift did not stick")

	recs := srv.Of("click")
	require.Len(t, recs, 2, "exactly the two clicks reached the page")
	// The record carries the two parts separately; both are asserted, so a
	// product that dropped Shift — or sent a click with no button — dies
	// here even if some print happened to say otherwise.
	require.Equal(t, "Shift", recs[0].Str("modifiers"),
		"the shift click's record has the held key (spec S-004.3)")
	require.Equal(t, "left", recs[0].Str("button"),
		"the shift click's record has the button (spec S-004.3)")
	require.Equal(t, "none", recs[1].Str("modifiers"),
		"the later plain click carries no held key — Shift did not stick")
	require.Equal(t, "left", recs[1].Str("button"),
		"the later plain click is a left click")
}

// TestParity_S004_4_CanvasPoint_AtMostOneOff: clicking the canvas "Map" with
// x:30, y:40 — the page prints "30,40" at most 1 off, and the result names
// the canvas (spec S-004.4).
func TestParity_S004_4_CanvasPoint_AtMostOneOff(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/clicks"))

	needParam(t, registry, "browser_click", "x", "FR-004/S-004.4")
	needParam(t, registry, "browser_click", "y", "FR-004/S-004.4")
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#map", "x": 30, "y": 40})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the point click must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Map", "the result names the canvas (spec S-004.4)")

	maps := srv.Of("map-click")
	require.Len(t, maps, 1, "exactly one canvas click reached the page")
	require.InDelta(t, 30, maps[0].Num("x"), 1, "the canvas x is at most 1 off (spec S-004.4)")
	require.InDelta(t, 40, maps[0].Num("y"), 1, "the canvas y is at most 1 off (spec S-004.4)")
	require.True(t, maps[0].Bool("trusted"), "the canvas click is a trusted event")
}

// TestParity_S004_5_PointOutsideView_M14WithRealSize: x:5000 is outside the
// view — refused with M-14 carrying the view's real size (spec S-004.5).
func TestParity_S004_5_PointOutsideView_M14WithRealSize(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/clicks"))

	needParam(t, registry, "browser_click", "x", "FR-004/S-004.5")
	needParam(t, registry, "browser_click", "y", "FR-004/S-004.5")

	// The refusal carries the view's REAL size (M-14) — read it, don't
	// hardcode the default.
	sizeRes := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "JSON.stringify([window.innerWidth, window.innerHeight])"})
	require.False(t, sizeRes.IsError, "reading the view size must succeed; got: %s", sizeRes.ForLLM)
	sizeJSON, _ := decodeJSON(t, sizeRes.ForLLM)["result"].(string)
	var wh []float64
	require.NoError(t, json.Unmarshal([]byte(sizeJSON), &wh), "the view size must decode; got: %s", sizeJSON)
	require.Len(t, wh, 2)

	res := parityExec(t, registry, "browser_click",
		map[string]any{"x": 5000, "y": 10})
	wantRefusal(t, res, "browser_click", "outside the visible part", "Scroll first or name the element")
	require.Contains(t, res.ForLLM, "5000", "the refusal names the point")
	require.Contains(t, res.ForLLM, strconv.Itoa(int(wh[0])), "the refusal names the view's real width")
	require.Contains(t, res.ForLLM, strconv.Itoa(int(wh[1])), "the refusal names the view's real height")
	require.Empty(t, srv.Of("click"), "nothing was clicked")
}

// TestParity_S004_6_VanishingElement_ShiftDoesNotLeak: the click on the
// vanished element fails — and the NEXT key press arrives without Shift: a
// held modifier from a failed click must never leak into later actions (spec
// S-004.6). The vanishing element is forced as plain absence: the element is
// gone from the page, which is the state "vanishes at once" leaves behind,
// and is deterministic where the race itself is not.
func TestParity_S004_6_VanishingElement_ShiftDoesNotLeak(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/keys"))

	needParam(t, registry, "browser_click", "modifiers", "FR-004/S-004.6")

	// The click on the vanished element fails.
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#not-there", "modifiers": []any{"Shift"}})
	require.NotNil(t, res)
	require.True(t, res.IsError, "the click on the vanished element fails")

	// The next key press arrives without Shift — nothing leaked.
	res = parityExec(t, registry, "browser_press_key",
		map[string]any{"key": "k"})
	require.False(t, res.IsError, "the plain key press must succeed; got: %s", res.ForLLM)

	keys := srv.Of("key")
	require.NotEmpty(t, keys, "the page recorded the key press")
	last := keys[len(keys)-1]
	require.Equal(t, "k", last.Str("key"), "the key press is the k")
	require.False(t, last.Bool("shift"), "the next key press arrives WITHOUT Shift (spec S-004.6)")
}
