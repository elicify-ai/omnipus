// WebSocket connection manager for /api/v1/chat/ws
// Handles: connect, authenticate, streaming frames, reconnect with exponential backoff

import { maybeDevToast } from '@/lib/dev-toast'
import { forceLogout } from '@/lib/authLogout'
import { logError } from '@/lib/telemetry'
import { AttachReplayBuffer, isSupersededAttachFrame } from '@/lib/attach-replay'

// ── Generated type imports ────────────────────────────────────────────────────
// All wire-format frame types are sourced from the generated AsyncAPI types.
// Hand-written interface declarations for wire-format frames are FORBIDDEN —
// see CLAUDE.md hard-constraint #8.
//
// The runtime (value) Zod schemas come from the self-contained ws-schemas.ts,
// not from schemas.ts — schemas.ts also carries the entire REST Zodios
// `makeApi([...])` call, which references every REST schema and defeats
// tree-shaking, so importing a WS value from there pulls the whole REST
// schema set into this module's bundle (bundle-budget incident, PR #860).
import { WsFrame as WsFrameSchema, WsFrameType as WsFrameTypeSchema } from '@/lib/api/generated/ws-schemas'
import { ClientFrameTypes } from '@/lib/api/generated/asyncapi-types'

import type {
  WsFrameType,
  WsFrame,
  ServerFrame,
  ClientFrame,
  // Server → client frames
  SessionStartedFrame,
  TokenFrame,
  DoneFrame,
  DoneStats,
  ErrorFrame,
  ToolCallStartFrame,
  ToolCallResultFrame,
  TruncatedResult,
  MarshalErrorResult,
  SubagentStartFrame,
  SubagentEndFrame,
  TaskStatusChangedFrame,
  // Per-task run history (ADR-050 / task-run-history-spec §3.8): fires at
  // run open + close so the calendar chip + Runs list (TaskRunsList,
  // src/components/workspaces/TaskRunsList.tsx) update live. Handled in
  // src/store/chat.ts's handleFrame (mirrors task_status_changed).
  TaskRunStatusFrame,
  ReplayMessageFrame,
  RateLimitFrame,
  MediaFrame,
  MediaPart,
  ToolApprovalRequiredFrame,
  SessionStatePendingApproval,
  SessionStateFrame,
  SystemOverloadFrame,
  ReplayWarningFrame,
  ReplayWarningStats,
  CancelStageFrame,
  DevicePairingRequestFrame,
  // Client → server frames
  AuthFrame,
  MessageFrame,
  CancelFrame,
  PingFrame,
  AttachSessionFrame,
  DevicePairingResponseFrame,
} from '@/lib/api/generated/asyncapi-types'

// Re-export canonical names from generated file
export { ClientFrameTypes }

export type {
  WsFrameType,
  WsFrame,
  ServerFrame,
  ClientFrame,
  SessionStartedFrame,
  TokenFrame,
  DoneFrame,
  DoneStats,
  ErrorFrame,
  ToolCallStartFrame,
  ToolCallResultFrame,
  TruncatedResult,
  MarshalErrorResult,
  SubagentStartFrame,
  SubagentEndFrame,
  TaskStatusChangedFrame,
  TaskRunStatusFrame,
  ReplayMessageFrame,
  RateLimitFrame,
  MediaFrame,
  MediaPart,
  ToolApprovalRequiredFrame,
  SessionStatePendingApproval,
  SessionStateFrame,
  SystemOverloadFrame,
  ReplayWarningFrame,
  ReplayWarningStats,
  CancelStageFrame,
  DevicePairingRequestFrame,
  AuthFrame,
  MessageFrame,
  CancelFrame,
  PingFrame,
  AttachSessionFrame,
  DevicePairingResponseFrame,
}

// ── Dropped-frame counter ─────────────────────────────────────────────────────
//
// Module-level mutable counters. No locking needed in single-threaded JS.
// Exported for tests and telemetry.
//
// _droppedFrameCount — frames dropped because they failed schema validation
//   (known type but missing/invalid fields, or client→server frame received).
// _unknownFrameTypeCount — frames dropped because their `type` field is not
//   in the WsFrameType enum (forward-compat path: new server frame types not
//   yet in the spec; logged separately so we can distinguish "spec drift" from
//   "malformed payload").

let _droppedFrameCount = 0
let _unknownFrameTypeCount = 0

export function getDroppedFrameCount(): number {
  return _droppedFrameCount
}

export function resetDroppedFrameCount(): void {
  _droppedFrameCount = 0
}

export function getUnknownFrameTypeCount(): number {
  return _unknownFrameTypeCount
}

export function resetUnknownFrameTypeCount(): void {
  _unknownFrameTypeCount = 0
}

// ── Test/dev telemetry hooks ──────────────────────────────────────────────────
//
// Expose counters on window.__omnipus_test_hooks in dev and test builds so
// Playwright tests can assert dropped/unknown frame counts without needing
// to import the module directly. Not exposed in production builds.

if ((import.meta.env.DEV || import.meta.env.MODE === 'test' || (typeof navigator !== 'undefined' && navigator.webdriver)) && typeof window !== 'undefined') {
  const w = window as unknown as {
    __omnipus_test_hooks?: Record<string, unknown>
  }
  w.__omnipus_test_hooks ??= {}
  w.__omnipus_test_hooks.getDroppedFrameCount = getDroppedFrameCount
  w.__omnipus_test_hooks.resetDroppedFrameCount = resetDroppedFrameCount
  w.__omnipus_test_hooks.getUnknownFrameTypeCount = getUnknownFrameTypeCount
  w.__omnipus_test_hooks.resetUnknownFrameTypeCount = resetUnknownFrameTypeCount
}

// ── Dev-mode toast helper ─────────────────────────────────────────────────────
//
// Thin wrapper over the shared maybeDevToast helper (src/lib/dev-toast.ts).
// Throttling and store interaction are handled there.

