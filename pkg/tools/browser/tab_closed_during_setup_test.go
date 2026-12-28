package browser

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// onlyTab returns the one open tab and its tab set.
func onlyTab(t *testing.T, mgr *BrowserManager) (sid string, tab context.Context) {
	t.Helper()
	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	for s, se := range mgr.sessions {
		for _, te := range se.tabs {
			require.Nil(t, tab, "the test needs exactly one tab")
			sid, tab = s, te.ctx
		}
	}
	require.NotNil(t, tab, "the test needs exactly one tab")
	return sid, tab
}

// When the tab is closed while a call sets it up, nothing is in place. The agent
// must hear that, and nothing of it stays behind (S-025.9).
func TestTabClosedDuringSetup_AgentIsToldAndNothingStays(t *testing.T) {
	const (
		closed    = "browser_navigate: the tab was closed meanwhile, so nothing was done. Open a new one with browser_open_tab."
		ownClosed = "browser_navigate: your own tab is gone (it was closed, or the browser started again), " +
			"so nothing was done. Open a new one with browser_open_tab"
	)
	phone := map[string]any{"preset": "phone"}
	hasView := func(tab context.Context) bool { return heldViewOf(tab) != nil }
	hasRules := func(tab context.Context) bool {
		a := tabAnswersOf(tab)
		if a == nil {
			return false
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.rules) > 0
	}
	followed := func(tab context.Context) bool { return tabAnswersOf(tab) != nil }
	not := func(is func(context.Context) bool) func(context.Context) bool {
		return func(tab context.Context) bool { return !is(tab) }
	}

	for name, row := range map[string]struct {
		before      map[string]any // a call that sets the tab up first
		args        map[string]any
		ownTab      bool
		withAddress bool
		begun       func(tab context.Context) bool // the call has come to the tab
		says        string
	}{
		"view":                    {args: map[string]any{"view": phone}, begun: hasView, says: closed},
		"view with an address":    {args: map[string]any{"view": phone}, withAddress: true, begun: hasView, says: closed},
		"answers":                 {args: map[string]any{"answers": []any{basketRule()}}, begun: followed, says: closed},
		"answers with an address": {args: map[string]any{"answers": []any{basketRule()}}, withAddress: true, begun: followed, says: closed},
		"view in the agent's own tab": {
			args: map[string]any{"view": phone}, ownTab: true, begun: hasView, says: ownClosed,
		},
		"answers removed": {
			before: map[string]any{"answers": []any{basketRule()}},
			args:   map[string]any{"answers": []any{}}, begun: not(hasRules), says: closed,
		},
		"view removed": {
			before: map[string]any{"view": phone},
			args:   map[string]any{"view": map[string]any{"off": true}}, begun: not(hasView), says: closed,
		},
	} {
		t.Run(name, func(t *testing.T) {
			registry, mgr := parityRegistry(t)
			pages := a16PageServer(t)
			if row.ownTab {
				own, err := TabOwnerTurn(parityTurnID)
				require.NoError(t, err)
				_, err = mgr.OpenTurnTab(context.Background(), sessionKey(testKey, own))
				require.NoError(t, err)
				mgr.useOwnTabs(own, true)
			}
			parityNavigate(t, registry, pages.url+"/link")
			sid, tab := onlyTab(t, mgr)
			require.Equal(t, row.ownTab, isTurnTabSet(sid), "the call works in the intended tab")
			if row.before != nil {
				res := parityExec(t, registry, "browser_navigate", row.before)
				require.False(t, res.IsError, "the tab is set up; got: %s", res.ForLLM)
			}
			require.False(t, row.begun(tab), "the call under test has not begun")
			if row.withAddress {
				row.args["url"] = pages.url + "/gone"
			}

			// The call stops at the list of what the end of the turn has to undo.
			mgr.turnEnds.mu.Lock()
			ended := make(chan *tools.ToolResult, 1)
			go func() { ended <- parityExec(t, registry, "browser_navigate", row.args) }()
			reached := false
			for limit := time.Now().Add(20 * time.Second); !reached && time.Now().Before(limit); time.Sleep(10 * time.Millisecond) {
				reached = row.begun(tab)
			}
			_, _, err := mgr.CloseTab(sid, 0)
			gone := tab.Err() != nil
			mgr.turnEnds.mu.Unlock()
			require.True(t, reached, "the call came to the tab")
			require.NoError(t, err)
			require.True(t, gone, "the tab was closed during the call")

			var res *tools.ToolResult
			select {
			case res = <-ended:
			case <-time.After(20 * time.Second):
				t.Fatal("the call never ended")
			}
			require.True(t, res.IsError, "nothing is in place; got: %s", res.ForLLM)
			require.Contains(t, res.ForLLM, row.says)
			require.Equal(t, 0, pages.visitCount("/gone"), "no page was opened")

			require.Eventually(t, func() bool { return !hasView(tab) && !followed(tab) }, 2*time.Second, 10*time.Millisecond,
				"nothing is remembered for a tab that is gone")
			// Nothing of the view and the answers stays for the end of the
			// turn. The turn's list may still hold other entries — every
			// browser call of a turn notes its running downloads there — so
			// this row looks for the view and the answers only.
			mgr.turnEnds.mu.Lock()
			left := append([]*turnEndStep(nil), mgr.turnEnds.byTurn[parityTurnID]...)
			mgr.turnEnds.mu.Unlock()
			for _, s := range left {
				require.NotEqual(t, "phone view", s.what,
					"the view of the closed tab is not remembered for the end of the turn")
				require.NotEqual(t, "imitated answers", s.what,
					"the answers of the closed tab are not remembered for the end of the turn")
			}
		})
	}
}

// The end of a turn also removes the rules of a tab that was closed before.
func TestAnswerRules_RemovedFromClosedTab(t *testing.T) {
	tab, closeTab := context.WithCancel(context.Background())
	closeTab()
	a := &tabAnswers{tab: tab}
	require.NoError(t, a.remove(context.Background()))
}
