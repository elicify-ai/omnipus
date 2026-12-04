/**
 * Finding-F61.audit.test.tsx — visual audit part 2, F61 (Edit-provider side
 * panel).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F61 (Verified): the "Logos are trademarks" note and its
 *     divider touch the left edge of the panel; at 375 the panel leaves a
 *     strip of page ~38 px wide on the left; "Test connection" and "Remove
 *     provider" are small plain links; the system-agent editor shows an
 *     informational note in alarm red.
 *   - settings-redesign-spec.md design rules: every element uses a catalogued
 *     component (line 556); FR-009 Sheet slide-out for provider config.
 *   - omnipus-design-system rules 1/14: catalogued Button keeps its look — a
 *     kit Button flattened with p-0/h-auto reads as a plain link.
 *   - omnipus-voice rule 11 and the kit's own Callout contract: severity is
 *     carried by icon and colour tokens — an informational note never wears
 *     the alarm (error) style, and error/warning interrupt via role="alert",
 *     informational notes do not (ui/callout.tsx variant contract).
 *
 * jsdom has no layout engine: the phone-width sheet contract is asserted on
 * the shipped width class tokens (base w-full, no base w-[90vw]) and marked
 * needs visual check at 375 px.
 */

import { afterEach, beforeEach, describe, expect, it, vi, beforeAll } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

beforeAll(() => {
  if (typeof window !== 'undefined' && !window.ResizeObserver) {
    window.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} }
  }
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {}
})

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchProviders: vi.fn(),
    fetchProvidersCatalog: vi.fn(),
    configureProvider: vi.fn(),
    testProvider: vi.fn(),
    deleteProvider: vi.fn(),
    getDefaultModel: vi.fn(),
    putDefaultModel: vi.fn(),
    checkEntitlement: vi.fn(),
    signOutProvider: vi.fn(),
    fetchSignInStatus: vi.fn(),
    fetchAppState: vi.fn(),
    fetchAgent: vi.fn(),
    fetchWorkspace: vi.fn(),
    updateAgent: vi.fn(),
    updateWorkspace: vi.fn(),
    deleteAgent: vi.fn(),
    fetchSkills: vi.fn(),
    testAgentRunner: vi.fn(),
    isApiError: actual.isApiError,
  }
})

import * as api from '@/lib/api'
import type { Agent, AppState } from '@/lib/api'
import { ProvidersSection } from './ProvidersSection'
import { AgentProfile } from '@/components/agents/AgentProfile'
import { useUiStore } from '@/store/ui'
import { PROVIDERS_CATALOG } from '@/test/fixtures/providersCatalog'

// The trademark note the audit names ("The 'Logos are trademarks' note…").
// Byte-identical shipped text (src/components/ui/brand-disclaimer.tsx, the
// constant all surfaces mount); kept local so the test imports nothing from
// the ui kit (design-system lock: tests do not take kit imports as new debt).
const BRAND_DISCLAIMER_TEXT =
  'Logos are trademarks of their respective owners, used for identification only — no affiliation or endorsement implied.'

// Platform mode pins useStepUp() to 'confirm' — no password dialog needed to
// open and read the sheet (same mode ProvidersSection save suites use).
const PLATFORM_APP_STATE = {
  onboarding_complete: true,
  identity: { mode: 'platform', edition: 'hosted', signed_in: true },
} as AppState