function _maybeDevToast(frameType: string, message: string): void {
  void maybeDevToast(message, frameType)
}

// Increment the dropped-frame counter AND emit a production telemetry
// event. Rate-limited inside logError so a contract-drift flood doesn't
// spam the log collector. Dev builds skip telemetry (they already get the
// toast + console output above).
function _recordDropped(frameType: string, reason: string): void {
  _droppedFrameCount++
  if (!import.meta.env.DEV && import.meta.env.MODE !== 'test') {
    logError({
      event: 'wsFrameDropped',
      frameType,
      reason,
      totalDropped: _droppedFrameCount,
    })
  }
}

// ── safeJsonParse ────────────────────────────────────────────────────────────
//
// Shared JSON-parse helper. Avoids duplicating try/catch in multiple callers.

function safeJsonParse(data: unknown): { ok: true; raw: unknown } | { ok: false } {
  if (typeof data === 'string') {
    try {
      return { ok: true, raw: JSON.parse(data) }
    } catch {
      return { ok: false }
    }
  }
  return { ok: true, raw: data }
}

// ── Client-frame discriminators ───────────────────────────────────────────────
//
// The WsFrame discriminated union includes both client→server and server→client
// frames. An incoming server message that carries a client-direction `type`
// (e.g. a spoofed `{type:"auth"}`) would pass Zod validation (the schema covers
// all directions) but must NOT be forwarded to the SPA frame reducer.
//
// CLIENT_FRAME_TYPES is built from the generated ClientFrameTypes constant
// (contracts/asyncapi.yaml source of truth). The hand-written literal set that
// lived here previously has been deleted — if the spec changes, re-run
// scripts/_gen-asyncapi-types.mjs and ClientFrameTypes auto-updates.

const CLIENT_FRAME_TYPES = new Set<string>(ClientFrameTypes)

// ── parseFrameSafe ────────────────────────────────────────────────────────────
//
// Validates an incoming WebSocket payload against the generated WsFrame Zod
// discriminated-union schema. Returns the typed WsFrame on success, null on
// any failure. Never throws.
//
// Failure modes:
//   - Non-JSON / bad input         → null, _droppedFrameCount++
//   - No/bad `type` field          → null, _droppedFrameCount++
//   - Known type, missing field    → null, _droppedFrameCount++, dev toast
//   - Unknown type                 → null, _droppedFrameCount++
//   - Client→server direction type → null, _droppedFrameCount++
//
// This is the strict public API for callers (including tests) that want
// contract-validated server frames only.

export function parseFrameSafe(data: unknown): WsFrame | null {
  const parsed = safeJsonParse(data)
  if (!parsed.ok) {
    _recordDropped('_json_parse', 'json_parse_error')
    _maybeDevToast('_json_parse', '[ws] Dropped frame: JSON parse error')
    return null
  }
  const raw = parsed.raw

  const frameType =
    raw !== null && typeof raw === 'object' && 'type' in (raw as object)
      ? String((raw as Record<string, unknown>).type)
      : '_unknown'

  const result = WsFrameSchema.safeParse(raw)
  if (result.success) {
    // Zod 3 infers z.unknown() as `unknown`, and `undefined extends unknown`
    // is true, so addQuestionMarks() makes every z.unknown() field optional in
    // the inferred type. The ToolCallResultFrame.result field in asyncapi-types
    // is required (required: [result] in the JSON Schema spec). The cast is safe:
    // the Zod schema IS the contract — if it parsed successfully, the data
    // matches the spec and result was present in the JSON payload.
    return result.data as WsFrame
  }

  _recordDropped(frameType, `schema_invalid: ${result.error.issues[0]?.path.join('.') ?? 'root'}: ${result.error.issues[0]?.message ?? result.error.message}`)
  const first = result.error.issues[0]
  const desc = first
    ? `${first.path.join('.') || 'root'}: ${first.message}`
    : result.error.message
  _maybeDevToast(frameType, `[ws] Dropped invalid frame (${frameType}): ${desc}`)
  return null
}

// ── _parseServerFrame ─────────────────────────────────────────────────────────
//
// Used internally by WsConnection.onmessage. Strict-by-default: validates via
// parseFrameSafe first. Adds two additional layers:
//
// 1. Client→server direction filter: if the `type` field is a client-only
//    discriminator (e.g. spoofed `{type:"auth"}`), the frame is dropped with
//    _droppedFrameCount even though Zod accepted it.
//
// 2. Forward-compat path: if the `type` field is a non-empty string that is
//    NOT in the known WsFrameType enum AND not a client-direction type, the
//    frame is counted in _unknownFrameTypeCount and dropped (dev toast warns
//    operators that the spec needs updating). This is the only exception to
//    "drop unknown" — it gives us a distinct signal for "future frame" vs
//    "malformed frame" vs "client-frame injection".

