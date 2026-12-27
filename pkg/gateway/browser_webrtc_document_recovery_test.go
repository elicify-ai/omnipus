package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

const offerDocumentWait = 5 * time.Second
const offerDocumentPanel = "document-offer"

type offerDocumentCDP struct {
	mu          sync.Mutex
	session     string
	loader      string
	write       func(any) error
	discovery   <-chan struct{}
	paintChecks chan string
	measurement atomic.Pointer[cdpAnswerHold]
}

func (d *offerDocumentCDP) bind(session string, write func(any) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.session, d.write = session, write
}

func (d *offerDocumentCDP) waitDiscovery(ctx context.Context) bool {
	if d.discovery == nil {
		return true
	}
	select {
	case <-d.discovery:
		return true
	case <-ctx.Done():
		return false
	}
}

func (d *offerDocumentCDP) currentLoader() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.loader
}

func (d *offerDocumentCDP) observePaint() {
	select {
	case d.paintChecks <- d.currentLoader():
	default:
	}
}

func (d *offerDocumentCDP) emit(t *testing.T, method string, params map[string]any) {
	t.Helper()
	d.mu.Lock()
	session, write := d.session, d.write
	d.mu.Unlock()
	require.NotEmpty(t, session, "fixture did not observe the viewer tab's CDP session")
	require.NoError(t, write(map[string]any{"method": method, "sessionId": session, "params": params}))
}

func (d *offerDocumentCDP) start(t *testing.T, loader string) {
	t.Helper()
	d.emit(t, "Page.frameStartedNavigating", map[string]any{
		"frameId": "fixture-frame", "loaderId": loader, "url": "https://example.test/" + loader, "navigationType": "differentDocument",
	})
}

func (d *offerDocumentCDP) commit(t *testing.T, loader string) {
	t.Helper()
	d.mu.Lock()
	d.loader = loader
	d.mu.Unlock()
	d.emit(t, "Page.frameNavigated", map[string]any{"type": "Navigation", "frame": map[string]any{
		"id": "fixture-frame", "loaderId": loader, "url": "https://example.test/" + loader,
		"securityOrigin": "https://example.test", "mimeType": "text/html",
	}})
}

func (d *offerDocumentCDP) flood(t *testing.T) {
	t.Helper()
	for i := range 129 { // 128 waiting page events and one overflow arrival.
		d.start(t, fmt.Sprintf("queued-document-%d", i))
	}
}

type documentVideoOfferFixture struct {
	manager       *browser.BrowserManager
	viewer        *websocket.Conn
	agentID       string
	cdp           *offerDocumentCDP
	clicks        <-chan string
	logs          string
	geometry      func(int, int, float64)
	frames        <-chan []byte
	retiredStatus *atomic.Bool
}

