import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { AcceptanceCriterion, SecretNameEntry, Task, TaskApprovedLogin, TaskUpdateRequest } from '@/lib/api/generated/openapi-types'
import { createTask, listSecrets, updateTask } from '@/lib/api'
import { WorkflowTaskDetailPanel } from '@/components/workspaces/TaskDetailPanel'
import { useAuthStore } from '@/store/auth'
import { useUiStore } from '@/store/ui'
import { CalendarEventSlideOver } from './CalendarEventSlideOver'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: vi.fn().mockResolvedValue([{ id: 'agent-a', name: 'Agent A' }, { id: 'agent-b', name: 'Agent B' }]),
  fetchWorkspaceDelegation: vi.fn().mockRejectedValue(new Error('Team list unavailable')),
  fetchPlans: vi.fn().mockResolvedValue([]),
  fetchTasks: vi.fn().mockResolvedValue([]),
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
  fetchSubtasks: vi.fn().mockResolvedValue([]),
  fetchTaskEvidence: vi.fn().mockResolvedValue([]),
  fetchTaskVerdicts: vi.fn().mockResolvedValue([]),
  fetchTaskRuns: vi.fn().mockResolvedValue([]),
  listSecrets: vi.fn(),
  createTask: vi.fn(),
  updateTask: vi.fn(),
}))
vi.mock('@/lib/calendar/useOccurrences', () => ({ useOccurrences: () => ({ data: [], isError: false }) }))
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn(), Link: ({ children }: { children: React.ReactNode }) => children }))

const PATCH_ONLY_START = new Date(2026, 6, 20, 9)
const PATCH_ONLY_NOW = new Date(2026, 6, 27, 8)
const PATCH_ONLY_TASK_ID = 'task-calendar'
const PATCH_ONLY_WORKSPACE_ID = 'workspace-calendar'
const PATCH_ONLY_TITLE = 'Order report'
const PATCH_ONLY_PROMPT = 'Check open orders.'
const PATCH_ONLY_CHANGED_TITLE = 'Open orders report'
const PATCH_ONLY_LOGIN_A = 'store-a.v1'
const PATCH_ONLY_LOGIN_B = 'store-b.v1'
const PATCH_ONLY_SITE = 'https://store.example'
const PATCH_ONLY_AUTHOR = { kind: 'user', id: 'account' } as const
const PATCH_ONLY_CRITERIA_LABEL = /what must be true when this is done\?/i
const PATCH_ONLY_DOD_LABEL = /definition of done item/i

function patchOnlyCriterion(text: string): AcceptanceCriterion {
  return { kind: 'prose', judgment: 'boolean', text, status: 'pending', author: PATCH_ONLY_AUTHOR }
}

const PATCH_ONLY_CRITERION = patchOnlyCriterion('List all open orders.')
const PATCH_ONLY_DOD = patchOnlyCriterion('Save the report in the workspace.')

function patchOnlyTask(overrides: Partial<Task> = {}): Task {
  return {
    id: PATCH_ONLY_TASK_ID, title: PATCH_ONLY_TITLE, prompt: PATCH_ONLY_PROMPT,
    workspace_id: PATCH_ONLY_WORKSPACE_ID, action: 'llm', status: 'next',
    owner: 'account', created_by: 'account', created_at: PATCH_ONLY_START.toISOString(), updated_at: PATCH_ONLY_START.toISOString(),
    priority: 3, surface: 'user', agent_id: 'agent-a', run_isolated: true, goal_max_rounds: 20,
    criteria: [PATCH_ONLY_CRITERION], dod: [PATCH_ONLY_DOD],
    trigger: { type: 'recurring', config: { rrule: 'FREQ=DAILY;INTERVAL=1', dtstart_ms: PATCH_ONLY_START.getTime(), tz: 'UTC' } },
    ...overrides,
  }
}

function patchOnlyLogin(reference: string, agentId: string): SecretNameEntry {
  return {
    reference, kind: 'website_login', version: 1, consumers: [], state: 'selected',
    site: PATCH_ONLY_SITE, label: 'Store', recipient: { kind: 'website_login', lines: [PATCH_ONLY_SITE] },
    owner: { workspace_id: PATCH_ONLY_WORKSPACE_ID, agent_id: agentId },
  }
}

function patchOnlyApproval(reference: string): TaskApprovedLogin {
  return { reference, site: PATCH_ONLY_SITE, label: 'Store', approved_at: PATCH_ONLY_START.toISOString(), valid: true }
}

