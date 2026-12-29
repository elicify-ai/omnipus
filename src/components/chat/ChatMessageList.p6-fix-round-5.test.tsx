// Oracle: REPORT-arch-r5.md R4-1 and R4-3 (team-lead ruling: fix R4-1 in this round); frame shape from
// pkg/gateway/ws_recipient.go::sendRecipientRefusalError (session_id + client_message_id, no entry_id, no code)
// and ws_task_chat_refusal.go::refuseTaskChat (saves a system/error entry, then sends that live frame).
// ChatScreen mounts this exact VirtualizedMessageList under ThreadPrimitive.Root.
// Keep its production row dispatch, AssistantUI runtime and real virtualizer.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import type { Message } from '@/lib/api/generated/openapi-types'
import type { ReplayErrorFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { WsConnection, getDroppedFrameCount, resetDroppedFrameCount } from '@/lib/ws'
import { getMessages, useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useUiStore } from '@/store/ui'
import { availableDetail, entry, expectValidFrame, expectValidPage, page } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import { VirtualizedMessageList } from './ChatMessageList'
import { ReplyStatusFallbackProvider } from './AgentStatusIndicator'
import { expectErrorLines } from '@/test/errorLine'

// Directory HTTP only. Never replace the parser, history client, runtime,
// message list, markdown or any row renderer.
vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]), fetchWorkspaces: vi.fn().mockResolvedValue([]),
  fetchCommands: vi.fn().mockResolvedValue([]), fetchSkills: vi.fn().mockResolvedValue([]),
}))


const SID = 'p6-r5-chat-session'
const CLIENT_MSG = 'p6-r5-client-message-1'
const SAVED_ENTRY = 'p6-r5-saved-refusal-entry'
const REFUSAL = "I couldn't deliver your message: this task runs in OpenCode and doesn't accept chat messages here. To change the work, open Tasks and stop the task or its plan before editing the task."
const T = Date.parse('2026-12-05T16:35:00.000Z')
const AT = new Date(T).toISOString()

class Socket {
  static OPEN = 1
  static CLOSED = 3
  static latest: Socket
  readyState = Socket.OPEN
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: ((event: { code: number; reason: string }) => void) | null = null
  onerror: (() => void) | null = null
  send = vi.fn()
  close = vi.fn()
  constructor() { Socket.latest = this }
}
let conn: WsConnection
let layout: ReturnType<typeof installHistoryLayout>

function ProductionList() {
  const messages = useChatStore((state) => state.messages)
  const runtime = useOmnipusRuntime()
  return <AssistantRuntimeProvider runtime={runtime}>
    <ReplyStatusFallbackProvider><ThreadPrimitive.Root>
      <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
    </ThreadPrimitive.Root></ReplyStatusFallbackProvider>
  </AssistantRuntimeProvider>
}

