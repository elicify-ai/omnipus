package browser

// capture_session.go implements the ADR-047 / wave-plan W2-A WebRTC
// capture session: it owns the gateway-owned encoder page's lifecycle (the
// capture extension's chrome-extension://<id>/encoder.html target), plus the
// Pion SFU relay Session that backs it. BrowserManager indexes captures by
// resolved panel tab set, created lazily on the first WebRTC-capable viewer
// offer and torn down on last-viewer-detach (after a grace period) or on
// browser death (live.go's watchForUnexpectedDeath) or manager Shutdown.
//
// WHY encoder.js can resolve the tab it is asked to capture, stated for the
// world this code now lives in: every browsing session and the encoder page
// alike live in the browser's ONE default context, so chrome.tabs.query and
// chrome.tabCapture both operate on tabs that are genuinely in-context. There
// is nothing to arrange and no setting to get right.
//
// That used not to be true, and the history is kept because it is the reason
// the encoder page is created the way it is rather than a footnote. Sessions
// were once placed in per-agent CDP-CREATED browser contexts, and against
// those Chrome refuses to host chrome-extension:// pages at all
// (net::ERR_BLOCKED_BY_CLIENT) and chrome.tabCapture answers "Invalid tab
// specified." for any tab inside one — enableInIncognito grants the extension
// VISIBILITY of such tabs and never CAPTURABILITY (ADR-048, verified against
// real Chrome 150). A tools.browser.capture_shared_context knob chose between
// the two placements.
//
// ADR-075 FR-031 retired CDP browser contexts and that knob outright. DO NOT
// read the paragraph above as a live mechanism: there is no CDP-created
// context to avoid, no capture_shared_context to enable, and no cross-context
// visibility trick in play. Isolation moved down a level — one Chrome PROCESS
// and one --user-data-dir per workspace (FR-037) — where it is enforced by the
// OS, survives a restart, and does not cost the operator video.
// TestNoCDPBrowserContextIsEverCreated guards the identifiers; it cannot guard
// prose, which is why this paragraph is explicit instead of merely deleted.
//
// Package boundary discipline (mirrors pkg/tools/browser/webrtc's own rule):
// this file does NOT import pkg/api/generated or pkg/audit. The gateway
// (pkg/gateway/browser_webrtc.go) is the only place that constructs wire
// frames and emits audit entries; this file exposes plain-typed methods
// (strings/bytes/callbacks) for the gateway to drive.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"

	"github.com/elicify-ai/omnipus/pkg/tools/browser/captureext"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// captureTokenBytes is the size of the per-stream capability token minted
// for each CaptureSession (wave-plan W2-A item 2: "crypto/rand 256-bit
// token").
const captureTokenBytes = 32

// captureStartTimeout bounds the encoder-page inject+navigate CDP round trip
// — NOT Start() itself (Start contains no chromedp.Run call of its own), but
// the EncoderStarter it invokes: startEncoderWithFrame derives its own
// runCtx from this constant around its chromedp.Run(injectScript, Navigate)
// call, below. Generous for a cold managed-Chrome extension load, but
// bounded so a wedged CDP transport can't hang a viewer's offer forever.
const captureStartTimeout = 20 * time.Second

// captureGracePeriod is how long a CaptureSession stays alive with zero
// attached WebRTC viewers before RemoveViewer's grace timer stops it
// (wave-plan W2-A item 4: "stopped on last detach with a ~30s grace timer").
// A var (not const) so capture_session_test.go can shrink it for a fast
// deterministic grace-stop test without a real 30s sleep.
//
// Bumped 30s -> 60s (2026-07-28 incident, live DEBUG-level evidence on
// uat-omnipus, timeline corrected 2026-07-28 per frontend-lead review of
// src/lib/browserWebRTC.ts): a failed offer's own failure signal — a
// browser_webrtc_state frame with available=true and a non-empty reason —
// can take up to waitForTracksTimeout (15s, webrtc/ingest.go) to arrive
// after the ORIGINAL offer was sent, since that's how long HandleViewerOffer
// waits for the encoder's video track before giving up. The SPA's
// applyState reacts to that reason-bearing frame IMMEDIATELY (it does not
// wait out a fixed client-side timeout first) and then fires its ONE
// automatic re-offer retryDelayMs (15s) later — so the worst-case retry
// arrival is roughly waitForTracksTimeout + retryDelayMs =~ 30s after the
// original offer, not the ~45s this comment previously assumed (that
// earlier estimate was based on a client-side firstAnswerTimeoutMs wait that
// does not actually gate this path, and was itself already stale the moment
// it was written — it computed the margin against the OLD 5s
// waitForTracksTimeout even though this same fix-wave raised it to 15s).
// At the old 30s captureGracePeriod value the grace timer could expire right
// around when that retry was due, racing it — a retry sometimes hit an
// already-Stop()'d session and had to cold-start the whole encoder pipeline
// from zero, losing the identical video-track race (see
// waitForTracksTimeout's doc comment) a second time with no further retry
// left. Confirmed in the captured logs: capture[ray] stopped at T+35s, the
// SPA's retry offer arrived at T+45s (under the timeline in effect at
// capture time) and had to restart the encoder from scratch.
//
// THE MARGIN, computed against the arm point rather than T0 (this is the
// step the two previous versions of this comment both got wrong, in
// opposite directions):
//
// The grace timer does NOT start at T0. It is armed by RemoveViewerIfCurrent
// -> armGraceStopLocked, reached only when the offer FAILS — i.e. at
// T0+waitForTracksTimeout. The client's single retry is scheduled from that
// same instant (it reacts to the failure frame immediately, no client-side
// timeout wait) plus retryDelayMs. So both sides start counting from the
// same event and waitForTracksTimeout CANCELS OUT:
//
//	grace expires at:  T0 + waitForTracksTimeout + captureGracePeriod = T0+75s
//	retry arrives at:  T0 + waitForTracksTimeout + retryDelayMs       = T0+30s
//	margin           = captureGracePeriod - retryDelayMs = 60-15      = 45s
//
// The margin is therefore 45s, INDEPENDENT of waitForTracksTimeout. Retuning
// waitForTracksTimeout does not require retuning this value — the earlier
// "30s of margin" figure came from comparing the retry's T0-relative arrival
// against captureGracePeriod as though the timer also started at T0, which
// understated the real margin by exactly one waitForTracksTimeout. The old
// logs above corroborate the arm point: with the OLD 5s wait and 30s grace,
// capture stopped at T+35s = 5+30, not at T+30.
//
// So 60s leaves 45s of headroom over the retry, and a retry now reaches a
// session that is either already flowing (instant answer) or at worst
// mid-negotiation, instead of always finding it torn down.
var captureGracePeriod = 60 * time.Second

// RelaySession is the subset of *webrtc.Session's API CaptureSession
// depends on. Exported (and named independently of the concrete type) so
// other packages — chiefly pkg/gateway's WebRTC signaling handler tests —
// can supply a fake relay without depending on real Pion/ICE machinery, per
// wave-plan W2-A's "fake webrtc.Session behind a narrow interface you define
// at the consumption point." The Pion-backed webrtc.Session satisfies this
// interface structurally.
type RelaySession interface {
	HandleIngestOffer(sdpOffer string) (answer string, err error)
	HandleViewerOffer(viewerID string, sdpOffer string) (answer string, err error)
	CloseViewer(viewerID string)
	SignalRecapture()
	SendToViewer(viewerID string, msg []byte) error
	Stats() webrtc.Stats
	Close() error
}

// viewerRemover is the optional RelaySession capability for learning about a
// RELAY-SIDE-ONLY viewer eviction (a terminal ICE/PeerConnection state, or an
// unrecovered Disconnected timeout) -- see webrtc.Session.SetOnViewerRemoved's
// doc comment for the full incident this closes ("nothing removes this
// session's stale viewer registration once WebRTC dies mid-session with the
// signaling connection still open" -- the browser_ws connection stays alive
// on an ICE failure, so no browser_detach frame ever arrives to trigger the
// existing AddViewer/RemoveViewer/Stop cleanup call sites, and the grace-stop
// timer never arms for a viewer that's actually gone).
//
// GAP 2 fix-wave finding: the callback additionally receives the relay's own
// identity handle for the evicted registration (dynamically a
// *webrtc.ViewerHandle, an opaque identity token as documented below on
// viewerOfferHandler), NOT just the bare
// viewerID the original version of this interface passed. Without it,
// CaptureSession had no way to tell a legitimate eviction of an OLD,
// already-superseded relay registration (e.g. an ICE failure on a
// PeerConnection a NEWER HandleViewerOffer call for the same viewerID has
// since replaced) apart from a genuinely-current one -- the relay's OWN
// removeViewer already identity-checks internally before ever firing this
// callback (cur.pc == pc), but that only protects the RELAY's registry; it
// says nothing about whether CaptureSession's OWN cs.viewers entry for
// viewerID still corresponds to the same registration. See
// recordViewerRelayHandle/removeViewerByRelayHandle for how the handle is
// used to close that second, independent gap.
//
// Detected via a type assertion so test fakes that do not exercise relay-side
// eviction need not implement this capability.
type viewerRemover interface {
	SetOnViewerRemoved(fn func(viewerID string, handle any))
}

// ingestLossNotifier is the optional RelaySession capability for being told
// that the ingest connection died (live-diagnosed 2026-08-03).
//
// Why it matters: the relay used to only LOG a dead ingest peer connection, so
// its ingestPC kept pointing at a closed connection forever. Every later
// recapture's keyframe request then failed with "io: read/write on closed
// pipe", no new frame ever arrived, and the panel stayed frozen on whatever it
// last received — the operator watched the start page persist while the tab
// title and URL bar advanced through several real sites.
//
// Detected via type assertion, like viewerRemover, to support narrower test fakes.
type ingestLossNotifier interface {
	SetOnIngestLost(fn func())
}

