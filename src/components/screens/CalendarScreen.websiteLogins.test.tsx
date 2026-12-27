// CalendarScreen.websiteLogins.test.tsx — S-051.16's calendar half (spec
// browser-agent-parity #2306): "Calendar entry and task panel (screen
// test) — open, tick, save, open again; change the agent, save, open again
// from the calendar. All states of the table under 'Screens'; the tick is
// kept; then gone, without loading the calendar again."
//
// The panel half lives in TaskDetailPanel.websiteLogins.test.tsx. This file
// owns the screen-side contract the developer's change introduces: the OPEN
// entry follows the task BY ID, so when the task's agent changes while the
// entry is open, the open entry shows the newest state. "Without loading
// the calendar again" is about the person: they reload nothing — the change
// arrives on the same shared task list the panel's save already refetches.
// A close-then-recheck would take a fresh copy at the new click anyway and
// stay green on snapshot code, so the task changes while the entry is open
// and the check stays on the open entry. RED while the screen hands the
// slide-over a snapshot taken at click time.
//
// Boundary: FullCalendarView, CalendarToolbar, CalendarEventSlideOver and
// TaskDetailSlideOver are stubbed (jsdom cannot render FullCalendar;
// CalendarScreen.test.tsx's pattern); the slide-over stub is exposing — the
// entry's inner rendering (ticks, agent picker, login boxes) is the subject
// of CalendarEventSlideOver.websiteLogins.test.tsx, so here the stub
// carries exactly the newest-state facts (agent, approvals) the screen must
// pass. Occurrences are not under test (CalendarScreen.taskEdits.test.tsx's
// pattern — the real hook is keyed to FullCalendar's own datesSet, which the
// grid stub never fires); fetchAgents is mocked so the screen's agent query
// never touches the network.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { EventClickArg } from '@fullcalendar/core'
import { CalendarScreen } from './CalendarScreen'
import { tasksQueryKeys } from '@/lib/api'
import type { CalendarEventExtProps } from '@/components/calendar/types'
import type { Task } from '@/lib/api'

// This pod runs two heavy lanes side by side on about half a core each, and a
// loaded run of this file can spend 30s+ on imports and DOM churn alone. The
// CI gate runs on dedicated machines — this budget only pads the pod, it
// does not weaken any assertion. (CalendarScreen.taskEdits.test.tsx.)
vi.setConfig({ testTimeout: 60_000 })

vi.mock('@/components/calendar/FullCalendarView', () => ({
  FullCalendarView: (props: { onEventClick: (arg: EventClickArg) => void }) => {
    capturedOnEventClick = props.onEventClick
    return <div data-testid="fullcalendar-stub">FullCalendar stub</div>
  },
}))

vi.mock('@/components/calendar/CalendarToolbar', () => ({
  CalendarToolbar: ({ onNewTask }: { onNewTask: () => void }) => (
    <div data-testid="calendar-toolbar-stub">
      <button data-testid="new-task-btn" onClick={onNewTask}>
        New task
      </button>
    </div>
  ),
}))

vi.mock('@/components/workspaces/TaskDetailSlideOver', () => ({
  TaskDetailSlideOver: ({ task }: { task: { id: string } | null }) => (
    <div data-testid="task-detail-slideover" data-task-id={task?.id ?? ''} />
  ),
}))

// The entry stub exposes the newest-state facts the SCREEN must pass on a
// change while the entry is open: the task's id, its agent and its approval
// count.
vi.mock('@/components/calendar/CalendarEventSlideOver', () => ({
  CalendarEventSlideOver: ({
    open,
    task,
    onOpenChange,
  }: {
    open: boolean
    task: Task | null
    onOpenChange: (open: boolean) => void
  }) => (
    <div
      data-testid="calendar-event-slideover"
      data-open={String(open)}
      data-task-id={task?.id ?? ''}
      data-agent-id={task?.agent_id ?? ''}
      data-approved-count={String(task?.approved_logins?.length ?? 0)}
    >
      {open && (
        <button onClick={() => onOpenChange(false)} data-testid="event-slideover-close-btn">
          close
        </button>
      )}
    </div>
  ),
}))

// Occurrence data is not under test (CalendarScreen.taskEdits.test.tsx's
// pattern).
vi.mock('@/lib/calendar/useOccurrences', () => ({
  useOccurrences: () => ({ data: [], isError: false, isLoading: false }),
}))

const api = vi.hoisted(() => ({ fetchTasks: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchTasks: api.fetchTasks,
    updateTask: vi.fn(),
    tasksQueryKeys: actual.tasksQueryKeys,
    fetchAgents: vi.fn().mockResolvedValue([]),
  }
})

const mockAddToast = vi.fn()
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: ReturnType<typeof vi.fn> }) => unknown) => {
    const store = { addToast: mockAddToast }
    return selector ? selector(store) : store
  },
}))

