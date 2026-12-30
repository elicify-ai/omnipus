package browser

import (
	"context"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedOpenTabLoadsOnlyTheNewTarget(t *testing.T) {
	w := newSharedTypingPage(t)
	m, sid := w.mgr, w.mgr.OperatorSessionID()
	original, originalID, err := m.activeTargetSnapshot(sid)
	require.NoError(t, err)
	originalURL := sharedTargetAddress(t, original)
	address := a16PageServer(t).serveAt(t, "/agent-destination", "<!doctype html><title>Agent's destination</title>")

	// The observer runs while open still owns tab admission. Queue the actual
	// panel switch before releasing the observation of the newly opened tab.
	// This makes the person the next waiter, not a guessed scheduling race.
	var once atomic.Bool
	queued := make(chan error, 1)
	selected := make(chan error, 1)
	newTarget := make(chan context.Context, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	m.SetTabsChangedFunc(func(set string, tabs []Tab, active int) {
		if set != sid || len(tabs) != 2 || active != 1 || !once.CompareAndSwap(false, true) {
			return
		}
		tab, id, lookup := m.activeTargetSnapshot(sid)
		if lookup != nil {
			queued <- fmt.Errorf("second target was not established: id=%s: %w", id, lookup)
			return
		}
		if id == originalID {
			queued <- fmt.Errorf("second target still points to the original tab: id=%s", id)
			return
		}
		newTarget <- tab
		// Chrome can also queue a tab metadata notification. Count only an
		// additional waiter after we start the panel switch.
		m.mu.Lock()
		usersBefore := m.tabCommands[sid].users
		m.mu.Unlock()
		go func() {
			_, err := m.SwitchTabContext(ctx, sid, testTabIDAt(m, sid, 0))
			selected <- err
		}()
		for ctx.Err() == nil {
			m.mu.Lock()
			gate := m.tabCommands[sid]
			waiting := gate != nil && gate.users > usersBefore
			m.mu.Unlock()
			if waiting {
				// Let the switch enqueue its send before the open returns.
				runtime.Gosched()
				queued <- nil
				return
			}
			runtime.Gosched()
		}
		queued <- fmt.Errorf("the person never reached the open tab's command boundary: %w", ctx.Err())
	})
	t.Cleanup(func() { m.SetTabsChangedFunc(nil) })

	result := w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": address})
	select {
	case err := <-queued:
		require.NoError(t, err)
	default:
		t.Fatal("opening the second target did not notify the panel")
	}
	select {
	case err := <-selected:
		require.NoError(t, err, "the person must still be able to switch to the original tab")
	case <-ctx.Done():
		t.Fatal("the person's switch did not finish")
	}
	assert.False(t, result.IsError, "%s", result.ForLLM)
	assert.Equal(t, originalURL, sharedTargetAddress(t, original), "opening a new tab must not navigate the person's existing tab")
	assert.Equal(t, address, sharedTargetAddress(t, <-newTarget), "the address must load in the newly opened tab")
}

func sharedTargetAddress(t *testing.T, tab context.Context) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, 3*time.Second)
	defer cancel()
	var address string
	require.NoError(t, runTab(ctx, evaluateScript("location.href", &address)))
	return address
}
