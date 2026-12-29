/** FR-107 discovery, FR-004 newer intent and shared page-load requests.
 * One sixteen-page roots walk, not two. The same screen keys must retain
 * fresh data, await invalidated data and recover from unavailable preparation.
 */
import { describe, expect, it, vi } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'
import { useQuery } from '@tanstack/react-query'
import { fetchAgents, fetchSessions, fetchWorkspace, workspacesQueryKeys } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { sessionsQueryOptions } from '@/lib/sessionQueries'
import { logDiagnostic } from '@/lib/telemetry'
import { useSessionStore } from './session'
import { useUiStore } from './ui'
import {
  WS, EXACT, FIRST_MAIN, SECOND_MAIN, wire, workspace, agent, json, http,
  held, enter, settle, wrapper, installEntryLoadingHooks,
} from '@/test/workspaceEntryLoading'

vi.mock('@/lib/telemetry', async original => ({
  ...await original<typeof import('@/lib/telemetry')>(), logDiagnostic: vi.fn(),
}))
installEntryLoadingHooks()

function expectWelcome(id = FIRST_MAIN, agentId = 'first') {
  expect(useSessionStore.getState().workspaceEntry).toEqual({
    status: 'welcome', sessionId: id, agentId, sendEnabled: true, acknowledged: false,
  })
  expect(http.send.mock.calls).toEqual([[{ type: 'attach_session', session_id: id }]])
}

describe('workspace discovery shares existing screen queries', () => {
  it.each(['screen-first', 'entry-first'] as const)('%s: sixteen session pages are walked once, not twice', async (order) => {
    const first = held(json({ sessions: [wire('root-0')], next_cursor: '1' }))
    http.replies.set('/api/v1/sessions', url => {
      const offset = Number(url.searchParams.get('offset') ?? 0)
      if (offset === 0) return first.promise.then(reply => reply.clone())
      return json({ sessions: [wire(`root-${offset}`)], ...(offset < 15 ? { next_cursor: String(offset + 1) } : {}) })
    })
    const observe = () => renderHook(() => useQuery(sessionsQueryOptions), { wrapper })
    let observer: ReturnType<typeof observe>
    let job: Promise<void>
    if (order === 'screen-first') { observer = observe(); job = enter() }
    else { job = enter(); await settle(); observer = observe() }
    await settle()
    expect(http.paths.filter(path => path === '/api/v1/sessions?limit=200'), 'both consumers join page zero').toHaveLength(1)
    first.resolve(json({ sessions: [wire('root-0')], next_cursor: '1' }))
    await job
    await waitFor(() => expect(observer.result.current.data?.map(item => item.id)).toEqual(Array.from({ length: 16 }, (_, index) => `root-${index}`)))
    expect(http.paths.filter(path => path.startsWith('/api/v1/sessions')), 'sixteen pages, each exactly once').toEqual([
      '/api/v1/sessions?limit=200', ...Array.from({ length: 15 }, (_, index) => `/api/v1/sessions?limit=200&offset=${index + 1}`),
    ])
    expect(queryClient.getQueryData(['sessions'])).toBe(observer.result.current.data)
    expectWelcome()
  })

  it.each(['screen-first', 'entry-first'] as const)('%s: workspace detail uses the screen key and one pending HTTP request', async (order) => {
    const pending = held(json(workspace()))
    http.replies.set(`/api/v1/workspaces/${WS}`, () => pending.promise.then(reply => reply.clone()))
    const observe = () => renderHook(() => useQuery({ queryKey: workspacesQueryKeys.detail(WS), queryFn: () => fetchWorkspace(WS), staleTime: 30_000 }), { wrapper })
    let observer: ReturnType<typeof observe>
    let job: Promise<void>
    if (order === 'screen-first') { observer = observe(); job = enter() }
    else { job = enter(); await settle(); observer = observe() }
    await settle()
    expect(http.paths.filter(path => path === `/api/v1/workspaces/${WS}`)).toHaveLength(1)
    expect(http.send.mock.calls, 'welcome still requires the workspace answer').toEqual([])
    pending.resolve(json(workspace()))
    await job
    await waitFor(() => expect(observer.result.current.data).toEqual(workspace()))
    expect(queryClient.getQueryData(workspacesQueryKeys.detail(WS))).toBe(observer.result.current.data)
    expectWelcome()
  })

  it('fresh roots and agents are reused, but a team changed within 30 seconds opens its current first member', async () => {
    await Promise.all([
      queryClient.fetchQuery({ queryKey: ['sessions'], queryFn: () => fetchSessions(), staleTime: 15_000 }),
      queryClient.fetchQuery({ queryKey: workspacesQueryKeys.detail(WS), queryFn: () => fetchWorkspace(WS), staleTime: 30_000 }),
      queryClient.fetchQuery({ queryKey: ['agents'], queryFn: fetchAgents, staleTime: 30_000 }),
    ])
    const key = workspacesQueryKeys.detail(WS)
    expect(queryClient.getQueryData(key)).toEqual(workspace())
    expect(Date.now() - queryClient.getQueryState(key)!.dataUpdatedAt, 'the old team is still inside the screen cache window').toBeLessThan(30_000)
    const changed = { ...workspace(), core_team: ['second', 'first'] }
    http.replies.set(`/api/v1/workspaces/${WS}`, () => json(changed))
    http.paths = []
    await enter()
    expectWelcome(SECOND_MAIN, 'second')
    expect(http.paths, 'only the current team needs a new read').toEqual([`/api/v1/workspaces/${WS}`])
    expect(queryClient.getQueryData(key)).toEqual(changed)
  })

  it.each(['sessions', 'workspace'] as const)('invalidated %s is requested and awaited instead of deciding from cached data', async (input) => {
    const key = input === 'sessions' ? ['sessions'] : workspacesQueryKeys.detail(WS)
    await queryClient.fetchQuery({ queryKey: ['sessions'], queryFn: () => fetchSessions(), staleTime: 15_000 })
    await queryClient.fetchQuery({ queryKey: workspacesQueryKeys.detail(WS), queryFn: () => fetchWorkspace(WS), staleTime: 30_000 })
    await queryClient.invalidateQueries({ queryKey: key, exact: true })
    const changedWorkspace = { ...workspace(), core_team: ['second', 'first'] }
    const body = input === 'sessions' ? { sessions: [wire('replacement-root')] } : changedWorkspace
    const pending = held(json(body))
    http.paths = []
    const path = input === 'sessions' ? '/api/v1/sessions?limit=200' : `/api/v1/workspaces/${WS}`
    http.replies.set(path.split('?')[0], () => pending.promise.then(reply => reply.clone()))
    const job = enter()
    await settle()
    expect(http.paths.filter(request => request === path)).toEqual([path])
    expect(http.send.mock.calls, 'invalidated input is a decision barrier').toEqual([])
    pending.resolve(json(body))
    await job
    if (input === 'sessions') {
      expect(queryClient.getQueryData<Array<{ id: string }>>(['sessions'])?.map(item => item.id)).toEqual(['replacement-root'])
      expectWelcome()
    } else {
      expect(queryClient.getQueryData(workspacesQueryKeys.detail(WS))).toEqual(changedWorkspace)
      expectWelcome(SECOND_MAIN, 'second')
    }
  })
})

