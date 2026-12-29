// TaskDetailPanel.websiteLoginsOrder.test.tsx: what the server holds in the end
// when the website logins of a task are ticked faster than it answers (#2306).
//
// Boundary: a small server in memory behind updateTask. It answers late, writes
// when it answers, replaces the whole list, and ends the approvals with a new
// agent, as the real one does. The panel and the query client are real.
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Task, TaskUpdateRequest } from '@/lib/api'
import type { SecretNameEntry } from '@/lib/api/generated/openapi-types'
import { ApiError } from '@/lib/api-error'
import { TaskDetailPanel } from './TaskDetailPanel'

beforeAll(() => {
  if (!Element.prototype.hasPointerCapture) Element.prototype.hasPointerCapture = () => false
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {}
  window.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver
})

const api = vi.hoisted(() => ({ update: vi.fn(), logins: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: vi.fn().mockResolvedValue([
    { figure: 'Omnipus', role: 'general', id: 'mia', name: 'Mia', type: 'core', locked: true, status: 'idle', soul: '' },
    { figure: 'Omnipus', role: 'general', id: 'jim', name: 'Jim', type: 'core', locked: true, status: 'idle', soul: '' },
  ]),
  fetchSubtasks: vi.fn().mockResolvedValue([]),
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
  fetchTasks: vi.fn().mockResolvedValue([]),
  fetchPlans: vi.fn().mockResolvedValue([]),
  fetchTaskEvidence: vi.fn().mockResolvedValue([]),
  fetchTaskVerdicts: vi.fn().mockResolvedValue([]),
  fetchTaskRuns: vi.fn().mockResolvedValue([]),
  fetchWorkspaceDelegation: vi.fn(),
  updateTask: api.update,
  listSecrets: api.logins,
}))

const toast = vi.hoisted(() => vi.fn())
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: typeof toast }) => unknown) =>
    selector ? selector({ addToast: toast }) : { addToast: toast },
}))

const OWNER: Record<string, string> = { a: 'mia', b: 'mia', c: 'mia', j: 'jim' }
const REFUSED = 'The login you chose was replaced or deleted. Nothing was saved. Choose again.'

/** The nth request takes waits[n] ms; failures[n] is its refusal. */
const server = {
  waits: [] as number[],
  failures: [] as Array<ApiError | undefined>,
  tasks: {} as Record<string, { agent: string; logins: string[] }>,
  asked: [] as Array<{ id: string; data: TaskUpdateRequest }>,
  answered: 0,
  busy: 0,
  mostAtOnce: 0,
}

async function handle(id: string, data: TaskUpdateRequest) {
  const n = server.asked.push({ id, data: structuredClone(data) }) - 1
  server.mostAtOnce = Math.max(server.mostAtOnce, ++server.busy)
  await new Promise((resolve) => setTimeout(resolve, server.waits[n] ?? 5))
  server.busy -= 1
  server.answered += 1
  if (server.failures[n]) throw server.failures[n]
  const task = server.tasks[id]
  if (data.agent_id !== undefined && data.agent_id !== task.agent) Object.assign(task, { agent: data.agent_id, logins: [] })
  const logins = data.approved_login_references
  if (logins) {
    if (logins.some((reference) => OWNER[reference] !== task.agent)) throw new ApiError(400, REFUSED)
    task.logins = [...logins]
  }
  return {}
}

const site = (reference: string) => `https://${reference}.example`

function currentTask(id = 'task-1'): Task {
  const { agent, logins } = server.tasks[id]
  return {
    id, title: `Title of ${id}`, action: 'llm', priority: 3, status: 'next', workspace_id: 'ws-1', surface: 'user',
    owner: 'alice', created_by: 'alice', created_at: '2026-12-26T10:00:00Z', updated_at: '2026-12-26T10:00:00Z',
    agent_id: agent,
    approved_logins: logins.map((reference) => ({
      reference, site: site(reference), label: 'Main', approved_at: '2026-12-26T10:00:00Z', valid: true,
    })),
  } as unknown as Task
}

function openPanel() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const panel = (task: Task) => (
    <QueryClientProvider client={client}><TaskDetailPanel task={task} onClose={vi.fn()} /></QueryClientProvider>
  )
  const view = render(panel(currentTask()))
  return { ...view, show: (task: Task) => view.rerender(panel(task)) }
}

const box = (reference: string) => screen.getByRole('checkbox', { name: new RegExp(site(reference)) })
const loaded = () => screen.findByRole('checkbox', { name: new RegExp(site('a')) })
const answers = (n: number) => waitFor(() => expect(server.answered).toBe(n))
const seen = () => Object.keys(OWNER).filter((reference) =>
  screen.queryByRole('checkbox', { name: new RegExp(site(reference)), checked: true }))

async function chooseAgent(name: string) {
  const picker = screen.getByRole('combobox', { name: 'Agent' })
  await waitFor(() => expect(picker).toBeEnabled())
  fireEvent.click(picker)
  const option = await screen.findByRole('option', { name })
  fireEvent.pointerDown(option, { pointerId: 1, button: 0 })
  fireEvent.click(option)
}

