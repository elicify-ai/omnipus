// FR-022 / FR-023. BDD-07.1, BDD-07.2, BDD-E06, BDD-E07.
// Oracles are the spec indicator table and the phrases already published in
// ThinkingIndicator — not a new phase vocabulary.
// Live path: real AssistantRuntimeProvider (same harness as
// ChatScreen.thinking-indicator-context.test.tsx).
// Plain / replay path: ResizeObserver removed so PlainMessageList renders
// VirtualAssistantMessageRow, including a streaming row.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { cleanup, render, within, waitFor } from '@testing-library/react'
import * as React from 'react'
import { act } from 'react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, useMessagePartText } from '@assistant-ui/react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { useToolApprovalStore, type PendingToolApproval } from '@/store/toolApproval'
import type { AskUserQuestionCard, GoalStatusFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { queryClient } from '@/lib/queryClient'
import { fetchAgents } from '@/lib/api'
import { emptySessionState } from '@/store/chat/session'
import { entry, page, replay, snapshot } from '../../../tests/chat-history-paging/fixtures'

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

// C-24 / C-26: the answers the server lists when it raises a bash card (an
// ordinary tool: Approve Once, the time choices, Deny and Cancel). Both lists
// are required by ToolApprovalRequiredFrame, so every pending approval here
// carries them.
const BASH_CARD_ANSWERS: Pick<PendingToolApproval, 'offeredActions' | 'allowDurations'> = {
  offeredActions: ['allow_once', 'allow_for', 'deny', 'cancel'],
  allowDurations: ['1h', '3h', '1d'],
}

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([
      { id: 'agent-1', name: 'Mia', color: '#6E8BA8', icon: 'lightbulb', figure: 'Omnipus', role: 'general' },
      { id: 'agent-jim', name: 'Jim', color: '#4F8A80', icon: 'graph', figure: 'Man', role: 'general' },
      { id: 'agent-research', name: 'Research Assistant', color: '#6E8BA8', figure: 'Monogram', role: 'researcher' },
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
  const runtime = useOmnipusRuntime()
  return (
    <QueryClientProvider client={queryClient}>
      <AssistantRuntimeProvider runtime={runtime}>{children}</AssistantRuntimeProvider>
    </QueryClientProvider>
  )
}

beforeEach(() => { queryClient.clear(); vi.spyOn(Math, 'random').mockReturnValue(0) })
afterEach(() => {
  cleanup()
  queryClient.clear()
})

function seedMessages(sid: string, messages: ChatMessage[], flags: { streaming: boolean; replaying: boolean }) {
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [sid]: {
        // Seam K / C5: partial buckets must include the real history state.
        ...((s.sessionsById ?? {})[sid] ?? emptySessionState()),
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
    pendingAsk: null,
  }))
  useSessionStore.setState({ activeSessionId: sid, activeAgentId: 'agent-1' })
  useConnectionStore.setState({
    connection: null,
    isConnected: true,
    connectionError: null,
    reconnectPhase: null,
    reconnectAttempt: 0,
  })
}