func newDocumentVideoOfferFixture(t *testing.T, discovery <-chan struct{}) documentVideoOfferFixture {
	t.Helper()
	logs := enableGatewayLogFile(t)
	d := &offerDocumentCDP{loader: "fixture-loader", discovery: discovery, paintChecks: make(chan string, 16)}
	clicks := make(chan string, 4)
	endpoint, geometry, _, watching, _ := newViewportCDPEndpointWithTraffic(t, false, nil, func(_ string, p map[string]json.RawMessage) (bool, string) {
		var kind string
		if err := json.Unmarshal(p["type"], &kind); err != nil {
			return false, err.Error()
		}
		select {
		case clicks <- kind:
		default:
			return false, "unexpected extra mouse input"
		}
		return false, ""
	}, nil, d)
	home := t.TempDir()
	h, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Tools.Browser.WebRTCEnabled = true
		cfg.Tools.Browser.CDPURL = endpoint
		cfg.Tools.Browser.StartPageURL = "about:blank"
		cfg.Tools.Browser.ExecPath = filepath.Join(home, "no-such-chrome-binary")
		cfg.Tools.Browser.ProfileDir = filepath.Join(home, "profile")
	})
	agentID := primaryChatAgent(al.GetRegistry()).ID
	mgr, outcome := al.BrowserManagerForAgent(context.Background(), agentID, "")
	require.Equal(t, agent.BrowserResolveOK, outcome)
	require.True(t, mgr.CaptureVideoCapability().Capable)
	t.Cleanup(func() { h.Wait(); mgr.Shutdown() })
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	viewer := dialBrowserTestWS(t, server)
	t.Cleanup(func() { _ = viewer.Close() })
	writeBrowserAuthFrame(t, viewer, "dev-token")
	require.NoError(t, viewer.WriteJSON(generated.BrowserAttachFrame{
		Type: string(generated.WsFrameTypeBrowserAttach), AgentId: agentID, SessionId: offerDocumentPanel,
	}))
	require.Equal(t, "attached", readBrowserStatusFrame(t, viewer, offerDocumentWait).State)
	select {
	case <-watching:
	case <-time.After(offerDocumentWait):
		t.Fatal("setup: the attached page watch did not reach frame discovery")
	}
	require.NoError(t, viewer.SetReadDeadline(time.Time{}))
	frames := make(chan []byte, 64)
	retiredStatus := new(atomic.Bool)
	done := make(chan struct{})
	quit := make(chan struct{})
	go func() {
		defer close(done)
		defer close(frames)
		for {
			_, raw, err := viewer.ReadMessage()
			if err != nil {
				return
			}
			if strings.Contains(string(raw), "The browser could not keep up with page changes") {
				retiredStatus.Store(true)
			}
			select {
			case frames <- raw:
			case <-quit:
				return
			}
		}
	}()
	t.Cleanup(func() { close(quit); _ = viewer.Close(); <-done })
	return documentVideoOfferFixture{manager: mgr, viewer: viewer, agentID: agentID, cdp: d, clicks: clicks, logs: logs, geometry: geometry, frames: frames, retiredStatus: retiredStatus}
}

func TestBrowserVideoOfferFollowsPageAfterDocumentWatchOverflow(t *testing.T) {
	t.Run("replaces_stopped_video", func(t *testing.T) {
		f := newDocumentVideoOfferFixture(t, nil)
		old, _ := f.registerFreshVideo(t)
		f.sendOffer(t, 16)
		f.confirmAnswer(t, old, 16)

		busy, resume := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		defer release()
		before := old.FrameState()
		var held atomic.Bool
		old.SetOnFrameState(func(state browser.CaptureFrameState) {
			if state.Generation > before.Generation && !state.Ready && held.CompareAndSwap(false, true) {
				close(busy)
				<-resume
			}
		})
		f.cdp.start(t, "busy-document")
		select {
		case <-busy:
		case <-time.After(offerDocumentWait):
			t.Fatal("setup: the watch did not block while publishing the first page change")
		}
		f.floodAndWaitAtReader(t)
		release()
		f.requireOverflow(t)
		old.Stop()
		select {
		case <-old.Done():
		default:
			t.Fatal("old video was not stopped before another offer")
		}
		fresh, recaptures := f.registerFreshVideo(t)
		require.NotEqual(t, before.CaptureID, fresh.FrameState().CaptureID)
		f.sendOffer(t, 17)
		f.confirmAnswer(t, fresh, 17)
		f.requirePageFollowed(t, fresh, recaptures)
	})

	t.Run("before_first_video", func(t *testing.T) {
		discovery := make(chan struct{})
		release := sync.OnceFunc(func() { close(discovery) })
		defer release()
		f := newDocumentVideoOfferFixture(t, discovery)
		require.Nil(t, f.manager.CaptureSessionForPanel(f.panel()), "fixture must overflow before any video capture exists")
		f.floodAndWaitAtReader(t)
		release()
		f.requireOverflow(t)
		require.Nil(t, f.manager.CaptureSessionForPanel(f.panel()), "giving up before video must not create a capture behind the offer")
		first, recaptures := f.registerFreshVideo(t)
		f.sendOffer(t, 17)
		f.confirmAnswer(t, first, 17)
		f.requirePageFollowed(t, first, recaptures)
	})
}

