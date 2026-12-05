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
 *  - TL-02a: "Open calendar shows the Monday 09:00 occurrence" — the link must
 *    open the calendar on the task's occurrence (its week/date).
 *  - TL-05: "one 'Open calendar' click opens the calendar on the Monday
 *    occurrence", and the reloaded (saved-transcript) card must carry the same
 *    link as the live card.
 *  - The panel URL contract (panel-shell-spec §8.2, stated in the calendar
 *    route file): the panel state's single writer is the URL. A calendar that
 *    must open on a specific week therefore needs that week's date to ride the
 *    link target (the href) — nothing else carries it.
 *  - The occurrence itself derives from the row's schedule: a weekly task
 *    repeating Monday 09:00 (UTC), created Saturday 2026-12-05; its first
 *    occurrence is Monday 2026-12-07 09:00 UTC (the validator's read-back:
 *    "first occurrence Monday 2026-12-07 09:00 UTC").
 *
 * What the anchor looks like is the fix's choice; the date it must name is
 * not. The matcher accepts the two encodings this repo's wire convention uses
 * for instants (epoch milliseconds, as in trigger config at_ms/dtstart_ms) or
 * a plain ISO calendar date.
 *
 * Unit under test: the real exported TaskToolCardBlock (the card both the live
 * registration and the saved-history dispatcher render) under the repo's
 * real-router render helper. The clock is faked to the row's creation day so
 * "next occurrence" reasoning is deterministic: 2026-12-05 is a Saturday, the
 * next Monday is 2026-12-07.
 *
 * RED on 15402c5d4: the calendar link is the bare
 * /workspaces/{workspace}/calendar with no date of any kind, so every
 * occurrence assertion here fails.
 *
 * Mutations this suite must die under (deferred to CHECK — RED stops at
 * seeing the failure for the right reason): removing the anchor; anchoring to
 * the render-time date instead of the occurrence; dropping the anchor from the
 * saved-envelope card only.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { screen, within } from '@testing-library/react'
import type { ReactElement, ReactNode } from 'react'
import { renderWithTaskRouter } from '../../../../tests/task-tool-card/router'
import { TaskToolCardBlock } from './TaskToolUI'

// Mon 2026-12-07 09:00 UTC — the row's occurrence (validator read-back). The
// trigger's own zone is UTC, so the occurrence's calendar date is 2026-12-07
// in every zone reading of the instant's date.
const MON_0900_UTC_MS = Date.UTC(2026, 11, 7, 9, 0, 0)
const OCCURRENCE_ISO_DATE = '2026-12-07'
const OCCURRENCE_EPOCH_MS = String(MON_0900_UTC_MS)

// The row's creation day (Saturday 2026-12-05). A link anchored to "now" puts
// the calendar on the empty current week the hands-on run saw.
const NOW_AT_CREATION = new Date('2026-12-05T10:00:00Z')
const RENDER_DAY_ISO = '2026-12-05'

// The weekly trigger of the row, in the shape the generated TaskTrigger
// schema parses (rrule body without the RRULE: prefix, dtstart in ms, IANA tz).
const WEEKLY_MONDAY_0900_UTC = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: MON_0900_UTC_MS, tz: 'UTC' },
}

const ARGS = {
  title: 'TL-02 weekly',
  prompt: 'write the weekly report',
  agent_id: 'agent_mia',
  trigger: WEEKLY_MONDAY_0900_UTC,
}

// The result the server returns (the ruled link source): the task lands in
// inbox with its first occurrence ahead of it.
const RESULT = JSON.stringify({ task_id: 'task_tl02', status: 'inbox', workspace_id: 'ws_own' })

const COMPLETE = { type: 'complete' } as const

async function renderCard(args: unknown, result: unknown) {
  const node: ReactNode = (
    <TaskToolCardBlock toolName="create_task" args={args} result={result} status={COMPLETE} />
  )
  return renderWithTaskRouter(node as ReactElement)
}

function calendarHref(): string {
  const link = screen.getByTestId('task-tool-link-calendar')
  const href = link.getAttribute('href')
  expect(href, 'the "Open calendar" link must carry an href').toBeTruthy()
  return decodeURIComponent(href as string)
}

/** The link target must identify the occurrence: ISO date or epoch ms. */
function expectHrefCarriesOccurrence(decodedHref: string, why: string) {
  expect(
    decodedHref.includes(OCCURRENCE_ISO_DATE) || decodedHref.includes(OCCURRENCE_EPOCH_MS),
    why,
  ).toBe(true)
}

describe('the create card "Open calendar" link opens the calendar on the occurrence (TL-02a, TL-05)', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'], now: NOW_AT_CREATION })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('the live card link names the Monday occurrence, not the render-time week', async () => {
    await renderCard(ARGS, RESULT)
    const card = screen.getByTestId('task-tool-card')
    // Both links are on a scheduled create (already pinned by
    // TaskToolUI.result-workspace.test.tsx); the occurrence anchor is new.
    within(card).getByTestId('task-tool-link-open')
    const href = calendarHref()
    expectHrefCarriesOccurrence(
      href,
      'TL-02a: one "Open calendar" click must open the calendar on the Monday 2026-12-07 occurrence — ' +
        'the link target must carry that occurrence (ISO date or epoch ms), not the bare calendar',
    )
  })

  it('the link does not anchor to the render-time date (the current week the hands-on run landed on)', async () => {
    await renderCard(ARGS, RESULT)
    const href = calendarHref()
    expect(
      href.includes(RENDER_DAY_ISO),
      'the anchor must be the occurrence (2026-12-07), never "today" (2026-12-05) — ' +
        'today lands the calendar on the empty current week the hands-on run saw',
    ).toBe(false)
  })

  it('the saved-transcript card (the reloaded chat card) carries the same occurrence link as the live card', async () => {
    // Live first, then the saved shape the persisted transcript keeps: the
    // `{ text }` envelope (TaskToolUI.unwrapPayload parses it back). TL-05
    // requires the reloaded card's link to behave identically. Unmount between
    // the two renders so exactly one card is mounted at query time.
    const live = await renderCard(ARGS, RESULT)
    const liveHref = calendarHref()
    live.unmount()

    const saved = await renderCard(ARGS, { text: RESULT })
    const savedHref = calendarHref()
    saved.unmount()

    expect(
      savedHref,
      'TL-05: after a reload the card is rebuilt from the saved transcript and its "Open calendar" link must be the same link',
    ).toBe(liveHref)
    expectHrefCarriesOccurrence(
      savedHref,
      'TL-05: one click on the RELOADED card "Open calendar" must open the Monday occurrence too',
    )
  })
})