// ingestLiveNotifier is the optional RelaySession capability for being told
// that a VIDEO feed has started forwarding — the positive counterpart to
// ingestLossNotifier (issue #674).
//
// Why it matters: the automatic recovery in capture_video_health.go is
// bounded, and a bound is only meaningful if success can be observed. Without
// this signal a recapture that WORKED would look identical to one that did
// not, so the attempt budget would drain on a perfectly healthy stream and the
// panel could never be told the video came back.
//
// Detected via type assertion, same discipline (and same test-fake reasons) as
// ingestLossNotifier above.
type ingestLiveNotifier interface {
	SetOnIngestLive(fn func())
}

// soundTargeter is the optional RelaySession capability to send only the sound
// of the shown tab. Detected by type assertion, like the interfaces above.
type soundTargeter interface {
	ShowSoundOf(targetID string)
}

// showSoundOf selects the tab whose sound may be sent without waiting for its
// picture. No new sound writes start for the tab that was just left.
func (cs *CaptureSession) showSoundOf(targetID string) {
	if relay, ok := cs.relay.(soundTargeter); ok && targetID != "" {
		relay.ShowSoundOf(targetID)
	}
}

// bitrateTargetNotifier is the optional RelaySession capability that reports a
// congestion target derived from the VIEWER leg's RTCP receiver reports
// (ADR-069 Finding 2). Detected by type assertion for the same reason as the
// interfaces above: narrower test fakes need not implement it.
type bitrateTargetNotifier interface {
	SetOnBitrateTarget(fn func(bps int))
}

// viewerOfferHandler is the optional RelaySession capability for
// supersede-safe viewer-offer handling -- see webrtc.Session.
// HandleViewerOfferHandle and CloseViewerIfCurrent's doc comments for the
// race this closes (a superseded/failed offer's cleanup tearing down a
// NEWER, already-committed offer's live connection for the same viewerID).
// Detected by type assertion so narrower test fakes remain usable. Handles
// are opaque identity tokens; consumers pass them back to CloseViewerIfCurrent.
type viewerOfferHandler interface {
	HandleViewerOfferHandle(viewerID, sdpOffer string) (answer string, handle any, err error)
	CloseViewerIfCurrent(handle any)
}

// contextViewerOfferHandler retains the original attachment lifetime in a
// relay that also supports the existing exact-handle cleanup contract.
type contextViewerOfferHandler interface {
	viewerOfferHandler
	HandleViewerOfferHandleContext(ctx context.Context, viewerID, sdp string) (string, any, error)
}

// viewerRegistration is the value CaptureSession.viewers stores per attached
// viewerID (see that field's doc comment): the generation token AddViewer
// minted for the current attach attempt, and — once known — the relay's own
// identity handle for that same attempt's registration (dynamically a
// *webrtc.ViewerHandle, opaque `any` for the same identity-token contract
// documented on viewerOfferHandler above). relayHandle is nil until
// recordViewerRelayHandle sets it (there is a real window, inside
// HandleViewerOffer, between minting gen via AddViewer and the relay actually
// registering a connection) and stays nil forever for an attempt that never
// reaches registration (see CleanupViewerOffer's CRITICAL fix-wave finding)
// or for a relay with no viewerOfferHandler capability at all.
type viewerRegistration struct {
	gen         uint64
	relayHandle any
}

// EncoderStarter creates (or re-creates) the gateway-owned encoder page for
// one capture session, injecting {token, ingestUrl} via
// Page.addScriptToEvaluateOnNewDocument BEFORE navigating to
// chrome-extension://<id>/encoder.html, and returns the resulting tab's
// chromedp context + its cancel func (canceling it closes just that one CDP
// target). stunServer is the configured tools.browser.webrtc_stun_server
// value (empty = omit — see captureInjectPayload's StunServer field), threaded
// through so the encoder's own browser-side RTCPeerConnection can be
// configured with the same ICE policy the Go-side Pion relay uses (fix-wave
// LOW finding: this was previously never passed to the encoder page at all).
// Exported purely as a test-injection seam (mirrors this package's existing
// createTabFn/pipeLauncher/listTargets testability pattern) — production code
// always uses startEncoderWithFrame.
//
// panelSessionID (issue #671) is the manager-level tab set the LIVE PANEL
// resolved for this capture — the encoder page must be raised alongside
// THAT set's tab, not the operator's workspace-owned one, or the video
// shows a different tab from the one the panel's clicks drive. Empty means
// "no panel context" and falls back to the operator's set, which is what
// every fake starter in the tests passes.
type EncoderStarter func(ctx context.Context, mgr *BrowserManager, panelSessionID, tokenHex, ingestURL, stunServer string) (tabCtx context.Context, tabCancel context.CancelFunc, err error)

// CaptureSession owns one resolved panel tab set's WebRTC stream end to end: the
// encoder-page CDP target, the minted ingest capability token, the Pion SFU
// relay Session, and the loopback capture-ingest connection's send/close
// callbacks (bound once browser_capture_hello authenticates — see
// BindIngest). See the file doc comment above for the package-boundary
// rule this type observes.
type CaptureSession struct {
	agentID      string
	mgr          *BrowserManager
	logf         func(string, ...any)
	relay        RelaySession
	startEncoder EncoderStarter
	token        []byte // captureTokenBytes random bytes, minted once in NewCaptureSession*
	// offerHandler is relay's viewerOfferHandler capability, if it has one
	// (the Pion-backed *webrtc.Session and capable test fakes) -- set once at construction (see
	// newCaptureSessionWithDeps), nil-safe everywhere it's read (see
	// HandleViewerOffer/CleanupViewerOffer).
	offerHandler viewerOfferHandler
	// stunServer is threaded into every startEncoder call (see EncoderStarter's
	// doc comment) — set once from cfg.StunServer by NewCaptureSession
	// (production), empty for NewCaptureSessionWithDeps callers (tests) unless
	// they choose to care about it.
	stunServer string
	// panelSessionID is the manager-level tab set the live panel resolved for
	// this capture (issue #671), fixed at construction. Empty means "no panel
	// context": panelTabSet() then falls back to the operator's
	// workspace-owned set, which is exactly the pre-#671 behaviour and what
	// every NewCaptureSessionWithDeps caller gets.
	//
	// Fixed rather than mutable on purpose. One capture serves one browser
	// (EnsureCaptureSession memoizes per browsing key), so the first offer's
	// resolution is the one the encoder page is built against; letting a later
	// viewer re-point it would move the video out from under the viewers
	// already watching it.
	panelSessionID string

	mu sync.Mutex
	// startDone publishes the sole startup attempt; each waiter retains its own cancellation.
	startDone            chan struct{}
	startCancel          context.CancelFunc
	startErr             error
	extVersion           string
	lastPingAt           time.Time
	inputPressureLastAt  time.Time
	inputPressureSending bool
	captureHealth        CaptureHealthObservation
	frames               captureFrameTracker
	documentTransition   *captureDocumentTransition
	documentPictureFloor *documentPictureFloor
	onFrameState         func(CaptureFrameState)
	tabCtx               context.Context
	tabCancel            context.CancelFunc
	started              bool
	// starting is true only for the narrow window between Start() entering
	// its sole startup attempt and cs.startEncoder returning (success
	// or failure) — see IsStarting's doc comment for why the gateway's
	// ADR-048 condition-2 fence needs to distinguish this from both "never
	// started" and "fully started."
	starting bool
	stopped  bool
	// ingestSend additionally carries the CDP-verified expected CSS viewport
	// dimensions for a recapture (expectedW, expectedH; 0,0 = absent) — see
	// RecaptureAt's doc comment for the race this closes: a recapture racing
	// a viewport resize otherwise pins the WebRTC stream to a stale tab size
	// (docs/internal/browser-viewport-input-rootcause-2026-07-31.md
	// follow-up, measured 2026-07-31 — stream stuck at 1278x632 launch
	// geometry while the tab was CDP-verified at 615x744 in the same
	// second).
	ingestSend      func(action string, reason *string, expectedW, expectedH, maxBitrate int) error
	ingestClose     func()
	ingestRecapture CaptureRecaptureSender
	// ingestEpoch increments on every BindIngest call — UnbindIngest only
	// clears ingestSend/ingestClose if the epoch it was handed still matches
	// the current one, guarding against a stale (superseded/reconnected)
	// ingest connection's close path clobbering a NEWER connection's
	// callbacks. A counter rather than comparing the callback funcs
	// themselves (func values are not comparable in Go beyond nil-checks).
	ingestEpoch uint64
	// Authenticated socket, pending offer, and frame lifetimes are independent
	// of the media token installed in the relay. Guarded by mu.
	ingestContextBound  bool // Retained after Unbind; production must never regain legacy proof semantics.
	ingestBindingToken  uint64
	ingestBindingCtx    context.Context
	ingestBindingCancel context.CancelFunc
	ingestOfferID       uint64
	ingestOfferCancel   context.CancelFunc
	frameCtx            context.Context
	frameCancel         context.CancelFunc
	soundTarget         string // the tab of the last frame generation
	// viewers maps an attached viewerID to its MOST RECENT registration
	// attempt's viewerRegistration (generation token + relay identity
	// handle) -- see AddViewer, RemoveViewerIfCurrent, recordViewerRelayHandle
	// and removeViewerByRelayHandle's doc comments. Two independent identity
	// checks are needed because two DIFFERENT things can race the SAME
	// viewerID: a superseded/failed offer's own cleanup racing a newer,
	// winning offer (guarded by gen, via RemoveViewerIfCurrent) and a
	// relay-confirmed eviction of an OLD registration racing a newer one
	// (guarded by relayHandle, via removeViewerByRelayHandle) -- only the
	// CURRENT registration's own cleanup/eviction may remove the entry.
	viewers map[string]viewerRegistration
	// viewerRequests holds only the latest ordered attempt for each original attachment.
	// Pending attempts are separate from active viewer registrations. Guarded by mu.
	viewerRequests map[string]*captureViewerRequest
	// viewerGenSeq is the monotonic counter AddViewer draws each new
	// generation token from. Guarded by mu, same as viewers itself.
	viewerGenSeq uint64
	// videos counts the recordings that take their picture from this capture. They are
	// not viewers: opening the live view of another workspace still stops it.
	videos    int
	stopTimer *time.Timer
	// graceAfterFunc substitutes only the clock boundary in lifecycle tests.
	// Nil uses time.AfterFunc; callbacks must run asynchronously after return.
	graceAfterFunc func(time.Duration, func()) *time.Timer
	onStopped      func() // invoked exactly once when Stop() completes (gateway hook for registry cleanup)
	// done closes when Stop claims the session, before shutdown transport I/O.
	// Callers can cancel pending work without waiting for socket cleanup.
	done chan struct{}

	// tabChangeRecaptureRunning/Pending coalesce concurrent
	// RecaptureForTabChange calls onto a SINGLE background worker — see that
	// method's doc comment. Guarded by mu.
	tabChangeRecaptureRunning bool
	tabChangeRecapturePending bool

	// The pending pass owns its measured frame and original binding lifetime.
	tabChangeRecaptureRequest captureTabRecaptureRequest

	// ── Bounded automatic video recovery (#674) ─────────────────────────────
	// All guarded by mu. See capture_video_health.go for the state machine
	// these back and for why every one of them is needed.
	//
	// ingestVideoLive is the relay's last reported verdict on whether video is
	// actually flowing (SetOnIngestLive / SetOnIngestLost).
	ingestVideoLive bool
	// ingestRecoveryAttempts counts automatic recaptures issued since video
	// was last confirmed live. Reset to 0 by onIngestVideoLive.
	ingestRecoveryAttempts int
	videoHealthVersion     uint64
	videoHealthExhausted   bool
	videoHealthLatest      VideoHealthEvent
	ingestRecoveryEpoch    uint64
	ingestRecoveryCtx      context.Context
	ingestRecoveryCancel   context.CancelFunc
	// Progress at the latest loss; only later packets may complete recovery.
	ingestRecoveryProgressBaseline uint64
	ingestConsumedReceiptSerial    uint64
	// ingestRecoveryTimer is the single armed evaluation of the recovery state
	// machine; nil when none is pending. Exactly one may exist at a time —
	// that is what stops a burst of loss notifications becoming a burst of
	// recaptures.
	ingestRecoveryTimer *time.Timer
	// ingestRecoveryGaveUp latches once the attempt budget is spent. It stops
	// the loop dead and is cleared only by video actually coming back, so the
	// failure ends in a named, reported error rather than an endless retry.
	ingestRecoveryGaveUp bool
	// recapturePendingUntil is when the most recently ISSUED recapture (from
	// any source — this state machine, a viewport resize, a tab change) stops
	// being plausibly in flight. A recapture tears the ingest connection down
	// on its way to rebuilding it, so a loss inside this window is the
	// replacement, not a death, and must not stack a second capture on top of
	// an in-flight one.
	recapturePendingUntil time.Time
	// onVideoHealth is the gateway's observer, installed via SetOnVideoHealth
	// (see BrowserManager.SetVideoHealthObserver). nil is a valid no-op.
	onVideoHealth func(VideoHealthEvent)

	// foregroundAssertFn is the test seam for the CDP foreground re-assert
	// RecaptureForTabChange performs (production: bringAgentTabToFront).
	// Mirrors BrowserManager.tabFocusFn's rationale exactly: the fake tab
	// contexts unit tests build have no CDP connection behind them, so the
	// real chromedp.Run inside bringAgentTabToFront would burn its whole
	// bringToFrontTimeout budget rather than doing anything observable. nil
	// in production. Read under mu, invoked with NO lock held.
	foregroundAssertFn func(ctx context.Context) bool
}

