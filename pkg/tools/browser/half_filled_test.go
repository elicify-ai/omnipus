package browser

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// halfFillPage has a field that asks something as soon as text is in it, one that
// asks when its third key goes down, and one that never asks.
const halfFillPage = `<!doctype html><html><body><form onsubmit="event.preventDefault(); sent++">
<input id="asks" oninput="alert('Sure?')"><input id="quiet"><input id="keys"><button id="send">Send</button></form>
<script>
var sent = 0, downs = 0;
document.getElementById('keys').addEventListener('keydown', function () { if (++downs === 3) { alert('Third?'); } });
</script></body></html>`

func openHalfFillPage(t *testing.T) *tools.ToolRegistry {
	t.Helper()
	registry, _ := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/half", halfFillPage))
	return registry
}

func formOf(selectors ...string) map[string]any {
	fields := make([]any, len(selectors))
	for i, selector := range selectors {
		fields[i] = map[string]any{"selector": selector, "text": "abcdef"}
	}
	return map[string]any{"fields": fields}
}

func TestHalfFilled_IsNoSuccess(t *testing.T) {
	slowly := map[string]any{"selector": "#keys", "text": "abcdef", "slowly": true}
	for name, row := range map[string]struct {
		args map[string]any
		half bool
		says []string
	}{
		"form, dialog at the first field": {
			formOf("#asks", "#quiet"), true, []string{`"filled"`, `"not tried"`, "1 of 2 fields were filled before that."},
		},
		"form, dialog at the last field": {formOf("#quiet", "#asks"), false, []string{`"filled"`}},
		"slow typing cut short":          {slowly, true, []string{"2 of 6 characters were typed"}},
		"text at once":                   {map[string]any{"selector": "#asks", "text": "abcdef"}, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			res := parityExec(t, openHalfFillPage(t), "browser_type", row.args)
			require.False(t, res.IsError, "a dialog is no error; got: %s", res.ForLLM)
			got := decodeJSON(t, res.ForLLM)
			require.Contains(t, got["dialog"], "The page opened a alert dialog saying", "got: %s", res.ForLLM)
			if row.half {
				require.NotContains(t, got, "success", "got: %s", res.ForLLM)
				require.Equal(t, false, got["finished"], "got: %s", res.ForLLM)
			} else {
				require.Equal(t, true, got["success"], "got: %s", res.ForLLM)
				require.NotContains(t, got, "finished", "got: %s", res.ForLLM)
			}
			for _, says := range row.says {
				require.Contains(t, res.ForLLM, says)
			}
		})
	}
}

func TestHalfFilled_StopsTheSteps(t *testing.T) {
	step := func(tool string, args map[string]any) any { return map[string]any{"tool": tool, "arguments": args} }
	answer := step("browser_handle_dialog", map[string]any{"accept": true})
	send := step("browser_click", map[string]any{"selector": "#send"})
	form := step("browser_type", formOf("#asks", "#quiet"))
	slowly := step("browser_type", map[string]any{"selector": "#keys", "text": "abcdef", "slowly": true})
	whole := step("browser_type", formOf("#quiet", "#asks"))

	for name, row := range map[string]struct {
		steps []any
		says  []string
		sent  string
	}{
		"half a form": {
			[]any{form, answer, send},
			[]string{
				"browser_steps: 0 of 3 steps are done. The run stopped at step 1.", "1. browser_type: not finished\n",
				`"not tried"`, "alert dialog", "2. browser_handle_dialog: not run", "3. browser_click: not run",
			}, "0",
		},
		"half a text": {
			[]any{slowly, answer, send},
			[]string{
				"browser_steps: 0 of 3 steps are done. The run stopped at step 1.", "1. browser_type: not finished\n",
				"2 of 6 characters were typed", "3. browser_click: not run",
			}, "0",
		},
		"half a form as the last step": {
			[]any{step("browser_get_text", map[string]any{"selector": "body"}), form},
			[]string{"browser_steps: 1 of 2 steps are done. The run stopped at step 2.", "2. browser_type: not finished\n"}, "0",
		},
		"a whole form with a dialog": {
			[]any{whole, answer, send}, []string{"browser_steps: 3 of 3 steps are done.", "1. browser_type: done\n"}, "1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			registry := openHalfFillPage(t)
			ctx := WithStepRunner(context.Background(), &a25StepRunner{registry: registry})
			res := parityExecCtx(t, registry, "browser_steps", ctx, map[string]any{"steps": row.steps})
			require.False(t, res.IsError, "a dialog is no error; got: %s", res.ForLLM)
			for _, says := range row.says {
				require.Contains(t, res.ForLLM, says)
			}
			if row.sent == "0" {
				answered := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
				require.False(t, answered.IsError, answered.ForLLM)
			}
			sent := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "'sent ' + sent"})
			require.Contains(t, sent.ForLLM, "sent "+row.sent, "how often the form was sent")
		})
	}
}
