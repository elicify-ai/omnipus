package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 3 §13 and FIX-ROUND-3 row 2: a committed last-tab replacement
// succeeds even if the foreground command runs out of time. Its result tells
// the agent to take a screenshot; a normal close has no such warning.
func TestSharedLastTabCloseReportsViewWhenForegroundTimesOut(t *testing.T) {
	const wantView = "The tab was switched, but the view may still show the previous one. Take a screenshot before you go on."
	for _, timeout := range []bool{false, true} {
		name := "foreground succeeds"
		if timeout {
			name = "foreground times out"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newTestManagerWithFakeTabs(t)
				t.Cleanup(m.Shutdown)
				old, err := m.Session(testSessionID)
				require.NoError(t, err)
				before, _, err := m.ListTabs(testSessionID)
				require.NoError(t, err)
				require.Len(t, before, 1)

				caller, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				foreground := 0
				m.tabFocusFn = func(ctx context.Context, actions ...tabAction) error {
					chrome := liveInputExecutor(func(ctx context.Context, method string, _, _ any) error {
						if method == page.BringToFront.Method {
							foreground++
							if timeout {
								<-ctx.Done()
								return ctx.Err()
							}
						}
						return nil
					})
					for _, action := range actions {
						if actionErr := action.Do(ctx, chrome); actionErr != nil {
							return actionErr
						}
					}
					return nil
				}
				reg := tools.NewToolRegistry()
				reg.Register(&CloseTabTool{res: newFixedResolver(m)})
				out := reg.Execute(caller, "browser_close_tab", map[string]any{"tab_id": before[0].ID})
				assert.Equal(t, 1, foreground, "Chrome was asked once to bring the replacement to the front")
				if timeout {
					require.ErrorIs(t, caller.Err(), context.DeadlineExceeded)
				} else {
					require.NoError(t, caller.Err())
				}
				after, active, err := m.ListTabs(testSessionID)
				require.NoError(t, err)
				require.Len(t, after, 1)
				require.Zero(t, active)
				require.NotEqual(t, before[0].ID, after[0].ID, "the only tab was replaced")
				require.ErrorIs(t, old.Err(), context.Canceled, "the old tab really closed")
				result := sharedSuccessfulResult(t, out)
				tabs, ok := result["tabs"].([]any)
				require.True(t, ok, "the close result has a tab list")
				require.Len(t, tabs, 1)
				replacement, ok := tabs[0].(map[string]any)
				require.True(t, ok, "the close result describes the replacement tab")
				assert.Equal(t, after[0].ID, replacement["id"], "the agent sees the replacement")
				if timeout {
					assert.Equal(t, wantView, result["view"], "the agent needs exact guidance after a committed close outlives Chrome's foreground response")
				} else {
					assert.NotContains(t, result, "view", "do not warn when the replacement was brought forward")
				}
			})
		})
	}
}
