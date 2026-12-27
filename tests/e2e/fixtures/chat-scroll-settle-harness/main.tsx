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
//          (the card renders with verbose off too — read_file is not in
//          toolVisibility's hide-by-default list — so a kt row grows across its
//          highlight, not across the verbose switch)
//   "d"    assistant one-paragraph message with ONE delegate tool call, natural
//          height (never pinned: the delegate badge the verbose switch reveals
//          must change the row's real height — the one row type the verbose
//          switch re-wraps)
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

// The fixture's /messages payload, exactly what this file builds below (made-up
// rows, one-line texts, pinned row heights). The store validates the real wire
// schema itself when it parses the mocked response; this type describes only what
// the fixture guarantees, not the wire schema.
type FixtureToolCall = { id: string; tool: string; status: string; duration_ms: number; parameters: { path?: string; prompt?: string; content?: string }; result: { output: string } | { text: string } } // not-wire-format
type FixtureEntry = { id: string; type: string; agent_id: string; timestamp: string; history_position: string; role: string; content: string; turn_id?: string; tool_calls?: FixtureToolCall[] } // not-wire-format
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
    __prefs: typeof useChatPreferencesStore
    __setRowHeight: (index: number, px: number | null) => void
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
// A 2,000-row list spelled out as tokens makes the URL hash ~18-20 KB after
// encoding — past Node's default 16 KB request-line limit, so the harness
// server itself refuses the navigation. Long lists therefore travel as one
// compact directive and are expanded here: "@long:<count>:<codeEvery>:<firstCode>:<lastCode>[:kt]"
// yields count rows — a code row at firstCode and every codeEvery-th row
// after it and at lastCode, a delegate row ("d") every 4th row, u24 otherwise —
// exactly the composition the specs' long cases document. The optional "kt"
// tail marks the LAST code row (the one at lastCodeIndex) as a "kt" row —
// code PLUS one successful tool call — so the row the specs assert
// drawn/highlighted/visible can be tracked across its real highlight growth.
// Its read_file card is visible even before the verbose switch.
const spec = JSON.parse(decodeURIComponent(location.hash.slice(1))) as { rows: string | string[]; h: number; w: number; olderDelayMs?: number; routeHistory?: boolean }
const expandLongRows = (directive: string): string[] => {
  const [tag, countS, everyS, firstS, lastS, growS] = directive.split(':')
  if (tag !== '@long') throw new Error(`HARNESS: unknown rows directive ${directive}`)
  const count = Number(countS), every = Number(everyS), first = Number(firstS), last = Number(lastS)
  if (growS !== undefined && growS !== 'kt') throw new Error(`HARNESS: unknown directive tail ${growS}`)
  const codeIndices = new Set<number>([last])
  for (let i = first; i < count; i += every) codeIndices.add(i)
  return Array.from({ length: count }, (_, i) => (codeIndices.has(i) ? (growS === 'kt' && i === last ? 'kt' : 'k0') : i % 4 === 3 ? 'd' : 'u24'))
}
// Natural-height crash fixtures: short68–108px user rows between multi-card
// answers. One dense block has14+16+28+22=80cards; the browser drive proves
// its actual drawn-card count and asynchronous growth, without pinning heights.
const expandCrashRows = (directive: string): string[] => {
  const [tag, blocksS] = directive.split(':')
  const blocks = Math.max(1, Number(blocksS) || 1)
  // Dense composition:80cards per block; the browser asserts the actual
  // simultaneous drawn-card count rather than inferring it from the source total.
  if (tag === '@crashgrow') {
    const block = ['G14', 'u68', 'G16', 'G28', 'u108', 'G22', 'u88']
    return Array.from({ length: blocks }, () => block).flat()
  }
  // The highlight-only variant (case (b)): the same
  // multi-screen answers whose code blocks still highlight during the drive,
  // but only ~48 cards in total — the card-density condition absent, so this
  // case shows whether the height changes ALONE enter the measuring loop.
  if (tag === '@crashfew') {
    const block = ['G6', 'u68', 'G4', 'u108', 'G6', 'u88']
    return Array.from({ length: blocks }, () => block).flat()
  }
  throw new Error(`HARNESS: unknown rows directive ${directive}`)
}
// Each S token is one saved assistant record: turn, cards, text lines, code lines.
// A real shared turn_id lets the history adapter combine its source records;
// the fixture never combines rows or injects the adapter's display state itself.
const expandSavedAnswers = (): string[] => {
  const tokens: string[] = []
  for (let turn = 0; turn < 12; turn++) {
    tokens.push('u68')
    for (let step = 0; step < 3 + turn % 3; step++) tokens.push(`Sshort${turn}:0:1:0`)
  }
  const pattern = [[1, 0], [2, 2], [3, 0], [1, 1], [2, 0], [3, 3]] as const
  for (let turn = 0; turn < 2; turn++) {
    tokens.push('u68')
    for (let step = 0; step < 53; step++) {
      const [cards, lines] = pattern[step % pattern.length]!
      tokens.push(`Slong${turn}:${cards}:${lines}:0`)
      if (step < 48 && (step + 1) % 6 === 0) tokens.push(`Slong${turn}:0:2:${8 + ((step + 1) / 6 - 1) * 6}`)
    }
    tokens.push(`Slong${turn}:0:4:0`)
  }
  return tokens
}
const rowTokens: string[] = typeof spec.rows === 'string'
  ? (spec.rows === '@savedanswers' ? expandSavedAnswers() : spec.rows.startsWith('@crashgrow') || spec.rows.startsWith('@crashfew') ? expandCrashRows(spec.rows) : spec.rows.startsWith('@long') ? expandLongRows(spec.rows) : spec.rows.split(','))
  : spec.rows
