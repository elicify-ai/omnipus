package browser

// parity_s012_view_test.go — FR-012 "Screen of the page" acceptance tests
// (spec §FR-012, scenarios S-012.1 to S-012.6).
//
// Oracles come from the spec's scenario table and FR-012's text:
//   S-012.1  navigate /responsive with view:{preset: phone} → the page prints
//            a width under 600 and touch; the menu button is visible
//   S-012.2  view:{width: 800, height: 600, scheme: dark} → prints 800 and
//            dark
//   S-012.3  phone view, touch; click the menu button → the page saw a touch
//            event
//   S-012.4  phone view, live view open; a person takes the wheel → normal
//            width for the person, after hand-back phone width again (the
//            "picture never blank" half of the row is checked by hand, not a
//            tool-level assertion)
//   S-012.5  phone view; the turn ends → the next turn sees the normal width
//            (turn-scoped state has no in-package seam)
//   S-012.6  view:{preset: watch} → M-65; view:{width: 50, height: 50} → M-24
//
// FR-012: `view` takes preset (phone 390x844 with touch, tablet 820x1180
// with touch, desktop 1280x720), or width (200 to 3840) and height (200 to
// 2160), touch, scheme "light"|"dark", and off:true. Unknown preset: M-65.
// Size outside the limits: M-24.
//
// `view` is a NEW browser_navigate argument (today's navigate takes `url`
// only); the rows die loudly with BLOCKED naming FR-012 until it exists —
// never a skip.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// TestParity_S012_1_PhonePreset_WidthTouchMenu: the phone preset — the page
// prints a width under 600 and touch, and the menu button is visible (spec
// S-012.1).
func TestParity_S012_1_PhonePreset_WidthTouchMenu(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_navigate", "view", "FR-012/S-012.1")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/responsive"), "view": map[string]any{"preset": "phone"}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the phone view navigation must succeed; got: %s", res.ForLLM)

	// The page prints its width and touch (under 600, touch: yes).
	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#w"})
	require.False(t, res.IsError, "reading the width must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "390", "the phone preset is 390 wide (FR-012)")

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#touch"})
	require.False(t, res.IsError, "reading touch must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "yes", "touch is on under the phone preset (FR-012)")

	// The menu button is visible under 600 px (the page hides it at 600+).
	res = parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "getComputedStyle(document.getElementById('menu-btn')).display"})
	require.False(t, res.IsError, "reading the menu button must succeed; got: %s", res.ForLLM)
	display, _ := decodeJSON(t, res.ForLLM)["result"].(string)
	require.NotEqual(t, "none", display, "the menu button is visible under 600 px (spec S-012.1)")
}

// TestParity_S012_2_WidthHeightScheme: an explicit 800x600 dark view — the
// page prints 800 and dark (spec S-012.2).
func TestParity_S012_2_WidthHeightScheme(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_navigate", "view", "FR-012/S-012.2")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/responsive"),
			"view": map[string]any{"width": 800, "height": 600, "scheme": "dark"}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the explicit view navigation must succeed; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#w"})
	require.False(t, res.IsError, "reading the width must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "800", "the page prints the 800 width (spec S-012.2)")

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#scheme"})
	require.False(t, res.IsError, "reading the scheme must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "dark", "the page prints dark (spec S-012.2)")
}

// TestParity_S012_3_TouchClick_MenuSawTouch: under the phone view with touch,
// a click arrives as a tap — the page recorded a touch pointer (spec
// S-012.3).
func TestParity_S012_3_TouchClick_MenuSawTouch(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_navigate", "view", "FR-012/S-012.3")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/responsive"), "view": map[string]any{"preset": "phone"}})
	require.False(t, res.IsError, "the phone view navigation must succeed; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#menu-btn"})
	require.False(t, res.IsError, "clicking the menu button must succeed; got: %s", res.ForLLM)

	// The page saw a touch event: pointerType touch (spec S-012.3).
	var downs []browserpages.Record
	require.Eventually(t, func() bool {
		downs = srv.Of("menu-down")
		return len(downs) >= 1
	}, 3*time.Second, 100*time.Millisecond, "the page's pointer record arrives")
	require.NotEmpty(t, downs, "the page recorded the pointer")
	require.Equal(t, "touch", downs[len(downs)-1].Str("pointerType"),
		"the click arrived as a touch event (spec S-012.3)")
}

// parityInnerWidth reads the tab's window.innerWidth through the tools under
// the given TURN — the view is the turn's (FR-012), so the reading turn
// decides the width seen.
func parityInnerWidth(t *testing.T, w *parityWheel, reg *tools.ToolRegistry, turn string) float64 {
	t.Helper()
	res := w.exec(t, reg, turn, "browser_evaluate", map[string]any{"js": "window.innerWidth"})
	require.False(t, res.IsError, "reading innerWidth must succeed; got: %s", res.ForLLM)
	n, _ := decodeJSON(t, res.ForLLM)["result"].(float64)
	return n
}

