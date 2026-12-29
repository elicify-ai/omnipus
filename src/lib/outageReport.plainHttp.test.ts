// #1604 second set — the outage report on an Omnipus served over plain http
// (not localhost), where the browser has crypto.getRandomValues but no
// crypto.randomUUID.
//
// Expected values come from the task brief's RULE rows 1-2, never from the
// implementation. Real: the outage reporter, WsConnection, the connection store
// and the generated contract schema. Doubles: the browser WebSocket, fetch and
// the crypto object (set at the process edge), plus fake timers.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { ConnectionOutageReport as ConnectionOutageReportSchema } from '@/lib/api/generated/schemas'

const REPORT_URL = '/client-events/connection-outage'
const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i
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
const savedCryptoDescriptor = (): PropertyDescriptor | undefined =>
  Object.getOwnPropertyDescriptor(globalThis, 'crypto')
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

/** The plain-http browser stand-in: getRandomValues exists, randomUUID absent. */
function usePlainHttpCrypto(): void {
  const getRandomValues = realCrypto.getRandomValues.bind(realCrypto)
  Object.defineProperty(globalThis, 'crypto', {
    value: { getRandomValues },
    configurable: true,
    writable: true,
  })
}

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
  const { WsConnection } = await import('@/lib/ws')
  const { useConnectionStore } = await import('@/store/connection')
  const frames: ServerFrame[] = []
  const stop = reporter.startConnectionOutageReporting()
  const connection = new WsConnection({
    onFrames: (batch) => { frames.push(...batch) },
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
  return { connection, store: useConnectionStore, frames, close }
}

beforeEach(() => {
  posts = []
  FakeSocket.instances = []
  realCrypto = globalThis.crypto
  cryptoBefore = savedCryptoDescriptor()
  vi.useFakeTimers()
  vi.setSystemTime(T0 - 60_000)
  sessionStorage.clear()
  document.cookie = 'csrf=test-token; path=/'
  vi.stubGlobal('WebSocket', FakeSocket)
  // Deterministic batch flush: the real WsConnection calls onFrames after rAF.
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => { callback(0); return 1 })
  vi.stubGlobal('cancelAnimationFrame', () => {})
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
})

function assertPlainHttpCrypto(): void {
  expect(
    typeof (globalThis.crypto as { randomUUID?: unknown }).randomUUID,
    'instrument: the browser stand-in has no crypto.randomUUID',
  ).toBe('undefined')
  expect(typeof globalThis.crypto.getRandomValues, 'instrument: the stand-in has crypto.getRandomValues').toBe('function')
}

describe('#1604 plain-http outage report', () => {
  // RULE 1: Without crypto.randomUUID, with crypto.getRandomValues: the
  // connection drops; the page reports itself as disconnected, reconnects by
  // itself, and a live frame after the reconnect is delivered without a
  // reload. No error is thrown out of the close handler. The real missed
  // answer recovered by the return attachment is covered in
  // src/components/chat/OmnipusRuntimeProvider.plainHttpReturn.test.tsx.
  it('rule 1: the drop stays clean, reports disconnected, reconnects, and a live frame after reconnect is delivered', async () => {
    usePlainHttpCrypto()
    assertPlainHttpCrypto()
    const page = await openPage()
    const first = socket()
    first.open()
    await settle()
    expect(page.store.getState().isConnected, 'instrument: connected before the drop').toBe(true)

    let closeError: unknown
    try {
      vi.setSystemTime(T0)
      first.receive({ type: 'pong' })
      vi.setSystemTime(T0 + 1000)
      first.drop(1006)
    } catch (err) {
      closeError = err
    }
    expect.soft(closeError, 'no error is thrown out of the close handler').toBeUndefined()
    expect.soft(page.store.getState().isConnected, 'the page reports itself disconnected').toBe(false)

    // First reconnect backoff is 1 s.
    await vi.advanceTimersByTimeAsync(1000)
    expect.soft(FakeSocket.instances.length, 'the client reconnects by itself').toBe(2)
    const second = FakeSocket.instances[1]
    if (second) {
      vi.setSystemTime(T0 + 5000)
      second.open()
      await settle()
      expect.soft(page.store.getState().isConnected, 'connected again after the reconnect').toBe(true)
      page.frames.length = 0
      second.receive({ type: 'token', session_id: 'plain-http-session', content: 'missed while away' })
      await vi.advanceTimersByTimeAsync(50)
      const delivered = page.frames.map((frame) => JSON.stringify(frame))
      expect.soft(
        delivered.some((frame) => frame.includes('missed while away')),
        'a live frame after the reconnect is delivered without a reload',
      ).toBe(true)
    }
  })

  // RULE 2: The report sent afterwards has a report_id that is a valid UUID of
  // version 4 (36 characters; checked with the generated contract schema), and
  // two outages have different ids.
  it('rule 2: reports sent after plain-http outages carry contract-valid UUID v4 ids, distinct per outage', async () => {
    usePlainHttpCrypto()
    assertPlainHttpCrypto()
    await openPage()
    const first = socket()
    first.open()
    await settle()
    vi.setSystemTime(T0)
    first.receive({ type: 'pong' })

    // Outage 1.
    vi.setSystemTime(T0 + 1000)
    let dropError: unknown
    try { first.drop(1006) } catch (err) { dropError = err }
    expect.soft(dropError, 'outage 1: no error escapes the close handler').toBeUndefined()
    await vi.advanceTimersByTimeAsync(1000)
    expect.soft(FakeSocket.instances.length, 'outage 1: reconnected').toBe(2)
    const second = FakeSocket.instances[1]
    if (second) {
      vi.setSystemTime(T0 + 5000)
      second.open()
      await settle()
      second.receive({ type: 'pong' })

      // Outage 2 on the same page.
      vi.setSystemTime(T0 + 61_000)
      second.drop(1006)
      await vi.advanceTimersByTimeAsync(1000)
      expect.soft(FakeSocket.instances.length, 'outage 2: reconnected').toBe(3)
      const third = FakeSocket.instances[2]
      if (third) {
        vi.setSystemTime(T0 + 65_000)
        third.open()
        await settle()
      }
    }

    expect.soft(posts.map((post) => post.body), 'one report per outage').toHaveLength(2)
    for (const [index, post] of posts.entries()) {
      const parsed = ConnectionOutageReportSchema.safeParse(post.body)
      expect.soft(
        parsed.success,
        `report ${index + 1} matches the generated contract schema: ${parsed.success ? '' : JSON.stringify(parsed.error.issues)}`,
      ).toBe(true)
      expect.soft(post.body.report_id, `report ${index + 1}: 36 characters`).toHaveLength(36)
      expect.soft(post.body.report_id, `report ${index + 1}: a valid UUID of version 4`).toMatch(UUID_V4)
    }
    if (posts.length === 2) {
      expect.soft(posts[0].body.report_id, 'two outages have different ids').not.toBe(posts[1].body.report_id)
    }
  })
})
