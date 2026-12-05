/**
 * notificationTargets.gone-task.test.tsx
 *
 * RED test — #1604 landing 1, lane E row TEAM-B-02d (hands-on FAIL on the Mac):
 * a person deletes a task, then activates that task's entry in the
 * notification centre. Nothing is shown; the person is left on a silently
 * empty task panel. Same shape for plans.
 *
 * Oracle (expected values ONLY from the spec and the UAT row, never from the
 * implementation):
 *   - notifications-spec.md §7.6 line 692 — task: "This task no longer
 *     exists." when the task is gone; plan: "This plan no longer exists."
 *   - §7.6 line 708 — the destination loads the object through the normal
 *     authenticated REST call and shows the "no longer exists" text on 404.
 *   - landing1-UAT-ROWS-teamb-20261204.md row TEAM-B-02d step 3 — "Delete the
 *     task, then activate its entry." → "This task no longer exists." (plan:
 *     "This plan no longer exists."); FAIL if "a gone target is silent".
 *
 * Real user path reproduced (trace: lane-e-trace/REPORT.md TEAM-B-02d):
 *   1. the task list was loaded before (the react-query cache holds the task),
 *   2. the task is deleted on the server (fresh answers no longer hold it),
 *   3. the entry is activated — the cached list still satisfies the focus
 *      check, so nothing is shown.
 *
 * Unit boundary: REAL — openNotificationTarget, useUiStore (real toasts via
 * the real ToastContainer host), WorkspaceTasksTab with its real
 * useNotificationTaskFocus and TaskDetailSlideOver. MOCKED — only the network
 * boundary (@/lib/api fetch fns, the boundary the app's other tests use);
 * query keys and the error helpers stay the real ones (importOriginal).
 * WorkspaceGraphTab is stubbed (a plan selection switches the tab to the
 * graph view; React Flow does not drive in jsdom) — the same child-view stub
 * convention WorkspaceTasksTab.test.tsx uses for PlansFilterBand.
 *
 * Deferred to CHECK (separate instance): green re-verification of cases A/B
 * against the fix, and the mutation probes (silent-return in the toast
 * branch; task/plan text swap; selection no-op in the control case).
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { useNavigate } from '@tanstack/react-router'

import type { Plan, Task, WorkspaceDelegation } from '@/lib/api'
import {
  ApiError,
  fetchTasks, fetchTask, fetchPlans, fetchPlan, fetchAgents, fetchWorkspaces, fetchWorkspaceDelegation,
  fetchTaskEvidence, fetchTaskVerdicts, fetchSubtasks,
} from '@/lib/api'
import { openNotificationTarget } from '@/components/notifications/notificationTargets'
import { ToastContainer } from '@/components/ui/toast-container'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { WorkspaceTasksTab } from './WorkspaceTasksTab'

type Navigate = ReturnType<typeof useNavigate>

// jsdom doesn't implement scrollIntoView; Radix Select calls it when opening
// the listbox (repo-wide convention — see WorkspaceTasksTab.test.tsx).
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function () {}
}

// A plan selection flips the Tasks tab into the graph view (WorkspaceTasksTab
// handleSelectPlan → setView('graph')); the real graph view pulls in React
// Flow, which does not drive in jsdom. Stubbed child view only — everything
// under test stays real.
vi.mock('./WorkspaceGraphTab', () => ({
  WorkspaceGraphTab: () => <div data-testid="graph-view-stub" />,
}))

// Network boundary only: every @/lib/api fn the mounted surface can call
// (the tab, its detail slide-over and panel — see TaskDetailPanel.title.test
// .tsx for the panel's full list). Query keys, isApiError and the message
// mappers fall through to the real implementation, so the cache keys are the
// production ones and a produced ApiError is a real one.
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchTasks: vi.fn(),
    fetchTask: vi.fn(),
    fetchPlans: vi.fn(),
    fetchPlan: vi.fn(),
    fetchAgents: vi.fn(),
    fetchWorkspaces: vi.fn(),
    fetchWorkspaceDelegation: vi.fn(),
    fetchTaskEvidence: vi.fn(),
    fetchTaskVerdicts: vi.fn(),
    fetchSubtasks: vi.fn(),
    updateTask: vi.fn(),
    deleteTask: vi.fn(),
    deletePlan: vi.fn(),
    setTaskTodos: vi.fn(),
    setTaskDependencies: vi.fn(),
    stopTaskGoalLoop: vi.fn(),
  }
})

const WS = 'ws-1604-2d'
const GONE_TASK = 'task-gone-1604-2d'
const GONE_PLAN = 'plan-gone-1604-2d'
const LIVE_TASK = 'task-live-1604-2d'
const GONE_TASK_TITLE = 'Send the weekly report'
const GONE_PLAN_TITLE = 'Launch'
const LIVE_TASK_TITLE = 'Ship the release'

// Exact oracle texts — notifications-spec.md §7.6 line 692.
const TASK_GONE_TEXT = 'This task no longer exists.'
const PLAN_GONE_TEXT = 'This plan no longer exists.'

function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-fixture',
    title: 'Task fixture',
    status: 'inbox',
    action: 'llm',
    priority: 3,
    workspace_id: WS,
    surface: 'user',
    owner: 'admin',
    created_by: 'admin',
    created_at: '2026-12-04T10:00:00Z',
    updated_at: '2026-12-04T10:00:00Z',
    ...overrides,
  }
}

function makePlan(overrides: Partial<Plan> = {}): Plan {
  return {
    id: 'plan-fixture',
    workspace_id: WS,
    title: 'Plan fixture',
    state: 'draft',
    plan_phase: 'idle',
    owner_agent_id: 'jim',
    owner: 'admin',
    created_by: 'admin',
    created_at: '2026-12-04T10:00:00Z',
    updated_at: '2026-12-04T10:00:00Z',
    ...overrides,
  }
}

function makeDelegation(): WorkspaceDelegation {
  return {
    revision: '0'.repeat(64),
    workspace_id: WS,
    edges: [],
    default_depth: 1,
  }
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function renderTasksPanelWithToastHost() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <WorkspaceTasksTab workspaceId={WS} />
      {/* The real toast host: whatever the app tells the person appears here. */}
      <ToastContainer />
    </QueryClientProvider>,
  )
}