let capturedOnEventClick: ((arg: EventClickArg) => void) | null = null

const WORKSPACE_ID = 'ws-test-123'

const TRIGGER = {
  type: 'recurring',
  config: { rrule: 'FREQ=WEEKLY;BYDAY=MO;COUNT=10', dtstart_ms: 1753000000000, tz: 'Europe/Berlin' },
}

function makeTask(overrides: Record<string, unknown> = {}) {
  return {
    id: 'task-1',
    title: 'Weekly report',
    action: 'llm' as const,
    status: 'next' as const,
    priority: 3,
    workspace_id: WORKSPACE_ID,
    owner: 'alice',
    created_by: 'alice',
    agent_id: 'mia',
    prompt: 'Summarize weekly progress.',
    created_at: '2026-06-01T00:00:00Z',
    updated_at: '2026-06-01T00:00:00Z',
    surface: 'user' as const,
    criteria: [],
    dod: [],
    trigger: TRIGGER,
    approved_logins: [],
    ...overrides,
  } as unknown as Task
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function clickOccurrence() {
  // A complete `task-occurrence` member of the CalendarEventExtProps union —
  // no cast, so the object genuinely satisfies the discriminated member the
  // screen's occurrence branch reads.
  const ext: CalendarEventExtProps = {
    kind: 'task-occurrence',
    taskId: 'task-1',
    status: 'scheduled',
    icon: 'Clock',
    occurrenceMs: TRIGGER.config.dtstart_ms,
  }
  const arg = {
    event: { extendedProps: ext },
    jsEvent: { target: document.createElement('div') },
  } as unknown as EventClickArg
  capturedOnEventClick?.(arg)
}

// S-051.16 (calendar half): the task's agent changes while the entry is
// OPEN, and the open entry shows the newest state — agent Jim, the tick
// gone — looked up by id in the refreshed task list, never a snapshot from
// the click. Closing and clicking again would take a fresh copy anyway.
function testS051_16() {
  return it('the open entry shows the newest state when the task\'s agent changes while it is open (S-051.16)', async () => {
    const client = makeClient()
    // First answer: the task as the calendar loaded it — agent Mia, one
    // ticked login. Second answer: the same task after the task panel saved
    // agent Jim elsewhere (approvals belong to the agent, so the approval
    // list is gone) — the answer to the refetch the panel's save triggers.
    api.fetchTasks
      .mockResolvedValueOnce([
        makeTask({
          approved_logins: [
            {
              reference: 'shop_login_a1.v1',
              site: 'https://shop.example',
              label: 'Main account',
              approved_at: '2026-12-25T17:00:00Z',
              valid: true,
            },
          ],
        }),
      ])
      .mockResolvedValueOnce([makeTask({ agent_id: 'jim', updated_at: '2026-06-02T00:00:00Z' })])
    render(
      <QueryClientProvider client={client}>
        <CalendarScreen workspaceId={WORKSPACE_ID} />
      </QueryClientProvider>,
    )
    // The chip click resolves its task from the calendar's own list — wait
    // until the fetched task is actually in the cache, not only that a fetch
    // has started (the #2293 eventEditor's waitForCalendarListLoaded shape).
    await waitFor(() => {
      const list = client.getQueryData<Task[]>(tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }))
      expect(list?.find((t) => t.id === 'task-1')?.agent_id).toBe('mia')
    })

    // Open the entry: the tick is kept (the task holds its approval).
    await act(async () => {
      clickOccurrence()
    })
    const entry = screen.getByTestId('calendar-event-slideover')
    await waitFor(() => expect(entry).toHaveAttribute('data-open', 'true'))
    expect(entry).toHaveAttribute('data-agent-id', 'mia')
    expect(entry).toHaveAttribute('data-approved-count', '1')

    // The task changes WHILE the entry is open: the task panel saved agent
    // Jim, and its save refetches the same shared task list — the second
    // fetchTasks answer above. Nothing the person sees is reloaded for it.
    await act(async () => {
      await client.invalidateQueries({ queryKey: tasksQueryKeys.list({ workspace_id: WORKSPACE_ID }) })
    })

    // The OPEN entry (never closed) shows the newest state — the tick is
    // gone, the agent is Jim — because the screen looks the open task up in
    // the fresh list by id. A snapshot handed to the slide-over at click
    // time would still show Mia: this waitFor is the row's RED point.
    await waitFor(() => expect(entry).toHaveAttribute('data-agent-id', 'jim'))
    expect(entry).toHaveAttribute('data-approved-count', '0')
    expect(entry).toHaveAttribute('data-open', 'true')
  })
}

describe('CalendarScreen — website logins (S-051.16, calendar half)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    capturedOnEventClick = null
  })
  testS051_16()
})
