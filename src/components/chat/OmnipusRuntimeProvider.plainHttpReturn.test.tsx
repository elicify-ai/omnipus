// #1604 second set — RULE 1, real missed answer over plain http.
//
// Expected values come from the task brief's RULE row 1 and the server's real
// attach reply order (pkg/gateway/history_page_websocket.go:sendPreparedHistorySnapshot):
// session_snapshot -> session_state -> replay_message frames -> diagnostic done
// -> catch_up_complete. The missed answer exists only on the server while the
// page is disconnected and is handed over only in the reply to the real return
// attachment sent by OmnipusRuntimeProvider.tsx::reattachActiveSession.
//
// Real: WsConnection over a stand-in browser WebSocket, the real
// reattachActiveSession, the real chat/session/connection stores and the
// outage reporter. Doubles: only the browser WebSocket, fetch, rAF/timers and
// the crypto object (plain-http stand-in), all process edges.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ServerFrame, SessionStateFrame } from '@/lib/api/generated/asyncapi-types'
import {
  SID, STAMP, entry, expectValidFrame, expectValidPage, page, replay, snapshot,
} from '../../../tests/chat-history-paging/fixtures'

const REPORT_URL = '/client-events/connection-outage'
const T0 = Date.parse('2026-01-05T10:00:00.000Z')
const BOOT = 'plain-http-return-boot'

const QUESTION = 'Plain-http question before the drop'
const MISSED_ANSWER = 'Answer that came into being while the plain-http page was disconnected'

const question = entry(1, { id: 'plain-http-question', role: 'user', content: QUESTION })
const missedAnswer = entry(2, {
  id: 'plain-http-missed-answer', role: 'assistant', content: MISSED_ANSWER,
  turn_id: 'plain-http-missed-turn',
})

interface Report {
  report_id: string
  kind: string
  started_at: string
  last_confirmed_at: string
  ended_at: string
  reconnect_attempts: number
  page_reloaded: boolean
}

interface AttachFrame {
  socket: FakeSocket
  frame: Record<string, unknown>
}

let posts: Report[] = []
let attachFrames: AttachFrame[] = []
let pendingReplies: ServerFrame[] = []
let answerExists = false
const openPages: Array<() => void> = []
let rafId = 0
const rafCallbacks = new Map<number, FrameRequestCallback>()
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
    const frame = JSON.parse(data) as Record<string, unknown>
    if (frame.type === 'ping') {
      this.receive({ type: 'pong' })
      return
    }
    handleClientFrame(this, frame)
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

function flushFrames(): void {
  const callbacks = [...rafCallbacks.values()]
  rafCallbacks.clear()
  for (const callback of callbacks) callback(0)
}

function serverReply(withAnswer: boolean): ServerFrame[] {
  const rows = withAnswer ? [question, missedAnswer] : [question]
  const selected = page(rows, { sessionId: SID, rows: rows.length })
  expectValidPage(selected, rows.map((row) => row.history_position!), rows.length)
  const cut = withAnswer ? 200 : 100
  const state: SessionStateFrame = {
    type: 'session_state', session_id: SID, user_id: 'plain-http-return-reader',
    pending_approvals: [], emitted_at: STAMP, boot_id: BOOT,
    history_state: { status: 'available' },
  }
  const frames: ServerFrame[] = [
    { ...snapshot(selected), boot_id: BOOT, seq: cut },
    state,
    ...rows.map((row) => replay(row, SID)),
    { type: 'done', session_id: SID, stats: { frames_emitted: rows.length } },
    { type: 'catch_up_complete', session_id: SID, boot_id: BOOT, seq: cut, mode: 'snapshot' },
  ]
  for (const frame of frames) expectValidFrame(frame)
  return frames
}

function handleClientFrame(socket: FakeSocket, frame: Record<string, unknown>): void {
  if (frame.type !== 'attach_session' || frame.session_id !== SID) return
  attachFrames.push({ socket, frame })
  pendingReplies.push(...serverReply(answerExists))
}

function deliverPendingReplies(target: FakeSocket): void {
  const frames = pendingReplies.splice(0)
  for (const frame of frames) target.receive(frame)
  flushFrames()
}

/** The plain-http browser stand-in: getRandomValues exists, randomUUID absent. */
function usePlainHttpCrypto(): void {
  const getRandomValues = realCrypto.getRandomValues.bind(realCrypto)
  Object.defineProperty(globalThis, 'crypto', {
    value: { getRandomValues },
    configurable: true,
    writable: true,
  })
}

