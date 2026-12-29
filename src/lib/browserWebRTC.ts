import { startBrowserVideoDiagnostics } from './browserVideoDiagnostics'
// browserWebRTC — the viewer-side WebRTC peer-connection state machine for the
// live browser panel (ADR-047 "live-browser WebRTC", wave-plan.md W2-B).
//
// Owns exactly ONE `RTCPeerConnection` (the "egress"/viewer leg of the
// gateway's Pion SFU relay — ADR-047 D1) across its lifecycle: idle →
// offering → connected → fallback. Deliberately knows NOTHING about the
// signaling transport (no WebSocket import here) — the caller supplies a
// `sendOffer(offer)` callback to `start()` and feeds inbound
// `browser_webrtc_answer`/`browser_webrtc_state` frames in via
// `applyAnswer`/`applyState`. This keeps the class unit-testable with an
// injected fake RTCPeerConnection factory (jsdom has no real WebRTC
// implementation — see BrowserLiveView.webrtcSink.test.tsx's own note on
// this) and keeps `browserLiveWs.ts` free of any PC/ICE concerns.
//
// One complete offer, one answer (ADR-047 D4 — spike-proven simplest):
// addresses are never sent separately, so the offer waits until it holds a
// usable one — see `waitForIceGatheringComplete` for exactly how long.
//
// Fallback contract (operator directive — JPEG-fallback removal): there is
// NO second sink to drop back to any more. This class's only job on
// fallback is to clean up its own PC/data-channel state and tell the caller
// via `onConnectionEvent` (and, until the panel has moved over, via
// `onFallback(reason)`); BrowserLiveView.tsx (the sole caller) turns that
// into a persistent, honest, user-visible failure state — never a silent
// degrade — since a fallback here now means live video simply stopped
// working, full stop. (What the backend capture pipeline does independently
// of this — pause, stop, keep running — is out of this class's and this
// file's scope; it observes only the WebRTC signaling surface.) Triggers:
//   - a `browser_webrtc_state{available:false}` frame while offering/connected
//   - no answer within the current answer timeout of sending the offer (see
//     `hasConnectedOnce`/`firstAnswerTimeoutMs` below — it is NOT always
//     `answerTimeoutMs`)
//   - the server closing the "input" data channel of a connected peer
//   - no connection within `disconnectedGraceMs` of an accepted answer
//   - ICE connection state 'failed'
//   - ICE connection state 'disconnected' for longer than `disconnectedGraceMs`
//     (default 15s) without recovering to 'connected'/'completed'
// Retry (see DEFAULT_MAX_RETRIES): up to `maxRetries` (default 9)
// CONSECUTIVE automatic re-offers, with exponential backoff starting at
// `retryDelayMs` (default 1s) and doubling each attempt. The counter RESETS
// on every successful connect, so only a sustained inability to connect
// exhausts it; once exhausted the caller must call `start()` again (a fresh
// re-attach) to re-arm. `start()` always resets the budget. An automatic
// re-offer names no capture: the one from `start()` may be gone by then, and
// the server refuses an outdated one. It names the current one in its answer.
// A retry that comes due in a hidden tab waits until the tab is visible.
//
// Answer-timeout duration (fix-wave, MED — reviewer finding 4): the gateway's
// legitimate COLD START (capture start ~20s + bringToFront ~5s + tracks wait)
// can run past 25s worst case, well past the regular `answerTimeoutMs`
// (default 5s) — a plain 5s timeout on a cold start is a FALSE fallback that
// then connects fine on its own retry, needlessly surfacing the panel's
// error state and a spurious warning. `hasConnectedOnce` (a public,
// read-only, lifetime flag — never reset once true, not per-attempt) is what
// decides which timeout governs any given negotiation: false (this instance
// has never once reached 'connected') uses the generous `firstAnswerTimeoutMs`
// (default 30s); true (it connected before, so THIS failure is a genuine
// degradation of a previously-working stream, not a slow cold start) uses the
// regular short `answerTimeoutMs`. This applies to every attempt made while
// still cold — including the one automatic retry above, if that retry also
// starts from `hasConnectedOnce === false`.

import type { BrowserWebRTCAnswerFrame, BrowserWebRTCOfferFrame } from '@/lib/api/generated/asyncapi-types'

export type BrowserViewerOffer = Pick<BrowserWebRTCOfferFrame, 'sdp' | 'offer_id' | 'capture_id' | 'capture_generation'>

/** Local identity of a server capture; never serialized directly. */
export interface BrowserCaptureIdentity { // not-wire-format: local camelCase capture expectation; outgoing offers separately map into the generated wire type
  captureId: string
  generation: number
}
export interface BrowserPeerIdentity extends BrowserCaptureIdentity { // not-wire-format: local peer callback identity retained with its media stream; never serialized as a payload
  offerId: number
}

/** The four states this machine is ever in. 'failed' is folded into
 * 'fallback' as a *reason string* passed to `onFallback` rather than a
 * separate public state — from the caller's point of view "ICE failed" and
 * "gateway reported unavailable" both mean exactly one thing: stop trying to
 * render WebRTC video and tell the caller why (there is no second sink to
 * carry on with any more — see `onFallback`'s doc comment above). */
export type BrowserWebRTCState = 'idle' | 'offering' | 'connected' | 'fallback'

/** What happened to the connection. `cause` groups the reasons for the log;
 * `reason` is the exact one and `detail` the server's own sentence, if any. */
export type BrowserConnectionEvent = // not-wire-format: local callback between two files of the web app
  /** A standing connection is interrupted; it may still heal by itself. */
  | { kind: 'unsteady' }
  | {
      kind: 'dropped'
      cause: 'server_closed' | 'no_answer' | 'network_lost' | 'other'
      reason: string
      detail?: string
      /** false = it has given up; only `start()` helps now. */
      retrying: boolean
    }
  /** `inMs` above 0: the try is planned. 0: it starts now. */
  | { kind: 'trying-again'; attempt: number; maxAttempts: number; inMs: number }
  /** Connected again, by a retry or because the same connection healed
   * (`attempts: 0`). The first new picture comes a little later. `downMs`
   * counts from the first `unsteady` or `dropped`. */
  | { kind: 'back'; attempts: number; downMs: number }

type DropCause = Extract<BrowserConnectionEvent, { kind: 'dropped' }>['cause']

/** Reasons not listed here, also ones we do not know yet, are 'other'. */
const DROP_CAUSES = new Map<string, DropCause>([
  ['closed-by-server', 'server_closed'],
  ['stream-stopped', 'server_closed'],
  ['offer_superseded', 'server_closed'],
  ['answer-timeout', 'no_answer'],
  ['answered-not-connected', 'network_lost'],
  ['ice-failed', 'network_lost'],
  ['ice-disconnected-timeout', 'network_lost'],
  ['connection-failed', 'network_lost'],
  ['ice-gathering-empty', 'network_lost'],
  ['offer-send-failed', 'network_lost'],
])

