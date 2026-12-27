package browser

// parity_s012_live_picture_test.go — S-012.9's missing half.
//
// Spec S-012.9: phone view, live view open, open another page. It still has
// the phone's width and touch; the live picture shows the full width.
// FR-012: the phone preset is 390 x 844 with touch.
// The page's own width and a saved screenshot are
// TestParity_A25_ViewHoldsOnNextPage. This file reads the live picture: the
// frame the person's open live view is given (its width), after the next page.

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// phoneWidthCSS is FR-012's phone preset width, in CSS pixels.
const phoneWidthCSS = 390.0

// TestParity_S012_9_LivePictureShowsTheFullPhoneWidth — with the live view
// open, the next page keeps the phone's width and touch, and the live picture
// shows that full width (spec S-012.9). A desktop-sized picture (1280) is not
// a whole multiple of 390 within 4 px, so it fails this check.
func TestParity_S012_9_LivePictureShowsTheFullPhoneWidth(t *testing.T) {
	srv := parityPages(t)
	registry, mgr := parityRegistry(t)

	res := parityExec(t, registry, "browser_navigate", map[string]any{
		"url": srv.MainURL("/a"), "view": map[string]any{"preset": "phone"}})
	require.NotNil(t, res)
	require.False(t, res.IsError, "test setup: phone view on /a; got: %s", res.ForLLM)
	require.InDelta(t, phoneWidthCSS, a25PageWidth(t, registry), 3,
		"premise: /a is the phone width (FR-012: 390)")
	require.GreaterOrEqual(t, a25TouchPoints(t, registry), 1.0, "premise: /a has touch")

	// The live view is open before the next page, as the row's given state.
	_, err := mgr.Live().Attach(testSessionID, "person", func(string) {}, nil, nil)
	require.NoError(t, err, "the person's live view attaches")
	cs, err := mgr.EnsureCaptureSessionForPanel(testSessionID, func() (*CaptureSession, error) {
		return NewCaptureSession(mgr, "s012-9", testSessionID, webrtc.Config{}, func(string, []byte) {}, t.Logf)
	})
	require.NoError(t, err, "the live picture has a frame to fill")
	t.Cleanup(cs.Stop)

	res = parityExec(t, registry, "browser_navigate", map[string]any{"url": srv.MainURL("/scripted")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the next page opens; got: %s", res.ForLLM)
	require.InDelta(t, phoneWidthCSS, a25PageWidth(t, registry), 3,
		"S-012.9: the next page still has the phone's width")
	require.GreaterOrEqual(t, a25TouchPoints(t, registry), 1.0, "S-012.9: the next page still has touch")

	var frame CaptureFrameState
	require.Eventually(t, func() bool {
		frame = cs.FrameState()
		return frame.Width > 0
	}, 5*time.Second, 50*time.Millisecond,
		"S-012.9: the live picture has a width after the next page")
	w := float64(frame.Width)
	times := math.Round(w / phoneWidthCSS)
	require.GreaterOrEqual(t, times, 1.0, "S-012.9: the live picture is not empty; got %d px", frame.Width)
	require.InDelta(t, times*phoneWidthCSS, w, 4,
		"S-012.9: the live picture shows the full phone width (FR-012: 390, or a whole device-pixel multiple of it); got %d px",
		frame.Width)
}