// NewCaptureSession constructs a production CaptureSession: mgr is the
// agent's BrowserManager — NOT because the encoder page is created in a
// context of its own (it is not; there is one default context per browser
// since FR-031), but because mgr is how this reaches the workspace's
// coordinator, whose BrowserConfig.ExtensionDir startEncoderWithFrame loads
// the capture extension from, set once at gateway boot. cfg is the Pion
// relay's ICE config (wave-plan item 7:
// Tools.Browser.WebRTCStunServer), sink receives every "input" data-channel
// message from every viewer (the gateway builds this — see
// browser_webrtc.go's input routing — so this package never needs
// pkg/api/generated), and logf is a structured log sink (nil-safe).
func NewCaptureSession(
	mgr *BrowserManager,
	agentID string,
	panelSessionID string,
	cfg webrtc.Config,
	sink webrtc.InputSink,
	logf func(string, ...any),
) (*CaptureSession, error) {
	var contextSink webrtc.ContextInputSink
	if sink != nil {
		contextSink = func(_ context.Context, viewerID string, raw []byte) { sink(viewerID, raw) }
	}
	return NewCaptureSessionWithContextInput(mgr, agentID, panelSessionID, cfg, contextSink, logf)
}

// NewCaptureSessionWithContextInput retains the originating input-source
// lifetime while preserving the same confirmed-frame startup and relay callbacks.
func NewCaptureSessionWithContextInput(mgr *BrowserManager, agentID, panelSessionID string, cfg webrtc.Config, sink webrtc.ContextInputSink, logf func(string, ...any)) (*CaptureSession, error) {
	token := make([]byte, captureTokenBytes)
	if _, err := rand.Read(token); err != nil {
		return nil, fmt.Errorf("capture session: mint token: %w", err)
	}
	relay := webrtc.NewSessionWithContextInput(cfg, sink, logf)
	cs := newCaptureSessionWithDeps(mgr, agentID, relay, nil, token, logf)
	// The encoder page gets NO STUN server, whatever the operator configured.
	// tools.browser.webrtc_stun_server governs the VIEWER leg, which is the
	// only leg with a real network between its peers; the encoder page is this
	// gateway's own headless Chrome dialling ws://127.0.0.1, so a
	// server-reflexive candidate on that leg can never be part of a usable
	// pair. Measured cost of asking for one anyway, in a Linux container whose
	// STUN server was unreachable: encoder.js's waitIceGatheringComplete sat
	// out its full 10s timeout and shipped the offer late, which together with
	// the relay's own 5s STUN gather took time-to-first-frame from ~1s to
	// ~17.5s. encoder.js reads "" as its explicit host-candidates-only mode
	// (resolveIceServers's tri-state), which is exactly what this leg wants.
	cs.stunServer = ""
	cs.panelSessionID = panelSessionID
	cs.startEncoder = func(ctx context.Context, mgr *BrowserManager, panelID, token, ingestURL, stun string) (context.Context, context.CancelFunc, error) {
		frame, err := cs.prepareEncoderFrame(ctx, measureCaptureGeometry)
		if err != nil {
			return nil, nil, err
		}
		return startEncoderWithFrame(ctx, mgr, panelID, token, ingestURL, stun, frame)
	}
	relay.SetOnVideoBoundary(func(generation uint64, targetID string, timestamp uint32) {
		cs.CommitFrameBoundary(generation, targetID, timestamp)
	})
	return cs, nil
}

// NewCaptureSessionWithDeps is the fully-injectable constructor: relay
// satisfies RelaySession (a fake in tests, *webrtc.Session in production —
// see NewCaptureSession) and startEncoder satisfies EncoderStarter (a fake
// in tests that never touches real chromedp, startEncoderWithFrame in
// production). Exported for other packages' tests (pkg/gateway's WebRTC
// signaling handler tests construct a real *CaptureSession with these two
// seams faked, exercising the actual CaptureSession lifecycle logic against
// fake relay/encoder machinery — wave-plan W2-A's testing note).
func NewCaptureSessionWithDeps(
	mgr *BrowserManager,
	agentID string,
	relay RelaySession,
	startEncoder EncoderStarter,
	logf func(string, ...any),
) (*CaptureSession, error) {
	token := make([]byte, captureTokenBytes)
	if _, err := rand.Read(token); err != nil {
		return nil, fmt.Errorf("capture session: mint token: %w", err)
	}
	return newCaptureSessionWithDeps(mgr, agentID, relay, startEncoder, token, logf), nil
}

