package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCaptureIngestReconnectRequestsPreviouslyConfirmedPictureOnce(t *testing.T) {
	cs, relay, url := ingestWireFixture(t)
	first := ingestWireConnect(t, cs, url)
	request := ingestWireRead(t, first, "browser_capture_control")
	require.Equal(t, "recapture", request["action"], "the original connection has to request its still-missing picture")
	frame := cs.FrameState()
	require.Equal(t, float64(frame.Generation), request["capture_generation"])
	require.Equal(t, frame.TargetID, request["target_id"])
	require.True(t, cs.CommitFrameBoundary(frame.Generation, frame.TargetID, 118))
	confirmed := cs.FrameState()
	require.True(t, confirmed.Ready, "the premise is a confirmed picture, not a pending measurement")
	require.Equal(t, uint32(118), confirmed.Timestamp)
	old, oldToken := cs.CurrentIngestBinding()
	require.Positive(t, old)
	require.Positive(t, oldToken)
	require.NoError(t, first.Close())
	require.Eventually(t, func() bool {
		epoch, token := cs.CurrentIngestBinding()
		return epoch == 0 && token == 0
	}, time.Second, time.Millisecond, "the original connection must actually retire before the reconnect")

	fresh := ingestWireConnect(t, cs, url)
	require.NoError(t, fresh.SetReadDeadline(time.Now().Add(time.Second)))
	var startup map[string]any
	require.NoError(t, fresh.ReadJSON(&startup), "a fresh encoder must request the picture even if its predecessor confirmed it")
	require.Equal(t, map[string]any{
		"type": "browser_capture_control", "action": "recapture", "capture_generation": float64(confirmed.Generation),
		"target_id": confirmed.TargetID, "expected_width": float64(confirmed.Width),
		"expected_height": float64(confirmed.Height), "capture_scale": confirmed.Scale,
	}, startup, "the first request must preserve the exact confirmed picture identity and geometry")
	// The answer fences startup. Read the next frame directly so an extra
	// recapture request cannot be consumed while searching for the answer.
	ingestWireSendOffer(t, fresh, 7, int(confirmed.Generation), confirmed.TargetID)
	var reply map[string]any
	require.NoError(t, fresh.ReadJSON(&reply), "the new connection must negotiate, not remain silent")
	require.Equal(t, "browser_capture_answer", reply["type"], "the offer answer must follow the one startup request; next frame was %v", reply)
	require.Equal(t, float64(7), reply["offer_id"])
	require.Equal(t, float64(confirmed.Generation), reply["capture_generation"])
	require.Equal(t, confirmed.TargetID, reply["target_id"])
	require.Equal(t, "qualified-answer", reply["sdp"])
	require.Equal(t, confirmed.Generation, ingestWireAwaitOffer(t, relay).generation)
	bound, token := cs.CurrentIngestBinding()
	require.Greater(t, token, oldToken)
	require.Greater(t, bound, old)
	require.Equal(t, confirmed, cs.FrameState(), "the reconnect must preserve the complete confirmed picture")
}
