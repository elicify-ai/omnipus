package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/stretchr/testify/require"
)

func TestRetiredInputSourceReleasesMouseAndKeyBeforeFreshInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var commandLog orderLog
		lv := newNavigateTestLiveView(t, func(_ context.Context, _ time.Duration, actions ...tabAction) error {
			for _, action := range actions {
				if mouse, ok := commandParams[input.DispatchMouseEventParams](action); ok {
					commandLog.add(string(mouse.Type) + ":" + string(mouse.Button))
				} else if key, ok := commandParams[input.DispatchKeyEventParams](action); ok {
					commandLog.add(string(key.Type) + ":" + key.Code)
				} else if text, ok := commandParams[input.InsertTextParams](action); ok {
					commandLog.add("text:" + text.Text)
				} else {
					t.Errorf("unexpected Chrome command %T", action)
				}
			}
			return nil
		})
		lv.viewers["viewer"] = struct{}{}
		lv.mgr.sessions[lv.sessionID] = &sessionEntry{tabs: []*tabEntry{{ctx: lv.tabCtx, targetID: "input-fixture-target"}}}
		lv.cssViewportW, lv.cssViewportH = 800, 600
		reg := &LiveViewRegistry{mgr: lv.mgr, views: map[string]*LiveView{lv.sessionID: lv}}
		old, cancel := context.WithCancel(context.Background())
		defer cancel()
		fresh, cancelFresh := context.WithCancel(context.Background())
		defer cancelFresh()
		require.NoError(t, lv.dispatchInput("viewer", LiveInput{SourceContext: old, Kind: "mouse_down", Button: "left", HasXY: true, X: 40, Y: 40, CaptureWidth: 800, CaptureHeight: 600}))
		require.NoError(t, lv.dispatchInput("viewer", LiveInput{SourceContext: old, Kind: "key_down", Key: "Shift", Code: "ShiftLeft", KeyCode: 16}))
		commands := commandLog.snapshot()
		require.Equal(t, []string{"mousePressed:left", "rawKeyDown:ShiftLeft"}, commands)
		cancel()
		require.NoError(t, reg.ReleaseInputSourceContext(context.Background(), lv.sessionID, old))
		require.NoError(t, lv.dispatchInput("viewer", LiveInput{SourceContext: fresh, Kind: "text", Text: "next"}))
		synctest.Wait()
		commands = commandLog.snapshot()
		require.Len(t, commands, 5)
		require.ElementsMatch(t, []string{"mouseReleased:left", "keyUp:ShiftLeft"}, commands[2:4])
		require.Equal(t, "text:next", commands[4], "fresh input cannot precede release or replay a press")
	})
}