func TestBrowserVideoOfferConfirmsNewPageDuringMeasuredRecovery(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		beforeMeasuredChange bool
	}{
		{"page_before_measured_change", true},
		{"page_after_measured_change", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			discovery := make(chan struct{})
			releaseDiscovery := sync.OnceFunc(func() { close(discovery) })
			defer releaseDiscovery()
			f := newDocumentVideoOfferFixture(t, discovery)
			f.floodAndWaitAtReader(t)
			releaseDiscovery()
			f.requireOverflow(t)
			cs, recaptures := f.registerFreshVideo(t)
			initial := cs.FrameState()
			const width, height, offerID = 940, 660, 21
			f.geometry(width, height, 1)

			var measured browser.CaptureFrameState
			if tc.beforeMeasuredChange {
				hold := newCDPAnswerHold("Page.getLayoutMetrics")
				defer hold.Release()
				f.cdp.measurement.Store(hold)
				f.sendOffer(t, offerID)
				select {
				case <-hold.Arrived("Page.getLayoutMetrics"):
				case <-time.After(offerDocumentWait):
					t.Fatal("setup: the received offer did not reach the held geometry measurement")
				}
				f.beginOfferPage(t, "page-during-offer-measurement")
				require.False(t, cs.FrameState().Ready, "new page must take ownership while the offer measurement is still held")
				require.Empty(t, recaptures, "an offer cannot request its measured picture before its measurement returns")
				hold.Release()
			} else {
				f.sendOffer(t, offerID)
				select {
				case measured = <-recaptures:
				case <-time.After(offerDocumentWait):
					t.Fatal("setup: the offer did not request its measured picture")
				}
				require.Greater(t, measured.Generation, initial.Generation)
				require.Equal(t, width, measured.Width)
				require.Equal(t, height, measured.Height)
				f.beginOfferPage(t, "page-after-offer-measurement")
				require.False(t, cs.CommitFrameBoundary(measured.Generation, measured.TargetID, 65), "the superseded measured picture must not confirm after the page change starts")
				initial = measured
			}
			picture := f.finishPagePicture(t, cs, recaptures, initial, width, height)
			answer := f.confirmAnswer(t, cs, offerID)
			require.NotNil(t, answer.CaptureGeneration)
			require.Equal(t, int(picture.Generation), *answer.CaptureGeneration, "offer must be answered for the newest page's confirmed picture")
		})
	}
}

func (f documentVideoOfferFixture) beginOfferPage(t *testing.T, loader string) {
	t.Helper()
	f.cdp.start(t, loader)
	f.cdp.commit(t, loader)
	f.requirePaint(t, loader)
}

func (f documentVideoOfferFixture) floodAndWaitAtReader(t *testing.T) {
	t.Helper()
	tab, err := f.manager.Session(f.panel())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(tab)
	defer cancel()
	seen := make(chan struct{}, 1)
	err = chromedp.Listen(ctx, func(event any) {
		nav, ok := event.(*page.EventFrameStartedNavigating)
		if ok && nav.LoaderID == "queued-document-128" {
			select {
			case seen <- struct{}{}:
			default:
			}
		}
	})
	require.NoError(t, err)
	f.cdp.flood(t)
	select {
	case <-seen:
	case <-time.After(offerDocumentWait):
		t.Fatal("setup: the tab protocol reader did not receive the last flood event")
	}
}

func (f documentVideoOfferFixture) panel() string { return f.manager.PanelTabSetID(offerDocumentPanel) }

// Viewer signaling and the context-bound encoder transport use the same test
// boundaries as the existing offer and ingest tests, respectively.
type documentOfferRelay struct {
	handlerContextRelay
	ingest wireIngestRelay
}

func (r *documentOfferRelay) BeginIngestBinding(ctx context.Context) (uint64, error) {
	return r.ingest.BeginIngestBinding(ctx)
}

func (r *documentOfferRelay) HandleIngestOfferForBinding(ctx context.Context, binding, offer uint64, sdp string, generation uint64, target string) (string, error) {
	return r.ingest.HandleIngestOfferForBinding(ctx, binding, offer, sdp, generation, target)
}

