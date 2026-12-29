// How often the shared chat list is read around a connection and a chat change.
// Once the live connection is open the list is read exactly once for it, however
// the open chat is answered; a reconnect is a new opening. Opening another chat
// costs one read, and one more only while the list still marks that chat unread.
// Only the socket, fetch and the clock are replaced: the connection, the stores,
// the frame handling and the query client are real.
import type { ReactNode } from 'react'
import { act, cleanup, render } from '@testing-library/react'
import { QueryClientProvider, QueryObserver } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { parseFrameSafe, type ServerFrame } from '@/lib/ws'
import type { ClientFrame } from '@/lib/api/generated/asyncapi-types'
import type { Session } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { sessionsQueryOptions } from '@/lib/sessionQueries'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'
import { fixtureHistoryPosition, wireHistoryPage, wireHistorySnapshot } from '../../../tests/chat-history-paging/legacy-wire'

vi.mock('@assistant-ui/react', async () => ({
  ...(await import('@/test/assistantUiMock')).createAssistantUiMock(),
  useExternalStoreRuntime: () => ({}),
  AssistantRuntimeProvider: ({ children }: { children: ReactNode }) => children,
}))

const FIRST = 'main-of-mia'
const OTHER = 'main-of-jim'
const LIST = '/api/v1/sessions?limit=200'
const STAMP = '2026-12-01T00:00:00Z'

let sockets: Socket[]
/** Start time of every read of the list. */
let reads: number[]
let readTimeMs: number
/** Reads that start now are never answered. */
let readsHang: boolean
let serverTitle: string
let marked: Set<string>
let stopList: () => void

class Socket {
  static OPEN = 1
  static CLOSED = 3
  readyState = Socket.OPEN
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: ((event: { code: number; reason: string }) => void) | null = null
  onerror: (() => void) | null = null
  send = vi.fn()
  close = vi.fn()
  constructor() { sockets.push(this) }
  frame(frame: ServerFrame) {
    expect(parseFrameSafe(JSON.stringify(frame)), 'the frame follows the contract').toMatchObject({ type: frame.type })
    this.onmessage!({ data: JSON.stringify(frame) })
  }
}
const socket = () => sockets[sockets.length - 1]
const attaches = () => sockets.flatMap(({ send }) => send.mock.calls.map(([raw]) => JSON.parse(raw) as ClientFrame))
  .filter((frame) => frame.type === 'attach_session')
const confirmations = () => attaches().filter((frame) => 'ack_attention' in frame && frame.ack_attention).length
const readsSince = (time: number) => reads.filter((start) => start >= time).length
const shown = (id: string) => queryClient.getQueryData<Session[]>(['sessions'])?.find((row) => row.id === id)
const wait = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })

function row(id: string, agent: string) {
  return {
    id, agent_id: agent, title: serverTitle, type: 'main', status: 'active', channel: 'webchat', partitions: [],
    created_at: STAMP, updated_at: STAMP, needs_attention: marked.has(id), agent_ids: [agent], stats: {
      tokens_in: 0, tokens_out: 0, tokens_total: 0, cost: 0, tool_calls: 0, message_count: 1,
    },
  }
}

const chatState = (id: string) => ({
  type: 'session_state', session_id: id, user_id: 'reader', pending_approvals: [], emitted_at: STAMP,
  boot_id: 'boot', history_state: { status: 'available' }, attention_bound: 7,
}) as ServerFrame
const complete = (id: string, mode: 'snapshot' | 'incremental') => ({
  type: 'catch_up_complete', session_id: id, seq: 1, boot_id: 'boot', mode,
}) as ServerFrame

