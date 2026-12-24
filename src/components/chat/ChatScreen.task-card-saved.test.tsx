/**
 * ChatScreen.task-card-saved.test.tsx — issue #1683, round 5 / R2-4 (saved rows).
 *
 * CHECK round 2 (R2-4): no committed test mounted the task path through the
 * real ChatScreen. The direct-dispatcher test (TaskToolUI.historical.test.tsx)
 * and the badge test (TaskToolUI.replay.test.tsx) bypass the screen, so a
 * future task-only condition in the thread filter or the row component could
 * hide the card, or turn it back into the generic badge, while every test
 * stayed green. This file mounts the REAL ChatScreen over a seeded chat store
 * and checks what a person reloading a workspace chat sees for a saved task
 * call.
 *
 * Path under test: ChatScreen -> ChatMessageList (plain-list fallback, no
 * ResizeObserver) -> ChatScreen.tsx::VirtualAssistantMessageRow ->
 * HistoricalToolCallBlock.tsx::renderHistoricalToolCall -> TaskToolUI.tsx::
 * TaskToolCardBlock. Nothing between the screen and the card is mocked: the
 * generic tool component is the REAL one, so a card that falls back to the
 * generic badge is visible as `tool-call-badge`. (The live -> saved
 * transition and the virtualized list are in
 * ChatScreen.task-card-live-to-saved.test.tsx.)
 *
 * Harness: ChatScreen.tool-replay-parity.test.tsx (full ChatScreen render,
 * ResizeObserver undefined, seeded saved tool calls); the bash control proves
 * the harness can show a saved row at all, and the unknown-tool control proves
 * the generic badge is detectable in it.
 *
 * ORACLES — never the card's output:
 *  - D1 (team-lead, round 4): saved history renders the same task card as
 *    live, for all four actions. D3 headings: "I scheduled the task" (create
 *    with a schedule), "I updated the task", "I started the task",
 *    "The task is already running" (run whose result says so),
 *    "I deleted the task".
 *  - D5 (reaffirmed): "I couldn't <verb> the task, and no reason was given.
 *    Try again." appears ONLY when no reason exists anywhere; a reason counts
 *    when it is the call's error field, a string result, a {text} result, or
 *    the `reason` of a generated structured failure (delegation_denied).
 *  - D8: with a known reason the card shows "I couldn't <verb> the task.
 *    <reason>" (reason UNCHANGED), keeps the "Open tasks" link, and the alert
 *    stays role="alert".
 *  - Round 5b, Q1 A + Q2 C (team-lead, 2026-11-09 — the link rule): a failed
 *    call keeps "Open tasks" with or without a reason; the link goes to
 *    /workspaces/<id>/chat?panel=tasks when the call's params name a workspace
 *    and to /tasks when they do not (real run_task / delete_task params carry
 *    only task_id); "Open calendar" appears only when workspace_id is present.
 *
 * The saved success rows are regression protection (green when the dispatcher
 * routes task tools, which it does at HEAD 1bd56231b); the known-reason rows
 * pin D8 through the screen; the Round 5b rows pin the link rule through it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, act, screen, within } from '@testing-library/react'
import * as React from 'react'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage, PositionedToolCall } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import type { DelegationFailure } from '@/lib/api/generated/asyncapi-types'

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  makeAssistantToolUI: () => () => null,
}))

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: (opts: { queryKey?: readonly unknown[] }) => ({ data: queryDataWithEmptyHistory(opts?.queryKey), isError: false, refetch: vi.fn() }),
    useMutation: () => ({ mutate: vi.fn(), isPending: false }),
    useQueryClient: () => ({ invalidateQueries: vi.fn(), removeQueries: vi.fn() }),
  }
})

// The "Open tasks" link needs a router the unit mount does not have, so Link
// renders as an <a> whose href is the route with its params and search folded
// in (the same shim the TaskToolUI unit tests use). The rest is what the
// screen itself reads from the router.
vi.mock('@tanstack/react-router', () => ({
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
}))

import { emptyHistoryPage, queryDataWithEmptyHistory, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
    fetchAboutInfo: vi.fn().mockResolvedValue({ preview_port: 5001 }),
    createSession: vi.fn(),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
    isApiError: vi.fn().mockReturnValue(false),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
  }
})

vi.mock('./historical-markdown', () => ({
  HistoricalMessageMarkdown: ({ content }: { content: string }) =>
    React.createElement('div', { 'data-testid': 'historical-markdown' }, content),
}))

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
vi.mock('./IframePreview', () => ({ IframePreview: () => null }))
vi.mock('./markdown-text', () => ({
  MarkdownText: () => React.createElement('div', {}),
}))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

import { ChatScreen } from './ChatScreen'

const SID = 'test-session-task-card-saved'

function seedBucket(messages: ChatMessage[]): void {
  const bucket = makeBucketMessages(messages)
  useChatStore.setState((s) => ({
    ...s,
    sessionsById: {
      [SID]: {
        ...((s.sessionsById ?? {})[SID] ?? {}),
        ...bucket,
        isStreaming: false,
        isReplaying: false,
        replayCompletedForSession: SID,
        toolCalls: {},
        toolCallOrder: [],
        textAtToolCallStart: {},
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
    isStreaming: false,
    isReplaying: false,
    replayCompletedForSession: SID,
  }))
}

beforeEach(() => {
  useConnectionStore.setState({
    isConnected: true,
    liteMode: false,
    reconnectPhase: null,
    reconnectAttempt: 0,
    connectionError: null,
    connection: null,
  })
  vi.unstubAllGlobals()
  // No ResizeObserver selects ChatMessageList's plain-list fallback, which
  // renders every saved message through VirtualAssistantMessageRow.
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  ;(globalThis as any).ResizeObserver = undefined

  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'agent-1' })
  act(() => {
    useChatStore.getState().resetSession()
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

/** One saved assistant reply holding a single tool call, as the history store holds it after a reload. */
function seedSavedCall(
  tool: string,
  params: Record<string, unknown>,
  outcome: { result?: unknown; status?: 'success' | 'error'; error?: string },
): void {
  const callId = `tc_${tool}`
  const assistantMsg: ChatMessage = {
    id: `msg_${callId}`,
    role: 'assistant',
    content: '',
    timestamp: new Date().toISOString(),
    status: 'done',
    tool_calls: [
      {
        id: callId,
        tool,
        params,
        status: outcome.status ?? 'success',
        ...(outcome.result !== undefined ? { result: outcome.result } : {}),
        ...(outcome.error !== undefined ? { error: outcome.error } : {}),
      } as PositionedToolCall,
    ],
  }
  seedBucket([assistantMsg])
}