// TestParity_S012_5_ViewEndsWithTheTurn is TURN-scoped: the view holds until
// the turn ends, and the next turn sees the normal width. The turn's end is
// reached through (*BrowserManager).EndTurn(turnID) — the seam the turn
// engine itself calls ("the turn end can be reached now").
func TestParity_S012_5_ViewEndsWithTheTurn(t *testing.T) {
	w := newParityWheel(t)
	srv := parityPages(t)

	needParam(t, w.regAgent, "browser_navigate", "view", "FR-012/S-012.5")

	const nextTurn = "parity-turn-2306-next"

	// Turn A navigates with the phone view and sees 390 through the tools.
	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate",
		map[string]any{"url": srv.MainURL("/responsive"), "view": map[string]any{"preset": "phone"}})
	require.False(t, res.IsError, "the phone view navigation must succeed; got: %s", res.ForLLM)
	require.InDelta(t, 390.0, parityInnerWidth(t, w, w.regAgent, parityTurnAgent), 1,
		"the turn's phone view is in force while the turn is live (spec S-012.5)")

	// The turn ends — the same call the turn engine makes.
	w.mgr.EndTurn(parityTurnAgent)

	// The NEXT turn (a fresh turn id) sees the normal width: the view died
	// with turn A.
	require.Eventually(t, func() bool {
		return parityInnerWidth(t, w, w.regAgent, nextTurn) != 390.0
	}, 2*time.Second, 100*time.Millisecond,
		"the next turn sees the normal width (spec S-012.5)")
}

// TestParity_S012_6_BadViews_Refused: an unknown preset is M-65; a size
// outside 200–3840 x 200–2160 is M-24 (spec S-012.6).
func TestParity_S012_6_BadViews_Refused(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_navigate", "view", "FR-012/S-012.6")

	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/responsive"), "view": map[string]any{"preset": "watch"}})
	wantRefusal(t, res, "browser_navigate",
		`no option or value "watch"`, "Possible")

	res = parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/responsive"),
			"view": map[string]any{"width": 50, "height": 50}})
	wantRefusal(t, res, "browser_navigate",
		"200 to 3840 wide", "200 to 2160 high")
}

// TestParity_S012_7_SecondViewReplacesTheWholeFirst: phone view first, then
// an explicit 800x600 view — the page prints 800 and no touch (spec
// S-012.7). FR-012: "Each view replaces the whole view before it", so
// nothing of the phone view is left: not its width and not its touch.
//
// Planted mistake: the second view merges into the first (the width changes
// but touch stays on), or the second view is ignored.
func TestParity_S012_7_SecondViewReplacesTheWholeFirst(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_navigate", "view", "FR-012/S-012.7")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/responsive"), "view": map[string]any{"preset": "phone"}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the phone view navigation must succeed; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/responsive"),
			"view": map[string]any{"width": 800, "height": 600}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the explicit view navigation must succeed; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#w"})
	require.False(t, res.IsError, "reading the width must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "800",
		"the page prints the 800 width (spec S-012.7); got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#touch"})
	require.False(t, res.IsError, "reading touch must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "no",
		"nothing of the phone view is left: the page reports no touch (spec S-012.7); got: %s", res.ForLLM)
}

