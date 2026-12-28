/**
 * CalendarEventSlideOver.test.tsx — test 20 of the Calendar Recurrence
 * Redesign TDD plan.
 *
 * Spec: docs/internal/specs/calendar-recurrence-redesign-spec.md
 * Traces to BDD: "Operator creates a biweekly task…", "Event slide-over opens
 * with asserted defaults", "'Does not repeat' save creates a once-trigger
 * task", "Title-only edit leaves the schedule untouched", "Server rejects a
 * sub-minute rule with an inline message", "End date earlier than start is
 * unreachable"; User Story 1 (AS 1/3/6), User Story 2 (AS 5, FR-024).
 *
 * RTL flows covered: default state (Does not repeat + browser-zone label),
 * preset selection + save body (recurring), once-save defaults, title-only
 * edit → byte-identical trigger payload, recurrence change → re-anchor
 * notice shown before save, 400 → inline error (not a toast), end-date
 * picker disables dates before the anchor.
 *
 * TaskDetailPanel defensive guard lives in
 * workspaces/TaskDetailPanel.recurringGuard.test.tsx — not duplicated here.
 */

import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { CalendarEventSlideOver } from './CalendarEventSlideOver'
import type { Task, TaskTrigger } from '@/lib/api'

// DateTimePicker / RecurrenceEditor (shadcn Calendar + Select + Popover) need
// these jsdom polyfills to open (same gap noted across the existing suite —
// CreateTaskSlideOver.test.tsx, recurrenceEditor.*.test.ts).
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

// ── Mocks ────────────────────────────────────────────────────────────────────

// Agent is now a required field (operator decision — a scheduled task's only
// executor). One selectable agent, so the roster is never empty and Save can
// be enabled in every create/save flow below.
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([
      { figure: 'Omnipus', role: 'general', id: 'mia', name: 'Mia', type: 'core', locked: true, status: 'idle', soul: '' },
    ]),
    fetchWorkspaceDelegation: vi.fn(),
    createTask: vi.fn(),
    updateTask: vi.fn(),
    // Task-lifecycle sections (edit mode only): TaskChecklistField's own
    // checklist mutation.
    setTaskTodos: vi.fn().mockResolvedValue({}),
    // ADR-050 RD8 (§4.3) — occurrence run resolution + "Run now". Default:
    // no runs (matches most tests, which don't pass selectedOccurrenceMs so
    // the query is disabled anyway); per-test overrides resolve specific runs.
    fetchTaskRuns: vi.fn().mockResolvedValue([]),
    runTaskNow: vi.fn().mockResolvedValue(undefined),
    // Browser parity #2306 FR-051 — the entry's "Website logins" field lists
    // the agent's logins. Default double: an empty list, so the many tests
    // below that don't touch the field keep passing once the fetch is wired.
    listSecrets: vi.fn().mockResolvedValue([]),
    tasksQueryKeys: actual.tasksQueryKeys,
  }
})

import {
  createTask,
  updateTask,
  setTaskTodos,
  fetchTaskRuns,
  runTaskNow,
  fetchWorkspaceDelegation,
  listSecrets,
  ApiError,
} from '@/lib/api'
import type { TaskRun } from '@/lib/api'

const mockUseOccurrences = vi.fn()
vi.mock('@/lib/calendar/useOccurrences', () => ({
  useOccurrences: (...args: unknown[]) => mockUseOccurrences(...args),
}))

// OpenInChatButton (task-lifecycle sections, edit mode only) calls
// useNavigate() from @tanstack/react-router — mock it so the button's click
// handler is assertable without a real Router context.
const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => mockNavigate,
}))

const mockAddToast = vi.fn()

vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: ReturnType<typeof vi.fn> }) => unknown) => {
    const store = { addToast: mockAddToast }
    return selector ? selector(store) : store
  },
}))

// ── Fixtures / helpers ───────────────────────────────────────────────────────

function makeClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
}

// Real, verified weekday (node-checked): Jul 20 2026 = Monday.
const ANCHOR = new Date(2026, 6, 20, 9, 0, 0)

// GOAL-FR-047/D-C: every surface now requires >= 1 acceptance criterion and
// >= 1 definition-of-done item to save an edit. The fixture carries one of
// each by default so the many pre-existing edit-mode Save tests below (which
// exercise title/agent/instruction/recurrence, not the criteria gate itself)
// keep passing — the dedicated gate coverage lives in its own describe block
// and constructs a criteria-less task explicitly.
function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-1',
    title: 'Weekly report',
    action: 'llm',
    status: 'next',
    priority: 3,
    workspace_id: 'ws-1',
    owner: 'alice',
    created_by: 'alice',
    created_at: '2026-06-01T00:00:00Z',
    updated_at: '2026-06-01T00:00:00Z',
    surface: 'user',
    criteria: [{ kind: 'prose', judgment: 'boolean', text: 'Existing criterion', author: { kind: 'user', id: 'alice' }, status: 'pending' }],
    dod: [{ kind: 'prose', judgment: 'boolean', text: 'Existing DoD item', author: { kind: 'user', id: 'alice' }, status: 'pending' }],
    ...overrides,
  } as Task
}

const RRULE_TRIGGER: TaskTrigger = {
  type: 'recurring',
  config: {
    rrule: 'FREQ=WEEKLY;BYDAY=MO;COUNT=10',
    dtstart_ms: ANCHOR.getTime(),
    tz: 'Europe/Berlin',
  },
}

// A rule shaped so it matches NO canonical preset (INTERVAL=2, two weekdays,
// no end condition) — loads straight into the Custom panel (T3), unlike
// RRULE_TRIGGER above whose COUNT=10 is used for the anchor-invariance tests.
const CUSTOM_RRULE_TRIGGER: TaskTrigger = {
  type: 'recurring',
  config: {
    rrule: 'FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE',
    dtstart_ms: ANCHOR.getTime(),
    tz: 'Europe/Berlin',
  },
}

function makeRun(overrides: Partial<TaskRun> = {}): TaskRun {
  return {
    run_id: 'run-1',
    task_id: 'task-1',
    occurrence_ms: ANCHOR.getTime(),
    status: 'done',
    result: 'Occurrence result.',
    session_id: 'sess-occurrence-1',
    kind: 'scheduled',
    started_at: '2026-07-20T09:00:00Z',
    ended_at: '2026-07-20T09:05:00Z',
    ...overrides,
  }
}