const ANTHROPIC_PROVIDER = {
  status: 'connected',
  auth_method: 'api_key',
  dependents: [],
  backs_default: false,
  id: 'anthropic',
  name: 'anthropic',
  display_name: 'Anthropic',
  has_models_endpoint: true,
  models: [],
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

const SYSTEM_AGENT: Agent = {
  revision: '0'.repeat(64),
  id: 'judge',
  name: 'Judge',
  type: 'system',
  locked: true,
  figure: 'Robot',
  role: 'general',
  needs_model: false,
  status: 'active',
  model: '',
  description: 'Reviews what agents did.',
  soul: '',
  max_tool_iterations: 20,
  max_tool_iterations_source: 'global',
  max_tool_iterations_override_ignored: false,
  memory_enabled: false,
  editable_fields: [],
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.fetchProviders).mockResolvedValue([ANTHROPIC_PROVIDER] as never)
  vi.mocked(api.fetchProvidersCatalog).mockResolvedValue(PROVIDERS_CATALOG)
  vi.mocked(api.getDefaultModel).mockResolvedValue(null as never)
  vi.mocked(api.fetchAppState).mockResolvedValue(PLATFORM_APP_STATE)
  vi.mocked(api.fetchAgent).mockResolvedValue(SYSTEM_AGENT)
  vi.mocked(api.fetchWorkspace).mockResolvedValue(null as never)
  vi.mocked(api.fetchSkills).mockResolvedValue([])
  useUiStore.setState({ editAgentId: SYSTEM_AGENT.id, toasts: [] })
})

afterEach(() => { cleanup(); vi.restoreAllMocks() })

function hasToken(el: Element, token: string) {
  return Array.from(el.classList).includes(token)
}

async function openConfigSheet() {
  render(
    <QueryClientProvider client={makeClient()}>
      <ProvidersSection />
    </QueryClientProvider>,
  )
  await waitFor(() => screen.getByTestId('configure-btn-anthropic'))
  fireEvent.click(screen.getByTestId('configure-btn-anthropic'))
  await waitFor(() => screen.getByTestId('provider-config-sheet'))
}

describe('F61 — the edit-provider sheet spans the phone', () => {
  it('the sheet content carries a base full-width class, not a base 90vw width', async () => {
    await openConfigSheet()
    const sheet = screen.getByTestId('provider-config-sheet')
    const classes = Array.from(sheet.classList)
    // W4 (FE second look, round 3b): the test name says BASE full width — a
    // breakpoint-prefixed w-full (sm:w-full) is not base width and would
    // leave exactly the ~38 px strip at 375 px, so the unprefixed token is
    // required.
    expect(
      classes.includes('w-full'),
      'F61: at 375 the panel leaves a ~38 px strip of page on the left; the sheet must be full width on a phone — the UNPREFIXED w-full (sm:w-full alone is not base full width); the desktop cap belongs behind a responsive prefix — needs visual check at 375 px',
    ).toBe(true)
    expect(
      classes.some((c) => c.split(':').length === 1 && /^w-\[90vw\]/.test(c)),
      'F61: a base w-[90vw] is exactly the ~38 px strip the audit measured at 375 px',
    ).toBe(false)
  })
})