// TestParity_S012_8_Taps_OnElementsPointsAndEmbeddedPages: phone view on the
// clicks page, which records touches and held keys (spec S-012.8, four
// cases). FR-012: with touch, every left click is a tap — on an element, at
// a point and in an embedded page; a double click is two taps; a click with
// held keys is a tap with those keys.
//
// Planted mistake: a tap delivered as a mouse event, a double click that is
// not two taps, held keys dropped on the tap path, or a tap that never
// reaches an embedded page.
func TestParity_S012_8_Taps_OnElementsPointsAndEmbeddedPages(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_navigate", "view", "FR-012/S-012.8")

	t.Run("double click is two taps", func(t *testing.T) {
		srv.Reset() // each case judges its own records against an empty list
		res := parityExec(t, registry, "browser_navigate",
			map[string]any{"url": srv.MainURL("/clicks"), "view": map[string]any{"preset": "phone"}})
		require.False(t, res.IsError, "the phone view navigation must succeed; got: %s", res.ForLLM)

		res = parityExec(t, registry, "browser_click",
			map[string]any{"selector": "#item", "count": 2})
		require.False(t, res.IsError, "the double click must succeed; got: %s", res.ForLLM)

		var taps []browserpages.Record
		require.Eventually(t, func() bool {
			taps = nil // Each poll counts this snapshot, not the previous polls.
			for _, r := range srv.Of("click") {
				if r.Str("id") == "item" {
					taps = append(taps, r)
				}
			}
			return len(taps) >= 2
		}, 3*time.Second, 100*time.Millisecond, "the page must report both taps of the double click")
		require.Len(t, taps, 2, "a double click is two taps; got %d", len(taps))
		require.NotEqual(t, taps[0].Num("seq"), taps[1].Num("seq"),
			"two distinct page events, never the same tap counted twice")
		for _, tap := range taps {
			require.Equal(t, "touch", tap.Str("pointerType"),
				"each tap arrived as a touch event (FR-012)")
		}
		require.Eventually(t, func() bool {
			return len(srv.Of("dblclick")) >= 1
		}, 3*time.Second, 100*time.Millisecond, "the page's double-click report arrives")
		require.Len(t, srv.Of("dblclick"), 1,
			"the browser saw the two taps as one double click")
	})

	t.Run("click with Shift is a tap with Shift", func(t *testing.T) {
		srv.Reset() // each case judges its own records against an empty list
		res := parityExec(t, registry, "browser_navigate",
			map[string]any{"url": srv.MainURL("/clicks"), "view": map[string]any{"preset": "phone"}})
		require.False(t, res.IsError, "the phone view navigation must succeed; got: %s", res.ForLLM)

		res = parityExec(t, registry, "browser_click",
			map[string]any{"selector": "#item", "modifiers": []any{"Shift"}})
		require.False(t, res.IsError, "the Shift click must succeed; got: %s", res.ForLLM)

		var taps []browserpages.Record
		require.Eventually(t, func() bool {
			taps = nil // Each poll counts this snapshot, not the previous polls.
			for _, r := range srv.Of("click") {
				if r.Str("modifiers") == "Shift" {
					taps = append(taps, r)
				}
			}
			return len(taps) >= 1
		}, 3*time.Second, 100*time.Millisecond, "the page's click record arrives")
		require.Len(t, taps, 1, "one tap with the held key; got %d", len(taps))
		require.Equal(t, "touch", taps[0].Str("pointerType"),
			"the click with held keys is still a tap (FR-012)")
	})

	t.Run("click at a point is one tap at that point", func(t *testing.T) {
		srv.Reset() // each case judges its own records against an empty list
		res := parityExec(t, registry, "browser_navigate",
			map[string]any{"url": srv.MainURL("/clicks"), "view": map[string]any{"preset": "phone"}})
		require.False(t, res.IsError, "the phone view navigation must succeed; got: %s", res.ForLLM)

		// A point on the page, away from every element of the fixture, so
		// only the asked coordinates can explain the record.
		const wantX, wantY = 200, 300
		res = parityExec(t, registry, "browser_click",
			map[string]any{"x": wantX, "y": wantY})
		require.False(t, res.IsError, "the click at a point must succeed; got: %s", res.ForLLM)

		var taps []browserpages.Record
		require.Eventually(t, func() bool {
			taps = srv.Of("click")
			return len(taps) >= 1
		}, 3*time.Second, 100*time.Millisecond, "the page's click record arrives")
		require.Len(t, taps, 1, "one tap at the point; got %d", len(taps))
		require.Equal(t, "touch", taps[0].Str("pointerType"),
			"the click at a point is a tap (FR-012)")
		require.InDelta(t, float64(wantX), taps[0].Num("x"), 1,
			"the tap landed at the asked point's width (page is at the top, so page and view agree)")
		require.InDelta(t, float64(wantY), taps[0].Num("y"), 1,
			"the tap landed at the asked point's height")
	})

	t.Run("click in an embedded page is one tap there", func(t *testing.T) {
		srv.Reset() // each case judges its own records against an empty list
		res := parityExec(t, registry, "browser_navigate",
			map[string]any{"url": srv.MainURL("/everywhere"), "view": map[string]any{"preset": "phone"}})
		require.False(t, res.IsError, "the phone view navigation must succeed; got: %s", res.ForLLM)

		// The second site's own button, found inside the embedded page like
		// any locator (FR-014: nothing extra is needed). The second site's
		// page is the embedded one of place O — its records arrive on the
		// second site's own collector, so the record's site and place prove
		// the tap landed THERE.
		res = parityExec(t, registry, "browser_click",
			map[string]any{"text": "Go O"})
		require.False(t, res.IsError, "the click in the embedded page must succeed; got: %s", res.ForLLM)

		var taps []browserpages.Record
		require.Eventually(t, func() bool {
			taps = nil // Rebuild from the embedded page's current records.
			for _, r := range srv.Of("go-click") {
				if r.Site == "second" && r.Str("place") == "O" {
					taps = append(taps, r)
				}
			}
			return len(taps) >= 1
		}, 3*time.Second, 100*time.Millisecond, "the embedded page's record arrives")
		require.Len(t, taps, 1, "one tap in the embedded page; got %d", len(taps))
		require.Equal(t, "touch", taps[0].Str("pointerType"),
			"the click in the embedded page is a tap (FR-012)")
	})
}
