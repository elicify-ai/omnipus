// browser_webrtc_e2e_test.go — ADR-047 / wave-plan W2-C: the centerpiece
// integration test proving the FULL WebRTC signaling + media + input path
// end-to-end, IN-PROCESS, with NO Chrome involved:
//
//   - a REAL gateway browser-WS handler (BrowserWSHandler, /api/v1/browser/ws)
//   - a REAL capture-ingest WS handler (captureIngestWSHandler,
//     /api/v1/browser/capture-ingest), served on the SAME httptest server
//   - a REAL Pion-backed webrtc.Session (host-only ICE — Config.StunServer
//     is empty, per wave-plan decision 7)
//
// The only faked piece is the encoder-PAGE LAUNCH itself, via the
// browser.EncoderStarter seam CaptureSession exposes exactly for this
// purpose (see capture_session.go's doc comment on EncoderStarter and
// wave-plan W2-A's "fake webrtc.Session behind a narrow interface" note,
// which browser_webrtc_test.go already exploits for handler-level tests with
// a fakeRelay — this file goes one step further and fakes only the CHROME
// launch, keeping the relay 100% real). In place of driving real CDP, the
// starter spins up a goroutine that plays the encoder role with its OWN real
// Pion PeerConnection: it dials the real capture-ingest WS, sends
// browser_capture_hello, offers one video + one audio track, and applies the
// real answer — exactly what captureext/embedded/encoder.js does against a
// real Chrome tabCapture MediaStream. A second, fully independent Pion
// PeerConnection plays a real external-browser viewer, dialing the real
// browser WS and exercising the exact signaling browserWebRTC.ts performs
// (offer → answer, "input" data channel).
//
// Goroutine-safety note: EncoderStarter runs on the SERVER's own per-
// connection goroutine (BrowserWSHandler.readLoop, dispatching the viewer's
// browser_webrtc_offer) — NOT this test function's goroutine. Go's testing
// package requires t.FailNow (which require/assert call on failure) to run
// ONLY on the test's own goroutine, so every helper reachable from
// startE2EFakeEncoder returns plain errors instead of taking *testing.T; a
// startup failure there surfaces to THIS test's own goroutine as an ordinary
// browser_webrtc_state{available:false,reason:"error"} frame over the wire,
// which is asserted on normally. Similarly Session's own async ICE/DTLS
// teardown goroutines can outlive this test function, so logf never uses
// t.Logf (which panics if called post-test) — see e2eSafeLogf.
//
// Traces to: docs/internal/design/webrtc-build/wave-plan.md row W2-C;
// docs/internal/architecture/ADR-047-live-browser-webrtc.md D1/D3/D4/D6.
//
// RESOURCE RULE: run ONLY narrowly —
//
//	CGO_ENABLED=0 go test -tags goolm,stdjson -run '^TestWebRTCEndToEndInProcess$' -p 1 ./pkg/gateway/
//
// never the full gateway suite / ./....

package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"

	"github.com/gorilla/websocket"
	pion "github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// e2eWait bounds every blocking wait in this file (ICE gathering, WS reads,
// polling loops) — generous for a loopback-only exchange but bounded so a
// wedged connection fails the test instead of hanging the run.
const e2eWait = 20 * time.Second

// e2eSafeLogf mirrors pkg/tools/browser/webrtc's session_test.go safeLogf:
// Session's internal goroutines can fire log lines after this test function
// has already returned (t.Logf panics in that case), so this writes straight
// to stderr instead.
func e2eSafeLogf(name string) func(string, ...any) {
	return func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "["+name+"] "+format+"\n", args...)
	}
}

// ---------------------------------------------------------------------------
// Small Pion helpers. Two flavors of the same operations are needed: a
// *testing.T-based flavor (safe ONLY on this test function's own goroutine —
// used for the fake VIEWER, which the test drives directly) and a plain
// error-returning flavor (safe on ANY goroutine — used for the fake ENCODER,
// which runs inside the EncoderStarter callback on the server's own
// goroutine; see the file doc comment above).
// ---------------------------------------------------------------------------

func e2eNonTrickleOfferPlain(pc *pion.PeerConnection, timeout time.Duration) (string, error) {
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return "", fmt.Errorf("create offer: %w", err)
	}
	gatherComplete := pion.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		return "", fmt.Errorf("set local description: %w", err)
	}
	select {
	case <-gatherComplete:
	case <-time.After(timeout):
		return "", fmt.Errorf("ICE gathering did not complete within %s", timeout)
	}
	local := pc.LocalDescription()
	if local == nil {
		return "", fmt.Errorf("nil LocalDescription after gathering")
	}
	return local.SDP, nil
}