export interface BrowserWebRTCSessionOptions { // not-wire-format: local constructor options for the client-side PC state machine (timer durations + injected RTCPeerConnection factory for tests); never serialized, never crosses the gateway/SPA boundary
  /**
   * Factory for the underlying `RTCPeerConnection` — injected so tests can
   * supply a fake without a real WebRTC implementation. Defaults to a real
   * `RTCPeerConnection` configured with a hardcoded public STUN server
   * (wave-plan W2-B: "hardcode the Google STUN default; the gateway relay
   * uses its own [config]" — this is the VIEWER leg only).
   */
  pcFactory?: () => RTCPeerConnection
  /** ms to wait for `applyAnswer` after the offer is actually sent (i.e.
   * after ICE gathering completes) before falling back. Default 5000. Only
   * governs a negotiation attempt made AFTER this session has connected at
   * least once (`hasConnectedOnce === true`) — see `firstAnswerTimeoutMs`
   * for the cold-start case, and the class-level doc comment above for why
   * the split exists. */
  answerTimeoutMs?: number
  /** ms to wait for `applyAnswer` on a negotiation attempt made BEFORE this
   * session has ever reached 'connected' (`hasConnectedOnce === false`) —
   * i.e. the cold-start case. Default 30000 (fix-wave, MED: the gateway's
   * legitimate cold start can take 25s+, well past the regular
   * `answerTimeoutMs` default of 5s). */
  firstAnswerTimeoutMs?: number
  /** ms an ICE `disconnected` state is tolerated before falling back, and
   * ms an accepted answer may take to become a connection. Default 15000. */
  disconnectedGraceMs?: number
  /** ms before the FIRST automatic re-offer after a fallback; each further
   * consecutive retry doubles it. Default 1000. */
  retryDelayMs?: number
  /** Max CONSECUTIVE failed re-offers before giving up until the next
   * `start()`. Reset by a successful connect. Default 9. */
  maxRetries?: number
  /** Outer limit in ms for the address search. The offer then goes out with
   * the addresses found so far, or not at all if none can be used — see
   * `waitForIceGatheringComplete`. Default 12000. */
  iceGatheringTimeoutMs?: number
}

/**
 * The subset of `BrowserWebRTCStateFrame` `applyState` reacts to. `reason` is
 * deliberately widened from the frame's generated (currently 4-value) enum
 * to a plain `string` — fix-wave C: this class only ever checks *truthiness*
 * of `reason` and forwards it verbatim to `onFallback`, it never pattern-
 * matches against the enum's specific literal members, so it must not
 * require the wire enum to already enumerate a value (e.g. a prospective
 * "ingest_timeout") before this class can react to it correctly. Not itself
 * a wire type — never constructed from raw JSON; the one real call site
 * (BrowserLiveView.tsx) always narrows an already-Zod-validated
 * `BrowserWebRTCStateFrame`, which satisfies this structurally (its `reason`
 * union is a subtype of `string`).
 */
interface BrowserWebRTCStateSignal { // not-wire-format: locally widened view of BrowserWebRTCStateFrame (reason enum -> string) so applyState reacts correctly to a reason value the generated wire enum doesn't list yet; never constructed from raw JSON itself
  available: boolean
  reason?: string
  /** Free-text cause from the gateway (UAT case 16). Forwarded verbatim to
   * `onFallback` alongside `reason` and never interpreted here — the enum
   * classifies, this explains. */
  reason_detail?: string
  active?: boolean
  /** The offer this frame is about, if the gateway names one. */
  offer_id?: number
}

export const DEFAULT_STUN_SERVER = 'stun:stun.l.google.com:19302'
const DEFAULT_ANSWER_TIMEOUT_MS = 5000
// Exported (external review F6, 2026-08-13): BrowserLiveView.tsx's own
// FIRST_FRAME_TIMEOUT_MS — how long it waits for a decoded VIDEO FRAME,
// which can only happen AFTER this session's own cold-start answer round
// trip completes — used to be a hardcoded 15_000, independent of this
// constant (30_000) and silently drifted shorter than it. A healthy cold
// start showed a false "No video received" error and then connected seconds
// later anyway. Exporting this is what lets the two stay derived from one
// source instead of drifting apart again.
export const DEFAULT_FIRST_ANSWER_TIMEOUT_MS = 30000
// DEFAULT_DISCONNECTED_GRACE_MS (2026-07-30 UAT, Batam→Fly over VPN on iPad
// Safari): was 5000. A 5s grace is far too tight for a high-latency mobile /
// VPN path, where ICE 'disconnected' is a routine, self-recovering blip. The
// live evidence: every viewer connection died 2-22s after connecting, the
// client closed the PeerConnection itself (the gateway logged the SCTP
// "User Initiated Abort: Close called" from OUR side), and the panel dropped
// to the JPEG sink. 15s also sits comfortably under the relay's own
// disconnect eviction (pkg/tools/browser/webrtc/viewer.go's
// disconnectGracePeriod, raised to 30s in the same fix) so the server no
// longer evicts a viewer the client is still trying to recover — before,
// the client (5s) and server (10s) both gave up, in that order, on a link
// that would have come back.
const DEFAULT_DISCONNECTED_GRACE_MS = 15000
const DEFAULT_RETRY_DELAY_MS = 1000
// DEFAULT_MAX_RETRIES (same UAT): the retry budget used to be a single
// one-shot boolean (`retriedOnce`) — after ONE failed re-offer the panel was
// stranded in picture mode for the rest of the session with no way back
// except a full re-attach. On a flaky mobile link that is precisely the
// wrong policy: the transport recovers, but nothing ever tries again. The
// budget is now a counter with exponential backoff, and it RESETS on every
// successful connection, so only a sustained inability to connect
// (9 consecutive failures, 1s/2s/4s … 256s apart) gives up for good.
const DEFAULT_MAX_RETRIES = 9
// 3000 was a hair-trigger that macOS loses. Measured on darwin 2026-08-12 in a
// real browser on this machine: gathering completes at ~3224ms and yields
// exactly ONE candidate, an mDNS `<uuid>.local` host candidate. Chrome
// registers that name with the system mDNS responder before it will emit the
// candidate, and on macOS that registration is what costs the ~3s.
//
// Losing this race is not a degraded connection, it is a guaranteed dead one:
// signaling here is NON-TRICKLE, so candidates that arrive after the offer is
// sent are never delivered at all. The old value shipped an offer with ZERO
// candidates, Pion had nothing to pair against, and ICE failed 30s later with
// no indication why. Every live-browser session on macOS hit this.
export const DEFAULT_ICE_GATHERING_TIMEOUT_MS = 12000
// The search for ALL addresses can take far longer than the first usable one
// (measured on macOS: first address after about 0.5s, search still running
// after 40s). This short wait lets a STUN address join the offer.
const FIRST_ADDRESS_WAIT_MS = 500

