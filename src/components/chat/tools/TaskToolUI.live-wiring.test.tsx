/**
 * TaskToolUI.live-wiring.test.tsx — issue #1683 / Team B WP-1 (RED).
 *
 * Founder decision 2026-11-07 (T1 A): when an agent creates, changes, runs or
 * deletes a task, the chat shows a READABLE card instead of raw JSON — live
 * AND on history replay. This file is the LIVE half: it captures the
 * `makeAssistantToolUI` registrations for create_task / update_task /
 * run_task / delete_task from `./TaskToolUI` (the BrowserTool.live-wiring
 * precedent — the capture intercepts the native call inside the
 * `@/lib/assistant-tool-status` wrapper too, because the wrapper forwards the
 * config to the mocked `makeNativeToolUI`), then drives the founder's case
 * matrix (plan §4.2 WP-1 rows a–h) through the real AssistantUI render
 * contract `{args, result, status, isError}`.
 *
 * RED route chosen: the IMPORT route. There is no existing surface that
 * renders a task-tool card live — until TaskToolUI.tsx exists, this file
 * fails on the unresolved `./TaskToolUI` import. The replay half
 * (TaskToolUI.replay.test.tsx) rides the existing ToolCallBadge surface and
 * its RED is assertion-level instead (raw JSON rendered). Between the two
 * files every case has a red reason naming the missing feature.
 *
 * ORACLES (never the implementation):
 *  - Founder decision 2026-11-07 (issue #1683): readable card, plain-language
 *    schedule "every Monday at 09:00 (Berlin time)", never raw rule text.
 *  - Plan /workspace/logs/task-screens/plan.md §1.2 S1, §3 WP-1, §4.2 (a)–(h).
 *  - tool-parity-spec-r17.md §7.2 TK-30 (TaskTrigger wire shape), §7.9 (tool
 *    results), §7.10/§7.11 (refusal texts; schedule_sync_warning = saved but
 *    NOT re-armed, trigger stays authoritative). SHA-pinned copy read via
 *    `git show c43b15d:designs-20261029/tool-parity-spec-r17.md` (8e5be393…,
 *    the pin in docs/internal/specs/t8-red-traceability.md).
 *  - Route paths for the links: src/routes/_app/workspaces.$workspaceId.
 *    calendar.tsx (`/workspaces/$workspaceId/calendar`) and the tasks-panel
 *    deep link `/workspaces/$workspaceId/chat?panel=tasks` (the board route
 *    is a redirect stub TO exactly this URL:
 *    workspaces.$workspaceId.board.tsx::WorkspaceBoardRedirect).
 *  - Case (b) zone rule — C1 B, founder decision 2026-11-07 11:16Z: a ONCE
 *    trigger shows the VIEWER's own local time, the same way the task detail
 *    panel shows it today: src/components/workspaces/taskFormFields.ts:135
 *    (`Runs once — ${new Date(at).toLocaleString()}` — viewer locale, viewer
 *    zone), rendered in the panel at src/components/workspaces/
 *    TaskDetailPanel.tsx:1034. The card must show the same date and clock
 *    time for the same instant, and NOT the trigger-zone time.
 *  - Result payload SHAPES for fixtures only (production truth: pkg/tools/
 *    task.go create/update/delete, pkg/tools/run_task.go) — the assertions
 *    never depend on those payloads beyond using them as inputs.
 *
 * ROUND-4 oracles (team-lead decisions D3–D7 on the CHECK FAIL report;
 * voice rules: /workspace/logs/omnipus-voice-SKILL.md, founder rule
 * 2026-11-08 — in chat the agent speaks as "I", every failure ends with one
 * concrete way forward, plain and specific):
 *  - D3 exact headings per action: create WITH a schedule says
 *    "I scheduled the task"; create manual/without a trigger says
 *    "I created the task" and never claims scheduling; update/run/delete say
 *    "I updated the task" / "I started the task" / "I deleted the task".
 *    An already-running run_task is distinguishable on the wire TODAY:
 *    pkg/tools/run_task.go::TaskRunTool.Execute returns
 *    {"task_id","status","session_id","note":"already running"} for an
 *    in-progress task — its heading is "The task is already running".
 *  - D4 the saved-but-not-active warning text is pinned EXACTLY (live and
 *    replay): "I saved the task, but its schedule isn't active. The saved
 *    schedule is still the one to use. Open Calendar and save it again."
 *  - D5 a bare error (no reason given) says so per action:
 *    "I couldn't create/update/start/delete the task, and no reason was
 *    given. Try again." When the tool returns a reason, the reason is still
 *    shown (the existing refusal assertions pin its presence, not wording).
 *  - D6 the links say "Open tasks" and "Open calendar" (route-truth href
 *    assertions unchanged).
 *  - D7 the failure is rendered with the catalogued error semantics:
 *    role="alert" on the failure region (asserted via getByRole, not a CSS
 *    class).
 *  (D1 — the real history dispatcher — lives in
 *  TaskToolUI.historical.test.tsx; D2 — the end-date zone rule — in
 *  TaskToolUI.zone-anchor.test.tsx.)
 *
 * ROUND-5b oracles — RE-AIMED 2026-12-04 (CA decision + finding.md Rulings;
 * they supersede the Q1 A / Q2 C link rule of 2026-11-09):
 *  - the links follow ONLY the workspace the task tool RESULT carries — no
 *    /tasks fallback, no args fallback, no chat-workspace guess;
 *  - a result without workspace_id (old saved results, and failures, whose
 *    results carry no workspace) draws NO links at all;
 *  - a failure result that DOES carry a workspace keeps the link, pointed
 *    there (pinned in TaskToolUI.result-workspace.test.tsx).
 *
 * TEST-ID CONTRACT this suite pins (the card's observable interface — the
 * developer implements it; see ta-report.md):
 *   task-tool-card              card root (same on live and replay)
 *   task-tool-verb              the readable action verb line
 *   task-tool-schedule          the plain-language schedule line
 *   task-tool-schedule-warning  the saved-but-not-active warning (r17 §7.11)
 *   task-tool-link-open         "open the task" link
 *   task-tool-link-calendar     "show in calendar" link
 * Case (h) asserts visible refusal TEXT, not a test id — the failure
 * presentation is deliberately not over-constrained. (Round 4 / D7 adds ONE
 * semantic constraint on top: the failure region carries role="alert".)
 *
 * Vitest pins TZ=UTC and locale en-US for every test (vite.config.ts:264,
 * the repo's zone-sensitive-test pin), so the viewer zone is deterministically
 * UTC while the fixtures carry Europe/Berlin. The two cases lean OPPOSITE
 * ways, by founder decision:
 *  - recurring (case (a)): the schedule shows the TRIGGER's zone time — the
 *    founder's example "every Monday at 09:00 (Berlin time)" — so an
 *    implementation that formats in the viewer's zone renders 08:00 and fails.
 *  - once (case (b)): C1 B (founder 2026-11-07 11:16Z) — the VIEWER's own
 *    local time, exactly what the task detail panel shows today — so an
 *    implementation that formats in the TRIGGER's zone renders 09:00 and
 *    fails, and the 09:00 time must not appear at all.
 */