// e2eNonTrickleOffer is the *testing.T convenience wrapper — call ONLY from
// this test function's own goroutine (see file doc comment).
func e2eNonTrickleOffer(t *testing.T, pc *pion.PeerConnection) string {
	t.Helper()
	sdp, err := e2eNonTrickleOfferPlain(pc, e2eWait)
	require.NoError(t, err)
	return sdp
}

func e2eWaitCond(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// e2eDummyPayload stands in for an encoded VP8/Opus frame — packet FLOW is
// what this test verifies, not real decodability (mirrors session_test.go's
// identical rationale).
var e2eDummyPayload = []byte("w2c-e2e-fake-encoded-media-frame-payload-0123456789")

// e2ePumpSamples writes e2eDummyPayload to track at ~30fps until stop closes.
// Plain (no *testing.T) — safe to call from any goroutine.
func e2ePumpSamples(track *pion.TrackLocalStaticSample, stop <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(33 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				_ = track.WriteSample(media.Sample{Data: e2eDummyPayload, Duration: 33 * time.Millisecond})
			}
		}
	}()
}

// ---------------------------------------------------------------------------
// Fake encoder (plays the headless-Chrome tabCapture encoder page's role,
// over a REAL /api/v1/browser/capture-ingest WS connection). Every function
// on this path is plain-error-returning — see the file doc comment.
// ---------------------------------------------------------------------------

type e2eFakeEncoder struct {
	conn  *websocket.Conn
	pc    *pion.PeerConnection
	video *pion.TrackLocalStaticSample
	audio *pion.TrackLocalStaticSample

	// Startup history is complete before startE2EFakeEncoder returns and never changes afterwards.
	commands []string
}

// startE2EFakeEncoder dials ingestWSURL, performs
// hello → confirmed capture command → qualified offer → answer, and returns a ready
// e2eFakeEncoder with its PeerConnection's remote description already set.
// Call ONLY from a non-test goroutine (see file doc comment) — every failure
// is a returned error, never a t.Fatal/require call.
func startE2EFakeEncoder(ingestWSURL, tokenHex string) (enc *e2eFakeEncoder, err error) {
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	conn, resp, dialErr := dialer.Dial(ingestWSURL, nil)
	if resp != nil {
		resp.Body.Close()
	}
	if dialErr != nil {
		return nil, fmt.Errorf("dial capture-ingest WS %q: %w; commands=[]", ingestWSURL, dialErr)
	}
	defer func() {
		if err != nil {
			_ = conn.Close()
		}
	}()

	hello := generated.BrowserCaptureHelloFrame{
		Type:       string(generated.WsFrameTypeBrowserCaptureHello),
		Token:      tokenHex,
		ExtVersion: "1.0.0-e2e-test",
	}
	helloData, jsonErr := json.Marshal(hello)
	if jsonErr != nil {
		return nil, fmt.Errorf("marshal hello: %w; commands=[]", jsonErr)
	}
	if writeErr := conn.WriteMessage(websocket.TextMessage, helloData); writeErr != nil {
		return nil, fmt.Errorf("write hello: %w; commands=[]", writeErr)
	}

	enc = &e2eFakeEncoder{conn: conn}
	if startErr := enc.negotiateCapture(time.Now().Add(e2eWait)); startErr != nil {
		return nil, startErr
	}

	// Drain any further server->client frames (e.g. a browser_capture_control
	// {shutdown} pushed on teardown) so the connection never blocks a write;
	// this test never needs the fake encoder to ACT on a control frame.
	go func() {
		for {
			conn.SetReadDeadline(time.Now().Add(60 * time.Second))
			if _, _, readErr := conn.ReadMessage(); readErr != nil {
				return
			}
		}
	}()

	return enc, nil
}

