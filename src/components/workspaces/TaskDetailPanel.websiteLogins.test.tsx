// TaskDetailPanel.websiteLogins.test.tsx — the "Website logins" field in the
// task panel (spec browser-agent-parity #2306, Screens: "'Website logins' in
// the Calendar entry (and in the task panel), directly below 'Agent' … in the
// task panel at once, like its other fields"; FR-051).
//
// Oracle: the spec's panel rows —
//
//	Directly below "Agent"; explaining line `Logins this task may use
//	when it runs by itself.`
//	One tick box each: site, name, user name; not ticked at first; saved
//	at once, like the panel's other fields (autosave, no Save button).
//	While a save runs, all boxes are locked; another tick changes nothing
//	and is not queued. After it settles, the SECOND update carries both.
//	A failed save unlocks, shows the saved ticks and error, and reloads the list.
//
// Boundary: api doubles; the panel component and the query cache are real.
// Login fixtures use the contract's site/label (commit 311f219f4).
import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { TaskDetailPanel } from './TaskDetailPanel'
import type { Task } from '@/lib/api'
import type { SecretNameEntry } from '@/lib/api/generated/openapi-types'
import { ApiError } from '@/lib/api-error'

beforeAll(() => {
  if (!Element.prototype.hasPointerCapture) Element.prototype.hasPointerCapture = () => false
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {}
  if (typeof window !== 'undefined' && !window.ResizeObserver) {
    window.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver
  }
})

const api = vi.hoisted(() => ({ listLogins: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([
      { figure: 'Omnipus', role: 'general', id: 'agent-1', name: 'Mia', type: 'core', locked: true, status: 'idle', soul: '' },
      { figure: 'Omnipus', role: 'general', id: 'agent-2', name: 'Jim', type: 'core', locked: true, status: 'idle', soul: '' },
    ]),
    fetchSubtasks: vi.fn().mockResolvedValue([]),
    fetchWorkspaces: vi.fn().mockResolvedValue([]),
    fetchTasks: vi.fn().mockResolvedValue([]),
    fetchPlans: vi.fn().mockResolvedValue([]),
    fetchTaskEvidence: vi.fn().mockResolvedValue([]),
    fetchTaskVerdicts: vi.fn().mockResolvedValue([]),
    fetchWorkspaceDelegation: vi.fn(),
    updateTask: vi.fn().mockResolvedValue({}),
    deleteTask: vi.fn().mockResolvedValue(undefined),
    setTaskTodos: vi.fn().mockResolvedValue({}),
    setTaskDependencies: vi.fn().mockResolvedValue({}),
    stopTaskGoalLoop: vi.fn().mockResolvedValue({}),
    fetchTaskRuns: vi.fn().mockResolvedValue([]),
    runTaskNow: vi.fn().mockResolvedValue(undefined),
    isApiError: vi.fn().mockReturnValue(false),
    // The website logins of the task's agent in its workspace (FR-051).
    listSecrets: api.listLogins,
    tasksQueryKeys: actual.tasksQueryKeys,
    taskEvidenceQueryKeys: actual.taskEvidenceQueryKeys,
    taskVerdictsQueryKeys: actual.taskVerdictsQueryKeys,
    workspacesQueryKeys: actual.workspacesQueryKeys,
    plansQueryKeys: actual.plansQueryKeys,
  }
})

import { updateTask, listSecrets } from '@/lib/api'

const mockAddToast = vi.fn()
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: ReturnType<typeof vi.fn> }) => unknown) => {
    const store = { addToast: mockAddToast }
    return selector ? selector(store) : store
  },
}))

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

const LOGIN_A = 'shop_login_a1.v1'
const LOGIN_B = 'shop_login_b2.v1'

function loginEntry(over: Partial<SecretNameEntry> = {}): SecretNameEntry {
  return {
    reference: LOGIN_A, kind: 'website_login', version: 1,
    recipient: { kind: 'website_login', lines: ['https://shop.example', 'Office · Mia', 'Main account'] },
    owner: { workspace_id: 'ws-test', agent_id: 'agent-1' },
    username: 'mia@example.com',
    consumers: [], state: 'selected',
    site: 'https://shop.example', label: 'Main account',
    ...over,
  }
}

