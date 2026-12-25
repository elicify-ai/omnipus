/**
 * TaskToolUI.replay.test.tsx — issue #1683 / Team B WP-1 (RED), replay half.
 *
 * Founder decision 2026-11-07 (T1 A): the readable task-tool card works LIVE
 * AND ON HISTORY REPLAY. The replay surface is ToolCallBadge (the historical
 * list renderer — its ONE caller is MessageItem's live/historical list), and
 * a dedicated per-tool card is delivered there the same way set_goal's is:
 * the component file exports the presentational block, ToolCallBadge routes
 * the tool to it before the generic rendering (ToolCallBadge.tsx::set_goal
 * early-return precedent).
 *
 * RED route chosen: the REGISTERED-SURFACE route. ToolCallBadge exists TODAY
 * and renders a replayed task call as the generic raw-JSON badge — exactly
 * what the founder decision removes — so every test here fails on
 * ASSERTIONS (card missing AND raw badge present), naming the defect, not on
 * an import. (The live half, TaskToolUI.live-wiring.test.tsx, covers the
 * four live registrations via the import route.)
 *
 * ORACLES: founder decision (issue #1683) — same card on replay; plan §4.2
 * WP-1 (f) "Replay renders the same card as live" and (h); the result-shape
 * table in SetGoalToolUI.tsx's file doc comment (live = JSON string, replay
 * = `{ text: "<json>" }` envelope, some paths already-parsed object) — the
 * card must render from all three, or a card that renders live vanishes
 * after a reload (the pre-S12 regression). Once-trigger zone rule — C1 B,
 * founder decision 2026-11-07 11:16Z: a ONCE trigger shows the VIEWER's own
 * local time (task detail panel's existing display,
 * src/components/workspaces/taskFormFields.ts:135, used at
 * TaskDetailPanel.tsx:1034), never the trigger-zone time; recurring keeps
 * the founder example "every Monday at 09:00 (Berlin time)" (trigger zone).
 * The viewer zone is deterministically UTC via the repo's test pin
 * (vite.config.ts:264: TZ 'UTC', LC_ALL 'en-US').
 *
 * TEST-ID contract: see TaskToolUI.live-wiring.test.tsx's header — both
 * paths render the SAME test ids, which is how "same card" is asserted here.
 *
 * ROUND-4 additions (team-lead decisions on the CHECK FAIL report; oracles
 * are the decisions and the voice rules, never the card's output): D3's
 * exact create heading is pinned on the replay path too; D4's warning text
 * is pinned EXACTLY here as well as live; D6's link copy is pinned beside
 * the unchanged href assertions; D7's role="alert" failure semantics hold
 * on replay like live. The REAL saved-history dispatcher pin (D1) lives in
 * TaskToolUI.historical.test.tsx — this file stays on ToolCallBadge.
 *
 * ROUND-5b additions — RE-AIMED 2026-12-04 (CA decision + finding.md Rulings;
 * they supersede the Q1 A / Q2 C link rule): the links follow ONLY the
 * workspace the task tool RESULT carries — no /tasks fallback, no args
 * fallback — and a result without workspace_id draws no links at all.
 */

import { describe, it, expect } from 'vitest'
import { screen, within } from '@testing-library/react'
import { renderWithTaskRouter } from '../../../../tests/task-tool-card/router'
import type { ToolCall } from '@/lib/api'

import { ToolCallBadge } from '../ToolCallBadge'

