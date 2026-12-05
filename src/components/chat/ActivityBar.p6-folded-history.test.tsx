// Oracles: FIX-ROUND-2.md R4 and DECISION-arch-r2-contract.md; CHECK R2-3.
// Real REST adapter / socket-snapshot history owner, folding, hook and bar.
// Socket reader cases enter the real reducer directly to isolate saved-time
// ownership from C1's separately tested raw-socket validation prerequisite.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import type { Message } from '@/lib/api/generated/openapi-types'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { parseFrameSafe } from '@/lib/ws'
import { getMessages, useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useJudgeActivityStore } from '@/store/judgeActivity'
import { useUiStore } from '@/store/ui'
import { queryClient } from '@/lib/queryClient'
import { entry, page, replay, snapshot } from '../../../tests/chat-history-paging/fixtures'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import { ActivityBar } from './ActivityBar'

vi.mock('@/lib/api', async (original) => ({
  ...await original<typeof import('@/lib/api')>(), fetchAgents: vi.fn().mockResolvedValue([]), fetchWorkspaces: vi.fn().mockResolvedValue([]),
}))
vi.mock('@tanstack/react-router', async (original) => ({ ...await original<typeof import('@tanstack/react-router')>(), useNavigate: () => vi.fn() }))
const T = Date.parse('2026-12-05T12:00:00.000Z')
const stamp = (at: number) => new Date(at).toISOString()

function reset() {
  queryClient.clear()
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useUiStore.setState(useUiStore.getInitialState(), true)
    useJudgeActivityStore.getState().reset()
  })
}
beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(T); reset() })
afterEach(() => { cleanup(); reset(); vi.unstubAllGlobals(); vi.useRealTimers() })

