/**
 * CalendarScreen.dragResilience.test.tsx
 *
 * Drop-resilience rows for the calendar drag fix (#2302): three situations a
 * real calendar meets while a due entry is being dragged, beyond the plain
 * same-time-of-day rule covered by CalendarScreen.dragTime.test.tsx.
 *
 * Oracle source (expected values derive from these, never from the code):
 *   - Clock-change rows (spring and fall): the all-day drop of a due entry
 *     keeps its LOCAL time of day. On a day where the clocks skip a local
 *     hour (spring forward), the kept wall time does not exist, and the save
 *     lands on the local time it becomes on that day: 02:30 becomes 03:30,
 *     same day. On a day where one local hour happens twice (fall back), the
 *     wall time survives if the saved moment reads that wall time — either
 *     pass of the doubled hour satisfies the rule, and the row says so.
 *   - Disappeared-task row: the task (or its due date) leaves the list while
 *     the entry is being dragged. The drop must not invent a save: the entry
 *     moves back, no request is sent, and the error text "Couldn't
 *     reschedule — please try again" reaches the user.
 *   - Changed-due row: a refetch that lands while the drag is under way
 *     changes the due time of day (14:00 becomes 16:30). The drop reads the
 *     task as listed NOW: the save carries the NEW time on the target day,
 *     and Undo restores exactly that value — never the time the drag started
 *     from.
 *
 * Harness: the same boundary mocks as CalendarScreen.dragTime.test.tsx.
 * jsdom cannot compute FullCalendar pointer geometry, so FullCalendarView is
 * stubbed at the module boundary and each test fires the captured onEventDrop
 * handler with a synthetic EventDropArg. An all-day drop delivers a start
 * normalized to LOCAL MIDNIGHT of the target day; the synthetic args use that
 * shape. "While the drag is under way" is simulated at the list boundary the
 * product actually reads: the cache of the task list changes between the
 * render the entry was grabbed from and the drop. The network edge
 * (updateTask, fetchTasks) and the toast edge (addToast) are mocked; the
 * QueryClient cache is REAL so the optimistic write and the rollback are
 * observable. CalendarScreen itself is never mocked or spied.
 *
 * Time zone: the file pins its own zone per run (the runner config pins TZ
 * for the workers, so an invocation-level TZ would be overridden) and every
 * row runs twice — once per zone in the two-zone set declared below. Each
 * zone states its exact offsets and the fixed instants the rules produce
 * there; the first test per zone proves the pin took effect before any date
 * assertion. The stored and expected values are FIXED UTC instant strings
 * with their local readings stated as comments — the oracle never re-reads
 * or re-derives them at runtime.
 */

