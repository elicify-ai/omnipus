/**
 * CalendarScreen.taskEdits.test.tsx
 *
 * Issue #2293 — "Tasks opened from the calendar lose edits: a second change
 * silently replaces the first."
 *
 * Behaviour under test, taken from the issue (never from the code): a task
 * opened from the calendar keeps following the live task list while its
 * detail panel is open. Sequential edits to one task compose — the second
 * request carries BOTH changes — and the open panel shows each saved state
 * without being closed and reopened. When the task disappears from the list
 * (deleted elsewhere), the panel does not keep showing an old copy. Opening
 * an occurrence, closing the panel, and opening another task after it stay
 * unchanged.
 *
 * The task-list surface (WorkspaceTasksTab) is the reference behaviour the
 * issue points at: it keeps only the selected id and looks the task up in
 * the fresh list on every render. The same edit steps are replayed there and
 * must pass whether or not the calendar fault is fixed.
 *
 * Harness: the real CalendarScreen, the real detail slide-over and detail
 * panel, and the real query cache. Only the network layer is replaced — a
 * small in-memory task store that stores exactly what each request sends and
 * serves it back on the next fetch, so a refetch really observes a saved
 * edit. jsdom cannot lay out FullCalendar, so the grid is stubbed at the
 * module boundary (the repo's screen-level pattern); its stub only exposes
 * the chip-click entry point. The calendar's own create/series editor is
 * stubbed too — series editing is not what this file tests.
 *
 * Expected on the unfixed base: the sequential-edit rows are red with the
 * lost edit visible in the second request body; the panel-adopts-state row
 * is red with the panel never showing the saved change; the
 * deleted-elsewhere row is red with the panel still open; the unchanged-flow
 * rows and the reference rows are green.
 */

import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, fireEvent, waitFor, within, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { EventClickArg } from '@fullcalendar/core'
import type { ReactNode } from 'react'
import { CalendarScreen } from './CalendarScreen'
import { WorkspaceTasksTab } from '@/components/workspaces/WorkspaceTasksTab'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { tasksQueryKeys, updateTask, setTaskDependencies } from '@/lib/api'
import type { Task, AcceptanceCriterion } from '@/lib/api'

// This pod runs two heavy lanes side by side on about half a core each, and a
// loaded run of this file can spend 30s+ on imports and DOM churn alone. The
// CI gate runs on dedicated machines — this budget only pads the pod, it
// does not weaken any assertion.
vi.setConfig({ testTimeout: 60_000 })

// Radix internals need shims jsdom does not provide (repo-wide convention —
// see TaskDetailSlideOver.planMember.test.tsx).
beforeAll(() => {
  if (!Element.prototype.hasPointerCapture) {
    Element.prototype.hasPointerCapture = () => false
  }
  Element.prototype.scrollIntoView = vi.fn()
})

// ── Grid stub — the calendar grid itself is not under test ───────────────────

const calendarGrid: { onEventClick: ((arg: EventClickArg) => void) | null } = {
  onEventClick: null,
}

vi.mock('@/components/calendar/FullCalendarView', () => ({
  FullCalendarView: (props: { onEventClick?: (arg: EventClickArg) => void }) => {
    calendarGrid.onEventClick = props.onEventClick ?? null
    return <div data-testid="fullcalendar-stub" />
  },
}))

vi.mock('@/components/calendar/CalendarToolbar', () => ({
  CalendarToolbar: () => <div data-testid="calendar-toolbar-stub" />,
}))

// ── Calendar event slide-over stub — series editing is not under test ────────

const eventSlideOver: {
  open: boolean
  taskId: string
  selectedOccurrenceMs: number | undefined
} = { open: false, taskId: '', selectedOccurrenceMs: undefined }

vi.mock('@/components/calendar/CalendarEventSlideOver', () => ({
  CalendarEventSlideOver: (props: {
    open: boolean
    task: { id: string } | null
    selectedOccurrenceMs?: number
  }) => {
    eventSlideOver.open = props.open
    eventSlideOver.taskId = props.task?.id ?? ''
    eventSlideOver.selectedOccurrenceMs = props.selectedOccurrenceMs
    return <div data-testid="calendar-event-slideover" data-open={String(props.open)} />
  },
}))

// Occurrence data is not under test.
vi.mock('@/lib/calendar/useOccurrences', () => ({
  useOccurrences: () => ({ data: [], isError: false, isLoading: false }),
}))

