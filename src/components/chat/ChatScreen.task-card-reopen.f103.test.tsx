/**
 * ChatScreen.task-card-reopen.f103.test.tsx — RED tests (Team B, #2084 F1-03).
 *
 * Oracle (read at 39860fff8, never the implementation):
 *  - docs/tasks.md L123 ("What you see in chat"): the chat shows "a short
 *    card instead of the raw tool result, both as it happens and when you
 *    reopen the chat later"; a create without a schedule has the heading
 *    "I created the task".
 *  - docs/tasks.md L133: "Every card for a create, an update, a start or a
 *    delete offers Open tasks, which opens the Tasks panel of the workspace
 *    the task is in, as reported back by the task tool ... This is the same
 *    live and when you reopen the chat later."
 *  - docs/internal/specs/session-core-spec.md L250: the card takes the
 *    workspace for Open tasks "only from the result's workspace_id and
 *    treats a missing or malformed value as no link, never a guess".
 *  - docs/internal/specs/side-panel-shell-spec.md L474 (US-7): the Tasks
 *    panel opens on the workspace chat route with "?panel=tasks".
 *
 * Rows:
 *  - A (F1-03, RED today): the live tool_call_start frame arrived but its
 *    tool_call_result frame never did (connection drop), so the live call
 *    map holds the call as running. The chat is reopened and the SAVED
 *    history holds the settled success. The card must render settled
 *    ("I created the task") with the Open tasks link to the workspace the
 *    RESULT reported — never the generic "Create task Running..." badge,
 *    and never a link to the workspace the call's params named.
 *  - B (F1-03b): NOT WRITTEN, deliberately. A saved call whose replay has
 *    the start but no result has NO tool result, so no workspace is
 *    "reported back by the task tool" (L133); the spec says a missing
 *    workspace value means "no link, never a guess" (L250) — the same rule
 *    L133 states for cards saved by an earlier version, whose result names
 *    no workspace and which "show no links". The oracle therefore does not
 *    require Open tasks on that card, so there is no expectation to test;
 *    the observed heading-without-link conforms on this point.
 *  - C (control, GREEN today): a normally settled live call (start + result
 *    + done) reopened — the same card and link. Proves the fixture and the
 *    store path can produce the expected state at all, so row A's red is
 *    about the stale live map, not about a blind fixture.
 *  - D (F1-04): a person's Deny on delete_task. The oracle (docs/tasks.md
 *    L133) says a refused call "shows a short alert instead of a card", the
 *    alert "names the action and then gives that reason as it was received"
 *    (the action word for delete is "delete"; the reason as received is
 *    "Not run: the approval request was denied."), and — closing sentence —
 *    "This is the same live and when you reopen the chat later." So the SAME
 *    denial alert is asserted live, on the REST reopen and on the replay
 *    reopen, with no task card, no generic badge and no Open tasks link (the
 *    denial result names no workspace). Live, the gateway drops the
 *    tool-exec-skipped event on a Deny, so the thread never settles; the
 *    REST reopen renders a generic "Cancelled" badge — rows D live and
 *    D REST are RED. The replay row already renders the alert and is the
 *    control pinning the one conformant path (GREEN today).
 *
 * Fixture style reused from the F1-03 probe 3 harness (real ChatScreen,
 * real OmnipusRuntimeProvider, real chat store, real TaskToolUI; only the
 * WebSocket transport class, the REST fetch, the router Link and the
 * virtualizer metrics are stubbed).
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act, screen } from '@testing-library/react'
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
  ToolApprovalRequiredFrame,
  ToolCallResultFrame,
  ToolCallStartFrame,
} from '@/lib/api/generated/asyncapi-types'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

// ResizeObserver PRESENT -> the virtualized list: the streaming tail is the
// live AssistantUI row, settled replies are saved history rows.
vi.stubGlobal('ResizeObserver', ResizeObserverStub)
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function () {}
}
if (typeof Element !== 'undefined' && !Element.prototype.scrollTo) {
  Element.prototype.scrollTo = function () {}
  Element.prototype.scrollBy = function () {}
}

// WsLifecycle (inside OmnipusRuntimeProvider) constructs a real WsConnection on
// mount — stub the transport.
vi.mock('@/lib/ws', () => ({
  WsConnection: class {
    connect() {}
    disconnect() {}
    send() {
      return false
    }
  },
  // bound-send.ts subscribes at load. The real export returns an unsubscribe.
  subscribeConnectionEvents: () => () => {},
}))

vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

// The "Open tasks" link needs a router the unit mount does not have, so Link
// renders as an <a> whose href is the route with its params and search folded
// in; the rest is what the screen itself reads from the router.
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const original = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...original,
    useRouter: () => ({ navigate: vi.fn() }),
    useSearch: () => ({}),
    Link: ({ to, params, search, children, ...rest }: {
      to?: unknown
      params?: Record<string, unknown>
      search?: Record<string, unknown>
      children?: React.ReactNode
    } & Record<string, unknown>) => {
      let href = typeof to === 'string' ? to : ''
      for (const [k, v] of Object.entries(params ?? {})) href = href.replace(`$${k}`, String(v))
      const searchEntries = Object.entries(search ?? {}).map(([k, v]) => [k, String(v)] as [string, string])
      const qs = searchEntries.length > 0 ? '?' + new URLSearchParams(searchEntries).toString() : ''
      return (
        <a href={href + qs} {...rest}>
          {children}
        </a>
      )
    },
  }
})

import { emptyHistoryPage, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'
import { entry, page, snapshot } from '../../../tests/chat-history-paging/fixtures'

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
// NOT mocked, on purpose: ./tools/GenericToolCall. The generic badge must be
// the real one so a card that regresses to it is visible.

import { ChatScreen } from './ChatScreen'

const SID = 'sess_f103_reopen_ta'
const CALL_ID = 'call_reopen_ta_1'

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

/**
 * Seeds the active session: a user turn, plus (when streaming) the assistant reply still in flight.
 * Always from the store's own pristine empty session (`emptySessionState()`), never from whatever
 * bucket an earlier test left behind — order must not matter.
 */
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