function defaultPcFactory(): RTCPeerConnection {
  return new RTCPeerConnection({ iceServers: [{ urls: DEFAULT_STUN_SERVER }] })
}

/** What the local description offers the server so far. */
interface LocalAddresses { // not-wire-format: local result of reading candidate lines; never serialized
  /** An address good enough to send the offer for. */
  usable: boolean
  /** Any address worth offering once the search is over: also link-local and
   * TCP-active ones, which rarely help but may be all there is. */
  any: boolean
  relay: boolean
  /** For the log: address lines seen, and how many were loopback or unspecified. */
  lines: number
  unusable: number
}

/**
 * The part of the offer whose addresses the server uses. All media share one
 * connection, and the server takes its addresses only from the section named
 * first in the BUNDLE group, or from the first section without a group. The
 * browser gathers for each section separately, so an address elsewhere does
 * not help.
 */
function addressSection(sdp: string): string {
  const sections = sdp.split(/^(?=m=)/m).filter((part) => part.startsWith('m='))
  if (sections.length === 0) return sdp
  const mid = /^a=group:BUNDLE (\S+)/m.exec(sdp)?.[1]
  if (mid === undefined) return sections[0]
  return sections.find((section) => section.split(/\r?\n/).includes(`a=mid:${mid}`)) ?? ''
}

function readLocalAddresses(pc: RTCPeerConnection): LocalAddresses {
  const found: LocalAddresses = { usable: false, any: false, relay: false, lines: 0, unusable: 0 }
  for (const line of addressSection(pc.localDescription?.sdp ?? '').split('\n')) {
    // a=candidate:<foundation> <component> <transport> <priority> <address> <port> typ <type> …
    const fields = line.trim().toLowerCase().split(/\s+/)
    if (!fields[0].startsWith('a=candidate:')) continue
    found.lines++
    if (fields.length < 8 || fields[6] !== 'typ') continue
    const address = fields[4]
    // Loopback and unspecified addresses mean nothing to another machine.
    if (/^127\./.test(address) || ['0.0.0.0', '::', '::1'].includes(address)) {
      found.unusable++
      continue
    }
    found.any = true
    const linkLocal = /^169\.254\./.test(address) || /^fe[89ab][0-9a-f]:/.test(address)
    // The server never dials a TCP-active address; the browser can still dial out.
    const tcpActive = fields[2] === 'tcp' && fields[fields.indexOf('tcptype') + 1] === 'active'
    if (!linkLocal && !tcpActive) found.usable = true
    if (fields[7] === 'relay') found.relay = true
  }
  return found
}

function hasRelayServer(pc: RTCPeerConnection): boolean {
  return (pc.getConfiguration().iceServers ?? []).some((server) =>
    [server.urls].flat().some((url) => /^turns?:/i.test(url)))
}

/** The wait before an offer goes out, shared by the media
 * (`BrowserWebRTCSession`) and dedicated-input (`BrowserInputWebRTCSession`)
 * paths. */
export interface BoundedIceGathering { // not-wire-format: local return shape of a client-side timer/listener helper; never serialized
  /** Resolves when the offer may be sent, or on `cancel()`. Rejects when the
   * search ended, or `timeoutMs` elapsed, without one address worth
   * offering: such an offer could never connect. */
  promise: Promise<void>
  /** Resolves `promise` immediately and tears down the timers/listeners.
   * Idempotent. The caller MUST invoke this on teardown (peer
   * closed/superseded) so a bound timer/listener never outlives its
   * RTCPeerConnection or fires into a torn-down instance's state. */
  cancel: () => void
}

/**
 * Waits until the local description is worth sending. The first of these ends
 * the wait:
 *   - the search for addresses is over;
 *   - a usable address is there and FIRST_ADDRESS_WAIT_MS have passed since
 *     the first one. If the server sent a relay, a relay address must be there
 *     too: behind a strict firewall nothing else works;
 *   - `timeoutMs` have passed.
 * `waitForAll` switches the second rule off. Addresses found later never
 * reach the server, so a caller whose previous attempt was answered but never
 * connected uses it to offer everything the browser can find.
 */
export function waitForIceGatheringComplete(
  pc: RTCPeerConnection,
  timeoutMs: number,
  { waitForAll = false }: { waitForAll?: boolean } = {},
): BoundedIceGathering {
  let cancel: () => void = () => {}
  const promise = new Promise<void>((resolve, reject) => {
    let firstAddressTimer: ReturnType<typeof setTimeout> | null = null
    let firstAddressWaitOver = false
    const tearDown = () => {
      clearTimeout(limitTimer)
      if (firstAddressTimer !== null) clearTimeout(firstAddressTimer)
      pc.onicegatheringstatechange = null
      pc.onicecandidate = null
    }
    const searchOver = () => {
      tearDown()
      const found = readLocalAddresses(pc)
      if (found.any) resolve()
      else reject(new Error(`no usable network address: ${found.lines} found, ${found.unusable} of them loopback or unspecified`))
    }
    const check = () => {
      if (pc.iceGatheringState === 'complete') {
        searchOver()
        return
      }
      if (waitForAll) return
      const found = readLocalAddresses(pc)
      if (!found.usable) return
      if (firstAddressTimer === null) {
        firstAddressTimer = setTimeout(() => {
          firstAddressWaitOver = true
          check()
        }, FIRST_ADDRESS_WAIT_MS)
      } else if (firstAddressWaitOver && (found.relay || !hasRelayServer(pc))) {
        tearDown()
        resolve()
      }
    }
    const limitTimer = setTimeout(searchOver, timeoutMs)
    cancel = () => {
      tearDown()
      resolve()
    }
    // The browser adds an address to the local description before this event.
    pc.onicecandidate = check
    pc.onicegatheringstatechange = check
    check()
  })
  return { promise, cancel: () => cancel() }
}

/**
 * ICE servers the GATEWAY told us to use (ADR-062 tier 3), taken from
 * `browser_webrtc_state.ice_servers`.
 *
 * Why this exists: a hard-coded public STUN server can only ever help a client
 * that is able to hole-punch. The client this tier is for cannot — a VPN
 * system extension eats Chrome's ICE traffic, or the firewall permits only
 * established outbound connections — and for them the only thing that works is
 * a relay the gateway itself runs. The gateway mints short-lived credentials
 * per viewer and sends them with the "you may offer" frame.
 *
 * STUN is kept alongside: the relay is a fallback, not a replacement, and ICE
 * will still prefer a direct path whenever one exists.
 */
export interface BrowserICEServer { // not-wire-format: local view of the generated BrowserWebRTCStateFrame.ice_servers entry, never constructed from raw JSON here
  urls: string[]
  username?: string
  credential?: string
}