// ── The network layer: a small in-memory task store ──────────────────────────
// fetchTasks serves a deep clone of the store (a server never hands the client
// its own object identities); updateTask / setTaskDependencies merge the
// request into the store and resolve, so the next fetch returns the saved
// state.

let store: Map<string, Task>
// The real service mints an id for every criterion it persists that arrives
// without one; the counter keeps those minted ids deterministic per test.
let criteriaSeq = 0

function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchTasks: vi.fn(async () => clone([...store.values()])),
    updateTask: vi.fn(async (taskId: string, data: Record<string, unknown>) => {
      const current = store.get(taskId)
      if (!current) throw new Error(`task ${taskId} not found`)
      const next: Record<string, unknown> = { ...current }
      if (data.clear_due === true) delete next.due
      for (const [key, value] of Object.entries(data)) {
        if (key !== 'clear_due') next[key] = value
      }
      next.updated_at = new Date().toISOString()
      // Persisted-criterion normalization: a criterion stored without an id
      // gets a deterministic minted one, the way the real service mints a
      // UUID — so the stored list reflects what a later fetch would return.
      if (Array.isArray(next.criteria)) {
        next.criteria = (next.criteria as Array<{ id?: string }>).map((c) =>
          c.id ? c : { ...c, id: `crit-stored-${(criteriaSeq += 1)}` },
        )
      }
      store.set(taskId, next as Task)
      return clone(next)
    }),
    setTaskDependencies: vi.fn(async (taskId: string, blockedBy: string[]) => {
      const current = store.get(taskId)
      if (!current) throw new Error(`task ${taskId} not found`)
      const next = { ...current, blocked_by: [...blockedBy] }
      store.set(taskId, next as Task)
      return clone(next)
    }),
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchPlans: vi.fn().mockResolvedValue([]),
    fetchWorkspaces: vi.fn().mockResolvedValue([]),
    fetchSubtasks: vi.fn().mockResolvedValue([]),
    fetchTaskEvidence: vi.fn().mockResolvedValue([]),
    fetchTaskVerdicts: vi.fn().mockResolvedValue([]),
    fetchTaskRuns: vi.fn().mockResolvedValue([]),
    fetchTask: vi.fn().mockResolvedValue([]),
    fetchPlan: vi.fn().mockResolvedValue([]),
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
// An arbitrary fixed occurrence instant (2026-07-07 09:00 UTC) for the
// occurrence chip click.
const OCCURRENCE_MS = Date.UTC(2026, 6, 7, 9, 0, 0)

function makeCriterion(id: string, text: string): AcceptanceCriterion {
  return {
    id,
    kind: 'prose',
    judgment: 'boolean',
    text,
    author: { kind: 'user', id: 'alice' },
    status: 'pending',
  }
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

function seedStore(tasks: Task[]) {
  store = new Map(tasks.map((t) => [t.id, t]))
  criteriaSeq = 0
}

function makeClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
}

function renderScreen(children: ReactNode) {
  const client = makeClient()
  render(<QueryClientProvider client={client}>{children}</QueryClientProvider>)
  return client
}

// ── Interaction helpers (shared by the calendar rows and the reference rows) ──

function taskChipClick(taskId: string): EventClickArg {
  return {
    event: {
      extendedProps: { kind: 'task-due', taskId, icon: 'Circle', status: 'next' },
    },
    jsEvent: { target: document.createElement('div') },
  } as unknown as EventClickArg
}

function occurrenceChipClick(taskId: string, occurrenceMs: number): EventClickArg {
  return {
    event: {
      extendedProps: {
        kind: 'task-occurrence',
        taskId,
        icon: 'Clock',
        status: 'next',
        occurrenceMs,
      },
    },
    jsEvent: { target: document.createElement('div') },
  } as unknown as EventClickArg
}

/** The detail sheet's dialog. A Radix popover open on top of it ALSO carries
 * role="dialog" (PopperContent), so the sheet is picked out by aria-modal. */
function sheetDialog(): HTMLElement {
  const dialog = screen
    .getAllByRole('dialog')
    .find((d) => d.getAttribute('aria-modal') === 'true')
  expect(dialog).toBeDefined()
  return dialog as HTMLElement
}

