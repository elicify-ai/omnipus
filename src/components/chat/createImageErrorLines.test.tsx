/**
 * #2310 T-36 — the picture error lines and outcome lines in the chat.
 *
 * Oracles (never the implementation):
 *  - docs/internal/specs/create-and-change-images-spec.md, "Error lines"
 *    (both tables, exact texts), S-16, S-17, S-20, S-21, S-22, S-24, S-46,
 *    FR-29, FR-33, FR-34, "Accessibility and Keyboard" (links depend on the
 *    kind only; settings links go to /settings?tab=providers, and
 *    "Choose an image model" also moves to the card image-model).
 *  - Lead answers in /workspace/team-d/notes/lane-d/msg-chat-build.txt:
 *    Q1 A, Q2 A ("Picture ready.", the line itself as the end announcement,
 *    "I couldn't read the picture result." only as the last resort; unknown
 *    kind with a readable reason -> that sentence, no link), Q3 (action
 *    targets ?tab=providers&row=image-model and ?tab=providers).
 *  - Chief Architect's condition: the person sees `reason`, never the JSON,
 *    live and after a reload, also when the chat does not know the kind or
 *    the result.
 *  - Examples of the result text/envelopes: pkg/tools/testdata/
 *    create_image_result_lines.json (step 0).
 *
 * Harness: the real ChatScreen inside the real OmnipusRuntimeProvider (real
 * AssistantUI runtime and tool registry, real stores); only the network edge
 * is doubled (REST helpers, WebSocket transport). Live calls arrive through
 * the store's own handleFrame, built from the generated frame types; saved
 * calls are the cold saved shapes the transcript holds after reopening.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import * as React from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useMessagePartText } from '@assistant-ui/react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage, PositionedToolCall } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import type { DetailLevel } from '@/lib/detail-level'
import { useToolApprovalStore } from '@/store/toolApproval'
import type {
  ImageFailed,
  ServerFrame,
  ToolCallResultFrame,
  ToolCallStartFrame,
} from '@/lib/api/generated/asyncapi-types'
import exampleLines from '../../../pkg/tools/testdata/create_image_result_lines.json'
import { entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'
import { ChatScreen } from './ChatScreen'

// ── browser-edge stand-ins ──────────────────────────────────────────────────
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

// The nav edge: the settings action reaches /settings via router.navigate
// or a Link. Both are the real router API; only the transport-less router is
// doubled so the target can be read without mounting the Settings screen.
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
      if (href.includes('?')) {
        const [path, query] = href.split('?')
        const merged = new URLSearchParams(query)
        for (const [k, v] of Object.entries(search ?? {})) merged.set(k, String(v))
        href = `${path}?${merged.toString()}`
      } else if (search && Object.keys(search).length > 0) {
        href = `${href}?${new URLSearchParams(Object.entries(search).map(([k, v]) => [k, String(v)])).toString()}`
      }
      return <a href={href} {...rest}>{children}</a>
    },
  }
})

// WsLifecycle constructs a real WsConnection on mount — stub the transport.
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

import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'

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
// NOT mocked on purpose: ./tools/GenericToolCall. The generic badge/disclosure
// must be the real one so a regression to it is visible.

const SID = 'sess_create_image_error_lines'
const CALL_PREFIX = 'call-create-image-'

// ── spec oracles ────────────────────────────────────────────────────────────
const SETTINGS_PROVIDERS = { to: '/settings', search: { tab: 'providers' } }
const SETTINGS_IMAGE_MODEL = { to: '/settings', search: { tab: 'providers', row: 'image-model' } }

interface ErrorRow {
  id: string
  kind: ImageFailed['kind']
  reason: string
  action:
    | { name: 'Choose an image model'; target: typeof SETTINGS_IMAGE_MODEL }
    | { name: 'Open provider settings'; target: typeof SETTINGS_PROVIDERS }
    | { name: 'Try again' }
    | null
}

// Exact sentences from the spec "Error lines" table (with concrete values for
// the spec's placeholders: provider OpenRouter/OpenAI/ChatGPT, model
// openai/gpt-image-2.6-flare, n = 2, reason fragments).
const REFUSED_PICTURE: ErrorRow = {
  id: 'refused', kind: 'refused',
  reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
  action: null,
}
const ERROR_ROWS: ErrorRow[] = [
  { id: 'not-set-up-none', kind: 'not_set_up', reason: "I can't make pictures yet: no image model is chosen.", action: { name: 'Choose an image model', target: SETTINGS_IMAGE_MODEL } },
  { id: 'not-set-up-removed', kind: 'not_set_up', reason: "I can't make pictures with OpenRouter: it is no longer connected.", action: { name: 'Choose an image model', target: SETTINGS_IMAGE_MODEL } },
  { id: 'not-set-up-own-address', kind: 'not_set_up', reason: "I can't make pictures with OpenRouter: it uses its own address, and pictures only work with the original one.", action: { name: 'Choose an image model', target: SETTINGS_IMAGE_MODEL } },
  { id: 'not-set-up-create-only', kind: 'not_set_up', reason: 'openai/gpt-image-2.6-flare can only create pictures, not change them. Choose another image model.', action: { name: 'Choose an image model', target: SETTINGS_IMAGE_MODEL } },
  { id: 'sign-in-chatgpt', kind: 'sign_in_again', reason: "Your ChatGPT sign-in has ended, so I can't make pictures. Sign in again.", action: { name: 'Open provider settings', target: SETTINGS_PROVIDERS } },
  { id: 'sign-in-signed-out', kind: 'sign_in_again', reason: 'OpenAI is signed out in Omnipus, so no picture was made. Sign in or enter the key again.', action: { name: 'Open provider settings', target: SETTINGS_PROVIDERS } },
  { id: 'sign-in-key-rejected', kind: 'sign_in_again', reason: "OpenAI did not accept the saved key, so I can't make pictures. Enter a new key.", action: { name: 'Open provider settings', target: SETTINGS_PROVIDERS } },
  { id: 'no-credit', kind: 'no_credit', reason: 'OpenRouter says your account is out of credit. Top it up, or choose another image model.', action: { name: 'Choose an image model', target: SETTINGS_IMAGE_MODEL } },
  { id: 'plan-used-up', kind: 'plan_used_up', reason: 'Your OpenAI plan has no pictures left for now. Wait, or choose another image model.', action: { name: 'Choose an image model', target: SETTINGS_IMAGE_MODEL } },
  REFUSED_PICTURE,
  { id: 'dropped-not-reached', kind: 'connection_dropped', reason: "I can't reach OpenRouter, so no picture was made. Check your network or proxy.", action: { name: 'Try again' } },
  { id: 'dropped-mid', kind: 'connection_dropped', reason: "The connection to OpenRouter dropped before the picture arrived. It may have been charged, so I didn't try again.", action: { name: 'Try again' } },
  { id: 'dropped-timeout', kind: 'connection_dropped', reason: "The complete picture from OpenRouter did not arrive within 11 minutes. It may have been charged, so I didn't try again.", action: { name: 'Try again' } },
  { id: 'other-too-many', kind: 'other', reason: 'OpenRouter is getting too many requests right now. Wait a moment, then ask again.', action: null },
  { id: 'other-provider-error', kind: 'other', reason: "OpenRouter answered with an error. The picture may have been charged, so I didn't try again.", action: null },
  { id: 'other-no-picture', kind: 'other', reason: "OpenRouter did not send a usable picture. It may have been charged, so I didn't try again.", action: null },
  { id: 'other-folder-check', kind: 'other', reason: "I can't save files in this folder, so I didn't ask for a picture. Check that the folder can be written to.", action: null },
  { id: 'other-starting-single', kind: 'other', reason: "I can't use the starting picture: the file can't be opened.", action: null },
  { id: 'other-starting-nth', kind: 'other', reason: "I can't use starting picture 2: it is not a PNG, JPEG or WebP picture.", action: null },
  { id: 'other-starting-several', kind: 'other', reason: "I can't use the starting pictures: at most 4 are possible.", action: null },
  { id: 'other-not-saved', kind: 'other', reason: "The picture was made and may be charged, but I couldn't save it.", action: null },
]

const STOPPED_TEXT =
  'Stopped. The picture may still be charged. If it was finished and saved, it is in the folder "images".'
const SAVED_NOT_SHOWN_PATH = 'images/red-boat.png'
const SAVED_NOT_SHOWN_TEXT =
  `The picture is saved as ${SAVED_NOT_SHOWN_PATH}, but it isn't shown here, for example because you pressed Stop. It may be charged.`
const SAVED_AS_TYPE = 'JPEG'
const SAVED_AS_FILE = 'red-boat.jpg'
const SAVED_AS_TEXT = `The provider sent a ${SAVED_AS_TYPE}, so I saved it as ${SAVED_AS_FILE}.`
const UNRECOGNIZED_TEXT = "I couldn't read the picture result."
const AGENT_MESSAGE_MARKER = 'AGENT_ONLY_INSTRUCTION_MARKER'
const PROVIDER_TEXT_MARKER = 'PROVIDER_RAW_ERROR_MARKER'

// ── fixtures, typed by the generated contract ───────────────────────────────
function imageFailed(row: ErrorRow): ImageFailed {
  return {
    error: 'image_failed',
    kind: row.kind,
    reason: row.reason,
    message: `${AGENT_MESSAGE_MARKER} Do not try again unless the user asks.`,
    tool: 'create_image',
  }
}

function savedEnvelope(line: unknown, extraText = ''): { text: string } {
  return { text: `${JSON.stringify(line)}\nSaved as ${SAVED_NOT_SHOWN_PATH}.${extraText}` }
}

function savedFailedEnvelope(failure: unknown): { error: true; text: string } {
  return { error: true, text: JSON.stringify(failure) }
}

function savedCreateImageLine(overrides: Record<string, unknown> = {}) {
  return {
    path: SAVED_NOT_SHOWN_PATH,
    shown: false,
    library_ref: { path: SAVED_NOT_SHOWN_PATH, workspace_id: 'ws-1' },
    ...overrides,
  }
}

// ── state seeding / frames ──────────────────────────────────────────────────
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

const NOW = () => new Date().toISOString()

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

function streamingTurn(): ChatMessage[] {
  return [
    { id: `${SID}_user`, role: 'user', content: 'Make a picture for me', timestamp: NOW(), status: 'done' },
    {
      id: `${SID}_assistant`,
      role: 'assistant',
      content: '',
      timestamp: NOW(),
      status: 'streaming',
      isStreaming: true,
      agentId: 'agent-1',
      turnId: 'turn-create-image',
    },
  ]
}

function savedCall(callId: string, result: unknown, status: PositionedToolCall['status']): PositionedToolCall {
  return {
    id: callId,
    tool: 'create_image',
    params: { prompt: 'a small red boat at sunrise' },
    status,
    result,
  } as PositionedToolCall
}

function savedCallsMessage(calls: PositionedToolCall[], media?: ChatMessage['media']): ChatMessage {
  return {
    id: `${SID}_assistant`,
    role: 'assistant',
    content: '',
    timestamp: NOW(),
    status: 'done',
    agentId: 'agent-1',
    ...(media ? { media } : {}),
    tool_calls: calls,
  }
}

function savedCallMessage(callId: string, result: unknown, status: PositionedToolCall['status'], media?: ChatMessage['media']): ChatMessage {
  return savedCallsMessage([savedCall(callId, result, status)], media)
}

function startFrame(callId: string): ToolCallStartFrame {
  return {
    type: 'tool_call_start',
    session_id: SID,
    tool: 'create_image',
    call_id: callId,
    params: { prompt: 'a small red boat at sunrise' },
    agent_id: 'agent-1',
  }
}

function resultFrame(
  callId: string,
  result: unknown,
  status: ToolCallResultFrame['status'],
): ToolCallResultFrame {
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

function sendFrames(frames: ServerFrame[]): void {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

function settleTurn(): void {
  expect(useChatStore.getState().sessionsById[SID]?.isStreaming, 'the reply is still live before completion').toBe(true)
  sendFrames([{ type: 'done', session_id: SID, turn_id: 'turn-create-image' }])
  expect(useChatStore.getState().sessionsById[SID]?.isStreaming, 'the done frame completed the reply').toBe(false)
}

async function mount() {
  let view!: ReturnType<typeof render>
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

// ── selectors (names from the lane names document) ──────────────────────────
function lineOf(callId: string): HTMLElement | null {
  const lines = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-line"]'))
  return lines.find((line) => line.getAttribute('data-image-call-id') === callId) ??
    document.querySelector<HTMLElement>(`[data-image-call-id="${callId}"] [data-testid="create-image-line"]`)
}

function findAction(line: HTMLElement, name: string): HTMLElement {
  const byLink = within(line).queryByRole('link', { name })
  const byButton = within(line).queryByRole('button', { name })
  const control = byLink ?? byButton
  expect(control, `action "${name}" with its exact accessible name`).not.toBeNull()
  return control as HTMLElement
}

function settingsLinkTarget(control: HTMLElement): URL {
  const href = new URL(control.getAttribute('href') ?? '', 'http://localhost')
  expect(href.hash, 'the settings link stays inside the hash router').toMatch(/^#\//)
  return new URL(href.hash.slice(1), href.origin)
}

function expectActionTarget(line: HTMLElement, name: string, expected: { to: string; search: Record<string, string> }): void {
  const control = findAction(line, name)
  if (control.tagName === 'A') {
    const url = settingsLinkTarget(control)
    expect(url.pathname, `"${name}" target path`).toBe(expected.to)
    for (const [key, value] of Object.entries(expected.search)) {
      expect(url.searchParams.get(key), `"${name}" query ${key}`).toBe(value)
    }
    return
  }
  navigateMock.mockClear()
  act(() => { control.click() })
  const call = navigateMock.mock.calls.find(([options]) => options && options.to === expected.to)
  expect(call, `"${name}" navigates to ${expected.to}`).toBeDefined()
  const search = (call?.[0] as { search?: Record<string, unknown> }).search ?? {}
  expect(search, `"${name}" search`).toMatchObject(expected.search)
}

function expectNoAction(line: HTMLElement): void {
  expect(within(line).queryAllByRole('button'), 'no button on a line whose kind has no action').toHaveLength(0)
  expect(within(line).queryAllByRole('link'), 'no link on a line whose kind has no action').toHaveLength(0)
}

function expectNoRawText(markers: string[]): void {
  const text = document.body.textContent ?? ''
  expect(text, 'no agent instruction (`message`) is shown').not.toContain(AGENT_MESSAGE_MARKER)
  expect(text, 'no provider error text is shown').not.toContain(PROVIDER_TEXT_MARKER)
  for (const marker of markers) {
    expect(text, `raw payload marker "${marker}" is never shown`).not.toContain(marker)
  }
  expect(text, 'no image_failed JSON is shown').not.toContain('"image_failed"')
  expect(text, 'no error key JSON is shown').not.toContain('"error"')
}

function checkFailureRows(callIdOf: (id: string) => string): string[] {
  const failures: string[] = []
  for (const row of ERROR_ROWS) {
    const callId = callIdOf(row.id)
    const line = lineOf(callId)
    if (!line) {
      failures.push(`${row.id}: no create-image-line rendered`)
      continue
    }
    if (line.getAttribute('data-image-line') !== 'failure') {
      failures.push(`${row.id}: data-image-line=${line.getAttribute('data-image-line')}, expected failure`)
    }
    const lineText = (line.textContent ?? '').replace(/\s+/g, ' ').trim()
    if (!lineText.includes(row.reason)) {
      failures.push(`${row.id}: line text "${lineText}" does not contain reason "${row.reason}"`)
    }
    if (row.action?.name === 'Try again') {
      try {
        findAction(line, 'Try again')
      } catch {
        failures.push(`${row.id}: missing "Try again" action`)
      }
    } else if (row.action) {
      try {
        expectActionTarget(line, row.action.name, row.action.target)
      } catch (error) {
        failures.push(`${row.id}: ${error instanceof Error ? error.message : String(error)}`)
      }
      try {
        if (within(line).queryByRole('button', { name: 'Try again' })) {
          failures.push(`${row.id}: unexpected "Try again" action for kind ${row.kind}`)
        }
      } catch {
        // no control list expected
      }
    } else {
      const controls = within(line).queryAllByRole('button').length + within(line).queryAllByRole('link').length
      if (controls !== 0) failures.push(`${row.id}: expected no action, found ${controls} control(s)`)
    }
  }
  return failures
}

// ── lifecycle ───────────────────────────────────────────────────────────────
beforeEach(() => {
  navigateMock.mockReset()
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setDetailLevel('normal')
  act(() => { useChatStore.getState().resetSession() })
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

const DETAIL_OUTCOMES = [
  { kind: 'failure', status: 'error', text: REFUSED_PICTURE.reason, live: imageFailed(REFUSED_PICTURE), saved: savedFailedEnvelope(imageFailed(REFUSED_PICTURE)) },
  // A cancelled call without admitted output has a null live result but no REST result member.
  { kind: 'stopped', status: 'cancelled', text: STOPPED_TEXT, live: null, saved: undefined },
] as const

async function reopenPictureHistory(callId: string, outcome: typeof DETAIL_OUTCOMES[number]) {
  const saved = page([
    entry(1, { id: 'saved-picture-request', content: 'Make a picture for me', agent_id: 'agent-1' }),
    entry(2, {
      id: 'saved-picture-call', type: 'tool_call', role: 'assistant', agent_id: 'agent-1',
      turn_id: 'turn-create-image', content: '', tool_calls: [{
        id: callId, tool: 'create_image', status: outcome.status, content_state: 'full',
        parameters: startFrame(callId).params,
        ...(outcome.saved === undefined ? {} : { result: outcome.saved }),
      }],
    }),
  ], { sessionId: SID, rows: 2 })
  expectValidPage(saved, [pos(1), pos(2)], 2)
  const savedPath = `/api/v1/sessions/${SID}/messages`
  const reads: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== savedPath) return new Response('{}', { status: 404 })
    reads.push(url.pathname)
    return new Response(JSON.stringify(saved), { headers: { 'Content-Type': 'application/json' } })
  }))
  act(() => useChatStore.setState(useChatStore.getInitialState(), true))
  expect(useChatStore.getState().sessionsById[SID], 'reload starts without the live session bucket').toBeUndefined()
  expect(useChatStore.getState().messages, 'reload starts without live messages').toEqual([])
  await act(async () => { await useChatStore.getState().loadLatestHistory(SID) })
  expect(reads, 'reload requested the saved session exactly once').toEqual([savedPath])
  expect(useChatStore.getState().sessionsById[SID]?.history.readerPositions, 'the store applied both saved occurrences').toEqual([pos(1), pos(2)])
}

async function expectPictureSentence(callId: string, outcome: typeof DETAIL_OUTCOMES[number], phase: string) {
  await waitFor(() => {
    const line = lineOf(callId)
    expect(line, `${phase}: missing picture ${outcome.kind} sentence`).not.toBeNull()
    if (!line) throw new Error(`Missing picture outcome for ${callId}`)
    expect(line).toHaveAttribute('data-image-line', outcome.kind)
    expect(within(line).getByText(outcome.text, { exact: true })).toBeVisible()
  })
  expect(screen.queryByTestId('create-image-frame'), `${phase}: no waiting frame survives the result`).toBeNull()
}

describe.each(['normal', 'verbose', 'debug'] as const)('picture detail at %s', (level) => {
  for (const outcome of DETAIL_OUTCOMES) {
    for (const phase of ['live', 'reloaded'] as const) {
      it(`${outcome.kind} sentence: ${phase}`, async () => {
        await withVirtualizerMetrics(async () => {
          useChatPreferencesStore.getState().setDetailLevel(level)
          seedSession(streamingTurn(), true)
          const live = await mount()
          const callId = `${CALL_PREFIX}detail-${outcome.kind}`
          sendFrames([startFrame(callId), resultFrame(callId, outcome.live, outcome.status)])
          expect(useChatPreferencesStore.getState().detailLevel).toBe(level)
          if (phase === 'live') await expectPictureSentence(callId, outcome, 'live')
          settleTurn()
          if (phase === 'live') {
            await expectPictureSentence(callId, outcome, 'after the reply ends')
          } else {
            live.unmount()
            await reopenPictureHistory(callId, outcome)
            await mount()
            expect(useChatPreferencesStore.getState().detailLevel).toBe(level)
            await expectPictureSentence(callId, outcome, 'reloaded')
          }
        })
      })
    }
  }
})

describe('#2310 T-36 — picture error lines and outcome lines', () => {
  it('T-36 live: every "Error lines" row shows its exact reason and kind-only action', async () => {
    await withVirtualizerMetrics(async () => {
      seedSession(streamingTurn(), true)
      await mount()
      const frames: ServerFrame[] = []
      for (const row of ERROR_ROWS) {
        const callId = `${CALL_PREFIX}${row.id}`
        frames.push(startFrame(callId), resultFrame(callId, imageFailed(row), 'error'))
      }
      sendFrames(frames)
      await waitFor(() => expect(lineOf(`${CALL_PREFIX}not-set-up-none`), 'first live failure line is drawn').not.toBeNull())
      const assertFailureLines = (phase: string) => {
        const failures = checkFailureRows((id) => `${CALL_PREFIX}${id}`)
        expect(failures, `${phase}: ${failures.join('\n')}`).toEqual([])
        expectNoRawText([])
      }
      assertFailureLines('while streaming')
      settleTurn()
      assertFailureLines('after the reply ends')
    })
  })

  it('T-36 live: cancelled, saved-not-shown (with/without library_ref) and saved-as lines use their own exact text', async () => {
    await withVirtualizerMetrics(async () => {
      seedSession(streamingTurn(), true)
      await mount()
      const stoppedId = `${CALL_PREFIX}stopped`
      const notShownLibId = `${CALL_PREFIX}saved-not-shown-lib`
      const notShownNoLibId = `${CALL_PREFIX}saved-not-shown-nolib`
      const savedAsId = `${CALL_PREFIX}saved-as`
      const frameList: ServerFrame[] = [
        startFrame(stoppedId),
        resultFrame(stoppedId, null, 'cancelled'),
        startFrame(notShownLibId),
        resultFrame(notShownLibId, `${JSON.stringify(savedCreateImageLine())}\nSaved as ${SAVED_NOT_SHOWN_PATH}.`, 'success'),
        startFrame(notShownNoLibId),
        resultFrame(notShownNoLibId, `${JSON.stringify(savedCreateImageLine({ library_ref: undefined }))}\nSaved as ${SAVED_NOT_SHOWN_PATH}.`, 'success'),
        startFrame(savedAsId),
        resultFrame(savedAsId, `${JSON.stringify({ path: `images/${SAVED_AS_FILE}`, shown: true, saved_as: SAVED_AS_TYPE, library_ref: { path: `images/${SAVED_AS_FILE}`, workspace_id: 'ws-1' } })}\nSaved as images/${SAVED_AS_FILE}.`, 'success'),
      ]
      sendFrames(frameList)
      await waitFor(() => expect(lineOf(stoppedId), 'stopped line is drawn').not.toBeNull())

      const assertOutcomeLines = (phase: string) => {
        const stopped = lineOf(stoppedId)
        if (!stopped) throw new Error(`${phase}: missing outcome line for ${stoppedId}.`)
        expect(stopped.getAttribute('data-image-line')).toBe('stopped')
        expect((stopped.textContent ?? '').replace(/\s+/g, ' ')).toContain(STOPPED_TEXT)
        expectNoAction(stopped)

        const notShownLib = lineOf(notShownLibId)
        if (!notShownLib) throw new Error(`${phase}: missing outcome line for ${notShownLibId}.`)
        expect(notShownLib.getAttribute('data-image-line')).toBe('saved-not-shown')
        expect((notShownLib.textContent ?? '').replace(/\s+/g, ' ')).toContain(SAVED_NOT_SHOWN_TEXT)
        findAction(notShownLib, 'Open in Library')

        const notShownNoLib = lineOf(notShownNoLibId)
        if (!notShownNoLib) throw new Error(`${phase}: missing outcome line for ${notShownNoLibId}.`)
        expect(notShownNoLib.getAttribute('data-image-line')).toBe('saved-not-shown')
        expect((notShownNoLib.textContent ?? '').replace(/\s+/g, ' ')).toContain(SAVED_NOT_SHOWN_TEXT)
        expect(within(notShownNoLib).queryByRole('link', { name: 'Open in Library' }), 'no library link without library_ref').toBeNull()
        expect(within(notShownNoLib).queryByRole('button', { name: 'Open in Library' }), 'no library button without library_ref').toBeNull()

        const savedAs = lineOf(savedAsId)
        if (!savedAs) throw new Error(`${phase}: missing outcome line for ${savedAsId}.`)
        expect(savedAs.getAttribute('data-image-line')).toBe('saved-as')
        expect((savedAs.textContent ?? '').replace(/\s+/g, ' ')).toContain(SAVED_AS_TEXT)
        expectNoAction(savedAs)
      }
      assertOutcomeLines('while streaming')
      settleTurn()
      assertOutcomeLines('after the reply ends')
    })
  })

  it('T-36 saved (cold): every "Error lines" row renders from the saved envelope exactly as live', async () => {
    const calls: PositionedToolCall[] = []
    for (const row of ERROR_ROWS) {
      calls.push(savedCall(`${CALL_PREFIX}saved-${row.id}`, savedFailedEnvelope(imageFailed(row)), 'error'))
    }
    calls.push(savedCall(`${CALL_PREFIX}saved-stopped`, null, 'cancelled'))
    const messages: ChatMessage[] = [
      { id: `${SID}_user`, role: 'user', content: 'Make a picture for me', timestamp: NOW(), status: 'done' },
      savedCallsMessage(calls),
    ]
    seedSession(messages, false)
    await withVirtualizerMetrics(async () => {
      await mount()
      await waitFor(() => expect(lineOf(`${CALL_PREFIX}saved-not-set-up-none`), 'first saved failure line is drawn').not.toBeNull())
      const failures = checkFailureRows((id) => `${CALL_PREFIX}saved-${id}`)
      expect(failures, failures.join('\n')).toEqual([])
      const stopped = lineOf(`${CALL_PREFIX}saved-stopped`)
      expect(stopped, 'saved cancelled call shows the Stopped line').not.toBeNull()
      expect(stopped!.getAttribute('data-image-line')).toBe('stopped')
      expect((stopped!.textContent ?? '').replace(/\s+/g, ' ')).toContain(STOPPED_TEXT)
      expectNoRawText([])
    })
  })

  it('T-36 S-17: the action follows the kind only, never words inside the reason', async () => {
    const trickyRefused: ErrorRow = {
      id: 'tricky-refused',
      kind: 'refused',
      reason: 'OpenRouter declined this picture because of its content rules. Try again or Choose an image model.',
      action: null,
    }
    const trickyOther: ErrorRow = {
      id: 'tricky-other',
      kind: 'other',
      reason: 'OpenRouter answered with an error. Try again and Choose an image model.',
      action: null,
    }
    seedSession(streamingTurn(), true)
    await mount()
    sendFrames([
      startFrame(`${CALL_PREFIX}${trickyRefused.id}`),
      resultFrame(`${CALL_PREFIX}${trickyRefused.id}`, imageFailed(trickyRefused), 'error'),
      startFrame(`${CALL_PREFIX}${trickyOther.id}`),
      resultFrame(`${CALL_PREFIX}${trickyOther.id}`, imageFailed(trickyOther), 'error'),
    ])
    await waitFor(() => expect(lineOf(`${CALL_PREFIX}${trickyRefused.id}`), 'refused line is drawn').not.toBeNull())
    for (const row of [trickyRefused, trickyOther]) {
      const line = lineOf(`${CALL_PREFIX}${row.id}`)!
      expect(line.getAttribute('data-image-line')).toBe('failure')
      expect((line.textContent ?? '').replace(/\s+/g, ' ')).toContain(row.reason)
      expectNoAction(line)
      expect(within(line).queryByText('Try again'), 'the words inside the reason are not an action').toBeNull()
      expect(within(line).queryByText('Choose an image model'), 'the words inside the reason are not an action').toBeNull()
    }
  })

  it('T-36 settings links: Choose an image model goes to providers#image-model row; Open provider settings to providers', async () => {
    const chooseRow = ERROR_ROWS.find((row) => row.id === 'not-set-up-none')!
    const signInRow = ERROR_ROWS.find((row) => row.id === 'sign-in-chatgpt')!
    seedSession(streamingTurn(), true)
    await mount()
    sendFrames([
      startFrame(`${CALL_PREFIX}${chooseRow.id}`),
      resultFrame(`${CALL_PREFIX}${chooseRow.id}`, imageFailed(chooseRow), 'error'),
      startFrame(`${CALL_PREFIX}${signInRow.id}`),
      resultFrame(`${CALL_PREFIX}${signInRow.id}`, imageFailed(signInRow), 'error'),
    ])
    await waitFor(() => expect(lineOf(`${CALL_PREFIX}${chooseRow.id}`), 'lines are drawn').not.toBeNull())
    expectActionTarget(lineOf(`${CALL_PREFIX}${chooseRow.id}`)!, 'Choose an image model', SETTINGS_IMAGE_MODEL)
    const signInLine = lineOf(`${CALL_PREFIX}${signInRow.id}`)!
    expectActionTarget(signInLine, 'Open provider settings', SETTINGS_PROVIDERS)
    // "Open provider settings" does not jump to the image-model row.
    const control = findAction(signInLine, 'Open provider settings')
    if (control.tagName === 'A') {
      const url = settingsLinkTarget(control)
      expect(url.searchParams.get('row')).toBeNull()
    } else {
      const call = navigateMock.mock.calls.find(([options]) => options && options.to === '/settings')
      expect((call?.[0] as { search?: Record<string, unknown> })?.search?.row).toBeUndefined()
    }
  })

  for (const level of ['normal', 'verbose', 'debug'] as DetailLevel[]) {
    it(`T-36 no raw result, provider text or agent message at detail level "${level}"`, async () => {
      useChatPreferencesStore.getState().setDetailLevel(level)
      seedSession(streamingTurn(), true)
      await mount()
      const row = ERROR_ROWS.find((candidate) => candidate.id === 'other-not-saved')!
      const callId = `${CALL_PREFIX}level-${level}`
      sendFrames([startFrame(callId), resultFrame(callId, imageFailed(row), 'error')])
      await waitFor(() => expect(lineOf(callId), 'the failure line is drawn').not.toBeNull())
      const line = lineOf(callId)!
      expect((line.textContent ?? '').replace(/\s+/g, ' ')).toContain(row.reason)
      expectNoRawText(['"kind"', '"reason"', '"tool"', '"message"'])
      expect(screen.queryByTestId('tool-call-badge'), `no generic tool disclosure at ${level}`).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line'), `no compact generic line at ${level}`).toBeNull()
      // Control: the same call's line IS what the screen drew, so the absence
      // assertions above are measured at the same place.
      expect(document.body.textContent, 'control: the error line is visible').toContain(row.reason)
    })
  }

  it('T-36 Chief Architect condition: unknown kind with a readable reason shows that exact sentence and no link (live and saved)', async () => {
    const unknownKind = {
      error: 'image_failed',
      kind: 'some_future_kind',
      reason: 'A readable sentence from the server.',
      message: `${AGENT_MESSAGE_MARKER} do not repeat`,
      tool: 'create_image',
    }
    // Live
    seedSession(streamingTurn(), true)
    await mount()
    const liveId = `${CALL_PREFIX}unknown-kind-live`
    sendFrames([startFrame(liveId), resultFrame(liveId, unknownKind as unknown, 'error')])
    await waitFor(() => expect(lineOf(liveId), 'unknown-kind line is drawn live').not.toBeNull())
    const liveLine = lineOf(liveId)!
    expect((liveLine.textContent ?? '').replace(/\s+/g, ' ')).toContain(unknownKind.reason)
    expectNoAction(liveLine)
    expectNoRawText(['some_future_kind'])

    // Saved (cold envelope)
    act(() => { useChatStore.getState().resetSession() })
    const savedId = `${CALL_PREFIX}unknown-kind-saved`
    seedSession([
      { id: `${SID}_user`, role: 'user', content: 'Make a picture for me', timestamp: NOW(), status: 'done' },
      savedCallMessage(savedId, savedFailedEnvelope(unknownKind), 'error'),
    ], false)
    await withVirtualizerMetrics(async () => {
      await mount()
      await waitFor(() => expect(lineOf(savedId), 'unknown-kind line is drawn after reopening').not.toBeNull())
      const savedLine = lineOf(savedId)!
      expect((savedLine.textContent ?? '').replace(/\s+/g, ' ')).toContain(unknownKind.reason)
      expectNoAction(savedLine)
      expectNoRawText(['some_future_kind'])
    })
  })

  it('T-36 Chief Architect condition: an unknown result shows the last-resort sentence, never its payload or message', async () => {
    const unknownResult = {
      unexpected: 'shape',
      payload_marker: PROVIDER_TEXT_MARKER,
      message: AGENT_MESSAGE_MARKER,
    }
    seedSession(streamingTurn(), true)
    await mount()
    const callId = `${CALL_PREFIX}unknown-result`
    sendFrames([startFrame(callId), resultFrame(callId, unknownResult, 'error')])
    await waitFor(() => expect(lineOf(callId), 'unrecognized-result line is drawn').not.toBeNull())
    const line = lineOf(callId)!
    expect(line.getAttribute('data-image-line')).toBe('unrecognized-result')
    expect((line.textContent ?? '').replace(/\s+/g, ' ')).toContain(UNRECOGNIZED_TEXT)
    expectNoAction(line)
    expectNoRawText(['"unexpected"', '"payload_marker"'])
  })

  it('T-36 saved-not-shown is omitted when the chat shows a picture of the call (shown false with matched media)', async () => {
    const callId = `${CALL_PREFIX}shown-false-with-media`
    const media = [{
      type: 'image' as const,
      url: '/api/v1/media/red-boat.png',
      filename: 'red-boat.png',
      contentType: 'image/png',
      toolCallId: callId,
    }]
    seedSession([
      { id: `${SID}_user`, role: 'user', content: 'Make a picture for me', timestamp: NOW(), status: 'done' },
      savedCallMessage(callId, savedEnvelope(savedCreateImageLine({ shown: false })), 'success', media),
    ], false)
    await withVirtualizerMetrics(async () => {
      await mount()
      await waitFor(() => expect(document.body.textContent ?? '', 'picture is drawn').toContain('red-boat.png'))
      const savedNotShown = lineOf(callId)
      if (savedNotShown) {
        expect(savedNotShown.getAttribute('data-image-line'), 'no saved-not-shown line when media matched').not.toBe('saved-not-shown')
      }
    })
  })

  it('T-36 step 0 result text and envelope shapes follow the first valid CreateImageResult line', async () => {
    type ExampleCase = { name: string; result: unknown; line: Record<string, unknown> | null }
    const cases = (exampleLines as { cases: ExampleCase[] }).cases
    const messages: ChatMessage[] = [
      { id: `${SID}_user`, role: 'user', content: 'Make a picture for me', timestamp: NOW(), status: 'done' },
    ]
    const exampleCalls: PositionedToolCall[] = []
    messages.push(savedCallsMessage(exampleCalls))
    const expectations: Array<{ name: string; callId: string; expected: { kind: string; text?: string; action?: string } }> = []
    cases.forEach((example, index) => {
      const callId = `${CALL_PREFIX}example-${index}`
      // Cold saved shape: plain text becomes { text }; the { media, text } example stays as saved.
      const stored = typeof example.result === 'string' ? { text: example.result } : example.result
      exampleCalls.push(savedCall(callId, stored, 'success'))
      if (!example.line) {
        expectations.push({ name: example.name, callId, expected: { kind: 'unrecognized-result', text: UNRECOGNIZED_TEXT } })
      } else if (example.line.saved_as) {
        const path = String(example.line.path)
        const filename = path.split('/').pop() ?? path
        expectations.push({
          name: example.name,
          callId,
          expected: { kind: 'saved-as', text: `The provider sent a ${String(example.line.saved_as)}, so I saved it as ${filename}.` },
        })
      } else if (example.line.shown === false) {
        expectations.push({
          name: example.name,
          callId,
          expected: {
            kind: 'saved-not-shown',
            text: `The picture is saved as ${String(example.line.path)}, but it isn't shown here, for example because you pressed Stop. It may be charged.`,
            ...(example.line.library_ref ? { action: 'Open in Library' } : {}),
          },
        })
      } else {
        // shown true: no outcome line at all (the picture, not a line, is the outcome)
        expectations.push({ name: example.name, callId, expected: { kind: 'none' } })
      }
    })
    seedSession(messages, false)
    await withVirtualizerMetrics(async () => {
      await mount()
      await waitFor(() => expect(document.body.textContent ?? '', 'last-resort line is drawn for the no-line example').toContain(UNRECOGNIZED_TEXT))
      const failures: string[] = []
      for (const item of expectations) {
        const line = lineOf(item.callId)
        if (item.expected.kind === 'none') {
          if (line) failures.push(`${item.name}: expected no outcome line, found ${line.getAttribute('data-image-line')}`)
          continue
        }
        if (!line) {
          failures.push(`${item.name}: no create-image-line rendered`)
          continue
        }
        if (line.getAttribute('data-image-line') !== item.expected.kind) {
          failures.push(`${item.name}: data-image-line=${line.getAttribute('data-image-line')}, expected ${item.expected.kind}`)
        }
        const text = (line.textContent ?? '').replace(/\s+/g, ' ').trim()
        if (item.expected.text && !text.includes(item.expected.text)) {
          failures.push(`${item.name}: text "${text}" does not contain "${item.expected.text}"`)
        }
        if (item.expected.action) {
          try {
            findAction(line, item.expected.action)
          } catch {
            failures.push(`${item.name}: missing "${item.expected.action}" action`)
          }
        }
      }
      expect(failures, failures.join('\n')).toEqual([])
      expectNoRawText(['"library_ref"', '"saved_as"', '"shown"'])
    })
  })
})
