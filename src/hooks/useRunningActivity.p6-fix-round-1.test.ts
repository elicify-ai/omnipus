// Oracles: FIX-ROUND-1.md B4, pta T1 and CHECK F5; DECISION-fc.md D3.
// Real hook/store/generated validator; only clock, agent-directory HTTP and
// diagnostic output are replaced. No implementation-derived expected values.
import React from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ToolCall } from '@/lib/api'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useJudgeActivityStore } from '@/store/judgeActivity'
import { useUiStore } from '@/store/ui'
import { logError } from '@/lib/telemetry'
import { useRunningActivity } from './useRunningActivity'

vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(),
  fetchAgents: vi.fn().mockResolvedValue([]),
}))
vi.mock('@/lib/telemetry', async (original) => ({
  ...await original<typeof import('@/lib/telemetry')>(),
  logError: vi.fn(), // process-edge diagnostic sink, not the parser/hook
}))

const T = Date.parse('2026-12-05T12:00:00.000Z')
const OUTPUT = 'P6_OUTPUT_MUST_NOT_REACH_DIAGNOSTICS'
let client: QueryClient
let dispose: () => void

function call(id: string, sessionId: string, result: unknown, dispatch = false): ToolCall & { call_id: string } {
  return {
    id, call_id: id, tool: 'bash', status: 'success',
    params: dispatch ? { command: 'sleep 600', run_in_background: true } : { action: 'poll', session_id: sessionId },
    result,
  }
}
function mount() {
  const wrapper = ({ children }: { children: React.ReactNode }) => React.createElement(QueryClientProvider, { client }, children)
  const view = renderHook(() => useRunningActivity(), { wrapper })
  dispose = view.unmount
  return view.result
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(T)
  vi.mocked(logError).mockClear()
  client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  dispose = () => {}
  act(() => {
    useChatStore.setState({ messages: [], toolCalls: {} })
    useSessionStore.setState({ activeAgentId: null })
    useJudgeActivityStore.getState().reset()
    useUiStore.setState({ toasts: [] })
  })
})
afterEach(() => {
  dispose()
  client.clear()
  vi.useRealTimers()
})

const rejected = [
  { name: 'zero startedAt', fields: { startedAt: 0 } },
  { name: 'unknown key', fields: { futureKey: true } },
  { name: 'string startedAt', fields: { startedAt: String(T / 1000 - 90) } },
]

describe('T-B4 schema rejection stays visible and logs once', () => {
  for (const [index, invalid] of rejected.entries()) {
    for (const hasPrior of [true, false]) {
      it(`${invalid.name}: ${hasPrior ? 'preserves last known running row' : 'shows only-result unknown row'} and one scrubbed diagnostic per call`, async () => {
        const sid = `p6-r1-rejected-${index}-${hasPrior}`
        const badId = `${sid}-bad`
        const bad = call(badId, sid, JSON.stringify({ sessionId: sid, status: 'done', output: OUTPUT, ...invalid.fields }))
        act(() => {
          useChatStore.setState({ toolCalls: hasPrior
            ? { prior: call(`${sid}-prior`, sid, JSON.stringify({ sessionId: sid, status: 'running' }), true), bad }
            : { bad } })
        })
        const result = mount()
        const rows = () => [...result.current.running, ...result.current.recentlyFinished].filter((item) => item.kind === 'bash')
        // Soft assertions expose visibility AND diagnostics in each RED run.
        expect.soft(rows(), 'B4: invalid data cannot remove the session or accept an invalid done status').toHaveLength(1)
        expect.soft(rows()[0]).toMatchObject({ key: sid, status: hasPrior ? 'running' : 'unknown' })
        expect.soft(logError, 'B4: one diagnostic for this rejected call, not a silent skip').toHaveBeenCalledTimes(1)
        const diagnostic = JSON.stringify(vi.mocked(logError).mock.calls)
        expect.soft(diagnostic, 'diagnostic identifies the rejected call').toContain(badId)
        expect.soft(diagnostic, 'B4: command output stays out of diagnostics').not.toContain(OUTPUT)
        await act(async () => { await vi.advanceTimersByTimeAsync(3_000) })
        expect.soft(logError, 'B4: ticks must not repeat the same diagnostic').toHaveBeenCalledTimes(1)
        expect.soft(rows()[0]).toMatchObject({ key: sid, status: hasPrior ? 'running' : 'unknown' })
        expect.soft(useUiStore.getState().toasts, 'B4 explicitly forbids a toast').toEqual([])

        // An identical invalid payload on a NEW call is a distinct diagnostic,
        // not deduplicated by session, payload or the first bad call forever.
        const nextId = `${sid}-next-bad`
        act(() => {
          useChatStore.setState((state) => ({ toolCalls: { ...state.toolCalls, next: call(nextId, sid, bad.result) } }))
        })
        expect.soft(logError, 'B4: once per call id, not once per session').toHaveBeenCalledTimes(2)
        expect.soft(JSON.stringify(vi.mocked(logError).mock.calls)).toContain(nextId)
        expect.soft(JSON.stringify(vi.mocked(logError).mock.calls)).not.toContain(OUTPUT)
        expect.soft(useUiStore.getState().toasts).toEqual([])
      })
    }
  }
})

describe('P6 existing-behaviour coverage gaps', () => {
  it.each(['poll', 'read'] as const)('pta T1: uses startedAt supplied only by %s with the dispatch page absent', async (action) => {
    const sid = `p6-r1-${action}-only-anchor`
    const actionCall = call(`${sid}-call`, sid, { text: JSON.stringify({ sessionId: sid, status: 'running', startedAt: T / 1000 - 90 }) })
    actionCall.params = { action, session_id: sid }
    act(() => { useChatStore.setState({ toolCalls: { only: actionCall } }) })
    const result = mount()
    expect(result.current.running).toHaveLength(1)
    expect(result.current.running[0], 'T1: T minus T−90 seconds, before any render tick').toMatchObject({ key: sid, status: 'running', durationMs: 90_000 })
    await act(async () => { await vi.advanceTimersByTimeAsync(1_000) })
    expect(result.current.running[0].durationMs).toBe(91_000)
  })

  it('CHECK F5: a future start then finish freezes zero, never a negative duration', async () => {
    const sid = 'p6-r1-future-finished'
    const dispatch = call(`${sid}-launch`, sid, { sessionId: sid, status: 'running', startedAt: T / 1000 + 90 }, true)
    act(() => { useChatStore.setState({ toolCalls: { dispatch } }) })
    const result = mount()
    expect(result.current.running[0]).toMatchObject({ key: sid, durationMs: 0 })
    await act(async () => { await vi.advanceTimersByTimeAsync(1_000) })
    act(() => {
      useChatStore.setState({ toolCalls: { dispatch, poll: call(`${sid}-done`, sid, { sessionId: sid, status: 'done' }) } })
    })
    expect(result.current.running).toEqual([])
    expect(result.current.recentlyFinished).toHaveLength(1)
    expect(result.current.recentlyFinished[0], 'F5: max(0, T+1s−(T+90s)) = 0').toMatchObject({ key: sid, status: 'success', durationMs: 0 })
    await act(async () => { await vi.advanceTimersByTimeAsync(1_000) })
    expect(result.current.recentlyFinished[0].durationMs, 'frozen zero survives stamp deletion').toBe(0)
  })
})
