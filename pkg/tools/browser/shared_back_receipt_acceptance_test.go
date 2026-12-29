package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Round 3 §13: an empty Back request is not an act. The browser's delivery
// receipt is what the gateway uses to write its first-act audit record.
func TestSharedBackWithoutHistoryDoesNotUseTheFirstActReceipt(t *testing.T) {
	for _, earlierPage := range []bool{false, true} {
		name := "no history"
		if earlierPage {
			name = "has history"
		}
		t.Run(name, func(t *testing.T) {
			var commands []string
			executor := liveInputExecutor(func(_ context.Context, method string, params, result any) error {
				commands = append(commands, method)
				switch method {
				case "Page.getNavigationHistory":
					history := fixtureValue[*page.GetNavigationHistoryResult](result)
					history.Entries = []*page.NavigationEntry{{ID: 17}}
					if earlierPage {
						history.Entries = append(history.Entries, &page.NavigationEntry{ID: 23})
						history.CurrentIndex = 1
					}
				case "Page.navigateToHistoryEntry":
					assert.Equal(t, int64(17), fixtureValue[page.NavigateToHistoryEntryParams](params).EntryID)
				}
				return nil
			})
			lv := newNavigateTestLiveView(t, func(ctx context.Context, _ time.Duration, actions ...tabAction) error {
				for _, action := range actions {
					if err := action.Do(ctx, executor); err != nil {
						return err
					}
				}
				return nil
			})
			installInputTestPicture(t, lv)
			lv.mgr.cfg.TakeControlEnabled = true
			reg := lv.mgr.Live()
			reg.views[lv.sessionID] = lv
			const viewer = "one-connection"
			lv.viewers[viewer] = struct{}{}
			var back, click bool
			require.NoError(t, reg.InputContext(context.Background(), lv.sessionID, viewer, LiveInput{Kind: "navigate_back", Reached: &back}))
			assert.Equal(t, earlierPage, back, "Back qualifies for the first-act audit record only when Chrome navigates")
			want := []string{"Page.getNavigationHistory"}
			if earlierPage {
				want = append(want, "Page.navigateToHistoryEntry")
			}
			assert.Equal(t, want, commands)
			require.NoError(t, reg.InputContext(context.Background(), lv.sessionID, viewer, LiveInput{Kind: "mouse_down", Button: "left", HasXY: true, X: 20, Y: 30, Reached: &click}))
			require.NoError(t, reg.InputContext(context.Background(), lv.sessionID, viewer, LiveInput{Kind: "mouse_up", Button: "left", HasXY: true, X: 20, Y: 30}))
			assert.True(t, click, "the next real click is eligible for this connection's first-act record")
			assert.Equal(t, append(want, input.CommandDispatchMouseEvent, input.CommandDispatchMouseEvent), commands)
		})
	}
}
