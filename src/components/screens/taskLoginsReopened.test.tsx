// The website logins of a task that is closed and opened again while the server
// is slow (#2306). Every save sends the complete list, so a tick made on top of
// an old list would take the earlier one away without a word.
//
// Boundary: a small server in memory behind fetchTasks and updateTask, which
// replaces the whole list as the real one does; a request can be held back. The
// Tasks tab, the calendar screen, both slide-overs and the query client are
// real. Only the board and the calendar grid are stand-ins (no layout in jsdom).
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Task, TaskUpdateRequest } from '@/lib/api'
import type { SecretNameEntry } from '@/lib/api/generated/openapi-types'
import { ApiError } from '@/lib/api-error'

vi.setConfig({ testTimeout: 60_000 })

beforeAll(() => {
  if (!Element.prototype.hasPointerCapture) Element.prototype.hasPointerCapture = () => false
  Element.prototype.scrollIntoView = () => {}
  window.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver
})

const AT = '2026-12-26T10:00:00Z'
const SLOT = Date.UTC(2026, 11, 28, 9)
const site = (reference: string) => `https://${reference}.example`

const server = vi.hoisted(() => ({
  logins: [] as string[],
  sent: [] as TaskUpdateRequest[],
  refuseNext: false,
  /** Requests of this kind wait until they are let through. */
  held: { save: null, list: null } as Record<'save' | 'list', Promise<void> | null>,
}))

function hold(kind: 'save' | 'list') {
  let open!: () => void
  server.held[kind] = new Promise<void>((resolve) => { open = resolve })
  return () => act(async () => {
    server.held[kind] = null
    open()
    await Promise.resolve()
  })
}

const listed = (text: string) => ({ kind: 'prose', judgment: 'boolean', text, author: { kind: 'user', id: 'alice' }, status: 'pending' })
const task = (): Task => ({
  id: 'task-1', title: 'Weekly report', action: 'llm', priority: 3, status: 'next', workspace_id: 'ws-1', surface: 'user',
  owner: 'alice', created_by: 'alice', created_at: AT, updated_at: AT, agent_id: 'mia', prompt: 'Write it.',
  due: '2026-12-29T00:00:00Z',
  // The calendar refuses to save a task without both.
  criteria: [listed('The report names every open order')], dod: [listed('The report is in the Library')],
  trigger: { type: 'recurring', config: { rrule: 'FREQ=DAILY;COUNT=5', dtstart_ms: SLOT, tz: 'UTC' } },
  approved_logins: server.logins.map((reference) => ({
    reference, site: site(reference), label: 'Main', approved_at: AT, valid: true,
  })),
}) as unknown as Task

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchTasks: vi.fn(async () => {
    await server.held.list
    return [task()]
  }),
  updateTask: vi.fn(async (_id: string, data: TaskUpdateRequest) => {
    server.sent.push(data)
    await server.held.save
    if (server.refuseNext) {
      server.refuseNext = false
      throw new ApiError(503, 'the server is busy')
    }
    if (data.approved_login_references) server.logins = [...data.approved_login_references]
    return task()
  }),
  listSecrets: vi.fn(async () => ['a', 'b'].map((reference) => ({
    reference, kind: 'website_login', version: 1, consumers: [], state: 'selected', site: site(reference), label: 'Main',
    recipient: { kind: 'website_login', lines: [site(reference)] }, owner: { workspace_id: 'ws-1', agent_id: 'mia' },
  } as SecretNameEntry))),
  fetchAgents: vi.fn().mockResolvedValue([
    { figure: 'Omnipus', role: 'general', id: 'mia', name: 'Mia', type: 'core', locked: true, status: 'idle', soul: '' },
  ]),
  fetchPlans: vi.fn().mockResolvedValue([]),
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
  fetchSubtasks: vi.fn().mockResolvedValue([]),
  fetchTaskEvidence: vi.fn().mockResolvedValue([]),
  fetchTaskVerdicts: vi.fn().mockResolvedValue([]),
  fetchTaskRuns: vi.fn().mockResolvedValue([]),
  fetchWorkspaceDelegation: vi.fn().mockRejectedValue(new Error('not needed here')),
}))

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))
// The messages themselves are real; only the other pop-ups beside them are left out.
vi.mock('@/components/notifications/NotificationPopups', () => ({ NotificationPopups: () => null }))
vi.mock('@/components/workspaces/PlansFilterBand', () => ({ PlansFilterBand: () => null }))
vi.mock('@/components/workspaces/BoardView', async (importOriginal) => ({
  // The rule which status may follow which stays the real one: both slide-overs ask it.
  ...(await importOriginal<typeof import('@/components/workspaces/BoardView')>()),
  BoardView: ({ tasks, onTaskClick }: { tasks: Task[]; onTaskClick: (task: Task) => void }) =>
    tasks.map((entry) => <span key={entry.id} data-testid="card" onClick={() => onTaskClick(entry)}>{entry.title}</span>),
}))
vi.mock('@/components/calendar/CalendarToolbar', () => ({ CalendarToolbar: () => null }))
vi.mock('@/lib/calendar/useOccurrences', () => ({
  useOccurrences: () => ({ data: [], isError: false, isLoading: false }),
}))
vi.mock('@/components/calendar/FullCalendarView', () => ({
  FullCalendarView: ({ onEventClick }: { onEventClick: (arg: unknown) => void }) => (
    ['task-occurrence', 'task-due'].map((kind) => (
      <span
        key={kind}
        data-testid={kind}
        onClick={(event) => onEventClick({
          event: { extendedProps: { kind, taskId: 'task-1', status: 'scheduled', icon: 'Clock', occurrenceMs: SLOT } },
          jsEvent: { target: event.currentTarget },
        })}
      >
        {kind}
      </span>
    ))
  ),
}))

