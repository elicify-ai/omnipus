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
import { ChatScreen } from './ChatScreen'

// #2054 (Chief Architect, 4 Dec): AssistantMessageRetryButton
// (ChatScreen.tsx) re-sent `lastUserMsg.content` through the plain send path,
// which drops a Mark & ask's asserted workspace. It is unreachable today and
// is being deleted. This GUARD pins the outcome the person sees: after the
// server refuses a Mark & ask (a real refusal, through the real ask and the
// store's frame handling), the finished refusal bubble offers NO resend
// control (no Retry, no "Generate again"). Green today and after the
// deletion; it fails if any resend control is mounted on that bubble again.
//
// Real: submitMarkAsk, the bound send, the chat store and its frame handling,
// ChatScreen and its finished-message row. Stand-ins: the socket (captures
// frames), the drift listing, AssistantUI's runtime adapter and remote
// services (same harness as ChatScreen.cancelled-turn-status.test.tsx).
vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock())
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

describe('#2054 a Mark & ask refused by the server: the refusal bubble offers no resend', () => {
  it('guard (mark-ask-no-resend): the finished refusal bubble has no Retry / Generate again control', async () => {
    render(<QueryClientProvider client={queryClient}><ChatScreen /></QueryClientProvider>)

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

    const rows = document.querySelectorAll<HTMLElement>(`[data-testid="assistant-message"][data-message-id="${refusal!.id}"]`)
    expect(rows, 'instrument: the refusal bubble is on screen, once').toHaveLength(1)
    expect(rows[0].textContent, 'instrument: it shows the plain sentence').toContain(REFUSAL_TEXT)

    const resend = within(rows[0]).queryAllByRole('button', { name: RESEND_NAME })
    expect(resend.map((b) => b.getAttribute('aria-label') ?? b.textContent), 'no resend control on the refusal bubble').toEqual([])
    // Nowhere else on screen either (a resend would re-send the ask without its workspace).
    expect(document.body.querySelectorAll('[aria-label^="Retry"]'), 'no Retry control anywhere on screen').toHaveLength(0)
    expect(messageFrames(), 'nothing else went on the wire').toHaveLength(1)
  })
})
