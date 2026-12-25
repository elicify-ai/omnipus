/**
 * CalendarScreen.taskEdits.eventEditor.test.tsx
 *
 * Issue #2293 — companion file to CalendarScreen.taskEdits.test.tsx. That
 * file stubs the calendar's create/series editor at the module boundary; a
 * module mock applies to the whole file, so the rows that need the REAL
 * editor live here instead.
 *
 * Behaviour under test, taken from the issue (never from the code):
 *
 * 1. Editing a recurring occurrence's to-do list through the event editor
 *    composes: after the first to-do is saved and the list is fetched again,
 *    it is still there, the second add's request carries BOTH to-dos, and
 *    ticking a second to-do does not undo the first tick.
 * 2. Text typed into the editor's own form but not saved yet (the title)
 *    survives a refetch of the task list.
 * 3. When the open task is deleted elsewhere and its panel or editor closes
 *    because of it, its calendar entry is gone — the focus must land on the
 *    calendar area element instead of being lost to the page body. A normal
 *    close still returns the focus to the chip that opened the panel.
 * 4. Switching the calendar to another workspace and back does not reopen a
 *    panel the user did not ask for.
 * 5. The open panel and editor stay open while the list is fetched again and
 *    when that fetch fails.
 *
 * Harness: the real CalendarScreen, the real event editor, the real detail
 * panel, and the real query cache. Only the network layer is replaced — an
 * in-memory task store that stores exactly what each request sends and
 * serves it back on the next fetch. jsdom cannot lay out FullCalendar, so
 * the grid is stubbed at the module boundary; its stub renders one focusable
 * chip per event and fires the same onEventClick contract, which lets the
 * close-focus rows observe where focus actually lands.
 */

import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, fireEvent, waitFor, within, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { EventClickArg } from '@fullcalendar/core'
import type { DateClickArg } from '@fullcalendar/interaction'
import { CalendarScreen } from './CalendarScreen'
import { tasksQueryKeys, fetchTasks, setTaskTodos } from '@/lib/api'
import type { Task, TaskTrigger } from '@/lib/api'
import type { TaskOccurrenceSet } from '@/lib/api/generated/openapi-types'

// This pod runs two heavy lanes side by side on about half a core each, and a
// loaded run of this file can spend 30s+ on imports and DOM churn alone. The
// CI gate runs on dedicated machines — this budget only pads the pod, it
// does not weaken any assertion.
vi.setConfig({ testTimeout: 60_000 })

// Radix internals need shims jsdom does not provide (repo-wide convention —
// see TaskDetailSlideOver.planMember.test.tsx). The recurrence picker inside
// the editor additionally needs a ResizeObserver stub.
beforeAll(() => {
  if (!Element.prototype.hasPointerCapture) {
    Element.prototype.hasPointerCapture = () => false
  }
  Element.prototype.scrollIntoView = vi.fn()
  if (typeof window !== 'undefined' && !window.ResizeObserver) {
    window.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver
  }
})

// ── Grid stub — jsdom cannot lay out FullCalendar ────────────────────────────
// Renders one focusable chip per event so the close-focus rows can observe
// where focus lands, and fires the same onEventClick shape FullCalendar does.

const calendarGrid: { onEventClick: ((arg: EventClickArg) => void) | null } = {
  onEventClick: null,
}

// The create flow's entry point (a day/slot click), captured the same way.
const createFlow: { onDateClick: ((arg: DateClickArg) => void) | null } = {
  onDateClick: null,
}

