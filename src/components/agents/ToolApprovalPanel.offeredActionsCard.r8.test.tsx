// ToolApprovalPanel.offeredActionsCard.r8.test.tsx — RED for UAT-2 finding
// F1, UI half (tester REPORT-2.md F1, validator REPORT-2.md STEP 2
// CONFIRMED: "the server evidently does not offer `cancel` on skill cards
// while the UI renders Cancel. Defect locus: UI offers an action the server
// refuses, silently.").
//
// Oracle (spec + contract, never the implementation):
// - ToolApprovalRequiredFrame / SessionStatePendingApproval (contracts,
//   C-24): `offered_actions` is server-computed "so a card rebuilt after a
//   reload offers exactly what the server accepts" — the card renders only
//   offered actions.
// - Spec line 3447 (Q1 ruling): `cancel` is listed in a card's
//   offered_actions whenever the card shows Cancel — so a frame without
//   cancel must show no Cancel button.
// - Spec line 1012 (UI states, Approval card row): "409 reasons shown on the
//   card" — a refused answer leaves the card on screen and answerable; it is
//   never silently removed (tester F1: the card disappeared, the agent kept
//   waiting, and after a reload the same card was back).
//
// Harness: the r8 pack — the real panel + real approval store; the network
// edge is the support double (setApprovalReply drives the 409).
//
// Historical RED on d01796612: (1) an omitted-cancel frame still renders
// Cancel; (2) a refused answer dequeues the card before the POST (dismissFirst)
// and nothing restores it — the card vanishes. The omitted-cancel converse is
// retained below as a synthetic protocol frame, not the synced real install card.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ToolApprovalRequiredFrame } from '@/lib/api/generated/asyncapi-types'
import { useToolApprovalStore } from '@/store/toolApproval'
import { ToolApprovalPanel } from './ToolApprovalPanel'
import {
  cleanupApprovalState, installApprovalNetwork, renderWithClient, resetSharedState, setApprovalReply, requests,
} from '../../../tests/l1-ui-red-u23/support'

const SESSION = 'r8-offered-session'
const NAME = 'notes-helper'
const R1 = '1'.repeat(64)
const NOT_OFFERED = 'This choice is not available for this request.'

// Synced C-24 / C-12 row 6: the real install card offers allow_once, deny,
// cancel, and no time choice. Cancel stores no allowance (Q1).
const INSTALL_FRAME: ToolApprovalRequiredFrame = {
  type: 'tool_approval_required', approval_id: 'r8-offer-install', tool_call_id: 'r8-offer-call-1',
  tool_name: 'install_skill', args: { name: NAME }, agent_id: 'agent-main', acting_agent_name: 'Mia',
  session_id: SESSION, turn_id: 'r8-offer-turn-1', expires_in_ms: 300_000,
  offered_actions: ['allow_once', 'deny', 'cancel'], allow_durations: [],
  skill: { key: NAME, name: NAME, display_name: NAME, revision: R1, unverified: true, open_checks: ['permission', 'trust'] },
}

// An ordinary bash card (S-119): the frame lists cancel, so Cancel renders.
const BASH_FRAME: ToolApprovalRequiredFrame = {
  type: 'tool_approval_required', approval_id: 'r8-offer-bash', tool_call_id: 'r8-offer-call-2',
  tool_name: 'bash', args: { command: 'ls' }, agent_id: 'agent-main', acting_agent_name: 'Mia',
  session_id: SESSION, turn_id: 'r8-offer-turn-2', expires_in_ms: 300_000,
  offered_actions: ['allow_once', 'allow_for', 'deny', 'cancel'], allow_durations: ['1h', '3h', '1d'],
}

// Synthetic protocol converse only: not a real install-card offer set. The UI
// must not invent Cancel for a frame that omits it, whatever the tool name.
const GENERIC_FRAME_WITHOUT_CANCEL: ToolApprovalRequiredFrame = {
  ...BASH_FRAME, approval_id: 'r8-offer-generic-no-cancel', tool_call_id: 'r8-offer-call-4',
  offered_actions: ['allow_once', 'deny'], allow_durations: [],
}

// The skill trust card as the fixed server raises it: the card shows Cancel,
// so the frame lists it (spec line 3447).
const TRUST_FRAME_WITH_CANCEL: ToolApprovalRequiredFrame = {
  type: 'tool_approval_required', approval_id: 'r8-offer-trust', tool_call_id: 'r8-offer-call-3',
  tool_name: 'Skill', args: { name: NAME }, agent_id: 'agent-main', acting_agent_name: 'Mia',
  session_id: SESSION, turn_id: 'r8-offer-turn-3', expires_in_ms: 300_000,
  offered_actions: ['approve_version', 'deny', 'cancel'], allow_durations: [],
  skill: { key: NAME, name: NAME, display_name: NAME, revision: R1, unverified: true, open_checks: ['trust'] },
}

function cardText(): string {
  const dialog = screen.queryByRole('dialog')
  return ((dialog ?? document.body).textContent ?? '').toLowerCase()
}

function mount(frame: ToolApprovalRequiredFrame) {
  act(() => useToolApprovalStore.getState().enqueue(frame))
  renderWithClient(<ToolApprovalPanel />)
}

beforeEach(() => {
  resetSharedState(SESSION)
  installApprovalNetwork()
})

afterEach(() => {
  cleanupApprovalState()
})

describe('F1 UI — the card renders only the server’s offered actions (C-24 frame contract; spec 3447)', () => {
  it('real install card: shows Cancel because synced C-24 lists it in offered_actions', () => {
    mount(INSTALL_FRAME)
    expect(screen.getByRole('button', { name: 'Deny' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Cancel' }), 'synced install offer set includes Cancel').toBeEnabled()
  })

  it('shows no Cancel on a frame whose offered_actions do not list cancel', () => {
    mount(GENERIC_FRAME_WITHOUT_CANCEL)
    expect(screen.getByRole('button', { name: 'Deny' })).toBeEnabled()
    expect(
      screen.queryByRole('button', { name: 'Cancel' }),
      'the frame contract: this synthetic frame omits cancel, so the UI must not invent it (Q1); this is not the real install offer set',
    ).not.toBeInTheDocument()
  })

  it('control: shows Cancel on a frame whose offered_actions list cancel', () => {
    mount(BASH_FRAME)
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeEnabled()
  })
})

describe('F1 UI — a refused answer never silently removes the card (spec 1012: 409 reasons shown on the card)', () => {
  it('keeps the card on screen with the refusal reason when the server answers 409', async () => {
    const user = userEvent.setup()
    mount(TRUST_FRAME_WITH_CANCEL)
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeEnabled()

    // The server refuses this answer (stale divergence): nothing stored, the
    // approval still pending — the card must stay and say why.
    setApprovalReply({ error: NOT_OFFERED }, 409)
    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    await waitFor(() => {
      expect(requests.some((r) => r.method === 'POST' && r.path.includes('/api/v1/tool-approvals/'))).toBe(true)
    })
    await waitFor(() => {
      expect(
        screen.getByTestId('tool-approval-panel'),
        'spec 1012: a refused answer is shown on the card, and the card stays answerable — it must not vanish silently (tester F1). Locator: the pending card is the inline tool-approval-panel section (the pre-fix build rendered it as a dialog; the element is the same card).',
      ).toBeInTheDocument()
    }, { timeout: 4000 })
    // Still answerable: the other offered actions stay clickable.
    expect(screen.getByRole('button', { name: 'Deny' })).toBeEnabled()
    expect(cardText()).toContain(NOT_OFFERED.toLowerCase())
    expect(cardText()).toContain(NAME.toLowerCase())
  })
})
