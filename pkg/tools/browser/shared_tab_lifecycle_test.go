package browser

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedTabStartup_HandoverDoesNotHoldAnotherChatsOpening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newSharedTabStartup(t, nil)
		f.mgr.cfg.TakeControlEnabled = true
		view := f.attach(f.ctx, testTranscriptSessionID)
		f.mustBeStarting(t)

		other := newFixedResolver(f.mgr)
		other.owner = mustTabOwner("other-chat")
		handover := f.call(f.ctx, &HandoverTool{res: other}, map[string]any{"reason": "Please take over in this chat."})
		sharedTabMustReturn(t, handover, "the other chat's handover")
		require.Zero(t, f.mgr.TotalOpenTabs(), "handover must not open a tab while Chrome is held")

		f.finishLaunch()
		panel := <-view
		require.NoError(t, panel.err)
		require.Equal(t, f.mgr.OperatorSessionID(), panel.set)

		opened, _, err := f.mgr.ListTabs(panel.set)
		require.NoError(t, err)
		require.Len(t, opened, 1)
		require.True(t, opened[0].Active)
		activeID := opened[0].ID
		require.NotEmpty(t, activeID)
		switchTab := &SwitchTabTool{res: newFixedResolver(f.mgr)}
		got := <-f.call(f.ctx, switchTab, map[string]any{"tab_id": activeID})
		require.NotNil(t, got.result)
		require.NotContains(t, got.result.ForLLM, "a person is driving", "the viewer's chat did not hand over its tab")
		body := decodeToolJSON(t, got.result)
		require.Equal(t, true, body["success"])
		require.Equal(t, "workspace_operator", body["tab_set"])
		require.Equal(t, activeID, body["tab_id"], "the switch reports the tab that opened and was active")
		require.Equal(t, 1, f.mgr.TotalOpenTabs())
	})
}

func TestSharedTabStartup_OrdinaryLookupsIgnoreOpeningSets(t *testing.T) {
	t.Run("panel_lookup", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newSharedTabStartup(t, nil)
			tool := f.open(f.ctx)
			f.mustBeStarting(t)
			assert.Equal(t, f.mgr.OperatorSessionID(), f.mgr.PanelTabSetID(testTranscriptSessionID),
				"an ordinary lookup must not advertise the chat's unfinished tab as visible")
			f.finishLaunch()
			sharedTabRequireToolSet(t, <-tool, "this_chat_session")
			require.Equal(t, testSessionID, f.mgr.PanelTabSetID(testTranscriptSessionID), "the open chat tab is visible")
		})
	})
	t.Run("tool_focus_lookup", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newSharedTabStartup(t, nil)
			view := f.attach(f.ctx, testTranscriptSessionID)
			f.mustBeStarting(t)
			assert.Equal(t, testOwner, f.mgr.focusedTabSet(testOwner),
				"an ordinary lookup must not direct a tool to the workspace's unfinished tab")
			f.finishLaunch()
			panel := <-view
			require.NoError(t, panel.err)
			require.Equal(t, TabOwnerWorkspace(), f.mgr.focusedTabSet(testOwner), "the open workspace tab is available")
		})
	})
}

func TestSharedTabStartup_OpeningFollowersReturnWhenChromeGoesAway(t *testing.T) {
	for _, event := range []struct {
		name string
		end  func(*testing.T, *BrowserPool, *BrowserCoordinator)
	}{
		{name: "connection_loss", end: loseSharedTabConnection},
		{name: "pool_retirement", end: func(_ *testing.T, pool *BrowserPool, _ *BrowserCoordinator) { pool.Close(testKey) }},
	} {
		t.Run(event.name, func(t *testing.T) {
			t.Run("agent_waits", func(t *testing.T) {
				sharedTabCheckLostOpening(t, event.end, true)
			})
			t.Run("view_waits", func(t *testing.T) {
				sharedTabCheckLostOpening(t, event.end, false)
			})
		})
	}
}

func loseSharedTabConnection(t *testing.T, _ *BrowserPool, coord *BrowserCoordinator) {
	t.Helper()
	// The fake launcher has no CDP Browser object. Install one for the
	// real watcher's identity check without issuing any CDP commands.
	coord.mu.Lock()
	cancelOriginal := coord.rootCancel
	coord.mu.Unlock()
	require.NotNil(t, cancelOriginal, "the warm Chrome must have a launcher lifetime")
	defer cancelOriginal()
	crashed := &chromedp.Browser{LostConnection: make(chan struct{})}
	installStartupWatchRoot(t, coord, crashed)
	close(crashed.LostConnection)
	coord.watchForCrash(crashed, nil)
}