async function renderScreen(): Promise<HTMLElement> {
  let container!: HTMLElement
  await act(async () => {
    const res = render(<ChatScreen />)
    container = res.container
  })
  return container
}

// Mon 2026-11-09 09:00 Europe/Berlin = 08:00 UTC.
const MON_0900_BERLIN_MS = Date.UTC(2026, 10, 9, 8, 0, 0)
const RECURRING_TRIGGER = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: MON_0900_BERLIN_MS, tz: 'Europe/Berlin' },
}
const WORKSPACE_ARGS = { workspace_id: 'ws_1' }
// RE-AIMED (CA ruling 2026-12-04, finding.md Rulings): the links follow ONLY
// the workspace the RESULT carries — no /tasks fallback, no args fallback.
// Every failure in this file carries its reason in a workspace-LESS result
// (a stored error, a {text} reason, no result, or a structured denial), so
// the ruled outcome is NO "Open tasks" link; the positive fixture (a result
// WITH workspace_id, deliberately ws_9 ≠ the params' ws_1) is used where a
// link must EXIST.
const NO_LINK_WHY =
  'the result names no workspace, so there is no "Open tasks" link (no /tasks fallback, no args fallback)'
const RESULT_WORKSPACE_ID = 'ws_9'
const RESULT_CALENDAR_HREF = '/workspaces/ws_9/calendar'

const NO_REASON_RE = /no reason was given/i
const SUCCESS_HEADING_RE = /^(I (scheduled|created|updated|started|deleted) the task|The task is already running)$/

/** The element's OWN text (what getByText matched on), whitespace-normalised; a child such as the link does not count. */
function ownText(el: HTMLElement): string {
  return Array.from(el.childNodes)
    .filter((n) => n.nodeType === 3)
    .map((n) => n.textContent ?? '')
    .join('')
    .replace(/\s+/g, ' ')
    .trim()
}

