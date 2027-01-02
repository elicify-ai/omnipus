// Shared browser panel for the docked view and fullscreen pop-out.
// Video and gestures use separate WebRTC connections; navigation and control
// use the ordered WebSocket. People and agents use the browser at the same time;
// nobody takes it over or hands it back. Annotation stays local.

import { BrowserInputWebRTCSession, INPUT_REPORT_UNREADABLE_REASON, type BrowserInputState } from '@/lib/browserInputWebRTC'
import { useBrowserTextComposition } from './useBrowserTextComposition'
import { BrowserKeptInput, type KeptPointer } from './browserKeptInput'
import { BrowserTabCommands } from './browserTabCommands'
import { BrowserLiveAnnotatePopover } from './BrowserLiveAnnotatePopover'
import { BrowserLiveRetryStatus } from './BrowserLiveRetryStatus'
import { BrowserLiveInputsDroppedNotice, BrowserLiveWaitingOverlay } from './BrowserLiveNoticeOverlay'
import { BrowserLiveTabStrip } from './BrowserLiveTabStrip'
import { BrowserLiveToolbar } from './BrowserLiveToolbar'
import { drawCropToPngFile, type PendingAnnotation } from './browserLiveViewAnnotate'
import {
  BLANK_TAB_URL,
  FIRST_FRAME_TIMEOUT_MS,
  MOVE_FLUSH_MS,
  VIEWPORT_SETTLE_MS,
  textFieldHasFocus,
  type BrowserTabStripState,
  type LiveStatus,
  type VisualState,
} from './browserLiveViewModel'
import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { cn } from '@/lib/utils'
import { BrowserLiveWsConnection, describeVideoHealth, isBrowserDisabledStatus, translateBrowserErrorMessage } from '@/lib/browserLiveWs'
import { ClickRing, CLICK_RING_LIFETIME_MS } from '@/components/ui/click-ring'
import { BROWSER_LIVE_NOTICE_TEXT, NEW_TAB_INPUT_DROPPED_TEXT, INPUTS_DROPPED_NOTICE_MS, NOT_CONNECTED_AFTER_MS, PICTURE_DIM_AFTER_MS, RELOAD_REASON, pickBrowserLiveNotice } from './browserLiveNotice'
import { BrowserWebRTCSession, translateWebRTCFallbackReason, type BrowserConnectionEvent, type BrowserPeerIdentity } from '@/lib/browserWebRTC'
import {
  computeCropRect,
  computeModifiers,
  computeObjectContainRect,
  isPrintableKey,
  mapClientToFramePixels,
  mapMouseButton,
  type DeviceCoords,
  type FrameCropRect,
  type RectLike,
} from '@/lib/browserLiveCoords'
import { mapClientToBrowserCss } from '@/lib/browserFrameCoords'
import { annotationCssPoint, sameAnnotationFrame, type BrowserAnnotationFrame } from '@/lib/browserAnnotationFrame'
import { BrowserFrameGate, type BrowserFrameGateState } from '@/lib/browserFrameGate'
import { resolveOmniboxInput } from '@/lib/browserLiveUrl'
import { submitAnnotation, AnnotationBusyError } from '@/lib/browserAnnotate'
import { useUiStore } from '@/store/ui'
import { useChatStore } from '@/store/chat'
import { queryClient } from '@/lib/queryClient'
import type { Agent } from '@/lib/api'
import type {
  BrowserInputFrame,
  BrowserStatusFrame,
  BrowserVideoHealthFrame,
} from '@/lib/api/generated/asyncapi-types'

// #1302 "off means off" — the one plain sentence the panel shows when the
// gateway refuses the live view because the whole browser family is switched
// off. The gateway sends a single browser_status{state:'error'} frame naming
// tools.browser.enabled and then closes the connection (browserLiveWs.ts
// recognises that refusal and stops the socket reconnecting into it —
// reconnecting would just be refused identically forever). Before this, the
// panel flashed the raw operator string "(tools.browser.enabled=false)"
// between reconnect attempts and ended on an unrelated "Lost connection…".
// There is no Settings-page switch for tools.browser.enabled — the operator
// edits it in the server config (docs/browser.md) — so the message names the
// setting itself instead of pointing at a screen. Voice (omnipus-voice):
// neutral surface, sentence case, what happened + the one way forward, no
// blame, no emoji.
const BROWSER_DISABLED_NOTICE =
  'The browser is switched off in the settings (tools.browser.enabled) — an operator can turn it back on.'

// The release refusal has no typed reason on the wire and says nothing about the picture.
const OTHER_VIEWER_RELEASE_REFUSAL = 'another viewer is driving — only they can release control'

// The server's words for a press or scroll it did not pass on to the page.
const LOST_INPUT_REFUSAL = /^browser input failed: browser live: the (tab changed|size of the page was not known) at that moment/

// The server's words for an address it did not open, because another tab is active.
const ADDRESS_REFUSAL = /navigation canceled because the active tab changed/

const MODIFIER_KEYS = new Set(['Shift', 'Control', 'Alt', 'AltGraph', 'Meta'])

function isFrameButton(target: EventTarget | null): boolean {
  return target instanceof Element && target.closest('button') !== null
}

export interface BrowserLiveViewProps {
  sessionId: string
  agentId: string
  /** Rendered as a header "Pop out" button when provided — exactly like `onClose` below. */
  onPopOut?: () => void
  /** Rendered as a header "Close" button when provided. */
  onClose?: () => void
  /**
   * ADR-039 D-B1/B2 "Annotate a region" — only works when hosted in the SAME
   * JS realm as the AssistantUI runtime (annotate's Send calls
   * `useChatStore.sendMessage` directly, see browserAnnotate.ts). Defaults
   * to `false` (dead-end-proof by default) so a future third host doesn't
   * silently inherit annotate support it can't deliver on — the docked
   * panel (BrowserLivePanel.tsx) explicitly opts in.
   *
   * UAT finding FE-4: the standalone route (`routes/_app/browser-live.tsx`)
   * is a separate `window.open` document with no chat store at all —
   * starting an annotation there and hitting Send could NEVER succeed
   * (submitAnnotation's own re-check always sees a mismatched/absent active
   * chat) and only "Cancel" escaped, discarding the drafted comment. Hiding
   * the "Annotate" button there entirely removes the dead-end.
   */
  canAnnotate?: boolean
  className?: string
  /**
   * A live WebRTC `MediaStream` for the agent's active tab — the ONLY video
   * source this component ever renders (ADR-047; the JPEG-screencast `<img>`
   * sink was deleted outright, not flagged off). Production callers
   * (BrowserLivePanel.tsx, routes/_app/browser-live.tsx) always omit this
   * prop and let the component drive its OWN internal WebRTC signaling over
   * `browserLiveWs.ts`'s offer/answer/state exchange (see the WS lifecycle
   * effect below) — the resulting stream lands in `webrtcStream` state and
   * flows through the `mediaStream` merge point just below the props
   * destructure. This prop exists purely as a test/override seam (a caller
   * can supply a fake `MediaStream` to exercise the sink/coordinate-mapping/
   * annotate-crop machinery without a real signaling round trip — jsdom has
   * no WebRTC implementation) — see BrowserLiveView.webrtcSink.test.tsx.
   * `null`/`undefined` (the default) defers entirely to the internal
   * signaling result. Coordinate mapping always uses the video-dimension
   * variant (`mapClientToDeviceVideo` — `browserLiveCoords.ts`), and the
   * annotate-crop path always draws from the `<video>` element.
   */
  mediaStream?: MediaStream | null
  /**
   * BUG 1 fix (pop-out "tiny letterboxed video", live UAT re-run) — `false`
   * (the default) keeps the historical intrinsic-size-capped layout
   * (`w-auto h-auto max-w-full max-h-full`): the media element never grows
   * past its own native resolution, only shrinks to fit. That's correct for
   * the docked panel (BrowserLivePanel.tsx), whose container is usually
   * close to the native resolution already, and — more importantly —
   * matches the "container tightly wraps the visible content, no
   * letterboxing" invariant the annotate-a-region crop math
   * (containerRef.getBoundingClientRect() used directly, see
   * finalizeSelection/handlePointerDown's annotate branch) depends on.
   *
   * `true` makes the media element FILL its container (`w-full h-full
   * object-contain`), scaling UP past intrinsic size when the container is
   * bigger — this is what the fullscreen pop-out route
   * (routes/_app/browser-live.tsx) needs: a 1600×880 window showing a
   * 639×316 video was ~90% wasted black space under the capped layout.
   * Filling introduces real letterbox/pillarbox bars whenever the
   * container's aspect ratio doesn't match the content's, so every
   * coordinate-mapping call site routes its raw bounding rect through
   * `computeObjectContainRect` (browserLiveCoords.ts) first — see
   * `mapPointerToDeviceCoords` below — to keep pointer/wheel input landing
   * on the right device pixel regardless.
   *
   * Safe to combine with `canAnnotate` as of 2026-07-31. It previously was
   * NOT: annotate's crop math (mapClientToFramePixels / computeCropRect) read
   * `containerRef.getBoundingClientRect()` directly with no letterbox
   * correction, so pairing the two misplaced the selection whenever bars were
   * showing. `finalizeSelection` now routes that rect through
   * `computeObjectContainRect` first — the same correction the pointer/wheel
   * path always applied — which removes the restriction.
   *
   * The docked panel (BrowserLivePanel) now passes BOTH: without
   * `fillContainer` it rendered the page at intrinsic size inside a much
   * larger panel (operator UAT measured ~695x343 in ~890x1010), too small to
   * interact with.
   */
  fillContainer?: boolean
}

// The visible border/frame around the browser panel is REMOVED per operator
// direction. The header chip (agent identity + status) is the sole
// state signal. The data-visual-state attribute on the (invisible)
// overlay is kept for tests + potential future use.

/**
 * Fault 3 (docs/internal/browser-viewport-input-rootcause-2026-07-31.md) —
 * builds the `capture_width`/`capture_height` keys for a coordinate-carrying
 * `BrowserInputFrame`, or an empty object when the mapping reported no
 * capture dims. A plain `capture_width: undefined` field would survive
 * property-existence checks (and any consumer reading the object before it
 * hits `JSON.stringify`, the only place `undefined` values actually vanish)
 * — spreading this return value keeps the keys genuinely absent, not merely
 * undefined.
 *
 * These keys are load-bearing, not decorative: the gateway's
 * rescaleToCSSViewport only runs when `capture_width > 0 && capture_height >
 * 0`, and without it positional input is dispatched in capture-frame space
 * against the tab's real CSS viewport. On the CI worker those differ (capture
 * 1344x672, real viewport 2560x1297, measured 2026-09-18), so a click landed
 * ~1.9x off its target — on empty background, with nothing dropped, nothing
 * rejected and nothing logged. This stamping shipped 2026-07-31 (ad0ac85a0)
 * and was lost in the 2026-09-07 frame-binding rework (0ecabac98); UAT-13/14
 * 15 have failed on the ui-browser shard ever since.
 */
function captureDimsFields(dims: { captureWidth?: number; captureHeight?: number }): { capture_width?: number; capture_height?: number } {
  if (dims.captureWidth === undefined || dims.captureHeight === undefined) return {}
  return { capture_width: dims.captureWidth, capture_height: dims.captureHeight }
}

// UAT finding FE-7 / D5: the backend surfaces raw Go error strings verbatim
// on a terminal browser_status{state:'error'} frame — e.g. `browser input
// failed: browser live: navigate blocked: ... SSRF: blocked cloud metadata
// endpoint 169.254.169.254` or Go's url.Parse format `parse "...": invalid
// character " " in host name` — as well as on this connection's own `error`
// ErrorFrames (D5 Site 2, handled in browserLiveWs.ts's onmessage). The
// translation now lives in browserLiveWs.ts as `translateBrowserErrorMessage`
// (moved from here) so BOTH leak sites share one function and can never
// drift into different copy for the identical underlying string; see its
// doc comment for the full pattern list and the deliberately-excluded
// already-readable sessionErrorStatus() messages (no-manager-for-agent, live-view-disabled, malformed
// control).

// Operator directive (JPEG-fallback removal): WebRTC is now the ONLY live-
// video path — there is no second sink left to quietly keep working while
// this one degrades. Every `BrowserWebRTCSession.onFallback` reason
// (including the former "capability gate" reasons — `disabled`/
// `not_capable`/`lite_build`, previously suppressed because JPEG carried on
// underneath) is therefore now a REAL, user-facing failure: see the WS
// lifecycle effect's `machine.onFallback` callback below, which always sets
// `webrtcError` and never swallows a reason silently.
// translateWebRTCFallbackReason (browserWebRTC.ts) turns the raw reason
// string into the honest, actionable message actually shown.

