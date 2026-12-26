/**
 * TaskToolUI.calendar-occurrence.test.tsx — RED tests for hands-on row TL-02a
 * and the TL-05 calendar clause (#2084 hands-on re-run on 15402c5d4,
 * omnipus-coordination/task-links-2084/HANDSON-ROWS-RERUN-2084.md).
 *
 * SEEN IN HANDS-ON (validator + tester reports, handson-rerun-15402c5d4/):
 * one click on the create card's "Open calendar" opens the calendar on the
 * CURRENT week (Nov 30 – Dec 6), which is empty; the task's Monday Dec 7
 * occurrence needs a further "next period" click. Same live and after reload.
 *
 * ORACLES (never the implementation):
 *  - The brief (team-lead, 5 Dec 19:45Z): "a create card whose result carries
 *    next_run_at_ms=X gives an 'Open calendar' link that opens the calendar
 *    on X. Check it in the live shape and in the saved/reloaded shape. With
 *    no value, or a non-integer value, the link is unchanged."
 *  - TL-02a: "Open calendar shows the Monday 09:00 occurrence" — the value X
 *    for the row's scenario is the task's next occurrence, Monday
 *    2026-12-07 09:00 UTC (validator read-back: "first occurrence Monday
 *    2026-12-07 09:00 UTC"; the task was created Saturday 2026-12-05). It is
 *    DERIVED FROM THE ROW, never computed here from the trigger: the client
 *    does not own recurrence arithmetic — the server's next run does.
 *  - TL-05: the reloaded (saved-transcript) card must carry the same link.
 *  - The panel URL contract (panel-shell-spec §8.2, stated in the calendar
 *    route file): the panel state's single writer is the URL, so the focus
 *    instant must ride the link target (the href).
 *
 * What the parameter is called is the fix's choice; the value it must carry
 * is not. The matcher accepts the occurrence as an epoch-milliseconds value
 * (this repo's wire convention for instants — trigger config at_ms/
 * dtstart_ms — and the shape the brief names: next_run_at_ms) or a plain ISO
 * calendar date, anywhere in the decoded href.
 *
 * Unit under test: the real exported TaskToolCardBlock (the card both the
 * live registration and the saved-history dispatcher render) under the repo's
 * real-router render helper. The clock is faked to the row's creation day
 * (Saturday 2026-12-05) so an implementation that anchored to "now" is
 * distinguishable from one anchored to the occurrence.
 *
 * RED on 15402c5d4: the calendar link is the bare
 * /workspaces/{workspace}/calendar, and no next_run_at_ms flows anywhere —
 * every occurrence assertion fails.
 *
 * Reconciliation note (test author, 5 Dec): an earlier draft of this file
 * expected the anchor to be derived ON THE CLIENT from the call's trigger.
 * The delivered contract derives nothing client-side — the server's
 * next_run_at_ms is the occurrence (the client never computes recurrence) —
 * so the trigger-only expectations were replaced by the brief's
 * result-driven pins above. That replacement is the brief's, not a weakening:
 * the new tests pin the same row outcome through the data path that exists.
 *
 * Mutations this suite must die under (deferred to CHECK): dropping the
 * anchor; anchoring to the render-time date; passing a float/string
 * next_run_at_ms through; dropping the anchor from the saved-envelope card.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { screen } from '@testing-library/react'
import type { ReactElement, ReactNode } from 'react'
import { renderWithTaskRouter } from '../../../../tests/task-tool-card/router'
import { TaskToolCardBlock } from './TaskToolUI'

// Mon 2026-12-07 09:00 UTC — the row's occurrence (validator read-back): the
// value the server's next_run_at_ms carries for the row's task.
const X_MON_0900_UTC_MS = Date.UTC(2026, 11, 7, 9, 0, 0)
const X_ISO_DATE = '2026-12-07'
const X_EPOCH_MS = String(X_MON_0900_UTC_MS)
// A different, later instant — proves the link follows X, not the trigger's
// own dtstart.
const OTHER_MONDAY_MS = Date.UTC(2026, 11, 14, 9, 0, 0)

// The row's creation day (Saturday 2026-12-05). A link anchored to "now" puts
// the calendar on the empty current week the hands-on run saw.
const NOW_AT_CREATION = new Date('2026-12-05T10:00:00Z')
const RENDER_DAY_ISO = '2026-12-05'

// The row's weekly trigger, in the shape the generated TaskTrigger schema
// parses. In the main fixtures its dtstart IS the row's occurrence (the
// model computed the next Monday); the X-wins test gives it a different one.
const WEEKLY_MONDAY_0900_UTC = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: X_MON_0900_UTC_MS, tz: 'UTC' },
}
const WEEKLY_MONDAY_LATER_DTSTART = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: OTHER_MONDAY_MS, tz: 'UTC' },
}

const ARGS = {
  title: 'TL-02 weekly',
  prompt: 'write the weekly report',
  agent_id: 'agent_mia',
  trigger: WEEKLY_MONDAY_0900_UTC,
}

// The result shapes: live JSON, the server's next_run_at_ms included.
const RESULT_WITH_X = JSON.stringify({
  task_id: 'task_tl02',
  status: 'inbox',
  workspace_id: 'ws_own',
  next_run_at_ms: X_MON_0900_UTC_MS,
})
const RESULT_WITHOUT_X = JSON.stringify({
  task_id: 'task_tl02',
  status: 'inbox',
  workspace_id: 'ws_own',
})

const COMPLETE = { type: 'complete' } as const

async function renderCard(args: unknown, result: unknown) {
  const node: ReactNode = (
    <TaskToolCardBlock toolName="create_task" args={args} result={result} status={COMPLETE} />
  )
  return renderWithTaskRouter(node as ReactElement)
}

function calendarHrefDecoded(): string {
  const link = screen.getByTestId('task-tool-link-calendar')
  const href = link.getAttribute('href')
  expect(href, 'the "Open calendar" link must carry an href').toBeTruthy()
  return decodeURIComponent(href as string)
}

/** The link target must identify the occurrence: epoch ms or ISO date. */
function expectHrefCarriesX(decodedHref: string, why: string) {
  expect(decodedHref.includes(X_EPOCH_MS) || decodedHref.includes(X_ISO_DATE), why).toBe(true)
}