vi.mock('@/components/calendar/FullCalendarView', () => ({
  FullCalendarView: (props: {
    events?: Array<{ id: string; title: string; extendedProps: { kind: string; taskId: string } }>
    onEventClick?: (arg: EventClickArg) => void
    onDateClick?: (arg: DateClickArg) => void
  }) => {
    calendarGrid.onEventClick = props.onEventClick ?? null
    createFlow.onDateClick = props.onDateClick ?? null
    return (
      <div data-testid="fullcalendar-stub">
        {(props.events ?? []).map((ev) => (
          <button
            key={ev.id}
            type="button"
            data-testid={`chip-${ev.extendedProps.kind}-${ev.extendedProps.taskId}`}
            onClick={(e) =>
              props.onEventClick?.({
                event: { extendedProps: ev.extendedProps },
                jsEvent: { target: e.currentTarget },
              } as unknown as EventClickArg)
            }
          >
            {ev.title}
          </button>
        ))}
        {/* Day-cell stand-in: a focusable trigger nested inside a
        tabindex="-1" harness, matching FullCalendar's own structure — the
        harness element carries tabindex="-1", the interactive element does
        not. */}
        <span data-testid="fc-day-harness" tabIndex={-1}>
          <button
            type="button"
            data-testid="fc-day-trigger"
            onClick={(e) =>
              props.onDateClick?.({
                date: new Date(2026, 5, 24),
                allDay: true,
                jsEvent: { target: e.currentTarget },
              } as unknown as DateClickArg)
            }
          >
            Jun 24
          </button>
        </span>
      </div>
    )
  },
}))

vi.mock('@/components/calendar/CalendarToolbar', () => ({
  CalendarToolbar: () => <div data-testid="calendar-toolbar-stub" />,
}))

// ── Occurrences ───────────────────────────────────────────────────────────────
// The occurrence query is not under test; the fixture set below is what turns
// the recurring task into a real occurrence chip. The editor also imports this
// hook for its draft-rule preview — it passes different arguments (no
// activeStart), and gets an empty set so no preview rows render.

let occurrenceSetsData: TaskOccurrenceSet[] = []

vi.mock('@/lib/calendar/useOccurrences', () => ({
  useOccurrences: (args?: Record<string, unknown>) => ({
    data: args && 'activeStart' in args ? occurrenceSetsData : [],
    isError: false,
    isLoading: false,
  }),
}))

// ── The network layer: a small in-memory task store ──────────────────────────
// fetchTasks serves a deep clone of the store, filtered to the requested
// workspace (the calendar re-fetches when its workspace prop changes).
// setTaskTodos stores exactly the array the request sent. The hold/fail
// switches let a row observe the open panels during an in-flight refetch and
// after a failed one.

let store: Map<string, Task>
let holdFetches = false
let heldResolvers: Array<() => void> = []
let failFetches = false

function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchTasks: vi.fn(async (params?: { workspace_id?: string }) => {
      if (holdFetches) {
        await new Promise<void>((resolve) => {
          heldResolvers.push(resolve)
        })
      }
      if (failFetches) throw new Error('in-memory store: fetch failed')
      const all = [...store.values()].map((t) => clone(t))
      if (!params?.workspace_id) return all
      return all.filter((t) => t.workspace_id === params.workspace_id)
    }),
    setTaskTodos: vi.fn(async (taskId: string, todos: Task['todos']) => {
      const current = store.get(taskId)
      if (!current) throw new Error(`task ${taskId} not found`)
      const next = { ...current, todos: clone(todos) }
      store.set(taskId, next as Task)
      return clone(next)
    }),
    fetchAgents: vi.fn().mockResolvedValue([
      {
        figure: 'Omnipus',
        role: 'general',
        id: 'mia',
        name: 'Mia',
        type: 'core',
        locked: true,
        status: 'idle',
        soul: '',
      },
    ]),
    fetchPlans: vi.fn().mockResolvedValue([]),
    fetchWorkspaces: vi.fn().mockResolvedValue([]),
    fetchSubtasks: vi.fn().mockResolvedValue([]),
    fetchTaskEvidence: vi.fn().mockResolvedValue([]),
    fetchTaskVerdicts: vi.fn().mockResolvedValue([]),
    fetchTaskRuns: vi.fn().mockResolvedValue([]),
    fetchTask: vi.fn().mockResolvedValue(null),
    fetchPlan: vi.fn().mockResolvedValue(null),
    fetchWorkspaceDelegation: vi.fn().mockRejectedValue(new Error('not mocked')),
  }
})

