/** FR-004 and the individual-chat loading requirement: detail owns the exact
 * pointer decision. Discovery never proves that a readable child was deleted.
 * Real adapters, singleton, query observers, resolver, stores and attach logic.
 */
import { describe, expect, it } from 'vitest'
import { renderHook } from '@testing-library/react'
import { useQuery } from '@tanstack/react-query'
import { fetchSessionDetail } from '@/lib/api'
import type { SessionDetail } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { workspaceEntryBlocksSend } from '@/lib/nav/workspaceEntry'
import { useSessionStore } from './session'
import { useChatStore } from './chat'
import { useUiStore } from './ui'
import { unavailableDetail } from '../../tests/chat-history-paging/fixtures'
import {
  WS, EXACT, FIRST_MAIN, wire, detail, json, http, held, enter, remember,
  session, workspace, settle, wrapper, installEntryLoadingHooks,
} from '@/test/workspaceEntryLoading'

installEntryLoadingHooks()

function expectExact(type = 'main', title = 'Saved conversation') {
  const state = useSessionStore.getState()
  expect(state.workspaceEntry, 'exact checked chat, no attention acknowledgement').toEqual({ status: 'exact', acknowledged: false })
  expect(state.sessionByWorkspace[WS], 'server type/title/immutable owner replace the stale descriptor').toEqual({
    id: EXACT, type, title, agentId: 'first',
  })
  expect(state.activeSessionId).toBe(EXACT)
  expect(state.activeAgentId).toBe('first')
  expect(http.send.mock.calls).toEqual([[{ type: 'attach_session', session_id: EXACT }]])
}

