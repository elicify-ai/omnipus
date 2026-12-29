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
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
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

// TestParity_S012_9_PhoneViewWithTheLivePictureOpenReportsNoFailure — a person
// watches while the agent opens a page in the phone view. The picture follows,
// and the person is not told that it failed. The size change and the page change
// follow each other at once, so the page that films is interrupted.
func TestParity_S012_9_PhoneViewWithTheLivePictureOpenReportsNoFailure(t *testing.T) {
	logs := recordDocumentDiagnostics(t)
	registry, mgr, _ := parityS026VideoRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/a"))

	told := make(chan string, 16)
	_, err := mgr.Live().Attach(testSessionID, "person", func(message string) { told <- message }, nil, nil)
	require.NoError(t, err, "the person's live view attaches")
	cs, err := mgr.EnsureCaptureSessionForPanel(testSessionID, func() (*CaptureSession, error) {
		return NewCaptureSession(mgr, "s012-9-phone", testSessionID, webrtc.Config{}, func(string, []byte) {}, t.Logf)
	})
	require.NoError(t, err)
	t.Cleanup(cs.Stop)
	ingest := &reproIngestServer{logf: t.Logf, likeGateway: true}
	ingest.setSession(cs)
	in := httptest.NewServer(http.HandlerFunc(ingest.handle))
	t.Cleanup(in.Close)
	_, err = cs.Start(context.Background(), "ws"+strings.TrimPrefix(in.URL, "http"))
	require.NoError(t, err)
	t.Cleanup(func() {
		var out reproOutcome
		readEncoderPageState(cs, &out)
		t.Logf("encoder page: %s\n%s", out.pageLastError, strings.Join(out.pageHistory, "\n"))
	})
	pictureShows := func(after uint64, phone bool) CaptureFrameState {
		t.Helper()
		var frame CaptureFrameState
		require.Eventually(t, func() bool {
			frame = cs.FrameState()
			return frame.Ready && frame.Generation > after && (frame.Width == phoneWidthCSS) == phone
		}, 45*time.Second, 20*time.Millisecond, "the live picture follows the page")
		return frame
	}
	frame := pictureShows(0, false)

	for range 3 {
		opened := time.Now()
		res := parityExec(t, registry, "browser_navigate", map[string]any{
			"url": srv.MainURL("/scripted"), "view": map[string]any{"preset": "phone", "scheme": "dark"}})
		require.False(t, res.IsError, "the page opens in the phone view; got: %s", res.ForLLM)
		frame = pictureShows(frame.Generation, true)
		t.Logf("phone picture %d ready %s after the call; told so far: %d", frame.Generation, time.Since(opened).Round(time.Millisecond), len(told))
		res = parityExec(t, registry, "browser_navigate", map[string]any{
			"url": srv.MainURL("/a"), "view": map[string]any{"off": true}})
		require.False(t, res.IsError, "the phone view ends; got: %s", res.ForLLM)
		frame = pictureShows(frame.Generation, false)
	}
	assert.Empty(t, told, "the picture came each time, but the person was told of a failure")
	assert.Empty(t, documentRefreshFailureCauses(t, logs), "logged a document refresh failure although the phone picture came each time")
}