function dataset(label: string, ageMs = 60_000, narrationAt = T - 600_000) {
  const sid = `p6-r2-folded-chat-${label}`
  const child = `p6-r2-folded-child-${label}`
  const turn = `${sid}-turn`
  const launchId = `${child}-launch`
  const finishId = `${child}-finish`
  const launchResult = { text: JSON.stringify({ sessionId: child, status: 'running', startedAt: T / 1000 - 3600 }) }
  const finishResult = { text: JSON.stringify({ sessionId: child, status: 'done', exitCode: 0, startedAt: T / 1000 - 3600 }) }
  const rows: Message[] = [
    entry(1, { id: `${sid}-narration`, role: 'assistant', content: 'Starting the command.', turn_id: turn, timestamp: stamp(narrationAt) }),
    entry(2, { id: launchId, type: 'tool_call', role: 'assistant', content: '', turn_id: turn, timestamp: stamp(T - 540_000),
      tool_calls: [{ id: launchId, tool: 'bash', status: 'success', content_state: 'full', parameters: { command: 'echo done', run_in_background: true }, result: launchResult }] }),
    entry(3, { id: finishId, type: 'tool_call', role: 'assistant', content: '', turn_id: turn, timestamp: stamp(T - ageMs),
      tool_calls: [{ id: finishId, tool: 'bash', status: 'success', content_state: 'full', parameters: { action: 'poll', session_id: child }, result: finishResult }] }),
  ]
  return { sid, child, turn, launchId, finishId, launchResult, finishResult, rows }
}
function activate(sid: string) {
  act(() => { useSessionStore.getState().setActiveSession(sid, 'mia') })
  seedCanonicalSession(sid, 'mia', 'p6-r2-folded-workspace')
}
function mountBar() { render(<QueryClientProvider client={queryClient}><ActivityBar /></QueryClientProvider>) }
function feed(frames: ServerFrame[]) { act(() => { frames.forEach((frame) => useChatStore.getState().handleFrame(frame)) }) }
async function loadRest(data: ReturnType<typeof dataset>) {
  const fetchHistory = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${data.sid}/messages`) throw new Error(`Unexpected request: ${url.pathname}`)
    return new Response(JSON.stringify(page(data.rows, { sessionId: data.sid, rows: 3 })), { headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchHistory)
  await act(async () => { await useChatStore.getState().loadLatestHistory(data.sid) })
  expect(fetchHistory, 'instrument: real REST request').toHaveBeenCalledTimes(1)
}
function snapshotFrames(data: ReturnType<typeof dataset>, withTime = true): ServerFrame[] {
  const frames: ServerFrame[] = [snapshot(page(data.rows, { sessionId: data.sid, rows: 3 }))]
  for (const source of data.rows) {
    // Added property is composed over the generated carrier; no substitute
    // wire interface or generated-file edit is needed before regeneration.
    const origin = { position: source.history_position!, entry_id: source.id, turn_id: data.turn, ...(withTime ? { timestamp: source.timestamp } : {}) }
    if (source.tool_calls) {
      for (const call of source.tool_calls) {
        if (!call.parameters) throw new Error('Fixture instrument: source tool call must have parameters')
        frames.push({ type: 'tool_call_start', session_id: data.sid, call_id: call.id, tool: call.tool, params: call.parameters, history_origin: origin })
        frames.push({ type: 'tool_call_result', session_id: data.sid, call_id: call.id, tool: call.tool, status: 'success', result: call.result, history_origin: origin })
      }
    } else frames.push({ ...replay(source, data.sid), history_origin: origin })
  }
  frames.push({ type: 'done', session_id: data.sid, stats: { frames_emitted: 5 } }, { type: 'catch_up_complete', session_id: data.sid, seq: 100, boot_id: 'history-boot', mode: 'snapshot' })
  return frames
}
function assertFold(data: ReturnType<typeof dataset>) {
  const bucket = useChatStore.getState().sessionsById[data.sid]
  expect(bucket.history.historyLoaded, 'instrument: actual history committed, not an empty/failed page').toBe(true)
  const messages = getMessages(bucket)
  expect(messages, 'instrument: shared recorded turn really folds three source rows into one').toHaveLength(1)
  expect(messages[0].turnId).toBe(data.turn)
  expect(messages[0].tool_calls?.map((call) => call.id)).toEqual([data.launchId, data.finishId])
  expect(messages[0].tool_calls?.find((call) => call.id === data.finishId)?.result).toEqual(data.finishResult)
  return messages[0].tool_calls!
}
function expectRemainingFourMinutes() {
  expect.soft(screen.queryByTestId('activity-pill-commands'), 'R4: one-minute-old result still has four minutes remaining').toHaveTextContent('1 finished')
  act(() => { vi.advanceTimersByTime(239_000) })
  expect.soft(screen.queryByTestId('activity-pill-commands'), 'R4: actual saved age 60+239=299 seconds').toHaveTextContent('1 finished')
  act(() => { vi.advanceTimersByTime(2_000) })
  expect.soft(screen.queryByTestId('activity-pill-commands'), 'R4: actual saved age 60+241=301 seconds, no restart from page load').not.toBeInTheDocument()
}

describe('R4: original per-call time survives same-turn folding', () => {
  it('REST: preserves each source time and ages the recent finishing result, not old narration', async () => {
    const data = dataset('rest')
    activate(data.sid)
    await loadRest(data)
    const calls = assertFold(data)
    expect.soft(calls[0], 'R4: launch carries its own original source timestamp').toHaveProperty('savedAt', data.rows[1].timestamp)
    expect.soft(calls[1], 'R4: finish time must not be replaced by folded narration timestamp').toHaveProperty('savedAt', data.rows[2].timestamp)
    mountBar()
    expectRemainingFourMinutes()
  })

  it('socket snapshot: preserves each history_origin time and the same remaining four minutes', () => {
    const data = dataset('snapshot')
    activate(data.sid)
    const frames = snapshotFrames(data)
    // Generation is independently required for the normal socket transport.
    for (const frame of frames) expect.soft(parseFrameSafe(frame), 'C1/R4: origin timestamp must be accepted by regenerated socket schemas').not.toBeNull()
    feed(frames)
    const calls = assertFold(data)
    expect.soft(calls[0]).toHaveProperty('savedAt', data.rows[1].timestamp)
    expect.soft(calls[1], 'R4: snapshot finishing source, not a synthetic display time').toHaveProperty('savedAt', data.rows[2].timestamp)
    mountBar()
    expectRemainingFourMinutes()
  })

  it('socket snapshot: unknown source time never borrows recent narration or the clock', () => {
    // A recent prose row makes both wrong fallbacks (folded time / now)
    // visibly different from the required unknown-time -> no pill rule.
    const data = dataset('unknown-time', 60_000, T - 1_000)
    activate(data.sid)
    const frames = snapshotFrames(data, false)
    for (const frame of frames) expect(parseFrameSafe(frame), 'instrument: omitted optional origin time is schema-valid').not.toBeNull()
    feed(frames)
    const calls = assertFold(data)
    expect(calls[1]).not.toHaveProperty('savedAt')
    mountBar()
    expect(screen.queryByTestId('activity-pill-commands'), 'R4: a saved finish without authoritative time is already expired').not.toBeInTheDocument()
  })
})

describe('CHECK R2-3: first finish stamp wins', () => {
  it('does not move a live stamp backwards when an old saved result subsequently loads', async () => {
    const data = dataset('first-stamp', 600_000)
    activate(data.sid)
    feed([
      { type: 'tool_call_start', session_id: data.sid, call_id: data.finishId, tool: 'bash', params: { action: 'poll', session_id: data.child } },
      { type: 'tool_call_result', session_id: data.sid, call_id: data.finishId, tool: 'bash', status: 'success', result: data.finishResult },
    ])
    mountBar()
    expect(screen.getByTestId('activity-pill-commands'), 'instrument: live finish first observed at T').toHaveTextContent('1 finished')
    feed([{ type: 'done', session_id: data.sid }])
    expect(useChatStore.getState().toolCalls, 'instrument: no live map can override the saved result later').toEqual({})
    await loadRest(data)
    expect(useChatStore.getState().messages.some((message) => message.historyPosition !== undefined), 'instrument: saved history really loaded').toBe(true)
    expect(screen.getByTestId('activity-pill-commands'), 'CHECK R2-3: old saved source cannot replace the live stamp').toHaveTextContent('1 finished')
    act(() => { vi.advanceTimersByTime(299_000) })
    expect(screen.getByTestId('activity-pill-commands')).toHaveTextContent('1 finished')
    act(() => { vi.advanceTimersByTime(2_000) })
    expect(screen.queryByTestId('activity-pill-commands'), 'CHECK R2-3: repeated renders do not restart the first observation window').not.toBeInTheDocument()
  })
})
