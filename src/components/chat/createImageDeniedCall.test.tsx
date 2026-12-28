/**
 * #2310 — a create_image call that was refused for approval, timed out, or
 * skipped because the turn was stopped.
 *
 * Oracle: docs/internal/specs/create-and-change-images-spec.md (a refusal or
 * failure says plainly what happened; only a stopped picture may say it may
 * be charged), ADR-058 D2 denialTable wording, and the saved transcript shape
 * from pkg/agent/approval_transcript.go::settleAskToolCallTranscript plus
 * pkg/gateway/replay.go::toolCallResultStatus.
 *
 * Live, REST reload and replay reload use the real ChatScreen and stores. The
 * three carriers carry the saved refusal differently, as the server sends it:
 * live tool_call_result status "error" with the saved sentence; REST saved
 * tool_call status "denied" with the saved result object; replay status
 * "error" with the saved result object.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act, screen, within } from '@testing-library/react'
import * as React from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useMessagePartText } from '@assistant-ui/react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import type {
  DoneFrame,
  ToolCallResultFrame,
  ToolCallStartFrame,
} from '@/lib/api/generated/asyncapi-types'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { entry, page, snapshot } from '../../../tests/chat-history-paging/fixtures'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'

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
  Element.prototype.scrollBy = function () {}
}

vi.mock('@/lib/ws', () => ({
  WsConnection: class {
    sendCapability = 'supported'
    connect() {}
    disconnect() {}
    send() {
      return false
    }
  },
  subscribeConnectionEvents: () => () => {},
}))

vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const original = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...original,
    useRouter: () => ({ navigate: vi.fn() }),
    useSearch: () => ({}),
    Link: ({ to, params, search, children, ...rest }: {
      to?: unknown
      params?: Record<string, unknown>
      search?: Record<string, unknown>
      children?: React.ReactNode
    } & Record<string, unknown>) => {
      let href = typeof to === 'string' ? to : ''
      for (const [k, v] of Object.entries(params ?? {})) href = href.replace(`$${k}`, String(v))
      const entries = Object.entries(search ?? {}).map(([k, v]) => [k, String(v)] as [string, string])
      const qs = entries.length > 0 ? '?' + new URLSearchParams(entries).toString() : ''
      return <a href={href + qs} {...rest}>{children}</a>
    },
  }
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([
      { id: 'agent-1', name: 'Mia', color: '#6E8BA8', icon: 'lightbulb', figure: 'Omnipus', role: 'general' },
    ]),
    fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
  }
})

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
vi.mock('./ActivityBar', () => ({ ActivityBar: () => null }))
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

const SID = 'sess_create_image_denied'
const TURN = 'turn-create-image-denied'
const USER_ID = `${SID}_user`
const ASSISTANT_ID = `${SID}_assistant`
const NOW = () => new Date().toISOString()

const REFUSALS = [
  { reason: 'user', label: 'denied by the person', text: 'Not run: the approval request was denied.' },
  { reason: 'timeout', label: 'approval timed out', text: 'Not run: the approval request expired before anyone answered it.' },
  { reason: 'cancel', label: 'skipped by Stop', text: 'Not run: the turn was cancelled while the approval request was open.' },
] as const

const STOPPED_TEXT = 'Stopped. The picture may still be charged. If it was finished and saved, it is in the folder "images".'
const UNREADABLE_TEXT = "I couldn't read the picture result."

function savedEnvelope(reason: string, text: string): Record<string, unknown> {
  return { error: true, text, reason, permanent: true }
}

function Providers({ children }: { children: React.ReactNode }) {
  const queryClientRef = React.useRef<QueryClient | null>(null)
  if (!queryClientRef.current) {
    queryClientRef.current = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  }
  return (
    <QueryClientProvider client={queryClientRef.current}>
      <OmnipusRuntimeProvider>{children}</OmnipusRuntimeProvider>
    </QueryClientProvider>
  )
}

function streamingTurn(): ChatMessage[] {
  return [
    { id: USER_ID, role: 'user', content: 'Make a picture', timestamp: NOW(), status: 'done' },
    {
      id: ASSISTANT_ID,
      role: 'assistant',
      content: '',
      timestamp: NOW(),
      status: 'streaming',
      isStreaming: true,
      agentId: 'agent-1',
      turnId: TURN,
    },
  ]
}

function seedSession(messages: ChatMessage[], streaming: boolean): void {
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...emptySessionState(),
        ...bucket,
        isStreaming: streaming,
        isReplaying: false,
        replayCompletedForSession: SID,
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
    isStreaming: streaming,
    isReplaying: false,
    replayCompletedForSession: SID,
    toolCalls: {},
    toolCallOrder: [],
    textAtToolCallStart: {},
    toolCallOwnerMessageId: {},
    goalStatus: null,
    goalPills: {},
    pendingAsk: null,
  }))
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
  useConnectionStore.setState({
    connection: null,
    isConnected: true,
    liteMode: false,
    connectionError: null,
    reconnectPhase: null,
    reconnectAttempt: 0,
  })
}

async function mount(): Promise<void> {
  await act(async () => {
    render(
      <Providers>
        <ChatScreen />
      </Providers>,
    )
  })
}

async function withVirtualizerMetrics(fn: () => Promise<void>): Promise<void> {
  const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')
  const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, get: () => 800 })
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 800 })
  try {
    await fn()
  } finally {
    if (height) Object.defineProperty(HTMLElement.prototype, 'offsetHeight', height)
    if (width) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', width)
  }
}

function startFrame(callId: string): ToolCallStartFrame {
  return {
    type: 'tool_call_start',
    session_id: SID,
    tool: 'create_image',
    call_id: callId,
    params: { prompt: 'a red boat at sunrise' },
    agent_id: 'agent-1',
  }
}

function resultFrame(callId: string, result: unknown, status: ToolCallResultFrame['status']): ToolCallResultFrame {
  return {
    type: 'tool_call_result',
    session_id: SID,
    tool: 'create_image',
    call_id: callId,
    result,
    status,
    agent_id: 'agent-1',
  }
}

function sendFrames(frames: Array<ToolCallStartFrame | ToolCallResultFrame | DoneFrame>): void {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function savedEntries(callId: string, status: 'denied' | 'error' | 'cancelled', result: unknown) {
  return [
    entry(1, { id: USER_ID, role: 'user', content: 'Make a picture', agent_id: 'agent-1' }),
    entry(2, {
      id: ASSISTANT_ID,
      role: 'assistant',
      agent_id: 'agent-1',
      turn_id: TURN,
      type: 'tool_call',
      content: '',
      tool_calls: [{
        id: callId,
        tool: 'create_image',
        status: status as 'denied',
        content_state: 'full',
        parameters: { prompt: 'a red boat at sunrise' },
        ...(result !== undefined ? { result } : {}),
      }],
    }),
  ]
}

async function restReopen(callId: string, reason: string, text: string): Promise<void> {
  const selected = page(savedEntries(callId, 'denied', savedEnvelope(reason, text)), {
    sessionId: SID,
    rows: 2,
    info: { limit: 20, min_rows: 1 },
  })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname === `/api/v1/sessions/${SID}/messages`) {
      return new Response(JSON.stringify(selected), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
    return new Response('{}', { status: 404 })
  }))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(SID, { limit: 20, min_rows: 1 })
  })
}

function wsReopen(callId: string, reason: string, text: string): void {
  const connection = { send: () => true, connect() {}, disconnect() {}, isOpen: () => true }
  useConnectionStore.setState({ connection: connection as never, isConnected: true })
  act(() => {
    useSessionStore.getState().attachToSession(SID, 'chat', 'denied-ta', 'agent-1')
  })
  const sources = savedEntries(callId, 'error', savedEnvelope(reason, text))
  const selected = page(sources, { sessionId: SID, rows: 2, info: { limit: 20, min_rows: 1 } })
  const origin = (e: (typeof sources)[number]) => ({
    position: e.history_position!,
    entry_id: e.id,
    ...(e.turn_id ? { turn_id: e.turn_id } : {}),
  })
  const [u, a] = sources
  const call = a.tool_calls![0]
  const frames = [
    { ...snapshot(selected), seq: 100, boot_id: 'denied-ta-boot' },
    {
      type: 'session_state',
      session_id: SID,
      user_id: 'denied-ta-user',
      pending_approvals: [],
      emitted_at: '2026-12-28T10:00:00Z',
      history_state: { status: 'available' },
    },
    {
      type: 'replay_message',
      session_id: SID,
      id: u.id,
      role: 'user',
      content: u.content,
      timestamp: u.timestamp,
      agent_id: 'agent-1',
      history_origin: origin(u),
    },
    {
      type: 'tool_call_start',
      session_id: SID,
      call_id: call.id,
      tool: call.tool,
      params: call.parameters ?? {},
      agent_id: 'agent-1',
      history_origin: origin(a),
    },
    {
      type: 'tool_call_result',
      session_id: SID,
      call_id: call.id,
      tool: call.tool,
      status: 'error',
      result: call.result ?? null,
      agent_id: 'agent-1',
      history_origin: origin(a),
    },
    { type: 'done', session_id: SID },
    { type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: 'denied-ta-boot', mode: 'snapshot' },
  ]
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame as never)
  })
}

function lines(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-line"]'))
}

function expectPlainRefusal(text: string): void {
  const shown = lines()
  expect(shown, 'exactly one outcome line for the refused call').toHaveLength(1)
  expect(within(shown[0]!).getByText(text, { exact: true }), 'the saved refusal sentence is shown').toBeVisible()
  expect(screen.getAllByText(text, { exact: true }), 'the refusal sentence is shown once').toHaveLength(1)
  expect(shown[0]!.querySelectorAll('button, a[href]'), 'a refusal has no action control').toHaveLength(0)
  expect(document.querySelector('[data-testid="create-image-frame"]'), 'no waiting frame for a call that never ran').toBeNull()
  expect(document.querySelector('[data-testid="create-image-picture"]'), 'no picture for a call that never ran').toBeNull()
  const body = document.body.textContent ?? ''
  expect(body, 'no charge wording for a request that was never sent').not.toMatch(/\bcharged?\b/i)
  expect(body, 'no saved-picture wording for a request that never ran').not.toMatch(/finished and saved|folder "images"/i)
  expect(body, 'never the unreadable-result fallback').not.toContain(UNREADABLE_TEXT)
}

beforeEach(() => {
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setDetailLevel('normal')
  act(() => {
    useChatStore.getState().resetSession()
  })
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

describe('#2310 refused create_image approval shows the plain refusal once, live and reloaded', () => {
  describe.each(REFUSALS)('$reason ($label)', ({ reason, label, text }) => {
    it(`live: ${label} shows "${text}" once with no charge or saved-picture words and no action`, async () => {
      const callId = `call-denied-live-${reason}`
      seedSession(streamingTurn(), true)
      await withVirtualizerMetrics(async () => {
        await mount()
        sendFrames([
          startFrame(callId),
          resultFrame(callId, text, 'error'),
        ])
        await screen.findByText(text, { exact: true })
      })
      expectPlainRefusal(text)
    })

    it(`REST reload: ${label} shows "${text}" once with no charge or saved-picture words and no action`, async () => {
      const callId = `call-denied-rest-${reason}`
      seedSession([], false)
      await withVirtualizerMetrics(async () => {
        await mount()
        await restReopen(callId, reason, text)
        await screen.findByText(text, { exact: true })
      })
      expectPlainRefusal(text)
    })

    it(`replay reload: ${label} shows "${text}" once with no charge or saved-picture words and no action`, async () => {
      const callId = `call-denied-replay-${reason}`
      seedSession([], false)
      await withVirtualizerMetrics(async () => {
        await mount()
        wsReopen(callId, reason, text)
        await screen.findByText(text, { exact: true })
      })
      expectPlainRefusal(text)
    })
  })

  it('control: Stop while the picture is being made still says it may be charged', async () => {
    const callId = 'call-stopped-while-making'
    seedSession(streamingTurn(), true)
    await withVirtualizerMetrics(async () => {
      await mount()
      sendFrames([
        startFrame(callId),
        resultFrame(callId, null, 'cancelled'),
      ])
      await screen.findByText(STOPPED_TEXT, { exact: true })
    })
    const shown = lines()
    expect(shown).toHaveLength(1)
    expect(within(shown[0]!).getByText(STOPPED_TEXT, { exact: true })).toBeVisible()
    expect(shown[0]!.textContent ?? '').toContain('may still be charged')
    expect(shown[0]!.querySelectorAll('button, a[href]')).toHaveLength(0)
  })
})
