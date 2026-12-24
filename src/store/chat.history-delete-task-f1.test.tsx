// #2084 F-1 / T2. Oracle: f1-report.md (a)3 and Proposed fix 2; founder
// Q1 B in 2026-12-04-founder-2084-f1-q1-b.md. A history read taken during
// approval must not erase a live result that arrived before its response.
// Task-card/link expectations: docs/tasks.md, "What you see in chat", and
// session-core-spec.md C-TASK-TOOLS. No expected result is derived from code.
// REAL: frame reducers, approval store, history request/baseline/read tick,
// REST adapter, merge/fold, historical dispatcher, task card and router.
// Only the HTTP response is held, using a promise barrier (no timing oracle).
import { screen, within } from '@testing-library/react'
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

const CALL = 'f1-approval-delete'
const TASK = 'f1-task'
const TURN = 'f1-delete-turn'
const APPROVAL = 'f1-delete-approval'
const RESULT = { text: JSON.stringify({ deleted: TASK, workspace_id: 'f1-result-workspace' }) }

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
  resetStores()
  useSessionStore.getState().setActiveSession(SID, 'mia')
})
afterEach(() => {
  resetStores()
  vi.unstubAllGlobals()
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

it('T2: live delete success survives an older approval-wait history page and stays a linked task card, not Done', async () => {
  deliver({
    type: 'session_state', session_id: SID, user_id: 'f1-reader',
    pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' },
    active_turn: { turn_id: TURN, agent_id: 'mia', started_at: STAMP },
  })
  deliver({ type: 'tool_call_start', session_id: SID, call_id: CALL, tool: 'delete_task', agent_id: 'mia', params: { task_id: TASK } })
  deliver({
    type: 'tool_approval_required', session_id: SID, approval_id: APPROVAL,
    tool_call_id: CALL, tool_name: 'delete_task', args: { task_id: TASK },
    agent_id: 'mia', turn_id: TURN,
    // Required wire fields only: this test resolves approval explicitly and
    // never advances a clock or relies on an expiry deadline.
    expires_in_ms: 60_000,
    // Required wire fields (C-24/C-26); the card reads them.
    offered_actions: ['allow_once', 'deny', 'cancel'],
    allow_durations: [],
  })
  expect(useToolApprovalStore.getState().queue.map(item => item.toolCallId), 'instrument: this exact delete is waiting for approval').toStrictEqual([CALL])
  expect(bucket().toolCalls[CALL].status, 'instrument: live delete is still running when the read starts').toBe('running')

  // The server saves an approval-wait call as pending on its own tool-only
  // source entry (report (a)3). Its saved source id is not the client-minted
  // live placeholder id. The real REST adapter must map pending to running.
  const stalePage = page([entry(1, {
    id: 'f1-saved-delete-source', type: 'tool_call', role: 'assistant', content: '', turn_id: TURN,
    tool_calls: [{ id: CALL, tool: 'delete_task', status: 'pending', parameters: { task_id: TASK }, content_state: 'full' }],
  })])
  expectValidPage(stalePage, [pos(1)], 1)
  const oldResponse = deferred<Response>()
  const fetch = vi.fn<typeof globalThis.fetch>(() => oldResponse.promise)
  vi.stubGlobal('fetch', fetch)
  const historyRead = useChatStore.getState().loadLatestHistory(SID)
  expect(fetch.mock.calls.map(([url]) => new URL(String(url), 'http://localhost').pathname), 'instrument: real history HTTP request is in flight').toStrictEqual([`/api/v1/sessions/${SID}/messages`])
  expect(bucket().history.requests.latest.status, 'instrument: request captured its baseline before the result').toBe('loading')

  deliver({ type: 'tool_approval_resolved', session_id: SID, approval_id: APPROVAL, state: 'approved' })
  deliver({ type: 'tool_call_result', session_id: SID, call_id: CALL, tool: 'delete_task', agent_id: 'mia', status: 'success', result: RESULT })
  expect(bucket().toolCalls[CALL], 'instrument: the real live reducer accepted the settled result before stale history arrives').toMatchObject({ status: 'success', result: RESULT })
  // Finish while the earlier HTTP response is still held. This folds the live
  // result into its message and clears the live map, exactly the saved-card
  // state that must survive a late approval-wait page (report (a)1/(a)3).
  deliver({ type: 'done', session_id: SID, turn_id: TURN, stats: { tokens: 0, cost: 0 } })
  expect(savedCalls().map(call => ({ id: call.id, status: call.status, result: call.result })), 'instrument: success was folded into exactly one message before history applied').toStrictEqual([{ id: CALL, status: 'success', result: RESULT }])
  expect(bucket().toolCalls, 'instrument: success is saved, no longer protected by a live call entry').toStrictEqual({})
  expect(bucket().activeTurnId, 'instrument: the delete turn has ended before stale history is released').toBeNull()

  oldResponse.resolve(new Response(JSON.stringify(stalePage), { status: 200, headers: { 'Content-Type': 'application/json' } }))
  await historyRead
  expect(bucket().history.requests.latest.status, 'instrument: stale response was accepted, not rejected or left pending').toBe('idle')
  expect(bucket().history.readerPositions, 'instrument: the actual history page committed its saved source').toStrictEqual([pos(1)])
  expect(fetch, 'instrument: no second history read healed the regression').toHaveBeenCalledTimes(1)

  const calls = savedCalls()
  expect(calls.map(call => call.id), 'T2: the delete remains visible exactly once after history applies').toStrictEqual([CALL])
  expect.soft(calls.map(call => call.status), 'T2: older pending history must not replace the live settled success with running').toStrictEqual(['success'])
  expect.soft(calls.map(call => call.result), 'T2: retain the exact live result and its workspace after stale history applies').toStrictEqual([RESULT])
  await renderWithTaskRouter(renderHistoricalToolCall({
    tc: calls[0], callId: CALL, inlineEvents: undefined, activeSessionId: SID,
    verboseChatEnabled: false, goalRecordEmpty: false, liteMode: false, running: false,
  }))
  expect.soft(screen.queryAllByTestId('task-tool-card'), 'T2: the settled delete must still render its task card').toHaveLength(1)
  expect.soft(screen.queryByText('Done', { exact: true }), 'T2: a stale page must not turn settled delete into generic Done').toBeNull()
  expect.soft(screen.queryAllByTestId('tool-call-badge'), 'T2: keep the task card, never generic Delete task').toHaveLength(0)
  expect.soft(screen.queryAllByTestId('tool-call-compact-line'), 'no name-only generic line either').toHaveLength(0)
  expect.soft(screen.queryAllByTestId('task-tool-verb').map(node => node.textContent), 'T2: retain the settled delete heading').toStrictEqual(['I deleted the task'])
  expect.soft(screen.queryByTestId('task-tool-link-open'), 'T2: preserve the link from the settled result workspace').toHaveAttribute('href', '/workspaces/f1-result-workspace/chat?panel=tasks')
  expect.soft(within(document.body).queryByText('Running', { exact: true }), 'T2: the settled call must not claim it is running').toBeNull()
})
