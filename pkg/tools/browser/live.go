package browser

import (
	"context"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// agentWindowWidth/Height size each agent's Chrome window (coordinator.go's
// CreateTarget). A window must be large enough to satisfy the largest CSS
// viewport a panel may request AT ITS deviceScaleFactor. The screen that a page
// sees has the same size: it is a flag of its own (--screen-info), because
// --window-size alone leaves the headless browser's screen at 800x600.
//
// Sized at 1280x720 before, the window was too small: a panel asking for a
// 512-CSS-px-tall viewport at dsf 2 needs 1024 device px, so Chrome clamped it
// and the live panel visibly shrank moments after opening and stayed shrunk
// (operator report 2026-08-03; gateway log "window resize not fully reflected
// in the tab's CSS viewport", requested_height 512 -> actual_height 425).
//
// --window-size and --screen-info in exec_resolver.go are built from these.
const (
	agentWindowWidth  = 2560
	agentWindowHeight = 1440
)

// viewportFetchFailureEscalation is how many CONSECUTIVE viewport-read failures
// turn a silently-dropped pointer event into a user-visible error. Two, not
// one: a single miss is routinely transient (a cache invalidated by a legitimate
// resize, a lost race with a reflow) and surfacing it would be noise. A second
// consecutive failure — a full viewportInputFetchBackoff later — is no longer
// plausibly transient, and silence there is precisely the "dead browser looks
// idle" failure ADR-038 finding #4 exists to prevent.
const viewportFetchFailureEscalation = 2

// LiveInput is the engine-level input event the gateway decodes from a
// generated.BrowserInputFrame before calling LiveViewRegistry.Input. Kind
// mirrors the AsyncAPI BrowserInputFrame `kind` enum exactly: mouse_move,
// mouse_down, mouse_up, wheel, key_down, key_up, text, navigate.
type LiveInput struct {
	// SourceContext is the original connection or input-channel lifetime.
	// It is assigned by the gateway, never decoded from a client payload.
	SourceContext context.Context
	Kind          string
	X, Y          float64
	HasXY         bool   // ADR-038 finding #5: whether X/Y were actually present on the wire — see buildInputAction.
	Button        string // none|left|middle|right|back|forward ("" treated as none)
	DeltaX        float64
	DeltaY        float64
	Key           string
	Code          string
	// KeyCode is the Windows virtual key code for key_down/key_up (the DOM
	// KeyboardEvent.keyCode, e.g. Backspace=8, Enter=13, Delete=46,
	// arrows=37-40). CDP's Input.dispatchKeyEvent needs it to actually PERFORM
	// editing/navigation key actions and modifier shortcuts (Ctrl+A/C/V) —
	// key/code alone deliver the event but do not delete/submit/move/select.
	KeyCode int
	Text    string
	// URL is the target for the "navigate" kind (ADR-039 D-A2: user-driven
	// address bar). Unlike every other kind, dispatchInput runs this through
	// BrowserManager.ValidateURL — the same SSRF/scheme gate the agent's
	// browser_navigate tool applies — before dispatch, since the live-WS
	// input path otherwise has no URL gate of its own.
	//
	// Type-safety note (7-reviewer LOW finding): LiveInput is a flat struct,
	// so URL can technically coexist with X/Y/HasXY on one value — that is
	// safe TODAY only because buildInputAction/dispatchInput both switch
	// exclusively on Kind and never read URL for a non-"navigate" kind (or
	// X/Y for "navigate"). buildInputAction additionally rejects a
	// "navigate" input that also carries HasXY, as defense-in-depth against
	// a future refactor accidentally reading X/Y (or skipping the SSRF gate)
	// for what the wire actually meant as a navigate. If LiveInput is ever
	// split into a real discriminated union, preserve this invariant.
	URL string
	// validatedNavigateURL is set by validateNavigateURL once URL passed the
	// SSRF/scheme gate; dispatch refuses a navigate whose URL does not match
	// it. Unexported, so no wire decode or other package can set it.
	validatedNavigateURL string
	// validatedTarget is the tab validatedNavigateURL was checked for; the
	// navigate is dispatched to that tab or refused (inputTargetLocked).
	validatedTarget context.Context
	Modifiers       int // bit field: Alt=1, Ctrl=2, Meta=4, Shift=8 — clamped to [0,15] by buildInputAction.

	// CaptureWidth/CaptureHeight are the intrinsic pixel size of the capture
	// frame the client mapped X/Y into (0/0 = absent, meaning an older
	// client already sent X/Y in CSS pixels — mirrors
	// generated.BrowserInputFrame.CaptureWidth's doc comment). When both are
	// present for a pointer-position kind (mouse_move/mouse_down/mouse_up/
	// wheel), dispatchInput rescales X/Y from this space into the tab's
	// actual CSS viewport before CDP dispatch — root-cause doc Fault 3
	// (docs/internal/browser-viewport-input-rootcause-2026-07-31.md): with
	// adaptive resize/encoder downscaling, the capture's pixel size can
	// differ from the page's CSS pixel space by several times (measured
	// 319x158 capture vs ~1280 page), so a raw 1:1 mapping lands clicks far
	// from their intended target. Never rescaled for wheel's DeltaX/DeltaY
	// (scroll deltas, not positions) or for key/text kinds (no coordinates
	// at all).
	CaptureWidth, CaptureHeight float64

	// Reached is set to true once Chrome has got the input and did not refuse it, also
	// when a later step then fails. It may be nil.
	// "Back" without an earlier page sends nothing, so it stays false.
	Reached *bool

	// TabID names the tab the person saw when they acted, see Tab.ID. Only that tab gets
	// the input. The panel always names one; with "" the caller leaves it open.
	TabID string

	// ReceivedAt is when the server got the input, zero if that is not known. It is
	// for the page size that the person had at that moment.
	ReceivedAt time.Time

	// Timing is an optional in-process diagnostic observer. It receives
	// fixed stage names only, never input contents, and must not block or reenter.
	Timing *LiveInputTimingObserver
}

// LiveInputTimingObserver is local diagnostic state, never serialized. A pointer
// keeps LiveInput comparable and separates the observer from retained key state.
type LiveInputTimingObserver struct { // not-wire-format: callback for local measurements only.
	Observe       func(stage string)
	ObserveBudget func(stage string, remaining time.Duration)
}

// StatusSink receives a live-view lifecycle notification for one attached
// viewer (ADR-038 finding #2's split-brain fix). It carries two events today:
//
//  1. "the session died unexpectedly" (watchForUnexpectedDeath);
//  2. "the window resized but the picture may look soft" — the
//     deviceScaleFactor override timed out (notifyScaleDegraded, round-2
//     finding F5). That one is a DEGRADATION, not a death: nothing needs
//     re-attaching, the viewer is simply being told what happened and how it
//     recovers, per ADR-061's rule that a failure must name its cause to the
//     user rather than only in a WARN log nobody is reading.
//
// The first event means the underlying chromedp tab context was canceled out
// from under an attached viewer WITHOUT going through Detach first. The
// prototypical cause: pkg/agent/loop.go's
// registerSharedTools now calls Shutdown() on an agent's PRIOR
// BrowserManager before installing a fresh one on hot-reload
// (ReloadProviderAndConfig) — Shutdown() cancels every session context,
// including one a viewer's WS connection is still attached to. Without this
// sink, that connection would never learn why; the message is meant to be
// surfaced as a browser_status(error) frame so the client re-attaches (which
// resolves the CURRENT manager). Implementations must not block: the
// LiveView invokes every registered sink synchronously with no lock held. A
// slow consumer should hand off to its own buffered channel (the gateway's
// per-connection sendCh already does this).
type StatusSink func(message string)

// TabsSink receives a tab-set snapshot for one attached viewer (ADR-041 D4).
// Invoked once immediately on Attach (with the CURRENT tab set, so a viewer
// renders the tab strip right away instead of waiting for the next change —
// a session with a single tab may never emit one during this viewer's whole
// attachment) and again on every subsequent tab-set change
// (open/close/switch/adopt/title-url-update). Same non-blocking contract as
// StatusSink: the LiveView invokes every registered sink
// synchronously with no lock held, so a slow consumer must hand off to its
// own buffered channel exactly like the gateway's per-connection sendCh
// already does.
type TabsSink func(tabs []Tab, activeIdx int)

// LiveViewRegistry manages one LiveView per tab set for a single
// BrowserManager. Safe for concurrent use.
//
// ⚠️ A BrowserManager is NOT "scoped to one agent" any more, and this comment
// used to say it was (ADR-038 D4's per-agent manager map). ADR-075 FR-001
// re-keyed that map to the BROWSING KEY: one manager per WORKSPACE, shared by
// every agent on it. What gives a LiveView its identity is therefore the map
// key itself — sessionKey(BrowsingKey, TabOwner) — not the manager it hangs
// off. Reading this registry as "one agent's views" merges every session on the
// workspace, which is the exact defect FR-080 exists to prevent.
type LiveViewRegistry struct {
	mgr *BrowserManager

	mu    sync.Mutex
	views map[string]*LiveView
}

// newLiveViewRegistry constructs a registry bound to mgr. Unexported —
// callers get one via BrowserManager.Live().
//
// ADR-041 D4: wires mgr's tabs-changed callback to this registry so a
// BrowserManager tab-set change (open/close/switch/adopt) fans out to the
// LiveView for that session, if one exists — see handleTabsChanged.
func newLiveViewRegistry(mgr *BrowserManager) *LiveViewRegistry {
	r := &LiveViewRegistry{mgr: mgr, views: make(map[string]*LiveView)}
	mgr.SetTabsChangedFunc(r.handleTabsChanged)
	return r
}

// handleTabsChanged is the callback registered via mgr.SetTabsChangedFunc in
// newLiveViewRegistry (ADR-041 D4): it fans a BrowserManager tab-set change
// out to the LiveView for that session, if one exists. Uses lookup rather
// than view() — if nobody has ever attached a live view for this session,
// there is nothing to broadcast to or rebind, and creating a LiveView here
// would allocate state nobody is watching (mirrors the lookup-vs-view
// rationale documented on LiveViewRegistry.lookup).
func (r *LiveViewRegistry) handleTabsChanged(sessionID string, tabs []Tab, activeIdx int) {
	sessionID = r.resolveSessionID(sessionID)
	lv, ok := r.lookup(sessionID)
	if !ok {
		return
	}
	lv.onTabsChanged(tabs, activeIdx)
}

// runCDPWithTimeout executes actions via runTab against a
// timeout-bounded child of ctx. Every CDP round trip in this file goes
// through this indirection (LiveView.runCDP) rather than calling
// chromedp.Run directly, for two reasons:
//
//  1. Correctness: a bare chromedp.Run(tabCtx, ...) call has no deadline of
//     its own — under a wedged/overloaded CDP transport it can hang
//     forever. See attach()'s doc comment for the ADR-038 deadlock
//     postmortem this caused.
//  2. Testability: LiveView.runCDP is a field, not a package-level call, so
//     tests can substitute a controllable stand-in to deterministically
//     simulate a slow/hung CDP round trip without a real Chromium — see
//     live_deadlock_test.go.
func runCDPWithTimeout(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
	boundedCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return runTab(boundedCtx, actions...)
}

// resolveSessionID resolves an omitted session id to the WORKSPACE-OWNED tab
// set — the operator's own tabs (ADR-075 §0.2a).
//
// Empty is a real, reachable input here and it comes from exactly one place:
// a gateway-originated live-panel frame that carried no session id. The panel
// IS the operator, so the workspace-owned set is the correct answer for it.
// It is deliberately NOT ErrNoTabOwner, which is the correct answer for a
// TOOL with no transcript session — the two cases are one line apart and mean
// opposite things.
func (r *LiveViewRegistry) resolveSessionID(sessionID string) string {
	if sessionID == "" {
		return r.mgr.OperatorSessionID()
	}
	return sessionID
}

// view returns (creating if necessary) the LiveView for sessionID. Creating
// an entry does NOT start watching the session's tab — that only happens on
// Attach.
func (r *LiveViewRegistry) view(sessionID string) *LiveView {
	r.mu.Lock()
	defer r.mu.Unlock()
	lv, ok := r.views[sessionID]
	if !ok {
		lv = &LiveView{
			mgr:         r.mgr,
			sessionID:   sessionID,
			viewers:     make(map[string]struct{}),
			statusSinks: make(map[string]StatusSink),
			tabsSinks:   make(map[string]TabsSink),
			runCDP:      runCDPWithTimeout,
		}
		r.views[sessionID] = lv
	}
	return lv
}

// lookup returns the LiveView for sessionID without creating one, so a plain
// tool call never has the side effect of allocating live-view state for a session
// nobody is watching.
func (r *LiveViewRegistry) lookup(sessionID string) (*LiveView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lv, ok := r.views[sessionID]
	return lv, ok
}

// Attach binds viewerID to sessionID's live view, starting to watch the
// session's active tab for unexpected death if this is the first viewer of
// that session (ref-counted). Video for the panel is carried exclusively by
// WebRTC (ADR-061) — this registry's job is session and tab bookkeeping only, no
// frame delivery.
//
// onStatus (ADR-038 finding #2, may be nil) is invoked if the underlying tab
// context dies unexpectedly before Detach(sessionID, viewerID) is called.
// onTabs (ADR-041 D4, may be nil) is invoked once immediately with the CURRENT tab
// set and again on every subsequent tab-set change.
// Resolves the manager's session tab itself, so callers only need a session
// ID, not a chromedp context.
func (r *LiveViewRegistry) Attach(sessionID, viewerID string, onStatus StatusSink, onTabs TabsSink) error {
	return r.AttachContext(context.Background(), sessionID, viewerID, onStatus, onTabs)
}

// Detach unbinds viewerID from sessionID's live view. When this was the last
// viewer, the death watch on the session's tab is stopped. Keys and mouse
// buttons that this viewer still holds down are let go.
func (r *LiveViewRegistry) Detach(sessionID, viewerID string) {
	sessionID = r.resolveSessionID(sessionID)
	lv, ok := r.lookup(sessionID)
	if !ok {
		return
	}
	lv.detach(viewerID)
	// Starts the idle clock from the moment the last viewer left, rather than
	// from whenever the session was last touched before that — see
	// ViewerDetached / ReapIdleSessions.
	r.mgr.ViewerDetached(sessionID)
}

// RetireAllForDisabledBrowsing is the off-pass half for attached live viewers
// (#1302): deliver message — the ErrBrowsingDisabled sentence — to every
// attached viewer's status sink through the SAME sink channel the generic
// death notice uses, then detach every viewer. The gateway's sink closure
// recognises the sentence and closes the signaling socket after the frame is
// written, so the panel sees the off notice and its Retry makes a fresh
// connection; because the viewers are already gone, the manager shutdown that
// follows in the same off pass has no one left to send the generic "session
// ended unexpectedly" message to.
//
// Detaches happen before any delivery, and delivery is one goroutine per
// sink (the same discipline as broadcastStatus — a slow consumer must never
// stall the caller, which here is the config-reload path).
func (r *LiveViewRegistry) RetireAllForDisabledBrowsing(message string) {
	type retiredViewer struct {
		sessionID string
		viewerID  string
		sink      StatusSink
	}
	r.mu.Lock()
	retired := make([]retiredViewer, 0, len(r.views))
	for sid, lv := range r.views {
		lv.mu.Lock()
		for vid := range lv.viewers {
			if sink := lv.statusSinks[vid]; sink != nil {
				retired = append(retired, retiredViewer{sessionID: sid, viewerID: vid, sink: sink})
			}
		}
		lv.mu.Unlock()
	}
	r.mu.Unlock()
	for _, v := range retired {
		r.Detach(v.sessionID, v.viewerID)
	}
	for _, v := range retired {
		go v.sink(message)
	}
}

// broadcastStatus fans a status message out to every attached viewer's
// StatusSink, one goroutine per sink (a slow consumer must never stall the caller — here that caller is a
// viewport apply, holding viewportMu). Callers must hold no LiveView lock.
func broadcastStatus(sinks []StatusSink, message string) {
	for _, sink := range sinks {
		go sink(message)
	}
}

// LiveView is a session-tracking + input-injection engine bound to one
// browser session (one Chromium tab). Video is carried exclusively by
// WebRTC (ADR-061); this type owns viewer bookkeeping and a
// death watch on the session's tab. Reference-counted by attached viewers:
// the death watch starts on the first Attach and stops on the last Detach.
// Safe for concurrent use — all state is guarded by mu.
type LiveView struct {
	mgr       *BrowserManager
	sessionID string

	mu         sync.Mutex
	inputState *liveInputState // bookkeeping under mu; commands of one viewer serialize through its gate
	tabCtx     context.Context
	listenCtx  context.Context // child of tabCtx; canceling it stops the death watch without touching the tab
	stopListen context.CancelFunc
	// Watch ownership survives source death and is retired by detach or replacement.
	watchOwnerCtx  context.Context
	stopWatchOwner context.CancelFunc
	documentWatch  *liveDocumentWatch
	// lastKnownActiveCtx (ADR-047, wave-plan W2-A item 5) tracks the most
	// recently observed active-tab context INDEPENDENTLY of tabCtx — tabCtx
	// only reflects the current watch's binding and stays nil until a watch
	// is ever installed (isActiveLocked/hasEpochLocked gate on it), so a
	// session with no viewer ever attached would otherwise never have a
	// reliable "did the active tab actually change" signal for WebRTC
	// recapture. Seeded at attachment and updated on every tab notification;
	// nil only before either establishes the active target.
	lastKnownActiveCtx context.Context
	viewers            map[string]struct{}
	// statusSinks parallels viewers (ADR-038 finding #2): one optional
	// StatusSink per attached viewerID, notified on unexpected session death
	// or failed document refresh, never on a clean Detach.
	statusSinks map[string]StatusSink
	// tabsSinks parallels viewers (ADR-041 D4): one optional TabsSink per
	// attached viewerID, notified once on attach with the current tab set
	// and again on every subsequent tab-set change (see onTabsChanged).
	tabsSinks map[string]TabsSink

	// sizes is the window size that each viewer asked for, and sizeFrom the viewer
	// whose size the tab has now.
	sizes    map[string]viewerSize
	sizeFrom string

	// askedFor holds the reasons that the person was asked for in the turn askedTurn
	// (AskPerson).
	askedTurn string
	askedFor  map[string]bool

	// cssViewportW/cssViewportH cache the tab's actual CSS layout viewport
	// (Page.getLayoutMetrics' cssLayoutViewport ClientWidth/ClientHeight),
	// read back after every SetViewport call (including its at-most-one
	// chrome-delta compensation re-read) — that read-back is the source of
	// truth dispatchInput's rescaleToCSSViewport uses to map a viewer's
	// capture-space input coordinates into CSS pixels (root-cause doc
	// Fault 3). Zero until the first SetViewport call, or the first input
	// event that needs it and finds the cache empty, populates it. Also
	// explicitly zeroed by invalidateCSSViewportCache (review CRITICAL
	// finding, 2026-07-31 fix wave) whenever a SetViewport read-back fails
	// or comes back degenerate — a stale-but-positive value here is worse
	// than an empty one, since it passes rescaleToCSSViewport's cache-hit
	// guard and silently mis-maps input by the old/new ratio.
	cssViewportW, cssViewportH int
	// cssViewportVersion moves on when a resize sets or clears that size. Input goes
	// on during a resize, and a size it read before must not replace the newer one.
	cssViewportVersion uint64

	// pageSize follows the changes of the page size.
	pageSize shownPageSize

	// cssViewportScale records the deviceScaleFactor SetViewport last applied
	// (Emulation.setDeviceMetricsOverride), so rescaleToCSSViewport can derive
	// the captured surface's CSS size straight from the capture frame's own
	// dimensions when the cached layout viewport is provably inconsistent with
	// it — see viewportBasisForCapture. Zero means "never set / unknown", in
	// which case that fallback is unavailable and the layout viewport is used
	// as before.
	cssViewportScale float64

	// lastAppliedScale records the deviceScaleFactor whose CDP override
	// actually LANDED on this tab, and — unlike cssViewportScale — deliberately
	// survives invalidateCSSViewportCache. The override stays in force on the
	// target until something clears it, so when rescaleToCSSViewport refills an
	// invalidated cache (it can read the layout viewport, but Page.getLayoutMetrics
	// cannot tell it the scale) this is the honest value to restore. Without it
	// the scale stayed 0 forever after any invalidation, silently disabling
	// viewportBasisForCapture's capture-derived fallback.
	lastAppliedScale float64

	// lastRequestedW/H/Scale record the viewport the panel last ASKED for
	// (as opposed to what the tab ended up at). onTabsChanged replays it onto
	// the newly-active tab: the deviceScaleFactor override is per TARGET
	// (measured 2026-08-16), so a freshly-opened tab renders at 1x while the
	// encoder is still capturing at 2x — blur on every tab open — unless the
	// request is re-applied to the new target.
	lastRequestedW, lastRequestedH int
	lastRequestedScale             float64

	// viewportReapplyInFlight/viewportReapplyPending/viewportReapplyTargetCtx
	// COALESCE the onTabsChanged re-apply onto a single background worker, so
	// a burst of tab-set changes can neither stack several multi-round-trip
	// resizes on top of each other nor lose any of them.
	//
	// Round-2 finding F1 (2026-08-16): the in-flight flag alone DROPPED the
	// later changes instead of coalescing them. Switching A -> B -> C faster
	// than one re-apply completes (on the 2-CPU hosted box the settle alone is
	// ~350ms, so overlapping is the NORMAL case there, while macOS at
	// ~100-200ms rarely hits it — a parity defect by construction) left C with
	// neither the panel's viewport nor its own per-target deviceScaleFactor
	// override, silently reinstating the blur-on-every-tab-open the re-apply
	// exists to fix, and logging nothing at all.
	//
	// The shape mirrors CaptureSession.RecaptureForTabChange's: a second call
	// while a worker runs records the NEW target and sets pending, and the
	// worker loops once more against whatever target is current by then. That
	// is safe rather than lossy precisely because the worker re-reads the
	// target (and the panel's last requested geometry) at the top of every
	// pass — a burst converges on the last tab, which is the correct answer.
	viewportReapplyInFlight  bool
	viewportReapplyPending   bool
	viewportReapplyTargetCtx context.Context
	// viewportReapplyDone closes when that worker has ended. nil: none runs.
	viewportReapplyDone chan struct{}
	// Blocks capture publication until the newly active target has settled.
	pendingViewportTarget context.Context

	// scaleDegradedNotified/At throttle the user-facing "the picture may look
	// soft" notice applyViewport pushes when the deviceScaleFactor override
	// times out (round-2 finding F5). The override is renderer-bound, so it
	// only ever fails on a loaded box — i.e. only on hosted Linux, never on
	// the operator's Mac — and it used to produce a WARN log and nothing
	// else, in a gateway whose production log level is WARN-only for the
	// operator and invisible to the person actually watching the panel.
	// Cleared on the next successful override so a recovery re-arms the
	// notice; floored at scaleDegradedNoticeInterval so a wedged renderer
	// under a drag-resize cannot turn one degradation into a stream of
	// banners.
	scaleDegradedNotified   bool
	scaleDegradedNotifiedAt time.Time

	// basisWarnedKey latches viewportBasisForCapture's warning per CAPTURE
	// GEOMETRY rather than once per LiveView. The condition is per-geometry but
	// the call site is per input event (hundreds per scroll), so logging every
	// time would bury the line an operator needs — while latching it forever
	// made a mismatch that RECURS (a new capture size, a later resize) look
	// like a single historical event that had already been dealt with.
	basisWarnedKey string

	// basisProbeKey/W/H/At memoize the outcome of viewportBasisForCapture's
	// "who is right, the cache or the capture?" CDP probe for one
	// capture-vs-cache geometry pair, for viewportBasisProbeTTL. The probe costs
	// a round trip and its call site is per input event, so without this a
	// single disagreement would put a CDP call in front of every mouse move.
	basisProbeKey string
	basisProbeW   float64
	basisProbeH   float64
	basisProbeAt  time.Time

	// nextBasisRecaptureAt rate-limits the recapture request
	// viewportBasisForCapture issues when it proves the CAPTURE is the wrong
	// one. A recapture re-negotiates the WebRTC stream and the triggering
	// condition can persist, so an unlimited request would loop the video.
	nextBasisRecaptureAt time.Time

	// viewportMu serializes SetViewport's multi-round-trip
	// apply→compensate→read-back sequence (see SetViewport). Separate from mu
	// because it is held across CDP calls, which mu never may be.
	viewportMu sync.Mutex

	// nextFetchAfter backs off rescaleToCSSViewport's cache-miss fetch after
	// a failure (2026-07-31 fix wave, item 3): zero until the first fetch
	// failure; set to time.Now().Add(viewportInputFetchBackoff) on failure,
	// and consulted (then implicitly cleared by a subsequent successful
	// fetch) on every later cache-miss call so a sustained CDP hiccup
	// doesn't repeat the same failing round trip — and its WARN log — once
	// per input event. See rescaleToCSSViewport's doc comment.
	nextFetchAfter time.Time
	// viewportFetchFailures counts CONSECUTIVE cache-miss fetch failures in
	// rescaleToCSSViewport, reset on any success. A single failure is a
	// transient the user simply retries past; a sustained streak means the CDP
	// transport is wedged or the tab is dead, which LiveInputErrorReal's own
	// doc comment names as the single most important thing to surface ("a dead
	// browser looked identical to a healthy, idle one" — ADR-038 finding #4).
	// Escalating on the streak keeps a routine hiccup quiet while ensuring a
	// genuinely dead tab still reaches the user.
	viewportFetchFailures int

	// Rate limiting: one shared counter for all viewers of this LiveView.
	inputWindowStart time.Time
	inputRateClock   func() time.Time // nil means time.Now; set only by tests
	inputCount       int              // coalescible kinds (mouse_move, wheel)
	discreteCount    int              // button/key transitions

	// runCDP executes a bounded chromedp CDP round trip. See
	// runCDPWithTimeout's doc comment for why this is a field instead of a
	// direct chromedp.Run call. Every call site in this file MUST call it
	// with no LiveView lock held.
	runCDP func(ctx context.Context, timeout time.Duration, actions ...tabAction) error
}

// isActiveLocked reports whether this LiveView is currently watching its
// tab for unexpected death (must be called with mu held). Checking
// listenCtx.Err() rather than a separate bool means a tab whose context died
// out-of-band (session recreated, crash) is detected and cleanly re-armed on
// the next attach, instead of leaving the registry believing the watch is
// still live when chromedp silently dropped the target along with the
// canceled context.
func (lv *LiveView) isActiveLocked() bool {
	return lv.listenCtx != nil && lv.listenCtx.Err() == nil
}

// hasEpochLocked reports whether a watch epoch is currently installed on
// this LiveView (lv.listenCtx != nil) — regardless of whether its underlying
// context has already died (lv.listenCtx.Err() != nil). Must be called with
// mu held.
//
// Deliberately WEAKER than isActiveLocked, which additionally requires
// Err() == nil — the right check for attach()'s piggyback decision and
// detach()'s teardown decision, where an already-dead epoch correctly means
// "not a live watch to preserve/piggyback on". onTabsChanged and
// rebindWatch need this weaker check instead (live-UAT fix, 2026-07-12 —
// "closing the ACTIVE tab shows a false 'session ended' banner and leaves
// the live view stuck on the old tab"): BrowserManager.CloseTab cancels the
// closed tab's own chromedp context BEFORE it calls notifyTabsChanged — and
// since lv.listenCtx is a CHILD of the active tab's context, that
// cancellation SYNCHRONOUSLY kills lv.listenCtx too, before
// onTabsChanged/rebindWatch ever run. By the time either of them runs, the
// just-closed epoch therefore already looks "dead" by isActiveLocked's
// definition even though nothing has cleaned it up yet and the browsing
// context itself (plus every sibling tab) is perfectly alive — closing any
// one tab, including the active one, never tears down the browser (ADR-041's
// browserCtx fix). Gating the rebind decision on isActiveLocked() (== alive)
// therefore deterministically skipped the rebind in exactly this case.
// Gating on "an epoch is installed at all" instead correctly recognizes
// there is still a (now-defunct) epoch owed a replacement, whether or not
// its underlying context happened to have already died by the time this
// runs. See watchForUnexpectedDeath's doc comment for the matching false
// "session ended" broadcast half of this fix.
func (lv *LiveView) hasEpochLocked() bool {
	return lv.listenCtx != nil
}

// attach registers viewerID's sinks and, if no watch is currently active for
// this session, starts watching its tab for unexpected death (ADR-038
// finding #2). onStatus may be nil.
//
// ADR-061: this used to also start (or piggyback on) a CDP JPEG screencast
// here, which required releasing lv.mu before a blocking chromedp.Run call
// (see the ADR-038 deadlock postmortem this file's other CDP call sites
// still document — runCDPWithTimeout's doc comment). Attaching a viewer
// now registers its watches under one lv.mu acquisition without waiting for
// CDP. The document watch discovers the current page asynchronously after
// registration; its failures are only logged.
func (lv *LiveView) attach(tabCtx context.Context, viewerID string, onStatus StatusSink, onTabs TabsSink) {
	lv.mu.Lock()
	defer lv.mu.Unlock()
	lv.viewers[viewerID] = struct{}{}
	if lv.inputState != nil {
		delete(lv.inputState.retired, tabCtx)
	}
	if onStatus != nil {
		lv.statusSinks[viewerID] = onStatus
	}
	if onTabs != nil {
		lv.tabsSinks[viewerID] = onTabs
	}

	if lv.isActiveLocked() {
		// Already watching this session — this viewer piggybacks on it. Only a
		// page watch that has ended is replaced; a healthy picture stays.
		if w := lv.documentWatch; w != nil && w.ended() {
			w.cancel()
			lv.installDocumentWatchLocked(lv.listenCtx, lv.tabCtx, true)
		}
		return
	}

	lv.tabCtx = tabCtx
	lv.lastKnownActiveCtx = tabCtx
	lv.replaceWatchOwnerLocked()
	listenCtx, cancel := context.WithCancel(tabCtx)
	lv.listenCtx = listenCtx
	lv.stopListen = cancel
	lv.installDocumentWatchLocked(listenCtx, tabCtx, true)

	// ADR-038 finding #2: watch for this tab context dying WITHOUT going
	// through detach() first — e.g. BrowserManager.Shutdown() canceling
	// every session context out from under an attached viewer during a
	// hot-reload manager replacement (pkg/agent/loop.go's
	// registerSharedTools). One watcher per watch "epoch" (i.e. per
	// listenCtx); it self-identifies as stale once a clean detach or a
	// fresh attach cycle has moved lv.listenCtx on.
	go lv.watchForUnexpectedDeath(listenCtx)
}

// onTabsChanged is invoked (ADR-041 D4, via LiveViewRegistry.handleTabsChanged
// ← BrowserManager.tabsChanged) whenever this session's tab set changes.
// Broadcasts a snapshot to every attached viewer's TabsSink and, if the
// active tab moved to a different underlying chromedp target, rebinds the
// death watch to follow it. Never tears down the browsing context — only
// the watch's target moves.
func (lv *LiveView) onTabsChanged(tabs []Tab, activeIdx int) {
	lv.mu.Lock()
	sinks := make([]TabsSink, 0, len(lv.tabsSinks))
	for _, s := range lv.tabsSinks {
		sinks = append(sinks, s)
	}
	lv.mu.Unlock()

	// The notifying operation already owns target admission. A callback must
	// only read the active target, never re-enter admission or recreate Chrome.
	newCtx, target, err := lv.mgr.activeTargetSnapshot(lv.sessionID)
	if err == nil {
		// Before the viewers learn of the new tab, and not only with the next
		// frame generation: that one is measured after this operation ends,
		// and the left tab would be heard until then.
		if cs := lv.mgr.CaptureSessionForPanel(lv.sessionID); cs != nil {
			cs.showSoundOf(string(target))
		}
	}

	for _, s := range sinks {
		s(tabs, activeIdx)
	}

	if err != nil {
		// Nothing to rebind to — e.g. the browsing context is mid-recreation
		// after a crash. watchForUnexpectedDeath already handles notifying
		// attached viewers if the tab context died out from under them.
		return
	}

	lv.mu.Lock()
	// hasEpochLocked, not isActiveLocked (live-UAT fix, 2026-07-12): see its
	// doc comment — closing the ACTIVE tab already kills lv.listenCtx (a
	// child of that tab's own context) by the time this runs, so gating on
	// "alive" would deterministically skip the rebind this close owes.
	needsRebind := lv.hasEpochLocked() && lv.tabCtx != newCtx
	// activeTabChanged (ADR-047, wave-plan W2-A item 5): "did the active tab
	// actually change" signal for the WebRTC recapture hook below — see
	// lastKnownActiveCtx's doc comment for why this can't reuse
	// needsRebind/tabCtx. Guarded on lastKnownActiveCtx != nil so the very
	// first onTabsChanged call (which only establishes the baseline) never
	// counts as a "change".
	oldInputTarget := lv.lastKnownActiveCtx
	activeTabChanged := oldInputTarget != nil && oldInputTarget != newCtx
	lv.lastKnownActiveCtx = newCtx
	lv.mu.Unlock()

	if activeTabChanged {
		lv.retireInputTarget(oldInputTarget, newCtx)
		// The cached CSS viewport described the tab we just LEFT. Every
		// coordinate mapped through it from here on would be wrong, so it is
		// dropped rather than carried across — a stale-but-positive cache is
		// worse than an empty one (see invalidateCSSViewportCache).
		lv.invalidateCSSViewportCache()

		// Browser callbacks run under tab admission, so the measured update
		// must enter asynchronously after this callback returns.
		if !lv.reapplyViewportToNewTarget(newCtx) {
			cs := lv.mgr.CaptureSessionForPanel(lv.sessionID)
			if cs != nil {
				go func() {
					if err := lv.mgr.Live().RefreshCaptureFrameContext(newCtx, lv.sessionID, cs); err != nil {
						logger.WarnCF("browser", "live view: could not measure the newly active tab", map[string]any{"session_id": lv.sessionID, "error": err.Error()})
					}
				}()
			}
		}
	}

	if needsRebind {
		// A real tab change already scheduled its measured refresh above. Do
		// not let listener discovery start a second competing transition.
		lv.rebindWatch(newCtx, !activeTabChanged)
	}
}

// rebindWatch re-targets an ALREADY-ACTIVE death watch to newCtx (ADR-041
// D4 — the tab-strip switch), without touching the browsing context (a
// chromedp target's lifetime is independent of this) and without dropping
// any attached viewer's registration — only the watched target moves, so
// every viewer keeps watching the SAME logical live session, now following
// the new active tab. A no-op if no watch is currently installed (e.g. no
// viewers attached — the next Attach simply resolves the by-then-current
// active tab via mgr.Session, so there's nothing to rebind yet).
//
// ADR-061: this used to stop a CDP screencast on the old tab and start a
// fresh one on the new tab, which — because both were real CDP round trips
// — could not be done under a single lock held throughout (ADR-038's no-
// lock-across-a-CDP-call discipline), and needed a self-correcting loop plus
// two documented races (F1 ordering, Findings A/B) to stay correct across
// concurrent attach/detach/rebind. Retargeting a death watch has no CDP call
// at all: canceling the old watch and installing the new one is pure
// in-memory bookkeeping, so the whole operation now runs under one lv.mu
// acquisition with no unlock in between — the interleaving windows those
// fixes existed to close no longer exist, and the fixes (along with the
// self-correcting retry loop) are gone with them. The replacement document
// watch schedules asynchronous discovery; no CDP call runs under lv.mu.
func (lv *LiveView) rebindWatch(newCtx context.Context, initializePicture bool) {
	lv.mu.Lock()
	if !lv.hasEpochLocked() || lv.tabCtx == newCtx {
		lv.mu.Unlock()
		return
	}
	oldStopListen := lv.stopListen
	lv.replaceWatchOwnerLocked()
	lv.tabCtx = newCtx
	listenCtx, cancel := context.WithCancel(newCtx)
	lv.listenCtx = listenCtx
	lv.stopListen = cancel
	lv.installDocumentWatchLocked(listenCtx, newCtx, initializePicture)
	lv.mu.Unlock()

	// Cancel the OLD watch after installing the new one, under no lock — the
	// old watcher's own "am I still the installed epoch" check
	// (watchForUnexpectedDeath) already sees lv.listenCtx pointing at the
	// NEW epoch by the time it wakes, so it correctly treats this as
	// superseded, not a genuine death.
	if oldStopListen != nil {
		oldStopListen()
	}
	go lv.watchForUnexpectedDeath(listenCtx)
}

// watchForUnexpectedDeath blocks until watchedListenCtx is Done, then decides
// whether that was a genuine, unexpected browser death or merely a tab
// close/switch that happened to cancel THIS epoch's own listenCtx (a child
// of the tab's own chromedp context) — only the former is ever broadcast to
// attached viewers as "session ended". detach() always nils lv.listenCtx out
// BEFORE canceling it, so watchedListenCtx dying while STILL installed as
// lv.listenCtx never means a clean detach; it means either (a) the whole
// browsing context died (BrowserManager.Shutdown/CloseSession, or a genuine
// crash) or (b) CloseTab/SwitchTab (ADR-041) canceled the specific tab this
// epoch was bound to while the browser and its sibling tabs stayed alive.
//
// Live-UAT fix (2026-07-12, "closing the ACTIVE tab shows a false 'session
// ended unexpectedly' banner and leaves the live view stuck on the closed
// tab's stale content"): before this fix, this function could not tell (a)
// from (b) — any dead watchedListenCtx was always treated as a genuine
// death. Since the ADR-041 browserCtx fix, the browser (and every OTHER tab)
// reliably SURVIVES closing any one tab, including the active one — so a
// dead listenCtx no longer implies a dead browser. mgr.browserAlive is a
// cheap, side-effect-free check (BrowserManager's own lock only — never a
// CDP round trip, never Session()'s create-or-recover-on-death behavior, so
// it can never accidentally relaunch a Chromium for what might be a
// deliberate whole-manager Shutdown()) that distinguishes the two:
//
//   - Browsing context still alive (case b): deliberately leave
//     lv.listenCtx/lv.stopListen UNTOUCHED and return WITHOUT broadcasting.
//     CloseTab/SwitchTab's own notifyTabsChanged -> onTabsChanged call
//     (which always fires, independent of this watcher goroutine's own
//     scheduling) is what performs the actual rebind to the surviving/
//     newly-active tab, via hasEpochLocked's weaker "an epoch is installed,
//     dead or alive" gate (see its doc comment) rather than this now
//     intentionally-untouched dead epoch being mistaken for "nothing to
//     rebind". Leaving the watcher a no-op here — rather than having it ALSO
//     attempt its own rebind — avoids a second, independent
//     teardown/install racing onTabsChanged's; rebindWatch installs the new
//     epoch and only THEN cancels the old watch (see its doc comment), so
//     onTabsChanged's path is safe to run unconditionally.
//   - Browsing context genuinely gone (case a): the pre-fix behavior,
//     preserved — clear the epoch and broadcast "session ended" so attached
//     viewers know to re-attach.
func (lv *LiveView) watchForUnexpectedDeath(watchedListenCtx context.Context) {
	<-watchedListenCtx.Done()
	lv.mu.Lock()
	if lv.listenCtx != watchedListenCtx {
		lv.mu.Unlock()
		return
	}
	// Hand-built views may install a listen context directly. They still need
	// the same retirement fence as a view created through Attach.
	if lv.watchOwnerCtx == nil {
		lv.replaceWatchOwnerLocked()
	}
	owner := lv.watchOwnerCtx
	sessionID, mgr := lv.sessionID, lv.mgr
	lv.mu.Unlock()

	// Retain the original picture before observing browser death. Looking it
	// up only afterward can select a recovery capture installed during the check.
	var original *CaptureSession
	var frame CaptureFrameState
	if mgr != nil {
		original = mgr.CaptureSessionForPanel(sessionID)
		if original != nil {
			frame = original.FrameState()
		}
		if mgr.browserAlive(sessionID) {
			return
		}
	}
	if owner.Err() != nil {
		return
	}
	if mgr != nil && mgr.CaptureSessionForPanel(sessionID) != original {
		return
	}
	if original != nil {
		// An unmeasured capture has not claimed this source yet. In particular,
		// a recovery capture waiting for its first frame is not the dead picture.
		// A document transition unpublished width/height of a source that already
		// claimed a picture; that overlay is not a missing claim.
		if frame.Generation == 0 || frame.TargetID == "" || !original.frames.hasClaimed() {
			return
		}
		sameFrame := func(current CaptureFrameState) bool {
			return current.Generation == frame.Generation && current.TargetID == frame.TargetID
		}
		original.stopWhen(func() bool {
			return owner.Err() == nil && sameFrame(original.frameStateLocked())
		})
		// Stop may drain transport work. A rebind or newer frame during that
		// drain must not inherit the old watcher's death notification.
		if owner.Err() != nil || !sameFrame(original.FrameState()) {
			return
		}
	}
	if mgr != nil {
		current := mgr.CaptureSessionForPanel(sessionID)
		// Stopping our own capture normally removes it from the manager.
		if current != nil && current != original {
			return
		}
	}
	lv.mu.Lock()
	if lv.listenCtx != watchedListenCtx || lv.watchOwnerCtx != owner || owner.Err() != nil {
		lv.mu.Unlock()
		return
	}
	lv.listenCtx = nil
	lv.stopListen = nil
	sinks := lv.snapshotStatusSinksLocked()
	lv.mu.Unlock()
	for _, sink := range sinks {
		if owner.Err() != nil {
			return
		}
		sink("browser session ended unexpectedly (the browser was restarted or shut down) — re-attach to resume watching")
	}
}

// replaceWatchOwnerLocked retires cleanup belonging to the previous watch.
// This context is deliberately independent of the source tab's lifetime.
func (lv *LiveView) replaceWatchOwnerLocked() {
	if lv.stopWatchOwner != nil {
		lv.stopWatchOwner()
	}
	lv.watchOwnerCtx, lv.stopWatchOwner = context.WithCancel(context.Background())
}

// detach removes viewerID and, if it was the last viewer, stops watching
// the session's tab for unexpected death.
func (lv *LiveView) detach(viewerID string) {
	lv.mu.Lock()
	delete(lv.viewers, viewerID)
	delete(lv.statusSinks, viewerID)
	delete(lv.tabsSinks, viewerID)
	delete(lv.sizes, viewerID)
	if lv.sizeFrom == viewerID {
		lv.sizeFrom = ""
	}

	var stopListen context.CancelFunc
	if len(lv.viewers) == 0 {
		if lv.stopWatchOwner != nil {
			lv.stopWatchOwner()
		}
		lv.watchOwnerCtx, lv.stopWatchOwner = nil, nil
		stopListen = lv.stopListen
		lv.listenCtx = nil
		lv.stopListen = nil
	}
	lv.mu.Unlock()

	lv.detachInput(viewerID)

	if stopListen != nil {
		stopListen()
	}
}

// snapshotStatusSinksLocked returns every registered StatusSink — used by
// watchForUnexpectedDeath's "session ended" broadcast. Must be called with
// mu held; the returned sinks must be invoked with no lock held.
func (lv *LiveView) snapshotStatusSinksLocked() []StatusSink {
	sinks := make([]StatusSink, 0, len(lv.statusSinks))
	for _, s := range lv.statusSinks {
		sinks = append(sinks, s)
	}
	return sinks
}
