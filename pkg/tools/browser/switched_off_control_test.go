package browser

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A control that is only switched off is waited for a short time: what it needs
// is most likely something that the agent has to do first. Everything else that
// keeps a tool from acting still gets the whole time of the call.

const switchedOffSays = `is switched off (disabled). Nothing was done to it. ` +
	`Read the page to see what it still needs. If it only needs time, try again.`

// timedCall is spacedCall with the time that the tool took.
func timedCall(t *testing.T, reg *tools.ToolRegistry, tool string, args map[string]any) (*tools.ToolResult, time.Duration) {
	t.Helper()
	began := time.Now()
	res := spacedCall(t, reg, tool, args)
	return res, time.Since(began)
}

// S-004.14: disabled button, field, list, and aria-disabled button.
func TestSwitchedOff_AnswersAfterFiveSeconds(t *testing.T) {
	reg, _ := parityRegistryPageLimit(t, 30*time.Second)
	const page = `<button id="pay" onclick="window.presses = 1" disabled>Pay</button>` +
		`<div id="next" role="button" aria-disabled="true" onclick="window.presses = 1">Next</div>` +
		`<input id="open"><input id="city" disabled><select id="size" disabled><option>S<option>M</select>`

	for what, row := range map[string]struct {
		tool string
		args map[string]any
	}{
		"button":         {"browser_click", map[string]any{"selector": "#pay"}},
		"button by name": {"browser_click", map[string]any{"role": "button", "name": "Pay"}},
		"aria-disabled":  {"browser_click", map[string]any{"selector": "#next"}},
		"field":          {"browser_type", map[string]any{"selector": "#city", "text": "Oslo"}},
		"list":           {"browser_select_option", map[string]any{"selector": "#size", "value": "M"}},
		"second of two fields": {"browser_type", map[string]any{"fields": []any{
			map[string]any{"selector": "#open", "text": "Anna"}, map[string]any{"selector": "#city", "text": "Oslo"},
		}}},
	} {
		t.Run(what, func(t *testing.T) {
			spacedPage(t, reg, page)
			res, took := timedCall(t, reg, row.tool, row.args)
			require.Contains(t, res.ForLLM, switchedOffSays)
			require.GreaterOrEqual(t, took, 5*time.Second, "a control that needs a moment gets it")
			require.Less(t, took, 7*time.Second)
			require.EqualValues(t, 0, pageValue(t, reg, `window.presses || 0`))
			require.Equal(t, "", pageValue(t, reg, `document.getElementById('city').value`))
			require.Equal(t, "S", pageValue(t, reg, `document.getElementById('size').value`))
		})
	}
}

func TestSwitchedOff_SwitchedOnInTimeIsClicked(t *testing.T) {
	reg, _ := parityRegistryPageLimit(t, 30*time.Second)
	spacedPage(t, reg, `<button id="pay" onclick="window.presses = (window.presses || 0) + 1" disabled>Pay</button>`+
		`<script>setTimeout(() => { document.getElementById('pay').disabled = false; }, 2000);</script>`)
	res, took := timedCall(t, reg, "browser_click", map[string]any{"selector": "#pay"})
	require.False(t, res.IsError, res.ForLLM)
	require.Less(t, took, 5*time.Second)
	require.EqualValues(t, 1, pageValue(t, reg, `window.presses`))
}

// The time counts from the moment when nothing else is missing.
func TestSwitchedOff_CoveredFirstDoesNotCount(t *testing.T) {
	reg, _ := parityRegistryPageLimit(t, 30*time.Second)
	spacedPage(t, reg, `<button id="pay" onclick="window.presses = 1" disabled>Pay</button>`+
		`<div id="loading" style="position:fixed;inset:0;background:#fff">Loading</div>`+
		`<script>setTimeout(() => { document.getElementById('loading').remove(); }, 4500);`+
		`setTimeout(() => { document.getElementById('pay').disabled = false; }, 7500);</script>`)
	res, _ := timedCall(t, reg, "browser_click", map[string]any{"selector": "#pay"})
	require.False(t, res.IsError, res.ForLLM)
	require.EqualValues(t, 1, pageValue(t, reg, `window.presses`))
}

// Covered, moving and hidden elements get the whole time of the call.
func TestSwitchedOff_OtherReasonsKeepTheirTime(t *testing.T) {
	const limit = 8 * time.Second
	reg, _ := parityRegistryPageLimit(t, limit)
	const cover = `<div style="position:fixed;inset:0;background:#fff">Cookies</div>`
	for what, row := range map[string]struct{ body, says string }{
		"covered":                  {`<button id="pay">Pay</button>` + cover, "hit-testable (covered by "},
		"covered and switched off": {`<button id="pay" disabled>Pay</button>` + cover, "switched off (disabled)"},
		"moving": {`<button id="pay" style="position:absolute">Pay</button><script>let x = 0;
(function step() { x = (x + 7) % 300; document.getElementById('pay').style.left = x + 'px'; requestAnimationFrame(step); })();</script>`,
			"stable (the element is still moving)"},
	} {
		t.Run(what, func(t *testing.T) {
			spacedPage(t, reg, row.body)
			res, took := timedCall(t, reg, "browser_click", map[string]any{"selector": "#pay"})
			require.True(t, res.IsError, res.ForLLM)
			require.Contains(t, res.ForLLM, row.says)
			require.GreaterOrEqual(t, took, limit-500*time.Millisecond)
		})
	}
}

// A shorter time for the page wins.
func TestSwitchedOff_ShorterPageLimitWins(t *testing.T) {
	reg, _ := parityRegistryPageLimit(t, 3*time.Second)
	spacedPage(t, reg, `<button id="pay" onclick="window.presses = 1" disabled>Pay</button>`)
	res, took := timedCall(t, reg, "browser_click", map[string]any{"selector": "#pay"})
	require.True(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, switchedOffSays)
	require.Less(t, took, 4*time.Second)
	require.EqualValues(t, 0, pageValue(t, reg, `window.presses || 0`))
}