function heldTaskSave() {
  type Answer = Awaited<ReturnType<typeof updateTask>>
  let resolve!: (answer: Answer) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<Answer>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

function savedLoginApproval(reference: string) {
  return {
    reference, site: 'https://shop.example',
    label: reference === LOGIN_A ? 'Main account' : 'Invoice account',
    approved_at: '2026-12-27T08:00:00Z', valid: true,
  }
}

function makeTask(overrides: Record<string, unknown> = {}): Task {
  return {
    id: 'task-1',
    title: 'Research task',
    action: 'llm',
    priority: 3,
    status: 'next',
    workspace_id: 'ws-test',
    surface: 'user',
    owner: 'alice',
    created_by: 'alice',
    created_at: '2026-06-20T10:00:00Z',
    updated_at: '2026-06-20T10:00:00Z',
    agent_id: 'agent-1',
    agent_name: 'Mia',
    approved_logins: [],
    ...overrides,
  } as unknown as Task
}

function renderPanel(task: Task) {
  return render(
    <QueryClientProvider client={makeClient()}>
      <TaskDetailPanel task={task} onClose={vi.fn()} />
    </QueryClientProvider>,
  )
}

// The tick boxes form a named group (spec Accessibility). The group is found
// by its EXACT heading — /website logins/i would also match the empty-state
// line "This agent has no website logins here.".
async function loginGroup() {
  return screen.findByRole('group', { name: 'Website logins' })
}

// boxByName finds a tick box by the NAME the row shows the person (the
// login's label or user name). The internal reference must never be visible,
// so it is not a way to find a box.
function boxByName(group: HTMLElement, name: string) {
  const boxes = within(group).getAllByRole('checkbox')
  const hit = boxes.find((b) => {
    const row = b.closest('label') ?? b.parentElement
    return row?.textContent?.includes(name)
  })
  expect(hit, `a tick box named ${name} must be rendered`).toBeTruthy()
  return hit as HTMLElement
}

async function selectAgent(name: 'Mia' | 'Jim') {
  const agentLabel = await screen.findByText('Agent')
  const fieldRoot = agentLabel.parentElement as HTMLElement
  const agentTrigger = fieldRoot.querySelector('[role="combobox"]') as HTMLElement
  await waitFor(() => expect(agentTrigger).not.toBeDisabled())
  fireEvent.click(agentTrigger)
  const option = await screen.findByRole('option', { name })
  fireEvent.pointerDown(option, { pointerId: 1, button: 0 })
  fireEvent.click(option)
}

describe('TaskDetailPanel — Website logins field (FR-051)', () => {
  beforeEach(() => {
    vi.mocked(updateTask).mockReset().mockResolvedValue({} as never)
    api.listLogins.mockReset().mockResolvedValue([])
  })

  it('sits directly below the Agent field, with the spec’s explaining line', async () => {
    renderPanel(makeTask())
    const agent = await screen.findByText('Agent')
    const heading = await screen.findByText('Website logins')
    expect(agent.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByText('With Auto off, the task may use these logins without asking.')).toBeInTheDocument()
  })

  it('one tick box per login — site, name, user name — none ticked at first', async () => {
    api.listLogins.mockResolvedValue([loginEntry({})])
    renderPanel(makeTask())
    const group = await loginGroup()
    const box = boxByName(group, 'Main account')
    expect(box).not.toHaveAttribute('disabled')
    const row = box.closest('label') ?? box.parentElement
    expect(row?.textContent).toContain('https://shop.example')
    expect(row?.textContent).toContain('Main account')
    expect(row?.textContent).toContain('mia@example.com')
    // The screen shows only site, name and user name — the internal
    // reference never appears.
    expect(group.textContent).not.toContain(LOGIN_A)
  })

  it('two quick ticks: the second update request carries both references', async () => {
    api.listLogins.mockResolvedValue([
      loginEntry({}),
      loginEntry({ reference: LOGIN_B, label: 'Invoice account', username: 'billing@example.com' }),
    ])
    const firstSave = heldTaskSave()
    const secondSave = heldTaskSave()
    vi.mocked(updateTask).mockReturnValueOnce(firstSave.promise).mockReturnValueOnce(secondSave.promise)
    const client = makeClient()
    let savedTask = makeTask()
    const panel = () => (
      <QueryClientProvider client={client}>
        <TaskDetailPanel task={savedTask} onClose={vi.fn()} />
      </QueryClientProvider>
    )
    const view = render(panel())
    const group = await loginGroup()
    const firstBox = boxByName(group, 'Main account')
    const secondBox = boxByName(group, 'Invoice account')
    firstBox.focus()
    fireEvent.click(firstBox)
    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(1))
    expect(vi.mocked(updateTask).mock.calls[0][1].approved_login_references).toEqual([LOGIN_A])

    // The first response is deliberately still held. A pending click is not
    // a draft change and must not become a queued save later.
    fireEvent.click(secondBox)
    await act(async () => { await Promise.resolve() })
    expect(updateTask).toHaveBeenCalledTimes(1)
    expect(secondBox).not.toBeChecked()
    for (const box of [firstBox, secondBox]) {
      expect(box.matches(':disabled') || box.getAttribute('aria-disabled') === 'true',
        'a running save locks every box for sighted and assistive-technology users').toBe(true)
    }
    expect(firstBox).toHaveFocus()

    // Model the server's saved task coming back through the parent, not a
    // direct change to the panel's local checkbox state.
    savedTask = makeTask({ approved_logins: [savedLoginApproval(LOGIN_A)] })
    await act(async () => { firstSave.resolve(savedTask as never); await firstSave.promise })
    view.rerender(panel())
    await waitFor(() => {
      expect(firstBox.matches(':disabled') || firstBox.getAttribute('aria-disabled') === 'true').toBe(false)
      expect(secondBox.matches(':disabled') || secondBox.getAttribute('aria-disabled') === 'true').toBe(false)
    })
    expect(updateTask).toHaveBeenCalledTimes(1)
    expect(firstBox).toBeChecked()
    expect(secondBox).not.toBeChecked()
    fireEvent.click(secondBox)
    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(2))
    const second = vi.mocked(updateTask).mock.calls[1][1] as Record<string, unknown>
    expect(second.approved_login_references).toEqual([LOGIN_A, LOGIN_B])

    savedTask = makeTask({ approved_logins: [savedLoginApproval(LOGIN_A), savedLoginApproval(LOGIN_B)] })
    await act(async () => { secondSave.resolve(savedTask as never); await secondSave.promise })
    view.rerender(panel())
    await waitFor(() => {
      expect(firstBox).toBeChecked()
      expect(secondBox).toBeChecked()
      expect(secondBox.matches(':disabled') || secondBox.getAttribute('aria-disabled') === 'true').toBe(false)
    })
    expect(savedTask.approved_logins?.map((login) => login.reference)).toEqual([LOGIN_A, LOGIN_B])
    expect(updateTask).toHaveBeenCalledTimes(2)
  })

  it('a failed save unticks, shows the error, and reloads the list', async () => {
    api.listLogins.mockResolvedValue([loginEntry({})])
    vi.mocked(updateTask).mockRejectedValueOnce(new ApiError(400, 'The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again.'))
    renderPanel(makeTask())
    const group = await loginGroup()
    fireEvent.click(boxByName(group, 'Main account'))
    await waitFor(() => expect(screen.getByText(/Choose again\./)).toBeInTheDocument())
    expect(boxByName(group, 'Main account')).not.toHaveAttribute('aria-checked', 'true')
    expect(boxByName(group, 'Main account')).not.toBeChecked()
    // The list is loaded again.
    await waitFor(() => expect(api.listLogins.mock.calls.length).toBeGreaterThanOrEqual(2))
    expect(listSecrets).toHaveBeenCalled()
  })

  it('a failed pending save unlocks every box and restores the task’s saved ticks', async () => {
    api.listLogins.mockResolvedValue([
      loginEntry({}),
      loginEntry({ reference: LOGIN_B, label: 'Invoice account', username: 'billing@example.com' }),
    ])
    const failedSave = heldTaskSave()
    vi.mocked(updateTask).mockReturnValueOnce(failedSave.promise)
    const savedTask = makeTask({ approved_logins: [savedLoginApproval(LOGIN_A)] })
    renderPanel(savedTask)
    const group = await loginGroup()
    const first = boxByName(group, 'Main account')
    const second = boxByName(group, 'Invoice account')
    expect(first).toBeChecked()
    expect(second).not.toBeChecked()
    fireEvent.click(second)
    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(1))
    for (const box of [first, second]) {
      expect(box.matches(':disabled') || box.getAttribute('aria-disabled') === 'true',
        'every box stays locked until the failed save has answered').toBe(true)
    }
    await act(async () => {
      failedSave.reject(new ApiError(400, 'Nothing was saved. Choose again.'))
    })
    expect(await screen.findByText(/Nothing was saved\. Choose again\./)).toBeInTheDocument()
    await waitFor(() => {
      expect(first.matches(':disabled') || first.getAttribute('aria-disabled') === 'true').toBe(false)
      expect(second.matches(':disabled') || second.getAttribute('aria-disabled') === 'true').toBe(false)
      expect(first).toBeChecked()
      expect(second).not.toBeChecked()
    })
    expect(savedTask.approved_logins?.map((login) => login.reference)).toEqual([LOGIN_A])
    await waitFor(() => expect(api.listLogins.mock.calls.length).toBeGreaterThanOrEqual(2))
    expect(updateTask).toHaveBeenCalledTimes(1)
  })

  it('says the agent has no logins here when the list is empty', async () => {
    renderPanel(makeTask())
    expect(await screen.findByText(/This agent has no website logins here\./)).toBeInTheDocument()
  })

  it('while the list loads the field shows its loading state, not the empty line', async () => {
    api.listLogins.mockReturnValue(new Promise(() => {})) // never settles
    renderPanel(makeTask())
    // The field is rendered (explaining line) and shows a loading affordance
    // as in the "Private secrets" list (aria-busy or a status region) — not
    // the "no logins" line, which would mean an empty list was loaded.
    expect(await screen.findByText('With Auto off, the task may use these logins without asking.')).toBeInTheDocument()
    expect(document.querySelector('[aria-busy="true"], [role="status"]')).not.toBeNull()
    expect(screen.queryByText(/This agent has no website logins here\./)).not.toBeInTheDocument()
  })

  it('a refresh that fails keeps the known rows and says the list may be out of date', async () => {
    const client = makeClient()
    api.listLogins.mockResolvedValueOnce([loginEntry({})])
    const view = render(
      <QueryClientProvider client={client}>
        <TaskDetailPanel task={makeTask()} onClose={vi.fn()} />
      </QueryClientProvider>,
    )
    const group = await loginGroup()
    expect(boxByName(group, 'Main account')).toBeInTheDocument()
    api.listLogins.mockRejectedValueOnce(new ApiError(503, 'store locked'))
    await client.refetchQueries()
    expect(await screen.findByText(/may be out of date/i)).toBeInTheDocument()
    // The known row is still shown (as in "Private secrets").
    expect(boxByName(group, 'Main account')).toBeInTheDocument()
    view.unmount()
  })

  it('changing the agent here clears the ticks and shows the choose-again line', async () => {
    api.listLogins.mockResolvedValue([
      loginEntry({}),
      loginEntry({ reference: LOGIN_B, label: 'Jim account', username: 'jim@example.com', owner: { workspace_id: 'ws-test', agent_id: 'agent-2' } }),
    ])
    renderPanel(makeTask({ approved_logins: [{ reference: LOGIN_A, site: 'https://shop.example', label: 'Main account', approved_at: '2026-12-25T17:00:00Z', valid: true }] }))
    const group = await loginGroup()
    await waitFor(() => expect(boxByName(group, 'Main account')).toBeChecked())
    await selectAgent('Jim')
    // Approvals belong to the agent: the ticks are gone.
    expect(await screen.findByText(/Approvals belong to the agent\. Choose again\./)).toBeInTheDocument()
    const reloaded = await loginGroup()
    expect(boxByName(reloaded, 'Jim account')).not.toBeChecked()
    const change = vi.mocked(updateTask).mock.calls.at(-1)?.[1] as Record<string, unknown> | undefined
    expect(change?.agent_id).toBe('agent-2')
  })

  it('after a refused save the reloaded list shows only the new login unticked, and the next save sends only it (S-051.12)', async () => {
    // The login is replaced while the field is open: the first list still
    // shows it as current (the screen cannot know), the save is refused, and
    // the RELOADED list shows the new login. The task starts with NO
    // approvals — the tick is a new approval that the refusal rejects, never
    // an existing one going invalid.
    api.listLogins
      .mockResolvedValueOnce([loginEntry({})])
      .mockResolvedValue([loginEntry({ reference: LOGIN_B, version: 2, label: 'Main account', username: 'mia@example.com' })])
    vi.mocked(updateTask).mockReset()
      .mockRejectedValueOnce(new ApiError(400, 'The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again.'))
      .mockResolvedValue({} as never)
    renderPanel(makeTask())
    const group = await loginGroup()
    fireEvent.click(boxByName(group, 'Main account'))
    await waitFor(() => expect(screen.getByText(/Choose again\./)).toBeInTheDocument())
    // The list is reloaded after the refusal: only the new login, unticked.
    const reloaded = await loginGroup()
    const box = boxByName(reloaded, 'Main account')
    expect(box).not.toBeChecked()
    // The next save sends only the new reference, never the old one.
    fireEvent.click(box)
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2))
    const second = vi.mocked(updateTask).mock.calls[1][1] as Record<string, unknown>
    expect(second.approved_login_references).toEqual([LOGIN_B])
    expect(second.approved_login_references).not.toContain(LOGIN_A)
  })
})
