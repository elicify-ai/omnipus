// connection-outage-report.ts — notifications spec §14.4 (R-LOG-3): after a
// lost live connection comes back, this tab tells the server, after the fact,
// that it was cut off. The server writes one WARN "client connection outage"
// line; nothing is shown to the user.
//
// One state machine per tab, kept in this tab's session storage under
// `omnipus_connection_outage_reports` (team lead OK, G3, 4 Dec 12:2xZ):
// session storage lives as long as the tab, survives a reload and is gone
// when the tab closes — the spec's "dropped when the tab closes".
//
// 1. First unexpected close (not a page unload, not a sign-out 1008, not the
//    server's catch-up 4008): record the outage as the ACTIVE record.
// 2. Each reconnect attempt counts; a reload during the outage sets
//    page_reloaded and keeps the record.
// 3. Next successful connect: the record gets ended_at and moves to the
//    PENDING queue (at most 5; beyond 5 the oldest is dropped and a console
//    line names it) and is sent.
// 4. Retry while connected: 5 s, 30 s, 2 min, then every 10 min. Dropped on
//    204, on 400 (console line), or once older than 24 h. A 429 waits for its
//    Retry-After.
//
// Loss boundary (stated in the spec): a tab closed before it reconnects or
// before its report is accepted reports nothing. Best effort, not
// exactly-once.

import type { ConnectionOutageReport } from '@/lib/api/generated/openapi-types'
import { request } from '@/lib/api/http'
import { isApiError } from '@/lib/api-error'
import { subscribeConnectionEvents, type ConnectionEvent } from '@/lib/ws'
import { useConnectionStore } from '@/store/connection'

export const OUTAGE_STORAGE_KEY = 'omnipus_connection_outage_reports'
export const MAX_PENDING_REPORTS = 5
export const REPORT_MAX_AGE_MS = 24 * 60 * 60 * 1000
/** Retry delays while connected: 5 s, 30 s, 2 min, then every 10 min. */
export const RETRY_DELAYS_MS: readonly number[] = [5_000, 30_000, 120_000, 600_000]

// Close codes that are not an outage: a sign-out (1008 routes to
// forceLogout) and the server's catch-up request (4008 reconnects at once).
const NOT_AN_OUTAGE_CLOSE_CODES: ReadonlySet<number> = new Set([1008, 4008])

/** The record of an outage still in progress. */
type ActiveOutage = Omit<ConnectionOutageReport, 'ended_at'> // not-wire-format: the in-progress half of the generated ConnectionOutageReport

/** A finished report waiting to be accepted. */
interface PendingOutage { // not-wire-format: tab-local queue entry wrapping the generated ConnectionOutageReport
  report: ConnectionOutageReport
  /** Client-clock ms when the report was queued (the 24 h limit). */
  queuedAt: number
  /** Failed sends so far (picks the next retry delay). */
  failures: number
}

interface OutageState { // not-wire-format: this tab's session-storage value
  active: ActiveOutage | null
  pending: PendingOutage[]
}

function emptyState(): OutageState {
  return { active: null, pending: [] }
}

function readState(): OutageState {
  let raw: string | null
  try {
    raw = sessionStorage.getItem(OUTAGE_STORAGE_KEY)
  } catch (err) {
    console.warn('[outage-report] session storage is not readable; reports from this tab are kept in memory only', err)
    return memoryState
  }
  if (raw === null) return emptyState()
  try {
    const parsed = JSON.parse(raw) as Partial<OutageState>
    return {
      active: parsed.active ?? null,
      pending: Array.isArray(parsed.pending) ? parsed.pending : [],
    }
  } catch (err) {
    console.warn('[outage-report] the stored outage reports could not be read and were discarded', err)
    return emptyState()
  }
}

// Fallback when session storage throws (private mode quota, disabled storage).
let memoryState: OutageState = emptyState()

function writeState(state: OutageState): void {
  memoryState = state
  try {
    if (state.active === null && state.pending.length === 0) sessionStorage.removeItem(OUTAGE_STORAGE_KEY)
    else sessionStorage.setItem(OUTAGE_STORAGE_KEY, JSON.stringify(state))
  } catch (err) {
    console.warn('[outage-report] session storage is not writable; reports from this tab are kept in memory only', err)
  }
}

function iso(ms: number): string {
  return new Date(ms).toISOString()
}

function newReportId(): string {
  return crypto.randomUUID()
}

/** Drops reports older than 24 h; returns the kept ones. */
function dropExpired(pending: PendingOutage[], now: number): PendingOutage[] {
  return pending.filter((item) => {
    const keep = now - item.queuedAt < REPORT_MAX_AGE_MS
    if (!keep) console.warn(`[outage-report] report ${item.report.report_id} dropped: not accepted within 24 h`)
    return keep
  })
}

/** Adds `report` to the queue, dropping the oldest beyond five. */
export function enqueueReport(pending: PendingOutage[], report: ConnectionOutageReport, now: number): PendingOutage[] {
  const next = [...pending, { report, queuedAt: now, failures: 0 }]
  while (next.length > MAX_PENDING_REPORTS) {
    const dropped = next.shift()!
    console.warn(`[outage-report] report ${dropped.report.report_id} dropped: more than ${MAX_PENDING_REPORTS} reports were waiting`)
  }
  return next
}

