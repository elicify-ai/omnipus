/**
 * notificationTargets.non404.test.tsx
 *
 * #1604 landing 1, lane E row TEAM-B-02d — regression guard for surviving
 * mutant M3 (independent checker, .chk02d-out-M3.txt): "every load error
 * counts as gone" — a 500 or a network failure of the fresh load would show
 * the gone text too. No case in notificationTargets.gone-task.test.tsx
 * returns an error other than 404, so that classification hole had no test
 * watching it.
 *
 * Oracle (expected values ONLY from the spec, never from the implementation):
 *   - notifications-spec.md §7.6 line 708 — "Navigation never trusts a carried
 *     id: the destination screen loads its object through the normal
 *     authenticated REST call and shows the "no longer exists" text on 404."
 *     The gone text is bound to 404 only; the same binding is stated at line
 *     850 ("Target gone | navigation found 404") and line 1495 ("404 → "no
 *     longer exists"").
 *   - §7.6 lines 692-693 — the exact texts ("This task no longer exists." /
 *     "This plan no longer exists.").
 *   - The spec says NOTHING about what a non-404 failure (a 500, the network)
 *     must show, so this file asserts ONLY what line 708 supports: the gone
 *     text must NOT appear. No expected error text is invented here.
 *
 * The transport-error shape is the real api's: ApiError status 0 marks a
 * transport-level failure (src/lib/api-error.ts), the shape request() throws
 * when fetch itself fails (precedent: src/lib/api/providers.ts throws
 * ApiError(0, 'Network unavailable. Check your connection.')).
 *
 * Unit boundary: REAL — openNotificationTarget, useUiStore (real toasts via
 * the REAL toast host rendered through the REAL AppShell — PM option A in
 * REAIM-toast-import.md; ToastContainer is never imported directly here),
 * WorkspaceTasksTab with its real useNotificationTaskFocus and
 * TaskDetailSlideOver. MOCKED — only the network boundary (@/lib/api fetch
 * fns; query keys and the error helpers stay real via importOriginal) plus
 * the same AppShell wide-tree stand-ins the gone-task file uses.
 *
 * Deferred to CHECK (separate instance, brief: run no mutants): mutation
 * probes on the 404-only classification (e.g. `err.status === 404` dropped),
 * the task/plan text swap, and the else-open branch.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { useNavigate } from '@tanstack/react-router'
import type { ReactNode } from 'react'

import type { AppState, NotificationList } from '@/lib/api/generated/openapi-types'
import type { Plan, Task, Workspace, WorkspaceDelegation } from '@/lib/api'
import {
  ApiError,
  fetchTasks, fetchTask, fetchPlans, fetchPlan, fetchAgents, fetchWorkspaces, fetchWorkspaceDelegation,
  fetchTaskEvidence, fetchTaskVerdicts, fetchSubtasks, fetchAppState, fetchNotifications, fetchSessions, fetchGodMode,
} from '@/lib/api'
import { openNotificationTarget } from '@/components/notifications/notificationTargets'
import { AppShell } from '@/components/layout/AppShell'
import { useActiveWorkspace } from '@/components/workspaces/WorkspaceTabContainer'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { WorkspaceTasksTab } from './WorkspaceTasksTab'

type Navigate = ReturnType<typeof useNavigate>

// jsdom doesn't implement scrollIntoView; Radix Select calls it when opening
// the listbox (repo-wide convention — see WorkspaceTasksTab.test.tsx).
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function () {}
}
// AppShell's real sidebar tree needs the jsdom shims AppShell.editorHost
// .test.tsx installs (same three, verbatim shape).
if (typeof window !== 'undefined' && !window.matchMedia) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }),
  })
}
if (typeof HTMLElement !== 'undefined') {
  HTMLElement.prototype.hasPointerCapture = () => false
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
}

// ── AppShell wide-tree neutralization — the gone-task file's stand-in list,
// verbatim. The shell's route Outlet renders null: this file mounts
// WorkspaceTasksTab directly and mounts the shell only as the carrier of the
// real toast host.
vi.mock('@/components/layout/NotificationPanel', () => ({ NotificationPanel: () => null }))
vi.mock('@/components/chat/MediaLightbox', () => ({ MediaLightbox: () => null }))
vi.mock('@/components/search/SearchModal', () => ({ SearchModal: () => null }))
vi.mock('@/components/chat/OmnipusRuntimeProvider', () => ({
  OmnipusRuntimeProvider: ({ children }: { children?: ReactNode }) => children ?? null,
}))
vi.mock('@/hooks/useVersionCheck', () => ({ useVersionCheck: vi.fn() }))
vi.mock('@/components/workspaces/team/WorkspaceTeamGraph', () => ({
  WorkspaceTeamGraph: () => null,
}))
vi.mock('@/lib/nav/sessionCoreSeam', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/nav/sessionCoreSeam')>(),
  mainSessionIdOfMember: () => undefined,
  isMainSession: () => false,
  sessionAttention: () => 'off' as const,
  attachAckFields: () => ({}),
  attentionBoundOfFrame: () => undefined,
}))
vi.mock('@/components/workspaces/WorkspaceTabContainer', () => ({
  useActiveWorkspace: vi.fn(),
}))
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    Outlet: () => null,
    useRouter: () => ({ navigate: vi.fn() }),
    useNavigate: () => vi.fn(),
    useLocation: () => ({ pathname: '/' }),
    Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
  }
})

// A plan selection flips the Tasks tab into the graph view; React Flow does
// not drive in jsdom. Stubbed child view only — everything under test stays
// real (same convention as the gone-task file).
vi.mock('./WorkspaceGraphTab', () => ({
  WorkspaceGraphTab: () => <div data-testid="graph-view-stub" />,
}))

// Network boundary only — the same fn set and importOriginal shape as the
// gone-task file, so query keys and a produced ApiError are the real ones.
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
    fetchAppState: vi.fn(),
    fetchNotifications: vi.fn(),
    fetchSessions: vi.fn(),
    fetchGodMode: vi.fn(),
  }
})

const WS = 'ws-1604-2d-n404'
const ERR_TASK = 'task-err-1604-2d-n404'
const ERR_PLAN = 'plan-err-1604-2d-n404'
const ERR_TASK_TITLE = 'Send the invoice batch'
const ERR_PLAN_TITLE = 'Onboarding revamp'

// Exact oracle texts — notifications-spec.md §7.6 lines 692-693.
const TASK_GONE_TEXT = 'This task no longer exists.'
const PLAN_GONE_TEXT = 'This plan no longer exists.'

/** A fresh load that stays pending until the test rejects it, so the test can
 * settle the exact promise the production decision hangs off (no polling of
 * unobservable state). */