function renderSlideOver(
  props: Partial<{
    open: boolean
    onOpenChange: (open: boolean) => void
    workspaceId: string
    task: Task | null
    initialDate: Date
    selectedOccurrenceMs: number | null
    selectedBucketDayRange: { startMs: number; endMs: number } | null
  }> = {},
) {
  const defaults = {
    open: true,
    onOpenChange: vi.fn(),
    workspaceId: 'ws-1',
    task: null as Task | null,
    initialDate: ANCHOR,
  }
  const merged = { ...defaults, ...props }
  return render(
    <QueryClientProvider client={makeClient()}>
      <CalendarEventSlideOver
        open={merged.open}
        onOpenChange={merged.onOpenChange}
        workspaceId={merged.workspaceId}
        task={merged.task}
        initialDate={merged.initialDate}
        selectedOccurrenceMs={merged.selectedOccurrenceMs}
        selectedBucketDayRange={merged.selectedBucketDayRange}
      />
    </QueryClientProvider>,
  )
}

function openRepeatDropdown() {
  fireEvent.click(screen.getByRole('combobox', { name: 'Repeat' }))
}

async function pickRepeatOption(label: string) {
  const option = await screen.findByRole('option', { name: label })
  fireEvent.pointerDown(option, { pointerId: 1, button: 0 })
  fireEvent.click(option)
}

// Agent required (operator decision) — every create/save flow must pick the
// one mocked agent before Save/Create enables. Waits for the team-scope
// query (mocked to reject → `unscoped` fallback) to settle so the SmartSelect
// is no longer disabled by `teamLoading`.
async function selectAgent(name = 'Mia') {
  const trigger = await screen.findByRole('combobox', { name: 'Agent' })
  await waitFor(() => expect(trigger).not.toBeDisabled())
  fireEvent.click(trigger)
  const option = await screen.findByRole('option', { name })
  fireEvent.pointerDown(option, { pointerId: 1, button: 0 })
  fireEvent.click(option)
}

// Instruction (prompt) required (operator decision) — the agent's only
// execution instruction each time the task fires.
function fillPrompt(text = 'Summarize the last run and flag anomalies.') {
  fireEvent.change(screen.getByLabelText(/instruction/i), { target: { value: text } })
}

// GOAL-FR-047/D-C: the create path now also requires >= 1 acceptance
// criterion and >= 1 definition-of-done item — mirrors
// CreateTaskSlideOver.test.tsx's own addCriterionLike/fillRequiredFields
// pattern. Scoped to the draft panel the input lives in, since Acceptance
// criteria and Definition of Done render two instances of the same editor.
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

beforeEach(() => {
  vi.mocked(createTask).mockReset()
  vi.mocked(updateTask).mockReset().mockResolvedValue(makeTask() as never)
  vi.mocked(setTaskTodos).mockReset().mockResolvedValue({} as never)
  vi.mocked(fetchWorkspaceDelegation).mockReset().mockRejectedValue(new Error('not mocked'))
  vi.mocked(fetchTaskRuns).mockReset().mockResolvedValue([])
  vi.mocked(runTaskNow).mockReset().mockResolvedValue(undefined)
  vi.mocked(listSecrets).mockReset().mockResolvedValue([])
  mockAddToast.mockReset()
  mockNavigate.mockReset()
  mockUseOccurrences.mockReset().mockReturnValue({ data: [], isError: false, isLoading: false })
})

// ── Tests ─────────────────────────────────────────────────────────────────────

describe('CalendarEventSlideOver — default state (create mode)', () => {
  it('opens defaulting to "Does not repeat", with the browser IANA zone shown beside the time', async () => {
    // BDD: "Event slide-over opens with asserted defaults" — US-1 AS-1.
    renderSlideOver({ task: null })

    expect(screen.getByRole('combobox', { name: 'Repeat' })).toHaveTextContent('Does not repeat')

    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone
    expect(await screen.findByTestId('recurrence-time-label')).toHaveTextContent(tz)

    // No re-anchor notice, no upcoming preview in create mode.
    expect(screen.queryByTestId('reanchor-notice')).not.toBeInTheDocument()
  })
})

describe('CalendarEventSlideOver — create: recurring rule (US-1 AS-1/3)', () => {
  it('selecting a Repeat preset and saving compiles a `recurring` trigger with an RRULE', async () => {
    vi.mocked(createTask).mockResolvedValueOnce(makeTask() as never)
    renderSlideOver({ task: null, initialDate: ANCHOR })

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Weekly sync' } })
    await selectAgent()
    fillPrompt('Summarize weekly progress.')
    fillCriteria()

    openRepeatDropdown()
    await pickRepeatOption('Weekly on Monday')

    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))

    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())
    const body = vi.mocked(createTask).mock.calls[0][0]

    expect(body.title).toBe('Weekly sync')
    expect(body.surface).toBe('user')
    expect(body.workspace_id).toBe('ws-1')
    expect(body.agent_id).toBe('mia')
    expect(body.prompt).toBe('Summarize weekly progress.')
    expect(body.trigger?.type).toBe('recurring')
    expect(body.trigger?.config?.rrule).toContain('FREQ=WEEKLY')
    expect(body.trigger?.config?.rrule).toContain('BYDAY=MO')
    expect(body.trigger?.config?.dtstart_ms).toBe(ANCHOR.getTime())
    expect(body.trigger?.config?.cron_expr).toBeUndefined()
    expect(typeof body.trigger?.config?.tz).toBe('string')
  })
})

describe('CalendarEventSlideOver — create: "Does not repeat" (US-1 AS-6)', () => {
  it('saves a `once` trigger with generic-form defaults', async () => {
    vi.mocked(createTask).mockResolvedValueOnce(makeTask({ id: 'new' }) as never)
    const initialDate = new Date(2026, 6, 20, 14, 0, 0)
    renderSlideOver({ task: null, initialDate })

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'One-off check' } })
    await selectAgent()
    fillPrompt('Run the one-off check.')
    fillCriteria()
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))

    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())
    const body = vi.mocked(createTask).mock.calls[0][0]

    expect(body.trigger).toEqual({ type: 'once', config: { at_ms: initialDate.getTime() } })
    expect(body.surface).toBe('user')
    expect(body.priority).toBe(3)
    expect(body.action).toBe('llm')
    expect(body.agent_id).toBe('mia')
    expect(body.prompt).toBe('Run the one-off check.')
  })

  it('requires a title before saving (Agent + Instruction filled, Title left blank)', async () => {
    renderSlideOver({ task: null })
    // Agent and Instruction are also required and gate Save reactively — fill
    // them so Save is enabled, isolating the title-specific click validation.
    await selectAgent()
    fillPrompt()
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))
    expect(await screen.findByText(/title is required/i)).toBeInTheDocument()
    expect(vi.mocked(createTask)).not.toHaveBeenCalled()
  })
})

