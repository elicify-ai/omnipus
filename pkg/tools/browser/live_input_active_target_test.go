package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"
)

func TestLiveInputRefusesUnavailableActiveTarget(t *testing.T) {
	for _, scenario := range []string{"no panel entry", "active tab ended"} {
		t.Run(scenario, func(t *testing.T) {
			var browserCalls int
			lv := newNavigateTestLiveView(t, func(context.Context, time.Duration, ...tabAction) error {
				browserCalls++
				return nil
			})
			targetID := "view-tab"
			if scenario == "active tab ended" {
				m := newTestManagerWithFakeTabs(t)
				m.memoryPressureFn = func(int) (bool, bool) { return false, true }
				t.Cleanup(m.Shutdown)
				lv.mgr, lv.sessionID = m, testSessionID
				_, err := m.Session(testSessionID)
				require.NoError(t, err)
				own, id, err := m.activeTargetSnapshot(testSessionID)
				require.NoError(t, err)
				lv.tabCtx, targetID = own, string(id)
				other, err := m.OpenTab(testSessionID)
				require.NoError(t, err)
				require.True(t, other.Active)
				// Close the simulated Chrome target, not the manager's tab
				// entry. The lookup must reject it even before reconciliation.
				m.mu.Lock()
				active := m.sessions[testSessionID].active()
				m.mu.Unlock()
				require.True(t, active.ctx != own)
				active.cancel()
				require.ErrorIs(t, active.ctx.Err(), context.Canceled)
			}
			lv.mgr.cfg.TakeControlEnabled = true
			lv.viewers["viewer"] = struct{}{}
			reg := &LiveViewRegistry{mgr: lv.mgr, views: map[string]*LiveView{lv.sessionID: lv}}
			cs, _, _ := newPanelPicture(t, lv, lv.sessionID, targetID)
			require.True(t, cs.FrameState().Ready, "a missing picture must not account for the refusal")
			require.NoError(t, lv.tabCtx.Err(), "the view's own tab must remain alive")
			var stages []string
			err := reg.InputContext(context.Background(), lv.sessionID, "viewer", LiveInput{
				Kind: "text", Text: "must not reach either tab",
				Timing: &LiveInputTimingObserver{Observe: func(stage string) { stages = append(stages, stage) }},
			})
			require.Contains(t, stages, "live_entry")
			require.NotContains(t, stages, "cdp_start")
			require.Zero(t, browserCalls, "an unsafe tab must not get a Chrome call")
			require.EqualError(t, err, "browser live: the tab changed at that moment, so your last click or key may not have arrived; look at the page and do it again if it is still needed")
			require.False(t, IsBenignLiveInputError(err))
		})
	}
}

func TestLiveInputNavigationAndOwnedReleasesDoNotRequireActiveTarget(t *testing.T) {
	const address = "http://8.8.8.8/" // IP literal avoids DNS; only the test executor sees it.
	var commands []string
	executor := liveInputExecutor(func(_ context.Context, method string, params, result any) error {
		switch method {
		case "Page.getNavigationHistory":
			history := fixtureValue[*page.GetNavigationHistoryResult](result)
			history.CurrentIndex = 1
			history.Entries = []*page.NavigationEntry{{ID: 17}, {ID: 23}}
		case "Page.navigateToHistoryEntry":
			require.EqualValues(t, 17, fixtureValue[page.NavigateToHistoryEntryParams](params).EntryID)
		case "Page.navigate":
			require.Equal(t, address, fixtureValue[page.NavigateParams](params).URL)
		case "Input.dispatchMouseEvent":
			mouse := fixtureValue[input.DispatchMouseEventParams](params)
			method = string(mouse.Type) + ":" + string(mouse.Button)
		case "Input.dispatchKeyEvent":
			key := fixtureValue[input.DispatchKeyEventParams](params)
			method = string(key.Type) + ":" + key.Code
		}
		commands = append(commands, method)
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
	lv.mgr.cfg.TakeControlEnabled = true
	lv.viewers["viewer"] = struct{}{}
	reg := &LiveViewRegistry{mgr: lv.mgr, views: map[string]*LiveView{lv.sessionID: lv}}
	ctx := context.Background()
	for _, in := range []LiveInput{{Kind: "navigate_back"}, {Kind: "reload"}, {Kind: "navigate", URL: address}} {
		require.NoError(t, reg.InputContext(ctx, lv.sessionID, "viewer", in), in.Kind)
	}
	// Deliver the earlier presses through real Chrome command dispatch so
	// the releases below exercise actual ownership, not a seeded hold map.
	mouse := LiveInput{Kind: "mouse_down", Button: "left", HasXY: true, X: 40, Y: 40}
	key := LiveInput{Kind: "key_down", Key: "Shift", Code: "ShiftLeft", KeyCode: 16}
	for _, in := range []LiveInput{mouse, key} {
		require.NoError(t, lv.dispatchInputCommand(ctx, lv.tabCtx, "viewer", in))
	}
	mouse.Kind, key.Kind = "mouse_up", "key_up"
	for _, in := range []LiveInput{mouse, key} {
		require.NoError(t, reg.InputContext(ctx, lv.sessionID, "viewer", in), in.Kind)
	}
	require.Equal(t, []string{
		"Page.getNavigationHistory", "Page.navigateToHistoryEntry", "Page.reload", "Page.navigate",
		"mousePressed:left", "rawKeyDown:ShiftLeft", "mouseReleased:left", "keyUp:ShiftLeft",
	}, commands)
}
