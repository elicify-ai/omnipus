// Going from one workspace to another and straight back, while the first is
// still loading, opens the first one without another click. Only HTTP and the
// socket are replaced.
import { describe, expect, it } from 'vitest'
import { useWorkspacesStore } from './workspacesStore'
import { useSessionStore } from './session'
import { WS, FIRST_MAIN, wire, workspace, json, http, held, enter, settle, installEntryLoadingHooks } from '@/test/workspaceEntryLoading'

const OTHER = 'other-workspace'
installEntryLoadingHooks()

function go(workspaceId: string) {
  useWorkspacesStore.getState().setActiveWorkspaceId(workspaceId)
  return enter(undefined, workspaceId)
}

function holdChatList() {
  const list = held(json({ sessions: [wire(FIRST_MAIN)] }))
  http.replies.set('/api/v1/sessions', () => list.promise.then((reply) => reply.clone()))
  http.replies.set(`/api/v1/workspaces/${OTHER}`, () => json({ ...workspace(), id: OTHER }))
  return () => list.resolve(json({ sessions: [wire(FIRST_MAIN)] }))
}

const attached = [[{ type: 'attach_session', session_id: FIRST_MAIN }]]

describe('returning to a workspace that is still loading', () => {
  it('opens it, although its first attempt was overtaken by the other workspace', async () => {
    const release = holdChatList()
    const jobs = [go(WS)]
    await settle()
    jobs.push(go(OTHER))
    await settle()
    jobs.push(go(WS))
    await settle()
    release()
    await Promise.all(jobs)
    expect(useSessionStore.getState().workspaceEntry).toMatchObject({ status: 'welcome', sessionId: FIRST_MAIN })
    expect(useSessionStore.getState().activeSessionId).toBe(FIRST_MAIN)
    expect(useSessionStore.getState().resolvingSessionForWorkspace).toEqual({})
    expect(http.send.mock.calls).toEqual(attached)
  })

  it('a second click on the workspace that is loading starts nothing twice', async () => {
    const release = holdChatList()
    const jobs = [go(WS)]
    await settle()
    const requests = [...http.paths]
    jobs.push(go(WS))
    await settle()
    expect(http.paths).toEqual(requests)
    release()
    await Promise.all(jobs)
    expect(http.paths).toEqual(requests)
    expect(useSessionStore.getState().activeSessionId).toBe(FIRST_MAIN)
    expect(http.send.mock.calls).toEqual(attached)
  })
})
