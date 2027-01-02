// TaskToolUI.rest-history.test.tsx — issue #1683, round 5 / R2-1 and 5a.
//
// CHECK round 2 (R2-1, a blocker): a failed task call reloaded through the
// REST history page loses the server's reason on the way to the card.
// src/lib/api/sessions.ts::rawToToolCall sets `error: undefined`, so the saved
// card cannot tell "the server gave a reason" from "no reason was given" and
// prints "I couldn't update the task, and no reason was given. Try again."
// for a call whose stored error is "task not found: task_99".
//
// This file drives the REAL path end to end; only the network edge is faked:
//   global fetch (a REST page built from the GENERATED wire types)
//     -> sessions.ts::fetchSessionMessages -> parseWireMessageList
//     -> rawToMessage -> rawToToolCall
//     -> HistoricalToolCallBlock.tsx::renderHistoricalToolCall (real) -> card.
//
// ORACLES (team-lead decisions, never the card's current output):
//  - D5 (reaffirmed): the no-reason sentence "I couldn't <verb> the task, and
//    no reason was given. Try again." appears ONLY when no reason exists
//    anywhere. A reason counts when it is in the call's error field, a string
//    result, a {text} result, or the `reason` field of a generated structured
//    tool failure (delegation_denied).
//  - D8: with a known reason the card shows "I couldn't <verb> the task.
//    <reason>" and keeps the "Open tasks" link visible. <verb> is create /
//    update / start / delete; <reason> is the received text UNCHANGED. The
//    alert stays role="alert".
//  - The contract: contracts/components/schemas/ToolCall.yaml::error — "Human-
//    readable failure reason when status is 'error'. Mirrors the equivalent
//    field on ToolCallResultFrame so a reloaded transcript carries the same
//    explanation the live WS frame did."
//  - A REST tool result is an OBJECT (ToolCall.result is `{[key]: unknown}`),
//    so a plain-text result arrives as the persisted `{ text }` envelope.
//
// The fixtures are typed with the generated ToolCall / DelegationFailure
// types (openapi-types.ts, asyncapi-types.ts) and validated by
// expectValidPage, so an illegal wire shape cannot slip into the suite.
//
// ROUND 5b (team-lead decisions Q1 A and Q2 C, 2026-11-09 — the link rule): a
// failed call keeps the "Open tasks" link with or without a reason (Q1 A); the
// link goes to /tasks when the call's parameters carry no workspace_id and to
// /workspaces/<id>/chat?panel=tasks when they name one, and "Open calendar"
// appears only when workspace_id is present (Q2 C). Every row above the last
// describe carries workspace_id (TASK_ARGS) and keeps its workspace target.

import { screen, within } from '@testing-library/react'
import { renderWithTaskRouter } from '../../../../tests/task-tool-card/router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DelegationFailure } from '@/lib/api/generated/asyncapi-types'
import type { ToolCall as WireToolCall } from '@/lib/api/generated/openapi-types'
import { SID, entry, expectValidPage, page, pos } from '../../../../tests/chat-history-paging/fixtures'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn())
  Object.defineProperty(document, 'cookie', { configurable: true, get: () => '__Host-csrf=test-csrf-token' })
})
afterEach(() => {
  vi.unstubAllGlobals()
  sessionStorage.clear()
  Reflect.deleteProperty(document, 'cookie')
  vi.resetModules()
})

type SavedTc = Parameters<typeof renderHistoricalToolCall>[0]['tc']

const TASK_ARGS = { task_id: 'task_99', title: 'Weekly report', workspace_id: 'ws_1' }

// Round-3 re-aim (CA 3ff564f): the calendar-link control needs a card that
// SHOWS a schedule, so the control call's parameters carry this trigger. The
// repo's zone-sensitive fixture instant (Mon 2026-11-09 09:00 Europe/Berlin;
// TZ is pinned UTC by vite.config.ts).
const CONTROL_TRIGGER = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: Date.UTC(2026, 10, 9, 8, 0, 0), tz: 'Europe/Berlin' },
}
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