// ── fixtures (same instant as the live half: Mon 2026-11-09 09:00 Berlin =
// 08:00 UTC; vitest pins TZ=UTC + en-US) ─────────────────────────────────────
const MON_0900_BERLIN_MS = Date.UTC(2026, 10, 9, 8, 0, 0)
const RECURRING_TRIGGER = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: MON_0900_BERLIN_MS, tz: 'Europe/Berlin' },
}
// once: the tz stays so the trigger's zone (Europe/Berlin) DIFFERS from the
// pinned viewer zone (UTC, vite.config.ts:264) — under C1 B (founder
// 2026-11-07 11:16Z) the card must format the instant in the VIEWER's zone
// (08:00); an implementation that formats in the trigger's zone (09:00)
// fails the once test below.
const ONCE_TRIGGER = { type: 'once', config: { at_ms: MON_0900_BERLIN_MS, tz: 'Europe/Berlin' } }
const BASE_ARGS = {
  title: 'Weekly report',
  prompt: 'Write the weekly report',
  workspace_id: 'ws_1',
  agent_id: 'agent_mia',
}
const ARGS_CREATE = { ...BASE_ARGS, trigger: RECURRING_TRIGGER }
const ARGS_UPDATE = { task_id: 'task_1', ...BASE_ARGS, trigger: RECURRING_TRIGGER }
// Round 5b / Q2 C: the same create / update calls with NO workspace_id (the real
// tools take it as optional — absent or null = the agent's own workspace,
// pkg/tools/task.go::resolveTargetWorkspace — and run_task / delete_task take only
// task_id), plus the link targets the decisions name, as literals.
const NO_WORKSPACE_BASE = { title: 'Weekly report', prompt: 'Write the weekly report', agent_id: 'agent_mia' }
const ARGS_CREATE_NO_WS = { ...NO_WORKSPACE_BASE, trigger: RECURRING_TRIGGER }
const ARGS_UPDATE_NO_WS = { task_id: 'task_1', ...NO_WORKSPACE_BASE, trigger: RECURRING_TRIGGER }
// RE-AIMED (CA ruling 2026-12-04, finding.md Rulings — supersedes Q2 C): the
// links follow ONLY the workspace the RESULT carries; there is no /tasks
// fallback and no args fallback. The positive-fixture workspace (ws_9) is
// deliberately different from the ws_1 the call params name, so an
// implementation that still reads the params renders ws_1 and fails.
const RESULT_WORKSPACE_ID = 'ws_9'
const RESULT_TASKS_HREF = '/workspaces/ws_9/chat?panel=tasks'
const RESULT_CALENDAR_HREF = '/workspaces/ws_9/calendar'
const NO_LINK_WHY =
  'the result names no workspace, so there is no "Open tasks" link (no /tasks fallback, no args fallback)'

const RESULT_CREATE = JSON.stringify({ task_id: 'task_1', status: 'inbox' })
// The success result shape the fixed server sends (workspace_id added), used
// where a link must EXIST.
const RESULT_CREATE_WS = JSON.stringify({ task_id: 'task_1', status: 'inbox', workspace_id: RESULT_WORKSPACE_ID })
const RESULT_UPDATE = JSON.stringify({ task_id: 'task_1', status: 'inbox', updated_fields: ['trigger'] })
const RESULT_RUN = JSON.stringify({ task_id: 'task_1', status: 'running', session_id: 'sess_1' })
const RESULT_DELETE = JSON.stringify({ deleted: 'task_1' })
const RESULT_UPDATE_WARN = JSON.stringify({
  task_id: 'task_1',
  status: 'inbox',
  updated_fields: ['trigger'],
  schedule_sync_warning:
    'the trigger was saved on the task, but its schedule could not be re-armed (scheduler unreachable); the saved trigger stays authoritative — re-save the schedule or restart the gateway',
})

// r17 §7.10 foreign-trigger refusal tail.
const FOREIGN_REFUSAL =
  'A task for another workspace can\'t have a schedule. Nothing was created.'

type ToolCallWithId = ToolCall & { call_id: string }

function makeTaskCall(overrides: Partial<ToolCallWithId>): ToolCallWithId {
  return {
    id: 'tc_1',
    call_id: 'tc_1',
    tool: 'create_task',
    params: ARGS_CREATE,
    status: 'success',
    duration_ms: 12,
    ...overrides,
  }
}

