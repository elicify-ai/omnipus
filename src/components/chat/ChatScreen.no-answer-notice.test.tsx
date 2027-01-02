/**
 * ChatScreen.no-answer-notice.test.tsx
 *
 * The model reached its output limit before it could answer, so the turn ended
 * without one. The chat then says so in place of the answer and names
 * what helps, instead of the grey "(cut off at the output limit)" line. That
 * line stays for an answer that has text.
 *
 * Real frames through the real store reducers, real ChatScreen; set-up copied
 * from ChatScreen.truncation-notice-live.test.tsx.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act, screen, within } from '@testing-library/react'
import * as React from 'react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'

const { CATALOG } = vi.hoisted(() => ({
  CATALOG: {
    providers: [{
      id: 'openrouter',
      models: [
        { id: 'thinks-in-levels', reasoning: { levels: ['low', 'high'], switch: false } },
        { id: 'thinks-its-own-way', reasoning: { levels: [], switch: false } },
        { id: 'plain', reasoning: null },
      ],
    }],
  },
}))

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock())

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: (opts: { queryKey?: readonly unknown[] }) => ({ data: opts?.queryKey?.join('/') === 'providers/catalog' ? CATALOG : queryDataWithEmptyHistory(opts?.queryKey), isError: false, refetch: vi.fn() }),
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
import { hasNoAnswerAtOutputLimit } from '@/lib/truncation'

const SID = 'test-session-no-answer-notice'

/** Seed a genuinely LIVE bucket: a streaming placeholder with NO
 * truncated/truncationReason pre-baked — those must arrive via the `done`
 * frame reducer, not the fixture. */