describe('CalendarEventSlideOver — Agent and Instruction are required (operator decision)', () => {
  it('disables Save until an agent is selected', async () => {
    renderSlideOver({ task: null })
    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Needs an agent' } })
    fillPrompt()

    expect(screen.getByRole('button', { name: /^create$/i })).toBeDisabled()
    expect(screen.getByText(/select an agent to run this task/i)).toBeInTheDocument()

    await selectAgent()
    expect(screen.getByRole('button', { name: /^create$/i })).not.toBeDisabled()
  })

  it('disables Save until the Instruction field is non-empty', async () => {
    renderSlideOver({ task: null })
    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Needs instructions' } })
    await selectAgent()

    expect(screen.getByRole('button', { name: /^create$/i })).toBeDisabled()
    expect(screen.getByText(/instructions are required/i)).toBeInTheDocument()

    fillPrompt('Now it has something to do.')
    expect(screen.getByRole('button', { name: /^create$/i })).not.toBeDisabled()
  })

  it('a create body carries the real prompt text and a required agent_id (never undefined/empty)', async () => {
    vi.mocked(createTask).mockResolvedValueOnce(makeTask() as never)
    renderSlideOver({ task: null })

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Nightly digest' } })
    await selectAgent()
    fillPrompt('Compile the nightly digest and post it to #ops.')
    fillCriteria()

    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))

    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())
    const body = vi.mocked(createTask).mock.calls[0][0]
    expect(body.agent_id).toBe('mia')
    expect(body.agent_id).not.toBe('')
    expect(body.agent_id).toBeDefined()
    expect(body.prompt).toBe('Compile the nightly digest and post it to #ops.')
  })

  it('editing a task loads its existing prompt into the Instruction field', async () => {
    const task = makeTask({
      agent_id: 'mia',
      prompt: 'Existing scheduled instructions.',
    })
    renderSlideOver({ task })

    const promptField = await screen.findByLabelText(/instruction/i)
    expect(promptField).toHaveValue('Existing scheduled instructions.')
  })
})

describe('CalendarEventSlideOver — edit: Timezone Semantics §1 / FR-024 (grill-code FIX 2)', () => {
  it('displays the SERIES stored tz, not the browser/CI zone, when opening an existing RRULE task', async () => {
    const task = makeTask({ trigger: RRULE_TRIGGER }) // tz: 'Europe/Berlin'
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    // Assert the specific stored zone regardless of what TZ the test runner
    // itself is on (a UTC CI machine would silently pass a browser-zone-only
    // assertion here, masking the bug).
    expect(await screen.findByTestId('recurrence-time-label')).toHaveTextContent('Europe/Berlin')
  })
})