export function iceServersWithDefaults(servers: readonly RTCIceServer[]): RTCIceServer[] {
  return [
    { urls: DEFAULT_STUN_SERVER },
    ...servers
      .filter((server) => server.urls.length > 0)
      .map((server) => ({ ...server })),
  ]
}

export function pcFactoryWithICEServers(servers: readonly BrowserICEServer[]): () => RTCPeerConnection {
  return () => new RTCPeerConnection({ iceServers: iceServersWithDefaults(servers) })
}

/**
 * Operator directive (JPEG-fallback removal) — turns a raw `onFallback`
 * reason string into the honest, actionable message BrowserLiveView.tsx
 * shows as the panel's PRIMARY content once WebRTC fails, not a toast:
 * WebRTC is the only live-video path left, so every one of these reasons —
 * including the three "capability gate" reasons that used to be swallowed
 * silently because the JPEG sink kept working underneath — now means the
 * user is looking at a broken panel and deserves to know why.
 *
 * Grouped by what the user can actually do about it:
 *   - `disabled`/`not_capable`/`lite_build`: this install/build genuinely
 *     doesn't offer live video here — retrying changes nothing; the copy
 *     says so plainly rather than inviting a doomed retry.
 *   - everything else (ice-failed, ice-disconnected-timeout, answer-timeout,
 *     offer-send-failed, set-remote-description-failed, pc-create-failed,
 *     offer-setup-failed, no-local-description, stream-stopped, `error`, the
 *     `unavailable` default, or any future reason string not in this list
 *     yet): a genuine connection/negotiation failure that a fresh attempt
 *     can plausibly recover from — the caller's Retry button is meaningful.
 *
 * Deliberately a plain switch over known strings with a generic fallback
 * (not an exhaustive union) — `reason` is intentionally widened to `string`
 * (see `BrowserWebRTCStateSignal`'s own doc comment) so a future gateway
 * build can introduce a new wire reason without this function needing to
 * enumerate it first; the fallback branch keeps the raw reason visible
 * (never swallows it) so a support engineer can still search logs/console
 * for the exact string even when the copy above it is generic.
 */
export function translateWebRTCFallbackReason(reason: string, detail?: string): string {
  return appendWebRTCReasonDetail(webrtcFallbackHeadline(reason), detail)
}

/**
 * UAT case 16. The gateway's `reason` is a CLOSED enum and four of its six
 * values cover wildly different causes, so the copy above can only ever be a
 * category, not an explanation. `reason_detail` is the gateway's own
 * sentence for THIS failure — "capture session: create encoder target:
 * browser: timed out after 20s waiting for the browser to attach the tab
 * (target may be unresponsive)" — already whitespace-collapsed,
 * credential-redacted and length-bounded server-side.
 *
 * It is appended VERBATIM rather than pattern-matched into friendlier prose,
 * deliberately: the whole failure this fixes was a layer deciding on the
 * operator's behalf which words they were allowed to see. A cause we do not
 * recognise is exactly the case where the raw text matters most.
 *
 * The category sentence stays FIRST so the reader gets the plain-language
 * "what happened, can I retry" before the machine detail, and every branch
 * above keeps its Retry guidance intact.
 */
function appendWebRTCReasonDetail(headline: string, detail?: string): string {
  const trimmed = detail?.trim()
  if (!trimmed) return headline
  return `${headline} Reported cause: ${trimmed}`
}

function webrtcFallbackHeadline(reason: string): string {
  switch (reason) {
    case 'disabled':
      return 'Live video is turned off for this installation. Ask your operator to enable it in Settings.'
    case 'not_capable':
      // Squad K (founder ruling 2026-09-19, contract — installer route only):
      // the previous copy said "isn't supported on this server", which read
      // like a platform limitation and hid the fact that the gateway is
      // running the headless-shell build (or no managed chrome at all) when
      // the WebRTC tabCapture-required full build is what the installer was
      // asked to fetch. The honest copy names both the symptom and the
      // concrete next step (run the installer, or pin tools.browser.exec_path
      // to a local full Chrome binary). `reason_detail` from the gateway
      // appends the exact server-side cause verbatim when present.
      return 'Live video is not available because the managed Chrome build cannot capture the browser tab. Run the gateway installer to download a full Chrome build, or set tools.browser.exec_path to a local full Chrome binary. See gateway logs for the exact cause.'
    case 'lite_build':
      return "Live video isn't available in this lite build."
    case 'error':
      return 'The live browser reported an error starting video. Retry, or reload the page if it keeps failing.'
    case 'multi_agent_capture_denied':
      return 'Live video is already in use by another agent. Close that live view first, then retry.'
    case 'ingest_timeout':
      // The gateway classified this one specifically (ErrNoIngestVideoTrack):
      // the capture pipeline produced no video track within its wait window.
      // Distinct from a generic 'error' because the cause is upstream of ICE
      // — the encoder page never delivered frames — so retrying the viewer
      // connection is usually futile while restarting capture is not.
      return "The browser's video capture didn't start in time — no frames reached the server. Retry, or restart the live view if it keeps failing."
    default:
      return `Live video connection failed (${reason}). Retry, or reload the page if it keeps failing.`
  }
}

export class BrowserWebRTCSession {
  private pcFactory: () => RTCPeerConnection
  /** True when the caller injected a factory (tests). Gateway-supplied ICE
   * servers must never clobber it, or every fake PC becomes a real one. */
  private readonly pcFactoryInjected: boolean
  private readonly answerTimeoutMs: number
  private readonly firstAnswerTimeoutMs: number
  private readonly disconnectedGraceMs: number
  private readonly retryDelayMs: number
  private readonly maxRetries: number
  private readonly iceGatheringTimeoutMs: number
  /** Lifetime flag (never reset once true) — has this session's PC EVER
   * reached ICE 'connected'/'completed', across every attempt this instance
   * has ever made? Backs both the answer-timeout duration choice
   * (`_startAnswerTimeout`) and the public `hasConnectedOnce` getter, which
   * BrowserLiveView.tsx reads to decide whether an 'answer-timeout' fallback
   * is a cold-start false positive (never connected — stay quiet) or a
   * genuine degradation of a previously-working stream (connected before —
   * warn the user). */
  private _hasConnectedOnce = false

  private pc: RTCPeerConnection | null = null
  private inputChannel: RTCDataChannel | null = null
  private remoteStream: MediaStream | null = null
  /** An explicit `false` return means the caller's transport failed to
   * actually send the offer (e.g. a closed WebSocket mid-ICE-gathering) —
   * see `_beginOffer`, which triggers an immediate 'offer-send-failed'
   * fallback on `false` rather than waiting out the full answer timeout. A
   * `void`/`undefined` return (a caller that doesn't report send success) is
   * treated as "no signal, assume it went out" for backward compatibility —
   * only a literal `false` is a failure signal. */
  private sendOfferFn: ((offer: BrowserViewerOffer) => boolean | void) | null = null
  private offerId = 0
  private expectedCapture: BrowserCaptureIdentity | undefined
  private peerIdentity: BrowserPeerIdentity | null = null
  private answerPending = false

