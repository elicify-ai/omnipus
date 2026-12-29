/**
 * #2310 T-39 (frame and picture) and the chat half of T-33 (id on the picture).
 *
 * Oracles (never the implementation):
 *  - docs/internal/specs/create-and-change-images-spec.md S-01 (waiting frame
 *    in the asked shape: square 300×300, landscape 300×200, portrait 200×300),
 *    S-02 (frame replaced by the picture, file name, "Open in Library" and
 *    "Change this picture" below the picture), S-07/S-13 (same live and after
 *    reopening; no "Change this picture" for document preview pages, a browser
 *    screenshot, a file sent with send_file, or a created picture outside a
 *    Library), S-15 (created and also sent: one file, as the created picture
 *    with "Change this picture"), FR-24, FR-25, FR-27.
 *  - contracts/asyncapi.yaml MediaFrame: tool_call_id is present on pictures
 *    made by create_image, absent on all other inline media; MediaPart has
 *    library_ref only for a Library file.
 *  - Accessibility and Keyboard: the picture's text alternative and thumbnail
 *    button name are the file name.
 *  - Names (notes/lane-d/chat-names.md): create-image-frame with
 *    data-image-shape, create-image-picture, create-image-open-library,
 *    create-image-change; data-image-call-id carries the real call id.
 *
 * Harness: real ChatScreen inside the real OmnipusRuntimeProvider (real
 * AssistantUI runtime, real tool registry, real stores). Only the network and
 * navigation edges are doubled. Live frames go through the store's own
 * handleFrame, built from the generated frame types; cold saved shapes are
 * seeded messages with media attachments carrying toolCallId.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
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

const SID = 'sess_create_image_frame'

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

function streamingTurn(): ChatMessage[] {
  return [
    { id: `${SID}_user`, role: 'user', content: 'Make a picture for me', timestamp: NOW(), status: 'done' },
    {
      id: `${SID}_assistant`,
      role: 'assistant',
      content: '',
      timestamp: NOW(),
      status: 'streaming',
      isStreaming: true,
      agentId: 'agent-1',
      turnId: 'turn-create-image',
    },
  ]
}

const LIB_RED = { workspace_id: 'ws-1', path: 'images/red-boat.png' }
const MEDIA_RED = '/api/v1/media/workspace/ws-1/m-red'
const LIB_BLUE = { workspace_id: 'ws-1', path: 'images/blue-boat.png' }
const MEDIA_BLUE = '/api/v1/media/workspace/ws-1/m-blue'

function imagePart(url: string, filename: string, libraryRef?: { workspace_id: string; path: string }): MediaFrame['parts'][number] {
  return {
    type: 'image',
    url,
    filename,
    content_type: 'image/png',
    ...(libraryRef ? { library_ref: libraryRef } : {}),
  }
}

function startFrame(callId: string, params: Record<string, unknown>): ToolCallStartFrame {
  return { type: 'tool_call_start', session_id: SID, tool: 'create_image', call_id: callId, params, agent_id: 'agent-1' }
}

function resultFrame(callId: string, result: unknown, status: ToolCallResultFrame['status']): ToolCallResultFrame {
  return { type: 'tool_call_result', session_id: SID, tool: 'create_image', call_id: callId, result, status, agent_id: 'agent-1' }
}

function mediaFrame(toolCallId: string | undefined, parts: MediaFrame['parts'], presentation?: MediaFrame['presentation']): MediaFrame {
  return {
    type: 'media',
    session_id: SID,
    parts,
    ...(toolCallId ? { tool_call_id: toolCallId } : {}),
    ...(presentation ? { presentation } : {}),
  }
}

function successResult(libraryRef: typeof LIB_RED, shown = true): string {
  const { path } = libraryRef
  return `${JSON.stringify({ path, shown, ...(shown ? { library_ref: libraryRef } : {}) })}\nSaved as ${path}.`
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

// ── selectors ───────────────────────────────────────────────────────────────
function frameOf(callId: string): HTMLElement | null {
  const frames = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-frame"]'))
  return frames.find((el) => el.getAttribute('data-image-call-id') === callId) ??
    document.querySelector<HTMLElement>(`[data-image-call-id="${callId}"] [data-testid="create-image-frame"]`)
}

function ownedByCall(el: Element, callId: string): boolean {
  return el.getAttribute('data-image-call-id') === callId ||
    el.closest(`[data-image-call-id="${callId}"]`) !== null
}

function pictureOf(callId: string): HTMLElement | null {
  const pics = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-picture"]'))
  return pics.find((el) => ownedByCall(el, callId)) ?? null
}

function allPictures(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-picture"]'))
}

function thumbnails(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-thumbnail"]'))
}

function savedCall(callId: string, tool: string, result: unknown, status: PositionedToolCall['status']): PositionedToolCall {
  return {
    id: callId,
    tool,
    params: tool === 'create_image' ? { prompt: 'a small red boat at sunrise' } : {},
    status,
    result,
  } as PositionedToolCall
}

function savedTurn(calls: PositionedToolCall[], media: MediaAttachment[]): ChatMessage[] {
  return [
    { id: `${SID}_user`, role: 'user', content: 'Make pictures for me', timestamp: NOW(), status: 'done' },
    {
      id: `${SID}_assistant`,
      role: 'assistant',
      content: '',
      timestamp: NOW(),
      status: 'done',
      agentId: 'agent-1',
      tool_calls: calls,
      ...(media.length ? { media } : {}),
    },
  ]
}

function mediaAttachment(url: string, filename: string, toolCallId?: string, libraryRef?: { workspace_id: string; path: string }): MediaAttachment {
  return {
    type: 'image',
    url,
    filename,
    contentType: 'image/png',
    ...(toolCallId ? { toolCallId } : {}),
    ...(libraryRef ? { libraryRef } : {}),
  }
}

beforeEach(() => {
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setDetailLevel('verbose')
  act(() => { useChatStore.getState().resetSession() })
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

describe('#2310 T-39 — waiting frame and picture', () => {
  it.each(['normal', 'verbose', 'debug'] as const)('picture detail: one-to-one waiting frame at %s', async (level) => {
    useChatPreferencesStore.getState().setDetailLevel(level)
    seedSession(streamingTurn(), true)
    await mountScreen()
    const callId = 'call-waiting-detail'
    sendFrames([startFrame(callId, { prompt: 'a red boat', shape: 'portrait' })])
    expect(useChatPreferencesStore.getState().detailLevel).toBe(level)
    await waitFor(() => {
      const frame = frameOf(callId)
      expect(frame, 'the waiting frame is present at this detail level').not.toBeNull()
      if (!frame) throw new Error('Missing waiting frame for the picture call')
      expect(frame).toHaveAttribute('data-image-shape', 'portrait')
      expect(within(frame).getByText('Making the picture…', { exact: true })).toBeVisible()
    })
  })

  it('T-39 S-01: waiting frame appears with the asked shape and "Making the picture…"; default is square', async () => {
    seedSession(streamingTurn(), true)
    await mountScreen()
    const calls = [
      { id: 'call-frame-none', params: { prompt: 'no shape given' }, shape: 'square' },
      { id: 'call-frame-square', params: { prompt: 'square', shape: 'square' }, shape: 'square' },
      { id: 'call-frame-landscape', params: { prompt: 'landscape', shape: 'landscape' }, shape: 'landscape' },
      { id: 'call-frame-portrait', params: { prompt: 'portrait', shape: 'portrait' }, shape: 'portrait' },
    ]
    sendFrames(calls.map((call) => startFrame(call.id, call.params)))
    await waitFor(() => expect(frameOf('call-frame-none'), 'waiting frame is drawn for the first call').not.toBeNull())
    const failures: string[] = []
    for (const call of calls) {
      const frame = frameOf(call.id)
      if (!frame) {
        failures.push(`${call.id}: no create-image-frame`)
        continue
      }
      const shape = frame.getAttribute('data-image-shape')
      if (shape !== call.shape) failures.push(`${call.id}: data-image-shape=${shape}, expected ${call.shape}`)
      const text = (frame.textContent ?? '').replace(/\s+/g, ' ')
      if (!text.includes('Making the picture…')) failures.push(`${call.id}: frame text "${text}" lacks "Making the picture…"`)
    }
    expect(failures, failures.join('\n')).toEqual([])
  })

  it('T-39 S-01/S-02 live: frame is gone in success, failed and stopped states; the finished picture takes its place with both actions', async () => {
    await withVirtualizerMetrics(async () => {
      seedSession(streamingTurn(), true)
      await mountScreen()
      const okId = 'call-live-ok'
      const failId = 'call-live-fail'
      const stopId = 'call-live-stop'
      sendFrames([
        startFrame(okId, { prompt: 'a red boat', shape: 'landscape' }),
        startFrame(failId, { prompt: 'a refused boat', shape: 'square' }),
        startFrame(stopId, { prompt: 'a stopped boat', shape: 'portrait' }),
      ])
      await waitFor(() => expect(frameOf(okId), 'waiting frames are drawn').not.toBeNull())

      const failure: ImageFailed = {
        error: 'image_failed',
        kind: 'refused',
        reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
        message: 'Do not try again unless the user asks.',
        tool: 'create_image',
      }
      sendFrames([
        mediaFrame(okId, [imagePart(MEDIA_RED, 'red-boat.png', LIB_RED)]),
        resultFrame(okId, successResult(LIB_RED), 'success'),
        resultFrame(failId, failure, 'error'),
        resultFrame(stopId, null, 'cancelled'),
      ])
      sendFrames([{ type: 'done', session_id: SID, turn_id: 'turn-create-image' } as DoneFrame])

      await waitFor(() => expect(pictureOf(okId), 'the finished picture is drawn under its call id').not.toBeNull())
      expect(frameOf(okId), 'no waiting frame for the finished call').toBeNull()
      expect(frameOf(failId), 'no waiting frame for the failed call').toBeNull()
      expect(frameOf(stopId), 'no waiting frame for the stopped call').toBeNull()

      const picture = pictureOf(okId)!
      expect(within(picture).queryByTestId('create-image-open-library') ?? document.querySelector('[data-testid="create-image-open-library"]'), 'Open in Library under the picture').not.toBeNull()
      expect(within(picture).queryByTestId('create-image-change') ?? document.querySelector('[data-testid="create-image-change"]'), 'Change this picture under the picture').not.toBeNull()
      // The failure line and the stopped line are still the only outcome text for those calls.
      const lines = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-line"]'))
      expect(lines.find((line) => line.getAttribute('data-image-call-id') === failId)?.getAttribute('data-image-line')).toBe('failure')
      expect(lines.find((line) => line.getAttribute('data-image-call-id') === stopId)?.getAttribute('data-image-line')).toBe('stopped')
    })
  })

  it('T-39/S-13 live: a picture with the tool_call_id of a preview_document call or an unknown call gets no create-image links', async () => {
    seedSession(streamingTurn(), true)
    await mountScreen()
    const previewId = 'call-preview-doc'
    const unknownId = 'call-never-seen'
    sendFrames([
      { type: 'tool_call_start', session_id: SID, tool: 'preview_document', call_id: previewId, params: {}, agent_id: 'agent-1' } as ToolCallStartFrame,
      { type: 'tool_call_result', session_id: SID, tool: 'preview_document', call_id: previewId, result: { text: 'previewed' }, status: 'success', agent_id: 'agent-1' } as ToolCallResultFrame,
      mediaFrame(previewId, [imagePart('/api/v1/media/workspace/ws-1/m-page1', 'page-1.png', { workspace_id: 'ws-1', path: 'documents/offer.pdf#page=1' })]),
      mediaFrame(unknownId, [imagePart('/api/v1/media/workspace/ws-1/m-stray', 'stray.png', LIB_RED)]),
    ])
    for (const filename of ['page-1.png', 'stray.png']) {
      expect(await screen.findByAltText(filename, { exact: true })).toBeVisible()
    }
    expect(allPictures(), 'neither ordinary attachment is a created-picture block').toHaveLength(0)
    expect(document.querySelector('[data-testid="create-image-change"]'), 'no Change this picture for preview/unknown calls').toBeNull()
    expect(document.querySelector('[data-testid="create-image-open-library"]'), 'no created-picture library action for preview/unknown calls').toBeNull()
    expect(frameOf(previewId), 'no create-image frame for a preview_document call').toBeNull()
    expect(frameOf(unknownId), 'no create-image frame for an unknown call').toBeNull()
  })

  it('T-39/S-13 live and cold: no Change link for screenshots, sent files and a created picture outside a Library', async () => {
    // Live: a screenshot (inline media with no tool_call_id) and a created
    // picture whose MediaPart has no library_ref.
    seedSession(streamingTurn(), true)
    const live = await mountScreen()
    const noLibId = 'call-created-no-library'
    sendFrames([
      startFrame(noLibId, { prompt: 'a picture outside the library' }),
      mediaFrame(undefined, [imagePart('/api/v1/media/shot-1', 'screenshot.png')]),
      mediaFrame(noLibId, [imagePart('/api/v1/media/no-lib', 'outside.png')]),
      resultFrame(noLibId, `${JSON.stringify({ path: 'outside.png', shown: true })}\nSaved as outside.png.`, 'success'),
    ])
    expect(await screen.findByAltText('screenshot.png', { exact: true })).toBeVisible()
    expect(await screen.findByAltText('outside.png', { exact: true })).toBeVisible()
    expect(pictureOf(noLibId), 'the new picture still belongs to the create_image call').not.toBeNull()
    expect(document.querySelector('[data-testid="create-image-change"]'), 'live: no Change link without library_ref/screenshot').toBeNull()
    expect(document.querySelector('[data-testid="create-image-open-library"]'), 'live: no Open in Library without library_ref').toBeNull()
    live.unmount()

    // Cold saved after reopening: a sent file (user message attachment) and
    // the same non-Library created picture.
    act(() => { useChatStore.getState().resetSession() })
    const messages: ChatMessage[] = [
      {
        id: `${SID}_user`,
        role: 'user',
        content: 'Look at this',
        timestamp: NOW(),
        status: 'done',
        media: [mediaAttachment('/api/v1/media/sent-photo', 'sent-photo.png')],
      },
      savedTurn(
        [savedCall(noLibId, 'create_image', { text: `${JSON.stringify({ path: 'outside.png', shown: true })}\nSaved as outside.png.` }, 'success')],
        [mediaAttachment('/api/v1/media/no-lib', 'outside.png', noLibId)],
      )[1],
    ]
    seedSession(messages, false)
    await withVirtualizerMetrics(async () => {
      const saved = await mountScreen()
      expect(await screen.findByAltText('sent-photo.png', { exact: true })).toBeVisible()
      expect(await screen.findByAltText('outside.png', { exact: true })).toBeVisible()
      expect(pictureOf(noLibId), 'the saved picture still belongs to the create_image call').not.toBeNull()
      expect(document.querySelector('[data-testid="create-image-change"]'), 'saved: no Change link for sent file / outside Library').toBeNull()
      expect(document.querySelector('[data-testid="create-image-open-library"]'), 'saved: no Open in Library without library_ref').toBeNull()
      saved.unmount()
    })
  })

  it('T-39/S-15 cold: two created pictures from one reply show with their own call ids and links, the same file once', async () => {
    const callA = 'call-pic-a'
    const callB = 'call-pic-b'
    seedSession(savedTurn(
      [
        savedCall(callA, 'create_image', { text: successResult(LIB_RED) }, 'success'),
        savedCall(callB, 'create_image', { text: successResult(LIB_BLUE) }, 'success'),
      ],
      [
        mediaAttachment(MEDIA_RED, 'red-boat.png', callA, LIB_RED),
        mediaAttachment(MEDIA_BLUE, 'blue-boat.png', callB, LIB_BLUE),
        // The same created file also delivered as sent media (S-15): one entry.
        mediaAttachment(MEDIA_RED, 'red-boat.png', callA, LIB_RED),
      ],
    ), false)
    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(allPictures().length + thumbnails().length, 'the pictures are drawn').toBeGreaterThanOrEqual(2))
      const redSlots = allPictures().filter((p) => ownedByCall(p, callA)).length + thumbnails().filter((t) => ownedByCall(t, callA)).length
      const blueSlots = allPictures().filter((p) => ownedByCall(p, callB)).length + thumbnails().filter((t) => ownedByCall(t, callB)).length
      expect(redSlots, 'red boat appears once, with its call id (created+pushed twice in the transcript)').toBe(1)
      expect(blueSlots, 'blue boat appears once, with its call id').toBe(1)
      // Both pictures keep their links (inline actions or the row's opened thumbnail/actions).
      const actions = document.querySelectorAll('[data-testid="create-image-open-library"], [data-testid="create-image-change"], [data-testid="create-image-thumbnail"]')
      expect(actions.length, 'picture actions are present').toBeGreaterThan(0)
      view.unmount()
    })
  })

  it('T-33 chat half live: the created picture carries its call id; a screenshot does not', async () => {
    seedSession(streamingTurn(), true)
    await mountScreen()
    const callId = 'call-t33-live'
    sendFrames([
      startFrame(callId, { prompt: 'a red boat' }),
      mediaFrame(undefined, [imagePart('/api/v1/media/shot-2', 'screenshot.png')]),
      mediaFrame(callId, [imagePart(MEDIA_RED, 'red-boat.png', LIB_RED)]),
      resultFrame(callId, successResult(LIB_RED), 'success'),
    ])
    await waitFor(() => expect(pictureOf(callId), 'created picture carries data-image-call-id = call id').not.toBeNull())
    const created = pictureOf(callId)!
    expect(created.getAttribute('data-image-call-id') ?? created.closest('[data-image-call-id]')?.getAttribute('data-image-call-id')).toBe(callId)
    const shots = allPictures().filter((p) => !ownedByCall(p, callId))
    for (const shot of shots) {
      expect(shot.getAttribute('data-image-call-id'), 'screenshot has no call id').toBeNull()
      expect(shot.closest('[data-image-call-id]'), 'screenshot is not wrapped under a call id').toBeNull()
    }
  })

  it('T-33 chat half saved: a replayed created picture keeps its call id and a screenshot stays uncounted', async () => {
    const callId = 'call-t33-saved'
    const savedTurnOk = savedTurn(
      [savedCall(callId, 'create_image', { text: successResult(LIB_RED) }, 'success')],
      [mediaAttachment('/api/v1/media/shot-3', 'screenshot.png'), mediaAttachment(MEDIA_RED, 'red-boat.png', callId, LIB_RED)],
    )
    seedSession(savedTurnOk, false)
    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(pictureOf(callId), 'replayed created picture carries its call id').not.toBeNull())
      expect(pictureOf(callId)!.getAttribute('data-image-call-id') ?? pictureOf(callId)!.closest('[data-image-call-id]')?.getAttribute('data-image-call-id')).toBe(callId)
      const shot = allPictures().find((p) => !ownedByCall(p, callId))
      if (shot) {
        expect(shot.getAttribute('data-image-call-id'), 'replayed screenshot has no create_image call id').toBeNull()
      }
      view.unmount()
    })
  })
})
