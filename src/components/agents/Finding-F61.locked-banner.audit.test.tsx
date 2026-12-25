/**
 * Finding-F61.locked-banner.audit.test.tsx — the agent editor's locked notes
 * are information, not alarms (steer-4, AgentProfile F61 pending owner).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F61 (Verified): "The system-agent editor shows an
 *     informational note in alarm red."
 *   - steer-4 AgentProfile row: BOTH locked-banner blocks (core agent and
 *     System agent) must not use the alarm style (--color-error,
 *     role="alert") for an informational note; they use the catalogued
 *     Callout info variant (or neutral tokens) with role="status", same text.
 *   - omnipus-voice rule 11 + ui/callout.tsx variant contract: severity is
 *     carried by icon and colour tokens — an informational note never wears
 *     the alarm (error) style; info announces as role="status", alarm as
 *     role="alert".
 *
 * Red on e3129f399 (backup/signin-1096-fe before lane C FE's fix), green on
 * d408ddb0b (the fix commit). The lane C FE owns AgentProfile.tsx; this file
 * is tests only.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchProviders: vi.fn().mockResolvedValue([]),
    fetchAgent: vi.fn(),
    fetchWorkspace: vi.fn().mockResolvedValue(null),
    fetchSkills: vi.fn().mockResolvedValue([]),
    fetchAppState: vi.fn().mockResolvedValue({
      onboarding_complete: true,
      identity: { mode: 'local', edition: 'core', signed_in: true },
    }),
  }
})

import * as api from '@/lib/api'
import type { Agent } from '@/lib/api'
import { AgentProfile } from './AgentProfile'

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

const CORE_AGENT: Agent = {
  revision: '0'.repeat(64),
  id: 'mia',
  name: 'Mia',
  type: 'core',
  locked: true,
  figure: 'Robot',
  role: 'general',
  needs_model: false,
  status: 'active',
  model: '',
  description: 'The chat colleague.',
  soul: '',
  max_tool_iterations: 20,
  max_tool_iterations_source: 'global',
  max_tool_iterations_override_ignored: false,
  memory_enabled: false,
  editable_fields: [],
}

const SYSTEM_AGENT: Agent = {
  ...CORE_AGENT,
  id: 'judge',
  name: 'Judge',
  type: 'system',
  description: 'Reviews what agents did.',
}

const CORE_NOTE = 'Identity and base instructions are protected. You can change the model, tool permissions, connectors and assigned skills.'
const SYSTEM_NOTE = 'Identity and capabilities are fixed. Edit the instructions in Personality to change how this agent plans or reviews work.'

function renderProfile(agent: Agent) {
  render(
    <QueryClientProvider client={makeClient()}>
      <AgentProfile agentId={agent.id} />
    </QueryClientProvider>,
  )
  return agent
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.fetchAgent).mockImplementation(async (id: string) => (id === 'judge' ? SYSTEM_AGENT : CORE_AGENT))
})

afterEach(() => { cleanup(); vi.restoreAllMocks() })

describe('F61 — the locked notes are informational, not alarm-styled', () => {
  it.each([
    { agent: CORE_AGENT, note: CORE_NOTE, kind: 'core agent' },
    { agent: SYSTEM_AGENT, note: SYSTEM_NOTE, kind: 'System agent' },
  ])('the $kind locked note announces as status (not alert), keeps its text, and wears no alarm colour', async ({ agent, note, kind }) => {
    renderProfile(agent)
    const banner = await screen.findByTestId('locked-banner', {}, { timeout: 10_000 })
    // Round 3 (checker F2): finding an element by test id and reading its
    // text also sees a HIDDEN element, so visibility is asserted FIRST — a
    // person must actually see the locked banner and its explanatory note
    // before the role, text and colour oracles mean anything.
    expect(
      banner,
      `F61 (round 3): the ${kind}'s locked banner must be visible — locating it by test id says nothing about whether a person can see it`,
    ).toBeVisible()
    const noteEl = banner.querySelector('[data-slot="callout-description"]')
    expect(
      noteEl,
      `instrument: the ${kind} locked banner carries its explanatory note as the CalloutDescription`,
    ).not.toBeNull()
    expect(
      noteEl!,
      `F61 (round 3): the ${kind}'s explanatory note must be visible, not merely present in the DOM`,
    ).toBeVisible()
    // expect.soft so the colour scan below always runs and reports on its own
    // (at the parent tree the role was "alert" AND the title/icon wore the
    // alarm colour — both facts belong in the red log, not only the first).
    expect.soft(
      banner.getAttribute('role'),
      `F61 (audit): the ${kind}'s informational note must not announce as an alarm (role="alert") — it is information, so it announces as role="status"`,
    ).toBe('status')
    expect(
      banner.textContent ?? '',
      `F61: the ${kind} note's text is unchanged by the restyle`,
    ).toContain(note)
    // W6 (FE second look, round 3b): the alarm colour was worn by the TITLE
    // and the ICON inside the banner (the old AgentProfile put
    // text-[var(--color-error)] on both), so the scan covers the root and
    // every descendant — a fix that changes only the root still fails here.
    const alarmNodes = [banner, ...Array.from(banner.querySelectorAll('*'))].flatMap((el) =>
      Array.from(el.classList)
        .filter((c) => c.includes('--color-error'))
        .map((c) => `${el.tagName.toLowerCase()}${el.getAttribute('data-testid') ? `#${el.getAttribute('data-testid')}` : ''}.${c}`),
    )
    expect(
      alarmNodes,
      `F61 (audit): the ${kind}'s note showed in alarm red; an informational note must not use the alarm (error) colour — on the banner or on ANY element inside it (a red title or icon is still the alarm style); severity tokens are for errors, not for facts`,
    ).toEqual([])
    // Negative control (checker F2, round 3): hide the informational Callout
    // exactly the way the saved wrong implementation did and require the
    // visibility oracle to notice. This control fails for each agent type if
    // the toBeVisible assertions above could not detect hiding; the unchanged
    // visible Callout passes. It runs on the already-asserted DOM — no
    // product code is touched.
    banner.setAttribute('hidden', 'hidden')
    expect(
      banner,
      `F61 (round 3, negative control): hiding the ${kind}'s callout must flip the visibility oracle — otherwise the visibility assertions above prove nothing`,
    ).not.toBeVisible()
    expect(
      noteEl!,
      `F61 (round 3, negative control): the hidden ${kind} note is not visible either`,
    ).not.toBeVisible()
  })
})
