/**
 * CalendarScreen missing-task notice (#2418).
 *
 * The Calendar receives a list of dates (server-expanded occurrence sets) and a
 * list of tasks. When a date's task is absent from the task list, the screen
 * checks once more with the server and, if the task is still absent, shows
 * exactly:
 *   "Some scheduled tasks couldn't be shown. Reload the page to try again."
 *
 * These tests mount the real CalendarScreen, real queries, the real API client
 * and the real occurrence hook. Only the HTTP boundary is scripted through
 * `fetch`. The calendar grid, toolbar and slide-overs are stubbed at their
 * module boundaries for the same jsdom reason as the existing CalendarScreen
 * tests; the grid stub also reports a visible week through `onDatesSet` so the
 * occurrence query runs.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { EventInput } from '@fullcalendar/core'
import { CalendarScreen } from './CalendarScreen'
import { tasksQueryKeys, type Task } from '@/lib/api'
import { useUiStore } from '@/store/ui'
import type { CalendarEventExtProps } from '@/components/calendar/types'

vi.setConfig({ testTimeout: 60_000 })

// ── Visible week reported by the calendar stub ────────────────────────────────

const RANGE_START = new Date(Date.UTC(2026, 5, 15, 0, 0, 0))
const RANGE_END = new Date(Date.UTC(2026, 5, 22, 0, 0, 0))

// ── Calendar grid / toolbar / slide-over stubs (jsdom cannot lay out the grid) ─

type CapturedProps = {
  events: EventInput[]
  isLoading: boolean | undefined
  isEmpty: boolean | undefined
}

const captured: CapturedProps = {
  events: [],
  isLoading: undefined,
  isEmpty: undefined,
}

vi.mock('@/components/calendar/FullCalendarView', async () => {
  const { useEffect } = await import('react')
  return {
    FullCalendarView: (props: {
      events: EventInput[]
      isLoading?: boolean
      isEmpty?: boolean
      onDatesSet?: (title: string, view: string, activeStart: Date, activeEnd: Date) => void
    }) => {
      captured.events = props.events
      captured.isLoading = props.isLoading
      captured.isEmpty = props.isEmpty
      useEffect(() => {
        props.onDatesSet?.('Jun 15 – 21, 2026', 'timeGridWeek', RANGE_START, RANGE_END)
      }, [props.onDatesSet])
      return <div data-testid="fullcalendar-stub">FullCalendar stub</div>
    },
  }
})

vi.mock('@/components/calendar/CalendarToolbar', () => ({
  CalendarToolbar: () => <div data-testid="calendar-toolbar-stub" />,
}))

vi.mock('@/components/calendar/CalendarEventSlideOver', () => ({
  CalendarEventSlideOver: () => <div data-testid="calendar-event-slideover" />,
}))

vi.mock('@/components/workspaces/TaskDetailSlideOver', () => ({
  TaskDetailSlideOver: () => <div data-testid="task-detail-slideover" />,
}))

// ── Fixtures ──────────────────────────────────────────────────────────────────

const WORKSPACE_ID = 'ws_notice_2418'
const MISSING_TASKS_NOTICE =
  "Some scheduled tasks couldn't be shown. Reload the page to try again."
const DATE_1 = Date.UTC(2026, 5, 16, 9, 0, 0)
const DATE_2 = Date.UTC(2026, 5, 17, 9, 0, 0)

function makeTask(overrides: Record<string, unknown> = {}) {
  return {
    id: 'task-1',
    title: 'Task',
    action: 'llm' as const,
    status: 'next' as const,
    priority: 3,
    workspace_id: WORKSPACE_ID,
    owner: 'alice',
    created_by: 'alice',
    created_at: '2026-06-20T10:00:00Z',
    updated_at: '2026-06-20T10:00:00Z',
    surface: 'user' as const,
    ...overrides,
  }
}

function occurrenceSet(taskId: string, occurrencesMs: number[]) {
  return {
    task_id: taskId,
    occurrences_ms: occurrencesMs,
    day_buckets: [],
    truncated: false,
  }
}

function delegationFixture() {
  return {
    revision: 'a'.repeat(64),
    workspace_id: WORKSPACE_ID,
    edges: [],
    team: [],
    default_depth: 3,
  }
}

function extOf(event: EventInput): CalendarEventExtProps {
  return event.extendedProps as CalendarEventExtProps
}

// ── Scripted HTTP boundary ────────────────────────────────────────────────────

type Reply = () => Response | Promise<Response>

interface EndpointScript {
  replies: Reply[]
  fallback?: Reply
  calls: URL[]
}

interface HttpHarness {
  tasks: EndpointScript
  occurrences: EndpointScript
  calls: Array<{ method: string; path: string; search: string }>
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((done) => {
    resolve = done
  })
  return { promise, resolve }
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

function answer(script: EndpointScript, label: string): Response | Promise<Response> {
  const index = script.calls.length - 1
  if (index >= 0 && index < script.replies.length) return script.replies[index]()
  if (script.fallback) return script.fallback()
  throw new Error(`unexpected ${label} request`)
}

function createHttpHarness(): HttpHarness {
  const tasks: EndpointScript = { replies: [], calls: [] }
  const occurrences: EndpointScript = { replies: [], calls: [] }
  const calls: Array<{ method: string; path: string; search: string }> = []

  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = new URL(String(input), 'http://localhost')
    const method = (init?.method ?? 'GET').toUpperCase()
    calls.push({ method, path: url.pathname, search: url.search })

    if (method === 'GET' && url.pathname === '/api/v1/tasks') {
      tasks.calls.push(url)
      return await answer(tasks, 'tasks')
    }
    if (method === 'GET' && url.pathname === '/api/v1/tasks/occurrences') {
      occurrences.calls.push(url)
      return await answer(occurrences, 'occurrences')
    }
    if (method === 'GET' && url.pathname === '/api/v1/agents') {
      return json([])
    }
    if (method === 'GET' && /^\/api\/v1\/workspaces\/[^/]+\/delegation$/.test(url.pathname)) {
      return json(delegationFixture())
    }
    throw new Error(`unexpected HTTP boundary: ${method} ${url.pathname}${url.search}`)
  })

  vi.stubGlobal('fetch', fetchMock)
  return { tasks, occurrences, calls }
}

// ── Render + synchronization helpers (no sleeps) ──────────────────────────────

let client: QueryClient
let http: HttpHarness

function makeClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } },
  })
}

function renderCalendarScreen() {
  return render(
    <QueryClientProvider client={client}>
      <CalendarScreen workspaceId={WORKSPACE_ID} />
    </QueryClientProvider>,
  )
}

function fetchingQueries(): number {
  return client.getQueryCache().getAll().filter((query) => query.state.fetchStatus === 'fetching').length
}

async function waitForFetchingCount(count: number) {
  await waitFor(() => expect(fetchingQueries()).toBe(count))
}

async function flushEffects(turns = 12) {
  for (let i = 0; i < turns; i++) {
    await act(async () => {
      await Promise.resolve()
    })
  }
}

async function expectNoticeVisible() {
  const notice = await screen.findByText(MISSING_TASKS_NOTICE)
  expect(notice).toBeVisible()
  expect(notice.textContent).toBe(MISSING_TASKS_NOTICE)
}

function expectNoNotice() {
  expect(screen.queryByText(MISSING_TASKS_NOTICE)).not.toBeInTheDocument()
  expect(screen.queryByText(/Some scheduled tasks/i)).not.toBeInTheDocument()
}

function cachedTaskIds(): string[] {
  return (client.getQueryData<Task[]>(tasksQueryKeys.list({ workspace_id: WORKSPACE_ID })) ?? []).map(
    (task) => task.id,
  )
}

beforeEach(() => {
  captured.events = []
  captured.isLoading = undefined
  captured.isEmpty = undefined
  useUiStore.setState({ toasts: [] })
  client = makeClient()
  http = createHttpHarness()
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

// ── N1 ────────────────────────────────────────────────────────────────────────

describe('CalendarScreen missing-task notice (#2418)', () => {
  it('N1: shows the exact notice once both lists load and the second check still misses the task', async () => {
    const secondCheck = deferred<Response>()
    http.tasks.replies.push(
      () => json([makeTask({ id: 'task-other' })]),
      () => secondCheck.promise,
    )
    http.occurrences.replies.push(() => json([occurrenceSet('task-missing', [DATE_1])]))

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls.length).toBeGreaterThanOrEqual(2))
    expect(http.tasks.calls).toHaveLength(2)
    await flushEffects()
    expectNoNotice()

    secondCheck.resolve(json([makeTask({ id: 'task-other' })]))
    await expectNoticeVisible()
    expect(http.tasks.calls).toHaveLength(2)
  })

  // ── N2: one of the two lists still running, or failed ───────────────────────

  it('N2: shows no notice while the task list request is still running', async () => {
    const tasksReply = deferred<Response>()
    http.tasks.replies.push(() => tasksReply.promise)
    http.occurrences.replies.push(() => json([occurrenceSet('task-missing', [DATE_1])]))

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls).toHaveLength(1))
    await waitFor(() => expect(http.occurrences.calls).toHaveLength(1))
    await waitForFetchingCount(1)
    await flushEffects()
    expectNoNotice()
    expect(http.tasks.calls).toHaveLength(1)

    tasksReply.resolve(json([makeTask({ id: 'task-missing' })]))
    await waitForFetchingCount(0)
    await flushEffects()
    expectNoNotice()
  })

  it('N2: shows no notice while the dates request is still running', async () => {
    const occurrencesReply = deferred<Response>()
    http.tasks.replies.push(() =>
      json([makeTask({ id: 'task-present', due: '2026-06-16T00:00:00Z' })]),
    )
    http.occurrences.replies.push(() => occurrencesReply.promise)

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls).toHaveLength(1))
    await waitFor(() => expect(http.occurrences.calls).toHaveLength(1))
    await waitFor(() =>
      expect(captured.events.some((event) => extOf(event).taskId === 'task-present')).toBe(true),
    )
    await waitForFetchingCount(1)
    await flushEffects()
    expectNoNotice()

    occurrencesReply.resolve(json([]))
    await waitForFetchingCount(0)
    await flushEffects()
    expectNoNotice()
  })

  it('N2: shows no notice when the task list request fails', async () => {
    http.tasks.replies.push(() => json({ error: 'controlled task list failure' }, 500))
    http.occurrences.replies.push(() => json([occurrenceSet('task-missing', [DATE_1])]))

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls).toHaveLength(1))
    await waitFor(() => expect(http.occurrences.calls).toHaveLength(1))
    await waitForFetchingCount(0)
    await flushEffects()
    expectNoNotice()
  })

  it('N2: shows no notice when the dates request fails', async () => {
    http.tasks.replies.push(() =>
      json([makeTask({ id: 'task-present', due: '2026-06-16T00:00:00Z' })]),
    )
    http.occurrences.replies.push(() => json({ error: 'controlled dates failure' }, 500))

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls).toHaveLength(1))
    await waitFor(() => expect(http.occurrences.calls).toHaveLength(1))
    await waitForFetchingCount(0)
    await flushEffects()
    expectNoNotice()
  })

  // ── N3: second check finds the task ─────────────────────────────────────────

  it('N3: shows no notice when the second check returns the task', async () => {
    http.tasks.replies.push(
      () => json([makeTask({ id: 'task-other' })]),
      () =>
        json([
          makeTask({ id: 'task-other' }),
          makeTask({ id: 'task-missing', title: 'Created a moment ago' }),
        ]),
    )
    http.occurrences.replies.push(() => json([occurrenceSet('task-missing', [DATE_1])]))

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls.length).toBeGreaterThanOrEqual(2))
    expect(http.tasks.calls).toHaveLength(2)
    await waitFor(() => expect(cachedTaskIds()).toContain('task-missing'))
    await waitFor(() => {
      const onCalendar = captured.events.some((event) => {
        const ext = extOf(event)
        return ext.kind === 'task-occurrence' && ext.taskId === 'task-missing'
      })
      expect(onCalendar).toBe(true)
    })
    await waitForFetchingCount(0)
    await flushEffects()
    expectNoNotice()
  })

  // ── N4: second check itself fails ───────────────────────────────────────────

  it('N4: shows no notice when the second check fails', async () => {
    http.tasks.replies.push(
      () => json([makeTask({ id: 'task-other' })]),
      () => json({ error: 'controlled second check failure' }, 500),
    )
    http.occurrences.replies.push(() => json([occurrenceSet('task-missing', [DATE_1])]))

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls.length).toBeGreaterThanOrEqual(2))
    expect(http.tasks.calls).toHaveLength(2)
    await waitForFetchingCount(0)
    await flushEffects()
    expectNoNotice()
  })
})

describe('CalendarScreen missing-task notice after later refreshes (#2418)', () => {
  // ── N5: refreshed dates no longer include the missing date ──────────────────

  it('N5: hides the notice when refreshed dates no longer contain the missing date', async () => {
    http.tasks.replies.push(
      () => json([makeTask({ id: 'task-other' })]),
      () => json([makeTask({ id: 'task-other' })]),
    )
    http.occurrences.replies.push(
      () => json([occurrenceSet('task-missing', [DATE_1])]),
      () => json([]),
    )

    renderCalendarScreen()

    await expectNoticeVisible()
    expect(http.tasks.calls).toHaveLength(2)

    await act(async () => {
      await client.invalidateQueries({ queryKey: ['tasks', 'occurrences'] })
    })
    await waitFor(() => expect(http.occurrences.calls).toHaveLength(2))
    await waitForFetchingCount(0)
    await waitFor(() =>
      expect(screen.queryByText(MISSING_TASKS_NOTICE)).not.toBeInTheDocument(),
    )
    expectNoNotice()
  })

  // ── N6: task exists but is not a user-surface task ──────────────────────────

  it('N6: never reports a task that exists with a non-user surface as missing', async () => {
    http.tasks.replies.push(() =>
      json([
        makeTask({ id: 'task-user', due: '2026-06-16T00:00:00Z' }),
        makeTask({ id: 'task-hidden', title: 'Heartbeat task', surface: 'heartbeat' }),
      ]),
    )
    http.occurrences.replies.push(() => json([occurrenceSet('task-hidden', [DATE_1])]))

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls).toHaveLength(1))
    await waitFor(() => expect(http.occurrences.calls).toHaveLength(1))
    await waitFor(() =>
      expect(captured.events.some((event) => extOf(event).taskId === 'task-user')).toBe(true),
    )
    await waitForFetchingCount(0)
    await flushEffects(20)
    expect(http.tasks.calls).toHaveLength(1)
    expectNoNotice()
  })

  // ── N7: request counts ──────────────────────────────────────────────────────

  it('N7: issues one second check for several missing tasks and keeps at most one in flight', async () => {
    const secondCheck = deferred<Response>()
    http.tasks.replies.push(
      () => json([makeTask({ id: 'task-other' })]),
      () => secondCheck.promise,
    )
    http.occurrences.replies.push(() =>
      json([
        occurrenceSet('task-a', [DATE_1]),
        occurrenceSet('task-b', [DATE_2]),
      ]),
    )

    renderCalendarScreen()

    await waitFor(() => expect(http.tasks.calls.length).toBeGreaterThanOrEqual(2))
    expect(http.tasks.calls).toHaveLength(2)
    await waitForFetchingCount(1)
    await flushEffects()
    expectNoNotice()

    http.occurrences.replies.push(() =>
      json([
        occurrenceSet('task-a', [DATE_1]),
        occurrenceSet('task-b', [DATE_2]),
      ]),
    )
    await act(async () => {
      await client.invalidateQueries({ queryKey: ['tasks', 'occurrences'] })
    })
    await waitFor(() => expect(http.occurrences.calls).toHaveLength(2))
    await waitForFetchingCount(1)
    await flushEffects()
    expect(http.tasks.calls).toHaveLength(2)
    expectNoNotice()

    secondCheck.resolve(json([makeTask({ id: 'task-other' })]))
    await expectNoticeVisible()
    expect(http.tasks.calls).toHaveLength(2)
  })

  it('N7: does not loop requests after the notice is shown', async () => {
    const held = deferred<Response>()
    http.tasks.replies.push(
      () => json([makeTask({ id: 'task-other' })]),
      () => json([makeTask({ id: 'task-other' })]),
      () => held.promise,
    )
    http.occurrences.replies.push(() => json([occurrenceSet('task-missing', [DATE_1])]))

    renderCalendarScreen()

    await expectNoticeVisible()
    await waitForFetchingCount(0)
    await waitFor(() => expect(http.tasks.calls).toHaveLength(2))
    await flushEffects(20)
    expect(http.tasks.calls).toHaveLength(2)
    expect(http.occurrences.calls).toHaveLength(1)
  })

  // ── N8: large complete lists ────────────────────────────────────────────────

  it.each([201, 1001])(
    'N8: shows every date for a complete list of %i tasks with no notice',
    async (count) => {
      const baseMs = RANGE_START.getTime() + 60_000
      const stepMs = 5 * 60_000
      const tasks = Array.from({ length: count }, (_, index) => {
        const ms = baseMs + index * stepMs
        return makeTask({
          id: `task-${index}`,
          title: `Task ${index}`,
          trigger: {
            type: 'recurring',
            config: { rrule: 'FREQ=WEEKLY;BYDAY=MO', dtstart_ms: ms, tz: 'UTC' },
          },
        })
      })
      const expected = tasks.map((task, index) => ({
        taskId: task.id,
        ms: baseMs + index * stepMs,
      }))

      http.tasks.replies.push(() => json(tasks))
      http.occurrences.replies.push(() =>
        json(expected.map(({ taskId, ms }) => occurrenceSet(taskId, [ms]))),
      )

      renderCalendarScreen()

      await waitFor(() => expect(captured.events).toHaveLength(count), { timeout: 15_000 })
      await waitForFetchingCount(0)
      await flushEffects()

      const shown = captured.events
        .map((event) => ({
          taskId: extOf(event).taskId,
          ms: (event.start as Date).getTime(),
        }))
        .sort((a, b) => a.ms - b.ms)
      expect(shown).toEqual(expected.slice().sort((a, b) => a.ms - b.ms))
      expect(http.tasks.calls).toHaveLength(1)
      expect(http.occurrences.calls).toHaveLength(1)
      expectNoNotice()
    },
  )
})
