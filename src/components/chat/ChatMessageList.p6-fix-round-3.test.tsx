// Oracle: FIX-ROUND-3.md N4 and REPORT-arch-r3.md N4.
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
import { emptySessionState } from '@/store/chat/session'
import { appendSystemErrorNotice } from '@/store/chat/slices/error-notice-frames'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useUiStore } from '@/store/ui'
import { availableDetail, entry, expectValidFrame, expectValidPage, page, snapshot } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import captured from '../../../tests/p6-fix-round-2/hub-replay-errors.json'
import { VirtualizedMessageList } from './ChatMessageList'
import { ReplyStatusFallbackProvider } from './AgentStatusIndicator'

// Directory HTTP only. Never replace the parser, history client, runtime,
// message list, markdown or any row renderer.
vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]), fetchWorkspaces: vi.fn().mockResolvedValue([]),
  fetchCommands: vi.fn().mockResolvedValue([]), fetchSkills: vi.fn().mockResolvedValue([]),
}))

const SID = captured.short.sessionId
const TEXT = captured.short.message
const ENTRY = captured.short.entryId
const TASK_SID = 'p6-r3-task-refusal-chat'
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
function expectSameErrorNotice(sid: string, text: string) {
  const list = screen.getByRole('region', { name: 'Conversation history' })
  expect(list, 'instrument: actual production list is revealed').toBeVisible()
  expect(list, 'instrument: no fallback/covered list').not.toHaveClass('invisible')
  expect(list.querySelectorAll('[data-index]'), 'instrument: real virtualizer mounted the single source row').toHaveLength(1)
  expect(messages(sid), 'instrument: accepted data, not a parser drop or empty page').toHaveLength(1)
  expect(messages(sid)[0].content, 'instrument: exact source text survives the real reducer/adapter').toBe(text)
  expect(compact(list.textContent ?? ''), 'instrument: source text is actually drawn, not just retained in state').toContain(compact(text))
  expect(getDroppedFrameCount(), 'instrument: real socket parser accepted every input').toBe(0)

  // One shared contract oracle for all routes; no observed DOM supplies the
  // expected outcome. Centre/error colour are the product's layout/token rules.
  const labels = within(list).queryAllByText('Error', { exact: true })
  const notices = [...list.querySelectorAll<HTMLElement>('[data-message-role="system"]')]
  expect.soft(labels, 'N4: exactly one visible Error label through the production list').toHaveLength(1)
  expect.soft(notices, 'N4: exactly one centred notice, not an agent reply').toHaveLength(1)
  expect.soft(within(list).queryAllByTestId('assistant-message'), 'N4: no assistant bubble for the completion/refusal').toHaveLength(0)
  for (const label of labels) {
    expect(label).toBeVisible()
    expect(label.closest('.sr-only, [aria-hidden="true"]'), 'N4: hidden text is not an Error label').toBeNull()
  }
  for (const notice of notices) {
    expect(notice).toBeVisible()
    expect(notice, 'N4: centred notice layout on every path').toHaveClass('flex', 'justify-center')
    expect(notice).toContainElement(labels[0])
    const red = [...notice.querySelectorAll<HTMLElement>('*')].filter((node) => node.classList.contains('text-[var(--color-error)]'))
    expect(red, 'N4: text and label share the error-coloured notice, not a neutral pill').toHaveLength(1)
    expect(red[0]).toContainElement(labels[0])
    expect(compact(notice.textContent ?? ''), 'N4: same full message plus Error presentation, with no agent header').toBe(compact(text + 'Error'))
  }
}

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

describe('N4: one centred Error notice in the production chat list on every route', () => {
  it.each(['live hub via ws.ts', 'socket-snapshot reload', 'REST history page'] as const)('%s: failed background completion has no assistant bubble', async (route) => {
    activate(SID)
    expect(useChatStore.getState().sessionsById, 'instrument: fresh store has no retained error owner').toEqual({})
    if (route === 'live hub via ws.ts') {
      await loadRest(SID, []) // Ready empty chat; never seed a decoded error row.
      await mountList()
      receive(captured.short.raw) // Original actual hub bytes, including seq.
    } else {
      const saved = entry(1, { id: ENTRY, type: 'system', role: 'system', status: 'error', content: TEXT, timestamp: AT })
      if (route === 'REST history page') await loadRest(SID, [saved])
      else {
        frame(snapshot(page([saved], { sessionId: SID })))
        const historical: ReplayErrorFrame = {
          type: 'replay_error', session_id: SID, entry_id: ENTRY, timestamp: AT, kind: 'error', message: TEXT,
          history_origin: { position: saved.history_position!, entry_id: ENTRY, timestamp: AT },
        }
        frame(historical)
        frame({ type: 'done', session_id: SID, stats: { frames_emitted: 1 } })
        frame({ type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: 'history-boot', mode: 'snapshot' })
        expect(useChatStore.getState().sessionsById[SID].history.historyLoaded, 'instrument: native socket snapshot committed').toBe(true)
        expect(messages(SID)[0].historyPosition, 'instrument: saved source ownership reached the reader').toBe(saved.history_position)
      }
      await mountList()
    }
    await flushList()
    expectSameErrorNotice(SID, TEXT)
  })

  it('uncoded task-chat refusal is the same centred Error notice, not an assistant bubble', async () => {
    activate(TASK_SID, true)
    await loadRest(TASK_SID, [])
    await mountList()
    const refusal: ReplayErrorFrame = {
      type: 'replay_error', session_id: TASK_SID, entry_id: 'p6-r3-refused-task-input',
      timestamp: AT, kind: 'error', message: REFUSAL, seq: 1,
    }
    expect(refusal).not.toHaveProperty('code')
    expect(useSessionStore.getState().attachedSessionType).toBe('task')
    frame(refusal)
    await flushList()
    expectSameErrorNotice(TASK_SID, REFUSAL)
  })
})

