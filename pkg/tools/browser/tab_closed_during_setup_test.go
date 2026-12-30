package browser

import (
	"context"
	"runtime"
	"strings"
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
		closed = "browser_navigate: the tab was closed meanwhile, so nothing was done. Open a new one with browser_open_tab."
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
		withAddress bool
		begun       func(tab context.Context) bool // the call has come to the tab
		says        string
	}{
		"view":                    {args: map[string]any{"view": phone}, begun: hasView, says: closed},
		"view with an address":    {args: map[string]any{"view": phone}, withAddress: true, begun: hasView, says: closed},
		"answers":                 {args: map[string]any{"answers": []any{basketRule()}}, begun: followed, says: closed},
		"answers with an address": {args: map[string]any{"answers": []any{basketRule()}}, withAddress: true, begun: followed, says: closed},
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
			parityNavigate(t, registry, pages.url+"/link")
			sid, tab := onlyTab(t, mgr)
			require.Equal(t, testSessionID, sid, "the call works in the intended tab")
			if row.before != nil {
				res := parityExec(t, registry, "browser_navigate", row.before)
				require.False(t, res.IsError, "the tab is set up; got: %s", res.ForLLM)
			}
			require.False(t, row.begun(tab), "the call under test has not begun")
			if row.withAddress {
				row.args["url"] = pages.url + "/gone"
			}

			// Most setup calls stop at the list of end-of-turn work. Removing
			// existing answers instead stops when changing the current rules.
			gate, begun := &mgr.turnEnds.mu, row.begun
			var removed *tabAnswers
			if name == "answers removed" {
				removed = tabAnswersOf(tab)
				require.NotNil(t, removed)
				gate = &removed.mu
				stacks := make([]byte, 1<<20)
				begun = func(context.Context) bool { return answerRemovalIsWaiting(stacks) }
			}
			gate.Lock()
			ended := make(chan *tools.ToolResult, 1)
			go func() { ended <- parityExec(t, registry, "browser_navigate", row.args) }()
			reached := false
			for limit := time.Now().Add(20 * time.Second); !reached && time.Now().Before(limit); time.Sleep(10 * time.Millisecond) {
				reached = begun(tab)
			}
			_, _, err := mgr.CloseTab(sid, 0)
			gone := tab.Err() != nil
			gate.Unlock()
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
			if removed != nil {
				require.Equal(t, closed, res.ForLLM, "M-101 stays the same when removal races a close")
				requireZeroRemovedAnswerRules(t, removed)
			}

			require.Eventually(t, func() bool { return !hasView(tab) && !followed(tab) }, 2*time.Second, 10*time.Millisecond,
				"nothing is remembered for a tab that is gone")
			// Ignore unrelated entries, such as the turn's running downloads.
			mgr.turnEnds.mu.Lock()
			left := append([]*turnEndStep(nil), mgr.turnEnds.byTurn[parityTurnID]...)
			mgr.turnEnds.mu.Unlock()
			answerSteps := 0
			for _, s := range left {
				require.NotEqual(t, "phone view", s.what,
					"the view of the closed tab is not remembered for the end of the turn")
				if removed != nil && s.what == "imitated answers" {
					answerSteps++
					continue
				}
				require.NotEqual(t, "imitated answers", s.what,
					"the answers of the closed tab are not remembered for the end of the turn")
			}
			if removed != nil {
				require.LessOrEqual(t, answerSteps, 1, "removal must not add another cleanup step")
				mgr.EndTurn(parityTurnID)
				mgr.turnEnds.mu.Lock()
				remaining := len(mgr.turnEnds.byTurn[parityTurnID])
				mgr.turnEnds.mu.Unlock()
				require.Zero(t, remaining, "no answer cleanup step may survive the turn")
				requireZeroRemovedAnswerRules(t, removed)
			}
		})
	}
}

// Detect the real removal parked at its lock without trying to read the held rules.
func answerRemovalIsWaiting(buf []byte) bool {
	n := runtime.Stack(buf, true)
	for _, g := range strings.Split(string(buf[:n]), "\n\n") {
		header, _, _ := strings.Cut(g, "\n")
		if strings.Contains(header, "[sync.Mutex.Lock") && strings.Contains(g, "browser.(*tabAnswers).use(") &&
			strings.Contains(g, "created by github.com/elicify-ai/omnipus/pkg/tools/browser.TestTabClosedDuringSetup_AgentIsToldAndNothingStays") {
			return true
		}
	}
	return false
}

func requireZeroRemovedAnswerRules(t *testing.T, answers *tabAnswers) {
	t.Helper()
	answers.mu.Lock()
	n := len(answers.rules)
	answers.mu.Unlock()
	require.Zero(t, n, "the closed tab keeps no rules")
}

// The end of a turn also removes the rules of a tab that was closed before.
func TestAnswerRules_RemovedFromClosedTab(t *testing.T) {
	registry, mgr := parityRegistry(t)
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.url+"/link")
	sid, tab := onlyTab(t, mgr)
	a := parityExec(t, registry, "browser_navigate", map[string]any{"answers": []any{basketRule()}})
	require.False(t, a.IsError, "install rules: %s", a.ForLLM)
	answers := tabAnswersOf(tab)
	require.NotNil(t, answers)
	ruleCount := func() int {
		answers.mu.Lock()
		defer answers.mu.Unlock()
		return len(answers.rules)
	}
	require.Equal(t, 1, ruleCount(), "the tab starts with a rule to remove")

	closedID := chromeTargetIDOf(t, tab)
	require.True(t, realChromePageTargetIDs(t, tab)[closedID], "the tab starts open in Chrome")
	_, _, err := mgr.CloseTab(sid, 0)
	require.NoError(t, err)
	require.ErrorIs(t, tab.Err(), context.Canceled)
	survivor, err := mgr.Session(sid)
	require.NoError(t, err)
	require.True(t, waitUntilChromeTargetGone(t, survivor, closedID, 2*time.Second), "Chrome must close the original tab before rule removal")

	require.NoError(t, answers.remove(context.Background()))
	require.Zero(t, ruleCount(), "the closed tab keeps no rules")
}
