// #2305 specification: task ask-before-steps box in the new-task form, task
// panel and calendar entry. Expected words and behaviours come from the
// specification, not from the implementation.
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Task } from '@/lib/api'
import { CreateTaskSlideOver } from './CreateTaskSlideOver'
import { TaskDetailPanel } from './TaskDetailPanel'
import { CalendarEventSlideOver } from '@/components/calendar/CalendarEventSlideOver'

beforeAll(() => {
  if (!Element.prototype.hasPointerCapture) Element.prototype.hasPointerCapture = () => false
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {}
  if (!window.ResizeObserver) {
    window.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver
  }
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn(),
    fetchTasks: vi.fn(),
    fetchPlans: vi.fn(),
    fetchSubtasks: vi.fn(),
    fetchWorkspaces: vi.fn(),
    fetchTaskEvidence: vi.fn(),
    fetchTaskVerdicts: vi.fn(),
    fetchTaskRuns: vi.fn(),
    fetchWorkspaceDelegation: vi.fn(),
    updateTask: vi.fn(),
    createTask: vi.fn(),
    listSecrets: vi.fn(),
    deleteTask: vi.fn(),
    setTaskTodos: vi.fn(),
    setTaskDependencies: vi.fn(),
    stopTaskGoalLoop: vi.fn(),
    runTaskNow: vi.fn(),
    isApiError: vi.fn(),
    tasksQueryKeys: actual.tasksQueryKeys,
    taskEvidenceQueryKeys: actual.taskEvidenceQueryKeys,
    taskVerdictsQueryKeys: actual.taskVerdictsQueryKeys,
    workspacesQueryKeys: actual.workspacesQueryKeys,
    plansQueryKeys: actual.plansQueryKeys,
    boardTasksQueryKeys: { list: () => ['tasks'] },
  }
})

vi.mock('@/lib/calendar/useOccurrences', () => ({
  useOccurrences: () => ({ data: [], isError: false, isLoading: false }),
}))

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

const mockAddToast = vi.fn()
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: ReturnType<typeof vi.fn> }) => unknown) => {
    const store = { addToast: mockAddToast }
    return selector ? selector(store) : store
  },
}))

import * as api from '@/lib/api'

const BOX_NAME = 'Ask me before steps that need approval'
const HELP_TEXT =
  'Off: the task runs by itself, even if Auto-approve is off, and waits only before it destroys something, for example deletes a task. On: it waits before every step that is set to Ask.'

function makeTask(overrides: Partial<Task> = {}): Task {
  const item = { kind: 'prose' as const, judgment: 'boolean' as const, text: 'Done', author: { kind: 'user' as const, id: 'alice' }, status: 'pending' as const }
  return {
    id: 'task-ask-1',
    title: 'Weekly report',
    action: 'llm',
    priority: 3,
    status: 'next',
    workspace_id: 'ws-1',
    surface: 'user',
    owner: 'alice',
    created_by: 'alice',
    created_at: '2026-06-20T10:00:00Z',
    updated_at: '2026-06-20T10:00:00Z',
    criteria: [item],
    dod: [item],
    ...overrides,
  }
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function renderCreate() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <CreateTaskSlideOver open onOpenChange={vi.fn()} workspaceId="ws-1" planId={null} />
    </QueryClientProvider>,
  )
}

function addCriterionLike(inputLabel: RegExp, text: string) {
  const input = screen.getByLabelText(inputLabel)
  fireEvent.change(input, { target: { value: text } })
  const draftPanel = input.parentElement as HTMLElement
  fireEvent.click(within(draftPanel).getByRole('button', { name: /add criterion/i }))
}

function fillCreateRequired() {
  fireEvent.change(screen.getByLabelText(/title/i), { target: { value: 'Ask task' } })
  fireEvent.change(screen.getByLabelText(/^goal/i), { target: { value: 'Do the thing well.' } })
  addCriterionLike(/what must be true when this is done\?/i, 'A criterion is satisfied.')
  addCriterionLike(/definition of done item/i, 'A DoD item is satisfied.')
}

async function selectCalendarAgent(name: string) {
  const trigger = screen.getByRole('combobox', { name: 'Agent' })
  await waitFor(() => expect(trigger).not.toBeDisabled())
  fireEvent.click(trigger)
  const option = await screen.findByRole('option', { name })
  fireEvent.pointerDown(option, { pointerId: 1, button: 0 })
  fireEvent.click(option)
}

