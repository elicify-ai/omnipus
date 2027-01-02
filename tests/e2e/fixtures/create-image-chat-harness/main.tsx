// Browser fixture for the create-image chat rows T-40 and T-42: the REAL
// ChatScreen, message list, composer, MediaLightbox, router and stores from
// this checkout's src/. Only the process edges are synthetic: REST GET answers
// are static, the WebSocket is a quiet stub, and the spec seeds the store and
// drives server frames through the store's own handleFrame.
import { createRoot } from 'react-dom/client'
import { Component, type ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider, useLocation } from '@tanstack/react-router'
import { makeBucketMessages, useChatStore } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import { useUiStore } from '@/store/ui'
import { addLibraryAttachment, clearLibraryAttachments, getLibraryAttachments } from '@/lib/library-attachment'
import { WsConnection } from '@/lib/ws'
import { setDraftText } from '@/store/chat/drafts'
import { OmnipusRuntimeProvider } from '@/components/chat/OmnipusRuntimeProvider'
import { ChatScreen } from '@/components/chat/ChatScreen'
import { MediaLightbox } from '@/components/chat/MediaLightbox'
import '@/styles/globals.css'
import { FIXTURE_MODEL_ID } from './fixture-model'

declare const __HARNESS_BUILD_ID__: string
const SID = 'sess_create_image_browser'
document.title = 'create-image chat fixture'

// A quiet WebSocket stub: WsLifecycle constructs the real WsConnection, which
// calls connect(); nothing opens and no frames arrive on their own — the spec
// calls window.__frame for every server frame it wants.
class QuietWebSocket {
  static CONNECTING = 0; static OPEN = 1; static CLOSING = 2; static CLOSED = 3
  static instances: QuietWebSocket[] = []
  readyState = 0
  binaryType = 'blob'
  url: string
  onopen: ((e: unknown) => void) | null = null
  onmessage: ((e: unknown) => void) | null = null
  onclose: ((e: unknown) => void) | null = null
  onerror: ((e: unknown) => void) | null = null
  sent: string[] = []
  constructor(url: string) { this.url = url; QuietWebSocket.instances.push(this) }
  send(data: string) { this.sent.push(String(data)) }
  close() { this.readyState = 3 }
  addEventListener() {}
  removeEventListener() {}
}
;(window as unknown as { WebSocket: unknown }).WebSocket = QuietWebSocket

const EMPTY_HISTORY = {
  session_id: SID,
  entries: [],
  has_earlier: false,
  has_later: false,
  page_info: {
    mode: 'latest', limit: 40, min_rows: 20, row_count: 0, source_group_count: 0,
    soft_byte_budget: 4194304, byte_ceiling: 8388608, projected_bytes: 100,
    byte_budget_exceeded: false, stop_reason: 'end', retention_generation: 'fixture-1',
    context: { spans: [], duplicate_ids: [] },
  },
}
const EMPTY_LISTS = new Set(['/api/v1/skills', '/api/v1/commands', '/api/v1/workspaces'])
let currentHistory: unknown = EMPTY_HISTORY
let historyRequests = 0
let sentFrames: unknown[] = []

interface LiveRegionObservation {
  kind: string
  text: string
}
const liveObservations: LiveRegionObservation[] = []
let liveObservationCount = 0
const LIVE_REGION_SELECTOR = '[role="status"], [role="alert"], [aria-live]:not([aria-live="off"])'

function liveRootsFor(node: Node): HTMLElement[] {
  const roots = new Set<HTMLElement>()
  const consider = (el: Element) => {
    if (el.matches(LIVE_REGION_SELECTOR)) roots.add(el as HTMLElement)
    el.querySelectorAll?.(LIVE_REGION_SELECTOR).forEach(item => roots.add(item as HTMLElement))
  }
  if (node.nodeType === Node.ELEMENT_NODE) consider(node as Element)
  const parent = node.parentElement
  if (parent) {
    const closest = parent.closest(LIVE_REGION_SELECTOR)
    if (closest) roots.add(closest as HTMLElement)
  }
  return [...roots]
}

