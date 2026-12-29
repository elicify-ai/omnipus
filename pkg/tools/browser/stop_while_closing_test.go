package browser

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The agent closes its only tab, and the turn is stopped while the tab that takes its
// place opens. The call ends at once, no tab appears later, and the old one stays.
func TestStop_WhileTheOnlyTabIsReplaced(t *testing.T) {
	for name, openedAllTheSame := range map[string]bool{"while it opens": false, "just as it is there": true} {
		t.Run(name, func(t *testing.T) {
			m := newTestManagerWithFakeTabs(t)
			m.memoryPressureFn = func(int) (bool, bool) { return false, true }
			t.Cleanup(m.Shutdown)
			old, err := m.Session(testSessionID)
			require.NoError(t, err)
			before, _, err := m.ListTabs(testSessionID)
			require.NoError(t, err)

			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			opens, release := make(chan struct{}), make(chan struct{})
			var late *tabEntry
			base := m.createTabFn
			m.createTabFn = func(parent context.Context, id target.ID) (*tabEntry, error) {
				if openedAllTheSame {
					tab, openErr := base(parent, id)
					late = tab
					stop()
					close(opens)
					return tab, openErr
				}
				close(opens)
				select {
				case <-parent.Done():
					return nil, parent.Err()
				case <-release:
					return base(parent, id)
				}
			}
			done := make(chan *tools.ToolResult, 1)
			tool := &CloseTabTool{res: newFixedResolver(m)}
			go func() { done <- tool.Execute(ctx, map[string]any{"tab_id": before[0].ID}) }()
			<-opens
			stop()
			var res *tools.ToolResult
			prompt := true
			select {
			case res = <-done:
			case <-time.After(time.Second):
				prompt = false
				close(release)
				res = <-done
			}

			after, active, err := m.ListTabs(testSessionID)
			require.NoError(t, err)
			require.Equal(t, before, after, "no other tab is there")
			require.Zero(t, active)
			require.NoError(t, old.Err(), "the old tab stays")
			require.True(t, prompt, "the call ends within a second of the Stop")
			require.True(t, res.IsError, "got: %s", res.ForLLM)
			if openedAllTheSame {
				require.Error(t, late.ctx.Err(), "the tab that came too late is closed")
			}
		})
	}
}

// When no tab can be opened in its place, the only tab isn't closed, and neither the
// agent nor browser_open_tab hears that it was.
func TestCloseTab_TheOnlyOne_StaysWhenNoneCanReplaceIt(t *testing.T) {
	m := newTestManagerWithFakeTabs(t)
	t.Cleanup(m.Shutdown)
	old, err := m.Session(testSessionID)
	require.NoError(t, err)
	m.createTabFn = func(context.Context, target.ID) (*tabEntry, error) { return nil, errors.New("no room") }

	res := (&CloseTabTool{res: newFixedResolver(m)}).Execute(context.Background(), map[string]any{"tab_id": testTabIDAt(m, testSessionID, 0)})
	require.True(t, res.IsError)
	require.Contains(t, res.ForLLM,
		"browser_close_tab: the last tab was not closed, because no new one could be opened in its place: ")
	require.Contains(t, res.ForLLM, "no room", "the reason is named")
	require.False(t, m.closeOpenedTab(old, testSessionID, tabsBefore{}))
	require.NoError(t, old.Err())
}

// Closing a page frees memory, so it works when memory is short.
func TestCloseTab_TheOnlyOne_WhenMemoryIsShort(t *testing.T) {
	m := newTestManagerWithFakeTabs(t)
	t.Cleanup(m.Shutdown)
	old, err := m.Session(testSessionID)
	require.NoError(t, err)
	m.memoryPressureFn = func(int) (bool, bool) { return true, true }

	tabs, active, err := m.CloseTab(testSessionID, 0)
	require.NoError(t, err)
	require.Len(t, tabs, 1)
	require.Zero(t, active)
	require.Error(t, old.Err())
}