describe('F61 — the trademark note and its divider keep the same inset from both panel edges', () => {
  it('the divider block is inset by one symmetric, non-zero margin from the closed spacing scale', async () => {
    // Oracle: audit2.txt F61 (audit line 65) — "The 'Logos are trademarks'
    // note and its divider touch the left edge of the panel." Main decision
    // 2026-12-04 (2): the fix is an inset divider — the block keeps the SAME
    // inset from both edges, so the divider line cannot run edge to edge. A
    // symmetric horizontal margin (mx-…) is that contract: one value pulls
    // the note and its top divider in from the left and the right alike.
    // W1 (FE second look, round 3b): mx-0 IS the audit's bug, so "any mx-"
    // is not a contract. Required: an UNPREFIXED mx-[var(--space-…)] token
    // from the closed spacing scale whose space value is NOT 0 (mx-0,
    // mx-auto, a zero-scale inset, and prefixed-only insets all fail), on
    // the element that also draws the divider (border-t).
    await openConfigSheet()
    // The roster behind the sheet carries its own disclaimer — scope to the panel.
    const sheet = screen.getByTestId('provider-config-sheet')
    const note = within(sheet).getByText(BRAND_DISCLAIMER_TEXT)
    let dividerBlock = note.closest('div') as HTMLElement | null
    while (dividerBlock && !hasToken(dividerBlock, 'border-t')) dividerBlock = dividerBlock.parentElement
    expect(
      dividerBlock,
      'F61 (W1): the inset belongs on the block that also draws the divider (border-t) — note and divider move together',
    ).not.toBeNull()
    const classes = Array.from(dividerBlock!.classList)
    const baseMx = classes.find((c) => /^mx-/.test(c))
    expect(
      baseMx,
      'F61 (audit line 65): the note and its divider touched the left edge of the panel; the divider block must carry an UNPREFIXED symmetric horizontal margin (mx-…) so the divider stops short of both edges — a prefixed-only inset (xl:mx-4) does not apply at 375 px',
    ).toBeDefined()
    expect(
      baseMx === 'mx-0' || baseMx === 'mx-auto',
      `F61 (W1): "${baseMx}" is not an inset — mx-0 is the audit bug itself (the note and divider touching both edges) and mx-auto centres rather than insets`,
    ).toBe(false)
    const bracket = /^mx-\[var\(--space-([\d-]+)\)\]$/.exec(baseMx!)
    expect(
      bracket,
      `F61 (W1): the inset must come from the closed spacing scale (mx-[var(--space-…)]), got "${baseMx}" — exact strings, no loose mx-* acceptance`,
    ).not.toBeNull()
    expect(
      bracket![1],
      `F61 (W1): a zero inset (mx-[var(--space-0)] is mx-0 by value) is the audit bug — the space token must be non-zero, got --space-${bracket![1]}`,
    ).not.toBe('0')
  })
})

describe('F61 — Test connection and Remove provider are real buttons', () => {
  it('both actions keep the kit Button look — no link flattening (p-0 / h-auto / w-auto)', async () => {
    await openConfigSheet()
    for (const name of ['Test connection', 'Remove provider']) {
      const button = screen.getByRole('button', { name })
      const flattened = hasToken(button, 'p-0') || hasToken(button, 'h-auto') || hasToken(button, 'w-auto')
      expect(
        flattened,
        `F61: audit — "${name}" renders as a small plain link; a kit action must keep the catalogued Button look (its padding and height), not a flattened link style`,
      ).toBe(false)
    }
  })
})

describe('F61 — the system-agent editor note is not alarm-styled', () => {
  it('the informational locked note neither announces as an alert nor wears the error colour', async () => {
    // The agent editor does not read the provider list; keep its fixture quiet.
    vi.mocked(api.fetchProviders).mockResolvedValue([] as never)
    render(
      <QueryClientProvider client={makeClient()}>
        <AgentProfile agentId={SYSTEM_AGENT.id} />
      </QueryClientProvider>,
    )
    const banner = await screen.findByTestId('locked-banner', {}, { timeout: 10_000 })
    // W6 (FE second look, round 3b): the alarm colour was worn by the TITLE
    // and the ICON inside the banner, not by the root — so the scan covers
    // the root and every descendant, not only the root classList.
    expect(
      banner.getAttribute('role'),
      'F61: the informational note about a locked system agent must not announce as role="alert" — it is information, not an alarm',
    ).not.toBe('alert')
    const alarmNodes = [banner, ...Array.from(banner.querySelectorAll('*'))].flatMap((el) =>
      Array.from(el.classList)
        .filter((c) => c.includes('--color-error'))
        .map((c) => `${el.tagName.toLowerCase()}${el.getAttribute('data-testid') ? `#${el.getAttribute('data-testid')}` : ''}.${c}`),
    )
    expect(
      alarmNodes,
      'F61: the informational note must not use the alarm (error) colour — on the banner or on ANY element inside it (a red title or icon is still the alarm style); severity tokens are for errors, not for facts (ui/callout.tsx variant contract)',
    ).toEqual([])
  })
})