// ── (f) replay renders the same card as live ────────────────────────────────
describe('case (f) — history replay renders the same readable card', () => {
  it('a replayed create_task renders the card — not the raw-JSON generic badge', async () => {
    // The persisted shape: every plain-text tool result is stored under the
    // `{ text: "<payload json>" }` envelope and replay forwards it unchanged.
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ result: { text: RESULT_CREATE } })} />)
    const card = screen.getByTestId('task-tool-card')
    const schedule = within(card).getByTestId('task-tool-schedule')
    expect(schedule.textContent ?? '').toMatch(/0?9[:.]00/)
    expect(card.textContent ?? '').toMatch(/berlin/i)
    expect((card.textContent ?? '')).toContain('Weekly report')
    // The raw-JSON generic badge must be GONE for a task tool on replay.
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it.each([
    ['envelope shape', { text: RESULT_CREATE }],
    ['live-style JSON string shape', RESULT_CREATE],
    ['already-parsed object shape', JSON.parse(RESULT_CREATE)],
  ])('renders the card for the %s result shape (same card as live)', async (_name, result) => {
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ result })} />)
    const card = screen.getByTestId('task-tool-card')
    expect(within(card).getByTestId('task-tool-schedule')).toBeTruthy()
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
  })

  it('replay card links carry the same route-truth targets as live, at the workspace the RESULT carries', async () => {
    // RE-AIMED (CA ruling 2026-12-04): the workspace comes from the result
    // fixture (ws_9), not the params (ws_1) — an args-reading replay renders
    // ws_1 and fails.
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ result: { text: RESULT_CREATE_WS } })} />)
    const card = screen.getByTestId('task-tool-card')
    expect(within(card).getByTestId('task-tool-link-open')).toHaveAttribute('href', RESULT_TASKS_HREF)
    expect(within(card).getByTestId('task-tool-link-calendar')).toHaveAttribute('href', RESULT_CALENDAR_HREF)
    // Round 4 / D6 parity: the copy names the destination, live and replay.
    expect((within(card).getByTestId('task-tool-link-open').textContent ?? '').trim()).toBe('Open tasks')
    expect((within(card).getByTestId('task-tool-link-calendar').textContent ?? '').trim()).toBe('Open calendar')
  })

  it('a replayed once trigger shows the VIEWER-local time, not the trigger-zone time (C1 B)', async () => {
    // C1 B (founder 2026-11-07 11:16Z) on the replay path too: the detail
    // panel's display (taskFormFields.ts:135) formats in the viewer's zone;
    // with the pinned viewer UTC the fixture instant (09:00 Europe/Berlin)
    // must read 08:00, and 09:00 must not appear. Use the process-start pin
    // (src/lib/calendar/eventMapping.test.ts:289–297; vite.config.ts:264),
    // not a runtime TZ override.
    expect(Intl.DateTimeFormat().resolvedOptions().timeZone).toBe('UTC')
    await renderWithTaskRouter(
      <ToolCallBadge
        toolCall={makeTaskCall({
          params: { ...BASE_ARGS, trigger: ONCE_TRIGGER },
          result: { text: RESULT_CREATE },
        })}
      />,
    )
    const card = screen.getByTestId('task-tool-card')
    const schedule = within(card).getByTestId('task-tool-schedule')
    // Same viewer-local date as the detail panel: 9 November 2026. Accept
    // date-part ordering as in src/components/ui/date-picker.test.tsx:27–39.
    expect(schedule.textContent ?? '').toMatch(/2026/)
    expect(schedule.textContent ?? '').toMatch(/\b(?:Nov(?:ember)?\s+0?9|0?9\s+Nov(?:ember)?|11\/0?9\/2026|2026-11-09)\b/i)
    expect(schedule.textContent ?? '').toMatch(/(^|\D)0?8[:.]00/)
    expect(schedule.textContent ?? '').not.toMatch(/(^|\D)0?9[:.]00/)
  })

  it('a replayed refused create shows the refusal — never a success card ((h) parity)', async () => {
    await renderWithTaskRouter(
      <ToolCallBadge
        toolCall={makeTaskCall({ status: 'error', error: FOREIGN_REFUSAL, result: undefined })}
      />,
    )
    expect(screen.getByText(/Nothing was created/)).toBeTruthy()
    // Round 4 / D7 parity: the failure carries the catalogued error
    // semantics on replay too. RED today: no role="alert" exists.
    expect(screen.getByRole('alert').textContent ?? '').toContain('Nothing was created')
    expect(screen.queryByTestId('task-tool-schedule')).toBeNull()
    // RE-AIMED (CA ruling 2026-12-04, finding.md Rulings D1): this failure's
    // result carries no workspace (result undefined; the reason lives in the
    // error field), so the replayed card draws no "Open tasks" link — the
    // params' ws_1 is never a fallback.
    expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
    expect(screen.queryByTestId('task-tool-verb')).toBeNull()
  })

  it('a replayed update keeps the saved-but-not-active warning ((d) parity)', async () => {
    await renderWithTaskRouter(
      <ToolCallBadge
        toolCall={makeTaskCall({
          tool: 'update_task',
          params: ARGS_UPDATE,
          result: { text: RESULT_UPDATE_WARN },
        })}
      />,
    )
    const card = screen.getByTestId('task-tool-card')
    // Round 4 / D4 parity: the warning text is pinned EXACTLY on replay,
    // matching the live case (d) — an opposite-meaning text fails here too.
    // RED today: the current copy differs.
    expect((within(card).getByTestId('task-tool-schedule-warning').textContent ?? '').trim()).toBe(
      "I saved the task, but its schedule isn't active. The saved schedule is still the one to use. Open Calendar and save it again.",
    )
    expect(within(card).getByTestId('task-tool-verb')).toBeTruthy()
  })

  it("a replayed create's heading is exactly the scheduled-create heading (D3 parity)", async () => {
    // Round 4 / D3 on the replay path: same exact heading as live for a
    // create with a schedule. RED today: "Task scheduled".
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ result: { text: RESULT_CREATE } })} />)
    const card = screen.getByTestId('task-tool-card')
    expect((within(card).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I scheduled the task')
  })
})