async function openPage() {
  vi.resetModules()
  const { startConnectionOutageReporting } = await import('@/lib/connection-outage-report')
  const { WsConnection: PageWsConnection } = await import('@/lib/ws')
  const { useConnectionStore } = await import('@/store/connection')
  const { useSessionStore } = await import('@/store/session')
  const { useChatStore, getMessages } = await import('@/store/chat')
  const { reattachActiveSession } = await import('@/components/chat/OmnipusRuntimeProvider')
  const stop = startConnectionOutageReporting()
  useSessionStore.getState().setActiveSession(SID, 'mia')
  let connection: InstanceType<typeof PageWsConnection> | undefined
  const frames: ServerFrame[] = []
  const chatRows = () => {
    const bucket = useChatStore.getState().sessionsById[SID]
    return bucket ? getMessages(bucket) : []
  }
  connection = new PageWsConnection({
    onFrames: (batch) => {
      frames.push(...batch)
      for (const frame of batch) useChatStore.getState().handleFrame(frame)
    },
    onConnected: () => {
      useConnectionStore.getState().setConnected(true)
      if (connection) {
        reattachActiveSession(connection, (msg) => useConnectionStore.getState().setConnectionError(msg))
      }
    },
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
    connection?.disconnect()
  }
  openPages.push(close)
  return { connection, store: useConnectionStore, chatRows, frames, close }
}

beforeEach(() => {
  posts = []
  attachFrames = []
  pendingReplies = []
  answerExists = false
  FakeSocket.instances = []
  rafId = 0
  rafCallbacks.clear()
  realCrypto = globalThis.crypto
  cryptoBefore = Object.getOwnPropertyDescriptor(globalThis, 'crypto')
  vi.useFakeTimers()
  vi.setSystemTime(T0 - 60_000)
  sessionStorage.clear()
  document.cookie = 'csrf=test-token; path=/'
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    rafCallbacks.set(++rafId, callback)
    return rafId
  })
  vi.stubGlobal('cancelAnimationFrame', (id: number) => { rafCallbacks.delete(id) })
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = input instanceof Request ? input.url : String(input)
      if (url.includes(REPORT_URL)) {
        posts.push(JSON.parse(String(init?.body)) as Report)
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
  rafCallbacks.clear()
})

describe('#1604 plain-http return attachment recovers a missed answer', () => {
  it('rule 1: the real return attach brings the missed answer into the chat once, without reload', async () => {
    usePlainHttpCrypto()
    expect(
      typeof (globalThis.crypto as { randomUUID?: unknown }).randomUUID,
      'instrument: the browser stand-in has no crypto.randomUUID',
    ).toBe('undefined')
    const pageView = await openPage()
    const first = socket()
    first.open()
    await settle()
    expect.soft(attachFrames, 'instrument: the first attach went out from the real reattach path').toHaveLength(1)
    expect.soft(attachFrames[0]?.frame, 'instrument: first attach is attach_session for the active chat')
      .toMatchObject({ type: 'attach_session', session_id: SID })
    deliverPendingReplies(first)
    await settle()
    expect.soft(
      pageView.chatRows().map((m) => ({ role: m.role, content: m.content ?? '' })),
      'instrument: the first attach reply loaded the question',
    ).toEqual([{ role: 'user', content: QUESTION }])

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
    expect.soft(pageView.store.getState().isConnected, 'the page reports itself disconnected').toBe(false)

    // The unique answer comes into being on the server while the page is
    // disconnected; nothing has sent it to the page yet.
    answerExists = true
    expect.soft(
      pageView.chatRows().map((m) => m.content ?? ''),
      'the missed answer is not in the chat before the return attach',
    ).not.toContain(MISSED_ANSWER)

    await vi.advanceTimersByTimeAsync(1000)
    expect.soft(FakeSocket.instances.length, 'the client reconnects by itself').toBe(2)
    const second = FakeSocket.instances[1]
    if (second) {
      second.open()
      await settle()
    }
    expect.soft(attachFrames, 'the real return attachment sent attach_session on the new socket').toHaveLength(2)
    expect.soft(attachFrames[1]?.socket, 'the return attach is on the reconnected socket').toBe(second)
    expect.soft(attachFrames[1]?.frame, 'the return attach is the real attach_session for the active chat')
      .toMatchObject({ type: 'attach_session', session_id: SID })
    expect.soft(
      pageView.chatRows().map((m) => m.content ?? ''),
      'the answer is not in the chat until the server answers the return attach',
    ).not.toContain(MISSED_ANSWER)

    if (second) {
      deliverPendingReplies(second)
      await settle()
    }

    const rows = pageView.chatRows().map((m) => ({ role: m.role, content: m.content ?? '', status: m.status }))
    expect.soft(
      rows.filter((m) => m.role === 'assistant' && m.content === MISSED_ANSWER),
      'exactly one assistant row with the missed answer',
    ).toHaveLength(1)
    expect.soft(
      rows.filter((m) => m.content === MISSED_ANSWER),
      'the missed answer appears exactly once',
    ).toHaveLength(1)
    expect.soft(
      rows.map((m) => ({ role: m.role, content: m.content })),
      'the chat shows the question and the missed answer, in order',
    ).toEqual([
      { role: 'user', content: QUESTION },
      { role: 'assistant', content: MISSED_ANSWER },
    ])
    expect.soft(FakeSocket.instances, 'no reload: the same page reconnected once').toHaveLength(2)
    expect.soft(pageView.store.getState().isConnected, 'connected again after the return attach').toBe(true)
  })
})
