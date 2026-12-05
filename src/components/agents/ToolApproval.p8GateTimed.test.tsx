// P8 fix-round-1 R3, SFH-02; ordinary copy retained from C-24/C-26.
// Real panel/modal, approval store, click handler, transport and toast store.
// Only the existing fetch/socket process-edge fixture is doubled.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import type { ComponentType } from 'react'
import type { ToolApprovalResponse } from '@/lib/api/generated/openapi-types'
import { useToolApprovalStore, type PendingToolApproval } from '@/store/toolApproval'
import {
  approvalPosts, cleanupApprovalState, installApprovalNetwork, loadApprovalPanel,
  renderWithClient, resetSharedState, setApprovalReply, toasts,
} from '../../../tests/l1-ui-red-u23/support'

const approvalId = 'p8-gate-timed'

function enqueueTimedCard(kind?: string) {
  const pending: PendingToolApproval = {
    approvalId, toolCallId: 'p8-gate-call', toolName: 'bash',
    args: { command: 'ls "$OMNIPUS_ENV_PREFIX"', ...(kind ? { adr092_kind: kind } : {}) },
    agentId: 'mia', actingAgentName: 'Mia', sessionId: 'p8-gate-chat', rootSessionId: 'p8-gate-chat',
    turnId: 'p8-gate-turn', expiresAt: Date.now() + 600_000,
    offeredActions: ['allow_once', 'allow_for', 'deny', 'cancel'], allowDurations: ['1h', '3h', '1d'],
    segments: [{ segment_index: 0, command_text: 'ls "$OMNIPUS_ENV_PREFIX"', resolved_binary: '/bin/ls', classification: 'read', network_required: false, suggested_prefix: 'ls', prefix_available: true }],
  }
  act(() => useToolApprovalStore.setState({ queue: [pending] }))
}

function reply(overrides: Partial<ToolApprovalResponse>): ToolApprovalResponse {
  return { approval_id: approvalId, action: 'allow_for', status: 'ok', ...overrides }
}

function endTodayAt1405(): string {
  const end = new Date()
  end.setHours(14, 5, 0, 0)
  return end.toISOString()
}

for (const surface of ['panel', 'modal'] as const) {
  describe(`P8 gate R3 ${surface}`, () => {
    let Card: ComponentType
    beforeEach(async () => {
      resetSharedState('p8-gate-chat')
      installApprovalNetwork()
      Card = surface === 'panel' ? await loadApprovalPanel() : (await import('./ToolApprovalModal')).ToolApprovalModal
    })
    afterEach(async () => { await cleanupApprovalState() })

    // FIX-ROUND-1 R3 gives illustrative wording, not a mandatory sentence.
    // Assert its two actual promises: accepted choice, deferred recording.
    for (const kind of ['blind_preflight', 'fs_preflight', 'network_preflight']) {
      it(`${kind}: accepts timed choice without inventing a save failure or expiry`, async () => {
        const response = reply({
          grant_recorded: true,
          applied: { call_released: true, timed_allowance: true, trust_approved: false },
          // Deliberately no expires_at: the shell records its own allowance.
        })
        expect(response).not.toHaveProperty('expires_at')
        setApprovalReply(response)
        enqueueTimedCard(kind)
        renderWithClient(<Card />)
        fireEvent.click(screen.getByRole('button', { name: /^Allow for 1 hour$/i }))
        await waitFor(() => expect(useToolApprovalStore.getState().queue).toEqual([]))
        expect(approvalPosts()).toEqual([
          { id: approvalId, body: { action: 'allow_for', duration: '1h' } },
        ])
        expect(toasts()).toHaveLength(1)
        const message = toasts()[0].message
        expect(message).not.toContain('The time limit was not saved')
        expect(message).toMatch(/(?:time|timed) choice accepted/i)
        expect(message).toBe('Time choice accepted for Mia. The shell records the allowance after approval.')
        expect(message).not.toMatch(/\buntil\b|\b\d{1,2}:\d{2}\b|already (?:saved|recorded)/i)
      })
    }

    const ordinaryCases = [
      {
        name: 'recorded allowance retains the exact success text',
        response: () => reply({
          grant_recorded: true, expires_at: endTodayAt1405(),
          applied: { call_released: true, timed_allowance: true, trust_approved: false },
        }),
        expected: { message: 'Allowed for Mia until 14:05.', variant: 'success' },
      },
      {
        name: 'explicit save failure retains the exact warning and reason',
        response: () => reply({
          grant_recorded: false,
          applied: { call_released: true, timed_allowance: false, trust_approved: false },
          not_applied_reason: 'the approval store is read-only',
        }),
        expected: { message: 'Approved for this request only. The time limit was not saved: the approval store is read-only.', variant: 'warning' },
      },
      {
        name: 'absent applied retains the exact ordinary warning',
        response: () => reply({ not_applied_reason: 'the approval store is read-only' }),
        expected: { message: 'Approved for this request only. The time limit was not saved: the approval store is read-only.', variant: 'warning' },
      },
      {
        name: 'missing recorded expiry is not treated as a shell-preflight answer',
        response: () => reply({ applied: { call_released: true, timed_allowance: true, trust_approved: false } }),
        expected: { message: 'Approved for this request only. The time limit was not saved.', variant: 'warning' },
      },
    ]
    for (const row of ordinaryCases) {
      it(`ordinary timed answer: ${row.name}`, async () => {
        setApprovalReply(row.response())
        enqueueTimedCard()
        renderWithClient(<Card />)
        fireEvent.click(screen.getByRole('button', { name: /^Allow for 1 hour$/i }))
        await waitFor(() => expect(toasts()).toEqual([row.expected]))
        expect(useToolApprovalStore.getState().queue).toEqual([])
        expect(approvalPosts()).toEqual([
          { id: approvalId, body: { action: 'allow_for', duration: '1h', scope: 'exact' } },
        ])
      })
    }
  })
}