async function fillCalendarCreateRequired() {
  fireEvent.change(screen.getByLabelText(/title/i), { target: { value: 'Ask event' } })
  await selectCalendarAgent('Mia')
  fireEvent.change(screen.getByLabelText(/instruction/i), { target: { value: 'Do the thing well.' } })
  addCriterionLike(/what must be true when this is done\?/i, 'A criterion is satisfied.')
  addCriterionLike(/definition of done item/i, 'A DoD item is satisfied.')
}

function renderPanel(task: Task) {
  return render(
    <QueryClientProvider client={makeClient()}>
      <TaskDetailPanel task={task} onClose={vi.fn()} />
    </QueryClientProvider>,
  )
}

const START = new Date(2026, 6, 20, 9, 0, 0)

function renderCalendar(task: Task | null, onOpenChange: (open: boolean) => void = vi.fn()) {
  return render(
    <QueryClientProvider client={makeClient()}>
      <CalendarEventSlideOver
        open
        onOpenChange={onOpenChange}
        workspaceId="ws-1"
        initialDate={START}
        selectedOccurrenceMs={null}
        selectedBucketDayRange={null}
        task={task}
      />
    </QueryClientProvider>,
  )
}

function calendarTask(askBefore?: boolean): Task {
  return makeTask({
    id: 'task-cal-1',
    agent_id: 'mia',
    prompt: 'Summarize.',
    approved_logins: [],
    ...(askBefore === undefined ? {} : { ask_before_approval_steps: askBefore }),
    trigger: {
      type: 'recurring',
      config: { rrule: 'FREQ=WEEKLY;BYDAY=MO;COUNT=10', dtstart_ms: START.getTime(), tz: 'Europe/Berlin' },
    } as never,
  })
}

beforeEach(() => {
  mockAddToast.mockReset()
  vi.mocked(api.fetchAgents).mockReset().mockResolvedValue([
    { figure: 'Omnipus', role: 'general', id: 'mia', name: 'Mia', type: 'core', locked: true, status: 'idle', soul: '' },
  ] as never)
  vi.mocked(api.fetchTasks).mockReset().mockResolvedValue([])
  vi.mocked(api.fetchPlans).mockReset().mockResolvedValue([])
  vi.mocked(api.fetchSubtasks).mockReset().mockResolvedValue([])
  vi.mocked(api.fetchWorkspaces).mockReset().mockResolvedValue([])
  vi.mocked(api.fetchTaskEvidence).mockReset().mockResolvedValue([])
  vi.mocked(api.fetchTaskVerdicts).mockReset().mockResolvedValue([])
  vi.mocked(api.fetchTaskRuns).mockReset().mockResolvedValue([])
  vi.mocked(api.fetchWorkspaceDelegation).mockReset().mockResolvedValue(undefined as never)
  vi.mocked(api.updateTask).mockReset().mockResolvedValue({} as never)
  vi.mocked(api.createTask).mockReset().mockResolvedValue(makeTask({ id: 'created-task', status: 'inbox' }) as never)
  vi.mocked(api.listSecrets).mockReset().mockResolvedValue([])
  vi.mocked(api.deleteTask).mockReset().mockResolvedValue(undefined)
  vi.mocked(api.setTaskTodos).mockReset().mockResolvedValue({} as never)
  vi.mocked(api.setTaskDependencies).mockReset().mockResolvedValue({} as never)
  vi.mocked(api.stopTaskGoalLoop).mockReset().mockResolvedValue({} as never)
  vi.mocked(api.runTaskNow).mockReset().mockResolvedValue(undefined as never)
  vi.mocked(api.isApiError).mockReset().mockReturnValue(false)
})


