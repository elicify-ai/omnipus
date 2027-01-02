/**
 * #2310 — a create_image call that was refused for approval, timed out, or
 * skipped because the turn was stopped.
 *
 * Live, REST reload and replay reload use the real ChatScreen and stores.
 * Live carries the refusal as error text; REST and replay carry a saved result
 * object. Literal expectations keep the screen cases independent of changes
 * to the server's wording.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'
import { render, act, screen, within } from '@testing-library/react'
import * as React from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useMessagePartText } from '@assistant-ui/react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useToolApprovalStore } from '@/store/toolApproval'
import type {
  DoneFrame,
  ServerFrame,
  ToolCallResultFrame,
  ToolCallStartFrame,
} from '@/lib/api/generated/asyncapi-types'
import type { ToolCall } from '@/lib/api/generated/openapi-types'
import { WsConnection } from '@/lib/ws'
import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { entry, page, snapshot } from '../../../tests/chat-history-paging/fixtures'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'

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

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const original = await importOriginal<typeof import('@tanstack/react-router')>()
  const { createImageRouterFixture } = await import('../../../tests/fixtures/create-image-router')
  const router = createImageRouterFixture(original.createHashHistory, vi.fn())
  return {
    ...original,
    useRouter: () => router,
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
      const qs = entries.length > 0 ? '?' + new URLSearchParams(entries).toString() : ''
      return <a href={href + qs} {...rest}>{children}</a>
    },
  }
})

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

import { ChatScreen } from './ChatScreen'

const SID = 'sess_create_image_denied'
const TURN = 'turn-create-image-denied'
const USER_ID = `${SID}_user`
const ASSISTANT_ID = `${SID}_assistant`
const NOW = () => new Date().toISOString()

type DenialRow = {
  label: string
  reason: string
  text: string
}

const here = dirname(fileURLToPath(import.meta.url))
const DENIAL_SOURCE_PATH = resolve(here, '../../../pkg/agent/tool_denial.go')

// Go comments (line AND block) are blanked first by a small lexer that
// respects string, raw-string and rune literals, so a commented-out table row
// or sentence can never satisfy the runtime reader.
function stripGoComments(src: string): string {
  let out = ''
  let i = 0
  while (i < src.length) {
    const c = src[i]
    const next = src[i + 1]
    if (c === '/' && next === '/') {
      while (i < src.length && src[i] !== '\n') i++
    } else if (c === '/' && next === '*') {
      i += 2
      while (i < src.length && !(src[i] === '*' && src[i + 1] === '/')) {
        out += src[i] === '\n' ? '\n' : ' '
        i++
      }
      i += 2
    } else if (c === '"' || c === "'") {
      out += c
      i++
      while (i < src.length && src[i] !== c && src[i] !== '\n') {
        if (src[i] === '\\') { out += src[i]; i++ }
        out += src[i]
        i++
      }
      if (i < src.length) { out += src[i]; i++ }
    } else if (c === '`') {
      out += c
      i++
      while (i < src.length && src[i] !== '`') { out += src[i]; i++ }
      if (i < src.length) { out += src[i]; i++ }
    } else {
      out += c
      i++
    }
  }
  return out
}

function decodeGoQuoted(source: string, start: number): { value: string; end: number } {
  const quote = source[start]
  if (quote === '`') {
    const close = source.indexOf('`', start + 1)
    if (close === -1) throw new Error(`unterminated Go raw string at offset ${start} in ${DENIAL_SOURCE_PATH}`)
    return { value: source.slice(start + 1, close), end: close + 1 }
  }
  if (quote !== '"') {
    throw new Error(`expected Go string literal at offset ${start} in ${DENIAL_SOURCE_PATH}, found ${JSON.stringify(quote ?? '')}`)
  }
  let i = start + 1
  while (i < source.length) {
    const ch = source[i]
    if (ch === '\\') {
      i += 2
      continue
    }
    if (ch === '"') {
      const raw = source.slice(start, i + 1)
      let value: string
      try {
        value = JSON.parse(raw) as string
      } catch (error) {
        throw new Error(`cannot decode Go string literal ${raw} at offset ${start}: ${String(error)}`, { cause: error })
      }
      return { value, end: i + 1 }
    }
    if (ch === '\n') break
    i++
  }
  throw new Error(`unterminated Go string literal at offset ${start} in ${DENIAL_SOURCE_PATH}`)
}

function closingBrace(source: string, open: number): number {
  if (source[open] !== '{') throw new Error(`expected { at offset ${open} in ${DENIAL_SOURCE_PATH}`)
  let depth = 0
  let i = open
  while (i < source.length) {
    const ch = source[i]
    if (ch === '"' || ch === '`') {
      i = decodeGoQuoted(source, i).end
      continue
    }
    if (ch === "'") {
      i++
      while (i < source.length) {
        if (source[i] === '\\') {
          i += 2
          continue
        }
        if (source[i] === "'") {
          i++
          break
        }
        i++
      }
      continue
    }
    if (ch === '{') depth++
    else if (ch === '}') {
      depth--
      if (depth === 0) return i
    }
    i++
  }
  throw new Error(`unbalanced brace starting at offset ${open} in ${DENIAL_SOURCE_PATH}`)
}

function parseGoStringExpression(source: string, start: number): { value: string; end: number } {
  let i = start
  const skipSpace = () => {
    while (i < source.length && /\s/.test(source[i] ?? '')) i++
  }
  skipSpace()
  const parts: string[] = []
  for (;;) {
    const literal = decodeGoQuoted(source, i)
    parts.push(literal.value)
    const end = literal.end
    let look = end
    while (look < source.length && /\s/.test(source[look] ?? '')) look++
    if (source[look] === '+') {
      i = look + 1
      skipSpace()
      continue
    }
    return { value: parts.join(''), end }
  }
}

function readGoConstString(source: string, name: string): string {
  const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const declaration = new RegExp(`^const\\s+${escaped}\\s*=\\s*`, 'm').exec(source)
  if (!declaration) throw new Error(`Go const ${name} not found in ${DENIAL_SOURCE_PATH}`)
  const parsed = parseGoStringExpression(source, declaration.index + declaration[0].length)
  const lineEnd = source.indexOf('\n', parsed.end)
  const rest = source.slice(parsed.end, lineEnd === -1 ? source.length : lineEnd).trim()
  if (rest !== '') throw new Error(`Go const ${name} has trailing tokens after its string literal: ${rest}`)
  return parsed.value
}

function parseDenialTable(source: string): DenialRow[] {
  const declaration = /^var denialTable = map\[string\]DenialClass\{/m.exec(source)
  if (!declaration) throw new Error(`denialTable declaration not found in ${DENIAL_SOURCE_PATH}`)
  const open = declaration.index + declaration[0].length - 1
  const close = closingBrace(source, open)
  const rows: DenialRow[] = []
  let i = open + 1
  while (i < close) {
    while (i < close && /[\s,]/.test(source[i] ?? '')) i++
    if (i >= close) break
    let label: string
    let reason: string
    const quote = source[i]
    if (quote === '"' || quote === '`') {
      const key = decodeGoQuoted(source, i)
      reason = key.value
      label = reason === '' ? '(empty reason)' : reason
      i = key.end
    } else {
      const identifier = /^[A-Za-z_][A-Za-z0-9_]*/.exec(source.slice(i))?.[0]
      if (!identifier) {
        throw new Error(`unexpected denialTable key at offset ${i} in ${DENIAL_SOURCE_PATH}: ${JSON.stringify(source.slice(i, i + 40))}`)
      }
      label = identifier
      reason = readGoConstString(source, identifier)
      i += identifier.length
    }
    while (i < close && /\s/.test(source[i] ?? '')) i++
    if (source[i] !== ':') throw new Error(`expected : after denialTable key ${label} at offset ${i}`)
    i++
    while (i < close && /\s/.test(source[i] ?? '')) i++
    if (source[i] !== '{') throw new Error(`expected { for denialTable row ${label} at offset ${i}`)
    const entryClose = closingBrace(source, i)
    if (entryClose >= close) throw new Error(`denialTable row ${label} is not closed before the table's closing brace`)
    const entryBody = source.slice(i + 1, entryClose)
    const field = /^[ \t]*TranscriptText[ \t]*:/m.exec(entryBody)
    if (!field) throw new Error(`denialTable row ${label} has no TranscriptText field`)
    const valueStart = i + 1 + field.index + field[0].length
    const parsed = parseGoStringExpression(source, valueStart)
    let after = parsed.end
    while (after < entryClose && /\s/.test(source[after] ?? '')) after++
    if (after < entryClose && source[after] !== ',') {
      throw new Error(`unexpected token after TranscriptText in denialTable row ${label}: ${JSON.stringify(source.slice(after, Math.min(entryClose, after + 40)))}`)
    }
    rows.push({ label, reason, text: parsed.value })
    i = entryClose + 1
  }
  if (rows.length === 0) throw new Error(`denialTable in ${DENIAL_SOURCE_PATH} yielded no rows`)
  return rows
}

