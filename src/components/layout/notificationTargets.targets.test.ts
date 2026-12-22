// notificationTargets.targets.test.ts — gate round 1 U7 + U9 (architect F5 /
// code-reviewer F4): the §7.6 target halves the centre/pop-up opener owns.
//
// ORACLE: notifications spec §7.6 (targets table), with the Chief
// Architect's 12:00Z-dated clarification (U7, red12b brief item 4):
// "A task target with a run opens the run's chat; without a run, or when the
// run is gone, it opens the task." That sentence states the same oracle the
// pins below enforce:
//   - task row: required ids `workspace_id`, `task_id`; `run_id` + `session_id`
//     when a run exists; "Opens the task without the run when the run is gone"
//     — so WITH a run the destination is the run's session (a run lives in a
//     session; the developer's round-6 fix looks the run up in the task's run
//     history and opens the run's chat, the same route Run history's
//     "Open in Chat" uses), and WITHOUT one (or when the run or its chat is
//     gone) the fallback opens the task itself;
//   - knowledge_base row: required ids `workspace_id`, `root_path`,
//     `collection_id` — a target missing one does not open. The identity
//     CHECK's user-visible outcome (exact "no longer available here." text,
//     stays put, does not open) is pinned end-to-end in
//     src/components/library/notificationTarget.kb-gone.test.ts through the
//     real opener chain.
// Never the code under test.
//
// MOCK BOUNDARY: '@/lib/api' (the REST client: the run-history lookup and the
// session detail check live behind it) and the Library opener module (it owns
// the panel-store side effects). The navigate double is a plain vi.fn(): the
// unit takes the router's navigate as a parameter, so the router needs no
// mocking at all. The ui store is real.

import { beforeEach, describe, expect, it, vi } from 'vitest'