function patchOnlyRender(task: Task | null, taskPanelFirst = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const closed = vi.fn()
  const taskPanelClosed = vi.fn()
  const panels = (current: Task | null, open: boolean, taskPanel = false, initialDate = PATCH_ONLY_START) => (
    <QueryClientProvider client={client}>
      {taskPanel && <WorkflowTaskDetailPanel task={current} onClose={taskPanelClosed} />}
      <CalendarEventSlideOver
        open={open}
        onOpenChange={closed}
        task={current}
        workspaceId={PATCH_ONLY_WORKSPACE_ID}
        initialDate={initialDate}
      />
    </QueryClientProvider>
  )
  const view = render(panels(task, !taskPanelFirst, taskPanelFirst))
  return { closed, taskPanelClosed, show: (current: Task | null, open = true, initialDate = PATCH_ONLY_START) => view.rerender(panels(current, open, false, initialDate)) }
}

async function patchOnlySelect(name: string, optionName: string) {
  const trigger = screen.getByRole('combobox', { name })
  await waitFor(() => expect(trigger).toBeEnabled())
  fireEvent.click(trigger)
  const option = await screen.findByRole('option', { name: optionName })
  fireEvent.pointerDown(option, { pointerId: 1, button: 0 })
  fireEvent.click(option)
}

function patchOnlyText(name: RegExp, value: string) {
  fireEvent.change(screen.getByLabelText(name), { target: { value } })
}

function patchOnlyAddCriterion(label: RegExp, text: string) {
  patchOnlyText(label, text)
  fireEvent.click(within(screen.getByLabelText(label).parentElement!).getByRole('button', { name: /add criterion/i }))
}

function patchOnlySave() {
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
}

async function patchOnlyExpected(body: TaskUpdateRequest) {
  await waitFor(() => expect(vi.mocked(updateTask).mock.calls).toStrictEqual([[PATCH_ONLY_TASK_ID, body]]))
}

beforeAll(() => {
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.scrollIntoView ??= () => {}
  window.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} }
})

beforeEach(() => {
  useAuthStore.setState({ username: PATCH_ONLY_AUTHOR.id })
  useUiStore.setState({ toasts: [] })
  vi.mocked(createTask).mockReset().mockResolvedValue(patchOnlyTask())
  vi.mocked(updateTask).mockReset().mockResolvedValue(patchOnlyTask())
  vi.mocked(listSecrets).mockReset().mockResolvedValue([])
})

afterEach(() => { vi.useRealTimers() })

