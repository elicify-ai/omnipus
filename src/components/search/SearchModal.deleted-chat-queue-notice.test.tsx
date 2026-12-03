// #1832, founder ruling Q132 A (2026-12-03): deleting a chat drops its queued
// messages — they are not sent and nothing is kept — and the app says so
// ONCE, right where the person deleted the chat (the search window), as an
// inline callout, never a pop-up (voice R-PU-5). SFH-8 (Mac review, 05eb8b9):
// the notice shows once — it does not reappear on later openings of the
// search window.
//
// Oracle (the ruling and the approved texts, never the code): the exact
// notice texts are "The deleted chat had 1 queued message. It was not sent."
// and "The deleted chat had N queued messages. They were not sent." (plural
// verb), byte-exact per the FE report (ta-next 11:1xZ) and the user-facing
// doc update drafted with the fix (docs/using-omnipus-ui.md: "The search
// window, where you deleted the chat, says so once"). The notice carries
// data-testid deleted-chat-queue-notice.
//
// On the release head the deletion flow drops nothing and shows no notice,
// so every assertion below fails for the ruled absence — the missing
// behaviour, not an arrange error. The store-half disjunction pin lives in
// src/store/chat/queue-target.deleted-chat-item.test.ts.
import { describe, expect, it, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { act } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { SearchModal } from './SearchModal'
import { useUiStore } from '@/store/ui'
import { useSessionStore } from '@/store/session'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import type { WsConnection } from '@/lib/ws'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { queryClient } from '@/lib/queryClient'
import type { Agent, Session, Workspace } from '@/lib/api'

beforeAll(() => {
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {}
  }
})

const mockSelectSession = vi.fn()
vi.mock('@/components/chat/useSelectSession', () => ({
  useSelectSession: () => mockSelectSession,
}))
const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn(),
    fetchSessions: vi.fn(),
    fetchWorkspaces: vi.fn(),
    fetchWorkspace: vi.fn(),
    deleteSession: vi.fn(),
  }
})

import { fetchAgents, fetchSessions, fetchWorkspaces, fetchWorkspace, deleteSession } from '@/lib/api'

const WS = 'ta-1832-workspace'
const CHAT_A = 'ta-1832-chat-a'
const CHAT_B = 'ta-1832-chat-b'

function session(id: string): Session {
  return {
    id, type: 'chat', agent_id: 'mia', workspace_id: WS, title: id === CHAT_A ? 'Chat A' : 'Chat B',
    status: 'active', created_at: '2026-12-03T00:00:00Z', updated_at: '2026-12-03T00:00:00Z',
    channel: 'web', partitions: [],
    stats: { tokens_in: 0, tokens_out: 0, tokens_total: 0, cost: 0, tool_calls: 0, message_count: 0 },
  } as unknown as Session
}

function makeWorkspace(): Workspace {
  return {
    id: WS, name: 'TA Workspace', status: 'active', pinned: false, pin_order: 0, task_count: 0,
    created_at: '2025-01-01T00:00:00Z', updated_at: '2025-01-01T00:00:00Z', revision: '0'.repeat(64),
  }
}

function makeAgent(): Agent {
  return {
    id: 'mia', name: 'Mia', type: 'core', locked: false, needs_model: false, status: 'active',
    model: 'anthropic/claude-3.5-haiku', description: 'Assistant', soul: '',
    max_tool_iterations: 20, max_tool_iterations_source: 'global', max_tool_iterations_override_ignored: false,
    memory_enabled: true, revision: '0'.repeat(64), figure: 'Omnipus', role: 'general',
  }
}

function renderModal() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <SearchModal />
    </QueryClientProvider>,
  )
}

/** Queue `count` offline messages for chat A through the real send path, and
 * STAY offline: restoring the connection re-drains the queues (the store's
 * reconnect path), which would empty the fixture before the deletion. */
