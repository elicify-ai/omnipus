/**
 * #2310 T-38 — "Try again" on a failed picture call sends ONE normal message.
 *
 * Oracles (never the implementation):
 *  - docs/internal/specs/create-and-change-images-spec.md S-18, FR-35, T-38:
 *    one normal message goes to the chat of that failed picture: "Make this
 *    picture again:" with its description and, each on its own line and only
 *    if given, shape, quality, name and starting paths; two quick clicks send
 *    one; after a new failure a click sends again; without the click nothing
 *    is sent, also after a reconnect.
 *  - Lead answer Q1 A (notes/lane-d/msg-chat-build.txt): prefix, then the
 *    description on its own line, then "Shape: ", "Quality: ", "Name: ", one
 *    "Starting picture: " line per path; only given fields (the tool's own
 *    parameter names: prompt, images, shape, quality, name — FR-01); no final
 *    newline.
 *
 * Harness: the real ChatScreen inside the real OmnipusRuntimeProvider (real
 * tool registry and stores). Only the edges are doubled: the WebSocket
 * transport records every outgoing client frame, and the REST helpers answer
 * static lists. The failed call is a saved history call, the shape the
 * transcript holds after a reload and after the turn ended.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act, waitFor, within, fireEvent } from '@testing-library/react'
import * as React from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useMessagePartText } from '@assistant-ui/react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage, PositionedToolCall } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import type { ImageFailed } from '@/lib/api/generated/asyncapi-types'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'
import { ChatScreen } from './ChatScreen'

const SID = 'sess_create_image_retry'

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

// The wire edge: every outgoing client frame from the real send path lands here.
const wire = vi.hoisted(() => ({ sent: [] as Array<Record<string, unknown>> }))

vi.mock('@/lib/ws', () => ({
  WsConnection: class {
    sendCapability = 'supported'
    connect() {}
    disconnect() {}
    send(payload: Record<string, unknown>) {
      wire.sent.push(payload)
      return true
    }
  },
  subscribeConnectionEvents: () => () => {},
}))

vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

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

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const original = await importOriginal<typeof import('@tanstack/react-router')>()
  const { createImageRouterFixture } = await import('../../../tests/fixtures/create-image-router')
  const router = createImageRouterFixture(original.createHashHistory, vi.fn())
  return {
    ...original,
    useRouter: () => router,
    useNavigate: () => vi.fn(),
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
      if (entries.length > 0) href += '?' + new URLSearchParams(entries).toString()
      return <a href={href} {...rest}>{children}</a>
    },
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

const NOW = () => new Date().toISOString()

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

function seedSession(messages: ChatMessage[]): void {
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...emptySessionState(),
        ...bucket,
        isStreaming: false,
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
    isStreaming: false,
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

function failedImageFailure(provider = 'OpenRouter'): ImageFailed {
  return {
    error: 'image_failed',
    kind: 'connection_dropped',
    reason: `The connection to ${provider} dropped before the picture arrived. It may have been charged, so I didn't try again.`,
    message: 'The picture may have been charged. Do not try again unless the user asks.',
    tool: 'create_image',
  }
}

function savedFailedCall(
  callId: string,
  params: Record<string, unknown>,
  failure: ImageFailed = failedImageFailure(),
): PositionedToolCall {
  return {
    id: callId,
    tool: 'create_image',
    params,
    status: 'error',
    result: { error: true, text: JSON.stringify(failure) },
  } as PositionedToolCall
}

function savedSuccessCall(callId: string, params: Record<string, unknown>): PositionedToolCall {
  return {
    id: callId,
    tool: 'create_image',
    params,
    status: 'success',
    result: {
      text: '{"path":"images/first.png","shown":true,"library_ref":{"path":"images/first.png","workspace_id":"ws-1"}}\nSaved as images/first.png.',
    },
  } as PositionedToolCall
}

function savedTurn(calls: PositionedToolCall[]): ChatMessage[] {
  return [
    { id: `${SID}_user`, role: 'user', content: 'Make two pictures please', timestamp: NOW(), status: 'done' },
    {
      id: `${SID}_assistant`,
      role: 'assistant',
      content: '',
      timestamp: NOW(),
      status: 'done',
      agentId: 'agent-1',
      tool_calls: calls,
    },
  ]
}

async function mount(): Promise<{ unmount: () => void }> {
  let view!: { unmount: () => void }
  await act(async () => {
    view = render(
      <Providers>
        <ChatScreen />
      </Providers>,
    )
  })
  return view
}

async function withVirtualizerMetrics(fn: () => Promise<void>): Promise<void> {
  const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')
  const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, get: () => 24000 })
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 1200 })
  try {
    await fn()
  } finally {
    if (height) Object.defineProperty(HTMLElement.prototype, 'offsetHeight', height)
    if (width) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', width)
  }
}

// ── exact S-18 texts, derived from S-18 + Q1 A (FR-01 parameter names) ───────
const RETRY_PREFIX = 'Make this picture again:'
const FULL_PROMPT = 'a small red boat at sunrise'
const FULL_MESSAGE = [
  RETRY_PREFIX,
  FULL_PROMPT,
  'Shape: landscape',
  'Quality: high',
  'Name: harbour-boat',
  'Starting picture: images/sketch.png',
  'Starting picture: images/photo.jpg',
].join('\n')

function lineOf(callId: string): HTMLElement | null {
  const lines = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-line"]'))
  return lines.find((line) => line.getAttribute('data-image-call-id') === callId) ?? null
}

function retryButtonOf(callId: string): HTMLElement {
  const line = lineOf(callId)
  expect(line, `the failed picture line for ${callId} is drawn`).not.toBeNull()
  const button = within(line as HTMLElement).getByRole('button', { name: 'Try again' })
  return button
}

function messageFrames(): Array<Record<string, unknown>> {
  return wire.sent.filter((frame) => frame.type === 'message')
}

function lastMessages(count: number): Array<Record<string, unknown>> {
  return messageFrames().slice(-count)
}

async function mountWith(calls: PositionedToolCall[]): Promise<{ unmount: () => void }> {
  seedSession(savedTurn(calls))
  let view!: { unmount: () => void }
  await withVirtualizerMetrics(async () => {
    view = await mount()
    await waitFor(() => {
      expect(useConnectionStore.getState().connection, 'the screen has a connection to send through').not.toBeNull()
    })
    // A successful call does not have a retry line.
    const failed = calls.find(call => call.status === 'error')
    if (!failed) throw new Error('The retry fixture needs a failed picture call.')
    await waitFor(() => expect(lineOf(failed.id), 'the failed call has a saved picture line').not.toBeNull())
  })
  return view
}

const FULL_PARAMS = {
  prompt: FULL_PROMPT,
  shape: 'landscape',
  quality: 'high',
  name: 'harbour-boat',
  images: ['images/sketch.png', 'images/photo.jpg'],
}

beforeEach(() => {
  wire.sent.length = 0
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setDetailLevel('normal')
  act(() => { useChatStore.getState().resetSession() })
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

let mounted: { unmount: () => void } | null = null
afterEach(() => {
  mounted?.unmount()
  mounted = null
})

describe('#2310 T-38 — "Try again" sends one exact message', () => {
  it('T-38 click sends one exact S-18 message for the failed call, not the successful one beside it', async () => {
    const okId = 'call-ok-first'
    const failId = 'call-fail-second'
    mounted = await mountWith([
      savedSuccessCall(okId, { prompt: 'a green hill', shape: 'square' }),
      savedFailedCall(failId, FULL_PARAMS),
    ])
    const before = wire.sent.length
    const button = retryButtonOf(failId)
    await act(async () => {
      fireEvent.click(button)
    })
    await waitFor(() => expect(messageFrames().length, 'one message frame reached the wire').toBe(1))
    expect(wire.sent.length - before, 'exactly one client frame was sent in total').toBe(1)
    const frame = lastMessages(1)[0]
    expect(frame.type).toBe('message')
    expect(frame.session_id, 'the message goes to the failed picture\'s chat').toBe(SID)
    expect(frame.content, 'exact S-18 text').toBe(FULL_MESSAGE)
    expect((frame.content as string).endsWith('\n'), 'no final newline').toBe(false)
  })

  it('T-38 only given fields are repeated: prompt alone gives two lines', async () => {
    const failId = 'call-fail-prompt-only'
    mounted = await mountWith([savedFailedCall(failId, { prompt: 'a red fox' })])
    await act(async () => {
      fireEvent.click(retryButtonOf(failId))
    })
    await waitFor(() => expect(messageFrames().length).toBe(1))
    expect(lastMessages(1)[0].content).toBe(`${RETRY_PREFIX}\na red fox`)
  })

  it('T-38 only given fields are repeated: partial shape and one starting picture keep their own lines', async () => {
    const failId = 'call-fail-partial'
    mounted = await mountWith([
      savedFailedCall(failId, { prompt: 'a red fox', shape: 'portrait', images: ['images/one.png'] }),
    ])
    await act(async () => {
      fireEvent.click(retryButtonOf(failId))
    })
    await waitFor(() => expect(messageFrames().length).toBe(1))
    expect(lastMessages(1)[0].content).toBe(
      [RETRY_PREFIX, 'a red fox', 'Shape: portrait', 'Starting picture: images/one.png'].join('\n'),
    )
  })

  it('T-38 two quick clicks send one message', async () => {
    const failId = 'call-fail-double'
    mounted = await mountWith([savedFailedCall(failId, FULL_PARAMS)])
    const button = retryButtonOf(failId)
    await act(async () => {
      fireEvent.click(button)
      fireEvent.click(button)
    })
    // Give any second send the same chance the first one got.
    await waitFor(() => expect(messageFrames().length).toBe(1))
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(messageFrames().length, 'a second click does not send a second message').toBe(1)
    expect(lastMessages(1)[0].content).toBe(FULL_MESSAGE)
  })

  it('T-38 after a new failure its own click sends once again, one message per occurrence', async () => {
    const firstId = 'call-fail-1'
    const secondId = 'call-fail-2'
    const firstParams = { prompt: 'the first lost picture', shape: 'square' }
    const secondParams = { prompt: 'the second lost picture', name: 'second-try' }
    mounted = await mountWith([
      savedFailedCall(firstId, firstParams),
      savedFailedCall(secondId, secondParams),
    ])
    const firstButton = retryButtonOf(firstId)
    await act(async () => {
      fireEvent.click(firstButton)
      fireEvent.click(firstButton)
    })
    await waitFor(() => expect(messageFrames().length).toBe(1))
    expect(lastMessages(1)[0].content).toBe(
      [RETRY_PREFIX, 'the first lost picture', 'Shape: square'].join('\n'),
    )

    const secondButton = retryButtonOf(secondId)
    await act(async () => {
      fireEvent.click(secondButton)
    })
    await waitFor(() => expect(messageFrames().length).toBe(2))
    expect(lastMessages(1)[0].content).toBe(
      [RETRY_PREFIX, 'the second lost picture', 'Name: second-try'].join('\n'),
    )
    expect(messageFrames().map((frame) => frame.session_id), 'both go to the same chat').toEqual([SID, SID])
  })

  it('T-38 without a click nothing is sent, also after reopening the chat; the same setup sends once on click', async () => {
    const failId = 'call-fail-no-click'
    seedSession(savedTurn([savedFailedCall(failId, FULL_PARAMS)]))
    await withVirtualizerMetrics(async () => {
      mounted = await mount()
      await waitFor(() => expect(lineOf(failId), 'the failed picture line is drawn').not.toBeNull())
    })
    // Connection state changes (disconnect then back) must not trigger a send.
    await act(async () => {
      useConnectionStore.setState({ isConnected: false })
      useConnectionStore.setState({ isConnected: true })
    })
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(messageFrames().length, 'nothing sent without the click (or on a reconnect flap)').toBe(0)

    // Reopen: unmount the screen and mount it again on the same saved transcript.
    if (mounted === null) throw new Error('The original chat must be mounted before reopening.')
    mounted.unmount()
    mounted = null
    await withVirtualizerMetrics(async () => {
      await act(async () => {
        mounted = render(
          <Providers>
            <ChatScreen />
          </Providers>,
        )
      })
      await waitFor(() => expect(lineOf(failId), 'the line is drawn after reopening').not.toBeNull())
    })
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(messageFrames().length, 'nothing sent on reopen').toBe(0)

    // Control: the same instrument sees the one send a click causes.
    await act(async () => {
      fireEvent.click(retryButtonOf(failId))
    })
    await waitFor(() => expect(messageFrames().length).toBe(1))
    expect(lastMessages(1)[0].content).toBe(FULL_MESSAGE)
  })
})