// ── Router and toasts ─────────────────────────────────────────────────────────

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

const mockAddToast = vi.fn()

vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: typeof mockAddToast }) => unknown) => {
    const uiStore = { addToast: mockAddToast }
    return selector ? selector(uiStore) : uiStore
  },
}))

// ── Fixtures ──────────────────────────────────────────────────────────────────

const WORKSPACE_ID = 'ws-2293'
const OTHER_WORKSPACE_ID = 'ws-2293-other'
// An arbitrary fixed occurrence instant (2026-07-07 09:00 UTC).
const OCCURRENCE_MS = Date.UTC(2026, 6, 7, 9, 0, 0)

const RECURRING_TRIGGER: TaskTrigger = {
  type: 'recurring',
  config: {
    rrule: 'FREQ=DAILY;COUNT=5',
    dtstart_ms: OCCURRENCE_MS,
    tz: 'UTC',
  },
}

function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-open',
    title: 'Calendar task',
    action: 'llm',
    status: 'next',
    priority: 3,
    workspace_id: WORKSPACE_ID,
    owner: 'alice',
    created_by: 'alice',
    created_at: '2026-06-20T10:00:00Z',
    updated_at: '2026-06-20T10:00:00Z',
    surface: 'user',
    due: '2026-06-23T00:00:00Z',
    ...overrides,
  } as Task
}

/** The recurring task the occurrence rows open from the calendar grid. */
function makeRecurringTask(overrides: Partial<Task> = {}): Task {
  return makeTask({
    id: 'task-occ',
    title: 'Recurrence source',
    due: undefined,
    trigger: RECURRING_TRIGGER,
    ...overrides,
  })
}

function seedStore(tasks: Task[]) {
  store = new Map(tasks.map((t) => [t.id, t]))
  occurrenceSetsData = []
  holdFetches = false
  heldResolvers = []
  failFetches = false
}

function seedOccurrenceFor(taskId: string) {
  occurrenceSetsData = [
    { task_id: taskId, occurrences_ms: [OCCURRENCE_MS], day_buckets: [], truncated: false },
  ]
}

function makeClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
}

function renderScreen(workspaceId: string) {
  const client = makeClient()
  const view = render(
    <QueryClientProvider client={client}>
      <CalendarScreen workspaceId={workspaceId} />
    </QueryClientProvider>,
  )
  return { client, view }
}

// ── Interaction helpers ───────────────────────────────────────────────────────

/** The detail sheet's dialog. A Radix popover open on top of it ALSO carries
 * role="dialog" (PopperContent), so the sheet is picked out by aria-modal. */
function sheetDialog(): HTMLElement {
  const dialog = screen
    .getAllByRole('dialog')
    .find((d) => d.getAttribute('aria-modal') === 'true')
  expect(dialog).toBeDefined()
  return dialog as HTMLElement
}

function sheetDialogCount(): number {
  return screen
    .queryAllByRole('dialog')
    .filter((d) => d.getAttribute('aria-modal') === 'true').length
}

async function waitForCalendarListLoaded(client: QueryClient, workspaceId: string) {
  await waitFor(() => expect(calendarGrid.onEventClick).not.toBeNull())
  // The chip-click handler resolves the task from the calendar's own task
  // list; a click fired before the first fetch has landed finds nothing and
  // does nothing. Wait for the list to actually hold the task.
  await waitFor(() => {
    const list = client.getQueryData<Task[]>(tasksQueryKeys.list({ workspace_id: workspaceId }))
    expect(list?.length ?? 0).toBeGreaterThan(0)
  })
}

/** Opens the detail panel from a due-date chip. The stub chip is a real
 * focusable button, so the click also mirrors where a user's focus would be. */