describe('#2305 ask-before-steps rows', () => {
  it('CreateTaskSlideOver shows the box, its label and its exact help text', async () => {
    renderCreate()
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(box).not.toBeChecked()
    const helpId = box.getAttribute('aria-describedby')
    expect(helpId).toBeTruthy()
    const help = document.getElementById(helpId!)
    expect(help).not.toBeNull()
    expect(help?.textContent?.replace(/\s+/g, ' ').trim()).toBe(HELP_TEXT)
  })

  it('CreateTaskSlideOver sends ask_before_approval_steps only when the box is on', async () => {
    renderCreate()
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(box).not.toBeChecked()
    fillCreateRequired()
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))
    await waitFor(() => expect(api.createTask).toHaveBeenCalledTimes(1))
    const offBody = vi.mocked(api.createTask).mock.calls[0][0] as unknown as Record<string, unknown>
    expect(Object.prototype.hasOwnProperty.call(offBody, 'ask_before_approval_steps')).toBe(false)
  })

  it('CreateTaskSlideOver sends ask_before_approval_steps true when the box is on', async () => {
    renderCreate()
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    fireEvent.click(box)
    expect(box).toBeChecked()
    fillCreateRequired()
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))
    await waitFor(() => expect(api.createTask).toHaveBeenCalledTimes(1))
    const onBody = vi.mocked(api.createTask).mock.calls[0][0] as unknown as Record<string, unknown>
    expect(onBody.ask_before_approval_steps).toBe(true)
  })

  it('TaskDetailPanel saves the box click and locks the box while the save runs', async () => {
    let resolveSave!: (value: unknown) => void
    const save = new Promise((resolve) => { resolveSave = resolve })
    vi.mocked(api.updateTask).mockReturnValueOnce(save as never)
    renderPanel(makeTask())
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(box).not.toBeChecked()
    fireEvent.click(box)
    expect(box).toBeChecked()
    // React Query starts the request after the click; keep its response held until the lock is checked.
    await waitFor(() => expect(api.updateTask).toHaveBeenCalledExactlyOnceWith('task-ask-1', { ask_before_approval_steps: true }))
    expect(
      box.hasAttribute('disabled'),
      'TaskDetailPanel td-ask-before-steps must be locked while the save runs',
    ).toBe(true)
    expect(box).toBeDisabled()
    await act(async () => { resolveSave({}) })
    await waitFor(() => expect(box).not.toBeDisabled())
    expect(box).toBeChecked()
  })

  it('TaskDetailPanel refused save restores the saved value, says why, and returns keyboard focus to the box', async () => {
    let rejectSave!: (reason: Error) => void
    const save = new Promise((_resolve, reject) => { rejectSave = reject })
    vi.mocked(api.updateTask).mockReturnValueOnce(save as never)
    renderPanel(makeTask())
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    box.focus()
    expect(
      document.activeElement,
      'TaskDetailPanel td-ask-before-steps must take keyboard focus before the save',
    ).toBe(box)
    fireEvent.click(box)
    expect(box).toBeChecked()
    expect(
      box.hasAttribute('disabled'),
      'TaskDetailPanel td-ask-before-steps must be locked while the save runs',
    ).toBe(true)
    // A browser removes focus from a control that becomes disabled.
    box.blur()
    expect(document.activeElement).toBe(document.body)
    await act(async () => { rejectSave(new Error('The disk is full.')) })
    await waitFor(() =>
      expect(
        box.hasAttribute('disabled'),
        'TaskDetailPanel td-ask-before-steps must be enabled again after a refused save',
      ).toBe(false)
    )
    expect(
      box.getAttribute('aria-checked'),
      'TaskDetailPanel td-ask-before-steps must go back to the stored false after a refused save',
    ).toBe('false')
    expect(box).not.toBeChecked()
    const alert = await screen.findByRole('alert')
    expect(
      alert.textContent ?? '',
      'TaskDetailPanel save error must say why the save was refused',
    ).toContain('The disk is full.')
    expect(
      document.activeElement,
      'TaskDetailPanel td-ask-before-steps must have keyboard focus after a refused save',
    ).toBe(box)
    expect(box).toHaveFocus()
    fireEvent.click(box)
    expect(
      box.getAttribute('aria-checked'),
      'TaskDetailPanel td-ask-before-steps second click after a refused save must tick the box again',
    ).toBe('true')
    await waitFor(() => expect(api.updateTask).toHaveBeenCalledTimes(2))
    const retry = vi.mocked(api.updateTask).mock.calls[1]?.[1] as unknown as Record<string, unknown>
    expect(
      retry.ask_before_approval_steps,
      'TaskDetailPanel td-ask-before-steps second click after a refused save must send true again',
    ).toBe(true)
  })

})