beforeEach(() => {
  toast.mockReset()
  Object.assign(server, {
    waits: [], failures: [], asked: [], answered: 0, busy: 0, mostAtOnce: 0,
    tasks: { 'task-1': { agent: 'mia', logins: [] } },
  })
  api.update.mockReset().mockImplementation(handle)
  api.logins.mockReset().mockResolvedValue(Object.entries(OWNER).map(([reference, agent]) => ({
    reference, kind: 'website_login', version: 1, consumers: [], state: 'selected', site: site(reference), label: 'Main',
    recipient: { kind: 'website_login', lines: [site(reference)] }, owner: { workspace_id: 'ws-1', agent_id: agent },
  } as SecretNameEntry)))
})

describe('Website logins ticked faster than the server answers', () => {
  it('what is saved in the end is what the person sees ticked, although the first answer is the late one', async () => {
    server.waits = [60, 5]
    openPanel()
    await loaded()
    fireEvent.click(box('a'))
    fireEvent.click(box('b'))
    await waitFor(() => expect(server.answered).toBeGreaterThan(0))
    await waitFor(() => expect(server.busy).toBe(0))
    expect(server.tasks['task-1'].logins).toEqual(seen())
    expect(server.mostAtOnce).toBe(1)

    await waitFor(() => expect(box('b')).not.toHaveAttribute('aria-disabled'))
    fireEvent.click(box('b'))
    await answers(2)
    expect(server.tasks['task-1'].logins).toEqual(['a', 'b'])
    expect(seen()).toEqual(['a', 'b'])
  })

  it('all boxes are locked while a save runs, visibly, and the focus stays on the box', async () => {
    server.waits = [60]
    openPanel()
    await loaded()
    box('a').focus()
    fireEvent.click(box('a'))
    for (const name of ['a', 'b', 'c']) {
      expect(box(name)).toHaveAttribute('aria-disabled', 'true')
      expect(box(name)).toHaveClass('aria-disabled:opacity-50')
    }
    // A natively disabled box would lose the keyboard focus in a browser.
    expect(box('a')).toBeEnabled()
    expect(box('a')).toHaveFocus()
    await answers(1)
    await waitFor(() => expect(box('a')).not.toHaveAttribute('aria-disabled'))
    expect(box('b')).not.toHaveAttribute('aria-disabled')
    expect(box('a')).toHaveFocus()
    expect(box('a')).toBeChecked()
  })

  it('the lock ends with a failed save too: the tick goes back with a message, and the next one is saved', async () => {
    server.waits = [40, 5]
    server.failures = [new ApiError(503, 'the server is busy')]
    openPanel()
    await loaded()
    fireEvent.click(box('a'))
    expect(box('b')).toHaveAttribute('aria-disabled', 'true')
    await answers(1)
    await waitFor(() => expect(box('a')).not.toBeChecked())
    expect(toast).toHaveBeenCalledWith(expect.objectContaining({ variant: 'error' }))
    await waitFor(() => expect(box('b')).not.toHaveAttribute('aria-disabled'))
    fireEvent.click(box('b'))
    await answers(2)
    expect(server.tasks['task-1'].logins).toEqual(['b'])
    expect(seen()).toEqual(['b'])
  })

  it('a save that runs is not lost when the panel is closed', async () => {
    server.waits = [60]
    const { unmount } = openPanel()
    await loaded()
    fireEvent.click(box('a'))
    unmount()
    await answers(1)
    expect(server.tasks['task-1'].logins).toEqual(['a'])
  })

  it('a new agent while a tick is being saved: the ticks end with it, whichever answer is late', async () => {
    server.waits = [150, 5]
    const { show } = openPanel()
    await loaded()
    fireEvent.click(box('a'))
    await chooseAgent('Jim')
    await answers(2)
    expect(server.tasks['task-1']).toEqual({ agent: 'jim', logins: [] })
    show(currentTask())
    await waitFor(() => expect(box('j')).not.toHaveAttribute('aria-disabled'))
    expect(seen()).toEqual([])
    fireEvent.click(box('j'))
    await answers(3)
    expect(server.asked.map(({ data }) => data)).toEqual([
      { approved_login_references: ['a'] }, { agent_id: 'jim' }, { approved_login_references: ['j'] },
    ])
    expect(server.tasks['task-1']).toEqual({ agent: 'jim', logins: ['j'] })
  })

  it('the new agent’s boxes stay locked until the change is through, and open again when it fails', async () => {
    server.waits = [60]
    server.failures = [new ApiError(503, 'the server is busy')]
    openPanel()
    await loaded()
    await chooseAgent('Jim')
    fireEvent.click(await screen.findByRole('checkbox', { name: new RegExp(site('j')) }))
    expect(seen()).toEqual([])
    await answers(1)
    await loaded()
    await waitFor(() => expect(box('a')).toBeEnabled())
    expect(box('a')).not.toHaveAttribute('aria-disabled')
    expect(server.asked).toHaveLength(1)
  })
})