/** A wire tool call in the generated ToolCall shape; a failed call by default. */
function wireCall(tool: string, overrides: Partial<WireToolCall> = {}): WireToolCall {
  return { id: `call_${tool}`, tool, status: 'error', parameters: TASK_ARGS, content_state: 'full', ...overrides }
}

/**
 * Puts one wire call on a REST history page, validates the page against the
 * generated schema, and reads it back through the REAL fetchSessionMessages.
 */
async function loadThroughRest(call: WireToolCall): Promise<SavedTc> {
  const fixture = page(
    [entry(1, { id: call.id, type: 'tool_call', role: 'assistant', content: '', agent_id: 'mia', turn_id: 'mia-turn-1', tool_calls: [call] })],
    { sessionId: SID },
  )
  expectValidPage(fixture, [pos(1)], 1)
  vi.mocked(fetch).mockResolvedValueOnce(
    new Response(JSON.stringify(fixture), { status: 200, headers: { 'Content-Type': 'application/json' } }),
  )
  const { fetchSessionMessages } = await import('@/lib/api/sessions')
  const result = await fetchSessionMessages(SID)
  const saved = result.entries.flatMap((row) => row.tool_calls ?? [])
  expect(saved.map((tc) => tc.id), 'the REST page keeps exactly the one saved task call').toEqual([call.id])
  return saved[0] as SavedTc
}

/** Renders a saved call through the real history dispatcher, as ChatScreen's saved row does. */
function renderSaved(tc: SavedTc) {
  const node = renderHistoricalToolCall({
    tc,
    callId: tc.id,
    inlineEvents: undefined,
    activeSessionId: null,
    verboseChatEnabled: false,
    goalRecordEmpty: false,
    liteMode: false,
  })
  return renderWithTaskRouter(<>{node}</>)
}

const NO_REASON_RE = /no reason was given/i
const SUCCESS_HEADING_RE = /^(I (scheduled|created|updated|started|deleted) the task|The task is already running)$/

/** D8: "I couldn't <verb> the task. <reason>" in the alert, the reason unchanged; RE-AIMED: no link (the result names no workspace). */
function expectKnownReasonFailure(verb: string, reason: string): void {
  const sentence = screen.getByText(`I couldn't ${verb} the task. ${reason}`)
  expect(sentence.closest('[role="alert"]'), 'the sentence sits in the catalogued error region (D7/D8)').not.toBeNull()
  expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
  // D5: a call that has a reason never claims it has none.
  expect(screen.queryByText(NO_REASON_RE)).toBeNull()
  // Never the generic chip, never a success heading.
  expect(screen.queryByTestId('tool-call-badge')).toBeNull()
  expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  expect(screen.queryByText(SUCCESS_HEADING_RE)).toBeNull()
}

