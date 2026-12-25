/**
 * ChatScreen.error-detail.test.tsx — ADR-051 disclosure parity for the
 * VIRTUALIZED / historical render path
 * (src/components/chat/ChatScreen.tsx :: VirtualAssistantMessageRow).
 *
 * Mirrors MessageItem.error-detail.test.tsx but exercises the replay path:
 *   Verbose off → disclosure ABSENT from DOM.
 *   Verbose on  → disclosure visible with the detail content.
 *   Non-error / legacy-error messages never mount it.
 *
 * Uses the PlainMessageList fallback (no ResizeObserver in jsdom), which
 * routes every message through VirtualAssistantMessageRow — the exact
 * render path a reloaded session uses.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act } from '@testing-library/react'
import * as React from 'react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { parseFrameSafe, type WsConnection } from '@/lib/ws'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'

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
    fetchAboutInfo: vi.fn().mockResolvedValue({}),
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
    React.createElement('div', { 'data-testid': 'generic-tool-call-badge' }, toolName),
}))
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

const SID = 'test-session-error-detail'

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
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
}

const errMsg = (overrides: Partial<ChatMessage>): ChatMessage => ({
  id: 'msg_err',
  role: 'assistant',
  content: 'Something failed.',
  timestamp: '2026-03-29T10:00:00Z',
  status: 'error',
  ...overrides,
} as ChatMessage)

beforeEach(() => {
  useConnectionStore.setState({
    isConnected: true,
    liteMode: false,
    reconnectPhase: null,
    reconnectAttempt: 0,
    connectionError: null,
    connection: null,
  })
  // Force PlainMessageList fallback so VirtualAssistantMessageRow renders.
  vi.unstubAllGlobals()
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  ;(globalThis as any).ResizeObserver = undefined
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
})

afterEach(() => {
  vi.unstubAllGlobals()
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
})

describe('VirtualAssistantMessageRow — ADR-051 "Technical details" disclosure (historical/replay render)', () => {
  it('does NOT mount the disclosure when verboseChatEnabled is false', async () => {
    seedBucket([errMsg({ errorCode: 'provider_rejected', errorDetail: '400 bad_request' })])

    let container!: HTMLElement
    await act(async () => {
      const result = render(<ChatScreen />)
      container = result.container
    })

    expect(container.querySelector('[data-testid="error-detail-disclosure"]')).toBeNull()
    expect(container.textContent).not.toContain('400 bad_request')
    expect(container.textContent).not.toContain('Technical details')
  })

  it('mounts the disclosure with the detail content when verboseChatEnabled is true', async () => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    seedBucket([errMsg({ errorCode: 'provider_rejected', errorDetail: '400 bad_request from provider' })])

    let container!: HTMLElement
    await act(async () => {
      const result = render(<ChatScreen />)
      container = result.container
    })

    const disclosure = container.querySelector('[data-testid="error-detail-disclosure"]')
    expect(disclosure).toBeTruthy()
    expect(disclosure!.textContent).toContain('Technical details')
    expect(disclosure!.textContent).toContain('400 bad_request from provider')
  })

  // Notifications spec §12.2 rows L3 and L9, FR-041: Verbose shows the details
  // collapsed, Debug shows them open, also for a reloaded reply.
  it('keeps the disclosure collapsed at Verbose and opens it at Debug', async () => {
    seedBucket([errMsg({ errorCode: 'provider_rejected', errorDetail: '400 bad_request from provider' })])
    const openAt = async (detailLevel: 'verbose' | 'debug') => {
      useChatPreferencesStore.setState({ detailLevel })
      let view!: ReturnType<typeof render>
      await act(async () => {
        view = render(<ChatScreen />)
      })
      const open = view.container.querySelector('[data-testid="error-detail-disclosure"]')?.hasAttribute('open')
      view.unmount()
      return open
    }

    expect(await openAt('verbose')).toBe(false)
    expect(await openAt('debug')).toBe(true)
  })

  it('does NOT mount the disclosure for a legacy error message (no typed errorCode)', async () => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    seedBucket([errMsg({ errorCode: undefined, errorDetail: undefined })])

    let container!: HTMLElement
    await act(async () => {
      const result = render(<ChatScreen />)
      container = result.container
    })

    expect(container.querySelector('[data-testid="error-detail-disclosure"]')).toBeNull()
  })

  it('does NOT mount the disclosure on a non-error assistant message', async () => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    seedBucket([
      {
        ...errMsg({ status: 'done', errorCode: 'network', errorDetail: 'leaked' }),
      },
    ])

    let container!: HTMLElement
    await act(async () => {
      const result = render(<ChatScreen />)
      container = result.container
    })

    expect(container.querySelector('[data-testid="error-detail-disclosure"]')).toBeNull()
  })

  it('caps the rendered detail at 512 chars', async () => {
    useChatPreferencesStore.setState({ detailLevel: 'verbose' })
    seedBucket([errMsg({ errorCode: 'network', errorDetail: 'y'.repeat(1000) })])

    let container!: HTMLElement
    await act(async () => {
      const result = render(<ChatScreen />)
      container = result.container
    })

    const pre = container.querySelector('[data-testid="error-detail-disclosure"] pre')
    expect(pre).toBeTruthy()
    expect(pre!.textContent!.length).toBe(512)
  })
})

// Notifications spec FR-042 / S-64: at Debug, the Technical details of a failed
// reply show the chat ID and the turn ID when they are known; a line is left out
// when its value is not known.
describe('Debug "Technical details" — chat ID and turn ID (S-64)', () => {
  const debugDetails = async (message: ChatMessage) => {
    useChatPreferencesStore.setState({ detailLevel: 'debug' })
    seedBucket([message])
    let view!: ReturnType<typeof render>
    await act(async () => {
      view = render(<ChatScreen />)
    })
    return view.container.querySelector('[data-testid="error-detail-disclosure"]')
  }
  const CHAT_ID_LINE = new RegExp(`chat id\\W+${SID}`, 'i')

  it('shows the chat ID and the turn ID of a failed reply', async () => {
    const details = await debugDetails(errMsg({ errorCode: 'provider_rejected', errorDetail: '400 bad_request', turnId: 'turn-77' }))

    expect(details, 'Debug shows the Technical details of a failed reply').not.toBeNull()
    expect(details!.textContent).toMatch(CHAT_ID_LINE)
    expect(details!.textContent).toMatch(/turn id\W+turn-77/i)
  })

  it('leaves the turn ID line out when the turn is not known', async () => {
    const details = await debugDetails(errMsg({ errorCode: 'provider_rejected', errorDetail: '400 bad_request' }))

    expect(details, 'Debug shows the Technical details of a failed reply').not.toBeNull()
    expect(details!.textContent).toMatch(CHAT_ID_LINE)
    expect(details!.textContent).not.toMatch(/turn id/i)
  })

  it('shows the ids of a failed reply that carries no error detail (as after a reload)', async () => {
    const details = await debugDetails(errMsg({ errorCode: 'provider_rejected', turnId: 'turn-78' }))

    expect(details, 'the ids exist, so Debug shows them').not.toBeNull()
    expect(details!.textContent).toMatch(CHAT_ID_LINE)
    expect(details!.textContent).toMatch(/turn id\W+turn-78/i)
  })

  // The real path: the message is sent, the server names the turn
  // (turn_started), and the provider refuses the key before any word of the
  // reply arrives. The error frame itself names no turn.
  it('names the turn of a reply that failed before its first word', async () => {
    useChatPreferencesStore.setState({ detailLevel: 'debug' })
    // A chat as the store opens it: the composer's send path reads its history state.
    act(() => useChatStore.setState((s) => ({ sessionsById: { ...s.sessionsById, [SID]: emptySessionState() } })))
    seedBucket([])
    const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
    act(() => {
      // A send-only stand-in for the socket: the test reads the frames it records.
      useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
      useConnectionStore.getState().setConnected(true)
    })
    act(() => useChatStore.getState().sendMessage('What is the weather today?'))
    expect(sender.send, 'the message was sent').toHaveBeenCalled()

    const sentence = 'OpenRouter rejected the API key. Check the key in Settings → Providers.'
    const frames: ServerFrame[] = [
      { type: 'turn_started', session_id: SID, active_turn: { turn_id: 'turn-91', agent_id: 'agent-1', started_at: '2026-03-29T10:00:01Z' } },
      { type: 'error', session_id: SID, message: sentence, payload: { llm_error: { code: 'provider_auth_failed', message: sentence, retryable: false } } },
      { type: 'done', session_id: SID, turn_id: 'turn-91' },
    ]
    for (const frame of frames) {
      expect(parseFrameSafe(frame), `the ${frame.type} frame is valid under the contract`).not.toBeNull()
      act(() => useChatStore.getState().handleFrame(frame))
    }
    const rows = Object.values(useChatStore.getState().sessionsById[SID].messagesById)
    expect(rows.filter((m) => m.role === 'assistant' && m.status === 'error').map((m) => m.errorCode),
      'the reply failed before its first word').toEqual(['provider_auth_failed'])

    let view!: ReturnType<typeof render>
    await act(async () => {
      view = render(<ChatScreen />)
    })
    const details = view.container.querySelector('[data-testid="error-detail-disclosure"]')
    expect(details, 'Debug shows the Technical details of the failed reply').not.toBeNull()
    expect(details!.textContent).toMatch(CHAT_ID_LINE)
    expect(details!.textContent).toMatch(/turn id\W+turn-91/i)
  })
})
