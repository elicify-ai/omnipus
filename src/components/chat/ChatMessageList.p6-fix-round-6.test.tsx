// Oracle: gate/DECISION-arch-dv-r6-02.md test 3 and REPORT-dv-r6.md DV-R6-02.
// The REST pages are the raw bytes of the real Go history handler, captured by
// pkg/gateway/p6_task_refusal_rest_role_red_test.go::TestP6R6_CapturedFixtureMatchesRealWriterOutput
// (tests/p6-fix-round-6/task-refusal-rest-pages.json). Never hand-write the role here.
// ChatScreen mounts this exact VirtualizedMessageList under ThreadPrimitive.Root.
// Keep its production row dispatch, AssistantUI runtime and real virtualizer.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { WsConnection, resetDroppedFrameCount } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useUiStore } from '@/store/ui'
import { availableDetail, page } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import pages from '../../../tests/p6-fix-round-6/task-refusal-rest-pages.json'
import { VirtualizedMessageList } from './ChatMessageList'
import { ReplyStatusFallbackProvider } from './AgentStatusIndicator'
import { compactText, expectErrorLines, expectInMessageColumn, withoutLiveRegions } from '@/test/errorLine'

// Directory HTTP only. Never replace the parser, history client, runtime,
// message list, markdown or any row renderer.
vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]), fetchWorkspaces: vi.fn().mockResolvedValue([]),
  fetchCommands: vi.fn().mockResolvedValue([]), fetchSkills: vi.fn().mockResolvedValue([]),
}))


const T = Date.parse('2026-12-05T19:30:00.000Z')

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

type CapturedPage = { session_id: string; entries: { role?: string; type?: string; status?: string; content?: string }[] }
const UNCODED = pages.uncoded as unknown as CapturedPage
const CODED = pages.coded as unknown as CapturedPage
const savedRefusal = (page: CapturedPage) => {
  const found = page.entries.filter((e) => e.type === 'system' && e.status === 'error')
  expect(found, 'instrument: the captured page has exactly one saved refusal entry').toHaveLength(1)
  return found[0]
}

// The captured bytes go through the real REST history client (loadLatestHistory).
async function loadCaptured(captured: unknown, sid: string) {
  const fetchHistory = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${sid}/messages`) throw new Error(`Unexpected request: ${url.pathname}`)
    return new Response(JSON.stringify(captured), { headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchHistory)
  await act(async () => { await useChatStore.getState().loadLatestHistory(sid) })
  expect(fetchHistory, 'instrument: the real addressed REST history request ran').toHaveBeenCalledTimes(1)
  expect(useChatStore.getState().sessionsById[sid].history.historyLoaded, 'instrument: the real history committed').toBe(true)
}

describe('DV-R6-02: a saved task-chat refusal loaded through REST, bytes captured from the real Go handler', () => {
  it('uncoded refusal: the centred red Error notice and no assistant bubble', async () => {
    const sid = UNCODED.session_id
    const text = savedRefusal(UNCODED).content!
    activate(sid, true)
    await loadCaptured(UNCODED, sid)
    await mountList()
    await flushList()
    const list = screen.getByRole('region', { name: 'Conversation history' })
    expect(list, 'instrument: the production list is revealed').toBeVisible()
    expect(compact(list.textContent ?? ''), 'instrument: the refusal text is drawn').toContain(compact(text))
    const notices = [...list.querySelectorAll<HTMLElement>('[data-message-role="system"]')]
    expect(notices, 'DV-R6-02: exactly one centred system notice').toHaveLength(1)
    const [line] = expectErrorLines(list, text) // §11.1: one error line, with no "Error" word
    expectInMessageColumn(line, list)
    expect(withoutLiveRegions(notices[0]), 'DV-R6-02: the full text plus Error, no agent header').toBe(compactText(`Error:${text}`))
    expect(within(list).queryAllByTestId('assistant-message').map((n) => n.textContent), 'DV-R6-02: no assistant bubble carries the refusal').toEqual([])
  })

  it('control: a coded refusal page keeps the assistant row and no centred notice', async () => {
    const sid = CODED.session_id
    const text = savedRefusal(CODED).content!
    activate(sid)
    await loadCaptured(CODED, sid)
    await mountList()
    await flushList()
    const list = screen.getByRole('region', { name: 'Conversation history' })
    expect(compact(list.textContent ?? ''), 'instrument: the coded refusal text is drawn').toContain(compact(text))
    const assistants = within(list).queryAllByTestId('assistant-message')
    expect(assistants, 'coded parity: the coded refusal is an assistant row').toHaveLength(1)
    expect(compact(assistants[0].textContent ?? '')).toContain(compact(text))
    expect(list.querySelectorAll('[data-message-role="system"]'), 'coded parity: no centred system notice').toHaveLength(0)
  })
})