// Notifications spec §12.2 row L6 (D75 a): at Normal a
// tool row is a name-only line, so the checks of the full row run at Verbose.
beforeEach(() => {
  useChatPreferencesStore.setState({ detailLevel: 'verbose' })
})

describe('R2-4 — harness controls: the screen shows a saved row, and the generic badge is detectable in it', () => {
  it('a saved bash call renders its dedicated block (the harness can show a saved row at all)', async () => {
    seedSavedCall('bash', { command: 'git status --porcelain' }, { result: 'M file.go\n' })
    await renderScreen()
    expect(screen.getByTestId('bash-output-toggle')).toBeTruthy()
    expect(screen.queryByTestId('task-tool-card')).toBeNull()
  })

  it('a saved call to a tool with no dedicated block renders the generic badge (the instrument can see the failure)', async () => {
    seedSavedCall('totally_unknown_tool', { x: 1 }, { result: 'plain text result' })
    await renderScreen()
    expect(screen.getByTestId('tool-call-badge')).toBeTruthy()
    expect(screen.queryByTestId('task-tool-card')).toBeNull()
  })
})

describe('R2-4 / D1 — a saved task call on the real ChatScreen is the task card, never the generic badge', () => {
  it('create_task with a recurring schedule: the scheduled heading, the schedule line, the title', async () => {
    seedSavedCall(
      'create_task',
      { title: 'Weekly report', ...WORKSPACE_ARGS, trigger: RECURRING_TRIGGER },
      { result: { text: JSON.stringify({ task_id: 'task_1', status: 'inbox' }) } },
    )
    await renderScreen()
    const card = screen.getByTestId('task-tool-card')
    expect((within(card).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I scheduled the task')
    expect(within(card).getByTestId('task-tool-schedule').textContent ?? '').toMatch(/berlin/i)
    expect(card.textContent ?? '').toContain('Weekly report')
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it('update_task: "I updated the task"', async () => {
    seedSavedCall(
      'update_task',
      { task_id: 'task_1', title: 'Weekly report' },
      { result: { text: JSON.stringify({ task_id: 'task_1', status: 'inbox', updated_fields: ['title'] }) } },
    )
    await renderScreen()
    expect((within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I updated the task')
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it('run_task: "I started the task"; a result that says the task was already running says so instead', async () => {
    seedSavedCall(
      'run_task',
      { task_id: 'task_1' },
      { result: { text: JSON.stringify({ task_id: 'task_1', status: 'in_progress', session_id: 'sess_1' }) } },
    )
    await renderScreen()
    expect((within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I started the task')
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it('run_task whose result says it was already running: "The task is already running"', async () => {
    seedSavedCall(
      'run_task',
      { task_id: 'task_1' },
      { result: { text: JSON.stringify({ task_id: 'task_1', status: 'in_progress', session_id: 'sess_1', note: 'already running' }) } },
    )
    await renderScreen()
    expect((within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('The task is already running')
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it('delete_task: "I deleted the task"', async () => {
    seedSavedCall('delete_task', { task_id: 'task_1' }, { result: { text: JSON.stringify({ deleted: 'task_1' }) } })
    await renderScreen()
    expect((within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I deleted the task')
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })
})

describe('R2-4 / D5 + D8 — a saved failed task call on the real ChatScreen', () => {
  /**
   * D8: "I couldn't <verb> the task. <reason>" in the alert, the reason unchanged.
   * RE-AIMED (CA ruling 2026-12-04, finding.md Rulings D1 — supersedes the Q2 C
   * href expectation): these failures' results carry no workspace (a stored
   * error, a {text} reason, no result, or a structured denial), so the ruled
   * outcome is NO "Open tasks" link — the params' ws_1 is never a fallback.
   * The failure line is LOCATED by the reason (whichever wording surrounds it) and its wording is then
   * pinned exactly, so a wrong wording fails the exact check with the text that was really rendered in
   * the message — not a locator error followed by a (truncated) screen dump.
   */
  function expectKnownReasonFailure(verb: string, reason: string): void {
    const sentence = screen.getByText(reason, { exact: false })
    expect(ownText(sentence), 'D8 wording').toBe(`I couldn't ${verb} the task. ${reason}`)
    expect(sentence.closest('[role="alert"]'), 'the sentence sits in the catalogued error region (D7/D8)').not.toBeNull()
    expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
    expect(screen.queryByText(NO_REASON_RE)).toBeNull()
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
    expect(screen.queryByTestId('task-tool-schedule')).toBeNull()
    expect(screen.queryByText(SUCCESS_HEADING_RE)).toBeNull()
  }

  it('update_task with a stored error: the D8 sentence, and no task link', async () => {
    seedSavedCall(
      'update_task',
      { task_id: 'task_99', title: 'Weekly report', ...WORKSPACE_ARGS },
      { status: 'error', error: 'task not found: task_99' },
    )
    await renderScreen()
    expectKnownReasonFailure('update', 'task not found: task_99')
  })

  it('create_task whose reason is only in a {text} result: the D8 sentence, and no task link', async () => {
    const reason = 'agent "agent_zz" is not a member of this workspace.'
    seedSavedCall(
      'create_task',
      { title: 'Weekly report', ...WORKSPACE_ARGS, trigger: RECURRING_TRIGGER },
      { status: 'error', result: { text: reason } },
    )
    await renderScreen()
    expectKnownReasonFailure('create', reason)
  })

  it('run_task refused by delegation policy (structured failure result): the D8 sentence with the denial reason', async () => {
    // Built from the GENERATED DelegationFailure type (asyncapi-types.ts) and
    // the shape of pkg/tools/result.go::DelegationDeniedResult.
    const denial: DelegationFailure = {
      error: 'delegation_denied',
      reason: 'Scout is not in your trust set, so you cannot start its task.',
      policy: 'trust_set',
      tool: 'run_task',
      target_agent_id: 'scout',
    }
    seedSavedCall('run_task', { task_id: 'task_1' }, { status: 'error', result: { ...denial }, error: denial.reason })
    await renderScreen()
    // The denial result names no workspace, so there is no task link and no
    // calendar link either (the sentence assertions are unchanged).
    expectKnownReasonFailure('start', denial.reason)
    expect(screen.queryByTestId('task-tool-link-calendar')).toBeNull()
  })

  it('control: a saved failed call with no error and no result keeps the no-reason sentence (D5), in an alert', async () => {
    seedSavedCall('update_task', { task_id: 'task_1', ...WORKSPACE_ARGS }, { status: 'error' })
    await renderScreen()
    const sentence = screen.getByText("I couldn't update the task, and no reason was given. Try again.")
    expect(sentence.closest('[role="alert"]')).not.toBeNull()
    // The instrument tells the two outcomes apart: the D8 framing is absent.
    expect(screen.queryByText(/^I couldn't update the task\. /)).toBeNull()
    expect(screen.queryByTestId('task-tool-card')).toBeNull()
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
    // RE-AIMED (CA ruling 2026-12-04): no error and no result — no workspace
    // anywhere — so no link (WORKSPACE_ARGS' ws_1 is never a fallback).
    expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
  })
})

// RE-AIMED (CA ruling 2026-12-04, finding.md Rulings — supersedes Q2 C as the
// link oracle), through the real screen: these rows render workspace-LESS
// results (old saved payloads and failures), so the ruled outcome is NO links
// at all — the /tasks fallback and the params fallback the old rows pinned
// are both gone. The ruled positive case (a result WITH workspace_id) is
// pinned by the ws_9 control below and in TaskToolUI.result-workspace.test.tsx.
describe('RE-AIMED — a saved call whose result names no workspace draws no links, on the real ChatScreen', () => {
  const NO_WORKSPACE_ROWS = [
    {
      tool: 'create_task',
      verb: 'create',
      params: { title: 'Weekly report', trigger: RECURRING_TRIGGER },
      reason: 'agent "agent_zz" is not a member of this workspace.',
      payload: { task_id: 'task_1', status: 'inbox' },
    },
    {
      tool: 'update_task',
      verb: 'update',
      params: { task_id: 'task_1', title: 'Weekly report' },
      reason: 'task not found: task_99',
      payload: { task_id: 'task_1', status: 'inbox', updated_fields: ['title'] },
    },
    {
      tool: 'run_task',
      verb: 'start',
      params: { task_id: 'task_1' },
      reason: 'task "task_1" is blocked on an unmet dependency; it becomes runnable automatically once its blockers complete',
      payload: { task_id: 'task_1', status: 'running', session_id: 'sess_1' },
    },
    {
      tool: 'delete_task',
      verb: 'delete',
      params: { task_id: 'task_1' },
      reason: 'Task task_1 was already deleted',
      payload: { deleted: 'task_1' },
    },
  ]

  // RE-AIMED helper (CA ruling 2026-12-04): no result workspace ⇒ no links.
  function expectNoTaskLinks(): void {
    expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
    expect(screen.queryByTestId('task-tool-link-calendar')).toBeNull()
  }

  it.each(NO_WORKSPACE_ROWS)(
    '$tool: a stored error and a workspace-less result -> the alert carries the reason, and no task link, no calendar link',
    async ({ tool, params, reason }) => {
      seedSavedCall(tool, params, { status: 'error', error: reason })
      await renderScreen()
      expectNoTaskLinks()
      const sentence = screen.getByText(reason, { exact: false })
      expect(sentence.closest('[role="alert"]'), 'the reason sits in the catalogued error region').not.toBeNull()
      expect(screen.queryByTestId('tool-call-badge')).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
    },
  )

  it.each(NO_WORKSPACE_ROWS)(
    '$tool: no error, no result and no workspace_id -> the D5 sentence, and no task link, no calendar link',
    async ({ tool, verb, params }) => {
      seedSavedCall(tool, params, { status: 'error' })
      await renderScreen()
      const sentence = screen.getByText(`I couldn't ${verb} the task, and no reason was given. Try again.`)
      expect(sentence.closest('[role="alert"]')).not.toBeNull()
      expect(screen.queryByTestId('tool-call-badge')).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
      expectNoTaskLinks()
    },
  )

  // RE-AIMED: a successful call whose saved payload has no workspace_id (the
  // old saved shape) draws NO links — the /tasks link the old rows pinned is
  // gone with the fallback.
  it.each(NO_WORKSPACE_ROWS)(
    '$tool: a successful call whose saved payload names no workspace -> the card, no task link, no calendar link',
    async ({ tool, params, payload }) => {
      seedSavedCall(tool, params, { result: { text: JSON.stringify(payload) } })
      await renderScreen()
      const card = screen.getByTestId('task-tool-card')
      expect(
        within(card).queryByTestId('task-tool-link-open'),
        'an old saved result names no workspace, so the card draws no "Open tasks" link',
      ).toBeNull()
      expect(within(card).queryByTestId('task-tool-link-calendar')).toBeNull()
      expect(screen.queryByTestId('tool-call-badge')).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
    },
  )
})

// ── RE-AIMED from Round 6 / R3-2 — a saved failed call whose result carries no workspace offers no action, on the real ChatScreen ──
//
// The R3-2 failure view ("only 'Open tasks', with no 'Open calendar'") is
// superseded for the link TARGET by the CA ruling 2026-12-04 / finding.md
// Rulings D1: the "Open tasks" link exists only when the failure RESULT
// carries a workspace. Every call here names workspace_id in its params
// (create_task and update_task take it as an optional parameter) but keeps
// its reason in a workspace-LESS result (the stored error field, a {text}
// reason, no result, or a structured denial), so the ruled outcome is NO
// action beside the alert at all.
describe('RE-AIMED — a saved failed call whose result carries no workspace offers no action, on the real ChatScreen', () => {
  /** The ruled failure view for a workspace-less result: the alert alone — no "Open tasks", no calendar link or text anywhere. */
  function expectFailureOffersNoActions(): void {
    expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
    expect(screen.queryByTestId('task-tool-link-calendar'), 'a failed call has no calendar link').toBeNull()
    expect(screen.queryByText(/open calendar/i), 'a failed call says nothing about opening the calendar').toBeNull()
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
    // RE-AIMED-36 fix (lead 06:20Z): the removed `actions toEqual(['Open tasks'])`
    // was the only pin of the card's whole action list — restore it for the
    // workspace-less failure card. Oracle (never the implementation): the ruling
    // leaves this card NO action — "no task to open means no link"
    // (decisions/2026-12-04-ca-chat-task-links-owner.md:26;
    // chat-task-links/finding.md:162). "Open tasks" was the only action a failed
    // call ever offered (the old pin), so the list must be exactly empty.
      // Anchor (read from the ruled presentation, never guessed): a failed call
      // renders the catalogued error region — ErrorState's role="alert" — inside
      // the failure container that also holds the card's links (TaskToolLinks).
      // The D5/D8 sentence filter keeps the pin on task-tool failures only; the
      // link-testid filter keeps the ruling's other half: a failure that DOES
      // name a workspace keeps its link and is not pinned to [].
      const failureContainers = screen
        .getAllByRole('alert')
        .filter((alert) => /couldn.t .+ the task/i.test(alert.textContent ?? ''))
        .map((alert) => alert.parentElement)
        .filter((c): c is HTMLElement => c !== null && c.querySelector('[data-testid="task-tool-link-open"]') === null)
      expect(failureContainers.length, 'the workspace-less task failure card is on screen').toBeGreaterThan(0)
      for (const container of failureContainers) {{
        const actions = Array.from(container.querySelectorAll('a, button')).map((el) => (el.textContent ?? '').trim())
        expect(actions, 'a workspace-less failure card offers no action at all: any extra link or button on this card breaks the ruling').toEqual([])
        expect(within(container).queryAllByText(/open tasks/i), 'no element with the text "Open tasks" anywhere in the failure card, not only the task-tool-link-open test id (RE-AIMED-36)').toHaveLength(0)
      }}
  }

  const NAMED_WORKSPACE_ROWS: Array<{ tool: string; verb: string; params: Record<string, unknown>; reason: string }> = [
    {
      tool: 'create_task',
      verb: 'create',
      params: { title: 'Weekly report', ...WORKSPACE_ARGS, trigger: RECURRING_TRIGGER },
      reason: 'agent "agent_zz" is not a member of this workspace.',
    },
    {
      tool: 'update_task',
      verb: 'update',
      params: { task_id: 'task_99', title: 'Weekly report', ...WORKSPACE_ARGS },
      reason: 'task not found: task_99',
    },
  ]

  // The places a saved call keeps its reason: the stored error field and a {text} result.
  const REASON_CARRIERS: Array<{ carrier: string; shape: (reason: string) => { result?: unknown; error?: string } }> = [
    { carrier: 'the stored error field', shape: (reason) => ({ error: reason }) },
    { carrier: 'a {text} result', shape: (reason) => ({ result: { text: reason } }) },
  ]
  const WITH_REASON_ROWS = NAMED_WORKSPACE_ROWS.flatMap((row) =>
    REASON_CARRIERS.map((carrier) => ({ ...row, carrier: carrier.carrier, outcome: carrier.shape(row.reason) })),
  )

  it.each(WITH_REASON_ROWS)(
    '$tool, reason in $carrier: the D8 sentence, then no action',
    async ({ tool, verb, params, reason, outcome }) => {
      seedSavedCall(tool, params, { status: 'error', ...outcome })
      await renderScreen()
      const sentence = screen.getByText(reason, { exact: false })
      expect(ownText(sentence), 'D8 wording').toBe(`I couldn't ${verb} the task. ${reason}`)
      expect(sentence.closest('[role="alert"]'), 'the sentence sits in the catalogued error region (D7/D8)').not.toBeNull()
      expectFailureOffersNoActions()
    },
  )

  it.each(NAMED_WORKSPACE_ROWS)('$tool with no reason: the D5 sentence, then no action', async ({ tool, verb, params }) => {
    seedSavedCall(tool, params, { status: 'error' })
    await renderScreen()
    const sentence = screen.getByText(`I couldn't ${verb} the task, and no reason was given. Try again.`)
    expect(sentence.closest('[role="alert"]'), 'the sentence sits in the catalogued error region (D5/D7)').not.toBeNull()
    expectFailureOffersNoActions()
  })

  it('a structured delegation_denied failure whose result names no workspace offers no action', async () => {
    // Built from the GENERATED DelegationFailure type (asyncapi-types.ts), as in the D5 + D8 describe above.
    const denial: DelegationFailure = {
      error: 'delegation_denied',
      reason: 'Scout is not in your trust set, so you cannot start its task.',
      policy: 'trust_set',
      tool: 'run_task',
      target_agent_id: 'scout',
    }
    seedSavedCall('run_task', { task_id: 'task_1', ...WORKSPACE_ARGS }, { status: 'error', result: { ...denial }, error: denial.reason })
    await renderScreen()
    const sentence = screen.getByText(denial.reason, { exact: false })
    expect(ownText(sentence), 'D8 wording').toBe(`I couldn't start the task. ${denial.reason}`)
    expectFailureOffersNoActions()
  })

  it('control: the SAME create call, once it succeeded with a result that names a workspace, does offer "Open calendar" — the rows above can see the link', async () => {
    // RE-AIMED: the workspace comes from the RESULT fixture (ws_9), not the params.
    seedSavedCall(
      'create_task',
      { title: 'Weekly report', ...WORKSPACE_ARGS, trigger: RECURRING_TRIGGER },
      { result: { text: JSON.stringify({ task_id: 'task_1', status: 'inbox', workspace_id: RESULT_WORKSPACE_ID }) } },
    )
    await renderScreen()
    const card = screen.getByTestId('task-tool-card')
    expect(within(card).getByTestId('task-tool-link-calendar')).toHaveAttribute('href', RESULT_CALENDAR_HREF)
    expect((within(card).getByTestId('task-tool-link-calendar').textContent ?? '').trim()).toBe('Open calendar')
  })
})

// ── Round 6 / R3-3 — a full stop closes every schedule line, on the real ChatScreen (saved) ─────────
//
// Team-lead decision (round 6, 2026-11-09): EVERY schedule line ends with a full stop, a once schedule
// included ("Runs once — <date/time>."). Oracles, none read off the card's output:
//  - repeating with an end date: the D9 sentence, verbatim — "Repeats every day at 09:00 (Los Angeles
//    time), ends November 10, 2026.";
//  - repeating with no end date: that sentence with its end clause removed (D9 puts the end clause
//    last) — "Repeats every day at 09:00 (Los Angeles time)."; and the founder's weekly example in the
//    form the coordinator accepted (dev2-report.md, "Two choices", 12:59Z) — "Repeats every week on
//    Monday at 09:00 (Berlin time).";
//  - once: the task detail panel's own string, in the viewer's zone (founder C1 B, taskFormFields.ts::
//    scheduledTriggerSummary: `Runs once — ${new Date(at).toLocaleString()}`), plus the full stop.
// The viewer zone is the repo-wide vitest pin (TZ UTC, en-US; vite.config.ts::test.env). The live card
// and the live-to-saved hand-off are pinned in TaskToolUI.live-wiring and ChatScreen.task-card-live-to-saved.
describe('Round 6 / R3-3 — a full stop closes every schedule line, saved, on the real ChatScreen', () => {
  const LA_ZONE = 'America/Los_Angeles'
  const LA_DTSTART = Date.UTC(2026, 10, 9, 17, 0, 0) // 9 Nov 2026 09:00 in Los Angeles (PST, UTC-8)
  const SCHEDULE_ROWS: Array<{ label: string; trigger: Record<string, unknown>; line: string }> = [
    {
      label: 'a once schedule',
      trigger: { type: 'once', config: { at_ms: MON_0900_BERLIN_MS, tz: 'Europe/Berlin' } },
      line: `Runs once — ${new Date(MON_0900_BERLIN_MS).toLocaleString()}.`,
    },
    {
      label: 'a repeating schedule with an end date (the D9 sentence)',
      trigger: { type: 'recurring', config: { rrule: 'FREQ=DAILY;UNTIL=20261111T075959Z', dtstart_ms: LA_DTSTART, tz: LA_ZONE } },
      line: 'Repeats every day at 09:00 (Los Angeles time), ends November 10, 2026.',
    },
    {
      label: 'a repeating schedule with no end date',
      trigger: { type: 'recurring', config: { rrule: 'FREQ=DAILY', dtstart_ms: LA_DTSTART, tz: LA_ZONE } },
      line: 'Repeats every day at 09:00 (Los Angeles time).',
    },
    {
      label: "the founder's weekly example (no end date)",
      trigger: RECURRING_TRIGGER,
      line: 'Repeats every week on Monday at 09:00 (Berlin time).',
    },
  ]

  it.each(SCHEDULE_ROWS)('$label: the saved card line ends with one full stop', async ({ trigger, line }) => {
    seedSavedCall(
      'create_task',
      { title: 'Weekly report', ...WORKSPACE_ARGS, trigger },
      { result: { text: JSON.stringify({ task_id: 'task_1', status: 'inbox' }) } },
    )
    await renderScreen()
    const schedule = (within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-schedule').textContent ?? '').trim()
    // Generic invariant first (a single closing full stop, never none and never two), then the exact line.
    expect(schedule, 'R3-3: one full stop closes the schedule line').toMatch(/[^.]\.$/)
    expect(schedule).toBe(line)
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })
})