function noteLiveRegion(kind: string, node: Node): void {
  const roots = liveRootsFor(node)
  if (!roots.length) return
  liveObservationCount += 1
  for (const root of roots) {
    // An inserted ancestor can contain a live region alongside ordinary chat text.
    liveObservations.push({ kind, text: root.textContent ?? '' })
  }
}

function observeLiveRegions(): void {
  const observer = new MutationObserver((mutations) => {
    for (const mutation of mutations) {
      if (mutation.type === 'characterData' || mutation.type === 'attributes') {
        noteLiveRegion(mutation.type, mutation.target)
        continue
      }
      if (mutation.type !== 'childList') continue
      for (const node of Array.from(mutation.addedNodes)) noteLiveRegion('added', node)
      for (const node of Array.from(mutation.removedNodes)) noteLiveRegion('removed', node)
      noteLiveRegion('target', mutation.target)
    }
  })
  observer.observe(document.documentElement, {
    subtree: true, childList: true, characterData: true, attributeFilter: ['role', 'aria-live'],
  })
}
const FIXTURE_PROVIDERS = [{
  id: 'openrouter', name: 'openrouter', display_name: 'OpenRouter', status: 'connected',
  auth_method: 'api_key', dependents: [], backs_default: false, models: [FIXTURE_MODEL_ID],
  has_models_endpoint: true, has_api_key: true,
}]
const WITH_PROVIDERS = new URLSearchParams(location.search).get('providers') === '1'
const nativeFetch = window.fetch.bind(window)
window.fetch = async (input, init) => {
  const url = new URL(String(input instanceof Request ? input.url : input), location.origin)
  const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  if (url.pathname === `/api/v1/sessions/${SID}/messages`) {
    historyRequests += 1
    return json(currentHistory)
  }
  if (url.pathname === '/api/v1/providers') return json(WITH_PROVIDERS ? FIXTURE_PROVIDERS : [])
  if (url.pathname.startsWith('/api/v1/media/')) {
    // The fixture HTTP server serves a real 1536 × 1024 PNG at this address;
    // let the browser fetch it as it would in the product (also for Copy).
    return nativeFetch(input, init)
  }
  if (url.pathname === '/api/v1/agents') {
    return json([{ id: 'agent-1', name: 'Mia', color: '#6E8BA8', icon: 'lightbulb', figure: 'Omnipus', role: 'general' }])
  }
  if (EMPTY_LISTS.has(url.pathname)) return json([])
  console.error(`FIXTURE unexpected request: ${url.pathname}${url.search}`)
  return json({})
}

function seed(messages: ChatMessage[], streaming: boolean, draft = '', opening: 'attached' | 'cold' = 'attached'): void {
  const bucket = makeBucketMessages(messages)
  const empty = emptySessionState()
  // Direct seeding represents an attached chat whose latest history is already in memory.
  // A cold reopen must still load history through the screen's REST fallback.
  const history = opening === 'attached' ? { ...empty.history, historyLoaded: true } : empty.history
  clearLibraryAttachments()
  sentFrames = []
  historyRequests = 0
  useUiStore.setState({ activePanel: null, mediaLightbox: null, guardPending: false, historyPushed: false })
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
    connection: null, isConnected: opening === 'attached', liteMode: false, connectionError: null,
    reconnectPhase: null, reconnectAttempt: 0,
  })
  useChatPreferencesStore.getState().setDetailLevel('verbose')
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  setDraftText(SID, draft)
  document.documentElement.dataset.seeded = 'yes'
}

declare global {
  interface Window {
    __seed: typeof seed
    __frame: (frame: unknown) => void
    __setDraft: (text: string) => void
    __addPick: (pick: { mediaId: string; ref: string; filename: string; contentType: string }) => void
    __ready: boolean
    __fatal: string | null
    __buildId: string
    __supportConnection: () => void
    __sentFrames: () => unknown[]
    __uiState: () => { activePanel: unknown; mediaLightbox: unknown }
    __historyRequests: () => number
    __setHistoryPage: (page: unknown) => void
    __stagedPictures: () => Array<{ filename: string; ref: string }>
    __liveAnnouncementLog: () => LiveRegionObservation[]
    __liveAnnouncementMutations: () => number
  }
}
window.__seed = seed
window.__frame = (frame) => { useChatStore.getState().handleFrame(frame as never) }
window.__setDraft = (text) => { setDraftText(SID, text) }
window.__addPick = (pick) => { addLibraryAttachment(pick) }

