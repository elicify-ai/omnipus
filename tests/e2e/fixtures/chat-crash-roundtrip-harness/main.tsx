// Real saved chat, adapter, code highlighting and natural tool-card heights.
// Only the saved-record HTTP edge is synthetic; no row/range/average is pinned.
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
import type { Message, SessionHistoryResponse } from '@/lib/api/generated/openapi-types'
import { mixedSavedRecords, twoLargeSavedRecords } from './record-order'
import '@/styles/globals.css'

export type SavedChatShape = 'mixed saved answers' | 'two large saved answers'
declare const __HARNESS_BUILD_ID__: string
const SID = 'saved-chat-roundtrip'
const input = JSON.parse(decodeURIComponent(location.hash.slice(1))) as { shape: SavedChatShape }
if (!['mixed saved answers', 'two large saved answers'].includes(input.shape)) throw new Error('BLOCKED: unknown saved-chat fixture')
const tokens = input.shape === 'mixed saved answers' ? mixedSavedRecords : twoLargeSavedRecords
const position = (index: number) => `hp1_${'roundtrip' + String(index).padStart(33, '0')}A`
const entries: Message[] = tokens.map((token, index) => {
  const base: Message = { id: `saved-fragment-${index}`, type: 'message', agent_id: 'mia', timestamp: '2026-12-26T12:00:00Z', history_position: position(index) }
  if (token === 'u24') return { ...base, role: 'user', content: 'Please continue with the saved note.' }
  const [turn, cardText, textText, codeText] = token.slice(1).split(':')
  const cards = Number(cardText), lines = Number(textText), code = Number(codeText)
  const narrative = Array.from({ length: lines }, (_, line) => `Saved note ${index}, paragraph line ${line + 1}.`).join(input.shape === 'mixed saved answers' ? '\n\n' : '\n')
  const codeBlock = code ? `\n\n\`\`\`typescript\n${Array.from({ length: code }, (_, line) => `const savedValue${index}_${line} = ${line};`).join('\n')}\n\`\`\`` : ''
  return { ...base, role: 'assistant', turn_id: `saved-answer-${turn}`, content: narrative + codeBlock,
    ...(cards ? { tool_calls: Array.from({ length: cards }, (_, call) => ({
      id: `saved-card-${index}-${call}`, tool: 'write_file', status: 'success', duration_ms: 5, content_state: 'full',
      parameters: { path: `notes/saved-${index}-${call}.txt`, content: 'One synthetic saved line.\n' }, result: { output: 'File written.' },
    })) } : {}),
  }
})
if (entries.some(entry => !/^hp1_[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(entry.history_position!))) throw new Error('BLOCKED: fixture history positions are not canonical')
const requests: { mode: string; start: number; end: number; limit: number; minRows: number }[] = []
function historyPage(start: number, end: number, mode: 'latest' | 'older' | 'newer', limit: number, minRows: number): SessionHistoryResponse {
  const selected = entries.slice(start, end)
  if (!selected.length) throw new Error('BLOCKED: the fixture cannot return an empty requested saved page')
  const first = selected[0]!.history_position!, last = selected.at(-1)!.history_position!
  const earlier = start > 0, later = end < entries.length
  requests.push({ mode, start, end, limit, minRows })
  return { session_id: SID, entries: selected, has_earlier: earlier, has_later: later,
    ...(earlier ? { next_before: first } : {}), ...(later ? { next_after: last } : {}),
    page_info: { mode, limit, min_rows: minRows,
      row_count: selected.reduce((sum, source) => sum + Number(!!source.content || !source.tool_calls?.length) + (source.tool_calls?.length ?? 0), 0),
      source_group_count: selected.length, soft_byte_budget: 4194304, byte_ceiling: 8388608, projected_bytes: 1000, byte_budget_exceeded: false,
      stop_reason: earlier ? 'row_target' : 'end', retention_generation: 'saved-roundtrip', context: { spans: [], duplicate_ids: [] }, first_position: first, last_position: last },
  }
}
const emptyLists = new Set(['/api/v1/skills', '/api/v1/commands', '/api/v1/agents', '/api/v1/workspaces'])
window.fetch = async request => {
  const url = new URL(String(request instanceof Request ? request.url : request), location.origin)
  const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  if (url.pathname === `/api/v1/sessions/${SID}/messages`) {
    const limit = Number(url.searchParams.get('limit') ?? 40)
    const minRows = Number(url.searchParams.get('min_rows') ?? 20)
    if (!Number.isInteger(limit) || limit < 1 || limit > 100 || !Number.isInteger(minRows) || minRows < 1 || minRows > limit) throw new Error('BLOCKED: illegal saved-page request sizing')
    const before = url.searchParams.get('before'), after = url.searchParams.get('after')
    if (before && after) throw new Error('BLOCKED: ambiguous saved-page direction')
    if (before || after) {
      const boundary = entries.findIndex(entry => entry.history_position === (before ?? after))
      if (boundary < 0) throw new Error('BLOCKED: unknown saved-page boundary')
      await new Promise(resolve => setTimeout(resolve, 100))
      return before ? json(historyPage(Math.max(0, boundary - limit), boundary, 'older', limit, minRows))
        : json(historyPage(boundary + 1, Math.min(entries.length, boundary + 1 + limit), 'newer', limit, minRows))
    }
    return json(historyPage(Math.max(0, entries.length - limit), entries.length, 'latest', limit, minRows))
  }
  if (url.pathname === '/api/v1/sessions') return json({ sessions: [] })
  if (emptyLists.has(url.pathname)) return json([])
  const message = `Unexpected fixture request: ${url.pathname}${url.search}`
  console.error(message)
  throw new Error(message)
}

// A real browser's anchoring must not conceal a missing product correction.
const style = new CSSStyleSheet()
style.replaceSync('[data-testid="virtualized-message-list"]{overflow-anchor:none}')
document.adoptedStyleSheets = [style]
class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() { return { failed: true } }
  componentDidCatch(error: Error) { console.error(error.stack || String(error)) }
  render() { return this.state.failed ? <p data-harness-fatal role="alert">Something went wrong</p> : this.props.children }
}
function App() {
  const runtime = useOmnipusRuntime()
  const messages = useChatStore(state => state.messages)
  return <AssistantRuntimeProvider runtime={runtime}><ThreadPrimitive.Root className="flex flex-col" style={{ height: 749, width: 1180 }}><VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" /></ThreadPrimitive.Root></AssistantRuntimeProvider>
}
declare global {
  interface Window {
    __store: typeof useChatStore
    __buildId: string
    __savedCrashInput: { totalSources: number; totalCards: number; oldestPosition: string; requests: typeof requests; verbose: () => import('@/lib/detail-level').DetailLevel }
  }
}
void (async () => {
  window.__buildId = __HARNESS_BUILD_ID__
  window.__store = useChatStore
  window.__savedCrashInput = { totalSources: entries.length, totalCards: entries.reduce((sum, source) => sum + (source.tool_calls?.length ?? 0), 0), oldestPosition: position(0), requests, verbose: () => useChatPreferencesStore.getState().detailLevel }
  useChatPreferencesStore.getState().setDetailLevel('normal')
  useSessionStore.getState().setActiveSession(SID, 'mia')
  await useChatStore.getState().loadLatestHistory(SID, { limit: 40, min_rows: 20 })
  const loaded = useChatStore.getState()
  if (!loaded.history.historyLoaded || loaded.history.readerPositions.length < 40) throw new Error('BLOCKED: initial40saved records did not load')
  createRoot(document.getElementById('root')!).render(<QueryClientProvider client={queryClient}><Boundary><App /></Boundary></QueryClientProvider>)
})().catch(error => {
  const fatal = document.createElement('pre')
  fatal.dataset.harnessFatal = ''
  fatal.textContent = String(error)
  document.getElementById('root')!.replaceChildren(fatal)
  console.error(error)
  throw error
})