// ── Round 5 / D8 — a replayed failed call with a KNOWN reason ───────────────
//
// Team-lead decisions D5 (reaffirmed) and D8 (2026-11-08) are the oracle:
//  - D5: the no-reason sentence appears ONLY when no reason exists anywhere. A
//    reason counts when it is the call's error field, a string result, a
//    {text} result, or the `reason` of a generated structured tool failure
//    (delegation_denied).
//  - D8: with a known reason the card shows "I couldn't <verb> the task.
//    <reason>" (verb create / update / start / delete; reason UNCHANGED), keeps
//    the "Open tasks" link, and the alert stays role="alert".
// This file stays on ToolCallBadge (the replay badge). The saved-history
// dispatcher and the REST adapter are pinned in TaskToolUI.historical.test.tsx
// and TaskToolUI.rest-history.test.tsx. The link's TARGET was RE-AIMED (CA
// ruling 2026-12-04, finding.md Rulings D1 — supersedes the Q2 C href column):
// these failures' results carry no workspace, so every row pins NO "Open
// tasks" link — the params' ws_1 and /tasks fallbacks the old rows pinned are
// both gone.
describe('Round 5 / D8 — a replayed failed call with a known reason', () => {
  const NO_REASON_RE = /no reason was given/i
  const SUCCESS_HEADING_RE = /^(I (scheduled|created|updated|started|deleted) the task|The task is already running)$/

  // RE-AIMED (CA ruling 2026-12-04, finding.md Rulings D1): these failures'
  // results carry no workspace (a stored error, a {text} envelope, a reason
  // string, result undefined, or a structured denial), so the ruled outcome
  // is NO "Open tasks" link — the old href expectation (the params' ws_1
  // panel, or /tasks) is gone with the fallbacks it pinned.
  const ROWS: Array<{ tool: string; verb: string; params: Record<string, unknown>; reason: string }> = [
    {
      tool: 'create_task',
      verb: 'create',
      params: ARGS_CREATE,
      reason: 'agent "agent_zz" is not a member of this workspace.',
    },
    { tool: 'update_task', verb: 'update', params: ARGS_UPDATE, reason: 'task not found: task_99' },
    {
      tool: 'run_task',
      verb: 'start',
      params: { task_id: 'task_1' },
      reason: 'task "task_1" is blocked on an unmet dependency; it becomes runnable automatically once its blockers complete',
    },
    {
      tool: 'delete_task',
      verb: 'delete',
      params: { task_id: 'task_1' },
      reason: 'Task task_1 was already deleted',
    },
  ]

  function expectKnownReasonFailure(verb: string, reason: string): void {
    const sentence = screen.getByText(`I couldn't ${verb} the task. ${reason}`)
    expect(sentence.closest('[role="alert"]'), 'the sentence sits in the catalogued error region (D7/D8)').not.toBeNull()
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'the failure result names no workspace, so there is no "Open tasks" link (no /tasks fallback, no args fallback)',
    ).toBeNull()
    // D5: a call that has a reason never claims it has none.
    expect(screen.queryByText(NO_REASON_RE)).toBeNull()
    expect(screen.queryByTestId('tool-call-badge')).toBeNull()
    expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
    expect(screen.queryByTestId('task-tool-schedule')).toBeNull()
    expect(screen.queryByText(SUCCESS_HEADING_RE)).toBeNull()
  }

  it.each(ROWS)('$tool: a stored error field is shown after "I couldn\'t $verb the task."', async ({ tool, verb, params, reason }) => {
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool, params, status: 'error', error: reason, result: undefined })} />)
    expectKnownReasonFailure(verb, reason)
  })

  it.each(ROWS)('5a, $tool: a reason carried only in a {text} result gets the same framing', async ({ tool, verb, params, reason }) => {
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool, params, status: 'error', result: { text: reason } })} />)
    expectKnownReasonFailure(verb, reason)
  })

  it.each(ROWS)('$tool: a reason carried as a string result gets the same framing', async ({ tool, verb, params, reason }) => {
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool, params, status: 'error', result: reason })} />)
    expectKnownReasonFailure(verb, reason)
  })

  it('D5: the reason field of a structured delegation_denied failure counts as a reason', async () => {
    // Shaped by the generated DelegationFailure contract (asyncapi.yaml) and
    // pkg/tools/result.go::DelegationDeniedResult — not by the card's code.
    const denial = {
      error: 'delegation_denied',
      reason: 'Scout is not in your trust set, so you cannot start its task.',
      policy: 'trust_set',
      tool: 'run_task',
      target_agent_id: 'scout',
    }
    await renderWithTaskRouter(
      <ToolCallBadge
        toolCall={makeTaskCall({
          tool: 'run_task',
          params: { task_id: 'task_1', workspace_id: 'ws_1' },
          status: 'error',
          result: denial,
        })}
      />,
    )
    expectKnownReasonFailure('start', denial.reason)
  })

  // RE-AIMED (CA ruling 2026-12-04): with no error and no result there is no
  // workspace anywhere, so the D5 control pins NO link (the params' ws_1 is
  // never a fallback); the sentence assertions are unchanged.
  it('D5 control: with no error and no result the no-reason sentence is still shown (the checks above can tell the two apart)', async () => {
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool: 'update_task', params: ARGS_UPDATE, status: 'error', result: undefined })} />)
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(
      "I couldn't update the task, and no reason was given. Try again.",
    )
    expect(screen.queryByText(/^I couldn't update the task\. /)).toBeNull()
    expect(screen.queryByTestId('task-tool-link-open'), NO_LINK_WHY).toBeNull()
  })
})