const text = (n: number) => Array.from({ length: n }, (_, i) => `line ${i + 1}`).join('\n\n')
const entries = rowTokens.map((r, i) => {
  //43 base64url characters encode32 bytes. A has zero unused low bits,
  // and decimal rank padding keeps these synthetic selectors unique.
  const n = 1, base = { id: `m${i}`, type: 'message', agent_id: 'mia', timestamp: '2026-10-21T10:00:00Z', history_position: 'hp1_' + 'reduced' + String(i).padStart(35, '0') + 'A' }
  if (!/^hp1_[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(base.history_position)) throw new Error('HARNESS: noncanonical synthetic history position')
  if (r === '0') return { ...base, role: 'assistant', content: '' }
  if (r[0] === 'S') {
    const [turn, cardsS, linesS, codeS] = r.slice(1).split(':')
    const cards = Number(cardsS), lines = Number(linesS), code = Number(codeS)
    const narrative = Array.from({ length: lines }, (_, line) => `Saved answer ${i}, text line ${line + 1}.`).join('\n')
    const content = narrative + (code ? `\n\n\`\`\`typescript\n${Array.from({ length: code }, (_, line) => `const value${i}_${line} = ${line};`).join('\n')}\n\`\`\`` : '')
    return { ...base, role: 'assistant', turn_id: turn, content,
      ...(cards ? { tool_calls: Array.from({ length: cards }, (_, call) => ({
        id: `saved-${i}-${call}`, tool: 'write_file', status: 'success', duration_ms: 5,
        parameters: { path: `notes/answer-${i}-${call}.txt`, content: 'One saved line.\n' }, result: { output: 'File written.' },
      })) } : {}) }
  }
  if (r[0] === 'G') {
    // A crash-shape answer: one paragraph plus two one-line code blocks (each
    // highlights after mount, so the row still grows while the drive runs)
    // and N read_file cards whose outputs vary in length — uneven natural
    // card heights, several screens of row in total.
    const cards = Number(r.slice(1)) || 20
    return {
      ...base, role: 'assistant',
      content: text(1) + '\n\n```text\none line\n```\n\n```text\nanother line\n```',
      tool_calls: Array.from({ length: cards }, (_, k) => {
        const output = `wrote ${20 + (k % 9) * 30} lines into file ${i}-${k}; synthetic output block for measurement`
        return {
          id: `tc${i}_${k}`, tool: 'read_file', status: 'success', duration_ms: 5,
          parameters: { path: `folder/file-${i}-${k}.txt` },
          // Only the sparse drive opens a card; use the server's saved text envelope there.
          result: typeof spec.rows === 'string' && spec.rows.startsWith('@crashfew:') ? { text: output } : { output },
        }
      }),
    }
  }
  if (r[0] === 'u') return { ...base, role: 'user', content: Array.from({ length: n }, (_, k) => `line ${k + 1}`).join('\n') }
  if (r[0] === 'd') return { ...base, role: 'assistant', content: text(n), tool_calls: [{ id: `tc${i}`, tool: 'delegate', status: 'success', duration_ms: 5, parameters: { prompt: 'one line' }, result: { output: 'ok' } }] }
  return { ...base, role: 'assistant', content: text(n) + (/^[ck]/.test(r) ? '\n\n```text\none line\n```' : ''), ...(r.endsWith('t') ? { tool_calls: [{ id: `tc${i}`, tool: 'read_file', status: 'success', duration_ms: 5, parameters: { path: 'a.txt' }, result: { output: 'ok' } }] } : {}) }
})
// Row height overrides: the shrink/reader-anchor case changes a drawn row's
// real height mid-test (grow to 400 px, then shrink to 120 px) through the
// same stylesheet the initial pins use, so the ResizeObserver and the real
// layout see it exactly as a user-visible re-wrap. Override indices are
// window indices — the same coordinate every rendered row carries.
const rowHeightOverrides = new Map<number, number>()
// The session store's reader window holds the newest min(500, count) rows
// (#1452 D1 trim + reading-position protection), so a rendered row's
// data-index is its index INSIDE that window (0..499 for a 500-row window),
// never its absolute entry index. The pins must be written against that
// window index: entry 1989 of a 2,000-entry list is window row 489 and must
// carry ITS OWN token's rule. The original token-index selectors
// ([data-index="0..1999"]) matched the rows at window indices 0..499 and
// pinned real code rows (e.g. window 489, the 11th-last code row) with
// another row's fixed 24 px height + overflow:hidden — clipping their code
// and hiding the real highlight growth. Code rows need their own window token.
const READER_WINDOW_ROWS = 500
const windowOffset = Math.max(0, rowTokens.length - READER_WINDOW_ROWS)
const ruleFor = (r: string, tokenIndex: number) => {
  if (spec.rows === '@savedanswers') return '' // Natural saved records fold to different display-row indexes.
  const windowIndex = tokenIndex - windowOffset
  if (windowIndex < 0) return '' // Below the reader window: never rendered, never pinned.
  const override = rowHeightOverrides.get(windowIndex)
  if (r === '0') return ''
  if (override !== undefined) return `[data-index="${windowIndex}"]{box-sizing:border-box;height:${override}px;overflow:hidden}`
  if (r[0] === 'k') return `[data-index="${windowIndex}"]{box-sizing:border-box;padding-bottom:${parseFloat(r.slice(1))}px}`
  if (r[0] === 'd') return ''
  if (r[0] === 'G' || r[0] === 'S') return '' // Saved answers measure naturally — no pin.
  return `[data-index="${windowIndex}"]{box-sizing:border-box;height:${parseFloat(r.slice(1))}px;overflow:hidden}`
}
const sheet = new CSSStyleSheet()
// Disable Chrome's native scroll anchoring: otherwise the browser itself can
// preserve a held paragraph after an above-view size change and hide a missing
// product correction. Product/library ownership still needs independent proof.
const HARNESS_STATIC_RULES = '[data-testid="virtualized-message-list"]{overflow-anchor:none}'
const applySheet = () => { void sheet.replaceSync(HARNESS_STATIC_RULES + rowTokens.map(ruleFor).join('')) }
applySheet()
document.adoptedStyleSheets = [sheet]
// The session is served as legal 100-row pages (the wire schema caps
// page_info.limit at 100): the latest page is the LAST page_limit entries, and
// every `before` request returns the page_limit entries immediately older, with
// mode 'older' and no overlap with the before position (the store's
// validateReadDomain checks both). has_earlier walks down to the first page.
const page = spec.routeHistory ? undefined : window.__page ?? buildPage(entries.length - Math.min(100, entries.length), entries.length, 'latest', entries.length > 100, false)
function buildPage(start: number, end: number, mode: 'latest' | 'older', hasEarlier: boolean, hasLater: boolean): FixturePage {
  const slice = entries.slice(start, end)
  // next_before/next_after mirror has_earlier/has_later exactly as the
  // validator requires (validateHistoryMetadata: next_before must equal the
  // page's first position when has_earlier, else be absent) — a page without
  // them fails the whole read, which the short cases never exercise.
  return {
    session_id: SID,
    entries: slice,
    has_earlier: hasEarlier,
    has_later: hasLater,
    next_before: hasEarlier ? slice[0].history_position : undefined,
    next_after: hasLater ? slice.at(-1)!.history_position : undefined,
    page_info: { mode, limit: 100, min_rows: 20, row_count: slice.reduce((sum, entry) => sum + Number(!!entry.content || !entry.tool_calls?.length) + (entry.tool_calls?.length ?? 0), 0), source_group_count: slice.length, soft_byte_budget: 4194304, byte_ceiling: 8388608, projected_bytes: 1000, byte_budget_exceeded: false, stop_reason: 'end', retention_generation: 'g1', context: { spans: [], duplicate_ids: [] }, first_position: slice[0].history_position, last_position: slice.at(-1)!.history_position },
  }
}
// Every address this page really asks for gets a schema-valid answer; anything
// else fails loudly (console.error plus a rejected promise) instead of being
// answered with a bare [] whose schema-validation noise the old oracle ignored.
// The session list is the paged SessionPage object; skills, commands, agents and
// workspaces are bare arrays in the contract, so an empty array is their valid
// empty answer (the page renders and settles with empty data everywhere).
const SESSIONS_PAGE = { sessions: [] } // not-wire-format: generated schema SessionPage — an empty first page, no cursor, no partial errors
const EMPTY_LISTS = new Set(['/api/v1/skills', '/api/v1/commands', '/api/v1/agents', '/api/v1/workspaces'])
const browserFetch = window.fetch.bind(window)
window.fetch = async (input, init) => {
  const url = new URL(String(input instanceof Request ? input.url : input), location.origin)
  const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  if (url.pathname === `/api/v1/sessions/${SID}/messages`) {
    // Opt-in: put the synthetic history response on the browser transport so a
    // spec can release it on an observed condition instead of a fixed delay.
    if (spec.routeHistory) return browserFetch(input, init)
    const before = url.searchParams.get('before')
    if (!before) return json(page)
    const boundary = entries.findIndex(entry => entry.history_position === before)
    if (boundary < 0) {
      const fault = `HARNESS unknown before position: ${before}`
      console.error(fault)
      throw new Error(fault)
    }
    const start = Math.max(0, boundary - 100)
    if (spec.olderDelayMs) await new Promise(resolve => setTimeout(resolve, spec.olderDelayMs))
    return json(buildPage(start, boundary, 'older', start > 0, true))
  }
  if (url.pathname === '/api/v1/sessions') return json(SESSIONS_PAGE)
  if (EMPTY_LISTS.has(url.pathname)) return json([])
  const fault = `HARNESS unexpected request: ${url.pathname}${url.search}`
  console.error(fault)
  throw new Error(fault)
}
class Boundary extends Component<{ children: ReactNode }, { failed: boolean }> { state = { failed: false }; static getDerivedStateFromError() { return { failed: true } }
  componentDidCatch(e: Error) { console.error(e.stack || String(e)) } render() { return this.state.failed ? <p data-harness-fatal role="alert">FAILED</p> : this.props.children } }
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
  const loaded = useChatStore.getState()
  if (!loaded.history.historyLoaded || (page && loaded.history.readerPositions.length !== page.entries.length)) {
    throw new Error(`HARNESS: history failed to load its ${page?.entries.length ?? 'routed'} fixture sources (${loaded.history.readerPositions.length} loaded; ${loaded.messages.length} display rows; latest status ${loaded.history.requests.latest.status})`)
  }
  ;window.__store = useChatStore
  ;window.__prefs = useChatPreferencesStore
  ;window.__setRowHeight = (index, px) => {
    if (px === null) rowHeightOverrides.delete(index)
    else rowHeightOverrides.set(index, px)
    applySheet()
  }
  createRoot(document.getElementById('root')!).render(<QueryClientProvider client={queryClient}><Boundary><App /></Boundary></QueryClientProvider>)
  ;window.__ready = true
})().catch(e => {
  console.error('HARNESS', e)
  renderHarnessFatal(e)
  throw e
})
