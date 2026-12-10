// Oracle: FIX-ROUND-2.md R3. Input session_id recovers identity only; it never
// validates rejected status. Real parser/hook/stores; clock/HTTP/log sink only.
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

vi.mock('@/lib/api', async (original) => ({ ...await original<typeof import('@/lib/api')>(), fetchAgents: vi.fn().mockResolvedValue([]) }))
vi.mock('@/lib/telemetry', async (original) => ({ ...await original<typeof import('@/lib/telemetry')>(), logError: vi.fn() }))
const T = Date.parse('2026-12-05T12:00:00.000Z')
const SECRET_OUTPUT = 'P6_R3_PAYLOAD_MUST_NOT_BE_LOGGED'
let client: QueryClient
let dispose = () => {}
function call(id: string, params: ToolCall['params'], result: unknown): ToolCall & { call_id: string } {
  return { id, call_id: id, tool: 'bash', status: 'success', params, result }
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
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useJudgeActivityStore.getState().reset()
    useUiStore.setState({ toasts: [] })
  })
})
afterEach(() => { dispose(); client.clear(); vi.useRealTimers() })

const missingIds = [
  { name: 'missing', fields: {} },
  { name: 'empty', fields: { sessionId: '' } },
  { name: 'non-string', fields: { sessionId: 42 } },
]

describe('R3: rejected result identity never hides known input targets', () => {
  for (const action of ['poll', 'read', 'kill'] as const) {
    for (const invalid of missingIds) {
      for (const prior of [false, true]) {
        it(`${action}, ${invalid.name} result id, ${prior ? 'preserves prior running' : 'only-result unknown'}: keeps the input target and logs once`, async () => {
          const sid = `p6-r2-r3-${action}-${invalid.name}-${prior}`
          const badId = `${sid}-bad`
          const bad = call(badId, { action, session_id: sid }, { text: JSON.stringify({
            ...invalid.fields, status: 'done', exitCode: 0, output: SECRET_OUTPUT,
          }) })
          act(() => { useChatStore.setState({ toolCalls: {
            ...(prior ? { launch: call(`${sid}-launch`, { command: 'sleep 600', run_in_background: true }, { sessionId: sid, status: 'running' }) } : {}), bad,
          } }) })
          const result = mount()
          const rows = () => [...result.current.running, ...result.current.recentlyFinished].filter((item) => item.kind === 'bash')
          expect.soft(rows(), 'R3: recover input identity without accepting invalid done').toHaveLength(1)
          expect.soft(rows()[0]).toMatchObject({ key: sid, status: prior ? 'running' : 'unknown' })
          expect.soft(rows().some((row) => row.status === 'success'), 'R3: a recovered id must not launder the rejected terminal status').toBe(false)
          expect.soft(logError).toHaveBeenCalledTimes(1)
          expect.soft(vi.mocked(logError).mock.calls[0]?.[0]).toMatchObject({
            event: 'bashResultSchemaRejected', callId: badId, issues: expect.stringContaining('sessionId:'),
          })
          expect.soft(JSON.stringify(vi.mocked(logError).mock.calls), 'R3: no payload/output in diagnostic').not.toContain(SECRET_OUTPUT)
          await act(async () => { await vi.advanceTimersByTimeAsync(3_000) })
          expect.soft(rows()[0]).toMatchObject({ key: sid, status: prior ? 'running' : 'unknown' })
          expect.soft(logError, 'R3: same call is diagnosed only once, not once per tick').toHaveBeenCalledTimes(1)
          expect.soft(useUiStore.getState().toasts, 'R3: no toast').toEqual([])
        })
      }
    }
  }

  it('keeps two unidentifiable dispatches as separate call-scoped unknown rows', async () => {
    const ids = ['p6-r2-r3-call-only-first', 'p6-r2-r3-call-only-second']
    act(() => { useChatStore.setState({ toolCalls: Object.fromEntries(ids.map((id) => [id,
      call(id, { command: 'echo complete', run_in_background: true }, { text: JSON.stringify({ status: 'done', output: SECRET_OUTPUT }) }),
    ])) }) })
    const result = mount()
    const rows = () => [...result.current.running, ...result.current.recentlyFinished].filter((item) => item.kind === 'bash')
    expect.soft(rows(), 'R3: missing backend ids must not collapse or erase separate calls').toHaveLength(2)
    expect.soft(rows().map((row) => row.status)).toEqual(['unknown', 'unknown'])
    expect.soft(new Set(rows().map((row) => row.key)).size, 'R3: distinct local identities').toBe(2)
    for (const id of ids) expect.soft(rows().some((row) => row.key.includes(id)), 'R3: each unknown identity is scoped to its own call').toBe(true)
    await act(async () => { await vi.advanceTimersByTimeAsync(3_000) })
    expect.soft(rows()).toHaveLength(2)
    expect.soft(logError).toHaveBeenCalledTimes(2)
    for (const id of ids) expect.soft(JSON.stringify(vi.mocked(logError).mock.calls)).toContain(id)
    expect.soft(JSON.stringify(vi.mocked(logError).mock.calls)).not.toContain(SECRET_OUTPUT)
    expect.soft(useUiStore.getState().toasts).toEqual([])
  })
})