// ── RE-AIMED — a replayed call whose result names no workspace ─────────────
//
// RE-AIMED (CA ruling 2026-12-04, finding.md Rulings — supersedes the Q1 A /
// Q2 C link oracle): these rows render workspace-LESS results (old saved
// shapes and failures), so the ruled outcome is NO links at all. The failure
// rows pin the alert and the reason it carries, not the D8 framing (the
// round-5 describe above owns that). RED on the pre-fix code, which renders
// the /tasks link on every row here.
// RE-AIMED (CA ruling 2026-12-04, finding.md Rulings — supersedes Q2 C as the
// link oracle): these rows render workspace-LESS results (old saved shapes and
// failures), so the ruled outcome is NO links at all — the /tasks fallback and
// the params fallback the old rows pinned are both gone. The ruled positive
// case (a result WITH workspace_id) is pinned by the ws_9-fixture rows above
// and in TaskToolUI.result-workspace.test.tsx.
describe('RE-AIMED — a replayed call whose result names no workspace draws no links', () => {
  const NO_WORKSPACE_ROWS: Array<{
    tool: string
    params: Record<string, unknown>
    reason: string
    noReason: string
    result: string
  }> = [
    {
      tool: 'create_task',
      params: ARGS_CREATE_NO_WS,
      reason: 'agent "agent_zz" is not a member of this workspace.',
      noReason: "I couldn't create the task, and no reason was given. Try again.",
      result: RESULT_CREATE,
    },
    {
      tool: 'update_task',
      params: ARGS_UPDATE_NO_WS,
      reason: 'task not found: task_99',
      noReason: "I couldn't update the task, and no reason was given. Try again.",
      result: RESULT_UPDATE,
    },
    {
      tool: 'run_task',
      params: { task_id: 'task_1' },
      reason: 'task "task_1" is blocked on an unmet dependency; it becomes runnable automatically once its blockers complete',
      noReason: "I couldn't start the task, and no reason was given. Try again.",
      result: RESULT_RUN,
    },
    {
      tool: 'delete_task',
      params: { task_id: 'task_1' },
      reason: 'Task task_1 was already deleted',
      noReason: "I couldn't delete the task, and no reason was given. Try again.",
      result: RESULT_DELETE,
    },
  ]

  // RE-AIMED helper (CA ruling 2026-12-04): no result workspace ⇒ no links.
  function expectNoTaskLinks(): void {
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'the result names no workspace, so there is no "Open tasks" link (no /tasks fallback, no args fallback)',
    ).toBeNull()
    expect(screen.queryByTestId('task-tool-link-calendar')).toBeNull()
  }

  it.each(NO_WORKSPACE_ROWS)(
    '$tool: a failed call with a stored reason and a workspace-less result draws no task link and no calendar link',
    async ({ tool, params, reason }) => {
      await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool, params, status: 'error', error: reason, result: undefined })} />)
      expect(screen.getByRole('alert').textContent ?? '').toContain(reason)
      expect(screen.queryByTestId('tool-call-badge')).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
      expectNoTaskLinks()
    },
  )

  it.each(NO_WORKSPACE_ROWS)(
    '$tool: a failed call with no reason and a workspace-less result keeps the D5 sentence and draws no task link',
    async ({ tool, params, noReason }) => {
      await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool, params, status: 'error', result: undefined })} />)
      expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(noReason)
      expect(screen.queryByTestId('tool-call-badge')).toBeNull()
      expect(screen.queryByTestId('tool-call-compact-line')).toBeNull()
      expectNoTaskLinks()
    },
  )

  it.each(NO_WORKSPACE_ROWS)(
    '$tool: a successful call whose saved result names no workspace draws no task link and no calendar link',
    async ({ tool, params, result }) => {
      await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool, params, result: { text: result } })} />)
      const card = screen.getByTestId('task-tool-card')
      expect(
        within(card).queryByTestId('task-tool-link-open'),
        'an old saved result names no workspace, so the card draws no "Open tasks" link',
      ).toBeNull()
      expect(within(card).queryByTestId('task-tool-link-calendar')).toBeNull()
    },
  )
})

