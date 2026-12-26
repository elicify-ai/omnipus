/**
 * CalendarScreen.dragTime.test.tsx
 *
 * Failing tests first (RED) for issue #2302 — dragging a due entry to another
 * day loses its time.
 *
 * Oracle source (expected values derive from these, never from the code):
 *   - The issue brief for #2302, behaviours 1–9:
 *       1. A due entry with a time (26 December 14:00 local) dropped on another
 *          day in the month view or in the all-day row is saved on the new day
 *          with the SAME local time of day.
 *       2. A due value at local midnight stays at local midnight of the new day.
 *       3. A due value like 2026-06-23T00:00:00Z, read in a time zone that is
 *          not UTC, keeps its local time of day too — the same rule, no special
 *          case.
 *       4. Dropped on a time slot (week or day view): the time of the slot
 *          counts, as today.
 *       5. A move across a change to or from summer time keeps the local clock
 *          time.
 *       6. "Undo" brings back the exact old value, the time included.
 *       7. The entry shown before the server answers (optimistic update) holds
 *          the same value as the saved one.
 *       8. The server refuses the change: the old value with its time is shown
 *          again.
 *       9. Scheduled entries (kind task-fire) behave exactly as today.
 *       10. (Boundary of 4, added here) A due entry carrying 14:00 dropped on
 *          the 00:00 slot of another day saves that slot's midnight — the
 *          slot rule wins over the carried time even at midnight.
 *   - Issue #2302: "Expected: the new day with the same time of day." / "Done
 *     when: a test drags a due entry with a time to another day and finds the
 *     time unchanged, also after 'Undo'. A due date without a time (saved as
 *     midnight) stays at midnight."
 *
 * Harness: the same boundary mocks as CalendarScreen.test.tsx. jsdom cannot
 * compute FullCalendar pointer geometry, so FullCalendarView is stubbed at the
 * module boundary and each test fires the captured onEventDrop handler with a
 * synthetic EventDropArg. An all-day drop delivers a start normalized to LOCAL
 * MIDNIGHT of the target day (the issue's "Why" section observes exactly this
 * in a real browser), and a slot drop delivers the slot instant — the synthetic
 * args below use those shapes. The network edge (updateTask) and the toast edge
 * (addToast) are mocked; the QueryClient cache is REAL so the optimistic write
 * is observable. CalendarScreen itself is never mocked or spied.
 *
 * Time zone: the file pins its own zone per run (the runner config pins TZ for
 * the workers, so an invocation-level TZ would be overridden) and every row
 * runs twice — once per zone in the two-zone set declared below. Each zone
 * states its exact offsets and the fixed local readings the rule produces
 * there; the first test per zone proves the pin took effect before any date
 * assertion.
 *
 * Rows marked CONTROL are green today on purpose: they pin behaviour the fix
 * must not break. All other rows must be red today for the stated reason.
 */

