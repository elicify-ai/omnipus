/**
 * #2310 T-43 — "Change this picture" attaches the picture once and keeps the text.
 *
 * Oracles (never the implementation):
 *  - docs/internal/specs/create-and-change-images-spec.md S-08 ("Change this
 *    picture" attaches the file once, the text stays, the box has the focus),
 *    Accessibility and Keyboard ("Change this picture" closes the viewer, if
 *    open, and moves the focus to the message box; selecting it twice attaches
 *    the file once), FR-31, T-43 (with two pictures the message holds exactly
 *    the reference of the clicked one's MediaFrame; the viewer opened from the
 *    Library does not have the two actions).
 *  - Existing composer contract from src/lib/library-attachment.ts: a staged
 *    Library pick is { mediaId, ref, filename, contentType }; a message frame
 *    carries `media` refs; mediaRefURL maps media://workspace/<ws>/<id> to
 *    /api/v1/media/workspace/<ws>/<id> and media://<id> to /api/v1/media/<id>.
 *    The inverse is the expected ref of a picture's MediaFrame URL.
 *  - Names (notes/lane-d/chat-names.md): create-image-change (inline),
 *    create-image-viewer-change / create-image-viewer-open-library (viewer),
 *    data-image-call-id on the picture/thumbnail.
 *
 * Harness: real ChatScreen inside the real OmnipusRuntimeProvider, real
 * composer/composer draft store, real MediaLightbox mounted beside it (the app
 * root mounts it), real message list. Only the network/navigation edges are
 * doubled; the WebSocket transport records the outbound message frame.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render, screen, waitFor, fireEvent } from '@testing-library/react'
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
import { getDraft, setDraftText } from '@/store/chat/drafts'
import { clearLibraryAttachments, getLibraryAttachments } from '@/lib/library-attachment'
import { submitDraft } from '@/lib/bound-send'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'
import { ChatScreen } from './ChatScreen'
import { MediaLightbox } from './MediaLightbox'

const SID = 'sess_create_image_change'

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
      <OmnipusRuntimeProvider>
        {children}
        <MediaLightbox />
      </OmnipusRuntimeProvider>
    </QueryClientProvider>
  )
}

const LIB_RED = { workspace_id: 'ws-1', path: 'images/red-boat.png' }
const LIB_BLUE = { workspace_id: 'ws-1', path: 'images/blue-boat.png' }
const URL_RED = '/api/v1/media/workspace/ws-1/m-red'
const URL_BLUE = '/api/v1/media/workspace/ws-1/m-blue'
const REF_RED = 'media://workspace/ws-1/m-red'
const REF_BLUE = 'media://workspace/ws-1/m-blue'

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

function savedCall(callId: string, path: string): PositionedToolCall {
  return {
    id: callId,
    tool: 'create_image',
    params: { prompt: `prompt for ${path}` },
    status: 'success',
    result: { text: `${JSON.stringify({ path, shown: true, library_ref: lib(path) })}\nSaved as ${path}.` },
  } as PositionedToolCall
}

function lib(path: string): { workspace_id: string; path: string } {
  return { workspace_id: 'ws-1', path }
}

function attachment(url: string, filename: string, toolCallId: string, libraryRef: { workspace_id: string; path: string }): MediaAttachment {
  return { type: 'image', url, filename, contentType: 'image/png', toolCallId, libraryRef }
}

function singlePictureTurn(): ChatMessage[] {
  return [
    { id: `${SID}_user`, role: 'user', content: 'Make a red boat', timestamp: NOW(), status: 'done' },
    {
      id: `${SID}_assistant`,
      role: 'assistant',
      content: '',
      timestamp: NOW(),
      status: 'done',
      agentId: 'agent-1',
      turnId: 'turn-change-1',
      tool_calls: [savedCall('call-change-red', LIB_RED.path)],
      media: [attachment(URL_RED, 'red-boat.png', 'call-change-red', LIB_RED)],
    },
  ]
}

function twoPictureTurn(): ChatMessage[] {
  return [
    { id: `${SID}_user`, role: 'user', content: 'Make two boats', timestamp: NOW(), status: 'done' },
    {
      id: `${SID}_assistant`,
      role: 'assistant',
      content: '',
      timestamp: NOW(),
      status: 'done',
      agentId: 'agent-1',
      turnId: 'turn-change-2',
      tool_calls: [savedCall('call-change-red', LIB_RED.path), savedCall('call-change-blue', LIB_BLUE.path)],
      media: [
        attachment(URL_RED, 'red-boat.png', 'call-change-red', LIB_RED),
        attachment(URL_BLUE, 'blue-boat.png', 'call-change-blue', LIB_BLUE),
      ],
    },
  ]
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

function changeButton(callId: string): HTMLElement {
  const buttons = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-change"]'))
  const match = buttons.find((el) => el.getAttribute('data-image-call-id') === callId || el.closest(`[data-image-call-id="${callId}"]`))
  expect(match, `inline Change this picture for ${callId}`).toBeDefined()
  return match as HTMLElement
}

function messageFrames(): Array<Record<string, unknown>> {
  return wire.sent.filter((frame) => frame.type === 'message')
}

function composerFocused(): boolean {
  const active = document.activeElement
  if (!active) return false
  return active.getAttribute('data-testid') === 'chat-input' ||
    active.closest('[data-testid="chat-input"]') !== null ||
    active.closest('[data-testid="composer-form"], form')?.contains(document.querySelector('[data-testid="chat-input"]')) === true
}

beforeEach(() => {
  navigateMock.mockReset()
  wire.sent.length = 0
  clearLibraryAttachments()
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setDetailLevel('normal')
  useUiStore.setState({ mediaLightbox: null })
  act(() => { useChatStore.getState().resetSession() })
})

afterEach(() => {
  clearLibraryAttachments()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

describe('#2310 T-43 — "Change this picture"', () => {
  it('T-43 S-08: one click stages the picture once, keeps the draft text and moves the focus to the message box', async () => {
    seedSession(singlePictureTurn())
    setDraftText(SID, 'for my card')
    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(document.querySelector('[data-testid="create-image-change"]'), 'inline Change link is drawn').not.toBeNull())
      const button = changeButton('call-change-red')
      await act(async () => { fireEvent.click(button) })
      await waitFor(() => {
        const picks = getLibraryAttachments()
        expect(picks, 'one picture is attached').toHaveLength(1)
        expect(picks[0].ref, 'the ref comes from this picture\'s MediaFrame URL').toBe(REF_RED)
        expect(picks[0].filename, 'the attached file keeps its name').toBe('red-boat.png')
      })
      expect(getDraft(SID).text, 'the draft text stays').toBe('for my card')
      await waitFor(() => {
        expect(composerFocused(), 'the message box has the focus after the click').toBe(true)
      })

      // A second click on the same picture does not duplicate the attachment.
      await act(async () => { fireEvent.click(changeButton('call-change-red')) })
      await waitFor(() => expect(getLibraryAttachments(), 'selecting it twice attaches once').toHaveLength(1))
      expect(getLibraryAttachments()[0].ref).toBe(REF_RED)
      expect(getDraft(SID).text).toBe('for my card')

      // The sent message carries exactly that one reference.
      await act(async () => { submitDraft('Composer Send') })
      await waitFor(() => expect(messageFrames().length, 'the message leaves').toBe(1))
      expect(messageFrames()[0].media, 'message holds exactly the clicked picture ref').toEqual([REF_RED])
      expect(messageFrames()[0].content, 'text kept on the sent message').toContain('for my card')
      view.unmount()
    })
  })

  it('T-43 S-08 with a row: open the second picture, select "Change this picture" in the real viewer, focus returns to the message box and the message holds only its reference', async () => {
    seedSession(twoPictureTurn())
    setDraftText(SID, 'for my card')
    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(document.querySelectorAll('[data-testid="create-image-thumbnail"]').length, 'two-picture row is drawn').toBe(2))
      const blueThumb = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-thumbnail"]'))
        .find((t) => t.getAttribute('data-image-call-id') === 'call-change-blue' || t.closest('[data-image-call-id="call-change-blue"]'))
      expect(blueThumb, 'blue thumbnail is present').toBeDefined()
      const openButton = screen.getByRole('button', { name: 'blue-boat.png', exact: true })
      expect(openButton).toBe(blueThumb)
      await act(async () => { fireEvent.click(openButton) })
      await waitFor(() => expect(document.querySelector('[data-testid="create-image-viewer-change"]'), 'viewer shows Change this picture for the opened picture').not.toBeNull())
      await act(async () => {
        fireEvent.click(document.querySelector('[data-testid="create-image-viewer-change"]') as HTMLElement)
      })
      await waitFor(() => {
        expect(useUiStore.getState().mediaLightbox, 'the viewer closes').toBeNull()
        const picks = getLibraryAttachments()
        expect(picks, 'the clicked picture is attached once').toHaveLength(1)
        expect(picks[0].ref, 'only the blue picture\'s MediaFrame reference, not red').toBe(REF_BLUE)
      })
      expect(getDraft(SID).text, 'draft text stays after the viewer closes').toBe('for my card')
      await waitFor(() => expect(composerFocused(), 'the message box has the focus at the end').toBe(true))
      await act(async () => { submitDraft('Composer Send') })
      await waitFor(() => expect(messageFrames().length).toBe(1))
      expect(messageFrames()[0].media, 'message holds exactly the blue ref').toEqual([REF_BLUE])
      expect(messageFrames()[0].content).toContain('for my card')
      view.unmount()
    })
  })

  it('T-43: a media viewer opened without a created-picture caller has neither of the two actions', async () => {
    seedSession(singlePictureTurn())
    await act(async () => {
      render(
        <Providers>
          <div />
        </Providers>,
      )
    })
    act(() => {
      useUiStore.getState().openMediaLightbox({ kind: 'image', src: URL_BLUE, alt: 'library-photo.png' })
    })
    await waitFor(() => expect(document.body.textContent ?? '', 'the ordinary viewer is open').toContain('library-photo.png'))
    expect(document.querySelector('[data-testid="create-image-viewer-change"]'), 'no Change action on an ordinary image viewer').toBeNull()
    expect(document.querySelector('[data-testid="create-image-viewer-open-library"]'), 'no created-picture library action on an ordinary image viewer').toBeNull()
  })
})