function _parseServerFrame(data: unknown): ServerFrame | null {
  const parsed = safeJsonParse(data)
  if (!parsed.ok) {
    _recordDropped('_json_parse', 'json_parse_error')
    return null
  }
  const raw = parsed.raw

  const frameType =
    raw !== null && typeof raw === 'object' && 'type' in (raw as object)
      ? String((raw as Record<string, unknown>).type)
      : '_unknown'

  // Try strict schema validation first.
  const result = WsFrameSchema.safeParse(raw)
  if (result.success) {
    // Dev-only drift detector: MessageFrame.metadata is intentionally open
    // (forward-compat). When the server starts sending new optional metadata
    // keys (e.g. request_id, traceparent), strict-validation can NEVER catch
    // them — additionalProperties:true + .passthrough() accepts them silently.
    // List any extras in the dev console so the drift is grep-able instead of
    // silent. Production builds (DEV=false, MODE!=='test') never log.
    // This fires before the direction filter so it also catches drift on
    // echo-back / injection frames used in dev testing.
    if (import.meta.env.DEV) {
      const meta = (raw as { metadata?: unknown }).metadata
      if (meta && typeof meta === 'object') {
        const known = new Set(['model_name', 'workspace_id', 'workspace_setup_kickoff'])
        const extras = Object.keys(meta as Record<string, unknown>).filter((k) => !known.has(k))
        if (extras.length > 0) {
           
          console.debug(`[ws-debug] extra metadata keys: ${extras.join(', ')}`)
        }
      }
    }
    // Direction filter: client→server frames that somehow passed Zod must be
    // dropped. A spoofed `{type:"auth",token:"x"}` is spec-valid but must not
    // reach the SPA reducer.
    if (CLIENT_FRAME_TYPES.has(frameType)) {
      _recordDropped(frameType, 'client_direction_frame_from_server')
      _maybeDevToast(
        frameType,
        `[ws] Dropped client-direction frame received from server (type="${frameType}") — possible injection attempt`,
      )
      return null
    }
    return result.data as ServerFrame
  }

  // Forward-compat: unknown type field from a future server frame not yet in
  // the spec. Count separately so operators can distinguish spec drift from
  // malformed payloads.
  //
  // WsFrameTypeSchema.options is the exhaustive list of known frame type
  // discriminators from the AsyncAPI spec. Any type string that is NOT in
  // this list AND NOT a client-direction type is assumed to be a future
  // server frame — counted separately so operators can track spec drift.
  //
  // IMPORTANT: a frame whose type IS in the spec but that failed Zod
  // validation (e.g. tool_approval_required with args:null) must NOT go
  // to the forward-compat path — it is a known-type validation failure and
  // must increment _droppedFrameCount instead.
  const knownTypes: readonly string[] = WsFrameTypeSchema.options
  const isKnownType = knownTypes.includes(frameType)

  if (frameType !== '_unknown' && !CLIENT_FRAME_TYPES.has(frameType) && !isKnownType) {
    _unknownFrameTypeCount++
    _maybeDevToast(
      frameType,
      `[ws] Dropped unknown-type frame (type="${frameType}") — add to spec if this is a new server frame`,
    )
    return null
  }

  // Known-type validation failure, client-type validation failure, or no
  // type field at all — all go to _droppedFrameCount.
  _recordDropped(frameType, `schema_invalid: ${result.error.issues[0]?.path.join('.') ?? 'root'}: ${result.error.issues[0]?.message ?? result.error.message}`)
  const first = result.error.issues[0]
  const desc = first
    ? `${first.path.join('.') || 'root'}: ${first.message}`
    : result.error.message
  _maybeDevToast(frameType, `[ws] Dropped invalid frame (${frameType}): ${desc}`)
  return null
}

// ── URL helper ────────────────────────────────────────────────────────────────

const BASE_URL = import.meta.env.VITE_API_URL ?? ''

function getWsUrl(): string {
  const httpBase = BASE_URL || window.location.origin
  const wsBase = httpBase.replace(/^http/, 'ws')
  return `${wsBase}/api/v1/chat/ws`
}

// ── Send capability (#1428 step 2, spec 4.10) ───────────────────────────────
//
// Every socket starts `unconfirmed`. The first application frame decides:
// an `error` frame leaves it unconfirmed (an auth refusal is followed by close
// 1008, which runs forceLogout; never a version mismatch); a valid
// `server_capabilities{send_origin: true}` makes it `supported`; anything else
// makes it `unsupported` (an old engine). A previous socket's state never
// carries over and a retired socket's late frame is ignored (onmessage drops
// it). While not `supported`, no message/redirect/cancel frame may leave the
// browser (lib/bound-send.ts gates on this).

export type SendCapability = 'unconfirmed' | 'supported' | 'unsupported'

export interface ConnectionEvent { // not-wire-format: in-browser connection lifecycle notification
  type: 'open' | 'close' | 'capability'
  connection: WsConnection
  generation: number
  capability: SendCapability
  /** `close` only: the socket's close code (notifications spec §14.4 tells a sign-out or catch-up close from an outage). */
  code?: number
}

const connectionListeners = new Set<(event: ConnectionEvent) => void>()

/** Lifecycle of every WsConnection socket: open, close, capability decided. */
export function subscribeConnectionEvents(listener: (event: ConnectionEvent) => void): () => void {
  connectionListeners.add(listener)
  return () => { connectionListeners.delete(listener) }
}

function emitConnectionEvent(event: ConnectionEvent): void {
  for (const listener of [...connectionListeners]) {
    try {
      listener(event)
    } catch (error) {
      // Report the original error without interrupting other listeners or the socket lifecycle.
      queueMicrotask(() => { throw error })
    }
  }
}

/** Classifies the first application frame of a socket (spec 4.10, in order). */
function classifyFirstFrame(sniff: { type?: unknown; send_origin?: unknown }): SendCapability | null {
  if (sniff.type === 'error') return null
  if (sniff.type === 'server_capabilities' && sniff.send_origin === true) return 'supported'
  return 'unsupported'
}

// ── Connection ────────────────────────────────────────────────────────────────

export interface WsConnectionCallbacks { // not-wire-format: SPA-only callback interface passed to WsConnection constructor. Never serialized to or from the gateway — purely internal to the SPA's WebSocket connection manager.
  /** Batch callback: called at most once per rAF with all validated server frames. */
  onFrames?: (frames: ServerFrame[]) => void
  onConnected: () => void
  onDisconnected: () => void
  onError: (error: string) => void
  /** Informational history fallback, not a transport failure or reconnect action. */
  onReplayNotice?: (sessionId: string, message: string) => void
  /** The answer to a requested chat has started to arrive, or was refused. May be called more than once per answer. */
  onChatAnswer?: () => void
  /** Reconnect progress. phase=null when connected; gave_up when all retries exhausted. */
  onReconnectStateChange?: (phase: 'reconnecting' | 'slow' | 'gave_up' | null, attempt: number) => void
}

