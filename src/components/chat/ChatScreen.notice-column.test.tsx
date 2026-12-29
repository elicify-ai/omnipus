// ChatScreen.notice-column.test.tsx — #2059 (visual audit F07): every chat
// notice sits in ONE shared, centred column, the composer's column.
//
// Before the fix the composer sat in a centred `max-w-3xl` column while the
// read-only banner, the rate-limit, model-retry, model-silent, helper-row and
// loop notices spanned the whole chat pane, and the connection and restart
// notices were centred on the pane rather than on that column.
//
// The contract pinned here: each notice's nearest `[data-chat-column]`
// ancestor exists, carries the shared column classes (centred, max-w-3xl,
// the composer's inset), and the composer card itself sits in the same kind
// of column. The notice components are replaced by sentinels — their own
// rendering is covered by their own files; this file is about WHERE
// ChatScreen puts them.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import * as React from 'react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { emptySessionState } from '@/store/chat/session'

const { historyRead, sentinel } = vi.hoisted(() => ({
  historyRead: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
  // Each notice renders a fixed test id so its placement is queryable.
  sentinel: async (id: string) => {
    const { createElement } = await import('react')
    return () => createElement('div', { 'data-testid': id })
  },
}))

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock())

vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }),
  useNavigate: () => vi.fn(),
  useSearch: () => ({}),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSessionMessages: historyRead,
    fetchAboutInfo: vi.fn().mockResolvedValue({}),
    createSession: vi.fn(),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
  }
})

vi.mock('./historical-markdown', () => ({
  HistoricalMessageMarkdown: ({ content }: { content: string }) =>
    React.createElement('div', { 'data-testid': 'historical-markdown' }, content),
}))
vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./tools/GenericToolCall', () => ({ GenericToolCall: () => null }))
vi.mock('./markdown-text', () => ({ MarkdownText: () => React.createElement('div', {}) }))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

vi.mock('./RateLimitIndicator', async (importOriginal) => ({ ...(await importOriginal<object>()), RateLimitIndicator: await sentinel('notice-rate-limit') }))
vi.mock('./ProviderRetryIndicator', async (importOriginal) => ({ ...(await importOriginal<object>()), ProviderRetryIndicator: await sentinel('notice-provider-retry') }))
vi.mock('./ProviderWaitingIndicator', async (importOriginal) => ({ ...(await importOriginal<object>()), ProviderWaitingIndicator: await sentinel('notice-provider-waiting') }))
vi.mock('./ProviderHelperRows', async (importOriginal) => ({ ...(await importOriginal<object>()), ProviderHelperRows: await sentinel('notice-helper-rows') }))
vi.mock('./GoalIndicator', async (importOriginal) => ({ ...(await importOriginal<object>()), GoalIndicator: await sentinel('notice-loop') }))
vi.mock('./ConnectionStatus', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./ConnectionStatus')>()
  return {
    ...actual,
    ChatConnectionNotice: await sentinel('notice-connection'),
    RestartInterruptedNotice: await sentinel('notice-restart'),
  }
})

import { ChatScreen } from './ChatScreen'

const SID = 'test-session-notice-column'

function seedNotices(): void {
  const messages: ChatMessage[] = [
    { id: 'u1', role: 'user', status: 'done', content: 'hello', timestamp: new Date().toISOString() },
  ]
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...emptySessionState(),
        ...bucket,
        isStreaming: true,
        isReplaying: false,
        replayCompletedForSession: SID,
      },
    },
    messages,
    isStreaming: true,
    isReplaying: false,
    replayCompletedForSession: SID,
    // Only presence matters: the indicators are sentinels.
    rateLimitEvent: { scope: 'agent', resource: 'llm_calls', policyRule: 'r', retryAfterSeconds: 5 } as never,
    providerRetryEvent: { provider: 'p', model: 'm', retryAt: '', sentAt: '', receivedAt: '', attempt: 1, maxAttempts: 3 } as never,
    providerStatusEvent: { silentSince: '', sentAt: '', receivedAt: '', stallAt: '', attempt: 1, maxAttempts: 3 } as never,
    loopStatus: { state: 'running' } as never,
  }))
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
}

async function renderScreen(): Promise<HTMLElement> {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  let container!: HTMLElement
  await act(async () => {
    container = render(
      <QueryClientProvider client={client}>
        <ChatScreen agentRemoved />
      </QueryClientProvider>,
    ).container
  })
  return container
}

/** The shared column: centred, the composer's width, the composer's inset. */
function expectInSharedColumn(el: Element | null, what: string): HTMLElement {
  expect(el, `${what} is rendered`).not.toBeNull()
  const column = el!.closest<HTMLElement>('[data-chat-column]')
  expect(column, `${what} sits in the shared chat column`).not.toBeNull()
  const classes = column!.className.split(/\s+/)
  expect(classes, `${what}: column is centred`).toContain('mx-auto')
  expect(classes, `${what}: column is the composer's width`).toContain('max-w-3xl')
  expect(classes, `${what}: column has the composer's inset`).toContain('px-[var(--space-3)]')
  return column!
}

describe('ChatScreen — every notice sits in the one shared chat column (#2059 F07)', () => {
  beforeEach(() => {
    useConnectionStore.setState({
      isConnected: false,
      liteMode: false,
      reconnectPhase: null,
      reconnectAttempt: 0,
      connectionError: null,
      connection: null,
    })
    historyRead.mockResolvedValue(emptyHistoryPage(SID))
    vi.stubGlobal('ResizeObserver', undefined)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('composer, banner and every above-composer notice share the column', async () => {
    seedNotices()
    const container = await renderScreen()
    const q = (id: string) => container.querySelector(`[data-testid="${id}"]`)

    expectInSharedColumn(q('composer-card'), 'composer card')
    expectInSharedColumn(q('agent-removed-banner'), 'read-only banner')
    for (const id of [
      'notice-connection',
      'notice-restart',
      'notice-rate-limit',
      'notice-provider-retry',
      'notice-provider-waiting',
      'notice-helper-rows',
      'notice-loop',
    ]) {
      expectInSharedColumn(q(id), id)
    }
  })

  it('no notice falls back to a pane-wide box: the banner is not a full-bleed strip', async () => {
    seedNotices()
    const container = await renderScreen()
    const banner = container.querySelector<HTMLElement>('[data-testid="agent-removed-banner"]')
    expect(banner).not.toBeNull()
    // The banner's own box must not be the chat surface's direct child (a
    // full-width strip); it lives inside the column.
    expect(banner!.parentElement?.hasAttribute('data-active-session-id')).toBe(false)
  })
})