import { describe, it, expect, vi, beforeAll, afterAll, beforeEach, afterEach } from 'vitest'
import { render, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { EventDropArg } from '@fullcalendar/core'
import { CalendarScreen } from './CalendarScreen'
import type { CalendarEventExtProps } from '@/components/calendar/types'
import type { Task } from '@/lib/api'

// This pod runs two heavy lanes side by side on about half a core each, and a
// loaded run of this file can spend 30s+ on imports and DOM churn alone. The
// CI gate runs on dedicated machines — this budget only pads the pod, it
// does not weaken any assertion.
vi.setConfig({ testTimeout: 60_000 })

// ── 1. Mock FullCalendarView — capture props so tests can invoke handlers ──────

type CapturedProps = {
  onEventDrop: ((arg: EventDropArg) => void) | null
}

const capturedProps: CapturedProps = {
  onEventDrop: null,
}

// Render counter: the stub is re-rendered when the tasks query resolves, so a
// count of at least 2 (initial + post-data) proves the captured handler closes
// over the loaded task list — firing against the pre-data closure would hit
// the handler's not-found fallbacks instead of the product behaviour.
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

// getTimezoneOffset() semantics: minutes WEST of UTC (positive = west of
// UTC). Every stored and expected due is a FIXED UTC instant string whose
// local reading is stated in the comment next to it, derived from the rules
// in the oracle source — never re-computed from the running zone at runtime.
// The instrument row proves the zone pin took effect on every date a
// clock-change row touches.
const ZONES = [
  {
    name: 'Europe/Berlin',
    winterOffset: -60, // CET, December (UTC+1)
    summerOffset: -120, // CEST, June (UTC+2)
    // Spring row: this zone's 2026 spring-forward is 29 March — 02:00 CET
    // becomes 03:00 CEST, so local 02:30 does not exist on that day.
    springStoredDue: '2026-03-28T01:30:00.000Z', // 02:30 local, 28 March (CET)
    springStoredOffset: -60, // 28 March is still winter time
    springDropMonth: 2, // March (0-indexed)
    springDropDay: 29,
    springDropOffset: -120, // 29 March is summer time
    springExpectedDue: '2026-03-29T01:30:00.000Z', // 03:30 local on 29 March (CEST)
    // Fall row: this zone's 2026 fall-back is 25 October — 03:00 CEST
    // becomes 02:00 CET, so local 02:30 happens twice on that day.
    fallOldMonth: 9, // October (0-indexed)
    fallOldDay: 24,
    fallStoredDue: '2026-10-24T00:30:00.000Z', // 02:30 local, 24 October (CEST)
    fallStoredOffset: -120,
    fallDropMonth: 9, // October (0-indexed)
    fallDropDay: 25,
    fallDropOffset: -60, // 25 October is winter time from 03:00 local on
    fallExpectedDueA: '2026-10-25T00:30:00.000Z', // 02:30 local, first pass (CEST)
    fallExpectedDueB: '2026-10-25T01:30:00.000Z', // 02:30 local, second pass (CET)
    // Changed-due row: a plain winter week, no clock change involved.
    changeDay: 8, // December
    changeDropDay: 11, // December
    changeOldDue: '2026-12-08T13:00:00.000Z', // 14:00 local (CET)
    changeNewDue: '2026-12-08T15:30:00.000Z', // 16:30 local (CET)
    changeSavedDue: '2026-12-11T15:30:00.000Z', // 16:30 local on 11 December (CET)
    changeUndoDue: '2026-12-08T15:30:00.000Z', // 16:30 local, not the drag-start 14:00
  },
  {
    name: 'America/Los_Angeles',
    winterOffset: 480, // PST, December (UTC−8)
    summerOffset: 420, // PDT, June (UTC−7)
    // Spring row: this zone's 2026 spring-forward is 8 March — 02:00 PST
    // becomes 03:00 PDT, so local 02:30 does not exist on that day.
    springStoredDue: '2026-03-07T10:30:00.000Z', // 02:30 local, 7 March (PST)
    springStoredOffset: 480,
    springDropMonth: 2, // March (0-indexed)
    springDropDay: 8,
    springDropOffset: 420,
    springExpectedDue: '2026-03-08T10:30:00.000Z', // 03:30 local on 8 March (PDT)
    // Fall row: this zone's 2026 fall-back is 1 November — 02:00 PDT becomes
    // 01:00 PST, so local 01:30 happens twice on that day (this zone's
    // doubled hour is one hour earlier than the other zone's).
    fallOldMonth: 9, // October (0-indexed)
    fallOldDay: 31,
    fallStoredDue: '2026-10-31T08:30:00.000Z', // 01:30 local, 31 October (PDT)
    fallStoredOffset: 420,
    fallDropMonth: 10, // November (0-indexed)
    fallDropDay: 1,
    fallDropOffset: 480, // 1 November is winter time from 02:00 local on
    fallExpectedDueA: '2026-11-01T08:30:00.000Z', // 01:30 local, first pass (PDT)
    fallExpectedDueB: '2026-11-01T09:30:00.000Z', // 01:30 local, second pass (PST)
    // Changed-due row: a plain winter week. 16:30 local on 8 December is
    // 00:30 UTC on the NEXT UTC day — the instant strings carry that.
    changeDay: 8, // December
    changeDropDay: 11, // December
    changeOldDue: '2026-12-08T22:00:00.000Z', // 14:00 local (PST)
    changeNewDue: '2026-12-09T00:30:00.000Z', // 16:30 local (PST)
    changeSavedDue: '2026-12-12T00:30:00.000Z', // 16:30 local on 11 December (PST)
    changeUndoDue: '2026-12-09T00:30:00.000Z', // 16:30 local, not the drag-start 14:00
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
 * `allDay` is required: the real library always sends it — true for an
 * all-day drop (`newStart`/`oldStart` are LOCAL MIDNIGHT instants after the
 * library's all-day normalization), false for a timed-slot drop.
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
      // loaded task list.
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
  'CalendarScreen drag resilience (#2302) in $name',
  (zone) => {
    const savedTz = process.env.TZ

    beforeAll(() => {
      process.env.TZ = zone.name
    })

    afterAll(() => {
      process.env.TZ = savedTz
    })

    it("CONTROL (instrument): the zone pin took effect with this zone's exact offsets", () => {
      // Proves the pin is really in effect BEFORE any date assertion runs,
      // on every date a row below touches. A host where the pin does not
      // take effect fails HERE, loudly, instead of letting the clock-change
      // rows report wrong results.
      expect(new Date(2026, 11, 26, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.winterOffset)
      expect(new Date(2026, 5, 23, 12, 0, 0, 0).getTimezoneOffset()).toBe(zone.summerOffset)
      expect(new Date(2026, 2, zone.springDropDay - 1, 12, 0, 0, 0).getTimezoneOffset()).toBe(
        zone.springStoredOffset,
      )
      expect(new Date(2026, zone.springDropMonth, zone.springDropDay, 12, 0, 0, 0).getTimezoneOffset()).toBe(
        zone.springDropOffset,
      )
      expect(new Date(2026, zone.fallOldMonth, zone.fallOldDay, 12, 0, 0, 0).getTimezoneOffset()).toBe(
        zone.fallStoredOffset,
      )
      expect(new Date(2026, zone.fallDropMonth, zone.fallDropDay, 12, 0, 0, 0).getTimezoneOffset()).toBe(
        zone.fallDropOffset,
      )
    })

    it('a due the spring clock change skips is saved as the local time it becomes on that day', async () => {
      // The stored due reads 02:30 local on the day before the spring
      // forward; the entry is dropped as an ALL-DAY entry onto the change
      // day itself, where that wall time does not exist. Keeping the local
      // time of day means the save lands on the time the clocks skipped to:
      // 03:30 local, same day. A save of the dropped midnight, or of the
      // original instant, fails here.
      vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: zone.springStoredDue })] as never)
      vi.mocked(updateTask).mockResolvedValue(makeTask({ due: zone.springStoredDue }) as never)
      const { qc } = renderCalendarScreen()
      await waitForQueriesLoaded()
      expect(cacheTaskDue(qc, 'task-1')).toBe(zone.springStoredDue) // instrument: fixture reached the cache

      const newStart = new Date(2026, zone.springDropMonth, zone.springDropDay, 0, 0, 0, 0)
      const oldStart = new Date(2026, zone.springDropMonth, zone.springDropDay - 1, 0, 0, 0, 0)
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
      expect(calledData.due).toBe(zone.springExpectedDue)
    })

    it('a due on the day whose local hour happens twice keeps the wall time (either moment of it)', async () => {
      // This zone's fall-back repeats one local hour on the drop day: the
      // kept wall time occurs twice, and keeping the local time of day is
      // satisfied by EITHER moment that reads that wall time on that day —
      // the first pass on the summer side or the second pass on the winter
      // side, one UTC hour apart. The row pins "the wall time survived"; a
      // save of the dropped midnight, or of any other wall time, fails here.
      vi.mocked(fetchTasks).mockResolvedValue([makeTask({ due: zone.fallStoredDue })] as never)
      vi.mocked(updateTask).mockResolvedValue(makeTask({ due: zone.fallStoredDue }) as never)
      const { qc } = renderCalendarScreen()
      await waitForQueriesLoaded()
      expect(cacheTaskDue(qc, 'task-1')).toBe(zone.fallStoredDue) // instrument: fixture reached the cache

      const newStart = new Date(2026, zone.fallDropMonth, zone.fallDropDay, 0, 0, 0, 0)
      const oldStart = new Date(2026, zone.fallOldMonth, zone.fallOldDay, 0, 0, 0, 0)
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
      expect([zone.fallExpectedDueA, zone.fallExpectedDueB]).toContain(calledData.due)
    })

    it('a task that leaves the list mid-drag: the entry goes back, nothing is saved, the error is shown', async () => {
      // The object is deleted elsewhere while the drag is under way: the
      // next refetch no longer returns it, while the calendar the entry was
      // grabbed from still shows it. The drop must not invent a save — the
      // entry moves back (revert), no request is sent, and the panel's own
      // error text reaches the user. The same handler branch covers a due
      // date that disappears while the task itself is still listed.
      const draggedDue = new Date(2026, 11, 8, 14, 0, 0, 0).toISOString()
      vi.mocked(fetchTasks)
        .mockResolvedValueOnce([makeTask({ due: draggedDue })] as never)
        .mockResolvedValueOnce([] as never)
        .mockResolvedValue([] as never)
      vi.mocked(updateTask).mockResolvedValue(makeTask({ due: draggedDue }) as never)
      const { qc } = renderCalendarScreen()
      await waitForQueriesLoaded()

      // The deletion elsewhere lands: the list no longer holds the task.
      await act(async () => {
        await qc.invalidateQueries({
          queryKey: tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }),
        })
      })
      expect(cacheTaskDue(qc, 'task-1')).toBeUndefined()

      const newStart = new Date(2026, 11, 11, 0, 0, 0, 0)
      const oldStart = new Date(2026, 11, 8, 0, 0, 0, 0)
      const { arg, revert } = makeDropArg(
        { kind: 'task-due', taskId: 'task-1', icon: 'Circle', status: 'next' },
        newStart,
        oldStart,
        true,
      )

      await act(async () => {
        capturedProps.onEventDrop!(arg)
      })

      // The entry moves back …
      expect(revert).toHaveBeenCalledOnce()
      // … nothing is saved …
      expect(vi.mocked(updateTask)).not.toHaveBeenCalled()
      // … and the error text reaches the user.
      expect(mockAddToast).toHaveBeenCalledWith(
        expect.objectContaining({
          message: "Couldn't reschedule — please try again",
          variant: 'error',
        }),
      )
    })

    it('a due the list changed mid-drag is saved with the NEW time of day, and Undo restores that same value', async () => {
      // The entry is grabbed while the list shows 14:00 local; a refetch
      // that lands while the drag is under way changes the due to 16:30
      // local on the same day. The drop must read the task as listed NOW:
      // the save carries 16:30 local on the target day, and Undo must
      // restore exactly that value — never the 14:00 instant the drag
      // started from.
      vi.mocked(fetchTasks)
        .mockResolvedValueOnce([makeTask({ due: zone.changeOldDue })] as never)
        .mockResolvedValueOnce([makeTask({ due: zone.changeNewDue })] as never)
        .mockResolvedValue([makeTask({ due: zone.changeNewDue })] as never)
      vi.mocked(updateTask).mockResolvedValue(makeTask({ due: zone.changeNewDue }) as never)
      const { qc } = renderCalendarScreen()
      await waitForQueriesLoaded()

      // The refetch lands while the drag is under way: the list now holds
      // the new time of day.
      await act(async () => {
        await qc.invalidateQueries({
          queryKey: tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }),
        })
      })
      expect(cacheTaskDue(qc, 'task-1')).toBe(zone.changeNewDue)

      const newStart = new Date(2026, 11, zone.changeDropDay, 0, 0, 0, 0)
      const oldStart = new Date(2026, 11, zone.changeDay, 0, 0, 0, 0)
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
      // The NEW time of day on the target day — not the drag-start 14:00,
      // not the dropped midnight.
      expect(calledData.due).toBe(zone.changeSavedDue)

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
      // Exactly the value the list held at drop time (16:30 local) — the
      // drag-start 14:00 instant is a different string and fails here.
      expect(undoData.due).toBe(zone.changeUndoDue)
    })
  },
)
