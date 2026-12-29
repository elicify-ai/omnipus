package browser

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Use the live registry admission path, with only the Chrome dispatch boundary replaced.
func TestDedicatedInputHandoverAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, kind                 string
		watchOnly, stale, detached bool
		wantDispatch, wantAct      bool
	}{
		{name: "text arrives", kind: "text", wantDispatch: true, wantAct: true},
		{name: "key arrives", kind: "key_down", wantDispatch: true, wantAct: true},
		{name: "click arrives", kind: "mouse_down", wantDispatch: true, wantAct: true},
		{name: "wheel arrives", kind: "wheel", wantDispatch: true, wantAct: true},
		{name: "hover is not an act", kind: "mouse_move", wantDispatch: true},
		{name: "watch only refuses text", kind: "text", watchOnly: true},
		{name: "retired source cannot type", kind: "text", stale: true},
		{name: "detached viewer cannot type", kind: "text", detached: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const viewer = "person"
			var lv *LiveView
			commands := 0
			lv = newNavigateTestLiveView(t, func(context.Context, time.Duration, ...tabAction) error {
				commands++
				require.Equal(t, tc.wantAct, !lv.mgr.lastPersonAct(lv.sessionID).IsZero(), "activity must be noted by dispatch")
				return nil
			})
			installInputTestPicture(t, lv)
			lv.mgr.cfg.TakeControlEnabled = !tc.watchOnly
			if !tc.detached {
				lv.viewers[viewer] = struct{}{}
			}
			lv.cssViewportW, lv.cssViewportH = 800, 600
			reg := lv.mgr.Live()
			reg.views[lv.sessionID] = lv
			source, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.stale {
				cancel()
			}
			in := LiveInput{Kind: tc.kind, Text: "x", Key: "a", Code: "KeyA", KeyCode: 65, Button: "left",
				HasXY: true, X: 10, Y: 10, CaptureWidth: 800, CaptureHeight: 600, DeltaY: 1, SourceContext: source}
			err := reg.InputContext(context.Background(), lv.sessionID, viewer, in)
			if tc.wantDispatch {
				require.NoError(t, err)
				require.Equal(t, 1, commands)
			} else {
				require.Error(t, err)
				require.Zero(t, commands, "refused input reached Chrome")
			}
			if tc.watchOnly {
				require.ErrorIs(t, err, ErrWatchOnly)
			}
			require.Equal(t, tc.wantAct, !lv.mgr.lastPersonAct(lv.sessionID).IsZero(), "only admitted deliberate input counts")
		})
	}
}