// ── Reconnect schedule constants ──────────────────────────────────────────────
// Fast phase: exponential backoff capped at MAX_FAST_DELAY_MS (10 attempts).
// Slow phase: fixed SLOW_RETRY_DELAY_MS (20 attempts). Then gave_up (quiet UI only, #823).

const MAX_FAST_ATTEMPTS = 10
const MAX_FAST_DELAY_MS = 30_000
const MAX_SLOW_ATTEMPTS = 20
const SLOW_RETRY_DELAY_MS = 60_000

export class WsConnection {
  private ws: WebSocket | null = null
  /** A close that threw must be retried, not forgotten before replacement. */
  private _retiringSocket: WebSocket | null = null
  private _socketGeneration = 0
  /**
   * Counts the sockets this connection has opened. A new socket (first connect
   * or any reconnect) is a new generation, so state tied to one socket - e.g.
   * "an attach_session is already in flight" - can tell it is stale.
   */
  get socketGeneration(): number { return this._socketGeneration }
  private _sendCapability: SendCapability = 'unconfirmed'
  private _capabilityDecided = false
  /** This socket generation's send capability (spec 4.10). */
  get sendCapability(): SendCapability { return this._sendCapability }
  /** Client-clock time of the last frame or pong received; set on open too (§14.4). */
  get lastReceivedAt(): number | null { return this._lastReceivedAt }
  /** Fast-phase attempt counter — resets on successful connect. */
  private reconnectAttempts = 0
  /** Slow-phase attempt counter — resets on successful connect. */
  private slowRetryAttempts = 0
  /** Whether we are currently in the slow-retry phase. */
  private inSlowPhase = false
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null
  private intentionalClose = false
  private callbacks: WsConnectionCallbacks
  /** Consecutive malformed/invalid frame counter — reset on every valid frame */
  private droppedFrameCount = 0
  private readonly droppedFrameThreshold = 5
  /**
   * Fix 4 — ping-based liveness.
   * Incremented each time the heartbeat fires without a server frame having
   * arrived since the previous ping. Reset to 0 whenever any server frame
   * is received. When this reaches 2, the socket is force-closed to trigger
   * a reconnect rather than waiting for the OS-level TCP timeout.
   */
  private missedPingCount = 0
  /** True when at least one server frame arrived since the last ping sent. */
  private _receivedSinceLastPing = false
  // Notifications spec §14.4: when this connection last received anything, on
  // the client clock (the outage report's last_confirmed_at).
  private _lastReceivedAt: number | null = null

  // ── Frame batching ──────────────────────────────────────────────────────────
  // Parsed frames queue into _inboundBatch; a single rAF (or setTimeout fallback
  // when hidden) drains them all in one Zustand update per display frame.

  /** Validated frames waiting for the next rAF/microtask flush. */
  private _inboundBatch: ServerFrame[] = []
  private readonly _attachReplay = new AttachReplayBuffer({
    onAnswer: () => this.callbacks.onChatAnswer?.(),
    onLimit: (sessionId) => this.callbacks.onReplayNotice?.(sessionId, 'Saved history is large. Showing messages as they load.'),
  })
  /** True when a rAF/setTimeout flush is already scheduled for this batch. */
  private _rafPending = false

  // ── Web Worker ──────────────────────────────────────────────────────────────
  // Zod parse runs off-main-thread. Falls back to inline parse when Worker
  // construction fails (older Safari, strict CSP, jsdom).

  private _worker: Worker | null = null
  private _workerAvailable = false
  /** Monotonic counter for worker request ids. */
  private _nextWorkerId = 0
  /**
   * Pending worker entries. raw+sentAt are set immediately on postMessage;
   * frame+droppedReason+replied are set when the worker responds.
   */
  private _workerPending: Map<number, { frame: ServerFrame | null; droppedReason?: string; raw: string; sentAt: number; replied: boolean }> = new Map()
  /** Next worker response id we expect to drain (FIFO ordering). */
  private _workerNextExpected = 0

  // Bound event handler references so they can be removed on disconnect.
  private _onVisibilityChange: (() => void) | null = null
  private _onOnline: (() => void) | null = null
  private _onOffline: (() => void) | null = null

  constructor(callbacks: WsConnectionCallbacks) {
    this.callbacks = callbacks
  }

  connect(): void {
    // Explicit Retry is legal even while OPEN. Retire that transport, timers
    // and parser before resetting ids or creating its replacement.
    const replacing = this.ws !== null || this._retiringSocket !== null
    this.disconnect()
    if (replacing) this.callbacks.onDisconnected()
    if (this._retiringSocket) return
    this.intentionalClose = false
    this.reconnectAttempts = 0
    this.slowRetryAttempts = 0
    this.inSlowPhase = false
    this._inboundBatch = []
    this._attachReplay.clear()
    this._rafPending = false
    this._nextWorkerId = 0
    this._workerNextExpected = 0
    this._workerPending.clear()
    this._startWorker()
    this._attachWindowListeners()
    this._createSocket()
  }

  disconnect(): void {
    this.intentionalClose = true
    this._clearReconnectTimer()
    this._stopHeartbeat()
    this._detachWindowListeners()
    this._stopWorker()
    this._attachReplay.clear()
    // Flush any pending batch before tearing down so callers don't lose frames
    // queued just before disconnect() was called.
    this._flushBatch()
    const socket = this.ws ?? this._retiringSocket
    this._removeSocketFromRegistry()
    if (socket) {
      socket.onopen = null
      socket.onmessage = null
      socket.onerror = null
      socket.onclose = null
    }
    this.ws = null
    this._retiringSocket = socket
    try {
      socket?.close(1000, 'User disconnected')
      this._retiringSocket = null
    } catch (err) {
      // Keep the detached socket for a later retirement attempt. Creating a
      // replacement after a failed close would leave two live transports.
      console.warn('[ws] close() threw during disconnect — replacement blocked', err)
      this.callbacks.onError('Could not close the previous connection. Please reload the page.')
    }
    // Intentional effect teardown is not a current transport drop. Explicit
    // replacement reports disconnection in connect(); real drops use _handleClose.
  }