func (f documentVideoOfferFixture) registerFreshVideo(t *testing.T) (*browser.CaptureSession, <-chan browser.CaptureFrameState) {
	t.Helper()
	relay := &documentOfferRelay{ingest: wireIngestRelay{entered: make(chan wireIngestOffer, 1)}}
	cs, err := browser.NewCaptureSessionWithDeps(nil, f.agentID, relay, fakeEncoderStarter(new(int32), nil), nil)
	require.NoError(t, err)
	// The supplied encoder has no manager. Preserve the normal Stop cleanup
	// of the registered capture identity without replacing the registry path.
	cs.SetOnStopped(func() { f.manager.ClearCaptureSession(cs) })
	t.Cleanup(cs.Stop)
	initial, err := cs.BeginFrameTransition("verified-target", 800, 600, 1)
	require.NoError(t, err)
	require.True(t, cs.CommitFrameBoundary(initial.Generation, initial.TargetID, 53), "fixture initial media boundary")
	recaptures := make(chan browser.CaptureFrameState, 12)
	_, _, err = cs.BindIngestRecaptureContext(context.Background(), func(string, *string, int, int, int) error { return nil }, func(_ context.Context, frame browser.CaptureFrameState, current func() bool) error {
		if !current() {
			return context.Canceled
		}
		select {
		case recaptures <- frame:
			return nil
		default:
			return fmt.Errorf("unexpected repeated page capture")
		}
	}, func() {})
	require.NoError(t, err)
	registered, err := f.manager.EnsureCaptureSessionForPanel(f.panel(), func() (*browser.CaptureSession, error) { return cs, nil })
	require.NoError(t, err)
	require.Same(t, cs, registered, "setup must register a distinct new feed")
	return cs, recaptures
}

func (f documentVideoOfferFixture) sendOffer(t *testing.T, offerID int) {
	t.Helper()
	require.NoError(t, f.viewer.WriteJSON(generated.BrowserWebRTCOfferFrame{
		Type: string(generated.WsFrameTypeBrowserWebrtcOffer), AgentId: f.agentID, SessionId: offerDocumentPanel,
		OfferId: &offerID, Sdp: "v=0\r\n",
	}))
}

func (f documentVideoOfferFixture) confirmAnswer(t *testing.T, cs *browser.CaptureSession, offerID int) generated.BrowserWebRTCAnswerFrame {
	t.Helper()
	deadline := time.After(offerDocumentWait)
	for {
		select {
		case raw, ok := <-f.frames:
			require.True(t, ok, "viewer disconnected before the offer answer")
			var state generated.BrowserWebRTCStateFrame
			require.NoError(t, json.Unmarshal(raw, &state))
			switch state.Type {
			case string(generated.WsFrameTypeBrowserWebrtcAnswer):
				var answer generated.BrowserWebRTCAnswerFrame
				require.NoError(t, json.Unmarshal(raw, &answer))
				require.NotNil(t, answer.OfferId)
				require.Equal(t, offerID, *answer.OfferId)
				require.NotNil(t, answer.CaptureId)
				require.Equal(t, cs.FrameState().CaptureID, *answer.CaptureId)
				require.NotEmpty(t, answer.Sdp)
				return answer
			case string(generated.WsFrameTypeBrowserWebrtcState):
				if state.Reason != nil {
					t.Fatalf("offer was refused: reason=%s", *state.Reason)
				}
			}
		case <-deadline:
			t.Fatal("new video offer received no successful answer")
		}
	}
}

func (f documentVideoOfferFixture) requireOverflow(t *testing.T) {
	t.Helper()
	// The fake browser uses real loopback I/O. Use actual status/log observations
	// to synchronize give-up, not a sleep or the assumption that a write drained.
	require.Eventually(t, func() bool {
		if f.retiredStatus.Load() {
			return true // The pre-repair branch exposes give-up only as a viewer message.
		}
		data, err := os.ReadFile(f.logs)
		if err != nil {
			return false
		}
		text := strings.ToLower(string(data))
		return strings.Contains(text, "could not keep up with page changes") || strings.Contains(text, "document watch") && strings.Contains(text, "overflow")
	}, offerDocumentWait, 10*time.Millisecond, "setup: page watch did not report give-up after the flood")
}