func sharedTabCheckLostOpening(t *testing.T, end func(*testing.T, *BrowserPool, *BrowserCoordinator), agentWaits bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		pool := newPoolFixture(t).pool
		chromeMajorCache.Store(pool.cfg.ExecPath, "152")
		t.Cleanup(func() { chromeMajorCache.Delete(pool.cfg.ExecPath) })
		f := newSharedTabStartup(t, nil)
		f.mgr.AttachPool(pool, testKey)
		warm := sessionKey(testKey, mustTabOwner("warm-up-chat"))
		_, err := f.mgr.SessionContext(f.ctx, warm)
		require.NoError(t, err)
		require.True(t, f.mgr.Started())
		require.Equal(t, 1, f.mgr.TotalOpenTabs(), "only the unrelated warm-up tab is open")

		coord := f.mgr.Coordinator()
		require.NotNil(t, coord)
		entered, release := holdSharedTabTarget(f)
		defer release()
		var view <-chan sharedTabPanelResult
		var tool <-chan sharedTabToolResult
		if agentWaits {
			view = f.attach(f.ctx, testTranscriptSessionID)
		} else {
			tool = f.open(f.ctx)
		}
		synctest.Wait()
		select {
		case <-entered:
		default:
			t.Fatal("the opener did not reach the first new target on the warm browser")
		}
		if agentWaits {
			tool = f.open(f.ctx)
			sharedTabMustWait(t, tool, "the agent following the view's opening")
		} else {
			view = f.attach(f.ctx, testTranscriptSessionID)
			sharedTabMustWait(t, view, "the view following the agent's opening")
		}

		lostAt := time.Now()
		end(t, pool, coord)
		require.False(t, f.mgr.Started(), "the loss event must have invalidated this manager")
		require.Zero(t, f.mgr.TotalOpenTabs(), "the unrelated tab must have gone with the old browser")
		if agentWaits {
			got := sharedTabMustReturn(t, tool, "the agent after Chrome was lost, before the held target is released")
			require.NotNil(t, got.result)
			require.True(t, got.result.IsError, "%s", got.result.ForLLM)
			require.Contains(t, got.result.ForLLM, ErrBrowserRestarting.Error())
			require.Equal(t, lostAt, got.returned, "the follower must not wait for a timer")
			sharedTabMustWait(t, view, "the original view with its target still held")
			release()
			require.Error(t, (<-view).err, "the old view must not attach to a stale tab")
		} else {
			got := sharedTabMustReturn(t, view, "the view after Chrome was lost, before the held target is released")
			require.ErrorIs(t, got.err, ErrBrowserRestarting)
			require.Equal(t, lostAt, got.returned, "the follower must not wait for a timer")
			sharedTabMustWait(t, tool, "the original agent with its target still held")
			release()
			gotTool := <-tool
			require.NotNil(t, gotTool.result)
			require.True(t, gotTool.result.IsError, "the old tool must not open a stale tab: %s", gotTool.result.ForLLM)
		}
		require.Zero(t, f.mgr.TotalOpenTabs(), "neither old request may publish a tab")
		if agentWaits {
			panel := <-f.attach(f.ctx, testTranscriptSessionID)
			require.NoError(t, panel.err)
			require.Equal(t, f.mgr.OperatorSessionID(), panel.set)
			body := sharedTabRequireToolSet(t, <-f.open(f.ctx), "workspace_operator")
			f.assertViewedTab(t, panel.set, 2, 1, body["url"])
			require.Equal(t, 2, f.mgr.TotalOpenTabs())
		} else {
			body := sharedTabRequireToolSet(t, <-f.open(f.ctx), "this_chat_session")
			panel := <-f.attach(f.ctx, testTranscriptSessionID)
			require.NoError(t, panel.err)
			require.Equal(t, testSessionID, panel.set)
			f.assertViewedTab(t, panel.set, 1, 0, body["url"])
			require.Equal(t, 1, f.mgr.TotalOpenTabs())
		}
	})
}

func holdSharedTabTarget(f *sharedTabStartup) (<-chan struct{}, func()) {
	entered, resume := make(chan struct{}), make(chan struct{})
	newTab := f.mgr.createTabFn
	var once sync.Once
	f.mgr.createTabFn = func(ctx context.Context, id target.ID) (*tabEntry, error) {
		once.Do(func() {
			close(entered)
			// Keep the CDP edge held even when invalidation cancels its context.
			<-resume
		})
		return newTab(ctx, id)
	}
	return entered, sync.OnceFunc(func() { close(resume) })
}
