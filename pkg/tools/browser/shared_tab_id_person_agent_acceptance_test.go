package browser

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Repair round 2 row 13, case B. The agent's close is prepared from its
// old list before the person's close, but reaches the server afterwards.
func TestSharedTabIDPersonAndAgentCloseOnlyTheirNamedTabs(t *testing.T) {
	w := newParityWheel(t)
	m, sid := w.mgr, w.mgr.OperatorSessionID()
	pages := a16PageServer(t)
	urls := []string{
		pages.serveAt(t, "/A", "<!doctype html><title>A</title>"),
		pages.serveAt(t, "/B", "<!doctype html><title>B</title>"),
		pages.serveAt(t, "/C", "<!doctype html><title>C</title>"),
	}
	for n, url := range urls {
		name := "browser_open_tab"
		if n == 0 {
			name = "browser_navigate"
		}
		sharedSuccessfulResult(t, w.exec(t, w.regPerson, parityTurnPerson, name, map[string]any{"url": url}))
	}

	updates := make(chan []Tab, 16)
	const viewer = "tab-id-panel"
	live := m.Live()
	require.NoError(t, live.Attach(sid, viewer, func(string) {}, func(tabs []Tab, _ int) {
		select {
		case updates <- append([]Tab(nil), tabs...):
		default:
		}
	}))
	t.Cleanup(func() { live.Detach(sid, viewer) })
	var panel []Tab
	select {
	case panel = <-updates:
	case <-time.After(5 * time.Second):
		t.Fatal("the attached panel did not receive its tab list")
	}
	require.Len(t, panel, 3)
	panelIDs := map[string]bool{}
	for i, tab := range panel {
		require.Equal(t, urls[i], tab.URL)
		require.NotEmpty(t, tab.ID, "panel tab %d must carry an ID", i)
		require.NotContains(t, panelIDs, tab.ID, "each panel tab has its own ID")
		panelIDs[tab.ID] = true
	}

	list := sharedSuccessfulResult(t, w.exec(t, w.regAgent, parityTurnAgent, "browser_list_tabs", nil))
	agentRows, ok := list["operator_tabs"].([]any)
	require.True(t, ok, "the agent must be able to list the person's tabs")
	require.Len(t, agentRows, 3)
	var agentB map[string]any
	for i, entry := range agentRows {
		row, ok := entry.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, urls[i], row["url"], "both callers see the same addresses and order")
		assert.Equal(t, panel[i].ID, row["id"], "panel and agent must name the same Chrome tab by the same ID")
		if row["url"] == urls[1] {
			agentB = row
		}
	}
	require.NotNil(t, agentB, "the agent saw B before A was closed")
	pending := map[string]any{"tab_id": agentB["id"]}

	afterA, _, err := m.CloseTabContext(context.Background(), sid, panel[0].ID)
	require.NoError(t, err)
	require.Len(t, afterA, 2)
	require.Equal(t, []string{panel[1].ID, panel[2].ID}, []string{afterA[0].ID, afterA[1].ID}, "the person closed only A before the agent's original command arrived")
	result := w.exec(t, w.regAgent, parityTurnAgent, "browser_close_tab", pending)
	assert.False(t, result.IsError, "the older B command must succeed: %s", result.ForLLM)
	assert.Nil(t, result.Deferred, "the person does not lock the browser against the agent")
	left, _, err := m.ListTabs(sid)
	require.NoError(t, err)
	require.Len(t, left, 1, "only the untouched C may remain")
	assert.Equal(t, panel[2].ID, left[0].ID, "C keeps its original identity")
	assert.Equal(t, urls[2], left[0].URL)
	openURLs := w.targetURLs(t)
	assert.Contains(t, openURLs, urls[2], "C must remain open in Chrome, not just in the list")
	assert.NotContains(t, openURLs, urls[0], "A closed in Chrome")
	assert.NotContains(t, openURLs, urls[1], "B closed in Chrome")
}