/** The wait before retry number `failures` (1-based). */
export function retryDelayMs(failures: number): number {
  return RETRY_DELAYS_MS[Math.min(Math.max(failures, 1), RETRY_DELAYS_MS.length) - 1]
}

let sendTimer: ReturnType<typeof setTimeout> | null = null
let sending = false

function scheduleSend(delayMs: number): void {
  if (sendTimer !== null) clearTimeout(sendTimer)
  sendTimer = setTimeout(() => {
    sendTimer = null
    void sendPending()
  }, delayMs)
}

function stopSending(): void {
  if (sendTimer !== null) clearTimeout(sendTimer)
  sendTimer = null
}

/** Sends the waiting reports in order while connected. */
async function sendPending(): Promise<void> {
  if (sending) return
  sending = true
  try {
    let state = readState()
    state = { ...state, pending: dropExpired(state.pending, Date.now()) }
    writeState(state)
    while (state.pending.length > 0) {
      if (!useConnectionStore.getState().isConnected) return // resumed on the next connect
      const item = state.pending[0]
      try {
        await request<void>('/client-events/connection-outage', { method: 'POST', body: JSON.stringify(item.report) })
      } catch (err) {
        state = readState()
        if (isApiError(err) && err.status === 400) {
          console.warn(`[outage-report] report ${item.report.report_id} refused by the server (400) and dropped`, err)
          state = { ...state, pending: state.pending.filter((p) => p.report.report_id !== item.report.report_id) }
          writeState(state)
          continue
        }
        const failures = item.failures + 1
        state = {
          ...state,
          pending: state.pending.map((p) => (p.report.report_id === item.report.report_id ? { ...p, failures } : p)),
        }
        writeState(state)
        const waitMs = isApiError(err) && err.status === 429 && typeof err.retryAfterMs === 'number' && err.retryAfterMs > 0
          ? err.retryAfterMs
          : retryDelayMs(failures)
        console.warn(`[outage-report] report ${item.report.report_id} not accepted yet; next try in ${Math.round(waitMs / 1000)} s`, err)
        scheduleSend(waitMs)
        return
      }
      // 204: accepted (a repeat of an id the server already has is a 204 too).
      state = readState()
      state = { ...state, pending: state.pending.filter((p) => p.report.report_id !== item.report.report_id) }
      writeState(state)
    }
  } finally {
    sending = false
  }
}

/** Step 1: the first unexpected close starts the active record. */
function onUnexpectedClose(event: ConnectionEvent, unloading: boolean): void {
  if (unloading) return
  if (event.code !== undefined && NOT_AN_OUTAGE_CLOSE_CODES.has(event.code)) return
  const state = readState()
  if (state.active !== null) return // a later close of the same outage
  const now = Date.now()
  const lastConfirmed = event.connection.lastReceivedAt ?? now
  writeState({
    ...state,
    active: {
      report_id: newReportId(),
      kind: typeof navigator !== 'undefined' && navigator.onLine === false ? 'offline' : 'server_unreachable',
      started_at: iso(now),
      last_confirmed_at: iso(Math.min(lastConfirmed, now)),
      reconnect_attempts: 0,
      page_reloaded: false,
    },
  })
}

/** Step 3: the connection is back — finish the record, queue it, send. */
function onConnected(): void {
  const state = readState()
  const now = Date.now()
  let pending = dropExpired(state.pending, now)
  if (state.active !== null) {
    pending = enqueueReport(pending, { ...state.active, ended_at: iso(now) }, now)
  }
  writeState({ active: null, pending })
  if (pending.length > 0) {
    stopSending()
    void sendPending()
  }
}

/** Step 2: one more reconnect attempt while the outage lasts. */
function onReconnectAttempt(): void {
  const state = readState()
  if (state.active === null) return
  writeState({ ...state, active: { ...state.active, reconnect_attempts: state.active.reconnect_attempts + 1 } })
}

/**
 * Starts the reporter for this tab; returns its stop function. Called once
 * by the WebSocket lifecycle (OmnipusRuntimeProvider.tsx::WsLifecycle).
 */
export function startConnectionOutageReporting(): () => void {
  // A reload during an outage keeps the record and marks it (step 2).
  const initial = readState()
  if (initial.active !== null && !initial.active.page_reloaded) {
    writeState({ ...initial, active: { ...initial.active, page_reloaded: true } })
  }

  let unloading = false
  const onPageHide = () => { unloading = true }
  const onPageShow = () => { unloading = false }
  window.addEventListener('pagehide', onPageHide)
  window.addEventListener('pageshow', onPageShow)

  const offEvents = subscribeConnectionEvents((event) => {
    if (event.type === 'close') onUnexpectedClose(event, unloading)
    else if (event.type === 'open') onConnected()
  })

  let lastAttempt = useConnectionStore.getState().reconnectAttempt
  const offStore = useConnectionStore.subscribe((state) => {
    if (state.reconnectPhase !== null && state.reconnectAttempt > 0 && state.reconnectAttempt !== lastAttempt) {
      onReconnectAttempt()
    }
    lastAttempt = state.reconnectAttempt
  })

  return () => {
    offEvents()
    offStore()
    stopSending()
    window.removeEventListener('pagehide', onPageHide)
    window.removeEventListener('pageshow', onPageShow)
  }
}