async function openPanelFromChip(taskId: string, expectedTitle: string) {
  const chip = screen.getByTestId(`chip-task-due-${taskId}`)
  await act(async () => {
    fireEvent.click(chip)
  })
  await waitFor(() => {
    expect(within(sheetDialog()).getByRole('heading', { name: expectedTitle })).toBeInTheDocument()
  })
  return chip
}

/** The editor's title field. Its label renders "Title *" (required marker),
 * so the accessible name is matched by prefix. */
function titleInput() {
  return screen.getByLabelText(/^Title/)
}

/** Opens the event editor from a recurring occurrence chip. */
async function openEditorFromOccurrenceChip(taskId: string, expectedTitle: string) {
  const chip = screen.getByTestId(`chip-task-occurrence-${taskId}`)
  await act(async () => {
    fireEvent.click(chip)
  })
  // The editor's edit form mirrors the task into its own fields on mount.
  await waitFor(() => expect(titleInput()).toHaveValue(expectedTitle))
  return chip
}

/** Wait until the in-memory store's saved state has landed back in the task
 * list cache (the post-save invalidation refetch), then flush the re-render.
 * Gates follow-up assertions on a settled cache, so a red can only come from
 * the behaviour itself, never from a refetch still in flight. */
async function waitForSavedStateInCache(
  client: QueryClient,
  listParams: { workspace_id: string; surface?: string },
  check: (tasks: Task[]) => void,
) {
  await waitFor(() => {
    const list = client.getQueryData<Task[]>(tasksQueryKeys.list(listParams))
    expect(list).toBeDefined()
    check(list as Task[])
  })
  await act(async () => {})
}

/** Forces a refetch of every mounted task-list query and waits for it to
 * finish, without changing any stored data. */
async function refetchListAndSettle(client: QueryClient) {
  const before = vi.mocked(fetchTasks).mock.calls.length
  await act(async () => {
    await client.invalidateQueries({ queryKey: tasksQueryKeys.list() })
  })
  await waitFor(() => expect(vi.mocked(fetchTasks).mock.calls.length).toBeGreaterThan(before))
  await act(async () => {})
}

