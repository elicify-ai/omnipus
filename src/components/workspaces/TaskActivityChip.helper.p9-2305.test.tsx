// #2305 specification: an approval raised by a helper of a task's run belongs
// to that task. Expected behaviour follows the specification: the approval's
// chat is its root session, so a helper's own session does not hide the wait
// from the task.
import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { TaskActivityChip, taskAwaitingApproval } from './TaskActivityChip'
import { useToolApprovalStore, type PendingToolApproval } from '@/store/toolApproval'
import type { Task } from '@/lib/api'

function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-helper-1',
    title: 'Build the landing page',
    status: 'in_progress',
    action: 'llm',
    priority: 3,
    workspace_id: 'ws-1',
    surface: 'user',
    owner: 'alice',
    created_by: 'alice',
    created_at: '2026-09-15T11:00:00Z',
    updated_at: '2026-09-15T11:00:00Z',
    session_id: 'task-run-session',
    last_activity_at: '2026-09-15T11:53:00Z',
    ...overrides,
  }
}

function approval(overrides: Partial<PendingToolApproval> = {}): PendingToolApproval {
  return {
    approvalId: 'approval-helper-1',
    toolCallId: 'call-helper-1',
    toolName: 'write_file',
    args: {},
    agentId: 'builder',
    sessionId: 'helper-session',
    rootSessionId: 'task-run-session',
    turnId: 'turn-1',
    expiresAt: Date.now() + 600_000,
    offeredActions: ['allow_once', 'deny', 'cancel'],
    allowDurations: [],
    ...overrides,
  }
}

describe('#2305 helper approval on a task', () => {
  it("a helper's approval counts for the task when the helper's root session is the task run", () => {
    const task = makeTask()
    const card = approval()
    expect(taskAwaitingApproval(task, [card])).toEqual(
      expect.objectContaining({ toolName: 'write_file', sessionId: 'helper-session' }),
    )
    useToolApprovalStore.setState({ queue: [card], resolvedIds: [] })
    render(<TaskActivityChip task={task} variant="panel" />)
    expect(screen.getByTestId('task-awaiting-approval')).toHaveTextContent(
      'Waiting for your approval to use write_file',
    )
  })

  it("a helper of another task does not count for this task", () => {
    const task = makeTask()
    const other = approval({ sessionId: 'other-helper-session', rootSessionId: 'other-task-run-session' })
    expect(taskAwaitingApproval(task, [other])).toBeNull()
    useToolApprovalStore.setState({ queue: [other], resolvedIds: [] })
    render(<TaskActivityChip task={task} variant="panel" />)
    expect(screen.queryByTestId('task-awaiting-approval')).not.toBeInTheDocument()
    expect(screen.getByTestId('task-last-activity')).toHaveTextContent(/^Last activity /)
  })
})
