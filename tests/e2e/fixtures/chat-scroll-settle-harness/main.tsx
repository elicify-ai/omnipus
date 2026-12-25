// Test harness for the chat history scroll-settle specs (tests/e2e/chat-scroll-settle.spec.ts):
// the REAL list, viewport hook, virtualizer, store and markdown/code renderer from this
// checkout's src/; only the rows are synthetic. Made-up content exclusively.
//
// Row encoding (row heights are pinned per row by an injected stylesheet):
//   "0"    silent saved record (draws nothing, 0 px)
//   "u<n>" user message (one short line), forced to n px
//   "a<n>" assistant one-paragraph message, forced to n px; "t" suffix adds one
//          successful tool call
//   "k<n>" assistant one-paragraph message with ONE one-line code block (renders at
//          its natural height, ~176 px unhighlighted, ~196 px once highlighted);
//          n is extra padding-bottom; "t" suffix adds one successful tool call
import { createRoot } from 'react-dom/client'
import { Component, type ReactNode } from 'react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { VirtualizedMessageList } from '@/components/chat/ChatMessageList'
import '@/styles/globals.css'

// The fixture's /messages payload, exactly what this file builds below (made-up
// rows, one-line texts, pinned row heights). The store validates the real wire
// schema itself when it parses the mocked response; this type describes only what
// the fixture guarantees, not the wire schema.
type FixtureToolCall = { id: string; tool: string; status: string; duration_ms: number; parameters: { path: string }; result: { output: string } } // not-wire-format
type FixtureEntry = { id: string; type: string; agent_id: string; timestamp: string; history_position: string; role: string; content: string; tool_calls?: FixtureToolCall[] } // not-wire-format
type FixturePage = {
  session_id: string
  entries: FixtureEntry[]
  has_earlier: boolean
  has_later: boolean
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
    first_position: string
    last_position: string
  }
} // not-wire-format

// Globals this fixture exposes for the specs that drive it. __store is read by
// tests/e2e/chat-scroll-settle.spec.ts, which declares the same type (both files
// typecheck in one program, so the two declarations must stay identical).
declare global {
  interface Window {
    __store: typeof useChatStore
    __page?: FixturePage | undefined
    __ready: boolean
    __buildId: string
  }
}

const SID = 'reduced-scroll-settle'
// Compiled in by the fixture's vite config from the run's HARNESS_BUILD_ID (the
// spec asserts the page it drives is the build its own run produced).
declare const __HARNESS_BUILD_ID__: string
// rows: "0" silent saved record | "u<n>" user message, n lines | "a<n>" assistant text, n paragraphs | "c<n>" assistant, n paragraphs + ONE one-line code block
const spec = JSON.parse(decodeURIComponent(location.hash.slice(1))) as { rows: string[]; h: number; w: number }
const text = (n: number) => Array.from({ length: n }, (_, i) => `line ${i + 1}`).join('\n\n')
const entries = spec.rows.map((r, i) => {
  const n = 1, base = { id: `m${i}`, type: 'message', agent_id: 'mia', timestamp: '2026-10-21T10:00:00Z', history_position: 'hp1_' + 'reduced' + String(i).padStart(35, '0') + 'A' }
  if (r === '0') return { ...base, role: 'assistant', content: '' }
  if (r[0] === 'u') return { ...base, role: 'user', content: Array.from({ length: n }, (_, k) => `line ${k + 1}`).join('\n') }
  return { ...base, role: 'assistant', content: text(n) + (/^[ck]/.test(r) ? '\n\n```text\none line\n```' : ''), ...(r.endsWith('t') ? { tool_calls: [{ id: `tc${i}`, tool: 'read_file', status: 'success', duration_ms: 5, parameters: { path: 'a.txt' }, result: { output: 'ok' } }] } : {}) }
})
const sheet = new CSSStyleSheet()
sheet.replaceSync(spec.rows.map((r, i) => r === '0' ? '' : r[0] === 'k' ? `[data-index="${i}"]{box-sizing:border-box;padding-bottom:${parseFloat(r.slice(1))}px}` : `[data-index="${i}"]{box-sizing:border-box;height:${parseFloat(r.slice(1))}px;overflow:hidden}`).join(''))
document.adoptedStyleSheets = [sheet]
const page: FixturePage = window.__page ?? { session_id: SID, entries, has_earlier: false, has_later: false, page_info: { mode: 'latest', limit: 100, min_rows: 20, row_count: entries.length + spec.rows.filter(r => r.endsWith('t')).length, source_group_count: entries.length, soft_byte_budget: 4194304, byte_ceiling: 8388608, projected_bytes: 1000, byte_budget_exceeded: false, stop_reason: 'end', retention_generation: 'g1', context: { spans: [], duplicate_ids: [] }, first_position: entries[0].history_position, last_position: entries.at(-1)!.history_position } }
// Every address this page really asks for gets a schema-valid answer; anything
// else fails loudly (console.error plus a rejected promise) instead of being
// answered with a bare [] whose schema-validation noise the old oracle ignored.
// The session list is the paged SessionPage object; skills, commands, agents and
// workspaces are bare arrays in the contract, so an empty array is their valid
// empty answer (the page renders and settles with empty data everywhere).
const SESSIONS_PAGE = { sessions: [] } // not-wire-format: generated schema SessionPage — an empty first page, no cursor, no partial errors
const EMPTY_LISTS = new Set(['/api/v1/skills', '/api/v1/commands', '/api/v1/agents', '/api/v1/workspaces'])
window.fetch = async (input) => {
  const url = new URL(String(input instanceof Request ? input.url : input), location.origin)
  const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  if (url.pathname === `/api/v1/sessions/${SID}/messages`) return json(page)
  if (url.pathname === '/api/v1/sessions') return json(SESSIONS_PAGE)
  if (EMPTY_LISTS.has(url.pathname)) return json([])
  const fault = `HARNESS unexpected request: ${url.pathname}${url.search}`
  console.error(fault)
  throw new Error(fault)
}
class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> { state = { failed: false }; static getDerivedStateFromError() { return { failed: true } }
  componentDidCatch(e: Error) { console.error(e.stack || String(e)) } render() { return this.state.failed ? <p>FAILED</p> : this.props.children } }
function App() { const runtime = useOmnipusRuntime(); const messages = useChatStore(s => s.messages)
  return <AssistantRuntimeProvider runtime={runtime}><ThreadPrimitive.Root className="flex flex-col" style={{ height: spec.h, width: spec.w }}><VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" /></ThreadPrimitive.Root></AssistantRuntimeProvider> }
// A startup error must never be only a console line: the page shows a fatal state
// carrying the ORIGINAL error (stack included), and the error is rethrown so it also
// surfaces as an unhandled rejection for the spec's page-error oracle. The spec
// fails on the fatal element itself — it never reaches the store-driven setup.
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
  await useChatStore.getState().loadLatestHistory(SID, { limit: 100, min_rows: 20 })
  ;window.__store = useChatStore
  createRoot(document.getElementById('root')!).render(<QueryClientProvider client={queryClient}><Boundary><App /></Boundary></QueryClientProvider>)
  ;window.__ready = true
})().catch(e => {
  console.error('HARNESS', e)
  renderHarnessFatal(e)
  throw e
})