function addTodo(text: string) {
  // The draft input and the Add button have distinct accessible names here —
  // query each by its own role.
  fireEvent.change(screen.getByRole('textbox', { name: 'New checklist item' }), {
    target: { value: text },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Add checklist item' }))
}

beforeEach(() => {
  seedStore([])
  calendarGrid.onEventClick = null
  createFlow.onDateClick = null
  mockAddToast.mockReset()
  // Clear every mock's CALL HISTORY between tests (implementations — the
  // in-memory store handlers — stay). Without this, request-count and
  // request-order assertions read the previous test's calls too.
  vi.clearAllMocks()
})

// ── Row 1: the event editor's to-do list composes ────────────────────────────

describe('CalendarScreen — the event editor edits a recurring occurrence without losing earlier edits (issue #2293)', () => {
  it('two to-do adds: the second request carries BOTH to-dos, and the editor shows both', async () => {
    seedStore([makeRecurringTask({ todos: [] })])
    seedOccurrenceFor('task-occ')
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openEditorFromOccurrenceChip('task-occ', 'Recurrence source')

    addTodo('Call the vet')
    await waitFor(() => expect(vi.mocked(setTaskTodos)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-occ')?.todos).toEqual([
        expect.objectContaining({ text: 'Call the vet', status: 'pending' }),
      ])
    })

    addTodo('Renew the permit')
    await waitFor(() => expect(vi.mocked(setTaskTodos)).toHaveBeenCalledTimes(2))

    // The first to-do was already saved and the list was fetched again — the
    // second add must compose on top of it. Composed from a stale copy of the
    // task, the request carries the new to-do alone, and todos is a
    // full-replacement field, so the first to-do is silently erased.
    expect(vi.mocked(setTaskTodos).mock.calls[0]).toEqual([
      'task-occ',
      [expect.objectContaining({ text: 'Call the vet', status: 'pending' })],
    ])
    expect(vi.mocked(setTaskTodos).mock.calls[1]).toEqual([
      'task-occ',
      [
        expect.objectContaining({ text: 'Call the vet', status: 'pending' }),
        expect.objectContaining({ text: 'Renew the permit', status: 'pending' }),
      ],
    ])

    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-occ')?.todos).toHaveLength(2)
    })
    const dialog = sheetDialog()
    expect(within(dialog).getByRole('checkbox', { name: 'Toggle Call the vet' })).toBeInTheDocument()
    expect(
      within(dialog).getByRole('checkbox', { name: 'Toggle Renew the permit' }),
    ).toBeInTheDocument()
  })

  it('two ticks: the second request keeps the first tick, and both boxes show ticked', async () => {
    seedStore([
      makeRecurringTask({
        todos: [
          { text: 'Feed the dog', status: 'pending' },
          { text: 'Water the plants', status: 'pending' },
        ] as Task['todos'],
      }),
    ])
    seedOccurrenceFor('task-occ')
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openEditorFromOccurrenceChip('task-occ', 'Recurrence source')
    const dialog = sheetDialog()

    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Toggle Feed the dog' }))
    await waitFor(() => expect(vi.mocked(setTaskTodos)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-occ')?.todos).toEqual([
        expect.objectContaining({ text: 'Feed the dog', status: 'completed' }),
        expect.objectContaining({ text: 'Water the plants', status: 'pending' }),
      ])
    })

    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Toggle Water the plants' }))
    await waitFor(() => expect(vi.mocked(setTaskTodos)).toHaveBeenCalledTimes(2))

    // Ticking the second to-do recomposes from the saved list — the first
    // tick must survive in the request.
    expect(vi.mocked(setTaskTodos).mock.calls[0]).toEqual([
      'task-occ',
      [
        expect.objectContaining({ text: 'Feed the dog', status: 'completed' }),
        expect.objectContaining({ text: 'Water the plants', status: 'pending' }),
      ],
    ])
    expect(vi.mocked(setTaskTodos).mock.calls[1]).toEqual([
      'task-occ',
      [
        expect.objectContaining({ text: 'Feed the dog', status: 'completed' }),
        expect.objectContaining({ text: 'Water the plants', status: 'completed' }),
      ],
    ])

    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      const todos = tasks.find((t) => t.id === 'task-occ')?.todos ?? []
      expect(todos.every((todo) => todo.status === 'completed')).toBe(true)
    })
    expect(
      within(sheetDialog()).getByRole('checkbox', { name: 'Toggle Feed the dog' }),
    ).toHaveAttribute('aria-checked', 'true')
    expect(
      within(sheetDialog()).getByRole('checkbox', { name: 'Toggle Water the plants' }),
    ).toHaveAttribute('aria-checked', 'true')
  })
})

// ── Same title: the editor targets its task by id, not by title ──────────────

describe('CalendarScreen — the event editor targets its task by id when titles collide (issue #2293)', () => {
  it("a to-do added through the second task's editor goes to the second task, not the first with the same title", async () => {
    // Titles are free text and not unique — the occurrence chip names the
    // task by id, and the editor edits that task.
    seedStore([
      makeRecurringTask({ id: 'task-dup-1', title: 'Weekly sync', todos: [] }),
      makeRecurringTask({ id: 'task-dup-2', title: 'Weekly sync', todos: [] }),
    ])
    occurrenceSetsData = [
      { task_id: 'task-dup-1', occurrences_ms: [OCCURRENCE_MS], day_buckets: [], truncated: false },
      {
        task_id: 'task-dup-2',
        occurrences_ms: [OCCURRENCE_MS + 3_600_000],
        day_buckets: [],
        truncated: false,
      },
    ]
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openEditorFromOccurrenceChip('task-dup-2', 'Weekly sync')

    addTodo('Only on the second')
    await waitFor(() => expect(vi.mocked(setTaskTodos)).toHaveBeenCalledTimes(1))

    // The request carries the SECOND task's id.
    expect(vi.mocked(setTaskTodos).mock.calls[0][0]).toBe('task-dup-2')
    expect(vi.mocked(setTaskTodos).mock.calls[0][1]).toEqual([
      expect.objectContaining({ text: 'Only on the second', status: 'pending' }),
    ])

    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-dup-2')?.todos).toHaveLength(1)
      expect(tasks.find((t) => t.id === 'task-dup-1')?.todos).toHaveLength(0)
    })
  })
})

