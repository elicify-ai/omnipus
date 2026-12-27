package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCaptureIngestReplacementRequestsTheCurrentPictureOnce(t *testing.T) {
	cs, relay, url := ingestWireFixture(t)
	first := ingestWireConnect(t, cs, url)
	initial := ingestWireRead(t, first, "browser_capture_control")
	require.Equal(t, "recapture", initial["action"])
	oldEpoch, _ := cs.CurrentIngestBinding()
	require.NotZero(t, oldEpoch)
	require.NoError(t, first.Close())
	require.Eventually(t, func() bool {
		epoch, _ := cs.CurrentIngestBinding()
		return epoch == 0
	}, 5*time.Second, time.Millisecond, "the first capture socket must retire before the reconnect")

	measured, err := cs.BeginFrameTransition("page-b", 756, 413, 1.25)
	require.NoError(t, err)
	next := ingestWireConnect(t, cs, url)
	require.Equal(t, map[string]any{
		"type": "browser_capture_control", "action": "recapture", "capture_generation": float64(measured.Generation),
		"target_id": "page-b", "expected_width": float64(756), "expected_height": float64(413), "capture_scale": 1.25,
	}, ingestWireRead(t, next, "browser_capture_control"))
	newEpoch, _ := cs.CurrentIngestBinding()
	require.Greater(t, newEpoch, oldEpoch)
	// The answer is the next wire message, not a second request. Read it
	// directly so the helper cannot silently consume an extra control frame.
	ingestWireSendOffer(t, next, 1, int(measured.Generation), measured.TargetID)
	var answer map[string]any
	require.NoError(t, next.ReadJSON(&answer))
	require.Equal(t, map[string]any{
		"type": "browser_capture_answer", "sdp": "qualified-answer", "offer_id": float64(1),
		"capture_generation": float64(measured.Generation), "target_id": "page-b",
	}, answer)
	require.Equal(t, measured.Generation, ingestWireAwaitOffer(t, relay).generation)
}
