package browser

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// halfClickPage asks something at the first or second of two clicks, and at the
// start or the end of a drag.
const halfClickPage = `<!doctype html><html><head><style>
#first, #second, #grab, #calm, #drop, #asks { position: absolute; width: 120px; height: 50px; background: #ddd; }
#first { left: 20px; top: 20px; } #second { left: 220px; top: 20px; } #next { position: absolute; left: 420px; top: 20px; }
#grab { left: 20px; top: 120px; } #calm { left: 220px; top: 120px; } #drop { left: 20px; top: 260px; } #asks { left: 220px; top: 260px; }
</style></head><body>
<div id="first" onclick="if (++first === 1) { alert('First?'); }">first</div>
<div id="second" onclick="if (++second === 2) { alert('Second?'); }">second</div>
<div id="grab" onmousedown="alert('Hold?')">grab</div><div id="calm">calm</div>
<div id="drop">drop</div><div id="asks" onmouseup="alert('Drop?')">asks</div>
<button id="next" onclick="next++">Next</button>
<script>var first = 0, second = 0, next = 0;</script></body></html>`

func TestHalfClicked_IsNotFinishedAndStopsTheSteps(t *testing.T) {
	twice := func(on string) map[string]any { return map[string]any{"selector": on, "count": 2} }
	drag := func(from, to string) map[string]any {
		return map[string]any{"selector": from, "drag_to": map[string]any{"selector": to}}
	}
	step := func(tool string, args map[string]any) any { return map[string]any{"tool": tool, "arguments": args} }

	for name, row := range map[string]struct {
		args map[string]any
		half string // the part that is missing, "" when all of it went out
	}{
		"double click, dialog at the first click":  {twice("#first"), "Only the first of the two clicks went out."},
		"double click, dialog at the second click": {twice("#second"), ""},
		"drag, dialog at the start":                {drag("#grab", "#drop"), "The drag stopped there and did not reach its target."},
		"drag, dialog at the drop":                 {drag("#calm", "#asks"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			registry, _ := parityRegistry(t)
			pages := a16PageServer(t)
			url := pages.serveAt(t, "/half-click", halfClickPage)

			parityNavigate(t, registry, url)
			res := parityExec(t, registry, "browser_click", row.args)
			require.False(t, res.IsError, "a dialog is no error; got: %s", res.ForLLM)
			got := decodeJSON(t, res.ForLLM)
			require.Contains(t, got["dialog"], "The page opened a alert dialog saying", "got: %s", res.ForLLM)
			if row.half == "" {
				require.Equal(t, true, got["success"], "got: %s", res.ForLLM)
				require.NotContains(t, got, "finished", "got: %s", res.ForLLM)
			} else {
				require.Contains(t, got["dialog"], row.half)
				require.NotContains(t, got, "success", "got: %s", res.ForLLM)
				require.Equal(t, false, got["finished"], "got: %s", res.ForLLM)
			}
			answered := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
			require.False(t, answered.IsError, answered.ForLLM)

			parityNavigate(t, registry, url)
			ctx := WithStepRunner(context.Background(), &a25StepRunner{registry: registry})
			res = parityExecCtx(t, registry, "browser_steps", ctx, map[string]any{"steps": []any{
				step("browser_click", row.args),
				step("browser_handle_dialog", map[string]any{"accept": true}),
				step("browser_click", map[string]any{"selector": "#next"}),
			}})
			require.False(t, res.IsError, "a dialog is no error; got: %s", res.ForLLM)
			says, went := []string{"browser_steps: 3 of 3 steps are done.", "1. browser_click: done\n"}, "next 1"
			if row.half != "" {
				went = "next 0"
				says = []string{
					"browser_steps: 0 of 3 steps are done. The run stopped at step 1.",
					"1. browser_click: not finished\n", row.half, "3. browser_click: not run",
				}
				answered := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
				require.False(t, answered.IsError, answered.ForLLM)
			}
			for _, want := range says {
				require.Contains(t, res.ForLLM, want)
			}
			next := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "'next ' + next"})
			require.Contains(t, next.ForLLM, went, "how often the next button was clicked")
		})
	}
}