function parseUnknownReasonText(source: string): (reason: string) => string {
  const declaration = /^func unknownReasonText\(reason string\) string \{/m.exec(source)
  if (!declaration) throw new Error(`unknownReasonText not found in ${DENIAL_SOURCE_PATH}`)
  const open = declaration.index + declaration[0].length - 1
  const close = closingBrace(source, open)
  const body = source.slice(open + 1, close)
  const sprintf = /fmt\.Sprintf\(/.exec(body)
  if (!sprintf) throw new Error(`unknownReasonText has no fmt.Sprintf in ${DENIAL_SOURCE_PATH}`)
  const formatStart = open + 1 + sprintf.index + sprintf[0].length
  const parsed = parseGoStringExpression(source, formatStart)
  let after = parsed.end
  while (after < close && /\s/.test(source[after] ?? '')) after++
  if (source[after] !== ',') throw new Error('unknownReasonText fmt.Sprintf has no second argument after the format string')
  const args = source.slice(after + 1, close)
  if (!/^\s*reason\s*,?\s*\)?/.test(args)) {
    throw new Error(`unknownReasonText does not format its reason argument: ${JSON.stringify(args.trim())}`)
  }
  const placeholders = parsed.value.match(/%[A-Za-z]/g) ?? []
  if (placeholders.length !== 1 || placeholders[0] !== '%s') {
    throw new Error(`unknownReasonText format string has unsupported placeholders: ${JSON.stringify(placeholders)}`)
  }
  return (reason: string) => parsed.value.replace('%s', () => reason)
}

const DENIAL_ROWS = [
  // The approval transcript preserves these sentences verbatim.
  { reason: 'user', text: 'Not run: the approval request was denied.' },
  { reason: 'timeout', text: 'Not run: the approval request expired before anyone answered it.' },
  { reason: 'cancel', text: 'Not run: the turn was cancelled while the approval request was open.' },
  { reason: 'saturated', text: 'Not run: too many approval requests were already pending.' },
  { reason: '', text: 'Not run: the approval request was not granted.' },
  // The security guide gives the sentences for unattended runs.
  {
    reason: 'auto-denied: ask-policy tool not allowed in a headless scheduled run',
    text: 'Not run: this is a headless scheduled run with no operator available to approve ask-policy tools.',
  },
  {
    reason: 'auto-denied: approval needed and nobody can be asked in this run',
    text: 'Not run: needs approval, and nobody can be asked in this run.',
  },
  // Characterization tests pin wording that is not specified verbatim.
  { reason: 'session canceled', text: 'Not run: the session was cancelled, which auto-denied this pending approval request.' },
  { reason: 'restart', text: 'Not run: the gateway was shutting down when the approval request was cancelled.' },
  { reason: 'batch_short_circuit', text: 'Not run: a prior call in the same batch was denied or canceled.' },
  { reason: 'internal_error', text: 'Not run: an internal error prevented the approval request from being processed.' },
  { reason: 'no_approver_configured', text: 'Not run: no approval mechanism is configured on this gateway.' },
  { reason: 'missing_turn_id', text: 'Not run: an internal error (missing turn id) prevented the approval request from being processed.' },
  { reason: 'policy_denied', text: 'Not run: tool execution was denied by policy.' },
]

const UNKNOWN_REASON = 'unclassified_reason_2310'
const UNKNOWN_REFUSAL_TEXT = 'Not run: the tool call was refused (reason: unclassified_reason_2310). Treat this as permanent; do not retry — stop and report the blocker.'
// Characterization test for the short screen sentence; the raw fallback is not for display.
const UNKNOWN_SCREEN_TEXT = 'Not run: the picture request was refused.'
const REFUSAL_CASES = [
  ...DENIAL_ROWS.map(({ reason, text }, index) => ({
    id: `table-${index}`,
    label: reason || '(empty reason)',
    reason,
    resultText: text,
    expectedText: text,
  })),
  {
    id: 'unknown-reason',
    label: 'unknown reason fallback',
    reason: UNKNOWN_REASON,
    resultText: UNKNOWN_REFUSAL_TEXT,
    expectedText: UNKNOWN_SCREEN_TEXT,
  },
]

const STOPPED_TEXT = 'Stopped. The picture may still be charged. If it was finished and saved, it is in the folder "images".'
const UNREADABLE_TEXT = "I couldn't read the picture result."

function savedEnvelope(reason: string, text: string): Record<string, unknown> {
  return { error: true, text, reason, permanent: true }
}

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

function streamingTurn(): ChatMessage[] {
  return [
    { id: USER_ID, role: 'user', content: 'Make a picture', timestamp: NOW(), status: 'done' },
    {
      id: ASSISTANT_ID,
      role: 'assistant',
      content: '',
      timestamp: NOW(),
      status: 'streaming',
      isStreaming: true,
      agentId: 'agent-1',
      turnId: TURN,
    },
  ]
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

async function mount(): Promise<void> {
  await act(async () => {
    render(
      <Providers>
        <ChatScreen />
      </Providers>,
    )
  })
}

async function withVirtualizerMetrics(fn: () => Promise<void>): Promise<void> {
  const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')
  const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, get: () => 800 })
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 800 })
  try {
    await fn()
  } finally {
    if (height) Object.defineProperty(HTMLElement.prototype, 'offsetHeight', height)
    if (width) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', width)
  }
}

