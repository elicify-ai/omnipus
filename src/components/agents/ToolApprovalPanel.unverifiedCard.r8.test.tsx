// ToolApprovalPanel.unverifiedCard.r8.test.tsx — R8 RED (V-3, ST-10).
//
// Oracle: C-12 decision table (spec lines 293-296) and ST-10 — the trust
// card (row 3) is a card "naming the skill as unverified", the combined
// card (row 4) names it too, and the install card (row 6) "names the skill
// as unverified". The Mac hands-on fail: the card never says the skill is
// unverified — the frame's `skill` object reaches the panel only as
// skillName/skillUnverifiedInstall, and neither is rendered as text.
//
// The spec fixes the REQUIREMENT (the card names the skill and says it is
// unverified), not the sentence, so the assertion checks exactly that: the
// skill's display name and the word "unverified" are both present in the
// visible card. Final wording belongs to omnipus-voice in the green round.
//
// Harness: the pack's real panel + real approval store; the network edge is
// the existing support double (ApprovalCard.answerStates.test.tsx pattern).
// No answer is pressed — this pins what the card SHOWS.
//
// RED today: no card text contains the word "unverified".
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { act, screen } from '@testing-library/react'
import type { ToolApprovalRequiredFrame } from '@/lib/api/generated/asyncapi-types'
import { useToolApprovalStore } from '@/store/toolApproval'
import { ToolApprovalPanel } from './ToolApprovalPanel'
import {
  cleanupApprovalState, installApprovalNetwork,
  renderWithClient, resetSharedState,
} from '../../../tests/l1-ui-red-u23/support'

const SESSION = 'r8-unverified-session'
const NAME = 'notes-helper'
const R1 = '1111111111111111111111111111111111111111111111111111111111111111'

// C-12 row 3: the trust card — trust open, permission not.
const TRUST_FRAME: ToolApprovalRequiredFrame = {
  type: 'tool_approval_required', approval_id: 'r8-trust', tool_call_id: 'r8-call-1',
  tool_name: 'Skill', args: { name: NAME }, agent_id: 'agent-main', acting_agent_name: 'Mia',
  session_id: SESSION, turn_id: 'r8-turn-1', expires_in_ms: 300_000,
  offered_actions: ['approve_version', 'deny'], allow_durations: [],
  skill: { key: NAME, name: NAME, display_name: NAME, revision: R1, unverified: true, open_checks: ['trust'] },
}

// C-12 row 4: the combined card — trust open AND permission open.
const COMBINED_FRAME: ToolApprovalRequiredFrame = {
  ...TRUST_FRAME, approval_id: 'r8-combined', tool_call_id: 'r8-call-2', turn_id: 'r8-turn-2',
  offered_actions: ['approve_version', 'approve_version_allow_for', 'deny'],
  allow_durations: ['1h', '3h', '1d'],
  skill: { key: NAME, name: NAME, display_name: NAME, revision: R1, unverified: true, open_checks: ['permission', 'trust'] },
}

// C-12 row 6: the install card — install_skill of an unverified skill.
const INSTALL_FRAME: ToolApprovalRequiredFrame = {
  ...TRUST_FRAME, approval_id: 'r8-install', tool_call_id: 'r8-call-3', turn_id: 'r8-turn-3',
  tool_name: 'install_skill', offered_actions: ['approve_version', 'deny'], allow_durations: [],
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

describe('V-3 — the approval cards say the skill is unverified (C-12 rows 3, 4, 6; ST-10)', () => {
  it.each([
    ['trust card', TRUST_FRAME],
    ['combined card', COMBINED_FRAME],
    ['install card', INSTALL_FRAME],
  ])('the %s names the skill and says it is unverified', (_label, frame) => {
    mount(frame)

    const text = cardText()
    expect(text, 'C-12: the card names the skill').toContain(NAME.toLowerCase())
    expect(
      text,
      'C-12 rows 3/4/6, ST-10: the card says the skill is unverified — today the frame reaches the panel but never as text',
    ).toMatch(/unverified/)
  })

  it('control: a verified skill does not claim it is unverified', () => {
    mount({
      ...TRUST_FRAME, approval_id: 'r8-verified', tool_call_id: 'r8-call-4', turn_id: 'r8-turn-4',
      offered_actions: ['allow_once', 'allow_for', 'deny'], allow_durations: ['1h', '3h', '1d'],
      skill: { key: NAME, name: NAME, display_name: NAME, revision: R1, unverified: false, open_checks: ['permission'] },
    })
    expect(
      cardText(),
      'the word only appears when the skill really is unverified (C-5)',
    ).not.toMatch(/unverified/)
  })
})
