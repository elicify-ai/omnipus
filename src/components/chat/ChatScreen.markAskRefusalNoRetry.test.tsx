import type { ReactNode } from 'react'
import { act, cleanup, render, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { WsConnection } from '@/lib/ws'
import type { ClientFrame, MessageFrame } from '@/lib/api/generated/asyncapi-types'
import type { LibraryEntry } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { submitMarkAsk } from '@/components/library/mark-ask/submitMarkAsk'
import { AssistantMessage, ChatScreen } from './ChatScreen'

// #2054 (Chief Architect, 4 Dec): AssistantMessageRetryButton
// (ChatScreen.tsx) re-sent `lastUserMsg.content` through the plain send path,
// which drops a Mark & ask's asserted workspace. It is being deleted. Two
// rows, each after a real server refusal of a Mark & ask (the real ask, the
// real bound send, the store's real frame handling):
//
// 1. The settled refusal row inside the real ChatScreen. Once the turn is
//    finished, ChatScreen shows the bubble as VirtualAssistantMessageRow.
//    The live AssistantMessage (the only place the Retry button was mounted)
//    is reachable only through ThreadPrimitive.Messages, and ChatMessageList
//    renders that block only while the store's isStreaming is TRUE
//    (hasStreamingMessage). The Retry button renders only while isStreaming
//    is FALSE. The two conditions read the same store field, so inside
//    ChatScreen the live bubble and the button can never be on screen
//    together: row 1 covers the settled row only, and the original button
//    can NOT turn it red (reader report read-r5-tests.md).
// 2. The live AssistantMessage itself, mounted directly with the state the
//    button checks: useMessage status { type: 'incomplete' } (the store's
//    'error' status, as omnipus-runtime.ts buildMessageStatus maps it) and
//    store isStreaming false. With the original button in ChatScreen.tsx this
//    row is RED; after its deletion it is green.
//
// Stand-ins: the socket (captures frames), the drift listing, AssistantUI's
// runtime adapter and remote services (same harness as
// ChatScreen.cancelled-turn-status.test.tsx); row 2 sets what AssistantUI's
// useMessage() hands the live bubble.
const live = vi.hoisted(() => ({
  message: { id: 'msg_streaming', role: 'assistant', status: { type: 'running' }, content: [] } as {
    id: string; role: string; status: { type: string }; content: { type: string; text: string }[]
  },
}))
vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => live.message,
}))
vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }), useNavigate: () => vi.fn(),
  useSearch: () => ({}), Link: ({ children }: { children: ReactNode }) => children,
}))
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]), fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
  fetchAboutInfo: vi.fn().mockResolvedValue({ preview_port: 5001 }), fetchProviders: vi.fn().mockResolvedValue([]),
  fetchCommands: vi.fn().mockResolvedValue([]), fetchSkills: vi.fn().mockResolvedValue([]),
  uploadFiles: vi.fn(async () => { throw new Error('uploadFiles must never be called by Mark & ask') }),
}))
vi.mock('@/lib/api/library', async (original) => ({
  ...await original<typeof import('@/lib/api/library')>(),
  fetchLibraryEntries: vi.fn(),
}))
import { fetchLibraryEntries } from '@/lib/api/library'
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {}, getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

const SID = 'markask-refusal-no-retry'
const AGENT = 'jim'
const FILE_WS = 'ws-file'
const OTHER_WS = 'ws-other'
// The server's ErrWorkspaceImmutable text (pkg/session/workspace_binding.go).
const SERVER_REFUSAL = 'this conversation cannot change workspace; open the conversation in the workspace you want'
// The plain sentence for a refused asserted send (literal copy of
// src/lib/asserted-workspace-refusal.ts::ASSERTED_WORKSPACE_REFUSAL_TEXT).
const REFUSAL_TEXT =
  "I couldn't take this request: this chat belongs to a different workspace than the file you marked. Open a chat in the file's workspace and send it again."
// Any resend-style control: Retry, Resend, Try again, Generate again, Regenerate.
const RESEND_NAME = /retry|resend|try again|generate again|regenerate/i

const socket = vi.fn<(frame: ClientFrame) => boolean>(() => true)
const sender = { send: socket }

const entry: LibraryEntry = {
  name: 'plan.xlsx', path: 'reports/q4/plan.xlsx', is_dir: false, is_hidden: false,
  size: 12345, modified_at: '2026-12-03T08:00:00Z', is_text_editable: false,
}

function messageFrames(): MessageFrame[] {
  return socket.mock.calls.map((call) => call[0]).filter((f): f is MessageFrame => f.type === 'message')
}