class HarnessConnection extends WsConnection {
  override get sendCapability(): 'supported' { return 'supported' }
}

window.__supportConnection = () => {
  sentFrames = []
  const connection = new HarnessConnection({ onConnected() {}, onDisconnected() {}, onError() {} })
  connection.send = (frame) => {
    const serialized: unknown = JSON.parse(JSON.stringify(frame))
    sentFrames.push(serialized)
    return true
  }
  useConnectionStore.setState({ connection, isConnected: true, connectionError: null })
}
window.__sentFrames = () => sentFrames.slice()
window.__uiState = () => {
  const state = useUiStore.getState()
  const lightbox = state.mediaLightbox
  return {
    activePanel: state.activePanel ? { id: state.activePanel.id, context: state.activePanel.context ?? null } : null,
    mediaLightbox: lightbox === null ? null
      : lightbox.kind === 'image' ? { kind: 'image', src: lightbox.src, filename: lightbox.filename ?? '', alt: lightbox.alt ?? '', createdPicture: !!lightbox.createdPicture }
        : { kind: lightbox.kind },
  }
}
window.__historyRequests = () => historyRequests
window.__setHistoryPage = page => { currentHistory = page }
window.__stagedPictures = () => getLibraryAttachments().map(({ filename, ref }) => ({ filename, ref }))
window.__liveAnnouncementLog = () => liveObservations.slice()
window.__liveAnnouncementMutations = () => liveObservationCount
window.__fatal = null
window.__buildId = __HARNESS_BUILD_ID__

class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() { return { failed: true } }
  componentDidCatch(error: Error) {
    window.__fatal = error.stack || String(error)
    console.error(error)
  }
  render() { return this.state.failed ? <p data-harness-fatal role="alert">Something went wrong</p> : this.props.children }
}

function App() {
  return (
    <>
      <Outlet />
      <MediaLightbox />
    </>
  )
}

function ChatRoute() {
  return <ChatScreen />
}

function SettingsRoute() {
  const location = useLocation()
  const search = location.search as { tab?: unknown; row?: unknown }
  const tab = typeof search.tab === 'string' ? search.tab : ''
  const row = typeof search.row === 'string' ? search.row : ''
  return (
    <main
      data-testid="fixture-settings-route"
      data-pathname={location.pathname}
      data-href={location.href}
      data-search={JSON.stringify(search)}
      data-tab={tab}
      data-row={row}
    >
      <h1>Settings</h1>
      <p data-testid="fixture-settings-tab">{tab}</p>
      <p data-testid="fixture-settings-row">{row}</p>
    </main>
  )
}

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
const rootRoute = createRootRoute({ component: App })
const indexRoute = createRoute({ getParentRoute: () => rootRoute, path: '/', component: ChatRoute })
const settingsRoute = createRoute({ getParentRoute: () => rootRoute, path: '/settings', component: SettingsRoute })
const routeTree = rootRoute.addChildren([indexRoute, settingsRoute])
const router = createRouter({ routeTree, history: createMemoryHistory({ initialEntries: [location.pathname + location.search || '/'] }) })

const initialHistoryPage = (window as unknown as { __INITIAL_HISTORY_PAGE?: unknown }).__INITIAL_HISTORY_PAGE
if (initialHistoryPage && typeof initialHistoryPage === 'object') {
  currentHistory = initialHistoryPage
  seed([], false, '', 'cold')
}
observeLiveRegions()

try {
  createRoot(document.getElementById('root')!).render(
    <QueryClientProvider client={queryClient}>
      <Boundary>
        <OmnipusRuntimeProvider>
          <RouterProvider router={router} />
        </OmnipusRuntimeProvider>
      </Boundary>
    </QueryClientProvider>,
  )
  window.__ready = true
} catch (error) {
  window.__fatal = String(error)
  document.getElementById('root')!.textContent = `FIXTURE FATAL: ${String(error)}`
  console.error(error)
}