function deferredRejection(err: unknown): { promise: Promise<never>; reject: () => void } {
  let reject!: (reason?: unknown) => void
  const promise = new Promise<never>((_, rej) => {
    reject = rej
  })
  return { promise, reject: () => reject(err) }
}

/** §7.6 line 708's server error, verbatim class: an HTTP 500. */
const SERVER_ERROR = () => new ApiError(500, 'Internal Server Error.')
/** §7.6 line 708's other non-404 class, in the real api's transport shape
 * (ApiError status 0 — src/lib/api-error.ts; providers.ts precedent). */
const NETWORK_ERROR = () =>
  new ApiError(0, 'Network unavailable. Check your connection.', { cause: new TypeError('Failed to fetch') })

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

// AppShell's real sidebar needs one workspace and a healthy app state — the
// same fixtures the gone-task file resolves (ids pointed at this file's WS).
const APP_STATE_OK: AppState = {
  onboarding_complete: true,
  dev_mode_bypass: false,
  identity: { mode: 'local', edition: 'core', signed_in: false, blocked_reason: 'signed_out' },
}
const NOTIFICATIONS_EMPTY: NotificationList = { items: [], unread_count: 0, revision: 0 }

function shellWorkspace(): Workspace {
  return {
    id: WS,
    name: 'Alpha',
    is_default: false,
    status: 'active',
    pinned: false,
    pin_order: 0,
    task_count: 0,
    revision: '0'.repeat(64),
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    core_team: [],
    member_configs: {},
  }
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function renderTasksPanelWithToastHost() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <WorkspaceTasksTab workspaceId={WS} />
      {/* The REAL app shell carries the REAL toast host (never mocked, never
          imported directly — PM option A, REAIM-toast-import.md). Whatever the
          app tells the person appears there. */}
      <AppShell />
    </QueryClientProvider>,
  )
}