beforeEach(() => {
  live.message = { id: 'msg_streaming', role: 'assistant', status: { type: 'running' }, content: [] }
  vi.stubGlobal('ResizeObserver', undefined)
  socket.mockClear()
  queryClient.clear()
  vi.mocked(fetchLibraryEntries).mockResolvedValue([entry])
  act(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
    useSessionStore.getState().setActiveSession(SID, AGENT)
  })
  // The open chat belongs to another workspace than the file.
  queryClient.setQueryData(['sessions'], [{ id: SID, agent_id: AGENT, title: 'A chat', workspace_id: OTHER_WS }])
})
afterEach(() => { cleanup(); queryClient.clear(); vi.unstubAllGlobals() })

/** The real Mark & ask, refused by the server, turn finished. Returns the refusal message. */
async function refusedMarkAsk() {
  await act(async () => {
    await submitMarkAsk({
      entry, place: 'Sheet "Sales", cells B2:F11', content: 'Q1 | Q2', request: 'Move the totals row',
      sessionId: SID, agentId: AGENT, workspaceId: FILE_WS,
    })
  })
  const ask = messageFrames()[0]
  expect(ask?.metadata?.workspace_id, 'instrument: the ask asserted the file workspace').toBe(FILE_WS)

  // The server refuses the asserted send (an error frame, as websocket_chat.go sends it).
  act(() => { useChatStore.getState().handleFrame({ type: 'error', session_id: SID, message: SERVER_REFUSAL }) })
  act(() => { useChatStore.setState({ isStreaming: false }) })

  const refusal = useChatStore.getState().messages.find((m) => m.content === REFUSAL_TEXT)
  expect(refusal, 'instrument: the refusal bubble is in the store').toBeDefined()
  expect(refusal?.status, 'instrument: it is an error bubble').toBe('error')
  expect(useChatStore.getState().isStreaming, 'instrument: the turn is finished').toBe(false)
  expect(useChatStore.getState().messages.some((m) => m.role === 'user'), 'instrument: the ask is in the thread as a user message').toBe(true)
  return refusal!
}

describe('#2054 a Mark & ask refused by the server: the refusal bubble offers no resend', () => {
  it('guard (mark-ask-no-resend, settled row only): in ChatScreen the finished refusal row has no Retry / Generate again control', async () => {
    render(<QueryClientProvider client={queryClient}><ChatScreen /></QueryClientProvider>)
    const refusal = await refusedMarkAsk()

    const rows = document.querySelectorAll<HTMLElement>(`[data-testid="assistant-message"][data-message-id="${refusal.id}"]`)
    expect(rows, 'instrument: the refusal bubble is on screen, once').toHaveLength(1)
    expect(rows[0].textContent, 'instrument: it shows the plain sentence').toContain(REFUSAL_TEXT)

    const resend = within(rows[0]).queryAllByRole('button', { name: RESEND_NAME })
    expect(resend.map((b) => b.getAttribute('aria-label') ?? b.textContent), 'no resend control on the refusal bubble').toEqual([])
    // Nowhere else on screen either (a resend would re-send the ask without its workspace).
    expect(document.body.querySelectorAll('[aria-label^="Retry"]'), 'no Retry control anywhere on screen').toHaveLength(0)
    expect(messageFrames(), 'nothing else went on the wire').toHaveLength(1)
  })

  it('guard (mark-ask-no-resend, live bubble): the live AssistantMessage for the refusal, turn finished, has no Retry control', async () => {
    const refusal = await refusedMarkAsk()
    // What AssistantUI hands the live bubble for this message: the store's
    // 'error' status arrives as { type: 'incomplete' } (buildMessageStatus).
    live.message = { id: refusal.id, role: 'assistant', status: { type: 'incomplete' }, content: [{ type: 'text', text: REFUSAL_TEXT }] }
    const view = render(<QueryClientProvider client={queryClient}><AssistantMessage /></QueryClientProvider>)

    // The live bubble mounted with its action bar (where the Retry button sat).
    expect(view.getByRole('button', { name: 'Copy message' }), 'instrument: the live bubble action bar is on screen').toBeTruthy()

    const resend = view.queryAllByRole('button', { name: RESEND_NAME })
    expect(resend.map((b) => b.getAttribute('aria-label') ?? b.textContent), 'no resend control on the live refusal bubble').toEqual([])
    expect(document.body.querySelectorAll('[aria-label^="Retry"]'), 'no Retry control anywhere on screen').toHaveLength(0)
    expect(messageFrames(), 'nothing else went on the wire').toHaveLength(1)
  })
})