func newCaptureSessionWithDeps(
	mgr *BrowserManager,
	agentID string,
	relay RelaySession,
	startEncoder EncoderStarter,
	token []byte,
	logf func(string, ...any),
) *CaptureSession {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	cs := &CaptureSession{
		agentID:      agentID,
		mgr:          mgr,
		logf:         logf,
		relay:        relay,
		startEncoder: startEncoder,
		token:        token,
		viewers:      make(map[string]viewerRegistration),
		done:         make(chan struct{}),
	}
	// Wire the two optional RelaySession capabilities (viewerRemover,
	// viewerOfferHandler) if the concrete relay supports them -- see their
	// doc comments. Detected via a type assertion rather than widening
	// RelaySession itself, so narrower test fakes need no matching methods.
	if vr, ok := relay.(viewerRemover); ok {
		// removeViewerByRelayHandle (NOT the plain, unconditional
		// RemoveViewer this replaces as the wiring target) -- GAP 2 fix-wave
		// finding: the plain variant would delete cs.viewers[viewerID]
		// unconditionally on ANY relay-confirmed eviction notification, even
		// one describing an OLD registration a NEWER AddViewer call has
		// since superseded. See removeViewerByRelayHandle's doc comment.
		vr.SetOnViewerRemoved(cs.removeViewerByRelayHandle)
	}
	if oh, ok := relay.(viewerOfferHandler); ok {
		cs.offerHandler = oh
	}
	if il, ok := relay.(captureOfferLossNotifier); ok {
		il.SetOnIngestLostForOffer(cs.onIngestLostForOffer)
	} else if il, ok := relay.(ingestLossNotifier); ok {
		// A dead ingest means the encoder is gone; ask it to re-capture so the
		// stream recovers on its own. Without this the session sits with no
		// ingest at all and nothing ever asks for a new one, which is
		// indistinguishable to the user from a hung browser. The recapture is
		// BOUNDED — see capture_video_health.go.
		il.SetOnIngestLost(cs.onIngestLost)
	}
	if il, ok := relay.(ingestLiveNotifier); ok {
		// The other half of the pair: without a positive "video is flowing
		// again" signal, the bounded recovery above can only ever exhaust its
		// budget — it would keep counting failures against a stream that had
		// already come back, and could never tell the panel it recovered.
		il.SetOnIngestLive(cs.onIngestVideoLive)
	}
	if bt, ok := relay.(bitrateTargetNotifier); ok {
		// Close the congestion loop: the viewer leg measures the real path,
		// the encoder is the only thing that can act on it, and this is the
		// wire between them (ADR-069 Finding 2).
		bt.SetOnBitrateTarget(cs.SetMaxBitrate)
	}
	return cs
}

// captureInjectPayload is injected before the encoder document executes. Its
// target, generation and geometry describe one immutable prepared frame.
// StunServer must stay present even when empty: empty disables STUN, whereas
// an absent property selects the encoder's legacy default.
type captureInjectPayload struct { // not-wire-format: CDP-injected page configuration.
	Token             string  `json:"token"`
	IngestURL         string  `json:"ingestUrl"`
	StunServer        string  `json:"stunServer"`
	CaptureGeneration uint64  `json:"capture_generation"`
	TargetID          string  `json:"target_id"`
	ExpectedWidth     int     `json:"expected_width"`
	ExpectedHeight    int     `json:"expected_height"`
	CaptureScale      float64 `json:"capture_scale"`
}

// panelTabSet reports the manager-level tab set this capture is bound to
// (issue #671): the id the live panel resolved, or — when this session was
// built without one (every NewCaptureSessionWithDeps caller, and any path with
// no panel context) — the operator's workspace-owned set, which is the
// pre-#671 behaviour.
//
// Returns "" for a session with neither, i.e. a nil-manager test construction:
// callers treat that as "no tab set to act on" rather than substituting one.
func (cs *CaptureSession) panelTabSet() string {
	if cs.panelSessionID != "" {
		return cs.panelSessionID
	}
	if cs.mgr == nil {
		return ""
	}
	return cs.mgr.OperatorSessionID()
}

// captureInjectionScript serializes one startup configuration snapshot.
func captureInjectionScript(token, ingestURL, stun string, frame CaptureFrameState) (string, error) {
	if frame.Generation == 0 || frame.Generation > 9007199254740991 ||
		strings.TrimSpace(frame.TargetID) == "" || len(frame.TargetID) > 128 ||
		frame.Width < 1 || frame.Width > 16384 || frame.Height < 1 || frame.Height > 16384 ||
		math.IsNaN(frame.Scale) || frame.Scale < 1 || frame.Scale > 4 {
		return "", fmt.Errorf("capture session: invalid confirmed frame")
	}
	payload, err := json.Marshal(captureInjectPayload{Token: token, IngestURL: ingestURL, StunServer: stun,
		CaptureGeneration: frame.Generation, TargetID: frame.TargetID, ExpectedWidth: frame.Width, ExpectedHeight: frame.Height, CaptureScale: frame.Scale})
	if err != nil {
		return "", fmt.Errorf("capture session: marshal inject payload: %w", err)
	}
	return "window.__omnipusCapture = " + string(payload) + ";", nil
}

// runEncoderStartup links cancellation only while creating and navigating the
// target. The successful target keeps a persistent coordinator-root lifetime.
// The supplied functions are the CDP I/O boundary, not lifecycle substitutes.
func runEncoderStartup(caller, root context.Context, create func(context.Context) (*tabEntry, error), navigate func(context.Context) error) (context.Context, context.CancelFunc, error) {
	startup, cancelStartup := context.WithTimeout(caller, captureStartTimeout)
	defer cancelStartup()
	if err := startup.Err(); err != nil {
		return nil, nil, err
	}
	lifetime, closeLifetime := context.WithCancel(root)
	stopLink := context.AfterFunc(startup, closeLifetime)
	defer stopLink()
	tab, err := create(lifetime)
	if err != nil {
		closeLifetime()
		return nil, nil, err
	}
	closeTarget := func() { closeLifetime(); tab.cancel() }
	if startupErr := startup.Err(); startupErr != nil {
		closeTarget()
		return nil, nil, startupErr
	}
	deadline, _ := startup.Deadline()
	runCtx, cancelRun := context.WithDeadline(tab.ctx, deadline)
	err = navigate(runCtx)
	cancelRun()
	if err != nil {
		closeTarget()
		return nil, nil, err
	}
	// Detach before cancelStartup runs; otherwise success would close the tab.
	if !stopLink() || startup.Err() != nil {
		closeTarget()
		return nil, nil, startup.Err()
	}
	return tab.ctx, closeTarget, nil
}

// refocusCapturedTabBeforeEncoderLoad makes the captured tab Chrome's active
// tab again BEFORE the encoder page loads. This is the Chrome 153
// layout-freeze workaround, and the ordering is load-bearing.
//
// Measured on the CI worker's Chrome 153.0.8010.52 (2026-09-18, probes 6-9
// against the managed launch flags): a tabCapture stream created with
// explicit size constraints while the captured tab is NOT Chrome's active tab
// freezes that tab's CSS layout viewport at its capture-start size —
// permanently. The window still resizes (Browser.setWindowBounds succeeds and
// GetWindowBounds confirms it), chrome.tabs.get and the tab's own
// Page.getLayoutMetrics keep reporting the frozen size, the tab never
// reflows, and neither stopping the stream, nor navigation, nor an
// Emulation nudge releases it — only the freeze is why the ui-browser shard
// failed with "window resize not fully reflected" against every resize
// lever. A tab captured while it IS Chrome's active tab does not freeze and
// keeps following resizes (probe 9, case 4).
//
// The encoder tab is created ACTIVATED (openActivatedTarget — the Chrome 153
// attach-stall workaround, tab_open.go), which is exactly what left the
// captured tab inactive while its capture started. The activation below is
// therefore not cosmetic focus hygiene; it is the precondition for every
// later viewport apply to land.
func refocusCapturedTabBeforeEncoderLoad(ctx context.Context, s cdp.Session, capturedTargetID string) error {
	if capturedTargetID == "" {
		return nil
	}
	_, err := cdp.Call(ctx, s, target.ActivateTarget, target.ActivateTargetParams{TargetID: target.ID(capturedTargetID)})
	return err
}

// startEncoderWithFrame creates an untracked encoder target in the workspace's
// shared Chrome. The caller has already prepared the captured target under the
// live-input gate; this function performs no focus-based target selection.
func startEncoderWithFrame(ctx context.Context, mgr *BrowserManager, panelSessionID, tokenHex, ingestURL, stunServer string, frame CaptureFrameState) (context.Context, context.CancelFunc, error) {
	injectScript, err := captureInjectionScript(tokenHex, ingestURL, stunServer, frame)
	if err != nil {
		return nil, nil, err
	}
	if mgr == nil {
		return nil, nil, fmt.Errorf("capture session: no browser manager")
	}
	coord := mgr.Coordinator()
	if coord == nil {
		return nil, nil, fmt.Errorf("capture session: no shared-Chrome coordinator attached (WebRTC capture requires the shared-Chrome coordinator)")
	}
	rootCtx := coord.rootContext()
	if rootCtx == nil {
		return nil, nil, fmt.Errorf("capture session: shared Chrome is not live (no root context for the encoder page)")
	}
	return runEncoderStartup(ctx, rootCtx, func(lifetime context.Context) (*tabEntry, error) {
		if coord.LoadedExtensionID() != captureext.ExtensionID {
			if _, err := coord.LoadExtension(lifetime); err != nil {
				return nil, fmt.Errorf("capture session: load capture extension: %w", err)
			}
		}
		tab, err := mgr.createTab(lifetime, "")
		if err != nil {
			return nil, fmt.Errorf("capture session: create encoder target: %w", err)
		}
		return tab, nil
	}, func(runCtx context.Context) error {
		// Re-focus the captured tab BEFORE the encoder page loads: the encoder
		// tab was created ACTIVATED (openActivatedTarget), which left the
		// captured tab inactive while its capture stream was about to start.
		// See refocusCapturedTabBeforeEncoderLoad for why that state is fatal
		// on Chrome 153. Best-effort: a failed re-focus is logged and the
		// capture still starts — a working capture at a frozen viewport beats
		// no capture at all.
		// The failure is logged and swallowed by design (a frozen capture beats
		// no capture), so nothing else reveals it: once this command could not
		// be sent at all, and the layout freeze this
		// exists to prevent kept happening while the code looked wired. The
		// helper takes the session, so its tests can drive it with a recording
		// one.
		if err := runTab(runCtx, tabActionFunc(func(c context.Context, s cdp.Session) error {
			return refocusCapturedTabBeforeEncoderLoad(c, s, frame.TargetID)
		})); err != nil {
			logger.WarnCF("browser", "live view: could not re-focus the captured tab before its capture starts — the viewport may stop following resizes on Chrome 153", map[string]any{
				"target_id": frame.TargetID,
				"error":     err.Error(),
			})
		}
		err := runTab(runCtx,
			newTabCommand(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: injectScript}),
			tabStep(chromedp.Navigate("chrome-extension://"+captureext.ExtensionID+"/encoder.html")),
		)
		if err != nil {
			return fmt.Errorf("capture session: inject config + navigate encoder page: %w", err)
		}
		return nil
	})
}