describe('CalendarEventSlideOver — edit: FR-024 anchor invariance', () => {
  it('title-only edit sends the ORIGINAL trigger byte-identical (no re-anchor)', async () => {
    vi.mocked(updateTask).mockResolvedValueOnce(makeTask() as never)
    // Fixture predates the Agent/Instruction requirement (no agent_id/prompt) —
    // fill both so Save enables, then verify they ride along in the body
    // without disturbing the byte-identical trigger invariant below.
    const task = makeTask({ trigger: RRULE_TRIGGER })
    renderSlideOver({ task })

    const titleInput = await screen.findByLabelText(/title/i)
    expect(titleInput).toHaveValue('Weekly report')
    fireEvent.change(titleInput, { target: { value: 'Weekly report v2' } })
    await selectAgent()
    fillPrompt('Summarize this week.')

    // Never touched the Date & time field or the Repeat section.
    expect(screen.queryByTestId('reanchor-notice')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [calledId, data] = vi.mocked(updateTask).mock.calls[0]
    expect(calledId).toBe('task-1')
    expect(data.title).toBe('Weekly report v2')
    expect(data.agent_id).toBe('mia')
    expect(data.prompt).toBe('Summarize this week.')
    // Byte-identical: same rrule, dtstart_ms, and tz as the original trigger.
    expect(data.trigger).toEqual(RRULE_TRIGGER)
  })

  it('a prompt/agent-only edit (Title, Date & time, Repeat all untouched) still sends the ORIGINAL trigger byte-identical', async () => {
    // ADD test 5 (spec): prompt and agent are NOT schedule fields — an edit
    // that touches only them must not perturb `buildTriggerForSave`'s
    // byte-identical path any more than a title-only edit does.
    vi.mocked(updateTask).mockResolvedValueOnce(makeTask() as never)
    const task = makeTask({ trigger: RRULE_TRIGGER, agent_id: 'mia', prompt: 'Old instructions.' })
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    expect(screen.getByLabelText(/instruction/i)).toHaveValue('Old instructions.')
    fillPrompt('New instructions only.')

    expect(screen.queryByTestId('reanchor-notice')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [, data] = vi.mocked(updateTask).mock.calls[0]
    expect(data.title).toBe('Weekly report')
    expect(data.prompt).toBe('New instructions only.')
    expect(data.trigger).toEqual(RRULE_TRIGGER)
  })

  it('changing the Repeat rule shows the re-anchor notice before saving and restarts the schedule', async () => {
    vi.mocked(updateTask).mockResolvedValueOnce(makeTask() as never)
    const task = makeTask({ trigger: RRULE_TRIGGER })
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    await selectAgent()
    fillPrompt()
    // The fixture's COUNT=10 end condition doesn't match the plain "weekly"
    // preset (which is "Never"-ending) — it loads as Custom, which is
    // correct: this test only cares that changing it re-anchors.
    expect(screen.getByRole('combobox', { name: 'Repeat' })).toHaveTextContent('Custom')

    openRepeatDropdown()
    await pickRepeatOption('Daily')

    // Visible BEFORE saving.
    expect(await screen.findByTestId('reanchor-notice')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [, data] = vi.mocked(updateTask).mock.calls[0]
    expect(data.trigger?.type).toBe('recurring')
    expect(data.trigger?.config?.rrule).toContain('FREQ=DAILY')
    // Re-anchored — NOT the original dtstart_ms.
    expect(data.trigger?.config?.dtstart_ms).not.toBe(RRULE_TRIGGER.config.dtstart_ms)
    // grill-code FIX 2: re-anchoring dtstart must NOT silently re-zone the
    // series to the (possibly different) browser/CI zone — it keeps its own
    // stored tz.
    expect(data.trigger?.config?.tz).toBe('Europe/Berlin')
  })
})

describe('CalendarEventSlideOver — server validation error (FR-006)', () => {
  it('renders a 400 response inline near the Repeat section, never as a toast', async () => {
    vi.mocked(createTask).mockRejectedValueOnce(new ApiError(400, 'Rule would fire too often'))
    renderSlideOver({ task: null })

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Poll inbox' } })
    await selectAgent()
    fillPrompt()
    fillCriteria()
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))

    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Rule would fire too often')
    // The panel stays open (no onOpenChange(false) call) and no generic toast fires.
    expect(mockAddToast).not.toHaveBeenCalled()
  })
})

// GOAL-FR-047/FR-053, D-C (joint delivery plan U5 row + R-26): the calendar
// slide-over enforces the SAME mandatory-criteria/DoD gate as the other two
// task surfaces, uniformly on BOTH its create and edit paths — not a
// creation-only carve-out.
describe('CalendarEventSlideOver — Acceptance criteria + Definition of Done are required (GOAL-FR-047/D-C)', () => {
  it('create: refuses to save with zero criteria, naming which lists are missing, and never calls createTask', async () => {
    renderSlideOver({ task: null })

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Needs criteria' } })
    await selectAgent()
    fillPrompt()
    // Deliberately skip fillCriteria() — both lists stay empty.
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))

    expect(await screen.findByText(/add at least one acceptance criterion/i)).toBeInTheDocument()
    expect(screen.getByText(/add at least one definition-of-done item/i)).toBeInTheDocument()
    expect(vi.mocked(createTask)).not.toHaveBeenCalled()
  })

  it('create: adding one criterion and one DoD item clears the errors and lets the save through', async () => {
    vi.mocked(createTask).mockResolvedValueOnce(makeTask() as never)
    renderSlideOver({ task: null })

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Now has criteria' } })
    await selectAgent()
    fillPrompt()
    fillCriteria()
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))

    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())
    const body = vi.mocked(createTask).mock.calls[0][0]
    expect(body.criteria).toEqual([
      expect.objectContaining({ text: 'A criterion is satisfied.' }),
    ])
    expect(body.dod).toEqual([
      expect.objectContaining({ text: 'A DoD item is satisfied.' }),
    ])
  })

  it('edit: a legacy task with no criteria/DoD (created before FR-047) still OPENS and its fields are readable', async () => {
    // GOAL-FR-048: opening a pre-existing task with no criteria/dod must not
    // block reading it — the gate binds only at save.
    const task = makeTask({ criteria: [], dod: [] })
    renderSlideOver({ task })

    const titleInput = await screen.findByLabelText(/title/i)
    expect(titleInput).toHaveValue('Weekly report')
    expect(screen.getByLabelText(/instruction/i)).toBeInTheDocument()
  })

  it('edit: saving a legacy task with no criteria/DoD is refused until both are added (GOAL-FR-048)', async () => {
    const task = makeTask({ criteria: [], dod: [] })
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    await selectAgent()
    fillPrompt('Now has instructions.')
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))

    expect(await screen.findByText(/add at least one acceptance criterion/i)).toBeInTheDocument()
    expect(screen.getByText(/add at least one definition-of-done item/i)).toBeInTheDocument()
    expect(vi.mocked(updateTask)).not.toHaveBeenCalled()

    // Adding both, then saving again, goes through.
    fillCriteria()
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [, data] = vi.mocked(updateTask).mock.calls[0]
    expect(data.criteria).toEqual([expect.objectContaining({ text: 'A criterion is satisfied.' })])
    expect(data.dod).toEqual([expect.objectContaining({ text: 'A DoD item is satisfied.' })])
  })

  it('edit: removing the LAST criterion from an already-saved task is refused (no dead server round-trip)', async () => {
    const task = makeTask()
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    // The fixture's one existing criterion — remove it via its own editor's
    // remove control.
    fireEvent.click(screen.getByRole('button', { name: /remove criterion existing criterion/i }))
    expect(screen.queryByText('Existing criterion')).not.toBeInTheDocument()

    await selectAgent()
    fillPrompt('Still has instructions.')
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))

    expect(await screen.findByText(/add at least one acceptance criterion/i)).toBeInTheDocument()
    expect(vi.mocked(updateTask)).not.toHaveBeenCalled()
  })
})

describe('CalendarEventSlideOver — end date cannot precede the anchor (US-1 AS-4)', () => {
  it('disables end-date calendar days before the anchor', async () => {
    // Load directly into an already-Custom rule (COUNT=10 doesn't match any
    // canonical preset, so it opens straight into the Custom panel with the
    // End-condition buttons already visible — selecting "Custom…" fresh from
    // a canonical/none starting point round-trips right back to that preset
    // by design, per RecurrenceEditor's matchPreset, so it can't be used to
    // reach the panel here).
    const task = makeTask({ trigger: RRULE_TRIGGER })
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    expect(screen.getByRole('combobox', { name: 'Repeat' })).toHaveTextContent('Custom')

    fireEvent.click(await screen.findByRole('button', { name: 'On date' }))
    fireEvent.click(screen.getByRole('button', { name: 'Ends on date' }))

    const dayBefore = document.querySelector('[data-day="2026-07-19"] button') as HTMLButtonElement | null
    expect(dayBefore).not.toBeNull()
    expect(dayBefore).toBeDisabled()
  })
})

describe('CalendarEventSlideOver — preview query failure (F-SFH2)', () => {
  it('upcoming preview shows a distinct error notice on fetch failure instead of silently disappearing', async () => {
    mockUseOccurrences.mockReturnValue({ data: undefined, isError: true, isLoading: false })
    const task = makeTask({ trigger: RRULE_TRIGGER })
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    expect(await screen.findByTestId('upcoming-preview-error')).toHaveTextContent(
      /couldn't load upcoming run times/i,
    )
    expect(screen.queryByTestId('upcoming-occurrences-preview')).not.toBeInTheDocument()
  })
})

