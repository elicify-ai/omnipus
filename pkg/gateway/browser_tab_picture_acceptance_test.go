package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// §16.9: a frame can outlive selection or even closure of the tab it shows.
// The published identity follows the picture, never the active tab at send time.
func TestBrowserVideoHealthKeepsThePictureTabAfterSwitchAndClose(t *testing.T) {
	var targetNumber atomic.Int32
	endpoint, _, _, _, _ := newViewportCDPEndpointWithTarget(t, false, nil, nil, func() string {
		return fmt.Sprintf("cdp-page-%d", targetNumber.Add(1))
	})
	dir := t.TempDir()
	h, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
		cfg.Tools.Browser.ExecPath = filepath.Join(dir, "no-local-chrome")
		cfg.Tools.Browser.ProfileDir = filepath.Join(dir, "profile")
	})
	id := primaryChatAgent(al.GetRegistry()).ID
	m, outcome := al.BrowserManagerForAgent(context.Background(), id, "")
	require.Equal(t, agent.BrowserResolveOK, outcome)
	t.Cleanup(m.Shutdown)
	ctx := context.Background()
	sid := m.OperatorSessionID()
	aContext, err := m.SessionContext(ctx, sid)
	require.NoError(t, err)
	targetOf := func(tab context.Context) string {
		t.Helper()
		c := chromedp.FromContext(tab)
		require.NotNil(t, c)
		require.NotNil(t, c.Target)
		require.NotEmpty(t, c.Target.TargetID)
		return string(c.Target.TargetID)
	}
	aTarget := targetOf(aContext)
	tabs, front, err := m.ListTabs(sid)
	require.NoError(t, err)
	require.Len(t, tabs, 1)
	require.Zero(t, front)
	a := tabs[front].ID
	require.NotEmpty(t, a)

	cs, err := browser.NewCaptureSessionWithDeps(m, id, &fakeRelay{}, nil, nil)
	require.NoError(t, err)
	t.Cleanup(cs.Stop)
	const viewer = "tab-picture-viewer"
	cs.AddViewer(viewer)
	wc, _, attachment := registerPublicationViewer(t, h, cs, viewer)
	cs.SetOnVideoHealth(h.onVideoHealth)

	read := func(want browser.CaptureFrameState, wantTab string) {
		t.Helper()
		out, ok := wc.takeLatestFrame()
		require.True(t, ok, "a real picture update entered the live viewer's queue")
		require.True(t, wc.canSendFrame(out), "the picture update is authorized for the original viewer")
		var wire generated.BrowserVideoHealthFrame
		require.NoError(t, json.Unmarshal(out.data, &wire))
		require.Equal(t, "browser_video_health", wire.Type)
		require.Equal(t, payloadInt(int(want.Generation)), wire.CaptureGeneration)
		require.Equal(t, &want.TargetID, wire.TargetId)
		require.NotEqual(t, wantTab, want.TargetID, "the browser-tab id and CDP identity are intentionally different")
		if assert.NotNil(t, wire.TabId, "generation %d for target %q has no public tab ID", want.Generation, want.TargetID) {
			assert.Equal(t, wantTab, *wire.TabId, "the generation's public tab ID must identify the pictured tab")
		}
	}
	first, err := cs.BeginFrameTransition(aTarget, 800, 600, 1)
	require.NoError(t, err)
	read(first, a)
	require.True(t, cs.CommitFrameBoundary(first.Generation, first.TargetID, 100))
	read(first, a)

	b, err := m.OpenTabContext(ctx, sid)
	require.NoError(t, err)
	require.NotEqual(t, a, b.ID)
	tabs, front, err = m.ListTabs(sid)
	require.NoError(t, err)
	require.GreaterOrEqual(t, front, 0)
	require.Less(t, front, len(tabs))
	require.Equal(t, b.ID, tabs[front].ID, "B really is now the active tab")
	bContext, err := m.SessionContext(ctx, sid)
	require.NoError(t, err)
	bTarget := targetOf(bContext)
	require.NotEqual(t, aTarget, bTarget, "A and B are physically distinct Chrome targets")
	require.True(t, h.publishCurrentVideoHealth(viewer, cs, attachment))
	read(first, a)

	remaining, _, err := m.CloseTabContext(ctx, sid, a)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, b.ID, remaining[0].ID)
	require.True(t, h.publishCurrentVideoHealth(viewer, cs, attachment))
	read(first, a)
	second, err := cs.BeginFrameTransition(bTarget, 800, 600, 1)
	require.NoError(t, err)
	require.Greater(t, second.Generation, first.Generation)
	read(second, b.ID)
}
