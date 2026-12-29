package browser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A dialog cuts an action short. The list of the recording says so, like the result
// that the agent reads. An action that went out as a whole stays "ok", also when it
// opened a dialog.
func TestRecordingHalfDone_TheListSaysNotFinished(t *testing.T) {
	twice := func(on string) map[string]any { return map[string]any{"selector": on, "count": 2} }
	for name, row := range map[string]struct {
		page, tool string
		args       map[string]any
		want       string
	}{
		"double click, dialog at the first click":  {halfClickPage, "browser_click", twice("#first"), "not finished"},
		"double click, dialog at the second click": {halfClickPage, "browser_click", twice("#second"), "ok"},
		"drag, dialog at the start": {
			halfClickPage, "browser_click",
			map[string]any{"selector": "#grab", "drag_to": map[string]any{"selector": "#drop"}}, "not finished",
		},
		"form, dialog at the first field": {halfFillPage, "browser_type", formOf("#asks", "#quiet"), "not finished"},
		"form, dialog at the last field":  {halfFillPage, "browser_type", formOf("#quiet", "#asks"), "ok"},
	} {
		t.Run(name, func(t *testing.T) {
			registry, _, home := parityS050Registry(t)
			parityNavigate(t, registry, a16PageServer(t).serveAt(t, "/half", row.page))
			started := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
			require.False(t, started.IsError, started.ForLLM)

			res := parityExec(t, registry, row.tool, row.args)
			require.False(t, res.IsError, "a dialog is no error; got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, "alert dialog", "the test needs a dialog")

			var outcomes []string
			for _, line := range strings.Split(parityS026StepsMD(t, parityS026RecordingsDir(t, home)), "\n") {
				if cells := strings.Split(line, " | "); len(cells) == 5 && cells[1] == row.tool {
					outcomes = append(outcomes, cells[3])
				}
			}
			require.Equal(t, []string{row.want}, outcomes)
		})
	}
}