describe('CalendarEventSlideOver — real Custom flow via RecurrenceEditor widgets (T3)', () => {
  it('drives interval, weekday toggle, and end-condition through the actual widgets (not a canned preset)', async () => {
    // Unlike every other save-flow test in this file, this one never calls
    // pickRepeatOption — it interacts with the raw Input/Button widgets
    // inside the Custom panel directly.
    vi.mocked(updateTask).mockResolvedValueOnce(makeTask() as never)
    const task = makeTask({ trigger: CUSTOM_RRULE_TRIGGER })
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    await selectAgent()
    fillPrompt()
    expect(screen.getByRole('combobox', { name: 'Repeat' })).toHaveTextContent('Custom')

    // Widget 1: the "Repeat every" interval number input.
    fireEvent.change(screen.getByLabelText('Repeat every'), { target: { value: '3' } })

    // Widget 2: a weekday toggle button — adds Friday to the existing Mon/Wed set.
    fireEvent.click(screen.getByRole('button', { name: 'Friday' }))

    // Widget 3: end-condition buttons — switch from "Never" to "After N occurrences".
    fireEvent.click(screen.getByRole('button', { name: 'After' }))
    fireEvent.change(screen.getByLabelText('Number of occurrences'), { target: { value: '5' } })

    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    const [, data] = vi.mocked(updateTask).mock.calls[0]
    expect(data.trigger?.type).toBe('recurring')
    expect(data.trigger?.config?.rrule).toContain('FREQ=WEEKLY')
    expect(data.trigger?.config?.rrule).toContain('INTERVAL=3')
    expect(data.trigger?.config?.rrule).toContain('BYDAY=MO,WE,FR')
    expect(data.trigger?.config?.rrule).toContain('COUNT=5')
  })

  it('disables Save when the Custom editor reports an invalid state (weekly, zero weekdays)', async () => {
    const task = makeTask({ trigger: CUSTOM_RRULE_TRIGGER })
    renderSlideOver({ task })

    await screen.findByLabelText(/title/i)
    // Agent + Instruction are also required — fill both first so the
    // recurrence-validity gate is what's under test below, not these.
    await selectAgent()
    fillPrompt()
    expect(screen.getByRole('combobox', { name: 'Repeat' })).toHaveTextContent('Custom')
    expect(screen.getByRole('button', { name: /^save$/i })).not.toBeDisabled()

    // Untoggle both currently-selected weekdays (Monday, Wednesday), leaving zero.
    fireEvent.click(screen.getByRole('button', { name: 'Monday' }))
    fireEvent.click(screen.getByRole('button', { name: 'Wednesday' }))

    await waitFor(() => expect(screen.getByRole('button', { name: /^save$/i })).toBeDisabled())
    expect(screen.getByText(/select at least one day/i)).toBeInTheDocument()

    // Clicking a disabled button must do nothing — no dead-click mutation.
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
    expect(vi.mocked(updateTask)).not.toHaveBeenCalled()
  })

  it('reaches the Custom editor from a fresh "Does not repeat" create state (regression: create-flow reachability)', async () => {
    // Regression for the create-flow reachability bug: picking "Custom…" from a
    // fresh create-mode slide-over seeded weekly-preset-equal state, which
    // matchPreset snapped straight back to "Weekly on Monday" and hid the
    // Custom controls — so a brand-new recurring task could NEVER be hand-built
    // ("every 2 weeks"), defeating US-1's whole purpose. The sticky-custom flag
    // in RecurrenceEditor fixes it.
    vi.mocked(createTask).mockResolvedValueOnce(makeTask() as never)
    renderSlideOver({ task: null, initialDate: ANCHOR })

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Sprint sync' } })
    await selectAgent()
    fillPrompt()
    fillCriteria()
    expect(screen.getByRole('combobox', { name: 'Repeat' })).toHaveTextContent('Does not repeat')

    // Pick "Custom…" — the dropdown must STAY on Custom and reveal the widgets.
    openRepeatDropdown()
    await pickRepeatOption('Custom…')

    expect(screen.getByRole('combobox', { name: 'Repeat' })).toHaveTextContent('Custom')
    // The Custom-panel interval widget is now reachable (it was NOT, pre-fix).
    const interval = await screen.findByLabelText('Repeat every')
    fireEvent.change(interval, { target: { value: '2' } })
    fireEvent.click(screen.getByRole('button', { name: 'After' }))
    fireEvent.change(screen.getByLabelText('Number of occurrences'), { target: { value: '10' } })

    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))
    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())
    const body = vi.mocked(createTask).mock.calls[0][0]
    expect(body.trigger?.type).toBe('recurring')
    // Anchor Jul 20 2026 is a Monday → BYDAY=MO; interval 2, COUNT 10.
    expect(body.trigger?.config?.rrule).toContain('FREQ=WEEKLY')
    expect(body.trigger?.config?.rrule).toContain('INTERVAL=2')
    expect(body.trigger?.config?.rrule).toContain('BYDAY=MO')
    expect(body.trigger?.config?.rrule).toContain('COUNT=10')
  })
})

// ── Task-lifecycle sections ────────────────────────────────────────────────
//
// Recurring tasks are excluded from Board/List (US-3), so this slide-over is
// their ONLY surface — these sections reuse TaskDetailPanel's own shared
// components (TaskRunStatusField / TaskChecklistField / TaskResultField /
// OpenInChatButton) verbatim. Run status / result / chat link require an
// executed task, so they are EDIT-only; the CHECKLIST is also offered in
// CREATE (buffered, persisted on Save). Edit mode always shows the run-status
// badge, with Checklist/Result/Open-in-Chat self-gating exactly as they do
// inside TaskDetailPanel.

