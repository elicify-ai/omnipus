// Oracle: FIX-ROUND-4.md N5 (founder Q21 = A) and REPORT-arch-r4.md N5; frame shape from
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
import { availableDetail, expectValidFrame, expectValidPage, page } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import { VirtualizedMessageList } from './ChatMessageList'
import { ReplyStatusFallbackProvider } from './AgentStatusIndicator'

// Directory HTTP only. Never replace the parser, history client, runtime,
// message list, markdown or any row renderer.
vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]), fetchWorkspaces: vi.fn().mockResolvedValue([]),
  fetchCommands: vi.fn().mockResolvedValue([]), fetchSkills: vi.fn().mockResolvedValue([]),
}))


const SID = 'p6-r4-chat-session'
const TASK_SID = 'p6-r4-task-refusal-chat'
const CLIENT_MSG = 'p6-r4-client-message-1'
const SAVED_ENTRY = 'p6-r4-saved-refusal-entry'
const REFUSAL = "I couldn't deliver your message: this task runs in OpenCode and doesn't accept chat messages here. To change the work, open Tasks and stop the task or its plan before editing the task."
const RECIPIENT_REFUSAL = 'I could not deliver your message: that recipient is not available in this chat.'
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

// The exact live frame the server sends (sendRecipientRefusalError): message-scoped,
// no entry_id, no code/payload.
function liveRefusal(sid: string, message: string): ServerFrame {
  return { type: 'error', session_id: sid, client_message_id: CLIENT_MSG, message }
}
// The saved copy as re-delivered on replay (AppendSessionRefusal -> replay_error): entry id, no code.
function savedRefusalReplay(sid: string, message: string, timestamp = AT): ReplayErrorFrame {
  return { type: 'replay_error', session_id: sid, entry_id: SAVED_ENTRY, timestamp, kind: 'error', message, agent_id: 'mia', seq: 2 }
}

describe('N5: uncoded message-scoped refusals delivered live render as the centred Error notice', () => {
  it('live external-CLI task-chat refusal: centred Error notice, no assistant bubble', async () => {
    activate(TASK_SID, true)
    await loadRest(TASK_SID, [])
    await mountList()
    const live = liveRefusal(TASK_SID, REFUSAL)
    expect(live, 'instrument: the live frame carries no entry_id').not.toHaveProperty('entry_id')
    expect(live, 'instrument: the live frame carries no payload/code').not.toHaveProperty('payload')
    frame(live)
    await flushList()
    expectSameErrorNotice(TASK_SID, REFUSAL)
  })

  it('live unsaved @-recipient refusal (no saved entry ever follows): centred Error notice, no assistant bubble', async () => {
    activate(SID)
    await loadRest(SID, [])
    await mountList()
    frame(liveRefusal(SID, RECIPIENT_REFUSAL))
    await flushList()
    expectSameErrorNotice(SID, RECIPIENT_REFUSAL)
  })

  it('saved copy re-delivered after the live refusal: still exactly one notice, bound to the saved entry', async () => {
    activate(TASK_SID, true)
    await loadRest(TASK_SID, [])
    await mountList()
    frame(liveRefusal(TASK_SID, REFUSAL))
    await flushList()
    expectSameErrorNotice(TASK_SID, REFUSAL)
    const live = messages(TASK_SID)[0]

    frame(savedRefusalReplay(TASK_SID, REFUSAL))
    await flushList()
    expectSameErrorNotice(TASK_SID, REFUSAL)
    expect(
      messages(TASK_SID).map((m) => ({ id: m.id, role: m.role, entryId: m.errorEntryId })),
      'N5: the replay adopts the live row (same row id) and binds the saved entry id; no second row',
    ).toEqual([{ id: live.id, role: 'system', entryId: SAVED_ENTRY }])

    frame(savedRefusalReplay(TASK_SID, REFUSAL)) // a second re-delivery is a no-op
    await flushList()
    expectSameErrorNotice(TASK_SID, REFUSAL)
    expect(messages(TASK_SID).map((m) => m.errorEntryId), 'N5: entry-id dedup holds on a repeated re-delivery').toEqual([SAVED_ENTRY])
  })

  it('a different uncoded refusal with other text is not adopted by an earlier saved entry: two notices', async () => {
    // Negative control for the adoption rule: adoption needs the same text.
    activate(TASK_SID, true)
    await loadRest(TASK_SID, [])
    await mountList()
    frame(liveRefusal(TASK_SID, RECIPIENT_REFUSAL))
    frame(savedRefusalReplay(TASK_SID, REFUSAL))
    await flushList()
    expect(messages(TASK_SID).map((m) => ({ role: m.role, content: m.content })), 'N5: only identical text is the same event').toEqual([
      { role: 'system', content: RECIPIENT_REFUSAL },
      { role: 'system', content: REFUSAL },
    ])
  })
})

describe('N5 control: a CODED message-scoped error keeps the assistant error card', () => {
  it('error frame with client_message_id and llm_error renders an assistant row, no centred system notice', async () => {
    activate(SID)
    await loadRest(SID, [])
    await mountList()
    frame({
      type: 'error', session_id: SID, client_message_id: CLIENT_MSG, message: 'The provider rejected the request.',
      payload: { llm_error: { code: 'provider_rejected', message: 'The provider rejected the request.', retryable: false } },
    })
    await flushList()
    const list = screen.getByRole('region', { name: 'Conversation history' })
    expect(getDroppedFrameCount(), 'instrument: parser accepted the coded frame').toBe(0)
    expect(messages(SID), 'instrument: exactly one row accepted').toHaveLength(1)
    expect(messages(SID)[0], 'N5 control: coded error stays an assistant row with its code').toMatchObject({ role: 'assistant', status: 'error', errorCode: 'provider_rejected' })
    expect(list.querySelectorAll('[data-message-role="system"]'), 'N5 control: no centred system notice for a coded error').toHaveLength(0)
    expect(within(list).queryAllByTestId('assistant-message'), 'N5 control: assistant error card is drawn').toHaveLength(1)
  })
})
