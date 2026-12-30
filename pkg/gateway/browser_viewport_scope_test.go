package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestViewportQueuedCommandCannotUseReplacementAttachment(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	h, wc, state := f.handler, f.conn, f.state
	mgr, session, panel := state.attachment()
	entered, releaseJob := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(releaseJob) }) }
	t.Cleanup(release)
	state.work.submit(&h.activeConns, workKindAttach, func() { close(entered); <-releaseJob })
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("preceding queue work did not enter")
	}
	h.dispatchViewport(wc, state, "fixture-viewer", oversizedViewportFrame2334(t))
	epoch := state.beginAttach()
	require.True(t, state.bindAttachment(epoch, mgr, session, panel))
	release()
	h.activeConns.Wait()
	select {
	case <-wc.sendCh:
		t.Fatal("retired viewport command produced a result for replacement attachment")
	default:
	}
}

func TestViewportCurrentRefusalRetainsOperationScope(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	h, wc, state := f.handler, f.conn, f.state
	original := state.commandAttachment()
	h.handleViewport(wc, state, "fixture-viewer", oversizedViewportFrame2334(t))
	select {
	case queued := <-wc.sendCh:
		var body map[string]any
		require.NoError(t, json.Unmarshal(queued.data, &body))
		require.Equal(t, true, body["operation_only"], "viewport refusal must not tear down healthy video")
		require.Equal(t, original.sessionID, body["session_id"])
		epoch := state.beginAttach()
		require.True(t, state.bindAttachment(epoch, original.mgr, original.sessionID, original.panelSessionID))
		require.False(t, wc.canSendFrame(queued), "queued refusal survived replacement")
	case <-time.After(time.Second):
		t.Fatal("current refusal was not admitted")
	}
}

func TestViewportColdRefreshUsesMeasuredScale(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	requested, err := json.Marshal(map[string]any{"type": "browser_viewport", "width": 900, "height": 700, "device_scale_factor": 2})
	require.NoError(t, err)
	f.handler.handleViewport(f.conn, f.state, "fixture-viewer", requested)
	f.observeViewport(800, 600, 1.25)
	before := f.capture.FrameState()
	require.NoError(t, f.handler.applyColdStartRecapture(context.Background(), f.state.commandAttachment(), f.capture))
	measured := f.capture.FrameState()
	require.Equal(t, 800, measured.Width)
	require.Equal(t, 600, measured.Height)
	require.Equal(t, 1.25, measured.Scale)
	require.Greater(t, measured.Generation, before.Generation)
	require.False(t, measured.Ready)
}

func TestViewportColdRefreshPreservesUnchangedSource(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	before := f.capture.FrameState()
	require.NoError(t, f.handler.applyColdStartRecapture(context.Background(), f.state.commandAttachment(), f.capture))
	require.Equal(t, before, f.capture.FrameState())
}