  // ── Worker lifecycle ──────────────────────────────────────────────────────

  // One-time flag so the construction-failure log fires exactly once per process.
  private static _workerConstructionFailureLogged = false

  private _startWorker(): void {
    if (this._worker !== null) return

    try {
      // Vite requires `new URL(...)` inlined inside `new Worker(...)` so its
      // static analysis bundles the worker entry point at build time and emits
      // it under dist/spa/assets/ with a content hash for the Go binary embed.
      this._worker = new Worker(
        new URL('../workers/ws-parser.worker.ts', import.meta.url),
        { type: 'module' },
      )
      this._workerAvailable = true

      this._worker.onmessage = (event: MessageEvent) => {
         
        const { id, frame, droppedReason } = event.data as {
          id: number
          frame: ServerFrame | null
          droppedReason?: string
        }
        const pending = this._workerPending.get(id)
        if (pending) {
          pending.frame = frame
          pending.droppedReason = droppedReason
          pending.replied = true
        }
        this._drainWorkerPending()
      }

      this._worker.onerror = () => {
        this._workerAvailable = false
        this._worker = null
      }
    } catch (err) {
      if (!WsConnection._workerConstructionFailureLogged) {
        WsConnection._workerConstructionFailureLogged = true
        console.warn(
          '[ws] Web Worker construction failed — WS frame parsing will run inline on the main thread; this is a performance regression under burst input',
          err,
        )
      }
      this._workerAvailable = false
      this._worker = null
    }
  }

  private _stopWorker(): void {
    if (this._worker) {
      this._worker.onmessage = null
      this._worker.onerror = null
      this._worker.terminate()
      this._worker = null
    }
    this._workerAvailable = false
  }

  /** Drain worker responses in FIFO order; fall back to inline parse on 5s timeout. */
  private _drainWorkerPending(): void {
    const WORKER_TIMEOUT_MS = 5_000

    // Check for a stalled head-of-line entry (oldest pending id older than 5s).
    if (this._workerPending.size > 0) {
      const now = Date.now()
      let staleCount = 0
      let oldestAgeMs = 0
      for (const [, entry] of this._workerPending) {
        const age = now - entry.sentAt
        if (age > WORKER_TIMEOUT_MS) {
          staleCount++
          if (age > oldestAgeMs) oldestAgeMs = age
        }
      }
      if (staleCount > 0) {
        console.error(
          '[ws] WS parser worker timeout — falling back to inline parse; pending frames replayed inline',
          { staleCount, oldestAgeMs },
        )
        this._workerAvailable = false
        // Collect raw payloads for all pending entries in id order.
        const pendingIds = Array.from(this._workerPending.keys()).sort((a, b) => a - b)
        const rawsToReplay = pendingIds.map((id) => this._workerPending.get(id)!.raw)
        this._workerPending.clear()
        this._workerNextExpected = this._nextWorkerId
        // Inline-parse each stale raw and push to batch.
        for (const raw of rawsToReplay) {
          const parsed = _parseServerFrame(raw)
          this._onFrameParsed(parsed)
        }
        return
      }
    }

    // Drain only entries that have received a worker reply (replied=true).
    // Entries without a reply yet block the FIFO drain until they arrive.
    while (this._workerPending.has(this._workerNextExpected)) {
      const resp = this._workerPending.get(this._workerNextExpected)!
      if (!resp.replied) break
      this._workerPending.delete(this._workerNextExpected)
      this._workerNextExpected++
      this._onFrameParsed(resp.frame, resp.droppedReason)
    }
  }

  // ── Batch flush ───────────────────────────────────────────────────────────

  /** Enqueue a parsed frame into the batch (or count the drop). */
  private _onFrameParsed(frame: ServerFrame | null, droppedReason?: string): void {
    if (frame === null) {
      this.droppedFrameCount++
      if (droppedReason) {
        _maybeDevToast('_worker_drop', `[ws] ${droppedReason}`)
      }
      if (this.droppedFrameCount >= this.droppedFrameThreshold) {
        this.callbacks.onError(
          `Received ${this.droppedFrameCount} invalid frames in a row — the connection may be unstable.`,
        )
      }
      return
    }
    // Valid frame — reset consecutive drop counter.
    this.droppedFrameCount = 0

    // Pong is transport-layer only: it already set _receivedSinceLastPing /
    // missedPingCount in the synchronous onmessage path (before the worker
    // path). Do not enqueue it; surfacing it would trip the unknown-frame toast
    // in chatStore.handleFrame.
    if (frame.type === 'pong') return

    const ready = this._attachReplay.accept(frame)
    if (ready.length === 0) return
    // Avoid spreading a large history into push(): long transcripts can exceed
    // the engine's argument limit. One batch still means one React update.
    for (const readyFrame of ready) this._inboundBatch.push(readyFrame)
    this._scheduleFlush()
  }

  /** Schedule the next rAF/setTimeout flush. Idempotent. */
  private _scheduleFlush(): void {
    if (this._rafPending) return
    this._rafPending = true

    if (typeof requestAnimationFrame !== 'undefined' && document.visibilityState !== 'hidden') {
      requestAnimationFrame(() => this._flushBatch())
    } else {
      // Tab is hidden OR rAF not available (jsdom / node). Use setTimeout(0)
      // as a near-zero-delay microtask equivalent that still drains the batch.
      setTimeout(() => this._flushBatch(), 0)
    }
  }

  /** Drain the entire inbound batch in one call. */
  private _flushBatch(): void {
    this._rafPending = false
    if (this._inboundBatch.length === 0) return

    const batch = this._inboundBatch.filter(frame => frame.type !== 'error' || !isSupersededAttachFrame(frame))
    this._inboundBatch = []

    // The batch callback is the only delivery path (DEL-F19): the legacy
    // single-frame fallback has been removed. Obsolete attach refusals must
    // not reach its ordinary error observers or the turn reducer.
    if (batch.length > 0) this.callbacks.onFrames?.(batch)
  }

