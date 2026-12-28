/**
 * #2310 T-41 — the created-picture row.
 *
 * Oracles (never the implementation):
 *  - docs/internal/specs/create-and-change-images-spec.md S-14 (n = 1 is
 *    large; 2 and 3 are one row with "{n} pictures" and "Open in Library"
 *    (the folder); an opened thumbnail has both actions for its own picture; a
 *    screenshot in the same reply is not counted; calls finished, failed,
 *    finished and text between them still give one row of exactly those two
 *    pictures with one error line below it, and a picture of the next turn is
 *    not in it), S-07 (same after reopening), S-13 (no Change link where it
 *    does not belong), FR-26, FR-27.
 *  - Names (notes/lane-d/chat-names.md): create-image-row,
 *    create-image-thumbnail, create-image-row-open-library;
 *    create-image-line outside the thumbnail strip, below the row; a
 *    thumbnail's accessible name is its file name; row text "{n} pictures".
 *
 * Harness: real ChatScreen inside the real OmnipusRuntimeProvider, real stores
 * and message list (virtualized path with stubbed metrics). Live frames go
 * through the store's own handleFrame; cold saved shapes are seeded messages
 * as the transcript holds them after reopening.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render, screen, waitFor, within, fireEvent } from '@testing-library/react'
import * as React from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useMessagePartText } from '@assistant-ui/react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage, MediaAttachment, PositionedToolCall } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import { useUiStore } from '@/store/ui'
import type {
  DoneFrame,
  ImageFailed,
  MediaFrame,
  ServerFrame,
  ToolCallResultFrame,
  ToolCallStartFrame,
} from '@/lib/api/generated/asyncapi-types'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'
import { ChatScreen } from './ChatScreen'
import { MediaLightbox } from './MediaLightbox'

const SID = 'sess_create_image_row'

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

const navigateMock = vi.hoisted(() => vi.fn())

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const original = await importOriginal<typeof import('@tanstack/react-router')>()
  const { createImageRouterFixture } = await import('../../../tests/fixtures/create-image-router')
  const router = createImageRouterFixture(original.createHashHistory, navigateMock)
  return {
    ...original,
    useRouter: () => router,
    useNavigate: () => navigateMock,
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

function seedSession(messages: ChatMessage[], streaming = false): void {
  const bucket = makeBucketMessages(messages)
  const empty = emptySessionState()
  const history = { ...empty.history, historyLoaded: true }
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...empty,
        ...bucket,
        history,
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
    history,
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

function lib(path: string): { workspace_id: string; path: string } {
  return { workspace_id: 'ws-1', path }
}

function mediaUrl(id: string): string {
  return `/api/v1/media/workspace/ws-1/${id}`
}

function part(url: string, filename: string, libraryRef?: { workspace_id: string; path: string }): MediaFrame['parts'][number] {
  return { type: 'image', url, filename, content_type: 'image/png', ...(libraryRef ? { library_ref: libraryRef } : {}) }
}

function attachment(url: string, filename: string, toolCallId?: string, libraryRef?: { workspace_id: string; path: string }): MediaAttachment {
  return {
    type: 'image',
    url,
    filename,
    contentType: 'image/png',
    ...(toolCallId ? { toolCallId } : {}),
    ...(libraryRef ? { libraryRef } : {}),
  }
}

function savedCall(callId: string, result: unknown, status: PositionedToolCall['status']): PositionedToolCall {
  return {
    id: callId,
    tool: 'create_image',
    params: { prompt: `prompt for ${callId}` },
    status,
    result,
  } as PositionedToolCall
}

function successText(path: string): string {
  return `${JSON.stringify({ path, shown: true, library_ref: lib(path) })}\nSaved as ${path}.`
}

function failure(): ImageFailed {
  return {
    error: 'image_failed',
    kind: 'connection_dropped',
    reason: "The connection to OpenRouter dropped before the picture arrived. It may have been charged, so I didn't try again.",
    message: 'Do not try again unless the user asks.',
    tool: 'create_image',
  }
}

function startFrame(callId: string): ToolCallStartFrame {
  return { type: 'tool_call_start', session_id: SID, tool: 'create_image', call_id: callId, params: { prompt: `prompt for ${callId}` }, agent_id: 'agent-1' }
}

function resultFrame(callId: string, result: unknown, status: ToolCallResultFrame['status']): ToolCallResultFrame {
  return { type: 'tool_call_result', session_id: SID, tool: 'create_image', call_id: callId, result, status, agent_id: 'agent-1' }
}

function mediaFrame(toolCallId: string, parts: MediaFrame['parts']): MediaFrame {
  return { type: 'media', session_id: SID, parts, tool_call_id: toolCallId }
}

function sendFrames(frames: ServerFrame[]): void {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

async function mountScreen(): Promise<{ unmount: () => void }> {
  let view!: { unmount: () => void }
  await act(async () => {
    view = render(
      <Providers>
        <ChatScreen />
        <MediaLightbox />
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

function rows(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-row"]'))
}

function thumbs(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-thumbnail"]'))
}

function largePictures(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-picture"]'))
}

function lines(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-line"]'))
}

function callIdOf(el: Element): string | null {
  return el.getAttribute('data-image-call-id') ?? el.closest('[data-image-call-id]')?.getAttribute('data-image-call-id') ?? null
}

beforeEach(() => {
  navigateMock.mockReset()
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setDetailLevel('verbose')
  act(() => { useChatStore.getState().resetSession() })
})

afterEach(() => {
  useUiStore.getState().closeMediaLightbox()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

describe('#2310 T-41 — the created-picture row', () => {
  it('T-41 S-14 cold: three created pictures are one row with "3 pictures" and the folder link; a screenshot is not counted', async () => {
    const calls = ['call-row-a', 'call-row-b', 'call-row-c']
    const media: MediaAttachment[] = [
      attachment(mediaUrl('m-a'), 'first.png', calls[0], lib('images/first.png')),
      attachment(mediaUrl('m-b'), 'second.png', calls[1], lib('images/second.png')),
      attachment(mediaUrl('m-c'), 'third.png', calls[2], lib('images/third.png')),
      // A screenshot in the same reply is not a created picture and not counted.
      attachment(mediaUrl('shot-9'), 'screenshot.png'),
    ]
    seedSession([
      { id: `${SID}_user`, role: 'user', content: 'Make three pictures', timestamp: NOW(), status: 'done' },
      {
        id: `${SID}_assistant`,
        role: 'assistant',
        content: '',
        timestamp: NOW(),
        status: 'done',
        agentId: 'agent-1',
        tool_calls: calls.map((id, index) => savedCall(id, { text: successText(`images/${['first.png', 'second.png', 'third.png'][index]}`) }, 'success')),
        media,
      },
    ])
    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(rows().length, 'one created-picture row is drawn').toBe(1))
      const row = rows()[0]
      expect((row.textContent ?? '').replace(/\s+/g, ' '), 'row shows "3 pictures" (not 4)').toContain('3 pictures')
      const rowThumbs = within(row).getAllByTestId('create-image-thumbnail')
      expect(rowThumbs).toHaveLength(3)
      expect(rowThumbs.map(callIdOf), 'each thumbnail carries its own call id in order').toEqual(calls)
      expect(within(row).getByRole('button', { name: 'first.png' }), 'thumbnail button is named by its file name').toBe(rowThumbs[0])
      expect(within(row).getByRole('button', { name: 'third.png' })).toBe(rowThumbs[2])
      expect(within(row).queryByTestId('create-image-row-open-library'), 'the row has the folder "Open in Library"').not.toBeNull()
      expect(largePictures(), 'pictures inside a row are not also large').toHaveLength(0)
      view.unmount()
    })
  })

  it('T-41 S-14 cold: finished, failed, finished with text between is one row of exactly those two pictures, one error below, next turn separate', async () => {
    const okA = 'call-mix-ok-a'
    const failB = 'call-mix-fail-b'
    const okC = 'call-mix-ok-c'
    const nextId = 'call-next-turn'
    seedSession([
      { id: `${SID}_user`, role: 'user', content: 'Make some pictures', timestamp: NOW(), status: 'done' },
      {
        id: `${SID}_assistant`,
        role: 'assistant',
        content: 'Here are two pictures, and one failed.',
        timestamp: NOW(),
        status: 'done',
        agentId: 'agent-1',
        tool_calls: [
          savedCall(okA, { text: successText('images/a.png') }, 'success'),
          savedCall(failB, { error: true, text: JSON.stringify(failure()) }, 'error'),
          savedCall(okC, { text: successText('images/c.png') }, 'success'),
        ],
        media: [
          attachment(mediaUrl('m-a'), 'a.png', okA, lib('images/a.png')),
          attachment(mediaUrl('m-c'), 'c.png', okC, lib('images/c.png')),
        ],
      },
      { id: `${SID}_user2`, role: 'user', content: 'And one more', timestamp: NOW(), status: 'done' },
      {
        id: `${SID}_assistant2`,
        role: 'assistant',
        content: '',
        timestamp: NOW(),
        status: 'done',
        agentId: 'agent-1',
        tool_calls: [savedCall(nextId, { text: successText('images/next.png') }, 'success')],
        media: [attachment(mediaUrl('m-next'), 'next.png', nextId, lib('images/next.png'))],
      },
    ])
    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(rows().length, 'one row for the two finished pictures of the reply').toBe(1))
      const row = rows()[0]
      expect((row.textContent ?? '').replace(/\s+/g, ' ')).toContain('2 pictures')
      expect(within(row).getAllByTestId('create-image-thumbnail').map(callIdOf)).toEqual([okA, okC])
      // One error line below the row (not inside the thumbnail strip).
      const errorLine = lines().find((line) => line.getAttribute('data-image-line') === 'failure')
      expect(errorLine, 'the failed call has its error line').toBeDefined()
      expect(row.contains(errorLine!), 'the error line is not inside the row strip').toBe(false)
      expect(errorLine!.getAttribute('data-image-call-id')).toBe(failB)
      expect(errorLine!.closest('[data-testid="create-image-thumbnail"]'), 'error line is outside the thumbnails').toBeNull()
      // The next turn's picture is its own large picture, not in the row.
      const nextPic = largePictures().find((pic) => callIdOf(pic) === nextId)
      expect(nextPic, 'next turn picture is drawn large').toBeDefined()
      expect(row.contains(nextPic!), 'next turn picture is not in the first row').toBe(false)
      view.unmount()
    })
  })

  it('T-41 turn without a person: a reply with two pictures and no user message still forms its own row', async () => {
    const a = 'call-nouser-a'
    const b = 'call-nouser-b'
    seedSession([
      {
        id: `${SID}_assistant_solo`,
        role: 'assistant',
        content: '',
        timestamp: NOW(),
        status: 'done',
        agentId: 'agent-1',
        turnId: 'turn-scheduled',
        tool_calls: [
          savedCall(a, { text: successText('images/s1.png') }, 'success'),
          savedCall(b, { text: successText('images/s2.png') }, 'success'),
        ],
        media: [
          attachment(mediaUrl('m-s1'), 's1.png', a, lib('images/s1.png')),
          attachment(mediaUrl('m-s2'), 's2.png', b, lib('images/s2.png')),
        ],
      },
    ])
    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(rows().length, 'row forms without a person message').toBe(1))
      expect((rows()[0].textContent ?? '')).toContain('2 pictures')
      expect(within(rows()[0]).getAllByTestId('create-image-thumbnail').map(callIdOf)).toEqual([a, b])
      view.unmount()
    })
  })

  it('T-41 opening a thumbnail shows both actions for its own picture', async () => {
    const blue = 'call-open-blue'
    seedSession([
      { id: `${SID}_user`, role: 'user', content: 'Make two', timestamp: NOW(), status: 'done' },
      {
        id: `${SID}_assistant`,
        role: 'assistant',
        content: '',
        timestamp: NOW(),
        status: 'done',
        agentId: 'agent-1',
        turnId: 'turn-open',
        tool_calls: [
          savedCall('call-open-red', { text: successText('images/red.png') }, 'success'),
          savedCall(blue, { text: successText('images/blue.png') }, 'success'),
        ],
        media: [
          attachment(mediaUrl('m-open-red'), 'red.png', 'call-open-red', lib('images/red.png')),
          attachment(mediaUrl('m-open-blue'), 'blue.png', blue, lib('images/blue.png')),
        ],
      },
    ])
    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(rows().length).toBe(1))
      const blueThumb = thumbs().find((t) => callIdOf(t) === blue)
      expect(blueThumb, 'blue thumbnail exists').toBeDefined()
      const button = within(rows()[0]).getByRole('button', { name: 'blue.png' })
      expect(button).toBe(blueThumb)
      await act(async () => {
        fireEvent.click(button)
      })
      const viewer = within(await screen.findByRole('dialog', { name: 'blue.png' }))
      expect(viewer.getByRole('button', { name: 'Open in Library' })).toBeVisible()
      expect(viewer.getByRole('button', { name: 'Change this picture' })).toBeVisible()
      expect(viewer.getByRole('img', { name: 'blue.png' })).toHaveAttribute('src', mediaUrl('m-open-blue'))
      view.unmount()
    })
  })

  it('T-41 live: one row forms live and stays after the turn ends (done), error line below', async () => {
    await withVirtualizerMetrics(async () => {
      seedSession([
        { id: `${SID}_user`, role: 'user', content: 'Make two pictures', timestamp: NOW(), status: 'done' },
        {
          id: `${SID}_assistant`,
          role: 'assistant',
          content: '',
          timestamp: NOW(),
          status: 'streaming',
          isStreaming: true,
          agentId: 'agent-1',
          turnId: 'turn-row-live',
        },
      ], true)
      await mountScreen()
      const ok1 = 'call-live-row-1'
      const fail2 = 'call-live-row-2'
      const ok3 = 'call-live-row-3'
      sendFrames([
        startFrame(ok1),
        startFrame(fail2),
        startFrame(ok3),
        mediaFrame(ok1, [part(mediaUrl('m-l1'), 'l1.png', lib('images/l1.png'))]),
        mediaFrame(ok3, [part(mediaUrl('m-l3'), 'l3.png', lib('images/l3.png'))]),
        resultFrame(ok1, successText('images/l1.png'), 'success'),
        resultFrame(fail2, failure(), 'error'),
        resultFrame(ok3, successText('images/l3.png'), 'success'),
      ])
      await waitFor(() => expect(rows().length, 'live row forms').toBe(1))
      expect(within(rows()[0]).getAllByTestId('create-image-thumbnail').map(callIdOf)).toEqual([ok1, ok3])
      expect(lines().find((l) => l.getAttribute('data-image-line') === 'failure')?.getAttribute('data-image-call-id')).toBe(fail2)
      sendFrames([{ type: 'done', session_id: SID, turn_id: 'turn-row-live' } as DoneFrame])
      await waitFor(() => expect(rows().length, 'row stays after done').toBe(1))
      expect(within(rows()[0]).getAllByTestId('create-image-thumbnail').map(callIdOf)).toEqual([ok1, ok3])
    })
  })
})

function savedPicturedAnswer(id: string, turnId: string, content: string, ...callIds: string[]): ChatMessage {
  return {
    id,
    turnId,
    role: 'assistant',
    agentId: 'agent-1',
    content,
    timestamp: NOW(),
    status: 'done',
    tool_calls: callIds.map(callId => savedCall(callId, { text: successText(`images/${callId}.png`) }, 'success')),
    media: callIds.map(callId => attachment(mediaUrl(callId), `${callId}.png`, callId, lib(`images/${callId}.png`))),
  }
}

function personMessage(id: string, content: string): ChatMessage {
  return { id, role: 'user', content, timestamp: NOW(), status: 'done' }
}

function announceTurn(turnId: string): void {
  sendFrames([{
    type: 'turn_started', session_id: SID,
    active_turn: { turn_id: turnId, agent_id: 'agent-1', started_at: NOW() },
  }])
}

function answerToken(id: string, turnId: string, content: string): ServerFrame {
  return { type: 'token', session_id: SID, message_id: id, turn_id: turnId, agent_id: 'agent-1', content }
}

function personEcho(message: ChatMessage): ServerFrame {
  return { type: 'user_message', session_id: SID, id: message.id, content: message.content, timestamp: message.timestamp }
}

function completePicture(callId: string): void {
  const path = `images/${callId}.png`
  sendFrames([
    startFrame(callId),
    mediaFrame(callId, [part(mediaUrl(callId), `${callId}.png`, lib(path))]),
    resultFrame(callId, successText(path), 'success'),
  ])
}

function expectTranscriptOrder(...ids: string[]): void {
  const messages = document.querySelectorAll('[data-testid="assistant-message"], [data-testid="user-message"]')
  expect(Array.from(messages, message => message.getAttribute('data-message-id')), 'answers and person messages stay in order').toEqual(ids)
}

function answerScope(id: string, turnId: string) {
  const answer = document.querySelector<HTMLElement>(`[data-testid="assistant-message"][data-message-id="${id}"]`)
  if (!answer) throw new Error(`Answer ${id} is not rendered`)
  expect(answer.getAttribute('data-turn-id'), `turn ID of ${id}`).toBe(turnId)
  return within(answer)
}

function expectLargePicture(id: string, turnId: string, callId: string): void {
  const answer = answerScope(id, turnId)
  const groupedCalls = answer.queryAllByTestId('create-image-thumbnail').map(callIdOf)
  expect(groupedCalls, `no grouped pictures under ${id}`).toEqual([])
  expect(answer.queryByTestId('create-image-row'), `no picture row under ${id}`).toBeNull()
  const large = answer.getByTestId('create-image-picture')
  expect(callIdOf(large), `only ${id}'s own picture is large`).toBe(callId)
  expect(within(large).getByAltText(`${callId}.png`).getAttribute('src'), `picture source under ${id}`).toBe(mediaUrl(callId))
}

function expectPictureRow(id: string, turnId: string, callIds: readonly string[]): void {
  const answer = answerScope(id, turnId)
  const row = within(answer.getByTestId('create-image-row'))
  expect(row.getByText('2 pictures', { exact: true }).textContent).toBe('2 pictures')
  const thumbnails = row.getAllByTestId('create-image-thumbnail')
  expect(thumbnails.map(callIdOf), `thumbnail call order under ${id}`).toEqual(callIds)
  expect(thumbnails.map(thumb => thumb.getAttribute('src')), `thumbnail source order under ${id}`).toEqual(callIds.map(mediaUrl))
  expect(answer.queryAllByTestId('create-image-picture'), `no duplicate large picture under ${id}`).toHaveLength(0)
}

function expectPictureOrder(...callIds: string[]): void {
  const pictures = document.querySelectorAll('[data-testid="create-image-picture"], [data-testid="create-image-thumbnail"]')
  expect(Array.from(pictures, callIdOf), 'created pictures appear once each, in reading order').toEqual(callIds)
  for (const callId of callIds) {
    expect(within(document.body).getAllByAltText(`${callId}.png`), `no ordinary-media duplicate of ${callId}`).toHaveLength(1)
  }
}

const repeatedTurn = 'turn-repeated'
const olderAnswerId = 'answer-older'
const newerAnswerId = 'answer-newer'
const betweenAnswersId = 'person-between-answers'
const olderCall = 'call-older'
// Use a non-alphabetical order to catch a sort by file name instead of call order.
const newerCalls = ['call-newer-z', 'call-newer-a'] as const
const betweenAnswersText = 'Now make two more pictures.'

function expectRepeatedTurnPictures(): void {
  expectTranscriptOrder(olderAnswerId, betweenAnswersId, newerAnswerId)
  expectLargePicture(olderAnswerId, repeatedTurn, olderCall)
  expectPictureRow(newerAnswerId, repeatedTurn, newerCalls)
  expectPictureOrder(olderCall, ...newerCalls)
}

describe('#2310 T-41 — which answer owns the pictures', () => {
  it('saved transcript: repeated turn IDs keep the large picture in the older answer and the ordered row in the newer one', async () => {
    await withVirtualizerMetrics(async () => {
      seedSession([
        savedPicturedAnswer(olderAnswerId, repeatedTurn, 'Here is the first picture.', olderCall),
        personMessage(betweenAnswersId, betweenAnswersText),
        savedPicturedAnswer(newerAnswerId, repeatedTurn, 'Here are two more.', ...newerCalls),
      ])
      await mountScreen()
      await waitFor(expectRepeatedTurnPictures)
    })
  })

  it('saved transcript: loading only the newer answer keeps the same ordered two-picture row', async () => {
    await withVirtualizerMetrics(async () => {
      seedSession([savedPicturedAnswer(newerAnswerId, repeatedTurn, 'Here are two more.', ...newerCalls)])
      await mountScreen()
      await waitFor(() => {
        expectTranscriptOrder(newerAnswerId)
        expectPictureRow(newerAnswerId, repeatedTurn, newerCalls)
        expectPictureOrder(...newerCalls)
      })
    })
  })

  it('a live answer reusing a saved turn ID keeps the same picture ownership and order through done and a fresh transcript mount', async () => {
    await withVirtualizerMetrics(async () => {
      seedSession([savedPicturedAnswer(olderAnswerId, repeatedTurn, 'Here is the first picture.', olderCall)])
      const view = await mountScreen()
      await waitFor(() => expectLargePicture(olderAnswerId, repeatedTurn, olderCall))

      sendFrames([personEcho(personMessage(betweenAnswersId, betweenAnswersText))])
      announceTurn(repeatedTurn)
      sendFrames([answerToken(newerAnswerId, repeatedTurn, 'Here are two more.')])
      for (const callId of newerCalls) completePicture(callId)
      expect(useChatStore.getState().isStreaming, 'the newer answer is still live').toBe(true)
      await waitFor(expectRepeatedTurnPictures)

      sendFrames([{
        type: 'done', session_id: SID, turn_id: repeatedTurn, message_id: newerAnswerId, stats: { tokens: 9, cost: 0 },
      }])
      expect(useChatStore.getState().isStreaming, 'done ends the live answer').toBe(false)
      await waitFor(expectRepeatedTurnPictures)

      const finalized = useChatStore.getState().messages
      view.unmount()
      seedSession(finalized)
      await mountScreen()
      await waitFor(expectRepeatedTurnPictures)
    })
  })

  it('two sequential pictured calls in one live answer form one ordered row', async () => {
    const turnId = 'turn-two-rounds'
    const answerId = 'answer-two-rounds'
    const firstCall = 'call-round-first'
    const secondCall = 'call-round-second'
    await withVirtualizerMetrics(async () => {
      seedSession([])
      await mountScreen()
      announceTurn(turnId)
      sendFrames([answerToken(answerId, turnId, 'Here is the first picture.')])
      completePicture(firstCall)
      await waitFor(() => expectLargePicture(answerId, turnId, firstCall))
      expect(useChatStore.getState().toolCalls[firstCall]?.status, 'the first result has settled before the next start').toBe('success')

      sendFrames([answerToken('second-round-token', turnId, 'Now the next picture.')])
      completePicture(secondCall)
      await waitFor(() => {
        expectTranscriptOrder(answerId)
        expectPictureRow(answerId, turnId, [firstCall, secondCall])
        expectPictureOrder(firstCall, secondCall)
      })
    })
  })

  it('a person message inside a live turn leaves one large picture on each side rather than a shared row', async () => {
    const turnId = 'turn-with-person-message'
    const beforeId = 'answer-before-person'
    const afterId = 'answer-after-person'
    const beforeCall = 'call-before-person'
    const afterCall = 'call-after-person'
    const between = personMessage('person-mid-turn', 'Make the next picture different.')
    await withVirtualizerMetrics(async () => {
      seedSession([])
      await mountScreen()
      announceTurn(turnId)
      sendFrames([answerToken(beforeId, turnId, 'Here is the first picture.')])
      completePicture(beforeCall)
      await waitFor(() => expectLargePicture(beforeId, turnId, beforeCall))

      sendFrames([personEcho(between), answerToken(afterId, turnId, 'Here is the next one.')])
      completePicture(afterCall)
      expect(useChatStore.getState().isStreaming, 'there was no turn end between the pictures').toBe(true)
      await waitFor(() => {
        expectTranscriptOrder(beforeId, between.id, afterId)
        expectLargePicture(beforeId, turnId, beforeCall)
        expectLargePicture(afterId, turnId, afterCall)
        expect(rows(), 'no shared row crosses the person message').toHaveLength(0)
        expectPictureOrder(beforeCall, afterCall)
      })
    })
  })

  it('saved transcript: a picture with no loaded call remains ordinary media in its own answer', async () => {
    const turnId = 'turn-with-missing-call'
    const missingAnswer = 'answer-with-missing-call'
    const knownAnswer = 'answer-with-known-call'
    const filename = 'missing-call.png'
    const url = mediaUrl('missing-call-image')
    const knownCall = 'call-still-present'
    await withVirtualizerMetrics(async () => {
      seedSession([
        {
          ...savedPicturedAnswer(missingAnswer, turnId, 'Here is the saved picture.'),
          media: [attachment(url, filename, 'call-not-on-page', lib(`images/${filename}`))],
        },
        savedPicturedAnswer(knownAnswer, turnId, 'Here is the next picture.', knownCall),
      ])
      await mountScreen()
      await waitFor(() => {
        expectTranscriptOrder(missingAnswer, knownAnswer)
        const owner = answerScope(missingAnswer, turnId)
        const ordinaryImage = owner.getByAltText(filename, { exact: true })
        expect(ordinaryImage.getAttribute('src'), 'missing call does not hide the image').toBe(url)
        expect(owner.getByRole('button', { name: `Open ${filename} in Library` }).getAttribute('data-testid')).toBe('assistant-media-open-in-library')
        expect(within(document.body).getAllByAltText(filename, { exact: true }), 'the image is displayed only in its original answer').toEqual([ordinaryImage])
        expectLargePicture(knownAnswer, turnId, knownCall)
        expect(rows(), 'the unowned call does not create or join a picture row').toHaveLength(0)
        expectPictureOrder(knownCall)
      })
    })
  })
})
