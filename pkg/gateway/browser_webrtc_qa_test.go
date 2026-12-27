//go:build !cgo

// browser_webrtc_qa_test.go — QA wave additions closing coverage gaps NOT
// exercised by TestWebRTCEndToEndInProcess (browser_webrtc_e2e_test.go):
//
//   - input round-trip LATENCY end to end (that file only proves "a frame
//     eventually arrived", never how long that took);
//   - exact PAYLOAD INTEGRITY (that file's own doc comment says assertion
//     (c) is "observed at the deepest seam reachable... "; it counts
//     dcFramesObserved > 0 but never checks the payload sent is the payload
//     received).
//
// Reuses the SAME in-process, no-Chrome harness pattern
// TestWebRTCEndToEndInProcess established (real gateway browser-WS handler +
// real capture-ingest handler + real Pion relay Session + a
// fake-only-the-CDP-launch encoder + a real Pion viewer), and every
// package-level helper that file defines (e2eWait, e2eSafeLogf,
// e2eNonTrickleOffer, e2eWaitCond, startE2EFakeEncoder, e2eFakeEncoder,
// newE2EFakeViewer, e2eFakeViewer, wsTypeOnly, webrtcStateFrameDecoder) and
// browser_ws_test.go defines (newBrowserWSTestHandler, dialBrowserTestWS,
// writeBrowserAuthFrame) rather than re-deriving them. The ORIGINAL
// TestWebRTCEndToEndInProcess function is left completely untouched by this
// file — everything here is additive.
//
// Traces to: QA wave task "TDD WAVE — live-browser WebRTC video feature"
// item 1 ("Input round-trip latency + payload integrity"); ADR-047 FR-A2 /
// Q4 spike (docs/internal/architecture/ADR-047-live-browser-webrtc.md lines
// 41, 54).
//
// RESOURCE RULE: run ONLY narrowly, one test at a time —
//
//	CGO_ENABLED=0 go test -tags goolm,stdjson -run '^TestWebRTCInputRoundTrip_LatencyAndPayloadIntegrity$' -p 1 ./pkg/gateway/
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
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"

	"github.com/gorilla/websocket"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// qaInputHarness bundles the handles a QA input test needs once the fake
// viewer's "input" data channel has opened and is ready to send on.
type qaInputHarness struct {
	viewerConn *websocket.Conn
	viewer     *e2eFakeViewer
	cs         *browser.CaptureSession
}