// negotiateCapture shares one deadline across all controls, offers and reads.
// The recapture ceiling bounds runaway loops; errors list every control seen.
func (e *e2eFakeEncoder) negotiateCapture(deadline time.Time) (err error) {
	var recaptures, benignControls int
	// Twelve benign controls is a safety net, not a product rule.
	const benignControlLimit = 12
	var rejectedAnswer string
	defer func() {
		history := strings.Join(e.commands, "; ")
		if err != nil {
			if e.pc != nil {
				_ = e.pc.Close()
			}
			if rejectedAnswer != "" {
				err = fmt.Errorf("%w; %s", err, rejectedAnswer)
			}
			err = fmt.Errorf("%w; commands=[%s]", err, history)
			return
		}
		e2eSafeLogf("capture-ingest")("accepted capture answer; commands=[%s]", history)
	}()
	if err := e.conn.SetReadDeadline(deadline); err != nil {
		return fmt.Errorf("set capture-ingest read deadline: %w", err)
	}
	if err := e.conn.SetWriteDeadline(deadline); err != nil {
		return fmt.Errorf("set capture-ingest write deadline: %w", err)
	}

	var current generated.BrowserCaptureControlFrame
	offerID := 0
	for {
		if time.Until(deadline) <= 0 {
			return fmt.Errorf("no accepted capture answer: startup deadline exceeded")
		}
		_, data, readErr := e.conn.ReadMessage()
		if readErr != nil {
			return fmt.Errorf("no accepted capture answer: read capture-ingest frame: %w", readErr)
		}
		var frame generated.BrowserCaptureControlFrame
		decodeErr := json.Unmarshal(data, &frame)
		if frame.Type == string(generated.WsFrameTypeBrowserCaptureControl) {
			e.commands = append(e.commands, e2eCaptureCommandSummary(frame))
		}
		if decodeErr != nil {
			return fmt.Errorf("unmarshal capture-ingest frame: %w", decodeErr)
		}
		switch frame.Type {
		case string(generated.WsFrameTypeBrowserCaptureControl):
			switch frame.Action {
			case "set_bitrate", "adapt_reset":
				benignControls++
				if benignControls > benignControlLimit {
					return fmt.Errorf("benign control limit exceeded (%d > %d)", benignControls, benignControlLimit)
				}
				continue
			case "shutdown":
				return fmt.Errorf("capture shutdown during startup")
			case "recapture":
				recaptures++
				if recaptures > 3 {
					return fmt.Errorf("capture command limit exceeded (%d > 3)", recaptures)
				}
				if frame.CaptureGeneration == nil || *frame.CaptureGeneration <= 0 || *frame.CaptureGeneration > 9007199254740991 ||
					frame.TargetId == nil || *frame.TargetId == "" || frame.ExpectedWidth == nil || *frame.ExpectedWidth <= 0 ||
					frame.ExpectedHeight == nil || *frame.ExpectedHeight <= 0 || frame.CaptureScale == nil || *frame.CaptureScale <= 0 {
					return fmt.Errorf("capture command lacks confirmed identity or geometry")
				}
				if e.pc != nil && *frame.CaptureGeneration == *current.CaptureGeneration && *frame.TargetId == *current.TargetId {
					continue
				}
				if e.pc != nil {
					if err := e.pc.Close(); err != nil {
						return fmt.Errorf("close superseded capture peer: %w", err)
					}
				}
				current = frame
				offerID++
				if err := e.offerCapture(current, offerID, deadline); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unexpected capture control action %q", frame.Action)
			}
		case string(generated.WsFrameTypeBrowserCaptureAnswer):
			var answer generated.BrowserCaptureAnswerFrame
			if err := json.Unmarshal(data, &answer); err != nil {
				return fmt.Errorf("unmarshal browser_capture_answer: %w", err)
			}
			if e.pc == nil || answer.CaptureGeneration == nil || *answer.CaptureGeneration != *current.CaptureGeneration ||
				answer.TargetId == nil || *answer.TargetId != *current.TargetId || answer.OfferId == nil || *answer.OfferId != offerID {
				answerID := "<missing>"
				if answer.OfferId != nil {
					answerID = fmt.Sprint(*answer.OfferId)
				}
				rejectedAnswer = fmt.Sprintf("ignored mismatched capture answer: offer_id=%s %s", answerID,
					e2eCaptureIdentitySummary(answer.CaptureGeneration, answer.TargetId))
				continue
			}
			if answer.Sdp == "" {
				return fmt.Errorf("capture answer has empty SDP")
			}
			if err := e.pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer.Sdp}); err != nil {
				return fmt.Errorf("set remote description (capture answer): %w", err)
			}
			return nil
		case string(generated.WsFrameTypeError):
			var frame generated.ErrorFrame
			if err := json.Unmarshal(data, &frame); err != nil {
				return fmt.Errorf("unmarshal capture-ingest error: %w", err)
			}
			return fmt.Errorf("capture-ingest error: %s", frame.Message)
		default:
			return fmt.Errorf("unexpected capture-ingest frame type %q", frame.Type)
		}
	}
}

func e2eCaptureCommandSummary(command generated.BrowserCaptureControlFrame) string {
	return fmt.Sprintf("action=%s %s", command.Action, e2eCaptureIdentitySummary(command.CaptureGeneration, command.TargetId))
}

func e2eCaptureIdentitySummary(generation *int, target *string) string {
	generationText, targetText := "<missing>", "<missing>"
	if generation != nil {
		generationText = fmt.Sprint(*generation)
	}
	if target != nil {
		targetText = *target
	}
	return fmt.Sprintf("generation=%s target=%q", generationText, targetText)
}