describe('shared discovery keeps unavailable and superseded states honest', () => {
  it('Retry rereads failed preparation and opens the repaired first member, never the next member', async () => {
    const reason = 'The main chat could not be prepared. Check storage and retry.'
    http.replies.set(`/api/v1/workspaces/${WS}`, () => json({
      ...workspace(), member_configs: { first: { main_session_error: reason }, second: { main_session_id: SECOND_MAIN } },
    }))
    await enter()
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'unavailable', sessionId: null, sendEnabled: false, acknowledged: false, retry: true, mainSessionError: reason,
    })
    expect(http.send.mock.calls, 'no skip to the second member').toEqual([])
    http.replies.set(`/api/v1/workspaces/${WS}`, () => json(workspace()))
    await enter()
    expect(http.paths.filter(path => path === `/api/v1/workspaces/${WS}`), 'Retry must ask the server to prepare the main again').toHaveLength(2)
    expectWelcome()
  })

  it('healthy empty discovery remains the Set up a team state', async () => {
    http.replies.set('/api/v1/agents', () => json([agent('not-a-member')]))
    await enter()
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'empty-team', sessionId: null, sendEnabled: false, acknowledged: false, setupOffer: true,
    })
    expect(http.send.mock.calls).toEqual([])
    expect(queryClient.getQueryData(['agents'])).toEqual([agent('not-a-member')])
    expect(queryClient.getQueryData(workspacesQueryKeys.detail(WS))).toEqual(workspace())
  })

  it.each(['agents', 'workspace'] as const)('superseded discovery retains late %s diagnostics without replacing the newer exact chat', async (resource) => {
    const pending = held(json(resource === 'agents' ? [agent()] : workspace()))
    const path = resource === 'agents' ? '/api/v1/agents' : `/api/v1/workspaces/${WS}`
    http.replies.set(path, () => pending.promise.then(reply => reply.clone()))
    const warning = vi.spyOn(console, 'warn').mockImplementation(() => undefined)
    const unhandled = vi.fn()
    window.addEventListener('unhandledrejection', unhandled)
    process.on('unhandledRejection', unhandled)
    try {
      const older = enter()
      await settle()
      let finished = false
      void enter(EXACT).then(() => { finished = true })
      await settle()
      expect(finished, 'new exact entry is independent of older discovery').toBe(true)
      expect(useSessionStore.getState().activeSessionId).toBe(EXACT)
      pending.resolve(json({ error: 'unavailable' }, 503))
      await older
      await settle()
      const fields = { workspaceId: WS, resource, errorName: 'ApiError' }
      expect(warning).toHaveBeenCalledWith('[session] workspace entry input failed', fields)
      expect(logDiagnostic).toHaveBeenCalledWith('sessionWorkspaceEntryLoadFailed', fields)
      expect(unhandled).not.toHaveBeenCalled()
      expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'exact', acknowledged: false })
      expect(useSessionStore.getState().sessionByWorkspace[WS]).toEqual({ id: EXACT, type: 'main', title: 'Saved conversation', agentId: 'first' })
      expect(useUiStore.getState().toasts).toEqual([])
      expect(http.send.mock.calls).toEqual([[{ type: 'attach_session', session_id: EXACT }]])
      expect(http.paths.filter(request => request === path)).toHaveLength(1)
    } finally {
      window.removeEventListener('unhandledrejection', unhandled)
      process.removeListener('unhandledRejection', unhandled)
    }
  })
})