async function openTaskFromCalendar(taskId: string, expectedTitle: string, client: QueryClient) {
  await waitFor(() => expect(calendarGrid.onEventClick).not.toBeNull())
  // The chip-click handler resolves the task from the calendar's own task
  // list; a click fired before the first fetch has landed finds nothing and
  // does nothing. Wait for the list to actually hold the task.
  await waitFor(() => {
    const list = client.getQueryData<Task[]>(
      tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }),
    )
    expect(list?.some((t) => t.id === taskId)).toBe(true)
  })
  await act(async () => {
    calendarGrid.onEventClick!(taskChipClick(taskId))
  })
  await waitFor(() => {
    expect(
      within(sheetDialog()).getByRole('heading', { name: expectedTitle }),
    ).toBeInTheDocument()
  })
}

async function openTaskFromList(title: string) {
  fireEvent.click(await screen.findByTestId('tasks-view-list'))
  // The list row's keyboard entry point names itself "<title>, status <label>".
  fireEvent.click(
    await screen.findByRole('button', { name: new RegExp(`^${title}, status`) }),
  )
  await waitFor(() => {
    expect(
      within(sheetDialog()).getByRole('heading', { name: title }),
    ).toBeInTheDocument()
  })
}

/** The "Depends on" picker trigger reads "No dependencies" / "N tasks
 * selected" depending on what the panel currently knows. */
async function openDependencyPicker() {
  fireEvent.click(
    await screen.findByRole('button', { name: /No dependencies|\d+ tasks? selected/ }),
  )
}

/** The popover candidate row is the only button named after the candidate
 * that carries aria-pressed — task-list/board rows share the plain name, and
 * the popover itself renders in a portal outside the panel. */
async function clickDependencyRow(title: string) {
  await waitFor(() => {
    const row = screen
      .getAllByRole('button', { name: title })
      .find((b) => b.getAttribute('aria-pressed') !== null)
    expect(row).toBeDefined()
  })
  const row = screen
    .getAllByRole('button', { name: title })
    .find((b) => b.getAttribute('aria-pressed') !== null)
  fireEvent.click(row as HTMLElement)
}

