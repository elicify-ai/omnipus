// #2305 Order 57: exercise both real card surfaces against the same HTTP contract.
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { ToolApprovalModal } from './ToolApprovalModal'
import { ToolApprovalPanel } from './ToolApprovalPanel'
import { useToolApprovalStore, type PendingToolApproval } from '@/store/toolApproval'
import {
  approvalPosts,
  cleanupApprovalState,
  installApprovalNetwork,
  renderWithClient,
  resetSharedState,
  setApprovalReply,
  toasts,
} from '../../../tests/l1-ui-red-u23/support'

const SAVED = 'The approval is saved for later runs of this task. This request was already closed.'
const NOT_APPLIED = 'This request was already closed before your approval arrived, so your approval was not applied.'
const card: PendingToolApproval = {
  approvalId: 'closed-login-card',
  toolCallId: 'closed-login-call',
  toolName: 'browser_type',
  args: { selector: '#password', saved_login: 'password' },
  agentId: 'agent-main',
  sessionId: 'login-chat',
  turnId: 'login-turn',
  expiresAt: Infinity,
  offeredActions: ['allow_once', 'deny'],
  allowDurations: [],
}

beforeEach(() => {
  resetSharedState('login-chat')
  installApprovalNetwork()
})
afterEach(async () => { await cleanupApprovalState() })

describe.each([
  ['panel', ToolApprovalPanel],
  ['modal', ToolApprovalModal],
] as const)('closed login request in the %s', (_surface, Approval) => {
  it.each([
    { name: 'saved 410 is neutral', status: 410, error: SAVED, button: 'Approve Once', action: 'allow_once', offeredActions: card.offeredActions, expected: [{ variant: 'default', message: SAVED }] },
    { name: 'generic 410 still warns', status: 410, error: 'approval already resolved', button: 'Approve Once', action: 'allow_once', offeredActions: card.offeredActions, expected: [{ variant: 'warning', message: NOT_APPLIED }] },
    { name: 'generic 404 still warns', status: 404, error: 'not found', button: 'Approve Once', action: 'allow_once', offeredActions: card.offeredActions, expected: [{ variant: 'warning', message: NOT_APPLIED }] },
    { name: 'late Deny is silent', status: 410, error: 'approval already resolved', button: 'Deny', action: 'deny', offeredActions: card.offeredActions, expected: [] },
    { name: 'late Cancel is silent on an ordinary card', status: 410, error: 'approval already resolved', button: 'Cancel', action: 'cancel', offeredActions: ['allow_once', 'deny', 'cancel'] as PendingToolApproval['offeredActions'], expected: [] },
  ])('$name', async ({ status, error, button, action, offeredActions, expected }) => {
    setApprovalReply({ error }, status)
    const pending: PendingToolApproval = action === 'cancel'
      ? { ...card, toolName: 'write_file', args: { path: 'example.txt' }, offeredActions }
      : { ...card, offeredActions }
    act(() => useToolApprovalStore.setState({ queue: [pending] }))
    renderWithClient(<Approval />)

    fireEvent.click(screen.getByRole('button', { name: button, exact: true }))

    await waitFor(() => {
      expect(useToolApprovalStore.getState().queue).toEqual([])
      expect(useToolApprovalStore.getState().resolvedIds).toContain(card.approvalId)
      expect(toasts()).toEqual(expected)
    })
    expect(screen.queryByRole('button', { name: button, exact: true })).not.toBeInTheDocument()
    expect(approvalPosts()).toEqual([{ id: card.approvalId, body: { action } }])
  })
})
