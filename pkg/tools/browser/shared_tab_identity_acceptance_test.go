package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedTabCommandKeepsOriginalTargetDuringPersonPause(t *testing.T) {
	for _, action := range []string{"close", "switch"} {
		for _, person := range []string{"removes original", "moves original"} {
			t.Run(action+"/"+person, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					m := newTestManagerWithFakeTabs(t)
					sid := m.OperatorSessionID()
					// The agent chooses B by its ID just before the person's
					// action. A and C distinguish an unrelated tab from B.
					seedSharedIdentityTabs(t, m, sid, "A", "B", "C")
					m.personActed(sid, nil, "key_down")
					var tool tools.Tool = &CloseTabTool{res: newOperatorResolver(m)}
					if action == "switch" {
						tool = &SwitchTabTool{res: newOperatorResolver(m)}
					}
					done := make(chan *tools.ToolResult, 1)
					ctx := testsBaseAgentCtx("tab-identity")
					wantedID := testTabIDAt(m, sid, 1)
					go func() { done <- tool.Execute(ctx, map[string]any{"tab_id": wantedID}) }()
					synctest.Wait()
					select {
					case early := <-done:
						t.Fatalf("agent did not wait while the person's last key was recent: %s", early.ForLLM)
					default:
					}

					if person == "removes original" {
						_, _, err := m.CloseTabContext(context.Background(), sid, testTabIDAt(m, sid, 1))
						require.NoError(t, err, "the person's close must not wait for the agent")
						require.Equal(t, []string{"A", "C"}, sharedTabTitles(t, m, sid))
					} else {
						_, _, err := m.CloseTabContext(context.Background(), sid, testTabIDAt(m, sid, 0))
						require.NoError(t, err, "the person's close must not wait for the agent")
						require.Equal(t, []string{"B", "C"}, sharedTabTitles(t, m, sid))
					}
					// Both scenarios leave C in the agent's original numeric slot.
					// Let that agent call resume, then observe the surviving tab IDs.
					time.Sleep(time.Second)
					result := <-done
					_, active, err := m.activeTargetSnapshot(sid)
					require.NoError(t, err)
					if person == "removes original" {
						assert.Equal(t, []string{"A", "C"}, sharedTabTitles(t, m, sid), "the unrelated tab C must not be closed")
						assert.Equal(t, target.ID("A"), active, "the unrelated tab C must not become active")
						assert.True(t, result.IsError, "the agent must hear that its original target disappeared: %s", result.ForLLM)
						assert.Regexp(t, `(?i)(closed|gone|no longer|not open|disappeared)`, result.ForLLM, "the refusal must say that the original tab is gone")
						return
					}
					assert.False(t, result.IsError, "the original target B is still available: %s", result.ForLLM)
					if action == "close" {
						assert.Equal(t, []string{"C"}, sharedTabTitles(t, m, sid), "close must remove B, not C")
					} else {
						assert.Equal(t, []string{"B", "C"}, sharedTabTitles(t, m, sid), "switch must not close either tab")
						assert.Equal(t, target.ID("B"), active, "switch must select B, not C")
					}
				})
			})
		}
	}
}

func seedSharedIdentityTabs(t *testing.T, m *BrowserManager, sid string, names ...string) {
	t.Helper()
	se := &sessionEntry{browserCtx: context.Background()}
	for _, name := range names {
		// The target command boundary is fake; cancellation and identity
		// are still independent per tab, as they are with a real browser.
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		se.tabs = append(se.tabs, &tabEntry{ctx: ctx, cancel: cancel, targetID: target.ID(name), title: name})
	}
	m.sessions[sid] = se
}

func sharedTabTitles(t *testing.T, m *BrowserManager, sid string) []string {
	t.Helper()
	tabs, _, err := m.ListTabs(sid)
	require.NoError(t, err)
	names := make([]string, len(tabs))
	for i, tab := range tabs {
		names[i] = tab.Title
	}
	return names
}