// Start idempotently begins this capture session's encoder-page lifecycle.
// Concurrent Start calls (two viewer offers racing to be "first" — a real
// possibility, since HandleWebRTCOffer runs per-connection) share one
// startEncoder invocation. Each caller can stop waiting independently; the
// first caller owns the startup attempt. Returns justStarted=true only to the caller whose
// call actually ran the startup (so the gateway can audit "stream started"
// exactly once), and an error if construction failed OR the session was
// already stopped (a stopped session must not be reused — callers create a
// fresh CaptureSession via BrowserManager.ClearCaptureSession + EnsureCaptureSession).
// ingestURL is the loopback capture-ingest WS URL
// (ws://127.0.0.1:<gateway port>/api/v1/browser/capture-ingest) the encoder
// page will connect to.
func (cs *CaptureSession) Start(ctx context.Context, ingestURL string) (justStarted bool, err error) {
	if ctx == nil {
		return false, fmt.Errorf("capture session: nil startup context")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	cs.mu.Lock()
	if cs.stopped {
		cs.mu.Unlock()
		return false, fmt.Errorf("capture session: already stopped")
	}
	if done := cs.startDone; done != nil {
		cs.mu.Unlock()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-cs.done:
			return false, fmt.Errorf("capture session: already stopped")
		case <-done:
		}
		cs.mu.Lock()
		defer cs.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if cs.stopped {
			return false, fmt.Errorf("capture session: already stopped")
		}
		return false, cs.startErr
	}
	attempt, cancel := context.WithCancel(ctx)
	cs.startDone = make(chan struct{})
	cs.startCancel = cancel
	cs.starting = true
	cs.mu.Unlock()
	tabCtx, tabCancel, startErr := cs.startEncoder(attempt, cs.mgr, cs.panelTabSet(), hex.EncodeToString(cs.token), ingestURL, cs.stunServer)
	cancel()
	cs.mu.Lock()
	cs.starting = false
	cs.startCancel = nil
	if startErr == nil && cs.stopped {
		startErr = fmt.Errorf("capture session: stopped while starting")
	}
	if startErr == nil {
		cs.tabCtx, cs.tabCancel, cs.started = tabCtx, tabCancel, true
	}
	cs.startErr = startErr
	cs.mu.Unlock()
	if startErr != nil && tabCancel != nil {
		tabCancel()
	}
	cs.mu.Lock()
	close(cs.startDone)
	cs.mu.Unlock()
	if startErr == nil {
		cs.logf("capture[%s]: started (encoder page navigating)", cs.agentID)
	}
	return true, startErr
}

// bringToFrontTimeout bounds admission and focus of an existing target together.
// Caller cancellation and capture Stop can end the operation sooner.
const bringToFrontTimeout = 5 * time.Second

// bringAgentTabToFront best-effort focuses this capture's existing active target.
// It never creates a session, and cancellation ends the browser command before
// returning without taking ownership of the persistent tab's lifetime.
func (cs *CaptureSession) bringAgentTabToFront(ctx context.Context) bool {
	if cs.mgr == nil {
		return false
	}
	opCtx, cancelOperation := context.WithTimeout(ctx, bringToFrontTimeout)
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-cs.Done():
			cancelOperation()
		case <-opCtx.Done():
		}
	}()
	defer func() {
		cancelOperation()
		<-watcherDone
	}()
	current := func() bool {
		cs.mu.Lock()
		stopped := cs.stopped
		cs.mu.Unlock()
		if stopped || ctx.Err() != nil || opCtx.Err() != nil {
			return false
		}
		select {
		case <-cs.Done():
			return false
		default:
			return true
		}
	}
	if !current() {
		return false
	}
	panelID := cs.panelTabSet()
	release, err := cs.mgr.acquireLiveTabCommand(opCtx, panelID)
	if err != nil {
		return false
	}
	defer release()
	tabCtx, _, err := cs.mgr.activeTargetSnapshot(panelID)
	if err != nil || !current() {
		return false
	}
	deadline, _ := opCtx.Deadline()
	runCtx, cancelRun := context.WithDeadline(tabCtx, deadline)
	stopLink := context.AfterFunc(opCtx, cancelRun)
	defer func() { stopLink(); cancelRun() }()
	if !current() || runCtx.Err() != nil {
		return false
	}
	if err := cs.mgr.runTabFocusCDP(runCtx, foregroundTabActions()...); err != nil {
		cs.logf("capture[%s]: bring agent tab to front failed: %v", cs.agentID, err)
		return false
	}
	return current() && runCtx.Err() == nil
}

// Relay returns this session's RelaySession (the Pion-backed webrtc.Session
// in production), for the gateway to call HandleViewerOffer directly. Never
// nil for a CaptureSession constructed via NewCaptureSession(WithDeps).
func (cs *CaptureSession) Relay() RelaySession {
	return cs.relay
}

// AgentID returns the agent this capture session belongs to.
func (cs *CaptureSession) AgentID() string {
	return cs.agentID
}

// IsStarting reports whether Start() is currently in the middle of its
// one-time encoder-page startup — true only for the narrow window between
// Start() being invoked and its cs.startEncoder call returning (success or
// failure); false before Start() is ever called AND false again once it has
// completed (successfully or not). Fix-wave HIGH (mid-startup supersede
// snipe): used by the gateway's ADR-048 condition-2 fence
// (browser_webrtc.go's handleWebRTCOffer) to avoid superseding (Stop()-ing)
// another agent's capture session that is still starting. Stop() during this
// window is already SAFE — Start's own "stopped while starting" branch tears
// down cleanly (see TestCaptureSession_StopWhileStarting_NoOrphanedEncoderTarget)
// — but not FAIR: an unrelated agent's fence check would otherwise be able
// to abort a legitimate, already-in-flight capture start before its own
// first viewer even gets a chance to register (AddViewer only happens once
// Start AND HandleViewerOffer both succeed, so a starting session always
// LOOKS viewerless to ViewerCount()).
func (cs *CaptureSession) IsStarting() bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.starting
}

// ValidateToken reports whether candidateHex (the token field of an inbound
// browser_capture_hello frame) matches this session's minted token, using a
// constant-time comparison (wave-plan W2-A item 3: "constant-time compare").
// A malformed (non-hex, wrong-length) candidate is rejected without ever
// reaching the constant-time compare (hex.DecodeString on attacker input is
// not a secret-dependent operation, so no timing-safety is lost by
// short-circuiting here).
func (cs *CaptureSession) ValidateToken(candidateHex string) bool {
	candidate, err := hex.DecodeString(candidateHex)
	if err != nil || len(candidate) != len(cs.token) {
		return false
	}
	return subtle.ConstantTimeCompare(candidate, cs.token) == 1
}

// TokenHex returns this session's minted token, hex-encoded — the same
// encoding the encoder page's injected window.__omnipusCapture.token uses
// and a browser_capture_hello frame's token field carries. Exported for
// tests (this package's own and pkg/gateway's WebRTC signaling handler
// tests) that need to construct a valid hello frame against a real
// CaptureSession without reaching into an unexported field cross-package.
func (cs *CaptureSession) TokenHex() string {
	return hex.EncodeToString(cs.token)
}

// BindIngest registers the send/close callbacks for the currently-
// authenticated capture-ingest connection (called by the gateway once a
// browser_capture_hello's token validates), returning the PREVIOUS
// send/close pair's close callback (or nil if none) so the caller can
// invoke it — implementing "a second hello with the same token
// supersedes/closes the old conn" (wave-plan W2-A item 3) — and this bind's
// epoch, which the caller must pass back to UnbindIngest so a stale
// (already-superseded) connection's teardown can never clobber a NEWER
// connection's callbacks. send pushes a browser_capture_control frame's
// {action, reason, expected_width?, expected_height?} to the encoder over
// the raw ingest WS (NOT a WebRTC data channel — recapture/shutdown are
// signaled on the signaling connection itself, independent of whether media
// has even connected yet). expectedW/expectedH (0,0 = absent) carry the
// CDP-verified CSS viewport RecaptureAt wants the encoder to converge on —
// see that method's doc comment for why this exists.
func (cs *CaptureSession) BindIngest(
	send func(action string, reason *string, expectedW, expectedH, maxBitrate int) error,
	closeConn func(),
) (previousClose func(), epoch uint64) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	previousClose = cs.ingestClose
	cs.ingestContextBound = false
	cs.cancelIngestBindingLocked()
	cs.ingestEpoch++
	cs.ingestSend = send
	cs.ingestClose = closeConn
	cs.lastPingAt = time.Now()
	cs.captureHealth = CaptureHealthObservation{}
	return previousClose, cs.ingestEpoch
}

// UnbindIngest clears the ingest send/close callbacks IFF epoch still
// matches the current binding (guards a stale unbind racing a newer
// BindIngest — same "only touch it if it's still mine" discipline as
// BrowserManager.ClearCaptureSession). Called when the ingest WS connection
// itself closes (encoder disconnect/crash/reconnect), independent of
// whether the capture session as a whole is stopping.
func (cs *CaptureSession) UnbindIngest(epoch uint64) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.ingestEpoch == epoch {
		cs.cancelIngestBindingLocked()
		cs.ingestSend = nil
		cs.ingestClose = nil
	}
}