func (e *e2eFakeEncoder) offerCapture(command generated.BrowserCaptureControlFrame, offerID int, deadline time.Time) error {
	pc, err := pion.NewPeerConnection(pion.Configuration{})
	if err != nil {
		return fmt.Errorf("new peer connection: %w", err)
	}
	e.pc = pc
	video, err := pion.NewTrackLocalStaticSample(
		pion.RTPCodecCapability{MimeType: pion.MimeTypeVP8}, "video", "w2c-e2e-encoder",
	)
	if err != nil {
		return fmt.Errorf("new video track: %w", err)
	}
	if _, addErr := pc.AddTrack(video); addErr != nil {
		return fmt.Errorf("add video track: %w", addErr)
	}
	audio, err := pion.NewTrackLocalStaticSample(
		pion.RTPCodecCapability{MimeType: pion.MimeTypeOpus}, "audio", "w2c-e2e-encoder",
	)
	if err != nil {
		return fmt.Errorf("new audio track: %w", err)
	}
	if _, addErr := pc.AddTrack(audio); addErr != nil {
		return fmt.Errorf("add audio track: %w", addErr)
	}
	e.video, e.audio = video, audio
	offerSDP, err := e2eNonTrickleOfferPlain(pc, time.Until(deadline))
	if err != nil {
		return fmt.Errorf("encoder-side offer: %w", err)
	}
	offerData, err := json.Marshal(generated.BrowserCaptureOfferFrame{
		Type: string(generated.WsFrameTypeBrowserCaptureOffer), Sdp: offerSDP,
		CaptureGeneration: command.CaptureGeneration, TargetId: command.TargetId, OfferId: &offerID,
	})
	if err != nil {
		return fmt.Errorf("marshal browser_capture_offer: %w", err)
	}
	if err := e.conn.WriteMessage(websocket.TextMessage, offerData); err != nil {
		return fmt.Errorf("write browser_capture_offer: %w", err)
	}
	return nil
}

func (e *e2eFakeEncoder) startPumping(stop <-chan struct{}) {
	e2ePumpSamples(e.video, stop)
	e2ePumpSamples(e.audio, stop)
}

func (e *e2eFakeEncoder) close() {
	_ = e.pc.Close()
	_ = e.conn.Close()
}

// ---------------------------------------------------------------------------
// Fake viewer (plays an external browser's role, over a REAL
// /api/v1/browser/ws connection). This side runs entirely on the test's own
// goroutine, so its helpers may use *testing.T directly.
// ---------------------------------------------------------------------------

type e2eFakeViewer struct {
	pc        *pion.PeerConnection
	videoPkts atomic.Int64
	audioPkts atomic.Int64
	inputDC   *pion.DataChannel
	dcOpen    chan struct{}
}

func newE2EFakeViewer(t *testing.T) *e2eFakeViewer {
	t.Helper()
	pc, err := pion.NewPeerConnection(pion.Configuration{})
	require.NoError(t, err)

	fv := &e2eFakeViewer{pc: pc, dcOpen: make(chan struct{})}

	recvonly := pion.RTPTransceiverInit{Direction: pion.RTPTransceiverDirectionRecvonly}
	_, err = pc.AddTransceiverFromKind(pion.RTPCodecTypeVideo, recvonly)
	require.NoError(t, err)
	_, err = pc.AddTransceiverFromKind(pion.RTPCodecTypeAudio, recvonly)
	require.NoError(t, err)

	pc.OnTrack(func(track *pion.TrackRemote, receiver *pion.RTPReceiver) {
		go func() {
			buf := make([]byte, 1500)
			for {
				if _, _, rtcpErr := receiver.Read(buf); rtcpErr != nil {
					return
				}
			}
		}()
		go func() {
			buf := make([]byte, 1500)
			for {
				_, _, readErr := track.Read(buf)
				if readErr != nil {
					return
				}
				switch track.Kind() {
				case pion.RTPCodecTypeVideo:
					fv.videoPkts.Add(1)
				case pion.RTPCodecTypeAudio:
					fv.audioPkts.Add(1)
				case pion.RTPCodecTypeUnknown:
					// Not video or audio; this fake viewer only counts the
					// two track kinds it exercises.
				}
			}
		}()
	})

	dc, err := pc.CreateDataChannel("input", nil)
	require.NoError(t, err)
	fv.inputDC = dc
	dc.OnOpen(func() { close(fv.dcOpen) })

	return fv
}

// ---------------------------------------------------------------------------
// The centerpiece test.
// ---------------------------------------------------------------------------

