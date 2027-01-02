package gateway

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

type queuedVideoSignal struct {
	name  string
	frame browserOutboundFrame
}

// Keep the handler's actual outbound messages, not new envelopes with test
// predicates. The socket writer would call canSendFrame on these same objects.
func holdQueuedVideoOffer(t *testing.T, f handlerContextFixture) (browser.CaptureFrameState, uint64, []queuedVideoSignal) {
	t.Helper()
	before := f.capture.FrameState()
	f.handler.mediaConnMu.Lock()
	f.handler.mediaPortFallback = &mediaPortFallbackState{configured: 65535, lastProbed: 65535}
	f.handler.mediaConnMu.Unlock()
	epoch := f.state.beginWebRTCOffer()
	f.handler.handleWebRTCOffer(f.conn, f.state, "viewer", "user", f.offer(t, nil), f.cfg, epoch)
	require.Len(t, f.conn.sendCh, 3, "the admitted offer must queue its answer, active state and media notice")
	answer, active, notice := <-f.conn.sendCh, <-f.conn.sendCh, <-f.conn.sendCh
	var a generated.BrowserWebRTCAnswerFrame
	require.NoError(t, json.Unmarshal(answer.data, &a))
	require.Equal(t, "browser_webrtc_answer", a.Type)
	require.Equal(t, payloadInt(7), a.OfferId, "the fixture offer number")
	require.Equal(t, strPtr(before.CaptureID), a.CaptureId)
	require.Equal(t, payloadInt(int(before.Generation)), a.CaptureGeneration)
	require.NotEmpty(t, a.Sdp)
	var s generated.BrowserWebRTCStateFrame
	require.NoError(t, json.Unmarshal(active.data, &s))
	require.Equal(t, "browser_webrtc_state", s.Type)
	require.True(t, s.Available)
	require.NotNil(t, s.Active)
	require.True(t, *s.Active)
	require.Nil(t, s.Reason)
	var n generated.BrowserStatusFrame
	require.NoError(t, json.Unmarshal(notice.data, &n))
	require.Equal(t, "browser_status", n.Type)
	require.NotNil(t, n.Message)
	require.Contains(t, *n.Message, "UDP ports 65535")
	signals := []queuedVideoSignal{{"answer", answer}, {"active state", active}, {"media notice", notice}}
	for _, signal := range signals {
		require.True(t, f.conn.canSendFrame(signal.frame), "setup: queued %s was never eligible to send", signal.name)
	}
	return before, epoch, signals
}

func TestWebRTCQueuedOfferStaysWritableAcrossPictureChange(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	before, _, signals := holdQueuedVideoOffer(t, f)
	// A geometry no-op keeps the old number. Resize within the same target
	// to allocate a new measured picture without retiring any owner.
	const heightReduction = 100
	newHeight := before.Height - heightReduction
	newer, err := f.capture.BeginFrameTransition(before.TargetID, before.Width, newHeight, before.Scale)
	require.NoError(t, err)
	require.Equal(t, before.CaptureID, newer.CaptureID)
	require.Equal(t, before.TargetID, newer.TargetID)
	require.Equal(t, before.Width, newer.Width)
	require.Equal(t, newHeight, newer.Height)
	require.Positive(t, newer.Height, "the new measured frame must remain usable for signaling")
	require.Greater(t, newer.Generation, before.Generation, "the next picture must have a different number")
	require.NoError(t, f.original.Err(), "the attachment did not change")
	require.Same(t, f.capture, f.manager.CaptureSessionForPanel("panel"))
	for _, signal := range signals {
		if !f.conn.canSendFrame(signal.frame) {
			t.Errorf("the queued %s was dropped when only the picture number changed (%d to %d)", signal.name, before.Generation, newer.Generation)
		}
	}
}

func TestWebRTCQueuedOfferFencesRetiredOrigins(t *testing.T) {
	for _, tc := range []struct {
		name   string
		retire func(*testing.T, handlerContextFixture, uint64)
	}{
		{"capture_stopped", func(t *testing.T, f handlerContextFixture, _ uint64) {
			f.capture.Stop()
			require.NoError(t, f.original.Err(), "capture stop must not end the attachment")
		}},
		{"capture_replaced", replaceQueuedOfferCapture},
		{"attachment_replaced", func(t *testing.T, f handlerContextFixture, _ uint64) {
			replace := f.state.beginAttach()
			require.True(t, f.state.bindAttachment(replace, f.manager, "next-chat", "panel"))
		}},
		{"newer_offer", func(t *testing.T, f handlerContextFixture, epoch uint64) {
			require.Greater(t, f.state.beginWebRTCOffer(), epoch, "admit a newer offer without negotiating its answer")
			require.NoError(t, f.original.Err(), "a newer offer on the same connection must not end the attachment")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHandlerContextFixture(t, false)
			_, epoch, signals := holdQueuedVideoOffer(t, f)
			tc.retire(t, f, epoch)
			for _, signal := range signals {
				// The original-route and combined-notice rows already check
				// attachment replacement for answer and notice respectively.
				if tc.name == "attachment_replaced" && signal.name != "active state" {
					continue
				}
				if f.conn.canSendFrame(signal.frame) {
					t.Errorf("the old %s was still writable after %s", signal.name, tc.name)
				}
			}
		})
	}
}

func replaceQueuedOfferCapture(t *testing.T, f handlerContextFixture, _ uint64) {
	t.Helper()
	// The fixture capture has no manager reference. Mirror Stop's registry
	// cleanup, then register the replacement through the normal panel route.
	old := f.capture.FrameState()
	f.capture.SetOnStopped(func() { f.manager.ClearCaptureSession(f.capture) })
	f.capture.Stop()
	replacement, err := browser.NewCaptureSessionWithDeps(nil, f.agentID, &handlerContextRelay{}, fakeEncoderStarter(new(int32), nil), nil)
	require.NoError(t, err)
	t.Cleanup(replacement.Stop)
	frame, err := replacement.BeginFrameTransition(old.TargetID, old.Width, old.Height, old.Scale)
	require.NoError(t, err)
	require.NotEqual(t, old.CaptureID, frame.CaptureID)
	registered, err := f.manager.EnsureCaptureSessionForPanel("panel", func() (*browser.CaptureSession, error) { return replacement, nil })
	require.NoError(t, err)
	require.Same(t, replacement, registered)
	require.NoError(t, f.original.Err(), "capture replacement did not replace the attachment")
}