// ── Row 2: unsaved text in the editor's own form survives a refetch ──────────

describe('CalendarScreen — the event editor keeps unsaved form text across a list refetch (issue #2293)', () => {
  it('a title typed but not saved is still in the field after the task list is fetched again', async () => {
    seedStore([makeRecurringTask({ todos: [] })])
    seedOccurrenceFor('task-occ')
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openEditorFromOccurrenceChip('task-occ', 'Recurrence source')

    const field = titleInput()
    fireEvent.change(field, { target: { value: 'Renamed by hand' } })

    await refetchListAndSettle(client)

    expect(titleInput()).toHaveValue('Renamed by hand')
    // The editor itself must not have been disturbed by the refetch.
    expect(sheetDialogCount()).toBe(1)
  })
})

// ── Row 3: where focus lands when a close happens ────────────────────────────

describe('CalendarScreen — where focus lands when the panel or editor closes (issue #2293)', () => {
  // The calendar entry of a deleted task is gone, so nothing can put the
  // focus back on it. The focus must land on the calendar area element
  // instead of being lost to the page body.
  it('detail panel: when the delete closes it, focus lands on the calendar area, not the page body', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task' })])
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openPanelFromChip('task-open', 'Calendar task')

    await act(async () => {
      store.delete('task-open')
      await client.invalidateQueries({ queryKey: tasksQueryKeys.list() })
    })
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.some((t) => t.id === 'task-open')).toBe(false)
    })

    // The panel must close (it must not keep showing a deleted task)…
    await waitFor(() => expect(sheetDialogCount()).toBe(0))
    // …and the focus must land on the calendar area, not fall back to the
    // page body.
    const calendarArea = screen.getByRole('region', { name: 'Calendar' })
    await waitFor(() => expect(calendarArea).toHaveFocus())
    expect(document.body).not.toHaveFocus()
  })

  it('event editor: when the delete closes it, focus lands on the calendar area, not the page body', async () => {
    seedStore([makeRecurringTask({ todos: [] })])
    seedOccurrenceFor('task-occ')
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openEditorFromOccurrenceChip('task-occ', 'Recurrence source')

    await act(async () => {
      store.delete('task-occ')
      await client.invalidateQueries({ queryKey: tasksQueryKeys.list() })
    })
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.some((t) => t.id === 'task-occ')).toBe(false)
    })

    await waitFor(() => expect(sheetDialogCount()).toBe(0))
    const calendarArea = screen.getByRole('region', { name: 'Calendar' })
    await waitFor(() => expect(calendarArea).toHaveFocus())
    expect(document.body).not.toHaveFocus()
  })

  // A close the person made themselves has a living entry to go back to —
  // the chip that opened the panel keeps receiving the focus.
  it('a normal close keeps returning the focus to the chip that opened the panel', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task' })])
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    const chip = await openPanelFromChip('task-open', 'Calendar task')

    fireEvent.click(within(sheetDialog()).getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(sheetDialogCount()).toBe(0))
    await waitFor(() => expect(chip).toHaveFocus())
  })

  it('event editor: a workspace change closes it and the focus lands on the calendar area; switching back leaves it closed', async () => {
    seedStore([
      makeRecurringTask({ todos: [] }),
      makeTask({
        id: 'task-other',
        title: 'Other workspace task',
        workspace_id: OTHER_WORKSPACE_ID,
        due: undefined,
      }),
    ])
    seedOccurrenceFor('task-occ')
    const { client, view } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openEditorFromOccurrenceChip('task-occ', 'Recurrence source')

    view.rerender(
      <QueryClientProvider client={client}>
        <CalendarScreen workspaceId={OTHER_WORKSPACE_ID} />
      </QueryClientProvider>,
    )

    // The open editor does not survive a workspace change…
    await waitFor(() => expect(sheetDialogCount()).toBe(0))
    // …and the focus lands on the calendar area, not lost to the page body.
    await waitFor(() => expect(screen.getByRole('region', { name: 'Calendar' })).toHaveFocus())

    view.rerender(
      <QueryClientProvider client={client}>
        <CalendarScreen workspaceId={WORKSPACE_ID} />
      </QueryClientProvider>,
    )
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.some((t) => t.id === 'task-occ')).toBe(true)
    })
    // Returning to the original workspace must not reopen the editor on its
    // own — the user never asked for it again.
    expect(sheetDialogCount()).toBe(0)
  })
})

