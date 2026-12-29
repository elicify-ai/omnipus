package browser

// parity_s005_drag_test.go — FR-005 "Drag" acceptance tests (spec §FR-005,
// scenarios S-005.1 to S-005.5).
//
// Oracles come from the spec's scenario table:
//   S-005.1  click "Buy milk" with drag_to:{text:Done} → the card is in
//            "Done" and only there
//   S-005.2  click the slider handle with drag_to 70% along → the slider is
//            68 to 72
//   S-005.3  drag_to:{text:Archive} (absent) → M-53 for the target; the page
//            saw no pressed button
//   S-005.4  start and target 5,000 pixels apart → refused with M-15
//   S-005.5  start in the page, target in an embedded page → refused with
//            M-16; nothing was pressed
//
// M-15: "start and target don't fit on the screen together. Set a larger
//        view with browser_navigate and view, or drag in two steps."
// M-16: "start and target are in different embedded pages; dragging between
//        them doesn't work. Nothing was pressed."
//
// `drag_to` is a NEW browser_click argument; the rows die loudly with
// BLOCKED naming FR-005 until it exists — never a skip.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// TestParity_S005_1_CardDraggedToDone: drag_to the "Done" column — the card
// ends up in "Done" and only there (spec S-005.1).
func TestParity_S005_1_CardDraggedToDone(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/board"))

	needParam(t, registry, "browser_click", "drag_to", "FR-005/S-005.1")
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#card", "drag_to": map[string]any{"text": "Done"}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the drag must succeed; got: %s", res.ForLLM)

	var drops []browserpages.Record
	require.Eventually(t, func() bool {
		drops = srv.Of("drag")
		return len(drops) >= 1
	}, 3*time.Second, 100*time.Millisecond, "the page's drop record arrives")
	require.Len(t, drops, 1, "exactly one drop reached the page")
	require.Equal(t, "done", drops[0].Str("to"), "the card dropped on Done (spec S-005.1)")
	require.True(t, drops[0].Bool("trusted"), "the drop is a trusted event")

	// "and only there": the card is a child of #done now.
	res = parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "document.getElementById('card').parentElement.id"})
	require.False(t, res.IsError, "reading the card's parent must succeed; got: %s", res.ForLLM)
	parent, _ := decodeJSON(t, res.ForLLM)["result"].(string)
	require.Equal(t, "done", parent, "the card is in Done and only there (spec S-005.1)")
}

// TestParity_S005_2_SliderDraggedTo70Percent: drag_to 70 % along the track —
// the slider lands between 68 and 72 (spec S-005.2).
func TestParity_S005_2_SliderDraggedTo70Percent(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/board"))

	needParam(t, registry, "browser_click", "drag_to", "FR-005/S-005.2")

	// "drag_to 70 % along" (spec S-005.2) is a POINT: drag_to takes a
	// locator or a point (spec FR-005; accepted click parameter object has
	// no per-cent key). Read the track's box and aim 70 % along it.
	rectRes := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": `(function () {
  var r = document.getElementById('slider-track').getBoundingClientRect();
  return JSON.stringify({left: r.left, top: r.top, width: r.width, height: r.height});
})()`})
	require.False(t, rectRes.IsError, "reading the track's box must succeed; got: %s", rectRes.ForLLM)
	var wrapped struct {
		Result string `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(rectRes.ForLLM), &wrapped), "the evaluate result must decode")
	var box struct {
		Left   float64 `json:"left"`
		Top    float64 `json:"top"`
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	}
	require.NoError(t, json.Unmarshal([]byte(wrapped.Result), &box),
		"the track's box must decode; got: %s", wrapped.Result)
	target := map[string]any{"x": int(box.Left + 0.7*box.Width), "y": int(box.Top + box.Height/2)}

	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#slider-handle", "drag_to": target})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the slider drag must succeed; got: %s", res.ForLLM)

	var slider []browserpages.Record
	require.Eventually(t, func() bool {
		slider = srv.Of("slider")
		return len(slider) >= 1
	}, 3*time.Second, 100*time.Millisecond, "the page's slider record arrives")
	require.Len(t, slider, 1, "exactly one slider drag completed")
	require.GreaterOrEqual(t, slider[0].Num("value"), float64(68), "the slider is at least 68 (spec S-005.2)")
	require.LessOrEqual(t, slider[0].Num("value"), float64(72), "the slider is at most 72 (spec S-005.2)")
}

// TestParity_S005_3_AbsentTarget_M53_NoPressedButton: drag_to a target that
// does not exist — refused with M-53 for the TARGET, and the page saw no
// pressed button (spec S-005.3).
func TestParity_S005_3_AbsentTarget_M53_NoPressedButton(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/board"))

	needParam(t, registry, "browser_click", "drag_to", "FR-005/S-005.3")
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#card", "drag_to": map[string]any{"text": "Archive"}})
	wantRefusal(t, res, "browser_click", "not found")

	require.Empty(t, srv.Of("dragstart"), "the page saw no pressed button (spec S-005.3)")
	require.Empty(t, srv.Of("drag"), "nothing was dragged")
	require.Empty(t, srv.Of("slider-press"), "the slider was never pressed")
}

// TestParity_S005_4_TooFarApart_M15: start and target 5,000 pixels apart do
// not fit on the screen together — refused with M-15 (spec S-005.4).
func TestParity_S005_4_TooFarApart_M15(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/scroll"))

	needParam(t, registry, "browser_click", "drag_to", "FR-005/S-005.4")
	// /scroll's top ("top", y≈20) and its deep link (top:5500) are 5,000
	// pixels apart — farther apart than the 720-high view.
	res := parityExec(t, registry, "browser_click",
		map[string]any{"text": "top", "drag_to": map[string]any{"selector": "#deep-link"}})
	wantRefusal(t, res, "browser_click",
		"don't fit on the screen together", "drag in two steps")
}

// TestParity_S005_5_CrossFrameTarget_M16: start in the main page, target in
// an embedded page — refused with M-16 and nothing was pressed (spec
// S-005.5).
func TestParity_S005_5_CrossFrameTarget_M16(t *testing.T) {
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/checkout"))

	needParam(t, registry, "browser_click", "drag_to", "FR-005/S-005.5")
	// Start on the main page's OWN frame element (#pay-frame — the checkout
	// page's embedded-page element, unique to the main page) and target the
	// embedded Payment page's Pay button. The old start (#form-title) also
	// matched the h1 of the embedded page, so the tool first had to ask
	// WHICH one — the row never reached M-16 (S-005.5: make
	// the start unambiguous).
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#pay-frame",
			"drag_to": map[string]any{"text": "Pay"}})
	wantRefusal(t, res, "browser_click",
		"different embedded pages", "Nothing was pressed")

	// Nothing was pressed: no click, no drag, anywhere.
	require.Empty(t, srv.Of("card-pay"), "the payment page saw nothing")
	require.Empty(t, srv.Of("card-input"), "no field was touched")
}
