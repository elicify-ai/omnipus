// AgentSkillsGroup.omnipusVisibleReason.test.tsx — RED for UAT-2 row ST-08
// (tester REPORT-2.md ST-08 FAIL part; validator REPORT-2.md STEP 2: ST-08
// CONFIRMED FAIL — "S-22's 'visible reason' is sr-only in the editor; the
// visible rendering is the tooltip").
//
// Oracle (spec, never the implementation) — S-22 (spec line 1424):
//   "its Ask badge is disabled and its visible reason, linked with
//    aria-describedby, reads 'Omnipus takes no per-agent Ask; set Ask
//    globally or use Deny.'"
// The sentence must be the row's VISIBLE reason. What jsdom can and cannot
// pin, stated plainly: jsdom has no layout, so "visible" is pinned at the
// DOM level — the sentence element holding the exact spec wording must not
// be screen-reader-only content (no sr-only class, not hidden, not
// aria-hidden). The pixel half of "visible on screen" is real-browser
// evidence (validator RV2-ST08), not a jsdom claim.
//
// Harness: the real AgentSkillsGroup row (AgentSkillsGroup.link.r8.test.tsx
// pattern); no mocks — the component takes plain props.
//
// RED on d01796612: the sentence is rendered only inside
// <span className="sr-only"> (AgentSkillsGroup.tsx), so the visible-reason
// pin fails; the disabled-badge and aria-describedby legs pass (instrument
// controls proving the row and the linkage exist).
import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import type { AgentSkillEntry } from '@/lib/api/generated/openapi-types'
import { AgentSkillsGroup } from './AgentSkillsGroup'

// S-22's own row: Omnipus's write-skill at global Ask.
const WRITE_SKILL: AgentSkillEntry = {
  key: 'write-skill',
  name: 'write-skill',
  display_name: 'Write skill',
  granted: true,
  project_workspace: null,
  configured_policy: null,
  global_policy: 'ask',
  effective_policy: 'ask',
  unverified: false,
}

// The exact spec wording (S-22), not a value read off the component.
const S22_SENTENCE = 'Omnipus takes no per-agent Ask; set Ask globally or use Deny.'

function mountOmnipusRow() {
  render(
    <AgentSkillsGroup
      agentId="omnipus"
      skills={[WRITE_SKILL]}
      overrides={{}}
      godMode={false}
      disabled={false}
      onChange={vi.fn()}
    />,
  )
}