describe('the create card "Open calendar" link opens the calendar on the server-reported next run (TL-02a, TL-05)', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'], now: NOW_AT_CREATION })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('the live card link carries X = the Monday occurrence (2026-12-07 09:00 UTC)', async () => {
    await renderCard(ARGS, RESULT_WITH_X)
    const href = calendarHrefDecoded()
    expectHrefCarriesX(
      href,
      'TL-02a: one "Open calendar" click must open the calendar on the Monday 2026-12-07 occurrence — ' +
        'the link target must carry the result\'s next_run_at_ms, not the bare calendar',
    )
  })

  it('the link follows X even when the trigger args carry a different dtstart (the server owns the occurrence)', async () => {
    await renderCard(
      { ...ARGS, trigger: WEEKLY_MONDAY_LATER_DTSTART },
      JSON.stringify({
        task_id: 'task_tl02',
        status: 'inbox',
        workspace_id: 'ws_own',
        next_run_at_ms: X_MON_0900_UTC_MS,
      }),
    )
    const href = calendarHrefDecoded()
    expectHrefCarriesX(
      href,
      'the brief: the result\'s next_run_at_ms=X must drive the link — the occurrence is never computed ' +
        'on the client from the call\'s trigger',
    )
    expect(
      href.includes(String(OTHER_MONDAY_MS)),
      'the trigger\'s own dtstart must not leak into the link when the server named the next run',
    ).toBe(false)
  })

  it('the link does not anchor to the render-time date (the current week the hands-on run landed on)', async () => {
    await renderCard(ARGS, RESULT_WITH_X)
    const href = calendarHrefDecoded()
    expect(
      href.includes(RENDER_DAY_ISO),
      'the anchor must be the occurrence (2026-12-07), never "today" (2026-12-05) — ' +
        'today lands the calendar on the empty current week the hands-on run saw',
    ).toBe(false)
  })

  it('with no next_run_at_ms in the result the link is unchanged (no date anchor)', async () => {
    await renderCard(ARGS, RESULT_WITHOUT_X)
    const href = calendarHrefDecoded()
    expect(
      href.includes('at=') || href.includes(X_EPOCH_MS) || href.includes(X_ISO_DATE),
      'the brief: with no value the link is unchanged — no invented anchor (the client does not derive an occurrence)',
    ).toBe(false)
  })

  it('with a non-integer next_run_at_ms the link is unchanged (no anchor built from an unusable value)', async () => {
    await renderCard(
      ARGS,
      JSON.stringify({
        task_id: 'task_tl02',
        status: 'inbox',
        workspace_id: 'ws_own',
        next_run_at_ms: 1.5,
      }),
    )
    const href = calendarHrefDecoded()
    expect(
      href.includes('at=') || href.includes(X_EPOCH_MS) || href.includes(X_ISO_DATE),
      'a non-integer next_run_at_ms is not an instant — the link must be unchanged',
    ).toBe(false)
  })

  it('with a non-numeric next_run_at_ms the link is unchanged', async () => {
    await renderCard(
      ARGS,
      JSON.stringify({
        task_id: 'task_tl02',
        status: 'inbox',
        workspace_id: 'ws_own',
        next_run_at_ms: 'not-a-number',
      }),
    )
    const href = calendarHrefDecoded()
    expect(
      href.includes('at=') || href.includes(X_EPOCH_MS) || href.includes(X_ISO_DATE),
      'a non-numeric next_run_at_ms is not an instant — the link must be unchanged',
    ).toBe(false)
  })

  it('the saved-transcript card (the reloaded chat card) carries the same occurrence link as the live card', async () => {
    // Live first, then the saved shape the persisted transcript keeps: the
    // `{ text }` envelope (TaskToolUI.unwrapPayload parses it back). TL-05
    // requires the reloaded card's link to behave identically. Unmount between
    // the two renders so exactly one card is mounted at query time.
    const live = await renderCard(ARGS, RESULT_WITH_X)
    const liveHref = calendarHrefDecoded()
    live.unmount()

    const saved = await renderCard(ARGS, { text: RESULT_WITH_X })
    const savedHref = calendarHrefDecoded()
    saved.unmount()

    expect(
      savedHref,
      'TL-05: after a reload the card is rebuilt from the saved transcript and its "Open calendar" link must be the same link',
    ).toBe(liveHref)
    expectHrefCarriesX(
      savedHref,
      'TL-05: one click on the RELOADED card "Open calendar" must open the Monday occurrence too',
    )
  })
})