function startFrame(callId: string): ToolCallStartFrame {
  return {
    type: 'tool_call_start',
    session_id: SID,
    tool: 'create_image',
    call_id: callId,
    params: { prompt: 'a red boat at sunrise' },
    agent_id: 'agent-1',
  }
}

function resultFrame(callId: string, result: unknown, status: ToolCallResultFrame['status']): ToolCallResultFrame {
  return {
    type: 'tool_call_result',
    session_id: SID,
    tool: 'create_image',
    call_id: callId,
    result,
    status,
    agent_id: 'agent-1',
  }
}

function sendFrames(frames: Array<ToolCallStartFrame | ToolCallResultFrame | DoneFrame>): void {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function savedEntries(callId: string, status: 'denied' | 'error', result: NonNullable<ToolCall['result']>) {
  return [
    entry(1, { id: USER_ID, role: 'user', content: 'Make a picture', agent_id: 'agent-1' }),
    entry(2, {
      id: ASSISTANT_ID,
      role: 'assistant',
      agent_id: 'agent-1',
      turn_id: TURN,
      type: 'tool_call',
      content: '',
      tool_calls: [{
        id: callId,
        tool: 'create_image',
        status,
        content_state: 'full',
        parameters: { prompt: 'a red boat at sunrise' },
        result,
      }],
    }),
  ]
}

async function restReopen(callId: string, reason: string, text: string): Promise<void> {
  const selected = page(savedEntries(callId, 'denied', savedEnvelope(reason, text)), {
    sessionId: SID,
    rows: 2,
    info: { limit: 20, min_rows: 1 },
  })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname === `/api/v1/sessions/${SID}/messages`) {
      return new Response(JSON.stringify(selected), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
    return new Response('{}', { status: 404 })
  }))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(SID, { limit: 20, min_rows: 1 })
  })
}

