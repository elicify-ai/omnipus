/**
 * Entry loading: FR-004 / BDD-02.1–02.4, FR-107 and the M3 pointer check.
 * A checked visible chat needs no team. Team-dependent entry must use fresh
 * discovery, retain failures with Retry and never replace a newer intent.
 * Real cache, query observer, agents HTTP adapter, resolver and stores;
 * only REST/socket boundaries and the diagnostic sink are replaced.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import type { Agent, Session, Workspace } from '@/lib/api'
import { fetchAgents, fetchSessionDetail, fetchSessions, fetchWorkspace, logout, workspacesQueryKeys } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { ApiError } from '@/lib/api-error'
import { signOutHere } from '@/lib/signIn'
import { logDiagnostic } from '@/lib/telemetry'
import { workspaceEntryBlocksSend } from '@/lib/nav/workspaceEntry'
import { useAuthStore } from './auth'
import { useChatStore } from './chat'
import { useConnectionStore } from './connection'
import { useSessionStore } from './session'
import { useUiStore } from './ui'
import { useWorkspacesStore } from './workspacesStore'
import { runWorkspaceEntry, supersedeNavigationIntent } from './session/workspaceEntryFlow'
import { availableHistoryDetail } from '../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api')>(),
  fetchSessions: vi.fn(),
  fetchSessionDetail: vi.fn(),
  fetchWorkspace: vi.fn(),
  logout: vi.fn(),
}))
vi.mock('@/lib/telemetry', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/telemetry')>(),
  logDiagnostic: vi.fn(),
}))

const WS = 'workspace'
const EXACT = 'saved-conversation'
const FIRST_MAIN = 'first-main'
const SECOND_MAIN = 'second-main'
const originalOptions = queryClient.getDefaultOptions()
let entries: Promise<void>[] = []
let releases: (() => void)[] = []
let send = vi.fn<(frame: unknown) => boolean>()
let agentsHttp = vi.fn<typeof fetch>()

function agent(id = 'first'): Agent {
  return {
    id, name: id, revision: '1'.repeat(64), type: 'Main', locked: false,
    figure: 'Robot', role: 'general', status: 'idle', soul: '', needs_model: false, memory_enabled: true,
    max_tool_iterations: 50, max_tool_iterations_source: 'global',
    max_tool_iterations_override_ignored: false,
  }
}

function workspace(): Workspace {
  return {
    id: WS, name: 'Workspace', revision: '1'.repeat(64), status: 'active',
    pinned: false, pin_order: 0, task_count: 0,
    created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
    core_team: ['second', 'first'], member_configs: {
      first: { main_session_id: FIRST_MAIN }, second: { main_session_id: SECOND_MAIN },
    },
  }
}

function session(id = EXACT): Session {
  return {
    id, workspace_id: WS, agent_id: 'first', active_agent_id: 'second',
    title: 'Saved conversation', type: 'main', message_count: 1,
    created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
  }
}

function agentResponse(agents: Agent[] = [agent()]): Response {
  return new Response(JSON.stringify(agents), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

function deferred<T>(cleanupValue: T) {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  releases.push(() => resolve(cleanupValue))
  return { promise, resolve, reject }
}

function enter(linkedSessionId?: string): Promise<void> {
  const job = runWorkspaceEntry(WS, linkedSessionId)
  entries.push(job)
  return job
}

function remember(id = EXACT) {
  useSessionStore.getState().setWorkspaceSessionDescriptor(WS, {
    id, type: 'main', title: 'Saved conversation', agentId: 'second',
  })
}

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
}

function observeAgents() {
  return renderHook(() => useQuery({ queryKey: ['agents'], queryFn: fetchAgents }), { wrapper })
}

/** Drain already-ready continuations, never resolve a held network response. */
async function settle() {
  await vi.dynamicImportSettled()
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
}

beforeEach(() => {
  entries = []
  releases = []
  queryClient.clear()
  // No retries at this test's network boundary; production defaults are unchanged.
  queryClient.setDefaultOptions({ ...originalOptions, queries: { ...originalOptions.queries, retry: false } })
  vi.clearAllMocks()
  localStorage.clear()
  useAuthStore.getState().setUsername('first-reader')
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useWorkspacesStore.setState({ activeWorkspaceId: WS })
  useUiStore.setState({ toasts: [] })
  send = vi.fn().mockReturnValue(true)
  useConnectionStore.setState({ connection: { send, isConnected: true } as never, isConnected: true })
  vi.mocked(fetchSessions).mockReset().mockResolvedValue([])
  vi.mocked(fetchWorkspace).mockReset().mockResolvedValue(workspace())
  vi.mocked(fetchSessionDetail).mockReset().mockImplementation(async (id) => {
    if (id === EXACT) return availableHistoryDetail(session())
    throw new ApiError(404, 'Session not found')
  })
  vi.mocked(logout).mockReset().mockResolvedValue(undefined)
  agentsHttp = vi.fn<typeof fetch>().mockResolvedValue(agentResponse())
  vi.stubGlobal('fetch', agentsHttp)
})

