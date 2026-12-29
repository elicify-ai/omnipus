// #2084 F-1: the cause report's Proposed fix 2 protects only a stale read;
// founder Q1 B and the CHECK-gap brief do not grant blanket live precedence.
// A saved error read AFTER live success settled is authoritative. Error UI:
// docs/tasks.md, "What you see in chat" (exact reason, alert, no success card).
// REAL: frame reducers, history request/baseline, REST adapter, merge/fold,
// historical dispatcher, task failure UI and router. Only HTTP and Date are
// controlled; no production reducer, merge function or component is mocked.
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

const CALL = 'f1-newer-settled-delete'
const TASK = 'f1-newer-task'
const TURN = 'f1-newer-delete-turn'
const LIVE_RESULT = { text: JSON.stringify({ deleted: TASK, workspace_id: 'f1-older-success-workspace' }) }
const SAVED_ERROR = 'task "f1-newer-task" not found'
const SAVED_RESULT = { text: SAVED_ERROR }
// One second distinguishes the fixture instants; no elapsed-time threshold.
const SAVED_AT = '2026-10-21T10:00:01Z'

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

it('T3: a newer saved settled delete error replaces earlier live success and stays visible as the saved failure', async () => {
  deliver({
    type: 'session_state', session_id: SID, user_id: 'f1-reader',
    pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' },
    active_turn: { turn_id: TURN, agent_id: 'mia', started_at: STAMP },
  })
  deliver({ type: 'tool_call_start', session_id: SID, call_id: CALL, tool: 'delete_task', agent_id: 'mia', params: { task_id: TASK } })
  deliver({ type: 'tool_call_result', session_id: SID, call_id: CALL, tool: 'delete_task', agent_id: 'mia', status: 'success', result: LIVE_RESULT })
  deliver({ type: 'done', session_id: SID, turn_id: TURN, stats: { tokens: 0, cost: 0 } })
  expect(savedCalls().map(call => ({ id: call.id, status: call.status, result: call.result })), 'instrument: real reducers folded the earlier live success before any history read').toStrictEqual([{ id: CALL, status: 'success', result: LIVE_RESULT }])
  expect(bucket().toolCalls, 'instrument: no live-map call can mask the saved result').toStrictEqual({})
  expect(bucket().activeTurnId, 'instrument: the live turn ended before the newer read starts').toBeNull()

  // Unlike T2, the read starts AFTER live settlement. The saved source has its
  // own id and a later terminal outcome for the SAME call id. It must not be
  // patched back to the older success just because this tab saw success live.
  vi.setSystemTime(SAVED_AT)
  const newerPage = page([entry(1, {
    id: 'f1-newer-saved-delete-source', type: 'tool_call', role: 'assistant',
    content: '', turn_id: TURN, timestamp: SAVED_AT,
    tool_calls: [{
      id: CALL, tool: 'delete_task', status: 'error', parameters: { task_id: TASK },
      result: SAVED_RESULT, error: SAVED_ERROR, content_state: 'full',
    }],
  })])
  expectValidPage(newerPage, [pos(1)], 1)
  const response = deferred<Response>()
  const fetch = vi.fn<typeof globalThis.fetch>(() => response.promise)
  vi.stubGlobal('fetch', fetch)
  const historyRead = useChatStore.getState().loadLatestHistory(SID)
  expect(fetch.mock.calls.map(([url]) => new URL(String(url), 'http://localhost').pathname), 'instrument: one real history HTTP request captured the already-settled baseline').toStrictEqual([`/api/v1/sessions/${SID}/messages`])
  expect(bucket().history.requests.latest.status, 'instrument: the newer read is pending').toBe('loading')
  response.resolve(new Response(JSON.stringify(newerPage), { status: 200, headers: { 'Content-Type': 'application/json' } }))
  await historyRead

  expect(bucket().history.requests.latest.status, 'instrument: the newer saved page committed without rejection').toBe('idle')
  expect(bucket().history.readerPositions, 'instrument: the saved source is in the actual reader').toStrictEqual([pos(1)])
  expect(fetch, 'instrument: no second read or live result frame healed the state').toHaveBeenCalledTimes(1)
  const calls = savedCalls()
  expect(calls.map(call => ({ id: call.id, status: call.status, result: call.result, error: call.error })), 'T3: retain exactly the newer saved error and payload, never the older live success').toStrictEqual([{ id: CALL, status: 'error', result: SAVED_RESULT, error: SAVED_ERROR }])
  await renderWithTaskRouter(renderHistoricalToolCall({
    tc: calls[0], callId: CALL, inlineEvents: undefined, activeSessionId: SID,
    verboseChatEnabled: false, goalRecordEmpty: false, liteMode: false, running: false,
  }))
  expect(screen.queryAllByRole('alert').map(node => node.textContent), 'T3: show the saved failure reason unchanged, naming delete').toStrictEqual([`I couldn't delete the task. ${SAVED_ERROR}`])
  expect(screen.queryAllByTestId('task-tool-card'), 'T3: the older live success must not render a success card').toHaveLength(0)
  expect(screen.queryAllByTestId('task-tool-link-open'), 'T3: a saved error with no workspace must not inherit the older success link').toHaveLength(0)
  expect(screen.queryAllByTestId('tool-call-badge'), 'T3: the saved failure is an alert, not a generic Done row').toHaveLength(0)
  expect(screen.queryAllByTestId('tool-call-compact-line'), 'T3: the saved failure is an alert, not a generic Done row').toHaveLength(0)
  expect(screen.queryByText('Done', { exact: true }), 'T3: a newer failed call must not claim Done').toBeNull()
  expect(savedCalls().map(call => ({ id: call.id, status: call.status, result: call.result, error: call.error })), 'T3: rendering keeps the newer saved error in state').toStrictEqual([{ id: CALL, status: 'error', result: SAVED_RESULT, error: SAVED_ERROR }])
})
