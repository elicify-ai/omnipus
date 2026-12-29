// #1604 second set — connection-event listener failure, storage failure while
// saving the outage report, and the crypto.randomUUID control.
//
// Expected values come from the task brief's RULE rows 3-5, never from the
// implementation. Real: WsConnection, the connection-event subscription, the
// outage reporter and the connection store. Doubles: the browser WebSocket,
// fetch and (in the control) a crypto object — all process edges.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { WsConnection, subscribeConnectionEvents } from './ws'
import { ConnectionOutageReport as ConnectionOutageReportSchema } from '@/lib/api/generated/schemas'

const REPORT_URL = '/client-events/connection-outage'
const T0 = Date.parse('2026-01-05T10:00:00.000Z')

const reporterModules = import.meta.glob<{ startConnectionOutageReporting?: () => () => void }>(
  './connection-outage-report.ts',
)

interface Report {
  report_id: string
  kind: string
  started_at: string
  last_confirmed_at: string
  ended_at: string
  reconnect_attempts: number
  page_reloaded: boolean
}
interface Post { body: Report; at: number }

let posts: Post[] = []
const openPages: Array<() => void> = []
let cryptoBefore: PropertyDescriptor | undefined
let realCrypto: Crypto

class FakeSocket {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSING = 2
  static readonly CLOSED = 3
  static instances: FakeSocket[] = []
  readyState = 0
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: ((event: { code: number; reason: string }) => void) | null = null
  onerror: (() => void) | null = null
  constructor() {
    FakeSocket.instances.push(this)
  }
  send(data: string) {
    if ((JSON.parse(data) as { type?: string }).type === 'ping') this.receive({ type: 'pong' })
  }
  close() {
    this.readyState = FakeSocket.CLOSED
  }
  open() {
    this.readyState = FakeSocket.OPEN
    this.onopen?.()
  }
  receive(frame: object) {
    this.onmessage?.({ data: JSON.stringify(frame) })
  }
  drop(code = 1006) {
    this.readyState = FakeSocket.CLOSED
    this.onclose?.({ code, reason: '' })
  }
}

const socket = () => FakeSocket.instances[FakeSocket.instances.length - 1] as FakeSocket
const settle = () => vi.advanceTimersByTimeAsync(0)

/** Loads the reporter and the real socket layer as a freshly opened page does. */
async function openPage() {
  vi.resetModules()
  const load = reporterModules['./connection-outage-report.ts']
  if (!load) {
    throw new Error('BLOCKED: the browser outage report is not implemented — required by notifications spec §14.4')
  }
  const reporter = await load()
  if (!reporter.startConnectionOutageReporting) {
    throw new Error('BLOCKED: the browser outage report is not implemented — required by notifications spec §14.4')
  }
  const { WsConnection: PageWsConnection } = await import('@/lib/ws')
  const { useConnectionStore } = await import('@/store/connection')
  const stop = reporter.startConnectionOutageReporting()
  const connection = new PageWsConnection({
    onConnected: () => useConnectionStore.getState().setConnected(true),
    onDisconnected: () => useConnectionStore.getState().recordDisconnect(null),
    onError: () => {},
    onReconnectStateChange: (phase, attempt) => useConnectionStore.getState().setReconnectState(phase, attempt),
  })
  connection.connect()
  let closed = false
  const close = () => {
    if (closed) return
    closed = true
    window.dispatchEvent(new Event('beforeunload'))
    window.dispatchEvent(new Event('pagehide'))
    stop()
    connection.disconnect()
  }
  openPages.push(close)
  return { connection, store: useConnectionStore, close }
}

/** The control environment: a crypto object that has randomUUID. */
function ensureRandomUuidCrypto(): void {
  if (typeof globalThis.crypto.randomUUID === 'function') return
  const getRandomValues = realCrypto.getRandomValues.bind(realCrypto)
  Object.defineProperty(globalThis, 'crypto', {
    value: {
      randomUUID: () => '2f0c7c5e-9d4a-4b8a-9f3e-6a1d2c3b4e5f',
      getRandomValues,
    },
    configurable: true,
    writable: true,
  })
}

