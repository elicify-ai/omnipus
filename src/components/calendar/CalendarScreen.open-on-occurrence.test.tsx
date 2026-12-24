/**
 * CalendarScreen.open-on-occurrence.test.tsx — RED tests for hands-on row
 * TL-02a/TL-05's calendar clause (#2084 hands-on re-run on 15402c5d4;
 * omnipus-coordination/task-links-2084/HANDSON-ROWS-RERUN-2084.md) and the
 * brief pin (team-lead, 5 Dec 19:45Z): "the workspace calendar route opened
 * with that date shows the calendar on that week, not the current week."
 *
 * SEEN IN HANDS-ON: "Open calendar" opened the calendar on the CURRENT week
 * (Nov 30 – Dec 6, empty); the Monday Dec 7 occurrence needed a "next period"
 * click. Same live and after reload (validator E09/E23).
 *
 * ORACLES (never the implementation):
 *  - TL-02a: "Open calendar shows the Monday 09:00 occurrence"; TL-05: one
 *    click opens the calendar on the Monday occurrence. The instant is the
 *    task card's focus value (its result's next_run_at_ms — see
 *    TaskToolUI.calendar-occurrence.test.tsx): the row's Monday
 *    2026-12-07 09:00 UTC.
 *  - The brief: opened with that date, the calendar shows THAT week — the
 *    week containing 2026-12-07 — never the current week.
 *  - The route's URL contract (brief + panel-shell-spec §8.2): the calendar
 *    route opened with the link's date must keep that date out of the URL —
 *    the focus instant survives the route's own search validation, whatever
 *    its parameter name.
 *
 * Two levels, split by where they live (this file: the screen contract;
 * the ROUTE's URL contract lives in
 * src/routes/_app/-workspaces.$workspaceId.calendar.at.test.tsx, next to the
 * route module — vite/ts project boundaries do not cross-import route files
 * from components):
 *  1. The calendar SCREEN (the panel's content): given the focus instant the
 *     link delivers, the grid opens on that week (initialDate) and the
 *     occurrences fetch window is that week (Mon Dec 7 – Mon Dec 14), never
 *     the current week (Mon Nov 30 – Mon Dec 6). FullCalendar's own DOM
 *     cannot be laid out in jsdom (see CalendarScreen.occurrencesDegrade.test.tsx),
 *     so FullCalendarView is mocked at the module boundary — the repo's
 *     screen-level pattern — and the stub replays FullCalendar's documented
 *     reaction to its initial date (the visible range it fires datesSet
 *     with). The screen's own observable — where the grid opens and what
 *     range it fetches — is what the row names.
 *
 * The clock is faked to the row's creation day (Saturday 2026-12-05), so the
 * "current week" is Nov 30 – Dec 6 and the focused week is Dec 7 – Dec 13:
 * the two are distinguishable.
 *
 * RED on 15402c5d4: the screen takes no focus (the stub receives no initial
 * date, and the fetch window is the current week).
 *
 * Mutations this suite must die under (deferred to CHECK): ignoring the focus
 * on first mount; fetching the current week while showing the focused one.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

// ── 1. FullCalendarView mocked at the module boundary (repo pattern) ────────

const captured: {
  initialDate: number | undefined
  datesSet: ((title: string, view: string, start: Date, end: Date) => void) | null
} = {
  initialDate: undefined,
  datesSet: null,
}

vi.mock('@/components/calendar/FullCalendarView', async () => {
  const { useEffect, useRef } = await import('react')
  return {
    FullCalendarView: (props: {
      initialDate?: number
      onDatesSet?: (title: string, view: string, activeStart: Date, activeEnd: Date) => void
    }) => {
      captured.initialDate = props.initialDate
      captured.datesSet = props.onDatesSet ?? null
      // Replay FullCalendar's documented behaviour: the view shows the week
      // of its initial date (today when none) and reports that visible range
      // through the screen's four-argument datesSet callback — WHEN ITS DATE
      // RANGE CHANGES, not on every parent re-render. Week starts Monday
      // (FR-006 §3, the component's own firstDay=1).
      //
      // Correction (round 4): the first draft fired from render via
      // queueMicrotask, so every screen re-render re-fired datesSet with a
      // fresh range object, whose state update re-rendered the screen again
      // — an infinite loop inside act (gate 3: three 30s timeouts). The
      // effect + last-fired-week guard mirrors the real component: one fire
      // per distinct week.
      const firedWeekRef = useRef<number | null>(null)
      useEffect(() => {
        const instant = new Date(props.initialDate ?? Date.now())
        const monday = new Date(instant)
        const shift = (instant.getUTCDay() + 6) % 7
        monday.setUTCDate(instant.getUTCDate() - shift)
        monday.setUTCHours(0, 0, 0, 0)
        const end = new Date(monday)
        end.setUTCDate(monday.getUTCDate() + 7)
        if (firedWeekRef.current === monday.getTime()) return
        firedWeekRef.current = monday.getTime()
        props.onDatesSet?.('Dec 7 – 13', 'timeGridWeek', new Date(monday), new Date(end))
      }, [props.initialDate, props.onDatesSet])
      return <div data-testid="fullcalendar-stub" data-initial-date={props.initialDate ?? 'none'} />
    },
  }
})

vi.mock('@/components/calendar/CalendarToolbar', () => ({
  CalendarToolbar: () => <div data-testid="calendar-toolbar-stub" />,
}))

// ── 2. Slide-overs stubbed (repo pattern) ────────────────────────────────────

vi.mock('@/components/calendar/CalendarEventSlideOver', () => ({
  CalendarEventSlideOver: () => <div data-testid="calendar-event-slideover" />,
}))
vi.mock('@/components/workspaces/TaskDetailSlideOver', () => ({
  TaskDetailSlideOver: () => <div data-testid="task-detail-slideover" />,
}))

// ── 3. API and occurrences-hook mocks ────────────────────────────────────────

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchTasks: vi.fn().mockResolvedValue([]),
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchWorkspaceDelegation: vi.fn().mockRejectedValue(new Error('not mocked')),
    updateTask: vi.fn(),
    tasksQueryKeys: {
      list: (params?: Record<string, unknown>) => ['tasks', params ?? {}],
    },
  }
})

// Capture the occurrences hook's range: the fetch window IS the week the
// calendar shows.
const occurrencesRanges: Array<{ activeStart: Date; activeEnd: Date }> = []
vi.mock('@/lib/calendar/useOccurrences', () => ({
  useOccurrences: (args: { activeStart: Date; activeEnd: Date }) => {
    occurrencesRanges.push({ activeStart: args.activeStart, activeEnd: args.activeEnd })
    return { data: [], isError: false, isLoading: false }
  },
}))

vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: unknown }) => unknown) => {
    const store = { addToast: vi.fn() }
    return selector ? selector(store) : store
  },
}))

import { CalendarScreen } from '@/components/screens/CalendarScreen'

// ── Fixtures ─────────────────────────────────────────────────────────────────

// Mon 2026-12-07 09:00 UTC — the row's occurrence (validator read-back).
const FOCUS_AT_MS = Date.UTC(2026, 11, 7, 9, 0, 0)
// The current week while the fake clock holds: Mon 2026-11-30 00:00 UTC →
// Mon 2026-12-07 00:00 UTC.
const NOW_AT_CREATION = new Date('2026-12-05T10:00:00Z')
const CURRENT_WEEK_START_UTC = Date.UTC(2026, 10, 30, 0, 0, 0)
// The focused week: Mon 2026-12-07 00:00 UTC → Mon 2026-12-14 00:00 UTC.
const FOCUSED_WEEK_START_UTC = Date.UTC(2026, 11, 7, 0, 0, 0)

function makeClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } },
  })
}

function renderCalendar(focus?: { atMs: number }) {
  // RTL's render wraps in act: the stub's mount effect (the datesSet replay)
  // and the screen's consequent state update both flush before it returns.
  render(
    <QueryClientProvider client={makeClient()}>
      <CalendarScreen workspaceId="ws_own" focus={focus} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now: NOW_AT_CREATION })
  captured.initialDate = undefined
  captured.datesSet = null
  occurrencesRanges.length = 0
})

afterEach(() => {
  vi.useRealTimers()
})

describe('the calendar opens on the task card\'s occurrence, not the current week (TL-02a, TL-05)', () => {
  it('given the card\'s focus instant, the grid opens on Monday 2026-12-07 (initialDate = the focus)', () => {
    renderCalendar({ atMs: FOCUS_AT_MS })
    expect(
      captured.initialDate,
      'TL-02a: "Open calendar shows the Monday 09:00 occurrence" — opened with the card\'s date, the calendar grid must start on that instant, not today',
    ).toBe(FOCUS_AT_MS)
    expect(screen.getByTestId('fullcalendar-stub')).toBeTruthy()
  })

  it('the occurrences fetch window is the focused week (Dec 7 – Dec 14), never the current week (Nov 30 – Dec 6)', () => {
    renderCalendar({ atMs: FOCUS_AT_MS })
    // The LAST captured window is the one the shown view fetched: the screen
    // calls useOccurrences with an epoch-0 placeholder until the first
    // datesSet (CalendarScreen keeps the query disabled before a real range).
    const last = occurrencesRanges[occurrencesRanges.length - 1]
    expect(
      last?.activeStart?.getTime(),
      'opened with the card\'s date, the calendar must fetch the occurrences of THAT week — the row\'s visible failure was an empty current-week grid',
    ).toBe(FOCUSED_WEEK_START_UTC)
    expect(
      last?.activeEnd?.getTime(),
      'the fetched window covers the whole focused week (Mon Dec 7 → Mon Dec 14)',
    ).toBe(FOCUSED_WEEK_START_UTC + 7 * 24 * 60 * 60 * 1000)
    expect(
      occurrencesRanges.some((r) => r.activeStart.getTime() === CURRENT_WEEK_START_UTC),
      'the current week (Nov 30 – Dec 6) must never be the fetch window when the card named the Dec 7 occurrence',
    ).toBe(false)
  })

  it('with no focus the calendar opens on the current week (unchanged default)', () => {
    renderCalendar(undefined)
    const last = occurrencesRanges[occurrencesRanges.length - 1]
    expect(
      last?.activeStart?.getTime(),
      'no focus instant: today\'s behaviour is kept — the current week',
    ).toBe(CURRENT_WEEK_START_UTC)
    expect(
      captured.initialDate,
      'with no focus there is no initial date (the grid defaults to today)',
    ).toBeUndefined()
  })
})