describe('CalendarEventSlideOver changed-only saves', () => {
  it('keeps the task-panel assignee and the calendar title when the calendar opened on stale data', async () => {
    const stale = patchOnlyTask()
    const persisted = { agent_id: 'agent-a', title: PATCH_ONLY_TITLE }
    let releaseAssignee = () => {}
    const heldAssignee = new Promise<void>((resolve) => { releaseAssignee = resolve })
    vi.mocked(updateTask).mockImplementation(async (_id, body) => {
      if (body.agent_id === 'agent-b') await heldAssignee
      if (body.agent_id !== undefined) persisted.agent_id = body.agent_id
      if (body.title !== undefined) persisted.title = body.title
      return patchOnlyTask(persisted)
    })

    const view = patchOnlyRender(stale, true)
    await patchOnlySelect('Agent', 'Agent B')
    await patchOnlyExpected({ agent_id: 'agent-b' })
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(view.taskPanelClosed).toHaveBeenCalledTimes(1)
    view.show(stale)
    expect(screen.getByRole('combobox', { name: 'Agent' })).toHaveTextContent('Agent A')
    expect(persisted).toStrictEqual({ agent_id: 'agent-a', title: PATCH_ONLY_TITLE })
    await act(async () => releaseAssignee())
    await waitFor(() => expect(persisted).toStrictEqual({ agent_id: 'agent-b', title: PATCH_ONLY_TITLE }))

    patchOnlyText(/title/i, PATCH_ONLY_CHANGED_TITLE)
    patchOnlySave()
    await waitFor(() => expect(view.closed).toHaveBeenCalledExactlyOnceWith(false))
    expect(persisted).toStrictEqual({ agent_id: 'agent-b', title: PATCH_ONLY_CHANGED_TITLE })
    expect(vi.mocked(updateTask).mock.calls).toStrictEqual([
      [PATCH_ONLY_TASK_ID, { agent_id: 'agent-b' }],
      [PATCH_ONLY_TASK_ID, { title: PATCH_ONLY_CHANGED_TITLE }],
    ])
  })

  it('does not turn a task refresh into edits or lose an in-progress title', async () => {
    vi.mocked(listSecrets).mockResolvedValue([patchOnlyLogin(PATCH_ONLY_LOGIN_B, 'agent-b')])
    const view = patchOnlyRender(patchOnlyTask())
    patchOnlyText(/title/i, PATCH_ONLY_CHANGED_TITLE)
    view.show(patchOnlyTask({
      agent_id: 'agent-b', prompt: 'Check the latest orders.', approved_logins: [patchOnlyApproval(PATCH_ONLY_LOGIN_B)],
      trigger: { type: 'recurring', config: { rrule: 'FREQ=HOURLY', dtstart_ms: PATCH_ONLY_NOW.getTime(), tz: 'UTC' } },
    }), true, new Date(PATCH_ONLY_START.getTime()))
    expect(screen.getByLabelText(/title/i)).toHaveValue(PATCH_ONLY_CHANGED_TITLE)
    patchOnlySave()
    await patchOnlyExpected({ title: PATCH_ONLY_CHANGED_TITLE })
  })

  it('sends only the agent when reassigned without ticking any new website login', async () => {
    vi.mocked(listSecrets).mockResolvedValue([patchOnlyLogin(PATCH_ONLY_LOGIN_A, 'agent-a'), patchOnlyLogin(PATCH_ONLY_LOGIN_B, 'agent-b')])
    patchOnlyRender(patchOnlyTask({ approved_logins: [patchOnlyApproval(PATCH_ONLY_LOGIN_A)] }))
    expect(await screen.findByRole('checkbox', { name: /store\.example/i })).toBeChecked()
    await patchOnlySelect('Agent', 'Agent B')
    expect(screen.getByRole('checkbox', { name: /store\.example/i })).not.toBeChecked()
    patchOnlySave()
    await patchOnlyExpected({ agent_id: 'agent-b' })
  })

  it('sends only the changed instruction', async () => {
    patchOnlyRender(patchOnlyTask())
    patchOnlyText(/instruction/i, 'Check orders and returns.')
    patchOnlySave()
    await patchOnlyExpected({ prompt: 'Check orders and returns.' })
  })

  it('sends only changed acceptance criteria when there is a goal record', async () => {
    patchOnlyRender(patchOnlyTask())
    const text = 'Count the open orders.'
    patchOnlyAddCriterion(PATCH_ONLY_CRITERIA_LABEL, text)
    patchOnlySave()
    await patchOnlyExpected({ criteria: [PATCH_ONLY_CRITERION, patchOnlyCriterion(text)] })
  })

  it('sends only the changed Definition of Done when there is a goal record', async () => {
    patchOnlyRender(patchOnlyTask())
    const text = 'Include the reporting period.'
    patchOnlyAddCriterion(PATCH_ONLY_DOD_LABEL, text)
    patchOnlySave()
    await patchOnlyExpected({ dod: [PATCH_ONLY_DOD, patchOnlyCriterion(text)] })
  })

  it('sends both lists when adding a Definition of Done to a task without a goal record', async () => {
    const legacy = patchOnlyTask({ goal_max_rounds: undefined, dod: undefined })
    const view = patchOnlyRender(legacy)
    patchOnlyAddCriterion(PATCH_ONLY_DOD_LABEL, PATCH_ONLY_DOD.text)
    const latest = patchOnlyCriterion('List all open and overdue orders.')
    view.show({ ...legacy, criteria: [latest] })
    patchOnlySave()
    await patchOnlyExpected({ criteria: [latest], dod: [PATCH_ONLY_DOD] })
  })

  it('sends only the run mode, including an explicit false', async () => {
    patchOnlyRender(patchOnlyTask())
    fireEvent.click(screen.getByRole('checkbox', { name: /run isolated/i }))
    patchOnlySave()
    await patchOnlyExpected({ run_isolated: false })
  })

  it('sends only the changed website login approval', async () => {
    vi.mocked(listSecrets).mockResolvedValue([patchOnlyLogin(PATCH_ONLY_LOGIN_A, 'agent-a')])
    patchOnlyRender(patchOnlyTask())
    fireEvent.click(await screen.findByRole('checkbox', { name: /store\.example/i }))
    patchOnlySave()
    await patchOnlyExpected({ approved_login_references: [PATCH_ONLY_LOGIN_A] })
  })

  it('sends the changed start time with the original repeat and time zone', async () => {
    patchOnlyRender(patchOnlyTask())
    fireEvent.click(screen.getByRole('button', { name: 'Date and time' }))
    await patchOnlySelect('Hour', '14')
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    patchOnlySave()
    await patchOnlyExpected({ trigger: { type: 'recurring', config: {
      rrule: 'FREQ=DAILY', dtstart_ms: new Date(2026, 6, 20, 14).getTime(), tz: 'UTC',
    } } })
  })

  it('sends the changed repeat rule anchored at save time in the original time zone', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(PATCH_ONLY_NOW)
    patchOnlyRender(patchOnlyTask())
    await patchOnlySelect('Repeat', 'Every weekday')
    patchOnlySave()
    await patchOnlyExpected({ trigger: { type: 'recurring', config: {
      rrule: 'FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR', dtstart_ms: PATCH_ONLY_NOW.getTime(), tz: 'UTC',
    } } })
  })

  it('omits a repeat rule and start time rebuilt with equivalent values', async () => {
    patchOnlyRender(patchOnlyTask())
    fireEvent.click(screen.getByRole('button', { name: 'Date and time' }))
    await patchOnlySelect('Hour', '14')
    await patchOnlySelect('Hour', '09')
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    await patchOnlySelect('Repeat', 'Every weekday')
    await patchOnlySelect('Repeat', 'Daily')
    patchOnlyText(/title/i, PATCH_ONLY_CHANGED_TITLE)
    patchOnlySave()
    await patchOnlyExpected({ title: PATCH_ONLY_CHANGED_TITLE })
  })

  it('closes without a request or success message when the draft is unchanged', async () => {
    const view = patchOnlyRender(patchOnlyTask())
    patchOnlySave()
    await waitFor(() => expect(view.closed).toHaveBeenCalledExactlyOnceWith(false))
    expect(vi.mocked(updateTask).mock.calls).toStrictEqual([])
    expect(useUiStore.getState().toasts).toStrictEqual([])
  })

  it('omits fields changed and restored before saving a different field', async () => {
    patchOnlyRender(patchOnlyTask())
    patchOnlyText(/title/i, 'Temporary title')
    patchOnlyText(/title/i, PATCH_ONLY_TITLE)
    await patchOnlySelect('Agent', 'Agent B')
    await patchOnlySelect('Agent', 'Agent A')
    const runMode = screen.getByRole('checkbox', { name: /run isolated/i })
    fireEvent.click(runMode)
    fireEvent.click(runMode)
    patchOnlyAddCriterion(PATCH_ONLY_CRITERIA_LABEL, 'Temporary criterion.')
    fireEvent.click(screen.getByRole('button', { name: /remove criterion temporary criterion/i }))
    patchOnlyText(/instruction/i, 'Count returns.')
    patchOnlySave()
    await patchOnlyExpected({ prompt: 'Count returns.' })
  })

  it('compares a second save with the task shown on the second open', async () => {
    const original = patchOnlyTask()
    const view = patchOnlyRender(original)
    patchOnlyText(/title/i, PATCH_ONLY_CHANGED_TITLE)
    patchOnlySave()
    await waitFor(() => expect(view.closed).toHaveBeenCalledExactlyOnceWith(false))
    const saved = patchOnlyTask({ title: PATCH_ONLY_CHANGED_TITLE })
    view.show(saved, false)
    view.show(saved)
    expect(screen.getByLabelText(/title/i)).toHaveValue(PATCH_ONLY_CHANGED_TITLE)
    patchOnlyText(/instruction/i, 'Count returns.')
    expect(await screen.findByRole('button', { name: 'Save' })).toBeEnabled()
    patchOnlySave()
    await waitFor(() => expect(view.closed.mock.calls).toStrictEqual([[false], [false]]))
    expect(vi.mocked(updateTask).mock.calls).toStrictEqual([
      [PATCH_ONLY_TASK_ID, { title: PATCH_ONLY_CHANGED_TITLE }],
      [PATCH_ONLY_TASK_ID, { prompt: 'Count returns.' }],
    ])
  })

  it('keeps the complete create request for a new entry', async () => {
    patchOnlyRender(null)
    patchOnlyText(/title/i, PATCH_ONLY_TITLE)
    await patchOnlySelect('Agent', 'Agent A')
    patchOnlyText(/instruction/i, PATCH_ONLY_PROMPT)
    patchOnlyAddCriterion(PATCH_ONLY_CRITERIA_LABEL, PATCH_ONLY_CRITERION.text)
    patchOnlyAddCriterion(PATCH_ONLY_DOD_LABEL, PATCH_ONLY_DOD.text)
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(vi.mocked(createTask).mock.calls).toStrictEqual([[
      { title: PATCH_ONLY_TITLE, agent_id: 'agent-a', prompt: PATCH_ONLY_PROMPT, criteria: [PATCH_ONLY_CRITERION], dod: [PATCH_ONLY_DOD],
        workspace_id: PATCH_ONLY_WORKSPACE_ID, action: 'llm', priority: 3, surface: 'user', run_isolated: false,
        ask_before_approval_steps: false,
        trigger: { type: 'once', config: { at_ms: PATCH_ONLY_START.getTime() } } },
    ]]))
    expect(vi.mocked(updateTask).mock.calls).toStrictEqual([])
  })
})