  private _state: BrowserWebRTCState = 'idle'
  private stopped = true
  /** Consecutive failed re-offer attempts. Reset to 0 by `start()` and by
   * every successful transition to 'connected' — see DEFAULT_MAX_RETRIES. */
  private retryCount = 0
  /** Changes with every `start()` and `stop()`, so code that has just called
   * out to the owner can tell whether it still speaks for the current run. */
  private run = 0
  /** When the current outage began (first `unsteady` or `dropped`); null
   * while there is none to report. */
  private downSince: number | null = null

  /** Limits the current attempt: first until the answer, then until it
   * connects (`_startConnectTimeout`). */
  private answerTimeoutTimer: ReturnType<typeof setTimeout> | null = null
  private disconnectedTimer: ReturnType<typeof setTimeout> | null = null
  /** Cancels the planned retry, whether it waits for its timer or for the tab
   * to become visible. Null when none is planned. */
  private cancelRetry: (() => void) | null = null
  private cancelIceGathering: (() => void) | null = null
  /** Set when an attempt was answered but never connected: the address the
   * server needed may have come after the offer. Cleared by a connection and
   * by `start()`. */
  private waitForAllAddresses = false
  private receiverHealthTimer: ReturnType<typeof setInterval> | null = null
  private videoTrack: MediaStreamTrack | null = null
  private stopDiagnostics: (() => void) | null = null

  private streamCb: ((stream: MediaStream, identity: BrowserPeerIdentity) => void) | null = null
  private inputOpenCb: (() => void) | null = null
  private inputCloseCb: (() => void) | null = null
  private fallbackCb: ((reason: string, detail?: string) => void) | null = null
  private connectionEventCb: ((event: BrowserConnectionEvent) => void) | null = null

  constructor(options: BrowserWebRTCSessionOptions = {}) {
    this.pcFactory = options.pcFactory ?? defaultPcFactory
    this.pcFactoryInjected = options.pcFactory !== undefined
    this.answerTimeoutMs = options.answerTimeoutMs ?? DEFAULT_ANSWER_TIMEOUT_MS
    this.firstAnswerTimeoutMs = options.firstAnswerTimeoutMs ?? DEFAULT_FIRST_ANSWER_TIMEOUT_MS
    this.disconnectedGraceMs = options.disconnectedGraceMs ?? DEFAULT_DISCONNECTED_GRACE_MS
    this.retryDelayMs = options.retryDelayMs ?? DEFAULT_RETRY_DELAY_MS
    this.maxRetries = options.maxRetries ?? DEFAULT_MAX_RETRIES
    this.iceGatheringTimeoutMs = options.iceGatheringTimeoutMs ?? DEFAULT_ICE_GATHERING_TIMEOUT_MS
  }

  /**
   * Adopt the ICE servers the gateway minted for this viewer (ADR-062 tier 3).
   * Takes effect on the NEXT offer, which is exactly when it is needed: the
   * servers arrive on the same `browser_webrtc_state` frame that tells the
   * caller it may offer at all.
   *
   * A test-injected factory always wins — otherwise a gateway frame would
   * replace a fake PeerConnection with a real one mid-test.
   */
  setICEServers(servers: readonly BrowserICEServer[]): void {
    if (this.pcFactoryInjected) return
    this.pcFactory = servers.length > 0 ? pcFactoryWithICEServers(servers) : defaultPcFactory
  }

  get state(): BrowserWebRTCState {
    return this._state
  }

  /** True once this session's PC has EVER reached ICE 'connected'/'completed'
   * — a lifetime flag, never reset by a later fallback/retry. See the
   * class-level doc comment's "Answer-timeout duration" section for why this
   * exists: BrowserLiveView.tsx reads it to distinguish a cold-start false
   * positive from a genuine stream degradation on an 'answer-timeout'
   * fallback. */
  /** Consecutive failed re-offers so far. Lets a caller distinguish a first
   * cold-start attempt (where an answer-timeout is plausibly just a slow
   * capture start) from a repeated failure that deserves surfacing. */
  get retryAttempts(): number {
    return this.retryCount
  }

  get hasConnectedOnce(): boolean {
    return this._hasConnectedOnce
  }

  // ── Observer registration — single-slot (one owner per session, matching
  // how BrowserLiveView wires exactly one machine per WS-connection effect
  // instance; re-registering overwrites, it does not fan out to many). ──

  onStream(cb: (stream: MediaStream, identity: BrowserPeerIdentity) => void): void {
    this.streamCb = cb
  }

  onInputChannelOpen(cb: () => void): void {
    this.inputOpenCb = cb
  }

  onInputChannelClose(cb: () => void): void {
    this.inputCloseCb = cb
  }

  onFallback(cb: (reason: string, detail?: string) => void): void {
    this.fallbackCb = cb
  }

  /**
   * Reports outages in a fixed order. `unsteady`, once per interruption of a
   * standing connection, ends with `back` (healed within
   * `disconnectedGraceMs`) or `dropped`. After `dropped` come `trying-again`
   * (planned), `trying-again` (starting), then `back` or the next `dropped`.
   * A first connection that simply works reports nothing. Nothing follows
   * `stop()`.
   */
  onConnectionEvent(cb: (event: BrowserConnectionEvent) => void): void {
    this.connectionEventCb = cb
  }

  /**
   * Begins (or re-begins) the non-trickle offer/answer exchange. No-ops if
   * already offering or connected — the caller (BrowserLiveView) may see
   * repeated `browser_webrtc_state{available:true}` frames while a session
   * is already up; this keeps that idempotent. Resets the one-shot retry
   * budget — call this again after an intentional `stop()` (a fresh
   * re-attach) to re-arm automatic fallback retry.
   *
   * `sendOffer` may optionally return a boolean — an explicit `false` means
   * the caller's transport failed to actually send the offer (e.g. a closed
   * WebSocket), which triggers an immediate 'offer-send-failed' fallback
   * instead of the full answer timeout (see `_beginOffer`). A `void` return
   * is treated as "assume it sent," so existing callers that don't report
   * send success are unaffected.
   */
  start(sendOffer: (offer: BrowserViewerOffer) => boolean | void, expectedCapture?: BrowserCaptureIdentity): void {
    if (this._state === 'offering' || this._state === 'connected') return
    // Bugfix (HIGH, fix-wave B): a pending automatic-retry timer armed by an
    // earlier fallback must be cleared here too, not just in stop(). Without
    // this, the sequence available:false → (retry armed) → available:true →
    // caller re-invokes start() to reconnect → the STALE retry timer still
    // fires later and calls _beginOffer on what is now a healthy session,
    // creating a second RTCPeerConnection alongside the one this start()
    // just began and leaking the first (its close() is never called).
    this._cancelRetry()
    this.run++
    this.downSince = null
    this.stopped = false
    this.retryCount = 0
    this.waitForAllAddresses = false
    this.sendOfferFn = sendOffer
    this.expectedCapture = expectedCapture ? { ...expectedCapture } : undefined
    void this._beginOffer()
  }