const NOW = () => new Date().toISOString()

/** A user turn and the assistant reply still streaming — the shape the live row renders. */
function streamingTurn(): ChatMessage[] {
  return [
    { id: `${SID}_user`, role: 'user', content: 'Please do that for me', timestamp: NOW(), status: 'done' },
    {
      id: `${SID}_assistant`,
      role: 'assistant',
      content: 'On it.',
      timestamp: NOW(),
      status: 'streaming',
      isStreaming: true,
      agentId: 'agent-1',
      turnId: 'turn-task-card',
    },
  ]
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

/** Virtualizer rows only mount with real element metrics — stub them for the duration of fn. */
async function withVirtualizerMetrics(fn: () => Promise<void>) {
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

// ── frames, typed by the generated contract ─────────────────────────────────
function startFrame(tool: string, params: Record<string, unknown>): ToolCallStartFrame {
  return { type: 'tool_call_start', session_id: SID, tool, call_id: CALL_ID, params }
}

function resultFrame(
  tool: string,
  result: unknown,
  status: ToolCallResultFrame['status'],
  error?: string,
): ToolCallResultFrame {
  return {
    type: 'tool_call_result',
    session_id: SID,
    tool,
    call_id: CALL_ID,
    result,
    status,
    ...(error !== undefined ? { error } : {}),
  }
}

function sendFrames(frames: Array<ToolCallStartFrame | ToolCallResultFrame | DoneFrame>): void {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

/** The turn ends: `done` bakes the call onto its message and the live row becomes a saved one. */
function settleTurn(): void {
  sendFrames([{ type: 'done', session_id: SID, turn_id: 'turn-task-card' }])
}

// ── the scenario's constants ────────────────────────────────────────────────
const TURN = 'turn-task-card'
const USER_ID = `${SID}_user`
const ASSISTANT_ID = `${SID}_assistant`
// The call's params name workspace ws_1; the tool's RESULT reports that the
// task actually lives in ws_9 (session-core-spec L250: the card takes the
// workspace for Open tasks only from the result's workspace_id — an
// implementation that links to the params' workspace fails this).
const CREATE_ARGS = { title: 'Weekly report', workspace_id: 'ws_1' }
const CREATE_RESULT_LIVE = JSON.stringify({ task_id: 'task_1', status: 'inbox', workspace_id: 'ws_9' })

// F1-04: a person's Deny on delete_task. The reason the refusal carries, as
// it was received — the saved transcript stores it as the settled outcome.
const DELETE_ARGS = { task_id: 'task_7' }
const DENIED_TEXT = 'Not run: the approval request was denied.'
// The alert sentence the oracle specifies: a refused call "shows a short
// alert instead of a card"; "when a reason came back, the alert names the
// action and then gives that reason as it was received"; the action word is
// "delete" (docs/tasks.md L133). The shape is the oracle's; the reason is the
// fixture input above, verbatim — nothing here is read off the components.
const DENIED_ALERT = "I couldn't delete the task. Not run: the approval request was denied."

/** The tool_approval_required frame the gateway sends while the ask waits (the prompt's own state). */
const DENY_APPROVAL: ToolApprovalRequiredFrame = {
  type: 'tool_approval_required',
  approval_id: 'ap_f103_deny',
  tool_call_id: CALL_ID,
  tool_name: 'delete_task',
  args: DELETE_ARGS,
  agent_id: 'agent-1',
  session_id: SID,
  turn_id: TURN,
  expires_in_ms: 600000,
  // offered_actions is REQUIRED on the wire (C-24/C-26; the generated
  // ToolApprovalRequiredFrame type). The inline approval card
  // (ChatScreen's ToolApprovalThreadTail, enabled at this head) reads it —
  // a fixture without it crashes the card render. delete_task is an
  // always-ask tool, so no time choice rides along.
  offered_actions: ['allow_once', 'deny', 'cancel'],
  allow_durations: [],
}

/** The user leaves the chat and comes back — "when you reopen the chat later" (L123). */
function awayAndBack(): void {
  act(() => {
    useSessionStore.getState().setActiveSession('sess_f103_reopen_other', 'agent-1')
  })
  act(() => {
    useSessionStore.getState().setActiveSession(SID, 'agent-1')
  })
}

type Status = 'success' | 'error' | 'cancelled' | 'denied'
function savedEntries(tool: string, params: Record<string, unknown>, status: Status, resultText: string | undefined) {
  return [
    entry(1, { id: USER_ID, role: 'user', content: 'Please do that for me', agent_id: 'agent-1' }),
    entry(2, {
      id: ASSISTANT_ID, role: 'assistant', agent_id: 'agent-1', turn_id: TURN, type: 'tool_call', content: '',
      tool_calls: [{
        id: CALL_ID, tool, status: status as 'success', content_state: 'full', parameters: params,
        ...(resultText !== undefined ? { result: { text: resultText } } : {}),
      }],
    }),
  ]
}

const CREATE_SAVED = () => savedEntries('create_task', CREATE_ARGS, 'success', CREATE_RESULT_LIVE)

async function restReopen(sources: ReturnType<typeof savedEntries>) {
  const selected = page(sources, { sessionId: SID, rows: 2, info: { limit: 20, min_rows: 1 } })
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

const FAKE_CONNECTION = { send: () => true, connect() {}, disconnect() {}, isOpen: () => true }
function wsReopen(sources: ReturnType<typeof savedEntries>, wireStatus: 'success' | 'error' | 'cancelled') {
  useConnectionStore.setState({ connection: FAKE_CONNECTION as never, isConnected: true })
  act(() => {
    useSessionStore.getState().attachToSession(SID, 'chat', 'reopen-ta', 'agent-1')
  })
  const selected = page(sources, { sessionId: SID, rows: 2, info: { limit: 20, min_rows: 1 } })
  const origin = (e: (typeof sources)[number]) => ({
    position: e.history_position!, entry_id: e.id, ...(e.turn_id ? { turn_id: e.turn_id } : {}),
  })
  const [u, a] = sources
  const call = a.tool_calls![0]
  const frames = [
    { ...snapshot(selected), seq: 100, boot_id: 'reopen-ta-boot' },
    { type: 'session_state', session_id: SID, user_id: 'p3', pending_approvals: [], emitted_at: '2026-10-21T10:00:00Z', history_state: { status: 'available' } },
    { type: 'replay_message', session_id: SID, id: u.id, role: 'user', content: u.content, timestamp: u.timestamp, agent_id: 'agent-1', history_origin: origin(u) },
    { type: 'tool_call_start', session_id: SID, call_id: call.id, tool: call.tool, params: call.parameters ?? {}, agent_id: 'agent-1', history_origin: origin(a) },
    { type: 'tool_call_result', session_id: SID, call_id: call.id, tool: call.tool, status: wireStatus, result: call.result ?? null, agent_id: 'agent-1', history_origin: origin(a) },
    { type: 'done', session_id: SID },
    { type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: 'reopen-ta-boot', mode: 'snapshot' },
  ]
  act(() => {
    for (const f of frames) useChatStore.getState().handleFrame(f as never)
  })
}

/**
 * The oracle state after a reopen whose saved history holds a settled create
 * success (docs/tasks.md L123 + L133, session-core-spec L250):
 *  1. no generic badge anywhere — a "Create task Running..." badge is the raw
 *     live state, not the short card that replaces the raw tool result;
 *  2. exactly one create card, heading "I created the task" (create without
 *     a schedule);
 *  3. exactly one Open tasks link, to the Tasks panel of ws_9 — the
 *     workspace the RESULT reported, not the ws_1 the call's params named;
 *  4. no alert — a settled success is a card, not an alert.
 */
function expectSettledCreateCard(): void {
  const badges = screen.queryAllByTestId('tool-call-badge')
  expect(badges.map((b) => (b.textContent ?? '').trim())).toEqual([])
  const cards = screen.getAllByTestId('task-tool-card')
  expect(cards).toHaveLength(1)
  const verbs = screen.getAllByTestId('task-tool-verb')
  expect(verbs).toHaveLength(1)
  expect(verbs[0]).toHaveTextContent(/^I created the task$/)
  const links = screen.getAllByTestId('task-tool-link-open')
  expect(links).toHaveLength(1)
  // ws_9 comes from the result (L250); "?panel=tasks" is the Tasks-panel
  // route (side-panel-shell-spec L474, US-7) on the workspace chat route.
  expect(links[0].getAttribute('href')).toBe('/workspaces/ws_9/chat?panel=tasks')
  expect(screen.queryAllByRole('alert')).toEqual([])
}

/**
 * The oracle state for a refused delete_task (docs/tasks.md L133): a short
 * alert instead of a card — naming the action ("delete") and giving the
 * reason as it was received — and "This is the same live and when you reopen
 * the chat later." No task card, no generic badge; the denial result names no
 * workspace, so no Open tasks link.
 */
function expectDeniedDeleteAlert(): void {
  const alerts = screen.getAllByRole('alert')
  expect(alerts).toHaveLength(1)
  expect((alerts[0].textContent ?? '').trim()).toBe(DENIED_ALERT)
  expect(screen.queryAllByTestId('task-tool-card')).toEqual([])
  expect(screen.queryAllByTestId('tool-call-badge')).toEqual([])
  expect(screen.queryAllByTestId('task-tool-link-open')).toEqual([])
}

beforeEach(() => {
  useToolApprovalStore.setState({ queue: [], resolvedIds: [] })
  useChatPreferencesStore.getState().setVerboseChatEnabled(false)
  act(() => {
    useChatStore.getState().resetSession()
  })
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
})

describe('F1-03 — a create card on reopen shows the settled card and its Open tasks link, never the stale "Running..." badge', () => {
  it.each(['REST', 'WS'] as const)(
    'A %s: the live start arrived but its result frame never did; reopened with the saved settled success — one "I created the task" card with the Open tasks link, no generic badge',
    async (carrier) => {
      seedSession(streamingTurn(), true)
      await withVirtualizerMetrics(async () => {
        await mount()
        // The tool_call_start frame arrives; the tool_call_result frame never
        // does (connection drop) — the live call map holds the call as running.
        sendFrames([startFrame('create_task', CREATE_ARGS)])
        awayAndBack()
        // Reopen: the saved history holds the settled success (result ws_9).
        if (carrier === 'REST') await restReopen(CREATE_SAVED())
        else wsReopen(CREATE_SAVED(), 'success')
      })
      expectSettledCreateCard()
    },
  )

  it.each(['REST', 'WS'] as const)(
    'C %s (control): a normally settled live call (start + result + done) reopened — the same settled card with its Open tasks link',
    async (carrier) => {
      seedSession(streamingTurn(), true)
      await withVirtualizerMetrics(async () => {
        await mount()
        sendFrames([
          startFrame('create_task', CREATE_ARGS),
          resultFrame('create_task', CREATE_RESULT_LIVE, 'success'),
        ])
        settleTurn()
        awayAndBack()
        if (carrier === 'REST') await restReopen(CREATE_SAVED())
        else wsReopen(CREATE_SAVED(), 'success')
      })
      expectSettledCreateCard()
    },
  )
})

describe('F1-04 — a person\'s Deny on delete_task shows the same denial alert live and on every reopen', () => {
  it('D live: the approval prompt is denied — the thread settles to the denial alert, no card, no badge', async () => {
    seedSession(streamingTurn(), true)
    await withVirtualizerMetrics(async () => {
      await mount()
      // The gateway records the ask-pending call in the thread (the thread
      // shows what the turn is waiting on) and the approval prompt appears.
      sendFrames([startFrame('delete_task', DELETE_ARGS)])
      act(() => {
        useToolApprovalStore.getState().enqueue(DENY_APPROVAL)
      })
      // The person presses Deny; the resolution is confirmed. CA ruling
      // (deny-live option A, 2026-12-05): the gateway then forwards the
      // denial as an ordinary tool_call_result frame — status "error", the
      // saved reason as the result text, the same frame the replay sends.
      // The fixture feeds that frame; the gateway half of this row is RED in
      // pkg/gateway/websocket_forward_deny_live_red_test.go until the
      // forwarder ships it.
      act(() => {
        useToolApprovalStore.getState().markResolved('ap_f103_deny')
      })
      sendFrames([resultFrame('delete_task', DENIED_TEXT, 'error')])
      // The running badge painted on the start frame; the live part settles
      // to the denial alert one async tick later (evidence in
      // REAIM-D-live.md). findByRole waits for the settled DOM itself —
      // a fixed sleep would guess a duration and go flaky on a slow
      // machine, and on a real defect it fails with the same clear
      // "unable to find role=alert" the pre-settle read produced.
      await screen.findByRole('alert')
    })
    expectDeniedDeleteAlert()
  })

  it('D REST: reopen with the saved denied delete — the same denial alert, not a generic "Cancelled" badge', async () => {
    seedSession([], false)
    await withVirtualizerMetrics(async () => {
      await mount()
      // The saved transcript holds the call settled as "denied" with the
      // outcome reason (the F1-04 trace at 39860fff8).
      await restReopen(savedEntries('delete_task', DELETE_ARGS, 'denied', DENIED_TEXT))
    })
    expectDeniedDeleteAlert()
  })

  it('D replay (control): the WebSocket replay already renders the denial alert — pin the one conformant path', async () => {
    seedSession([], false)
    await withVirtualizerMetrics(async () => {
      await mount()
      // On replay the gateway maps the saved "denied" to wire status "error"
      // and the reason rides along as the result text (F1-04 trace at
      // 39860fff8) — that mapping is upstream of this boundary; the frame is
      // what the client receives.
      wsReopen(savedEntries('delete_task', DELETE_ARGS, 'error', DENIED_TEXT), 'error')
    })
    expectDeniedDeleteAlert()
  })
})
