// #2305 specification: T-FE-1–3. Real cards, stores and API transport.
// Only fetch/socket boundaries use the existing shared test fixture.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import type { ComponentType } from 'react'
import { useToolApprovalStore, type PendingToolApproval } from '@/store/toolApproval'
import {
  approvalPosts, cleanupApprovalState, installApprovalNetwork, loadApprovalPanel,
  renderWithClient, resetSharedState,
} from '../../../tests/l1-ui-red-u23/support'

const reach = "No address is visible in the command text. Approving lets this command reach any address on ports 53, 80 and 443, plus Omnipus's local proxy port. The operating system limits ports, not addresses; the proxy's address list still applies to traffic sent through it."

function enqueue(kind?: string) {
  const pending: PendingToolApproval = {
    approvalId: 'p8-approval', toolCallId: 'p8-call', toolName: 'bash',
    args: { command: 'ls "$OMNIPUS_ENV_PREFIX"', note: reach, ...(kind ? { adr092_kind: kind } : {}) },
    agentId: 'mia', actingAgentName: 'Mia', sessionId: 'p8-chat', rootSessionId: 'p8-chat',
    turnId: 'p8-turn', expiresAt: Date.now() + 600_000,
    offeredActions: ['allow_once', 'allow_for', 'deny', 'cancel'], allowDurations: ['1h', '3h', '1d'],
    segments: [{ segment_index: 0, command_text: 'ls "$OMNIPUS_ENV_PREFIX"', resolved_binary: '/bin/ls', classification: 'read', network_required: false, suggested_prefix: 'ls', prefix_available: true }],
  }
  act(() => useToolApprovalStore.setState({ queue: [pending] }))
}

function enqueueDestructive() {
  const pending: PendingToolApproval = {
    approvalId: 'p8-approval', toolCallId: 'p8-call', toolName: 'bash',
    args: { command: 'rm -rf /srv/customer-archive', adr092_kind: 'destructive', note: 'This deletes /srv/customer-archive for good.' },
    agentId: 'mia', actingAgentName: 'Mia', sessionId: 'p8-chat', rootSessionId: 'p8-chat',
    turnId: 'p8-turn', expiresAt: Date.now() + 600_000,
    offeredActions: ['allow_once', 'deny', 'cancel'], allowDurations: [],
    segments: [{ segment_index: 0, command_text: 'rm -rf /srv/customer-archive', resolved_binary: '/bin/rm', classification: 'destructive', network_required: false }],
  }
  act(() => useToolApprovalStore.setState({ queue: [pending] }))
}

for (const surface of ['panel', 'modal'] as const) {
  describe(`P8 ${surface}`, () => {
    let Card: ComponentType
    beforeEach(async () => {
      resetSharedState('p8-chat')
      installApprovalNetwork()
      Card = surface === 'panel' ? await loadApprovalPanel() : (await import('./ToolApprovalModal')).ToolApprovalModal
    })
    afterEach(async () => { await cleanupApprovalState() })

    it('T-FE-2 destructive has no exact-command, prefix or time choice', () => {
      enqueueDestructive()
      renderWithClient(<Card />)
      expect(screen.getByRole('button', { name: /^Approve Once$/i })).toBeEnabled()
      expect(screen.getByRole('button', { name: /^Deny$/i })).toBeEnabled()
      expect(screen.getByRole('button', { name: /^Cancel$/i })).toBeEnabled()
      expect(screen.queryByRole('radiogroup')).not.toBeInTheDocument()
      expect(screen.queryByRole('radio', { name: /Allow this exact command/i })).not.toBeInTheDocument()
      expect(screen.queryByTestId('scope-prefix')).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /^Allow for /i })).not.toBeInTheDocument()
    })
    it('T-FE-2 destructive answer carries no scope and no time', async () => {
      enqueueDestructive()
      renderWithClient(<Card />)
      fireEvent.click(screen.getByRole('button', { name: /^Approve Once$/i }))
      await waitFor(() => expect(approvalPosts()).toEqual([
        { id: 'p8-approval', body: { action: 'allow_once' } },
      ]))
    })

    it('T-FE-3 ordinary bash Ask keeps exact and prefix scope, including the posted choice (control)', async () => {
      enqueue()
      renderWithClient(<Card />)
      expect(screen.getByRole('radio', { name: /Allow this exact command/i })).toHaveAttribute('aria-checked', 'true')
      fireEvent.click(screen.getByTestId('scope-prefix'))
      expect(screen.getByTestId('scope-prefix')).toHaveAttribute('aria-checked', 'true')
      fireEvent.click(screen.getByRole('button', { name: /^Allow for 1 hour$/i }))
      await waitFor(() => expect(approvalPosts()).toEqual([
        { id: 'p8-approval', body: { action: 'allow_for', duration: '1h', scope: 'prefix' } },
      ]))
    })
  })
}