describe('#2305 ask-before-steps calendar and task updates', () => {
  it('CalendarEventSlideOver closes without a write when nothing changed', async () => {
    const onOpenChange = vi.fn()
    renderCalendar(calendarTask(true), onOpenChange)
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(box).toBeChecked()
    const saveButton = screen.getByRole('button', { name: /^save$/i })
    expect(saveButton).toBeEnabled()
    expect(onOpenChange).not.toHaveBeenCalled()
    await act(async () => { fireEvent.click(saveButton) })
    expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(false)
    expect(api.updateTask).not.toHaveBeenCalled()
    expect(api.createTask).not.toHaveBeenCalled()
  })

  it('CalendarEventSlideOver saves only the new title when the box is unchanged', async () => {
    const onOpenChange = vi.fn()
    renderCalendar(calendarTask(true), onOpenChange)
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(box).toBeChecked()
    const title = 'Revised weekly report'
    fireEvent.change(screen.getByLabelText(/title/i), { target: { value: title } })
    expect(box).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(false))
    expect(vi.mocked(api.updateTask).mock.calls).toStrictEqual([['task-cal-1', { title }]])
    expect(api.createTask).not.toHaveBeenCalled()
  })

  it('CalendarEventSlideOver sends ask_before_approval_steps true when ticked before saving', async () => {
    renderCalendar(calendarTask(false))
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(box).not.toBeChecked()
    fireEvent.click(box)
    expect(box).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    await waitFor(() => expect(vi.mocked(api.updateTask).mock.calls).toStrictEqual([
      ['task-cal-1', { ask_before_approval_steps: true }],
    ]))
  })

  it('TaskDetailPanel sends ask_before_approval_steps false when the box is ticked off', async () => {
    renderPanel(makeTask({ ask_before_approval_steps: true }))
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(
      box.getAttribute('aria-checked'),
      'TaskDetailPanel td-ask-before-steps must start ticked when the task asks before steps',
    ).toBe('true')
    fireEvent.click(box)
    expect(
      box.getAttribute('aria-checked'),
      'TaskDetailPanel td-ask-before-steps must show unticked at once after the click',
    ).toBe('false')
    await waitFor(() => expect(api.updateTask).toHaveBeenCalledTimes(1))
    const sent = vi.mocked(api.updateTask).mock.calls[0][1] as unknown as Record<string, unknown>
    expect(
      sent.ask_before_approval_steps,
      'TaskDetailPanel td-ask-before-steps must send ask_before_approval_steps false when ticked off',
    ).toBe(false)
  })

  it('CalendarEventSlideOver sends ask_before_approval_steps false when the box is ticked off', async () => {
    renderCalendar(calendarTask(true))
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(
      box.getAttribute('aria-checked'),
      'Calendar ces-ask-before-steps must start ticked when the stored task asks before steps',
    ).toBe('true')
    fireEvent.click(box)
    expect(
      box.getAttribute('aria-checked'),
      'Calendar ces-ask-before-steps must show unticked at once after the click',
    ).toBe('false')
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    await waitFor(() => expect(
      vi.mocked(api.updateTask).mock.calls,
      'Calendar ces-ask-before-steps must send ask_before_approval_steps false when ticked off',
    ).toStrictEqual([['task-cal-1', { ask_before_approval_steps: false }]]))
  })

  it('CalendarEventSlideOver new entry with the box sends ask_before_approval_steps true', async () => {
    renderCalendar(null)
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(
      box.getAttribute('aria-checked'),
      'Calendar new entry ces-ask-before-steps must start unticked',
    ).toBe('false')
    fireEvent.click(box)
    expect(
      box.getAttribute('aria-checked'),
      'Calendar new entry ces-ask-before-steps must show ticked at once after the click',
    ).toBe('true')
    await fillCalendarCreateRequired()
    const createButton = screen.getByRole('button', { name: /^create$/i })
    await waitFor(() => expect(createButton).not.toBeDisabled())
    fireEvent.click(createButton)
    await waitFor(() => expect(api.createTask).toHaveBeenCalledTimes(1))
    const sent = vi.mocked(api.createTask).mock.calls[0][0] as unknown as Record<string, unknown>
    expect(
      sent.ask_before_approval_steps,
      'Calendar new entry ces-ask-before-steps must send ask_before_approval_steps true',
    ).toBe(true)
  })

})

