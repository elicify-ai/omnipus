// #2084 F-1: oracle is the CA ruling, 2026-12-04-ca-2084-settled-wins.md,
// Ruling A + addendum: a later running/pending copy cannot undo settlement.
// Same-ID newer-settled precedence remains covered by the unchanged T3.
// REAL: frame reducers, history baseline/HTTP adapter, ownership, merge/fold,
// historical dispatcher, task card/failure UI and router. Only HTTP and Date
// are controlled, plus the existing router helper's native scroll stand-in.
import { screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { queryClient } from '@/lib/queryClient'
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

const CALL = 'f1-monotonic-delete'
const TASK = 'f1-monotonic-task'
const TURN = 'f1-monotonic-turn'
const SOURCE = 'f1-monotonic-saved-source'
const LIVE_RESULT = { text: JSON.stringify({ deleted: TASK, workspace_id: 'f1-retained-live-workspace' }) }
const SAVED_ERROR = 'task "f1-monotonic-task" not found'
const SAVED_RESULT = { text: SAVED_ERROR }
// Ordered fixture instants only; no elapsed-time or timeout oracle.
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
function outcomes() {
  return savedCalls().map(call => ({ id: call.id, status: call.status, result: call.result, error: call.error }))
}
async function readHistory(payload: ReturnType<typeof page>) {
  expectValidPage(payload, [pos(1)], 1)
  const response = deferred<Response>()
  const fetch = vi.fn<typeof globalThis.fetch>(() => response.promise)
  vi.stubGlobal('fetch', fetch)
  const read = useChatStore.getState().loadLatestHistory(SID)
  expect(fetch.mock.calls.map(([url]) => new URL(String(url), 'http://localhost').pathname), 'instrument: a real history request captures this already-settled baseline').toStrictEqual([`/api/v1/sessions/${SID}/messages`])
  expect(bucket().history.requests.latest.status, 'instrument: this later read is pending').toBe('loading')
  response.resolve(new Response(JSON.stringify(payload), { status: 200, headers: { 'Content-Type': 'application/json' } }))
  await read
  expect(bucket().history.requests.latest.status, 'instrument: the incoming page really commits, rather than being rejected').toBe('idle')
  expect(bucket().history.readerPositions, 'instrument: the requested saved occurrence is on the reader').toStrictEqual([pos(1)])
  expect(fetch, 'instrument: no second fetch heals this page').toHaveBeenCalledTimes(1)
}
async function renderSavedCard() {
  const calls = savedCalls()
  expect(calls.map(call => call.id), 'instrument: exactly this call remains visible once').toStrictEqual([CALL])
  return renderWithTaskRouter(renderHistoricalToolCall({
    tc: calls[0], callId: CALL, inlineEvents: undefined, activeSessionId: SID,
    verboseChatEnabled: false, goalRecordEmpty: false, liteMode: false, running: false,
  }))
}

// CA ruling A + addendum. ID check: Verified preview Retry reuses the ID
// without running/pending (pkg/gateway/rest_preview_retry.go:155,384-388,
// 417-423,494-502). A fresh settled-ID execution restart is Unknown, not
// asserted impossible. This test assumes the incoming copy is the SAME call,
// not a new execution; any discovered running restart requires CA review.
it('T4 CA ruling: live success settled before the read survives later running then pending copies', async () => {
  deliver({
    type: 'session_state', session_id: SID, user_id: 'f1-reader',
    pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' },
    active_turn: { turn_id: TURN, agent_id: 'mia', started_at: STAMP },
  })
  deliver({ type: 'tool_call_start', session_id: SID, call_id: CALL, tool: 'delete_task', agent_id: 'mia', params: { task_id: TASK } })
  deliver({ type: 'tool_call_result', session_id: SID, call_id: CALL, tool: 'delete_task', agent_id: 'mia', status: 'success', result: LIVE_RESULT })
  deliver({ type: 'done', session_id: SID, turn_id: TURN, stats: { tokens: 0, cost: 0 } })
  expect(outcomes(), 'instrument: live success is already folded before either newer read captures its baseline').toStrictEqual([{ id: CALL, status: 'success', result: LIVE_RESULT, error: undefined }])
  expect(bucket().toolCalls, 'instrument: the live map cannot mask a downgraded saved copy').toStrictEqual({})
  expect(bucket().activeTurnId, 'instrument: the successful call is not still active').toBeNull()

  for (const status of ['running', 'pending'] as const) {
    vi.setSystemTime(status === 'running' ? RUNNING_AT : PENDING_AT)
    // As in F-1, the saved source ID differs from the client-minted live row;
    // the tool CALL ID is the same. Preserve the outcome across ownership.
    await readHistory(page([entry(1, {
      id: SOURCE, type: 'tool_call', role: 'assistant', content: '', turn_id: TURN,
      timestamp: status === 'running' ? RUNNING_AT : PENDING_AT,
      tool_calls: [{ id: CALL, tool: 'delete_task', status, parameters: { task_id: TASK }, content_state: 'full' }],
    })]))
    expect.soft(outcomes(), `CA ruling T4: later ${status} cannot replace the earlier live success or its exact result`).toStrictEqual([{ id: CALL, status: 'success', result: LIVE_RESULT, error: undefined }])
    const view = await renderSavedCard()
    expect.soft(screen.queryAllByTestId('task-tool-card'), `CA ruling T4: ${status} keeps one settled task card`).toHaveLength(1)
    expect.soft(screen.queryAllByTestId('task-tool-verb').map(node => node.textContent), `CA ruling T4: ${status} retains the settled delete heading`).toStrictEqual(['I deleted the task'])
    expect.soft(screen.queryAllByTestId('task-tool-link-open').map(node => node.getAttribute('href')), `CA ruling T4: ${status} retains the exact live result-workspace link`).toStrictEqual(['/workspaces/f1-retained-live-workspace/chat?panel=tasks'])
    expect.soft(screen.queryAllByTestId('tool-call-badge'), `CA ruling T4: ${status} never replaces the card with a generic row`).toHaveLength(0)
    expect.soft(screen.queryAllByTestId('tool-call-compact-line'), 'no name-only generic line either').toHaveLength(0)
    expect.soft(screen.queryByText('Done', { exact: true }), `CA ruling T4: ${status} must not fall back to generic Done`).toBeNull()
    expect.soft(screen.queryByText('Running', { exact: true }), `CA ruling T4: ${status} must not restart the settled call`).toBeNull()
    view.unmount()
  }
})

// CA ruling A + addendum. ID check: Verified preview Retry is known same-ID
// reuse, but only settled -> newer settled (rest_preview_retry.go:155,
// 384-388,417-423,494-502). Other fresh settled-ID running restarts remain
// Unknown. Here both pages name the SAME saved call, not a new execution.
it('T5 CA ruling: an older saved settlement survives later running then pending copies', async () => {
  deliver({ type: 'session_state', session_id: SID, user_id: 'f1-reader', pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' } })
  await readHistory(page([entry(1, {
    id: SOURCE, type: 'tool_call', role: 'assistant', content: '', turn_id: TURN,
    tool_calls: [{ id: CALL, tool: 'delete_task', status: 'error', parameters: { task_id: TASK }, result: SAVED_RESULT, error: SAVED_ERROR, content_state: 'full' }],
  })]))
  expect(outcomes(), 'instrument: the initial real history read established the older saved error').toStrictEqual([{ id: CALL, status: 'error', result: SAVED_RESULT, error: SAVED_ERROR }])
  expect(bucket().toolCalls, 'instrument: no live call supplies this saved settlement').toStrictEqual({})

  for (const status of ['running', 'pending'] as const) {
    vi.setSystemTime(status === 'running' ? RUNNING_AT : PENDING_AT)
    await readHistory(page([entry(1, {
      id: SOURCE, type: 'tool_call', role: 'assistant', content: '', turn_id: TURN,
      timestamp: status === 'running' ? RUNNING_AT : PENDING_AT,
      tool_calls: [{ id: CALL, tool: 'delete_task', status, parameters: { task_id: TASK }, content_state: 'full' }],
    })]))
    expect.soft(outcomes(), `CA ruling T5: later ${status} preserves the exact saved error, result and reason`).toStrictEqual([{ id: CALL, status: 'error', result: SAVED_RESULT, error: SAVED_ERROR }])
    const view = await renderSavedCard()
    expect.soft(screen.queryAllByRole('alert').map(node => node.textContent), `CA ruling T5: ${status} retains the settled saved failure`).toStrictEqual([`I couldn't delete the task. ${SAVED_ERROR}`])
    expect.soft(screen.queryAllByTestId('task-tool-card'), `CA ruling T5: ${status} must not convert failure into a success card`).toHaveLength(0)
    expect.soft(screen.queryAllByTestId('task-tool-link-open'), `CA ruling T5: ${status} must not invent a result-workspace link`).toHaveLength(0)
    expect.soft(screen.queryAllByTestId('tool-call-badge'), `CA ruling T5: ${status} must not replace the alert with a generic row`).toHaveLength(0)
    expect.soft(screen.queryAllByTestId('tool-call-compact-line'), 'no name-only generic line either').toHaveLength(0)
    expect.soft(screen.queryByText('Done', { exact: true }), `CA ruling T5: ${status} must not claim generic Done`).toBeNull()
    expect.soft(screen.queryByText('Running', { exact: true }), `CA ruling T5: ${status} must not restart the saved settled call`).toBeNull()
    view.unmount()
  }
})