  /** Reject stale answers before they can touch the current peer. */
  applyAnswer(frame: BrowserWebRTCAnswerFrame): boolean {
    if (!this.pc || this._state !== 'offering' || this.answerPending || frame.offer_id !== this.offerId) return false
    const generation = frame.capture_generation
    if (!frame.capture_id || !Number.isSafeInteger(generation) || generation === undefined || generation <= 0) {
      this._fallback('answer-identity-missing')
      return false
    }
    if (this.expectedCapture && (frame.capture_id !== this.expectedCapture.captureId || generation !== this.expectedCapture.generation)) return false
    const identity = { captureId: frame.capture_id, generation, offerId: this.offerId }
    const pc = this.pc
    this.answerPending = true
    void pc.setRemoteDescription({ type: 'answer', sdp: frame.sdp }).then(() => {
      if (this.pc !== pc) return
      this._clearAnswerTimeout()
      if (!['connected', 'completed'].includes(pc.iceConnectionState)) this._startConnectTimeout()
      this.peerIdentity = identity
      if (this.remoteStream) this.streamCb?.(this.remoteStream, identity)
    }).catch((err: unknown) => {
      if (this.pc !== pc) return
      this._fallback(`set-remote-description-failed: ${err instanceof Error ? err.message : String(err)}`)
    })
    return true
  }

  /**
   * Feed in every `browser_webrtc_state` frame the gateway sends. Only acts
   * when it signals unavailability WHILE a session is actually in flight —
   * deciding whether/when to `start()` on an *available* signal is the
   * caller's job (wave-plan W2-B wiring note), so an available:true frame
   * with neither a `reason` nor `active:false` is intentionally a no-op
   * here — that's the routine post-attach "you may offer" re-announcement
   * (`announceWebRTCAvailability`, sent with no reason at all).
   *
   * fix-wave C (the "first-offer failure never surfaces" defect,
   * 2026-07-28): a HandleViewerOffer failure is reported as
   * `available:true` (WebRTC as a *capability* is still fine) with a
   * populated `reason` (e.g. "error", or a future distinct value like
   * "ingest_timeout") — `active` is NOT sent as an explicit `false` on that
   * frame (the gateway's Go `*bool` + `omitempty` encoding only ever
   * serializes a literal `true` or omits the field entirely, see
   * `sendWebRTCState`/pkg/gateway/browser_webrtc.go), so it arrives on the
   * wire as `undefined`, not `false`. The OLD logic here only ever reacted
   * to `active === false` while `this._state === 'connected'` — for a FIRST
   * offer, the machine has never left `'offering'` (no PC was ever built
   * server-side), so that check never matched, and the frame was a complete
   * no-op: the user then waited out the full `firstAnswerTimeoutMs` (30s)
   * local timer before anything visibly changed, even though the gateway
   * had already reported failure within seconds.
   *
   * The fix: a truthy `reason` alongside `available:true` is ALWAYS a
   * genuine failure report for THIS connection's in-flight attempt — the
   * routine re-announcement never carries one — so react to `reason`
   * presence directly (while `offering` OR `connected`), regardless of
   * `active`. This is forward-compatible with any future reason string
   * (e.g. a prospective "ingest_timeout") without this file needing to know
   * its exact spelling — the wire's `reason` is passed straight through as
   * the fallback reason, exactly like the `available:false` branch already
   * does.
   *
   * The `active === false` check is kept as a fallback trigger in its own
   * right (defensive — some future/test caller may construct a frame with
   * an explicit `false` and no `reason`) but is only reachable once this
   * session had already connected: an ordinary in-flight `offering` attempt
   * with `active:false` and NO reason is still treated as ambiguous/benign
   * rather than assumed to be a failure.
   *
   * A frame about an older offer says nothing about the current one.
   */
  applyState(frame: BrowserWebRTCStateSignal): void {
    if (frame.offer_id !== undefined && frame.offer_id !== this.offerId) return
    if (!frame.available) {
      if (this._state === 'offering' || this._state === 'connected') {
        this._fallback(frame.reason ?? 'unavailable', frame.reason_detail)
      }
      return
    }
    if (this._state !== 'offering' && this._state !== 'connected') return
    if (frame.reason) {
      this._fallback(frame.reason, frame.reason_detail)
      return
    }
    if (frame.active === false && this._state === 'connected') {
      this._fallback('stream-stopped')
    }
  }

  /**
   * Sends a JSON-serialized payload over the "input" data channel. Returns
   * false (never throws) when the channel isn't open — the caller falls
   * back to the WS `browser_input` path in that case (wave-plan W2-B input
   * routing rule).
   */
  sendInput(json: string): boolean {
    if (!this.inputChannel || this.inputChannel.readyState !== 'open') return false
    try {
      this.inputChannel.send(json)
      return true
    } catch {
      return false
    }
  }

  /** Full, intentional teardown — cancels the automatic retry too. Safe to
   * call repeatedly (idle → idle is a no-op besides re-clearing timers). */
  stop(): void {
    this.stopped = true
    this.run++
    this._cancelRetry()
    this._cleanupPeer()
    this._setState('idle')
  }

  // ── Internals ─────────────────────────────────────────────────────────

  private _setState(next: BrowserWebRTCState): void {
    this._state = next
  }

  private async _beginOffer(): Promise<void> {
    // Defensive guard (HIGH, fix-wave B): makes "at most one PC" structural
    // rather than relying solely on every caller correctly clearing timers
    // before invoking this. Any leftover `this.pc` here (e.g. from a bug in
    // a future caller, or a path this fix wave didn't anticipate) is torn
    // down first so a fresh offer never starts alongside a live one.
    if (this.pc !== null) this._cleanupPeer()
    this._setState('offering')
    let pc: RTCPeerConnection
    try {
      pc = this.pcFactory()
    } catch (err) {
      this._fallback(`pc-create-failed: ${err instanceof Error ? err.message : String(err)}`)
      return
    }
    this.pc = pc
    this.offerId += 1
    if (!Number.isSafeInteger(this.offerId)) {
      this._fallback('offer-identity-exhausted')
      return
    }
    const offerId = this.offerId
    const expectedCapture = this.expectedCapture
    this._wirePeerConnectionEvents(pc)

    try {
      // Non-trickle recvonly video+audio (ADR-047 D1/D4) + the "input" data
      // channel the gateway's InputDC wiring expects (pkg/tools/browser/webrtc/inputdc.go).
      pc.addTransceiver('video', { direction: 'recvonly' })
      pc.addTransceiver('audio', { direction: 'recvonly' })
      this._wireInputChannel(pc.createDataChannel('input'))

      const offer = await pc.createOffer()
      if (this.pc !== pc) return // stopped/superseded mid-flight
      await pc.setLocalDescription(offer)
      if (this.pc !== pc) return

      await this._waitForIceGatheringComplete(pc)
      if (this.pc !== pc) return

      const sdp = pc.localDescription?.sdp
      if (!sdp) {
        this._fallback('no-local-description')
        return
      }
      // fix-wave B (MED): an explicit `false` return means the caller's
      // transport (e.g. a closed WebSocket mid-ICE-gathering) never actually
      // got the offer out — fall back immediately with a specific reason
      // rather than silently burning the full answerTimeoutMs waiting for an
      // answer that was never going to arrive. A `void`/`undefined` return
      // (existing callers/tests that don't report send success) is NOT
      // treated as failure — only a literal `false` is.
      const sendResult = this.sendOfferFn?.({
        sdp, offer_id: offerId,
        ...(expectedCapture ? { capture_id: expectedCapture.captureId, capture_generation: expectedCapture.generation } : {}),
      })
      if (sendResult === false) {
        this._fallback('offer-send-failed')
        return
      }
      this._startAnswerTimeout()
    } catch (err) {
      if (this.pc !== pc) return
      this._fallback(`offer-setup-failed: ${err instanceof Error ? err.message : String(err)}`)
    }
  }

