// Notifications spec §14.4 (the browser↔server outage report), dataset
// DS-OUT-CLIENT and scenarios S-81, S-112, S-113, S-114 and S-115. Test plan T-41.
//
// The reporter runs against the real socket layer. Only the network is faked: a
// scripted WebSocket and `fetch`. A page reload is a fresh module graph that keeps
// the tab's session storage.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const REPORT_URL = '/client-events/connection-outage'
const FIELDS = ['ended_at', 'kind', 'last_confirmed_at', 'page_reloaded', 'reconnect_attempts', 'report_id', 'started_at']
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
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
interface Post {
  body: Report
  at: number
}
type Answer = () => Promise<Response>

const ok: Answer = async () => new Response(null, { status: 204 })
const lost: Answer = async () => {
  throw new TypeError('network error')
}
const neverAnswered: Answer = () => new Promise<Response>(() => {})
const tooMany: Answer = async () =>
  new Response(JSON.stringify({ error: 'rate limit exceeded' }), {
    status: 429,
    headers: { 'Content-Type': 'application/json', 'Retry-After': '30' },
  })
const invalid: Answer = async () =>
  new Response(JSON.stringify({ error: 'invalid_outage_report' }), {
    status: 400,
    headers: { 'Content-Type': 'application/json' },
  })

let posts: Post[] = []
let answers: Answer[] = []
let fallbackAnswer: Answer = ok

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
    // A live server answers the heartbeat, so the link only drops when a test drops it.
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
const wait = (ms: number) => vi.advanceTimersByTimeAsync(ms)

const openPages: Array<() => void> = []

/** The events a browser fires when a tab is closed or reloaded. */
function leavePage() {
  window.dispatchEvent(new Event('beforeunload'))
  window.dispatchEvent(new Event('pagehide'))
}

/** Loads the app's connection code as a freshly opened page does. */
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
  const { WsConnection, subscribeConnectionEvents } = (await import('@/lib/ws')) as unknown as {
    WsConnection: typeof import('@/lib/ws').WsConnection
    subscribeConnectionEvents: (listener: (event: { type: string }) => void) => () => void
  }
  const { useConnectionStore } = await import('@/store/connection')
  // PROBE ONLY: mark the store connected before the reporter hears 'open', to
  // test whether the reporter's send check runs before the app's callback.
  const offProbe = subscribeConnectionEvents((event) => {
    if (event.type === 'open') useConnectionStore.getState().setConnected(true)
  })
  openPages.push(offProbe)
  const stop = reporter.startConnectionOutageReporting()
  // The same store wiring as the application's socket lifecycle.
  const connection = new WsConnection({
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
    leavePage()
    stop()
    connection.disconnect()
  }
  openPages.push(close)
  return { close }
}

/** Waits for the next reconnection attempt's socket. */
async function nextSocket() {
  const before = FakeSocket.instances.length
  for (let step = 0; step < 1200 && FakeSocket.instances.length === before; step += 1) await wait(100)
  expect(FakeSocket.instances.length, 'the page tries to reconnect').toBeGreaterThan(before)
}

/** Connect, hear from the server, lose it at `lostAt` and get it back at `backAt`. */
async function outage({ heardAt, lostAt, backAt }: { heardAt: number; lostAt: number; backAt: number }) {
  vi.setSystemTime(heardAt)
  socket().receive({ type: 'pong' })
  vi.setSystemTime(lostAt)
  socket().drop()
  await nextSocket()
  vi.setSystemTime(backAt)
  socket().open()
  await settle()
}

beforeEach(() => {
  posts = []
  answers = []
  fallbackAnswer = ok
  FakeSocket.instances = []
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
        return (answers.shift() ?? fallbackAnswer)()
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
  sessionStorage.clear()
  document.cookie = 'csrf=; path=/; max-age=0'
})

async function connectedPage() {
  const page = await openPage()
  socket().open()
  await settle()
  return page
}

const ms = (value: string) => Date.parse(value)

describe('one outage, one report', () => {
  it('sends one report once the server is back and then forgets it (row 1, S-81)', async () => {
    await connectedPage()

    await outage({ heardAt: T0, lostAt: T0 + 1000, backAt: T0 + 41_000 })

    expect(posts).toHaveLength(1)
    const report = posts[0].body
    expect(Object.keys(report).sort()).toEqual(FIELDS)
    expect(report.report_id).toMatch(UUID)
    expect(report.kind).toBe('server_unreachable')
    expect(ms(report.started_at)).toBe(T0 + 1000)
    expect(ms(report.last_confirmed_at)).toBe(T0)
    expect(ms(report.ended_at)).toBe(T0 + 41_000)
    expect(report.reconnect_attempts).toBeGreaterThanOrEqual(1)
    expect(report.page_reloaded).toBe(false)
    await wait(60 * 60 * 1000)
    expect(posts, 'an accepted report is not sent again').toHaveLength(1)
  })

  it('keeps the time of the last contact when the laptop slept (S-113)', async () => {
    await connectedPage()
    const lastContact = Date.parse('2026-01-05T22:00:00.000Z')
    const noticed = Date.parse('2026-01-06T07:00:00.000Z')

    await outage({ heardAt: lastContact, lostAt: noticed, backAt: noticed + 10_000 })

    expect(posts).toHaveLength(1)
    expect(ms(posts[0].body.last_confirmed_at)).toBe(lastContact)
    expect(ms(posts[0].body.started_at)).toBe(noticed)
    expect(ms(posts[0].body.ended_at)).toBe(noticed + 10_000)
  })

  it('names an outage while the browser is offline (row 9)', async () => {
    await connectedPage()
    vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(false)

    await outage({ heardAt: T0, lostAt: T0 + 1000, backAt: T0 + 5000 })

    expect(posts.map((post) => post.body.kind)).toEqual(['offline'])
  })

  it('writes no record when the tab is closing (row 8)', async () => {
    const page = await connectedPage()

    leavePage()
    socket().drop(1001)
    page.close()
    await connectedPage()
    await wait(60_000)

    expect(posts).toHaveLength(0)
  })

  it('does not count the catch-up close the server asks for', async () => {
    await connectedPage()

    socket().drop(4008)
    await settle()
    socket().open()
    await wait(60_000)

    expect(posts).toHaveLength(0)
  })
})