describe('CalendarEventSlideOver — task-lifecycle sections', () => {
  it('create mode shows the checklist but not run-status/result/open-in-chat', async () => {
    renderSlideOver({ task: null })
    await screen.findByLabelText(/title/i)

    // Checklist IS available at create (buffered → folded into the create request).
    expect(screen.getByLabelText(/new checklist item/i)).toBeInTheDocument()
    // The three execution-dependent sections are not.
    expect(screen.queryByTestId('task-run-status-badge')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /run now/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /open in chat/i })).not.toBeInTheDocument()
    expect(screen.queryByText(/^result$/i)).not.toBeInTheDocument()
  })

  it('create mode folds buffered checklist items into the create request', async () => {
    vi.mocked(createTask).mockResolvedValueOnce(makeTask() as never)
    renderSlideOver({ task: null, initialDate: ANCHOR })

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Prep release notes' } })
    await selectAgent()
    fillPrompt('Draft the notes.')
    fillCriteria()

    // Add two checklist items via the buffered field.
    const checklistInput = screen.getByLabelText(/new checklist item/i)
    fireEvent.change(checklistInput, { target: { value: 'Collect merged PRs' } })
    fireEvent.click(screen.getByRole('button', { name: /add checklist item/i }))
    fireEvent.change(checklistInput, { target: { value: 'Summarize highlights' } })
    fireEvent.click(screen.getByRole('button', { name: /add checklist item/i }))

    // The items render immediately (buffered), and no per-edit persist fires.
    expect(screen.getByText('Collect merged PRs')).toBeInTheDocument()
    expect(screen.getByText('Summarize highlights')).toBeInTheDocument()
    expect(vi.mocked(setTaskTodos)).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))
    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())
    const body = vi.mocked(createTask).mock.calls[0][0]
    expect(body.todos).toEqual([
      { text: 'Collect merged PRs', status: 'pending' },
      { text: 'Summarize highlights', status: 'pending' },
    ])
  })

  it('edit mode always renders the run-status badge, and shows "Run now" for a startable task', async () => {
    const task = makeTask({ id: 'task-edit-1', status: 'next' })
    renderSlideOver({ task })

    expect(await screen.findByTestId('task-run-status-badge')).toHaveTextContent('Next')
    expect(screen.getByRole('button', { name: /run now/i })).toBeInTheDocument()
  })

  it('"Run now" calls runTaskNow(task.id, undefined) — task-level, no occurrence selected', async () => {
    const task = makeTask({ id: 'task-edit-run', status: 'next' })
    renderSlideOver({ task })

    fireEvent.click(await screen.findByRole('button', { name: /run now/i }))

    await waitFor(() => expect(vi.mocked(runTaskNow)).toHaveBeenCalledWith('task-edit-run', undefined))
  })

  it('checklist toggle calls setTaskTodos with the flipped item', async () => {
    const task = makeTask({
      id: 'task-edit-checklist',
      todos: [{ text: 'Flip me', status: 'pending' as const }],
    })
    renderSlideOver({ task })

    fireEvent.click(await screen.findByLabelText(/toggle flip me/i))

    await waitFor(() => expect(vi.mocked(setTaskTodos)).toHaveBeenCalledWith(
      'task-edit-checklist',
      [{ text: 'Flip me', status: 'completed' }],
    ))
  })

  it('checklist add calls setTaskTodos with the appended item', async () => {
    const task = makeTask({ id: 'task-edit-checklist-add', todos: [] })
    renderSlideOver({ task })

    const input = await screen.findByLabelText(/new checklist item/i)
    fireEvent.change(input, { target: { value: 'New item' } })
    fireEvent.click(screen.getByRole('button', { name: /add checklist item/i }))

    await waitFor(() => expect(vi.mocked(setTaskTodos)).toHaveBeenCalledWith(
      'task-edit-checklist-add',
      [{ text: 'New item', status: 'pending' }],
    ))
  })

  it('Result renders only for a done/failed task carrying a result', async () => {
    const doneTask = makeTask({ id: 'task-edit-result', status: 'done', result: 'All good.' })
    const { unmount } = renderSlideOver({ task: doneTask })
    expect(await screen.findByText('All good.')).toBeInTheDocument()
    unmount()

    const nextTask = makeTask({ id: 'task-edit-no-result', status: 'next' })
    renderSlideOver({ task: nextTask })
    await screen.findByLabelText(/title/i)
    expect(screen.queryByText(/^result$/i)).not.toBeInTheDocument()
  })

  it('Open in Chat renders only when session_id is set, and navigates + closes the slide-over on click', async () => {
    const taskNoSession = makeTask({ id: 'task-edit-no-session' })
    const { unmount } = renderSlideOver({ task: taskNoSession })
    await screen.findByLabelText(/title/i)
    expect(screen.queryByRole('button', { name: /open in chat/i })).not.toBeInTheDocument()
    unmount()

    const onOpenChange = vi.fn()
    const taskWithSession = makeTask({ id: 'task-edit-session', session_id: 'sess-cal-1' })
    renderSlideOver({ task: taskWithSession, onOpenChange })

    const btn = await screen.findByRole('button', { name: /open in chat/i })
    fireEvent.click(btn)

    await waitFor(() => expect(mockNavigate).toHaveBeenCalledWith(
      expect.objectContaining({ to: '/sessions/$sessionId', params: { sessionId: 'sess-cal-1' } }),
    ))
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('always embeds the run-history list (RD8 — survives regardless of occurrence selection)', async () => {
    const task = makeTask({ id: 'task-edit-history' })
    renderSlideOver({ task })

    expect(await screen.findByText(/run history/i)).toBeInTheDocument()
    expect(await screen.findByTestId('task-runs-empty')).toBeInTheDocument()
    expect(vi.mocked(fetchTaskRuns)).toHaveBeenCalledWith('task-edit-history')
  })
})