import { describe, it, expect, vi, beforeAll, afterAll, beforeEach, afterEach } from 'vitest'
import { render, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { EventDropArg } from '@fullcalendar/core'
import { CalendarScreen } from './CalendarScreen'
import type { CalendarEventExtProps } from '@/components/calendar/types'
import type { Task } from '@/lib/api'

// ── 1. Mock FullCalendarView — capture props so tests can invoke handlers ──────

type CapturedProps = {
  onEventDrop: ((arg: EventDropArg) => void) | null
}

const capturedProps: CapturedProps = {
  onEventDrop: null,
}

// Render counter: the stub is re-rendered when the tasks query resolves, so a
// count of at least 2 (initial + post-data) proves the captured handler closes
// over the loaded task list — the task-fire path reads `tasks` inside the
// handler, and firing against the pre-data closure would silently hit the
// handler's not-found fallbacks instead of the product behaviour.
let renderCount = 0

vi.mock('@/components/calendar/FullCalendarView', () => ({
  FullCalendarView: (props: { onEventDrop: (arg: EventDropArg) => void }) => {
    capturedProps.onEventDrop = props.onEventDrop
    renderCount++
    return <div data-testid="fullcalendar-stub">FullCalendar stub</div>
  },
}))

// ── 2. Mock CalendarToolbar — thin stub ───────────────────────────────────────

vi.mock('@/components/calendar/CalendarToolbar', () => ({
  CalendarToolbar: ({ onNewTask }: { onNewTask: () => void }) => (
    <div data-testid="calendar-toolbar-stub">
      <button data-testid="new-task-btn" onClick={onNewTask}>
        New task
      </button>
    </div>
  ),
}))

// ── 3. Mock slide-overs — thin testid stubs ───────────────────────────────────

vi.mock('@/components/calendar/CalendarEventSlideOver', () => ({
  CalendarEventSlideOver: ({
    open,
    task,
    workspaceId,
  }: {
    open: boolean
    task: { id: string } | null
    workspaceId: string
  }) => (
    <div
      data-testid="calendar-event-slideover"
      data-open={String(open)}
      data-task-id={task?.id ?? ''}
      data-workspace-id={workspaceId}
    />
  ),
}))

vi.mock('@/components/workspaces/TaskDetailSlideOver', () => ({
  TaskDetailSlideOver: ({ task }: { task: { id: string } | null }) => (
    <div data-testid="task-detail-slideover" data-task-id={task?.id ?? ''} />
  ),
}))

// ── 4. Mock @/lib/api — network edge; query cache itself stays real ───────────

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchTasks: vi.fn(),
    updateTask: vi.fn(),
    tasksQueryKeys: {
      list: (params?: Record<string, unknown>) => ['tasks', params ?? {}],
    },
  }
})

import { fetchTasks, updateTask, tasksQueryKeys } from '@/lib/api'

// ── 5. Mock @/store/ui — toast edge ───────────────────────────────────────────

const mockAddToast = vi.fn()

vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: typeof mockAddToast }) => unknown) => {
    const store = { addToast: mockAddToast }
    return selector ? selector(store) : store
  },
}))

// ── 6. Time zone contract ─────────────────────────────────────────────────────

// The file pins its own zone per run (process.env.TZ in beforeAll, restored in
// afterAll) because the test runner's config pins TZ for the workers — an
// invocation-level TZ would be overridden. Every row runs in BOTH zones below
// via describe.each; each zone states its exact offsets and the fixed local
// readings the issue's rule produces there, and the instrument row proves the
// pin took effect before any date assertion. A zone whose pin fails fails
// loudly instead of silently producing machine-dependent results.

// getTimezoneOffset() semantics: minutes WEST of UTC (positive = west of UTC).
// All dates below are LOCAL component constructions, so every expected value
// is derived under the zone that is pinned for the current run.
const ZONES = [
  {
    name: 'Europe/Berlin',
    winterOffset: -60, // CET, December (UTC+1)
    summerOffset: -120, // CEST, June (UTC+2)
    // Behaviour 3: the stored UTC-midnight instant reads as 02:00 local here.
    utcMidnightLocalHour: 2,
    utcMidnightLocalMinute: 0,
    // Behaviour 5: this zone's 2026 fall-back (25 October) sits between the
    // two drop dates, so the move really crosses the clock change.
    dstStoredDay: 24, // October, stored 14:00 local (summer side)
    dstNewDayMonth: 9, // October (0-indexed)
    dstNewDay: 26, // drop target day (winter side)
    dstStoredOffset: -120, // 24 Oct offset
    dstNewDayOffset: -60, // 26 Oct offset
  },
  {
    name: 'America/Los_Angeles',
    winterOffset: 480, // PST, December (UTC−8)
    summerOffset: 420, // PDT, June (UTC−7)
    // Behaviour 3: the stored UTC-midnight instant reads as 17:00 local here
    // (on the local day before the UTC date).
    utcMidnightLocalHour: 17,
    utcMidnightLocalMinute: 0,
    // Behaviour 5: this zone's 2026 fall-back (1 November) sits between
    // 31 October and 2 November.
    dstStoredDay: 31, // October, stored 14:00 local (summer side)
    dstNewDayMonth: 10, // November (0-indexed)
    dstNewDay: 2, // drop target day (winter side)
    dstStoredOffset: 420, // 31 Oct offset
    dstNewDayOffset: 480, // 2 Nov offset
  },
] as const