/** The real user path, phase 3: the person activates the entry (§7.6 target). */
function activateEntry(target: Parameters<typeof openNotificationTarget>[0]): boolean {
  return openNotificationTarget(target, vi.fn() as unknown as Navigate)
}

beforeEach(() => {
  // Healthy network defaults; each test states exactly what its server serves.
  vi.mocked(fetchTasks).mockResolvedValue([])
  vi.mocked(fetchTask).mockRejectedValue(new ApiError(404, 'Task not found.'))
  vi.mocked(fetchPlans).mockResolvedValue([])
  vi.mocked(fetchPlan).mockRejectedValue(new ApiError(404, 'Plan not found.'))
  vi.mocked(fetchAgents).mockResolvedValue([])
  vi.mocked(fetchSubtasks).mockResolvedValue([])
  vi.mocked(fetchWorkspaces).mockResolvedValue([])
  vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(makeDelegation())
  vi.mocked(fetchTaskEvidence).mockResolvedValue([])
  vi.mocked(fetchTaskVerdicts).mockResolvedValue([])
  useUiStore.setState({ toasts: [], notificationTaskFocus: null })
  useWorkspacesStore.setState({ activePlanId: null, activeTags: [] })
})

describe('a notification target whose object was deleted (TEAM-B-02d)', () => {
  it('case A: activating a deleted task entry shows "This task no longer exists." even though the cached task list still held it', async () => {
    // Phase 1 — the task list was loaded before: cached with the task in it.
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ id: GONE_TASK, title: GONE_TASK_TITLE })])
    renderTasksPanelWithToastHost()
    expect(await screen.findByTestId('tasks-heading')).toBeInTheDocument()
    // Setup-only check that the cached list was rendered (the title may appear
    // in more than one place — board card and list row alike).
    expect((await screen.findAllByText(GONE_TASK_TITLE)).length).toBeGreaterThan(0)

    // Phase 2 — the task is deleted on the server: what the server now serves
    // no longer holds it, and the task itself answers 404 (a real ApiError,
    // so the production isApiError/404 path sees it, not a lookalike).
    vi.mocked(fetchTasks).mockResolvedValue([])
    vi.mocked(fetchTask).mockRejectedValue(new ApiError(404, 'Task not found.'))

    // Phase 3 — the person activates the entry in the notification centre.
    const activated = activateEntry({ screen: 'task', workspace_id: WS, task_id: GONE_TASK })
    expect(activated).toBe(true) // §7.6: workspace_id + task_id present → usable target

    // The person must be told (spec §7.6 line 692 / UAT row step 3). RED on
    // the current code: the cached list satisfies the focus check, the task
    // is selected silently and this text never appears.
    await screen.findByText(TASK_GONE_TEXT)
  })

  it('case B: activating a deleted plan entry shows "This plan no longer exists."', async () => {
    // Phase 1 — the plan list was loaded before: cached with the plan in it.
    vi.mocked(fetchPlans).mockResolvedValue([makePlan({ id: GONE_PLAN, title: GONE_PLAN_TITLE })])
    renderTasksPanelWithToastHost()
    expect(await screen.findByTestId('tasks-heading')).toBeInTheDocument()
    expect((await screen.findAllByText(GONE_PLAN_TITLE)).length).toBeGreaterThan(0)

    // Phase 2 — the plan is deleted on the server.
    vi.mocked(fetchPlans).mockResolvedValue([])
    vi.mocked(fetchPlan).mockRejectedValue(new ApiError(404, 'Plan not found.'))

    // Phase 3 — the person activates the plan entry.
    const activated = activateEntry({ screen: 'plan', workspace_id: WS, plan_id: GONE_PLAN })
    expect(activated).toBe(true)

    await screen.findByText(PLAN_GONE_TEXT)
  })

  it('case C (control): activating an entry whose task still exists opens the task and never shows a gone text', async () => {
    // The server still holds the task the entry names.
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ id: LIVE_TASK, title: LIVE_TASK_TITLE })])
    vi.mocked(fetchTask).mockResolvedValue(makeTask({ id: LIVE_TASK, title: LIVE_TASK_TITLE }))
    renderTasksPanelWithToastHost()
    expect(await screen.findByTestId('tasks-heading')).toBeInTheDocument()
    expect((await screen.findAllByText(LIVE_TASK_TITLE)).length).toBeGreaterThan(0)

    const activated = activateEntry({ screen: 'task', workspace_id: WS, task_id: LIVE_TASK })
    expect(activated).toBe(true)

    // The task opens: the real detail slide-over, named by its task's title
    // (the SheetTitle is the dialog's accessible name; the panel body repeats
    // the title, so the name — not a text count — is the stable oracle).
    await screen.findByRole('dialog', { name: LIVE_TASK_TITLE })
    expect(screen.getByRole('dialog', { name: LIVE_TASK_TITLE })).toBeInTheDocument()

    // And no "no longer exists" text appears anywhere, once everything settled.
    await waitFor(() => {
      expect(screen.queryByText(/no longer exists/)).not.toBeInTheDocument()
    })
  })
})
