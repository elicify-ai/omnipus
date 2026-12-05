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
})