export function BrowserLiveView({
  sessionId,
  agentId,
  onPopOut,
  onClose,
  canAnnotate = false,
  className,
  // W2-B: these props remain a caller-facing override/test seam exactly as
  // W1-F shipped them (see the prop's own doc comment above) — renamed at
  // the destructuring site so the REST of this component keeps reading the
  // plain `mediaStream` identifier unchanged (dozens of existing
  // call sites), now bound to the merged const just below instead of the
  // raw prop. A caller passing a non-null `mediaStream` still wins outright
  // (used by BrowserLiveView.webrtcSink.test.tsx to exercise the sink/coord/
  // annotate-crop machinery without a real signaling round trip); the
  // default (`null`/omitted) now falls through to THIS component's own
  // internal WebRTC signaling result instead of forcing JPEG-forever.
  mediaStream: mediaStreamProp = null,
  fillContainer = false,
}: BrowserLiveViewProps) {
  const wsRef = useRef<BrowserLiveWsConnection | null>(null)
  const browserAttachedRef = useRef(false)
  const signalingDroppedRef = useRef(false)
  const [tabCommands] = useState(() => new BrowserTabCommands())
  const [connectionAttempt, setConnectionAttempt] = useState(0)
  // WebRTC build (W2-B) — the viewer-side PC state machine (browserWebRTC.ts),
  // one instance per WS-connection effect lifecycle (see that effect further
  // down), mirroring wsRef's own per-mount lifetime.
  const webrtcRef = useRef<BrowserWebRTCSession | null>(null)
  const inputRef = useRef<BrowserInputWebRTCSession | null>(null)
  const cancelTextRef = useRef<() => void>(() => {})
  const [inputState, setInputState] = useState<BrowserInputState>('idle')
  // #2334: one connection message at most. The clock for "not connected"
  // starts at the first drop and is not restarted by automatic tries.
  const [pictureShown, setPictureShown] = useState(false)
  const pictureShownRef = useRef(false)
  const [downSince, setDownSince] = useState<number | null>(null)
  const [notConnected, setNotConnected] = useState(false)
  const operationMessageRef = useRef<string | undefined>(undefined)
  const [inputLoss, setInputLoss] = useState<{ at: number; newTab: boolean } | null>(null)
  const inputsDroppedAt = inputLoss?.at ?? null
  const inputLossRef = useRef(inputLoss)
  inputLossRef.current = inputLoss
  const reportInputLoss = useCallback((newTab = false) => {
    // Keep the opening message alone until this panel has shown a picture.
    if (pictureShownRef.current) setInputLoss({ at: Date.now(), newTab })
  }, [])
  const keptInputRef = useRef<BrowserKeptInput | null>(null)
  const viewportInputWaitRef = useRef<{ tab: string; gate: BrowserFrameGate; stream: MediaStream } | null>(null)
  const flushKeptInputRef = useRef<() => void>(() => {})
  const clearKeptInput = useCallback((notice = true) => {
    const pending = keptInputRef.current
    if (!pending) return
    keptInputRef.current = null
    pending.clear()
    if (notice) {
      reportInputLoss(pending.waitingForTab)
      queueMicrotask(() => resumeViewportRef.current())
    }
  }, [reportInputLoss])
  // One notice for lost input: the line replaces the message of the server that came first.
  // Only messages of this view: the page and the side panel can be open in one window.
  const lostInputToastsRef = useRef<string[]>([])
  useEffect(() => {
    if (inputsDroppedAt === null || lostInputToastsRef.current.length === 0) return
    for (const id of lostInputToastsRef.current) useUiStore.getState().removeToast(id)
    lostInputToastsRef.current = []
    operationMessageRef.current = undefined // the next refusal is shown again
  }, [inputsDroppedAt])
  const [reloadNeeded, setReloadNeeded] = useState(false)
  const [clickRings, setClickRings] = useState<{ id: number; x: number; y: number }[]>([])
  const clickRingIdRef = useRef(0)
  const clickRingTimersRef = useRef(new Set<ReturnType<typeof setTimeout>>())
  // A ring that is still showing when the view closes must not update it later.
  useEffect(() => {
    const timers = clickRingTimersRef.current
    return () => {
      timers.forEach((timer) => clearTimeout(timer))
      timers.clear()
    }
  }, [])
  // The 15 s clock takes the time of the FIRST sign of trouble from any
  // source (picture missing, input connection lost, socket lost, or a
  // connection report that says since when it has been down); the earliest
  // start wins and only "both work again" clears it.
  const markDropped = useCallback((at: number = Date.now()) => setDownSince((since) => since === null ? at : Math.min(since, at)), [])
  const [trackMuted, setTrackMuted] = useState(false)
  // The video connection reported `unsteady`, and no new picture has been
  // presented since. `back` alone does not end it: the clock counts from the
  // last picture, so a back without a picture never resets it (architect,
  // 27 Dec 10:03Z). It ends at the next presented frame, at `dropped`
  // (then the new stream must present its own first frame), or at a new attempt.
  const [videoUnsteady, setVideoUnsteady] = useState(false)
  const videoUnsteadyRef = useRef(false)
  const setUnsteady = useCallback((value: boolean) => {
    videoUnsteadyRef.current = value
    setVideoUnsteady(value)
  }, [])
  const [pictureDimmed, setPictureDimmed] = useState(false)
  // Dimming follows the PICTURE only (a dimmed picture says "this is not
  // live"): it counts from when the picture went missing, never from an
  // input-only problem, which shows nothing until the 15 s message.
  const [pictureMissingSince, setPictureMissingSince] = useState<number | null>(null)
  const markPictureMissing = useCallback((at: number = Date.now()) => setPictureMissingSince((since) => since === null ? at : Math.min(since, at)), [])
  // Time while the tab is hidden does not count toward the 2 s dim and the
  // 15 s message: no try starts and no frame is confirmed there.
  const [tabHidden, setTabHidden] = useState(() => typeof document !== 'undefined' && document.visibilityState === 'hidden')
  useEffect(() => {
    const onVisibility = () => {
      const hidden = document.visibilityState === 'hidden'
      setTabHidden(hidden)
      // Back in view with something still missing: the clock starts at 0.
      if (!hidden) {
        setDownSince((since) => since === null ? null : Date.now())
        setPictureMissingSince((since) => since === null ? null : Date.now())
        setPictureDimmed(false)
        setNotConnected(false)
      }
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => document.removeEventListener('visibilitychange', onVisibility)
  }, [])
  const containerRef = useRef<HTMLDivElement | null>(null)
  // Bound to the `<video>` sink's srcObject via the effect below whenever
  // `mediaStream` is set. The `<video>` element is only ever mounted once a
  // stream exists (see the "attached" gate and the sink JSX further down) —
  // there is no other sink for this to stand in for any more.
  const videoRef = useRef<HTMLVideoElement | null>(null)
  const addressBarRef = useRef<HTMLInputElement | null>(null)
  const leaveHintId = useId()
  // urlBarEditingRef guards the address bar against being overwritten while the
  // user is mid-typing. The bar now follows the ACTIVE TAB's url (see the
  // effect below), and without this guard a tab/url update arriving between
  // keystrokes would yank a half-typed address away — the "URL bar clears
  // itself" symptom from the 2026-08-03 recordings. Set on focus, cleared on
  // blur and on submit.
  const urlBarEditingRef = useRef(false)
  // attachedRef mirrors `attached` (mediaStream !== null — see its own
  // definition below) — the "is a live WebRTC session actually attached"
  // signal every stable-identity pointer/keyboard/wheel handler consults
  // before doing real work, replacing the old JPEG-era `frameRef` (which
  // used to serve the same "is there a live session" role, backed by the
  // screencast frame instead of the WebRTC stream).
  const attachedRef = useRef(false)
  // Synchronous transport state for event handlers.
  const connectedRef = useRef(false)
  // Mirrors of `annotateMode` and `watchOnly`, so the stable-identity handlers
  // (wheel/pointer/keyboard) read the latest value via `canIssueCommands`.
  const annotateModeRef = useRef(false)
  const watchOnlyRef = useRef<boolean | null>(null)
  // ── Annotate-a-region state (ADR-039 D-B1/B2) — a third interaction mode,
  // during which no input goes to the page. annotateDraggingRef +
  // selectionStartClientRef are refs (not state) so the pointerup handler
  // always reads the exact values captured on pointerdown, never a stale
  // closure — same pattern as attachedRef above.
  const annotateDraggingRef = useRef(false)
  const selectionStartClientRef = useRef<{ x: number; y: number } | null>(null)
  const pendingAnnotationRef = useRef<PendingAnnotation | null>(null)
  // Coalesce mouse moves on the input timer. Store final CSS coordinates so
  // later encoder adaptation cannot reinterpret an already mapped position.
  // captureWidth/captureHeight travel with those coordinates (not re-read at
  // flush time) for the same reason — see captureDimsFields's doc comment.
  const flushWheelBeforeActionRef = useRef<() => void>(() => {})
  const pendingMoveRef = useRef<{ tab: string | null; x: number; y: number; modifiers: number; captureWidth?: number; captureHeight?: number } | null>(null)
  // Wheel is coalesced on the SAME pacer as moves, with deltas ACCUMULATED
  // (position = latest). Un-paced wheel was the second half of the operator's
  // "clicks work only sometimes": a trackpad/momentum scroll emits wheel at the
  // display refresh rate, so one gesture alone could exceed the server's
  // per-second input budget and the click that followed it was silently
  // dropped by the limiter. Summing deltas preserves total scroll distance, so
  // pacing costs resolution in time, never travel.
  const pendingWheelRef = useRef<{
    tab: string | null
    x: number
    y: number
    modifiers: number
    deltaX: number
    deltaY: number
    captureWidth?: number
    captureHeight?: number
  } | null>(null)
  // Guards re-scheduling of the shared move+wheel flush, and OWNS the timer
  // handle. Storing the id is what makes cancellation real: clearing the flag
  // alone left the already-armed callback running, so the next move would arm a
  // second, overlapping timer and the stale one would flush it early — sends
  // bursting faster than the pacer's own cadence, straight into the server's
  // rate limiter. Mirrors settleRef's handle-owning pattern.
  const inputFlushScheduledRef = useRef(false)
  const inputFlushTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  // This component's OWN WebRTC signaling result (populated by the machine's
  // onStream/onFallback callbacks and the gateway's browser_webrtc_state
  // frame — see the WS lifecycle effect further down). Reset to null/false
  // on fallback AND on transport disconnect (a dropped WS means the PC's
  // fate is unknown/stale either way — there is no second sink to fall back
  // to any more, so a reset here means the panel visibly stops being
  // interactive until the machine is stopped and re-armed on reconnect).
  const [webrtcStream, setWebrtcStream] = useState<MediaStream | null>(null)
  // Persistent, honest failure indicator (operator directive — JPEG fallback
  // removal). WebRTC is the ONLY live-video path now: there is no second
  // sink to quietly keep working while this one degrades, so EVERY
  // `onFallback` reason — including the reasons that used to be silently
  // suppressed because JPEG carried on underneath — lands here and drives
  // the panel's primary error state (see `displayError` below). `null` =
  // no failure reported (yet).
  const [webrtcError, setWebrtcError] = useState<string | null>(null)
  // UAT case 16 — the gateway's free-text cause for THIS failure
  // (browser_webrtc_state.reason_detail), held alongside the closed `reason`
  // enum in `webrtcError`. Kept as separate state rather than pre-joined into
  // one string so the two stay independently inspectable (and so a reason
  // arriving with no detail can never leave a stale detail from a previous,
  // unrelated failure glued to it — every `applyWebrtcFailure` sets BOTH).

  // Issue #674 — the gateway's own verdict on the SHARED capture feeding this
  // panel: lost / recovering (with a bounded attempt count) / recovered /
  // unrecoverable. Held as the raw generated frame so no hand-written wire
  // shape is introduced (hard constraint #8) and so every field the gateway
  // chose to send stays available to the copy in describeVideoHealth.
  //
  // This is NOT redundant with `webrtcError`. That one is about THIS viewer's
  // signalling (may I offer, did my PeerConnection fail); this is about the
  // upstream capture, which can die while this viewer's PeerConnection is
  // perfectly healthy — which is exactly the case that used to look like
  // nothing at all for a full FIRST_FRAME_TIMEOUT_MS.
  const [videoHealth, setVideoHealth] = useState<BrowserVideoHealthFrame | null>(null)
  // True after this stream's first frame reaches its expected presentation
  // time. Controls the waiting overlay and first-frame deadline; input has a
  // separate capture-generation proof. Browsers without frame callbacks can
  // show read-only video after loadeddata, but cannot authorize interaction.
  const [videoReady, setVideoReady] = useState(false)
  // Starts MUTED (autoplay-safe: browsers block autoplaying audio without a
  // prior user gesture; the video itself still autoplays fine muted).
  // Flipped by the mute/unmute toolbar button — that click IS the user
  // gesture that makes unmuting reliable. Only a click changes the wish, so it
  // outlives a tab change and a reconnect. When the browser refuses to play one
  // stream with sound (the play effect below), that stream is muted and the
  // next one tries again.
  const [soundWanted, setSoundWanted] = useState(false)
  const [soundRefusedFor, setSoundRefusedFor] = useState<MediaStream | null>(null)
  const [statusState, setStatusState] = useState<LiveStatus>('connecting')
  // The human-readable text carried on the latest browser_status frame (set
  // whenever state === 'error' — no-manager-for-agent, live-view-disabled, malformed control, etc.).
  // Distinct from connError, which is transport-level (WS create/send/auth
  // failures) rather than a semantic status the backend reported.
  const [statusMessage, setStatusMessage] = useState<string | null>(null)
  // True exactly when the LATEST browser_status frame processed was a
  // terminal error one — tracked independently of `statusState`, because it is
  // also cleared without a new status frame (a new address, Retry, a drop).
  const [statusIsError, setStatusIsError] = useState(false)
  // #1302 — the browser-off refusal's display text, held in its OWN state
  // rather than statusMessage because it must survive onDisconnected: the
  // gateway closes the connection right after the refusal frame, and the
  // disconnect handler deliberately clears every per-connection error
  // (statusIsError, connError, webrtcError…) as stale-for-this-socket. The
  // browser being switched off is a setting state, not a transport drop —
  // wiping it with the socket would put the panel back on "Connecting…" while
  // it re-refuses. Cleared only by an explicit Retry (retryWebRTC below),
  // which is the honest "the setting may have changed, try again" path.
  const [browserDisabledNotice, setBrowserDisabledNotice] = useState<string | null>(null)
  const [connected, setConnected] = useState(false)
  // cursorPos state removed — the synthetic cursor overlay is gone (native
  // cursor only). This eliminates a per-pointer-move setState that re-rendered
  // the entire component (including the <video> sink) on every coalesced
  // move, which competed with wheel/scroll event processing and caused lag.
  // This installation lets people watch but not use the browser: the server
  // refuses every input, tab and address command, so none is sent.
  // null until the first `attached` status of this connection; until then no
  // page action goes out.
  const [watchOnly, setWatchOnly] = useState<boolean | null>(null)


  // ── Omnibox (ADR-039 D-A2, ADR-040 D5 — always visible) ──────────────────
  const [urlInput, setUrlInput] = useState('')


  // ── Tab strip (ADR-041 D4) — the latest known tab list + active index,
  // straight off the most recent `browser_tabs` frame. `null` until the
  // first one arrives (the strip stays unrendered — never shown empty).
  // Collapsed into a single state slice (reviewer finding F5): `tabs` and
  // `activeIndex` used to be two separate `useState` calls that are ALWAYS
  // set together (in `onTabs` below) and ALWAYS read together (the
  // tab-strip render further down) — two hooks for one atomic value is a
  // foot-gun, since nothing stops a future edit from updating one without
  // the other. Deliberately no optimistic local "active" override on click:
  // the backend re-binds the screencast + re-broadcasts `browser_tabs` on
  // every switch/close/open, so reconciling to the next frame alone keeps
  // this free of drift between what's highlighted and what's actually
  // active. (The ADR itself is silent on whether an optimistic highlight
  // would also be acceptable — this "reconcile from the next frame" choice
  // is a local implementation decision, not something the ADR mandates.)
  const activeTabIdentityRef = useRef<string | null>(null)
  // The tab of the last picture proven to be on screen. Input goes out only while
  // this is the active tab, and names it.
  const shownTabRef = useRef<string | null>(null)
  const seenTab = useCallback(() => shownTabRef.current ?? activeTabIdentityRef.current, [])
  const newTabNotShown = useCallback(() => seenTab() !== activeTabIdentityRef.current, [seenTab])
  const [newTabUnseen, setNewTabUnseen] = useState(false)
  // A refusal can restore the last sent address, but never over newer typing.
  const sentAddressRef = useRef('')
  const typedSinceAddressSentRef = useRef(false)
  // A key held through the change must not repeat into the new tab.
  const ignoreRepeatRef = useRef(false)
  const [tabState, setTabState] = useState<BrowserTabStripState | null>(null)
  // Keep the address bar in sync with the ACTIVE TAB's real url.
  //
  // Before this, setUrlInput was called in exactly one place: the omnibox's own
  // submit handler. So the bar only ever showed what the USER typed, and every
  // other navigation left it stale — Back and Refresh (operator report:
  // "back button and refresh button do not work"), agent-driven navigation, and
  // ordinary in-page link clicks. Measured on v53: after pressing Back the page
  // and tab title correctly moved to example.com while the bar still read
  // en.wikipedia.org/wiki/Octopus, which is why the buttons LOOKED broken —
  // they had in fact navigated.
  //
  // tabState is the same source of truth the tab strip renders from (ADR-041
  // D4), so the bar can never disagree with the strip again.
  useEffect(() => {
    if (urlBarEditingRef.current) return // never clobber a half-typed address
    const active = tabState?.tabs?.[tabState.activeIndex]
    const url = active?.url
    if (typeof url === 'string' && url !== '' && url !== BLANK_TAB_URL) {
      setUrlInput(url)
    }
  }, [tabState])

  // ── Annotate mode (ADR-039 D-B1/B2) — container-relative CSS coords for
  // the live selection-box overlay; frozen (not cleared) once a selection
  // finalizes into pendingAnnotation, so the box stays visible behind the
  // comment popover.
  const [annotateMode, setAnnotateMode] = useState(false)
  const [selectionStart, setSelectionStart] = useState<{ x: number; y: number } | null>(null)
  const [selectionCurrent, setSelectionCurrent] = useState<{ x: number; y: number } | null>(null)
  const [pendingAnnotation, setPendingAnnotation] = useState<PendingAnnotation | null>(null)
  const [annotateComment, setAnnotateComment] = useState('')
  const [annotateSubmitting, setAnnotateSubmitting] = useState(false)
  const [annotateError, setAnnotateError] = useState<string | null>(null)

  // The merge point described at the destructuring site above: an explicit
  // caller-supplied `mediaStreamProp` always wins (test/override seam);
  // otherwise this component's own internally-driven signaling result is
  // what every downstream consumer (`activeFrameDims`, `cropFrameToFile`,
  // the sink JSX, the mute toggle, `dispatchInput`) reads as `mediaStream`.
  const mediaStream = mediaStreamProp ?? webrtcStream
  const videoMuted = !soundWanted || (soundRefusedFor !== null && soundRefusedFor === mediaStream)
  const toggleSound = () => {
    setSoundRefusedFor(null)
    setSoundWanted(videoMuted)
  }

  // Each capture owns its own gate: generation counters can restart on replacement.
  const captureRef = useRef<{ id: string | null; tab?: string; generation: number; marker: number | null; css: { width: number; height: number } | null; boundaryCss?: { width: number; height: number }; gate: BrowserFrameGate; retired: Set<string> }>({ id: null, generation: 0, marker: null, css: null, gate: new BrowserFrameGate(), retired: new Set() })
  const streamIdentityRef = useRef<BrowserPeerIdentity | null>(null)
  const currentStreamRef = useRef<MediaStream | null>(mediaStream)
  const freshViewerRef = useRef<string | null>(null)
  const requiresFreshViewerRef = useRef(false)
  const captureViewerNeededRef = useRef(false)
  const requestFreshViewerRef = useRef<() => void>(() => {})
  const [frameGateState, setFrameGateState] = useState<BrowserFrameGateState>({ status: 'locked', reason: 'generation-required' })
  const publishedFrameGateStateRef = useRef(frameGateState)
  const [frameCallbacksUnavailable, setFrameCallbacksUnavailable] = useState(false)
  // A resize never holds input back and has no timer or message of its own
  // (#2334, architect 20:55Z). Only a wheel still waiting to go out is sent
  // first, so it lands on the size it was made on.
  const flushWheelBeforeResize = useCallback(() => {
    if (captureRef.current.id) flushWheelBeforeActionRef.current()
  }, [])

  const framePresentationTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const suppliedStreamRef = useRef(mediaStreamProp)
  suppliedStreamRef.current = mediaStreamProp
  const refreshFrameGate = useCallback((): void => {
    const gate = captureRef.current.gate
    const state = gate.read(performance.now())
    if (framePresentationTimerRef.current !== null) clearTimeout(framePresentationTimerRef.current)
    framePresentationTimerRef.current = null
    if (state.status === 'presenting') {
      framePresentationTimerRef.current = setTimeout(() => {
        if (captureRef.current.gate === gate) refreshFrameGate()
      }, Math.ceil(Math.max(0, state.displayAt - performance.now())))
    }
    const unprovable = typeof HTMLVideoElement.prototype.requestVideoFrameCallback !== 'function' || (state.status === 'locked' && state.reason === 'presentation-time-unavailable')
    const shown = unprovable ? activeTabIdentityRef.current : state.status === 'ready' ? captureRef.current.tab : undefined
    if (shown && shown !== shownTabRef.current) { // not on every frame: it would render again
      shownTabRef.current = shown
      setNewTabUnseen(newTabNotShown())
    }
    const previous = publishedFrameGateStateRef.current
    const unchanged =
      (previous.status === 'ready' && state.status === 'ready' && previous.generation === state.generation) ||
      (previous.status === 'locked' && state.status === 'locked' && previous.reason === state.reason) ||
      (previous.status === 'presenting' && state.status === 'presenting' && previous.generation === state.generation && previous.displayAt === state.displayAt) ||
      (previous.status === 'needs-fresh-viewer' && state.status === 'needs-fresh-viewer' && previous.generation === state.generation)
    if (!unchanged) {
      publishedFrameGateStateRef.current = state
      setFrameGateState(state)
    }
    flushKeptInputRef.current()
    if (state.status === 'needs-fresh-viewer') {
      requiresFreshViewerRef.current = true
      requestFreshViewerRef.current()
    }
  }, [newTabNotShown])
  const acceptCapture = useCallback((id: string, generation: number): boolean => {
    const current = captureRef.current
    if (current.retired.has(id)) return false
    if (current.id !== id) {
      if (current.id) {
        captureViewerNeededRef.current = true
        current.retired.add(current.id)
      }
      const gate = new BrowserFrameGate()
      gate.expectGeneration(generation)
      // An explicit supplied stream has no signaling callback; its first capture
      // still requires a matching received timestamp. Never reuse it on replacement.
      if (streamIdentityRef.current?.captureId === id || (current.id === null && suppliedStreamRef.current)) {
        gate.bindStream(currentStreamRef.current)
      }
      // The last page size stays: an input carries the size it was mapped in
      // and the server rescales it (#2334 Q5), so a new picture never blocks it.
      captureRef.current = { id, generation, marker: null, css: current.css, gate, retired: current.retired }
      freshViewerRef.current = null
    } else {
      if (generation < current.generation) return false
      if (generation > current.generation) {
        current.marker = null
        current.boundaryCss = undefined
        current.tab = undefined
        freshViewerRef.current = null
      }
      current.generation = generation
      current.gate.expectGeneration(generation)
    }
    return true
  }, [])

  // Sync `muted` to the DOM PROPERTY, imperatively.
  //
  // React writes `muted` on a <video> as an ATTRIBUTE. The browser reads that
  // attribute once, at mount, to seed the property — and then ignores it. So
  // `muted={videoMuted}` in the JSX below correctly mutes the element on first
  // render and NEVER unmutes it: the toolbar button flipped the icon, flipped
  // aria-pressed, and changed nothing audible. Reported from live use on
  // macOS 2026-08-12 ("the mute unmute icon does not have an effect").
  //
  // This is a long-standing React quirk (facebook/react#10389), not a bug in
  // this component's logic, which is why it survives a reading of the state
  // flow. The only reliable fix is to assign the property directly.
  useEffect(() => {
    const el = videoRef.current
    if (el) el.muted = videoMuted
  }, [videoMuted, mediaStream])

  // "Is a live WebRTC session actually attached" — the direct replacement
  // for the old JPEG-era `frame !== null` gate (see attachedRef's own doc
  // comment). Gates whether the interactive container/video sink mounts at
  // all; `videoReady` (below) separately gates whether it has decoded real
  // pixels yet.
  const attached = mediaStream !== null

  const [firstFrameTimedOut, setFirstFrameTimedOut] = useState(false)
  const [firstFrameDeadlineNonce, setFirstFrameDeadlineNonce] = useState(0)
  useEffect(() => {
    if (videoReady) {
      setFirstFrameTimedOut(false)
      return
    }
    if (!connected) {
      setFirstFrameTimedOut(false)
      return
    }
    const timer = setTimeout(() => setFirstFrameTimedOut(true), FIRST_FRAME_TIMEOUT_MS)
    return () => clearTimeout(timer)
  }, [videoReady, connected, firstFrameDeadlineNonce])

  // Kept messages (#2334): the browser is switched off, or the page or
  // browser reported an error. Everything about picture and input recovery
  // is a log line; the one connection message below covers it.
  const displayError =
    browserDisabledNotice ??
    (statusIsError ? statusMessage ?? 'The live browser session reported an error.' : null)

  const videoHealthDown = videoHealth !== null && (videoHealth.state === 'lost' || videoHealth.state === 'recovering' || videoHealth.state === 'unrecoverable')
  const pictureWorks = attached && videoReady && webrtcError === null && !videoHealthDown && !videoUnsteady
  // The picture is current only when its frame is proven for the current
  // page (#2334 Mac point 3). Browsers that cannot prove frames count as current.
  const frameProofUnavailable = frameCallbacksUnavailable || (frameGateState.status === 'locked' && frameGateState.reason === 'presentation-time-unavailable')
  const pictureCurrent = frameProofUnavailable || (frameGateState.status === 'ready' && !newTabUnseen)
  const pictureOk = pictureWorks && pictureCurrent && !trackMuted
  const liveOk = connected && pictureOk && inputState === 'ready'
  useEffect(() => {
    if (pictureOk) {
      // A frame can arrive in the same update that marks the picture missing.
      if (pictureMissingSince !== null) {
        setPictureMissingSince(null)
        setPictureDimmed(false)
      }
    } else if (pictureShown) {
      // Any missing picture after one was shown is a first sign (page change,
      // refused new picture, stopped feed, muted track, dropped connection).
      markDropped()
      markPictureMissing()
    }
  }, [pictureShown, pictureOk, pictureMissingSince, markDropped, markPictureMissing])
  useEffect(() => {
    // Failed input always starts the 15 s clock, like a missing picture above.
    // The input callback marks it too, but the clearing effect below can still
    // be pending from the commit where everything worked and would erase it.
    if (inputState === 'failed') markDropped()
  }, [inputState, markDropped])
  useEffect(() => {
    if (videoReady) {
      pictureShownRef.current = true
      setPictureShown(true)
    }
  }, [videoReady])
  useEffect(() => {
    // Also clears a first sign that never made anything stop working.
    if (!liveOk || downSince === null) return
    setDownSince(null)
    setNotConnected(false)
    setPictureDimmed(false)
  }, [liveOk, downSince])
  // ONE clock from the first sign: dimmed after 2 s, the message after 15 s.
  // A blip shorter than 2 s shows nothing. Both go once picture and input work.
  useEffect(() => {
    if (downSince === null || tabHidden) return
    const message = setTimeout(() => setNotConnected(true), Math.max(0, downSince + NOT_CONNECTED_AFTER_MS - Date.now()))
    return () => clearTimeout(message)
  }, [downSince, tabHidden])
  useEffect(() => {
    if (pictureMissingSince === null || tabHidden) return
    const dim = setTimeout(() => setPictureDimmed(true), Math.max(0, pictureMissingSince + PICTURE_DIM_AFTER_MS - Date.now()))
    return () => clearTimeout(dim)
  }, [pictureMissingSince, tabHidden])
  useEffect(() => {
    // A first picture that never comes counts as not connected at once: the
    // first-frame wait is already longer than the 15 s after a drop.
    if (firstFrameTimedOut && !videoReady && !tabHidden) {
      console.warn('[browser-live] no video frame received from the live browser')
      setNotConnected(true)
    }
  }, [firstFrameTimedOut, videoReady, tabHidden])
  useEffect(() => {
    if (inputsDroppedAt === null) return
    const timer = setTimeout(() => setInputLoss(null), Math.max(0, inputsDroppedAt + INPUTS_DROPPED_NOTICE_MS - Date.now()))
    return () => clearTimeout(timer)
  }, [inputsDroppedAt])
  useEffect(() => {
    if (videoHealthDown && videoHealth) console.warn('[browser-live] picture interrupted:', describeVideoHealth(videoHealth))
  }, [videoHealthDown, videoHealth])
  useEffect(() => {
    if (frameProofUnavailable) console.warn('[browser-live] this browser cannot confirm displayed video frames')
  }, [frameProofUnavailable])
  const candidateNotice = pickBrowserLiveNotice({
    reloadNeeded,
    notConnected,
    inputsDropped: inputsDroppedAt !== null,
    pictureShown,
    connected: liveOk,
  })
  const opening = attached && !videoReady && !pictureShown
  // Keep the control refusal in its status strip: while the view opens it must
  // not replace the connecting line, and later it must not take Retry away.
  const showConnectionFirst = displayError === OTHER_VIEWER_RELEASE_REFUSAL && (opening || candidateNotice === 'opening' || candidateNotice === 'not-connected')
  const liveNotice = displayError && !showConnectionFirst ? null : candidateNotice
  const liveNoticeText = liveNotice ? BROWSER_LIVE_NOTICE_TEXT[liveNotice] : null
  // One message with Retry: a kept error, "not connected" or "reload".
  const keptError = showConnectionFirst ? null : displayError
  const blockingMessage = liveNotice === 'not-connected' || liveNotice === 'reload' ? liveNoticeText : keptError
  const showWaitingOverlay = opening || (attached && (liveNotice === 'not-connected' || liveNotice === 'reload'))
  const overlayRetryVisible = showWaitingOverlay && !!blockingMessage && liveNotice !== 'reload'

  const agentWorking = useChatStore((s) => s.sessionsById[sessionId]?.isStreaming ?? false)



  // ── ADR-040 D6 / ADR-043 D3 — agent identity for the header chip ──────────
  // Best-effort, read-only cache lookup against the SAME `['agents']` query
  // key the Activity Bar already populates (useRunningActivity.ts)
  // — deliberately NOT a fresh `useQuery` subscription here: this component is
  // mounted standalone by two very different hosts (the docked Sheet and the
  // fullscreen pop-out, which has no app-wide providers set up beyond its own
  // route tree), and a plain `queryClient.getQueryData` read needs no
  // `QueryClientProvider` in the tree, never issues its own network request.
  // `resolvedAgentName` is `undefined` when the cache misses.
  //
  // ADR-043 D3 / US-6: the full agent object (not just the name) is resolved
  // so the header's agent-identity chip can render the agent's avatar colour
  // + Phosphor icon the SAME way the composer AgentPicker / message avatars
  // do (reuse, not reinvent). With multiple agents browsing concurrently in
  // isolated per-agent browser contexts, this chip is the persistent identity
  // anchor that disambiguates WHICH agent's context the human is using.
  const resolvedAgent = queryClient.getQueryData<Agent[]>(['agents'])?.find((a) => a.id === agentId)
  const resolvedAgentName = resolvedAgent?.name
  // `|| 'Agent'` (not `??`): an agent with an EMPTY name ("") should fall back
  // to "Agent" too, not render an empty chip label.
  const agentDisplayName = resolvedAgentName || 'Agent'

  // One bucket for the header chip and the `data-visual-state` attribute. A
  // lost connection counts as idle; the chip words it from `statusState`.
  let visualState: VisualState
  if (annotateMode) {
    visualState = 'annotating'
  } else if (connected && agentWorking) {
    visualState = 'agent-working'
  } else if (displayError) {
    visualState = 'error'
  } else {
    visualState = 'idle'
  }

  // Use the native pointer: the picture takes clicks at any time.
  const cursorStyle: React.CSSProperties['cursor'] = annotateMode ? 'crosshair' : 'default'

  useEffect(() => {
    attachedRef.current = attached
  }, [attached])
  useEffect(() => {
    connectedRef.current = connected
  }, [connected])
  useEffect(() => {
    annotateModeRef.current = annotateMode
  }, [annotateMode])
  // Keep pendingAnnotationRef in sync so the unmount-cleanup effect below
  // (which must run with empty deps, i.e. read only refs) always revokes the
  // CURRENT preview object URL rather than a stale one captured on mount.
  useEffect(() => {
    pendingAnnotationRef.current = pendingAnnotation
  }, [pendingAnnotation])

  // Revoke any outstanding annotation preview object URL when the component
  // unmounts with a comment popover still open (e.g. the Sheet was closed
  // mid-annotation) — otherwise the blob URL leaks for the tab's lifetime.
  useEffect(() => {
    return () => {
      if (pendingAnnotationRef.current) {
        URL.revokeObjectURL(pendingAnnotationRef.current.previewUrl)
      }
    }
  }, [])

  // NOTE: no input goes to the page in annotate mode (ADR-039 D-B1/B2):
  // `canIssueCommands` is false there, and the pointer handlers
  // (handlePointerMove/Down/Up) branch on `annotateMode` first.

  // ── Connection-lifetime protocol handlers ────────────────────────────────
  // Stable useCallbacks the WS lifecycle effect below registers on every
  // (re)connection. Each reads live state through refs at CALL time and none
  // captures the effect-local machine/inputMachine instances — which is
  // exactly why they can live outside it: their behavior does not depend on
  // anything per-connection. The handlers that DO reference those instances
  // (onWebRTCState, onDisconnected, onWebRTCAnswer, the input-ack trio) stay
  // inline in the effect, next to the machines they are wired to.

  // Operator directive (JPEG-fallback removal) — WebRTC is the ONLY live-
  // video path left; there is nothing to silently swap to any more. Every
  // reason lands here, unconditionally: drops the stream, resets
  // `videoReady` (a fresh attempt must decode its own first frame), and
  // records `reason` as a persistent error
  // (`webrtcError` → `displayError`/`webrtcErrorMessage` above) — never a
  // toast that could auto-dismiss unnoticed. `console.warn` always fires
  // too, for a support engineer reading the console. The machine itself
  // keeps retrying automatically in the background (exponential backoff,
  // up to its own retry budget — browserWebRTC.ts); the error UI's Retry
  // button is for after that budget is exhausted, or for a manual nudge.
  // Factored out (fix-wave, external review F1, 2026-08-13) so the SAME
  // reset-and-report logic can also run from `onWebRTCState` below for the
  // gap that callback covers on its own — see that handler's doc comment.
  const applyWebrtcFailure = useCallback((reason: string, detail?: string) => {
    // Logged as ONE argument when there is no gateway cause, not with a
    // trailing empty string: a console line reading `failed: ice-failed ""`
    // is noise, and the arity is what the sibling suites assert on.
    // #2334: the reason goes to the log only, in plain words. The last
    // picture stays on screen (dimmed after 2 s) and input is not touched.
    const cause = translateWebRTCFallbackReason(reason, detail)
    if (detail === undefined) {
      console.warn('[browser-live] WebRTC failed:', reason, cause)
    } else {
      console.warn('[browser-live] WebRTC failed:', reason, detail, cause)
    }
    clearKeptInput()
    captureRef.current.gate.bindStream(null)
    refreshFrameGate()
    setVideoReady(false)
    setWebrtcError(reason)
    markDropped()
  }, [clearKeptInput, refreshFrameGate, markDropped])

  // The video machine's onStream: adopt a negotiated MediaStream bound to
  // the capture id/generation the gateway committed to (identity). Registered
  // by the WS lifecycle effect below via machine.onStream(handleWebrtcStream).
  // The video connection's reports (#2334, Team C connection section, B):
  // `unsteady` is the first sign and starts the one clock; every `unsteady`
  // ends with `back` or `dropped`, and `back` may come without `dropped`.
  // Words on screen never come from here; reasons and attempts go to the log.
  const handleVideoConnectionEvent = useCallback((event: BrowserConnectionEvent) => {
    if (event.kind === 'unsteady') {
      setUnsteady(true)
      markDropped()
      markPictureMissing()
      return
    }
    if (event.kind === 'back') {
      // Only a browser that cannot report presented frames ends it here.
      if (typeof videoRef.current?.requestVideoFrameCallback !== 'function') setUnsteady(false)
      console.info('[browser-live] video connection back after', event.downMs, 'ms,', event.attempts, 'attempts')
      return
    }
    if (event.kind === 'trying-again') {
      console.info('[browser-live] video connection trying again', event.attempt, 'of', event.maxAttempts, 'in', event.inMs)
      return
    }
    // `dropped` without `unsteady` before it: the clock starts now; after
    // `unsteady` the earlier start stays (the earliest start wins).
    setUnsteady(false)
    markDropped()
    markPictureMissing()
    console.warn('[browser-live] video connection dropped:', event.cause, event.retrying ? 'retrying' : 'gave up')
    applyWebrtcFailure(event.reason, event.detail)
  }, [markDropped, markPictureMissing, applyWebrtcFailure, setUnsteady])

  const handleWebrtcStream = useCallback((stream: MediaStream, identity: BrowserPeerIdentity) => {
    if (!identity) return
    browserAttachedRef.current = true
    if (captureRef.current.id !== identity.captureId && !acceptCapture(identity.captureId, identity.generation)) return
    const current = captureRef.current
    if (requiresFreshViewerRef.current && identity.generation !== current.generation) return
    streamIdentityRef.current = identity
    currentStreamRef.current = stream
    if (freshViewerRef.current === `${identity.captureId}:${identity.generation}`) {
      if (!current.gate.bindFreshViewer(stream, identity.generation)) return
      // The demanded fresh viewer has arrived and been authorized for this
      // boundary — the requirement is satisfied. Leaving the flag set kept
      // every later recovered boundary (a new rtp_timestamp is enough)
      // rebuilding the peer via requestFreshViewerRef: one rebuild per
      // recovery event, forever, each cycle re-locking input and leaving a
      // dead stream bound to the <video>. It re-arms on its own if a later
      // bound stream genuinely cannot prove boundaries again.
      requiresFreshViewerRef.current = false
    } else {
      current.gate.bindStream(stream)
    }
    captureViewerNeededRef.current = false
    refreshFrameGate()
    setWebrtcStream(stream)
    setWebrtcError(null) // recovered
  }, [acceptCapture, refreshFrameGate])

  // The socket's onStatus — browser_status frames (lifecycle, error, and
  // the operation_only variant). Registered by the
  // WS lifecycle effect below as the connection's onStatus callback.
  //
  const handleWsStatus = useCallback((f: BrowserStatusFrame) => {
    if (f.operation_only) {
      if (ADDRESS_REFUSAL.test(f.message ?? '') && (document.activeElement === addressBarRef.current || !urlBarEditingRef.current)) {
        if (!typedSinceAddressSentRef.current) setUrlInput(sentAddressRef.current)
        urlBarEditingRef.current = document.activeElement === addressBarRef.current
      }
      // The line on the picture says it already: never two messages for lost input.
      const lost = LOST_INPUT_REFUSAL.test(f.message ?? '')
      if (inputLossRef.current !== null && lost) {
        reportInputLoss(inputLossRef.current.newTab) // a further loss keeps the line visible for its full time
        return
      }
      // Only a repeat of the same message is held back.
      if (Date.now() - inputFailureAtRef.current >= 3000 || f.message !== operationMessageRef.current) {
        inputFailureAtRef.current = Date.now()
        operationMessageRef.current = f.message
        useUiStore.getState().addToast({
          message: f.message ? translateBrowserErrorMessage(f.message) : 'The browser operation failed. Try again.',
          variant: 'error',
        })
        const shown = lost ? useUiStore.getState().toasts.at(-1) : undefined
        if (shown) lostInputToastsRef.current.push(shown.id)
      }
      return
    }
    // #1302 "off means off" — the ONE terminal refusal the gateway sends when
    // the whole browser family is switched off: a single
    // browser_status{state:'error'} frame naming tools.browser.enabled,
    // immediately followed by the server closing the connection. It arrives
    // both on a fresh connect and on an ALREADY-ATTACHED panel (the gateway
    // refuses live connections the same way once the switch flips). Show the
    // plain sentence instead of the raw operator
    // string, and keep every other error frame's path EXACTLY as it was (the
    // classifier is frame-aware: state error, not operation_only,
    // message exactly equal — never loose words). browserLiveWs
    // .ts's onmessage recognises the same frame and marks the coming close
    // intentional, so no reconnect cycle follows; the sentence deliberately
    // survives the resulting onDisconnected (see browserDisabledNotice's doc
    // comment).
    if (isBrowserDisabledStatus(f)) {
      // Retire the attachment NOW, not only when the close lands: Retry may
      // be clicked while the connection is still up (the close has not
      // arrived yet, or arrives during the click). Without this, Retry saw
      // connectedRef && browserAttachedRef both true and took the media-only
      // branch — another video offer over the OLD connection's refused
      // attachment, which the gateway rejects as an identity mismatch —
      // instead of a completely fresh connection and attach round-trip.
      browserAttachedRef.current = false
      clearKeptInput()
      setBrowserDisabledNotice(BROWSER_DISABLED_NOTICE)
      setStatusMessage(null)
      setStatusIsError(false)
      return
    }
    if (f.state === 'attached') {
      browserAttachedRef.current = true
      signalingDroppedRef.current = false
      watchOnlyRef.current = f.watch_only === true
      setWatchOnly(watchOnlyRef.current)
    }
    if (f.state === 'detached') browserAttachedRef.current = false
    if (!browserAttachedRef.current || watchOnlyRef.current) clearKeptInput()
    // FE-7: only error-state messages get the raw-Go-string treatment —
    // other states' messages (if ever present) are left alone.
    setStatusMessage(f.state === 'error' && f.message ? translateBrowserErrorMessage(f.message) : f.message ?? null)
    setStatusIsError(f.state === 'error')
    setStatusState(f.state)
  }, [clearKeptInput, reportInputLoss])

  // The socket's onVideoHealth — the gateway's verdict on the SHARED capture
  // feeding every viewer (Issue #674). Registered by the WS lifecycle effect
  // below as the connection's onVideoHealth callback.
  //
  // Keep the last picture visible through capture recovery, but revoke
  // input proof until the recovered boundary is actually presented. RTP
  // metadata can prove a new generation on the existing peer; browsers
  // without it require a fresh peer authorized for the committed boundary.
  const handleVideoHealth = useCallback((f: BrowserVideoHealthFrame) => {
    if (f.capture_id && f.capture_generation !== undefined) {
      if (!acceptCapture(f.capture_id, f.capture_generation)) return
      if (f.tab_id) captureRef.current.tab = f.tab_id
      if (f.css_width !== undefined && f.css_height !== undefined) {
        captureRef.current.css = { width: f.css_width, height: f.css_height }
      }
      if (f.state === 'recovered' && f.rtp_timestamp !== undefined) {
        captureRef.current.boundaryCss = f.tab_id && f.css_width && f.css_height
          ? { width: f.css_width, height: f.css_height } : undefined
        if (captureRef.current.marker !== f.rtp_timestamp) freshViewerRef.current = null
        captureRef.current.marker = f.rtp_timestamp
        captureRef.current.gate.acceptBoundary({ generation: f.capture_generation, rtpTimestamp: f.rtp_timestamp })
        if (requiresFreshViewerRef.current || captureViewerNeededRef.current || (streamIdentityRef.current && streamIdentityRef.current.captureId !== f.capture_id)) requestFreshViewerRef.current()
      }
      refreshFrameGate()
    }
    if (f.state === 'lost' || f.state === 'recovering' || f.state === 'unrecoverable') {
      // The feed from the agent's browser stopped while the panel's own
      // connection may still stand: the first sign for the 15 s clock.
      markDropped()
      viewportInputWaitRef.current = null
      clearKeptInput()
      captureRef.current.gate.suspend()
      captureRef.current.marker = null
      freshViewerRef.current = null
      refreshFrameGate()
    }
    setVideoHealth(f.state === 'recovered' ? null : f)
  }, [acceptCapture, clearKeptInput, refreshFrameGate, markDropped])

  // The socket and media session share a lifetime. A new target or an
  // explicit attachment retry replaces both; socket reconnects reset media
  // negotiation through onDisconnected and the availability announcement.
  useEffect(() => {
    tabCommands.reset()
    signalingDroppedRef.current = false
    captureRef.current = { id: null, generation: 0, marker: null, css: null, gate: new BrowserFrameGate(), retired: new Set() }
    browserAttachedRef.current = false
    streamIdentityRef.current = null
    freshViewerRef.current = null
    captureViewerNeededRef.current = false
    connectedRef.current = false
    setConnected(false)
    watchOnlyRef.current = null
    setWatchOnly(null)
    setWebrtcStream(null)
    pictureShownRef.current = false
    setPictureShown(false)
    setPictureDimmed(false)
    setPictureMissingSince(null)
    videoUnsteadyRef.current = false
    setVideoUnsteady(false)
    // Start the clock on opening and on Retry. If picture and input are
    // not both working after 15 s, show the connection message.
    setDownSince(Date.now())
    setNotConnected(false)
    setInputLoss(null)
    setReloadNeeded(false)
    refreshFrameGate()
    const inputMachine = new BrowserInputWebRTCSession({
      sendOffer: (offer) => wsRef.current?.sendInputOffer(offer) ?? false,
      onFailure: () => wsRef.current?.sendControl('release') ?? false,
      // The server dropped inputs and released the buttons and keys pressed
      // up to the report; a press sent later stays held and keeps its
      // release. One message only when an input that had not started was
      // lost; the next click is sent at once (#2334 B7). Input not yet sent
      // stays and goes out as a plain move; nothing is pressed again.
      onInputsDropped: ({ lostUnstarted, stillHeld }) => {
        for (const key of [...pressedInputsRef.current.keys()]) {
          if (!stillHeld.has(key)) pressedInputsRef.current.delete(key)
        }
        if (lostUnstarted) reportInputLoss()
      },
      // No answer for 10 s: the clock goes back to when the oldest
      // unanswered input was sent; the connection then reconnects by itself.
      onUnanswered: (oldestSentAt) => markDropped(oldestSentAt),
      onState: (state, reason) => {
        if (state !== 'switching') viewportInputWaitRef.current = null
        if (state === 'ready') queueMicrotask(refreshFrameGate)
        if (state !== 'ready' && state !== 'switching') {
          clearKeptInput()
          cancelTextRef.current()
        }
        setInputState(state)
        if (state === 'failed') {
          tabCommands.clearPending()
          // Reasons go to the log only (one line); the connection tries again
          // by itself, except after an unreadable report.
          console.warn('[browser-live] input connection dropped:', reason ?? 'unknown')
          if (reason === RELOAD_REASON) setReloadNeeded(true)
          // No automatic new try after an unreadable report: show the
          // not-connected message with Retry at once.
          if (reason === INPUT_REPORT_UNREADABLE_REASON) setNotConnected(true)
          markDropped()
          pressedInputsRef.current.clear()
          pendingMoveRef.current = pendingWheelRef.current = null
        }
      },
    })
    inputRef.current = inputMachine
    const machine = new BrowserWebRTCSession()
    webrtcRef.current = machine
    machine.onStream(handleWebrtcStream)
    // One callback for every report (#2334); `dropped` carries the reason
    // the old failure callback carried.
    machine.onConnectionEvent(handleVideoConnectionEvent)
    requestFreshViewerRef.current = () => {
      const current = captureRef.current
      if (!current.id || current.marker === null) return
      const key = `${current.id}:${current.generation}`
      if (freshViewerRef.current === key) return
      freshViewerRef.current = key
      current.gate.bindStream(null)
      machine.stop()
      // The panel's own starts name no picture (#2334 Q10).
      machine.start((offer) => wsRef.current?.sendWebRTCOffer(offer) ?? false)
    }

    const conn = new BrowserLiveWsConnection(sessionId, agentId, {
      // ADR-041 D4 — tab list + active index, broadcast on any
      // open/close/switch/title-change. This is the sole source of truth
      // the tab strip renders from (see the `tabState` doc comment above).
      onInputAnswer: (f) => inputMachine?.applyAnswer(f),
      onInputState: (f) => {
        // An updated server tells an older page to reload; show it even
        // when the frame no longer matches the current attempt.
        if (f.state === 'failed' && f.reason === RELOAD_REASON) setReloadNeeded(true)
        inputMachine?.applyState(f)
      },
      onInputControlAck: (f) => {
        tabCommands.acknowledge(f)
        if (!inputMachine?.applyControlAck(f) || !f.ok) return
        refreshFrameGate()
      },
      onTabs: (f) => {
        tabCommands.updateTabs(f)
        setTabState({ tabs: f.tabs, activeIndex: f.active_index })
        const last = activeTabIdentityRef.current
        // None when the server closed the tabs of an unwatched browser: input waits then too.
        const active = f.tabs[f.active_index]?.id ?? null
        if (active === last) return
        viewportInputWaitRef.current = null
        if (keptInputRef.current?.tab !== active) clearKeptInput()
        activeTabIdentityRef.current = active
        shownTabRef.current ??= last
        setNewTabUnseen(newTabNotShown()) // also on the first list: the picture may have come before it
        if (last) {
          releaseInputsRef.current(false)
          ignoreRepeatRef.current = true
        }
        refreshFrameGate()
      },
      onStatus: handleWsStatus,
      // ADR-047 (WebRTC build) — the gateway's non-trickle SDP answer to the
      // offer this connection sent (via the machine's `start` callback
      // below). Feeding a stale/unexpected answer is harmless — `applyAnswer`
      // itself no-ops unless the machine is actually `offering`.
      // An answer to the current offer is adopted even when it names another
      // picture than the panel knew; the offer number already rules out an
      // answer for a viewer that was replaced (#2334 Q10). A picture that is
      // not the current page counts as missing (dimmed after 2 s, 15 s clock).
      onWebRTCAnswer: (f) => {
        if (machine.applyAnswer(f) && f.capture_id && f.capture_generation !== undefined) {
          acceptCapture(f.capture_id, f.capture_generation)
          refreshFrameGate()
        }
      },
      // ADR-047 — sent after attach and again on any availability change.
      // `applyState` handles the "fell over mid-session" fallback path;
      // starting the machine on an available:true signal is THIS
      // component's call (wave-plan W2-B wiring note) — `start()` itself is
      // idempotent while already offering/connected, so a repeated
      // available:true (e.g. a periodic re-affirmation) is a safe no-op.
      onWebRTCState: (f) => {
        // ADR-062 tier 3: adopt the gateway's ICE servers (which carry this
        // viewer's short-lived TURN credentials) BEFORE start() builds the
        // PeerConnection below. Without them a client that cannot hole-punch
        // has no path at all, however healthy the gateway is.
        if (f.ice_servers && f.ice_servers.length > 0) {
          machine.setICEServers(
            f.ice_servers.map((s) => ({
              urls: s.urls,
              username: s.username,
              credential: s.credential,
            })),
          )
        }
        if (inputMachine && f.ice_servers) inputMachine.setICEServers(f.ice_servers.map((server) => ({ ...server })))
        if (inputMachine && f.available && inputMachine.state !== 'failed') inputMachine.start()
        machine.applyState(f)
        if (f.available) {
          browserAttachedRef.current = true
          // Failure reports leave retry timing and budget with the session.
          // Only an availability announcement may initiate a fresh attempt.
          if (!f.reason && f.active !== false) {
            machine.start((offer) => wsRef.current?.sendWebRTCOffer(offer) ?? false)
          }
          return
        }
        // Bugfix (HIGH, external review F1, 2026-08-13): `applyState` above
        // (browserWebRTC.ts) deliberately only reacts to `available:false`
        // while the machine is `offering`/`connected` — its own doc comment
        // says deciding whether/when to react to an unavailable signal
        // BEFORE `start()` has ever been called is THIS caller's job, not
        // applyState's. But a capability-gate refusal (`disabled`/
        // `lite_build`/`not_capable`) arrives at ATTACH time, before
        // `start()` has EVER run — the machine is still `idle`, so
        // `applyState` no-ops, and (since `f.available` is false) the
        // `machine.start()` branch above is skipped too. NOTHING reacted:
        // the panel sat on "Connecting…" for the full FIRST_FRAME_TIMEOUT_MS
        // and then showed an unrelated "stale tab" message instead of the
        // real, honest capability-gate reason — exactly the silent-degrade
        // ADR-061 exists to eliminate. Cover the complement of applyState's
        // own condition: whenever the machine is NOT actively
        // offering/connected (idle, or already reporting a fallback),
        // nothing else is going to surface this, so surface it here. Reuses
        // the exact same reset-and-report logic `onFallback` uses above, so
        // this can never drift into different copy for the identical signal.
        if (machine.state !== 'offering' && machine.state !== 'connected') {
          applyWebrtcFailure(f.reason ?? 'unavailable', f.reason_detail)
        }
      },
      onVideoHealth: handleVideoHealth,
      onError: (message) => {
        console.warn('[browser-live] control connection error:', message)
        markDropped()
      },
      onConnected: () => {
        setConnected(true)
      },
      onDisconnected: () => {
        tabCommands.clearPending() // The displayed list is the baseline for the next tab command.
        if (watchOnlyRef.current === false) signalingDroppedRef.current = true
        clearKeptInput()
        connectedRef.current = false
        markDropped()
        inputMachine?.resetAttachment()
        browserAttachedRef.current = false
        captureRef.current = { id: null, generation: 0, marker: null, css: null, gate: new BrowserFrameGate(), retired: new Set() }
        streamIdentityRef.current = null
        captureViewerNeededRef.current = false
        currentStreamRef.current = null
        freshViewerRef.current = null
        refreshFrameGate()
        pressedInputsRef.current.clear()
        // The next attachment says again whether this viewer may only watch.
        watchOnlyRef.current = null
        setWatchOnly(null)
        setConnected(false)
        // The WebRTC session's fate is unknown once the signaling transport
        // that negotiated it drops — stop it outright (closes the PC/DC,
        // cancels any pending retry) rather than let it linger against a
        // gateway session that may already be gone. A fresh
        // `browser_webrtc_state` frame after the WS reconnects (onConnected
        // fires again, browser_attach re-sent) re-arms it via `start()`
        // above, exactly like a first attach.
        machine.stop()
        // The last picture stays on screen, dimmed, until the reconnect brings a new one.
        setVideoReady(false)
        // A capture-health verdict is only trustworthy up to the drop; the
        // fresh browser_attach round-trip after reconnect re-establishes it.
        setVideoHealth(null)
        setStatusState('disconnected')
        // A stale error surface (e.g. a blocked-navigate message from just
        // before the drop) must not keep showing through a disconnect.
        setStatusIsError(false)
        pendingMoveRef.current = null
      },
    }, {
      beforeControl: () => {
        viewportInputWaitRef.current = null
        clearKeptInput()
        cancelTextRef.current()
        flushWheelBeforeActionRef.current()
        pendingMoveRef.current = pendingWheelRef.current = null
        pressedInputsRef.current.clear()
        const epoch = inputMachine.beginControl()
        return epoch === null ? null : inputMachine.controlIdentity
      },
    })
    wsRef.current = conn
    conn.connect()
    return () => {
      clearKeptInput(false)
      releaseInputsRef.current(false)
      inputMachine?.stop()
      inputRef.current = null
      conn.detach()
      conn.close()
      wsRef.current = null
      machine.stop()
      webrtcRef.current = null
      requestFreshViewerRef.current = () => {}
      if (framePresentationTimerRef.current !== null) clearTimeout(framePresentationTimerRef.current)
    }
  }, [
    sessionId,
    agentId,
    connectionAttempt,
    tabCommands,
    acceptCapture,
    clearKeptInput,
    reportInputLoss,
    refreshFrameGate,
    handleWebrtcStream,
    applyWebrtcFailure,
    handleVideoConnectionEvent,
    handleWsStatus,
    handleVideoHealth,
    markDropped,
  ])

  // ── Bind the <video> sink's srcObject imperatively. React has no
  // `srcObject` JSX prop (it's a DOM property, not an attribute) — this is
  // the standard pattern. Re-runs whenever `mediaStream` changes (a fresh
  // stream after reconnect/recapture must rebind the SAME <video> element
  // rather than relying on a remount, since the element is already mounted
  // by the time this fires — the JSX below mounts <video> as soon as
  // `attached`/`mediaStream` is truthy, in the SAME render, so there is no
  // separate "element exists yet?" gap to bridge any more). Also resets
  // `videoReady` on every rebind — a new stream must prove it decodes its
  // own first frame before the "waiting" overlay clears; the frame callback
  // below confirms its expected presentation time. No-ops
  // whenever the element isn't currently mounted (mediaStream null →
  // nothing renders — see the "attached" gate in the JSX further down).
  useEffect(() => {
    const video = videoRef.current
    if (!video) return
    video.srcObject = mediaStream ?? null
    currentStreamRef.current = mediaStream
    const current = captureRef.current
    if (current.id === null || streamIdentityRef.current?.captureId === current.id || mediaStream === mediaStreamProp) {
      // A replaced capture stays unbound until its new negotiated stream arrives.
      if (current.retired.size === 0 || streamIdentityRef.current?.captureId === current.id) current.gate.bindStream(mediaStream)
    }
    setVideoReady(false)
    setTrackMuted(false)
    setFrameCallbacksUnavailable(typeof video.requestVideoFrameCallback !== 'function')
    const videoTrack = mediaStream?.getVideoTracks?.()[0]
    const onMute = () => setTrackMuted(true)
    const onUnmute = () => setTrackMuted(false)
    videoTrack?.addEventListener?.('mute', onMute)
    videoTrack?.addEventListener?.('unmute', onUnmute)
    const removeTrackListeners = () => {
      videoTrack?.removeEventListener?.('mute', onMute)
      videoTrack?.removeEventListener?.('unmute', onUnmute)
    }
    if (!mediaStream || typeof video.requestVideoFrameCallback !== 'function') return removeTrackListeners
    const stream = mediaStream
    let cancelled = false
    let callbackId = 0
    let firstDisplayAt: number | null = null
    let firstPresented = false
    let firstPresentationTimer: ReturnType<typeof setTimeout> | undefined
    const confirmFirstPresentation = () => {
      if (cancelled || video.srcObject !== stream || firstDisplayAt === null || firstPresented) return
      if (performance.now() >= firstDisplayAt) {
        firstPresented = true
        setVideoReady(true)
      } else {
        firstPresentationTimer = setTimeout(confirmFirstPresentation, Math.ceil(firstDisplayAt - performance.now()))
      }
    }
    const onFrame: VideoFrameRequestCallback = (_now, metadata) => {
      if (cancelled || video.srcObject !== stream) return
      // A presented frame is the picture back (ends an `unsteady`).
      if (videoUnsteadyRef.current) {
        videoUnsteadyRef.current = false
        setVideoUnsteady(false)
      }
      if (firstDisplayAt === null && Number.isFinite(metadata.expectedDisplayTime) && metadata.expectedDisplayTime > 0) {
        firstDisplayAt = metadata.expectedDisplayTime
        confirmFirstPresentation()
      }
      const gate = captureRef.current.gate
      gate.observeFrame(stream, metadata, performance.now())
      refreshFrameGate()
      callbackId = video.requestVideoFrameCallback(onFrame)
    }
    callbackId = video.requestVideoFrameCallback(onFrame)
    return () => {
      removeTrackListeners()
      cancelled = true
      video.cancelVideoFrameCallback(callbackId)
      if (firstPresentationTimer !== undefined) clearTimeout(firstPresentationTimer)
    }
  }, [mediaStream, mediaStreamProp, refreshFrameGate])

  // A new stream starts through autoplay, which browsers can refuse for a
  // video with sound, and then the picture stands still too. Ask for playback
  // here, after the stream is bound: on a refusal the picture plays muted and
  // the speaker button shows that.
  useEffect(() => {
    const video = videoRef.current
    if (!video || !mediaStream || videoMuted) return
    let replaced = false
    const start = async (): Promise<void> => {
      try {
        await video.play()
      } catch (error) {
        if (replaced) return
        const refused = (error as { name?: unknown } | null)?.name === 'NotAllowedError'
        if (refused && !video.muted) {
          video.muted = true
          setSoundRefusedFor(mediaStream)
          await start()
          return
        }
        console.warn('[browser-live] video playback did not start:', error)
      }
    }
    void start()
    return () => { replaced = true }
  }, [mediaStream, videoMuted])

  // ── The single "what are the video sink's real pixel dimensions right
  // now" resolver — null until the <video> element has actually reported its
  // intrinsic size (`videoWidth`/`videoHeight` — 0 until the
  // `loadedmetadata` event fires). Every coordinate-mapping/annotate-crop
  // call routes through this so "no real dimensions yet" is handled in
  // exactly one place. Stable identity except when the `mediaStream` prop
  // itself changes — safe to call from any handler/effect below.
  const activeFrameDims = useCallback((): { width: number; height: number } | null => {
    const video = videoRef.current
    if (mediaStream && video && video.videoWidth > 0 && video.videoHeight > 0) {
      return { width: video.videoWidth, height: video.videoHeight }
    }
    return null
  }, [mediaStream])

  // ── The ONE place a client-space pointer coordinate is turned into the
  // CSS-page coordinate CDP dispatch/BrowserInputFrame expects. Replaces
  // four previously-duplicated call sites (wheel/pointerMove/pointerDown/
  // pointerUp below) with one routed call. The returned captureWidth/
  // captureHeight name the css.width × css.height space x/y were mapped
  // into (the gateway's own declared capture CSS size) — the server rescales
  // from that space into the tab's real CSS viewport, but ONLY when those
  // dims ride along on the frame (see captureDimsFields). Omitting them is
  // the regression that mis-aimed every positional input by the capture/
  // viewport size ratio (root-cause doc Fault 3).
  const mapPointerToDeviceCoords = useCallback(
    (clientX: number, clientY: number, rect: RectLike, allowOutside = false): (DeviceCoords & { captureWidth?: number; captureHeight?: number }) | null => {
      const dims = activeFrameDims()
      const css = captureRef.current.css
      if (!dims || !css) return null
      const coords = mapClientToBrowserCss(clientX, clientY, rect, dims.width, dims.height, css.width, css.height, allowOutside)
      if (!coords) return null
      return { ...coords, captureWidth: css.width, captureHeight: css.height }
    },
    [activeFrameDims],
  )

  // Input does not depend on what the agent or another viewer does.
  const canIssueCommands = useCallback(() => connectedRef.current && !annotateModeRef.current && watchOnlyRef.current === false, [])
  // Names the FIRST predicate that closes the input gate, or '' when input may
  // flow. The gate is a four-way AND and used to fail silently: a click was
  // simply not sent, with nothing anywhere saying why. From the gateway's side
  // that is indistinguishable from a broken transport — ICE connected, data
  // channels accepted, zero frames arriving — and several investigation rounds
  // on the ui-browser shard were spent on the transport because of it.
  // #2334: input depends on nothing about the picture, the page or a resize.
  const inputGateBlockedBy = useCallback((): string => {
    if (!canIssueCommands()) return 'cannot-issue-commands'
    if (!seenTab()) return 'tab-not-known'
    if (newTabNotShown()) return 'new-tab-not-shown'
    if (inputRef.current?.state !== 'ready') return `input-state:${inputRef.current?.state ?? 'none'}`
    return ''
  }, [canIssueCommands, seenTab, newTabNotShown])
  const canDispatchInput = useCallback(() => inputGateBlockedBy() === '', [inputGateBlockedBy])
  const tabPicturePending = useCallback(() => {
    const shown = shownTabRef.current
    const announced = captureRef.current.tab
    return newTabNotShown() || tabCommands.awaitingPicture(shown) ||
      (!!shown && !!announced && announced !== shown && captureRef.current.gate.read(performance.now()).status !== 'ready')
  }, [newTabNotShown, tabCommands])
  // Input made now is dropped for good; the person sees the usual line for it. It asks
  // the gate itself: `switching` lasts from a command until the server confirms it.
  // A failed connection counts only while it tries again by itself: its next try waits
  // for its time or for the server to confirm the release.
  const inputLossReason = useCallback((refused = false) => {
    const blockedBy = inputGateBlockedBy()
    if (signalingDroppedRef.current && !annotateModeRef.current) return 'input-unavailable'
    if (refused || blockedBy === 'new-tab-not-shown' || blockedBy === 'input-state:switching' || blockedBy === 'input-state:connecting' ||
        (blockedBy === 'input-state:failed' && (inputRef.current?.retryPending || inputRef.current?.awaitingRetirement))) {
      return tabPicturePending() ? 'new-tab-not-shown' : 'input-unavailable'
    }
    return null
  }, [inputGateBlockedBy, tabPicturePending])
  const reportGestureLoss = useCallback((refused = false) => {
    const reason = inputLossReason(refused)
    if (reason) reportInputLoss(reason === 'new-tab-not-shown')
  }, [inputLossReason, reportInputLoss])

  // Gestures use only the dedicated input peer; navigation stays on the socket. A successful send is local
  // admission, not execution proof; never replay uncertain actions elsewhere.
  const pressedInputsRef = useRef(new Map<string, Omit<BrowserInputFrame, 'type'>>())
  // Held keys that went down while Command was down; macOS may not report their keyup.
  const commandKeysRef = useRef(new Set<string>())
  const resizeInputBusyRef = useRef<() => boolean>(() => false)
  const resumeViewportRef = useRef<() => void>(() => {})
  const releaseInputsRef = useRef<(discardKept?: boolean) => void>(() => {})
  const inputFailureAtRef = useRef(-Infinity)
  const dispatchInput = useCallback(
    (input: Omit<BrowserInputFrame, 'type' | 'tab_id'> & { tab_id?: string | null }, cleanup = false, ordered = false): boolean => {
      const initiating = ['navigate', 'navigate_back', 'reload', 'stop_loading'].includes(input.kind)
      // A scroll made before a click is sent first (#2334 Q6).
      if (!cleanup && input.kind !== 'wheel' && input.kind !== 'mouse_move') flushWheelBeforeActionRef.current()
      const held = pressedInputsRef.current
      // A release, and every move of a drag, names the tab where the press was. An
      // address command names the active tab, anything else the tab on the picture.
      const press = input.kind === 'key_up' ? held.get(`key:${input.code || input.key}`)
        : input.kind === 'mouse_up' ? held.get(`button:${input.button}`)
          : input.kind === 'mouse_move' ? [...held.values()].find((release) => release.kind === 'mouse_up') : undefined
      const tab = press?.tab_id ?? input.tab_id ?? (initiating ? activeTabIdentityRef.current : seenTab())
      if (!tab) {
        console.warn('[browser-live] input not sent, no tab is known yet:', input.kind)
        return false
      }
      const payload = { ...input, tab_id: tab }
      const sent = !initiating
        ? (ordered ? inputRef.current?.sendInput(payload, true) : inputRef.current?.sendInput(payload)) ?? false
        : wsRef.current?.sendInput(payload) ?? false
      if (!sent) {
        // The input connection reports its own failure and tries again;
        // no message of its own here (#2334).
        console.warn('[browser-live] input not sent:', input.kind)
        return false
      }
      if (input.kind === 'key_down') {
        const release: Omit<BrowserInputFrame, 'type'> = { ...payload, kind: 'key_up', modifiers: 0 }
        delete release.text
        held.set(`key:${input.code || input.key}`, release)
      }
      if (input.kind === 'key_up') held.delete(`key:${input.code || input.key}`)
      if (input.kind === 'mouse_down') held.set(`button:${input.button}`, { ...payload, kind: 'mouse_up', modifiers: 0 })
      if (input.kind === 'mouse_up') held.delete(`button:${input.button}`)
      if (input.kind === 'mouse_move') {
        for (const [key, release] of held) {
          if (release.kind === 'mouse_up') held.set(key, { ...release, x: input.x, y: input.y })
        }
      }
      if (!cleanup && (input.kind === 'key_up' || input.kind === 'mouse_up') && held.size === 0) resumeViewportRef.current()
      return true
    }, [seenTab],
  )
  const sendGesture = useCallback((input: Parameters<typeof dispatchInput>[0]) => {
    const sent = dispatchInput(input)
    if (!sent && (input.kind !== 'key_down' || !MODIFIER_KEYS.has(input.key ?? ''))) reportGestureLoss(true)
    return sent
  }, [dispatchInput, reportGestureLoss])
  const releasePhysicalInputs = useCallback(() => {
    pendingMoveRef.current = null
    pendingWheelRef.current = null
    const releases = [...pressedInputsRef.current.values()]
    pressedInputsRef.current.clear()
    for (const release of releases) dispatchInput(release, true)
    queueMicrotask(() => queueMicrotask(() => resumeViewportRef.current()))
  }, [dispatchInput])
  const flushKeptInput = useCallback(() => {
    const pending = keptInputRef.current
    if (!pending) return
    const capture = captureRef.current
    const now = performance.now()
    const proof = capture.gate.read(now)
    if (now > pending.deadline || !canIssueCommands() || capture.gate !== pending.gate || currentStreamRef.current !== pending.stream ||
        (proof.status === 'locked' && proof.reason === 'presentation-time-unavailable') || proof.status === 'needs-fresh-viewer') {
      clearKeptInput()
      return
    }
    if (pending.pointerHeld || !canDispatchInput() || shownTabRef.current !== pending.tab || capture.tab !== pending.tab ||
        proof.status !== 'ready' || !capture.boundaryCss) return
    const { inputs, lastClickDropped } = pending.prepare(capture.boundaryCss)
    clearKeptInput(false)
    let lost = lastClickDropped
    for (const input of inputs) {
      if (input.kind === 'key_up' && !pressedInputsRef.current.has(`key:${input.code || input.key}`)) continue
      if (dispatchInput({ ...input, tab_id: pending.tab }, false, true)) continue
      // A failed transport retires its held buttons and keys; don't replay the batch.
      lost = true
      break
    }
    if (lost) reportInputLoss(pending.waitingForTab)
    else if (inputs.length > 0) setInputLoss(null)
    if (pressedInputsRef.current.size === 0) resumeViewportRef.current()
  }, [canIssueCommands, canDispatchInput, clearKeptInput, dispatchInput, reportInputLoss])
  flushKeptInputRef.current = flushKeptInput

  const appendKeptInput = useCallback((event: Parameters<BrowserKeptInput['append']>[0]) => {
    if (!keptInputRef.current?.append(event)) {
      clearKeptInput()
      return false
    }
    flushKeptInput()
    return true
  }, [clearKeptInput, flushKeptInput])

  const textComposition = useBrowserTextComposition({
    identity: () => {
      const tab = keptInputRef.current?.tab ?? (canDispatchInput() ? seenTab() : null)
      const control = inputRef.current?.controlIdentity
      // Text is sent only while this is unchanged, so it names the tab it was begun in.
      return control && tab ? `${control.input_epoch}:${control.control_epoch}:${tab}` : null
    },
    send: (text) => {
      const input = { kind: 'text' as const, text, modifiers: 0 }
      return keptInputRef.current ? appendKeptInput(input) : sendGesture(input)
    },
    releaseKeys: releasePhysicalInputs,
    reportError: (message) => useUiStore.getState().addToast({ message, variant: 'error' }),
    lossReason: () => keptInputRef.current === null ? inputLossReason() : null,
    onLost: (reason) => reportInputLoss(reason === 'new-tab-not-shown'),
  })
  cancelTextRef.current = textComposition.cancel
  const textInputRef = textComposition.inputRef
  resizeInputBusyRef.current = () => pressedInputsRef.current.size > 0 || keptInputRef.current !== null || textComposition.composing()
  const releasePressedInputs = useCallback((discardKept = true) => {
    if (discardKept) clearKeptInput()
    cancelTextRef.current()
    releasePhysicalInputs()
  }, [clearKeptInput, releasePhysicalInputs])
  useEffect(() => {
    releaseInputsRef.current = releasePressedInputs
    const onVisibility = () => { if (document.hidden) releasePressedInputs() }
    const onBlur = () => releasePressedInputs()
    window.addEventListener('blur', onBlur)
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      window.removeEventListener('blur', onBlur)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [releasePressedInputs])
  useEffect(() => {
    if (annotateMode || watchOnly) releasePressedInputs()
  }, [annotateMode, watchOnly, releasePressedInputs])

  // ── Adaptive viewport (2026-07-31 operator UAT) ──────────────────────────
  // Report the panel's render box so the backend can size the CAPTURED TAB to
  // match. Before this, the tab was pinned to a hardcoded 1280x720 while this
  // panel is an arbitrary, resizable shape (measured ~890x1010, portrait), and
  // since `object-fit: contain` preserves the SOURCE aspect the page could
  // fill only one dimension — the rest was letterboxed black and too small to
  // interact with. devicePixelRatio is sent as Chromium's deviceScaleFactor,
  // which fixes the same report's blur (headless Chrome renders at DPR 1, so
  // anything displayed larger upscales).
  //
  // Debounced hard (400ms) and gated on a meaningful delta, because the
  // backend responds by REBUILDING the capture stream — tabCapture constraints
  // are pinned per stream and cannot be renegotiated on a running track — and
  // each rebuild is a brief visible blip. Sending per resize event would make
  // dragging a window a strobe.
  const lastSentViewportRef = useRef<{ w: number; h: number; dpr: number } | null>(null)
  // settleRef holds the pending "has the size stopped changing?" check — see
  // the SETTLE CHECK in push() below.
  const settleRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => {
    const el = containerRef.current
    if (!el) return undefined
    let timer: ReturnType<typeof setTimeout> | null = null
    let deferredForInput = false
    const inputDefersResize = () => {
      if (!resizeInputBusyRef.current()) return false
      deferredForInput = true
      return true
    }

    // Cold-start race (live UAT 2026-07-31, fresh machine): the attach-time
    // viewport frame can reach the gateway BEFORE the live view exists —
    // handleViewport drops it (applied=false) — and with the panel size never
    // changing again, the sub-threshold gate below suppressed every future
    // send, pinning the capture to launch geometry forever. This effect
    // re-runs when `attached` flips true (media now exists server-side), so
    // clearing the sent-marker here forces exactly one re-send at a moment
    // the server can actually apply it. Worst case is one duplicate frame,
    // which the server-side throttle absorbs.
    lastSentViewportRef.current = null

    const push = () => {
      // TRANSIENT-RESIZE GUARD (operator video 0804, 11 unintended rebuilds).
      //
      // Focusing the address bar makes Safari open its AutoFill accessory bar,
      // which shrinks the browser viewport — and therefore this container — by
      // ~50px. Measured in the recording: focused 644px, blurred 694px, focused
      // 644px again. Each transition pushed a viewport and forced a full
      // capture rebuild, which the operator sees as the panel resizing and
      // stalling for no reason they initiated.
      //
      // The container really did change size, so the ResizeObserver is not
      // wrong — what is wrong is treating a transient, focus-driven change like
      // a deliberate one. While focus sits in one of the panel's own inputs
      // (address bar, annotate field), hold the current geometry: the shrink
      // lasts exactly as long as the accessory bar does, and re-pushing on blur
      // would just replay the same rebuild in reverse.
      //
      // Deliberately checks LIVE focus rather than a stored flag: a blur that
      // never fires (element unmounted, window lost focus) would otherwise
      // wedge the guard on permanently, suppressing real resizes forever.
      //
      // This DEFERS the resize, it does not discard it. On a desktop browser
      // focusing the address bar does not change the container size at all, so
      // a genuine window resize performed while the address bar has focus
      // would otherwise be swallowed here and never recovered — no blur-driven
      // resize follows to replay it. The focusout listener registered below is
      // what closes that hole: it re-runs this same path once focus leaves, at
      // which point the size is real and either commits or dedups.
      if (textFieldHasFocus(el)) return

      const box = el.getBoundingClientRect()
      const w = Math.round(box.width)
      const h = Math.round(box.height)
      if (w < 1 || h < 1) return
      const dpr = window.devicePixelRatio || 1
      const prev = lastSentViewportRef.current
      // A rebuild costs a visible blip, so ignore sub-threshold jitter (a
      // scrollbar appearing, a 1px layout settle). 8px is below what a user
      // would notice as wrong aspect but well above incidental churn.
      if (prev && Math.abs(prev.w - w) < 8 && Math.abs(prev.h - h) < 8 && prev.dpr === dpr) return

      if (inputDefersResize()) return

      // SETTLE CHECK: only commit a size that has held still. A drag, an
      // animated sidebar, or a transient overlay produces a stream of
      // intermediate sizes; committing any of them costs a rebuild that the
      // next frame invalidates.
      //
      // On a mismatch this RE-ARMS itself rather than returning. Relying on a
      // trailing schedule() to come back would lose the resize outright
      // whenever the size stops changing DURING the settle window: the last
      // ResizeObserver event has already been consumed by the debounce, so
      // nothing else is pending, and the panel would stay the wrong size until
      // some unrelated resize happened to occur. Re-arming converges on the
      // final size on its own, and cannot spin — each pass either commits or
      // observes a NEW size, and a size that keeps changing forever is a
      // resize that is genuinely still in progress.
      const trySettle = (targetW: number, targetH: number) => {
        settleRef.current = setTimeout(() => {
          settleRef.current = null
          const now = el.getBoundingClientRect()
          const nw = Math.round(now.width)
          const nh = Math.round(now.height)
          // A degenerate measurement RE-ARMS rather than returns. Returning
          // here would recreate, one branch over, the lost-resize bug the
          // re-arm below exists to fix: a container that momentarily measures
          // 0x0 mid-chase (parent hidden for a tick, display:none flash during
          // an unrelated layout pass) would abandon the chase silently and the
          // panel would stay wrong-sized until some unrelated resize happened
          // to fire. Under the ResizeObserver path 0 -> real is itself an
          // observed change, but the window-resize FALLBACK path only hears
          // about window events, so there the resize really would be lost.
          // Re-arming costs one 250ms timer while the panel is hidden, which
          // browsers throttle anyway.
          if (nw < 1 || nh < 1) {
            trySettle(targetW, targetH)
            return
          }
          if (nw !== targetW || nh !== targetH) {
            trySettle(nw, nh) // still moving — chase the new size
            return
          }
          // Re-check the focus guard HERE, not only at push() time. A settle
          // armed while nothing was focused would otherwise commit a size
          // measured AFTER the user clicked into the address bar — the
          // AutoFill-shrunk geometry the guard exists to reject, slipping
          // through a 250ms window. Bailing without re-arming is safe ONLY
          // because the focusout listener below re-runs push() on blur; that
          // is what makes this a DEFERRAL rather than a drop.
          if (textFieldHasFocus(el)) return

          // Re-read the DPR instead of reusing push()'s: the chase can span a
          // window being dragged between displays with different pixel ratios.
          // That fires a window resize but need not change the container's CSS
          // box, so ResizeObserver may never re-enter push() — committing
          // push()'s stale DPR would stamp lastSentViewportRef with a ratio the
          // client no longer has, which is the mis-scale this field exists to
          // prevent.
          const settleDpr = window.devicePixelRatio || 1
          const settled = lastSentViewportRef.current
          // Re-check the dedup gate against the SETTLED size: the box may have
          // travelled away and come back, in which case there is nothing to
          // send and a rebuild would be pure cost.
          if (
            settled &&
            Math.abs(settled.w - nw) < 8 &&
            Math.abs(settled.h - nh) < 8 &&
            settled.dpr === settleDpr
          ) {
            return
          }
          if (inputDefersResize()) return
          const { css, gate, tab } = captureRef.current
          if (!css || css.width !== nw || css.height !== nh || (settled && settled.dpr !== settleDpr)) flushWheelBeforeResize()
          const stream = currentStreamRef.current
          // A resize can pause input even though the same tab is already visible.
          const shown = inputRef.current?.state === 'ready' && tab && tab === shownTabRef.current && tab === activeTabIdentityRef.current &&
            stream && gate.read(performance.now()).status === 'ready'
            ? { tab, gate, stream } : null
          if (wsRef.current?.sendViewport(nw, nh, settleDpr)) {
            viewportInputWaitRef.current = shown
            lastSentViewportRef.current = { w: nw, h: nh, dpr: settleDpr }
          } else {
            // Log only (#2334): the next resize or Retry sends the size again.
            // A picture that then does not come is the normal 15 s clock.
            console.warn('[browser-live] browser resize was not sent')
          }
        }, VIEWPORT_SETTLE_MS)
      }
      if (settleRef.current !== null) clearTimeout(settleRef.current)
      trySettle(w, h)
    }

    const schedule = () => {
      if (timer !== null) clearTimeout(timer)
      timer = setTimeout(() => {
        timer = null
        push()
      }, 400)
    }

    // Keep one deferred resize and remeasure after the final release. Never
    // rebuild capture halfway through a held gesture or native composition.
    const resumeAfterInput = () => {
      if (!deferredForInput || resizeInputBusyRef.current()) return
      deferredForInput = false
      // Focus churn can notify without resizing; a real change can also
      // return to the sent size while input is held. Neither needs a pause.
      const box = el.getBoundingClientRect()
      const w = Math.round(box.width), h = Math.round(box.height)
      const previous = lastSentViewportRef.current
      if (previous && Math.abs(previous.w - w) < 8 && Math.abs(previous.h - h) < 8 && previous.dpr === (window.devicePixelRatio || 1)) return
      if (w > 0 && h > 0) flushWheelBeforeResize()
      schedule()
    }
    resumeViewportRef.current = resumeAfterInput

    // Initial push once connected — the WS may not be open on first mount, so
    // `connected` is a dependency and this re-runs when it flips true.
    if (connected) schedule()

    // BLUR CATCH-UP — the other half of the focus guard, and the thing that
    // makes suppression a deferral instead of a silent drop.
    //
    // Both review passes independently proved the same hole: a REAL resize
    // that completes while a text field holds focus is suppressed by the
    // guard and then never retried, because recovery was left to "some later
    // resize event" that need not ever come. On a desktop browser, focusing
    // the address bar does not change the container size at all, so blur
    // produces no resize either — drag the window larger while typing a URL
    // and the panel stayed pinned to the old geometry indefinitely.
    //
    // focusout fires on every focus departure, including the accessory-bar
    // case (where it is redundant — the size change fires its own resize —
    // and harmlessly dedups). Routing through schedule() rather than push()
    // reuses the debounce, so focus churn cannot stampede the settle chase.
    document.addEventListener('focusout', schedule)
    window.visualViewport?.addEventListener('resize', schedule)

    // ResizeObserver is guarded, not assumed. Adaptive sizing is an
    // enhancement; an environment without the API (jsdom under test, an old
    // or locked-down browser) must still get a working panel rather than a
    // crash that takes the whole live view down — which is exactly what an
    // unguarded `new ResizeObserver` did when this landed (174 tests, 8
    // files, all "ResizeObserver is not defined"). Falling back to window
    // resize still tracks the common case, since the panel is sized by the
    // viewport; it just misses container-only changes such as the sidebar
    // being pinned or unpinned.
    if (typeof ResizeObserver === 'undefined') {
      window.addEventListener('resize', schedule)
      return () => {
        if (resumeViewportRef.current === resumeAfterInput) resumeViewportRef.current = () => {}
        if (timer !== null) clearTimeout(timer)
        if (settleRef.current !== null) clearTimeout(settleRef.current)
        window.removeEventListener('resize', schedule)
        document.removeEventListener('focusout', schedule)
      window.visualViewport?.removeEventListener('resize', schedule)
      }
    }

    const ro = new ResizeObserver(schedule)
    ro.observe(el)
    return () => {
      if (resumeViewportRef.current === resumeAfterInput) resumeViewportRef.current = () => {}
      if (timer !== null) clearTimeout(timer)
      if (settleRef.current !== null) clearTimeout(settleRef.current)
      document.removeEventListener('focusout', schedule)
      window.visualViewport?.removeEventListener('resize', schedule)
      ro.disconnect()
    }
    // `attached` is load-bearing, not incidental (BLOCKER caught in review):
    // containerRef is only attached once a session is attached (the
    // container div is gated on `attached`), but `connected` flips true from
    // ws.onopen — SECONDS before a WebRTC stream ever attaches, since the
    // backend's cold capture start can run ~25s. With `[connected]` alone
    // this effect ran exactly once, while containerRef.current was still
    // null, bailed, and never re-ran — so sendViewport was NEVER called on a
    // fresh open and the capture stayed at its hardcoded default. Same
    // dependency shape the wheel listener below already uses, for the same
    // reason.
  }, [connected, attached, flushWheelBeforeResize])

  const flushPendingMove = useCallback(() => {
    const pending = pendingMoveRef.current
    if (!pending) return
    pendingMoveRef.current = null
    // Reviewer finding (queued-move leak): re-validate the drive gate at
    // FLUSH time, not just at schedule time — the generation can change
    // (or the connection can drop, or annotate mode can engage) in the gap
    // between the pointermove that scheduled this flush and the animation
    // frame/timer actually firing. Without this, a queued position captured
    // before that change could leak into the tab a frame later, after
    // annotation or disconnection has disabled input.
    if (!canDispatchInput()) return
    dispatchInput(
      {
        kind: 'mouse_move',
        tab_id: pending.tab,
        x: pending.x,
        y: pending.y,
        modifiers: pending.modifiers,
        // Fault 3 — carried from the pointermove's own mapping call, not
        // re-derived here; see pendingMoveRef's doc comment.
        ...captureDimsFields(pending),
      },
    )
  }, [canDispatchInput, dispatchInput])

  // Coalesce moves on a TIMER, not on requestAnimationFrame (operator report,
  // 2026-08-04: "inputs feel laggy/slowish", worst while a video plays).
  //
  // rAF ties the network send to the LOCAL RENDERING pipeline. Whenever the
  // page is busy compositing — exactly what happens while the panel is
  // decoding and painting a video stream — frame callbacks stretch out, so
  // pointer positions queue behind rendering work that has nothing to do with
  // them. The delay is also unpredictable, which is what makes it feel
  // sluggish rather than merely slow.
  //
  // A fixed interval decouples the two: input flows at a steady, known rate
  // regardless of what the compositor is doing. MOVE_FLUSH_MS is set below the
  // server's own rate cap so the pacing stays client-side and predictable
  // instead of being shaped by server-side drops.
  const flushPendingWheel = useCallback(() => {
    const pending = pendingWheelRef.current
    if (!pending) return
    pendingWheelRef.current = null
    // Same flush-time re-validation as the move drain: the capture can change,
    // annotate mode can engage, or the socket can drop between the wheel event
    // and this tick.
    if (!canDispatchInput()) return
    dispatchInput({
      kind: 'wheel',
      tab_id: pending.tab,
      x: pending.x,
      y: pending.y,
      delta_x: pending.deltaX,
      delta_y: pending.deltaY,
      modifiers: pending.modifiers,
      // Fault 3 (browser-viewport-input-rootcause-2026-07-31.md) — see
      // captureDimsFields's doc comment for why this is a spread, not a
      // direct assignment.
      ...captureDimsFields(pending),
    })
  }, [canDispatchInput, dispatchInput])

  // Move is drained BEFORE wheel: that is the order a real browser delivers
  // them in when a pointer moves and scrolls in the same tick, and the remote
  // page's hit-testing depends on the cursor already being where the scroll
  // happens.
  flushWheelBeforeActionRef.current = flushPendingWheel

  const flushPendingInput = useCallback(() => {
    inputFlushScheduledRef.current = false
    inputFlushTimerRef.current = null
    flushPendingMove()
    flushPendingWheel()
  }, [flushPendingMove, flushPendingWheel])

  const cancelInputFlush = useCallback(() => {
    if (inputFlushTimerRef.current !== null) clearTimeout(inputFlushTimerRef.current)
    inputFlushTimerRef.current = null
    inputFlushScheduledRef.current = false
  }, [])

  const scheduleInputFlush = useCallback(() => {
    if (inputFlushScheduledRef.current) return
    inputFlushScheduledRef.current = true
    inputFlushTimerRef.current = setTimeout(flushPendingInput, MOVE_FLUSH_MS)
  }, [flushPendingInput])

  // ── Native (non-passive) wheel listener — React's synthetic onWheel is
  // passive by default, so preventDefault() inside a JSX handler would warn
  // and no-op. Attached once; reads live state via refs to avoid re-binding
  // on every incoming frame. ──
  useEffect(() => {
    const el = containerRef.current
    if (!el) return undefined
    function onWheel(e: WheelEvent) {
      if (keptInputRef.current) {
        e.preventDefault()
        return
      }
      reportGestureLoss()
      // Annotation, watching only and disconnection block remote wheel input.
      if (!canDispatchInput() || !attachedRef.current) return
      e.preventDefault()
      const rect = el!.getBoundingClientRect()
      const device = mapPointerToDeviceCoords(e.clientX, e.clientY, rect)
      if (!device) return
      // Accumulate; the shared pacer dispatches. preventDefault() still has to
      // happen synchronously above, or the host page scrolls instead.
      const modifiers = computeModifiers(e)
      let prev = pendingWheelRef.current
      if (prev && (prev.x !== device.x || prev.y !== device.y || prev.modifiers !== modifiers)) {
        // A changed position can target another scroll container; a changed
        // modifier can turn scrolling into zoom. Finish the original gesture.
        flushPendingMove()
        flushPendingWheel()
        prev = null
      }
      pendingWheelRef.current = {
        tab: seenTab(),
        x: device.x,
        y: device.y,
        modifiers,
        deltaX: (prev?.deltaX ?? 0) + e.deltaX,
        deltaY: (prev?.deltaY ?? 0) + e.deltaY,
        captureWidth: device.captureWidth,
        captureHeight: device.captureHeight,
      }
      scheduleInputFlush()
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [attached, canDispatchInput, reportGestureLoss, mapPointerToDeviceCoords, scheduleInputFlush, flushPendingMove, flushPendingWheel, seenTab])


  // Cancel any in-flight coalesced move on unmount — nothing to flush once
  // the socket is about to be closed/detached by the WS lifecycle effect.
  useEffect(() => {
    return () => {
      if (inputFlushTimerRef.current !== null) clearTimeout(inputFlushTimerRef.current)
      inputFlushTimerRef.current = null
      inputFlushScheduledRef.current = false
      pendingMoveRef.current = null
      pendingWheelRef.current = null
    }
  }, [])

  // ── Annotate mode (ADR-039 D-B1/B2) ─────────────────────────────────────

  const resetSelection = useCallback(() => {
    annotateDraggingRef.current = false
    selectionStartClientRef.current = null
    setSelectionStart(null)
    setSelectionCurrent(null)
  }, [])

  const handleCancelAnnotation = useCallback(() => {
    if (pendingAnnotationRef.current) URL.revokeObjectURL(pendingAnnotationRef.current.previewUrl)
    setPendingAnnotation(null)
    setAnnotateComment('')
    setAnnotateError(null)
    resetSelection()
  }, [resetSelection])

  const handleToggleAnnotate = useCallback(() => {
    if (annotateMode) {
      setAnnotateMode(false)
      handleCancelAnnotation()
      return
    }
    // The annotate effect above lets go of every held key and button.
    setAnnotateMode(true)
  }, [annotateMode, handleCancelAnnotation])

  // Crops the CURRENTLY-RENDERED <video> sink to a PNG File (mirrors the
  // canvas pattern in media-actions.ts's fetchImagePng). Reads the live
  // element at call time (not a stale snapshot) so the crop always reflects
  // exactly what the user was looking at when they finished the drag/click.
  // `readyState >= 2` (HAVE_CURRENT_DATA) means "there is an actual decoded
  // frame available to draw right now," not just "the element exists in the
  // DOM." `drawCropToPngFile` reuses `scaleCropToImagePixels` to correct for
  // a recapture-driven resolution change landing mid-gesture (see that
  // function's own doc comment).
  const cropFrameToFile = useCallback(
    async (rect: FrameCropRect, frameWidth: number, frameHeight: number): Promise<File | null> => {
      const video = videoRef.current
      if (!video || video.readyState < 2 || video.videoWidth === 0 || video.videoHeight === 0) return null
      return drawCropToPngFile(video, video.videoWidth, video.videoHeight, rect, frameWidth, frameHeight)
    },
    [],
  )

  const annotationFrameSnapshot = useCallback((): BrowserAnnotationFrame | null => {
    const capture = captureRef.current
    const dims = activeFrameDims()
    const source = currentStreamRef.current
    if (!dims || !source || !capture.id || !capture.css || capture.marker === null || capture.gate.read(performance.now()).status !== 'ready') return null
    return {
      captureId: capture.id, generation: capture.generation, marker: capture.marker,
      cssWidth: capture.css.width, cssHeight: capture.css.height,
      videoWidth: dims.width, videoHeight: dims.height, source,
    }
  }, [activeFrameDims])

  // Finalizes a drag/click selection into a pendingAnnotation (crop + open
  // the comment popover). Never forwards anything over the control-input WS
  // path — annotate mode is a purely local, client-side interaction until
  // the user hits Send (submitAnnotation).
  const finalizeSelection = useCallback(
    async (containerRect: DOMRect, startClient: { x: number; y: number }, endClient: { x: number; y: number }) => {
      // No popover is open yet at any failure point here (pendingAnnotation
      // is only set on full success below) — setAnnotateError would render
      // into a popover that doesn't exist, and silently returning would leave
      // the frozen selection box up with no feedback (a stuck-looking UI).
      // Every failure path — frame gone, unmeasurable container, degenerate
      // crop rect, or the crop itself failing — toasts and resets instead.
      const fail = () => {
        useUiStore.getState().addToast({ message: 'Could not capture that region — try again.', variant: 'error' })
        resetSelection()
      }
      // activeFrameDims() resolves to the <video>'s videoWidth/videoHeight —
      // the SAME resolver the pointer/wheel handlers use, so the crop rect
      // computed here always matches what cropFrameToFile actually draws
      // from.
      const dims = activeFrameDims()
      if (!dims) return fail()
      // Letterbox correction (2026-07-31) — the precondition this component's
      // `fillContainer` doc comment names for enabling that mode alongside
      // `canAnnotate`. Under `fillContainer` the media element is `w-full
      // h-full object-contain`, so it fills the box and REAL letterbox /
      // pillarbox bars appear whenever the container's aspect ratio differs
      // from the content's — which is the normal case for the docked panel (a
      // tall, narrow column showing a wide page). Mapping a client point
      // against the raw container rect would then treat the bars as part of
      // the image and skew every crop toward the wrong region.
      //
      // The pointer/wheel path already did this (see mapPointerToDeviceCoords);
      // the annotate path did not, which is precisely why the two could not be
      // combined. Routing the rect through the same helper removes that
      // restriction. Degenerate/zero-size boxes are handled inside
      // computeObjectContainRect, and when aspect ratios happen to match it
      // returns the box unchanged — so this is a no-op in the non-letterboxed
      // case rather than a behaviour change.
      const contentRect = computeObjectContainRect(containerRect, dims.width, dims.height)
      const startPx = mapClientToFramePixels(startClient.x, startClient.y, contentRect, dims.width, dims.height)
      const endPx = mapClientToFramePixels(endClient.x, endClient.y, contentRect, dims.width, dims.height)
      if (!startPx || !endPx) return fail()
      const cropRect = computeCropRect(startPx, endPx, dims.width, dims.height)
      if (!cropRect) return fail()

      const frame = annotationFrameSnapshot()
      const point = annotationCssPoint(cropRect, frame)
      const file = await cropFrameToFile(cropRect, dims.width, dims.height)
      if (!file) return fail()
      setPendingAnnotation({ file, previewUrl: URL.createObjectURL(file), point, frame })
    },
    [cropFrameToFile, resetSelection, activeFrameDims, annotationFrameSnapshot],
  )

  // Address-bar navigation uses the same ordered connection as live input.
  const handleOmniboxSubmit = useCallback(
    (e: React.FormEvent) => {
      e.preventDefault()
      const resolved = resolveOmniboxInput(urlInput)
      if (!resolved) return
      if (!canIssueCommands()) return
      setStatusMessage(null)
      setStatusIsError(false)
      releasePressedInputs()
      if (!dispatchInput({ kind: 'navigate', url: resolved })) return
      setUrlInput(resolved)
      sentAddressRef.current = resolved
      typedSinceAddressSentRef.current = false
      urlBarEditingRef.current = false
    },
    [urlInput, canIssueCommands, dispatchInput, releasePressedInputs],
  )

  const handleToolbarNav = useCallback(
    (kind: 'navigate_back' | 'reload' | 'stop_loading') => {
      if (!canIssueCommands()) return
      setStatusMessage(null)
      setStatusIsError(false)
      releasePressedInputs()
      dispatchInput({ kind })
    },
    [canIssueCommands, dispatchInput, releasePressedInputs],
  )

  const sendTabAction = useCallback((...args: Parameters<BrowserLiveWsConnection['sendTabAction']>) => {
    if (!canIssueCommands()) return
    const [action, id] = args
    releasePressedInputs()
    const input = inputRef.current
    if (wsRef.current?.sendTabAction(...args)) {
      if (input) tabCommands.sent(action, id, input.controlIdentity)
    } else {
      const message = {
        switch: 'Could not switch tabs — check your connection and try again.',
        close: 'Could not close that tab — check your connection and try again.',
        open: 'Could not open a new tab — check your connection and try again.',
      }[action]
      useUiStore.getState().addToast({ message, variant: 'error' })
    }
  }, [canIssueCommands, releasePressedInputs, tabCommands])

  const handleTabSwitch = useCallback((id: string) => {
    // The first picture can be on screen before it has a committed capture boundary.
    // For a later tab, never mistake the retained picture for the new one.
    if (!tabCommands.busy && pictureShown && id === activeTabIdentityRef.current && id === seenTab() && !tabPicturePending()) return
    sendTabAction('switch', id)
  }, [tabCommands, pictureShown, seenTab, tabPicturePending, sendTabAction])
  const handleTabClose = useCallback((id: string) => sendTabAction('close', id), [sendTabAction])
  const handleTabOpen = useCallback(() => sendTabAction('open'), [sendTabAction])

  const keptPointer = useCallback((e: React.PointerEvent<HTMLDivElement>, kind: 'mouse_down' | 'mouse_up' | 'mouse_move') => {
    const stream = currentStreamRef.current
    const now = performance.now()
    // Pointer timestamps are relative to the document's time origin in modern browsers.
    const at = Math.min(e.timeStamp, now)
    const frame = stream && captureRef.current.gate.presentedFrame(stream, at)
    const video = frame?.width && frame.height ? { width: frame.width, height: frame.height } : activeFrameDims()
    if (!video || !containerRef.current) return null
    const event: KeptPointer = {
      input: { kind, modifiers: computeModifiers(e), ...(kind === 'mouse_move' ? {} : { button: mapMouseButton(e.button) }) },
      pointerId: e.pointerId, x: e.clientX, y: e.clientY, rect: containerRef.current.getBoundingClientRect(), video,
    }
    return { event, stream, rtp: frame?.rtpTimestamp }
  }, [activeFrameDims])

  const handlePointerMove = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (isFrameButton(e.target)) return
    if (annotateMode) {
      if (!annotateDraggingRef.current || !containerRef.current) return
      const rect = containerRef.current.getBoundingClientRect()
      setSelectionCurrent({ x: e.clientX - rect.left, y: e.clientY - rect.top })
      return
    }
    if (keptInputRef.current) {
      const point = keptPointer(e, 'mouse_move')
      if (point) appendKeptInput(point.event)
      return
    }
    if (!canDispatchInput() || !attachedRef.current || !containerRef.current) return
    const rect = containerRef.current.getBoundingClientRect()
    // Local cursor overlay updates immediately every event — only the
    // network send is throttled, so the synthetic cursor still tracks the
    // pointer at full native resolution.
    const device = mapPointerToDeviceCoords(e.clientX, e.clientY, rect)
    if (!device) return
    // Keep the CSS position computed at this event through the deferred send.
    pendingMoveRef.current = {
      tab: seenTab(),
      x: device.x,
      y: device.y,
      modifiers: computeModifiers(e),
      // Captured HERE, at the same event that computed x/y, and ride through
      // to the coalesced flush unchanged — the stream geometry can drift
      // between this event and the timer firing, and re-reading at flush
      // would report a capture size that no longer matches the already-mapped
      // x/y (Fault 3; see captureDimsFields).
      captureWidth: device.captureWidth,
      captureHeight: device.captureHeight,
    }
    // While a button is held every movement is sent, in order with press and
    // release, so drawing and dragging keep their path (#2334 B2 exception).
    if ([...pressedInputsRef.current.keys()].some((key) => key.startsWith('button:'))) {
      flushPendingMove()
      return
    }
    scheduleInputFlush()
  }, [scheduleInputFlush, flushPendingMove, annotateMode, canDispatchInput, mapPointerToDeviceCoords, seenTab, keptPointer, appendKeptInput])

  // Focuses the frame container (so keyboard input starts flowing) and
  // best-effort captures the pointer so a drag that leaves the container
  // bounds (a fast selection, or a slider drag) still
  // delivers move/up events here — without this, releasing outside the
  // frame would leave the remote page thinking the mouse button is still
  // held down. Shared by both handlePointerDown branches (annotate-drag
  // start and remote mouse_down) — the capture step is identical either way.
  const focusAndCapturePointer = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (annotateMode) containerRef.current?.focus()
    else {
      textComposition.activate()
      const sink = textInputRef.current
      const bounds = e.currentTarget.getBoundingClientRect()
      if (sink) {
        sink.style.left = `${Math.max(0, Math.min(bounds.width - 1, e.clientX - bounds.left))}px`
        sink.style.top = `${Math.max(0, Math.min(bounds.height - 1, e.clientY - bounds.top))}px`
        sink.focus({ preventScroll: true })
      }
    }
    try {
      e.currentTarget.setPointerCapture(e.pointerId)
    } catch {
      // Pointer capture is best-effort — unsupported/jsdom environments fall
      // back to normal bounds-limited pointer events.
    }
  }, [annotateMode, textInputRef, textComposition])

  const keepPointerDown = useCallback((e: React.PointerEvent<HTMLDivElement>): boolean => {
    const state = inputRef.current?.state
    const tab = activeTabIdentityRef.current
    const viewport = viewportInputWaitRef.current
    const { gate } = captureRef.current
    const resizingShownTab = state === 'switching' && viewport !== null && viewport.tab === tab && viewport.gate === gate && viewport.stream === currentStreamRef.current
    const waitingForTab = newTabNotShown()
    if ((!waitingForTab && !resizingShownTab && !keptInputRef.current) || !tab || !canIssueCommands() ||
        (state !== 'ready' && state !== 'switching')) return false
    const point = keptPointer(e, 'mouse_down')
    if (!point?.stream || point.rtp === undefined) {
      if (keptInputRef.current) clearKeptInput()
      else reportInputLoss(waitingForTab)
      return true
    }
    const pending = keptInputRef.current ?? new BrowserKeptInput(tab, gate, point.stream, clearKeptInput, waitingForTab)
    keptInputRef.current = pending
    if (!pending.press(point.rtp, point.event)) clearKeptInput()
    else focusAndCapturePointer(e)
    return true
  }, [newTabNotShown, canIssueCommands, keptPointer, clearKeptInput, reportInputLoss, focusAndCapturePointer])

  const handlePointerDown = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    // Capturing the pointer here would redirect the Retry click to the frame.
    if (isFrameButton(e.target)) return
    if (keepPointerDown(e)) return
    if (annotateMode) {
      // pendingAnnotationRef (not state) — a selection popover already open
      // must be Cancelled or Sent before starting a new drag; reading the
      // ref (rather than adding pendingAnnotation to the dep array) keeps
      // this callback's identity stable across every popover open/close.
      if (!attachedRef.current || !containerRef.current || pendingAnnotationRef.current) return
      focusAndCapturePointer(e)
      const rect = containerRef.current.getBoundingClientRect()
      const point = { x: e.clientX - rect.left, y: e.clientY - rect.top }
      selectionStartClientRef.current = { x: e.clientX, y: e.clientY }
      annotateDraggingRef.current = true
      setSelectionStart(point)
      setSelectionCurrent(point)
      return
    }
    // Require a presented current page and valid content coordinates before
    // capturing the pointer.
    if (!canDispatchInput()) { reportGestureLoss(); return }
    if (!attachedRef.current || !activeFrameDims() || !captureRef.current.css) {
      reportGestureLoss(true)
      return
    }
    if (!containerRef.current) return
    const rect = containerRef.current.getBoundingClientRect()
    const device = mapPointerToDeviceCoords(e.clientX, e.clientY, rect)
    if (!device) return
    focusAndCapturePointer(e)
    // Drop any coalesced move still waiting to be sent (operator report,
    // 2026-08-04: a click on the video's fullscreen button "did not show the
    // effect"). mouse_down maps its OWN fresh coordinates from this event, so
    // it is always accurate — but a pending move captured up to MOVE_FLUSH_MS
    // earlier would otherwise flush AFTER it, and the remote browser would see
    // press-at-target followed by move-from-an-older-position. That reordering
    // can drag the press off its target or cancel the click outright.
    //
    // The stale position is not merely redundant, it is actively wrong: this
    // event's coordinates supersede it. Clearing the scheduled flag too means
    // the next real move re-arms the timer normally.
    pendingMoveRef.current = null
    cancelInputFlush()
    // A pending WHEEL is flushed rather than dropped: unlike the move, it is
    // not superseded by this event, and letting it land after the press would
    // scroll the target out from under a click that already happened.
    flushPendingWheel()

    const sent = sendGesture(
      {
        kind: 'mouse_down',
        x: device.x,
        y: device.y,
        button: mapMouseButton(e.button),
        modifiers: computeModifiers(e),
        // Fault 3 — the dims of the space this event's x/y were mapped into;
        // without them the gateway dispatches raw capture-frame coordinates
        // against the tab's real CSS viewport (see captureDimsFields).
        ...captureDimsFields(device),
      },
    )
    // The click ring shows at once, before any answer, but only when the
    // click was handed to the open input connection.
    if (sent) {
      setInputLoss(null)
      const ringId = ++clickRingIdRef.current
      setClickRings((rings) => [...rings, { id: ringId, x: e.clientX - rect.left, y: e.clientY - rect.top }])
      const timer = setTimeout(() => {
        clickRingTimersRef.current.delete(timer)
        setClickRings((rings) => rings.filter((ring) => ring.id !== ringId))
      }, CLICK_RING_LIFETIME_MS)
      clickRingTimersRef.current.add(timer)
    }
  }, [
    annotateMode,
    canDispatchInput, reportGestureLoss, keepPointerDown,
    activeFrameDims,
    focusAndCapturePointer,
    mapPointerToDeviceCoords,
    sendGesture,
    cancelInputFlush,
    flushPendingWheel,
  ])

  const handlePointerUp = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (annotateMode) {
      if (!annotateDraggingRef.current || !containerRef.current) {
        annotateDraggingRef.current = false
        return
      }
      annotateDraggingRef.current = false
      const startClient = selectionStartClientRef.current
      const rect = containerRef.current.getBoundingClientRect()
      setSelectionCurrent({ x: e.clientX - rect.left, y: e.clientY - rect.top })
      if (startClient) {
        void finalizeSelection(rect, startClient, { x: e.clientX, y: e.clientY })
      }
      return
    }
    if (keptInputRef.current?.pointerHeld) {
      const point = keptPointer(e, 'mouse_up')
      if (point) appendKeptInput(point.event)
      else clearKeptInput()
      return
    }
    // Release only a button whose press was sent by this viewer.
    if (!canDispatchInput() || !attachedRef.current || !containerRef.current) return
    const rect = containerRef.current.getBoundingClientRect()
    const release = pressedInputsRef.current.get(`button:${mapMouseButton(e.button)}`)
    if (!release) return
    const device = mapPointerToDeviceCoords(e.clientX, e.clientY, rect, true)
    if (!device) {
      dispatchInput(release, true)
      return
    }
    // Same supersede-the-stale-move rule as handlePointerDown, applied to the
    // OTHER end of the gesture. mouse_up maps its own fresh coordinates, so a
    // coalesced move captured up to MOVE_FLUSH_MS earlier would land AFTER the
    // release and the remote page would see release-at-target followed by a
    // move from a stale position. For a drag, slider, or text selection — all
    // of which read the last move relative to the release — that is a wrong
    // drop point, not merely a redundant event. A pending WHEEL is flushed
    // rather than dropped, for the same ordering reason as in pointerdown.
    pendingMoveRef.current = null
    cancelInputFlush()
    flushPendingWheel()
    dispatchInput(
      {
        kind: 'mouse_up',
        x: device.x,
        y: device.y,
        button: mapMouseButton(e.button),
        modifiers: computeModifiers(e),
        // Fault 3 — same as mouse_down; the release's landing point must be
        // rescaled by the same space the press was (see captureDimsFields).
        ...captureDimsFields(device),
      },
    )
  }, [
    annotateMode,
    finalizeSelection,
    canDispatchInput, keptPointer, appendKeptInput, clearKeptInput,
    mapPointerToDeviceCoords,
    dispatchInput,
    cancelInputFlush,
    flushPendingWheel,
  ])

  const handleSendAnnotation = useCallback(() => {
    const annotation = pendingAnnotation
    const comment = annotateComment.trim()
    if (!annotation || comment.length === 0) return
    setAnnotateSubmitting(true)
    setAnnotateError(null)
    // sessionId/agentId — this view's own pinned props, NOT re-read from
    // useSessionStore — so the annotation always targets the browser being
    // annotated even if the globally-active chat has since changed.
    submitAnnotation({
      comment, file: annotation.file, point: annotation.point, sessionId, agentId,
      isPointCurrent: () => sameAnnotationFrame(annotation.frame, annotationFrameSnapshot()),
    })
      .then(() => {
        useUiStore.getState().addToast({ message: 'Annotation sent to the agent.', variant: 'success' })
        URL.revokeObjectURL(annotation.previewUrl)
        setPendingAnnotation(null)
        setAnnotateComment('')
        setAnnotateMode(false)
        resetSelection()
      })
      .catch((err: unknown) => {
        if (err instanceof AnnotationBusyError) {
          // Never a silent no-op: surface via toast AND keep the popover
          // open (pendingAnnotation is untouched) so the user can just hit
          // Send again once the agent is free.
          useUiStore.getState().addToast({ message: err.message, variant: 'error' })
          return
        }
        setAnnotateError(err instanceof Error ? err.message : String(err))
      })
      .finally(() => {
        setAnnotateSubmitting(false)
      })
  }, [pendingAnnotation, annotateComment, resetSelection, sessionId, agentId, annotationFrameSnapshot])

  // Esc goes to the page like any other key, except where it closes something
  // of the panel itself: an open annotation first, then annotate mode.
  // F6 is the way out for the keyboard, in every state: Esc and Tab belong to
  // the page. The page sees neither its press nor its release.
  const handleKeyDown = useCallback((e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'F6' && !e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey) {
      e.preventDefault()
      releasePressedInputs()
      const address = addressBarRef.current
      // The address field is off while watching only, or before permission is known.
      const next = address?.disabled
        ? address.form?.parentElement?.querySelector<HTMLElement>('button:not(:disabled)')
        : address
      next?.focus()
      return
    }
    // Tab can leave the remote input sink while the picture has a local Retry.
    if (overlayRetryVisible && e.key === 'Tab' && !e.ctrlKey && !e.altKey && !e.metaKey) {
      releasePressedInputs()
      return
    }
    const fromButton = isFrameButton(e.target)
    // The picture's input method owns Escape only during text composition.
    if (!fromButton && textComposition.nativeKey(e)) return
    if (fromButton) return // Leave native button activation to the browser.
    if (annotateMode && e.key === 'Escape') {
      e.preventDefault()
      if (annotateSubmitting) return
      if (pendingAnnotationRef.current) handleCancelAnnotation()
      else handleToggleAnnotate()
      return
    }
    if (!keptInputRef.current && !canDispatchInput()) {
      if (!MODIFIER_KEYS.has(e.key)) reportGestureLoss()
      // The page takes no keys from someone who can only watch, so Tab moves on.
      if (!(watchOnlyRef.current && e.key === 'Tab')) e.preventDefault()
      return
    }
    e.preventDefault()
    if (e.repeat && ignoreRepeatRef.current) return
    ignoreRepeatRef.current = false
    const modifiers = computeModifiers(e)
    const id = `key:${e.code || e.key}`
    // A repeat of a key held from before Command does not count.
    if (!pressedInputsRef.current.has(id)) {
      if (e.metaKey && !MODIFIER_KEYS.has(e.key)) commandKeysRef.current.add(id)
      else commandKeysRef.current.delete(id)
    }
    // Keep physical transitions for page shortcuts/games and provide the
    // browser-composed character on keydown for text fields and layout keys.
    const input = { kind: 'key_down' as const, key: e.key, code: e.code, key_code: e.keyCode, modifiers,
      ...(isPrintableKey(e, navigator.platform) ? { text: e.key } : {}) }
    if (keptInputRef.current) appendKeptInput(input)
    else sendGesture(input)
  }, [annotateMode, annotateSubmitting, handleCancelAnnotation, handleToggleAnnotate, canDispatchInput, reportGestureLoss, sendGesture, appendKeptInput,
    textComposition.nativeKey, overlayRetryVisible, releasePressedInputs])

  const handleKeyUp = useCallback((e: React.KeyboardEvent<HTMLDivElement>) => {
    if (textComposition.composing() || e.nativeEvent.isComposing) return
    if (keptInputRef.current && !isFrameButton(e.target)) {
      e.preventDefault()
      appendKeptInput({ kind: 'key_up', key: e.key, code: e.code, key_code: e.keyCode, modifiers: computeModifiers(e) })
      return
    }
    if (!canDispatchInput()) return
    // Space activates a focused button on keyup; still release any held remote key.
    if (!isFrameButton(e.target)) e.preventDefault()
    if (pressedInputsRef.current.has(`key:${e.code || e.key}`)) {
      dispatchInput({ kind: 'key_up', key: e.key, code: e.code, key_code: e.keyCode, modifiers: computeModifiers(e) })
    }
    // macOS reports no keyup for a key pressed together with Command. Without
    // this it would stay down in the page until the panel loses the focus.
    if (e.key === 'Meta') {
      for (const id of commandKeysRef.current) {
        const release = pressedInputsRef.current.get(id)
        if (release) dispatchInput(release)
      }
      commandKeysRef.current.clear()
    }
  }, [canDispatchInput, dispatchInput, textComposition, appendKeptInput])

  // Operator directive (JPEG-fallback removal) — the one manual "try live
  // video again" entry point, offered wherever `displayError` is shown (the
  // empty-state error and the stuck-decoding overlay below). Clears the
  // stale error optimistically so the UI immediately reflects "trying
  // again" rather than showing the old failure while a fresh attempt is
  // already in flight; a repeat failure re-populates it via `onFallback`.
  // The machine's own automatic retry (exponential backoff, its own budget
  // — browserWebRTC.ts) runs independently of this; this button is for
  // after that budget is exhausted, or a manual nudge.
  //
  // Bugfix (MED, external review F7, 2026-08-13): `machine.start()` alone
  // (the old body) is a documented no-op once the machine is already
  // 'offering' or 'connected' (browserWebRTC.ts's own doc comment) — exactly
  // the state a `firstFrameTimedOut` failure leaves it in (ICE connected,
  // stream attached, just no decoded pixels), so clicking Retry for THAT
  // failure did nothing observable: no new offer went out, and neither
  // `firstFrameTimedOut` nor `webrtcError` was cleared, so the identical
  // message just sat there looking clicked-and-ignored. `stop()` first
  // forces a clean teardown (closes the stale PC/DC, cancels any pending
  // auto-retry, resets the machine to 'idle') so the following `start()`
  // always begins a genuinely fresh negotiation attempt, regardless of what
  // state the machine was previously stuck in — and `firstFrameTimedOut` is
  // now cleared here too, alongside `webrtcError`, since it is the OTHER
  // source `displayError` can come from (see `displayError`'s own doc
  // comment) and a real retry attempt must reset both, not just one.
  // #2334: one Retry for everything. It clears the kept errors and starts
  // BOTH connections (picture and input) afresh; the notice state resets with
  // the new attempt.
  const retryLive = () => {
    setStatusMessage(null)
    setStatusIsError(false)
    // #1302: Retry is the one path out of the browser-off state; if the
    // setting is still off, the same refusal returns once.
    setBrowserDisabledNotice(null)
    setWebrtcError(null)
    setVideoHealth(null)
    setFirstFrameTimedOut(false)
    setFirstFrameDeadlineNonce((n) => n + 1)
    releaseInputsRef.current()
    setStatusState('connecting')
    setConnectionAttempt((attempt) => attempt + 1)
  }

  return (
    <div data-input-mode="dedicated" data-input-blocked-by={inputGateBlockedBy() || undefined} data-input-state={inputState} data-live-notice={liveNotice ?? undefined} className={cn('relative flex h-full min-h-0 flex-col bg-[var(--color-primary)]', className)}>
      <BrowserLiveTabStrip
        tabState={tabState}
        connected={connected && watchOnly === false}
        onTabSwitch={handleTabSwitch}
        onTabClose={handleTabClose}
        onTabOpen={handleTabOpen}
        onPopOut={onPopOut}
        onClose={onClose}
      />

      <BrowserLiveToolbar
        connected={connected}
        annotateMode={annotateMode}
        urlInput={urlInput}
        onUrlChange={(value) => {
          typedSinceAddressSentRef.current = true
          urlBarEditingRef.current = true // also when typing goes on after Enter
          setUrlInput(value)
        }}
        onUrlFocus={() => { urlBarEditingRef.current = true }}
        onUrlBlur={() => { urlBarEditingRef.current = false }}
        onOmniboxSubmit={handleOmniboxSubmit}
        onToolbarNav={handleToolbarNav}
        addressBarRef={addressBarRef}
        resolvedAgent={resolvedAgent}
        agentDisplayName={agentDisplayName}
        visualState={visualState}
        statusState={statusState}
        watchOnly={watchOnly === true}
        permissionPending={watchOnly === null}
        canAnnotate={canAnnotate}
        onToggleAnnotate={handleToggleAnnotate}
        showMute={attached}
        videoMuted={videoMuted}
        onToggleMute={toggleSound}
      />


      {/* Body */}
      <div className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden bg-[var(--color-primary)] p-[var(--space-2)]">
        {/* State overlay — kept for the data-visual-state attribute (tests +
            future use) but the visible border/frame is REMOVED per operator
            direction. The header chip is the sole state signal now. */}
        <div
          aria-hidden="true"
          data-testid="browser-live-glow"
          data-visual-state={visualState}
          className="pointer-events-none absolute inset-0 z-30"
        />
        {!attached && (
          // role="status" — the empty-state body is the element carrying this
          // panel's pre-attach message (idle text, and since #1302 the
          // browser-off sentence, which must be ANNOUNCED, not just painted):
          // the region exists from mount with the connecting spinner, so the
          // content swap to the sentence is announced politely (#1302 F5,
          // same explicit-role convention as the panel's attached error
          // strip's role="alert" below).
          <div role="status" className="flex min-w-0 max-w-full flex-col items-center gap-[var(--space-2)] p-[var(--space-4)] text-center text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
            <BrowserLiveRetryStatus
              displayError={blockingMessage}
              idleMessage={liveNoticeText ?? BROWSER_LIVE_NOTICE_TEXT.opening}
              onRetry={liveNotice === 'reload' ? undefined : retryLive}
              retryTestId="browser-live-retry"
            />
          </div>
        )}

        {attached && (
          <div
            ref={containerRef}
            tabIndex={overlayRetryVisible ? -1 : 0}
            role="application"
            aria-label="Live browser view"
            aria-keyshortcuts="F6"
            aria-describedby={leaveHintId}
            data-testid="browser-live-frame"
            // BUG 1 fix: `fillContainer` (pop-out route) fills the available
            // body space instead of shrink-wrapping the media's intrinsic
            // size — see the prop's own doc comment on why the two layouts
            // must differ and why that's safe for coordinate mapping
            // (computeObjectContainRect in mapPointerToDeviceCoords).
            className={cn(
              'relative select-none outline-none',
              fillContainer ? 'h-full w-full' : 'inline-block max-h-full max-w-full',
            )}
            style={{ cursor: cursorStyle }}
            onPointerMove={handlePointerMove}
            onPointerDown={handlePointerDown}
            onPointerUp={handlePointerUp}
            onKeyDownCapture={(e) => { if (e.key === 'F6') setInputLoss(null) }}
            onKeyDown={handleKeyDown}
            onKeyUp={handleKeyUp}
            onFocus={(event) => { if (event.target === event.currentTarget) textInputRef.current?.focus({ preventScroll: true }) }}
            onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) releasePressedInputs() }}
            onPointerCancel={() => releasePressedInputs()}
            onLostPointerCapture={() => {
              if (keptInputRef.current?.pointerHeld) clearKeptInput()
              releasePhysicalInputs()
            }}
            onDragStart={(e) => e.preventDefault()}
          >
            <span id={leaveHintId} className="sr-only">Press F6 to leave the browser picture</span>
            <textarea
              ref={textInputRef}
              aria-label="Remote browser text input"
              aria-keyshortcuts="F6"
              aria-describedby={leaveHintId}
              tabIndex={-1}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              className="absolute left-0 top-0 h-px w-px resize-none border-0 p-0 opacity-0"
              style={{ pointerEvents: 'none' }}
              onFocus={textComposition.onFocus}
              onCompositionStart={textComposition.onCompositionStart}
              onCompositionEnd={(event) => { textComposition.onCompositionEnd(event); queueMicrotask(() => resumeViewportRef.current()) }}
              onInput={(event) => { textComposition.onInput(event); queueMicrotask(() => resumeViewportRef.current()) }}
              onPaste={textComposition.onPaste}
            />
            {/* The ONLY video sink — mounted the instant a WebRTC stream is
                attached (`attached`), independently of whether it has
                presented a real frame yet (`videoReady`, tracked by the
                frame callback) — the element has to exist and be
                bound before it can ever report a frame. The "waiting for
                first frame" overlay just below covers the gap honestly
                instead of showing a silent black box. Starts muted
                (autoplay-safe) — see the mute toggle button in the header
                above and the srcObject-binding effect earlier in this
                component. No <track> captions: this is a live remote-control
                surface (mirrors the agent's own screen), not authored video
                content. */}
            <video
              ref={videoRef}
              autoPlay
              playsInline
              muted={videoMuted}
              onLoadedData={(event) => {
                if (typeof event.currentTarget.requestVideoFrameCallback !== 'function') setVideoReady(true)
              }}
              aria-label="Live browser session"
              data-testid="browser-live-video"
              data-dimmed={pictureShown && pictureDimmed ? 'true' : undefined}
              // BUG 1 fix: fillContainer stretches to 100% of the
              // (now-container-sized) box and lets object-contain do the
              // aspect-preserving fit — the OLD `h-auto w-auto max-h-full
              // max-w-full` combination can shrink but never grow past
              // intrinsic size, which is exactly what left the pop-out's
              // video tiny and letterboxed inside a much larger window.
              className={cn(
                // #2334: while reconnecting the last picture stays, dimmed (data-dimmed above); clicks still go through.
                'block select-none object-contain transition-opacity duration-[var(--motion-duration-slow)] data-[dimmed=true]:opacity-50',
                fillContainer ? 'h-full w-full' : 'h-auto max-h-full w-auto max-w-full',
              )}
            />
            {clickRings.map((ring) => <ClickRing key={ring.id} x={ring.x} y={ring.y} className="z-20" />)}
            {/* "Waiting for first frame" honesty gate (2026-08-03 UAT fix) —
                the stream can be attached (ICE connected, track live) while
                no real pixels ever decode, because the capture is bound to a
                tab that is no longer the one being shown. Overlays the still
                (black) video rather than un-mounting it, so frame callbacks
                remain reachable and a late recovery clears this without a
                remount. `firstFrameTimedOut` promotes the spinner to the
                same honest, actionable error + Retry the top-level empty
                state uses once FIRST_FRAME_TIMEOUT_MS elapses with nothing
                decoded. */}
            {showWaitingOverlay && (
              <BrowserLiveWaitingOverlay message={blockingMessage} onRetry={overlayRetryVisible ? retryLive : undefined} />
            )}
            {/* Synthetic cursor removed — the native cursor is used directly
                (more accurate, no double-cursor). The agent's
                pointer is visible in the live video itself. */}
            {/* Selection-box overlay (ADR-039 D-B1/B2) — container-relative CSS
                coords, drawn live while dragging and frozen once the
                selection finalizes into pendingAnnotation (comment popover
                below stays anchored to it). */}
            {annotateMode && selectionStart && selectionCurrent && (
              <div
                data-testid="annotate-selection-box"
                className="pointer-events-none absolute z-10 border-2 border-[var(--color-accent)] bg-[var(--color-accent)]/15"
                style={{
                  left: Math.min(selectionStart.x, selectionCurrent.x),
                  top: Math.min(selectionStart.y, selectionCurrent.y),
                  width: Math.abs(selectionCurrent.x - selectionStart.x),
                  height: Math.abs(selectionCurrent.y - selectionStart.y),
                }}
              />
            )}
          </div>
        )}

        {/* Annotate comment popover (ADR-039 D-B1/B2) — appears once a
            drag/click selection finalizes into a cropped pendingAnnotation.
            Bottom-anchored (rather than positioned relative to the possibly
            edge-of-frame selection box) to sidestep viewport-clamping math;
            the frozen selection-box overlay above stays visible so the
            connection to what's being discussed is still clear. */}
        {annotateMode && pendingAnnotation && (
          <BrowserLiveAnnotatePopover
            previewUrl={pendingAnnotation.previewUrl}
            comment={annotateComment}
            onCommentChange={setAnnotateComment}
            submitting={annotateSubmitting}
            error={annotateError}
            onCancel={handleCancelAnnotation}
            onSend={handleSendAnnotation}
          />
        )}
      </div>

      {/* Notices overlay the picture so their appearance cannot resize the
          measured viewport and trigger another capture transition.
          #2334: the drop message (P2) sits at the bottom; the kept error
          strip covers a terminal browser_status{state:'error'} or the
          browser-off notice arriving after a picture was shown. Before the
          first picture, the empty state and the opening overlay above show
          them, with Retry. Picture and input recovery have no strip: the
          picture dims, and "not connected" shows in the overlay. The control
          refusal keeps its own strip whenever the connection notice takes its place. */}
      {attached && liveNotice === 'inputs-dropped' && <BrowserLiveInputsDroppedNotice message={inputLoss?.newTab ? NEW_TAB_INPUT_DROPPED_TEXT : undefined} />}
      {(showConnectionFirst || (attached && pictureShown)) && displayError && (
        <div role="alert" className="pointer-events-none absolute inset-x-0 bottom-0 z-40 min-w-0 [overflow-wrap:anywhere] bg-[color-mix(in_srgb,var(--color-primary)_80%,transparent)] px-[var(--space-3)] py-[var(--space-2)] text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
          {displayError}
        </div>
      )}
    </div>
  )
}