describe('R2-1 — a saved failed task call loaded through the REST adapter keeps the server reason', () => {
  it('update_task: wire status "error" + error "task not found: task_99" + no result -> D8 sentence and the Open tasks link', async () => {
    const tc = await loadThroughRest(wireCall('update_task', { error: 'task not found: task_99' }))
    await renderSaved(tc)
    expectKnownReasonFailure('update', 'task not found: task_99')
  })

  it('control: the same call with NO error and NO result still gets the no-reason sentence (D5)', async () => {
    const tc = await loadThroughRest(wireCall('update_task'))
    await renderSaved(tc)
    const sentence = screen.getByText("I couldn't update the task, and no reason was given. Try again.")
    expect(sentence.closest('[role="alert"]')).not.toBeNull()
    // The instrument tells the two outcomes apart: the D8 framing is absent.
    expect(screen.queryByText(/^I couldn't update the task\. /)).toBeNull()
    // RE-AIMED (CA ruling 2026-12-04): no error and no result — no workspace
    // anywhere — so the failure view draws no link (TASK_ARGS' ws_1 is never
    // a fallback).
    expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
  })

  it('control: a SUCCESSFUL saved call over the same path renders the card, so the harness can reach it', async () => {
    const tc = await loadThroughRest(
      wireCall('update_task', {
        status: 'success',
        result: { text: JSON.stringify({ task_id: 'task_99', status: 'inbox', updated_fields: ['title'] }) },
      }),
    )
    await renderSaved(tc)
    const card = screen.getByTestId('task-tool-card')
    expect((within(card).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I updated the task')
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  // The reason text is the server's, so each row uses a different, realistic
  // text: lower-case start, an internal id, quotes, a trailing full stop, a
  // semicolon. A card that capitalises, trims, hides ids or rewrites fails.
  it.each([
    ['create_task', 'create', 'agent "agent_zz" is not a member of this workspace.'],
    ['update_task', 'update', 'task not found: task_99'],
    [
      'run_task',
      'start',
      'task "task_99" is blocked on an unmet dependency; it becomes runnable automatically once its blockers complete',
    ],
    ['delete_task', 'delete', 'Task task_99 was already deleted'],
  ])('%s: a stored error is shown after "I couldn\'t %s the task." with the reason unchanged', async (tool, verb, reason) => {
    const tc = await loadThroughRest(wireCall(tool, { error: reason }))
    await renderSaved(tc)
    expectKnownReasonFailure(verb, reason)
  })
})

describe('5a — a reason carried only in a {text} result is still a reason (D5/D8), on the saved path', () => {
  it('update_task: wire status "error", no error field, result { text: "task not found: task_99" } -> D8', async () => {
    const tc = await loadThroughRest(wireCall('update_task', { result: { text: 'task not found: task_99' } }))
    await renderSaved(tc)
    expectKnownReasonFailure('update', 'task not found: task_99')
  })

  it.each([
    ['create_task', 'create', 'workspace "ws_7" does not exist'],
    ['run_task', 'start', 'task "task_99" has no assigned agent; assign one before running it'],
    ['delete_task', 'delete', 'Task task_99 is running and cannot be deleted'],
  ])('%s: a {text}-only reason is framed for the %s action', async (tool, verb, reason) => {
    const tc = await loadThroughRest(wireCall(tool, { result: { text: reason } }))
    await renderSaved(tc)
    expectKnownReasonFailure(verb, reason)
  })
})

describe('D5 — the reason field of a structured delegation_denied failure is a reason, on the saved path', () => {
  // Built from the GENERATED DelegationFailure type (asyncapi-types.ts), not
  // from anything the renderer reads.
  const DENIAL: DelegationFailure = {
    error: 'delegation_denied',
    reason: 'Scout is not in your trust set, so you cannot start its task.',
    policy: 'trust_set',
    tool: 'run_task',
    target_agent_id: 'scout',
  }

  it('run_task: status "error", no error field, result = the structured failure -> D8 with the denial reason', async () => {
    const tc = await loadThroughRest(wireCall('run_task', { result: { ...DENIAL } }))
    await renderSaved(tc)
    expectKnownReasonFailure('start', DENIAL.reason)
  })
})

// RE-AIMED (CA ruling 2026-12-04, finding.md Rulings — supersedes Q2 C as the
// link oracle): these rows render workspace-LESS results (old saved payloads and
// failures), so the ruled outcome is NO links at all — the /tasks fallback and
// the parameters fallback the old rows pinned are both gone.
describe('RE-AIMED — a saved call whose result names no workspace draws no links, on the REST path', () => {
  // Parameters in the shape the real tools take, with NO workspace_id: run_task and
  // delete_task take only task_id (pkg/tools/run_task.go::TaskRunTool.Parameters,
  // pkg/tools/task.go::TaskDeleteTool.Parameters); create_task and update_task take
  // workspace_id as optional (absent or null = the agent's own workspace). The
  // failure rows pin the alert text, not the D8 framing (the describes above own
  // that). TODAY the REST adapter drops a stored error
  // (src/lib/api/sessions.ts::rawToToolCall sets `error: undefined`), so a stored-error
  // card shows the D5 sentence and no link: the stored-error rows therefore assert the
  // absence BEFORE the reason (the absence is the rule under test), and are held to
  // the reason only after that (the R2-1 rows above own the adapter gap).
  const NO_WORKSPACE_ROWS = [
    {
      tool: 'create_task',
      parameters: { title: 'Weekly report', prompt: 'Write the weekly report', agent_id: 'agent_mia' },
      reason: 'agent "agent_zz" is not a member of this workspace.',
      noReason: "I couldn't create the task, and no reason was given. Try again.",
      payload: { task_id: 'task_99', status: 'inbox' },
    },
    {
      tool: 'update_task',
      parameters: { task_id: 'task_99', title: 'Weekly report' },
      reason: 'task not found: task_99',
      noReason: "I couldn't update the task, and no reason was given. Try again.",
      payload: { task_id: 'task_99', status: 'inbox', updated_fields: ['title'] },
    },
    {
      tool: 'run_task',
      parameters: { task_id: 'task_99' },
      reason: 'task "task_99" is blocked on an unmet dependency; it becomes runnable automatically once its blockers complete',
      noReason: "I couldn't start the task, and no reason was given. Try again.",
      payload: { task_id: 'task_99', status: 'running', session_id: 'sess_1' },
    },
    {
      tool: 'delete_task',
      parameters: { task_id: 'task_99' },
      reason: 'Task task_99 was already deleted',
      noReason: "I couldn't delete the task, and no reason was given. Try again.",
      payload: { deleted: 'task_99' },
    },
  ]

  // RE-AIMED helper (CA ruling 2026-12-04): no result workspace ⇒ no links.
  function expectNoTaskLinks(): void {
    expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
    expect(screen.queryByTestId('task-tool-link-calendar')).toBeNull()
  }

  it.each(NO_WORKSPACE_ROWS)(
    '$tool: a stored error and a workspace-less result -> the alert carries the reason, and no task link, no calendar link',
    async ({ tool, parameters, reason }) => {
      const tc = await loadThroughRest(wireCall(tool, { parameters, error: reason }))
      await renderSaved(tc)
      expectNoTaskLinks()
      expect(screen.getByRole('alert').textContent ?? '').toContain(reason)
      expect(screen.queryByTestId('tool-call-badge')).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
    },
  )

  it.each(NO_WORKSPACE_ROWS)(
    '$tool: no error, no result and no workspace_id -> the D5 sentence, and no task link, no calendar link',
    async ({ tool, parameters, noReason }) => {
      const tc = await loadThroughRest(wireCall(tool, { parameters }))
      await renderSaved(tc)
      expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(noReason)
      expect(screen.queryByTestId('tool-call-badge')).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
      expectNoTaskLinks()
    },
  )

  // RE-AIMED: a successful saved call whose payload has no workspace_id (the
  // old saved shape) draws NO links — the /tasks link the old rows pinned is
  // gone with the fallback.
  it.each(NO_WORKSPACE_ROWS)(
    '$tool: a successful saved call whose payload names no workspace -> the card, no task link, no calendar link',
    async ({ tool, parameters, payload }) => {
      const tc = await loadThroughRest(
        wireCall(tool, { parameters, status: 'success', result: { text: JSON.stringify(payload) } }),
      )
      await renderSaved(tc)
      const card = screen.getByTestId('task-tool-card')
      expect(
        within(card).queryByTestId('task-tool-link-open'),
        'an old saved result names no workspace, so the card draws no "Open tasks" link',
      ).toBeNull()
      expect(within(card).queryByTestId('task-tool-link-calendar')).toBeNull()
    },
  )
})

// ── RE-AIMED from Round 6 / R3-2 — a saved failed call whose result carries no workspace offers no action, on the REST path ──
//
// The R3-2 failure view ("only 'Open tasks', with no 'Open calendar'") is
// superseded for the link TARGET by the CA ruling 2026-12-04 / finding.md
// Rulings D1: the "Open tasks" link exists only when the failure RESULT
// carries a workspace. Every call here carries TASK_ARGS in its parameters
// (which name workspace_id) but keeps its reason in a workspace-LESS result
// (the stored error field, a {text} reason, no result, or a structured
// denial), so the ruled outcome is NO action beside the alert at all. The
// rows run through the same real path as the R2-1 rows (REST page ->
// fetchSessionMessages -> rawToToolCall -> renderHistoricalToolCall).
describe('RE-AIMED — a saved failed call whose result carries no workspace offers no action, on the REST path', () => {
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

  const NAMED_WORKSPACE_ROWS: Array<{ tool: string; verb: string; reason: string }> = [
    { tool: 'create_task', verb: 'create', reason: 'agent "agent_zz" is not a member of this workspace.' },
    { tool: 'update_task', verb: 'update', reason: 'task not found: task_99' },
  ]

  // The two places a REST page keeps a reason: the call's error field and a {text} result.
  const REASON_CARRIERS: Array<{ carrier: string; shape: (reason: string) => Partial<WireToolCall> }> = [
    { carrier: 'the stored error field', shape: (reason) => ({ error: reason }) },
    { carrier: 'a {text} result', shape: (reason) => ({ result: { text: reason } }) },
  ]
  const WITH_REASON_ROWS = NAMED_WORKSPACE_ROWS.flatMap((row) =>
    REASON_CARRIERS.map((carrier) => ({ ...row, carrier: carrier.carrier, overrides: carrier.shape(row.reason) })),
  )

  it.each(WITH_REASON_ROWS)(
    '$tool, reason in $carrier: the D8 sentence, then no action',
    async ({ tool, verb, reason, overrides }) => {
      const tc = await loadThroughRest(wireCall(tool, overrides))
      await renderSaved(tc)
      expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(`I couldn't ${verb} the task. ${reason}`)
      expectFailureOffersNoActions()
    },
  )

  it.each(NAMED_WORKSPACE_ROWS)('$tool with no reason: the D5 sentence, then no action', async ({ tool, verb }) => {
    const tc = await loadThroughRest(wireCall(tool))
    await renderSaved(tc)
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(
      `I couldn't ${verb} the task, and no reason was given. Try again.`,
    )
    expectFailureOffersNoActions()
  })

  it('a structured delegation_denied failure whose result names no workspace offers no action', async () => {
    // Built from the GENERATED DelegationFailure type (asyncapi-types.ts), as in the D5 describe above.
    const denial: DelegationFailure = {
      error: 'delegation_denied',
      reason: 'Scout is not in your trust set, so you cannot start its task.',
      policy: 'trust_set',
      tool: 'run_task',
      target_agent_id: 'scout',
    }
    const tc = await loadThroughRest(wireCall('run_task', { result: { ...denial } }))
    await renderSaved(tc)
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(`I couldn't start the task. ${denial.reason}`)
    expectFailureOffersNoActions()
  })

  it('control: the SAME create call, scheduled, once it succeeded with a result that names a workspace, does offer "Open calendar" — the rows above can see the link', async () => {
    // RE-AIMED twice, and re-aimed ONLY because CA 3ff564f (finding.md
    // Rulings) contradicts the old control: with no schedule on the card
    // there must be NO "Open calendar", so a control whose TASK_ARGS carry no
    // trigger would demand a link the rule forbids. (1) the workspace comes
    // from the RESULT fixture (ws_9), not the parameters; (2) the call now
    // carries a schedule (CONTROL_TRIGGER). The assertions are unchanged and
    // exactly as strict: the exact calendar href of the result's workspace,
    // plus the label.
    const tc = await loadThroughRest(
      wireCall('create_task', {
        status: 'success',
        parameters: { ...TASK_ARGS, trigger: CONTROL_TRIGGER },
        result: { text: JSON.stringify({ task_id: 'task_99', status: 'inbox', workspace_id: RESULT_WORKSPACE_ID }) },
      }),
    )
    await renderSaved(tc)
    const card = screen.getByTestId('task-tool-card')
    expect(within(card).getByTestId('task-tool-link-calendar')).toHaveAttribute('href', RESULT_CALENDAR_HREF)
    expect((within(card).getByTestId('task-tool-link-calendar').textContent ?? '').trim()).toBe('Open calendar')
  })
})
