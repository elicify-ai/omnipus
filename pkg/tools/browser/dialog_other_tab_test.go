package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// A click can open a new tab and a dialog. The new tab is the active one then,
// and the dialog blocks another tab. browser_handle_dialog answers the newest
// dialog of the other tabs, in its own tab, and leaves the rest open.
func TestDialog_OnAnotherTabThanTheActive_TheNewestIsAnswered(t *testing.T) {
	mgr := newDialogManager(t)
	oldest := fakeSession(t, mgr, testSessionID)
	now := time.Now()

	addTab := func(id target.ID) context.Context {
		ctx, cancel := chromedp.NewContext(context.Background())
		t.Cleanup(cancel)
		mgr.mu.Lock()
		defer mgr.mu.Unlock()
		se := mgr.sessions[testSessionID]
		se.tabs = append(se.tabs, &tabEntry{ctx: ctx, cancel: cancel, targetID: id})
		return ctx
	}
	newestTab := addTab("newest")
	addTab("middle")
	addTab("active")

	// The newest is neither the first nor the last tab of the list.
	mgr.mu.Lock()
	se := mgr.sessions[testSessionID]
	se.activeIdx = 3
	se.pendingDialogs = map[target.ID]*PendingDialog{
		oldest:   {Type: "alert", Message: "oldest", OpenedAt: now.Add(-3 * time.Second)},
		"newest": {Type: "alert", Message: "newest", OpenedAt: now.Add(-1 * time.Second)},
		"middle": {Type: "alert", Message: "middle", OpenedAt: now.Add(-2 * time.Second)},
	}
	mgr.mu.Unlock()

	var answeredIn []*chromedp.Context
	swapDialogSeam(t, func(ctx context.Context, _ bool, _ string, _ bool) error {
		answeredIn = append(answeredIn, chromedp.FromContext(ctx))
		return nil
	})

	res := newDialogToolForTest(t, newFixedResolver(mgr)).Execute(context.Background(), map[string]any{"accept": false})
	require.False(t, res.IsError, res.ForLLM)
	answered, _ := decodeJSON(t, res.ForLLM)["dialog"].(map[string]any)
	require.Equal(t, "newest", answered["message"], res.ForLLM)

	require.Len(t, answeredIn, 1)
	require.Same(t, chromedp.FromContext(newestTab), answeredIn[0], "answered in the tab that has the dialog")

	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	require.NotContains(t, se.pendingDialogs, target.ID("newest"))
	require.Contains(t, se.pendingDialogs, oldest)
	require.Contains(t, se.pendingDialogs, target.ID("middle"))
}
