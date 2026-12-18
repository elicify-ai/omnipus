// P8 design rev 3 §5.3 / §8.2 T-FE-1–3. Real cards, stores and API transport.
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

for (const surface of ['panel', 'modal'] as const) {
  describe(`P8 ${surface}`, () => {
    let Card: ComponentType
    beforeEach(async () => {
      resetSharedState('p8-chat')
      installApprovalNetwork()
      Card = surface === 'panel' ? await loadApprovalPanel() : (await import('./ToolApprovalModal')).ToolApprovalModal
    })
    afterEach(async () => { await cleanupApprovalState() })

    it('T-FE-1 combined card explains both unknown effects before affirmative buttons', () => {
      enqueue('blind_preflight')
      renderWithClient(<Card />)
      const headline = screen.getByText(/could not read which files or network addresses this command uses/i)
      expect(headline).toBeVisible()
      const explanation = screen.getByText(/what approving does/i)
      expect(explanation).toBeVisible()
      expect(screen.getByText(/this run only\. no file access is added/i)).toBeVisible()
      expect(screen.getByText(/the sandbox and protected.file rules still apply/i)).toBeVisible()
      expect(screen.getByText(reach, { exact: false })).toBeVisible()
      expect(screen.getByText(/remembers only network access/i)).toHaveTextContent(/Mia/)
      expect(screen.getByText(/remembers only network access/i)).toHaveTextContent(/all (?:its|her|their) chats/i)
      expect(screen.getByText(/commands Omnipus cannot read still ask each time/i)).toBeVisible()
      for (const label of [/^Approve Once$/i, /^Allow for 1 hour$/i, /^Allow for 3 hours$/i, /^Allow for 1 day$/i]) {
        const button = screen.getByRole('button', { name: label })
        expect(explanation.compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
      }
      expect(approvalPosts()).toEqual([])
    })

    it('T-FE-1 covered network gets a file-only headline', () => {
      enqueue('fs_preflight_blind')
      renderWithClient(<Card />)
      expect(screen.getByText(/could not read which files this command uses/i)).toBeVisible()
      expect(screen.queryByText(/could not read which files or network addresses/i)).not.toBeInTheDocument()
    })

    for (const kind of ['blind_preflight', 'fs_preflight', 'network_preflight']) {
      it(`T-FE-2 ${kind} has no misleading exact-command or prefix radio`, () => {
        enqueue(kind)
        renderWithClient(<Card />)
        expect(screen.getByRole('button', { name: /^Allow for 1 hour$/i })).toBeEnabled()
        expect(screen.queryByRole('radiogroup')).not.toBeInTheDocument()
        expect(screen.queryByRole('radio', { name: /Allow this exact command/i })).not.toBeInTheDocument()
        expect(screen.queryByTestId('scope-prefix')).not.toBeInTheDocument()
      })
      it(`T-FE-2 ${kind} timed answer omits scope on the actual POST`, async () => {
        enqueue(kind)
        renderWithClient(<Card />)
        fireEvent.click(screen.getByRole('button', { name: /^Allow for 3 hours$/i }))
        await waitFor(() => expect(approvalPosts()).toEqual([
          { id: 'p8-approval', body: { action: 'allow_for', duration: '3h' } },
        ]))
      })
    }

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