// TestWebRTCEndToEndInProcess proves the full signaling + media + input path
// end-to-end with no Chrome: a real gateway browser-WS handler and a real
// capture-ingest handler on one httptest server, a real Pion relay Session,
// a faked-only-at-the-CDP-launch-boundary encoder, and a real Pion viewer.
//
// Assertions (wave-plan W2-C):
//
//	(a) RTP packets arrive on BOTH viewer tracks, with count growth over ~2s.
//	(b) A browser_webrtc_state frame with available:true (and active:true)
//	    arrives.
//	(c) Sending a BrowserInputFrame JSON on the viewer's "input" data channel
//	    is refused before the Live layer — observed at the deepest seam reachable
//	    without a real attached Chrome tab (see the sink wrapper below); the
//	    frame→LiveInput conversion itself is already covered by
//	    TestBrowserInputFrameToLiveInput_TableParity (browser_webrtc_test.go).
//	(d) Viewer detach decrements the capture session's viewer refcount
//	    (asserted via the exported ViewerCount() state — the grace-STOP
//	    TIMER firing itself is already covered, with a shrunk grace period,
//	    by TestCaptureSession_RemoveViewer_GraceStopFiresAfterTimer in
//	    pkg/tools/browser/capture_session_test.go; captureGracePeriod is
//	    unexported and this test lives in a different package).
func TestWebRTCEndToEndInProcess(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		// chrome-for-testing publishes no linux/arm64 build (installer.go's
		// cftPlatform errors before findInstalledBuild ever inspects the
		// fake binary this test plants below), so ClassifyVideoCapability
		// can never report Capable=true on linux/arm64 either — confirmed
		// by the Cross-Platform CI matrix (ubuntu-24.04-arm, arm64) failing
		// "capability gate must report Capable=true" here.
		t.Skip("ClassifyVideoCapability only ever reports Capable=true on linux/amd64")
	}

	// Reserve a real TCP listener FIRST so cfg.Gateway.Port (which
	// handleWebRTCOffer uses verbatim to build the loopback ingest URL,
	// ws://127.0.0.1:<port>/api/v1/browser/capture-ingest) matches the
	// ACTUAL port this test's httptest server ends up bound to — the fake
	// encoder dials the URL the PRODUCTION code computes, unmodified.
	lst, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	tcpAddr, tcpAddrOk := lst.Addr().(*net.TCPAddr)
	require.True(t, tcpAddrOk, "listener address must be a *net.TCPAddr")
	port := tcpAddr.Port

	tmpDir := t.TempDir()
	handler, al := newMeasuredBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Gateway.Port = port
		cfg.Tools.Browser.WebRTCEnabled = true
		cfg.Tools.Browser.ProfileDir = filepath.Join(tmpDir, "browser-profile")
		// WebRTCStunServer left "" — host-only ICE (ADR-047 D3 / wave-plan
		// decision 7), matching the task's explicit requirement.
	})
	t.Cleanup(handler.Wait)

	defaultAgent := primaryChatAgent(al.GetRegistry())
	require.NotNil(t, defaultAgent)
	mgr, outcome := al.BrowserManagerForAgent(context.Background(), defaultAgent.ID, "")
	require.Equal(t, agent.BrowserResolveOK, outcome)

	// Plant a fake, non-functional "chrome" binary at the exact path
	// ClassifyVideoCapability/findInstalledBuild look for, so the capability
	// gate in handleWebRTCOffer reports Capable=true — same technique as
	// TestHandleWebRTCOffer_CapableButLaunchFails. It is NEVER executed:
	// capture start is fully faked via the EncoderStarter seam below, which
	// never shells out to it.
	installRoot := mgr.InstallRoot()
	fakeBinDir := filepath.Join(installRoot, "fake-version", "chrome-linux64")
	require.NoError(t, os.MkdirAll(fakeBinDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(fakeBinDir, "chrome"), []byte("#!/bin/sh\nexit 1\n"), 0o755))
	require.True(t, browser.ClassifyVideoCapability(installRoot).Capable, "capability gate must report Capable=true")

	ingestHandler := newCaptureIngestWSHandler(al, handler.captures)
	t.Cleanup(ingestHandler.Wait)

	mux := http.NewServeMux()
	mux.Handle("/api/v1/browser/ws", handler)
	mux.Handle("/api/v1/browser/capture-ingest", ingestHandler)

	srv := httptest.NewUnstartedServer(mux)
	require.NoError(t, srv.Listener.Close())
	srv.Listener = lst
	srv.Start()
	t.Cleanup(srv.Close)

	// --- Real relay Session (Pion, host-only ICE) + FAKE encoder launch via
	// the EncoderStarter seam ---
	var encMu sync.Mutex
	var encState struct {
		enc          *e2eFakeEncoder
		mintedToken  string
		ingestURL    string
		stunServer   string
		starterCalls int
	}
	pumpStop := make(chan struct{})
	t.Cleanup(func() { close(pumpStop) })

	fakeStarter := browser.EncoderStarter(
		func(
			_ context.Context,
			_ *browser.BrowserManager,
			_, tokenHex, ingestURL, stunServer string,
		) (context.Context, context.CancelFunc, error) {
			encMu.Lock()
			encState.starterCalls++
			encState.mintedToken = tokenHex
			encState.ingestURL = ingestURL
			encState.stunServer = stunServer
			encMu.Unlock()

			enc, startErr := startE2EFakeEncoder(ingestURL, tokenHex)
			if startErr != nil {
				return nil, nil, fmt.Errorf("e2e fake encoder: %w", startErr)
			}
			enc.startPumping(pumpStop)

			encMu.Lock()
			encState.enc = enc
			encMu.Unlock()

			tabCtx, cancel := context.WithCancel(context.Background())
			return tabCtx, cancel, nil
		},
	)

	// This counter proves DC transport reaches the real contextual sink.
	// It does not establish successful page input or decoded video/audio.
	var dcFramesObserved, inputDispatches atomic.Int32
	realSink := newWebRTCContextInputSinkWithDispatch(al.GetConfig().Gateway.ValidateInbound,
		func(ctx context.Context, manager *browser.BrowserManager, panel, viewer string, input browser.LiveInput) error {
			inputDispatches.Add(1)
			return manager.Live().InputContext(ctx, panel, viewer, input)
		})
	sink := webrtc.ContextInputSink(func(source context.Context, viewerID string, raw []byte) {
		realSink(source, viewerID, raw)
		dcFramesObserved.Add(1)
	})

	relay := webrtc.NewSessionWithContextInput(webrtc.Config{StunServer: ""}, sink, e2eSafeLogf(t.Name()))

	cs, err := browser.NewCaptureSessionWithDeps(nil, defaultAgent.ID, relay, fakeStarter, e2eSafeLogf(t.Name()))
	require.NoError(t, err)
	_, err = cs.BeginFrameTransition("verified-target", 800, 600, 1)
	require.NoError(t, err)
	t.Cleanup(cs.Stop) // idempotent safety net; the test also calls Stop explicitly below

	var onStoppedCalls atomic.Int32
	cs.SetOnStopped(func() {
		handler.captures.removeIfCurrent(mgr.BrowsingKey().String(), cs)
		onStoppedCalls.Add(1)
	})

	// Seed the exact panel capture and workspace registry used by the real offer and ingest routes.
	_, err = mgr.EnsureCaptureSessionForPanel(mgr.PanelTabSetID("e2e-session"), func() (*browser.CaptureSession, error) { return cs, nil })
	require.NoError(t, err)
	handler.captures.set(mgr.BrowsingKey().String(), cs)

	// --- FAKE VIEWER: real WS connection + real recvonly Pion PC + "input" DC ---
	viewerConn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = viewerConn.Close() })
	writeBrowserAuthFrame(t, viewerConn, "dev-token")
	require.NoError(t, viewerConn.WriteJSON(generated.BrowserAttachFrame{Type: "browser_attach", AgentId: defaultAgent.ID, SessionId: "e2e-session"}))
	require.Equal(t, "attached", readBrowserStatusFrame(t, viewerConn, e2eWait).State)
	require.NoError(t, mgr.Live().RefreshCaptureFrameContext(context.Background(), mgr.PanelTabSetID("e2e-session"), cs))

	viewer := newE2EFakeViewer(t)
	t.Cleanup(func() { _ = viewer.pc.Close() })

	offerV := e2eNonTrickleOffer(t, viewer.pc)
	offerID := 7
	offerFrame := generated.BrowserWebRTCOfferFrame{
		OfferId:   &offerID,
		Type:      string(generated.WsFrameTypeBrowserWebrtcOffer),
		AgentId:   defaultAgent.ID,
		Sdp:       offerV,
		SessionId: "e2e-session",
	}
	offerData, err := json.Marshal(offerFrame)
	require.NoError(t, err)
	require.NoError(t, viewerConn.WriteMessage(websocket.TextMessage, offerData))

	// Read this offer's qualified answer; attachment availability may interleave.
	firstData := readE2EOfferResponse(t, viewerConn, string(generated.WsFrameTypeBrowserWebrtcAnswer))
	var answerFrame generated.BrowserWebRTCAnswerFrame
	require.NoError(t, json.Unmarshal(firstData, &answerFrame))
	require.NotEmpty(t, answerFrame.Sdp)

	// (b) browser_webrtc_state{available:true, active:true} follows.
	stateData := readE2EOfferResponse(t, viewerConn, string(generated.WsFrameTypeBrowserWebrtcState))
	var stateFrame webrtcStateFrameDecoder
	require.NoError(t, json.Unmarshal(stateData, &stateFrame))
	require.Equal(t, string(generated.WsFrameTypeBrowserWebrtcState), stateFrame.Type)
	require.True(t, stateFrame.Available, "browser_webrtc_state.available must be true on a successful offer")
	require.NotNil(t, stateFrame.Active)
	require.True(t, *stateFrame.Active, "browser_webrtc_state.active must be true once the viewer PC is up")

	encMu.Lock()
	starterCalls := encState.starterCalls
	mintedToken := encState.mintedToken
	ingestURL := encState.ingestURL
	stunServer := encState.stunServer
	encMu.Unlock()
	require.Equal(t, 1, starterCalls, "EncoderStarter must be invoked exactly once (one active stream per agent)")
	require.Equal(
		t,
		cs.TokenHex(),
		mintedToken,
		"EncoderStarter must receive the SAME token ValidateToken checks against",
	)
	require.Contains(t, ingestURL, fmt.Sprintf(":%d/api/v1/browser/capture-ingest", port),
		"EncoderStarter must receive the production-computed ingest URL, pointed at THIS test's own listener")
	require.Empty(
		t,
		stunServer,
		"EncoderStarter must receive an EMPTY stunServer: the encoder page is the gateway's own "+
			"headless Chrome dialling ws://127.0.0.1, so tools.browser.webrtc_stun_server governs "+
			"the VIEWER leg only (NewCaptureSession pins this to \"\" — see the measured cost there)",
	)

	e2eSetAnswer := func(pc *pion.PeerConnection, sdp string) {
		require.NoError(t, pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: sdp}))
	}
	e2eSetAnswer(viewer.pc, answerFrame.Sdp)

	// (a) RTP packets arrive on BOTH viewer tracks, with count growth over ~2s.
	e2eWaitCond(t, e2eWait, "viewer to receive initial video RTP", func() bool { return viewer.videoPkts.Load() > 0 })
	e2eWaitCond(t, e2eWait, "viewer to receive initial audio RTP", func() bool { return viewer.audioPkts.Load() > 0 })

	videoAtT0 := viewer.videoPkts.Load()
	audioAtT0 := viewer.audioPkts.Load()
	time.Sleep(2 * time.Second)
	videoAtT2 := viewer.videoPkts.Load()
	audioAtT2 := viewer.audioPkts.Load()

	require.Greaterf(
		t,
		videoAtT2,
		videoAtT0,
		"video packet count must grow over ~2s (got %d -> %d)",
		videoAtT0,
		videoAtT2,
	)
	require.Greaterf(
		t,
		audioAtT2,
		audioAtT0,
		"audio packet count must grow over ~2s (got %d -> %d)",
		audioAtT0,
		audioAtT2,
	)
	t.Logf("OBSERVED packet growth over 2s: video %d -> %d, audio %d -> %d", videoAtT0, videoAtT2, audioAtT0, audioAtT2)

	stats := cs.Stats()
	require.True(t, stats.HasAudio, "relay Stats() must report HasAudio=true once the audio track has attached")
	t.Logf("OBSERVED relay Stats(): %+v", stats)

	// (c) Legacy media DC delivery completes, but its sink refuses dispatch.
	select {
	case <-viewer.dcOpen:
	case <-time.After(e2eWait):
		t.Fatal("input data channel did not open")
	}

	x, y := 42.0, 84.0
	inputFrame := generated.BrowserInputFrame{
		Type: "browser_input",
		Kind: "mouse_move",
		X:    &x,
		Y:    &y,
	}
	inputData, err := json.Marshal(inputFrame)
	require.NoError(t, err)
	require.NoError(t, viewer.inputDC.SendText(string(inputData)))

	e2eWaitCond(t, e2eWait, "DC input frame to reach the production InputSink (contextual input sink)", func() bool {
		return dcFramesObserved.Load() > 0
	})
	t.Logf(
		"OBSERVED %d media data-channel frame(s) reach the contextual sink and are refused before dispatch",
		dcFramesObserved.Load(),
	)

	require.Zero(t, inputDispatches.Load(), "mandatory dedicated input must refuse legacy media DC gestures")

	// (d) viewer detach decrements the capture session's refcount.
	require.Equal(t, 1, cs.ViewerCount(), "exactly one WebRTC viewer must be attached before detach")
	require.NoError(t, viewerConn.Close())

	e2eWaitCond(t, e2eWait, "capture session viewer count to drop to 0 after viewer detach", func() bool {
		return cs.ViewerCount() == 0
	})
	t.Logf("OBSERVED ViewerCount() dropped to 0 after viewer WS close (detachWebRTCViewer -> RemoveViewer)")

	// Explicit, deterministic teardown (rather than relying on the ~30s grace
	// timer RemoveViewer armed above) — also proves SetOnStopped/registry
	// cleanup fire in this full integration context (existing unit coverage
	// for that wiring uses a fakeRelay, not a real Session+real connections).
	cs.Stop()
	e2eWaitCond(t, e2eWait, "SetOnStopped callback to fire exactly once", func() bool {
		return onStoppedCalls.Load() == 1
	})
	gotID, gotCS := handler.captures.findByToken(mintedToken)
	require.Empty(t, gotID, "captureRegistry must no longer resolve the stopped session's token")
	require.Nil(t, gotCS)

	encMu.Lock()
	enc := encState.enc
	encMu.Unlock()
	if enc != nil {
		enc.close()
	}
}