// RecordExtVersion records the ext_version reported on a validated
// browser_capture_hello, for logging/diagnostics.
func (cs *CaptureSession) RecordExtVersion(v string) {
	cs.mu.Lock()
	cs.extVersion = v
	cs.mu.Unlock()
}

// RecordPing updates the liveness timestamp on a browser_capture_control
// {action:ping} frame (the encoder's own health beacon, per
// encoder.js/startPingBeacon).
func (cs *CaptureSession) RecordPing() {
	cs.mu.Lock()
	cs.lastPingAt = time.Now()
	cs.mu.Unlock()
}

// LastPingAt returns the timestamp of the most recent
// browser_capture_control{ping} beacon RecordPing observed — the zero
// time.Time if none has arrived yet (before BindIngest, or if the encoder
// never connects at all). Consumed by the gateway's encoder-liveness
// watchdog (fix-wave finding: this field previously had zero readers, so a
// wedged/crashed encoder that never disconnects cleanly could leave a
// capture session "started" forever with no signal to anyone).
func (cs *CaptureSession) LastPingAt() time.Time {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.lastPingAt
}

// Done returns a channel closed exactly once when Stop claims shutdown,
// before potentially blocking transport and target cleanup.
// — callers (the gateway's encoder-liveness watchdog) select on this to
// exit their own per-session goroutine as soon as the session stops, for
// ANY reason (grace timer, browser death, ensure/start failure, or explicit
// shutdown), without needing a redundant onStopped-callback wiring of their
// own.
func (cs *CaptureSession) Done() <-chan struct{} {
	return cs.done
}

// ViewerIDs returns a snapshot of the currently-attached WebRTC viewer IDs.
// Stop() does not clear cs.viewers (only the relay-side CloseViewer calls
// happen there), so this remains accurate to call even from inside an
// onStopped callback — the gateway uses it there to push a final
// browser_webrtc_state{available:false} frame to every viewer that was
// still attached when the session stopped, rather than letting them learn
// of the stop only once their own ICE connection eventually times out.
func (cs *CaptureSession) ViewerIDs() []string {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	out := make([]string, 0, len(cs.viewers))
	for id := range cs.viewers {
		out = append(out, id)
	}
	return out
}

// HandleIngestOffer delegates to the relay's HandleIngestOffer — the
// encoder page's SDP offer, arriving as a browser_capture_offer frame on the
// ingest WS.
func (cs *CaptureSession) HandleIngestOffer(sdp string) (answer string, err error) {
	return cs.relay.HandleIngestOffer(sdp)
}

// ViewerAttachHandle identifies one specific CaptureSession.HandleViewerOffer
// call's attempt to attach viewerID -- pass it to CleanupViewerOffer instead
// of the old viewerID-only "Relay().CloseViewer(viewerID); RemoveViewer(
// viewerID)" pair when tearing down a failed offer, or one superseded before
// its commit (see CleanupViewerOffer's doc comment for the race this
// replaces). Never nil from a successful HandleViewerOffer call. Opaque:
// callers must not inspect its fields.
type ViewerAttachHandle struct {
	viewerID string
	gen      uint64
	// relay is nil (a true nil `any`) unless the underlying RelaySession
	// implements viewerOfferHandler (the Pion-backed Session and capable test
	// fakes) AND this specific attempt
	// reached the point HandleViewerOfferHandle registers it (see that
	// method's doc comment) -- CleanupViewerOffer falls back to the
	// historical viewerID-only relay close when nil. Declared `any` (holding
	// a *webrtc.ViewerHandle dynamically in production) rather than the
	// concrete type to preserve the opaque identity contract viewerOfferHandler
	// above documents.
	relay any
}

// HandleViewerOffer delegates to the relay's HandleViewerOffer — a viewer's
// SDP offer, arriving as a browser_webrtc_offer frame on the main browser
// WS. gen is the generation token AddViewer returned for THIS SAME viewerID
// attempt (called by the caller just before this). Returns a
// *ViewerAttachHandle (never nil) identifying this specific attempt — pass
// it to CleanupViewerOffer, NOT the raw viewerID, when tearing down a failed
// or superseded-before-commit offer.
func (cs *CaptureSession) HandleViewerOffer(
	viewerID, sdp string,
	gen uint64,
) (answer string, handle *ViewerAttachHandle, err error) {
	return cs.HandleViewerOfferContext(context.Background(), viewerID, sdp, gen)
}

// HandleViewerOfferContext passes the persistent attachment lifetime through
// the relay. Legacy injected relays remain synchronous; cancellation is checked
// again after their call returns, rather than claiming their IO is interruptible.
// Rejection before delegation removes only this capture registration and returns
// no relay cleanup handle. After an attempt, its exact handle is always retained.
func (cs *CaptureSession) HandleViewerOfferContext(parent context.Context, viewerID, sdp string, gen uint64) (answer string, handle *ViewerAttachHandle, err error) {
	if parent == nil {
		cs.RemoveViewerIfCurrent(viewerID, gen)
		return "", nil, fmt.Errorf("capture session: viewer offer: nil attachment context")
	}
	if contextErr := parent.Err(); contextErr != nil {
		cs.RemoveViewerIfCurrent(viewerID, gen)
		return "", nil, contextErr
	}
	var relayHandle any
	if handler, ok := cs.relay.(contextViewerOfferHandler); ok {
		answer, relayHandle, err = handler.HandleViewerOfferHandleContext(parent, viewerID, sdp)
	} else if cs.offerHandler != nil {
		answer, relayHandle, err = cs.offerHandler.HandleViewerOfferHandle(viewerID, sdp)
	} else {
		answer, err = cs.relay.HandleViewerOffer(viewerID, sdp)
	}
	handle = &ViewerAttachHandle{viewerID: viewerID, gen: gen, relay: relayHandle}
	// A failed negotiation may still own a registered relay peer. Retain the
	// exact cleanup handle even when cancellation prevents recording it.
	if contextErr := cs.recordViewerRelayHandle(parent, viewerID, gen, relayHandle); contextErr != nil {
		return "", handle, contextErr
	}
	return answer, handle, err
}

// recordViewerRelayHandle records relayHandle — the exact `any` value
// HandleViewerOfferHandle returned for THIS attempt — as viewerID's current
// relay identity, but ONLY if gen still matches the CURRENTLY-registered
// generation (mirrors RemoveViewerIfCurrent's own identity discipline): a
// no-op if a NEWER AddViewer call for the same viewerID has since superseded
// gen (a winning attempt racing this one), so a superseded attempt's own
// registration can never overwrite the winning attempt's relay identity. Also
// a no-op if relayHandle is nil (no viewerOfferHandler capability at all, or
// this specific attempt never reached registration — see CleanupViewerOffer's
// CRITICAL fix-wave finding for that second case) — nothing meaningful to
// record either way.
// The cancellation check and registration share the relay-removal callback lock,
// preventing a canceled completion from recording after its cleanup notification.
func (cs *CaptureSession) recordViewerRelayHandle(parent context.Context, viewerID string, gen uint64, relayHandle any) error {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if err := parent.Err(); err != nil {
		return err
	}
	if relayHandle == nil {
		return nil
	}
	reg, exists := cs.viewers[viewerID]
	if !exists || reg.gen != gen {
		return nil
	}
	reg.relayHandle = relayHandle
	cs.viewers[viewerID] = reg
	return nil
}

// removeViewerByRelayHandle is wired as the relay's SetOnViewerRemoved
// callback (see viewerRemover's doc comment) in place of the plain,
// unconditional RemoveViewer this replaces as that specific wiring target
// (RemoveViewer itself is UNCHANGED and stays correct for its own remaining
// legitimate caller, an explicit browser_detach/WS-close — see its doc
// comment). Removes viewerID's CaptureSession-level registration ONLY if
// relayHandle is STILL the exact relay identity CURRENTLY recorded for it
// (recordViewerRelayHandle) — a safe no-op if a NEWER registration for the
// same viewerID (a fresh AddViewer + HandleViewerOffer, superseding this one)
// has since taken over, or if viewerID has no relay handle recorded at all
// yet. Delegates the actual removal to RemoveViewerIfCurrent so both the
// gen-keyed (CaptureSession-side, offer-cleanup callers) and
// relay-handle-keyed (this callback's own, relay-eviction callers) identity
// checks funnel through the SAME single removal path.
//
// GAP 2 fix-wave finding this closes: the relay's own removeViewer already
// identity-checks internally (cur.pc == pc) before ever notifying —
// that only protects the RELAY's registry. Without this check on the
// CaptureSession side too, a relay-confirmed eviction of an OLD,
// already-superseded registration racing a NEWER AddViewer call for the same
// viewerID would have deleted the newer registration's cs.viewers entry
// (via the plain, unconditional RemoveViewer this used to be wired to),
// potentially arming the 60s grace-stop timer under an actively-viewed newer
// connection.
func (cs *CaptureSession) removeViewerByRelayHandle(viewerID string, relayHandle any) {
	cs.mu.Lock()
	reg, exists := cs.viewers[viewerID]
	if !exists || reg.relayHandle != relayHandle {
		cs.mu.Unlock()
		return
	}
	gen := reg.gen
	cs.mu.Unlock()
	cs.RemoveViewerIfCurrent(viewerID, gen)
}

