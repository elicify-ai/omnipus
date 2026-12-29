package browser

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedResizeFailureDoesNotEndTheViewersInput(t *testing.T) {
	failure := errors.New("fixture rejected window bounds")
	var keys []string
	lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if _, ok := action.(windowBoundsAction); ok {
				return failure
			}
			if key, ok := commandParams[input.DispatchKeyEventParams](action); ok {
				keys = append(keys, key.Key)
			}
		}
		return nil
	})
	frame := installInputTestPicture(t, lv)
	lv.mgr.cfg.TakeControlEnabled = true
	registry := lv.mgr.Live()
	registry.views[lv.sessionID] = lv
	const viewer = "resize-viewer"
	lv.viewers[viewer] = struct{}{}
	// A genuinely different size must reach the failed bounds command,
	// not the interchangeable-picture check for an unchanged viewport.
	applied, err := registry.SetViewerSizeContext(context.Background(), lv.sessionID, viewer, frame.Width+100, frame.Height+100, frame.Scale)
	assert.ErrorIs(t, err, failure, "the failed resize must surface the command error")
	assert.False(t, applied, "the viewport was not applied")
	assert.NoError(t, registry.InputContext(context.Background(), lv.sessionID, viewer, LiveInput{Kind: "key_down", Key: "b", Code: "KeyB", KeyCode: 66}))
	assert.Equal(t, []string{"b"}, keys, "the same viewer's next input must still reach Chrome without reattaching")
}

func TestSharedTargetLookupFailureIsNotATabClose(t *testing.T) {
	w := newSharedTypingPage(t)
	tab := w.personTabCtx(t)
	browser := chromedp.FromContext(tab)
	require.NotNil(t, browser.Browser)
	require.NotNil(t, browser.Target)
	require.False(t, closedInChrome(context.Background(), tab), "the test tab is open before the lookup failure")

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	assert.False(t, closedInChrome(canceled, tab), "an interrupted target lookup is not evidence of closure")
	var title string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#start').textContent", &title)))
	require.Equal(t, "Start", title, "that same tab is still answering after the failed lookup")

	_, err := cdp.Call(context.Background(), browser.Browser, target.CloseTarget, target.CloseTargetParams{TargetID: browser.Target.TargetID})
	require.NoError(t, err, "close only the test's own Chrome target")
	require.Eventually(t, func() bool { return closedInChrome(context.Background(), tab) }, 5*time.Second, 20*time.Millisecond, "an actual target closure must be recognized")
}
