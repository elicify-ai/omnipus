// Test harness for the chat message-order spec (tests/e2e/chat-message-order.late-pages.spec.ts):
// the REAL list, viewport hook, virtualizer, store and renderer from this
// checkout's src/; only the rows are synthetic. Made-up content exclusively.
//
// The page fakes only window.fetch (the process edge — no gateway). The
// /messages fake serves legal 100-entry pages in every direction (latest,
// before, after, window refresh) from one 604-entry conversation, and can HOLD
// BACK any answer until the spec releases it: the fault under test is a page
// that arrives after the reader's edges have moved on.
//
// Rows are one-line messages pinned to 24 px so the 604-entry conversation is
// one compact scroll canvas (~14.5k px) and every row measures identically.
import { createRoot } from 'react-dom/client'
import { Component, type ReactNode } from 'react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { VirtualizedMessageList } from '@/components/chat/ChatMessageList'
import '@/styles/globals.css'

// The fixture's /messages payload, exactly what this file builds below. The
// store validates the real wire schema itself when it parses the response.
type FixtureEntry = { id: string; type: string; agent_id: string; timestamp: string; history_position: string; role: string; content: string } // not-wire-format
type FixturePage = {
  session_id: string
  entries: FixtureEntry[]
  has_earlier: boolean
  has_later: boolean
  next_before?: string | undefined
  next_after?: string | undefined
  page_info: {
    mode: string
    limit: number
    min_rows: number
    row_count: number
    source_group_count: number
    soft_byte_budget: number
    byte_ceiling: number
    projected_bytes: number
    byte_budget_exceeded: boolean
    stop_reason: string
    retention_generation: string
    context: { spans: unknown[]; duplicate_ids: unknown[] }
    first_position?: string
    last_position?: string
  }
} // not-wire-format

// Globals for the spec. __store is the real chat store; __orderHarness arms,
// polls and releases held-back page deliveries. Both files typecheck in one
// program, so these declarations must stay identical to the spec's.
declare global {
  interface Window {
    __store: typeof useChatStore
    __prefs: typeof useChatPreferencesStore
    __orderHarness: {
      arm: (kind: 'newer' | 'older' | 'latest') => number
      arrived: (token: number) => boolean
      release: (token: number) => void
    }
    __ready: boolean
    __buildId: string
  }
}

const SID = 'order-late-pages'
declare const __HARNESS_BUILD_ID__: string

const TOTAL = 604
const PAGE_LIMIT = 100
// Positions follow the wire's canonical shape: the final character comes from
// the canonical base64url alphabet (the position's two unused low bits), so
// the store's position validation accepts the page.
const pos = (label: number): string => `hp1_${String(label).padStart(4, '0')}${'a'.repeat(38)}A`
const entries: FixtureEntry[] = Array.from({ length: TOTAL }, (_, i) => {
  const label = i + 1
  return {
    id: `m-${String(label).padStart(4, '0')}`,
    type: 'message',
    agent_id: 'mia',
    timestamp: '2026-12-26T00:00:00Z',
    history_position: pos(label),
    role: label % 2 === 1 ? 'user' : 'assistant',
    content: `synthetic line ${label}`,
  }
})
const firstPos = (slice: FixtureEntry[]) => slice[0]?.history_position
const lastPos = (slice: FixtureEntry[]) => slice.at(-1)?.history_position

function buildPage(mode: string, slice: FixtureEntry[], hasEarlier: boolean, hasLater: boolean): FixturePage {
  const first = firstPos(slice)
  const last = lastPos(slice)
  // A full page that stops with rows still available in its read direction
  // stopped on the row target; a short page reached the end of its domain.
  const stopReason = slice.length >= PAGE_LIMIT && (hasEarlier || hasLater) ? 'row_target' : 'end'
  return {
    session_id: SID,
    entries: slice,
    has_earlier: hasEarlier,
    has_later: hasLater,
    ...(hasEarlier && first ? { next_before: first } : {}),
    ...(hasLater && last ? { next_after: last } : {}),
    page_info: {
      mode, limit: PAGE_LIMIT, min_rows: 20, row_count: slice.length, source_group_count: slice.length,
      soft_byte_budget: 4194304, byte_ceiling: 8388608, projected_bytes: 1000, byte_budget_exceeded: false,
      stop_reason: stopReason, retention_generation: 'g1',
      context: { spans: [], duplicate_ids: [] },
      ...(first ? { first_position: first } : {}), ...(last ? { last_position: last } : {}),
    },
  }
}
const indexOfPosition = (position: string): number => entries.findIndex(entry => entry.history_position === position)
function pageFor(query: URLSearchParams): FixturePage {
  const before = query.get('before')
  const after = query.get('after')
  const windowStart = query.get('window_start')
  const windowEnd = query.get('window_end')
  if (after !== null) {
    const start = indexOfPosition(after) + 1
    const slice = entries.slice(start, Math.min(TOTAL, start + PAGE_LIMIT))
    return buildPage('newer', slice, true, start + slice.length < TOTAL)
  }
  if (before !== null) {
    const boundary = indexOfPosition(before)
    const start = Math.max(0, boundary - PAGE_LIMIT)
    const slice = entries.slice(start, boundary)
    return buildPage('older', slice, start > 0, true)
  }
  if (windowStart !== null && windowEnd !== null) {
    const start = indexOfPosition(windowStart)
    const end = indexOfPosition(windowEnd)
    const rangeEnd = query.get('before') !== null ? indexOfPosition(query.get('before')!) : end
    const pageStart = Math.max(start, rangeEnd - PAGE_LIMIT + 1)
    const slice = entries.slice(pageStart, rangeEnd + 1)
    return buildPage('window_refresh', slice, pageStart > start, false)
  }
  return buildPage('latest', entries.slice(TOTAL - PAGE_LIMIT), true, false)
}

