/**
 * TaskToolUI.result-workspace.test.tsx — RED tests for "task links in chat open
 * the wrong workspace" (Team B fix round, 4 Dec 2026).
 *
 * ORACLES (never the implementation):
 *  - Chief Architect decision 2026-12-04 (omnipus-coordination/decisions/
 *    2026-12-04-ca-chat-task-links-owner.md, 02:00Z): the card links to the
 *    workspace the task tool RESULT carries; no fallback chain — the chat
 *    workspace is a guess and is not used, and /tasks drops out of these cards.
 *  - Team B finding Rulings (omnipus-coordination/chat-task-links/finding.md,
 *    02:0xZ): the card treats a missing or malformed workspace_id in the result
 *    as "no link" — never a crash, never a guess — one test per case; a failure
 *    card has no link unless its result carries a workspace; old saved results
 *    without workspace_id show no link; "Open calendar" follows the same rule,
 *    following the result workspace.
 *  - Round 2, CA 3ff564f (finding.md Rulings, calendar narrowing): "Open
 *    calendar" shows ONLY when the card shows a schedule AND the result carries
 *    a workspace. Not on unscheduled, start (run) or delete cards.
 *  - session-core-spec.md C-TASK-TOOLS: the fixed server result carries the
 *    workspace the task actually belongs to.
 *
 * The unit under test is the real exported TaskToolCardBlock — the same
 * presentational card the live registration and the replay badge render — under
 * the repo's real-router render helper. The result-workspace fixture id (ws_9)
 * is deliberately DIFFERENT from the workspace the call args name (ws_1), so an
 * implementation that still reads the call's args renders ws_1 and fails.
 *
 * RED on release f5fa94e1d: the card reads workspace_id from the call's ARGS
 * (never the result) and falls back to /tasks, so every assertion here fails
 * naming the ruled behaviour.
 */

import { describe, it, expect } from 'vitest'
import { screen, within } from '@testing-library/react'
import type { ReactElement, ReactNode } from 'react'
import { renderWithTaskRouter } from '../../../../tests/task-tool-card/router'
import { TaskToolCardBlock } from './TaskToolUI'

// Mon 2026-11-09 09:00 Europe/Berlin = 08:00 UTC (the repo's zone-sensitive-test
// fixture instant; TZ is pinned UTC by vite.config.ts, locale en-US).
const MON_0900_BERLIN_MS = Date.UTC(2026, 10, 9, 8, 0, 0)
const RECURRING_TRIGGER = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: MON_0900_BERLIN_MS, tz: 'Europe/Berlin' },
}

const ARGS_NO_WS = {
  title: 'Weekly report',
  prompt: 'Write the weekly report',
  agent_id: 'agent_mia',
  trigger: RECURRING_TRIGGER,
}
const ARGS_WS1 = { ...ARGS_NO_WS, workspace_id: 'ws_1' }

// Unscheduled calls (round 2, CA 3ff564f): NO trigger — the card shows no
// schedule, so no "Open calendar" whatever the workspaces say. The args name
// ws_1 deliberately: an args workspace is not a schedule.
const ARGS_UNSCHED_CREATE = {
  title: 'One-off report',
  prompt: 'Write the one-off report',
  agent_id: 'agent_mia',
  workspace_id: 'ws_1',
}
const ARGS_UNSCHED_UPDATE = { task_id: 'task_1', title: 'Rename', workspace_id: 'ws_1' }
// start (run) and delete cards never show a schedule and their arguments never
// carry a workspace — the result's workspace is the only one in play.
const ARGS_RUN = { task_id: 'task_1' }
const ARGS_DELETE = { task_id: 'task_1' }

// The workspace the RESULT carries — deliberately not ws_1 (see header).
const RESULT_WORKSPACE_ID = 'ws_9'
const RESULT_TASKS_HREF = `/workspaces/${RESULT_WORKSPACE_ID}/chat?panel=tasks`
const RESULT_CALENDAR_HREF = `/workspaces/${RESULT_WORKSPACE_ID}/calendar`

// Result fixtures. The server's success results carry workspace_id after the
// fix (the ruled shape); the no-ws shapes are what OLD saved results and
// failure results look like — the shapes the ruling says must produce NO link.
const RESULT_NO_WS = JSON.stringify({ task_id: 'task_1', status: 'inbox' })
const RESULT_WS9 = JSON.stringify({
  task_id: 'task_1',
  status: 'inbox',
  workspace_id: RESULT_WORKSPACE_ID,
})

const COMPLETE = { type: 'complete' } as const

async function renderCard(
  args: unknown,
  result: unknown,
  opts?: { isError?: boolean; toolName?: 'create_task' | 'update_task' | 'run_task' | 'delete_task' },
) {
  const node: ReactNode = (
    <TaskToolCardBlock
      toolName={opts?.toolName ?? 'create_task'}
      args={args}
      result={result}
      status={COMPLETE}
      isError={opts?.isError}
    />
  )
  return renderWithTaskRouter(node as ReactElement)
}