  send(frame: ClientFrame): boolean {
    if (this.ws?.readyState === WebSocket.OPEN) {
      try {
        this.ws.send(JSON.stringify(frame))
        if (frame.type === 'attach_session') this._attachReplay.begin(frame.session_id, this._inboundBatch)
        return true
      } catch (err) {
        // An OPEN socket can still throw on send (broken pipe, send-buffer full,
        // abrupt teardown). Treat it as a failed send and return false so callers
        // — notably chat sendMessage — run the no-loss recovery path (keep the
        // user message, mark it error, offer Retry) instead of believing the
        // frame was delivered. Without this, a throw here silently loses the turn.
        // See #253. Surfaced via console (not onError) to avoid double-toasting:
        // the caller already shows the user-facing "could not send" state on false.
        console.error(
          `WebSocket send failed on OPEN socket: ${err instanceof Error ? err.message : String(err)}`,
        )
        return false
      }
    }
    return false
  }

  get isConnected(): boolean {
    return this.ws?.readyState === WebSocket.OPEN
  }

  /**
   * True while a socket exists whose handshake has not finished (readyState CONNECTING).
   * `isConnected` is OPEN-only, so on its own it cannot tell a socket that is about to open
   * from one that is down or waiting out a reconnect backoff - and `send()` returns false
   * for both. A caller that must not attempt a send on a socket that is merely not open
   * yet (the workspace entry's attach) uses this to wait for the outcome instead.
   */
  get isConnecting(): boolean {
    // The null check is explicit: with `this.ws?.readyState`, "no socket" reads `undefined`, which
    // equals a missing `WebSocket.CONNECTING` (a test double that defines only OPEN and CLOSED).
    return this.ws !== null && this.ws.readyState === WebSocket.CONNECTING
  }

  /** Current attempt count within the active reconnect phase — exposed for tests and UI state. */
  get currentReconnectAttempt(): number {
    return this.inSlowPhase ? this.slowRetryAttempts : this.reconnectAttempts
  }

  private _createSocket(): void {
    let socket: WebSocket
    try {
      socket = new WebSocket(getWsUrl())
      this.ws = socket
      this._socketGeneration++
    } catch (err) {
      this.callbacks.onError(`Failed to create WebSocket: ${err instanceof Error ? err.message : String(err)}`)
      return
    }

    // Expose live WebSocket on window so tests can deterministically simulate a
    // network drop by calling ws.close() — there is no other reliable hook for
    // closing only the SPA's WS without disabling the entire network context.
    // See tests/e2e/ws-reconnect.spec.ts. Also enabled when navigator.webdriver
    // is true (Playwright automation) so E2E tests against production builds work.
    if (typeof window !== 'undefined' && (import.meta.env.DEV || import.meta.env.MODE === 'test' || (typeof navigator !== 'undefined' && navigator.webdriver))) {
      const w = window as unknown as { __ws_instances?: WebSocket[] }
      w.__ws_instances ??= []
      w.__ws_instances.push(this.ws)
    }

    socket.onopen = () => {
      if (this.ws !== socket) return
      this.reconnectAttempts = 0
      this.slowRetryAttempts = 0
      this.inSlowPhase = false
      this.missedPingCount = 0
      this._receivedSinceLastPing = false
      // Notify UI that we are now connected (phase=null, attempt=0).
      this.callbacks.onReconnectStateChange?.(null, 0)
      // Auth is the omnipus-session HttpOnly cookie (US-5 / FR-010/FR-009):
      // the browser attaches it automatically to the WS handshake request
      // (same-origin), so no client-sent {type:'auth', token} frame is
      // needed or possible — the SPA never holds a JS-visible token. The
      // gateway's authenticateWS resolves identity from that cookie on the
      // handshake; a missing/invalid cookie closes with 1008 (handled below).
      this._lastReceivedAt = Date.now()
      this._startHeartbeat()
      // Spec 4.10: unconfirmed is set before onConnected runs (F-bb).
      this._sendCapability = 'unconfirmed'
      this._capabilityDecided = false
      emitConnectionEvent({ type: 'open', connection: this, generation: this._socketGeneration, capability: 'unconfirmed' })
      this.callbacks.onConnected()
    }

    socket.onmessage = (event: MessageEvent) => {
      if (this.ws !== socket) return
      const raw = event.data as string

      // ── Synchronous liveness sniff ────────────────────────────────────────────
      // Update heartbeat state before the worker round-trip. Intercept pong here
      // so it never enters the batch (transport-layer only).
      let maybePong = false
      try {
        const sniff = JSON.parse(raw) as { type?: string; send_origin?: unknown }
        if (sniff && typeof sniff.type === 'string') {
          // Any parseable frame with a type field counts as "alive".
          this._receivedSinceLastPing = true
          this._lastReceivedAt = Date.now()
          this.missedPingCount = 0
          if (sniff.type === 'pong') maybePong = true
          else if (!this._capabilityDecided) this._decideCapability(sniff)
        }
      } catch {
        // Not JSON — will be caught and dropped during full parse below.
      }
      if (maybePong) return

      // ── Parse path (worker or inline) ────────────────────────────────────────
      if (this._workerAvailable && this._worker) {
        const id = this._nextWorkerId++
        this._workerPending.set(id, { frame: null, raw, sentAt: Date.now(), replied: false })
        this._worker.postMessage({ id, raw })
      } else {
        // Inline fallback: synchronous parse on the main thread.
        const parsed = _parseServerFrame(raw)
        this._onFrameParsed(parsed)
      }
    }

    socket.onerror = () => {
      if (this.ws !== socket) return
      // onerror fires before onclose on every transport-level drop (network
      // cut, server unreachable, …) and carries no diagnostic payload of its
      // own — onclose (via _handleClose) is what decides what happens next.
      // #823 comment: a transport drop must never reach the error channel —
      // it is communicated only through the phase-1 quiet UI
      // (ConnectionStatus.tsx). Log for local debugging only; do not call
      // callbacks.onError here.
      console.warn(`[ws] transport error reaching ${getWsUrl()}`)
    }

    socket.onclose = (event: CloseEvent) => {
      if (this.ws === socket) this._handleClose(event)
    }
  }

