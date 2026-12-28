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
import { act, render, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import * as React from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useMessagePartText } from '@assistant-ui/react'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import type { Message as WireMessage } from '@/lib/api/generated/openapi-types'
import type { CatchUpCompleteFrame, DoneFrame, MediaFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import {
  STAMP, entry, expectValidPage, page, pos, replay, snapshot,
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