// ── Create by clicking a day: the editor opens and a normal close returns the
// focus to the clicked day trigger ────────────────────────────────────────────

describe('CalendarScreen — a day click opens the create editor and a normal close returns the focus to it (issue #2293)', () => {
  it('clicking a day opens the create editor; closing it normally puts the focus back on the day trigger', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task' })])
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    const dayTrigger = screen.getByTestId('fc-day-trigger')
    await act(async () => {
      fireEvent.click(dayTrigger)
    })

    // Create mode: the editor's title field starts empty — no task is behind
    // this editor.
    await waitFor(() => expect(titleInput()).toHaveValue(''))

    fireEvent.click(within(sheetDialog()).getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(sheetDialogCount()).toBe(0))
    // The focus goes back to the day cell that opened the editor.
    await waitFor(() => expect(dayTrigger).toHaveFocus())
  })

  it('a workspace change closes the create editor and the focus lands on the calendar area; switching back leaves it closed', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task' })])
    const { client, view } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await act(async () => {
      fireEvent.click(screen.getByTestId('fc-day-trigger'))
    })
    // Create mode: the editor's title field starts empty.
    await waitFor(() => expect(titleInput()).toHaveValue(''))

    view.rerender(
      <QueryClientProvider client={client}>
        <CalendarScreen workspaceId={OTHER_WORKSPACE_ID} />
      </QueryClientProvider>,
    )

    // The create editor does not survive a workspace change…
    await waitFor(() => expect(sheetDialogCount()).toBe(0))
    // …and the focus lands on the calendar area, not lost to the page body.
    await waitFor(() => expect(screen.getByRole('region', { name: 'Calendar' })).toHaveFocus())

    view.rerender(
      <QueryClientProvider client={client}>
        <CalendarScreen workspaceId={WORKSPACE_ID} />
      </QueryClientProvider>,
    )
    await act(async () => {})
    // Returning to the original workspace must not reopen the editor on its
    // own — the user never asked for it again.
    expect(sheetDialogCount()).toBe(0)
  })
})

// ── Row 4: switching workspaces away and back must not reopen the panel ──────

