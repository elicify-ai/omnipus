/**
 * -workspaces.$workspaceId.calendar.at.test.tsx — the ROUTE half of the
 * #2084 calendar pins (hands-on rows TL-02a/TL-05,
 * omnipus-coordination/task-links-2084/HANDSON-ROWS-RERUN-2084.md; brief,
 * team-lead 5 Dec 19:45Z): "the workspace calendar route opened with that
 * date shows the calendar on that week, not the current week."
 *
 * This file pins the route's URL contract — the hop between the card's link
 * and the calendar screen (the screen half lives in
 * src/components/calendar/CalendarScreen.open-on-occurrence.test.tsx). The
 * card's "Open calendar" link opens /workspaces/{id}/calendar with the
 * task's next run in the URL (§8.2: the URL is the panel state's single
 * writer, so the date must ride the link); the route opened with that date
 * must keep it through its own search validation, as a number, so the panel
 * context carries the exact instant. The screen test proves the instant then
 * lands the grid on the focused week.
 *
 * ORACLES: TL-02a ("Open calendar shows the Monday 09:00 occurrence"), TL-05
 * (the reloaded link is the same URL and one click opens the occurrence) and
 * the brief's route pin above. The parameter shape accepted here is the one
 * the link writes: an epoch-milliseconds value, numeric string or number.
 *
 * Unit under test: the real route module (imported relatively — route files
 * stay inside their own ts/vite project; precedent
 * -workspaces.$workspaceId.chat.panelHistory.test.tsx).
 *
 * RED on 15402c5d4: the calendar route's search schema has no date key at
 * all — nothing keeps the link's date, so both assertions fail.
 *
 * Mutations this suite must die under (deferred to CHECK): validating the
 * date away (dropping the key); accepting it but not as a number (a string
 * that later fails the instant arithmetic).
 */

import { describe, it, expect } from 'vitest'
import { Route as CalendarRoute } from './workspaces.$workspaceId.calendar'

// Mon 2026-12-07 09:00 UTC — the row's occurrence (validator read-back).
const FOCUS_AT_MS = Date.UTC(2026, 11, 7, 9, 0, 0)

describe('the calendar route keeps the card link\'s date in the URL (TL-02a, TL-05)', () => {
  it('the route validates a date search key (the card\'s link opens it with one)', () => {
    const validate = (CalendarRoute.options as { validateSearch?: unknown }).validateSearch
    expect(
      typeof validate,
      'the calendar route must declare a search schema that carries the link\'s date — at 15402c5d4 it has none, so the date cannot survive the URL',
    ).toBe('function')
  })

  it('the link\'s date survives validation as the exact instant (numeric string or number, epoch ms)', () => {
    const validate = (
      CalendarRoute.options as { validateSearch?: (s: Record<string, unknown>) => Record<string, unknown> }
    ).validateSearch
    expect(typeof validate, 'the search schema must exist before it can keep the date').toBe('function')
    const kept = validate?.({ at: String(FOCUS_AT_MS) })
    expect(
      kept?.at,
      'the link\'s date (?at=<epoch ms>) must survive the route\'s search validation as the exact instant',
    ).toBe(FOCUS_AT_MS)
    const fromNumber = validate?.({ at: FOCUS_AT_MS })
    expect(fromNumber?.at, 'a numeric at is kept identically').toBe(FOCUS_AT_MS)
    expect(
      validate?.({})?.at,
      'without a date the route validates to no focus (the plain calendar land is unchanged)',
    ).toBeUndefined()
  })
})
