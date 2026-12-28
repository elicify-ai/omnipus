// Browser fixture for the create-image chat rows T-40 and T-42: the REAL
// ChatScreen, message list, composer, MediaLightbox, router and stores from
// this checkout's src/. Only the process edges are synthetic: REST GET answers
// are static, the WebSocket is a quiet stub, and the spec seeds the store and
// drives server frames through the store's own handleFrame.
import { createRoot } from 'react-dom/client'
import { Component, type ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { makeBucketMessages, useChatStore } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import { addLibraryAttachment, clearLibraryAttachments } from '@/lib/library-attachment'
import { setDraftText } from '@/store/chat/drafts'
import { OmnipusRuntimeProvider } from '@/components/chat/OmnipusRuntimeProvider'
import { ChatScreen } from '@/components/chat/ChatScreen'
import { MediaLightbox } from '@/components/chat/MediaLightbox'
import '@/styles/globals.css'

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
const FIXTURE_PROVIDERS = [{
  id: 'openrouter', name: 'openrouter', display_name: 'OpenRouter', status: 'connected',
  auth_method: 'api_key', dependents: [], backs_default: false, models: ['openai/gpt-4o'],
  has_models_endpoint: true, has_api_key: true,
}]
const WITH_PROVIDERS = new URLSearchParams(location.search).get('providers') === '1'
window.fetch = async (input, init) => {
  const url = new URL(String(input instanceof Request ? input.url : input), location.origin)
  const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  if (url.pathname === `/api/v1/sessions/${SID}/messages`) return json(EMPTY_HISTORY)
  if (url.pathname === '/api/v1/providers') return json(WITH_PROVIDERS ? FIXTURE_PROVIDERS : [])
  if (url.pathname.startsWith('/api/v1/media/')) {
    // A 1536 × 1024 picture: the T-40 square-frame case serves a wide picture
    // into a square frame so the layout check has a real image with larger
    // intrinsic dimensions than its frame.
    return new Response(
      '<svg xmlns="http://www.w3.org/2000/svg" width="1536" height="1024" viewBox="0 0 1536 1024"><rect width="1536" height="1024" fill="#b33"/></svg>',
      { status: 200, headers: { 'Content-Type': 'image/svg+xml' } },
    )
  }
  if (url.pathname === '/api/v1/agents') {
    return json([{ id: 'agent-1', name: 'Mia', color: '#6E8BA8', icon: 'lightbulb', figure: 'Omnipus', role: 'general' }])
  }
  if (EMPTY_LISTS.has(url.pathname)) return json([])
  console.error(`FIXTURE unexpected request: ${url.pathname}${url.search}`)
  return json({})
}

function seed(messages: ChatMessage[], streaming: boolean, draft = ''): void {
  const bucket = makeBucketMessages(messages)
  clearLibraryAttachments()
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
    connection: null, isConnected: true, liteMode: false, connectionError: null,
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
  }
}
window.__seed = seed
window.__frame = (frame) => { useChatStore.getState().handleFrame(frame as never) }
window.__setDraft = (text) => { setDraftText(SID, text) }
window.__addPick = (pick) => { addLibraryAttachment(pick) }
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
      <ChatScreen />
      <MediaLightbox />
    </>
  )
}

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
const rootRoute = createRootRoute({ component: App })
const router = createRouter({ routeTree: rootRoute, history: createMemoryHistory({ initialEntries: ['/'] }) })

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
