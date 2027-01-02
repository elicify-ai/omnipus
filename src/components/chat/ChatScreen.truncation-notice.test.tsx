/**
 * ChatScreen.truncation-notice.test.tsx — ADR-087 D1/WP F.
 *
 * A cut-off answer (the provider's output-token limit truncated it before it
 * finished) must show a "(cut off at the output limit)" suffix in the same
 * muted footer slot that already renders "(interrupted)" for a cancelled
 * turn — see ADR-087 (Truncation is an outcome, not a silence) §3 D1 and
 * `src/lib/truncation.ts`'s `getMessageStatusSuffix`.
 *
 * This test seeds `ChatMessage`s directly into the chat store (the same
 * shape `rawToMessage`/the WS replay reducer produce) and renders the real
 * `ChatScreen`, forcing the ResizeObserver-unavailable `PlainMessageList`
 * fallback so `VirtualAssistantMessageRow` renders every message
 * deterministically without jsdom geometry patching — same technique as
 * `ChatScreen.f4-ghost-thinking-indicator.test.tsx` (mock scaffolding
 * copied from there).
 */

import { llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act, screen, within } from '@testing-library/react'
import * as React from 'react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock())

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: (opts: { queryKey?: readonly unknown[] }) => ({ data: queryDataWithEmptyHistory(opts?.queryKey), isError: false, refetch: vi.fn() }),
    useMutation: () => ({ mutate: vi.fn(), isPending: false }),
    useQueryClient: () => ({ invalidateQueries: vi.fn(), removeQueries: vi.fn() }),
  }
})

vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }),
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
    fetchAboutInfo: vi.fn().mockResolvedValue({ preview_port: 5001 }),
    createSession: vi.fn(),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
    isApiError: vi.fn().mockReturnValue(false),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
  }
})

vi.mock('./historical-markdown', () => ({
  HistoricalMessageMarkdown: ({ content }: { content: string }) =>
    React.createElement('div', { 'data-testid': 'historical-markdown' }, content),
}))

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
vi.mock('./tools/GenericToolCall', () => ({
  GenericToolCall: ({ toolName }: { toolName: string }) =>
    React.createElement('div', { 'data-testid': 'tool-call-badge' }, toolName),
}))
vi.mock('./IframePreview', () => ({ IframePreview: () => null }))
vi.mock('./markdown-text', () => ({
  MarkdownText: () => React.createElement('div', {}),
}))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

import { ChatScreen } from './ChatScreen'

const SID = 'test-session-truncation-notice'

function seedBucket(messages: ChatMessage[]): void {
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...((s.sessionsById ?? {})[SID] ?? {}),
        ...bucket,
        isStreaming: false,
        isReplaying: false,
        replayCompletedForSession: SID,
        toolCalls: {},
        toolCallOrder: [],
        textAtToolCallStart: {},
        sessionTokens: 0,
        sessionCost: 0,
        rateLimitEvent: null,
        lastUserMessageAt: null,
        cancelStage: null,
        lastReceivedEventTime: null,
        trimmedCount: 0,
      },
    },
    messages,
    isStreaming: false,
    isReplaying: false,
    replayCompletedForSession: SID,
  }))
}

beforeEach(() => {
  useConnectionStore.setState({
    isConnected: true,
    liteMode: false,
    reconnectPhase: null,
    reconnectAttempt: 0,
    connectionError: null,
    connection: null,
  })
  vi.unstubAllGlobals()
  // Forces PlainMessageList (ResizeObserver-unavailable fallback), which
  // renders every message through VirtualAssistantMessageRow directly, with
  // no jsdom-geometry patching needed. See file header.
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  ;(globalThis as any).ResizeObserver = undefined

  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
  act(() => {
    useChatStore.getState().resetSession()
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('ADR-087 D1 / U6 — truncation notice belongs only to its historical message row', () => {
  it('shows "(cut off at the output limit)" for a max_output_tokens truncated assistant message', async () => {
    const now = new Date().toISOString()
    const msg: ChatMessage = {
      id: 'msg_cutoff',
      role: 'assistant',
      content: 'The answer starts here and then stops abruptly',
      timestamp: now,
      status: 'done',
      truncated: true,
      truncationReason: 'max_output_tokens',
    }
    seedBucket([msg])

    await act(async () => {
      render(<ChatScreen />)
    })

    // U6 replaces the detached fallback oracle with the actual message.
    expect(within(screen.getByTestId('assistant-message')).getByText('(cut off at the output limit)', { exact: true })).toBeInTheDocument()
    expect(screen.getAllByText('(cut off at the output limit)', { exact: true })).toHaveLength(1)
    expect(screen.queryByTestId('truncated-marker')).toBeNull()
    expect(screen.queryByText('(interrupted)')).toBeNull()
    expect(screen.queryByTestId('interrupted-marker')).toBeNull()
  })

  it('D1 precedence: an interrupted AND truncated(max_output_tokens) message shows only the Stop sentence', async () => {
    const now = new Date().toISOString()
    const msg: ChatMessage = {
      id: 'msg_both',
      role: 'assistant',
      content: 'Cancelled after streaming this much',
      timestamp: now,
      status: 'interrupted',
      truncated: true,
      truncationReason: 'max_output_tokens',
    }
    seedBucket([msg])

    await act(async () => {
      render(<ChatScreen />)
    })

    expect(within(screen.getByTestId('assistant-message')).getByText(llmErrorUserMessages.turn_canceled, { exact: true })).toBeInTheDocument()
    expect(screen.getAllByText(llmErrorUserMessages.turn_canceled, { exact: true })).toHaveLength(1)
    expect(screen.queryByTestId('interrupted-marker')).toBeNull()
    expect(screen.queryByTestId('truncated-marker')).toBeNull()
    expect(screen.queryByText('(cut off at the output limit)')).toBeNull()
  })

  it('D4a: a truncated entry with EMPTY content still renders its row (not collapsed/hidden) with the no-answer notice', async () => {
    const now = new Date().toISOString()
    const msg: ChatMessage = {
      id: 'msg_empty_cutoff',
      role: 'assistant',
      content: '',
      timestamp: now,
      status: 'done',
      truncated: true,
      truncationReason: 'max_output_tokens',
    }
    seedBucket([msg])

    await act(async () => {
      render(<ChatScreen />)
    })

    // The bubble row itself must still mount (not skipped for empty content).
    expect(document.querySelector('[data-message-id="msg_empty_cutoff"]')).not.toBeNull()
    const row = screen.getByTestId('assistant-message')
    expect(row).toBeVisible()
    expect(within(row).getByText('No answer: the model reached its output limit before it could answer. Choose another model, then send your message again.', { exact: true })).toBeVisible()
    expect(screen.getAllByTestId('no-answer-notice')).toHaveLength(1)
    expect(screen.queryByText('(cut off at the output limit)', { exact: true })).toBeNull()
    expect(screen.queryByTestId('truncated-marker')).toBeNull()
  })
})
