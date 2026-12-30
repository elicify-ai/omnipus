package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

func TestSharedBrowserDeliversBothViewersAndTheAgent(t *testing.T) {
	w := newSharedTypingPage(t)
	view, sid := w.mgr.Live(), w.mgr.OperatorSessionID()
	require.NoError(t, view.Attach(sid, "second-person", func(string) {}, func([]Tab, int) {}))
	t.Cleanup(func() { view.Detach(sid, "second-person") })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	send := func(viewer string, in LiveInput) {
		t.Helper()
		require.NoError(t, view.InputContext(ctx, sid, viewer, in), "%s's %s must be accepted", viewer, in.Kind)
	}
	tab := w.personTabCtx(t)
	field := spotOn(t, tab, "person").own
	w.personClickAt(t, field.X, field.Y)
	for _, row := range []struct{ viewer, text string }{
		{"person", "a"}, {"second-person", "x"}, {"person", "b"}, {"second-person", "y"},
	} {
		send(row.viewer, LiveInput{Kind: "text", Text: row.text})
	}
	click := w.exec(t, w.regAgent, parityTurnAgent, "browser_click", map[string]any{"selector": "#start"})
	sharedSuccessfulResult(t, click)
	w.personClickAt(t, field.X, field.Y)
	// Refocusing by coordinate can put the caret before the first letter.
	// Pin it to the end so this checks delivery order, not hit-test placement.
	var before string
	require.NoError(t, runTab(tab, evaluateScript(`(() => {
		const field = document.activeElement;
		if (field.id !== 'person') return '';
		field.setSelectionRange(field.value.length, field.value.length);
		return field.value;
	})()`, &before)))
	require.Equal(t, "axby", before, "the first four inputs arrived before the agent click")
	send("second-person", LiveInput{Kind: "text", Text: "z"})
	send("person", LiveInput{Kind: "text", Text: "c"})
	value, err := chromedp.Run(tab, chromedp.Value("#person"))
	require.NoError(t, err)
	require.Equal(t, "axbyzc", value, "each person's inputs arrive in send order in the same tab")
	var count string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &count)))
	require.Equal(t, "1", count, "the agent also acted in that tab")

	srv := a16PageServer(t)
	for _, viewer := range []string{"person", "second-person"} {
		page := srv.serveAt(t, "/"+viewer, "<!doctype html><title>Destination</title>")
		send(viewer, LiveInput{Kind: "navigate", URL: page})
		require.Eventually(t, func() bool {
			var url string
			return runTab(tab, evaluateScript("location.href", &url)) == nil && url == page
		}, 3*time.Second, 10*time.Millisecond, "%s's navigation must open its intended address in the shared tab", viewer)
	}
	require.Equal(t, 1, w.mgr.TotalOpenTabs(), "no viewer or agent got a hidden replacement tab")
}

func TestSharedBrowserDoesNotBorrowAnotherViewersModifier(t *testing.T) {
	var keys []input.DispatchKeyEventParams
	lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if key, ok := commandParams[input.DispatchKeyEventParams](action); ok {
				keys = append(keys, *key)
			}
		}
		return nil
	})
	installInputTestPicture(t, lv)
	lv.mgr.cfg.TakeControlEnabled = true
	reg := lv.mgr.Live()
	reg.views[lv.sessionID] = lv
	lv.viewers["first"] = struct{}{}
	lv.viewers["second"] = struct{}{}
	press := func(viewer, key, code string, keyCode int, modifiers int) {
		t.Helper()
		require.NoError(t, reg.InputContext(context.Background(), lv.sessionID, viewer, LiveInput{
			Kind: "key_down", Key: key, Code: code, KeyCode: keyCode, Modifiers: modifiers,
		}))
	}
	press("first", "Control", "ControlLeft", 17, 2)
	press("second", "a", "KeyA", 65, 0)
	press("first", "b", "KeyB", 66, 2)
	require.Len(t, keys, 3, "each viewer's key must reach Chrome once")
	require.Equal(t, []string{"Control", "a", "b"}, []string{keys[0].Key, keys[1].Key, keys[2].Key})
	require.Equal(t, int64(2), keys[0].Modifiers, "the first viewer began holding Control")
	require.Equal(t, int64(2), keys[2].Modifiers, "the first viewer still has their own modifier")
	require.Zero(t, keys[1].Modifiers, "the second viewer's plain a must not inherit Control")
}