function seedLiveStreamingBucket(content: string): void {
  const placeholder: ChatMessage = {
    id: 'live-bubble-1',
    role: 'assistant',
    content,
    timestamp: new Date().toISOString(),
    status: 'streaming',
    isStreaming: true,
    agentId: 'agent-1',
  }
  const bucket = makeBucketMessages([placeholder])
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...((s.sessionsById ?? {})[SID] ?? {}),
        ...bucket,
        isStreaming: true,
        isReplaying: false,
        replayCompletedForSession: null,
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
    messages: [placeholder],
    isStreaming: true,
    isReplaying: false,
    replayCompletedForSession: null,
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
  // Forces PlainMessageList (ResizeObserver-unavailable fallback) — same
  // technique as the sibling replay-path suite.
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

const OLD_LINE = '(cut off at the output limit)'
const NO_ANSWER = 'No answer: the model reached its output limit before it could answer. '
const WITH_LEVEL = `${NO_ANSWER}Choose a lower effort level or another model, then send your message again.`
const WITHOUT_LEVEL = `${NO_ANSWER}Choose another model, then send your message again.`

type Frame = Parameters<ReturnType<typeof useChatStore.getState>['handleFrame']>[0]
const frames = (...list: Frame[]) => act(async () => { for (const f of list) useChatStore.getState().handleFrame(f) })
const endedAtLimit: Frame = {
  type: 'done', session_id: SID,
  stats: { tokens: 32768, cost: 0.01, truncated: true, truncation_reason: 'max_output_tokens' },
}
const step = (id: string): Frame[] => [
  { type: 'tool_call_start', call_id: id, tool: 'read_file', params: { path: '/a.txt' }, session_id: SID },
  { type: 'tool_call_result', call_id: id, tool: 'read_file', result: { content: 'hello' }, status: 'success', session_id: SID },
]
const chatModel = (nextModel: string | null, nextModelProvider: string | null = 'openrouter') =>
  act(() => { useChatStore.setState({ nextModel, nextModelProvider }) })

async function openLive(content: string) {
  seedLiveStreamingBucket(content)
  await act(async () => { render(<ChatScreen />) })
  expect(screen.queryByTestId('no-answer-notice'), 'nothing is said while the turn runs').toBeNull()
}

function expectNotice(text: string) {
  const row = screen.getAllByTestId('assistant-message').at(-1)!
  expect(within(row).getByTestId('no-answer-notice')).toHaveTextContent(text, { normalizeWhitespace: true })
  expect(within(row).getByTestId('no-answer-notice').textContent).toBe(text)
  expect(screen.getAllByTestId('no-answer-notice')).toHaveLength(1)
  expect(screen.queryByText(OLD_LINE), 'the grey line is replaced, not doubled').toBeNull()
}

describe('a turn that ends at the output limit without an answer', () => {
  it('names the effort level when the model of this chat has one', async () => {
    chatModel('thinks-in-levels')
    await openLive('')
    await frames(endedAtLimit)
    expectNotice(WITH_LEVEL)
  })

  it.each([
    ['a model that does not think', 'plain'],
    ['a model whose level cannot be changed', 'thinks-its-own-way'],
    ['a model that is not in the list', 'home-made'],
    ['no known model', null],
  ])('names only another model for %s', async (_name, model) => {
    chatModel(model)
    await openLive('')
    await frames(endedAtLimit)
    expectNotice(WITHOUT_LEVEL)
  })

  it('an answer of white space only counts as no answer', async () => {
    chatModel('thinks-in-levels')
    await openLive(' \n\n\t ')
    await frames(endedAtLimit)
    expectNotice(WITH_LEVEL)
  })

  it('an answer with text keeps the grey line and gets no notice', async () => {
    chatModel('thinks-in-levels')
    await openLive('Here is the start of')
    await frames(endedAtLimit)
    expect(screen.getAllByText(OLD_LINE, { exact: true })).toHaveLength(1)
    expect(screen.queryByTestId('no-answer-notice')).toBeNull()
  })

  it('says the same when the chat is opened again', async () => {
    chatModel('thinks-in-levels')
    await openLive('')
    act(() => { useChatStore.getState().resetSession() })
    await frames({
      type: 'replay_message', role: 'assistant', content: '', session_id: SID,
      truncated: true, truncation_reason: 'max_output_tokens',
    })
    expectNotice(WITH_LEVEL)
  })

  it('a stopped turn without text still says only "(interrupted)"', async () => {
    chatModel('thinks-in-levels')
    await openLive('')
    await frames({ type: 'done', session_id: SID, stats: { tokens: 3, cost: 0, truncated: true, truncation_reason: 'cancelled' } })
    expect(screen.getAllByText('(interrupted)', { exact: true })).toHaveLength(1)
    expect(screen.queryByTestId('no-answer-notice')).toBeNull()
  })

  it('an empty turn that did not reach the limit gets no notice', async () => {
    chatModel('thinks-in-levels')
    await openLive('')
    await frames({ type: 'done', session_id: SID, stats: { tokens: 3, cost: 0 } })
    expect(screen.queryByTestId('no-answer-notice')).toBeNull()
    expect(screen.queryByText(OLD_LINE)).toBeNull()
  })
})

describe('tool steps and the answer', () => {
  it('steps without any text: the notice stands below them', async () => {
    chatModel('thinks-in-levels')
    await openLive('')
    await frames(...step('call-1'), ...step('call-2'), endedAtLimit)
    expectNotice(WITH_LEVEL)
    const steps = [...document.querySelectorAll<HTMLElement>('[data-history-tool-row]')]
    expect(steps.map((row) => row.dataset.historyToolRow)).toEqual(['call-1', 'call-2'])
    for (const row of steps) expect(row, 'the step itself is drawn').not.toBeEmptyDOMElement()
    expect(steps[1].compareDocumentPosition(screen.getByTestId('no-answer-notice')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('text only before the last step is not the answer', async () => {
    chatModel('thinks-in-levels')
    await openLive('Let me look for the sign-in page.')
    await frames(...step('call-1'), endedAtLimit)
    expect(screen.getByText('Let me look for the sign-in page.'), 'what was said stays').toBeInTheDocument()
    expectNotice(WITH_LEVEL)
  })

  it('the same turn opened again says the same', async () => {
    chatModel('thinks-in-levels')
    await openLive('')
    act(() => { useChatStore.getState().resetSession() })
    await frames(
      { type: 'replay_message', role: 'assistant', content: 'Let me look for the sign-in page.', session_id: SID },
      ...step('call-1'),
      { type: 'replay_message', role: 'assistant', content: '', session_id: SID, truncated: true, truncation_reason: 'max_output_tokens' },
    )
    expect(screen.getByText('Let me look for the sign-in page.')).toBeInTheDocument()
    expectNotice(WITH_LEVEL)
  })

  it('text after the last step is an answer that was cut off', async () => {
    chatModel('thinks-in-levels')
    await openLive('')
    await frames(...step('call-1'), { type: 'token', content: 'The page says that', session_id: SID }, endedAtLimit)
    expect(screen.getAllByText(OLD_LINE, { exact: true })).toHaveLength(1)
    expect(screen.queryByTestId('no-answer-notice')).toBeNull()
  })

  it('a step without a known place never hides text that is there', () => {
    const cut = { role: 'assistant', status: 'done', truncationReason: 'max_output_tokens' } as const
    expect(hasNoAnswerAtOutputLimit({ ...cut, content: 'Some text', tool_calls: [{ id: 'call-1' }] })).toBe(false)
    expect(hasNoAnswerAtOutputLimit({ ...cut, content: '', tool_calls: [{ id: 'call-1' }] })).toBe(true)
  })
})