// ── Occurrence run resolution (ADR-050 RD8 / spec §4.3) ────────────────────
//
// `selectedOccurrenceMs` re-points TaskRunStatusField/TaskResultField/
// OpenInChatButton at a SPECIFIC occurrence's run instead of the task-level
// mirror. See TaskRunStatusField.test.tsx / TaskResultField.test.tsx /
// OpenInChatButton.test.tsx for the run-aware `run`/`occurrenceMs` prop unit
// coverage in isolation — this describe block covers the SLIDE-OVER's own
// resolution (fetchTaskRuns + occurrence_ms match + newest-wins) and the
// three states from spec §4.3.
describe('CalendarEventSlideOver — occurrence run resolution (selectedOccurrenceMs, ADR-050 RD8 / spec §4.3)', () => {
  const OCC_MS = 1_800_000_000_000
  // D1 (operator decision 2026-07-20): Run-now is never offered for a FUTURE
  // occurrence. These two constants are pinned far enough from "now" (real
  // wall-clock time, whenever the suite actually runs) that they stay
  // definitively past/future regardless of test-run date — no Date.now()
  // mocking needed.
  const PAST_OCC_MS = new Date(2020, 0, 1).getTime()
  const FUTURE_OCC_MS = new Date(2099, 0, 1).getTime()

  it('resolves the matching run by occurrence_ms and shows ITS status/result/Open-in-Chat (not the task-level mirror)', async () => {
    // Task-level mirror deliberately disagrees (in_progress / no session) so
    // a pass here proves the RUN, not the task, drove the render.
    const task = makeTask({ id: 'task-occ-a', status: 'in_progress', session_id: undefined })
    const run = makeRun({
      occurrence_ms: OCC_MS,
      status: 'failed',
      result: 'This occurrence failed.',
      session_id: 'sess-occ-a',
    })
    vi.mocked(fetchTaskRuns).mockResolvedValue([run])
    renderSlideOver({ task, selectedOccurrenceMs: OCC_MS })

    expect(await screen.findByTestId('task-run-status-badge')).toHaveTextContent('Failed')
    // Scoped to TaskResultField's own testid — the SAME run's result also
    // legitimately appears in the always-embedded Run history list below
    // (RD8 §3.6), so a page-wide text query would find both.
    expect(await screen.findByTestId('task-result-text')).toHaveTextContent('This occurrence failed.')

    // The same run also legitimately gets an "Open in Chat" row-button inside
    // the always-embedded Run history list (RD8 §3.6) — the top-level
    // OpenInChatButton (this section's own) renders first in DOM order.
    const [chatButton] = await screen.findAllByRole('button', { name: /open in chat/i })
    fireEvent.click(chatButton)
    await waitFor(() => expect(mockNavigate).toHaveBeenCalledWith(
      expect.objectContaining({ to: '/sessions/$sessionId', params: { sessionId: 'sess-occ-a' } }),
    ))
  })

  it('picks the NEWEST run by started_at when several runs match the same occurrence', async () => {
    const task = makeTask({ id: 'task-occ-b' })
    const older = makeRun({
      run_id: 'run-old',
      occurrence_ms: OCC_MS,
      status: 'failed',
      started_at: '2026-07-20T09:00:00Z',
      result: 'Old attempt failed.',
    })
    const newer = makeRun({
      run_id: 'run-new',
      occurrence_ms: OCC_MS,
      status: 'done',
      started_at: '2026-07-20T10:00:00Z',
      result: 'Retried and succeeded.',
    })
    vi.mocked(fetchTaskRuns).mockResolvedValue([older, newer])
    renderSlideOver({ task, selectedOccurrenceMs: OCC_MS })

    expect(await screen.findByTestId('task-run-status-badge')).toHaveTextContent('Done')
    // Scoped to TaskResultField's own testid — the OLDER run's result also
    // legitimately appears in the always-embedded Run history list (RD8
    // §3.6, both runs render there), so this must not be a page-wide query.
    expect(await screen.findByTestId('task-result-text')).toHaveTextContent('Retried and succeeded.')
  })

  it('D1 — a future occurrence with no resolved run shows a "Scheduled" state — no badge, no result, no chat link, and NO "Run now"', async () => {
    // Operator decision 2026-07-20: Run-now must never be offered for a
    // FUTURE occurrence (running it early would double-execute the
    // naturally-scheduled fire) — this REPLACES the earlier "future
    // occurrence shows only Run now" behaviour.
    const task = makeTask({ id: 'task-occ-future', status: 'done', result: 'Unrelated task-level result.' })
    vi.mocked(fetchTaskRuns).mockResolvedValue([]) // no run yet for this occurrence
    renderSlideOver({ task, selectedOccurrenceMs: FUTURE_OCC_MS })

    // Settle the shared fetchTaskRuns query (TaskRunsList renders its own
    // empty state once it resolves) before asserting the negative states,
    // so this isn't just catching the transient pre-fetch render.
    expect(await screen.findByTestId('task-runs-empty')).toBeInTheDocument()

    expect(await screen.findByTestId('occurrence-scheduled')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /run now/i })).not.toBeInTheDocument()
    expect(screen.queryByTestId('task-run-status-badge')).not.toBeInTheDocument()
    expect(screen.queryByText('Unrelated task-level result.')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /open in chat/i })).not.toBeInTheDocument()
  })

  it('"Run now" for a WITH-run occurrence (past) calls runTaskNow(task.id, selectedOccurrenceMs)', async () => {
    const task = makeTask({ id: 'task-occ-runnow-with' })
    const run = makeRun({ occurrence_ms: PAST_OCC_MS, status: 'done' })
    vi.mocked(fetchTaskRuns).mockResolvedValue([run])
    renderSlideOver({ task, selectedOccurrenceMs: PAST_OCC_MS })

    fireEvent.click(await screen.findByRole('button', { name: /run now/i }))

    await waitFor(() => expect(vi.mocked(runTaskNow)).toHaveBeenCalledWith('task-occ-runnow-with', PAST_OCC_MS))
  })

  it('D1 — "Run now" for a PAST (no-run) occurrence still calls runTaskNow(task.id, selectedOccurrenceMs)', async () => {
    // Past/current occurrences KEEP Run-now (D1 only removes it for future
    // ones) — a past fire with no run (e.g. retention-pruned, or never
    // materialized) is still manually runnable.
    const task = makeTask({ id: 'task-occ-runnow-past' })
    vi.mocked(fetchTaskRuns).mockResolvedValue([])
    renderSlideOver({ task, selectedOccurrenceMs: PAST_OCC_MS })

    expect(await screen.findByTestId('occurrence-run-now-only')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /run now/i }))

    await waitFor(() => expect(vi.mocked(runTaskNow)).toHaveBeenCalledWith('task-occ-runnow-past', PAST_OCC_MS))
  })

  it('shows an inline error when the occurrence-run resolution query fails, but "Run now" remains available for a past occurrence', async () => {
    const task = makeTask({ id: 'task-occ-error' })
    vi.mocked(fetchTaskRuns).mockRejectedValue(new Error('network down'))
    renderSlideOver({ task, selectedOccurrenceMs: PAST_OCC_MS })

    expect(await screen.findByTestId('occurrence-run-resolve-error')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /run now/i })).toBeInTheDocument()
    expect(screen.queryByTestId('task-run-status-badge')).not.toBeInTheDocument()
  })

  it('without selectedOccurrenceMs, task-level behaviour is unchanged (series-config edit / normal task)', async () => {
    const task = makeTask({
      id: 'task-no-occ',
      status: 'done',
      result: 'Series-level result.',
      session_id: 'sess-series',
    })
    renderSlideOver({ task })

    expect(await screen.findByTestId('task-run-status-badge')).toHaveTextContent('Done')
    expect(await screen.findByText('Series-level result.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /open in chat/i })).toBeInTheDocument()
  })
})