function streamingPair(sid: string, agentId: string): [
  Extract<ChatMessage, { role: 'user' }>,
  Extract<ChatMessage, { role: 'assistant' }>,
] {
  return [
    {
      id: `${sid}_user`,
      role: 'user',
      content: 'hi',
      timestamp: new Date().toISOString(),
      status: 'done',
    },
    {
      id: `${sid}_assistant`,
      role: 'assistant',
      content: '',
      timestamp: new Date().toISOString(),
      status: 'streaming',
      isStreaming: true,
      agentId,
      turnId: `${sid}_turn`,
    },
  ]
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

function assistantBubble(container: HTMLElement): HTMLElement {
  const bubble = container.querySelector('[data-testid="assistant-message"]')
  expect(bubble).toBeTruthy()
  return bubble as HTMLElement
}

function expectNameOnly(bubble: HTMLElement, name: string) {
  const label = within(bubble).getByTestId('agent-label')
  expect(label.textContent).toBe(name)
  // FR-022 semantic boundary, not a blacklist of a retired avatar's class.
  expect(label.querySelectorAll('svg, img, picture, canvas, [role="img"], [data-art], [data-ink], [data-figure], [data-avatar]')).toHaveLength(0)
  expect(label.childElementCount).toBe(0)
  expect(['', 'none']).toContain(getComputedStyle(label).backgroundImage)
}

function expectMarkMotion(bubble: HTMLElement, motion: 'thinking' | 'working' | 'waiting' | 'none') {
  // Scoped to the reply-status indicator: the reply label now carries its own
  // small static AgentMark (founder UI feedback 2026-10-11), so the animated
  // mark must be found inside the indicator, not merely first in the row.
  const mark = bubble.querySelector('[data-testid="reply-status-indicator"] [data-testid="agent-icon"]')
  expect(mark, `real ${motion} phase mark`).not.toBeNull()
  expect(mark).toHaveAttribute('data-motion', motion)
  if (motion === 'none') expect(mark?.querySelector('[data-glow]')).toBeNull()
  else expect(mark?.querySelector('[data-glow]')).not.toBeNull()
}

// I1 / AC-16: the full reply name and painted initial must agree through the
// real screen → indicator → AgentIcon path, in both ink and glow. The guest's
// R deliberately differs from the active owner's M.
function expectMonogramReply(bubble: HTMLElement) {
  expectNameOnly(bubble, 'Research Assistant')
  // Scoped to the reply-status indicator (the reply label carries its own
  // small static AgentMark since founder UI feedback 2026-10-11).
  const indicator = within(bubble).getByTestId('reply-status-indicator')
  const mark = within(indicator).getByTestId('agent-icon')
  expect(mark).toHaveAttribute('data-figure', 'Monogram')
  for (const layer of ['data-ink', 'data-glow']) {
    const letters = mark.querySelectorAll(`[${layer}] [data-initial]`)
    expect(letters, `${layer} has one guest initial`).toHaveLength(1)
    expect(letters[0].tagName.toLowerCase()).toBe('text')
    expect(letters[0]).toHaveAttribute('data-initial', 'R')
    expect(letters[0].textContent, `${layer} paints the guest's R`).toBe('R')
  }
  expect(within(bubble).getByText('Thinking…')).toBeInTheDocument()
  expect(useSessionStore.getState().activeAgentId).toBe('agent-1')
}

describe('live inline indicator', () => {
  beforeEach(() => {
    vi.stubGlobal('ResizeObserver', ResizeObserverStub)
    useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
    useChatPreferencesStore.getState().setDetailLevel('normal')
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    vi.stubGlobal('ResizeObserver', ResizeObserverStub)
  })

  it('replaces the bouncing dots with the agent mark and keeps the existing Thinking phrase', async () => {
    seedMessages('live-1', streamingPair('live-1', 'agent-1'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    expect(await within(bubble).findByText('Mia')).toBeInTheDocument()
    expect(within(bubble).getByText('Thinking…')).toBeInTheDocument()
    expect(bubble.querySelector('.animate-bounce')).toBeNull()
    expect(bubble.querySelector('.w-7')).toBeNull()
    const mark = bubble.querySelector('[data-testid="reply-status-indicator"] [data-art]')
    expect(mark?.getAttribute('data-art')).toBe('octopus')
    expect(mark?.querySelector('svg')?.getAttribute('width')).toBe('48')
    expect(mark?.querySelector('[data-ink]')?.getAttribute('style') ?? '').not.toMatch(/opacity:\s*0/)
    expectNameOnly(bubble, 'Mia')
    expectMarkMotion(bubble, 'thinking')
  })

  it('keeps its chosen phrase when the real suspended identity lookup resolves', async () => {
    const agents = await fetchAgents()
    let resolveAgents!: (value: typeof agents) => void
    const pending = new Promise<typeof agents>((resolve) => { resolveAgents = resolve })
    vi.mocked(fetchAgents).mockImplementationOnce(() => pending)
    const random = vi.spyOn(Math, 'random').mockReturnValue(0.2)
    seedMessages('late-status-identity', streamingPair('late-status-identity', 'agent-1'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    const before = within(bubble).getByTestId('reply-status-indicator')
    expect(within(before).getByTestId('reply-status-fallback')).toHaveTextContent('Processing your request…')
    expect(within(before).queryByTestId('agent-icon')).not.toBeInTheDocument()
    random.mockReturnValue(0.6)
    await act(async () => resolveAgents(agents))
    await waitFor(() => expectMarkMotion(bubble, 'thinking'))
    const after = within(bubble).getByTestId('reply-status-indicator')
    expect(within(after).getByTestId('reply-status-fallback')).toHaveTextContent('Processing your request…')
  })

  it('keeps its fallback and animation nodes when the first visible answer token arrives', async () => {
    const sid = 'status-first-token'
    const random = vi.spyOn(Math, 'random').mockReturnValue(0.2)
    seedMessages(sid, streamingPair(sid, 'agent-1'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    await within(bubble).findByText('Mia')
    const before = within(bubble).getByTestId('reply-status-indicator')
    expect(within(before).getByTestId('reply-status-fallback')).toHaveTextContent('Processing your request…')
    const text = within(before).getByTestId('agent-status-text')
    const icon = within(before).getByTestId('agent-icon')
    random.mockReturnValue(0.6)
    act(() => useChatStore.getState().handleFrame({ type: 'token', session_id: sid, message_id: `${sid}_assistant`, turn_id: `${sid}_turn`, agent_id: 'agent-1', content: 'Here is the first sentence' }))
    await waitFor(() => expect(useChatStore.getState().sessionsById[sid].messagesById[`${sid}_assistant`].content).toBe('Here is the first sentence'))
    expect(await within(bubble).findByText('Here is the first sentence')).toBeInTheDocument()
    const after = within(bubble).getByTestId('reply-status-indicator')
    expect(within(after).getByTestId('reply-status-fallback')).toHaveTextContent('Processing your request…')
    expect(within(after).getByTestId('agent-status-text')).toBe(text)
    expect(within(after).getByTestId('agent-icon')).toBe(icon)
  })

  it('names a guest reply as that guest and does not switch the chat owner', async () => {
    seedMessages('guest-1', streamingPair('guest-1', 'agent-jim'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    expect(await within(bubble).findByText('Jim')).toBeInTheDocument()
    expect(within(bubble).queryByText('Mia')).not.toBeInTheDocument()
    expect(useSessionStore.getState().activeAgentId).toBe('agent-1')
    expect(bubble.querySelector('.w-7')).toBeNull()
    expect(bubble.querySelector('[data-testid="reply-status-indicator"] [data-art]')?.getAttribute('data-art')).toBe('man')
    expectNameOnly(bubble, 'Jim')
    expectMarkMotion(bubble, 'thinking')
  })

  it('passes the guest name into the live Monogram mark through ResolvedAgentMark (I1)', async () => {
    const sid = 'live-monogram-name'
    seedMessages(sid, streamingPair(sid, 'agent-research'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    await within(bubble).findByText('Research Assistant')
    // AssistantUI's running root proves this is the live path, not the
    // plain/virtual row, which marks its root complete even while streaming.
    expect(bubble).toHaveAttribute('data-status', 'running')
    expectMonogramReply(bubble)
  })

  it('keeps the fixed fallback while a hidden command selects Working', async () => {
    const sid = 'work-1'
    const messages = streamingPair(sid, 'agent-1')
    seedMessages(sid, messages, { streaming: true, replaying: false })
    const toolCallId = 'tc_bash'
    const description = 'Running the test suite'
    const liveToolCalls = {
      [toolCallId]: {
        id: toolCallId,
        call_id: toolCallId,
        tool: 'bash',
        params: { action: 'run', run_in_background: true, description, command: 'go test ./pkg/gateway' },
        status: 'running' as const,
      },
    }
    useChatStore.setState((s) => ({
      ...s,
      toolCalls: liveToolCalls,
      toolCallOrder: [toolCallId],
    }))
    const bubble = assistantBubble(await mount())
    // Current founder rule: no active form means the one chosen fallback,
    // not the hidden command's description. The raw command remains hidden.
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expect(bubble.textContent).not.toContain('go test')
    expect(bubble.querySelector('.animate-bounce')).toBeNull()
    expectMarkMotion(bubble, 'working')
    expectNameOnly(bubble, 'Mia')
  })

  it('derives Working from the real active-session tool reducer, with decision and disconnect precedence', async () => {
    const sid = 'correlated-tools'
    seedMessages(sid, streamingPair(sid, 'agent-jim'), { streaming: true, replaying: false })
    const description = 'Checking the release notes'
    act(() => useChatStore.getState().startToolCall('tc-correlated', 'bash', {
      action: 'run', run_in_background: true, description, command: 'git status',
    }))
    expect(useChatStore.getState().sessionsById[sid]?.toolCalls['tc-correlated'].status).toBe('running')
    const bubble = assistantBubble(await mount())
    expect(await within(bubble).findByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expectMarkMotion(bubble, 'working')
    expectNameOnly(bubble, 'Jim')
    act(() => useToolApprovalStore.setState({ queue: [{
      approvalId: 'correlated-approval', toolCallId: 'tc-correlated', toolName: 'bash',
      args: { command: 'git status' }, agentId: 'agent-jim', sessionId: sid,
      turnId: `${sid}_turn`, expiresAt: Date.now() + 60_000,
      ...BASH_CARD_ANSWERS,
    }], resolvedIds: [] }))
    expect(within(bubble).getByText('Waiting for your approval — bash')).toBeInTheDocument()
    expectMarkMotion(bubble, 'waiting')
    act(() => useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting' }))
    expect(within(bubble).getByText('Unavailable/reconnecting')).toBeInTheDocument()
    expectMarkMotion(bubble, 'none')
    act(() => {
      useConnectionStore.setState({ isConnected: true, reconnectPhase: null })
      useToolApprovalStore.setState({ queue: [], resolvedIds: ['correlated-approval'] })
      useChatStore.getState().resolveToolCall('tc-correlated', 'clean', 'success')
    })
    expect(within(bubble).getByText('Thinking…')).toBeInTheDocument()
    expectMarkMotion(bubble, 'thinking')
    expect(within(bubble).queryByText(description)).not.toBeInTheDocument()
    expect(useSessionStore.getState().activeAgentId).toBe('agent-1')
  })

  it.each([
    { name: 'visible foreground bash', tool: 'bash', params: { action: 'run', command: 'git status' }, copy: 'Thinking…' },
    { name: 'visible unlabelled ToolSearch', tool: 'ToolSearch', params: { query: 'select:Read' }, copy: 'Find & load tools' },
    { name: 'hidden unlabelled delegate', tool: 'delegate', params: { action: 'status', call_id: 'earlier-dispatch' }, copy: 'Thinking…' },
  ])('shows Working for a correlated $name call regardless of card visibility', async ({ tool, params, copy }) => {
    const sid = `visibility-${tool}`
    seedMessages(sid, streamingPair(sid, 'agent-jim'), { streaming: true, replaying: false })
    act(() => useChatStore.getState().startToolCall('tc-phase', tool, params))
    expect(useChatStore.getState().sessionsById[sid]?.toolCalls['tc-phase'].status).toBe('running')
    const bubble = assistantBubble(await mount())
    // A running tool still selects Working motion. #2313 AC-3–6: the working
    // line shares the running Step's action copy — a running generic call
    // (ToolSearch) names its own action ("Find & load tools"); a non-generic
    // call (bash) or a hidden poll (delegate status) keeps the generic pool.
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent(copy)
    expectMarkMotion(bubble, 'working')
    expectNameOnly(bubble, 'Jim')
    act(() => useChatStore.getState().resolveToolCall('tc-phase', 'complete', 'success'))
    expect(within(bubble).getByText('Thinking…')).toBeInTheDocument()
    expect(within(bubble).queryByText('Working on it…')).not.toBeInTheDocument()
    expectMarkMotion(bubble, 'thinking')
    expect(useSessionStore.getState().activeAgentId).toBe('agent-1')
  })

  it('keeps Working when verbose chat reveals the running tool card', async () => {
    const sid = 'verbosity-phase'
    const description = 'Checking the release notes'
    seedMessages(sid, streamingPair(sid, 'agent-jim'), { streaming: true, replaying: false })
    act(() => useChatStore.getState().startToolCall('tc-verbosity', 'bash', {
      action: 'run', run_in_background: true, description, command: 'git status',
    }))
    const bubble = assistantBubble(await mount())
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expectMarkMotion(bubble, 'working')
    act(() => useChatPreferencesStore.getState().setDetailLevel('verbose'))
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expect(within(bubble).queryByText(description)).not.toBeInTheDocument()
    expectMarkMotion(bubble, 'working')
    act(() => useChatPreferencesStore.getState().setDetailLevel('normal'))
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expectMarkMotion(bubble, 'working')
  })

  // Re-pinned to FR-039 (DEL-F39–40): the goal-aware label joins THIS
  // producing message's own goal_id to the keyed `goalPills` record — the
  // latest-goal-scalar indicator branch is deleted. The goal frame must live
  // in goalPills (foreground + session bucket) and the streaming message
  // must carry the matching goalId (convertMessage → metadata.custom.goalId).
  it('uses the fixed fallback for a goal while preserving real Working motion', async () => {
    const sid = 'goal-tool-phase'
    const [userMsg, assistantMsg] = streamingPair(sid, 'agent-jim')
    seedMessages(sid, [userMsg, { ...assistantMsg, goalId: 'goal-tool-phase' }], { streaming: true, replaying: false })
    const goalStatus: GoalStatusFrame = {
      type: 'goal_status', session_id: sid, goal_id: 'goal-tool-phase',
      condition: 'Ship the release notes', round: 0, max_rounds: 20,
      latest_reason: '', active_loops: 1, cap: 16, state: 'active',
    }
    const pills = { 'goal-tool-phase': goalStatus }
    act(() => useChatStore.setState((s) => ({
      goalPills: pills,
      sessionsById: { ...s.sessionsById, [sid]: { ...s.sessionsById[sid], goalPills: pills } },
    })))
    const bubble = assistantBubble(await mount())
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expectMarkMotion(bubble, 'thinking')
    act(() => useChatStore.getState().startToolCall('tc-goal-tool', 'set_goal', { mode: 'register' }))
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expectMarkMotion(bubble, 'working')
    act(() => useChatStore.getState().resolveToolCall('tc-goal-tool', 'registered', 'success'))
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expectMarkMotion(bubble, 'thinking')
  })

  it('does not borrow Working from a tool owned by another reply', async () => {
    const sid = 'other-reply-tool'
    seedMessages(sid, streamingPair(sid, 'agent-jim'), { streaming: true, replaying: false })
    act(() => {
      useChatStore.getState().startToolCall('tc-other-reply', 'bash', {
        action: 'run', run_in_background: true, description: 'Other reply work', command: 'git status',
      })
      useChatStore.setState((s) => ({ sessionsById: {
        ...s.sessionsById,
        [sid]: { ...s.sessionsById[sid], toolCallOwnerMessageId: { 'tc-other-reply': 'older-assistant' } },
      } }))
    })
    expect(useChatStore.getState().sessionsById[sid]?.toolCalls['tc-other-reply'].status).toBe('running')
    const bubble = assistantBubble(await mount())
    expect(within(bubble).getByText('Thinking…')).toBeInTheDocument()
    expect(within(bubble).queryByText('Other reply work')).not.toBeInTheDocument()
    expectMarkMotion(bubble, 'thinking')
  })

  it('shows Waiting from a pending approval, not the thinking dots', async () => {
    const sid = 'wait-1'
    seedMessages(sid, streamingPair(sid, 'agent-1'), { streaming: true, replaying: false })
    useToolApprovalStore.setState({
      queue: [{
        approvalId: 'ap-1',
        toolCallId: 'tc-wait',
        toolName: 'bash',
        args: { command: 'git status' },
        agentId: 'agent-1',
        sessionId: sid,
        turnId: 'turn-1',
        expiresAt: Date.now() + 60_000,
        ...BASH_CARD_ANSWERS,
      }],
      resolvedIds: [],
    })
    const bubble = assistantBubble(await mount())
    expect(within(bubble).getByText(/waiting for your approval/i)).toBeInTheDocument()
    expect(bubble.textContent).toContain('bash')
    expect(bubble.querySelector('.animate-bounce')).toBeNull()
    expectMarkMotion(bubble, 'waiting')
  })

  it('shows a static Unavailable/reconnecting phrase when the gateway is reconnecting', async () => {
    seedMessages('disc-1', streamingPair('disc-1', 'agent-1'), { streaming: true, replaying: false })
    useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting', reconnectAttempt: 1, connectionError: null, connection: null })
    const bubble = assistantBubble(await mount())
    expect(within(bubble).getByText('Unavailable/reconnecting')).toBeInTheDocument()
    expect(bubble.querySelector('.animate-bounce')).toBeNull()
    expectMarkMotion(bubble, 'none')
  })

  it('draws no animation loop when reduced motion is on, and keeps the Thinking phrase', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    const random = vi.spyOn(Math, 'random').mockReturnValue(0)
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: query.includes('prefers-reduced-motion'),
      media: query,
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent() { return false },
    }))
    seedMessages('still-1', streamingPair('still-1', 'agent-1'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    expect(within(bubble).getByText('Thinking…')).toBeInTheDocument()
    expect(bubble.querySelector('.animate-bounce')).toBeNull()
    expect(bubble.querySelector('[data-testid="reply-status-indicator"] [data-art]')?.getAttribute('data-art')).toBe('octopus')
    expectMarkMotion(bubble, 'none')
    let alternate = false
    random.mockImplementation(() => { alternate = !alternate; return alternate ? 0.1 : 0.3 })
    for (let beat = 0; beat < 4; beat++) {
      await act(async () => { await vi.advanceTimersByTimeAsync(2000) })
      expect(within(bubble).getByText('Thinking…')).toBeInTheDocument()
      expect(within(bubble).queryByText('Working on it…')).not.toBeInTheDocument()
      expect(within(bubble).queryByText('Analyzing…')).not.toBeInTheDocument()
      expectMarkMotion(bubble, 'none')
    }
  })

  it('keeps the normal-motion fallback fixed across former phrase-clock ticks', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    const random = vi.spyOn(Math, 'random').mockReturnValue(0)
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: false, media: query, addEventListener() {}, removeEventListener() {} }))
    seedMessages('clock-control', streamingPair('clock-control', 'agent-1'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    random.mockClear()
    let alternate = false
    random.mockImplementation(() => { alternate = !alternate; return alternate ? 0.1 : 0.3 })
    await act(async () => { await vi.advanceTimersByTimeAsync(8000) })
    expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
    expect(random).not.toHaveBeenCalled()
    expectMarkMotion(bubble, 'thinking')
  })
})

describe('current todo yields to notices in the real live runtime — round 2', () => {
  beforeEach(() => {
    vi.stubGlobal('ResizeObserver', ResizeObserverStub)
    useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
    useChatPreferencesStore.getState().setDetailLevel('normal')
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.stubGlobal('ResizeObserver', ResizeObserverStub)
  })

  it.each([
    ['approval', 'Waiting for your approval — bash', 'waiting'],
    ['question', 'Waiting for your input', 'waiting'],
    ['connection', 'Unavailable/reconnecting', 'none'],
  ] as const)('preserves %s priority over a confirmed item and restores it afterwards', async (notice, copy, motion) => {
    const sid = `todo-notice-${notice}`
    seedMessages(sid, streamingPair(sid, 'agent-1'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    expect(bubble).toHaveAttribute('data-status', 'running') // Real AssistantUI path, not the plain/replay row.
    act(() => {
      useChatStore.getState().handleFrame({ type: 'tool_call_start', session_id: sid, tool: 'set_todos', call_id: 'notice-todo', params: { outcome: 'Review the report', todos: [{ text: 'Review the sources', status: 'in_progress', active_form: 'Reviewing the sources' }] } })
      useChatStore.getState().handleFrame({ type: 'tool_call_result', session_id: sid, tool: 'set_todos', call_id: 'notice-todo', status: 'success', result: 'Checklist saved' })
    })
    const indicator = within(bubble).getByTestId('reply-status-indicator')
    await waitFor(() => expect(within(indicator).getByTestId('reply-current-todo').textContent).toBe('Reviewing the sources'))
    expect(within(indicator).getByText('Working on a checklist item')).toHaveClass('sr-only')

    act(() => {
      if (notice === 'approval') {
        useToolApprovalStore.setState({ queue: [{ approvalId: 'notice-approval', toolCallId: 'notice-exec', toolName: 'bash', args: {}, agentId: 'agent-1', sessionId: sid, turnId: `${sid}_turn`, expiresAt: Date.now() + 60_000, ...BASH_CARD_ANSWERS }], resolvedIds: [] })
      } else if (notice === 'question') {
        const pendingAsk: AskUserQuestionCard = {
          card_id: 'notice-question', session_id: sid, agent_id: 'agent-1', status: 'pending', created_at: '2026-10-21T12:00:00Z',
          questions: [{ header: 'Scope', question: 'Continue with this scope?', options: [{ label: 'Continue' }, { label: 'Change scope' }] }],
        }
        useChatStore.setState((state) => ({ pendingAsk, sessionsById: { ...state.sessionsById, [sid]: { ...state.sessionsById[sid], pendingAsk } } }))
      } else {
        // Keep the running bucket and accepted call: clearing them here would
        // make the phase-guard mutation invisible, reproducing the old gap.
        useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting', reconnectAttempt: 1 })
      }
    })
    expect(useChatStore.getState().sessionsById[sid].isStreaming).toBe(true)
    expect(useChatStore.getState().sessionsById[sid].toolCalls['notice-todo'].status).toBe('success')
    expect(within(indicator).getByText(copy, { exact: true })).toBeInTheDocument()
    expect(within(indicator).queryByTestId('reply-current-todo')).not.toBeInTheDocument()
    expect(within(indicator).queryByText('Working on a checklist item')).not.toBeInTheDocument()
    expectMarkMotion(bubble, motion)

    act(() => {
      useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
      useChatStore.setState((state) => ({ pendingAsk: null, sessionsById: { ...state.sessionsById, [sid]: { ...state.sessionsById[sid], pendingAsk: null } } }))
      useConnectionStore.setState({ isConnected: true, reconnectPhase: null, reconnectAttempt: 0, connectionError: null })
    })
    await waitFor(() => expect(within(indicator).getByTestId('reply-current-todo').textContent).toBe('Reviewing the sources'))
    expect(within(indicator).getByText('Working on a checklist item')).toHaveClass('sr-only')
    expect(within(indicator).queryByText(copy, { exact: true })).not.toBeInTheDocument()
    expectMarkMotion(bubble, 'thinking')
  })
})

describe('plain, replay, and idle bubbles', () => {
  beforeEach(() => {
    vi.unstubAllGlobals()
    // Feature-detect is at render time. Undefined selects PlainMessageList.
    ;(globalThis as { ResizeObserver?: unknown }).ResizeObserver = undefined
    useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
    useChatPreferencesStore.getState().setDetailLevel('normal')
  })

  afterEach(() => {
    vi.stubGlobal('ResizeObserver', ResizeObserverStub)
  })

  it.each(['success', 'error', 'cancelled'] as const)(
    'uses the plain reply’s real hidden tool status and returns to Thinking after %s',
    async (settledStatus) => {
      const sid = `plain-tool-${settledStatus}`
      const messages = streamingPair(sid, 'agent-jim')
      const call = {
        id: 'plain-tool', call_id: 'plain-tool', tool: 'delegate',
        params: { action: 'status', call_id: 'earlier-dispatch' }, status: 'running' as const,
      }
      messages[1].tool_calls = [call]
      seedMessages(sid, messages, { streaming: true, replaying: false })
      const bubble = assistantBubble(await mount())
      expect(await within(bubble).findByText('Jim')).toBeInTheDocument()
      expect(within(bubble).getByTestId('reply-status-fallback')).toHaveTextContent('Thinking…')
      expectMarkMotion(bubble, 'working')
      expectNameOnly(bubble, 'Jim')
      act(() => seedMessages(sid, [messages[0], {
        ...messages[1], tool_calls: [{ ...call, status: settledStatus, result: 'complete' }],
      }], { streaming: true, replaying: false }))
      expect(within(bubble).getByText('Thinking…')).toBeInTheDocument()
      expectMarkMotion(bubble, 'thinking')
      expect(within(bubble).queryByText('Working on it…')).not.toBeInTheDocument()
    },
  )

  it('passes the guest name into the plain Monogram mark through VirtualAssistantMessageRow (I1)', async () => {
    const sid = 'plain-monogram-name'
    seedMessages(sid, streamingPair(sid, 'agent-research'), { streaming: true, replaying: false })
    const bubble = assistantBubble(await mount())
    await within(bubble).findByText('Research Assistant')
    expect(globalThis.ResizeObserver).toBeUndefined()
    expect(bubble).toHaveAttribute('data-status', 'complete')
    expect(bubble.closest('[data-index]')).toBeNull()
    expectMonogramReply(bubble)
  })

  it('shows a finished plain-path reply as the guest name only', async () => {
    const sid = 'plain-1'
    seedMessages(sid, [{
      id: `${sid}_assistant`,
      role: 'assistant',
      content: 'Launch notes',
      timestamp: new Date().toISOString(),
      status: 'done',
      agentId: 'agent-jim',
    }], { streaming: false, replaying: false })
    const bubble = assistantBubble(await mount())
    expect(await within(bubble).findByText('Jim')).toBeInTheDocument()
    expect(bubble.textContent).toContain('Launch notes')
    expect(bubble.querySelector('.w-7')).toBeNull()
    expectNameOnly(bubble, 'Jim')
    expect(useSessionStore.getState().activeAgentId).toBe('agent-1')
  })

  it('shows a replayed helper reply as the guest name only', async () => {
    const sid = 'replay-1'
    seedMessages(sid, [{
      id: `${sid}_assistant`,
      role: 'assistant',
      content: 'Helper result',
      timestamp: new Date().toISOString(),
      status: 'done',
      agentId: 'agent-jim',
    }], { streaming: false, replaying: true })
    const bubble = assistantBubble(await mount())
    expect(await within(bubble).findByText('Jim')).toBeInTheDocument()
    expect(bubble.textContent).toContain('Helper result')
    expect(bubble.querySelector('.w-7')).toBeNull()
    expectNameOnly(bubble, 'Jim')
  })

  it('shows no status word and no thinking indicator on a resolved chat’s reply', async () => {
    // Founder UI feedback 2026-10-11 (point 1): the reply label is the agent
    // name (plus its small mark) — the old inline "Idle" status word next to
    // the name read as a stray word and is gone, and a settled reply paints
    // no indicator at all. Supersedes the former "shows Idle for a resolved
    // chat" oracle on this file.
    const sid = 'idle-1'
    seedMessages(sid, [{
      id: `${sid}_assistant`,
      role: 'assistant',
      content: 'The answer',
      timestamp: new Date().toISOString(),
      status: 'done',
      agentId: 'agent-1',
    }], { streaming: false, replaying: false })
    const bubble = assistantBubble(await mount())
    expect(await within(bubble).findByText('Mia')).toBeInTheDocument()
    expect(bubble.textContent).toContain('The answer')
    expect(bubble.querySelector('.animate-bounce')).toBeNull()
    expect(within(bubble).queryByText('Idle')).toBeNull()
    expect(within(bubble).queryByTestId('reply-status-indicator')).toBeNull()
    expectNameOnly(bubble, 'Mia')
  })

  it('keeps virtualized historical and separate live guest labels name-only with real viewport measurement', async () => {
    const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')
    const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')
    Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, get: () => 800 })
    Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 800 })
    vi.stubGlobal('ResizeObserver', ResizeObserverStub)
    const sid = 'virtual-names'
    const messages: ChatMessage[] = [
      { id: 'virtual-history', role: 'assistant', content: 'Historical guest answer', timestamp: '2026-10-08T09:00:00Z', status: 'done', agentId: 'agent-jim' },
      ...streamingPair(sid, 'agent-1'),
    ]
    seedMessages(sid, messages, { streaming: true, replaying: false })
    try {
      const container = await mount()
      await waitFor(() => expect(container.querySelector('[data-message-id="virtual-history"]')).not.toBeNull())
      const historical = container.querySelector('[data-message-id="virtual-history"]') as HTMLElement
      expect(historical.closest('[data-index]')).not.toBeNull()
      expectNameOnly(historical, 'Jim')
      const live = container.querySelector(`[data-message-id="${sid}_assistant"]`) as HTMLElement
      expectNameOnly(live, 'Mia')
      expectMarkMotion(live, 'thinking')
      expect(useSessionStore.getState().activeAgentId).toBe('agent-1')
    } finally {
      if (height) Object.defineProperty(HTMLElement.prototype, 'offsetHeight', height)
      if (width) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', width)
    }
  })

  // Oracle: fix-round-1 dispatch item 3 / SFH F2. The fallback belongs to
  // the continuous status episode, not to either renderer's component mount.
  it('keeps the recovered historical fallback identical when the next token hands the same reply to live AssistantMessage', async () => {
    const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')
    const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')
    Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, get: () => 800 })
    Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 800 })
    vi.stubGlobal('ResizeObserver', ResizeObserverStub)
    const sid = 'recovered-fallback-handoff'
    const turnId = 'recovered-running-turn'
    const messageId = 'recovered-text-answer'
    const random = vi.spyOn(Math, 'random').mockReturnValue(0)
    seedMessages(sid, [], { streaming: false, replaying: true })
    const feed = (frame: ServerFrame) => act(() => useChatStore.getState().handleFrame(frame))
    try {
      act(() => {
        useChatStore.getState().resetSessionForReplay(sid)
        useChatStore.getState().setReplaying(true)
      })
      // D3/D4/D7: the selected sources and their replay origins agree.
      const request = entry(1, { id: 'recovered-request', role: 'user', content: 'Continue the answer' })
      const answer = entry(2, { id: messageId, role: 'assistant', content: 'Recovered answer', turn_id: turnId, agent_id: 'agent-1' })
      feed({ ...snapshot(page([request, answer], { sessionId: sid })), seq: 40, boot_id: 'handoff-boot' })
      feed({ type: 'session_state', session_id: sid, user_id: 'operator', pending_approvals: [], emitted_at: '2026-10-22T07:00:00Z', history_state: { status: 'available' }, active_turn: { turn_id: turnId, agent_id: 'agent-1', started_at: '2026-10-22T06:59:00Z' } })
      feed(replay(request, sid))
      feed(replay(answer, sid))
      feed({ type: 'done', session_id: sid, stats: { frames_emitted: 2 } })
      feed({ type: 'catch_up_complete', session_id: sid, mode: 'snapshot', seq: 40, boot_id: 'handoff-boot' })
      const recovered = useChatStore.getState().sessionsById[sid]
      expect(recovered.activeTurnId).toBe(turnId)
      expect(recovered.isStreaming).toBe(true)
      expect(recovered.isReplaying).toBe(false)
      // ChatMessage.isStreaming is optional; omitted and false are both
      // historical. Only true selects the separate live renderer.
      expect(recovered.messagesById[messageId].isStreaming ?? false).toBe(false)
      expect(recovered.messagesById[messageId].status).toBe('done')
      expect(recovered.messagesById[messageId].content).toBe('Recovered answer')

      const container = await mount()
      await waitFor(() => expect(container.querySelector(`[data-message-id="${messageId}"] [data-testid="reply-status-fallback"]`)).not.toBeNull())
      const historical = container.querySelector(`[data-message-id="${messageId}"]`) as HTMLElement
      expect(historical.closest('[data-index]'), 'positive control: real historical virtualized row').not.toBeNull()
      expect(historical.closest('[data-testid="streaming-message-anchor"]')).toBeNull()
      const fallback = within(historical).getByTestId('reply-status-fallback').textContent
      expect(fallback, 'initial RNG selects the published first fallback').toBe('Thinking…')
      expectMarkMotion(historical, 'thinking')
      expect(within(historical).getByText('Thinking', { exact: true })).toHaveClass('sr-only')
      expect(within(historical).queryByTestId('reply-current-todo')).toBeNull()

      // A second component-local selection must be observably different. The
      // invariant is exact equality to the captured phrase, not a phrase regex.
      random.mockReturnValue(0.6)
      feed({ type: 'token', session_id: sid, message_id: messageId, turn_id: turnId, content: ' continued live' })
      await waitFor(() => expect(container.querySelector(`[data-testid="streaming-message-anchor"] [data-message-id="${messageId}"]`)).not.toBeNull())
      const live = container.querySelector(`[data-testid="streaming-message-anchor"] [data-message-id="${messageId}"]`) as HTMLElement
      expect(live.closest('[data-index]'), 'positive control: historical row really yielded to live AssistantMessage').toBeNull()
      expect(container.querySelectorAll(`[data-message-id="${messageId}"]`)).toHaveLength(1)
      expect(historical.isConnected, 'the test must cross a renderer remount, not just update historical props').toBe(false)
      const resumed = useChatStore.getState().sessionsById[sid]
      expect(resumed.activeTurnId).toBe(turnId)
      expect(resumed.messagesById[messageId].isStreaming).toBe(true)
      expect(resumed.messagesById[messageId].content).toBe('Recovered answer continued live')
      expectMarkMotion(live, 'thinking')
      expect(within(live).getByText('Thinking', { exact: true })).toHaveClass('sr-only')
      expect(within(live).getByTestId('reply-status-fallback').textContent, 'same continuous status must reuse its recovered fallback across historical → live handoff').toBe(fallback)
    } finally {
      cleanup()
      random.mockRestore()
      if (height) Object.defineProperty(HTMLElement.prototype, 'offsetHeight', height)
      else Reflect.deleteProperty(HTMLElement.prototype, 'offsetHeight')
      if (width) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', width)
      else Reflect.deleteProperty(HTMLElement.prototype, 'offsetWidth')
      vi.stubGlobal('ResizeObserver', ResizeObserverStub)
    }
  })
})
