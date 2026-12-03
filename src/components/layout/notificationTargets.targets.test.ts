// notificationTargets.targets.test.ts — gate round 1 U7 + U9 (architect F5 /
// code-reviewer F4): the §7.6 target halves the centre/pop-up opener owns.
//
// ORACLE: notifications spec §7.6 (targets table):
//   - task row: required ids `workspace_id`, `task_id`; `run_id` + `session_id`
//     when a run exists; "Opens the task without the run when the run is gone"
//     — so WITH a run the destination is the run's session (a run lives in a
//     session; the store's own NotifItem.sessionId shortcut reads
//     "chat targets and task runs"), and WITHOUT one the fallback opens the
//     task itself;
//   - knowledge_base row: required ids include `collection_id` — the carried
//     identity the destination must check against the collection the path now
//     holds (the destination half lives in openLibraryAt.kb-identity.test.ts).
// Never the code under test.
//
// MOCK BOUNDARY: only the Library opener module is replaced — it owns the
// panel-store side effects and is itself under test in
// src/components/library/openLibraryAt.kb-identity.test.ts. The navigate
// double is a plain vi.fn(): openNotificationTarget takes the router's
// navigate as a parameter, so the router needs no mocking at all. The ui
// store is real.

import { beforeEach, describe, expect, it, vi } from 'vitest'

const openLibraryAtMock = vi.hoisted(() => vi.fn())

vi.mock('@/components/library/openLibraryAt', () => ({
  openLibraryAt: openLibraryAtMock,
}))

import { openNotificationTarget } from '@/components/notifications/notificationTargets'
import { useUiStore } from '@/store/ui'
import type { NotificationTarget } from '@/lib/api/generated/asyncapi-types'

beforeEach(() => {
  openLibraryAtMock.mockClear()
  useUiStore.setState({ notificationTaskFocus: null })
})

describe('§7.6 task target — run present opens the run, run absent falls back (gate1 U7)', () => {
  it("a target carrying run_id + session_id opens the run's session", () => {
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
    expect(
      navigate,
      "BLOCKED: gate1 U7 not implemented — a task target with run_id + session_id must open the run's session, not fall back to the task list",
    ).toHaveBeenCalledWith(
      expect.objectContaining({ to: '/sessions/$sessionId', params: { sessionId: 'sess-run-4' } }),
    )
    expect(
      navigate,
      '§7.6: the run-present target must not take the task fallback route',
    ).not.toHaveBeenCalledWith(expect.objectContaining({ to: '/workspaces/$workspaceId/chat' }))
  })

  it('a task-only target falls back to the task itself ("Opens the task without the run when the run is gone")', () => {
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
  })
})

describe('§7.6 knowledge_base target — the carried collection identity (gate1 U9)', () => {
  it('hands the carried collection_id to the Library opener', async () => {
    const navigate = vi.fn()
    const target: NotificationTarget = {
      screen: 'knowledge_base',
      workspace_id: 'ws-1',
      root_path: 'kb-folder',
      collection_id: 'collection-A',
    }

    const opened = openNotificationTarget(target, navigate)
    expect(opened, '§7.6: the target carries every required id, so it opens').toBe(true)

    // The opener is imported lazily by the production code — wait for the
    // dynamic import to resolve, then pin the whole request shape.
    await vi.waitFor(() => expect(openLibraryAtMock).toHaveBeenCalledTimes(1))
    expect(
      openLibraryAtMock,
      'BLOCKED: gate1 U9 not implemented — the KB opener is called without the carried collection_id, so it cannot tell a replaced collection from the target one (§7.6: collection_id is a required KB id)',
    ).toHaveBeenCalledWith(
      expect.objectContaining({ workspaceId: 'ws-1', path: 'kb-folder', collectionId: 'collection-A' }),
    )
  })
})