// newQAInputHarness stands up the SAME real-signaling / real-relay /
// fake-CDP-launch-only topology TestWebRTCEndToEndInProcess uses, wires
// dcRecorder ALONGSIDE (never instead of) the REAL production
// newWebRTCContextInputSink — exactly as TestWebRTCEndToEndInProcess
// wraps it for its own dcFramesObserved counter — and returns only once the
// viewer's "input" data channel has opened. dcRecorder may be nil.
func newQAInputHarness(t *testing.T, dcRecorder func(viewerID string, raw []byte)) *qaInputHarness {
	t.Helper()

	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		// chrome-for-testing publishes no linux/arm64 build (installer.go's
		// cftPlatform errors before findInstalledBuild ever inspects the
		// fake binary this test plants below), so ClassifyVideoCapability
		// can never report Capable=true on linux/arm64 either — confirmed
		// by the Cross-Platform CI matrix (ubuntu-24.04-arm, arm64) failing
		// "capability gate must report Capable=true" here.
		t.Skip("ClassifyVideoCapability only ever reports Capable=true on linux/amd64")
	}

	// Reserve a real TCP listener FIRST so cfg.Gateway.Port matches the
	// ACTUAL port this test's httptest server binds to — see
	// TestWebRTCEndToEndInProcess's identical comment for why.
	lst, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr, ok := lst.Addr().(*net.TCPAddr)
	require.Truef(t, ok, "listener address is %T, want *net.TCPAddr", lst.Addr())
	port := addr.Port

	tmpDir := t.TempDir()
	handler, al := newMeasuredBrowserWSTestHandler(t, func(cfg *config.Config) {
		cfg.Gateway.Port = port
		cfg.Tools.Browser.WebRTCEnabled = true
		cfg.Tools.Browser.ProfileDir = filepath.Join(tmpDir, "browser-profile")
	})
	t.Cleanup(handler.Wait)

	defaultAgent := primaryChatAgent(al.GetRegistry())
	require.NotNil(t, defaultAgent)
	mgr, outcome := al.BrowserManagerForAgent(context.Background(), defaultAgent.ID, "")
	require.Equal(t, agent.BrowserResolveOK, outcome)

	// Plant a fake, non-functional "chrome" binary so the capability gate in
	// handleWebRTCOffer reports Capable=true — it is NEVER executed: capture
	// start is fully faked via the EncoderStarter seam below.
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

	pumpStop := make(chan struct{})
	t.Cleanup(func() { close(pumpStop) })

	fakeStarter := browser.EncoderStarter(
		func(
			_ context.Context,
			_ *browser.BrowserManager,
			_, tokenHex, ingestURL, _ string,
		) (context.Context, context.CancelFunc, error) {
			enc, startErr := startE2EFakeEncoder(ingestURL, tokenHex)
			if startErr != nil {
				return nil, nil, fmt.Errorf("qa fake encoder: %w", startErr)
			}
			enc.startPumping(pumpStop)
			tabCtx, cancel := context.WithCancel(context.Background())
			return tabCtx, cancel, nil
		},
	)

	// Retain payloads alongside the real contextual sink. This measures
	// transport delivery, not page dispatch success or decoded media.
	realSink := newWebRTCContextInputSink(al.GetConfig().Gateway.ValidateInbound)
	sink := webrtc.ContextInputSink(func(source context.Context, viewerID string, raw []byte) {
		realSink(source, viewerID, raw)
		if dcRecorder != nil {
			dcRecorder(viewerID, raw)
		}
	})

	relay := webrtc.NewSessionWithContextInput(webrtc.Config{StunServer: ""}, sink, e2eSafeLogf(t.Name()))

	cs, err := browser.NewCaptureSessionWithDeps(nil, defaultAgent.ID, relay, fakeStarter, e2eSafeLogf(t.Name()))
	require.NoError(t, err)
	_, err = cs.BeginFrameTransition("verified-target", 800, 600, 1)
	require.NoError(t, err)
	t.Cleanup(cs.Stop)
	cs.SetOnStopped(func() { handler.captures.removeIfCurrent(mgr.BrowsingKey().String(), cs) })

	_, err = mgr.EnsureCaptureSessionForPanel(mgr.PanelTabSetID("qa-input-session"), func() (*browser.CaptureSession, error) { return cs, nil })
	require.NoError(t, err)
	handler.captures.set(mgr.BrowsingKey().String(), cs)

	viewerConn := dialBrowserTestWS(t, srv)
	t.Cleanup(func() { _ = viewerConn.Close() })
	writeBrowserAuthFrame(t, viewerConn, "dev-token")
	require.NoError(t, viewerConn.WriteJSON(generated.BrowserAttachFrame{Type: "browser_attach", AgentId: defaultAgent.ID, SessionId: "qa-input-session"}))
	require.Equal(t, "attached", readBrowserStatusFrame(t, viewerConn, e2eWait).State)
	require.NoError(t, mgr.Live().RefreshCaptureFrameContext(context.Background(), mgr.PanelTabSetID("qa-input-session"), cs))

	viewer := newE2EFakeViewer(t)
	t.Cleanup(func() { _ = viewer.pc.Close() })

	offerV := e2eNonTrickleOffer(t, viewer.pc)
	offerID := 7
	offerFrame := generated.BrowserWebRTCOfferFrame{
		OfferId:   &offerID,
		Type:      string(generated.WsFrameTypeBrowserWebrtcOffer),
		AgentId:   defaultAgent.ID,
		Sdp:       offerV,
		SessionId: "qa-input-session",
	}
	offerData, err := json.Marshal(offerFrame)
	require.NoError(t, err)
	require.NoError(t, viewerConn.WriteMessage(websocket.TextMessage, offerData))

	firstData := readE2EOfferResponse(t, viewerConn, string(generated.WsFrameTypeBrowserWebrtcAnswer))
	var answerFrame generated.BrowserWebRTCAnswerFrame
	require.NoError(t, json.Unmarshal(firstData, &answerFrame))
	require.NotEmpty(t, answerFrame.Sdp)

	stateData := readE2EOfferResponse(t, viewerConn, string(generated.WsFrameTypeBrowserWebrtcState))
	var stateFrame webrtcStateFrameDecoder
	require.NoError(t, json.Unmarshal(stateData, &stateFrame))
	require.Equal(t, string(generated.WsFrameTypeBrowserWebrtcState), stateFrame.Type)
	require.True(t, stateFrame.Available, "browser_webrtc_state.available must be true on a successful offer")

	require.NoError(
		t,
		viewer.pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answerFrame.Sdp}),
	)

	select {
	case <-viewer.dcOpen:
	case <-time.After(e2eWait):
		t.Fatal("input data channel did not open")
	}

	return &qaInputHarness{viewerConn: viewerConn, viewer: viewer, cs: cs}
}

