// CalendarEventSlideOver.websiteLogins.test.tsx — the "Website logins" field
// in the Calendar entry (spec browser-agent-parity #2306, Screens:
// "'Website logins' in the Calendar entry (and in the task panel), directly
// below 'Agent'"; FR-051).
//
// Oracle: the spec's state table and FR-051's wire rules —
//
//	Directly below "Agent"; explaining line `Logins this task may use
//	when it runs by itself.`
//	One tick box each: site, name, user name. Not ticked at first.
//	None: `This agent has no website logins here. Ask it in the chat to
//	sign in somewhere; it will ask you with a secure card.`
//	No agent chosen: `Choose an agent first.`
//	Save sends approved_login_references ONLY when ticks changed or were
//	lost by an agent change; a title-only save sends none; agent A→B→A
//	sends an empty list; a replaced login is never sent.
//	Any save error, also the FR-051 refusal: directly above the buttons,
//	entry stays open with all inputs; after a refusal the list is loaded
//	again.
//	valid: false → not ticked, can't be ticked, its line `No longer valid:
//	this login was replaced or deleted.`; the new login stands below it,
//	not ticked; a freshly loaded list that shows the login as current
//	decides.
//	Agent changed in the entry: all ticks gone; only if there were any,
//	`Approvals belong to the agent. Choose again.`, until the next tick.
//	Store unreadable: only the error with Retry, no "No longer valid".
//
// Boundary: the api doubles are mocks; the slide-over component is real.
// TaskApprovedLogin and SecretNameEntry (site/label, contract 311f219f4)
// carry the generated types.
import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { CalendarEventSlideOver } from './CalendarEventSlideOver'
import type { Task, TaskTrigger } from '@/lib/api'
import type { SecretNameEntry } from '@/lib/api/generated/openapi-types'
import { ApiError } from '@/lib/api-error'

beforeAll(() => {
  if (!Element.prototype.hasPointerCapture) {
    Element.prototype.hasPointerCapture = () => false
  }
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {}
  }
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
      { figure: 'Omnipus', role: 'general', id: 'mia', name: 'Mia', type: 'core', locked: true, status: 'idle', soul: '' },
      { figure: 'Omnipus', role: 'general', id: 'jim', name: 'Jim', type: 'core', locked: true, status: 'idle', soul: '' },
    ]),
    fetchWorkspaceDelegation: vi.fn(),
    createTask: vi.fn(),
    updateTask: vi.fn(),
    setTaskTodos: vi.fn().mockResolvedValue({}),
    fetchTaskRuns: vi.fn().mockResolvedValue([]),
    runTaskNow: vi.fn().mockResolvedValue(undefined),
    // The website logins of the chosen agent in this workspace (FR-051).
    listSecrets: api.listLogins,
    tasksQueryKeys: actual.tasksQueryKeys,
  }
})

import { updateTask, createTask, listSecrets } from '@/lib/api'

const mockUseOccurrences = vi.fn()
vi.mock('@/lib/calendar/useOccurrences', () => ({
  useOccurrences: (...args: unknown[]) => mockUseOccurrences(...args),
}))

const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => mockNavigate }))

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

const ANCHOR = new Date(2026, 6, 20, 9, 0, 0)

const TRIGGER: TaskTrigger = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO;COUNT=10', dtstart_ms: ANCHOR.getTime(), tz: 'Europe/Berlin' },
}

// The login list the entry loads for Mia in ws-1: the current login, a
// replaced one, and nothing for Jim.
function loginEntry(over: Partial<SecretNameEntry> = {}): SecretNameEntry {
  return {
    reference: 'shop_login_a1.v1', kind: 'website_login', version: 1,
    recipient: { kind: 'website_login', lines: ['https://shop.example', 'Office · Mia', 'Main account'] },
    owner: { workspace_id: 'ws-1', agent_id: 'mia' },
    username: 'mia@example.com',
    consumers: [], state: 'selected',
    site: 'https://shop.example', label: 'Main account',
    ...over,
  }
}