/** The answer to an opened chat: its saved messages, the end of them and the end of the answer. */
function answerWithHistory(id: string) {
  const position = fixtureHistoryPosition(id, 'saved')
  const source = {
    id: 'saved', type: 'message' as const, role: 'assistant' as const, agent_id: 'mia', content: 'Saved answer',
    timestamp: STAMP, history_position: position,
  }
  const saved = {
    type: 'replay_message', session_id: id, id: 'saved', role: 'assistant', content: 'Saved answer',
    history_origin: { position, entry_id: 'saved' },
  } as ServerFrame
  act(() => {
    socket().frame(wireHistorySnapshot(wireHistoryPage(id, [source], 1), {
      seq: 1, boot_id: 'boot', reason: 'unknown_position',
    }, [saved]))
    socket().frame(chatState(id))
    socket().frame(saved)
    socket().frame({ type: 'done', session_id: id, stats: { frames_emitted: 1 } } as ServerFrame)
    socket().frame(complete(id, 'snapshot'))
  })
}

/** The answer to the message "this chat was seen": no messages. The mark is written after it. */
async function answerConfirmation(id: string) {
  act(() => { socket().frame(chatState(id)); socket().frame(complete(id, 'incremental')) })
  await wait(5)
  marked.delete(id)
}

async function loadPage(chatId: string | null) {
  if (chatId) act(() => useSessionStore.getState().setActiveSession(chatId, 'mia'))
  stopList = new QueryObserver(queryClient, sessionsQueryOptions).subscribe(() => {})
  await act(async () => {
    render(<QueryClientProvider client={queryClient}><OmnipusRuntimeProvider><div /></OmnipusRuntimeProvider></QueryClientProvider>)
    await Promise.resolve()
  })
}

/** Returns the time at which the connection opened. */
function open(): number {
  act(() => socket().onopen?.())
  expect(useConnectionStore.getState().isConnected).toBe(true)
  return Date.now()
}

const showChat = (id: string) => act(() => {
  expect(useSessionStore.getState().attachToSession(id, 'main', id, 'mia')).toBe(true)
})

/** A page with a connection, its first chat answered and seen, and everything read. */
async function settledPage() {
  await loadPage(null)
  await wait(100)
  open()
  showChat(FIRST)
  await wait(50)
  answerWithHistory(FIRST)
  await wait(100)
  expect(confirmations(), 'the shown chat was confirmed as seen').toBe(1)
  await answerConfirmation(FIRST)
  await wait(5_000)
}

/** The connection drops and the next one is started; it is not open yet. */
async function dropConnection() {
  const before = sockets.length
  act(() => { socket().readyState = Socket.CLOSED; socket().onclose?.({ code: 1006, reason: '' }) })
  await wait(1_500)
  expect(sockets, 'another connection was started').toHaveLength(before + 1)
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'requestAnimationFrame', 'cancelAnimationFrame'] })
  vi.setSystemTime(new Date('2026-12-28T00:00:00Z'))
  sockets = []
  reads = []
  readTimeMs = 40
  readsHang = false
  serverTitle = 'before'
  marked = new Set()
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL) => {
    if (String(input) !== LIST) return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
    reads.push(Date.now())
    // The server lists the chats when the request reaches it, not when it answers.
    const sessions = [row(FIRST, 'mia'), row(OTHER, 'jim')]
    await new Promise((resolve) => { if (!readsHang) setTimeout(resolve, readTimeMs) })
    return new Response(JSON.stringify({ sessions }), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  queryClient.clear()
  act(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  })
})

