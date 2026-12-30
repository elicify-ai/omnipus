/**
 * #2310 T-41 — the rendered created-picture row after a real history merge.
 *
 * Oracles (never the implementation):
 *  - docs/internal/specs/create-and-change-images-spec.md T-41 (turns across
 *    a page border; same live, after catch-up and reopening; load older pages
 *    and merge with live and replay; each file and link stay once).
 *  - S-14: two pictures of one turn are one row with "2 pictures" and the
 *    folder "Open in Library"; a thumbnail's accessible name is its file name;
 *    a picture of the next turn is not in the row.
 *
 * Harness: real ChatScreen inside the real OmnipusRuntimeProvider and real
 * store. The latest page arrives as a catch-up snapshot with replay frames;
 * the older page is a real REST read merged into the bucket by the store's
 * own page merge and turn fold. No store row is hand-seeded.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import * as React from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useMessagePartText } from '@assistant-ui/react'
import { WsConnection } from '@/lib/ws'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import type { Attachment, Message as WireMessage, SessionHistoryResponse } from '@/lib/api/generated/openapi-types'
import type { CatchUpCompleteFrame, DoneFrame, MediaFrame, ReplayMessageFrame, ServerFrame, UserMessageFrame, WsFrame } from '@/lib/api/generated/asyncapi-types'
import { ReplayMessageFrame as ReplayMessageSchema } from '@/lib/api/generated/ws-schemas'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import {
  STAMP, availableDetail, entry, expectValidPage, page, pos, replay, session, snapshot,
} from '../../../tests/chat-history-paging/fixtures'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'
import { ChatScreen } from './ChatScreen'

const SID = 'sess_create_image_merge_row'
const WS = 'ws-1'
const BOOT = 'ci-merge-row-boot'
const PAGE_LIMIT = 20 // SessionHistoryPageInfo: minimum effective page limit.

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

function lib(path: string): { workspace_id: string; path: string } {
  return { workspace_id: WS, path }
}

function mediaUrl(callId: string): string {
  return `/api/v1/media/workspace/${WS}/${callId}`
}

function successText(path: string): string {
  return `${JSON.stringify({ path, shown: true, library_ref: lib(path) })}\nSaved as ${path}.`
}

type PictureSource = {
  source: WireMessage
  callId: string
  path: string
  filename: string
}

function pictureSource(
  rank: number,
  id: string,
  callId: string,
  filename: string,
  turnId: string,
): PictureSource {
  const path = `images/${filename}`
  const source = entry(rank, {
    id,
    role: 'assistant',
    agent_id: 'mia',
    content: '',
    type: 'tool_call',
    turn_id: turnId,
    tool_calls: [{
      id: callId,
      tool: 'create_image',
      status: 'success',
      content_state: 'full',
      parameters: { prompt: `prompt for ${callId}` },
      result: { text: successText(path) },
      media: [{
        type: 'image', url: mediaUrl(callId), filename,
        content_type: 'image/png', library_ref: lib(path),
      }],
    }],
  })
  return { source, callId, path, filename }
}

function rowsOf(sources: WireMessage[]): number {
  return sources.reduce((sum, source) => {
    const tools = new Set((source.tool_calls ?? []).map(call => call.id)).size
    const narration = !!(source.content || source.summary) || tools === 0
    return sum + Number(narration) + tools
  }, 0)
}

function originOf(source: WireMessage) {
  if (!source.history_position) throw new Error('Fixture source needs a history position.')
  return {
    position: source.history_position,
    entry_id: source.id,
    ...(source.turn_id ? { turn_id: source.turn_id } : {}),
  }
}

function framesForSource(source: WireMessage): ServerFrame[] {
  if (source.type !== 'tool_call') return [replay(source, SID)]
  const origin = originOf(source)
  return (source.tool_calls ?? []).flatMap(call => {
    const media: MediaFrame[] = (call.media ?? []).map(part => ({
      type: 'media', session_id: SID, parts: [part], tool_call_id: call.id,
      history_origin: origin,
    }))
    return [
      {
        type: 'tool_call_start', session_id: SID, call_id: call.id, tool: call.tool,
        params: call.parameters ?? {}, agent_id: source.agent_id, history_origin: origin,
      },
      {
        type: 'tool_call_result', session_id: SID, call_id: call.id, tool: call.tool,
        status: 'success', result: call.result ?? null, agent_id: source.agent_id, history_origin: origin,
      },
      ...media,
    ] as ServerFrame[]
  })
}

function response(value: unknown): Response {
  return new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

function installFetch(options: { latest: unknown; older?: unknown }) {
  const requests: string[] = []
  const mock = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    requests.push(`${url.pathname}${url.search}`)
    const base = `/api/v1/sessions/${SID}/messages`
    if (url.pathname === base) {
      if (url.searchParams.get('before')) {
        return options.older ? response(options.older) : new Response('{}', { status: 404 })
      }
      return response(options.latest)
    }
    return new Response('{}', { status: 404 })
  })
  vi.stubGlobal('fetch', mock)
  return { mock, requests }
}

async function withVirtualizerMetrics(fn: () => Promise<void>): Promise<void> {
  const viewport = '[aria-label="Conversation history"]'
  // Fit the fixture pages in the viewport without measuring each row as a viewport.
  const height = vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
    if (this.matches(viewport)) return 24_000
    return this.matches('[data-index]') && this.closest(viewport) ? 96 : 0
  })
  const width = vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (this: HTMLElement) {
    return this.matches(viewport) ? 1_200 : 0
  })
  try {
    await fn()
  } finally {
    height.mockRestore()
    width.mockRestore()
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

function callIdOf(el: Element): string | null {
  return el.getAttribute('data-image-call-id') ?? el.closest('[data-image-call-id]')?.getAttribute('data-image-call-id') ?? null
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

beforeEach(() => {
  navigateMock.mockReset()
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setDetailLevel('verbose')
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useUiStore.getState().closePanel()
  useWorkspacesStore.getState().setActiveWorkspaceId(WS)
})

afterEach(() => {
  queryClient.removeQueries({ queryKey: ['session-detail', SID], exact: true })
  useUiStore.getState().closePanel()
  useWorkspacesStore.getState().setActiveWorkspaceId(useWorkspacesStore.getInitialState().activeWorkspaceId)
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

describe('#2310 T-41 — rendered created-picture row after a real page merge', () => {
  it('a turn split across the older-page border renders one row with both pictures and links once, next turn separate', async () => {
    const older = pictureSource(21, 'entry-merge-a', 'call-merge-a', 'merge-a.png', 'turn-merge')
    const newer = pictureSource(22, 'entry-merge-b', 'call-merge-b', 'merge-b.png', 'turn-merge')
    const next = pictureSource(24, 'entry-merge-next', 'call-merge-next', 'next.png', 'turn-next')

    // A row_target page needs 20 actual rows before it can advertise earlier history.
    const padding = Array.from({ length: PAGE_LIMIT - 2 }, (_, index) => entry(25 + index))
    const latestSources = [newer.source, next.source, ...padding]
    const latestRows = rowsOf(latestSources)
    const latest = page(latestSources, {
      sessionId: SID, earlier: true, rows: latestRows,
      info: { limit: PAGE_LIMIT, min_rows: 1 },
    })
    expectValidPage(latest, [pos(22), pos(24), ...padding.map(source => originOf(source).position)], latestRows)
    const olderRows = rowsOf([older.source])
    const olderPage = page([older.source], {
      sessionId: SID, later: true, rows: olderRows,
      info: { mode: 'older', limit: PAGE_LIMIT, min_rows: 1 },
    })
    expectValidPage(olderPage, [pos(21)], olderRows)

    const { requests } = installFetch({ latest, older: olderPage })
    useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
    useConnectionStore.setState({
      connection: null,
      isConnected: true,
      liteMode: false,
      connectionError: null,
      reconnectPhase: null,
      reconnectAttempt: 0,
    })

    // Latest page and replay frames arrive through the real frame reducers.
    const snapshotFrame = snapshot(latest, 'unknown_position')
    const done: DoneFrame = { type: 'done', session_id: SID, stats: { frames_emitted: 0 } }
    const complete: CatchUpCompleteFrame = {
      type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: BOOT, mode: 'snapshot',
    }
    act(() => {
      useChatStore.getState().handleFrame({ ...snapshotFrame, seq: 100, boot_id: BOOT })
      useChatStore.getState().handleFrame({
        type: 'session_state', session_id: SID, user_id: 'history-reader',
        pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' },
      })
      for (const source of latestSources) {
        for (const frame of framesForSource(source)) useChatStore.getState().handleFrame(frame)
      }
      useChatStore.getState().handleFrame(done)
      useChatStore.getState().handleFrame(complete)
    })
    expect(useChatStore.getState().sessionsById[SID]?.history.historyLoaded, 'instrument: latest snapshot committed').toBe(true)
    expect(useChatStore.getState().sessionsById[SID]?.history.hasEarlier, 'instrument: latest page has an earlier page').toBe(true)

    // The older page arrives as a real REST read and merges into the same turn.
    await act(async () => {
      await useChatStore.getState().loadOlderHistory(SID, { limit: PAGE_LIMIT, min_rows: 1 })
    })
    expect(requests.filter(item => item.includes('before=')), 'instrument: one older page read').toHaveLength(1)
    const mergedRows = useChatStore.getState().messages.filter(row => row.turnId === 'turn-merge')
    expect(mergedRows, 'instrument: the crossing turn merged into one store row').toHaveLength(1)
    expect(mergedRows[0].tool_calls?.map(call => call.id), 'instrument: the merged row has both calls in order').toEqual([
      older.callId, newer.callId,
    ])

    await withVirtualizerMetrics(async () => {
      const view = await mountScreen()
      await waitFor(() => expect(rows().length, 'one rendered row for the crossing turn').toBe(1))
      const row = rows()[0]
      expect(row.getAttribute('data-image-turn-id'), 'the rendered row belongs to the crossing turn').toBe('turn-merge')
      expect((row.textContent ?? '').replace(/\s+/g, ' '), 'row shows "2 pictures"').toContain('2 pictures')
      expect(row.textContent ?? '', 'row does not count the next turn picture').not.toContain('3 pictures')
      const rowThumbs = within(row).getAllByTestId('create-image-thumbnail')
      expect(rowThumbs.map(callIdOf), 'each crossing picture has one thumbnail in chat order').toEqual([
        older.callId, newer.callId,
      ])
      expect(within(row).getByRole('button', { name: 'merge-a.png' }), 'first thumbnail is named by its file name').toBeTruthy()
      expect(within(row).getByRole('button', { name: 'merge-b.png' }), 'second thumbnail is named by its file name').toBeTruthy()
      const folder = within(row).getByRole('button', { name: 'Open in Library' })
      expect(folder, 'the merged row shows its folder control').toHaveAttribute('data-testid', 'create-image-row-open-library')
      expect(largePictures(), 'pictures inside the row are not also drawn large').toHaveLength(1)
      const nextPic = largePictures().find(pic => callIdOf(pic) === next.callId)
      expect(nextPic, 'the next turn keeps its own large picture').toBeDefined()
      expect(row.contains(nextPic!), 'the next turn picture is not in the crossing row').toBe(false)
      const mediaSources = Array.from(document.querySelectorAll<HTMLImageElement>('img'))
        .map(img => img.getAttribute('src') ?? '')
        .filter(src => src.startsWith(`/api/v1/media/workspace/${WS}/`))
      expect(mediaSources, 'each picture link appears once in the rendered chat').toEqual([
        mediaUrl(older.callId), mediaUrl(newer.callId), mediaUrl(next.callId),
      ])
      expect(thumbs().length, 'no duplicate thumbnail is rendered').toBe(2)

      expect(useUiStore.getState().activePanel, 'the Library is closed before the folder button is pressed').toBeNull()
      await userEvent.setup().click(folder)
      await waitFor(() => expect(useUiStore.getState().activePanel, 'the merged row opens the Library at the images folder').toEqual({
        id: 'library', context: { workspaceId: WS, path: 'images' },
      }))
      view.unmount()
    })
  })
})


// contracts/components/schemas/Message.yaml — attachments
// contracts/components/schemas/Attachment.yaml — type, path, size, mime_type
// contracts/components/schemas/UserMessageFrame.yaml — attachment echo and client_message_id
const OWN_PHOTO_NAME = 'harbor.png'
const OWN_PHOTO: Attachment = {
  type: 'image', path: `uploads/${OWN_PHOTO_NAME}`, size: 128, mime_type: 'image/png',
}
const OWN_PDF_NAME = 'harbor-notes.pdf'
const OWN_PDF: Attachment = {
  type: 'file', path: `uploads/${OWN_PDF_NAME}`, size: 256, mime_type: 'application/pdf',
}
// SessionHistoryPageInfo.yaml: the smallest allowed row limit is 20.
const OWN_PAGE_SIZE = { limit: 20, min_rows: 1 }

function attachmentPage(entries: WireMessage[], options: { earlier?: boolean; rows?: number } = {}) {
  return page(entries, { sessionId: SID, info: OWN_PAGE_SIZE, ...options })
}

function cacheSavedChatIdentity(): void {
  // Seed the workspace binding, not transcript rows: REST or replay supplies those.
  const empty = page([], { sessionId: SID })
  queryClient.setQueryData(['session-detail', SID], availableDetail(empty, { ...session(SID), workspace_id: WS }))
}

async function withAttachmentThread(
  latest: SessionHistoryResponse,
  observe: (requests: string[]) => Promise<void>,
  older?: SessionHistoryResponse,
): Promise<void> {
  cacheSavedChatIdentity()
  const { requests } = installFetch({ latest, older })
  await withVirtualizerMetrics(async () => {
    useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
    useConnectionStore.setState({ isConnected: true })
    await act(async () => {
      await useChatStore.getState().loadLatestHistory(SID, OWN_PAGE_SIZE)
    })
    expect(useChatStore.getState().sessionsById[SID]?.history.historyLoaded, 'the REST history page was accepted').toBe(true)
    const historyReads = requests.map(request => new URL(request, 'http://localhost'))
      .filter(url => url.pathname === `/api/v1/sessions/${SID}/messages`)
    expect(historyReads.map(url => url.searchParams.get('before')), 'one latest REST read without an earlier-page cursor').toEqual([null])
    const view = await mountScreen()
    try {
      await observe(requests)
    } finally {
      view.unmount()
    }
  })
}

async function ownBubble(text: string): Promise<HTMLElement> {
  return waitFor(() => {
    const matching = screen.getAllByTestId('user-message').filter(row => within(row).queryByText(text, { exact: true }))
    expect(matching, 'the person sees one bubble with the exact message text').toHaveLength(1)
    const [row] = matching
    if (!row) throw new Error('The message bubble is missing.')
    expect(within(row).getByText(text, { exact: true })).toBeVisible()
    return row
  })
}

async function expectOwnPicture(row: HTMLElement): Promise<HTMLElement> {
  return waitFor(() => {
    const image = within(row).getByAltText(OWN_PHOTO_NAME, { exact: true })
    expect(image, 'the attached picture is visible in the person’s bubble').toBeVisible()
    expect(image, 'the picture has a source').toHaveAttribute('src', expect.stringMatching(/\S/))
    expect(Array.from(row.querySelectorAll('img')), 'the picture is shown once in that bubble').toEqual([image])
    return image
  })
}

async function deliverUserEcho(content: string, clientMessageId: string): Promise<void> {
  const frame: UserMessageFrame = {
    type: 'user_message', session_id: SID, id: 'saved-own-message', client_message_id: clientMessageId,
    content, timestamp: STAMP, seq: 1, agent_id: 'agent-1', attachments: [OWN_PHOTO],
  }
  const { parseFrameSafe } = await vi.importActual<typeof import('@/lib/ws')>('@/lib/ws')
  const decoded = parseFrameSafe(JSON.stringify(frame))
  if (decoded?.type !== 'user_message') throw new Error('The user-message echo did not pass contract validation.')
  act(() => useChatStore.getState().handleFrame(decoded))
}

async function withConnectedReplayThread(observe: () => Promise<void>): Promise<void> {
  cacheSavedChatIdentity()
  const { requests } = installFetch({ latest: page([], { sessionId: SID }) })
  await withVirtualizerMetrics(async () => {
    useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
    useConnectionStore.setState({ isConnected: true })
    const view = await mountScreen()
    try {
      await observe()
      expect(requests.filter(request => request === `/api/v1/sessions/${SID}/messages` ||
        request.startsWith(`/api/v1/sessions/${SID}/messages?`)), 'the replay did not use REST history').toEqual([])
    } finally {
      view.unmount()
    }
  })
}

function expectParsedServerFrame(result: WsFrame, frame: ServerFrame): asserts result is ServerFrame {
  expect(result, `the parser preserves the ${frame.type} payload`).toEqual(frame)
}

// ReplayMessageFrame.yaml — persisted identity, client_message_id, history_origin.
// The optional replay attachments use UserMessageFrame.yaml — attachments.
async function deliverOwnReplay(saved: WireMessage, neighbors?: { before: WireMessage; after: WireMessage }): Promise<void> {
  const { parseFrameSafe } = await vi.importActual<typeof import('@/lib/ws')>('@/lib/ws')
  const origin = originOf(saved)
  const base: ReplayMessageFrame = {
    type: 'replay_message', session_id: SID, id: saved.id, role: 'user',
    content: saved.content ?? '', timestamp: saved.timestamp, history_origin: origin,
    ...(saved.client_message_id ? { client_message_id: saved.client_message_id } : {}),
  }
  const attachments: UserMessageFrame['attachments'] = saved.attachments
  const replay = attachments === undefined ? base : { ...base, attachments }
  const sources = neighbors ? [neighbors.before, saved, neighbors.after] : [saved]
  const start = { ...snapshot(page(sources, { sessionId: SID })), boot_id: BOOT }
  const historicalFrames = neighbors ? [
    ...framesForSource(neighbors.before), replay, ...framesForSource(neighbors.after),
  ] : [replay]
  const frames: ServerFrame[] = [
    start,
    { type: 'session_state', session_id: SID, user_id: 'history-reader',
      pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' } },
    ...historicalFrames,
    { type: 'done', session_id: SID, stats: { frames_emitted: historicalFrames.length } },
    { type: 'catch_up_complete', session_id: SID, seq: start.seq, boot_id: BOOT, mode: 'snapshot' },
  ]
  const decoded = frames.map(frame => {
    const result = parseFrameSafe(JSON.stringify(frame))
    if (frame.type === 'replay_message' && attachments !== undefined && !('attachments' in ReplayMessageSchema.shape)) {
      expect(parseFrameSafe(JSON.stringify(base)), 'the same replay fixture is valid without attachments').toEqual(base)
      throw new Error('BLOCKED: replay_message.attachments is missing from the generated schema — required by #2310 connected reload.')
    }
    if (!result) throw new Error(`The ${frame.type} fixture did not pass contract validation.`)
    expectParsedServerFrame(result, frame)
    return result
  })
  act(() => {
    for (const frame of decoded) useChatStore.getState().handleFrame(frame)
  })
  const history = useChatStore.getState().sessionsById[SID]?.history
  expect(history?.historyLoaded, 'the replay snapshot was committed').toBe(true)
  expect(history?.readerPositions, 'the reader presents the replayed saved occurrences').toEqual(sources.map(source => originOf(source).position))
}

async function expectMixedFileDownloads(
  files: ReturnType<typeof within>, { draftUrl, signedUrl, appendixUrl }: { draftUrl: string; signedUrl: string; appendixUrl: string },
): Promise<void> {
  const replies = new Map([
    [draftUrl, 'omitted draft bytes'], [signedUrl, 'signed bytes'], [appendixUrl, 'appendix bytes'],
  ])
  const requests: string[] = []
  const originalFetch = globalThis.fetch
  const fetchDownload = vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
    const url = String(input)
    const body = replies.get(url)
    if (body === undefined) return originalFetch(input, init)
    requests.push(url)
    return Promise.resolve(new Response(body, { headers: { 'Content-Type': 'application/pdf' } }))
  })
  const objectUrl = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:downloaded-test-file')
  const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  const names: string[] = []
  const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    names.push(this.download)
  })
  try {
    fireEvent.click(files.getByRole('button', { name: 'Download offer.pdf' }))
    await waitFor(() => expect(names).toEqual(['offer.pdf']))
    expect(requests, 'the saved signed path wins over the omitted draft with the same basename').toEqual([signedUrl])
    fireEvent.click(files.getByRole('button', { name: 'Download appendix.pdf' }))
    await waitFor(() => expect(names).toEqual(['offer.pdf', 'appendix.pdf']))
    expect(requests).toEqual([signedUrl, appendixUrl])
    const contents = objectUrl.mock.calls.map(([blob]) => {
      if (!('text' in blob)) throw new Error('The file download did not create a Blob.')
      return blob.text()
    })
    expect(await Promise.all(contents)).toEqual(['signed bytes', 'appendix bytes'])
  } finally {
    click.mockRestore()
    revoke.mockRestore()
    objectUrl.mockRestore()
    fetchDownload.mockRestore()
  }
}

describe('Own attachments in the chat transcript', () => {
  it('shows the picture and message text from the latest REST history page', async () => {
    const content = 'Use this harbor as a starting point.'
    const latest = attachmentPage([entry(10, { content, attachments: [OWN_PHOTO] })])
    await withAttachmentThread(latest, async () => {
      await expectOwnPicture(await ownBubble(content))
    })
  })

  it('shows the PDF filename as a file, not a picture, from REST history', async () => {
    const content = 'Read these harbor notes.'
    const latest = attachmentPage([entry(10, { content, attachments: [OWN_PDF] })])
    await withAttachmentThread(latest, async () => {
      const row = await ownBubble(content)
      expect(await within(row).findByText(OWN_PDF_NAME, { exact: true }), 'the file line names the attached PDF').toBeVisible()
      expect(row.querySelectorAll('img'), 'the PDF is not rendered as a picture').toHaveLength(0)
    })
  })

  it('shows the attached picture when the older REST page is read later', async () => {
    const earlierText = 'This was my earlier harbor picture.'
    const laterText = 'This newer message has no file.'
    // A row_target stop must fill the requested limit. Keep the same before cursor.
    const latest = attachmentPage([
      entry(12, { content: laterText }),
      ...Array.from({ length: OWN_PAGE_SIZE.limit - 1 }, (_, index) => entry(13 + index)),
    ], { earlier: true })
    const older = page([entry(11, { content: earlierText, attachments: [OWN_PHOTO] })], {
      sessionId: SID, later: true, info: { ...OWN_PAGE_SIZE, mode: 'older' },
    })
    // contracts/openapi.yaml — getSessionMessages before cursor
    await withAttachmentThread(latest, async (requests) => {
      await ownBubble(laterText)
      expect(screen.queryByText(earlierText, { exact: true })).not.toBeInTheDocument()
      expect(requests.filter(request => request.includes('before='))).toEqual([])
      await act(async () => {
        await useChatStore.getState().loadOlderHistory(SID, OWN_PAGE_SIZE)
      })
      const cursors = requests.map(request => new URL(request, 'http://localhost').searchParams.get('before'))
      expect(cursors.filter(cursor => cursor !== null), 'the earlier page is read from the latest page’s boundary').toEqual([pos(12)])
      await ownBubble(laterText)
      await expectOwnPicture(await ownBubble(earlierText))
    }, older)
  })

  it('shows the picture and text from a live user-message echo in another tab', async () => {
    const content = 'Here is my harbor picture from the other tab.'
    await withAttachmentThread(attachmentPage([]), async () => {
      expect(screen.queryAllByTestId('user-message'), 'this tab has no optimistic bubble').toHaveLength(0)
      await deliverUserEcho(content, 'client-message-from-other-tab')
      await expectOwnPicture(await ownBubble(content))
    })
  })

  it('keeps one bubble and one picture when the sender receives its own echo', async () => {
    const content = 'Keep this harbor picture with my message.'
    const clientMessageId = 'client-message-from-this-tab'
    const ref = 'media://harbor-upload'
    await withAttachmentThread(attachmentPage([]), async () => {
      const connection = new WsConnection({ onConnected() {}, onDisconnected() {}, onError() {} })
      const send = vi.spyOn(connection, 'send').mockReturnValue(true)
      act(() => {
        useConnectionStore.setState({ connection, isConnected: true })
        useChatStore.getState().sendMessage(content, {
          clientMessageId, mediaRefs: [ref], attachments: [{
            type: 'image', url: mediaUrl('harbor-upload'), filename: OWN_PHOTO_NAME, contentType: OWN_PHOTO.mime_type,
          }],
        })
      })
      expect(send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'message')).toEqual([
        expect.objectContaining({ type: 'message', session_id: SID, client_message_id: clientMessageId, content, media: [ref] }),
      ])
      const pending = await ownBubble(content)
      expect(pending, 'the pending bubble has the same client id the server will echo').toHaveAttribute('data-message-id', clientMessageId)
      await expectOwnPicture(pending)

      await deliverUserEcho(content, clientMessageId)
      await expectOwnPicture(await ownBubble(content))
      expect(screen.getAllByTestId('user-message'), 'the echo did not append a second person’s bubble').toHaveLength(1)
    })
  })

  it('shows the picture and PDF in one saved user message after connected reload', async () => {
    const content = 'Use my harbor picture and notes together.'
    const saved = entry(10, { content, attachments: [OWN_PHOTO, OWN_PDF] })
    await withConnectedReplayThread(async () => {
      expect(screen.queryAllByTestId('user-message'), 'the reloaded tab has no cached user bubble').toHaveLength(0)
      await deliverOwnReplay(saved)
      const row = await ownBubble(content)
      await expectOwnPicture(row)
      const file = within(row).getByTestId('chat-file-attachment')
      expect(within(file).getByText(OWN_PDF_NAME, { exact: true }), 'the file line names the replayed PDF').toBeVisible()
    })
  })

  it('keeps the sender’s visible picture once when replay omits attachments', async () => {
    const content = 'Keep the harbor picture I sent in this tab.'
    const clientMessageId = 'client-message-before-replay'
    const ref = 'media://harbor-upload'
    const url = mediaUrl('harbor-upload')
    const saved = entry(10, { id: 'saved-user-message-after-replay', content, client_message_id: clientMessageId })
    await withConnectedReplayThread(async () => {
      const connection = new WsConnection({ onConnected() {}, onDisconnected() {}, onError() {} })
      const send = vi.spyOn(connection, 'send').mockReturnValue(true)
      act(() => {
        useConnectionStore.setState({ connection, isConnected: true })
        useChatStore.getState().sendMessage(content, {
          clientMessageId, mediaRefs: [ref], attachments: [{
            type: 'image', url, filename: OWN_PHOTO_NAME, contentType: OWN_PHOTO.mime_type,
          }],
        })
      })
      expect(send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'message'), 'this tab sent the picture with the replay’s client id').toEqual([
        expect.objectContaining({ type: 'message', session_id: SID, client_message_id: clientMessageId, content, media: [ref] }),
      ])
      const pending = await ownBubble(content)
      expect(pending, 'the visible bubble is still the send-time copy').toHaveAttribute('data-message-id', clientMessageId)
      expect(await expectOwnPicture(pending)).toHaveAttribute('src', url)

      await deliverOwnReplay(saved)
      const reconciled = await ownBubble(content)
      const stored = useChatStore.getState().sessionsById[SID]?.messagesById[reconciled.getAttribute('data-message-id') ?? '']
      expect(stored?.historyPosition, 'the visible bubble represents the saved occurrence, not an untouched send').toBe(saved.history_position)
      expect(await expectOwnPicture(reconciled), 'replay kept the same picture source').toHaveAttribute('src', url)
      expect(screen.getAllByTestId('user-message'), 'replay did not append a second user bubble').toHaveLength(1)
    })
  })

  it.each([
    { name: 'keeps known filenames in saved order', secondRef: 'media://sent-offer', names: ['brief.pdf', 'offer.pdf'] },
    { name: 'uses the neutral label only for the unmatched saved reference', secondRef: 'media://unknown-upload', names: ['brief.pdf', 'Attachment'] },
  ])('new-id media replay $name', async ({ secondRef, names }) => {
    const content = 'Here are the two documents I sent.'
    const clientMessageId = 'client-document-pair'
    const sentRefs = ['media://sent-offer', 'media://sent-brief']
    const savedFiles: Attachment[] = ['media://sent-brief', secondRef].map(path => ({
      type: 'file', path, size: 128, mime_type: 'application/pdf',
    }))
    const saved = entry(10, { id: 'saved-document-pair', content, client_message_id: clientMessageId, attachments: savedFiles })
    await withConnectedReplayThread(async () => {
      const connection = new WsConnection({ onConnected() {}, onDisconnected() {}, onError() {} })
      const send = vi.spyOn(connection, 'send').mockReturnValue(true)
      act(() => {
        useConnectionStore.setState({ connection, isConnected: true })
        useChatStore.getState().sendMessage(content, {
          clientMessageId, mediaRefs: sentRefs, attachments: [
            { type: 'file', url: '/api/v1/media/sent-offer', filename: 'offer.pdf', contentType: 'application/pdf' },
            { type: 'file', url: '/api/v1/media/sent-brief', filename: 'brief.pdf', contentType: 'application/pdf' },
          ],
        })
      })
      expect(send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'message')).toEqual([
        expect.objectContaining({ type: 'message', session_id: SID, client_message_id: clientMessageId, content, media: sentRefs }),
      ])
      const pending = await ownBubble(content)
      expect(pending).toHaveAttribute('data-message-id', clientMessageId)
      expect(within(pending).getAllByTestId('chat-file-download').map(button => button.getAttribute('aria-label')))
        .toEqual(['Download offer.pdf', 'Download brief.pdf'])

      await deliverOwnReplay(saved)
      const row = await ownBubble(content)
      expect(row).toHaveAttribute('data-message-id', 'saved-document-pair')
      const stored = useChatStore.getState().sessionsById[SID]?.messagesById['saved-document-pair']
      expect(stored?.role === 'user' ? stored.attachments : undefined).toEqual(savedFiles)
      expect(within(row).getAllByTestId('chat-file-download').map(button => button.getAttribute('aria-label')))
        .toEqual(names.map(name => `Download ${name}`))
      expect(within(row).getAllByTestId('chat-file-attachment').map(card => card.querySelector('[title]')?.getAttribute('title')))
        .toEqual(names)
      expect(screen.getAllByTestId('user-message')).toHaveLength(1)
    })
  })

  it('downloads the retained folder file, not the omitted file of the same name, after mixed-list replay', async () => {
    const content = 'Keep the signed offer and the appendix.'
    const clientMessageId = 'client-mixed-file-list'
    const draftUrl = '/api/v1/media/workspace/ws-1/draft-offer'
    const signedUrl = '/api/v1/library/ws-1/download?path=signed%2Foffer.pdf'
    const appendixUrl = '/api/v1/media/appendix-upload'
    const saved = entry(10, {
      id: 'saved-mixed-file-list', content, client_message_id: clientMessageId,
      attachments: [
        { type: 'file', path: 'signed/offer.pdf', size: 12, mime_type: 'application/pdf' },
        { type: 'file', path: 'media://appendix-upload', size: 14, mime_type: 'application/pdf' },
      ],
    })
    await withConnectedReplayThread(async () => {
      const connection = new WsConnection({ onConnected() {}, onDisconnected() {}, onError() {} })
      const send = vi.spyOn(connection, 'send').mockReturnValue(true)
      const refs = ['media://workspace/ws-1/draft-offer', 'media://workspace/ws-1/signed-offer', 'media://appendix-upload']
      act(() => {
        useConnectionStore.setState({ connection, isConnected: true })
        useChatStore.getState().sendMessage(content, {
          clientMessageId, mediaRefs: refs, attachments: [
            { type: 'file', url: draftUrl, filename: 'offer.pdf', contentType: 'application/pdf' },
            { type: 'file', url: '/api/v1/media/workspace/ws-1/signed-offer', filename: 'offer.pdf', contentType: 'application/pdf' },
            { type: 'file', url: appendixUrl, filename: 'appendix.pdf', contentType: 'application/pdf' },
          ],
        })
      })
      expect(send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'message')).toEqual([
        expect.objectContaining({ type: 'message', session_id: SID, client_message_id: clientMessageId, content, media: refs }),
      ])
      const pending = within(await ownBubble(content))
      expect(pending.getAllByRole('button', { name: 'Download offer.pdf' })).toHaveLength(2)
      expect(pending.getAllByTestId('chat-file-attachment')).toHaveLength(3)

      await deliverOwnReplay(saved)
      const row = await ownBubble(content)
      expect(row).toHaveAttribute('data-message-id', 'saved-mixed-file-list')
      expect(screen.getAllByTestId('user-message')).toHaveLength(1)
      const files = within(row)
      expect(files.getAllByTestId('chat-file-attachment')).toHaveLength(2)
      await expectMixedFileDownloads(files, { draftUrl, signedUrl, appendixUrl })
    })
  })

  it.each([
    { scenario: 'keeps one complete saved file list across replay and REST', firstHasList: true },
    { scenario: 'keeps the ordered file names and bytes when the list arrives late', firstHasList: false },
  ])('$scenario', async ({ firstHasList }) => {
    const content = 'Here are both versions of my offer and the appendix.'
    const clientMessageId = 'client-three-files'
    const savedId = 'saved-three-files'
    const neighbors = {
      before: entry(9, { content: 'My preceding message has no file.' }),
      after: entry(11, { role: 'assistant', turn_id: 'documents-received', content: 'I received your documents.' }),
    }
    const refs = ['media://workspace/ws-1/draft-offer', 'media://workspace/ws-1/signed-offer', 'media://appendix-upload']
    const uploadUrls = [mediaUrl('draft-offer'), mediaUrl('signed-offer'), '/api/v1/media/appendix-upload']
    const savedUrls = [
      '/api/v1/library/ws-1/download?path=drafts%2Foffer.pdf',
      '/api/v1/library/ws-1/download?path=signed%2Foffer.pdf',
      '/api/v1/media/appendix-upload',
    ]
    const names = ['offer.pdf', 'offer.pdf', 'appendix.pdf']
    const bodies = ['draft bytes', 'signed bytes', 'appendix bytes']
    const withoutList = entry(10, { id: savedId, content, client_message_id: clientMessageId })
    const withList = { ...withoutList, attachments: ['drafts/offer.pdf', 'signed/offer.pdf', refs[2]].map((path, i): Attachment => ({
      type: 'file', path, size: bodies[i].length, mime_type: 'application/pdf',
    })) }
    // A later assistant message proves the history response was applied, not just fetched.
    const restOnlyText = 'I have now read the signed offer.'
    const restOnlyAnswer = entry(12, { role: 'assistant', turn_id: 'signed-offer-read', content: restOnlyText })
    const latest = attachmentPage([neighbors.before, withList, neighbors.after, restOnlyAnswer])
    expectValidPage(latest, [pos(9), pos(10), pos(11), pos(12)], 4)
    const historyFixture = { latest }
    const { requests } = installFetch(historyFixture)
    const downloads: string[] = []
    const filenames: string[] = []
    const network = globalThis.fetch
    const bytesByAddress = new Map([...uploadUrls, ...savedUrls].map((url, i) => [url, bodies[i % bodies.length]]))
    // Replace the fetch property, not the existing vi.fn that records history reads.
    vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
      const address = String(input)
      const bytes = bytesByAddress.get(address)
      if (bytes === undefined) return network(input, init)
      downloads.push(address)
      return Promise.resolve(new Response(bytes, { headers: { 'Content-Type': 'application/pdf' } }))
    })
    const blobs = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:late-list-file')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      filenames.push(this.download)
    })

    const checkFiles = async (stage: string) => {
      const target = await ownBubble(content)
      expect(target).toHaveAttribute('data-message-id', savedId)
      expect(screen.getAllByTestId('user-message').map(row => row.getAttribute('data-message-id')))
        .toEqual([neighbors.before.id, savedId])
      await ownBubble(neighbors.before.content ?? '')
      expect(screen.getByText(neighbors.after.content ?? '', { exact: true })).toBeVisible()
      const cards = within(target).getAllByTestId('chat-file-attachment')
      expect(screen.getAllByTestId('chat-file-attachment'), `${stage}: neither neighbor gets a card`).toEqual(cards)
      const controls = within(target).getAllByTestId('chat-file-download')
      expect(cards.map(card => card.querySelector('[title]')?.getAttribute('title')), `${stage}: names are per file`).toEqual(names)
      expect(controls.map(control => control.getAttribute('aria-label'))).toEqual(names.map(name => `Download ${name}`))
      const start = filenames.length
      for (const [index, control] of controls.entries()) {
        fireEvent.click(control)
        await waitFor(() => expect(filenames).toHaveLength(start + index + 1))
      }
      if (firstHasList) {
        expect.soft(downloads.slice(start), `${stage}: each file downloads from its saved address`).toEqual(savedUrls)
      }
      expect(filenames.slice(start)).toEqual(names)
      // Ordered Blob contents, not filenames, distinguish the two identically named PDFs.
      expect(await Promise.all(blobs.mock.calls.slice(start).map(([blob]) => {
        if (!('text' in blob)) throw new Error('A download did not create a Blob.')
        return blob.text()
      })), `${stage}: each saved filename downloads its own bytes`).toEqual(bodies)
    }

    cacheSavedChatIdentity()
    await withVirtualizerMetrics(async () => {
      useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
      useConnectionStore.setState({ isConnected: true })
      const view = await mountScreen()
      try {
        const connection = new WsConnection({ onConnected() {}, onDisconnected() {}, onError() {} })
        const send = vi.spyOn(connection, 'send').mockReturnValue(true)
        act(() => {
          useConnectionStore.setState({ connection, isConnected: true })
          useChatStore.getState().sendMessage(content, {
            clientMessageId, mediaRefs: refs, attachments: uploadUrls.map((url, i) => ({
              type: 'file', url, filename: names[i], contentType: 'application/pdf',
            })),
          })
        })
        expect(send.mock.calls.map(([frame]) => frame).filter(frame => frame.type === 'message')).toEqual([
          expect.objectContaining({ type: 'message', session_id: SID, client_message_id: clientMessageId, content, media: refs }),
        ])
        expect(await ownBubble(content)).toHaveAttribute('data-message-id', clientMessageId)
        // Only the client-compatibility case starts without attachments: persistUserMessage appends the message and list together.
        await deliverOwnReplay(firstHasList ? withList : withoutList, neighbors)
        await checkFiles('first saved message')
        await deliverOwnReplay(withList, neighbors)
        await checkFiles('same message replayed with the complete list')

        const historyReads = () => requests.map(request => new URL(request, 'http://localhost'))
          .filter(url => url.pathname === `/api/v1/sessions/${SID}/messages`)
        expect(historyReads(), 'only WebSocket replay has supplied the list so far').toEqual([])
        expect(screen.queryByText(restOnlyText, { exact: true })).not.toBeInTheDocument()
        await act(async () => { await useChatStore.getState().loadLatestHistory(SID, OWN_PAGE_SIZE) })
        expect(historyReads().map(url => Object.fromEntries(url.searchParams)), 'exactly one latest history request')
          .toEqual([{ limit: String(OWN_PAGE_SIZE.limit), min_rows: String(OWN_PAGE_SIZE.min_rows) }])
        expect(useChatStore.getState().sessionsById[SID]?.history.requests.latest.status).toBe('idle')
        await waitFor(() => expect(screen.getByText(restOnlyText, { exact: true }), 'the history answer reached the reader').toBeVisible())
        await checkFiles('same list delivered again via REST')

        if (!firstHasList) {
          const repeatedEntryAnswer = entry(13, { role: 'assistant', turn_id: 'documents-checked', content: 'I checked all three documents.' })
          const withRepeatedFile = { ...withList, attachments: [...withList.attachments, ...withList.attachments.slice(0, 1)] }
          historyFixture.latest = attachmentPage([neighbors.before, withRepeatedFile, neighbors.after, restOnlyAnswer, repeatedEntryAnswer])
          expectValidPage(historyFixture.latest, [pos(9), pos(10), pos(11), pos(12), pos(13)], 5)
          expect(screen.queryByText(repeatedEntryAnswer.content ?? '', { exact: true })).not.toBeInTheDocument()
          await act(async () => { await useChatStore.getState().loadLatestHistory(SID, OWN_PAGE_SIZE) })
          expect(historyReads(), 'the repeated entry was delivered by a second history read').toHaveLength(2)
          await waitFor(() => expect(screen.getByText(repeatedEntryAnswer.content ?? '', { exact: true }), 'the response with a repeated file reached the reader').toBeVisible())
          await checkFiles('list delivered with the first file repeated')
        }
      } finally {
        view.unmount()
      }
    })
  })

  it('keeps the filename and text but removes the broken picture after a failed load', async () => {
    const content = 'This harbor picture was deleted later.'
    const latest = attachmentPage([entry(10, { content, attachments: [OWN_PHOTO] })])
    await withAttachmentThread(latest, async () => {
      const row = await ownBubble(content)
      const image = await expectOwnPicture(row)
      fireEvent.error(image)
      const fallbackRow = await ownBubble(content)
      expect(await within(fallbackRow).findByText(OWN_PHOTO_NAME, { exact: true }), 'the fallback names the missing file').toBeVisible()
      expect(fallbackRow.querySelectorAll('img'), 'no broken picture element remains').toHaveLength(0)
    })
  })

  it('shows no attachment on a text-only message and preserves the agent’s picture once', async () => {
    const content = 'Draw a harbor from this text alone.'
    // docs/internal/specs/create-and-change-images-spec.md — S-07 and T-41
    const picture = pictureSource(11, 'entry-agent-harbor', 'call-agent-harbor', 'agent-harbor.png', 'turn-agent-harbor')
    const messages = [entry(10, { content }), picture.source]
    const latest = attachmentPage(messages, { rows: rowsOf(messages) })
    await withAttachmentThread(latest, async () => {
      const row = await ownBubble(content)
      expect(row.querySelectorAll('img'), 'no picture belongs to the text-only message').toHaveLength(0)
      expect(within(row).queryByTestId('chat-file-attachment'), 'no file line belongs to the text-only message').toBeNull()
      await waitFor(() => {
        const [agentPicture] = screen.getAllByTestId('create-image-picture')
        expect(screen.getAllByTestId('create-image-picture'), 'one created picture remains visible').toHaveLength(1)
        if (!agentPicture) throw new Error('The created picture is missing.')
        expect(agentPicture).toBeVisible()
        expect(callIdOf(agentPicture)).toBe(picture.callId)
        const sources = Array.from(document.querySelectorAll('img'), image => image.getAttribute('src'))
        expect(sources.filter(src => src === mediaUrl(picture.callId)), 'the agent’s picture is drawn exactly once').toEqual([mediaUrl(picture.callId)])
      })
    })
  })
})
