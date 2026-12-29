package agent

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/debugger"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// step52ForceLeaveBeforeFill controls only the external page's scheduling.
// The code field's real geometry method is wrapped without changing its result.
// Chrome pauses at that method when the answered tool looks up the field for
// filling; the pending-card watchdog only reads isConnected and the address.
// No card, answer, tool result or program check is replaced.
func step52ForceLeaveBeforeFill(t *testing.T, e *step52World, sessionID string) (func(), func()) {
	t.Helper()
	require.NotEmpty(t, e.w.al.BrowserManagers(), "fixture: a browser is running")
	tabSet := e.w.keyText() + "/session:" + sessionID
	tab, err := e.w.al.BrowserManagers()[0].SessionContext(context.Background(), tabSet)
	require.NoError(t, err, "fixture: reach the asking tab")
	ctx, cancel := context.WithTimeout(tab, 30*time.Second)
	t.Cleanup(cancel)
	paused := make(chan struct{}, 1)
	navigated := make(chan struct{}, 1)
	receiver := newStep52CodeReceiver(t)
	second := receiver.url
	require.NoError(t, chromedp.Listen(ctx, func(event any) {
		switch event := event.(type) {
		case *debugger.EventPaused:
			select {
			case paused <- struct{}{}:
			default:
			}
		case *page.EventFrameNavigated:
			if event.Frame != nil && event.Frame.URL == second {
				select {
				case navigated <- struct{}{}:
				default:
				}
			}
		}
	}), "fixture: observe Chrome's pause and completed navigation")
	_, err = chromedp.Call(ctx, debugger.Enable, debugger.EnableParams{})
	require.NoError(t, err, "fixture: enable Chrome's debugger")
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(tab, 3*time.Second)
		defer stop()
		_, disableErr := chromedp.Call(cleanup, debugger.Disable, cdp.Empty{})
		require.NoError(t, disableErr, "fixture: release Chrome's debugger")
	})
	result, err := chromedp.Call(ctx, runtime.Evaluate, runtime.EvaluateParams{Expression: `(function () {
  var field = document.getElementById('code'), real = field.getClientRects;
  field.getClientRects = function s052BeforeFill() { return real.call(this); };
  return field.getClientRects;
})()`})
	require.NoError(t, err, "fixture: install the page scheduling point")
	require.Nil(t, result.ExceptionDetails, "fixture: the scheduling point is valid JavaScript")
	require.NotNil(t, result.Result)
	require.NotEmpty(t, result.Result.ObjectID)
	_, err = chromedp.Call(ctx, debugger.SetBreakpointOnFunctionCall,
		debugger.SetBreakpointOnFunctionCallParams{ObjectID: result.Result.ObjectID})
	require.NoError(t, err, "fixture: pause before the real geometry method")

	leave := func() {
		t.Helper()
		select {
		case <-paused:
			t.Log("forced order: answer sent; field lookup paused before filling; navigate to second site")
		case <-ctx.Done():
			t.Fatal("BLOCKED: the after-answer page scheduling point was not reached — required by S-052.11")
		}
		moved, err := chromedp.Call(ctx, page.Navigate, page.NavigateParams{URL: second})
		require.NoError(t, err, "fixture: navigate while filling is paused")
		require.Empty(t, moved.ErrorText, "fixture: the navigation was accepted")
		select {
		case <-navigated:
			t.Log("forced order: second-site navigation completed before releasing the pause")
		case <-time.After(3 * time.Second):
			t.Fatal("BLOCKED: the paused tab did not finish navigation — required by S-052.11")
		}
		// This is recorded by the HTTP handler, not by page JavaScript:
		// arrival is proved while the pre-fill lookup is still paused.
		require.Eventually(t, func() bool {
			return receiver.reached.Load()
		}, 3*time.Second, 25*time.Millisecond, "fixture: the second site was actually reached before filling resumed")
		t.Log("forced order: the second site's HTTP handler recorded arrival before filling resumed")
		_, err = chromedp.Call(ctx, debugger.Disable, cdp.Empty{})
		require.NoError(t, err, "fixture: release the old page only after the new document arrived")
	}
	return leave, func() { receiver.assertNothingArrived(t, tab) }
}