/** The real user path: the person activates the entry (§7.6 target). */
function activateEntry(target: Parameters<typeof openNotificationTarget>[0]): boolean {
  return openNotificationTarget(target, vi.fn() as unknown as Navigate)
}

beforeEach(() => {
  // Healthy defaults: the server holds the objects; each test states exactly
  // what its server serves for the FRESH load (via deferredRejection).
  vi.mocked(fetchTasks).mockResolvedValue([])
  vi.mocked(fetchTask).mockResolvedValue(makeTask())
  vi.mocked(fetchPlans).mockResolvedValue([])
  vi.mocked(fetchPlan).mockResolvedValue(makePlan())
  vi.mocked(fetchAgents).mockResolvedValue([])
  vi.mocked(fetchSubtasks).mockResolvedValue([])
  vi.mocked(fetchWorkspaces).mockResolvedValue([shellWorkspace()])
  vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(makeDelegation())
  vi.mocked(fetchTaskEvidence).mockResolvedValue([])
  vi.mocked(fetchTaskVerdicts).mockResolvedValue([])
  // The shell's own fetches (the gone-task file's same resolutions).
  vi.mocked(fetchAppState).mockResolvedValue(APP_STATE_OK)
  vi.mocked(fetchNotifications).mockResolvedValue(NOTIFICATIONS_EMPTY)
  vi.mocked(fetchSessions).mockResolvedValue([])
  vi.mocked(fetchGodMode).mockResolvedValue({ enabled: false, available: false, supported: true, persisted: false })
  vi.mocked(useActiveWorkspace).mockReturnValue(shellWorkspace())
  useUiStore.setState({ toasts: [], notificationTaskFocus: null })
  useWorkspacesStore.setState({ activeWorkspaceId: WS, activePlanId: null, activeTags: [] })
})

/**
 * Shared body for the four cases. The flow is settled deterministically: the
 * fresh load is a deferred promise, the test rejects it inside act(), and the
 * production decision handler runs during that settle — so by the time the
 * oracle query runs, a wrongly-classified error would already have rendered
 * its toast through the real host (the "wait long enough" requirement, met
 * without polling). Positive controls on the same render: the destination is
 * still mounted (tasks heading) and the fresh load ran once, through the
 * normal REST call, naming exactly the entry's object (spec line 708).
 */
async function activateWithFailingFreshLoad(options: {
  target: Parameters<typeof openNotificationTarget>[0]
  load: (id: string) => { promise: Promise<never>; reject: () => void }
  mockFn: ReturnType<typeof vi.fn>
  expectedId: string
}) {
  const failure = options.load(options.expectedId)
  options.mockFn.mockImplementationOnce(() => failure.promise)

  const activated = activateEntry(options.target)
  expect(activated).toBe(true) // §7.6: required ids present → usable target

  // Positive control (line 708): the destination loads the object through the
  // normal authenticated REST call — exactly one fresh load, naming exactly
  // the entry's id (first call; later calls belong to the opened detail).
  await waitFor(() => {
    expect(options.mockFn.mock.calls[0]).toEqual([options.expectedId])
  })

  // Settle the fresh load and the production decision hanging off it. The
  // .then handler was attached before this catch, so it runs first inside
  // this act; any wrongly-shown toast is rendered before act returns.
  await act(async () => {
    failure.reject()
    await failure.promise.catch(() => {})
  })

  // Positive control on the same render: the destination screen is still
  // mounted and RTL queries are live on this document.
  expect(screen.getByTestId('tasks-heading')).toBeInTheDocument()
}