  private _removeSocketFromRegistry(): void {
    if (typeof window !== 'undefined' && (import.meta.env.DEV || import.meta.env.MODE === 'test' || (typeof navigator !== 'undefined' && navigator.webdriver))) {
      const w = window as unknown as { __ws_instances?: WebSocket[] }
      if (w.__ws_instances && this.ws) {
        const idx = w.__ws_instances.indexOf(this.ws)
        if (idx >= 0) w.__ws_instances.splice(idx, 1)
      }
    }
  }

  // _handleClose is the entire close path, extracted from the onclose handler
  // so force-close paths can drive it with a synthetic event immediately.
  // WebSocket.close() only starts the closing handshake; waiting for onclose
  // can leave the UI falsely connected while an unreachable peer never
  // answers. Takes only the two fields it reads, so a synthetic
  // {code, reason} literal is a legal argument.
  /** Spec 4.10: the first application frame decides this socket's capability. */
  private _decideCapability(sniff: { type?: unknown; send_origin?: unknown }): void {
    const decided = classifyFirstFrame(sniff)
    if (decided === null) return
    this._capabilityDecided = true
    this._sendCapability = decided
    emitConnectionEvent({ type: 'capability', connection: this, generation: this._socketGeneration, capability: decided })
  }

  private _handleClose(event: Pick<CloseEvent, 'code' | 'reason'>): void {
    // Drop this socket from the test-visible registry before nulling.
    this._removeSocketFromRegistry()
    // Spec 4.7: commands handed to this socket and not yet received become
    // uncertain. The generation ends here; the next socket starts unconfirmed.
    const closedGeneration = this._socketGeneration
    this._sendCapability = 'unconfirmed'
    this._capabilityDecided = false
    emitConnectionEvent({ type: 'close', connection: this, generation: closedGeneration, capability: 'unconfirmed', code: event.code })

    // An incomplete attach must not survive into the next socket generation.
    // Existing disconnect/reconnect reducers expose reachability and release
    // the loading state; completed batches and ordinary live frames still flush.
    this._attachReplay.clear()
    // Flush frames already queued before the drop so callers don't lose them.
    // Chat reducers are idempotent on replay, so flushing on unintentional
    // close is safe. Also clear any in-flight worker entries whose responses
    // will never arrive so they don't pile up against the next connection.
    this._flushBatch()
    this._workerPending.clear()
    this._workerNextExpected = this._nextWorkerId

    this.ws = null
    this._stopHeartbeat()
    this.callbacks.onDisconnected()
    // Any non-intentional close should reconnect. #823: a transport drop
    // (any close code, including abnormal ones such as 1006) must NEVER
    // reach the error channel / AppShell banner — connection state is
    // communicated only through the phase-1 quiet UI
    // (ConnectionStatus.tsx: silent → offline → unreachable → back), driven
    // by isConnected/reconnectPhase in the connection store, not by
    // connectionError. Do not resurrect a callbacks.onError call here for
    // non-1000/1001 codes — that was the old technical banner ("Disconnected
    // from gateway — code 1006 …") this fix removes.
    if (!this.intentionalClose) {
      // Close code 1008 = policy violation / auth failure. The server rejected
      // the token. Reconnecting with the same dead token will loop forever —
      // route through the shared forceLogout() path (same debounce as the
      // QueryClient 401 handler, so a simultaneous 401 + 1008 fires teardown once).
      // This is a genuine error path, unchanged by #823 — it forces a
      // logout/redirect, not a banner.
      if (event.code === 1008) {
        forceLogout()
        return
      }
      // #823 catch-up redesign (BE-DESIGN.md §6.7, founder decision Q5): the
      // gateway closes with 4008 ("catch-up required") when this
      // connection's per-connection queue overflowed (§2.1) — the journal
      // still holds every frame; a fresh attach catches this connection
      // back up from its cursor, so 4008 is never a real failure. Reconnect
      // IMMEDIATELY: reset the backoff counters and open a new socket
      // synchronously, bypassing `_scheduleReconnect` entirely so
      // `onReconnectStateChange` never fires — that callback is exactly
      // what the phase-1 quiet UI (ConnectionStatus.tsx) keys off to show
      // "reconnecting…"/"unreachable", and this close must show nothing.
      if (event.code === 4008) {
        this.reconnectAttempts = 0
        this.slowRetryAttempts = 0
        this.inSlowPhase = false
        this._createSocket()
        return
      }
      this._scheduleReconnect()
    }
  }

  /**
   * Attempt a polite WebSocket close, but drive the disconnect path now rather
   * than waiting for the peer to complete the closing handshake.
   *
   * All handlers are detached first. That makes the synthetic close exactly
   * once: a late close/error/message from the dying socket cannot tear down a
   * replacement socket, schedule another reconnect, or deliver stale frames.
   */
  private _forceClose(code: number, reason: string): void {
    const socket = this.ws
    if (!socket || socket.readyState === WebSocket.CLOSED) return

    socket.onopen = null
    socket.onmessage = null
    socket.onerror = null
    socket.onclose = null

    let closeReason = reason
    try {
      socket.close(code, reason)
    } catch (err) {
      closeReason = `${reason} (close() threw)`
      console.warn(`[ws] close() threw during ${reason} force-close — synthesizing close`, err)
    }

    // Keep this guard even though the handlers above are detached: a custom
    // WebSocket implementation may still synchronously replace the socket from
    // inside close(). Never let an obsolete socket close a newer connection.
    if (this.ws !== socket) return
    this._handleClose({ code, reason: closeReason })
  }

