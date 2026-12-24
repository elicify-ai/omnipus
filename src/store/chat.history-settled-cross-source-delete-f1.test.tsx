// #2084 F-1, CHECK run6 gaps. Oracle: CA ruling A + addendum in
// 2026-12-04-ca-2084-settled-wins.md: a running/pending copy cannot undo a
// held settlement. docs/tasks.md supplies the exact card/alert/link contract.
// REAL: frame reducers, history request/adapter, ownership/fold/merge,
// historical dispatcher, task UI and router. Controlled process edges only:
// HTTP, Date and the existing router helper's native scroll stand-in.
import { screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { queryClient } from '@/lib/queryClient'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { renderHistoricalToolCall } from '@/components/chat/tools/HistoricalToolCallBlock'
import { abortHistoryReads } from './chat/history'
import { releaseHistorySpanFacts } from './chat/history-merge'
import { __resetFinishedTurnIdsForTests } from './chat/frames'
import { useChatStore } from './chat'
import { useConnectionStore } from './connection'
import { useSessionStore } from './session'
import { useToolApprovalStore } from './toolApproval'
import { deferred, entry, expectValidFrame, expectValidPage, page, pos, SID, STAMP } from '../../tests/chat-history-paging/fixtures'
import { renderWithTaskRouter } from '../../tests/task-tool-card/router'

const CALL = 'f1-cross-source-delete'
const TASK = 'f1-cross-source-task'
const TURN = 'f1-cross-source-turn'
const LIVE_RESULT = { text: JSON.stringify({ deleted: TASK, workspace_id: 'f1-open-turn-result-workspace' }) }
const SAVED_ERROR = 'task "f1-cross-source-task" not found'
const SAVED_RESULT = { text: SAVED_ERROR }
// Ordered fixture instants only, not elapsed-time thresholds.
const RUNNING_AT = '2026-10-21T10:00:01Z'
const PENDING_AT = '2026-10-21T10:00:02Z'

function resetStores() {
  abortHistoryReads(SID)
  releaseHistorySpanFacts(SID)
  __resetFinishedTurnIdsForTests()
  queryClient.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useToolApprovalStore.setState(useToolApprovalStore.getInitialState(), true)
}
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(STAMP)
  resetStores()
  useSessionStore.getState().setActiveSession(SID, 'mia')
})
afterEach(() => {
  resetStores()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const bucket = () => useChatStore.getState().sessionsById[SID]
function deliver(frame: ServerFrame) {
  expectValidFrame(frame)
  useChatStore.getState().handleFrame(frame)
}
function savedCalls() {
  const current = bucket()
  return current.messageOrder.flatMap(id => current.messagesById[id].tool_calls ?? [])
}
function savedOutcomes() {
  return savedCalls().map(call => ({ id: call.id, status: call.status, result: call.result, error: call.error }))
}
async function readHistory(payload: ReturnType<typeof page>, position: string) {
  expectValidPage(payload, [position], 1)
  const response = deferred<Response>()
  const fetch = vi.fn<typeof globalThis.fetch>(() => response.promise)
  vi.stubGlobal('fetch', fetch)
  const read = useChatStore.getState().loadLatestHistory(SID)
  expect(fetch.mock.calls.map(([url]) => new URL(String(url), 'http://localhost').pathname), 'instrument: a real new history read captures the held settlement').toStrictEqual([`/api/v1/sessions/${SID}/messages`])
  expect(bucket().history.requests.latest.status, 'instrument: this history request is pending').toBe('loading')
  response.resolve(new Response(JSON.stringify(payload), { status: 200, headers: { 'Content-Type': 'application/json' } }))
  await read
  expect(bucket().history.requests.latest.status, 'instrument: the new source was committed, not protocol-rejected').toBe('idle')
  expect(bucket().history.readerPositions, 'instrument: the actual reader moved to the new source occurrence').toStrictEqual([position])
  expect(fetch, 'instrument: no second fetch heals the incoming copy').toHaveBeenCalledTimes(1)
}
async function renderVisibleCall() {
  expect(savedCalls().map(call => call.id), 'instrument: history holds exactly this one call').toStrictEqual([CALL])
  // Use the real store's visible live copy when one exists, otherwise the
  // committed historical copy. State assertions separately watch BOTH copies.
  const call = bucket().toolCalls[CALL] ?? savedCalls()[0]
  return renderWithTaskRouter(renderHistoricalToolCall({
    tc: call, callId: CALL, inlineEvents: undefined, activeSessionId: SID,
    verboseChatEnabled: false, goalRecordEmpty: false, liteMode: false,
    running: call.status === 'running' && (CALL in bucket().toolCalls || bucket().activeTurnId === TURN),
  }))
}

// CA ruling A. ID check: Verified preview Retry reuses the call ID only for
// settled -> newer settled (rest_preview_retry.go:155,384-388,417-423,494-502).
// Other settled-ID execution restarts remain Unknown. These different source
// records name the SAME call, not a fresh execution. Re-aim: no (new T5b).
it('T5b CA ruling: a saved error survives running then pending reads on different source rows', async () => {
  deliver({ type: 'session_state', session_id: SID, user_id: 'f1-reader', pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' } })
  await readHistory(page([entry(1, {
    id: 'f1-original-saved-error-source', type: 'tool_call', role: 'assistant', content: '', turn_id: TURN,
    tool_calls: [{ id: CALL, tool: 'delete_task', status: 'error', parameters: { task_id: TASK }, result: SAVED_RESULT, error: SAVED_ERROR, content_state: 'full' }],
  })]), pos(1))
  expect(savedOutcomes(), 'instrument: the older saved error was committed before later reads').toStrictEqual([{ id: CALL, status: 'error', result: SAVED_RESULT, error: SAVED_ERROR }])
  expect(bucket().toolCalls, 'instrument: no live-map copy can hide the saved-only path').toStrictEqual({})

  // A different source owns a different occurrence. Never change the source
  // id at the same history_position, which would be a protocol contradiction.
  for (const [status, rank, timestamp] of [['running', 2, RUNNING_AT], ['pending', 3, PENDING_AT]] as const) {
    vi.setSystemTime(timestamp)
    await readHistory(page([entry(rank, {
      id: `f1-new-${status}-source`, type: 'tool_call', role: 'assistant', content: '', turn_id: TURN, timestamp,
      tool_calls: [{ id: CALL, tool: 'delete_task', status, parameters: { task_id: TASK }, content_state: 'full' }],
    })]), pos(rank))
    expect.soft(savedOutcomes(), `CA ruling T5b: different-source ${status} retains the exact saved error, result and reason`).toStrictEqual([{ id: CALL, status: 'error', result: SAVED_RESULT, error: SAVED_ERROR }])
    const view = await renderVisibleCall()
    expect.soft(screen.queryAllByRole('alert').map(node => node.textContent), `CA ruling T5b: different-source ${status} still shows the saved failure`).toStrictEqual([`I couldn't delete the task. ${SAVED_ERROR}`])
    expect.soft(screen.queryAllByTestId('task-tool-card'), `CA ruling T5b: ${status} must not turn a saved error into success`).toHaveLength(0)
    expect.soft(screen.queryAllByTestId('task-tool-link-open'), `CA ruling T5b: ${status} must not invent a workspace link`).toHaveLength(0)
    expect.soft(screen.queryAllByTestId('tool-call-badge'), `CA ruling T5b: ${status} must not replace the error with a generic row`).toHaveLength(0)
    expect.soft(screen.queryAllByTestId('tool-call-compact-line'), 'no name-only generic line either').toHaveLength(0)
    expect.soft(screen.queryByText('Done', { exact: true }), `CA ruling T5b: ${status} must not claim generic Done`).toBeNull()
    view.unmount()
  }
})

// CA ruling A, same-call identity. Known preview Retry reuse is a newer
// settlement without running/pending; other settled-ID restarts are Unknown.
// Here NO done frame is sent: the settled outcome exists only in the open
// turn's live map when the read starts. Re-aim: no (new live-map case).
it('T6 CA ruling: a settled live-map call in an open turn survives a newer running history read', async () => {
  deliver({
    type: 'session_state', session_id: SID, user_id: 'f1-reader',
    pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' },
    active_turn: { turn_id: TURN, agent_id: 'mia', started_at: STAMP },
  })
  deliver({ type: 'tool_call_start', session_id: SID, call_id: CALL, tool: 'delete_task', agent_id: 'mia', params: { task_id: TASK } })
  deliver({ type: 'tool_call_result', session_id: SID, call_id: CALL, tool: 'delete_task', agent_id: 'mia', status: 'success', result: LIVE_RESULT })
  expect(bucket().toolCalls[CALL], 'instrument: real result frame settled the live-map copy').toMatchObject({ id: CALL, status: 'success', result: LIVE_RESULT })
  expect(savedOutcomes(), 'instrument: no folded/saved message copy can supply this settlement').toStrictEqual([])
  expect(bucket().activeTurnId, 'instrument: the turn is still open before the read').toBe(TURN)

  vi.setSystemTime(RUNNING_AT)
  await readHistory(page([entry(1, {
    id: 'f1-open-turn-saved-running-source', type: 'tool_call', role: 'assistant', content: '', turn_id: TURN, timestamp: RUNNING_AT,
    tool_calls: [{ id: CALL, tool: 'delete_task', status: 'running', parameters: { task_id: TASK }, content_state: 'full' }],
  })]), pos(1))
  expect.soft(savedOutcomes(), 'CA ruling T6: committed history must inherit the only held settlement, from the live map').toStrictEqual([{ id: CALL, status: 'success', result: LIVE_RESULT, error: undefined }])
  expect.soft(bucket().toolCalls[CALL], 'CA ruling T6: the live-map copy retains exact success while the turn stays open').toMatchObject({ id: CALL, status: 'success', result: LIVE_RESULT })
  expect(bucket().activeTurnId, 'instrument: no done frame closed the turn or healed the call').toBe(TURN)
  const view = await renderVisibleCall()
  expect.soft(screen.queryAllByTestId('task-tool-card'), 'CA ruling T6: the open-turn call stays one settled task card').toHaveLength(1)
  expect.soft(screen.queryAllByTestId('task-tool-verb').map(node => node.textContent), 'CA ruling T6: keep the successful delete heading').toStrictEqual(['I deleted the task'])
  expect.soft(screen.queryAllByTestId('task-tool-link-open').map(node => node.getAttribute('href')), 'CA ruling T6: keep the exact live result-workspace link').toStrictEqual(['/workspaces/f1-open-turn-result-workspace/chat?panel=tasks'])
  expect.soft(screen.queryAllByTestId('tool-call-badge'), 'CA ruling T6: no generic running row replaces the settled card').toHaveLength(0)
  expect.soft(screen.queryAllByTestId('tool-call-compact-line'), 'no name-only generic line either').toHaveLength(0)
  expect.soft(screen.queryByText('Running', { exact: true }), 'CA ruling T6: an open turn does not restart this settled call').toBeNull()
  view.unmount()
})
