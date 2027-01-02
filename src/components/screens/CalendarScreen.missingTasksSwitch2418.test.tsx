/**
 * CalendarScreen missing-task notice, workspace switch (#2418).
 *
 * The notice says a scheduled task couldn't be shown, so it must describe the
 * workspace the person is looking at: a late answer for a workspace they left
 * must not clear or raise the notice of the workspace they switched to, and a
 * late answer for a date that has since left the calendar must not confirm
 * anything for a date that comes back later.
 *
 * These tests mount the real CalendarScreen, real queries, the real API client
 * and the real occurrence hook, and change the `workspaceId` prop the way the
 * screen receives it from its parent. Only the HTTP boundary is scripted
 * through `fetch`. The calendar grid, toolbar and slide-overs are stubbed at
 * their module boundaries for the same jsdom reason as the existing
 * CalendarScreen tests; the grid stub reports a fixed visible week through
 * `onDatesSet` so the occurrence query runs.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { EventInput } from '@fullcalendar/core'
import { CalendarScreen } from './CalendarScreen'
import { tasksQueryKeys, type Task } from '@/lib/api'
import { useUiStore } from '@/store/ui'

vi.setConfig({ testTimeout: 60_000 })

// ── Visible week reported by the calendar stub ────────────────────────────────

const RANGE_START = new Date(Date.UTC(2026, 5, 15, 0, 0, 0))
const RANGE_END = new Date(Date.UTC(2026, 5, 22, 0, 0, 0))

// ── Calendar grid / toolbar / slide-over stubs (jsdom cannot lay out the grid) ─

vi.mock('@/components/calendar/FullCalendarView', async () => {
  const { useEffect } = await import('react')
  return {
    FullCalendarView: (props: {
      events: EventInput[]
      isLoading?: boolean
      isEmpty?: boolean
      onDatesSet?: (title: string, view: string, activeStart: Date, activeEnd: Date) => void
    }) => {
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

const WORKSPACE_A = 'ws_switch_a_2418'
const WORKSPACE_B = 'ws_switch_b_2418'
const MISSING_TASKS_NOTICE =
  "Some scheduled tasks couldn't be shown. Reload the page to try again."
const DATE_1 = Date.UTC(2026, 5, 16, 9, 0, 0)

function makeTask(workspaceId: string, overrides: Record<string, unknown> = {}) {
  return {
    id: 'task-other',
    title: 'Task',
    action: 'llm' as const,
    status: 'next' as const,
    priority: 3,
    workspace_id: workspaceId,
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

function delegationFixture(workspaceId: string) {
  return {
    revision: 'a'.repeat(64),
    workspace_id: workspaceId,
    edges: [],
    team: [],
    default_depth: 3,
  }
}

// ── Scripted HTTP boundary, scripted per endpoint and workspace ───────────────

type Reply = () => Response | Promise<Response>

interface EndpointScript {
  replies: Reply[]
  calls: URL[]
}

interface SwitchHttpHarness {
  tasks: Map<string, EndpointScript>
  occurrences: Map<string, EndpointScript>
  calls: Array<{ method: string; path: string; search: string }>
  errors: string[]
  onTasks(workspaceId: string, ...replies: Reply[]): void
  onOccurrences(workspaceId: string, ...replies: Reply[]): void
  taskCalls(workspaceId: string): number
  occurrenceCalls(workspaceId: string): number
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

function createSwitchHttpHarness(): SwitchHttpHarness {
  const tasks = new Map<string, EndpointScript>()
  const occurrences = new Map<string, EndpointScript>()
  const calls: Array<{ method: string; path: string; search: string }> = []
  const errors: string[] = []

  function scriptFor(map: Map<string, EndpointScript>, workspaceId: string): EndpointScript {
    let script = map.get(workspaceId)
    if (!script) {
      script = { replies: [], calls: [] }
      map.set(workspaceId, script)
    }
    return script
  }

  function answer(script: EndpointScript, label: string): Response | Promise<Response> {
    const index = script.calls.length - 1
    if (index >= 0 && index < script.replies.length) return script.replies[index]()
    const message = `unexpected ${label} request`
    errors.push(message)
    throw new Error(message)
  }

  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = new URL(String(input), 'http://localhost')
    const method = (init?.method ?? 'GET').toUpperCase()
    calls.push({ method, path: url.pathname, search: url.search })
    const workspaceId = url.searchParams.get('workspace_id') ?? ''

    if (method === 'GET' && url.pathname === '/api/v1/tasks') {
      const script = scriptFor(tasks, workspaceId)
      script.calls.push(url)
      return await answer(script, `tasks(${workspaceId})`)
    }
    if (method === 'GET' && url.pathname === '/api/v1/tasks/occurrences') {
      const script = scriptFor(occurrences, workspaceId)
      script.calls.push(url)
      return await answer(script, `occurrences(${workspaceId})`)
    }
    if (method === 'GET' && url.pathname === '/api/v1/agents') {
      return json([])
    }
    const delegationMatch = /^\/api\/v1\/workspaces\/([^/]+)\/delegation$/.exec(url.pathname)
    if (method === 'GET' && delegationMatch) {
      return json(delegationFixture(decodeURIComponent(delegationMatch[1])))
    }
    const message = `unexpected HTTP boundary: ${method} ${url.pathname}${url.search}`
    errors.push(message)
    throw new Error(message)
  })

  vi.stubGlobal('fetch', fetchMock)

  return {
    tasks,
    occurrences,
    calls,
    errors,
    onTasks(workspaceId, ...replies) {
      scriptFor(tasks, workspaceId).replies.push(...replies)
    },
    onOccurrences(workspaceId, ...replies) {
      scriptFor(occurrences, workspaceId).replies.push(...replies)
    },
    taskCalls(workspaceId) {
      return tasks.get(workspaceId)?.calls.length ?? 0
    },
    occurrenceCalls(workspaceId) {
      return occurrences.get(workspaceId)?.calls.length ?? 0
    },
  }
}

// ── Render + synchronization helpers (no sleeps) ──────────────────────────────

let client: QueryClient
let http: SwitchHttpHarness

function makeClient() {
  return new QueryClient({
    defaultOptions: {
      // Keep an inactive workspace's cached answers and any in-flight second
      // check alive across the workspace switch.
      queries: { retry: false, gcTime: 10 * 60_000 },
      mutations: { retry: false },
    },
  })
}

function renderTree(workspaceId: string) {
  return (
    <QueryClientProvider client={client}>
      <CalendarScreen workspaceId={workspaceId} />
    </QueryClientProvider>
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

function cachedTaskIds(workspaceId: string): string[] {
  return (client.getQueryData<Task[]>(tasksQueryKeys.list({ workspace_id: workspaceId })) ?? []).map(
    (task) => task.id,
  )
}

function occurrenceQueries(workspaceId: string) {
  return client.getQueryCache().getAll().filter((query) => {
    const key = query.queryKey as readonly unknown[]
    return key[0] === 'tasks' && key[1] === 'occurrences' && key[2] === workspaceId
  })
}

async function waitForOccurrenceSets(workspaceId: string, expectedLength: number) {
  await waitFor(() => {
    const settled = occurrenceQueries(workspaceId).filter((query) => query.state.fetchStatus === 'idle')
    expect(settled.length).toBeGreaterThan(0)
    expect(
      settled.some((query) => Array.isArray(query.state.data) && query.state.data.length === expectedLength),
    ).toBe(true)
  })
}

beforeEach(() => {
  useUiStore.setState({ toasts: [] })
  client = makeClient()
  http = createSwitchHttpHarness()
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

// ── W1, W2, W3 ────────────────────────────────────────────────────────────────

describe('CalendarScreen missing-task notice across workspace switch (#2418)', () => {
  it('W1: keeps workspace B notice visible and checks B once after held workspace A check answers late', async () => {
    const aSecondCheck = deferred<Response>()
    const bSecondCheck = deferred<Response>()

    http.onTasks(
      WORKSPACE_A,
      () => json([makeTask(WORKSPACE_A, { id: 'task-other-a' })]),
      () => aSecondCheck.promise,
    )
    http.onOccurrences(
      WORKSPACE_A,
      () => json([occurrenceSet('task-missing-a', [DATE_1])]),
    )

    const view = render(renderTree(WORKSPACE_A))

    await waitFor(() => expect(http.taskCalls(WORKSPACE_A)).toBe(2))
    expect(http.occurrenceCalls(WORKSPACE_A)).toBe(1)
    await flushEffects()
    expectNoNotice()

    http.onTasks(
      WORKSPACE_B,
      () => json([makeTask(WORKSPACE_B, { id: 'task-other-b' })]),
      () => bSecondCheck.promise,
    )
    http.onOccurrences(
      WORKSPACE_B,
      () => json([occurrenceSet('task-missing-b', [DATE_1])]),
    )

    view.rerender(renderTree(WORKSPACE_B))

    await waitFor(() => expect(http.taskCalls(WORKSPACE_B)).toBe(2))
    expect(http.occurrenceCalls(WORKSPACE_B)).toBe(1)
    await flushEffects()
    expectNoNotice()

    bSecondCheck.resolve(json([makeTask(WORKSPACE_B, { id: 'task-other-b' })]))
    await expectNoticeVisible()
    expect(http.taskCalls(WORKSPACE_B)).toBe(2)
    expect(http.occurrenceCalls(WORKSPACE_B)).toBe(1)

    aSecondCheck.resolve(
      json([
        makeTask(WORKSPACE_A, { id: 'task-other-a' }),
        makeTask(WORKSPACE_A, { id: 'task-a-answer-marker' }),
      ]),
    )
    await waitFor(() => expect(cachedTaskIds(WORKSPACE_A)).toContain('task-a-answer-marker'))
    await waitForFetchingCount(0)
    await flushEffects(20)

    await expectNoticeVisible()
    expect(http.taskCalls(WORKSPACE_B)).toBe(2)
    expect(http.occurrenceCalls(WORKSPACE_B)).toBe(1)
    expect(http.taskCalls(WORKSPACE_A)).toBe(2)
    expect(http.errors).toEqual([])
  })

  it('W2: keeps workspace B notice visible and starts no further B check when held workspace A check fails', async () => {
    const aSecondCheck = deferred<Response>()
    const bSecondCheck = deferred<Response>()

    http.onTasks(
      WORKSPACE_A,
      () => json([makeTask(WORKSPACE_A, { id: 'task-other-a' })]),
      () => aSecondCheck.promise,
    )
    http.onOccurrences(
      WORKSPACE_A,
      () => json([occurrenceSet('task-missing-a', [DATE_1])]),
    )

    const view = render(renderTree(WORKSPACE_A))

    await waitFor(() => expect(http.taskCalls(WORKSPACE_A)).toBe(2))
    expect(http.occurrenceCalls(WORKSPACE_A)).toBe(1)
    await flushEffects()
    expectNoNotice()

    http.onTasks(
      WORKSPACE_B,
      () => json([makeTask(WORKSPACE_B, { id: 'task-other-b' })]),
      () => bSecondCheck.promise,
    )
    http.onOccurrences(
      WORKSPACE_B,
      () => json([occurrenceSet('task-missing-b', [DATE_1])]),
    )

    view.rerender(renderTree(WORKSPACE_B))

    await waitFor(() => expect(http.taskCalls(WORKSPACE_B)).toBe(2))
    expect(http.occurrenceCalls(WORKSPACE_B)).toBe(1)
    await flushEffects()
    expectNoNotice()

    bSecondCheck.resolve(json([makeTask(WORKSPACE_B, { id: 'task-other-b' })]))
    await expectNoticeVisible()
    expect(http.taskCalls(WORKSPACE_B)).toBe(2)
    expect(http.occurrenceCalls(WORKSPACE_B)).toBe(1)

    aSecondCheck.resolve(json({ error: 'controlled delayed failure' }, 500))
    await waitFor(() => {
      const state = client.getQueryState(tasksQueryKeys.list({ workspace_id: WORKSPACE_A }))
      expect(state?.fetchStatus).toBe('idle')
      expect(state?.error).toBeTruthy()
    })
    await flushEffects(20)

    await expectNoticeVisible()
    expect(http.taskCalls(WORKSPACE_B)).toBe(2)
    expect(http.occurrenceCalls(WORKSPACE_B)).toBe(1)
    expect(http.taskCalls(WORKSPACE_A)).toBe(2)
    expect(http.errors).toEqual([])
  })

  it('W3: keeps a late check answer from confirming a date that comes back, and waits for the new check', async () => {
    const oldCheck = deferred<Response>()
    const newCheck = deferred<Response>()

    http.onTasks(
      WORKSPACE_A,
      () => json([makeTask(WORKSPACE_A, { id: 'task-other-a' })]),
      () => oldCheck.promise,
      () => newCheck.promise,
    )
    http.onOccurrences(
      WORKSPACE_A,
      () => json([occurrenceSet('task-missing-a', [DATE_1])]),
      () => json([]),
      () => json([occurrenceSet('task-missing-a', [DATE_1])]),
    )

    render(renderTree(WORKSPACE_A))

    await waitFor(() => expect(http.taskCalls(WORKSPACE_A)).toBe(2))
    expect(http.occurrenceCalls(WORKSPACE_A)).toBe(1)
    await waitForFetchingCount(1)
    await flushEffects()
    expectNoNotice()

    await act(async () => {
      await client.invalidateQueries({ queryKey: ['tasks', 'occurrences'] })
    })
    await waitFor(() => expect(http.occurrenceCalls(WORKSPACE_A)).toBe(2))
    await waitForOccurrenceSets(WORKSPACE_A, 0)
    await flushEffects()
    expectNoNotice()

    oldCheck.resolve(
      json([
        makeTask(WORKSPACE_A, { id: 'task-other-a' }),
        makeTask(WORKSPACE_A, { id: 'task-old-answer-marker' }),
      ]),
    )
    await waitFor(() => expect(cachedTaskIds(WORKSPACE_A)).toContain('task-old-answer-marker'))
    await waitForFetchingCount(0)
    await flushEffects(20)
    expectNoNotice()

    await act(async () => {
      await client.invalidateQueries({ queryKey: ['tasks', 'occurrences'] })
    })
    await waitFor(() => expect(http.occurrenceCalls(WORKSPACE_A)).toBe(3))
    await waitForOccurrenceSets(WORKSPACE_A, 1)
    await waitFor(() => expect(http.taskCalls(WORKSPACE_A)).toBe(3))
    await waitForFetchingCount(1)
    await flushEffects(20)
    expectNoNotice()

    newCheck.resolve(
      json([
        makeTask(WORKSPACE_A, { id: 'task-other-a' }),
        makeTask(WORKSPACE_A, { id: 'task-new-answer-marker' }),
      ]),
    )
    await waitFor(() => expect(cachedTaskIds(WORKSPACE_A)).toContain('task-new-answer-marker'))
    await expectNoticeVisible()
    expect(http.taskCalls(WORKSPACE_A)).toBe(3)
    expect(http.occurrenceCalls(WORKSPACE_A)).toBe(3)
    expect(http.errors).toEqual([])
  })
})