// CleanupViewerOffer undoes ONE SPECIFIC HandleViewerOffer call's attempt to
// attach viewerID — the identity-safe replacement for the old
// "cs.Relay().CloseViewer(viewerID); cs.RemoveViewer(viewerID)" pair that
// both handleWebRTCOffer's failure branch and its superseded-before-commit
// branch used to run (pkg/gateway/browser_webrtc.go). That pair is keyed
// ONLY by viewerID: when two HandleViewerOffer calls for the SAME viewerID
// are (or were) in flight — e.g. a slow, ultimately-failing/superseded offer
// whose cleanup runs AFTER a newer offer for the same viewerID has already
// committed and is being actively viewed — neither the relay's own viewer
// registry nor CaptureSession.viewers (a plain per-viewerID entry, with no
// notion of "which attempt") can tell the losing attempt's cleanup apart
// from the winning one, so viewerID-keyed CloseViewer/RemoveViewer would
// close and evict the WINNING connection instead of the losing one —
// dropping ViewerCount() to 0 and arming the 60s capture grace-stop timer
// while the winning viewer is still actively watching.
//
// handle (from THIS call's own HandleViewerOffer) makes both halves of the
// cleanup identity-safe, independently:
//   - relay-side: if the underlying relay supports it (viewerOfferHandler,
//     the Pion-backed Session), CloseViewerIfCurrent is a no-op once
//     handle's connection has already been superseded/removed, and otherwise
//     closes+evicts it via the SAME identity-checked path
//     (webrtc.Session.removeViewer) a relay-side ICE eviction uses — which
//     also fires the onViewerRemoved notification that keeps
//     CaptureSession.viewers in sync for THIS generation.
//   - CaptureSession-side: RemoveViewerIfCurrent only removes viewerID's
//     entry if handle.gen still matches the CURRENTLY-registered generation
//     — a no-op if a newer AddViewer call for the same viewerID (a winning
//     offer racing this one) has since superseded it.
//
// Falls back to the historical viewerID-only relay close ONLY when the
// underlying relay has NO supersede-safe capability whatsoever
// (cs.offerHandler == nil, as with a narrower RelaySession test fake) — no worse than before this fix
// in that case, since no identity information was ever available to make it
// safer.
//
// CRITICAL fix (fix-wave review, 2026-07-28): handle.relay == nil does NOT
// by itself mean "no identity information available" — a REAL, identity-safe
// *webrtc.Session (cs.offerHandler != nil) still returns a true nil handle
// from HandleViewerOfferHandle on any of its SEVEN early-return paths (empty
// viewerID/SDP, no-ingest-video-track timeout, session closed,
// buildPeerConnection failure, video/audio AddTrack failure) — all of which
// run BEFORE that attempt ever registers a viewerConn in the relay's own
// registry (see viewer.go's doc comment for the exact registration point).
// THIS attempt has nothing of its own to close there. The old code treated
// "cs.offerHandler != nil && handle.relay == nil" identically to
// "cs.offerHandler == nil" and fell through to the unconditional,
// viewerID-only cs.Relay().CloseViewer(handle.viewerID) — closing WHATEVER
// currently sits at that key, which can be a completely unrelated, live,
// already-registered sibling attempt for the SAME viewerID (viewerID is
// per-CONNECTION, not per-offer — pkg/gateway/browser_ws.go mints it once per
// connection, and dispatchWebRTCOffer spawns one unserialized goroutine per
// offer frame, so two concurrent offers for the same viewerID are a real,
// reachable race: an older offer stalls in waitForTracks for up to 15s and
// ultimately times out while a newer offer for the same viewerID has already
// registered, committed, and is being actively viewed). Confirmed by
// TestCaptureSession_CleanupViewerOffer_EarlyFailureMustNotClobberLiveSibling.
// The correct behavior for that case is to skip the relay-side close
// entirely — there is nothing THIS attempt registered to undo.
//
// The CaptureSession-side half (RemoveViewerIfCurrent) stays identity-safe
// (gen-checked) regardless of which of the three cases below applies.
//
// Safe to call with a nil handle (no-op) — e.g. a caller that never reached
// HandleViewerOffer at all.
func (cs *CaptureSession) CleanupViewerOffer(handle *ViewerAttachHandle) {
	if handle == nil {
		return
	}
	switch {
	case cs.offerHandler != nil && handle.relay != nil:
		// Registered, and the relay supports identity-safe closing — undo
		// ONLY if this exact attempt's connection is still the current one.
		cs.offerHandler.CloseViewerIfCurrent(handle.relay)
	case cs.offerHandler == nil:
		// No supersede-safe capability at all — the historical,
		// viewerID-only fallback is the best available and is no less safe
		// than before this fix (no identity information was ever available
		// here to begin with).
		cs.Relay().CloseViewer(handle.viewerID)
	default:
		// cs.offerHandler != nil but handle.relay == nil: this attempt
		// failed BEFORE it ever registered anything at the relay (see the
		// CRITICAL fix comment above) — nothing of ITS OWN exists there to
		// close, and the unconditional fallback would risk closing an
		// unrelated, live sibling attempt for the same viewerID instead.
	}
	cs.RemoveViewerIfCurrent(handle.viewerID, handle.gen)
}

// Recapture requests the current measured frame on an authenticated binding.
// Explicit legacy bindings retain the absent-dimensions adapter.
func (cs *CaptureSession) Recapture() {
	cs.RecaptureAt(0, 0)
}

// ResetAdaptation asks the encoder to restore full quality WITHOUT rebuilding
// the capture: it resets the adaptation loop's state and re-applies the sender
// constraints. Used at the boot-warm handover, where the resolution the loop
// settled on with nobody watching must not be inherited by the first real
// viewer.
//
// Deliberately not Recapture(): a rebuild there measured ~17s to first frame
// against ~4s without it (hosted box, 2026-08-17), which is what made keeping
// a warm capture alive past its idle window worse than letting it stop. This
// keeps the guarantee and drops the cost, so the warm capture stays useful for
// a panel opened long after boot.
// SetMaxBitrate pushes a viewer-derived bitrate ceiling to the encoder
// (ADR-069 Finding 2). The value comes from the viewer leg's own RTCP
// receiver reports; before this existed the encoder only ever measured the
// loopback ingest hop and happily encoded 24 Mbps for a link delivering 355
// kbps.
func (cs *CaptureSession) SetMaxBitrate(bps int) {
	cs.requestControlBitrate(bps)
}

func (cs *CaptureSession) ResetAdaptation(reason string) {
	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}
	cs.requestControl("adapt_reset", reasonPtr, 0, 0)
}

func (cs *CaptureSession) RecaptureAt(expectedW, expectedH int) {
	cs.mu.Lock()
	if cs.stopped || cs.documentPendingLocked() {
		cs.mu.Unlock()
		return
	}
	frame, qualified, send, binding := cs.frameStateLocked(), cs.ingestContextBound, cs.ingestSend, cs.ingestBindingCtx
	if qualified && (frame.Width <= 0 || frame.Height <= 0 || cs.ingestRecapture == nil || binding == nil || binding.Err() != nil) {
		cs.mu.Unlock()
		return
	}
	cs.noteExplicitRecaptureIssuedLocked(ingestRecoverySettle)
	cs.mu.Unlock()
	if qualified {
		cs.RecaptureFrameContext(binding, frame)
		return
	}
	// Retain the explicit legacy callback rather than looking up a newer
	// authenticated binding after admission.
	if send != nil {
		if err := send("recapture", nil, expectedW, expectedH, 0); err != nil {
			cs.logf("capture[%s]: legacy recapture failed: %v", cs.agentID, err)
		}
	}
	cs.relay.SignalRecapture()
}

// RecaptureForTabChange coalesces foreground preparation and recapture.
func (cs *CaptureSession) RecaptureForTabChange() {
	cs.RecaptureForTabChangeAt(0, 0)
}

// RecaptureForTabChangeAt retains the measured frame at request admission.
// A newer request replaces only the pending pass; a running old pass cannot
// acquire the replacement frame or binding after foreground preparation.
// Dimensions remain hints only for the explicit legacy BindIngest adapter.
func (cs *CaptureSession) RecaptureForTabChangeAt(expectedW, expectedH int) {
	cs.mu.Lock()
	if cs.stopped || cs.documentPendingLocked() {
		cs.mu.Unlock()
		return
	}
	request := captureTabRecaptureRequest{
		width: expectedW, height: expectedH, send: cs.ingestSend,
		qualified: cs.ingestContextBound, frame: cs.frameStateLocked(),
		binding: cs.ingestBindingCtx, frameCtx: cs.frameCtx,
	}
	if request.qualified && (request.binding == nil || request.binding.Err() != nil || request.frameCtx == nil || request.frameCtx.Err() != nil || request.frame.Width <= 0 || request.frame.Height <= 0 || cs.ingestRecapture == nil) {
		cs.mu.Unlock()
		return
	}
	cs.tabChangeRecaptureRequest = request
	if cs.tabChangeRecaptureRunning {
		cs.tabChangeRecapturePending = true
		cs.mu.Unlock()
		return
	}
	cs.tabChangeRecaptureRunning = true
	if !request.qualified {
		cs.noteExplicitRecaptureIssuedLocked(ingestRecoverySettle)
	}
	cs.mu.Unlock()
	if !request.qualified {
		cs.relay.SignalRecapture()
	}
	go cs.runTabRecaptures(request)
}

// assertForeground performs best-effort focus before recapture. Exact target
// identity comes from the retained frame, independently of focus success.
func (cs *CaptureSession) assertForeground(ctx context.Context) bool {
	cs.mu.Lock()
	fn := cs.foregroundAssertFn
	cs.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return cs.bringAgentTabToFront(ctx)
}

// requestControlBitrate sends the viewer-derived bitrate ceiling to the
// currently bound encoder. The original transport closure owns final admission.
func (cs *CaptureSession) requestControlBitrate(bps int) {
	cs.mu.Lock()
	send := cs.ingestSend
	cs.mu.Unlock()
	if send == nil {
		return
	}
	if err := send("set_bitrate", nil, 0, 0, bps); err != nil {
		cs.logf("capture[%s]: send control set_bitrate failed: %v", cs.agentID, err)
	}
}

