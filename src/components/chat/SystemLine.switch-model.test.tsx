// Notifications spec §7.6: "Switch model" on a failed reply opens the
// composer's model picker. In the open chat it opens at once; for another
// chat the chat opens first, then the picker. A group chat has no model
// picker, so its failed reply shows no link.

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import * as React from 'react'
import { act } from 'react'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import type { WsConnection } from '@/lib/ws'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
}
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function () {}
}

const routerNavigate = vi.hoisted(() => vi.fn().mockResolvedValue(undefined))
const CONNECTED_PROVIDERS = vi.hoisted(() => [
  { id: 'openrouter', name: 'openrouter', display_name: 'OpenRouter', status: 'connected', models: ['z-ai/glm-5.2', 'openai/gpt-4o'] },
])

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock())

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: (opts: { queryKey?: readonly unknown[] }) => ({
      data: opts?.queryKey?.[0] === 'providers' ? CONNECTED_PROVIDERS : queryDataWithEmptyHistory(opts?.queryKey),
      isError: false,
      refetch: vi.fn(),
    }),
    useMutation: () => ({ mutate: vi.fn(), isPending: false }),
    useQueryClient: () => ({ invalidateQueries: vi.fn(), removeQueries: vi.fn() }),
  }
})

vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: routerNavigate }),
  useSearch: () => ({}),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

import { emptyHistoryPage, queryDataWithEmptyHistory, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
    fetchSessionDetail: vi.fn(async (sessionId: string) => ({ id: sessionId })),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
    fetchProviders: vi.fn().mockResolvedValue([]),
    uploadFiles: vi.fn(),
  }
})

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
vi.mock('./markdown-text', () => ({ MarkdownText: () => null }))
vi.mock('./tools/GenericToolCall', () => ({ GenericToolCall: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))

import { OmnipusComposer } from './ChatScreen'
import { FailedReplyLine } from './SystemLine'
import { ConversationKindContext } from './conversationSource'
import type { ChatMessage } from '@/store/chat/types'

const OPEN_CHAT = 'switch-open-chat'

function failed(sessionId: string): Pick<ChatMessage, 'id' | 'content' | 'errorCode' | 'session_id'> {
  return { id: `failed-${sessionId}`, content: 'This model is no longer available.', errorCode: 'model_retired', session_id: sessionId }
}

beforeEach(() => {
  routerNavigate.mockClear()
  act(() => {
    useChatStore.setState({ messages: [], isStreaming: false, isReplaying: false, toolCalls: {}, outboundQueue: [], pendingDrainQueue: [] })
    useConnectionStore.setState({
      connection: { send: vi.fn().mockReturnValue(true) } as unknown as WsConnection,
      isConnected: true,
      connectionError: null,
      reconnectPhase: null,
      reconnectAttempt: 0,
    })
    useSessionStore.setState({ activeSessionId: OPEN_CHAT, activeAgentId: 'mia', activeAgentType: null, workspaceEntry: null, resolvingSessionForWorkspace: {} })
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-product' })
    useUiStore.setState({ modelSelectorOpen: false })
  })
})

describe('Switch model opens the model picker', () => {
  it('opens the real composer model list in the open chat', async () => {
    render(
      <>
        <FailedReplyLine message={failed(OPEN_CHAT)} />
        <OmnipusComposer />
      </>,
    )
    await waitFor(() => expect(screen.getByTestId('composer-model-selector')).toBeInTheDocument())
    expect(screen.queryByPlaceholderText(/search models/i)).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Switch model' }))

    await waitFor(() => expect(screen.getByPlaceholderText(/search models/i)).toBeInTheDocument())
    expect(routerNavigate).not.toHaveBeenCalled()
  })

  it('opens the other chat first, then its model picker', async () => {
    render(<FailedReplyLine message={failed('switch-other-chat')} />)

    fireEvent.click(screen.getByRole('button', { name: 'Switch model' }))

    await waitFor(() => expect(routerNavigate).toHaveBeenCalledTimes(1))
    expect(routerNavigate.mock.calls[0][0]).toMatchObject({ to: '/sessions/$sessionId', params: { sessionId: 'switch-other-chat' } })
    await waitFor(() => expect(useUiStore.getState().modelSelectorOpen).toBe(true))
  })

  it('shows no Switch model link in a group chat, which has no model picker', () => {
    render(
      <ConversationKindContext.Provider value="room">
        <FailedReplyLine message={failed(OPEN_CHAT)} />
      </ConversationKindContext.Provider>,
    )
    expect(screen.getByText('This model is no longer available.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Switch model' })).toBeNull()
  })
})