describe('a notification target whose fresh load fails with a NON-404 error (TEAM-B-02d, mutant M3)', () => {
  it('case 1: a task target whose fresh load answers HTTP 500 never shows "This task no longer exists."', async () => {
    // The entry exists because the task existed when it was listed.
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ id: ERR_TASK, title: ERR_TASK_TITLE })])
    renderTasksPanelWithToastHost()
    expect(await screen.findByTestId('tasks-heading')).toBeInTheDocument()
    expect((await screen.findAllByText(ERR_TASK_TITLE)).length).toBeGreaterThan(0)

    await activateWithFailingFreshLoad({
      target: { screen: 'task', workspace_id: WS, task_id: ERR_TASK },
      load: () => deferredRejection(SERVER_ERROR()),
      mockFn: vi.mocked(fetchTask) as unknown as ReturnType<typeof vi.fn>,
      expectedId: ERR_TASK,
    })

    // Oracle — spec line 708: the gone text is shown on 404; a 500 is not 404.
    expect(screen.queryByText(TASK_GONE_TEXT)).not.toBeInTheDocument()
    // Stronger form of the same oracle: no variant of the gone sentence (e.g.
    // a task/plan text swap) appears anywhere.
    expect(screen.queryByText(/no longer exists/)).not.toBeInTheDocument()
  })

  it('case 2: a plan target whose fresh load answers HTTP 500 never shows "This plan no longer exists."', async () => {
    vi.mocked(fetchPlans).mockResolvedValue([makePlan({ id: ERR_PLAN, title: ERR_PLAN_TITLE })])
    renderTasksPanelWithToastHost()
    expect(await screen.findByTestId('tasks-heading')).toBeInTheDocument()
    expect((await screen.findAllByText(ERR_PLAN_TITLE)).length).toBeGreaterThan(0)

    await activateWithFailingFreshLoad({
      target: { screen: 'plan', workspace_id: WS, plan_id: ERR_PLAN },
      load: () => deferredRejection(SERVER_ERROR()),
      mockFn: vi.mocked(fetchPlan) as unknown as ReturnType<typeof vi.fn>,
      expectedId: ERR_PLAN,
    })

    // Oracle — spec line 708 with line 693's exact plan text.
    expect(screen.queryByText(PLAN_GONE_TEXT)).not.toBeInTheDocument()
    expect(screen.queryByText(/no longer exists/)).not.toBeInTheDocument()
  })

  it('case 3: a task target whose fresh load fails at the transport (network) never shows "This task no longer exists."', async () => {
    vi.mocked(fetchTasks).mockResolvedValue([makeTask({ id: ERR_TASK, title: ERR_TASK_TITLE })])
    renderTasksPanelWithToastHost()
    expect(await screen.findByTestId('tasks-heading')).toBeInTheDocument()
    expect((await screen.findAllByText(ERR_TASK_TITLE)).length).toBeGreaterThan(0)

    await activateWithFailingFreshLoad({
      target: { screen: 'task', workspace_id: WS, task_id: ERR_TASK },
      load: () => deferredRejection(NETWORK_ERROR()),
      mockFn: vi.mocked(fetchTask) as unknown as ReturnType<typeof vi.fn>,
      expectedId: ERR_TASK,
    })

    // Oracle — spec line 708: the gone text is bound to 404; a transport
    // failure (ApiError status 0, the real api's network shape) is not 404.
    expect(screen.queryByText(TASK_GONE_TEXT)).not.toBeInTheDocument()
    expect(screen.queryByText(/no longer exists/)).not.toBeInTheDocument()
  })

  it('case 4: a plan target whose fresh load fails at the transport (network) never shows "This plan no longer exists."', async () => {
    vi.mocked(fetchPlans).mockResolvedValue([makePlan({ id: ERR_PLAN, title: ERR_PLAN_TITLE })])
    renderTasksPanelWithToastHost()
    expect(await screen.findByTestId('tasks-heading')).toBeInTheDocument()
    expect((await screen.findAllByText(ERR_PLAN_TITLE)).length).toBeGreaterThan(0)

    await activateWithFailingFreshLoad({
      target: { screen: 'plan', workspace_id: WS, plan_id: ERR_PLAN },
      load: () => deferredRejection(NETWORK_ERROR()),
      mockFn: vi.mocked(fetchPlan) as unknown as ReturnType<typeof vi.fn>,
      expectedId: ERR_PLAN,
    })

    // Oracle — spec line 708 with line 693's exact plan text.
    expect(screen.queryByText(PLAN_GONE_TEXT)).not.toBeInTheDocument()
    expect(screen.queryByText(/no longer exists/)).not.toBeInTheDocument()
  })
})