describe('individual chat authority before discovery', () => {
  it.each(['remembered', 'linked'] as const)('%s: opens from the first individual request while all discovery answers are held', async (pointer) => {
    for (const [path, cleanupReply] of [
      ['/api/v1/sessions', json({ sessions: [] })],
      ['/api/v1/agents', json([])],
      [`/api/v1/workspaces/${WS}`, json(workspace())],
    ] as const) {
      const discovery = held(cleanupReply)
      http.replies.set(path, () => discovery.promise.then(reply => reply.clone()))
    }
    remember(pointer === 'remembered' ? EXACT : 'older-chat')
    let completed = false
    void enter(pointer === 'linked' ? EXACT : undefined).then(() => { completed = true })
    await settle()
    expect(http.paths, 'the individual endpoint is first and no discovery is needed').toEqual([`/api/v1/sessions/${EXACT}`])
    expect(completed, 'opening an addressed chat does not depend on list pagination').toBe(true)
    expectExact()
    expect(workspaceEntryBlocksSend(useSessionStore.getState(), WS)).toBe(false)
  })

  it('a delegated child opens with its own metadata, without ever appearing in roots', async () => {
    const child = { ...wire(), type: 'delegate' as const, parent_session_id: 'root-parent', title: 'Saved delegated conversation' }
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json(detail(child)))
    await enter(EXACT)
    expectExact('delegate', 'Saved delegated conversation')
    expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`])
    expect(queryClient.getQueryData<SessionDetail>(['session-detail', EXACT])?.session.parent_session_id).toBe('root-parent')
  })

  it('pending individual ownership blocks attach even when the roots list claims the pointer is visible', async () => {
    const checked = held(json(detail()))
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => checked.promise.then(reply => reply.clone()))
    http.replies.set('/api/v1/sessions', () => json({ sessions: [wire()] }))
    remember()
    const job = enter()
    await settle()
    expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`])
    expect(http.send.mock.calls, 'no attach before authoritative ownership').toEqual([])
    expect(useSessionStore.getState().activeSessionId).toBeNull()
    expect(workspaceEntryBlocksSend(useSessionStore.getState(), WS)).toBe(true)
    checked.resolve(json(detail()))
    await job
    expectExact()
  })

  it.each(['fresh', 'in-flight'] as const)('%s: entry rechecks completed detail or joins the same pending read', async (state) => {
    const path = `/api/v1/sessions/${EXACT}`
    const checked = held(json(detail()))
    if (state === 'in-flight') http.replies.set(path, () => checked.promise.then(reply => reply.clone()))
    const observer = renderHook(() => useQuery({
      queryKey: ['session-detail', EXACT], queryFn: () => fetchSessionDetail(EXACT), staleTime: 10_000, retry: false,
    }), { wrapper })
    await settle()
    expect(http.paths).toEqual([path])
    if (state === 'fresh') {
      expect(queryClient.getQueryState(['session-detail', EXACT])?.status).toBe('success')
      expect(Date.now() - queryClient.getQueryState(['session-detail', EXACT])!.dataUpdatedAt).toBeLessThan(10_000)
      http.replies.set(path, () => checked.promise.then(reply => reply.clone()))
    }
    const job = enter(EXACT)
    await settle()
    expect(http.paths, 'a completed answer is rechecked; only pending work is joined').toEqual(state === 'fresh' ? [path, path] : [path])
    expect(http.send.mock.calls, 'entry waits for current authoritative metadata').toEqual([])
    checked.resolve(json(detail()))
    await job
    await settle()
    expectExact()
    expect(queryClient.getQueryData(['session-detail', EXACT])).toBe(observer.result.current.data)
  })

  it('invalidated cached ownership is fetched and awaited before any exact attach', async () => {
    await queryClient.fetchQuery({ queryKey: ['session-detail', EXACT], queryFn: () => fetchSessionDetail(EXACT), staleTime: 10_000 })
    await queryClient.invalidateQueries({ queryKey: ['session-detail', EXACT] })
    http.paths = []
    const changed = { ...wire(), workspace_id: 'different-workspace' }
    const checked = held(json(detail(changed)))
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => checked.promise.then(reply => reply.clone()))
    const job = enter(EXACT)
    await settle()
    expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`])
    expect(http.send.mock.calls, 'old cached ownership is not permission to open').toEqual([])
    checked.resolve(json(detail(changed)))
    await job
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'unavailable', sessionId: null, sendEnabled: false, acknowledged: false, retry: true, linkedSessionId: EXACT,
    })
    expect(http.send.mock.calls).toEqual([])
  })
})

describe('individual detail verdicts retain existing navigation meanings', () => {
  it.each(['remembered', 'linked'] as const)('%s 404 is deleted: welcome only for the remembered pointer', async (pointer) => {
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json({ error: 'not found' }, 404))
    remember()
    await enter(pointer === 'linked' ? EXACT : undefined)
    expect(http.paths[0], 'deletion must be checked individually').toBe(`/api/v1/sessions/${EXACT}`)
    if (pointer === 'remembered') {
      expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'welcome', sessionId: FIRST_MAIN, agentId: 'first', sendEnabled: true, acknowledged: false })
      expect(http.send.mock.calls).toEqual([[{ type: 'attach_session', session_id: FIRST_MAIN }]])
    } else {
      expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'unavailable', sessionId: null, sendEnabled: false, acknowledged: false, retry: true, linkedSessionId: EXACT })
      expect(http.send.mock.calls, 'an explicit missing link never falls back').toEqual([])
      expect(http.paths, 'an unavailable explicit link needs no discovery').toEqual([`/api/v1/sessions/${EXACT}`])
    }
  })

  it.each(['remembered', 'linked'] as const)('%s: a chat deleted elsewhere between entries is rechecked inside the former cache window', async (pointer) => {
    remember()
    await enter(pointer === 'linked' ? EXACT : undefined)
    expectExact()
    expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`])
    const checkedAt = queryClient.getQueryState(['session-detail', EXACT])!.dataUpdatedAt
    expect(Date.now() - checkedAt, 'deletion is inside the previous 10 second freshness window').toBeLessThan(10_000)
    // A later entry, not the already-attached shortcut: another chat now owns
    // the foreground while this workspace still remembers the checked id.
    useSessionStore.setState({ activeSessionId: 'another-open-chat', activeAgentId: 'second', workspaceEntry: null })
    expect(useSessionStore.getState().sessionByWorkspace[WS]?.id).toBe(EXACT)
    expect(useSessionStore.getState().activeSessionId).toBe('another-open-chat')
    http.send.mockClear()
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json({ error: 'not found' }, 404))
    await enter(pointer === 'linked' ? EXACT : undefined)
    expect(http.paths.filter(path => path === `/api/v1/sessions/${EXACT}`), 'each entry checks the single chat, even with a recent cached answer').toEqual([
      `/api/v1/sessions/${EXACT}`, `/api/v1/sessions/${EXACT}`,
    ])
    if (pointer === 'remembered') {
      expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'welcome', sessionId: FIRST_MAIN, agentId: 'first', sendEnabled: true, acknowledged: false })
      expect(useSessionStore.getState().activeSessionId).toBe(FIRST_MAIN)
      expect(useSessionStore.getState().activeAgentId).toBe('first')
      expect(http.send.mock.calls).toEqual([[{ type: 'attach_session', session_id: FIRST_MAIN }]])
      expect(http.paths.slice(2).sort()).toEqual(['/api/v1/agents', '/api/v1/sessions?limit=200', `/api/v1/workspaces/${WS}`].sort())
    } else {
      expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'unavailable', sessionId: null, sendEnabled: false, acknowledged: false, retry: true, linkedSessionId: EXACT })
      expect(http.send.mock.calls).toEqual([])
      expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`, `/api/v1/sessions/${EXACT}`])
    }
  })

  it.each(['foreign', 'missing'] as const)('%s workspace ownership cannot open the linked conversation', async (ownership) => {
    const identity = { ...wire(), workspace_id: ownership === 'foreign' ? 'another-workspace' : undefined }
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json(detail(identity)))
    await enter(EXACT)
    expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'unavailable', sessionId: null, sendEnabled: false, acknowledged: false, retry: true, linkedSessionId: EXACT })
    expect(http.paths, 'foreign or missing ownership never starts discovery for an explicit link').toEqual([`/api/v1/sessions/${EXACT}`])
    expect(http.send.mock.calls).toEqual([])
    expect(useSessionStore.getState().activeSessionId).toBeNull()
  })

  it.each(['foreign', 'missing'] as const)('Retry rechecks a still-fresh %s ownership answer and opens the repaired explicit link', async (ownership) => {
    const identity = { ...wire(), workspace_id: ownership === 'foreign' ? 'another-workspace' : undefined }
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json(detail(identity)))
    await enter(EXACT)
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'unavailable', sessionId: null, sendEnabled: false, acknowledged: false, retry: true, linkedSessionId: EXACT,
    })
    expect(queryClient.getQueryData<SessionDetail>(['session-detail', EXACT])?.session.workspace_id).toBe(identity.workspace_id)
    expect(Date.now() - queryClient.getQueryState(['session-detail', EXACT])!.dataUpdatedAt, 'Retry is inside the ordinary 10 second cache window').toBeLessThan(10_000)
    expect(http.send.mock.calls).toEqual([])
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json(detail()))
    // Same action as the unavailable view's Retry: no invalidation or clock advance.
    await enter(EXACT)
    expectExact()
    expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`, `/api/v1/sessions/${EXACT}`])
  })

  it.each(['network', 'server'] as const)('%s failure retains the pointer and committed chat; Retry makes a new individual request', async (failure) => {
    remember()
    useSessionStore.setState({ activeSessionId: 'committed-chat', activeAgentId: 'second' })
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => {
      if (failure === 'network') throw new TypeError('The request timed out')
      return json({ error: 'unavailable' }, 503)
    })
    await enter()
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'failed-attempt', committed: { sessionId: 'committed-chat', agentId: 'second' },
      attempted: { sessionId: EXACT, sendEnabled: false }, acknowledged: false, retry: true, fellBack: false,
    })
    expect(useSessionStore.getState().activeSessionId).toBe('committed-chat')
    expect(useSessionStore.getState().sessionByWorkspace[WS]?.id).toBe(EXACT)
    expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`])
    expect(http.send.mock.calls).toEqual([])
    const retry = useUiStore.getState().toasts[0]
    expect(retry.message).toBe('Could not restore your last conversation. Retry to try again.')
    expect(retry.action?.label).toBe('Retry')
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json(detail()))
    retry.action!.onClick()
    await enter()
    expectExact()
    expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`, `/api/v1/sessions/${EXACT}`])
  })

  it('authorized metadata opens with unavailable history, without fabricating a loaded empty transcript', async () => {
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json(unavailableDetail(wire())))
    await enter(EXACT)
    expectExact()
    expect(queryClient.getQueryData(['session-detail', EXACT])).toMatchObject({
      history_state: { status: 'unavailable', reason: 'index_missing', message: "This conversation's history could not be loaded." },
    })
    expect(queryClient.getQueryData(['session-detail', EXACT])).not.toHaveProperty('messages')
    expect(useChatStore.getState().history.historyLoaded).toBe(false)
    expect(http.paths).toEqual([`/api/v1/sessions/${EXACT}`])
  })

  it.each(['mutable', 'frozen'] as const)('%s cached roots are unchanged; validated individual detail is published for later consumers', async (arrayState) => {
    queryClient.setQueryData(['sessions'], [session('root-parent')])
    const roots = queryClient.getQueryData(['sessions'])!
    if (arrayState === 'frozen') Object.freeze(roots)
    remember()
    await enter()
    expectExact()
    expect(queryClient.getQueryData(['sessions']), 'entry never mutates or replaces shared roots').toBe(roots)
    expect(queryClient.getQueryData(['sessions'])).toEqual([session('root-parent')])
    const saved = queryClient.getQueryData<SessionDetail>(['session-detail', EXACT])
    expect(saved?.session).toMatchObject({ id: EXACT, agent_id: 'first', workspace_id: WS, type: 'main', needs_attention: true })
    expect(saved?.session.child_count, 'detail absence is not invented zero').toBeUndefined()
    expect(saved?.history_state).toEqual({ status: 'available' })
    expect(saved?.messages).toEqual([])
    expect(useChatStore.getState().history.historyLoaded).toBe(false)
  })
})