// ── RE-AIMED from Round 6 / R3-2 — a replayed failed call whose result carries no workspace offers no action ──
//
// The R3-2 failure view ("only 'Open tasks', with no 'Open calendar'") is
// superseded for the link TARGET by the CA ruling 2026-12-04 / finding.md
// Rulings D1: the "Open tasks" link exists only when the failure RESULT
// carries a workspace. The rows name a workspace in their PARAMS (create_task
// and update_task take workspace_id as an optional parameter) but carry the
// reason the three ways a saved call can carry one — all workspace-less — so
// the ruled outcome is NO action beside the alert at all.
describe('RE-AIMED — a replayed failed call whose result carries no workspace offers no action', () => {
  /** The ruled failure view for a workspace-less result: the alert alone — no "Open tasks", no calendar link or text anywhere. */
  function expectFailureOffersNoActions(): void {
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'the failure result names no workspace, so there is no "Open tasks" link (no /tasks fallback, no args fallback)',
    ).toBeNull()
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
    { tool: 'create_task', verb: 'create', params: ARGS_CREATE, reason: 'agent "agent_zz" is not a member of this workspace.' },
    { tool: 'update_task', verb: 'update', params: ARGS_UPDATE, reason: 'task not found: task_99' },
  ]

  // The three places a saved call keeps its reason: the stored error field, a {text} result, a string result.
  const REASON_CARRIERS: Array<{ carrier: string; shape: (reason: string) => Partial<ToolCallWithId> }> = [
    { carrier: 'the stored error field', shape: (reason) => ({ error: reason, result: undefined }) },
    { carrier: 'a {text} result', shape: (reason) => ({ result: { text: reason } }) },
    { carrier: 'a string result', shape: (reason) => ({ result: reason }) },
  ]
  const WITH_REASON_ROWS = NAMED_WORKSPACE_ROWS.flatMap((row) =>
    REASON_CARRIERS.map((carrier) => ({ ...row, carrier: carrier.carrier, overrides: carrier.shape(row.reason) })),
  )

  it.each(WITH_REASON_ROWS)(
    '$tool, reason in $carrier: the D8 sentence, then no action',
    async ({ tool, verb, params, reason, overrides }) => {
      await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool, params, status: 'error', ...overrides })} />)
      expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(`I couldn't ${verb} the task. ${reason}`)
      expectFailureOffersNoActions()
    },
  )

  it.each(NAMED_WORKSPACE_ROWS)('$tool with no reason: the D5 sentence, then no action', async ({ tool, verb, params }) => {
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ tool, params, status: 'error', result: undefined })} />)
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(
      `I couldn't ${verb} the task, and no reason was given. Try again.`,
    )
    expectFailureOffersNoActions()
  })

  it('a structured delegation_denied failure whose result names no workspace offers no action', async () => {
    // Shaped by the generated DelegationFailure contract (asyncapi.yaml), as in the D5 row above.
    const denial = {
      error: 'delegation_denied',
      reason: 'Scout is not in your trust set, so you cannot start its task.',
      policy: 'trust_set',
      tool: 'run_task',
      target_agent_id: 'scout',
    }
    await renderWithTaskRouter(
      <ToolCallBadge
        toolCall={makeTaskCall({ tool: 'run_task', params: { task_id: 'task_1', workspace_id: 'ws_1' }, status: 'error', result: denial })}
      />,
    )
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(`I couldn't start the task. ${denial.reason}`)
    expectFailureOffersNoActions()
  })

  it('control: the SAME create call, once it succeeded with a result that names a workspace, does offer "Open calendar" — the rows above can see the link', async () => {
    // RE-AIMED: the workspace comes from the RESULT fixture (ws_9), not the params.
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ result: { text: RESULT_CREATE_WS } })} />)
    const card = screen.getByTestId('task-tool-card')
    expect(within(card).getByTestId('task-tool-link-calendar')).toHaveAttribute('href', RESULT_CALENDAR_HREF)
    expect((within(card).getByTestId('task-tool-link-calendar').textContent ?? '').trim()).toBe('Open calendar')
  })
})