function wsReopen(callId: string, reason: string, text: string): void {
  const connection = new WsConnection({ onConnected() {}, onDisconnected() {}, onError() {} })
  vi.spyOn(connection, 'send').mockReturnValue(true)
  useConnectionStore.setState({ connection, isConnected: true })
  act(() => {
    useSessionStore.getState().attachToSession(SID, 'chat', 'denied-ta', 'agent-1')
  })
  const sources = savedEntries(callId, 'error', savedEnvelope(reason, text))
  const selected = page(sources, { sessionId: SID, rows: 2, info: { limit: 20, min_rows: 1 } })
  const origin = (e: (typeof sources)[number]) => {
    if (!e.history_position) throw new Error('The saved entry must have a history position.')
    return {
      position: e.history_position,
      entry_id: e.id,
      ...(e.turn_id ? { turn_id: e.turn_id } : {}),
    }
  }
  const [u, a] = sources
  const call = a?.tool_calls?.[0]
  if (u?.content === undefined || !a || !call) throw new Error('Replay requires the saved user text and refused call.')
  const frames: ServerFrame[] = [
    { ...snapshot(selected), seq: 100, boot_id: 'denied-ta-boot' },
    {
      type: 'session_state',
      session_id: SID,
      user_id: 'denied-ta-user',
      pending_approvals: [],
      emitted_at: '2026-12-28T10:00:00Z',
      history_state: { status: 'available' },
    },
    {
      type: 'replay_message',
      session_id: SID,
      id: u.id,
      role: 'user',
      content: u.content,
      timestamp: u.timestamp,
      agent_id: 'agent-1',
      history_origin: origin(u),
    },
    {
      type: 'tool_call_start',
      session_id: SID,
      call_id: call.id,
      tool: call.tool,
      params: call.parameters ?? {},
      agent_id: 'agent-1',
      history_origin: origin(a),
    },
    {
      type: 'tool_call_result',
      session_id: SID,
      call_id: call.id,
      tool: call.tool,
      status: 'error',
      result: call.result ?? null,
      agent_id: 'agent-1',
      history_origin: origin(a),
    },
    { type: 'done', session_id: SID },
    { type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: 'denied-ta-boot', mode: 'snapshot' },
  ]
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function lines(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-line"]'))
}

function onlyOutcomeLine(message = 'exactly one picture outcome line'): HTMLElement {
  const shown = lines()
  expect(shown, message).toHaveLength(1)
  const [line] = shown
  if (!line) throw new Error(message)
  return line
}

function expectPlainRefusal(text: string, live: boolean): void {
  const line = onlyOutcomeLine('exactly one outcome line for the refused call')
  const sentence = within(line).getByText(text, { exact: true })
  expect(sentence, 'the refusal sentence is shown').toBeVisible()
  expect(sentence.textContent, 'the visible line holds exactly the refusal sentence').toBe(text)
  // #2310: announce a live outcome once, without speaking it again on reload.
  const announcement = screen.getByTestId('create-image-announcement')
  expect(announcement).toHaveClass('sr-only')
  expect(announcement).toHaveAttribute('role', 'status')
  expect(announcement).toHaveAttribute('aria-live', 'polite')
  const matches = screen.getAllByText(text, { exact: true })
  expect(matches.filter(node => !announcement.contains(node)), 'one refusal outside the screen-reader announcement').toEqual([sentence])
  expect(matches.filter(node => announcement.contains(node)), 'one live announcement, none on reload').toHaveLength(live ? 1 : 0)
  expect(line.querySelectorAll('button, a[href]'), 'a refusal has no action control').toHaveLength(0)
  expect(document.querySelector('[data-testid="create-image-frame"]'), 'no waiting frame for a call that never ran').toBeNull()
  expect(document.querySelector('[data-testid="create-image-picture"]'), 'no picture for a call that never ran').toBeNull()
  const body = document.body.textContent ?? ''
  expect(body, 'no charge wording for a request that was never sent').not.toMatch(/\bcharged?\b/i)
  expect(body, 'no saved-picture wording for a request that never ran').not.toMatch(/finished and saved|folder "images"/i)
  expect(body, 'never the unreadable-result fallback').not.toContain(UNREADABLE_TEXT)
}

beforeEach(() => {
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setDetailLevel('normal')
  act(() => {
    useChatStore.getState().resetSession()
  })
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

it('the server refusal table has exactly the pinned reasons and sentences', () => {
  const source = stripGoComments(readFileSync(DENIAL_SOURCE_PATH, 'utf8'))
  const actual = parseDenialTable(source)
  const entries = (rows: Array<Pick<DenialRow, 'reason' | 'text'>>) => rows
    .map(({ reason, text }) => [reason, text] as const)
    .sort(([a], [b]) => a.localeCompare(b))
  expect(entries(actual), 'every server reason and its exact sentence is pinned').toEqual(entries(DENIAL_ROWS))
  expect(actual.length, 'denialTable rows found in Go source').toBeGreaterThanOrEqual(13)
  expect(actual.filter(row => row.reason !== '').length, 'non-empty denialTable rows found in Go source').toBeGreaterThanOrEqual(13)
  const sentences = actual.map(row => row.text)
  expect(new Set(sentences).size, 'every table row has a distinct TranscriptText sentence').toBe(sentences.length)
  for (const row of actual) {
    expect(row.text, `row ${row.label} keeps the reader-facing "Not run: " form`).toMatch(/^Not run: /)
  }
  expect(actual.map(row => row.reason), 'the unknown reason is not a classified reason').not.toContain(UNKNOWN_REASON)
  const unknownText = parseUnknownReasonText(source)(UNKNOWN_REASON)
  expect(unknownText, 'the raw fallback keeps its pinned sentence').toBe(UNKNOWN_REFUSAL_TEXT)
  expect(unknownText, 'the raw fallback starts with "Not run: "').toMatch(/^Not run: /)
  expect(unknownText, 'the raw fallback includes the unknown reason').toContain(`(reason: ${UNKNOWN_REASON})`)
})

function expectRefusalForCase(reason: string, expectedText: string, live: boolean): void {
  expectPlainRefusal(expectedText, live)
  if (reason === UNKNOWN_REASON) {
    const body = document.body.textContent ?? ''
    expect(body, 'the unknown refusal does not expose the internal reason').not.toContain(UNKNOWN_REASON)
    expect(body, 'the unknown refusal does not expose instructions for the agent').not.toContain('Treat this as permanent; do not retry')
  }
}

describe('#2310 refused create_image approval shows the plain refusal once, live and reloaded', () => {
  describe.each(REFUSAL_CASES)('$label', ({ id, reason, resultText, expectedText }) => {
    it('live shows the refusal once without charge or saved-picture wording or an action', async () => {
      const callId = `call-denied-live-${id}`
      seedSession(streamingTurn(), true)
      await withVirtualizerMetrics(async () => {
        await mount()
        sendFrames([
          startFrame(callId),
          resultFrame(callId, resultText, 'error'),
        ])
        const line = await screen.findByTestId('create-image-line')
        await within(line).findByText(expectedText, { exact: true })
        expectRefusalForCase(reason, expectedText, true)
      })
    })

    it('REST reload shows the refusal once without charge or saved-picture wording or an action', async () => {
      const callId = `call-denied-rest-${id}`
      seedSession([], false)
      await withVirtualizerMetrics(async () => {
        await mount()
        await restReopen(callId, reason, resultText)
        const line = await screen.findByTestId('create-image-line')
        await within(line).findByText(expectedText, { exact: true })
        expectRefusalForCase(reason, expectedText, false)
      })
    })

    it('replay reload shows the refusal once without charge or saved-picture wording or an action', async () => {
      const callId = `call-denied-replay-${id}`
      seedSession([], false)
      await withVirtualizerMetrics(async () => {
        await mount()
        wsReopen(callId, reason, resultText)
        const line = await screen.findByTestId('create-image-line')
        await within(line).findByText(expectedText, { exact: true })
        expectRefusalForCase(reason, expectedText, false)
      })
    })
  })

  it('control: Stop while the picture is being made still says it may be charged', async () => {
    const callId = 'call-stopped-while-making'
    seedSession(streamingTurn(), true)
    await withVirtualizerMetrics(async () => {
      await mount()
      sendFrames([
        startFrame(callId),
        resultFrame(callId, null, 'cancelled'),
      ])
      const visibleLine = await screen.findByTestId('create-image-line')
      await within(visibleLine).findByText(STOPPED_TEXT, { exact: true })
      const line = onlyOutcomeLine()
      expect(within(line).getByText(STOPPED_TEXT, { exact: true })).toBeVisible()
      expect(line.textContent ?? '').toContain('may still be charged')
      expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
    })
  })

  it('control: a broken picture result still shows "I couldn\'t read the picture result."', async () => {
    const callId = 'call-broken-picture-result'
    seedSession(streamingTurn(), true)
    await withVirtualizerMetrics(async () => {
      await mount()
      sendFrames([
        startFrame(callId),
        resultFrame(callId, '{"truncated":', 'error'),
      ])
      const visibleLine = await screen.findByTestId('create-image-line')
      await within(visibleLine).findByText(UNREADABLE_TEXT, { exact: true })
      const line = onlyOutcomeLine()
      expect(within(line).getByText(UNREADABLE_TEXT, { exact: true })).toBeVisible()
      expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
    })
  })

  it('control: "Not run" in the middle of a result is not a refusal sentence', async () => {
    const callId = 'call-mid-sentence-not-run'
    const resultText = 'The queue log says the job did Not run during this attempt.'
    seedSession(streamingTurn(), true)
    await withVirtualizerMetrics(async () => {
      await mount()
      sendFrames([
        startFrame(callId),
        resultFrame(callId, resultText, 'error'),
      ])
      const visibleLine = await screen.findByTestId('create-image-line')
      await within(visibleLine).findByText(UNREADABLE_TEXT, { exact: true })
      const line = onlyOutcomeLine()
      expect(within(line).getByText(UNREADABLE_TEXT, { exact: true })).toBeVisible()
      expect(document.body.textContent ?? '', 'the mid-sentence result is not shown as a refusal').not.toContain(resultText)
      expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
    })
  })
})