describe('#2305 ask-before-steps save recovery', () => {
  it('CalendarEventSlideOver refused save keeps the error line and the ticked box, and a second Save sends true again', async () => {
    let rejectSave!: (reason: Error) => void
    const save = new Promise((_resolve, reject) => { rejectSave = reject })
    vi.mocked(api.updateTask).mockReturnValueOnce(save as never)
    renderCalendar(calendarTask(false))
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    expect(
      box.getAttribute('aria-checked'),
      'Calendar ces-ask-before-steps must start unticked for a task stored unticked',
    ).toBe('false')
    fireEvent.click(box)
    expect(
      box.getAttribute('aria-checked'),
      'Calendar ces-ask-before-steps must show ticked at once after the click',
    ).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    await waitFor(() => expect(api.updateTask).toHaveBeenCalledTimes(1))
    const first = vi.mocked(api.updateTask).mock.calls[0][1] as unknown as Record<string, unknown>
    expect(
      first.ask_before_approval_steps,
      'Calendar ces-ask-before-steps must send ask_before_approval_steps true on the first save',
    ).toBe(true)
    await waitFor(() =>
      expect(
        box.hasAttribute('disabled'),
        'Calendar ces-ask-before-steps must be locked while the Save runs',
      ).toBe(true)
    )
    await act(async () => { rejectSave(new Error('The disk is full.')) })
    await waitFor(() => {
      const errorLine = document.getElementById('ces-save-error')
      expect(
        errorLine?.textContent ?? '',
        'Calendar ces-save-error must show the existing error line after a refused save',
      ).toContain('The disk is full.')
    })
    expect(
      document.getElementById('ces-save-error')?.getAttribute('role'),
      'Calendar ces-save-error must keep the alert role after a refused save',
    ).toBe('alert')
    await waitFor(() =>
      expect(
        box.hasAttribute('disabled'),
        'Calendar ces-ask-before-steps must be enabled again after a refused save',
      ).toBe(false)
    )
    expect(
      box.getAttribute('aria-checked'),
      'Calendar ces-ask-before-steps must stay ticked after a refused save',
    ).toBe('true')
    expect(box).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    await waitFor(() => expect(api.updateTask).toHaveBeenCalledTimes(2))
    const second = vi.mocked(api.updateTask).mock.calls[1]?.[1] as unknown as Record<string, unknown>
    expect(
      second.ask_before_approval_steps,
      'Calendar ces-ask-before-steps second Save without another click must send true again',
    ).toBe(true)
  })

})

describe('#2305 ask-before-steps keyboard and help', () => {
  it('TaskDetailPanel space key switches the ask-before-steps box', async () => {
    const user = userEvent.setup()
    renderPanel(makeTask())
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    box.focus()
    expect(
      document.activeElement,
      'TaskDetailPanel td-ask-before-steps must take keyboard focus before the space key',
    ).toBe(box)
    await user.keyboard(' ')
    await waitFor(() =>
      expect(
        box.getAttribute('aria-checked'),
        'the space key must switch td-ask-before-steps',
      ).toBe('true')
    )
    await waitFor(() => expect(api.updateTask).toHaveBeenCalledTimes(1))
    const sent = vi.mocked(api.updateTask).mock.calls[0][1] as unknown as Record<string, unknown>
    expect(
      sent.ask_before_approval_steps,
      'the space key must save ask_before_approval_steps true from td-ask-before-steps',
    ).toBe(true)
  })

  it('TaskDetailPanel shows the exact help text for the box', async () => {
    renderPanel(makeTask())
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    const helpId = box.getAttribute('aria-describedby')
    expect(helpId, 'TaskDetailPanel td-ask-before-steps must point at its help text').toBeTruthy()
    const help = document.getElementById(helpId!)
    expect(help, 'TaskDetailPanel td-ask-before-steps help element must exist').not.toBeNull()
    expect(
      help?.textContent?.replace(/\s+/g, ' ').trim(),
      'TaskDetailPanel td-ask-before-steps help text must match the section 7 wording',
    ).toBe(HELP_TEXT)
  })

  it('CalendarEventSlideOver shows the exact help text for the box', async () => {
    renderCalendar(calendarTask())
    const box = await screen.findByRole('checkbox', { name: new RegExp(`^${BOX_NAME}$`, 'i') })
    const helpId = box.getAttribute('aria-describedby')
    expect(helpId, 'Calendar ces-ask-before-steps must point at its help text').toBeTruthy()
    const help = document.getElementById(helpId!)
    expect(help, 'Calendar ces-ask-before-steps help element must exist').not.toBeNull()
    expect(
      help?.textContent?.replace(/\s+/g, ' ').trim(),
      'Calendar ces-ask-before-steps help text must match the section 7 wording',
    ).toBe(HELP_TEXT)
  })
})
