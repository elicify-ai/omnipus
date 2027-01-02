package browser

// parity_s007_hover_scroll_test.go — FR-007 "Scroll" acceptance tests (spec
// §FR-007, scenarios S-007.1 to S-007.6).
//
// Oracles come from the spec's scenario table:
//   S-007.1  /scroll at the top, view 720 high; hover scroll:down → position
//            720; the result has position, height 6,000 and "not at the end"
//   S-007.2  hover "Log" with scroll:bottom → the box is at its end, the page
//            did not move
//   S-007.3  hover the deep link (5,500 px down) with scroll:into_view → it
//            lies in the visible part
//   S-007.4  at the end; hover scroll:down → success with moved:0 and "at
//            the end"
//   S-007.5  hover a heading with scroll:down → refused with M-19
//   S-007.6  a page that fits the window, a scrollable div#list in its
//            middle; hover scroll:down without a locator → the box moved,
//            the page did not; the result has box: div#list
//
// M-19: "<element> can't be scrolled."
//
// `scroll` (and `amount`) are NEW browser_hover arguments; the rows die
// loudly with BLOCKED naming FR-007 until they exist — never a skip.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestParity_S007_1_PageScrollDown_PositionAndHeight: one scroll:down on the
// 720-high view moves the page to position 720; the result carries the
// position, the page's 6,000 height and "not at the end" (spec S-007.1).
//
// The view is SET first — 1280 x 720 through the agent's own navigate (the
// view is turn-scoped, so the call carries the parity turn): without it the
// row measured whatever window Chrome happened to open
// (S-007.1: position 1,353 on a taller window).
func TestParity_S007_1_PageScrollDown_PositionAndHeight(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)

	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/scroll"),
			"view": map[string]any{"width": 1280, "height": 720}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the 1280x720 navigation must succeed; got: %s", res.ForLLM)

	needParam(t, registry, "browser_hover", "scroll", "FR-007/S-007.1")
	res = parityExec(t, registry, "browser_hover",
		map[string]any{"selector": "body", "scroll": "down"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the scroll must succeed; got: %s", res.ForLLM)

	m := decodeJSON(t, res.ForLLM)
	pos, _ := m["position"].(float64)
	require.InDelta(t, 720, pos, 40, "one page-down lands at about 720 (spec S-007.1); got %v", pos)
	height, _ := m["height"].(float64)
	require.Equal(t, float64(6000), height, "the result carries the page's height 6,000 (spec S-007.1)")
	require.Contains(t, res.ForLLM, "not at the end", "the result says not at the end (spec S-007.1)")

	// The page reports its scroll asynchronously over HTTP.
	require.Eventually(t, func() bool {
		return len(srv.Of("scroll")) > 0
	}, 5*time.Second, 25*time.Millisecond, "the page recorded the scroll")
}

// TestParity_S007_2_LogBoxScrollBottom_PageDoesNotMove: hovering "Log" with
// scroll:bottom brings the BOX to its end and the page does not move (spec
// S-007.2).
func TestParity_S007_2_LogBoxScrollBottom_PageDoesNotMove(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/scroll"))

	needParam(t, registry, "browser_hover", "scroll", "FR-007/S-007.2")

	// The Log box sits below the 6,000-pixel spacer: bring it into view by
	// hand first? No — the spec's row has the box reachable by hover; the
	// hover itself must find it. The page is at the top; scroll:bottom acts
	// on the BOX, not the page.
	res := parityExec(t, registry, "browser_hover",
		map[string]any{"role": "region", "name": "Log", "scroll": "bottom"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the box scroll must succeed; got: %s", res.ForLLM)

	require.Eventually(t, func() bool {
		for _, r := range srv.Of("scroll") {
			if r.Str("target") == "log" && r.Bool("atEnd") {
				return true
			}
		}
		return false
	}, 5*time.Second, 25*time.Millisecond, "the box reported reaching its end")
	logs := srv.Of("scroll")
	require.NotEmpty(t, logs, "the box recorded its scroll")
	logEnd := false
	for _, r := range logs {
		if r.Str("target") == "log" && r.Bool("atEnd") {
			logEnd = true
		}
	}
	require.True(t, logEnd, "the box is at its end (spec S-007.2)")

	// The page did not move: the only scroll records are the box's.
	for _, r := range logs {
		require.Equal(t, "log", r.Str("target"), "the page did not move — only the box scrolled (spec S-007.2)")
	}
}

// TestParity_S007_3_IntoView_LinkBecomesVisible: scroll:into_view on the link
// 5,500 pixels down brings it into the visible part (spec S-007.3).
func TestParity_S007_3_IntoView_LinkBecomesVisible(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/scroll"))

	needParam(t, registry, "browser_hover", "scroll", "FR-007/S-007.3")
	res := parityExec(t, registry, "browser_hover",
		map[string]any{"selector": "#deep-link", "scroll": "into_view"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the into-view scroll must succeed; got: %s", res.ForLLM)

	// It lies in the visible part: the link's box is inside the viewport.
	res2 := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": `(function () {
  var r = document.getElementById('deep-link').getBoundingClientRect();
  return JSON.stringify({top: r.top, bottom: r.bottom, vh: window.innerHeight});
})()`})
	require.False(t, res2.IsError, "reading the link's box must succeed; got: %s", res2.ForLLM)
	var box struct {
		Top    float64 `json:"top"`
		Bottom float64 `json:"bottom"`
		Vh     float64 `json:"vh"`
	}
	require.NoError(t, json.Unmarshal([]byte(mustJSONString(t, res2)), &box), "the box must decode")
	require.GreaterOrEqual(t, box.Top, 0.0, "the link's top is inside the view")
	require.LessOrEqual(t, box.Bottom, box.Vh, "the link's bottom is inside the view (spec S-007.3)")
}

// TestParity_S007_4_AtTheEnd_MovedZero: hovering scroll:down at the end of
// the page succeeds with moved:0 and "at the end" (spec S-007.4).
func TestParity_S007_4_AtTheEnd_MovedZero(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/scroll"))

	needParam(t, registry, "browser_hover", "scroll", "FR-007/S-007.4")

	// Drive the page to its end first: repeated scroll:down calls. Twelve
	// covers the fixed 6,000-pixel page at any view height (6000/720 ≈ 9);
	// the red run's moved-1000 was the page's own load-more block raising
	// the end every time it was reached — the page now has a real end
	// (S-007.4), the loop was not one step short.
	for i := 0; i < 12; i++ {
		res := parityExec(t, registry, "browser_hover",
			map[string]any{"selector": "body", "scroll": "down"})
		require.False(t, res.IsError, "the %dth scroll must succeed; got: %s", i, res.ForLLM)
	}

	res := parityExec(t, registry, "browser_hover",
		map[string]any{"selector": "body", "scroll": "down"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "scrolling at the end succeeds (spec S-007.4); got: %s", res.ForLLM)
	m := decodeJSON(t, res.ForLLM)
	moved, _ := m["moved"].(float64)
	require.Equal(t, float64(0), moved, "moved is 0 at the end (spec S-007.4)")
	require.Contains(t, res.ForLLM, "at the end", "the result says at the end (spec S-007.4)")
}

// TestParity_S007_5_UnscrollableHeading_M19: a heading cannot be scrolled —
// refused with M-19 (spec S-007.5).
func TestParity_S007_5_UnscrollableHeading_M19(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/scroll"))

	needParam(t, registry, "browser_hover", "scroll", "FR-007/S-007.5")
	res := parityExec(t, registry, "browser_hover",
		map[string]any{"selector": "#a-heading", "scroll": "down"})
	wantRefusal(t, res, "browser_hover", "can't be scrolled")
}

// mustJSONString returns a successful result's raw JSON payload (its ForLLM)
// — a local readability helper for the evaluate-based probes above.
func mustJSONString(t *testing.T, res *tools.ToolResult) string {
	t.Helper()
	require.NotNil(t, res)
	require.False(t, res.IsError, "the call must succeed; got: %s", res.ForLLM)
	return res.ForLLM
}

// s007FitsPageHTML: a page that fits the window (the page itself cannot
// scroll) with a scrollable box #list in its middle — tall content in a
// 300 px window of its own. The page records the window's own scrolls as
// beacons, so "the page did not move" is decided by the server, not by a
// field the tool computed.
const s007FitsPageHTML = `<!doctype html><html><head><style>
html, body { margin: 0; height: 100%; overflow: hidden; }
#list { position: absolute; top: 50%; left: 50%; transform: translate(-50%, -50%);
        width: 320px; height: 300px; overflow-y: auto; }
#list > div { height: 40px; background: #eef; border-bottom: 1px solid #ccd; }
</style></head><body>
<div id="list"><div>r1</div><div>r2</div><div>r3</div><div>r4</div><div>r5</div><div>r6</div><div>r7</div><div>r8</div><div>r9</div><div>r10</div><div>r11</div><div>r12</div><div>r13</div><div>r14</div><div>r15</div></div>
<script>
  window.addEventListener('scroll', function (e) {
    var at = e.target;
    if (at === document || at === document.documentElement || at === window) {
      navigator.sendBeacon('/record?id=pagescroll');
    }
  }, true);
</script>
</body></html>`

// TestParity_S007_6_FitsWindow_BoxScrollsPageDoesNot: the page fits the
// window and a scrollable div#list sits in its middle; hover scroll:down
// with no locator finds the box at the view centre, moves the box and not
// the page, and names it (spec S-007.6). RED on a tree that only ever
// scrolls the page: the box stays where it is, the box is not named, and a
// scroll of the page itself would turn the page-scroll beacon red.
func TestParity_S007_6_FitsWindow_BoxScrollsPageDoesNot(t *testing.T) {
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/s007-fits", s007FitsPageHTML))

	needParam(t, registry, "browser_hover", "scroll", "FR-007/S-007.6")
	res := parityExec(t, registry, "browser_hover", map[string]any{"scroll": "down"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "scrolling down must succeed; got: %s", res.ForLLM)

	m := decodeJSON(t, res.ForLLM)
	require.Equal(t, "div#list", m["box"], "the result names the box it scrolled (spec S-007.6)")
	moved, _ := m["moved"].(float64)
	require.Greater(t, moved, float64(0), "the box moved (spec S-007.6); got: %s", res.ForLLM)
	position, _ := m["position"].(float64)
	require.Greater(t, position, float64(0), "the box has a position after the scroll (spec S-007.6)")

	// The page did not move: the beacon for a window scroll stays away. The
	// read waits the beacon's own flight time first, so a scroll that did
	// happen can never hide.
	require.Equal(t, 0, pages.clickCount("pagescroll"),
		"the page did not move: no window scroll was recorded (spec S-007.6)")
}
