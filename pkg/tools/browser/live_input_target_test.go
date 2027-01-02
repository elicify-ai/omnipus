package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/stretchr/testify/require"
)

// The active tab, not the capture target, owns input. A missing or retired
// active tab is still refused before any command is sent to Chrome.
func TestLiveInputUsesActiveTabInsteadOfCaptureTarget(t *testing.T) {
	for _, tc := range []struct {
		name, captureTarget string
		live                bool
	}{
		{"matching target", "active", true},
		{"different picture target", "other", true},
		{"missing picture target", "", true},
		{"missing active tab", "active", false},
		{"stale active context", "active", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type tabKey struct{}
			type dispatch struct{ tab, text string }
			var deliveries []dispatch
			lv := newNavigateTestLiveView(t, func(ctx context.Context, _ time.Duration, actions ...tabAction) error {
				for _, action := range actions {
					command, ok := commandParams[input.InsertTextParams](action)
					require.True(t, ok, "expected one text command")
					tab, _ := ctx.Value(tabKey{}).(string)
					deliveries = append(deliveries, dispatch{tab, command.Text})
				}
				return nil
			})
			active := context.WithValue(lv.tabCtx, tabKey{}, "active")
			other := context.WithValue(context.Background(), tabKey{}, "other")
			lv.tabCtx = active
			lv.mgr.sessions[lv.sessionID] = &sessionEntry{tabs: []*tabEntry{{ctx: active, targetID: "active"}, {ctx: other, targetID: "other"}}}
			if tc.captureTarget != "" {
				newPanelPicture(t, lv, lv.sessionID, tc.captureTarget)
			}
			switch tc.name {
			case "missing active tab":
				delete(lv.mgr.sessions, lv.sessionID)
				lv.tabCtx = nil
			case "stale active context":
				stale, cancel := context.WithCancel(active)
				cancel()
				lv.tabCtx = stale
			}
			err := lv.dispatchInput("viewer", LiveInput{Kind: "text", Text: "typed"})
			if tc.live {
				require.NoError(t, err)
				require.Equal(t, []dispatch{{"active", "typed"}}, deliveries)
			} else {
				require.Error(t, err)
				require.Empty(t, deliveries, "a missing or stale tab must not send input to another tab")
			}
		})
	}
}