function activate(sid: string, task = false) {
  act(() => {
    useSessionStore.getState().setActiveSession(sid, 'mia')
    useSessionStore.setState({ attachedSessionType: task ? 'task' : 'chat' })
  })
  const identity = seedCanonicalSession(sid, 'mia', 'p6-r3-workspace')
  if (task) queryClient.setQueryData(['session-detail', sid], availableDetail(page([], { sessionId: sid }), { ...identity, type: 'task' }))
}
function messages(sid: string) {
  return getMessages(useChatStore.getState().sessionsById[sid])
}
function receive(raw: string) {
  act(() => { Socket.latest.onmessage?.({ data: raw }); vi.advanceTimersByTime(32) })
}
function frame(input: ServerFrame) {
  expectValidFrame(input) // Malformed setup is never N4 RED proof.
  receive(JSON.stringify(input))
}
async function loadRest(sid: string, sources: Message[]) {
  const response = page(sources, { sessionId: sid })
  expectValidPage(response, sources.map((source) => source.history_position!), sources.length)
  const fetchHistory = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${sid}/messages`) throw new Error(`Unexpected request: ${url.pathname}`)
    return new Response(JSON.stringify(response), { headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchHistory)
  await act(async () => { await useChatStore.getState().loadLatestHistory(sid) })
  expect(fetchHistory, 'instrument: real addressed REST history request').toHaveBeenCalledTimes(1)
  expect(useChatStore.getState().sessionsById[sid].history.historyLoaded, 'instrument: real history committed').toBe(true)
}
async function flushList() {
  await act(async () => {
    layout.flushResize()
    await vi.advanceTimersByTimeAsync(64) // Two reveal frames and normal socket/list batching, not an expiry oracle.
    layout.flushResize()
  })
}
async function mountList() {
  const root = createRootRoute({ component: ProductionList })
  const router = createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ['/'] }) })
  await act(async () => {
    await router.load()
    render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  })
  await flushList()
}

const compact = (text: string) => text.replace(/\s/g, '')

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(T)
  queryClient.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
  useUiStore.setState(useUiStore.getInitialState(), true)
  layout = installHistoryLayout({ virtual: true })
  // Browsers deliver scroll events after the scroll call, not synchronously
  // inside React's layout effect. Keep real layout/virtualization, model that
  // browser scheduling at its edge, and restore it with layout.restore().
  Object.defineProperty(Element.prototype, 'scrollTo', {
    configurable: true,
    value(this: HTMLElement, first: ScrollToOptions | number, second?: number) {
      this.scrollTop = typeof first === 'number' ? second ?? 0 : first.top ?? this.scrollTop
      queueMicrotask(() => this.dispatchEvent(new Event('scroll')))
    },
  })
  vi.stubGlobal('scrollTo', vi.fn()) // Router page-scroll boundary; jsdom has no window scroller.
  vi.stubGlobal('WebSocket', Socket)
  resetDroppedFrameCount()
  conn = new WsConnection({
    onFrames: (frames) => { for (const input of frames) useChatStore.getState().handleFrame(input) },
    onConnected: () => {}, onDisconnected: () => {}, onError: () => {},
  })
  conn.connect()
  Socket.latest.onopen?.()
})
afterEach(async () => {
  cleanup()
  conn.disconnect()
  queryClient.clear()
  // The real virtualizer owns a 150 ms scroll-end timer; let it finish after
  // unmount rather than deleting timers and hiding a leak.
  await vi.advanceTimersByTimeAsync(200)
  layout.restore()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const A = 'p6-r5-refusal-A'
const B = 'p6-r5-refusal-B'
const A_AT = new Date(T).toISOString()
const B_AT = new Date(T + 3000).toISOString() // under the 15 s same-event window

function savedRefusal(rank: number, id: string, timestamp: string, agent = 'mia'): Message {
  return entry(rank, { id, type: 'system', role: 'system', status: 'error', content: REFUSAL, timestamp, agent_id: agent })
}
let nextSeq = 2 // distinct per frame: the socket layer drops a repeated seq, which would hide the reducer
function replay(sid: string, entryId: string, timestamp: string, agent = 'mia'): ReplayErrorFrame {
  return { type: 'replay_error', session_id: sid, entry_id: entryId, timestamp, kind: 'error', message: REFUSAL, agent_id: agent, seq: nextSeq++ }
}
function liveRefusal(sid: string): ServerFrame {
  return { type: 'error', session_id: sid, client_message_id: CLIENT_MSG, message: REFUSAL }
}
function rows(sid: string) {
  return messages(sid).map((m) => ({ id: m.id, role: m.role, entryId: m.errorEntryId, position: m.historyPosition }))
}
// Visible list: `notices` centred red Error notices, `assistants` assistant rows, nothing dropped by the parser.
function expectDrawn(notices: number, assistants = 0) {
  const list = screen.getByRole('region', { name: 'Conversation history' })
  expect(list, 'instrument: production list revealed').toBeVisible()
  expect(getDroppedFrameCount(), 'instrument: real parser accepted every input').toBe(0)
  expect(list.querySelectorAll('[data-message-role="system"]'), 'drawn centred system notices').toHaveLength(notices)
  expectErrorLines(list, REFUSAL, notices) // §11.1: each notice is an error line, with no "Error" word
  expect(within(list).queryAllByTestId('assistant-message'), 'drawn assistant rows').toHaveLength(assistants)
  expect(compact(list.textContent ?? '')).toContain(compact(REFUSAL))
}

describe('R4-1: a replay_error is never adopted by a row already loaded from saved history', () => {
  it('REST loads A and B (identical text, 3 s apart), replay for B: A keeps its identity, no two rows claim B', async () => {
    activate(SID)
    await loadRest(SID, [savedRefusal(1, A, A_AT), savedRefusal(2, B, B_AT)])
    await mountList()
    expect(rows(SID).map((r) => r.id), 'instrument: both saved rows loaded, in order').toEqual([A, B])
    frame(replay(SID, B, B_AT))
    await flushList()
    const after = rows(SID)
    expect(after.map((r) => r.id), 'R4-1: still exactly the two saved rows').toEqual([A, B])
    expect(after[0].entryId, 'R4-1: row A must not take record B\'s identity').not.toBe(B)
    expect(after.filter((r) => r.entryId === B).every((r) => r.id === B), 'R4-1: only B\'s own row may claim record B').toBe(true)
    expectDrawn(2)
  })

  it('after the history merge each saved row still holds its own position (no two rows claim one record)', async () => {
    activate(SID)
    const a = savedRefusal(1, A, A_AT)
    const b = savedRefusal(2, B, B_AT)
    await loadRest(SID, [a, b])
    await mountList()
    frame(replay(SID, B, B_AT))
    await flushList()
    await loadRest(SID, [a, b]) // a second history read binds saved entries onto rows
    await flushList()
    expect(rows(SID).map((r) => ({ id: r.id, position: r.position })), 'R4-1: A holds A\'s position and B holds B\'s').toEqual([
      { id: A, position: a.history_position },
      { id: B, position: b.history_position },
    ])
    expectDrawn(2)
  })

  it('REST loads ONLY A; a replay of a DISTINCT saved entry B (same text, same owner, 3 s later) is its own second row, A is untouched', async () => {
    activate(SID)
    const a = savedRefusal(1, A, A_AT)
    await loadRest(SID, [a])
    await mountList()
    expect(rows(SID).map((r) => r.id), 'instrument: only A is loaded from saved history').toEqual([A])
    frame(replay(SID, B, B_AT))
    await flushList()
    const after = rows(SID)
    expect(after, 'R4-1: two rows, B is not folded into the saved row A').toHaveLength(2)
    expect(after[0].id, 'R4-1: A keeps its own row id').toBe(A)
    expect(after[0].position, 'R4-1: A keeps its own history position').toBe(a.history_position)
    expect([undefined, A], 'R4-1: A never takes record B\'s identity').toContain(after[0].entryId)
    expect(after[1].id, 'R4-1: B is a different row from A').not.toBe(A)
    expect(after[1].entryId, 'R4-1: B\'s row carries B\'s own saved identity').toBe(B)
    expect(after.filter((r) => r.entryId === B), 'R4-1: exactly one row claims record B').toHaveLength(1)
    expectDrawn(2)
  })

  it('guard: replay of the SAME entry over its own REST row stays one row', async () => {
    activate(SID)
    await loadRest(SID, [savedRefusal(1, B, B_AT)])
    await mountList()
    frame(replay(SID, B, B_AT))
    frame(replay(SID, B, B_AT))
    await flushList()
    const after = rows(SID)
    expect(after, 'R4-1: one row; any claim on B is that row\'s own').toHaveLength(1)
    expect(after[0].id).toBe(B)
    expect([undefined, B]).toContain(after[0].entryId)
    expectDrawn(1)
  })
})

describe('R4-3: what the live-row adoption rule promises', () => {
  it('guard: a live refusal with a KNOWN different owner is not adopted by the replay (separate row)', async () => {
    activate(SID)
    await loadRest(SID, [entry(1, { id: 'p6-r5-jim-reply', type: 'message', role: 'assistant', agent_id: 'jim', content: 'An earlier reply from Jim.', timestamp: A_AT })])
    await mountList()
    frame(liveRefusal(SID)) // its owner is the nearest earlier agent row: jim
    frame(replay(SID, SAVED_ENTRY, AT, 'mia'))
    await flushList()
    const after = rows(SID).filter((r) => r.role === 'system')
    expect(after, 'R4-3: jim\'s live row and mia\'s saved row are two rows').toHaveLength(2)
    expect(after.map((r) => r.entryId), 'R4-3: the live row stays unbound; only the saved row carries the entry id').toEqual([undefined, SAVED_ENTRY])
    expectDrawn(2, 1)
  })

  it('guard: two identical live refusals more than 15 s apart bind each saved copy to its own row', async () => {
    activate(SID)
    await loadRest(SID, [])
    await mountList()
    frame(liveRefusal(SID))
    await act(async () => { await vi.advanceTimersByTimeAsync(20_000) })
    frame(liveRefusal(SID))
    await flushList()
    const [first, second] = messages(SID)
    expect(messages(SID), 'instrument: two live rows').toHaveLength(2)
    const later = new Date(T + 20_000).toISOString()
    frame(replay(SID, B, later)) // the LATER saved copy arrives first
    frame(replay(SID, A, AT))
    await flushList()
    expect(rows(SID).map((r) => ({ id: r.id, entryId: r.entryId })), 'R4-3: the window tells the rows apart, so each copy binds its own row').toEqual([
      { id: first.id, entryId: A },
      { id: second.id, entryId: B },
    ])
    expectDrawn(2)
  })

  it('guard: two identical live refusals under 15 s apart: two rows, each saved entry claimed exactly once, none duplicated', async () => {
    // The rule cannot tell these two apart (same text, same window), so it
    // promises only: no lost row, no duplicate row, each record bound once.
    activate(SID)
    await loadRest(SID, [])
    await mountList()
    frame(liveRefusal(SID))
    await act(async () => { await vi.advanceTimersByTimeAsync(3_000) })
    frame(liveRefusal(SID))
    await flushList()
    frame(replay(SID, B, B_AT))
    frame(replay(SID, A, A_AT))
    await flushList()
    const after = rows(SID)
    expect(after, 'R4-3: still exactly two rows').toHaveLength(2)
    expect(after.map((r) => r.entryId).sort(), 'R4-3: each record is claimed exactly once').toEqual([A, B])
    expectDrawn(2)
  })
})