const LOGIN_A = 'shop_login_a1.v1'
const LOGIN_A_NEW = 'shop_login_a1.v2'

function seedLogins(rows: SecretNameEntry[]) {
  api.listLogins.mockReset().mockResolvedValue(rows)
}

function makeTask(overrides: Record<string, unknown> = {}): Task {
  return {
    id: 'task-1',
    title: 'Weekly report',
    action: 'llm',
    status: 'next',
    priority: 3,
    workspace_id: 'ws-1',
    owner: 'alice',
    created_by: 'alice',
    agent_id: 'mia',
    prompt: 'Summarize weekly progress.',
    created_at: '2026-06-01T00:00:00Z',
    updated_at: '2026-06-01T00:00:00Z',
    surface: 'user',
    criteria: [{ kind: 'prose', judgment: 'boolean', text: 'Existing criterion', author: { kind: 'user', id: 'alice' }, status: 'pending' }],
    dod: [{ kind: 'prose', judgment: 'boolean', text: 'Existing DoD item', author: { kind: 'user', id: 'alice' }, status: 'pending' }],
    trigger: TRIGGER,
    approved_logins: [],
    ...overrides,
  } as unknown as Task
}

function renderSlideOver(task: Task | null) {
  return render(
    <QueryClientProvider client={makeClient()}>
      <CalendarEventSlideOver
        open
        onOpenChange={vi.fn()}
        workspaceId="ws-1"
        task={task}
        initialDate={ANCHOR}
        selectedOccurrenceMs={null}
        selectedBucketDayRange={null}
      />
    </QueryClientProvider>,
  )
}

async function selectAgent(name: 'Jim' | 'Mia') {
  const trigger = await screen.findByRole('combobox', { name: 'Agent' })
  await waitFor(() => expect(trigger).not.toBeDisabled())
  fireEvent.click(trigger)
  const option = await screen.findByRole('option', { name })
  fireEvent.pointerDown(option, { pointerId: 1, button: 0 })
  fireEvent.click(option)
}

async function save(call = 0) {
  fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
  await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(call + 1))
  return vi.mocked(updateTask).mock.calls[call][1] as Record<string, unknown>
}

const FIELD_LABEL = 'Website logins'

// The tick boxes form a named group (spec Accessibility). The group is found
// by its EXACT heading — /website logins/i would also match the empty-state
// line "This agent has no website logins here.". Returns the group so every
// box query is scoped to the field.
async function loginGroup() {
  return screen.findByRole('group', { name: FIELD_LABEL })
}

// boxByName finds a tick box by the NAME the row shows the person (the
// login's label or user name) — the internal reference is never rendered.
function boxByName(group: HTMLElement, name: string) {
  const boxes = within(group).getAllByRole('checkbox')
  const hit = boxes.find((b) => {
    const row = b.closest('label') ?? b.parentElement
    return row?.textContent?.includes(name)
  })
  expect(hit, `a tick box named ${name} must be rendered`).toBeTruthy()
  return hit as HTMLElement
}

// fillPrompt / addCriterionLike / fillCriteria mirror
// CalendarEventSlideOver.test.tsx's helpers (the create path requires an
// instruction plus >= 1 criterion and >= 1 DoD item; the editors render
// twice, so the input's own draft panel scopes the add button).
function fillPrompt(text = 'Summarize the last run and flag anomalies.') {
  fireEvent.change(screen.getByLabelText(/instruction/i), { target: { value: text } })
}

function addCriterionLike(inputLabel: RegExp, text: string) {
  const input = screen.getByLabelText(inputLabel)
  fireEvent.change(input, { target: { value: text } })
  const draftPanel = input.parentElement as HTMLElement
  fireEvent.click(within(draftPanel).getByRole('button', { name: /add criterion/i }))
}

