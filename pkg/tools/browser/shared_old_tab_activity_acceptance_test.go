package browser

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 4 §14: there is no retroactive activity note merely because the
// agent switches to a tab where a person worked before its first look.
func TestSharedSwitchToAnOldTabDoesNotReportEarlierActivity(t *testing.T) {
	w := newSharedTypingPage(t)
	m, sid := w.mgr, w.mgr.OperatorSessionID()
	first := testTabIDAt(m, sid, 0)
	address := a16PageServer(t).serveAt(t, "/old-tab", sharedTypingPage)
	opened := sharedSuccessfulResult(t, w.exec(t, w.regPerson, parityTurnPerson, "browser_open_tab", map[string]any{"url": address}))
	old, ok := opened["tab_id"].(string)
	require.True(t, ok)
	require.NotEmpty(t, old)
	tab := w.personTabCtx(t)
	button := spotOn(t, tab, "start").own
	w.personClickAt(t, button.X, button.Y)
	var actual string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &actual)))
	require.Equal(t, "1", actual, "a real person already used the old tab")
	_, err := m.SwitchTabContext(context.Background(), sid, first)
	require.NoError(t, err)
	m.PersonActedInTabs(sid)

	// The fixture's two tool registries alone do not identify two people to
	// the note path. Give the unseen agent its own actual chat identity.
	agent := tools.WithAgentID(context.Background(), "old-tab-agent")
	agent = tools.WithTranscriptSessionID(agent, "old-tab-acceptance-chat")
	agent = tools.WithTurnID(agent, parityTurnAgent)
	call := func(name string, args map[string]any) map[string]any {
		return sharedSuccessfulResult(t, w.regAgent.ExecuteWithContext(agent, name, args, "", "", nil))
	}
	read := func() map[string]any { return call("browser_get_text", map[string]any{"selector": "#clicks"}) }
	require.Equal(t, "0", read()["text"], "the agent's first look is at A")
	selected := call("browser_switch_tab", map[string]any{"tab_id": old})
	require.Equal(t, address, selected["url"], "the agent really switched to the old tab")
	assert.NotContains(t, selected, "person_acted", "do not report activity already there when the agent first looks")
	page := read()
	assert.Equal(t, "1", page["text"], "the person's earlier work is still visible on the page")
	assert.NotContains(t, page, "person_acted")
}
