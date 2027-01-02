// #2084 F-1 / T1. Oracle: f1-report.md, Proposed fix 1, authorized by
// founder Q1 B in 2026-12-04-founder-2084-f1-q1-b.md. A saved running call
// outside the live store and active turn has effective running=false: the
// dispatcher's status and running flag must agree, retaining the task card.
// REAL: dispatcher, TaskToolCardBlock, GenericToolCall and router. The existing
// router harness replaces only jsdom's unsupported native window scrolling.
import { screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import type { ToolCall } from '@/lib/api'
import { renderWithTaskRouter } from '../../../../tests/task-tool-card/router'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'

it('T1: an inactive saved running delete_task renders the task card, never Delete task Done', async () => {
  const savedCall: ToolCall = {
    id: 'f1-saved-delete',
    tool: 'delete_task',
    params: { task_id: 'f1-task' },
    status: 'running',
    // No result: this is the stale approval-wait record, not a saved success.
  }
  const node = renderHistoricalToolCall({
    tc: savedCall,
    callId: savedCall.id,
    inlineEvents: undefined,
    activeSessionId: 'f1-saved-session',
    verboseChatEnabled: false,
    goalRecordEmpty: false,
    liteMode: false,
    // ChatScreen supplies false when the call is absent from toolCalls AND
    // its saved turn is not the active turn (report (a)1). Exercise the real
    // dispatcher with that input, rather than mocking the receiving card.
    running: false,
  })

  // Proposed fix 1 explicitly requires these two dispatch signals to agree.
  // DOM assertions below also reject a generic fallback or a missing row.
  expect.soft(node, 'T1: inactive saved call dispatches complete status AND isRunning=false').toMatchObject({
    props: { status: { type: 'complete' }, isRunning: false },
  })
  await renderWithTaskRouter(node)
  expect.soft(screen.queryAllByTestId('task-tool-card'), 'T1: retain exactly one task card for the saved delete').toHaveLength(1)
  expect.soft(
    screen.queryAllByTestId('task-tool-verb').map(element => element.textContent),
    'T1: the saved delete keeps its task-card heading (report Proposed fix 1; task guide)',
  ).toStrictEqual(['I deleted the task'])
  expect.soft(screen.queryAllByTestId('tool-call-badge'), 'T1: never downgrade the task card to a generic Delete task row').toHaveLength(0)
  expect.soft(screen.queryAllByTestId('tool-call-compact-line'), 'no name-only generic line either').toHaveLength(0)
  expect.soft(screen.queryByText('Done', { exact: true }), 'T1: stale running history must never claim generic Done').toBeNull()
  expect.soft(screen.queryByText('Running', { exact: true }), 'T1: an inactive call must not claim it is running').toBeNull()
  expect.soft(screen.queryByTestId('task-tool-link-open'), 'T1: no result workspace means no invented task link').toBeNull()
})