const openLibraryAtMock = vi.hoisted(() => vi.fn())
const apiMocks = vi.hoisted(() => ({
  fetchTaskRuns: vi.fn<(taskId: string) => Promise<unknown[]>>(),
  fetchSessionDetail: vi.fn<(sessionId: string) => Promise<unknown>>(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchTaskRuns: (taskId: string) => apiMocks.fetchTaskRuns(taskId),
    fetchSessionDetail: (sessionId: string) => apiMocks.fetchSessionDetail(sessionId),
  }
})

vi.mock('@/components/library/openLibraryAt', () => ({
  openLibraryAt: openLibraryAtMock,
}))

import { openNotificationTarget } from '@/components/notifications/notificationTargets'
import { useUiStore } from '@/store/ui'
import type { NotificationTarget } from '@/lib/api/generated/asyncapi-types'

/** One TaskRun record (generated TaskRun shape) for the run-history lookup. */
function runRecord(runId: string, sessionId: string) {
  return {
    run_id: runId,
    task_id: 'task-9',
    status: 'failed' as const,
    session_id: sessionId,
    started_at: '2026-01-01T00:00:00Z',
    ended_at: null,
  }
}

beforeEach(() => {
  openLibraryAtMock.mockClear()
  apiMocks.fetchTaskRuns.mockReset()
  apiMocks.fetchSessionDetail.mockReset()
  // Happy defaults: the run history holds the run, its chat answers.
  apiMocks.fetchTaskRuns.mockResolvedValue([runRecord('run-4', 'sess-run-4')])
  apiMocks.fetchSessionDetail.mockResolvedValue({})
  useUiStore.setState({ notificationTaskFocus: null })
})

describe('§7.6 task target — run present opens the run, run absent falls back (gate1 U7)', () => {
  it("a target carrying run_id + session_id opens the run's session", async () => {
    const navigate = vi.fn()
    const target: NotificationTarget = {
      screen: 'task',
      workspace_id: 'ws-1',
      task_id: 'task-9',
      run_id: 'run-4',
      session_id: 'sess-run-4',
    }

    const opened = openNotificationTarget(target, navigate)
    expect(opened, '§7.6: the target carries every required id, so it opens').toBe(true)
    await vi.waitFor(() => {
      expect(
        navigate,
        "§7.6 line 692: a task target with run_id + session_id opens the run's session (the run's chat)",
      ).toHaveBeenCalledWith(
        expect.objectContaining({ to: '/sessions/$sessionId', params: { sessionId: 'sess-run-4' } }),
      )
    })
    expect(
      navigate,
      '§7.6: the run-present target must not take the task fallback route',
    ).not.toHaveBeenCalledWith(expect.objectContaining({ to: '/workspaces/$workspaceId/chat' }))
    expect(
      apiMocks.fetchTaskRuns,
      '§7.6 line 708: the run is looked up through the normal authenticated REST call, never trusted from the carried id alone',
    ).toHaveBeenCalledWith('task-9')
  })

  it('the run no longer in the task history falls back to the task ("Opens the task without the run when the run is gone")', async () => {
    // The target names run-4, but the run history no longer holds it.
    apiMocks.fetchTaskRuns.mockResolvedValue([runRecord('run-OTHER', 'sess-other')])
    const navigate = vi.fn()
    const target: NotificationTarget = {
      screen: 'task',
      workspace_id: 'ws-1',
      task_id: 'task-9',
      run_id: 'run-4',
      session_id: 'sess-run-4',
    }

    const opened = openNotificationTarget(target, navigate)
    expect(opened, '§7.6: the target carries the task rows required ids, so it opens').toBe(true)
    await vi.waitFor(() => {
      expect(
        navigate,
        '§7.6: the gone run falls back to the task in its workspace',
      ).toHaveBeenCalledWith(
        expect.objectContaining({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: 'ws-1' } }),
      )
    })
    expect(
      useUiStore.getState().notificationTaskFocus,
      '§7.6: the fallback carries the task identity to its destination',
    ).toEqual({ workspaceId: 'ws-1', taskId: 'task-9' })
    expect(
      navigate,
      '§7.6: the gone run must not open a session',
    ).not.toHaveBeenCalledWith(expect.objectContaining({ to: '/sessions/$sessionId' }))
  })

  it('the run chat 404 falls back to the task too (§7.6 line 708: navigation never trusts a carried id)', async () => {
    const { ApiError } = await import('@/lib/api-error')
    apiMocks.fetchSessionDetail.mockRejectedValue(new ApiError(404, 'session gone'))
    const navigate = vi.fn()
    const target: NotificationTarget = {
      screen: 'task',
      workspace_id: 'ws-1',
      task_id: 'task-9',
      run_id: 'run-4',
      session_id: 'sess-run-4',
    }

    const opened = openNotificationTarget(target, navigate)
    expect(opened, '§7.6: the target carries the task rows required ids, so it opens').toBe(true)
    await vi.waitFor(() => {
      expect(
        navigate,
        '§7.6: the gone chat falls back to the task in its workspace',
      ).toHaveBeenCalledWith(
        expect.objectContaining({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: 'ws-1' } }),
      )
    })
    expect(
      useUiStore.getState().notificationTaskFocus,
      '§7.6: the fallback carries the task identity to its destination',
    ).toEqual({ workspaceId: 'ws-1', taskId: 'task-9' })
  })

  it('a task-only target falls back to the task itself, with no run lookup (§7.6)', () => {
    const navigate = vi.fn()
    const target: NotificationTarget = {
      screen: 'task',
      workspace_id: 'ws-1',
      task_id: 'task-9',
    }

    const opened = openNotificationTarget(target, navigate)
    expect(opened, '§7.6: the target carries the task rows required ids, so it opens').toBe(true)
    expect(
      navigate,
      '§7.6: the fallback opens the task in its workspace (no run to open)',
    ).toHaveBeenCalledWith(
      expect.objectContaining({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: 'ws-1' } }),
    )
    expect(
      useUiStore.getState().notificationTaskFocus,
      '§7.6: the fallback carries the task identity to its destination',
    ).toEqual({ workspaceId: 'ws-1', taskId: 'task-9' })
    expect(
      apiMocks.fetchTaskRuns,
      '§7.6: a target without run ids does not consult the run history',
    ).not.toHaveBeenCalled()
  })
})