function addTag(tag: string) {
  // The draft input and the Add button share the accessible name "Add tag" —
  // query the input by its textbox role to stay unambiguous.
  fireEvent.change(screen.getByRole('textbox', { name: 'Add tag' }), {
    target: { value: tag },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Add tag' }))
}

function addCriterion(text: string) {
  const input = screen.getByLabelText(/what must be true when this is done\?/i)
  fireEvent.change(input, { target: { value: text } })
  const draftPanel = input.parentElement as HTMLElement
  fireEvent.click(within(draftPanel).getByRole('button', { name: /add criterion/i }))
}

/** Wait until the in-memory store's saved state has landed back in the task
 * list cache (the post-save invalidation refetch), then flush the re-render.
 * This gates the SECOND edit of each sequential pair on a settled cache, so
 * a red can only come from the request body, never from a refetch still in
 * flight. */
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

beforeEach(() => {
  seedStore([])
  calendarGrid.onEventClick = null
  eventSlideOver.open = false
  eventSlideOver.taskId = ''
  eventSlideOver.selectedOccurrenceMs = undefined
  mockAddToast.mockReset()
  // Clear every mock's CALL HISTORY between tests (implementations — the
  // in-memory store handlers — stay). Without this, request-count and
  // request-order assertions read the previous test's calls too.
  vi.clearAllMocks()
})

// ── The calendar rows (issue #2293) ───────────────────────────────────────────

describe('CalendarScreen — a task opened from the calendar keeps following the live list (issue #2293)', () => {
  it('two tag edits: both requests go out, the second carries BOTH tags, and the open panel shows both', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task', tags: [] })])
    const client = renderScreen(<CalendarScreen workspaceId={WORKSPACE_ID} />)

    await openTaskFromCalendar('task-open', 'Calendar task', client)

    addTag('urgent')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.tags).toEqual(['urgent'])
    })

    addTag('billing')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2))
    // The chip list renders from the refreshed list — wait for the second
    // save to land before reading the panel.
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.tags).toEqual(['urgent', 'billing'])
    })

    expect(vi.mocked(updateTask).mock.calls[0]).toEqual(['task-open', { tags: ['urgent'] }])
    // The second request must carry both edits — with a frozen copy of the
    // task it sends { tags: ['billing'] } alone, and tags is a
    // full-replacement field, so the first tag is silently erased.
    expect(vi.mocked(updateTask).mock.calls[1]).toEqual([
      'task-open',
      { tags: ['urgent', 'billing'] },
    ])

    const dialog = sheetDialog()
    expect(within(dialog).getByText('urgent')).toBeInTheDocument()
    expect(within(dialog).getByText('billing')).toBeInTheDocument()
  })

  it('two dependency edits: the second request carries both dependencies, and the open panel shows both chips', async () => {
    seedStore([
      makeTask({ id: 'task-open', title: 'Calendar task' }),
      makeTask({ id: 'task-schema', title: 'Schema task' }),
      makeTask({ id: 'task-review', title: 'Review task' }),
    ])
    const client = renderScreen(<CalendarScreen workspaceId={WORKSPACE_ID} />)

    await openTaskFromCalendar('task-open', 'Calendar task', client)

    await openDependencyPicker()
    await clickDependencyRow('Schema task')
    await waitFor(() => expect(vi.mocked(setTaskDependencies)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.blocked_by).toEqual(['task-schema'])
    })

    await clickDependencyRow('Review task')
    await waitFor(() => expect(vi.mocked(setTaskDependencies)).toHaveBeenCalledTimes(2))
    // The chip list renders from the refreshed list — wait for the second
    // save to land before reading the panel.
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.blocked_by).toEqual([
        'task-schema',
        'task-review',
      ])
    })

    expect(vi.mocked(setTaskDependencies).mock.calls[0]).toEqual([
      'task-open',
      ['task-schema'],
    ])
    // With a frozen copy the second toggle sends ['task-review'] alone —
    // dependencies are a full replacement, so the first dependency is
    // silently dropped.
    expect(vi.mocked(setTaskDependencies).mock.calls[1]).toEqual([
      'task-open',
      ['task-schema', 'task-review'],
    ])

    const dialog = sheetDialog()
    expect(within(dialog).getByText('Schema task')).toBeInTheDocument()
    expect(within(dialog).getByText('Review task')).toBeInTheDocument()
  })

  it('two acceptance-criteria edits: the second request carries the kept criterion and both additions', async () => {
    seedStore([
      makeTask({
        id: 'task-open',
        title: 'Calendar task',
        criteria: [makeCriterion('crit-seed-1', 'Ships the report')],
      }),
    ])
    const client = renderScreen(<CalendarScreen workspaceId={WORKSPACE_ID} />)

    await openTaskFromCalendar('task-open', 'Calendar task', client)

    addCriterion('First new behaviour')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.criteria).toHaveLength(2)
    })

    addCriterion('Second new behaviour')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2))
    // The editor list renders from the refreshed list — wait for the second
    // save to land before reading the panel.
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.criteria).toHaveLength(3)
    })

    expect(vi.mocked(updateTask).mock.calls[0]).toEqual([
      'task-open',
      {
        criteria: [
          expect.objectContaining({ text: 'Ships the report' }),
          expect.objectContaining({ text: 'First new behaviour' }),
        ],
      },
    ])
    // With a frozen copy this sends [seed, 'Second new behaviour'] alone —
    // 'First new behaviour' is silently erased (criteria is a full
    // replacement).
    expect(vi.mocked(updateTask).mock.calls[1]).toEqual([
      'task-open',
      {
        criteria: [
          expect.objectContaining({ text: 'Ships the report' }),
          expect.objectContaining({ text: 'First new behaviour' }),
          expect.objectContaining({ text: 'Second new behaviour' }),
        ],
      },
    ])

    const dialog = sheetDialog()
    expect(within(dialog).getAllByText('First new behaviour').length).toBeGreaterThanOrEqual(1)
    expect(within(dialog).getAllByText('Second new behaviour').length).toBeGreaterThanOrEqual(1)
  })

  it('two tasks with the same title: opening the second edits the SECOND task, and the first stays untouched', async () => {
    // Titles are free text and not unique — two tasks may share one. The
    // open task is identified by its id, never by its title.
    seedStore([
      makeTask({ id: 'task-dup-1', title: 'Quarterly review', tags: ['legacy'] }),
      makeTask({ id: 'task-dup-2', title: 'Quarterly review', tags: [] }),
    ])
    const client = renderScreen(<CalendarScreen workspaceId={WORKSPACE_ID} />)

    await openTaskFromCalendar('task-dup-2', 'Quarterly review', client)

    addTag('urgent')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-dup-2')?.tags).toEqual(['urgent'])
    })

    addTag('billing')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2))
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-dup-2')?.tags).toEqual(['urgent', 'billing'])
    })

    // Both requests carry the SECOND task's id — resolving the open task by
    // its (shared) title would land both edits on the first task instead.
    expect(vi.mocked(updateTask).mock.calls[0]).toEqual(['task-dup-2', { tags: ['urgent'] }])
    expect(vi.mocked(updateTask).mock.calls[1]).toEqual([
      'task-dup-2',
      { tags: ['urgent', 'billing'] },
    ])

    // …and the first task never moves.
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-dup-1')?.tags).toEqual(['legacy'])
    })

    const dialog = sheetDialog()
    expect(within(dialog).getByText('urgent')).toBeInTheDocument()
    expect(within(dialog).getByText('billing')).toBeInTheDocument()
  })

  it('after the first edit the open panel already shows the saved state, without closing and reopening', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task', tags: [] })])
    const client = renderScreen(<CalendarScreen workspaceId={WORKSPACE_ID} />)

    await openTaskFromCalendar('task-open', 'Calendar task', client)

    addTag('urgent')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, { workspace_id: WORKSPACE_ID }, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.tags).toEqual(['urgent'])
    })

    // The saved change must be visible in the still-open panel once the
    // refreshed list has landed — with a frozen copy it never appears.
    const dialog = sheetDialog()
    expect(within(dialog).getByText('urgent')).toBeInTheDocument()
  })

  it('when the task is deleted elsewhere the open panel does not keep showing an old copy', async () => {
    seedStore([
      makeTask({ id: 'task-open', title: 'Calendar task' }),
      makeTask({ id: 'task-other', title: 'Other task' }),
    ])
    const client = renderScreen(<CalendarScreen workspaceId={WORKSPACE_ID} />)

    await openTaskFromCalendar('task-open', 'Calendar task', client)

    // Deleted elsewhere: the object leaves the list and a refetch observes
    // that. The panel must follow the list, the same way the list itself
    // does.
    store.delete('task-open')
    await act(async () => {
      await client.invalidateQueries({ queryKey: tasksQueryKeys.list() })
    })
    await waitFor(() => {
      const list = client.getQueryData<Task[]>(
        tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }),
      )
      expect(list?.map((t) => t.id)).toEqual(['task-other'])
    })

    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
      expect(screen.queryByText('Calendar task')).not.toBeInTheDocument()
    })
  })

  it('opening an occurrence opens the calendar event editor, unchanged', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task' })])
    const client = renderScreen(<CalendarScreen workspaceId={WORKSPACE_ID} />)
    await waitFor(() => expect(calendarGrid.onEventClick).not.toBeNull())
    // The chip-click handler resolves the task from the calendar's own task
    // list; wait for the fetch to land before firing it.
    await waitFor(() => {
      const list = client.getQueryData<Task[]>(
        tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }),
      )
      expect(list?.some((t) => t.id === 'task-open')).toBe(true)
    })

    await act(async () => {
      calendarGrid.onEventClick!(occurrenceChipClick('task-open', OCCURRENCE_MS))
    })

    await waitFor(() => expect(eventSlideOver.open).toBe(true))
    expect(eventSlideOver.taskId).toBe('task-open')
    expect(eventSlideOver.selectedOccurrenceMs).toBe(OCCURRENCE_MS)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('closing the panel and opening another task after it, unchanged', async () => {
    seedStore([
      makeTask({ id: 'task-first', title: 'First task' }),
      makeTask({ id: 'task-second', title: 'Second task' }),
    ])
    const client = renderScreen(<CalendarScreen workspaceId={WORKSPACE_ID} />)

    await openTaskFromCalendar('task-first', 'First task', client)
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    await act(async () => {
      calendarGrid.onEventClick!(taskChipClick('task-second'))
    })
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByRole('heading', { name: 'Second task' })).toBeInTheDocument()
    expect(within(dialog).queryByText('First task')).not.toBeInTheDocument()
  })
})


