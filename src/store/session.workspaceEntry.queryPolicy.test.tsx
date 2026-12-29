/** Required entry reads keep their direct-read failure and offline semantics.
 * Real application defaults, HTTP adapters, query observers, stores and entry.
 * Only HTTP and the socket edge are controlled; delay measurements use real time.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderHook, waitFor } from '@testing-library/react'
import { CancelledError, onlineManager, QueryObserver, useQuery } from '@tanstack/react-query'
import { fetchAgents, fetchSessionDetail, fetchSessions, fetchWorkspace, workspacesQueryKeys } from '@/lib/api'
import { queryClient, shouldRetryQuery } from '@/lib/queryClient'
import { workspaceEntryBlocksSend } from '@/lib/nav/workspaceEntry'
import { supersedeNavigationIntent } from '@/store/session/workspaceEntryFlow'
import { useSessionStore } from './session'
import { useUiStore } from './ui'
import {
  WS, EXACT, FIRST_MAIN, wire, detail, workspace, agent, json, http,
  held, enter, settle, wrapper, installEntryLoadingHooks,
} from '@/test/workspaceEntryLoading'

const applicationDefaults = queryClient.getDefaultOptions()
installEntryLoadingHooks()
beforeEach(() => {
  // This file must exercise the app's real retry predicate and delay, not the
  // retry-disabled defaults used by the older HTTP-barrier fixtures.
  queryClient.setDefaultOptions(applicationDefaults)
  expect(queryClient.getDefaultOptions().queries?.retry).toBe(shouldRetryQuery)
  expect(queryClient.getDefaultOptions().queries?.retryDelay).toBe(applicationDefaults.queries?.retryDelay)
})

// `path` is the full address a request must have; `route` is where the fixture answers it.
const inputs = [
  { resource: 'detail', key: ['session-detail', EXACT], path: `/api/v1/sessions/${EXACT}`, route: `/api/v1/sessions/${EXACT}`, read: () => fetchSessionDetail(EXACT), answer: detail() },
  { resource: 'sessions', key: ['sessions'], path: '/api/v1/sessions?limit=200', route: '/api/v1/sessions', read: () => fetchSessions(undefined, undefined, { limit: 200 }), answer: { sessions: [wire(FIRST_MAIN)] } },
  { resource: 'workspace', key: workspacesQueryKeys.detail(WS), path: `/api/v1/workspaces/${WS}`, route: `/api/v1/workspaces/${WS}`, read: () => fetchWorkspace(WS), answer: workspace() },
  { resource: 'agents', key: ['agents'], path: '/api/v1/agents', route: '/api/v1/agents', read: fetchAgents, answer: [agent(), agent('second')] },
] as const

type Input = typeof inputs[number]

function expectOpened(resource: Input['resource']) {
  const exact = resource === 'detail'
  expect(useSessionStore.getState().workspaceEntry).toEqual(exact
    ? { status: 'exact', acknowledged: false }
    : { status: 'welcome', sessionId: FIRST_MAIN, agentId: 'first', sendEnabled: true, acknowledged: false })
  expect(useSessionStore.getState().activeSessionId).toBe(exact ? EXACT : FIRST_MAIN)
  expect(useSessionStore.getState().activeAgentId).toBe('first')
  expect(http.send.mock.calls).toEqual([[{ type: 'attach_session', session_id: exact ? EXACT : FIRST_MAIN }]])
  expect(workspaceEntryBlocksSend(useSessionStore.getState(), WS)).toBe(false)
}

async function checkOfflineRead(input: Input, screenFirst: boolean) {
  const wasOnline = onlineManager.isOnline()
  const pending = held(json(input.answer))
  http.replies.set(input.route, () => pending.promise.then(reply => reply.clone()))
  onlineManager.setOnline(false)
  let finished = false
  let unmount: (() => void) | undefined
  let screenData: (() => unknown) | undefined
  let screenFetchStatus: (() => string) | undefined
  let originalQuery: unknown
  try {
    if (screenFirst) {
      const observer = renderHook(() => useQuery<unknown>({ queryKey: input.key, queryFn: () => input.read() }), { wrapper })
      unmount = observer.unmount
      screenData = () => observer.result.current.data
      screenFetchStatus = () => observer.result.current.fetchStatus
      await settle()
      originalQuery = queryClient.getQueryCache().find({ queryKey: input.key })
      expect(queryClient.getQueryState(input.key)?.fetchStatus, 'precondition: the screen query was paused before any HTTP attempt').toBe('paused')
      expect(http.paths).toEqual([])
    }
    const job = enter(input.resource === 'detail' ? EXACT : undefined)
    void job.then(() => { finished = true })
    await settle()
    expect(onlineManager.isOnline(), 'entry must not falsify the browser network signal').toBe(false)
    expect(http.paths.filter(path => path === input.path), 'a required local-server read starts once even while the browser reports offline').toEqual([input.path])
    expect(http.send.mock.calls, 'the server answer is still required').toEqual([])
    pending.resolve(json(input.answer))
    await job
    expectOpened(input.resource)
    expect(queryClient.getQueryState(input.key)?.status).toBe('success')
    if (screenData) await waitFor(() => expect(screenData!(), 'the direct answer is published to the existing screen cache').toBe(queryClient.getQueryData(input.key)))
    expect(http.paths.filter(path => path === input.path), 'only the entry reads the gateway during the offline phase').toEqual([input.path])
    if (input.resource === 'detail') expect(http.paths).toEqual([input.path])
    expect(useUiStore.getState().toasts).toEqual([])
    if (screenFirst) {
      const beforeReconnect = structuredClone(queryClient.getQueryData(input.key))
      expect(beforeReconnect, 'a real full answer exists before reconnect').not.toBeUndefined()
      expect(queryClient.getQueryCache().find({ queryKey: input.key }), 'entry neither replaces nor cancels the screen query').toBe(originalQuery)
      expect(screenFetchStatus!(), 'manual publication keeps the original screen work paused').toBe('paused')
      onlineManager.setOnline(true)
      await waitFor(() => {
        expect(screenFetchStatus!()).toBe('idle')
        expect(screenData!()).toEqual(beforeReconnect)
      })
      expect(queryClient.getQueryData(input.key), 'the resumed screen read retains the entire normalized answer').toEqual(beforeReconnect)
      expect(http.paths.filter(path => path === input.path), 'one additional screen read is allowed only after reconnect').toEqual([input.path, input.path])
      expectOpened(input.resource)
    }
  } finally {
    pending.resolve(json(input.answer))
    onlineManager.setOnline(wasOnline)
    if (!finished) {
      supersedeNavigationIntent()
      queryClient.clear()
    }
    unmount?.()
  }
}

describe('required entry reads do not wait for browser online status', () => {
  it.each(inputs)('$resource: starts its required read offline without an existing screen query', async (input) => {
    await checkOfflineRead(input, false)
  })

  it.each(inputs)('$resource: entry publishes beside an already-paused screen query, which finishes after reconnect', async (input) => {
    await checkOfflineRead(input, true)
  })
})

describe('one failed discovery read is reported under the real application retry defaults', () => {
  it.each(inputs.filter(input => input.resource !== 'detail'))('$resource: the first failure offers Retry immediately, and only Retry makes the next attempt', async (input) => {
    let reads = 0
    http.replies.set(input.route, () => ++reads === 1 ? json({ error: 'temporarily unavailable' }, 503) : json(input.answer))
    const warning = vi.spyOn(console, 'warn').mockImplementation(() => undefined)
    useSessionStore.setState({ activeSessionId: 'committed-chat', activeAgentId: 'second' })
    let finished = false
    const job = enter()
    void job.then(() => { finished = true })
    try {
      await settle()
      expect(finished, 'a failed read reports now, not after the 1/2/4 second retry delays').toBe(true)
      await job
      expect(useSessionStore.getState().workspaceEntry).toEqual({
        status: 'failed-attempt', committed: { sessionId: 'committed-chat', agentId: 'second' },
        attempted: { sessionId: '', sendEnabled: false }, acknowledged: false, retry: true, fellBack: false,
      })
      expect(useSessionStore.getState().activeSessionId).toBe('committed-chat')
      expect(http.paths.filter(path => path === input.path)).toEqual([input.path])
      expect(http.send.mock.calls).toEqual([])
      expect(warning).toHaveBeenCalledWith('[session] workspace entry input failed', {
        workspaceId: WS, resource: input.resource, errorName: 'ApiError',
      })
      const retry = useUiStore.getState().toasts[0]
      expect(retry.message).toBe('Could not restore your last conversation. Retry to try again.')
      expect(retry.action?.label).toBe('Retry')
      retry.action!.onClick()
      await enter()
      expectOpened(input.resource)
      expect(http.paths.filter(path => path === input.path)).toEqual([input.path, input.path])
      expect(queryClient.getDefaultOptions().queries?.retry).toBe(shouldRetryQuery)
    } finally {
      supersedeNavigationIntent()
      queryClient.clear()
    }
  })
})

describe('screen-owned list cancellation during workspace entry', () => {
  const { key, path, route, read, answer } = inputs[1]
  const requestPaths = () => http.paths.filter(requested => requested === path)
  const failureText = 'Could not restore your last conversation. Retry to try again.'

  const currentListRead = () => queryClient.getQueryCache().find({ queryKey: key })!.promise!

  async function replaceListRead() {
    const cancelled = expect(currentListRead()).rejects.toBeInstanceOf(CancelledError)
    void queryClient.invalidateQueries({ queryKey: key })
    await cancelled
    await settle()
  }

  async function startScreenRefresh() {
    http.replies.set(route, () => json(answer))
    await queryClient.fetchQuery({ queryKey: key, queryFn: read })
    const reads = Array.from({ length: 6 }, () => held(json(answer)))
    let signal!: AbortSignal
    http.replies.set(route, () => reads[requestPaths().length - 2].promise.then(reply => reply.clone()))
    await queryClient.invalidateQueries({ queryKey: key, refetchType: 'none' })
    const screen = new QueryObserver(queryClient, {
      queryKey: key, retry: false,
      // Model a screen that reads its cancellation signal; the transport
      // fixture can still deliver a late reply after the query is stopped.
      queryFn: (context) => { signal = context.signal; return read() },
    })
    const stop = screen.subscribe(() => undefined)
    return { stop, originalRead: currentListRead(), signal, reads }
  }

  it.each(['invalidation', 'last screen leaving'] as const)('recovers a joined refresh stopped by %s without showing a restore error', async (cause) => {
    const screen = await startScreenRefresh()
    try {
      const job = enter()
      await settle()
      expect(requestPaths(), 'one completed read and one still-held screen read').toEqual([path, path])
      expect(http.send.mock.calls).toEqual([])
      const cancelled = expect(screen.originalRead).rejects.toBeInstanceOf(CancelledError)
      const refresh = cause === 'invalidation' ? queryClient.invalidateQueries({ queryKey: key }) : undefined
      if (!refresh) screen.stop()
      await cancelled
      expect(screen.signal.aborted).toBe(true)
      await settle()
      expect(http.send.mock.calls, 'the replacement answer is still required').toEqual([])
      screen.reads[1].resolve(json(answer))
      await job
      await refresh
      expect(useUiStore.getState().toasts.map(toast => toast.message), 'stopping a shared request is not a restore failure').toEqual([])
      expectOpened('sessions')
      expect(requestPaths(), 'one replacement read, not a competing entry read').toEqual([path, path, path])
    } finally {
      screen.stop()
    }
  })

  it('opens the workspace after three consecutive replacements without a restore error', async () => {
    const screen = await startScreenRefresh()
    try {
      const job = enter()
      await settle()
      expect(requestPaths()).toEqual([path, path])
      for (let replacements = 1; replacements <= 3; replacements++) {
        await replaceListRead()
        expect(requestPaths()).toEqual(Array.from({ length: replacements + 2 }, () => path))
      }
      screen.reads[3].resolve(json(answer))
      await job
      expect(useUiStore.getState().toasts.map(toast => toast.message), 'three cancelled reads are not restore failures').toEqual([])
      expectOpened('sessions')
      expect(requestPaths()).toEqual([path, path, path, path, path])
    } finally {
      screen.stop()
    }
  })

  it('reports Retry when the fifth entry read is cancelled without asking a sixth time', async () => {
    const screen = await startScreenRefresh()
    try {
      const job = enter()
      let finished = false
      void job.then(() => { finished = true })
      await settle()
      expect(requestPaths()).toEqual([path, path])
      for (let attempt = 1; attempt < 5; attempt++) {
        await replaceListRead()
        expect(finished, 'a cancellation before the fifth read must not give up').toBe(false)
        expect(useUiStore.getState().toasts).toEqual([])
      }
      const cancelled = expect(currentListRead()).rejects.toBeInstanceOf(CancelledError)
      screen.stop()
      await cancelled
      await settle()
      expect(finished, 'the fifth cancellation must settle the entry').toBe(true)
      expect(useSessionStore.getState().workspaceEntry?.status).toBe('failed-attempt')
      expect(useUiStore.getState().toasts.map(toast => [toast.message, toast.action?.label])).toEqual([[failureText, 'Retry']])
      // One completed seed read plus the five reads the entry was waiting for.
      expect(requestPaths()).toEqual([path, path, path, path, path, path])
      expect(http.send.mock.calls).toEqual([])
    } finally {
      screen.stop()
    }
  })

  it('reports a genuine failed screen response immediately without another automatic read', async () => {
    const screen = await startScreenRefresh()
    try {
      const job = enter()
      let finished = false
      void job.then(() => { finished = true })
      await settle()
      expect(requestPaths()).toEqual([path, path])
      expect(http.send.mock.calls).toEqual([])
      screen.reads[0].resolve(json({ error: 'temporarily unavailable' }, 503))
      await settle()
      expect(finished, 'a real 503 is not treated as cancellation').toBe(true)
      expect(useSessionStore.getState().workspaceEntry?.status).toBe('failed-attempt')
      expect(useUiStore.getState().toasts.map(toast => [toast.message, toast.action?.label])).toEqual([[failureText, 'Retry']])
      expect(requestPaths()).toEqual([path, path])
      expect(http.send.mock.calls).toEqual([])
    } finally {
      screen.stop()
    }
  })

  it('does not ask for the list again when the person has already opened another chat', async () => {
    const screen = await startScreenRefresh()
    try {
      const oldEntry = enter()
      await settle()
      expect(requestPaths()).toEqual([path, path])
      expect(http.send.mock.calls).toEqual([])
      await enter(EXACT)
      expectOpened('detail')
      const cancelled = expect(screen.originalRead).rejects.toBeInstanceOf(CancelledError)
      screen.stop()
      await cancelled
      await settle()
      expect(requestPaths(), 'the departed entry must not replace the cancelled read').toEqual([path, path])
      await oldEntry
      expectOpened('detail')
      expect(useUiStore.getState().toasts).toEqual([])
    } finally {
      screen.stop()
    }
  })
})

describe('a direct offline answer cannot recreate a cleared account cache', () => {
  it.each(inputs)('$resource: clearing the cache while its direct answer is held keeps the old answer detached', async (input) => {
    const wasOnline = onlineManager.isOnline()
    const pending = held(json(input.answer))
    http.replies.set(input.route, () => pending.promise.then(reply => reply.clone()))
    onlineManager.setOnline(false)
    try {
      const job = enter(input.resource === 'detail' ? EXACT : undefined)
      await settle()
      expect(http.paths.filter(path => path === input.path), 'the old account read really started before clearing').toEqual([input.path])
      expect(queryClient.getQueryCache().find({ queryKey: input.key })).not.toBeUndefined()
      supersedeNavigationIntent()
      queryClient.clear()
      expect(queryClient.getQueryCache().getAll()).toEqual([])
      pending.resolve(json(input.answer))
      await job
      expect(queryClient.getQueryCache().getAll(), 'a late direct answer must not recreate any cleared old-account key').toEqual([])
      expect(http.send.mock.calls, 'a superseded account entry cannot attach').toEqual([])
    } finally {
      pending.resolve(json(input.answer))
      supersedeNavigationIntent()
      queryClient.clear()
      onlineManager.setOnline(wasOnline)
    }
  })
})

describe('a screen-owned failure still reaches the existing Retry surface', () => {
  // Characterization measurement: real elapsed milliseconds, with the app's
  // real backoff. The same three rows run against the release in a private
  // probe. Correctness is a finite failed tuple and working Retry, not a delay
  // copied from observed output. Ten seconds allows the known 7 s backoff and
  // 3 s of execution overhead; no existing test's bound is changed.
  it.each(inputs.filter(input => input.resource !== 'detail'))('$resource: an online screen-first failure eventually offers Retry', async (input) => {
    const failure = json({ error: 'temporarily unavailable' }, 503)
    const first = held(failure)
    let reads = 0
    http.replies.set(input.route, () => ++reads === 1 ? first.promise.then(reply => reply.clone()) : failure.clone())
    const warning = vi.spyOn(console, 'warn').mockImplementation(() => undefined)
    const observer = renderHook(() => useQuery<unknown>({ queryKey: input.key, queryFn: () => input.read() }), { wrapper })
    try {
      await settle()
      expect(onlineManager.isOnline()).toBe(true)
      expect(http.paths).toEqual([input.path])
      expect(queryClient.getQueryState(input.key)?.fetchStatus).toBe('fetching')
      useSessionStore.setState({ activeSessionId: 'committed-chat', activeAgentId: 'second' })
      const started = Date.now()
      let reportedAt: number | undefined
      const job = enter()
      void job.then(() => { reportedAt = Date.now() })
      await settle()
      first.resolve(failure)
      await waitFor(() => expect(reportedAt, 'the joined failure must actually reach the entry surface, not hang forever').not.toBeUndefined(), { timeout: 10_000 })
      await job
      expect(reportedAt! - started).toBeGreaterThanOrEqual(0)
      expect(reportedAt! - started).toBeLessThan(10_000)
      expect(useSessionStore.getState().workspaceEntry).toEqual({
        status: 'failed-attempt', committed: { sessionId: 'committed-chat', agentId: 'second' },
        attempted: { sessionId: '', sendEnabled: false }, acknowledged: false, retry: true, fellBack: false,
      })
      expect(http.send.mock.calls).toEqual([])
      expect(warning).toHaveBeenCalledWith('[session] workspace entry input failed', {
        workspaceId: WS, resource: input.resource, errorName: 'ApiError',
      })
      const retry = useUiStore.getState().toasts[0]
      expect(retry.message).toBe('Could not restore your last conversation. Retry to try again.')
      expect(retry.action?.label).toBe('Retry')
      console.info('ENTRY_FAILURE_TIMING ' + JSON.stringify({ resource: input.resource, wall_delay_ms: reportedAt! - started, failed_http_reads: reads }))
      http.replies.set(input.route, () => json(input.answer))
      retry.action!.onClick()
      await enter()
      expectOpened(input.resource)
    } finally {
      first.resolve(failure)
      observer.unmount()
      supersedeNavigationIntent()
      queryClient.clear()
    }
  }, 15_000)
})