// Held-back deliveries: the spec arms a hold for a request kind; the next
// matching fetch parks (its answer is computed at request time, its DELIVERY
// waits) until the spec releases it.
const parked = new Map<number, { kind: string }>()
// token -> resolve of the parked fetch promise (set when the request arrives).
const pendingDelivery = new Map<number, () => void>()
let nextToken = 1
window.__orderHarness = {
  arm: kind => {
    const token = nextToken++
    parked.set(token, { kind })
    return token
  },
  arrived: token => pendingDelivery.has(token),
  release: token => pendingDelivery.get(token)?.(),
}

// Row heights: every row pinned to 24 px through one adopted stylesheet, so
// the virtualizer measures a uniform canvas and the order reading is stable.
const sheet = new CSSStyleSheet()
const rowTokens = Array.from({ length: TOTAL }, (_, i) => `[data-index="${i}"]{box-sizing:border-box;height:24px;overflow:hidden}`)
// Chrome's native scroll anchoring silently compensates content changes above
// the viewport; switched off so the pins see the product's own behaviour.
sheet.replaceSync('[data-testid="virtualized-message-list"]{overflow-anchor:none}' + rowTokens.join(''))
document.adoptedStyleSheets = [sheet]

const SESSIONS_PAGE = { sessions: [] } // not-wire-format: generated SessionPage — an empty first page
const EMPTY_LISTS = new Set(['/api/v1/skills', '/api/v1/commands', '/api/v1/agents', '/api/v1/workspaces'])
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
window.fetch = async (input) => {
  const url = new URL(String(input instanceof Request ? input.url : input), location.origin)
  if (url.pathname === `/api/v1/sessions/${SID}/messages`) {
    // An 'older' hold matches the before parameter, a 'newer' hold the after
    // parameter; a 'latest' hold matches the parameterless page read.
    const hold = [...parked.entries()].find(([, held]) => {
      if (held.kind === 'released') return false
      const wanted = held.kind === 'older' ? 'before' : held.kind === 'newer' ? 'after' : 'latest'
      if (wanted === 'latest') return !['before', 'after', 'window_start'].some(key => url.searchParams.has(key))
      return url.searchParams.has(wanted)
    })
    if (hold) {
      const [token, held] = hold
      parked.set(token, { ...held, kind: 'released' })
      return new Promise<Response>(resolve => {
        pendingDelivery.set(token, () => resolve(json(pageFor(url.searchParams))))
      })
    }
    return json(pageFor(url.searchParams))
  }
  if (url.pathname === '/api/v1/sessions') return json(SESSIONS_PAGE)
  if (EMPTY_LISTS.has(url.pathname)) return json([])
  const fault = `HARNESS unexpected request: ${url.pathname}${url.search}`
  console.error(fault)
  throw new Error(fault)
}

class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> { state = { failed: false }; static getDerivedStateFromError() { return { failed: true } }
  componentDidCatch(e: Error) { console.error(e.stack || String(e)) } render() { return this.state.failed ? <p>FAILED</p> : this.props.children } }
function App() { const runtime = useOmnipusRuntime(); const messages = useChatStore(s => s.messages)
  return <AssistantRuntimeProvider runtime={runtime}><ThreadPrimitive.Root className="flex flex-col" style={{ height: 749, width: 1024 }}><VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" /></ThreadPrimitive.Root></AssistantRuntimeProvider> }
function renderHarnessFatal(e: unknown): void {
  const root = document.getElementById('root')
  if (!root) return
  const pre = document.createElement('pre')
  pre.setAttribute('data-harness-fatal', '')
  pre.setAttribute('role', 'alert')
  pre.style.cssText = 'white-space:pre-wrap;color:#b00;padding:12px'
  pre.textContent = `HARNESS FATAL: ${e instanceof Error ? (e.stack || e.message) : String(e)}`
  root.replaceChildren(pre)
}
void (async () => {
  ;window.__buildId = __HARNESS_BUILD_ID__
  useSessionStore.getState().setActiveSession(SID, 'mia')
  await useChatStore.getState().loadLatestHistory(SID, { limit: PAGE_LIMIT, min_rows: 20 })
  ;window.__store = useChatStore
  ;window.__prefs = useChatPreferencesStore
  createRoot(document.getElementById('root')!).render(<QueryClientProvider client={queryClient}><Boundary><App /></Boundary></QueryClientProvider>)
  ;window.__ready = true
})().catch(e => {
  console.error('HARNESS', e)
  renderHarnessFatal(e)
  throw e
})