  private _scheduleReconnect(): void {
    // ── Slow-phase exhausted → give up ────────────────────────────────────────
    if (this.inSlowPhase && this.slowRetryAttempts >= MAX_SLOW_ATTEMPTS) {
      // #823: the give-up case maps to the quiet `unreachable` state (with its
      // own retry affordance in ChatConnectionStatusLine), never an error
      // banner — do not call callbacks.onError here. onReconnectStateChange
      // is the only signal; deriveConnectionDisplay (ConnectionStatus.tsx)
      // treats reconnectPhase === 'gave_up' as terminal.
      this.callbacks.onReconnectStateChange?.('gave_up', this.slowRetryAttempts)
      return
    }

    // ── Fast-phase exhausted → transition to slow phase ───────────────────────
    if (!this.inSlowPhase && this.reconnectAttempts >= MAX_FAST_ATTEMPTS) {
      this.inSlowPhase = true
      this.slowRetryAttempts = 0
    }

    if (this.inSlowPhase) {
      this.slowRetryAttempts++
      this.callbacks.onReconnectStateChange?.('slow', this.slowRetryAttempts)
      this.reconnectTimer = setTimeout(() => {
        this._createSocket()
      }, SLOW_RETRY_DELAY_MS)
      return
    }

    // ── Fast phase: exponential backoff capped at MAX_FAST_DELAY_MS ───────────
    const delay = Math.min(Math.pow(2, this.reconnectAttempts) * 1000, MAX_FAST_DELAY_MS)
    this.reconnectAttempts++
    this.callbacks.onReconnectStateChange?.('reconnecting', this.reconnectAttempts)

    this.reconnectTimer = setTimeout(() => {
      this._createSocket()
    }, delay)
  }

  private _clearReconnectTimer(): void {
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
  }

  // Attach window-level listeners that trigger reconnect on
  // visibilitychange (tab re-focused after backgrounding) and online (network
  // recovered). Both fire a reconnect immediately if in disconnected state,
  // resetting the backoff counter so the next attempt is fast.
  private _attachWindowListeners(): void {
    if (this._onVisibilityChange) return // already attached

    this._onVisibilityChange = () => {
      if (
        document.visibilityState === 'visible' &&
        !this.intentionalClose &&
        this.ws === null
      ) {
        // Reset backoff — user is actively looking at the page. Schedule
        // through the existing reconnect timer with a short delay so the
        // disconnected banner is visible at least one render cycle even
        // when the new socket connects in <50ms (localhost / LAN). This
        // avoids the banner flicker that would otherwise be invisible.
        this.reconnectAttempts = 0
        this.slowRetryAttempts = 0
        this.inSlowPhase = false
        this._clearReconnectTimer()
        this.reconnectTimer = setTimeout(() => this._createSocket(), 250)
      }
    }

    this._onOnline = () => {
      if (!this.intentionalClose && this.ws === null) {
        // Network recovered — reset backoff and reconnect with the same
        // 250ms minimum delay as visibilitychange to keep the banner
        // observable on fast networks.
        this.reconnectAttempts = 0
        this.slowRetryAttempts = 0
        this.inSlowPhase = false
        this._clearReconnectTimer()
        this.reconnectTimer = setTimeout(() => this._createSocket(), 250)
      }
    }

    // The browser's WebSocket close handler does not always fire promptly when
    // the underlying network drops. Listen for the offline event, attempt a
    // polite close, and immediately drive the disconnect path ourselves.
    this._onOffline = () => {
      if (this.ws && this.ws.readyState !== WebSocket.CLOSED) {
        this._forceClose(1000, 'offline')
      }
    }

    document.addEventListener('visibilitychange', this._onVisibilityChange)
    window.addEventListener('online', this._onOnline)
    window.addEventListener('offline', this._onOffline)
  }

  private _detachWindowListeners(): void {
    if (this._onVisibilityChange) {
      document.removeEventListener('visibilitychange', this._onVisibilityChange)
      this._onVisibilityChange = null
    }
    if (this._onOnline) {
      window.removeEventListener('online', this._onOnline)
      this._onOnline = null
    }
    if (this._onOffline) {
      window.removeEventListener('offline', this._onOffline)
      this._onOffline = null
    }
  }

  private _startHeartbeat(): void {
    this._stopHeartbeat()
    // Send a ping every 30s to keep the connection alive through proxies and firewalls.
    // Fix 4 — ping-based liveness: if 2 consecutive pings elapse with no server frame
    // received in between, the connection is silently dead (e.g. NAT timeout, Chrome
    // background throttling dropped the OS-level TCP keepalive). Force-close the socket
    // so onclose fires and _scheduleReconnect takes over — this is far faster than
    // waiting for the OS-level TCP timeout (which can take minutes).
    this.heartbeatTimer = setInterval(() => {
      if (this.ws?.readyState === WebSocket.OPEN) {
        if (!this._receivedSinceLastPing) {
          this.missedPingCount++
          if (this.missedPingCount >= 2) {
            // No server frame in 60s — force close to trigger reconnect.
            console.warn(
              `[ws] ${this.missedPingCount} consecutive pings with no server response — forcing reconnect`
            )
            // 4000 is an application-defined close code in the RFC 6455
            // 3000-4999 range. 1006 (abnormal closure) is RESERVED — it may
            // only ever be *reported* by the browser, never passed to
            // WebSocket.close(). Do not wait for the closing handshake here:
            // this timeout exists precisely because the peer is unresponsive.
            this._forceClose(4000, 'ping timeout')
            return
          }
        } else {
          this.missedPingCount = 0
        }
        this._receivedSinceLastPing = false
        this.ws.send(JSON.stringify({ type: 'ping' }))
      }
    }, 30_000)
  }

  private _stopHeartbeat(): void {
    if (this.heartbeatTimer !== null) {
      clearInterval(this.heartbeatTimer)
      this.heartbeatTimer = null
    }
  }
}