import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import type { ReactElement, ReactNode } from 'react'
import { renderWithTaskRouter } from '../../../../tests/task-tool-card/router'

type TaskRenderFn = (props: {
  args: unknown
  result: unknown
  status: { type: string; reason?: string }
  isError?: boolean
}) => ReactNode

const captured = vi.hoisted((): Record<string, TaskRenderFn | undefined> => ({}))

vi.mock('@assistant-ui/react', async (importOriginal) => {
  const original = await importOriginal<typeof import('@assistant-ui/react')>()
  return {
    ...original,
    makeAssistantToolUI: (config: Record<string, unknown>) => {
      if (typeof config.toolName === 'string') {
        captured[config.toolName] = config.render as TaskRenderFn
      }
      // Same dummy the dedicatedToolUIRegistration guard returns: the
      // component object itself is never rendered here.
      return () => null
    },
  }
})

// Static import — vi.mock intercepts makeAssistantToolUI before this runs, and
// importing the module executes its body, registering the four task tool UIs.
// RED TODAY: this import does not resolve — TaskToolUI.tsx does not exist yet.
import { TaskToolCardBlock } from './TaskToolUI'

// ── fixtures ────────────────────────────────────────────────────────────────
// 2026-11-09 is a Monday; Berlin is UTC+1 in November, so 09:00 Berlin is
// 08:00 UTC (Date.UTC is absolute — no host-zone dependency in the fixture).
const MON_0900_BERLIN_MS = Date.UTC(2026, 10, 9, 8, 0, 0)

// r17 §7.2 TK-30 wire shape: recurring = config.rrule + dtstart_ms + tz.
const RECURRING_TRIGGER = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: MON_0900_BERLIN_MS, tz: 'Europe/Berlin' },
}
// once = config.at_ms. The tz stays in the fixture so the trigger's zone
// (Europe/Berlin) DIFFERS from the pinned viewer zone (UTC, vite.config.ts:
// 264) — under C1 B (founder 2026-11-07 11:16Z) the card must format the
// instant in the VIEWER's zone (08:00), and an implementation that formats in
// the trigger's zone (09:00) fails case (b) below.
const ONCE_TRIGGER = { type: 'once', config: { at_ms: MON_0900_BERLIN_MS, tz: 'Europe/Berlin' } }

const BASE_ARGS = {
  title: 'Weekly report',
  prompt: 'Write the weekly report',
  workspace_id: 'ws_1',
  agent_id: 'agent_mia',
}
const ARGS_CREATE = { ...BASE_ARGS, trigger: RECURRING_TRIGGER }
const ARGS_ONCE = { ...BASE_ARGS, trigger: ONCE_TRIGGER }
const ARGS_UPDATE = { task_id: 'task_1', ...BASE_ARGS, trigger: RECURRING_TRIGGER }
const ARGS_RUN = { task_id: 'task_1' }
const ARGS_DELETE = { task_id: 'task_1' }
// Round 5b / Q2 C: the same create / update calls with NO workspace_id. The real
// tools take it as optional (absent or null = the agent's own workspace, pkg/tools/
// task.go::resolveTargetWorkspace), so this is the common shape, not an edge.
const NO_WORKSPACE_BASE = { title: 'Weekly report', prompt: 'Write the weekly report', agent_id: 'agent_mia' }
const ARGS_CREATE_NO_WS = { ...NO_WORKSPACE_BASE, trigger: RECURRING_TRIGGER }
const ARGS_UPDATE_NO_WS = { task_id: 'task_1', ...NO_WORKSPACE_BASE, trigger: RECURRING_TRIGGER }

// Tool RESULT fixtures — production truth (pkg/tools/task.go, run_task.go),
// used as inputs only. The live path carries the payload JSON as a STRING.
const RESULT_CREATE = JSON.stringify({ task_id: 'task_1', status: 'inbox' })
const RESULT_UPDATE = JSON.stringify({ task_id: 'task_1', status: 'inbox', updated_fields: ['trigger'] })
// Verbatim r17 §7.11 tool text (pkg/tools/task.go schedule_sync_warning): the
// task was saved but its schedule could NOT be re-armed — "saved but not
// active". The card's exact user-facing wording is an open question (report);
// this suite asserts the warning's PRESENCE by test id, per the brief.
const RESULT_UPDATE_WARN = JSON.stringify({
  task_id: 'task_1',
  status: 'inbox',
  updated_fields: ['trigger'],
  schedule_sync_warning:
    'the trigger was saved on the task, but its schedule could not be re-armed (scheduler unreachable); the saved trigger stays authoritative — re-save the schedule or restart the gateway',
})
const RESULT_RUN = JSON.stringify({ task_id: 'task_1', status: 'running', session_id: 'sess_1' })
// run_task's idempotent re-dispatch result: pkg/tools/run_task.go::
// TaskRunTool.Execute returns note "already running" (status in_progress)
// when the task is already in flight — the wire fact D3's second run heading
// is built on.
const RESULT_RUN_ALREADY = JSON.stringify({
  task_id: 'task_1',
  status: 'in_progress',
  session_id: 'sess_1',
  note: 'already running',
})
const RESULT_DELETE = JSON.stringify({ deleted: 'task_1' })

// r17 §7.10 refusal text for a foreign-trigger create — case (h) asserts the
// distinctive tail so the assertion is specific, not "some text rendered".
const FOREIGN_REFUSAL =
  'A task for another workspace can\'t have a schedule. Nothing was created.'

const COMPLETE = { type: 'complete' } as const

// RE-AIMED (CA ruling 2026-12-04, finding.md Rulings — supersedes Q2 C): the
// links follow ONLY the workspace the RESULT carries; there is no /tasks
// fallback and no args fallback. The positive-fixture workspace (ws_9) is
// deliberately different from the ws_1 the call args name, so an
// implementation that still reads the args renders ws_1 and fails.
const RESULT_WORKSPACE_ID = 'ws_9'
const RESULT_TASKS_HREF = '/workspaces/ws_9/chat?panel=tasks'
const RESULT_CALENDAR_HREF = '/workspaces/ws_9/calendar'
// The success result shape the fixed server sends (workspace_id added to the
// hand-built result, finding.md "Backend"), used where a link must EXIST.
const RESULT_CREATE_WS = JSON.stringify({ task_id: 'task_1', status: 'inbox', workspace_id: RESULT_WORKSPACE_ID })