beforeEach(() => {
  posts = []
  FakeSocket.instances = []
  realCrypto = globalThis.crypto
  cryptoBefore = Object.getOwnPropertyDescriptor(globalThis, 'crypto')
  vi.useFakeTimers()
  vi.setSystemTime(T0 - 60_000)
  sessionStorage.clear()
  document.cookie = 'csrf=test-token; path=/'
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = input instanceof Request ? input.url : String(input)
      if (url.includes(REPORT_URL)) {
        posts.push({ body: JSON.parse(String(init?.body)) as Report, at: Date.now() })
        return new Response(null, { status: 204 })
      }
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
    }),
  )
})

afterEach(() => {
  openPages.splice(0).forEach((close) => close())
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  if (cryptoBefore) Object.defineProperty(globalThis, 'crypto', cryptoBefore)
  else Reflect.deleteProperty(globalThis, 'crypto')
  sessionStorage.clear()
  document.cookie = 'csrf=; path=/; max-age=0'
  FakeSocket.instances = []
})

describe('#1604 connection listener failure, storage failure and control', () => {
  // RULE 3: A listener of connection events that throws: the listeners after it
  // still run, the reconnect happens, and the error is not swallowed (it
  // becomes visible as an uncaught error or through reportError).
  it('rule 3: a throwing connection-event listener lets later listeners run, reconnects, and surfaces the original error', () => {
    const reported: unknown[] = []
    vi.stubGlobal('reportError', (error: unknown) => { reported.push(error) })
    // The repair schedules the listener's original error in a microtask after
    // the notifier has finished. Capture callbacks at that scheduling boundary
    // and run them here, so the error is observed deterministically inside the
    // test as the exact object that was thrown (never left as an unhandled
    // error for the runner).
    const originalQueueMicrotask = globalThis.queueMicrotask
    const scheduled: VoidFunction[] = []
    globalThis.queueMicrotask = (callback: VoidFunction) => { scheduled.push(callback) }
    const conn = new WsConnection({
      onFrames: () => {},
      onConnected: () => {},
      onDisconnected: () => {},
      onError: () => {},
      onReconnectStateChange: () => {},
    })
    const seenAfter: string[] = []
    const boom = new Error('listener exploded')
    let offBoom: (() => void) | undefined
    let offAfter: (() => void) | undefined
    try {
      conn.connect()
      const first = FakeSocket.instances[0]
      first.open()
      // Subscribe after the initial open so the throw happens on the close event.
      offBoom = subscribeConnectionEvents(() => { throw boom })
      offAfter = subscribeConnectionEvents((event) => { seenAfter.push(event.type) })

      let closeError: unknown
      try {
        first.drop(1006)
      } catch (err) {
        closeError = err
      }
      const scheduledErrors: unknown[] = []
      for (const callback of scheduled) {
        try {
          callback()
        } catch (err) {
          scheduledErrors.push(err)
        }
      }
      const surfaced = [...reported, ...scheduledErrors]
      expect.soft(closeError, 'nothing is thrown out of the close handler').toBeUndefined()
      expect.soft(seenAfter, 'the listener after the throwing one still runs').toContain('close')
      expect.soft(surfaced, 'the listener error is surfaced exactly once').toHaveLength(1)
      expect.soft(surfaced[0], 'the surfaced error is exactly the original listener error').toBe(boom)

      let timerError: unknown
      try {
        vi.advanceTimersByTime(1000)
      } catch (err) {
        timerError = err
      }
      expect.soft(timerError, 'no error escapes the reconnect timer').toBeUndefined()
      expect.soft(FakeSocket.instances.length, 'the close still schedules a reconnect').toBeGreaterThan(1)
    } finally {
      globalThis.queueMicrotask = originalQueueMicrotask
      offBoom?.()
      offAfter?.()
      conn.disconnect()
    }
  })

  // RULE 4: Saving the outage report fails (localStorage or sessionStorage
  // throws): the reconnect still happens.
  it('rule 4: the reconnect still happens when saving the outage report throws', async () => {
    const originalSetItem = Storage.prototype.setItem
    const reportWrites: Array<{ key: string; value: string }> = []
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
      if (this === window.sessionStorage) {
        reportWrites.push({ key, value })
        throw new Error('session storage is full')
      }
      return originalSetItem.call(this, key, value)
    })
    const page = await openPage()
    const first = socket()
    first.open()
    await settle()
    expect(page.store.getState().isConnected, 'instrument: connected before the drop').toBe(true)
    reportWrites.length = 0

    vi.setSystemTime(T0)
    first.receive({ type: 'pong' })
    vi.setSystemTime(T0 + 1000)
    let closeError: unknown
    try {
      first.drop(1006)
    } catch (err) {
      closeError = err
    }
    expect.soft(closeError, 'the storage failure does not escape the close handler').toBeUndefined()
    expect.soft(reportWrites.length, 'saving the outage report was really attempted').toBeGreaterThan(0)
    expect.soft(
      reportWrites.some(({ key }) => key === 'omnipus_connection_outage_reports'),
      'the attempted write targeted the outage report storage key',
    ).toBe(true)
    const attemptedStates = reportWrites.map(({ value }) =>
      JSON.parse(value) as { active?: { report_id?: string } | null; pending?: unknown[] })
    expect.soft(
      attemptedStates.some((state) => typeof state.active?.report_id === 'string' && state.active.report_id.length === 36),
      'the attempted write stored the active outage report for this drop',
    ).toBe(true)

    await vi.advanceTimersByTimeAsync(1000)
    expect.soft(FakeSocket.instances.length, 'the reconnect still happens').toBeGreaterThan(1)
    const second = FakeSocket.instances[1]
    if (second) {
      vi.setSystemTime(T0 + 5000)
      second.open()
      await settle()
      expect.soft(page.store.getState().isConnected, 'connected again after the reconnect').toBe(true)
    }
  })

  // RULE 5 (control): with crypto.randomUUID everything as today ...
  it('rule 5 (control): with crypto.randomUUID an outage still sends one contract-valid report', async () => {
    ensureRandomUuidCrypto()
    expect(typeof globalThis.crypto.randomUUID, 'instrument: control has crypto.randomUUID').toBe('function')
    expect(typeof globalThis.crypto.getRandomValues, 'instrument: control has crypto.getRandomValues').toBe('function')
    await openPage()
    const first = socket()
    first.open()
    await settle()
    vi.setSystemTime(T0)
    first.receive({ type: 'pong' })
    vi.setSystemTime(T0 + 1000)
    first.drop(1006)
    await vi.advanceTimersByTimeAsync(1000)
    expect.soft(FakeSocket.instances.length, 'reconnected').toBe(2)
    const second = FakeSocket.instances[1]
    if (second) {
      vi.setSystemTime(T0 + 5000)
      second.open()
      await settle()
    }
    expect.soft(posts.map((post) => post.body), 'one report was sent after the outage').toHaveLength(1)
    if (posts.length > 0) {
      const parsed = ConnectionOutageReportSchema.safeParse(posts[0].body)
      expect.soft(parsed.success, 'the report matches the generated contract schema').toBe(true)
      expect.soft(posts[0].body.report_id, 'the report_id is 36 characters').toHaveLength(36)
    }
  })

  // RULE 5 (control): ... an intentional close does not reconnect and creates
  // no report.
  it('rule 5 (control): an intentional close does not reconnect and creates no report', async () => {
    ensureRandomUuidCrypto()
    const page = await openPage()
    const first = socket()
    first.open()
    await settle()
    expect(page.store.getState().isConnected, 'instrument: connected before the intentional close').toBe(true)

    page.connection.disconnect()
    await vi.advanceTimersByTimeAsync(60_000)

    expect.soft(FakeSocket.instances.length, 'no replacement socket after an intentional close').toBe(1)
    expect.soft(posts, 'no outage report was created or sent').toHaveLength(0)
    const raw = sessionStorage.getItem('omnipus_connection_outage_reports')
    const stored = raw === null
      ? { active: null, pending: [] }
      : JSON.parse(raw) as { active: unknown; pending: unknown[] }
    expect.soft(stored.active, 'no active outage record').toBeNull()
    expect.soft(stored.pending, 'no pending report').toEqual([])
  })
})