// ── Round 6 / R3-3 — a full stop closes every schedule line, saved (replay) ─────────────────────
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
// The live card is pinned in TaskToolUI.live-wiring.test.tsx; this is the saved one, the replay badge.
describe('Round 6 / R3-3 — a full stop closes every schedule line, saved (replay)', () => {
  const LA_ZONE = 'America/Los_Angeles'
  const LA_DTSTART = Date.UTC(2026, 10, 9, 17, 0, 0) // 9 Nov 2026 09:00 in Los Angeles (PST, UTC-8)
  const SCHEDULE_ROWS: Array<{ label: string; trigger: unknown; line: string }> = [
    {
      label: 'a once schedule',
      trigger: ONCE_TRIGGER,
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

  it.each(SCHEDULE_ROWS)('$label: the replayed card line ends with one full stop', async ({ trigger, line }) => {
    await renderWithTaskRouter(<ToolCallBadge toolCall={makeTaskCall({ params: { ...BASE_ARGS, trigger }, result: { text: RESULT_CREATE } })} />)
    const schedule = (within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-schedule').textContent ?? '').trim()
    // Generic invariant first (a single closing full stop, never none and never two), then the exact line.
    expect(schedule, 'R3-3: one full stop closes the schedule line').toMatch(/[^.]\.$/)
    expect(schedule).toBe(line)
  })
})