/** The ruled absence assertion: no "Open tasks" link, with the reason named. */
function expectNoOpenLink(message: string) {
  expect(screen.queryByTestId('task-tool-link-open'), message).toBeNull()
}

describe('task tool card links follow the result\'s workspace (CA ruling 2026-12-04)', () => {
  it('links "Open tasks" to the workspace the result carries when the call names none (never /tasks)', async () => {
    // The bug being fixed: the common chat call names no workspace_id, the task
    // lands in the chat's own workspace, and the result says which one.
    await renderCard(ARGS_NO_WS, RESULT_WS9)
    const card = screen.getByTestId('task-tool-card')
    const open = within(card).getByTestId('task-tool-link-open')
    expect((open.textContent ?? '').trim()).toBe('Open tasks')
    expect(open, 'the link must target the workspace the RESULT carries, not /tasks').toHaveAttribute(
      'href',
      RESULT_TASKS_HREF,
    )
  })

  it('the result\'s workspace wins over the call\'s workspace_id (the args are never the link source)', async () => {
    await renderCard(ARGS_WS1, RESULT_WS9)
    const card = screen.getByTestId('task-tool-card')
    const open = within(card).getByTestId('task-tool-link-open')
    expect(open, 'the link must read the result (ws_9), not the call args (ws_1)').toHaveAttribute(
      'href',
      RESULT_TASKS_HREF,
    )
    expect(open).not.toHaveAttribute('href', '/workspaces/ws_1/chat?panel=tasks')
  })

  it('a result without workspace_id draws no "Open tasks" link (missing case: no /tasks fallback, no guess)', async () => {
    await renderCard(ARGS_NO_WS, RESULT_NO_WS)
    expectNoOpenLink(
      'the result names no workspace, so the card must draw no "Open tasks" link — no /tasks fallback, no chat-workspace guess',
    )
    // No crash: the card itself still renders.
    expect(screen.getByTestId('task-tool-card')).toBeTruthy()
  })

  it('a result whose workspace_id is not a string draws no link and does not crash (wrong-type case)', async () => {
    await renderCard(ARGS_NO_WS, JSON.stringify({ task_id: 'task_1', status: 'inbox', workspace_id: 42 }))
    expectNoOpenLink(
      'a malformed (non-string) result workspace_id means no link — never a crash, never a guess',
    )
    expect(screen.getByTestId('task-tool-card')).toBeTruthy()
  })

  it('a result whose workspace_id is an empty string draws no link (empty case)', async () => {
    await renderCard(ARGS_NO_WS, JSON.stringify({ task_id: 'task_1', status: 'inbox', workspace_id: '' }))
    expectNoOpenLink('an empty result workspace_id names no workspace, so the card draws no link')
    expect(screen.getByTestId('task-tool-card')).toBeTruthy()
  })

  it('a call that names a workspace with a result that names none still draws no link (no args fallback)', async () => {
    await renderCard(ARGS_WS1, RESULT_NO_WS)
    expectNoOpenLink(
      'the link uses ONLY the result\'s workspace; the call\'s workspace_id is never a fallback',
    )
    expect(screen.getByTestId('task-tool-card')).toBeTruthy()
  })

  it('a failure whose result names no workspace draws no "Open tasks" link', async () => {
    await renderCard(ARGS_NO_WS, undefined, { isError: true })
    // The catalogued failure presentation stays (the alert with the sentence).
    expect(screen.getByRole('alert')).toBeTruthy()
    expectNoOpenLink(
      'a failed call whose result carries no workspace has no task to open — no "Open tasks" link',
    )
  })

  it('a failure whose result carries a workspace keeps the "Open tasks" link and it goes there', async () => {
    await renderCard(ARGS_NO_WS, RESULT_WS9, { isError: true })
    expect(screen.getByRole('alert')).toBeTruthy()
    const open = screen.getByTestId('task-tool-link-open')
    expect((open.textContent ?? '').trim()).toBe('Open tasks')
    expect(open, 'a failure result that names a workspace keeps the link, pointed there').toHaveAttribute(
      'href',
      RESULT_TASKS_HREF,
    )
  })

  it('"Open calendar" follows the result\'s workspace on a scheduled create that names none', async () => {
    await renderCard(ARGS_NO_WS, RESULT_WS9)
    const card = screen.getByTestId('task-tool-card')
    const cal = within(card).queryByTestId('task-tool-link-calendar')
    expect(
      cal,
      'a scheduled create whose result carries a workspace must offer "Open calendar" at that workspace',
    ).toBeTruthy()
    expect(cal).toHaveAttribute('href', RESULT_CALENDAR_HREF)
    // Same rule as "Open tasks": the tasks link points at the result's workspace too.
    expect(within(card).getByTestId('task-tool-link-open')).toHaveAttribute('href', RESULT_TASKS_HREF)
  })

  it('no "Open calendar" link when the result names no workspace, even when the call names one', async () => {
    await renderCard(ARGS_WS1, RESULT_NO_WS)
    expect(
      screen.queryByTestId('task-tool-link-calendar'),
      'the calendar link follows the same rule as "Open tasks": no workspace in the result, no calendar link',
    ).toBeNull()
    expectNoOpenLink('same rule as "Open tasks": no workspace in the result, no link')
  })

  it('a saved {text} envelope without workspace_id draws no link (old saved chats — no fallback)', async () => {
    // The shape the saved history keeps for results written before the fix.
    await renderCard(ARGS_NO_WS, { text: RESULT_NO_WS })
    expectNoOpenLink(
      'an old saved result carries no workspace_id, so the replayed card draws no "Open tasks" link — no /tasks fallback',
    )
    expect(screen.getByTestId('task-tool-card')).toBeTruthy()
  })

  it('a saved {text} envelope with a workspace links there', async () => {
    await renderCard(ARGS_NO_WS, { text: RESULT_WS9 })
    const card = screen.getByTestId('task-tool-card')
    const open = within(card).getByTestId('task-tool-link-open')
    expect(open, 'the saved envelope\'s workspace_id drives the link').toHaveAttribute(
      'href',
      RESULT_TASKS_HREF,
    )
  })

  // ── Round 2 (CA 3ff564f): "Open calendar" ONLY on a card that shows a
  // schedule AND whose result carries a workspace — never on unscheduled,
  // start or delete cards. One test each way. ──

  it('an unscheduled create offers no "Open calendar" even with a result workspace — and keeps "Open tasks" at the result workspace', async () => {
    // args name ws_1 deliberately: an args workspace is not a schedule.
    await renderCard(ARGS_UNSCHED_CREATE, RESULT_WS9)
    const card = screen.getByTestId('task-tool-card')
    expect(
      within(card).queryByTestId('task-tool-link-calendar'),
      'the card shows no schedule, so no "Open calendar" — the args workspace is not a schedule (CA 3ff564f: calendar ONLY when the card shows a schedule AND the result carries a workspace)',
    ).toBeNull()
    expect(
      within(card).getByTestId('task-tool-link-open'),
      'the result workspace still drives "Open tasks" on the unscheduled card',
    ).toHaveAttribute('href', RESULT_TASKS_HREF)
  })

  it('an unscheduled update offers no "Open calendar" even with a result workspace', async () => {
    await renderCard(ARGS_UNSCHED_UPDATE, RESULT_WS9, { toolName: 'update_task' })
    expect(
      screen.queryByTestId('task-tool-link-calendar'),
      'an unscheduled update card has no schedule ⇒ no "Open calendar" (CA 3ff564f), whatever the args or result workspace say',
    ).toBeNull()
  })

  it('a run_task success never offers "Open calendar" (start cards show no schedule)', async () => {
    await renderCard(ARGS_RUN, RESULT_WS9, { toolName: 'run_task' })
    // finding.md:164 forbids only the calendar link; the result-workspace rule
    // still requires a visible card and its "Open tasks" link, not an empty render.
    const card = screen.getByTestId('task-tool-card')
    expect(card, 'the successful start card is rendered before checking for no calendar link').toBeInTheDocument()
    const open = within(card).getByTestId('task-tool-link-open')
    expect(open, 'the start card keeps its visible "Open tasks" action').toBeVisible()
    expect((open.textContent ?? '').trim(), 'the start card action is "Open tasks"').toBe('Open tasks')
    expect(open, 'the start card links to the result workspace, never an args/default fallback').toHaveAttribute(
      'href',
      RESULT_TASKS_HREF,
    )
    expect(
      screen.queryByTestId('task-tool-link-calendar'),
      'CA 3ff564f: the calendar link is not on start cards, even when the result carries a workspace',
    ).toBeNull()
  })

  it('a delete_task success never offers "Open calendar" (delete cards show no schedule)', async () => {
    await renderCard(ARGS_DELETE, RESULT_WS9, { toolName: 'delete_task' })
    // Same positive control as the start guard: no calendar must not mean no card.
    const card = screen.getByTestId('task-tool-card')
    expect(card, 'the successful delete card is rendered before checking for no calendar link').toBeInTheDocument()
    const open = within(card).getByTestId('task-tool-link-open')
    expect(open, 'the delete card keeps its visible "Open tasks" action').toBeVisible()
    expect((open.textContent ?? '').trim(), 'the delete card action is "Open tasks"').toBe('Open tasks')
    expect(open, 'the delete card links to the result workspace, never an args/default fallback').toHaveAttribute(
      'href',
      RESULT_TASKS_HREF,
    )
    expect(
      screen.queryByTestId('task-tool-link-calendar'),
      'CA 3ff564f: the calendar link is not on delete cards, even when the result carries a workspace',
    ).toBeNull()
  })
})
