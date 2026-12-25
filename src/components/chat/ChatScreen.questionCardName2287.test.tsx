// #2287 — screen level: the real ChatScreen shows the agent NAME on a pending
// question card, never the opaque id. Kills the mutant "ChatScreen no longer
// passes its agent list to AskUserQuestionThreadTail" (found by the R5 audit).
// Harness copied from ChatScreen.reply-label.test.tsx (same mocks and seeding).

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, waitFor } from '@testing-library/react'
import * as React from 'react'
import { act } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, useMessagePartText } from '@assistant-ui/react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { useToolApprovalStore } from '@/store/toolApproval'
import type { AskUserQuestionCard as AskCard } from '@/lib/api/generated/asyncapi-types'

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

vi.stubGlobal('ResizeObserver', ResizeObserverStub)
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function () {}
}
if (typeof Element !== 'undefined' && !Element.prototype.scrollTo) {
  Element.prototype.scrollTo = function () {}
}

import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([
      { id: 'agent_01JXQZ7K3M9V2T8R5N4B6C1D0E', name: 'Mia', color: '#6E8BA8', icon: 'lightbulb', figure: 'Omnipus', role: 'general' },
      { id: 'agent-jim', name: 'Jim', color: '#4F8A80', icon: 'graph', figure: 'Man', role: 'general' },
    ]),
    fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
  }
})

vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }),
  useSearch: () => ({}),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
vi.mock('./ActivityBar', () => ({ ActivityBar: () => null }))
vi.mock('./tools/GenericToolCall', () => ({ GenericToolCall: () => null }))
vi.mock('./composer/AgentPicker', () => ({ AgentPicker: () => null }))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('./markdown-text', () => ({
  MarkdownText: () => {
    const { text } = useMessagePartText()
    return React.createElement('span', { 'data-testid': 'assistant-text' }, text)
  },
}))

import { ChatScreen } from './ChatScreen'

function Providers({ children }: { children: React.ReactNode }) {
  const queryClientRef = React.useRef<QueryClient | null>(null)
  if (!queryClientRef.current) {
    queryClientRef.current = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  }
  const runtime = useOmnipusRuntime()
  return (
    <QueryClientProvider client={queryClientRef.current}>
      <AssistantRuntimeProvider runtime={runtime}>{children}</AssistantRuntimeProvider>
    </QueryClientProvider>
  )
}

function seedMessages(sid: string, messages: ChatMessage[], flags: { streaming: boolean; replaying: boolean }, pendingAsk?: AskCard) {
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [sid]: {
        ...((s.sessionsById ?? {})[sid] ?? {}),
        ...bucket,
        isStreaming: flags.streaming,
        isReplaying: flags.replaying,
        replayCompletedForSession: sid,
        toolCalls: {},
        toolCallOrder: [],
        textAtToolCallStart: {},
        toolCallOwnerMessageId: {},
        goalStatus: null,
        goalPills: {},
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
    isStreaming: flags.streaming,
    isReplaying: flags.replaying,
    replayCompletedForSession: sid,
    toolCalls: {},
    toolCallOrder: [],
    textAtToolCallStart: {},
    goalStatus: null,
    goalPills: {},
    pendingAsk: pendingAsk ?? null,
  }))
  useSessionStore.setState({ activeSessionId: sid, activeAgentId: 'agent_01JXQZ7K3M9V2T8R5N4B6C1D0E' })
  useConnectionStore.setState({
    connection: null,
    isConnected: true,
    connectionError: null,
    reconnectPhase: null,
    reconnectAttempt: 0,
  })
}

async function mount(): Promise<HTMLElement> {
  let container!: HTMLElement
  await act(async () => {
    const result = render(
      <Providers>
        <ChatScreen />
      </Providers>,
    )
    container = result.container
  })
  return container
}


const AGENT_ID = 'agent_01JXQZ7K3M9V2T8R5N4B6C1D0E'

const ask: AskCard = {
  card_id: 'ask_screen_2287',
  session_id: 'sid-ask',
  agent_id: AGENT_ID,
  status: 'pending',
  created_at: '2026-12-25T01:00:00Z',
  questions: [
    { header: 'Scope', question: 'Which emails?', options: [{ label: 'Only unanswered' }, { label: 'All' }] },
  ],
}

beforeEach(() => {
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setVerboseChatEnabled(false)
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
  useChatStore.setState({ pendingAsk: null })
})

describe('ChatScreen question card — agent name, not id (#2287)', () => {
  it('shows the name from the agent list in the header and the screen-reader label; the id appears nowhere', async () => {
    const sid = 'sid-ask'
    seedMessages(sid, [
      { id: `${sid}_user`, role: 'user', content: 'hi', timestamp: new Date().toISOString(), status: 'done' },
    ], { streaming: false, replaying: false }, ask)
    const container = await mount()
    const card = await waitFor(() => {
      const el = container.querySelector('[data-testid="ask-user-question-card"]')
      expect(el).toBeTruthy()
      return el as HTMLElement
    })
    await waitFor(() => expect(card).toHaveAttribute('aria-label', 'Questions from Mia'))
    expect(card).toHaveTextContent('Mia needs your input')
    expect(card.textContent ?? '').not.toContain(AGENT_ID)
  })
})