  // Never ships an offer without a usable address: addresses are not sent
  // later, so it could only fail 30s on with nothing pointing at the cause.
  // `_fallback` reports the real reason at once instead (ADR-061 — no silent
  // failures) and tears down `this.pc`, so `_beginOffer`'s own
  // `if (this.pc !== pc) return` guard stops the offer from going out.
  private async _waitForIceGatheringComplete(pc: RTCPeerConnection): Promise<void> {
    const gathering = waitForIceGatheringComplete(pc, this.iceGatheringTimeoutMs, { waitForAll: this.waitForAllAddresses })
    this.cancelIceGathering = gathering.cancel
    try {
      await gathering.promise
    } catch (err) {
      if (this.pc !== pc) return
      // On macOS usually slow or blocked mDNS (.local) name registration.
      console.warn(`[browserWebRTC] Offer not sent: ${err instanceof Error ? err.message : String(err)}.`)
      this._fallback('ice-gathering-empty')
      return
    }
    if (this.pc === pc) this.cancelIceGathering = null
  }

  private _wirePeerConnectionEvents(pc: RTCPeerConnection): void {
    // Native close() can change state without emitting an ICE event. Check
    // only definite receiver failure: an unchanged live picture is healthy.
    const checkReceiver = () => {
      if (this.pc !== pc || this.stopped) return
      if (pc.connectionState === 'closed' || pc.iceConnectionState === 'closed') this._fallback('media-closed')
      else if (pc.connectionState === 'failed') this._fallback('connection-failed')
      else if (this.videoTrack?.readyState === 'ended') this._fallback('video-track-ended')
    }
    pc.onconnectionstatechange = checkReceiver
    this.receiverHealthTimer = setInterval(checkReceiver, 250)
    this.stopDiagnostics = startBrowserVideoDiagnostics(pc, () => this.remoteStream)
    pc.ontrack = (event: RTCTrackEvent) => {
      if (this.pc !== pc || this.stopped) return
      // Remote-CONTROL latency fix (live report, macOS 2026-08-13: "scrolling
      // is terrible... like the inputs are queued and reach the browser with
      // a lot of delay"). Chrome's receiver runs an ADAPTIVE jitter buffer
      // sized for smooth playback of media streams; our capture has an
      // irregular, content-driven frame cadence (a static page emits almost
      // nothing, a scroll emits a burst), which that adaptivity reads as
      // network jitter and answers with hundreds of ms of buffering. Every
      // rendered frame — i.e. ALL visual feedback for the user's own input —
      // then runs that far behind their hand, so a direction change keeps
      // showing old-direction motion until the buffer drains: exactly the
      // reported stickiness, with no queue anywhere in the input path (the
      // latency can arise in video playback independently of input dispatch).
      //
      // Remote-desktop apps disable this buffering; so do we.
      // jitterBufferTarget (spec'd, ms) with playoutDelayHint (older Chrome)
      // as fallback — both best-effort, feature-detected, harmless where
      // unsupported.
      try {
        const receiver = event.receiver as RTCRtpReceiver & {
          jitterBufferTarget?: number | null
          playoutDelayHint?: number | null
        }
        if (receiver && 'jitterBufferTarget' in receiver) receiver.jitterBufferTarget = 0
        if (receiver && 'playoutDelayHint' in receiver) receiver.playoutDelayHint = 0
      } catch {
        // Hint-setting must never break track wiring.
      }
      if (event.track.kind === 'video') this.videoTrack = event.track
      const incoming = event.streams[0]
      if (incoming) {
        this.remoteStream = incoming
      } else if (this.remoteStream) {
        try {
          this.remoteStream.addTrack(event.track)
        } catch {
          // Duplicate/unsupported add — nothing useful to do client-side.
        }
      } else if (typeof MediaStream !== 'undefined') {
        this.remoteStream = new MediaStream([event.track])
      } else {
        return
      }
      if (this.peerIdentity) this.streamCb?.(this.remoteStream, this.peerIdentity)
    }

    pc.oniceconnectionstatechange = () => {
      if (this.pc !== pc || this.stopped) return
      const iceState = pc.iceConnectionState
      if (iceState === 'connected' || iceState === 'completed') {
        this._clearAnswerTimeout()
        this._clearDisconnectedTimer()
        this._setState('connected')
        this._hasConnectedOnce = true
        // Reaching 'connected' proves the path works RIGHT NOW, so the
        // retry budget starts fresh: a later blip gets its own full set of
        // attempts rather than inheriting exhaustion from an earlier,
        // already-recovered one. Without this reset the counter would be a
        // session-lifetime cap and a long session on a flaky link would
        // still end up permanently stranded in the panel's failure state.
        const attempts = this.retryCount
        this.retryCount = 0
        this.waitForAllAddresses = false
        if (this.downSince !== null) {
          const downMs = Math.round(performance.now() - this.downSince)
          this.downSince = null
          console.info(`[browserWebRTC] Connected again after ${attempts} attempt(s), ${downMs}ms.`)
          this.connectionEventCb?.({ kind: 'back', attempts, downMs })
        }
      } else if (iceState === 'closed') {
        this._fallback('media-closed')
      } else if (iceState === 'failed') {
        this._fallback('ice-failed')
      } else if (iceState === 'disconnected') {
        this._startDisconnectedTimer()
        if (this._state === 'connected' && this.downSince === null) {
          this.downSince = performance.now()
          console.info('[browserWebRTC] Connection interrupted; waiting for it to heal.')
          this.connectionEventCb?.({ kind: 'unsteady' })
        }
      }
    }
  }