describe('CalendarScreen — switching the workspace away and back does not reopen a panel (issue #2293)', () => {
  it('the panel stays closed after returning to the original workspace', async () => {
    seedStore([
      makeTask({ id: 'task-open', title: 'Calendar task' }),
      makeTask({ id: 'task-other', title: 'Other workspace task', workspace_id: OTHER_WORKSPACE_ID, due: undefined }),
    ])
    const { client, view } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openPanelFromChip('task-open', 'Calendar task')

    view.rerender(
      <QueryClientProvider client={client}>
        <CalendarScreen workspaceId={OTHER_WORKSPACE_ID} />
      </QueryClientProvider>,
    )
    await waitForSavedStateInCache(client, { workspace_id: OTHER_WORKSPACE_ID }, (tasks) => {
      expect(tasks.some((t) => t.id === 'task-other')).toBe(true)
    })
    // The open task is not part of the new workspace's list — the panel
    // closes rather than showing a task from somewhere else.
    await waitFor(() => expect(sheetDialogCount()).toBe(0))

    view.rerender(
      <QueryClientProvider client={client}>
        <CalendarScreen workspaceId={WORKSPACE_ID} />
      </QueryClientProvider>,
    )
    await act(async () => {})
    // Returning to the original workspace must not reopen the panel on its
    // own — the user never asked for it again.
    expect(sheetDialogCount()).toBe(0)
  })
})

// ── Row 5: refetches (pending and failed) never close an open panel/editor ───

describe('CalendarScreen — an open panel or editor stays open across list refetches (issue #2293)', () => {
  it('detail panel: stays open while the list is in flight, after it lands, and when the fetch fails', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task' })])
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openPanelFromChip('task-open', 'Calendar task')

    // While the refetch is in flight…
    const beforeHold = vi.mocked(fetchTasks).mock.calls.length
    holdFetches = true
    act(() => {
      void client.invalidateQueries({ queryKey: tasksQueryKeys.list() })
    })
    await waitFor(() =>
      expect(vi.mocked(fetchTasks).mock.calls.length).toBeGreaterThan(beforeHold),
    )
    expect(sheetDialogCount()).toBe(1)

    // …after it lands…
    holdFetches = false
    await act(async () => {
      for (const resolve of heldResolvers.splice(0)) resolve()
    })
    await waitFor(() => {
      const state = client.getQueryState(tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }))
      expect(state?.fetchStatus).toBe('idle')
    })
    await act(async () => {})
    expect(sheetDialogCount()).toBe(1)

    // …and when the next fetch fails.
    failFetches = true
    const before = vi.mocked(fetchTasks).mock.calls.length
    act(() => {
      void client.invalidateQueries({ queryKey: tasksQueryKeys.list() })
    })
    await waitFor(() => expect(vi.mocked(fetchTasks).mock.calls.length).toBeGreaterThan(before))
    await act(async () => {})
    expect(sheetDialogCount()).toBe(1)
  })

  it('event editor: stays open while the list is in flight, after it lands, and when the fetch fails', async () => {
    seedStore([makeRecurringTask({ todos: [] })])
    seedOccurrenceFor('task-occ')
    const { client } = renderScreen(WORKSPACE_ID)

    await waitForCalendarListLoaded(client, WORKSPACE_ID)
    await openEditorFromOccurrenceChip('task-occ', 'Recurrence source')

    const beforeHold = vi.mocked(fetchTasks).mock.calls.length
    holdFetches = true
    act(() => {
      void client.invalidateQueries({ queryKey: tasksQueryKeys.list() })
    })
    await waitFor(() =>
      expect(vi.mocked(fetchTasks).mock.calls.length).toBeGreaterThan(beforeHold),
    )
    expect(sheetDialogCount()).toBe(1)

    holdFetches = false
    await act(async () => {
      for (const resolve of heldResolvers.splice(0)) resolve()
    })
    await waitFor(() => {
      const state = client.getQueryState(tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }))
      expect(state?.fetchStatus).toBe('idle')
    })
    await act(async () => {})
    expect(sheetDialogCount()).toBe(1)

    failFetches = true
    const before = vi.mocked(fetchTasks).mock.calls.length
    act(() => {
      void client.invalidateQueries({ queryKey: tasksQueryKeys.list() })
    })
    await waitFor(() => expect(vi.mocked(fetchTasks).mock.calls.length).toBeGreaterThan(before))
    await act(async () => {})
    expect(sheetDialogCount()).toBe(1)
  })
})
