package browser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 1 row 16: activity in the newly selected set, while the switch
// step is still returning, stops the group before the next tool dispatch.
func TestSharedStepsStopForActivityInTheNewlySelectedSet(t *testing.T) {
	w := newParityWheel(t)
	w.mgr.cfg.TakeControlEnabled = true
	pages := a16PageServer(t)
	own := pages.serveAt(t, "/step-chat", sharedTypingPage)
	operator := pages.serveAt(t, "/step-operator", sharedTypingPage)
	sharedSuccessfulResult(t, w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": operator}))
	w.personCaptureReady(t)
	w.personInput(t, LiveInput{Kind: "mouse_move", X: 1, Y: 1, HasXY: true})
	panel := w.personTabCtx(t)
	button := spotOn(t, panel, "start").own
	clicks := func() string {
		var value string
		require.NoError(t, runTab(panel, evaluateScript("document.querySelector('#clicks').value", &value)))
		return value
	}

	agent := testsBaseAgentCtx("steps-new-set")
	sharedSuccessfulResult(t, w.regAgent.ExecuteWithContext(agent, "browser_navigate", map[string]any{"url": own}, "", "", nil))
	listed := sharedSuccessfulResult(t, w.regAgent.ExecuteWithContext(agent, "browser_list_tabs", nil, "", "", nil))
	destination := testListedTabIDAt(t, listed, "operator_tabs", 0)
	runner := &sharedStepsProbe{registry: w.regAgent}
	runner.after = func() {
		require.Equal(t, "0", clicks(), "the switch cannot itself click the destination")
		w.personClickAt(t, button.X, button.Y)
		require.Equal(t, "1", clicks(), "the person's real panel click arrived during the switch step")
	}
	res := w.regAgent.ExecuteWithContext(WithStepRunner(agent, runner), "browser_steps", map[string]any{
		"steps": []any{
			map[string]any{"tool": "browser_switch_tab", "arguments": map[string]any{"tab_id": destination}},
			map[string]any{"tool": "browser_click", "arguments": map[string]any{"selector": "#start"}},
		},
	}, "", "", nil)
	assert.Equal(t, []string{"browser_switch_tab"}, runner.calls, "a step after the person's click must not reach the agent registry")
	assert.Equal(t, "1", clicks(), "only the person's click reaches the page")
	assert.Contains(t, res.ForLLM, "1 of 2 steps are done.")
	assert.Contains(t, res.ForLLM, wantPersonStoppedSteps)
	assert.Contains(t, res.ForLLM, "\n2. browser_click: not run")
}