function queueForChatA(count: number, sender: WsConnection) {
  act(() => {
    useConnectionStore.setState({ connection: sender, isConnected: true })
    useWorkspacesStore.setState({ activeWorkspaceId: WS })
    useSessionStore.getState().setActiveSession(CHAT_A, 'mia', 'core')
    useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting' })
    for (let i = 0; i < count; i += 1) useChatStore.getState().sendMessage(`queued message ${i + 1}`)
    useSessionStore.getState().setActiveSession(CHAT_B, 'mia', 'core')
  })
  const state = useChatStore.getState()
  const queued = [...state.pendingDrainQueue, ...state.outboundQueue].filter(
    (item) => typeof item !== 'string' && item.targetSessionId === CHAT_A,
  )
  expect(queued, `fixture: ${count} offline message(s) queued for chat A`).toHaveLength(count)
}

/** Delete chat A through the real modal flow: row action, confirm dialog, Delete. */
async function deleteChatAThroughTheModal(user: ReturnType<typeof userEvent.setup>) {
  await waitFor(() => expect(screen.getByText('Chat A')).toBeInTheDocument())
  await user.click(screen.getByRole('button', { name: 'Delete Chat A' }))
  expect(screen.getByText('Delete "Chat A"?')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(deleteSession).toHaveBeenCalledWith(CHAT_A))
}

beforeEach(() => {
  vi.mocked(fetchAgents).mockReset().mockResolvedValue([makeAgent()])
  vi.mocked(fetchWorkspaces).mockReset().mockResolvedValue([makeWorkspace()])
  vi.mocked(fetchWorkspace).mockReset().mockResolvedValue(makeWorkspace())
  vi.mocked(fetchSessions).mockReset().mockResolvedValue([session(CHAT_A), session(CHAT_B)])
  vi.mocked(deleteSession).mockReset().mockResolvedValue({ success: true })
  mockSelectSession.mockClear()
  mockNavigate.mockClear()
  act(() => {
    useUiStore.setState({ searchModalOpen: true, searchModalWorkspaceFilter: null, searchModalAgentFilter: null, searchModalMode: 'sessions', toasts: [] })
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    queryClient.clear()
    localStorage.clear()
  })
})

describe('#1832 Q132 A: deleting a chat with queued messages drops them and says so once', () => {
  it('one queued message: the search window says the singular line, inline, not a pop-up', async () => {
    const user = userEvent.setup()
    queueForChatA(1, { send: vi.fn<WsConnection['send']>().mockReturnValue(true) } as unknown as WsConnection)
    renderModal()
    await deleteChatAThroughTheModal(user)

    const notice = await screen.findByTestId('deleted-chat-queue-notice', undefined, { timeout: 3000 })
    expect(notice).toHaveTextContent('The deleted chat had 1 queued message. It was not sent.')
    // Inline callout in the search window (voice R-PU-5), never a pop-up.
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(screen.queryByRole('dialog', { name: /queued message/i })).toBeNull()
  })

  it('several queued messages: the plural line with the count', async () => {
    const user = userEvent.setup()
    queueForChatA(2, { send: vi.fn<WsConnection['send']>().mockReturnValue(true) } as unknown as WsConnection)
    renderModal()
    await deleteChatAThroughTheModal(user)

    const notice = await screen.findByTestId('deleted-chat-queue-notice', undefined, { timeout: 3000 })
    expect(notice).toHaveTextContent('The deleted chat had 2 queued messages. They were not sent.')
  })

  it('SFH-8: the notice shows once — reopening the search window does not show it again', async () => {
    const user = userEvent.setup()
    queueForChatA(1, { send: vi.fn<WsConnection['send']>().mockReturnValue(true) } as unknown as WsConnection)
    renderModal()
    await deleteChatAThroughTheModal(user)
    await screen.findByTestId('deleted-chat-queue-notice', undefined, { timeout: 3000 })

    act(() => {
      useUiStore.getState().closeSearchModal()
      useUiStore.getState().openSearchModal(WS, 'mia')
    })
    // The notice belongs to the deletion that just happened in this window;
    // once it has been shown, a later opening of the window must not repeat it.
    expect(
      screen.queryByTestId('deleted-chat-queue-notice'),
      'SFH-8: the queue-drop notice shows once, not on later openings of the search window',
    ).toBeNull()
  })
})