// requestControl sends adaptation reset or shutdown through the retained
// transport closure. Errors remain visible in capture diagnostics.
func (cs *CaptureSession) requestControl(action string, reason *string, expectedW, expectedH int) {
	cs.mu.Lock()
	send := cs.ingestSend
	cs.mu.Unlock()
	if send == nil {
		return
	}
	if err := send(action, reason, expectedW, expectedH, 0); err != nil {
		cs.logf("capture[%s]: send control %s failed: %v", cs.agentID, action, err)
	}
}

// AddViewer registers viewerID as an attached WebRTC viewer, canceling any
// pending grace-stop timer (wave-plan W2-A item 4). Idempotent for an
// already-registered viewerID (a fresh generation is still minted — see
// below).
//
// Returns a generation token unique to THIS call, stored as viewerID's
// current registration — pass it to RemoveViewerIfCurrent (via
// ViewerAttachHandle/CleanupViewerOffer), NOT the plain, unconditional
// RemoveViewer, when tearing down a failed or superseded-before-commit offer
// attempt: two attempts to attach the SAME viewerID can be in flight at
// once (e.g. a losing offer's cleanup running after a winning offer for the
// same viewerID has already re-registered it), and only the CURRENT
// generation's own cleanup may remove the entry — see
// CleanupViewerOffer's doc comment for the incident this closes. Existing
// callers that don't need this (the plain, unconditional RemoveViewer's own
// legitimate callers — an explicit browser_detach, or a relay-confirmed
// eviction notification) are unaffected: discarding the return value is
// valid Go.
func (cs *CaptureSession) AddViewer(viewerID string) uint64 {
	cs.mu.Lock()
	cs.viewerGenSeq++
	gen := cs.viewerGenSeq
	// A fresh registration always starts with no recorded relay identity —
	// recordViewerRelayHandle fills it in once HandleViewerOffer knows one
	// (there is a real window here, inside handleWebRTCOffer, between this
	// call and the relay actually registering a connection).
	cs.viewers[viewerID] = viewerRegistration{gen: gen}
	if cs.stopTimer != nil {
		cs.stopTimer.Stop()
		cs.stopTimer = nil
	}
	cs.mu.Unlock()
	return gen
}

// armGraceStopLocked arms the captureGracePeriod stop timer (wave-plan W2-A
// item 4: "stopped on last detach with a ~30s grace timer") if no viewers
// remain and one isn't already armed or the session already stopped — shared
// by RemoveViewer and RemoveViewerIfCurrent. Caller must hold cs.mu.
func (cs *CaptureSession) armGraceStopLocked() {
	if len(cs.viewers) == 0 && cs.videos == 0 && !cs.hasPendingViewerRequestsLocked() && cs.stopTimer == nil && !cs.stopped {
		after := time.AfterFunc
		if cs.graceAfterFunc != nil {
			after = cs.graceAfterFunc
		}
		var timer *time.Timer
		timer = after(captureGracePeriod, func() {
			cs.stopWhen(func() bool {
				return cs.stopTimer == timer && len(cs.viewers) == 0 && cs.videos == 0 && !cs.hasPendingViewerRequestsLocked()
			})
		})
		cs.stopTimer = timer
	}
}

// useForVideo keeps a started capture running without a viewer until release, and
// gives the encoder page that records.
func (cs *CaptureSession) useForVideo() (page context.Context, release func(), err error) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.stopped || !cs.started {
		return nil, nil, fmt.Errorf("capture session: not running")
	}
	cs.videos++
	if cs.stopTimer != nil {
		cs.stopTimer.Stop()
		cs.stopTimer = nil
	}
	return cs.tabCtx, sync.OnceFunc(func() {
		cs.mu.Lock()
		defer cs.mu.Unlock()
		cs.videos--
		cs.armGraceStopLocked()
	}), nil
}

// RemoveViewer unconditionally unregisters viewerID, regardless of which
// generation (AddViewer call) is currently registered for it. Both of this
// package's OWN identity-sensitive teardown paths — an explicit
// browser_detach/WS-close (pkg/gateway/browser_webrtc.go's
// detachWebRTCViewer) and a relay-confirmed eviction notification
// (viewerRemover's SetOnViewerRemoved wiring in newCaptureSessionWithDeps) —
// now go through the identity-checked CleanupViewerOffer/
// removeViewerByRelayHandle instead of this method (fix-wave findings: both
// were found to bypass the identity check that HandleViewerOffer's own
// failure-cleanup path already used, exactly the class of bug
// RemoveViewerIfCurrent/CleanupViewerOffer exist to prevent — see their doc
// comments). RemoveViewer itself is kept as a general-purpose, correct
// primitive for any FUTURE caller that has its own independent guarantee
// that viewerID's CURRENT registration is the one to remove (no such
// guarantee exists for cleaning up a specific HandleViewerOffer attempt that
// may have already been superseded by a newer one for the same viewerID —
// that case MUST use RemoveViewerIfCurrent/CleanupViewerOffer, whose doc
// comments detail the race this distinction avoids), and is exercised
// directly by this package's own tests to document exactly why the
// unconditional variant is unsafe for offer-cleanup/eviction-notification
// use (TestCaptureSession_RemoveViewer_UnconditionalVariant_WouldClobberNewerAttempt).
//
// If no viewers remain, arms a captureGracePeriod timer that calls Stop()
// when it fires — giving a viewer that's merely reloading the panel a
// window to reconnect without tearing down and re-provisioning the whole
// encoder page. A subsequent AddViewer within the grace window cancels the
// timer.
func (cs *CaptureSession) RemoveViewer(viewerID string) {
	cs.mu.Lock()
	delete(cs.viewers, viewerID)
	cs.armGraceStopLocked()
	cs.mu.Unlock()
}

// RemoveViewerIfCurrent unregisters viewerID ONLY if gen — the generation
// token AddViewer returned for THIS SPECIFIC registration attempt — still
// matches the currently-registered generation for viewerID. A safe no-op if
// a NEWER AddViewer call for the same viewerID has since superseded it (a
// winning offer that raced this one), or if viewerID isn't registered at
// all. See CleanupViewerOffer's doc comment for the full rationale and
// RemoveViewer's doc comment for why the PLAIN (unconditional) variant
// remains correct for its own, different callers.
func (cs *CaptureSession) RemoveViewerIfCurrent(viewerID string, gen uint64) {
	cs.mu.Lock()
	if cur, exists := cs.viewers[viewerID]; !exists || cur.gen != gen {
		cs.mu.Unlock()
		return
	}
	delete(cs.viewers, viewerID)
	cs.armGraceStopLocked()
	cs.mu.Unlock()
}

// ViewerCount returns the current number of attached WebRTC viewers.
func (cs *CaptureSession) ViewerCount() int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return len(cs.viewers)
}

// SetOnStopped registers a callback invoked exactly once when Stop()
// completes — the gateway uses this to remove the session from its
// token-lookup registry (see browser_webrtc.go's captureRegistry) without
// this package needing to know that registry exists.
func (cs *CaptureSession) SetOnStopped(fn func()) {
	cs.mu.Lock()
	cs.onStopped = fn
	cs.mu.Unlock()
}

// Stop tears the capture session down: sends browser_capture_control
// {shutdown} to the encoder (best-effort), closes every relay viewer
// connection, cancels the encoder page's CDP target, closes the relay
// Session, and clears this manager's CaptureSession reference. Idempotent —
// safe to call multiple times (grace timer firing concurrently with an
// explicit Stop from browser-death detection) and safe to use directly as a
// time.AfterFunc callback (see RemoveViewer).
func (cs *CaptureSession) Stop() {
	cs.stopWhen(nil)
}

// stopWhen evaluates an optional ownership predicate and claims stopped under
// the same lock. The predicate must not perform I/O or re-enter CaptureSession.
func (cs *CaptureSession) stopWhen(allowed func() bool) bool {
	cs.mu.Lock()
	if cs.stopped || (allowed != nil && !allowed()) {
		cs.mu.Unlock()
		return false
	}
	cs.stopped = true
	cs.retireDocumentTransitionLocked()
	if cs.startCancel != nil {
		cs.startCancel()
	}
	cs.stopViewerRequestsLocked()
	cs.retireIngestRecoveryEpisodeLocked()
	cs.cancelIngestBindingLocked()
	if cs.frameCancel != nil {
		cs.frameCancel()
	}
	close(cs.done)
	if cs.stopTimer != nil {
		cs.stopTimer.Stop()
		cs.stopTimer = nil
	}
	// A pending recovery evaluation must not outlive the session it would
	// recapture (#674) — Recapture on a stopped session is a no-op, but the
	// timer would keep a dead CaptureSession reachable and log noise flowing.
	cs.stopIngestRecoveryLocked()
	tabCancel := cs.tabCancel
	viewerIDs := make([]string, 0, len(cs.viewers))
	for id := range cs.viewers {
		viewerIDs = append(viewerIDs, id)
	}
	onStopped := cs.onStopped
	cs.mu.Unlock()

	shutdownReason := "capture session stopping"
	cs.requestControl("shutdown", &shutdownReason, 0, 0)

	for _, id := range viewerIDs {
		cs.relay.CloseViewer(id)
	}
	if err := cs.relay.Close(); err != nil {
		cs.logf("capture[%s]: relay close: %v", cs.agentID, err)
	}
	if tabCancel != nil {
		tabCancel()
	}
	if cs.mgr != nil {
		cs.mgr.ClearCaptureSession(cs)
	}
	cs.logf("capture[%s]: stopped", cs.agentID)
	if onStopped != nil {
		onStopped()
	}
	return true
}

// Stats returns the relay's current point-in-time stats (viewer count,
// codec/track presence).
func (cs *CaptureSession) Stats() webrtc.Stats {
	return cs.relay.Stats()
}