// ── 7. Fixtures and helpers ───────────────────────────────────────────────────

const WORKSPACE_ID = 'ws-test-123'

function makeTask(overrides: Record<string, unknown> = {}) {
  return {
    id: 'task-1',
    title: 'Test Task',
    action: 'llm' as const,
    status: 'next' as const,
    priority: 3,
    workspace_id: WORKSPACE_ID,
    owner: 'alice',
    created_by: 'alice',
    created_at: '2026-06-20T10:00:00Z',
    updated_at: '2026-06-20T10:00:00Z',
    surface: 'user' as const,
    due: '2026-06-20T00:00:00Z',
    ...overrides,
  }
}

/**
 * Synthetic EventDropArg, same shape the neighbouring suite uses.
 * `allDay` is required: the real library always sends it — true for an all-day
 * drop (month view / all-day row; `newStart`/`oldStart` are LOCAL MIDNIGHT
 * instants after the library's all-day normalization), false for a timed-slot
 * drop (`newStart` is the slot instant).
 */
function makeDropArg(
  ext: CalendarEventExtProps,
  newStart: Date,
  oldStart: Date,
  allDay: boolean,
): { arg: EventDropArg; revert: ReturnType<typeof vi.fn> } {
  const revert = vi.fn()
  const arg = {
    event: {
      start: newStart,
      allDay,
      extendedProps: ext,
    },
    oldEvent: {
      start: oldStart,
    },
    revert,
  } as unknown as EventDropArg
  return { arg, revert }
}

function makeClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
}

function renderCalendarScreen(client?: QueryClient) {
  const qc = client ?? makeClient()
  return { qc, ...render(<QueryClientProvider client={qc}><CalendarScreen workspaceId={WORKSPACE_ID} /></QueryClientProvider>) }
}

function cacheTaskDue(qc: QueryClient, taskId: string): string | undefined {
  const key = tasksQueryKeys.list({ workspace_id: WORKSPACE_ID })
  return qc.getQueryData<Task[]>(key)?.find((t) => t.id === taskId)?.due
}

async function waitForQueriesLoaded() {
  await waitFor(
    () => {
      expect(vi.mocked(fetchTasks)).toHaveBeenCalled()
      // Post-data render happened, so the captured handler closes over the
      // loaded task list (see the renderCount note above).
      expect(renderCount).toBeGreaterThanOrEqual(2)
      expect(capturedProps.onEventDrop).not.toBeNull()
    },
    { timeout: 5000 },
  )
}

beforeEach(() => {
  capturedProps.onEventDrop = null
  renderCount = 0
  mockAddToast.mockReset()
  vi.mocked(fetchTasks).mockReset()
  vi.mocked(updateTask).mockReset()
})

afterEach(() => {
  vi.clearAllMocks()
})

// ── 8. Tests ──────────────────────────────────────────────────────────────────