// e2eOfferResponseFrame is the subset of a browser websocket frame
// readE2EOfferResponse needs. ReasonDetail is the existing
// browser_webrtc_state.reason_detail wire field: handleWebRTCOffer's sendState
// already fills it from the underlying error via webrtcReasonDetail. This is
// not a new product field.
type e2eOfferResponseFrame struct {
	Type         string `json:"type"`
	OfferID      int    `json:"offer_id"`
	Available    bool   `json:"available"`
	Active       bool   `json:"active"`
	Reason       string `json:"reason"`
	ReasonDetail string `json:"reason_detail"`
}

// e2eOfferFailureText names the closed reason and, when the frame carries it,
// the underlying error already sent as reason_detail. An empty detail is
// reported as absent rather than invented. available distinguishes a start
// failure (false) from an offer failure (true) without a product change.
func e2eOfferFailureText(reason, detail string, available bool) string {
	if detail == "" {
		return fmt.Sprintf("offer failed: %s (reason_detail absent, available=%t)", reason, available)
	}
	return fmt.Sprintf("offer failed: %s: %s (available=%t)", reason, detail, available)
}

// readE2EOfferResponse permits attachment health and availability to interleave,
// while preserving explicit failure detection and the request's positive ID.
// A browser_webrtc_state frame with a reason fails the test and names
// reason_detail, which is the underlying error the handler already sends.
func readE2EOfferResponse(t *testing.T, conn *websocket.Conn, want string) []byte {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(e2eWait)))
	for {
		_, data, err := conn.ReadMessage()
		require.NoError(t, err)
		var frame e2eOfferResponseFrame
		require.NoError(t, json.Unmarshal(data, &frame))
		switch frame.Type {
		case "browser_webrtc_answer":
			if frame.Type == want && frame.OfferID == 7 {
				return data
			}
		case "browser_webrtc_state":
			if frame.Reason != "" {
				t.Fatalf("%s", e2eOfferFailureText(frame.Reason, frame.ReasonDetail, frame.Available))
			}
			// State frames carry no offer ID. Initial attach availability is inactive.
			if frame.Type == want && frame.Available && frame.Active {
				return data
			}
		}
	}
}