describe('ST-08 — the locked row shows its reason visibly (S-22)', () => {
  it('renders the S-22 sentence as visible row content, linked from the Ask badge', () => {
    mountOmnipusRow()
    const row = screen.getByTestId('agent-skill-row-write-skill')

    // Instrument control 1 (S-22's Given): the Ask badge is disabled.
    const ask = within(row).getByRole('button', { name: 'Ask' })
    expect(ask, 'S-22: the Ask badge is disabled').toBeDisabled()

    // Instrument control 2: the badge links the reason with aria-describedby,
    // and that linked element holds the exact spec sentence.
    const describedIds = (ask.getAttribute('aria-describedby') ?? '').split(/\s+/).filter(Boolean)
    expect(
      describedIds.length,
      'S-22: the reason is linked with aria-describedby from the Ask badge',
    ).toBeGreaterThan(0)
    const reason = describedIds
      .map((id) => document.getElementById(id))
      .find((el): el is HTMLElement => !!el && el.textContent?.includes(S22_SENTENCE) === true)
    expect(reason, `S-22: a described-by element reads the exact sentence "${S22_SENTENCE}"`).toBeTruthy()

    // The pin (RED today): the sentence is VISIBLE row content, not
    // screen-reader-only material. jsdom pins the DOM-level form — the
    // element is not sr-only, not hidden, not aria-hidden; the pixels are
    // the validator's real-browser evidence, not a jsdom claim.
    expect(
      reason!.className,
      'S-22: the visible reason must not be screen-reader-only content (today the sentence is a sr-only span; the only visible rendering is the hover tooltip)',
    ).not.toMatch(/\bsr-only\b/)
    expect(reason!.hasAttribute('hidden'), 'the reason element is not hidden').toBe(false)
    expect(reason!.getAttribute('aria-hidden'), 'the reason element is not aria-hidden').not.toBe('true')
  })

  // CHECK gap, mutant M6 (CHECK-REPORT-23d492e24 finding 6, survivor table):
  // the generic locked row — a NON-Omnipus agent's granted skill denied
  // globally — must show its reason on screen too. Oracle (spec, never the
  // component): spec :978 — "A skill granted to an agent but denied
  // globally: the agent's row shows Deny, Allow and Ask disabled with the
  // tooltip 'The global setting is Deny. Change it on Skills & Tools
  // first.'" (FR-023, spec :3118, words the same sentence); ST-08: the
  // reason is on screen, not only the tooltip. The sentence below is the
  // spec's wording, not a value read off the component. jsdom pins the
  // DOM-level form of "visible" — same statement as the S-22 test above.
  const DENY_SENTENCE = 'The global setting is Deny. Change it on Skills & Tools first.'

  const DENIED_SKILL: AgentSkillEntry = {
    key: 'notes-helper',
    name: 'notes-helper',
    display_name: 'Notes helper',
    granted: true,
    project_workspace: null,
    configured_policy: null,
    global_policy: 'deny',
    effective_policy: 'deny',
    unverified: true,
  }

  it('renders the deny lock sentence as visible row content for a non-Omnipus locked row (ST-08; kills mutant M6)', () => {
    render(
      <AgentSkillsGroup
        agentId="jim"
        skills={[DENIED_SKILL]}
        overrides={{}}
        godMode={false}
        disabled={false}
        onChange={vi.fn()}
      />,
    )
    const row = screen.getByTestId('agent-skill-row-notes-helper')

    // Instrument controls (spec :978 Given): the locked controls Allow and
    // Ask are disabled. The accepted DOM form is PolicyBadge's documented
    // locked-badge design (src/components/shared/PolicyBadge.tsx:27): the
    // badge stays focusable with aria-disabled="true" — the real disabled
    // attribute is dropped precisely so the spec's tooltip can attach and a
    // click reveals the reason. This form is unchanged from d01796612 to
    // head (both r2 gate failure dumps show aria-disabled="true"), so the
    // control is stable across the RED and GREEN states this file proves.
    expect(within(row).getByRole('button', { name: 'Allow' })).toHaveAttribute('aria-disabled', 'true')
    expect(within(row).getByRole('button', { name: 'Ask' })).toHaveAttribute('aria-disabled', 'true')

    // The lock reason is linked with aria-describedby from a LOCKED badge:
    // AgentSkillsGroup passes describedBy only for locked badges (the active
    // Deny badge carries no reason link), so the anchor is the locked Ask
    // badge; the linked element must hold the exact spec sentence.
    const ask = within(row).getByRole('button', { name: 'Ask' })
    const describedIds = (ask.getAttribute('aria-describedby') ?? '').split(/\s+/).filter(Boolean)
    expect(describedIds.length, 'the lock reason is linked with aria-describedby').toBeGreaterThan(0)
    const reason = describedIds
      .map((id) => document.getElementById(id))
      .find((el): el is HTMLElement => !!el && el.textContent?.includes(DENY_SENTENCE) === true)
    expect(reason, `a described-by element reads the exact sentence "${DENY_SENTENCE}"`).toBeTruthy()

    // The pin (RED on d01796612 at this line; kills M6): the sentence is
    // VISIBLE row content, not screen-reader-only material.
    expect(
      reason!.className,
      "ST-08: the locked row's reason must not be screen-reader-only content (mutant M6 makes this span sr-only)",
    ).not.toMatch(/\bsr-only\b/)
    expect(reason!.hasAttribute('hidden'), 'the reason element is not hidden').toBe(false)
    expect(reason!.getAttribute('aria-hidden'), 'the reason element is not aria-hidden').not.toBe('true')
  })
})
