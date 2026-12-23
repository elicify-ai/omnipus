/**
 * taskHeaderCancelled2181.test.tsx — #2181 "after Stop: what the person is
 * told", screens rows (RED round, teamb/2181-stop-cancel).
 *
 * The case: a task whose run was waiting on a secret request; the person
 * pressed Stop in the run chat. Ruled outcome (founder answer #delivery 21
 * Dec 2026 16:16Z; CA shape 20 Dec 07:06Z option C, CA 21 Dec 16:16Z /
 * 16:18Z, PM agreed 16:19Z): the task ends `failed` with cancel_reason
 * `stopped_by_user` (the API's existing person-cancel shape, contracts Task
 * schema), so the task header, the board card and the pop-up show the
 * EXISTING wording the release already renders for a person-cancelled task —
 * the orange "Cancelled" marker (the literal 'Cancelled' in
 * src/lib/statusColors.ts taskDisplayLabel, rendered by TaskCard and the
 * graph node per ADR-052 FR-015/US-8; the board card's coverage already
 * lives in TaskCard.cancelled.test.tsx) — NOT "Failed", and no red error
 * pop-up. No new status, no new text.
 *
 * Rows:
 *   - TaskDetailPanel (the task header; also the pop-up's body via
 *     TaskDetailSlideOver): a person-cancelled task shows "Cancelled", not
 *     "Failed". RED today: the panel's Status field has no cancelled
 *     override — it renders the plain status editor whose failed label is
 *     "Failed" (taskStatusConfig.ts STATUS_OPTIONS).
 *   - TaskDetailSlideOver (the pop-up itself): the same wording through the
 *     sheet host that the board/list views open. RED today, same reason.
 *   - The shared display-label mapping (taskDisplayLabel / taskNodeVisual):
 *     guard row, green — pins the exact existing literals so the fix cannot
 *     invent new text and cannot regress the card/node wording.
 *
 * Every expected string is a literal quoted from the existing UI copy
 * (statusColors.ts), never built from helpers, per the round brief.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { TaskDetailPanel } from './TaskDetailPanel'
import { TaskDetailSlideOver } from './TaskDetailSlideOver'
import { taskDisplayLabel } from '@/lib/statusColors'
import { taskNodeVisual } from './graph/taskGraph'
import type { Task } from '@/lib/api'

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSubtasks: vi.fn().mockResolvedValue([]),
    fetchWorkspaces: vi.fn().mockResolvedValue([]),
    fetchTasks: vi.fn().mockResolvedValue([]),
    fetchPlans: vi.fn().mockResolvedValue([]),
    fetchTaskEvidence: vi.fn().mockResolvedValue([]),
    fetchTaskVerdicts: vi.fn().mockResolvedValue([]),
    fetchWorkspaceDelegation: vi.fn().mockRejectedValue(new Error('not mocked')),
    updateTask: vi.fn().mockResolvedValue({}),
    deleteTask: vi.fn().mockResolvedValue(undefined),
    setTaskTodos: vi.fn().mockResolvedValue({}),
    setTaskDependencies: vi.fn().mockResolvedValue({}),
    stopTaskGoalLoop: vi.fn().mockResolvedValue({}),
    isApiError: vi.fn().mockReturnValue(false),
    tasksQueryKeys: actual.tasksQueryKeys,
    taskEvidenceQueryKeys: actual.taskEvidenceQueryKeys,
    taskVerdictsQueryKeys: actual.taskVerdictsQueryKeys,
    workspacesQueryKeys: actual.workspacesQueryKeys,
    plansQueryKeys: actual.plansQueryKeys,
  }
})

vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: ReturnType<typeof vi.fn> }) => unknown) => {
    const store = { addToast: vi.fn() }
    return selector ? selector(store) : store
  },
}))

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-2181-stop',
    title: 'Stopped by me in the run chat',
    action: 'llm',
    priority: 3,
    status: 'failed',
    cancel_reason: 'stopped_by_user',
    workspace_id: 'ws-test',
    surface: 'user',
    owner: 'alice',
    created_by: 'alice',
    created_at: '2026-12-21T10:00:00Z',
    updated_at: '2026-12-21T10:00:00Z',
    ...overrides,
  } as Task
}

function renderPanel(task: Task) {
  return render(
    <QueryClientProvider client={makeClient()}>
      <TaskDetailPanel task={task} onClose={vi.fn()} />
    </QueryClientProvider>,
  )
}

beforeEach(async () => {
  const api = await import('@/lib/api')
  vi.mocked(api.updateTask).mockReset().mockResolvedValue({} as never)
})

// The exact existing UI copy for a person-cancelled task: the literal
// 'Cancelled' (statusColors.ts taskDisplayLabel, ADR-052 FR-015/US-8).
const CANCELLED_LABEL = 'Cancelled'

describe('task header / pop-up wording for a person-cancelled task (#2181 stop-cancel)', () => {
  // RED on teamb/2181-stop-cancel: the panel has no cancelled override, so
  // its Status field shows the plain failed label ("Failed",
  // taskStatusConfig.ts STATUS_OPTIONS) and this row fails at the
  // getByText(CANCELLED_LABEL) assert below.
  it('task header: a run-chat-stopped task shows "Cancelled", not "Failed"', () => {
    renderPanel(makeTask())
    expect(screen.getByText(CANCELLED_LABEL)).toBeInTheDocument()
    expect(screen.queryByText('Failed')).not.toBeInTheDocument()
  })

  // RED today for the same reason: the pop-up hosts the same panel.
  it('pop-up (TaskDetailSlideOver): a run-chat-stopped task shows "Cancelled", not "Failed"', () => {
    render(
      <QueryClientProvider client={makeClient()}>
        <TaskDetailSlideOver task={makeTask()} onClose={vi.fn()} />
      </QueryClientProvider>,
    )
    expect(screen.getByText(CANCELLED_LABEL)).toBeInTheDocument()
    expect(screen.queryByText('Failed')).not.toBeInTheDocument()
  })

  // Guard row (green): the shared discriminator the card and the graph node
  // render — the exact existing literals, unchanged by the fix.
  it('the shared display-label mapping keeps the existing "Cancelled" / "Failed" literals', () => {
    expect(taskDisplayLabel({ status: 'failed', cancel_reason: 'stopped_by_user' })).toBe(CANCELLED_LABEL)
    expect(taskDisplayLabel({ status: 'failed' })).toBe('Failed')
    expect(taskNodeVisual({ status: 'failed', cancel_reason: 'stopped_by_user' }).label).toBe(CANCELLED_LABEL)
    expect(taskNodeVisual({ status: 'failed' }).label).toBe('Failed')
  })
})
