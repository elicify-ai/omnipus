// How often the open task and scheduler runs are asked for. Rule: every 5
// seconds while a run is open, every 30 seconds otherwise, and at once when
// the server says a run opened or closed. Only fetch and the clock are replaced.
import React from 'react'
import { act, cleanup, renderHook } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AgentActivityRun } from '@/lib/api/generated/openapi-types'
import type { TaskRunStatusFrame } from '@/lib/api/generated/asyncapi-types'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useRunningActivity } from './useRunningActivity'

const RUNS = '/api/v1/agents/mia/activity-runs'
const OPEN_RUN: AgentActivityRun = {
  run_id: 'run-1', task_id: 'task-1', task_title: 'Nightly report', kind: 'scheduled', mode: 'isolated',
  state: 'running', role: 'assignee', agent_id: 'mia', started_at: '2026-12-27T08:00:00Z',
}

let openRuns: AgentActivityRun[]
let asked: number
let holdAnswer: Promise<void> | null

const pass = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
const runFrame = (status: TaskRunStatusFrame['status']) => act(async () => {
  useChatStore.getState().handleFrame({ type: 'task_run_status', task_id: 'task-1', run_id: 'run-1', status })
  await vi.advanceTimersByTimeAsync(0)
})

beforeEach(async () => {
  vi.useFakeTimers()
  queryClient.clear()
  openRuns = []
  asked = 0
  holdAnswer = null
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL) => {
    const url = String(input)
    if (url === RUNS) asked += 1
    else if (url !== '/api/v1/agents') throw new Error(`Unexpected request: ${url}`)
    const answer = new Response(JSON.stringify(url === RUNS ? openRuns : []), {
      status: 200, headers: { 'Content-Type': 'application/json' },
    })
    if (url === RUNS && holdAnswer) await holdAnswer
    return answer
  }))
  act(() => {
    useChatStore.setState({ messages: [], toolCalls: {} })
    useSessionStore.setState({ activeAgentId: 'mia' })
  })
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function open() {
  const view = renderHook(() => useRunningActivity(), {
    wrapper: ({ children }: { children: React.ReactNode }) =>
      React.createElement(QueryClientProvider, { client: queryClient }, children),
  })
  await pass(100)
  expect(asked).toBe(1)
  return view
}

describe('useRunningActivity: how often open runs are asked for', () => {
  it('with no open run: every 30 seconds', async () => {
    await open()
    await pass(29_000)
    expect(asked).toBe(1)
    await pass(1_000)
    expect(asked).toBe(2)
  })

  it('with an open run: every 5 seconds, and slowly again once it is gone', async () => {
    openRuns = [OPEN_RUN]
    await open()
    await pass(4_000)
    expect(asked).toBe(1)
    await pass(1_000)
    expect(asked).toBe(2)

    openRuns = []
    await pass(5_000)
    expect(asked).toBe(3)
    await pass(29_000)
    expect(asked).toBe(3)
    await pass(1_000)
    expect(asked).toBe(4)
  })

  it('a run that opens or closes is shown at once', async () => {
    const { result } = await open()
    openRuns = [OPEN_RUN]
    await runFrame('in_progress')
    expect(asked).toBe(2)
    expect(result.current.running.map((item) => item.key)).toEqual(['run-1'])

    openRuns = []
    await runFrame('done')
    expect(asked).toBe(3)
    expect(result.current.running).toEqual([])
  })

  it('a run that opens while the very first answer is still on its way is shown as soon as that answer is in', async () => {
    let release = () => {}
    holdAnswer = new Promise((resolve) => { release = resolve })
    const { result } = await open()
    openRuns = [OPEN_RUN]
    await runFrame('in_progress')
    await runFrame('in_progress')
    holdAnswer = null
    await act(async () => { release() })
    await pass(100)
    expect(result.current.running.map((item) => item.key)).toEqual(['run-1'])
    expect(asked, 'the first answer and exactly one more').toBe(2)
  })
})