  private _wireInputChannel(dc: RTCDataChannel): void {
    this.inputChannel = dc
    dc.onopen = () => this.inputOpenCb?.()
    dc.onclose = () => {
      this.inputCloseCb?.()
      // The gateway closes this channel together with the viewer's peer, and
      // the browser reports that long before ICE notices. Our own teardown
      // clears `inputChannel` first, so it never gets here. An `error` before
      // the close changes nothing: a server that aborts the connection looks
      // exactly like that, and if only this channel broke, one new connection
      // after about a second is acceptable.
      if (this.inputChannel === dc && this._state === 'connected') this._fallback('closed-by-server')
    }
    // No onerror handling beyond the readyState-gated `sendInput` return —
    // a channel error surfaces to the caller as "DC not open, use WS" the
    // next time it tries to send, with no separate error plumbing needed.
  }

  private _startAnswerTimeout(): void {
    this._clearAnswerTimeout()
    // fix-wave (MED): a cold-start attempt (never connected before) gets the
    // generous firstAnswerTimeoutMs; once this session has connected at
    // least once, a later negotiation (e.g. after an ICE failure) reverts to
    // the short, regular answerTimeoutMs — see the class-level doc comment.
    const timeoutMs = this._hasConnectedOnce ? this.answerTimeoutMs : this.firstAnswerTimeoutMs
    this.answerTimeoutTimer = setTimeout(() => {
      this.answerTimeoutTimer = null
      if (this._state === 'offering') this._fallback('answer-timeout')
    }, timeoutMs)
  }

  /** Takes over from the answer timeout once the answer is in. ICE may stay in
   * 'checking' for as long as the search for addresses runs, so without this
   * an attempt that cannot connect would never end. */
  private _startConnectTimeout(): void {
    this.answerTimeoutTimer = setTimeout(() => {
      this.answerTimeoutTimer = null
      if (this._state === 'offering') this._fallback('answered-not-connected')
    }, this.disconnectedGraceMs)
  }

  private _clearAnswerTimeout(): void {
    if (this.answerTimeoutTimer !== null) {
      clearTimeout(this.answerTimeoutTimer)
      this.answerTimeoutTimer = null
    }
  }

  private _startDisconnectedTimer(): void {
    if (this.disconnectedTimer !== null) return // already counting down
    this.disconnectedTimer = setTimeout(() => {
      this.disconnectedTimer = null
      this._fallback('ice-disconnected-timeout')
    }, this.disconnectedGraceMs)
  }

  private _clearDisconnectedTimer(): void {
    if (this.disconnectedTimer !== null) {
      clearTimeout(this.disconnectedTimer)
      this.disconnectedTimer = null
    }
  }

  /**
   * `detail` is the gateway's free-text cause (browser_webrtc_state.
   * reason_detail). Only server-originated fallbacks carry one; the local
   * ones this class raises on its own (ice-failed, answer-timeout, …) name
   * their cause in the reason token itself and pass nothing.
   */
  private _fallback(reason: string, detail?: string): void {
    if (this._state === 'fallback') return
    // `peerIdentity` exists only once this attempt's answer was accepted.
    if (this._state === 'offering' && this.peerIdentity !== null) this.waitForAllAddresses = true
    this._cleanupPeer()
    this._setState('fallback')
    // A stop() mid-gather used to still fire onFallback after the panel
    // closed (the gathering timeout is a local setTimeout). Do not notify.
    if (this.stopped) return
    this.downSince ??= performance.now()
    const retrying = this.retryCount < this.maxRetries
    // Exponential backoff, capped by the attempt count: a transient blip
    // recovers on the first retry (retryDelayMs), while a genuinely-down
    // relay is not hammered every second for the life of the panel.
    const inMs = this.retryDelayMs * 2 ** this.retryCount
    if (retrying) {
      this.retryCount++
      const timer = setTimeout(() => this._retryWhenVisible(), inMs)
      this.cancelRetry = () => clearTimeout(timer)
    }
    this._reportDrop(reason, detail, retrying, inMs)
  }

  /** The one place that tells the owner about a drop. A callback may call
   * `stop()` or `start()`; what is left of this report is then void. */
  private _reportDrop(reason: string, detail: string | undefined, retrying: boolean, inMs: number): void {
    const run = this.run
    const cause = DROP_CAUSES.get(reason) ?? 'other'
    const attempt = this.retryCount
    console.warn(
      `[browserWebRTC] Connection dropped (${cause}: ${reason}${detail ? `; ${detail}` : ''}). ` +
        (retrying ? `Attempt ${attempt} of ${this.maxRetries} in ${inMs}ms.` : 'No attempts left.'),
    )
    // Called with ONE argument when there is no detail, not with an explicit
    // `undefined` second one: the locally-raised fallbacks genuinely carry no
    // gateway cause.
    if (detail === undefined) this.fallbackCb?.(reason)
    else this.fallbackCb?.(reason, detail)
    if (this.run !== run) return
    this.connectionEventCb?.({ kind: 'dropped', cause, reason, ...(detail === undefined ? {} : { detail }), retrying })
    if (this.run !== run || !retrying) return
    this.connectionEventCb?.({ kind: 'trying-again', attempt, maxAttempts: this.maxRetries, inMs })
  }

  /** Starts the due retry, or holds it, unspent, while the tab is hidden. */
  private _retryWhenVisible(): void {
    this._cancelRetry()
    if (document.visibilityState === 'hidden') {
      const onVisibilityChange = () => this._retryWhenVisible()
      document.addEventListener('visibilitychange', onVisibilityChange)
      this.cancelRetry = () => document.removeEventListener('visibilitychange', onVisibilityChange)
      return
    }
    const run = this.run
    this.expectedCapture = undefined
    this.connectionEventCb?.({ kind: 'trying-again', attempt: this.retryCount, maxAttempts: this.maxRetries, inMs: 0 })
    if (this.run === run) void this._beginOffer()
  }

  private _cancelRetry(): void {
    this.cancelRetry?.()
    this.cancelRetry = null
  }

  private _cleanupPeer(): void {
    this.stopDiagnostics?.()
    this.stopDiagnostics = null
    if (this.receiverHealthTimer !== null) {
      clearInterval(this.receiverHealthTimer)
      this.receiverHealthTimer = null
    }
    this.videoTrack = null
    this._clearAnswerTimeout()
    this._clearDisconnectedTimer()
    if (this.cancelIceGathering !== null) {
      this.cancelIceGathering()
      this.cancelIceGathering = null
    }
    const inputChannel = this.inputChannel
    this.inputChannel = null
    if (inputChannel) {
      try {
        inputChannel.close()
      } catch {
        // best-effort
      }
    }
    const pc = this.pc
    this.pc = null
    if (pc) {
      try {
        pc.close()
      } catch {
        // best-effort
      }
    }
    this.remoteStream = null
    this.peerIdentity = null
    this.answerPending = false
  }
}
