package browser

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// A window of 800x600 that takes any size it gets, and a panel that has asked for
// 1426x718 meanwhile.
func newTabSizeFixture(t *testing.T) *viewportFrameFixture {
	t.Helper()
	f := newViewportFrameFixture(t)
	f.measuredW, f.measuredH, f.measuredScale = 800, 600, 1
	f.atWrite = func() { f.measuredW, f.measuredH = 1426, 718 }
	f.lv.lastRequestedW, f.lv.lastRequestedH, f.lv.lastRequestedScale = 1426, 718, 1
	return f
}

// waitingForTab counts who holds or waits for the right to work on the tab.
func (f *viewportFrameFixture) waitingForTab() int {
	f.mgr.mu.Lock()
	defer f.mgr.mu.Unlock()
	if gate := f.mgr.tabCommands[testSessionID]; gate != nil {
		return gate.users
	}
	return 0
}

// The size of a new tab is due, and the refresh after the tab command stands before it in
// the queue. A second tab change while the first still waits forces exactly that order.
func TestRefreshAfterATabCommandNeverMeasuresBeforeTheNewSize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newTabSizeFixture(t)
		tabCommand, err := f.mgr.acquireLiveTabCommand(context.Background(), testSessionID)
		require.NoError(t, err)
		left, stop := context.WithCancel(f.lv.tabCtx)
		defer stop()
		require.True(t, f.lv.reapplyViewportToNewTarget(left))
		synctest.Wait()
		require.Equal(t, 2, f.waitingForTab(), "the size of the tab that was left must wait first")

		refreshed := make(chan error, 1)
		go func() { refreshed <- f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs) }()
		synctest.Wait()
		require.True(t, f.lv.reapplyViewportToNewTarget(f.lv.tabCtx))
		tabCommand()

		require.NoError(t, <-refreshed, "the new tab was measured before it had the size of the panel")
		synctest.Wait()
		require.Len(t, f.commands, 1, "one picture of the new tab")
		require.Equal(t, [2]int{1426, 718}, [2]int{f.commands[0].Width, f.commands[0].Height})
	})
}

func TestRefreshDoesNotStartWhileTheNewTabGetsItsSize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newTabSizeFixture(t)
		sizing, held := make(chan struct{}, 8), make(chan struct{})
		goOn := sync.OnceFunc(func() { close(held) })
		defer goOn()
		f.atWrite = func() {
			sizing <- struct{}{}
			<-held
			f.measuredW, f.measuredH = 1426, 718
		}
		require.True(t, f.lv.reapplyViewportToNewTarget(f.lv.tabCtx))
		<-sizing

		refreshed := make(chan error, 1)
		go func() { refreshed <- f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs) }()
		given, giveUp := context.WithTimeout(context.Background(), time.Second)
		defer giveUp()
		gaveUp := make(chan error, 1)
		go func() { gaveUp <- f.reg.RefreshCaptureFrameContext(given, testSessionID, f.cs) }()
		synctest.Wait()
		require.Equal(t, 1, f.waitingForTab(), "a refresh is already in the queue for the tab")
		require.ErrorIs(t, <-gaveUp, context.DeadlineExceeded, "the wait must end with its caller")
		require.Empty(t, refreshed)

		goOn()
		require.NoError(t, <-refreshed)
		synctest.Wait()
		require.Len(t, f.commands, 1, "one picture of the new tab")
		require.Equal(t, [2]int{1426, 718}, [2]int{f.commands[0].Width, f.commands[0].Height})
	})
}

func TestKeptSizeIsForTheNextTabOnly(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		before        func(*LiveView)
		want          [2]int
	}{
		{"a new wish", 1000, 700, func(*LiveView) {}, [2]int{1000, 700}},
		{"outside the limits", 0, 700, func(*LiveView) {}, [2]int{1426, 718}},
		// Someone else changed the size since. Repeating an old wish doesn't take it back.
		{"a repeated wish", 1000, 700, func(lv *LiveView) {
			lv.sizes, lv.sizeFrom = map[string]viewerSize{"viewer": {1000, 700, 1}}, "other"
		}, [2]int{1426, 718}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTabSizeFixture(t)
			tc.before(f.lv)
			f.reg.KeepViewerSize(testSessionID, "viewer", tc.width, tc.height, 1)
			require.Zero(t, f.bounds, "keeping a size must not touch the window")
			require.Equal(t, tc.want, [2]int{f.lv.lastRequestedW, f.lv.lastRequestedH})
		})
	}
}