// TestReadE2EOfferResponseNamesReasonDetail proves readE2EOfferResponse puts
// the existing reason_detail wire field into its failure message. The child
// process is the real reader: t.Fatalf cannot be intercepted in-process.
// Each case asserts the exact formatted line, so a raw-frame dump cannot pass.
func TestReadE2EOfferResponseNamesReasonDetail(t *testing.T) {
	const detail = "capture session: stopped while starting"
	cases := []struct {
		name      string
		available bool
		detail    string
		want      string
	}{
		{
			name:      "available_false",
			available: false,
			detail:    detail,
			want:      "offer failed: error: " + detail + " (available=false)",
		},
		{
			name:      "available_true",
			available: true,
			detail:    detail,
			want:      "offer failed: error: " + detail + " (available=true)",
		},
		{
			name:      "reason_detail_absent",
			available: false,
			want:      "offer failed: error (reason_detail absent, available=false)",
		},
	}

	if os.Getenv("E2E_OFFER_FAIL_CHILD") != "1" {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestReadE2EOfferResponseNamesReasonDetail$", "-test.count=1", "-test.v")
				cmd.Env = append(os.Environ(),
					"E2E_OFFER_FAIL_CHILD=1",
					"E2E_OFFER_FAIL_AVAILABLE="+fmt.Sprintf("%t", tc.available),
					"E2E_OFFER_FAIL_DETAIL="+tc.detail,
				)
				out, err := cmd.CombinedOutput()
				require.Error(t, err, "child must fail on a reason=error state frame; output:\n%s", out)
				require.Contains(t, string(out), tc.want)
			})
		}
		return
	}

	available := os.Getenv("E2E_OFFER_FAIL_AVAILABLE") == "true"
	detailEnv := os.Getenv("E2E_OFFER_FAIL_DETAIL")
	body := map[string]any{
		"type":      "browser_webrtc_state",
		"available": available,
		"reason":    "error",
	}
	if detailEnv != "" {
		body["reason_detail"] = detailEnv
	}
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, upgradeErr := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
		if upgradeErr != nil {
			return
		}
		defer conn.Close()
		if writeErr := conn.WriteMessage(websocket.TextMessage, payload); writeErr != nil {
			panic(writeErr)
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, resp, dialErr := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil {
		resp.Body.Close()
	}
	require.NoError(t, dialErr)
	defer conn.Close()
	readE2EOfferResponse(t, conn, string(generated.WsFrameTypeBrowserWebrtcAnswer))
	t.Fatal("readE2EOfferResponse returned on an error state frame")
}
