package browser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const sharedRecordingStartNote = "The recording can also show what a person does and types in these tabs. Say so when you tell them about it."

func TestSharedRecordingIncludesTheLastPersonActBeforeStop(t *testing.T) {
	w := newSharedTypingPage(t)
	home := t.TempDir()
	agent := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(agent, newOperatorResolver(w.mgr), true, home, true))
	record := func(action string) map[string]any {
		t.Helper()
		return sharedSuccessfulResult(t, w.exec(t, agent, parityTurnAgent, "browser_screenshot", map[string]any{"record": action}))
	}
	started := record("start")
	require.Equal(t, true, started["success"], "recording must be running before the person uses the tab")
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			record("stop")
		}
	})
	assert.Equal(t, sharedRecordingStartNote, started["note"])

	tab := w.personTabCtx(t)
	button := spotOn(t, tab, "start").own
	w.personClickAt(t, button.X, button.Y)
	click := w.exec(t, agent, parityTurnAgent, "browser_click", map[string]any{"selector": "#start"})
	sharedSuccessfulResult(t, click)
	w.personClickAt(t, button.X, button.Y)
	var count string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &count)))
	require.Equal(t, "3", count, "both person clicks and the agent click must really land")
	result := record("stop")
	stopped = true
	require.Equal(t, true, result["success"])
	require.NotContains(t, result, "problem")

	text := parityS026StepsMD(t, parityS026RecordingsDir(t, home))
	const personRow = "| a person used the tab too |"
	const agentRow = "| browser_click |"
	const endRow = "| end of the recording: stopped |"
	first := strings.Index(text, personRow)
	agentAt := strings.Index(text, agentRow)
	last := strings.LastIndex(text, personRow)
	end := strings.Index(text, endRow)
	require.NotEqual(t, -1, first, "the earlier click must already appear in the recording: %s", text)
	require.Greater(t, agentAt, first, "the agent action distinguishes the earlier click from the last click")
	require.Greater(t, end, agentAt, "the notes must contain the explicit end")
	assert.Equal(t, 2, strings.Count(text, personRow), "both separate person acts must be recorded exactly once")
	assert.True(t, agentAt < last && last < end, "the final person row must appear after the last agent action and before the end: %s", text)
}