afterEach(async () => {
  cleanup()
  supersedeNavigationIntent()
  for (const release of releases) release()
  await Promise.allSettled(entries)
  await settle()
  queryClient.clear()
  queryClient.setDefaultOptions(originalOptions)
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('workspace entry shares agents discovery without blocking a checked chat', () => {
  it.each(['screen-first', 'entry-first'] as const)('%s: concurrent consumers send exactly one agents request', async (order) => {
    const response = deferred(agentResponse())
    agentsHttp.mockImplementation(() => response.promise.then((reply) => reply.clone()))
    let observer: ReturnType<typeof observeAgents>
    let entry: Promise<void>
    if (order === 'screen-first') {
      observer = observeAgents()
      entry = enter()
    } else {
      entry = enter()
      await settle()
      observer = observeAgents()
    }
    await settle()
    expect(agentsHttp, 'one request shared by screen and entry').toHaveBeenCalledTimes(1)
    expect(agentsHttp.mock.calls[0][0]).toBe('/api/v1/agents')
    response.resolve(agentResponse())
    await entry
    await waitFor(() => expect(observer.result.current.data).toEqual([agent()]))
    expect(queryClient.getQueryData(['agents'])).toEqual([agent()])
    expect(useSessionStore.getState().activeSessionId).toBe(FIRST_MAIN)
    expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: FIRST_MAIN }]])
    expect(agentsHttp).toHaveBeenCalledTimes(1)
  })

  it('an invalidated list is fetched again and awaited, not used as the welcome team', async () => {
    queryClient.setQueryData(['agents'], [agent('first')])
    await queryClient.invalidateQueries({ queryKey: ['agents'] })
    const response = deferred(agentResponse([agent('second')]))
    agentsHttp.mockImplementation(() => response.promise.then((reply) => reply.clone()))
    const entry = enter()
    await settle()
    expect(agentsHttp).toHaveBeenCalledTimes(1)
    expect(send.mock.calls, 'outdated first member must not be chosen').toEqual([])
    expect(workspaceEntryBlocksSend(useSessionStore.getState(), WS)).toBe(true)
    response.resolve(agentResponse([agent('second')]))
    await entry
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'welcome', sessionId: SECOND_MAIN, agentId: 'second', sendEnabled: true, acknowledged: false,
    })
    expect(queryClient.getQueryData(['agents'])).toEqual([agent('second')])
    expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: SECOND_MAIN }]])
  })

  it.each(['remembered', 'linked'] as const)('%s exact chat completes with both team requests still unanswered', async (pointer) => {
    const response = deferred(agentResponse())
    const details = deferred(workspace())
    agentsHttp.mockImplementation(() => response.promise.then((reply) => reply.clone()))
    vi.mocked(fetchWorkspace).mockReturnValue(details.promise)
    vi.mocked(fetchSessions).mockResolvedValue([session()])
    if (pointer === 'remembered') remember()
    else remember('older-conversation')
    let completed = false
    void enter(pointer === 'linked' ? EXACT : undefined).then(() => { completed = true })
    await settle()
    expect(completed, 'entry promise ends without either team input').toBe(true)
    expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'exact', acknowledged: false })
    expect(useSessionStore.getState().sessionByWorkspace[WS]).toEqual({
      id: EXACT, type: 'main', title: 'Saved conversation', agentId: 'first',
    })
    expect(useSessionStore.getState().activeAgentId, 'immutable owner, not last responder or stale pointer').toBe('first')
    expect(workspaceEntryBlocksSend(useSessionStore.getState(), WS)).toBe(false)
    expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: EXACT }]])
  })

  it.each(['remembered', 'linked'] as const)('%s chat waits for its own check without reading the session list or team', async (pointer) => {
    const response = deferred(agentResponse())
    const details = deferred(workspace())
    const checked = deferred(availableHistoryDetail(session()))
    agentsHttp.mockImplementation(() => response.promise.then((reply) => reply.clone()))
    vi.mocked(fetchWorkspace).mockReturnValue(details.promise)
    vi.mocked(fetchSessionDetail).mockReturnValue(checked.promise)
    if (pointer === 'remembered') remember()
    let completed = false
    void enter(pointer === 'linked' ? EXACT : undefined).then(() => { completed = true })
    await settle()
    expect(fetchSessionDetail).toHaveBeenCalledExactlyOnceWith(EXACT)
    expect(completed, 'no exact restore before the direct check').toBe(false)
    expect(send.mock.calls).toEqual([])
    checked.resolve(availableHistoryDetail(session()))
    await settle()
    expect(completed, 'checked pointer restores without waiting for the team').toBe(true)
    expect(fetchSessions).not.toHaveBeenCalled()
    expect(fetchWorkspace).not.toHaveBeenCalled()
    expect(agentsHttp).not.toHaveBeenCalled()
    expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'exact', acknowledged: false })
    expect(useSessionStore.getState().activeAgentId).toBe('first')
    expect(useSessionStore.getState().sessionByWorkspace[WS]?.id).toBe(EXACT)
    expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: EXACT }]])
  })

  it('welcome entry waits for agents and then chooses the first conversation member in team order', async () => {
    const response = deferred(agentResponse())
    agentsHttp.mockImplementation(() => response.promise.then((reply) => reply.clone()))
    const entry = enter()
    await settle()
    expect(useSessionStore.getState().workspaceEntry).toBeNull()
    expect(workspaceEntryBlocksSend(useSessionStore.getState(), WS)).toBe(true)
    expect(send.mock.calls).toEqual([])
    response.resolve(agentResponse([agent('first'), agent('second')]))
    await entry
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'welcome', sessionId: SECOND_MAIN, agentId: 'second', sendEnabled: true, acknowledged: false,
    })
    expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: SECOND_MAIN }]])
  })

  it('agents failure keeps the committed chat as a failed attempt and Retry sends a fresh request', async () => {
    remember('deleted-conversation')
    useSessionStore.setState({ activeSessionId: 'committed-conversation', activeAgentId: 'second' })
    agentsHttp.mockResolvedValueOnce(new Response('{"error":"unavailable"}', { status: 503 }))
    await enter()
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'failed-attempt', committed: { sessionId: 'committed-conversation', agentId: 'second' },
      attempted: { sessionId: 'deleted-conversation', sendEnabled: false },
      acknowledged: false, retry: true, fellBack: false,
    })
    expect(useSessionStore.getState().activeSessionId).toBe('committed-conversation')
    expect(useSessionStore.getState().sessionByWorkspace[WS]?.id).toBe('deleted-conversation')
    expect(send.mock.calls).toEqual([])
    const warning = useUiStore.getState().toasts[0]
    expect(warning.message).toBe('Could not restore your last conversation. Retry to try again.')
    expect(warning.action?.label).toBe('Retry')
    warning.action!.onClick()
    await enter()
    expect(agentsHttp).toHaveBeenCalledTimes(2)
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'welcome', sessionId: FIRST_MAIN, agentId: 'first', sendEnabled: true, acknowledged: false,
    })
    expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: FIRST_MAIN }]])
  })

  it.each(['agents', 'workspace'] as const)('late %s failure is warned and diagnosed without replacing the exact chat or rejecting unhandled', async (resource) => {
    const response = deferred(agentResponse())
    const details = deferred(workspace())
    agentsHttp.mockImplementation(() => response.promise.then((reply) => reply.clone()))
    vi.mocked(fetchWorkspace).mockReturnValue(details.promise)
    vi.mocked(fetchSessions).mockResolvedValue([session()])
    enter()
    await settle()
    remember()
    const warning = vi.spyOn(console, 'warn').mockImplementation(() => undefined)
    const unhandled = vi.fn()
    window.addEventListener('unhandledrejection', unhandled)
    process.on('unhandledRejection', unhandled)
    try {
      let completed = false
      void enter(EXACT).then(() => { completed = true })
      await settle()
      expect(completed, 'the exact entry completed before the failure').toBe(true)
      if (resource === 'agents') response.resolve(new Response('{"error":"unavailable"}', { status: 503 }))
      else details.reject(new TypeError('Workspace unavailable'))
      await settle()
      const fields = { workspaceId: WS, resource, errorName: resource === 'agents' ? 'ApiError' : 'TypeError' }
      expect(warning).toHaveBeenCalledExactlyOnceWith('[session] workspace entry input failed', fields)
      expect(logDiagnostic).toHaveBeenCalledWith('sessionWorkspaceEntryLoadFailed', fields)
      expect(unhandled).not.toHaveBeenCalled()
      expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'exact', acknowledged: false })
      expect(useSessionStore.getState().activeSessionId).toBe(EXACT)
      expect(useSessionStore.getState().activeAgentId).toBe('first')
      expect(useUiStore.getState().toasts).toEqual([])
      expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: EXACT }]])
    } finally {
      window.removeEventListener('unhandledrejection', unhandled)
      process.removeListener('unhandledRejection', unhandled)
    }
  })

  it.each(['same-workspace', 'another-workspace'] as const)('%s: a newer linked navigation wins before the older welcome entry receives agents', async (destination) => {
    const response = deferred(agentResponse())
    agentsHttp.mockImplementation(() => response.promise.then((reply) => reply.clone()))
    const older = enter()
    await settle()
    const nextWorkspace = destination === 'same-workspace' ? WS : 'next-workspace'
    useWorkspacesStore.setState({ activeWorkspaceId: nextWorkspace })
    vi.mocked(fetchSessions).mockResolvedValue([{ ...session(), workspace_id: nextWorkspace }])
    vi.mocked(fetchSessionDetail).mockResolvedValue(availableHistoryDetail({ ...session(), workspace_id: nextWorkspace }))
    let completed = false
    const newer = runWorkspaceEntry(nextWorkspace, EXACT).then(() => { completed = true })
    entries.push(newer)
    await settle()
    expect(completed, 'new exact navigation does not join the old team wait').toBe(true)
    expect(useSessionStore.getState().activeSessionId).toBe(EXACT)
    response.resolve(agentResponse())
    await Promise.all([older, newer])
    expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'exact', acknowledged: false })
    expect(useSessionStore.getState().sessionByWorkspace[nextWorkspace]?.id).toBe(EXACT)
    if (destination === 'another-workspace') {
      expect(useSessionStore.getState().sessionByWorkspace[WS], 'losing entry cannot write a remembered pointer either').toBeUndefined()
    }
    expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: EXACT }]])
    expect(agentsHttp).toHaveBeenCalledTimes(1)
  })

  it('sign-out clears completed agents, sessions, individual detail and workspace caches before another account enters', async () => {
    const workspaceKey = workspacesQueryKeys.detail(WS)
    await Promise.all([
      queryClient.fetchQuery({ queryKey: ['agents'], queryFn: fetchAgents }),
      queryClient.fetchQuery({ queryKey: ['sessions'], queryFn: () => fetchSessions() }),
      queryClient.fetchQuery({ queryKey: ['session-detail', EXACT], queryFn: () => fetchSessionDetail(EXACT) }),
      queryClient.fetchQuery({ queryKey: workspaceKey, queryFn: () => fetchWorkspace(WS) }),
    ])
    expect(queryClient.getQueryData(['agents'])).toEqual([agent('first')])
    expect(queryClient.getQueryData(['sessions'])).toEqual([])
    expect(queryClient.getQueryData(['session-detail', EXACT])).toEqual(availableHistoryDetail(session()))
    expect(queryClient.getQueryData(workspaceKey)).toEqual(workspace())
    expect(await signOutHere()).toBeNull()
    for (const key of [['agents'], ['sessions'], ['session-detail', EXACT], workspaceKey]) {
      expect(queryClient.getQueryData(key), `signed-out cache ${JSON.stringify(key)}`).toBeUndefined()
    }
    useAuthStore.getState().setUsername('second-reader')
    agentsHttp.mockResolvedValue(agentResponse([agent('second')]))
    const ownSession = { ...session(SECOND_MAIN), agent_id: 'second' }
    vi.mocked(fetchSessions).mockResolvedValue([ownSession])
    useWorkspacesStore.setState({ activeWorkspaceId: WS })
    useConnectionStore.setState({ connection: { send, isConnected: true } as never, isConnected: true })
    await act(async () => { await enter() })
    expect(agentsHttp).toHaveBeenCalledTimes(2)
    expect(fetchSessions).toHaveBeenCalledTimes(2)
    expect(fetchWorkspace).toHaveBeenCalledTimes(2)
    expect(queryClient.getQueryData(['agents'])).toEqual([agent('second')])
    expect(queryClient.getQueryData(['sessions'])).toEqual([ownSession])
    expect(queryClient.getQueryData(workspaceKey)).toEqual(workspace())
    expect(queryClient.getQueryData(['session-detail', EXACT])).toBeUndefined()
    expect(useSessionStore.getState().activeAgentId).toBe('second')
    expect(useSessionStore.getState().activeSessionId).toBe(SECOND_MAIN)
  })
})