// testInputDispatchBudget bounds the elapsed time between a viewer sending a
// browser_input frame on the "input" data channel and that EXACT frame
// reaching the production contextual input sink (real DC transport ->
// inputQueueCapacity queue -> single worker -> JSON parse ->
// browserInputFrameToLiveInput -> mgr.Live().InputContext dispatch).
//
// Evidence for the value: ADR-047's Q4 spike measured REAL CDP round trips
// (browser -> gateway -> real Chrome DevTools Protocol -> back) under a 30s /
// ~2200-event stress run at p50 10.9ms / p95 21.0ms / max 88.4ms
// (docs/internal/architecture/ADR-047-live-browser-webrtc.md line 54). This
// test's path does NOT include a real CDP call at all — there is no
// attached live view / no real Chrome tab in this harness, so
// mgr.Live().InputContext returns a benign "not attached" error almost immediately
// (see browser.IsBenignLiveInputError) — meaning this test measures a
// STRICT SUBSET of the real production path (DC transport + queue/worker
// handoff + JSON decode + conversion, minus the CDP call itself), which
// should complete far faster than the real-CDP numbers above.
//
// 300ms is chosen as roughly 3.4x the real-CDP OBSERVED MAX (88.4ms) —
// generous enough to absorb scheduler jitter on this pod's shared,
// resource-constrained CPUs (2-4 vCPUs per CLAUDE.md) without flaking on a
// loaded box, while still tight enough to catch a genuine regression:
// anything pushing this in-process, no-CDP dispatch into the hundreds of
// milliseconds would indicate a real stall (lock contention, an
// accidentally-introduced blocking call, or a broken non-blocking guarantee
// in the queue/worker path) rather than ordinary scheduling noise.
const testInputDispatchBudget = 300 * time.Millisecond

// Exercise the real dedicated channel, binary decode, and the actual Chrome
// command payload at the CDP edge. Two distinct inputs guard against an echo
// or hard-coded delivery, with the original 300 ms dispatch threshold.
func TestWebRTCInputRoundTrip_LatencyAndPayloadIntegrity(t *testing.T) {
	type dispatched struct {
		method string
		params map[string]json.RawMessage
		at     time.Time
	}
	commands := make(chan dispatched, 4)
	c := openGatewayInputClient(t, func(method string, params map[string]json.RawMessage) (bool, string) {
		commands <- dispatched{method, params, time.Now()}
		return false, ""
	})
	for _, tc := range []struct {
		method, raw string
		want        map[string]any
	}{
		{"Input.dispatchMouseEvent", `{"kind":"mouse_down","button":"left","x":123.5,"y":19.25,"capture_width":800,"capture_height":600,"modifiers":9}`,
			map[string]any{"type": "mousePressed", "button": "left", "x": 123.5, "y": 19.25, "modifiers": float64(9)}},
		{"Input.dispatchKeyEvent", `{"kind":"key_down","key":"ArrowLeft","code":"ArrowLeft","key_code":37}`,
			map[string]any{"type": "rawKeyDown", "key": "ArrowLeft", "code": "ArrowLeft", "windowsVirtualKeyCode": float64(37)}},
	} {
		seq := 1
		if tc.method == "Input.dispatchKeyEvent" {
			seq = 2
		}
		afterSend := time.Now()
		c.send(t, seq, seq, tc.raw)
		select {
		case got := <-commands:
			require.Equal(t, tc.method, got.method)
			for key, want := range tc.want {
				var value any
				require.NoError(t, json.Unmarshal(got.params[key], &value), "CDP parameter %s", key)
				require.Equal(t, want, value, "CDP parameter %s", key)
			}
			if seq == 2 {
				require.NotContains(t, got.params, "x", "key must not reuse pointer coordinates")
			}
			require.Less(t, got.at.Sub(afterSend), testInputDispatchBudget)
		case <-c.ctx.Done():
			t.Fatal("dedicated input did not reach Chrome")
		}
		require.Equal(t, gatewayInputReceipt(8, seq, false), c.next(t))
	}
	require.Empty(t, commands)
}