// Raw rule text the founder decision bans from the card (T1 A: "never raw
// RRULE"; plan §1.2 S1 "never raw RRULE"; D8/D9: no raw cron/rule string).
const RAW_RULE_RE = /RRULE|FREQ=|BYDAY|BYMONTHDAY|DTSTART|COUNT=|UNTIL=|INTERVAL=|cron/i

function renderTaskTool(
  tool: string,
  args: unknown,
  result: unknown,
  opts?: { isError?: boolean; status?: { type: string; reason?: string } },
) {
  const renderFn = captured[tool]
  if (!renderFn) throw new Error(`no live registration captured for "${tool}"`)
  return renderWithTaskRouter(
    renderFn({ args, result, status: opts?.status ?? COMPLETE, isError: opts?.isError }) as ReactElement,
  )
}

// ── registrations ───────────────────────────────────────────────────────────
describe('task tool live registrations', () => {
  it.each(['create_task', 'update_task', 'run_task', 'delete_task'])(
    'registers a live render function for "%s"',
    (tool) => {
      expect(captured[tool]).toBeDefined()
    },
  )
})

// ── (a) recurring trigger: plain language, never raw rule ───────────────────
describe('case (a) — create_task with a recurring trigger', () => {
  it('renders the plain-language schedule (weekday, clock time, zone) and never the raw rule text', async () => {
    await renderTaskTool('create_task', ARGS_CREATE, RESULT_CREATE)
    const card = screen.getByTestId('task-tool-card')
    const schedule = within(card).getByTestId('task-tool-schedule')
    // Meaning-level assertions: the schedule names the weekday and the
    // schedule's own clock time in the trigger's zone (founder example:
    // "every Monday at 09:00 (Berlin time)"). Formats are deliberately not
    // pinned ("Monday" vs "Mon", "09:00" vs "9:00 AM").
    expect(schedule.textContent ?? '').toMatch(/mon/i)
    expect(schedule.textContent ?? '').toMatch(/0?9[:.]00/)
    const cardText = card.textContent ?? ''
    // The zone is named (founder example). "Berlin" matches both "Berlin
    // time" and a rendered "Europe/Berlin".
    expect(cardText).toMatch(/berlin/i)
    // Never the raw rule (founder T1 A; plan S1 "never raw RRULE").
    expect(cardText).not.toMatch(RAW_RULE_RE)
    // Brief (a): "no JSON braces".
    expect(cardText).not.toContain('{')
    expect(cardText).not.toContain('}')
    // The card is about the task: its title is visible (plan WP-1 "what").
    expect(cardText).toContain('Weekly report')
  })
})

// ── (b) once trigger: explicit date + VIEWER-local time (C1 B) ─────────────
describe('case (b) — create_task with a once trigger (C1 B: viewer-local time)', () => {
  it('shows an explicit date and the VIEWER-local clock time for the instant — never the trigger-zone time, raw epoch ms, or rule text', async () => {
    // Use the process-start TZ pin, not a runtime TZ override: see
    // src/lib/calendar/eventMapping.test.ts:289–297 and vite.config.ts:264.
    expect(Intl.DateTimeFormat().resolvedOptions().timeZone).toBe('UTC')
    await renderTaskTool('create_task', ARGS_ONCE, RESULT_CREATE)
    const card = screen.getByTestId('task-tool-card')
    const schedule = within(card).getByTestId('task-tool-schedule')
    const cardText = card.textContent ?? ''
    // C1 B requires the SAME viewer-local date, not merely the right year.
    // 2026-11-09T08:00Z is 9 November 2026 for the pinned UTC viewer. Accept
    // textual, local numeric, or ISO ordering without inventing display copy
    // (date-part precedent: src/components/ui/date-picker.test.tsx:27–39).
    expect(schedule.textContent ?? '').toMatch(/2026/)
    expect(schedule.textContent ?? '').toMatch(/\b(?:Nov(?:ember)?\s+0?9|0?9\s+Nov(?:ember)?|11\/0?9\/2026|2026-11-09)\b/i)
    // C1 B (founder 2026-11-07 11:16Z): a ONCE trigger shows the VIEWER's own
    // local time, the same way the task detail panel shows it today —
    // taskFormFields.ts:135 `Runs once — ${new Date(at).toLocaleString()}`
    // (viewer locale + viewer zone), rendered in the panel via
    // TaskDetailPanel.tsx:1034. The repo pins the test viewer zone and locale
    // globally (vite.config.ts:264: TZ 'UTC', LC_ALL 'en-US'), so for the
    // fixture instant (09:00 Europe/Berlin = 08:00 UTC) the card must show
    // 08:00. The (^|\D) guard keeps a wrong-zone "18:00" from matching.
    expect(schedule.textContent ?? '').toMatch(/(^|\D)0?8[:.]00/)
    // Kills the round-1 behaviour (trigger-zone formatting): the trigger's
    // zone clock time (09:00) must NOT be what is shown while the zones
    // differ.
    expect(schedule.textContent ?? '').not.toMatch(/(^|\D)0?9[:.]00/)
    // "Explicit" excludes the raw wire forms: no epoch-ms literal, no rule.
    expect(cardText).not.toMatch(/1[0-9]{12}/)
    expect(cardText).not.toMatch(RAW_RULE_RE)
    expect(cardText).not.toContain('{')
  })
})

