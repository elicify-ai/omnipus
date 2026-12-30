// #2305 S-37/D3: real wire decoder, chat reducer, approval store and inline card.
// Time and HTTP are process edges; none of those product layers are mocked.
import { act, fireEvent, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientFrameTypes, type ServerFrame, type WsFrame } from '@/lib/api/generated/asyncapi-types'
import { parseFrameSafe } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { useToolApprovalStore } from '@/store/toolApproval'
import { ToolApprovalPanel } from './ToolApprovalPanel'
import {
  approvalPosts, cleanupApprovalState, installApprovalNetwork, renderWithClient, resetSharedState,
} from '../../../tests/l1-ui-red-u23/support'

const session = 'run-chat-s37'
const base = {
  approval_id: 'task-card-s37', tool_call_id: 'task-call-s37', turn_id: 'task-turn-s37',
  session_id: session, agent_id: 'agent-main', tool_name: 'delete_task',
  args: { task_id: 'fixture-task' }, offered_actions: ['allow_once', 'deny'], allow_durations: [],
}
const timed = { ...base, approval_id: 'chat-card-s37', tool_call_id: 'chat-call-s37', tool_name: 'write_file', args: { path: 'report.txt' } }
const elevenMinutes = 11 * 60_000
const CLIENT_FRAME_TYPES = new Set<string>(ClientFrameTypes)

function isServerFrame(frame: WsFrame): frame is ServerFrame {
  return !CLIENT_FRAME_TYPES.has(frame.type)
}

function deliver(frame: unknown) {
  const parsed = parseFrameSafe(JSON.stringify(frame))
  expect(parsed, 'contract accepts the frame as sent, without inventing expires_in_ms').not.toBeNull()
  if (parsed === null) throw new Error('BLOCKED: regenerated optional approval expiry contract required by #2305 §6')
  if (!isServerFrame(parsed)) throw new Error(`fixture produced a client frame, not a server frame: ${parsed.type}`)
  act(() => useChatStore.getState().handleFrame(parsed))
}

function snapshot(approvals: unknown[]) {
  deliver({ type: 'session_state', user_id: 'l1-red-user', emitted_at: new Date().toISOString(), pending_approvals: approvals })
}

function card() { return within(screen.getByTestId('tool-approval-panel')) }

beforeEach(() => {
  resetSharedState(session)
  useChatStore.getState().resetSession()
  installApprovalNetwork()
  vi.useFakeTimers()
})
afterEach(cleanupApprovalState)

it('explains that website-login approval applies to future runs of this task', () => {
  const login = {
    ...base, approval_id: 'login-card-s33', tool_call_id: 'login-call-s33', tool_name: 'browser_type',
    args: { selector: '#password', saved_login: 'password' },
  }
  deliver({ type: 'tool_approval_required', ...login })
  renderWithClient(<ToolApprovalPanel />)
  const message = screen.getByTestId('tool-approval-panel').textContent ?? ''
  expect(message).toMatch(/\b(?:future|later|next|subsequent|following)\s+(?:task\s+)?runs?\b/i)
  expect(message).toMatch(/\b(?:this|the same)\s+task\b/i)
  expect(card().queryByRole('button', { name: /allow for/i })).not.toBeInTheDocument()
  expect(card().queryByRole('progressbar')).not.toBeInTheDocument()
})

describe('S-37 approval with no server time limit', () => {
  it('survives elapsed time and fresh snapshot hydration; the same card posts a Yes', async () => {
    deliver({ type: 'tool_approval_required', ...base })
    const mounted = renderWithClient(<ToolApprovalPanel />)
    expect(card().getByRole('button', { name: 'Approve Once' })).toBeEnabled()
    expect(card().queryByText('Expires in', { exact: true })).not.toBeInTheDocument()
    expect(card().queryByRole('progressbar')).not.toBeInTheDocument()

    act(() => vi.advanceTimersByTime(elevenMinutes))
    snapshot([base])
    expect(useToolApprovalStore.getState().queue.map(item => item.approvalId)).toEqual([base.approval_id])
    expect(card().getByRole('button', { name: 'Approve Once' })).toBeEnabled()

    mounted.unmount()
    resetSharedState(session)
    expect(useToolApprovalStore.getState().queue).toEqual([])
    snapshot([base])
    renderWithClient(<ToolApprovalPanel />)
    expect(card().queryByText('Expires in', { exact: true })).not.toBeInTheDocument()
    expect(card().queryByText(/expired unanswered/i)).not.toBeInTheDocument()
    expect(card().queryByRole('progressbar')).not.toBeInTheDocument()
    expect(approvalPosts()).toEqual([])
    await act(async () => { fireEvent.click(card().getByRole('button', { name: 'Approve Once' })) })
    expect(approvalPosts()).toEqual([{ id: base.approval_id, body: { action: 'allow_once' } }])
    expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()
  })

  for (const ms of [0, 1, 600_000]) {
    it(`keeps chat expiry distinct from a missing expiry (${ms} ms)`, () => {
      snapshot([{ ...timed, expires_in_ms: ms }])
      renderWithClient(<ToolApprovalPanel />)
      if (ms === 0) {
        expect(card().getByText(/expired unanswered/i)).toBeInTheDocument()
        expect(card().queryByRole('button', { name: 'Approve Once' })).not.toBeInTheDocument()
      } else {
        expect(card().getByText('Expires in', { exact: true })).toBeInTheDocument()
        expect(card().getByRole('progressbar')).toBeInTheDocument()
        expect(card().getByText(ms === 1 ? '1s' : '10m 0s', { exact: true })).toBeInTheDocument()
      }
      act(() => vi.advanceTimersByTime(elevenMinutes))
      snapshot([])
      expect(useToolApprovalStore.getState().queue).toEqual([])
      expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()
      expect(approvalPosts()).toEqual([])
    })
  }
})