describe.each(ZONES)(
  'CalendarScreen drag-time (#2302) in $name: dropping a due entry keeps the local time of day',
  (zone) => {
    const savedTz = process.env.TZ

    beforeAll(() => {
      process.env.TZ = zone.name
    })

    afterAll(() => {
      process.env.TZ = savedTz
    })

  it('CONTROL (instrument): the zone pin took effect with this zone\'s exact offsets', () => {
    // Proves the pin is really in effect BEFORE any date assertion runs: a
    // host where it does not take effect fails HERE, loudly, instead of
    // letting every other row report wrong results. Covers winter, summer and
    // both behaviour-5 dates of this zone.
    expect(new Date(2026, 11, 26, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.winterOffset)
    expect(new Date(2026, 5, 23, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.summerOffset)
    expect(new Date(2026, 9, zone.dstStoredDay, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.dstStoredOffset)
    expect(new Date(2026, zone.dstNewDayMonth, zone.dstNewDay, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.dstNewDayOffset)
  })

  it('behaviour 1: an all-day drop of a due with 14:00 local saves 14:00 local on the new day', async () => {
    // Issue brief behaviour 1 / #2302 "Expected: the new day with the same time
    // of day." Stored due 26 Dec 14:00 local. All-day drop to 29 Dec:
    // the handler receives 29 Dec local MIDNIGHT (what the real library hands
    // over), and the saved value must still be 29 Dec 14:00 local.
    // RED today: the save writes the dropped midnight instead.
    const originalDue = new Date(2026, 11, 26, 14, 0, 0, 0).toISOString() // local 26 Dec 14:00
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockResolvedValue(makeTask({ due: originalDue }) as never)
    const { qc } = renderCalendarScreen()
    await waitForQueriesLoaded()
    expect(cacheTaskDue(qc, 'task-1')).toBe(originalDue) // instrument: fixture reached the cache

    const newStart = new Date(2026, 11, 29, 0, 0, 0, 0) // local midnight of the target day
    const oldStart = new Date(2026, 11, 26, 0, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      newStart,
      oldStart,
      true,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [calledId, calledData] = vi.mocked(updateTask).mock.calls[0]
    expect(calledId).toBe('task-1')
    // 14:00 local on the NEW day — same clock time as the original due.
    const expectedDue = new Date(2026, 11, 29, 14, 0, 0, 0).toISOString() // local 29 Dec 14:00
    expect(calledData.due).toBe(expectedDue)
  })

  it('behaviour 2 CONTROL: an all-day drop of a due stored at local midnight saves midnight of the new day', async () => {
    // Issue brief behaviour 2 / #2302 "Done when": a due without a time (saved
    // as midnight) stays at midnight. Green today by design; it must stay green
    // through the fix — an over-correction that shifts midnight dues fails here.
    const originalDue = new Date(2026, 11, 26, 0, 0, 0, 0).toISOString() // local 26 Dec 00:00
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockResolvedValue(makeTask({ due: originalDue }) as never)
    renderCalendarScreen()
    await waitForQueriesLoaded()

    const newStart = new Date(2026, 11, 29, 0, 0, 0, 0)
    const oldStart = new Date(2026, 11, 26, 0, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      newStart,
      oldStart,
      true,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [calledId, calledData] = vi.mocked(updateTask).mock.calls[0]
    expect(calledId).toBe('task-1')
    const expectedDue = new Date(2026, 11, 29, 0, 0, 0, 0).toISOString() // local 29 Dec 00:00
    expect(calledData.due).toBe(expectedDue)
  })

  it('behaviour 3: a due stored as UTC midnight keeps its local clock time in a non-UTC zone — same rule, no special case', async () => {
    // Issue brief behaviour 3. Stored 2026-06-23T00:00:00Z is an absolute
    // instant whose LOCAL clock reading depends on the zone (02:00 in a UTC+2
    // summer zone, 17:00 on the local day before in a UTC−7 summer zone) — NOT
    // "no time". Drop to 30 June: the same rule applies — the new day keeps the
    // stored value's LOCAL clock reading. RED today: the save writes local
    // midnight of the target day. This row also blocks a future "fix" that
    // special-cases UTC-midnight values as date-only.
    const originalDue = '2026-06-23T00:00:00.000Z' // the issue's example value
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockResolvedValue(makeTask({ due: originalDue }) as never)
    renderCalendarScreen()
    await waitForQueriesLoaded()

    const newStart = new Date(2026, 5, 30, 0, 0, 0, 0) // local midnight of 30 June
    const oldStart = new Date(2026, 5, 23, 0, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      newStart,
      oldStart,
      true,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [calledId, calledData] = vi.mocked(updateTask).mock.calls[0]
    expect(calledId).toBe('task-1')
    // Expected value FIXED per zone from the issue's rule: the stored
    // UTC-midnight instant is 02:00 local in this zone's summer (UTC+2) and
    // 17:00 local in the other suite zone's summer (UTC−7). The value is a
    // constant of the zone, deliberately NOT read back from the stored value
    // at runtime — the oracle must not repeat the arithmetic the product has
    // to do.
    const expectedDue = new Date(
      2026,
      5,
      30,
      zone.utcMidnightLocalHour,
      zone.utcMidnightLocalMinute,
      0,
      0,
    ).toISOString()
    expect(calledData.due).toBe(expectedDue)
  })

  it('behaviour 4 CONTROL: a drop onto a timed slot saves the slot time', async () => {
    // Issue brief behaviour 4: on a week/day-view slot drop the slot's time
    // counts, as today. Green today by design; the fix must not start
    // overwriting slot times with all-day logic.
    const originalDue = new Date(2026, 11, 26, 14, 0, 0, 0).toISOString()
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockResolvedValue(makeTask({ due: originalDue }) as never)
    renderCalendarScreen()
    await waitForQueriesLoaded()

    const slotStart = new Date(2026, 11, 29, 15, 45, 0, 0) // a timed slot, 15:45 local
    const oldStart = new Date(2026, 11, 26, 14, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      slotStart,
      oldStart,
      false,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [calledId, calledData] = vi.mocked(updateTask).mock.calls[0]
    expect(calledId).toBe('task-1')
    expect(calledData.due).toBe(slotStart.toISOString())
  })

  it('behaviour 10 CONTROL: a drop on the 00:00 slot of another day saves the slot midnight, not the source time', async () => {
    // Boundary of behaviour 4: the source due carries 14:00, but the drop
    // lands on the MIDNIGHT slot of the target day with allDay=false — the
    // slot rule wins even at midnight, so the saved value is 00:00 local on
    // that day, not 14:00. Green today by design; it must stay green through
    // the fix, which must carry the source time on all-day drops only.
    const originalDue = new Date(2026, 11, 26, 14, 0, 0, 0).toISOString()
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockResolvedValue(makeTask({ due: originalDue }) as never)
    renderCalendarScreen()
    await waitForQueriesLoaded()

    const midnightSlot = new Date(2026, 11, 29, 0, 0, 0, 0) // the 00:00 slot, local
    const oldStart = new Date(2026, 11, 26, 14, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      midnightSlot,
      oldStart,
      false,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [calledId, calledData] = vi.mocked(updateTask).mock.calls[0]
    expect(calledId).toBe('task-1')
    expect(calledData.due).toBe(midnightSlot.toISOString())
  })

  it('behaviour 5: a drop across this zone\'s clock change keeps the local clock time', async () => {
    // Issue brief behaviour 5. The drop dates are per zone so the move really
    // crosses the 2026 fall-back: in a UTC+1/+2 zone between 24 and 26 October
    // (change on 25 Oct), in the North-American Pacific zone between 31
    // October and 2 November (change on 1 Nov). Stored 14:00 local on the
    // summer side, dropped to the winter side: local 14:00 must survive the
    // offset change. A fix that preserves the UTC instant (or adds 24h epochs)
    // lands on 15:00 local and fails here. RED today.
    const originalDue = new Date(2026, 9, zone.dstStoredDay, 14, 0, 0, 0).toISOString() // local 14:00, summer side
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockResolvedValue(makeTask({ due: originalDue }) as never)
    renderCalendarScreen()
    await waitForQueriesLoaded()

    const newStart = new Date(2026, zone.dstNewDayMonth, zone.dstNewDay, 0, 0, 0, 0) // local midnight, winter side
    const oldStart = new Date(2026, 9, zone.dstStoredDay, 0, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      newStart,
      oldStart,
      true,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [calledId, calledData] = vi.mocked(updateTask).mock.calls[0]
    expect(calledId).toBe('task-1')
    const expectedDue = new Date(2026, zone.dstNewDayMonth, zone.dstNewDay, 14, 0, 0, 0).toISOString() // local 14:00, winter side
    expect(calledData.due).toBe(expectedDue)
  })
  },
)

describe.each(ZONES)(
  'CalendarScreen drag-time (#2302) in $name: dropping a due entry keeps the local time of day, later rows',
  (zone) => {
    const savedTz = process.env.TZ

    beforeAll(() => {
      process.env.TZ = zone.name
    })

    afterAll(() => {
      process.env.TZ = savedTz
    })

  it('CONTROL (instrument): the zone pin took effect with this zone\'s exact offsets', () => {
    // Proves the pin is really in effect BEFORE any date assertion runs: a
    // host where it does not take effect fails HERE, loudly, instead of
    // letting every other row report wrong results. Covers winter, summer and
    // both behaviour-5 dates of this zone.
    expect(new Date(2026, 11, 26, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.winterOffset)
    expect(new Date(2026, 5, 23, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.summerOffset)
    expect(new Date(2026, 9, zone.dstStoredDay, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.dstStoredOffset)
    expect(new Date(2026, zone.dstNewDayMonth, zone.dstNewDay, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.dstNewDayOffset)
  })

  it('behaviour 6: Undo restores the exact original due value, time included', async () => {
    // Issue brief behaviour 6 / #2302 "Done when": after Undo the time is
    // unchanged. The undo path receives the old position as old-day MIDNIGHT
    // (all-day normalization), yet must restore the exact original stored
    // value. RED today: undo saves the old-day midnight instead.
    const originalDue = new Date(2026, 11, 26, 14, 0, 0, 0).toISOString() // local 26 Dec 14:00
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockResolvedValue(makeTask({ due: originalDue }) as never)
    renderCalendarScreen()
    await waitForQueriesLoaded()

    const newStart = new Date(2026, 11, 29, 0, 0, 0, 0)
    const oldStart = new Date(2026, 11, 26, 0, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      newStart,
      oldStart,
      true,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(mockAddToast).toHaveBeenCalledOnce())
    const toastArg = mockAddToast.mock.calls[0][0]
    expect(toastArg.variant).toBe('success')
    expect(toastArg.action).toBeDefined()
    expect(toastArg.action.label).toBe('Undo')

    await act(async () => {
      toastArg.action.onClick()
    })

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2))
    const [undoId, undoData] = vi.mocked(updateTask).mock.calls[1]
    expect(undoId).toBe('task-1')
    // The EXACT old value — original instant, not the old day's midnight.
    expect(undoData.due).toBe(originalDue)
  })

  it('behaviour 7: the optimistic cache entry holds the same value the save will hold', async () => {
    // Issue brief behaviour 7. Before the server answers, the optimistic patch
    // must already show the NEW day with the SAME local time — the identical
    // instant behaviour 1 expects in the saved value. RED today: the patch
    // writes the dropped midnight. updateTask never resolves so the patch is
    // observed in isolation.
    const originalDue = new Date(2026, 11, 26, 14, 0, 0, 0).toISOString()
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockReturnValue(new Promise<never>(() => {}) as never)
    const { qc } = renderCalendarScreen()
    await waitForQueriesLoaded()

    const newStart = new Date(2026, 11, 29, 0, 0, 0, 0)
    const oldStart = new Date(2026, 11, 26, 0, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      newStart,
      oldStart,
      true,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    const expectedDue = new Date(2026, 11, 29, 14, 0, 0, 0).toISOString() // local 29 Dec 14:00
    await waitFor(() => {
      expect(cacheTaskDue(qc, 'task-1')).toBe(expectedDue)
    })
    // The save was attempted exactly once and never answered: the value in the
    // cache is purely the optimistic write.
    expect(vi.mocked(updateTask)).toHaveBeenCalledOnce()
  })

  it('behaviour 8 CONTROL: a server refusal restores the original due value with its time', async () => {
    // Issue brief behaviour 8. Green today by design (the per-item rollback
    // restores the captured task); it must stay green through the fix. The old
    // value here carries a time, so a rollback that loses it fails here.
    const originalDue = new Date(2026, 11, 26, 14, 0, 0, 0).toISOString() // local 26 Dec 14:00
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: originalDue })] as never)
    vi.mocked(updateTask).mockRejectedValueOnce(new Error('400 Bad Request'))
    const { qc } = renderCalendarScreen()
    await waitForQueriesLoaded()

    const newStart = new Date(2026, 11, 29, 0, 0, 0, 0)
    const oldStart = new Date(2026, 11, 26, 0, 0, 0, 0)
    const { arg, revert } = makeDropArg(
      { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
      newStart,
      oldStart,
      true,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(revert).toHaveBeenCalledOnce())
    await waitFor(() => {
      expect(cacheTaskDue(qc, 'task-1')).toBe(originalDue)
    })
    expect(mockAddToast).toHaveBeenCalledOnce()
    expect(mockAddToast.mock.calls[0][0].variant).toBe('error')
  })

  it('behaviour 9 CONTROL: a scheduled-entry drop keeps the whole trigger with the slot at_ms and sibling config keys', async () => {
    // Issue brief behaviour 9: kind task-fire behaves exactly as today. Green
    // today by design; the fix must not touch this path. Full trigger shape:
    // type kept, at_ms = slot instant, sibling config key kept, no due sent.
    const originalAtMs = new Date(2026, 11, 26, 9, 0, 0, 0).getTime()
    const taskWithTrigger = makeTask({
      id: 'task-fire-1',
      trigger: { type: 'once', config: { at_ms: originalAtMs, foo: 'bar' } },
      due: undefined,
    })
    vi.mocked(fetchTasks).mockResolvedValue([taskWithTrigger] as never)
    vi.mocked(updateTask).mockResolvedValue(taskWithTrigger as never)
    const { qc } = renderCalendarScreen()
    await waitForQueriesLoaded()
    // Instrument: the loaded cache holds the trigger task with its sibling
    // config key BEFORE the drop fires, so the handler's task lookup inside
    // persistReschedule cannot miss (a miss would silently rebuild the config
    // from the not-found fallbacks and lose the sibling key).
    await waitFor(() => {
      const cached = qc
        .getQueryData<Task[]>(tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }))
        ?.find((t) => t.id === 'task-fire-1')
      expect((cached?.trigger?.config as Record<string, unknown> | undefined)?.foo).toBe('bar')
    })

    const slotStart = new Date(2026, 11, 29, 15, 45, 0, 0)
    const oldStart = new Date(2026, 11, 26, 9, 0, 0, 0)
    const { arg } = makeDropArg(
      { kind: 'task-fire', taskId: 'task-fire-1', icon: 'Clock', status: 'next' },
      slotStart,
      oldStart,
      false,
    )

    await act(async () => {
      capturedProps.onEventDrop!(arg)
    })

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [calledId, calledData] = vi.mocked(updateTask).mock.calls[0]
    expect(calledId).toBe('task-fire-1')
    // Exactly a trigger update — never a due.
    expect(Object.keys(calledData)).toEqual(['trigger'])
    expect(calledData.trigger!.type).toBe('once')
    expect(calledData.trigger!.config.at_ms).toBe(slotStart.getTime())
    expect((calledData.trigger!.config as Record<string, unknown>).foo).toBe('bar')
  })
  },
)