// ── (c) manual / missing trigger: no schedule line ──────────────────────────
describe('case (c) — manual or missing trigger', () => {
  it.each([
    ['manual trigger', { ...BASE_ARGS, trigger: { type: 'manual', config: {} } }],
    ['no trigger key', { ...BASE_ARGS }],
  ])('renders the card with no schedule line and no invented schedule (%s)', async (_name, args) => {
    await renderTaskTool('create_task', args, RESULT_CREATE)
    const card = screen.getByTestId('task-tool-card')
    expect(within(card).queryByTestId('task-tool-schedule')).toBeNull()
    const cardText = card.textContent ?? ''
    // Nothing schedule-shaped is invented (plan WP-1: the card shows a
    // schedule only when the task carries one).
    expect(cardText).not.toMatch(/(mon|tues|wednes|thurs|fri|satur|sun)day|repeats|runs once|every/i)
    expect(cardText).not.toMatch(RAW_RULE_RE)
    // Round 4 / D3 (CHECK F3): an unscheduled create must not ANNOUNCE a
    // schedule either — its heading is exactly "I created the task" and the
    // word "schedul" never appears anywhere on the card. RED today: the
    // heading is "Task scheduled" for every create, which both the exact
    // equality and the negative reject.
    expect((within(card).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I created the task')
    expect(cardText).not.toMatch(/schedul/i)
  })
})

// ── (d) schedule_sync_warning: saved but not active ─────────────────────────
describe('case (d) — result carrying schedule_sync_warning', () => {
  it('shows the saved-but-not-active warning and stays a success card', async () => {
    await renderTaskTool('update_task', ARGS_UPDATE, RESULT_UPDATE_WARN)
    const card = screen.getByTestId('task-tool-card')
    // Round 4 / D4: the warning text is pinned EXACTLY, live and replay, so
    // an opposite-meaning text ("everything is active — no action needed",
    // CHECK's surviving p1 mutant) fails. The wording is the team-lead's
    // decision; the MEANING it protects is r17 §7.11: saved, schedule NOT
    // active, the saved schedule stays the one to use, one concrete remedy.
    const warning = within(card).getByTestId('task-tool-schedule-warning')
    expect((warning.textContent ?? '').trim()).toBe(
      "I saved the task, but its schedule isn't active. The saved schedule is still the one to use. Open Calendar and save it again.",
    )
    // The update still SUCCEEDED — the card keeps its readable verb (the
    // warning must not turn the card into a failure presentation).
    expect(within(card).getByTestId('task-tool-verb')).toBeTruthy()
  })
})

// ── (e) malformed trigger: generic chip fallback ────────────────────────────
describe('case (e) — malformed trigger falls back to the generic tool chip', () => {
  // Plan WP-1 contract: parse the trigger defensively with the generated
  // TaskTrigger schema and fall back to the generic chip when parsing fails.
  // These three shapes fail the generated schema (wrong type / bad enum /
  // wrong field type — schemas.ts TaskTrigger Zod).
  it.each([
    ['trigger is a string, not an object', { ...BASE_ARGS, trigger: 'every monday' }],
    ['trigger type outside the wire enum', { ...BASE_ARGS, trigger: { type: 'weekly', config: {} } }],
    ['recurring rrule is a number', { ...BASE_ARGS, trigger: { type: 'recurring', config: { rrule: 42 } } }],
  ])('renders the generic chip, no card, no invented schedule (%s)', async (_name, args) => {
    await renderTaskTool('create_task', args, RESULT_CREATE)
    // The generic chip is the fallback surface (no crash = render returned).
    expect(screen.getByTestId('tool-call-badge')).toBeTruthy()
    expect(screen.queryByTestId('task-tool-card')).toBeNull()
    expect(screen.queryByTestId('task-tool-schedule')).toBeNull()
  })

  it('a type-valid but schedule-less recurring trigger invents no concrete schedule', async () => {
    // Degenerate but schema-valid ({type:'recurring'} with no rule fields
    // passes the partial config schema): whatever surface renders, it must
    // not claim a concrete time or weekday it cannot know.
    await renderTaskTool('create_task', { ...BASE_ARGS, trigger: { type: 'recurring', config: {} } }, RESULT_CREATE)
    expect(screen.queryByTestId('task-tool-schedule')).toBeNull()
    const bodyText = document.body.textContent ?? ''
    expect(bodyText).not.toMatch(/0?[0-9]{1,2}[:.][0-9]{2}/)
    expect(bodyText).not.toMatch(/(mon|tues|wednes|thurs|fri|satur|sun)day|runs once/i)
  })
})

// ── (g) links: route-truth targets, named, keyboard-reachable ───────────────
describe('case (g) — card links to the task and the workspace calendar', () => {
  it('without a router, renders the heading and title without throwing or rendering task links', () => {
    // R2: the same named-workspace input gets both links in the router-present cases below.
    expect(() => render(
      <TaskToolCardBlock toolName="create_task" args={ARGS_CREATE} result={RESULT_CREATE} status={COMPLETE} />,
    )).not.toThrow()
    const card = screen.getByTestId('task-tool-card')
    expect((within(card).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe('I scheduled the task')
    expect(within(card).getByText('Weekly report', { exact: true })).toBeVisible()
    expect(within(card).queryByTestId('task-tool-link-open')).toBeNull()
    expect(within(card).queryByTestId('task-tool-link-calendar')).toBeNull()
    expect(within(card).queryAllByRole('link')).toHaveLength(0)
  })

  it('the open-task link targets the tasks-panel route, at the workspace the RESULT carries', async () => {
    // RE-AIMED (CA ruling 2026-12-04): the source of the workspace is the
    // result, so the fixture carries ws_9 while the args name ws_1 — an
    // args-reading implementation renders ws_1 and fails.
    await renderTaskTool('create_task', ARGS_CREATE, RESULT_CREATE_WS)
    const card = screen.getByTestId('task-tool-card')
    const open = within(card).getByTestId('task-tool-link-open')
    // Route truth: /workspaces/$workspaceId/chat?panel=tasks is the tasks
    // surface (the board route redirects to exactly this URL).
    expect(open, 'the link targets the tasks panel of the workspace the RESULT carries').toHaveAttribute(
      'href',
      RESULT_TASKS_HREF,
    )
  })

  it('the calendar link targets the calendar route of the workspace the RESULT carries', async () => {
    await renderTaskTool('create_task', ARGS_CREATE, RESULT_CREATE_WS)
    const card = screen.getByTestId('task-tool-card')
    const cal = within(card).getByTestId('task-tool-link-calendar')
    // Route truth: workspaces.$workspaceId.calendar.tsx; precedent link in
    // TaskDetailPanel's Trigger field targets the same route.
    expect(cal, 'the calendar link follows the result workspace (D3 A, same rule as Open tasks)').toHaveAttribute(
      'href',
      RESULT_CALENDAR_HREF,
    )
  })

  it('a result without workspace_id draws no links; with one, both links are named and keyboard-reachable', async () => {
    // RE-AIMED (CA ruling 2026-12-04): first, the old-shape result (no
    // workspace_id — an old saved result) must draw NO links at all; the
    // args' ws_1 is never a fallback. RED on the pre-fix code, which renders
    // the args' ws_1 links here.
    const first = await renderTaskTool('create_task', ARGS_CREATE, RESULT_CREATE)
    expect(
      within(screen.getByTestId('task-tool-card')).queryByTestId('task-tool-link-open'),
      'the result names no workspace, so the card draws no "Open tasks" link (no args fallback)',
    ).toBeNull()
    expect(
      within(screen.getByTestId('task-tool-card')).queryByTestId('task-tool-link-calendar'),
      'the result names no workspace, so the card draws no "Open calendar" link',
    ).toBeNull()
    first.unmount()
    // And with the workspace the fixed server sends, the links come back —
    // the original accessible-name and keyboard assertions, unchanged.
    await renderTaskTool('create_task', ARGS_CREATE, RESULT_CREATE_WS)
    const card = screen.getByTestId('task-tool-card')
    for (const id of ['task-tool-link-open', 'task-tool-link-calendar']) {
      const link = within(card).getByTestId(id)
      // Accessible name: a real anchor with non-empty, meaningful text.
      expect(link.tagName).toBe('A')
      const name = (link.textContent ?? '').trim()
      expect(name).not.toBe('')
      expect(name.toLowerCase()).not.toBe('here')
      // Keyboard: anchors are natively activatable — the one thing to rule
      // out is an explicit removal from the tab order.
      expect(link).not.toHaveAttribute('tabindex', '-1')
    }
    // Round 4 / D6 (voice rules 8/12: the label names the destination): the
    // first link opens the workspace TASKS PANEL (it does not select a task),
    // the second the workspace calendar.
    expect((within(card).getByTestId('task-tool-link-open').textContent ?? '').trim()).toBe('Open tasks')
    expect((within(card).getByTestId('task-tool-link-calendar').textContent ?? '').trim()).toBe('Open calendar')
  })
})

// ── (h) failure and refusal: never a success card ───────────────────────────
describe('case (h) — failed or refused call', () => {
  it('a refused create shows the refusal text and no success-card content', async () => {
    // r17 §7.10 foreign-trigger refusal — the tool's refusal sentence is the
    // call's outcome; isError marks it as a failure on the live path.
    await renderTaskTool('create_task', ARGS_CREATE, FOREIGN_REFUSAL, { isError: true })
    // The refusal itself is visible (its distinctive spec tail).
    expect(screen.getByText(/Nothing was created/)).toBeTruthy()
    // Round 4 / D7: the failure carries the catalogued error semantics —
    // role="alert" on the failure region — and the refusal is what it says.
    // RED today: the failure is a bare styled <p> with no role.
    expect(screen.getByRole('alert').textContent ?? '').toContain('Nothing was created')
    // …and nothing presents the call as a success: no schedule line, no
    // readable verb.
    expect(screen.queryByTestId('task-tool-schedule')).toBeNull()
    expect(screen.queryByTestId('task-tool-verb')).toBeNull()
    // RE-AIMED (CA ruling 2026-12-04, finding.md Rulings D1): the link follows
    // only the RESULT's workspace_id. This failure's result is the refusal
    // TEXT — it carries no workspace — so the card draws no "Open tasks" link
    // (the call's args' ws_1 is never a fallback). The D5 rows below re-aim
    // the same way.
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'the failure result names no workspace, so there is no "Open tasks" link (no /tasks fallback, no args fallback)',
    ).toBeNull()
  })

  // Round 4 / D5 + D7: a bare error (no result, no error text) says so IN THE
  // AGENT'S VOICE, per action, and always leaves one way forward (voice
  // rules 1, 7, 8). RED today: one generic "This task action did not
  // succeed." renders for every action. The old create-only absence
  // assertions are kept inside the it.each (nothing deleted — strengthened).
  //
  // RE-AIMED (CA ruling 2026-12-04, finding.md Rulings D1 — supersedes the
  // Q1 A/Q2 C target column): a bare error has NO result, so it names no
  // workspace, so the failure view draws NO "Open tasks" link — no /tasks
  // fallback (run_task / delete_task) and no args fallback (create_task /
  // update_task, whose ARGS name ws_1). The alert's whole text is still
  // pinned to the sentence (round 4, kept as it was).
  it.each([
    ['create_task', ARGS_CREATE, "I couldn't create the task, and no reason was given. Try again."],
    ['update_task', ARGS_UPDATE, "I couldn't update the task, and no reason was given. Try again."],
    ['run_task', ARGS_RUN, "I couldn't start the task, and no reason was given. Try again."],
    ['delete_task', ARGS_DELETE, "I couldn't delete the task, and no reason was given. Try again."],
  ])('a bare %s error names the action and the missing reason, and draws no task link', async (tool, args, expected) => {
    await renderTaskTool(tool, args, undefined, {
      isError: true,
      status: { type: 'incomplete', reason: 'error' },
    })
    // D7: the failure region is the catalogued error presentation (role).
    const alert = screen.getByRole('alert')
    // D5: the exact per-action fallback — an action-swapped or generic
    // string fails.
    expect((alert.textContent ?? '').trim()).toBe(expected)
    // …and nothing presents the call as a success: no schedule line, no
    // readable verb.
    expect(screen.queryByTestId('task-tool-schedule')).toBeNull()
    expect(screen.queryByTestId('task-tool-verb')).toBeNull()
    // RE-AIMED: with no result there is no workspace to open — no link.
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'a bare error carries no result, so no workspace and no "Open tasks" link',
    ).toBeNull()
  })
})

// ── Round 5 / D8 — a failed call with a KNOWN reason ────────────────────────
//
// Team-lead decisions D5 (reaffirmed) and D8 (2026-11-08), the oracle for
// every row here:
//  - D5: "I couldn't <verb> the task, and no reason was given. Try again."
//    appears ONLY when no reason exists anywhere. A reason counts when it is a
//    string result, a {text} result, the call's error field, or the `reason`
//    of a generated structured tool failure (delegation_denied).
//  - D8: with a known reason the card shows "I couldn't <verb> the task.
//    <reason>" — verb create / update / start / delete, reason the received
//    text UNCHANGED — keeps the "Open tasks" link, and the alert stays
//    role="alert".
// This file calls the CAPTURED render function with {args, result, status,
// isError}; the end-to-end carriers (REST history, the live adapter) are
// pinned in TaskToolUI.rest-history.test.tsx and TaskToolUI.live-failure.
// test.tsx. Each reason below has a lower-case start, an id, quotes or a
// trailing full stop, so a card that capitalises, trims, hides or rewrites it
// The link's TARGET was RE-AIMED (CA ruling 2026-12-04, finding.md Rulings
// D1 — supersedes the Q2 C href column): these failures' results carry no
// workspace (a reason string, a {text} envelope, no result, or a structured
// denial), so every row pins NO "Open tasks" link — the args' ws_1 and /tasks
// fallbacks the old rows pinned are both gone.
describe('Round 5 / D8 — a failed call with a known reason', () => {
  const NO_REASON_RE = /no reason was given/i
  const SUCCESS_HEADING_RE = /^(I (scheduled|created|updated|started|deleted) the task|The task is already running)$/

  // RE-AIMED (CA ruling 2026-12-04, finding.md Rulings D1): these failures'
  // results carry no workspace (a reason string, a {text} envelope, no result
  // at all, or a structured denial), so the ruled outcome is NO "Open tasks"
  // link — the old href expectation (the args' ws_1 panel, or /tasks) is gone
  // with the fallbacks it pinned.
  function expectKnownReasonFailure(verb: string, reason: string): void {
    const sentence = screen.getByText(`I couldn't ${verb} the task. ${reason}`)
    expect(sentence.closest('[role="alert"]'), 'the sentence sits in the catalogued error region (D7/D8)').not.toBeNull()
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'the failure result names no workspace, so there is no "Open tasks" link (no /tasks fallback, no args fallback)',
    ).toBeNull()
    // D5: a call that has a reason never claims it has none.
    expect(screen.queryByText(NO_REASON_RE)).toBeNull()
    // Never a success card, never a success heading.
    expect(screen.queryByTestId('task-tool-schedule')).toBeNull()
    expect(screen.queryByText(SUCCESS_HEADING_RE)).toBeNull()
  }

  const KNOWN_REASON_ROWS: Array<{ tool: string; verb: string; args: unknown; reason: string }> = [
    {
      tool: 'create_task',
      verb: 'create',
      args: ARGS_CREATE,
      reason: 'agent "agent_zz" is not a member of this workspace.',
    },
    { tool: 'update_task', verb: 'update', args: ARGS_UPDATE, reason: 'task not found: task_99' },
    {
      tool: 'run_task',
      verb: 'start',
      args: ARGS_RUN,
      reason: 'task "task_99" is blocked on an unmet dependency; it becomes runnable automatically once its blockers complete',
    },
    { tool: 'delete_task', verb: 'delete', args: ARGS_DELETE, reason: 'Task task_99 was already deleted' },
  ]

  it.each(KNOWN_REASON_ROWS)(
    '$tool: a string result that is a reason is shown after "I couldn\'t $verb the task."',
    async ({ tool, verb, args, reason }) => {
      await renderTaskTool(tool, args, reason, { isError: true })
      expectKnownReasonFailure(verb, reason)
    },
  )

  it.each(KNOWN_REASON_ROWS)(
    '5a, $tool: a reason carried only in a {text} result gets the same D8 framing',
    async ({ tool, verb, args, reason }) => {
      await renderTaskTool(tool, args, { text: reason }, { isError: true })
      expectKnownReasonFailure(verb, reason)
    },
  )

  it('5a: a {text}-only reason also frames when the part is merely incomplete (status error, no isError)', async () => {
    await renderTaskTool('run_task', ARGS_RUN, { text: 'task "task_99" not found' }, {
      status: { type: 'incomplete', reason: 'error' },
    })
    expectKnownReasonFailure('start', 'task "task_99" not found')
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
    await renderTaskTool('run_task', { ...ARGS_RUN, workspace_id: 'ws_1' }, denial, { isError: true })
    expectKnownReasonFailure('start', denial.reason)
  })

  // Round 5b / Q1 A: the two D5 controls below ALSO assert the "Open tasks" link
  // (added in place; the sentence assertions are unchanged).
  it('D5 control: with no reason anywhere the no-reason sentence is still shown (the checks above can tell the two apart)', async () => {
    await renderTaskTool('update_task', ARGS_UPDATE, undefined, { isError: true })
    const alert = screen.getByRole('alert')
    expect((alert.textContent ?? '').trim()).toBe("I couldn't update the task, and no reason was given. Try again.")
    expect(screen.queryByText(/^I couldn't update the task\. /)).toBeNull()
    // RE-AIMED (CA ruling 2026-12-04): no result, no workspace, no link.
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'a bare error carries no result, so no workspace and no "Open tasks" link',
    ).toBeNull()
  })

  it('D5 control: a {text} result that is only whitespace is not a reason — the no-reason sentence is still shown', async () => {
    await renderTaskTool('update_task', ARGS_UPDATE, { text: '   ' }, { isError: true })
    const alert = screen.getByRole('alert')
    expect((alert.textContent ?? '').trim()).toBe("I couldn't update the task, and no reason was given. Try again.")
    expect(screen.queryByText(/^I couldn't update the task\. /)).toBeNull()
    // RE-AIMED (CA ruling 2026-12-04): a workspace-less result, no link.
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'the failure result names no workspace, so there is no "Open tasks" link',
    ).toBeNull()
  })
})

// ── RE-AIMED: a call whose RESULT names no workspace (old saved results, failures) ──
//
// Oracle re-aimed by the CA ruling 2026-12-04 and the finding's Rulings
// (supersedes Q1 A/Q2 C as the link oracle):
//  - the links follow ONLY the workspace the task tool RESULT carries — no
//    fallback to the call's args, no chat-workspace guess, and the /tasks
//    route drops out of these cards entirely;
//  - a result without workspace_id (old saved results, and failures, whose
//    results carry no workspace by D1) draws NO links at all: no "Open
//    tasks", no "Open calendar";
//  - the ruled positive case (result carries workspace_id) is pinned by the
//    ws_9-fixture rows above and in TaskToolUI.result-workspace.test.tsx.
// A call with no workspace_id is the COMMON case, not an edge: run_task and
// delete_task take only task_id (pkg/tools/run_task.go::TaskRunTool.Parameters,
// pkg/tools/task.go::TaskDeleteTool.Parameters) and create_task / update_task take
// workspace_id as optional. The failure rows pin the alert's presence and what it
// says (the D5 sentence exactly; for a reason, that the reason is in it) but NOT the
// D8 framing — the round-5 describe above owns that — so each row goes red for the
// missing link alone. The calendar link is pinned absent here only where the call names
// no workspace. (Round 6 / R3-2: for a failure that DOES name one, the describe at the end
// of this file pins it absent too — the accepted failure view offers "Open tasks" only.)
describe('RE-AIMED — a call whose result names no workspace draws no links', () => {
  const NO_WORKSPACE_ROWS = [
    {
      tool: 'create_task',
      args: ARGS_CREATE_NO_WS,
      reason: 'agent "agent_zz" is not a member of this workspace.',
      noReason: "I couldn't create the task, and no reason was given. Try again.",
    },
    {
      tool: 'update_task',
      args: ARGS_UPDATE_NO_WS,
      reason: 'task not found: task_99',
      noReason: "I couldn't update the task, and no reason was given. Try again.",
    },
    {
      tool: 'run_task',
      args: ARGS_RUN,
      reason: 'task "task_99" is blocked on an unmet dependency; it becomes runnable automatically once its blockers complete',
      noReason: "I couldn't start the task, and no reason was given. Try again.",
    },
    {
      tool: 'delete_task',
      args: ARGS_DELETE,
      reason: 'Task task_99 was already deleted',
      noReason: "I couldn't delete the task, and no reason was given. Try again.",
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
    '$tool: a failed call with a reason and a workspace-less result draws no task link and no calendar link',
    async ({ tool, args, reason }) => {
      await renderTaskTool(tool, args, reason, { isError: true })
      expect(screen.getByRole('alert').textContent ?? '').toContain(reason)
      expectNoTaskLinks()
    },
  )

  it.each(NO_WORKSPACE_ROWS)(
    '$tool: a failed call with no reason and a workspace-less result keeps the D5 sentence and draws no task link',
    async ({ tool, args, noReason }) => {
      await renderTaskTool(tool, args, undefined, { isError: true })
      expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(noReason)
      expectNoTaskLinks()
    },
  )

  // Success state, RE-AIMED (CA ruling 2026-12-04): these rows render the
  // OLD result shapes (no workspace_id) — what a result saved before the fix
  // looks like — so the ruled outcome is NO links: no /tasks fallback, and no
  // link from the call's args. RED on the pre-fix code, which renders the
  // /tasks link here.
  it.each([
    ['create_task', ARGS_CREATE_NO_WS, RESULT_CREATE],
    ['update_task', ARGS_UPDATE_NO_WS, RESULT_UPDATE],
    ['run_task', ARGS_RUN, RESULT_RUN],
    ['delete_task', ARGS_DELETE, RESULT_DELETE],
  ])('%s: a successful call whose saved result names no workspace draws no task link and no calendar link', async (tool, args, result) => {
    await renderTaskTool(tool, args, result)
    const card = screen.getByTestId('task-tool-card')
    expect(
      within(card).queryByTestId('task-tool-link-open'),
      'an old saved result names no workspace, so the card draws no "Open tasks" link',
    ).toBeNull()
    expect(within(card).queryByTestId('task-tool-link-calendar')).toBeNull()
  })

  // Boundary (an EXTRAPOLATION of "carries no workspace_id", flagged in the round-5b
  // report for team-lead to confirm or strike): the real tools treat an absent or
  // null workspace_id as "my own workspace", and refuse an empty or blank one
  // (pkg/tools/task.go::resolveTargetWorkspace) — none of the three names a
  // workspace, and the failure's (missing) result names none either.
  it.each([
    { label: 'null', workspaceId: null },
    { label: 'an empty string', workspaceId: '' },
    { label: 'only blanks', workspaceId: '   ' },
  ])('a failed call whose workspace_id is $label names no workspace: no task link, no calendar link', async ({ workspaceId }) => {
    await renderTaskTool('create_task', { ...ARGS_CREATE_NO_WS, workspace_id: workspaceId }, undefined, { isError: true })
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(
      "I couldn't create the task, and no reason was given. Try again.",
    )
    expectNoTaskLinks()
  })
})

// ── verbs: each tool renders its own readable verb ──────────────────────────
describe('readable verb per task tool', () => {
  // Round 4 / D3: the heading is pinned EXACTLY per action, in the agent's
  // voice (voice rule 1) — swapping any two actions' headings, or falling
  // back to the round-1 neutral copy, fails. RED today: every heading is the
  // old neutral map entry (e.g. "Task scheduled").
  it.each([
    ['create_task', ARGS_CREATE, RESULT_CREATE, 'I scheduled the task'],
    ['update_task', ARGS_UPDATE, RESULT_UPDATE, 'I updated the task'],
    ['run_task', ARGS_RUN, RESULT_RUN, 'I started the task'],
    ['delete_task', ARGS_DELETE, RESULT_DELETE, 'I deleted the task'],
  ])('%s renders exactly its own heading', async (tool, args, result, expected) => {
    await renderTaskTool(tool, args, result)
    const card = screen.getByTestId('task-tool-card')
    const verb = within(card).getByTestId('task-tool-verb')
    expect((verb.textContent ?? '').trim()).toBe(expected)
  })

  it("create_task's verb announces scheduling for a SCHEDULED create (founder example; D3 exact form above)", async () => {
    await renderTaskTool('create_task', ARGS_CREATE, RESULT_CREATE)
    const card = screen.getByTestId('task-tool-card')
    const verb = within(card).getByTestId('task-tool-verb')
    expect((verb.textContent ?? '')).toMatch(/schedul/i)
  })

  it('run_task whose result says "already running" does not claim a new run was started (D3)', async () => {
    // The wire distinguishes the cases TODAY: pkg/tools/run_task.go::
    // TaskRunTool.Execute returns {"task_id","status","session_id",
    // "note":"already running"} for an in-progress task (its idempotent
    // re-dispatch), and a plain payload for a new run. The card must not
    // imply a new run in that case (CHECK voice inventory, run_task row).
    // RED today: the heading is "Task run started" for both results.
    await renderTaskTool('run_task', ARGS_RUN, RESULT_RUN_ALREADY)
    const card = screen.getByTestId('task-tool-card')
    expect((within(card).getByTestId('task-tool-verb').textContent ?? '').trim()).toBe(
      'The task is already running',
    )
  })

  it('each of the four tools renders its OWN verb — the four differ', async () => {
    const verbs: string[] = []
    const calls: Array<[string, unknown, unknown]> = [
      ['create_task', ARGS_CREATE, RESULT_CREATE],
      ['update_task', ARGS_UPDATE, RESULT_UPDATE],
      ['run_task', ARGS_RUN, RESULT_RUN],
      ['delete_task', ARGS_DELETE, RESULT_DELETE],
    ]
    for (const [tool, args, result] of calls) {
      const { unmount } = await renderTaskTool(tool, args, result)
      const card = screen.getByTestId('task-tool-card')
      verbs.push((within(card).getByTestId('task-tool-verb').textContent ?? '').trim())
      unmount()
    }
    expect(new Set(verbs).size).toBe(4)
  })
})

// ── RE-AIMED from Round 6 / R3-2 — a failed call whose RESULT carries no workspace offers no action ──
//
// The R3-2 failure view ("only 'Open tasks', with no 'Open calendar'") is
// superseded for the link TARGET by the CA ruling 2026-12-04 / finding.md
// Rulings D1: the "Open tasks" link exists only when the failure RESULT
// carries a workspace. Every row here carries its reason in a workspace-less
// result (a reason string, no result at all, or a structured denial) — the
// call args' ws_1 is never a fallback — so the ruled outcome is NO action
// beside the alert at all. (The ruled positive — a failure result WITH a
// workspace — is pinned in TaskToolUI.result-workspace.test.tsx.)
describe('RE-AIMED — a failed call whose result carries no workspace offers no action', () => {
  /** The ruled failure view for a workspace-less result: the alert alone — no "Open tasks", no calendar link or text anywhere. */
  function expectFailureOffersNoActions(): void {
    expect(
      screen.queryByTestId('task-tool-link-open'),
      'the failure result names no workspace, so there is no "Open tasks" link (no /tasks fallback, no args fallback)',
    ).toBeNull()
    expect(screen.queryByTestId('task-tool-link-calendar'), 'a failed call has no calendar link').toBeNull()
    expect(screen.queryByText(/open calendar/i), 'a failed call says nothing about opening the calendar').toBeNull()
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

  const NAMED_WORKSPACE_ROWS: Array<{ tool: string; verb: string; args: unknown; reason: string }> = [
    { tool: 'create_task', verb: 'create', args: ARGS_CREATE, reason: 'agent "agent_zz" is not a member of this workspace.' },
    { tool: 'update_task', verb: 'update', args: ARGS_UPDATE, reason: 'task not found: task_99' },
  ]

  it.each(NAMED_WORKSPACE_ROWS)('$tool with a reason: the D8 sentence, then no action', async ({ tool, verb, args, reason }) => {
    await renderTaskTool(tool, args, reason, { isError: true })
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(`I couldn't ${verb} the task. ${reason}`)
    expectFailureOffersNoActions()
  })

  it.each(NAMED_WORKSPACE_ROWS)('$tool with no reason: the D5 sentence, then no action', async ({ tool, verb, args }) => {
    await renderTaskTool(tool, args, undefined, { isError: true })
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(`I couldn't ${verb} the task, and no reason was given. Try again.`)
    expectFailureOffersNoActions()
  })

  it('a failure only the part status reports (incomplete, reason error) offers no action either', async () => {
    await renderTaskTool('update_task', ARGS_UPDATE, 'task not found: task_99', { status: { type: 'incomplete', reason: 'error' } })
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe("I couldn't update the task. task not found: task_99")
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
    await renderTaskTool('run_task', { ...ARGS_RUN, workspace_id: 'ws_1' }, denial, { isError: true })
    expect((screen.getByRole('alert').textContent ?? '').trim()).toBe(`I couldn't start the task. ${denial.reason}`)
    expectFailureOffersNoActions()
  })

  it('control: the SAME create call, once it succeeded and its result names a workspace, does offer "Open calendar" — the rows above can see the link', async () => {
    // RE-AIMED: the workspace comes from the RESULT fixture (ws_9), not the args.
    await renderTaskTool('create_task', ARGS_CREATE, RESULT_CREATE_WS)
    const card = screen.getByTestId('task-tool-card')
    expect(within(card).getByTestId('task-tool-link-calendar')).toHaveAttribute('href', RESULT_CALENDAR_HREF)
    expect((within(card).getByTestId('task-tool-link-calendar').textContent ?? '').trim()).toBe('Open calendar')
  })
})

// ── Round 6 / R3-3 — a full stop closes every schedule line, live ───────────────────────────────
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
// CHECK3 (R3-3, mutant m11) removed the full stop from the no-end repeating line and nothing noticed:
// only the end-dated line was ever pinned to end in one. The once rows are the RED for the developer.
// The viewer zone is the repo-wide vitest pin (TZ UTC, en-US; vite.config.ts::test.env).
describe('Round 6 / R3-3 — a full stop closes every schedule line, live', () => {
  const LA_ZONE = 'America/Los_Angeles'
  const LA_DTSTART = Date.UTC(2026, 10, 9, 17, 0, 0) // 9 Nov 2026 09:00 in Los Angeles (PST, UTC-8)
  const LA_NO_END_TRIGGER = { type: 'recurring', config: { rrule: 'FREQ=DAILY', dtstart_ms: LA_DTSTART, tz: LA_ZONE } }
  const LA_NO_END_LINE = 'Repeats every day at 09:00 (Los Angeles time).'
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
    { label: 'a repeating schedule with no end date', trigger: LA_NO_END_TRIGGER, line: LA_NO_END_LINE },
    {
      label: "the founder's weekly example (no end date)",
      trigger: RECURRING_TRIGGER,
      line: 'Repeats every week on Monday at 09:00 (Berlin time).',
    },
  ]

  it.each(SCHEDULE_ROWS)('$label: the live card line ends with one full stop', async ({ trigger, line }) => {
    await renderTaskTool('create_task', { ...BASE_ARGS, trigger }, RESULT_CREATE)
    const schedule = (within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-schedule').textContent ?? '').trim()
    // Generic invariant first (a single closing full stop, never none and never two), then the exact line.
    expect(schedule, 'R3-3: one full stop closes the schedule line').toMatch(/[^.]\.$/)
    expect(schedule).toBe(line)
  })

  it('the same holds for an update that carries the schedule (update_task renders the same line)', async () => {
    await renderTaskTool('update_task', { ...ARGS_UPDATE, trigger: LA_NO_END_TRIGGER }, RESULT_UPDATE)
    const schedule = (within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-schedule').textContent ?? '').trim()
    expect(schedule, 'R3-3: one full stop closes the schedule line').toMatch(/[^.]\.$/)
    expect(schedule).toBe(LA_NO_END_LINE)
  })

  // Boundary (an EXTRAPOLATION of "every schedule line", flagged in the round-6 report for team-lead
  // to confirm or strike): a once trigger whose time is not set yet still gets a schedule line — the
  // detail panel's "Runs once (time not yet set)" (taskFormFields.ts::scheduledTriggerSummary) — and it
  // is a schedule line, so the full stop closes it as well.
  it('boundary: a once schedule with no time yet reads "Runs once (time not yet set)." — the full stop closes it too', async () => {
    await renderTaskTool('create_task', { ...BASE_ARGS, trigger: { type: 'once', config: {} } }, RESULT_CREATE)
    const schedule = (within(screen.getByTestId('task-tool-card')).getByTestId('task-tool-schedule').textContent ?? '').trim()
    expect(schedule, 'R3-3 (boundary): one full stop closes the schedule line').toMatch(/[^.]\.$/)
    expect(schedule).toBe('Runs once (time not yet set).')
  })
})
