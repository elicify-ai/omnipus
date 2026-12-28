package browser

// parity_s016_components_test.go — FR-016 (row 16) "Web components",
// scenarios S-016.1 to S-016.3.
//
// Spec oracle (FR-016): "Locators MUST find elements inside open web
// components, also nested, by selector, text and role with name, and all
// tools MUST act on them. The inside of a closed component cannot be
// searched by selector or text: M-30 points to a screenshot and a click at
// a point."
//
// RED note: today's lookups run document.querySelector/text search over the
// light DOM only, so both open-component clicks fail today with "not found"
// — the test fails on the expected SUCCESS, which is exactly the missing
// ability. S-016.3 additionally needs the click-at-a-point arguments (x, y,
// FR-004), absent today: BLOCKED fatal.
//
// M-30: `<locator> was not found. This page has <n> closed web components
// that can't be looked into. Take a screenshot and click at a point (x, y).`

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParity_S016_1_OpenComponentFoundAndActed: on /components both
// `text: Save` and `selector: #save` reach the button inside the nested open
// components (x-outer > x-inner > #save); the inner button counts two clicks.
func TestParity_S016_1_OpenComponentFoundAndActed(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/components"))

	res := parityExec(t, registry, "browser_click", map[string]any{"text": "Save"})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"text: Save must reach the button inside the OPEN nested components; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#save"})
	require.NotNil(t, res)
	require.False(t, res.IsError,
		"selector: #save must reach the same button inside the open components; got: %s", res.ForLLM)

	require.Eventually(t, func() bool {
		return len(srv.Of("click")) >= 2
	}, 5*time.Second, 25*time.Millisecond, "both inner-button click reports arrive")
	clicks := srv.Of("click")
	require.Len(t, clicks, 2, "the inner button counted two clicks")
	require.Equal(t, "save", clicks[0].Str("id"))
	require.Equal(t, "x-inner", clicks[0].Str("component"),
		"the click happened inside the component, not on a host")
}

// TestParity_S016_2_ClosedComponentRefusedWithM30: `text: Secret` cannot be
// searched inside the CLOSED component; the refusal is M-30, naming one
// closed component and pointing at a screenshot and a click at a point.
func TestParity_S016_2_ClosedComponentRefusedWithM30(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/components"))

	res := parityExec(t, registry, "browser_click",
		map[string]any{"text": "Secret"})
	wantRefusal(t, res, "browser_click",
		"was not found",
		"closed web component",
		"Take a screenshot and click at a point")

	require.Empty(t, srv.Of("click"), "no click may be recorded on a refusal")
}

// TestParity_S016_3_ClickAtThePointOfSecret: the agent reads the closed
// component host's position (browser_evaluate, a normal tool), clicks at
// that point, and the closed component's button counts one click.
func TestParity_S016_3_ClickAtThePointOfSecret(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/components"))

	needParam(t, registry, "browser_click", "x", "FR-004 x/y / S-016.3")
	needParam(t, registry, "browser_click", "y", "FR-004 x/y / S-016.3")

	// The HOST element sits in the light DOM — its box is readable; the
	// button inside the closed shadow fills it.
	res := parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": `(() => {
			const r = document.querySelector('x-closed').getBoundingClientRect();
			return { x: r.x, y: r.y, width: r.width, height: r.height };
		})()`})
	require.NotNil(t, res)
	require.False(t, res.IsError, "reading the host box must succeed; got: %s", res.ForLLM)

	var payload struct {
		Result struct {
			X      float64 `json:"x"`
			Y      float64 `json:"y"`
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &payload), "result must be JSON: %s", res.ForLLM)
	require.Greater(t, payload.Result.Width, float64(0), "the host must be laid out")

	res = parityExec(t, registry, "browser_click",
		map[string]any{
			// FR-004's x/y are whole numbers (the tool's text) — the centre point is
			// rounded to it, never a fraction.
			"x": math.Round(payload.Result.X + payload.Result.Width/2),
			"y": math.Round(payload.Result.Y + payload.Result.Height/2),
		})
	require.NotNil(t, res)
	require.False(t, res.IsError, "clicking at the point must succeed; got: %s", res.ForLLM)

	require.Eventually(t, func() bool {
		return len(srv.Of("click")) >= 1
	}, 5*time.Second, 25*time.Millisecond, "the closed-button click report arrives")
	clicks := srv.Of("click")
	require.Len(t, clicks, 1, "the closed component's button counted one click")
	require.Equal(t, "secret", clicks[0].Str("id"))
	require.Equal(t, "x-closed", clicks[0].Str("component"))
}