function fillCriteria() {
  addCriterionLike(/what must be true when this is done\?/i, 'A criterion is satisfied.')
  addCriterionLike(/definition of done item/i, 'A DoD item is satisfied.')
}

describe('CalendarEventSlideOver — Website logins field (FR-051)', () => {
  beforeEach(() => {
    mockUseOccurrences.mockReset().mockReturnValue({ data: [], isError: false, isLoading: false })
    vi.mocked(updateTask).mockReset().mockResolvedValue(makeTask() as never)
    seedLogins([])
  })

  it('sits directly below the Agent field, with the spec’s explaining line', async () => {
    renderSlideOver(makeTask())
    const agent = await screen.findByRole('combobox', { name: 'Agent' })
    const heading = await screen.findByText(FIELD_LABEL)
    expect(agent.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByText('With Auto off, the task may use these logins without asking.')).toBeInTheDocument()
  })

  it('lists one tick box per login — site, name, user name — none ticked at first', async () => {
    seedLogins([loginEntry({})])
    renderSlideOver(makeTask())
    const group = await loginGroup()
    const box = within(group).getByRole('checkbox')
    expect(box).not.toBeChecked()
    const row = box.closest('label') ?? box.parentElement
    expect(row?.textContent).toContain('https://shop.example')
    expect(row?.textContent).toContain('Main account')
    expect(row?.textContent).toContain('mia@example.com')
    // The internal reference names the stored version; only site, name and
    // user name are shown (spec: "One tick box each: site, name, user name").
    expect(group.textContent).not.toContain(LOGIN_A)
  })

  it('says the agent has no logins here when the list is empty', async () => {
    renderSlideOver(makeTask())
    expect(await screen.findByText(/This agent has no website logins here\./)).toBeInTheDocument()
  })

  it('says "Choose an agent first." before an agent is picked', async () => {
    renderSlideOver(makeTask({ agent_id: '' }))
    expect(await screen.findByText('Choose an agent first.')).toBeInTheDocument()
  })

  it('ticking a login and saving sends approved_login_references with it', async () => {
    seedLogins([loginEntry({})])
    renderSlideOver(makeTask())
    const group = await loginGroup()
    fireEvent.click(within(group).getByRole('checkbox'))
    const body = await save()
    expect(body.approved_login_references).toEqual([LOGIN_A])
  })

  it('a title-only save sends no approved_login_references at all', async () => {
    seedLogins([loginEntry({})])
    renderSlideOver(makeTask())
    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Renamed' } })
    const body = await save()
    expect(body.title).toBe('Renamed')
    expect(body).not.toHaveProperty('approved_login_references')
  })

  it('agent A→B→A saves an empty list: the ticks were lost by the change', async () => {
    seedLogins([loginEntry({})])
    renderSlideOver(makeTask({ approved_logins: [{ reference: LOGIN_A, site: 'https://shop.example', label: 'Main account', approved_at: '2026-12-25T17:00:00Z', valid: true }] }))
    const group = await loginGroup()
    await waitFor(() => expect(within(group).getByRole('checkbox')).toBeChecked())
    await selectAgent('Jim')
    await selectAgent('Mia')
    const body = await save()
    expect(body.approved_login_references).toEqual([])
  })

  it('changing the agent clears the ticks and shows the choose-again line only while they are lost', async () => {
    // Mia's login AND a Jim-owned one: after the change Jim must have his own
    // box to tick, or "clears the ticks" could hold for want of any box.
    seedLogins([
      loginEntry({}),
      loginEntry({ reference: 'jim_login_c3.v1', version: 1, label: 'Jim account', username: 'jim@example.com', owner: { workspace_id: 'ws-1', agent_id: 'jim' } }),
    ])
    renderSlideOver(makeTask({ approved_logins: [{ reference: LOGIN_A, site: 'https://shop.example', label: 'Main account', approved_at: '2026-12-25T17:00:00Z', valid: true }] }))
    let group = await loginGroup()
    await waitFor(() => expect(boxByName(group, 'Main account')).toBeChecked())
    await selectAgent('Jim')
    expect(await screen.findByText(/Approvals belong to the agent\. Choose again\./)).toBeInTheDocument()
    group = await loginGroup()
    expect(boxByName(group, 'Jim account')).not.toBeChecked()
    // Until the next tick: the line stays; after ticking it goes.
    fireEvent.click(boxByName(group, 'Jim account'))
    expect(screen.queryByText(/Approvals belong to the agent\. Choose again\./)).not.toBeInTheDocument()
  })

  it('a replaced login keeps its own unticked, disabled box; only the new login is ever sent', async () => {
    seedLogins([
      loginEntry({ reference: LOGIN_A, version: 1, state: 'superseded' }),
      loginEntry({ reference: LOGIN_A_NEW, version: 2 }),
    ])
    renderSlideOver(makeTask({ approved_logins: [{ reference: LOGIN_A, site: 'https://shop.example', label: 'Main account', approved_at: '2026-12-25T17:00:00Z', valid: false }] }))
    expect(await screen.findByText('No longer valid: this login was replaced or deleted.')).toBeInTheDocument()
    const group = await loginGroup()
    const boxes = within(group).getAllByRole('checkbox')
    // Two boxes: the replaced login keeps its own (unticked, disabled).
    expect(boxes).toHaveLength(2)
    const enabled = boxes.filter((b) => !(b as HTMLInputElement).disabled)
    expect(enabled).toHaveLength(1)
    expect(enabled[0]).not.toBeChecked()
    fireEvent.click(enabled[0])
    const body = await save()
    const refs = (body.approved_login_references ?? []) as string[]
    expect(refs).not.toContain(LOGIN_A)
    expect(refs).toEqual([LOGIN_A_NEW])
  })

  it('a valid:false login cannot be ticked and carries its line', async () => {
    // The replaced version is seeded as `superseded`: the freshly loaded
    // list decides (S-051.17's contract), so the state comes from the list,
    // not from the task's saved approvals.
    seedLogins([
      loginEntry({ reference: LOGIN_A, version: 1, state: 'superseded' }),
      loginEntry({ reference: LOGIN_A_NEW, version: 2 }),
    ])
    renderSlideOver(makeTask({ approved_logins: [{ reference: LOGIN_A, site: 'https://shop.example', label: 'Main account', approved_at: '2026-12-25T17:00:00Z', valid: false }] }))
    const group = await loginGroup()
    const boxes = within(group).getAllByRole('checkbox')
    expect(boxes).toHaveLength(2)
    const disabled = boxes.filter((b) => (b as HTMLInputElement).disabled)
    expect(disabled).toHaveLength(1)
    expect(disabled[0]).not.toBeChecked()
    expect(screen.getByText('No longer valid: this login was replaced or deleted.')).toBeInTheDocument()
    // The new login stands below it, not ticked.
    const enabled = boxes.filter((b) => !(b as HTMLInputElement).disabled)
    expect(enabled).toHaveLength(1)
    expect(enabled[0]).not.toBeChecked()
  })

  it('a refused save shows the error directly above the buttons, keeps the entry open with its inputs, and reloads the list', async () => {
    seedLogins([loginEntry({})])
    vi.mocked(updateTask).mockReset().mockRejectedValueOnce(
      new ApiError(400, 'The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again.'),
    )
    renderSlideOver(makeTask({ title: 'Weekly report' }))
    const group = await loginGroup()
    fireEvent.click(within(group).getByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    const error = await screen.findByText(/Choose again\./)
    const saveButton = screen.getByRole('button', { name: /^save$/i })
    expect(saveButton.compareDocumentPosition(error) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy()
    // Entry stays open with all inputs.
    expect(screen.getByLabelText(/title/i)).toHaveValue('Weekly report')
    // The list is loaded again after a refusal of FR-051.
    await waitFor(() => expect(api.listLogins.mock.calls.length).toBeGreaterThanOrEqual(2))
  })

  it('after a refused save the reloaded list shows the new login unticked, and the next save sends only it (S-051.12)', async () => {
    // The login is replaced while the entry is open: the first load still
    // shows it as current, the save of its tick is refused, and the RELOADED
    // list shows the replacement.
    api.listLogins.mockReset()
      .mockResolvedValueOnce([loginEntry({})])
      .mockResolvedValue([
        loginEntry({ reference: LOGIN_A, version: 1, state: 'superseded' }),
        loginEntry({ reference: LOGIN_A_NEW, version: 2 }),
      ])
    vi.mocked(updateTask).mockReset()
      .mockRejectedValueOnce(new ApiError(400, 'The login you chose was replaced or deleted, or does not belong to this agent and workspace. Nothing was saved. Choose again.'))
      .mockResolvedValue(makeTask() as never)
    renderSlideOver(makeTask())
    const group = await loginGroup()
    fireEvent.click(within(group).getByRole('checkbox'))
    await save(0) // refused
    expect(await screen.findByText(/Choose again\./)).toBeInTheDocument()
    // Nothing was saved: the tick was never approved, so the task holds no
    // approval that could have gone invalid — the replaced login shows as a
    // box that can no longer be ticked, WITHOUT the "No longer valid" line
    // (that line belongs to an APPROVED login that was replaced or deleted).
    // The reloaded list decides: wait for the second load before reading.
    await waitFor(() => expect(api.listLogins.mock.calls.length).toBeGreaterThanOrEqual(2))
    const reloaded = await loginGroup()
    expect(screen.queryByText('No longer valid: this login was replaced or deleted.')).not.toBeInTheDocument()
    const stillEnabled = within(reloaded).getAllByRole('checkbox').filter((b) => !(b as HTMLInputElement).disabled)
    expect(stillEnabled).toHaveLength(1)
    expect(stillEnabled[0]).not.toBeChecked()
    // The next save carries only the new login — never the replaced one.
    fireEvent.click(stillEnabled[0])
    const body = await save(1)
    const refs = (body.approved_login_references ?? []) as string[]
    expect(refs).toEqual([LOGIN_A_NEW])
    expect(refs).not.toContain(LOGIN_A)
  })

  it('creating an entry with a ticked login saves the approval with it', async () => {
    seedLogins([loginEntry({})])
    vi.mocked(createTask).mockResolvedValue(makeTask() as never)
    renderSlideOver(null)
    // A NEW entry: the button is "Create", and the form needs title, agent,
    // instruction, criterion and Definition of Done first (as today) —
    // CalendarEventSlideOver.test.tsx's create pattern.
    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Weekly report' } })
    await selectAgent('Mia')
    fillPrompt()
    fillCriteria()
    const group = await loginGroup()
    fireEvent.click(within(group).getByRole('checkbox'))
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))
    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledTimes(1))
    const body = vi.mocked(createTask).mock.calls[0][0] as Record<string, unknown>
    // The approval is REALLY sent, in the same create request the browser
    // makes — under the agent the tick was made for.
    expect(body.approved_login_references).toEqual([LOGIN_A])
    expect(body.agent_id).toBe('mia')
    expect(body.title).toBe('Weekly report')
  })

  it('when the encrypted store cannot be read, only the error with Retry is shown — no "No longer valid" line', async () => {
    seedLogins([])
    api.listLogins.mockRejectedValue(new ApiError(503, 'store locked'))
    renderSlideOver(makeTask({ approved_logins: [{ reference: LOGIN_A, site: 'https://shop.example', label: 'Main account', approved_at: '2026-12-25T17:00:00Z', valid: false }] }))
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.queryByText('No longer valid: this login was replaced or deleted.')).not.toBeInTheDocument()
    expect(listSecrets).toHaveBeenCalled()
  })
})