// ── Reference rows: the same edit steps through the task-list surface ─────────
// WorkspaceTasksTab keeps the selected task as an id and looks it up in the
// fresh list on every render — the behaviour the issue points at. These rows
// replay the same sequential edits there and must pass on the unfixed base:
// if one of them is red, the fault is not the calendar's alone.

describe('WorkspaceTasksTab — the same sequential edits keep both changes (reference behaviour)', () => {
  const TAB_LIST_PARAMS = { workspace_id: WORKSPACE_ID, surface: 'user' }

  beforeEach(() => {
    // Real Zustand store — reset between tests (module-level singleton).
    useWorkspacesStore.setState({ activeTags: [], activePlanId: null, boardAltitude: 'top-level' })
  })

  it('two tag edits: both requests go out, the second carries BOTH tags, and the open panel shows both', async () => {
    seedStore([makeTask({ id: 'task-open', title: 'Calendar task', tags: [] })])
    const client = renderScreen(<WorkspaceTasksTab workspaceId={WORKSPACE_ID} />)

    await openTaskFromList('Calendar task')

    addTag('urgent')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, TAB_LIST_PARAMS, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.tags).toEqual(['urgent'])
    })

    addTag('billing')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2))
    // The chip list renders from the refreshed list — wait for the second
    // save to land before reading the panel.
    await waitForSavedStateInCache(client, TAB_LIST_PARAMS, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.tags).toEqual(['urgent', 'billing'])
    })

    expect(vi.mocked(updateTask).mock.calls[0]).toEqual(['task-open', { tags: ['urgent'] }])
    expect(vi.mocked(updateTask).mock.calls[1]).toEqual([
      'task-open',
      { tags: ['urgent', 'billing'] },
    ])

    const dialog = sheetDialog()
    expect(within(dialog).getByText('urgent')).toBeInTheDocument()
    expect(within(dialog).getByText('billing')).toBeInTheDocument()
  })

  it('two dependency edits: the second request carries both dependencies', async () => {
    seedStore([
      makeTask({ id: 'task-open', title: 'Calendar task' }),
      makeTask({ id: 'task-schema', title: 'Schema task' }),
      makeTask({ id: 'task-review', title: 'Review task' }),
    ])
    const client = renderScreen(<WorkspaceTasksTab workspaceId={WORKSPACE_ID} />)

    await openTaskFromList('Calendar task')

    await openDependencyPicker()
    await clickDependencyRow('Schema task')
    await waitFor(() => expect(vi.mocked(setTaskDependencies)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, TAB_LIST_PARAMS, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.blocked_by).toEqual(['task-schema'])
    })

    await clickDependencyRow('Review task')
    await waitFor(() => expect(vi.mocked(setTaskDependencies)).toHaveBeenCalledTimes(2))
    // The chip list renders from the refreshed list — wait for the second
    // save to land before reading the panel.
    await waitForSavedStateInCache(client, TAB_LIST_PARAMS, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.blocked_by).toEqual([
        'task-schema',
        'task-review',
      ])
    })

    expect(vi.mocked(setTaskDependencies).mock.calls[0]).toEqual([
      'task-open',
      ['task-schema'],
    ])
    expect(vi.mocked(setTaskDependencies).mock.calls[1]).toEqual([
      'task-open',
      ['task-schema', 'task-review'],
    ])

    const dialog = sheetDialog()
    expect(within(dialog).getByText('Schema task')).toBeInTheDocument()
    expect(within(dialog).getByText('Review task')).toBeInTheDocument()
  })

  it('two acceptance-criteria edits: the second request carries the kept criterion and both additions', async () => {
    seedStore([
      makeTask({
        id: 'task-open',
        title: 'Calendar task',
        criteria: [makeCriterion('crit-seed-1', 'Ships the report')],
      }),
    ])
    const client = renderScreen(<WorkspaceTasksTab workspaceId={WORKSPACE_ID} />)

    await openTaskFromList('Calendar task')

    addCriterion('First new behaviour')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(1))
    await waitForSavedStateInCache(client, TAB_LIST_PARAMS, (tasks) => {
      expect(tasks.find((t) => t.id === 'task-open')?.criteria).toHaveLength(2)
    })

    addCriterion('Second new behaviour')
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2))

    expect(vi.mocked(updateTask).mock.calls[0]).toEqual([
      'task-open',
      {
        criteria: [
          expect.objectContaining({ text: 'Ships the report' }),
          expect.objectContaining({ text: 'First new behaviour' }),
        ],
      },
    ])
    expect(vi.mocked(updateTask).mock.calls[1]).toEqual([
      'task-open',
      {
        criteria: [
          expect.objectContaining({ text: 'Ships the report' }),
          expect.objectContaining({ text: 'First new behaviour' }),
          expect.objectContaining({ text: 'Second new behaviour' }),
        ],
      },
    ])
  })
})