// ── Bucket drill-in (selectedBucketDayRange, H2 fix) ────────────────────────
//
// A click on an aggregated `task-occurrence-agg` bucket chip opens this
// slide-over with `selectedBucketDayRange` (not `selectedOccurrenceMs`) —
// there is no single occurrence to resolve a run for. The task-level status/
// result/chat sections would otherwise silently fall back to task.status/
// task.result/task.session_id (the most recent fire OVERALL, possibly from a
// different day than the bucket clicked) — spec §4.3 wants THAT DAY's runs
// instead.
describe('CalendarEventSlideOver — bucket drill-in (selectedBucketDayRange, H2)', () => {
  const DAY_START = new Date(2026, 6, 20, 0, 0, 0).getTime()
  const DAY_END = new Date(2026, 6, 21, 0, 0, 0).getTime()

  it('suppresses the task-level status/result/chat sections and shows a day-scoped run list instead', async () => {
    const task = makeTask({
      id: 'task-bucket-a',
      status: 'done',
      result: 'A DIFFERENT day’s task-level mirror result — must not leak into the bucket view.',
      session_id: 'sess-other-day',
    })
    const dayRun = makeRun({
      run_id: 'run-day',
      occurrence_ms: DAY_START + 9 * 60 * 60 * 1000,
      started_at: '2026-07-20T09:00:00Z',
      status: 'done',
      result: 'This day’s run result.',
    })
    vi.mocked(fetchTaskRuns).mockResolvedValue([dayRun])
    renderSlideOver({ task, selectedBucketDayRange: { startMs: DAY_START, endMs: DAY_END } })

    expect(await screen.findByText('This day’s run result.')).toBeInTheDocument()
    expect(screen.queryByTestId('task-run-status-badge')).not.toBeInTheDocument()
    expect(screen.queryByTestId('occurrence-scheduled')).not.toBeInTheDocument()
    expect(screen.queryByTestId('occurrence-run-now-only')).not.toBeInTheDocument()
    expect(screen.queryByText(/must not leak/)).not.toBeInTheDocument()

    // Only ONE run-history list renders (the day-scoped one) — its own row
    // carries an Open-in-Chat button, but the SEPARATE top-level
    // OpenInChatButton (task-level mirror) is suppressed.
    expect(screen.getAllByText(/run history/i)).toHaveLength(1)
    expect(screen.getAllByRole('button', { name: /open in chat/i })).toHaveLength(1)
  })

  it('filters the run list to the requested day — a run from a different day does not appear', async () => {
    const task = makeTask({ id: 'task-bucket-b' })
    const inDay = makeRun({ run_id: 'run-in', started_at: '2026-07-20T12:00:00Z', result: 'In the bucket day.' })
    const otherDay = makeRun({ run_id: 'run-other', started_at: '2026-07-15T12:00:00Z', result: 'A different day entirely.' })
    vi.mocked(fetchTaskRuns).mockResolvedValue([inDay, otherDay])
    renderSlideOver({ task, selectedBucketDayRange: { startMs: DAY_START, endMs: DAY_END } })

    expect(await screen.findByText('In the bucket day.')).toBeInTheDocument()
    expect(screen.queryByText('A different day entirely.')).not.toBeInTheDocument()
  })

  it('still offers the checklist in bucket mode (task-scoped, not occurrence/day-scoped)', async () => {
    const task = makeTask({ id: 'task-bucket-checklist', todos: [{ text: 'Bucket-mode todo', status: 'pending' as const }] })
    vi.mocked(fetchTaskRuns).mockResolvedValue([])
    renderSlideOver({ task, selectedBucketDayRange: { startMs: DAY_START, endMs: DAY_END } })

    expect(await screen.findByText('Bucket-mode todo')).toBeInTheDocument()
  })

  it('without selectedBucketDayRange, the non-bucket (individual-occurrence / series-edit) case is unaffected', async () => {
    const task = makeTask({
      id: 'task-no-bucket',
      status: 'done',
      result: 'Series-level result.',
      session_id: 'sess-series',
    })
    renderSlideOver({ task })

    expect(await screen.findByTestId('task-run-status-badge')).toHaveTextContent('Done')
    expect(await screen.findByText('Series-level result.')).toBeInTheDocument()
  })
})

// session-core FR-017: the one scheduling control is a "Run isolated"
// checkbox (wire field run_isolated). There is no session-mode chooser; the
// run mode is otherwise derived from who owns the work.
describe('CalendarEventSlideOver — Run isolated (session-core FR-017)', () => {
  it('create: offers an unchecked "Run isolated" checkbox and sends run_isolated:false by default', async () => {
    vi.mocked(createTask).mockResolvedValueOnce(makeTask({ id: 'new' }) as never)
    renderSlideOver({ task: null, initialDate: ANCHOR })

    const box = await screen.findByRole('checkbox', { name: /run isolated/i })
    expect(box).not.toBeChecked()

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Default mode' } })
    await selectAgent()
    fillPrompt('Do the thing.')
    fillCriteria()
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))

    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())
    expect(vi.mocked(createTask).mock.calls[0][0].run_isolated).toBe(false)
  })

  it('create: checking "Run isolated" sends run_isolated:true', async () => {
    vi.mocked(createTask).mockResolvedValueOnce(makeTask({ id: 'new' }) as never)
    renderSlideOver({ task: null, initialDate: ANCHOR })

    fireEvent.click(await screen.findByRole('checkbox', { name: /run isolated/i }))
    expect(screen.getByRole('checkbox', { name: /run isolated/i })).toBeChecked()

    fireEvent.change(await screen.findByLabelText(/title/i), { target: { value: 'Isolated mode' } })
    await selectAgent()
    fillPrompt('Do the thing alone.')
    fillCriteria()
    fireEvent.click(screen.getByRole('button', { name: /^create$/i }))

    await waitFor(() => expect(vi.mocked(createTask)).toHaveBeenCalledOnce())
    expect(vi.mocked(createTask).mock.calls[0][0].run_isolated).toBe(true)
  })

  it('edit: the checkbox reflects the task and unchecking it sends run_isolated:false', async () => {
    vi.mocked(updateTask).mockResolvedValueOnce(makeTask() as never)
    renderSlideOver({ task: makeTask({ trigger: RRULE_TRIGGER, run_isolated: true }) })

    const box = await screen.findByRole('checkbox', { name: /run isolated/i })
    expect(box).toBeChecked()
    fireEvent.click(box)
    await selectAgent()
    fillPrompt('Summarize this week.')
    fireEvent.click(screen.getByRole('button', { name: /^save$/i }))

    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledOnce())
    expect(vi.mocked(updateTask).mock.calls[0][1].run_isolated).toBe(false)
  })

  it('shows no session-mode chooser and no legacy-trigger surface', async () => {
    renderSlideOver({ task: makeTask({ trigger: RRULE_TRIGGER }) })
    await screen.findByRole('checkbox', { name: /run isolated/i })
    expect(screen.queryByText(/session mode/i)).not.toBeInTheDocument()
    expect(screen.queryByTestId('legacy-trigger-note')).not.toBeInTheDocument()
  })
})