func (f documentVideoOfferFixture) requirePaint(t *testing.T, loader string) {
	t.Helper()
	deadline := time.After(offerDocumentWait)
	for {
		select {
		case painted := <-f.cdp.paintChecks:
			if painted == loader {
				return
			}
		case <-deadline:
			t.Fatalf("the server did not follow and check page %q after the new video offer", loader)
		}
	}
}

func (f documentVideoOfferFixture) finishPagePicture(t *testing.T, cs *browser.CaptureSession, recaptures <-chan browser.CaptureFrameState, initial browser.CaptureFrameState, width, height int) browser.CaptureFrameState {
	t.Helper()
	select {
	case requested := <-recaptures:
		require.Greater(t, requested.Generation, initial.Generation)
		require.Equal(t, initial.CaptureID, requested.CaptureID)
		require.Equal(t, initial.TargetID, requested.TargetID)
		require.Equal(t, width, requested.Width)
		require.Equal(t, height, requested.Height)
		require.True(t, cs.CommitFrameBoundary(requested.Generation, requested.TargetID, 77), "page check must leave no open change blocking the final picture")
		confirmed := cs.FrameState()
		require.True(t, confirmed.Ready)
		require.Equal(t, requested.Generation, confirmed.Generation)
		return confirmed
	case <-time.After(offerDocumentWait):
		t.Fatal("the checked page did not request its picture after the new video offer")
		return browser.CaptureFrameState{}
	}
}

func (f documentVideoOfferFixture) requireViewerPicture(t *testing.T, confirmed browser.CaptureFrameState) {
	t.Helper()
	deadline := time.After(offerDocumentWait)
	for {
		select {
		case raw, ok := <-f.frames:
			require.True(t, ok, "viewer disconnected before the confirmed picture notification")
			var health generated.BrowserVideoHealthFrame
			require.NoError(t, json.Unmarshal(raw, &health))
			if health.Type != string(generated.WsFrameTypeBrowserVideoHealth) || health.CaptureGeneration == nil || *health.CaptureGeneration != int(confirmed.Generation) || health.RtpTimestamp == nil {
				continue
			}
			require.NotNil(t, health.CaptureId)
			require.Equal(t, confirmed.CaptureID, *health.CaptureId)
			require.Equal(t, int(confirmed.Timestamp), *health.RtpTimestamp)
			return
		case <-deadline:
			t.Fatal("viewer did not receive confirmation of the newest page's picture")
		}
	}
}

func (f documentVideoOfferFixture) requirePageFollowed(t *testing.T, cs *browser.CaptureSession, recaptures <-chan browser.CaptureFrameState) {
	t.Helper()
	const loader = "after-video-offer"
	initial := cs.FrameState()
	f.cdp.start(t, loader)
	f.cdp.commit(t, loader)
	f.requirePaint(t, loader)
	picture := f.finishPagePicture(t, cs, recaptures, initial, 800, 600)
	f.requireViewerPicture(t, picture)
	x, y, button := 40.0, 40.0, "left"
	w, h := float64(picture.Width), float64(picture.Height)
	for _, kind := range []string{"mouse_down", "mouse_up"} {
		require.NoError(t, f.viewer.WriteJSON(generated.BrowserInputFrame{Type: "browser_input", Kind: kind, Button: &button, X: &x, Y: &y, CaptureWidth: &w, CaptureHeight: &h}))
	}
	for _, want := range []string{"mousePressed", "mouseReleased"} {
		select {
		case got := <-f.clicks:
			require.Equal(t, want, got)
		case <-time.After(offerDocumentWait):
			t.Fatalf("confirmed page did not receive %s", want)
		}
	}
}
