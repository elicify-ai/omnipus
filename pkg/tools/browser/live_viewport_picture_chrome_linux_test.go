package browser

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const viewportPictureDeadline = 15 * time.Second

type chromeStillSize struct{ Width, Height int }

func serveChromeStillPicture(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>body { margin: 0; background: #18665b; color: white; font: 24px sans-serif }</style>
<p>A still page</p>`)
}

func TestBrowserChromeConfirmsNewestPictureWhenResizingAwayAndBack(t *testing.T) {
	f := newChromePictureFixture(t, "resize-round-trip", serveChromeStillPicture, "/", func(_ *BrowserManager, _ string, open context.Context) error {
		return runTab(open, windowBoundsAction{width: 900, height: 700})
	})
	defer f.logStillEncoderOnFailure(t)
	// Outer window bounds include Chrome's controls. The return request uses
	// the original content dimensions independently measured inside the page.
	original := f.stillPageSize(t)
	other := chromeStillSize{Width: 700, Height: 600}
	require.NotEqual(t, other, original, "the first resize must change the actual page size")
	first := f.cs.FrameState()
	t.Logf("original picture: generation=%d size=%dx%d Ready=%t RTP timestamp=%d", first.Generation, original.Width, original.Height, first.Ready, first.Timestamp)
	away := f.resizeStillPicture(t, other, other, "page did not reach the other viewport size")
	returned := f.resizeStillPicture(t, original, original, "page did not return to its original viewport size")
	require.Greater(t, returned.Generation, away.Generation, "returning to the original size must open a newer generation")
	require.NotEqual(t, first.Timestamp, returned.Timestamp, "returning to the original size must not reuse its old picture timestamp")
	require.Equal(t, returned, f.cs.FrameState(), "the last confirmed picture must still be the current capture generation")
}

func TestBrowserChromeConfirmsPhonePictureAfterPanelResize(t *testing.T) {
	f := newChromePictureFixture(t, "phone-resize", serveChromeStillPicture, "/", func(mgr *BrowserManager, panel string, open context.Context) error {
		// Use the original target context as the identity of the held view.
		tab, err := mgr.Session(panel)
		if err != nil {
			return err
		}
		return mgr.setView(tools.WithTurnID(open, "still-phone-picture"), panel, tab, viewPresets["phone"])
	})
	defer f.logStillEncoderOnFailure(t)
	// FR-012 defines the phone viewport independently of the preset lookup.
	phone := chromeStillSize{Width: 390, Height: 844}
	require.Equal(t, phone, f.stillPageSize(t), "initial picture must already show the phone view")
	f.resizeStillPicture(t, chromeStillSize{Width: 840, Height: 600}, phone, "panel resize changed the phone viewport")
}

func (f *historyChrome) stillPageSize(t *testing.T) chromeStillSize {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.tab, historyChromeWait)
	defer cancel()
	var size chromeStillSize
	// Measure the actual page, not the capture metadata or resize response.
	require.NoError(t, runTab(ctx, evaluateScript(`({Width: window.innerWidth, Height: window.innerHeight})`, &size)), "measure CSS size from the real page")
	require.Positive(t, size.Width, "page must have a positive width")
	require.Positive(t, size.Height, "page must have a positive height")
	return size
}

func (f *historyChrome) resizeStillPicture(t *testing.T, request, want chromeStillSize, sizeMismatch string) CaptureFrameState {
	t.Helper()
	previous := f.cs.FrameState()
	require.True(t, previous.Ready, "fixture must start with a confirmed picture")
	require.NotZero(t, previous.Timestamp, "initial picture must carry a real RTP timestamp")
	start := time.Now()
	ctx, cancel := context.WithDeadline(f.tab, start.Add(viewportPictureDeadline))
	defer cancel()
	applied, err := f.mgr.live.SetViewportContext(ctx, f.panel, request.Width, request.Height, 1)
	require.NoError(t, err, "resize panel to %dx%d", request.Width, request.Height)
	require.True(t, applied, "panel resize to %dx%d was not applied", request.Width, request.Height)
	measured := f.stillPageSize(t)
	frame := f.cs.FrameState()
	t.Logf("resize %dx%d: Chrome measured %dx%d; capture generation %d -> %d, Ready=%t", request.Width, request.Height, measured.Width, measured.Height, previous.Generation, frame.Generation, frame.Ready)
	require.Equal(t, want, measured, "%s after request %dx%d", sizeMismatch, request.Width, request.Height)
	require.Greater(t, frame.Generation, previous.Generation, "applied resize did not advance capture generation")

	// These tests never inject a boundary. The real extension and ingest RTP
	// path are the only source of a nonzero timestamp for this new generation.
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		frame = f.cs.FrameState()
		elapsed := time.Since(start)
		if f.stillPictureConfirmed(previous, frame) && elapsed < viewportPictureDeadline {
			require.Equal(t, want, chromeStillSize{Width: frame.Width, Height: frame.Height}, "confirmed picture geometry differs from the independently measured page")
			require.NotEqual(t, previous.Timestamp, frame.Timestamp, "newest generation must carry its own picture timestamp")
			t.Logf("newest picture confirmed in %v: generation=%d size=%dx%d Ready=%t RTP timestamp=%d", elapsed, frame.Generation, frame.Width, frame.Height, frame.Ready, frame.Timestamp)
			return frame
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("newest picture not confirmed within %v: generation=%d size=%dx%d Ready=%t RTP timestamp=%d after %v", viewportPictureDeadline, frame.Generation, frame.Width, frame.Height, frame.Ready, frame.Timestamp, elapsed)
		}
	}
}

func (f *historyChrome) stillPictureConfirmed(previous, frame CaptureFrameState) bool {
	if frame.Generation <= previous.Generation || frame.CaptureID != previous.CaptureID ||
		frame.TargetID != previous.TargetID || !frame.Ready || frame.Timestamp == 0 {
		return false
	}
	sent, ok := f.recaptures.Load(frame.Generation)
	if !ok {
		return false
	}
	request := fixtureValue[CaptureFrameState](sent)
	return request.CaptureID == frame.CaptureID && request.TargetID == frame.TargetID &&
		request.Width == frame.Width && request.Height == frame.Height
}

func (f *historyChrome) logStillEncoderOnFailure(t *testing.T) {
	t.Helper()
	if !t.Failed() {
		return
	}
	frame := f.cs.FrameState()
	t.Logf("final capture: generation=%d size=%dx%d Ready=%t RTP timestamp=%d video packets=%d", frame.Generation, frame.Width, frame.Height, frame.Ready, frame.Timestamp, f.cs.Stats().VideoPackets)
	f.cs.mu.Lock()
	encoder := f.cs.tabCtx
	f.cs.mu.Unlock()
	if encoder == nil {
		t.Log("encoder history unavailable: no encoder tab")
		return
	}
	ctx, cancel := context.WithTimeout(encoder, 5*time.Second)
	defer cancel()
	var events []string
	// Only allow known fixed lines and redacted failure categories. Arbitrary
	// diagnostic text can contain browser/session data and is not read back.
	const safeEvents = `window.__omnipusState.history.slice(-40).flatMap(({evt}) => {
		if (evt === 'recapture: replaced tracks, retained ingest connection' ||
		    evt === 'runCaptureAndOffer: sending browser_capture_offer' ||
		    evt === 'applied browser_capture_answer, PC connecting' ||
		    evt === 'connection state -> connected' || evt === 'WS closed') return [evt];
		if (evt.startsWith('control frame: action=recapture')) return ['control frame: action=recapture'];
		if (evt.startsWith('recapture FAILED:')) return ['recapture FAILED (detail redacted)'];
		if (evt.startsWith('capture attempt FAILED:')) return ['capture attempt FAILED (detail redacted)'];
		return [];
	})`
	if err := runTab(ctx, evaluateScript(safeEvents, &events)); err != nil {
		t.Log("encoder history unavailable: could not read encoder state")
		return
	}
	t.Logf("encoder events: %q", events)
}