describe('CHECK r4: uncoded error identity and live-row reachability', () => {
  it('F1 reachability characterization: a last uncoded error stays virtualized while its session streams', async () => {
    activate(SID)
    await loadRest(SID, [])
    await mountList()
    frame({
      type: 'turn_started', session_id: SID,
      active_turn: { turn_id: 'p6-r4-running-turn', agent_id: 'mia', started_at: AT },
    })
    expect(useChatStore.getState().isStreaming, 'instrument: a real announced turn is running before the notice').toBe(true)
    receive(captured.short.raw)
    await flushList()

    // Reachability/characterization instruments, not a claim of exercising
    // SystemMessage: the list requires BOTH session and final-row streaming.
    // The actual N4 producer makes this last system error non-streaming.
    expect(useChatStore.getState().isStreaming, 'F1: the session is still running, not accidentally idle').toBe(true)
    expect(useChatStore.getState().sessionsById[SID].isStreaming).toBe(true)
    expect(messages(SID)).toHaveLength(1)
    expect(messages(SID).at(-1), 'F1: real final-row flags do not satisfy the live-row predicate').toMatchObject({
      role: 'system', status: 'error', isStreaming: false, errorEntryId: ENTRY,
    })
    expect(screen.queryByTestId('streaming-message-anchor'), 'F1: no last-message ThreadPrimitive branch for this error').not.toBeInTheDocument()
    expectSameErrorNotice(SID, TEXT)
  })

  it('F2: identical replay_error delivered twice keeps exactly one Error notice and its durable owner', async () => {
    activate(SID)
    await loadRest(SID, [])
    await mountList()
    receive(captured.short.raw)
    await flushList()
    expectSameErrorNotice(SID, TEXT)
    const owner = messages(SID)[0]
    expect(owner.errorEntryId, 'F2: source entry id is retained before a duplicate can arrive').toBe(ENTRY)
    expect(owner.historyPosition, 'instrument: this is a live owner, not an already-bound history row').toBeUndefined()

    receive(captured.short.raw) // Exact same bytes; no transport/reducer shortcut.
    await flushList()
    expectSameErrorNotice(SID, TEXT)
    expect(messages(SID).map((message) => ({ id: message.id, entryId: message.errorEntryId })), 'F2: replay keeps the original owner, not a replacement or duplicate').toEqual([
      { id: owner.id, entryId: ENTRY },
    ])
  })

  it('F2: live hub error then REST for the same entry binds the one notice to historyPosition', async () => {
    activate(SID)
    await loadRest(SID, [])
    await mountList()
    receive(captured.short.raw)
    await flushList()
    expectSameErrorNotice(SID, TEXT)
    const owner = messages(SID)[0]
    expect(owner.errorEntryId, 'F2: live owner carries the persisted entry identity').toBe(ENTRY)
    expect(owner.historyPosition, 'instrument: history has not bound the live notice yet').toBeUndefined()

    const saved = entry(1, { id: ENTRY, type: 'system', role: 'system', status: 'error', content: TEXT, timestamp: AT })
    await loadRest(SID, [saved])
    await flushList()
    expectSameErrorNotice(SID, TEXT)
    expect(messages(SID).map((message) => ({ id: message.id, entryId: message.errorEntryId, position: message.historyPosition })), 'F2: same live owner acquires the exact persisted position without a second row').toEqual([
      { id: owner.id, entryId: ENTRY, position: saved.history_position },
    ])
    expect(useChatStore.getState().sessionsById[SID].history.readerPositions, 'instrument: REST really committed the saved occurrence').toEqual([saved.history_position])
    expect(screen.getByRole('region', { name: 'Conversation history' }).querySelector('[data-history-position]'), 'F2: the displayed notice is anchored to the saved occurrence').toHaveAttribute('data-history-position', saved.history_position)
  })

  it('F2 helper boundary: the appendSystemErrorNotice entry-id guard independently preserves one owner', () => {
    // The wire reducer also checks entry ids before calling this helper.
    // Exercise the helper's own advertised idempotence directly so that the
    // outer guard cannot hide a broken inner guard from independent CHECK.
    const empty = emptySessionState()
    const once = { ...empty, ...appendSystemErrorNotice(empty, TEXT, ENTRY) }
    const original = getMessages(once)
    expect(original).toHaveLength(1)
    expect(original[0]).toMatchObject({ role: 'system', status: 'error', content: TEXT, errorEntryId: ENTRY })

    const twice = { ...once, ...appendSystemErrorNotice(once, TEXT, ENTRY) }
    expect(getMessages(twice), 'F2: same entry id is a no-op even at the helper boundary').toEqual(original)
    expect(getMessages(twice)).toHaveLength(1)
  })
})