import { ToastContainer } from '@/components/ui/toast-container'
import { WorkspaceTasksTab } from '@/components/workspaces/WorkspaceTasksTab'
import { useUiStore } from '@/store/ui'
import { CalendarScreen } from './CalendarScreen'

const user = userEvent.setup({ pointerEventsCheck: 0 })

async function show(node: React.ReactElement, ready: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(<QueryClientProvider client={client}>{node}<ToastContainer /></QueryClientProvider>)
  await screen.findByTestId(ready)
  await waitFor(() => expect(client.getQueryCache().findAll({ queryKey: ['tasks'] }).some((q) => q.state.data)).toBe(true))
}
const box = (reference: string) => screen.findByRole('checkbox', { name: new RegExp(site(reference)) })
const openFrom = async (testId: string) => {
  await user.click(screen.getByTestId(testId))
  await box('a')
}
const close = async () => {
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
}
/** What a person does who wants this login: tries at once, and again as long as it isn't ticked. */
const wants = async (reference: string) => {
  await user.click(await box(reference))
  return () => waitFor(async () => {
    const it = await box(reference)
    if (it.getAttribute('aria-checked') !== 'true') await user.click(it)
    expect(it).toBeChecked()
  })
}
const held = async (reference: string) => expect(await box(reference)).toHaveAttribute('aria-disabled', 'true')
const free = async (reference: string) =>
  waitFor(async () => expect(await box(reference)).not.toHaveAttribute('aria-disabled'))
const bothStand = async () => {
  await waitFor(() => expect([...server.logins].sort()).toEqual(['a', 'b']))
  expect(await box('a')).toBeChecked()
  expect(await box('b')).toBeChecked()
}

beforeEach(() => {
  useUiStore.setState({ toasts: [] })
  Object.assign(server, { logins: [], sent: [], refuseNext: false, held: { save: null, list: null } })
})

describe('Tasks tab: the panel saves each tick at once', () => {
  it('closed and opened again while the first tick is being saved: both logins stand', async () => {
    await show(<WorkspaceTasksTab workspaceId="ws-1" />, 'card')
    await openFrom('card')
    const answer = hold('save')
    await user.click(await box('a'))
    await waitFor(() => expect(server.sent).toHaveLength(1))
    await close()
    await openFrom('card')
    const untilTicked = await wants('b')
    await answer()
    await waitFor(() => expect(server.logins).toContain('a'))
    await untilTicked()
    await bothStand()
  })

  it('the boxes are locked in the panel that was opened again, until the save is through', async () => {
    await show(<WorkspaceTasksTab workspaceId="ws-1" />, 'card')
    await openFrom('card')
    const answer = hold('save')
    await user.click(await box('a'))
    await waitFor(() => expect(server.sent).toHaveLength(1))
    await close()
    await openFrom('card')
    await held('b')
    await answer()
    await free('b')
    expect(await box('a')).toBeChecked()
  })

  it('opened again after the save, while the task list is still the old one: both logins stand', async () => {
    await show(<WorkspaceTasksTab workspaceId="ws-1" />, 'card')
    await openFrom('card')
    const listAnswers = hold('list')
    await user.click(await box('a'))
    await waitFor(() => expect(server.logins).toEqual(['a']))
    await close()
    await openFrom('card')
    const untilTicked = await wants('b')
    await listAnswers()
    await untilTicked()
    await bothStand()
  })

  it('a save that fails after the panel was opened again: the person sees it, the ticks show what is saved, the boxes are free', async () => {
    await show(<WorkspaceTasksTab workspaceId="ws-1" />, 'card')
    await openFrom('card')
    const answer = hold('save')
    server.refuseNext = true
    await user.click(await box('a'))
    await waitFor(() => expect(server.sent).toHaveLength(1))
    await close()
    await openFrom('card')
    await answer()
    expect(await screen.findByText('the server is busy')).toBeVisible()
    expect(server.logins).toEqual([])
    expect(await box('a')).not.toBeChecked()
    expect(await box('b')).not.toBeChecked()
    await free('b')
    await user.click(await box('b'))
    await waitFor(() => expect(server.logins).toEqual(['b']))
    await free('b')
    expect(await box('b')).toBeChecked()
    expect(await box('a')).not.toBeChecked()
  })
})

describe('Calendar: the entry saves with its button', () => {
  const save = () => user.click(screen.getByRole('button', { name: 'Save' }))

  it('opened again after a save, while the task list is still the old one: both logins stand', async () => {
    await show(<CalendarScreen workspaceId="ws-1" />, 'task-occurrence')
    await openFrom('task-occurrence')
    const listAnswers = hold('list')
    await user.click(await box('a'))
    await save()
    await waitFor(() => expect(server.logins).toEqual(['a']))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    await openFrom('task-occurrence')
    await user.click(await box('b'))
    await save()
    await waitFor(() => expect(server.sent).toHaveLength(2))
    await listAnswers()
    await waitFor(() => expect([...server.logins].sort()).toEqual(['a', 'b']))
  })

  it('a tick from the task panel that is still being saved: the calendar entry does not take it away', async () => {
    await show(<CalendarScreen workspaceId="ws-1" />, 'task-due')
    await openFrom('task-due')
    const answer = hold('save')
    await user.click(await box('a'))
    await waitFor(() => expect(server.sent).toHaveLength(1))
    await close()
    await openFrom('task-occurrence')
    const untilTicked = await wants('b')
    await answer()
    await waitFor(() => expect(server.logins).toContain('a'))
    await untilTicked()
    await save()
    await waitFor(() => expect(server.sent).toHaveLength(2))
    await waitFor(() => expect([...server.logins].sort()).toEqual(['a', 'b']))
  })
})