afterEach(async () => {
  // Lets a read that is still planned finish before the clock is given back.
  await wait(60_000)
  stopList()
  cleanup()
  queryClient.clear()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

it.each([
  ['while the first read still runs', 20, 200],
  ['after the first read has ended', 100, 40],
])('with a chat open the list is read once for a connection that opens %s', async (_name, openAfter, firstReadMs) => {
  readTimeMs = firstReadMs
  await loadPage(null)
  await wait(openAfter)
  const opened = open()
  showChat(FIRST)
  await wait(50)
  answerWithHistory(FIRST)
  await wait(500)
  expect(confirmations(), 'the shown chat was confirmed as seen').toBe(1)
  await answerConfirmation(FIRST)
  await wait(10_000)
  expect(readsSince(opened)).toBe(1)
  expect(reads).toHaveLength(2)
})

it('a slow answer of the open chat still leaves it at one read after the opening', async () => {
  await loadPage(FIRST)
  await wait(100)
  const opened = open()
  await wait(3_000)
  answerWithHistory(FIRST)
  await wait(10_000)
  expect(readsSince(opened)).toBe(1)
})

it('without a chat the list is read once after the connection opens', async () => {
  readTimeMs = 200
  await loadPage(null)
  await wait(20)
  const opened = open()
  await wait(10_000)
  expect(attaches(), 'no chat was opened').toEqual([])
  expect(readsSince(opened)).toBe(1)
})

it('a chat without messages is answered without an end of messages and also costs one read', async () => {
  await loadPage(FIRST)
  await wait(20)
  const opened = open()
  await wait(50)
  act(() => socket().frame(complete(FIRST, 'snapshot')))
  await wait(10_000)
  expect(readsSince(opened)).toBe(1)
})

it('a reconnect is a new opening and gets one read of its own', async () => {
  await settledPage()
  act(() => { socket().readyState = Socket.CLOSED; socket().onclose?.({ code: 1006, reason: '' }) })
  serverTitle = 'changed while offline'
  await wait(1_500)
  expect(sockets, 'a second connection was started').toHaveLength(2)
  const reopened = open()
  await wait(100)
  act(() => { socket().frame(chatState(FIRST)); socket().frame(complete(FIRST, 'incremental')) })
  await wait(10_000)
  expect(readsSince(reopened)).toBe(1)
  expect(shown(FIRST)?.title).toBe('changed while offline')
})

it.each([
  ['with a chat open', FIRST],
  ['without a chat', null],
])('a change made while the page connects shows up %s', async (_name, chatId) => {
  readTimeMs = 200
  await loadPage(chatId)
  await wait(20)
  expect(reads, 'the first read has reached the server').toHaveLength(1)
  serverTitle = 'changed while connecting'
  await wait(20)
  open()
  await wait(50)
  if (chatId) answerWithHistory(chatId)
  await wait(10_000)
  expect(shown(FIRST)?.title).toBe('changed while connecting')
})

it('an event after the opening still reads the list again', async () => {
  await settledPage()
  const before = reads.length
  serverTitle = 'turn ended'
  act(() => socket().frame({ type: 'done', session_id: FIRST, turn_id: 'turn-1', seq: 2 } as ServerFrame))
  await wait(100)
  expect(reads).toHaveLength(before + 1)
  expect(shown(FIRST)?.title).toBe('turn ended')
})

async function openOtherChat() {
  showChat(OTHER)
  await wait(50)
  answerWithHistory(OTHER)
  await wait(100)
  await answerConfirmation(OTHER)
}

it('opening another chat without an unread mark reads the list once, not a second time a second later', async () => {
  await settledPage()
  const before = reads.length
  const seenBefore = confirmations()
  await openOtherChat()
  expect(confirmations(), 'the other chat was confirmed as seen').toBe(seenBefore + 1)
  await wait(10_000)
  expect(reads).toHaveLength(before + 1)
})

it('opening a chat with an unread mark costs one read more, and the mark is gone', async () => {
  await settledPage()
  marked.add(OTHER)
  await act(async () => { void queryClient.invalidateQueries({ queryKey: ['sessions'] }); await vi.advanceTimersByTimeAsync(100) })
  expect(shown(OTHER)?.needs_attention, 'the list shows the mark').toBe(true)
  const before = reads.length
  await openOtherChat()
  expect(marked.has(OTHER), 'the server has written that the chat was seen').toBe(false)
  expect(shown(OTHER)?.needs_attention, 'the read for the opened chat came before the mark was removed').toBe(true)
  await wait(1_500)
  expect(shown(OTHER)?.needs_attention).toBe(false)
  await wait(10_000)
  expect(reads, 'one read for the opened chat and one more for its mark').toHaveLength(before + 2)
})

it.each([
  ['with a chat open', FIRST],
  ['without a chat', null],
])('a first read that is never answered is replaced after a reconnect %s', async (_name, chatId) => {
  readsHang = true
  await loadPage(chatId)
  await wait(20)
  open()
  await wait(3_000)
  expect(shown(FIRST), 'nothing is listed yet').toBeUndefined()
  await dropConnection()
  readsHang = false
  const reopened = open()
  await wait(50)
  if (chatId) answerWithHistory(chatId)
  await wait(10_000)
  expect(shown(FIRST)?.title).toBe('before')
  expect(readsSince(reopened)).toBe(1)
})

it('a first read that is never answered does not hold up the read for the first connection', async () => {
  readsHang = true
  await loadPage(null)
  await wait(20)
  readsHang = false
  const opened = open()
  await wait(10_000)
  expect(shown(FIRST)?.title).toBe('before')
  expect(readsSince(opened)).toBe(1)
})

it('the list comes although the restored chat is not answered, and a late answer costs no second read', async () => {
  readsHang = true
  await loadPage(FIRST)
  await wait(20)
  readsHang = false
  const opened = open()
  await wait(1_900)
  expect(readsSince(opened), 'the read still waits for the answer').toBe(0)
  await wait(200)
  expect(shown(FIRST)?.title, 'the list does not depend on the chat').toBe('before')
  await wait(5_000)
  answerWithHistory(FIRST)
  await wait(10_000)
  expect(readsSince(opened)).toBe(1)
})

it('a change told by a late answer of the restored chat is read after the list came without it', async () => {
  await settledPage()
  await dropConnection()
  const reopened = open()
  await wait(3_000)
  expect(readsSince(reopened)).toBe(1)
  serverTitle = 'changed after the list'
  answerWithMissed({ type: 'done', turn_id: 'turn-1' })
  await wait(10_000)
  expect(shown(FIRST)?.title).toBe('changed after the list')
  expect(readsSince(reopened), 'one for the connection and one for the change').toBe(2)
})

it('a slow list from before the chat was seen does not bring its mark back', async () => {
  await loadPage(null)
  await wait(100)
  expect(shown(FIRST)?.needs_attention, 'the list starts without the mark').toBe(false)
  marked.add(FIRST)
  readTimeMs = 3_000
  const opened = open()
  showChat(FIRST)
  await wait(50)
  answerWithHistory(FIRST)
  await wait(100)
  expect(confirmations(), 'the shown chat was confirmed as seen').toBe(1)
  await answerConfirmation(FIRST)
  await wait(2_900)
  expect(shown(FIRST)?.needs_attention, 'the slow list still carries the mark').toBe(true)
  await wait(10_000)
  expect(shown(FIRST)?.needs_attention).toBe(false)
  expect(readsSince(opened), 'one read for the connection and one more for the mark').toBe(2)
})

const missedEvents: [string, Partial<ServerFrame>][] = [
  ['a finished turn', { type: 'done', turn_id: 'turn-1' }],
  ['a helper that changed', { type: 'subagent_state', span_id: 'helper-1', state: 'running', created_at: STAMP } as Partial<ServerFrame>],
]
/** The answer to a chat the page already has: only what it missed. */
function answerWithMissed(event: Partial<ServerFrame>) {
  act(() => {
    socket().frame(chatState(FIRST))
    socket().frame({ ...event, session_id: FIRST, seq: 2 } as ServerFrame)
    socket().frame({ ...complete(FIRST, 'incremental'), seq: 2 } as ServerFrame)
  })
}

it.each(missedEvents)('%s that is told while the chat is restored shows up, with one read for the connection', async (_name, event) => {
  await settledPage()
  await dropConnection()
  const reopened = open()
  await wait(100)
  serverTitle = 'changed after the opening'
  answerWithMissed(event)
  await wait(10_000)
  expect(shown(FIRST)?.title).toBe('changed after the opening')
  expect(readsSince(reopened)).toBe(1)
})

it.each(missedEvents)('%s that is told when a chat is opened long after the connection shows up', async (_name, event) => {
  await settledPage()
  act(() => useSessionStore.getState().setActiveSession(null, 'mia'))
  await dropConnection()
  const reopened = open()
  await wait(10_000)
  expect(readsSince(reopened), 'without a chat the connection has its own read').toBe(1)
  serverTitle = 'changed since'
  showChat(FIRST)
  await wait(50)
  answerWithMissed(event)
  await wait(10_000)
  expect(shown(FIRST)?.title).toBe('changed since')
  expect(readsSince(reopened), 'one more for the change').toBe(2)
})