describe('§7.6 knowledge_base target — required ids (gate1 U9)', () => {
  it('a KB target missing the required collection_id does not open and nothing moves', () => {
    const navigate = vi.fn()
    const target: NotificationTarget = {
      screen: 'knowledge_base',
      workspace_id: 'ws-1',
      root_path: 'kb-folder',
      // no collection_id — §7.6 lists it among the KB row's required ids.
    }

    const opened = openNotificationTarget(target, navigate)
    expect(
      opened,
      'BLOCKED: §7.6 required ids not enforced — a knowledge_base target without collection_id must not open',
    ).toBe(false)
    expect(navigate, '§7.6: nothing moves for a target missing a required id').not.toHaveBeenCalled()
    expect(openLibraryAtMock, '§7.6: the Library is not opened').not.toHaveBeenCalled()
  })
})

// Round 9 N3 (Mac silent-failure review; §7.6 line 692 as scoped by the
// round-9 commit): the task fallback is for a GONE run only — missing from
// the run history, its chat 404, or the task 404. Any OTHER lookup failure
// (a 500, the network) is not "gone": the run's chat opens and its screen
// shows its own load error, so the failure stays visible instead of being
// swallowed into a task the notification never named.
describe('round 9 N3: only a gone run falls back — other lookup errors open the run’s chat', () => {
  const target: NotificationTarget = {
    screen: 'task',
    workspace_id: 'ws-1',
    task_id: 'task-9',
    run_id: 'run-4',
    session_id: 'sess-run-4',
  }

  it('the run-history lookup failing with 500 opens the run’s chat, not the task', async () => {
    const { ApiError } = await import('@/lib/api-error')
    apiMocks.fetchTaskRuns.mockRejectedValue(new ApiError(500, 'store unavailable'))
    const navigate = vi.fn()

    const opened = openNotificationTarget(target, navigate)
    expect(opened, '§7.6: the target carries every required id, so it opens').toBe(true)
    await vi.waitFor(() => {
      expect(
        navigate,
        'BLOCKED: N3 not implemented — a 500 lookup fell back to the task, swallowing the error',
      ).toHaveBeenCalledWith(
        expect.objectContaining({ to: '/sessions/$sessionId', params: { sessionId: 'sess-run-4' } }),
      )
    })
    expect(
      navigate,
      '§7.6: no task fallback for an error that is not "gone"',
    ).not.toHaveBeenCalledWith(expect.objectContaining({ to: '/workspaces/$workspaceId/chat' }))
    expect(
      useUiStore.getState().notificationTaskFocus,
      'and no task identity is handed to any destination',
    ).toBeNull()
  })

  it('the run chat answering 500 (the run IS in history) opens the run’s chat the same way', async () => {
    const { ApiError } = await import('@/lib/api-error')
    apiMocks.fetchSessionDetail.mockRejectedValue(new ApiError(500, 'chat unavailable'))
    const navigate = vi.fn()

    const opened = openNotificationTarget(target, navigate)
    expect(opened, '§7.6: the target carries every required id, so it opens').toBe(true)
    await vi.waitFor(() => {
      expect(
        navigate,
        'BLOCKED: N3 not implemented — a 500 chat check fell back to the task',
      ).toHaveBeenCalledWith(
        expect.objectContaining({ to: '/sessions/$sessionId', params: { sessionId: 'sess-run-4' } }),
      )
    })
    expect(
      navigate,
      '§7.6: no task fallback for an error that is not "gone"',
    ).not.toHaveBeenCalledWith(expect.objectContaining({ to: '/workspaces/$workspaceId/chat' }))
  })
})