describe('a reload keeps the report', () => {
  it('marks a reload during the outage and sends one report (row 2, S-114)', async () => {
    const page = await connectedPage()
    vi.setSystemTime(T0)
    socket().receive({ type: 'pong' })
    vi.setSystemTime(T0 + 1000)
    socket().drop()
    page.close()
    vi.setSystemTime(T0 + 3000)

    await connectedPage()

    expect(posts).toHaveLength(1)
    expect(posts[0].body.page_reloaded).toBe(true)
    expect(ms(posts[0].body.started_at)).toBe(T0 + 1000)
  })

  it('sends the same report again when the page reloads before the answer (row 10, S-114)', async () => {
    const page = await connectedPage()
    answers = [neverAnswered]
    await outage({ heardAt: T0, lostAt: T0 + 1000, backAt: T0 + 5000 })
    expect(posts).toHaveLength(1)
    page.close()

    await connectedPage()

    expect(posts).toHaveLength(2)
    expect(posts[1].body.report_id).toBe(posts[0].body.report_id)
    await wait(60 * 60 * 1000)
    expect(posts, 'the accepted copy ends the report').toHaveLength(2)
  })
})

describe('sending and retrying (§14.4 client rule 4)', () => {
  const lostReport = async () => {
    await connectedPage()
    await outage({ heardAt: T0, lostAt: T0 + 1000, backAt: T0 + 5000 })
    expect(posts).toHaveLength(1)
  }

  it('sends the same report again after 5 s when the answer is lost (row 3, S-112)', async () => {
    answers = [lost]
    await lostReport()

    await wait(4999)
    expect(posts).toHaveLength(1)
    await wait(1)
    expect(posts).toHaveLength(2)
    expect(posts[1].body.report_id).toBe(posts[0].body.report_id)
    await wait(60 * 60 * 1000)
    expect(posts).toHaveLength(2)
  })

  it('backs off after 5 s, 30 s, 2 min and then every 10 min', async () => {
    fallbackAnswer = lost
    await lostReport()

    await wait(60 * 60 * 1000 - 1)

    const gaps = posts.slice(1).map((post, index) => post.at - (posts[index] as Post).at)
    expect(gaps.slice(0, 3)).toEqual([5000, 30_000, 120_000])
    expect(gaps.slice(3).every((gap) => gap === 600_000), `later gaps: ${gaps.slice(3).join(', ')}`).toBe(true)
    expect(gaps.length).toBeGreaterThan(6)
  })

  it('waits as long as Retry-After says on 429 (row 4, S-115)', async () => {
    answers = [tooMany]
    await lostReport()

    await wait(29_999)
    expect(posts).toHaveLength(1)
    await wait(1)
    expect(posts).toHaveLength(2)
  })

  it('drops a report the server calls invalid and says so in the console (row 5, S-82)', async () => {
    const said: string[] = []
    for (const method of ['log', 'info', 'warn', 'error'] as const) {
      vi.spyOn(console, method).mockImplementation((...values: unknown[]) => {
        said.push(values.map(String).join(' '))
      })
    }
    answers = [invalid]
    await lostReport()

    await wait(60 * 60 * 1000)

    expect(posts).toHaveLength(1)
    expect(said.some((line) => /outage/i.test(line)), `console: ${said.join(' | ')}`).toBe(true)
  })

  it('keeps the newest five reports and names the one it drops (row 6)', async () => {
    const said: string[] = []
    for (const method of ['log', 'info', 'warn', 'error'] as const) {
      vi.spyOn(console, method).mockImplementation((...values: unknown[]) => {
        said.push(values.map(String).join(' '))
      })
    }
    fallbackAnswer = lost
    await connectedPage()
    for (let outageNumber = 0; outageNumber < 6; outageNumber += 1) {
      const start = T0 + outageNumber * 60_000
      await outage({ heardAt: start, lostAt: start + 1000, backAt: start + 5000 })
    }
    const oldest = posts[0].body.report_id
    const failed = posts.length
    fallbackAnswer = ok

    await wait(60 * 60 * 1000)

    const delivered = new Set(posts.slice(failed).map((post) => post.body.report_id))
    expect(delivered.size).toBe(5)
    expect(delivered.has(oldest)).toBe(false)
    expect(said.some((line) => line.includes(oldest)), `console: ${said.join(' | ')}`).toBe(true)
  })

  it('gives up on a report older than 24 hours (row 7)', async () => {
    fallbackAnswer = lost
    await lostReport()

    await wait(24 * 60 * 60 * 1000 + 10 * 60 * 1000)
    const sent = posts.length
    await wait(2 * 60 * 60 * 1000)

    expect(sent, 'it was retried during the day').toBeGreaterThan(10)
    expect(posts).toHaveLength(sent)
  })
})
