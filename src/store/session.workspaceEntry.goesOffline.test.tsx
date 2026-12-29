// An entry that shares a read a screen already started must not wait with that
// screen when the browser reports offline in the middle: the screen's failed
// read pauses until the browser is online again, but Omnipus can run on this
// very computer. The app's own repeat rule, the entry and the stores are real;
// only HTTP and the socket are replaced.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderHook } from '@testing-library/react'
import { onlineManager, useQuery } from '@tanstack/react-query'
import { fetchAgents, fetchSessionDetail, fetchSessions, fetchWorkspace, workspacesQueryKeys } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { supersedeNavigationIntent } from '@/store/session/workspaceEntryFlow'
import { useSessionStore } from './session'
import { useUiStore } from './ui'
import {
  WS, EXACT, FIRST_MAIN, wire, detail, workspace, agent, json, http,
  held, enter, settle, wrapper, installEntryLoadingHooks,
} from '@/test/workspaceEntryLoading'

const applicationDefaults = queryClient.getDefaultOptions()
installEntryLoadingHooks()

const inputs = [
  { resource: 'detail', key: ['session-detail', EXACT], route: `/api/v1/sessions/${EXACT}`, read: () => fetchSessionDetail(EXACT), answer: detail() },
  { resource: 'sessions', key: ['sessions'], route: '/api/v1/sessions', read: () => fetchSessions(undefined, undefined, { limit: 200 }), answer: { sessions: [wire(FIRST_MAIN)] } },
  { resource: 'workspace', key: workspacesQueryKeys.detail(WS), route: `/api/v1/workspaces/${WS}`, read: () => fetchWorkspace(WS), answer: workspace() },
  { resource: 'agents', key: ['agents'], route: '/api/v1/agents', read: fetchAgents, answer: [agent(), agent('second')] },
] as const

beforeEach(() => {
  queryClient.setDefaultOptions(applicationDefaults)
  onlineManager.setOnline(true)
})
afterEach(() => { onlineManager.setOnline(true) })

/** A screen's read is on its way, and the entry waits for it too. */
async function joinScreenRead(input: typeof inputs[number]) {
  const screenAnswer = held(json(input.answer))
  let requests = 0
  http.replies.set(input.route, () => ++requests === 1 ? screenAnswer.promise : json(input.answer))
  const screen = renderHook(() => useQuery<unknown>({ queryKey: input.key, queryFn: () => input.read() }), { wrapper })
  await settle()
  const job = enter(input.resource === 'detail' ? EXACT : undefined)
  await settle()
  expect(requests, 'the entry shares the read of the screen').toBe(1)
  expect(http.send.mock.calls).toEqual([])
  return { job, screen, screenAnswer, requests: () => requests }
}

describe('the browser goes offline while an entry shares the read of a screen', () => {
  it.each(inputs)('$resource: the entry reads by itself and opens the chat', async (input) => {
    const { job, screen, screenAnswer, requests } = await joinScreenRead(input)
    onlineManager.setOnline(false)
    screenAnswer.reject(new TypeError('Failed to fetch'))
    await settle()
    const opened = useSessionStore.getState().workspaceEntry
    // Lets a waiting entry end before the test reports.
    onlineManager.setOnline(true)
    await job
    screen.unmount()
    expect(opened?.status).toBe(input.resource === 'detail' ? 'exact' : 'welcome')
    expect(requests()).toBe(2)
    expect(useUiStore.getState().toasts).toEqual([])
  })

  it('an entry the person has already left reads nothing more', async () => {
    const { job, screen, requests } = await joinScreenRead(inputs[1])
    supersedeNavigationIntent()
    onlineManager.setOnline(false)
    await job
    expect(requests()).toBe(1)
    expect(http.send.mock.calls).toEqual([])
    expect(useUiStore.getState().toasts).toEqual([])
    screen.unmount()
  })
})

describe('how long an entry uses the answers the screens already have', () => {
  it.each([
    ['the list of chats', inputs[1], 15_000],
    ['the list of agents', inputs[3], 30_000],
  ])('%s is read again once it is older than its limit, not before', async (_name, input, limit) => {
    const now = Date.now()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(now)
    const reads = () => http.paths.filter((path) => path.startsWith(input.route) && !path.startsWith(`${input.route}/`)).length
    // Each time as if no chat were open yet, so that the entry needs its lists.
    const enterAgain = () => {
      localStorage.clear()
      useSessionStore.setState(useSessionStore.getInitialState(), true)
      return enter()
    }
    await enterAgain()
    expect(reads()).toBe(1)
    clock.mockReturnValue(now + limit - 1)
    await enterAgain()
    expect(reads()).toBe(1)
    clock.mockReturnValue(now + limit)
    await enterAgain()
    expect(reads()).toBe(2)
  })
})
