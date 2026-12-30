package gateway

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type releaseInputEvent2334 struct {
	method, kind, key, button string
	buttons, modifiers        int
}

// TestChromePageKeepsAgentRightButtonWhenViewerReleasesLeft covers the agent's held button through the real browser_click tool.
func TestReleaseLetsGoOfOnlyThisViewersInput(t *testing.T) {
	const cdpShift = 8
	var mu sync.Mutex
	var seen []releaseInputEvent2334
	viewer := openViewport2334Client(t, func(method string, params map[string]json.RawMessage) (bool, string) {
		var entry releaseInputEvent2334
		entry.method = method
		for k, field := range map[string]any{"type": &entry.kind, "key": &entry.key, "button": &entry.button, "buttons": &entry.buttons, "modifiers": &entry.modifiers} {
			if value, ok := params[k]; ok {
				if err := json.Unmarshal(value, field); err != nil {
					t.Errorf("decode browser input %s: %v", k, err)
				}
			}
		}
		mu.Lock()
		seen = append(seen, entry)
		mu.Unlock()
		return false, ""
	})
	other := attachViewport2334First(t, viewer.fixture)
	readEvents := func() []releaseInputEvent2334 {
		mu.Lock()
		defer mu.Unlock()
		out := seen
		seen = nil
		return out
	}

	viewport2334Send(t, other, 0, 1, 1, generated.BrowserInputFrame{Kind: "key_down", Key: strPtr("Shift"), Code: strPtr("ShiftLeft"), Modifiers: payloadInt(cdpShift)})
	viewport2334Send(t, viewer, 0, 1, 1, generated.BrowserInputFrame{Kind: "key_down", Key: strPtr("ArrowLeft"), Code: strPtr("ArrowLeft")})
	x, y, w, h := 30.0, 20.0, 800.0, 600.0
	viewport2334Send(t, viewer, 0, 2, 2, generated.BrowserInputFrame{Kind: "mouse_down", X: &x, Y: &y, CaptureWidth: &w, CaptureHeight: &h, Button: strPtr("left")})
	require.Equal(t, []releaseInputEvent2334{
		{method: "Input.dispatchKeyEvent", kind: "rawKeyDown", key: "Shift", modifiers: cdpShift},
		{method: "Input.dispatchKeyEvent", kind: "rawKeyDown", key: "ArrowLeft"},
		{method: "Input.dispatchMouseEvent", kind: "mousePressed", button: "left", buttons: 1},
	}, readEvents(), "all three holds reached the shared browser before release")

	frame := generated.BrowserControlFrame{Type: "browser_control", Action: "release", InputEpoch: payloadInt(viewer.inputEpoch), ControlEpoch: payloadInt(1)}
	result := viewport2334Control(t, viewer, viewport2334Other, frame.Type, frame)
	requireViewport2334Ack(t, viewer, result, 1)
	require.Empty(t, result.statuses, "release acknowledges success without a status frame")

	released := readEvents()
	inputNames := make([]string, 0, len(released))
	for _, event := range released {
		inputNames = append(inputNames, event.kind+":"+event.key+event.button)
	}
	require.ElementsMatch(t, []string{"keyUp:ArrowLeft", "mouseReleased:left"}, inputNames,
		"viewer release sent commands beyond its own key and button, or failed to release them")
	for _, event := range released {
		assert.Zero(t, event.modifiers, "another viewer's Shift must not modify %s", event.kind)
	}

	viewport2334Send(t, other, 0, 2, 2, generated.BrowserInputFrame{Kind: "key_up", Key: strPtr("Shift"), Code: strPtr("ShiftLeft")})
	require.Equal(t, []releaseInputEvent2334{
		{method: "Input.dispatchKeyEvent", kind: "keyUp", key: "Shift"},
	}, readEvents(), "only the other viewer ends their own Shift hold")
}

func TestShiftHeldByOneViewerOnlyModifiesTheirPageClick2334(t *testing.T) {
	chrome := heldWireChrome(t)
	viewer, page := openViewportRefusalPage2334(t, chrome, [2]int{800, 600})
	other := attachViewport2334First(t, viewer.fixture)
	_, err := chromedp.Run(page, chromedp.Evaluate[bool](`(() => {
		window.viewerClickShifts = [];
		document.addEventListener('click', e => viewerClickShifts.push(e.shiftKey), true);
		return true;
	})()`))
	require.NoError(t, err)
	const cdpShift = 8
	viewport2334Send(t, other, 0, 1, 1, generated.BrowserInputFrame{Kind: "key_down", Key: strPtr("Shift"), Code: strPtr("ShiftLeft"), Modifiers: payloadInt(cdpShift)})
	viewport2334Click(t, viewer, 0, 1, 1, 40)
	viewport2334Click(t, other, 0, 2, 2, 40)
	got, err := chromedp.Run(page, chromedp.Evaluate[[]bool](`window.viewerClickShifts`))
	require.NoError(t, err)
	require.Equal(t, []bool{false, true}, got, "Chrome must see Shift only on the click from the viewer holding it")
	viewport2334Send(t, other, 0, 4, 4, generated.BrowserInputFrame{Kind: "key_up", Key: strPtr("Shift"), Code: strPtr("ShiftLeft")})
}
