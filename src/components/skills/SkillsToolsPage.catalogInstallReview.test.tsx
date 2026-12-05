// SkillsToolsPage.catalogInstallReview.test.tsx — RED for UAT-2 row ST-16,
// catalog leg (tester REPORT-2.md ST-16 FAIL part + F-top3; validator
// REPORT-2.md STEP 2: ST-16 CONFIRMED FAIL — "Spec US-7 AS4/AS5 + FR-042/S-55
// require a required, preselected category and a review at Ask"; PM+CA
// decision 2026-12-05-night-2051-sort-fix-before-landing.md).
//
// Oracle (spec, never the implementation):
// - FR-042: "Every install (catalog and file) MUST pass a review of the
//   staged files (C-13) showing name, version, verified or not, the trust
//   value, and a required Category; metadata.category MUST preselect when it
//   is a valid value; Install MUST publish exactly the reviewed revision."
// - S-55: with no category chosen, Install shows "Choose a category." and
//   nothing is installed.
// - S-56: a valid suggested category is preselected in the review.
// - FR-068: installs stage without publishing and publish exactly the
//   reviewed revision — the direct install endpoint is never the catalog
//   path's answer.
// - Hands-on being pinned: ST16-09 (false toast `Skill "pomoclaw" is already
//   installed` under trust Ask — the server had answered 409 "Review needed:
//   ...", which the client mislabels) and ST16-12 (under trust Allow the
//   skill lands in UNCATEGORISED with no review and no category prompt).
//
// Harness: the SkillsToolsPage harness (api module double, like
// SkillsToolsPage.focus.test.tsx); the permissions edge is the shared
// fetch-level double with skill_trust 'ask' (C-3).
//
// RED on d01796612: the catalog install calls installSkillBySlug directly
// (no review), the review never opens, and the false "already installed"
// toast fires for a skill that is not installed.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ComponentType } from 'react'

const addToast = vi.fn()

const pageModules = import.meta.glob<Record<string, unknown>>(['/src/components/skills/SkillsToolsPage.tsx'])
async function requireSkillsToolsPage(): Promise<ComponentType> {
  expect(
    Object.keys(pageModules),
    'BLOCKED: SkillsToolsPage is not implemented — required by skills-tools-redesign-spec FR-042',
  ).toContain('/src/components/skills/SkillsToolsPage.tsx')
  const mod = (await pageModules['/src/components/skills/SkillsToolsPage.tsx']()) as Record<string, unknown>
  expect(typeof mod.SkillsToolsPage, 'BLOCKED: SkillsToolsPage public export').toBe('function')
  return mod.SkillsToolsPage as ComponentType
}

let SkillsToolsPage: ComponentType

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSkills: vi.fn(),
    fetchRegistryTools: vi.fn(),
    fetchBuiltinTools: vi.fn(),
    fetchProviders: vi.fn(),
    fetchMcpServers: vi.fn(),
    fetchSkillMarketplaceStatus: vi.fn(),
    searchSkills: vi.fn(),
    installSkillBySlug: vi.fn(),
    stageSkillInstallReview: vi.fn(),
    installReviewedSkill: vi.fn(),
    fetchSkillInstallStatus: vi.fn(),
    discardSkillInstallReview: vi.fn(),
  }
})
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})
vi.mock('@/store/ui', () => ({
  useUiStore: () => ({ addToast }),
}))

import * as api from '@/lib/api'
import { ApiError } from '@/lib/api'
import type { SkillSearchResult } from '@/lib/api'

// The review shape is the stage endpoint's own response type (FR-042 C-13
// staging) — derived, so the fixture cannot drift from the wire type.
type SkillInstallReview = Awaited<ReturnType<typeof api.stageSkillInstallReview>>
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

// Trust Ask — the C-3 value the tester's failing session ran under.
useSkillPermissionNetwork(() => ({
  policies: {},
  skill_policies: { pomoclaw: 'ask' },
  visibility: {},
  skill_visibility: {},
  skill_trust: 'ask',
}))

// The catalog hit: PomoClaw is NOT installed (fetchSkills → []).
const POMO: SkillSearchResult = {
  slug: 'pomoclaw',
  display_name: 'PomoClaw',
  summary: 'Pomodoro timer helper.',
  version: '2.1.0',
  score: 0.9,
  registry_name: 'clawhub',
  owner_handle: 'acme',
}

const REVIEW_REVISION = 'c'.repeat(64)

function reviewFixture(suggested: SkillInstallReview['suggested_category']): SkillInstallReview {
  return {
    review_id: 'rvw-pomoclaw-1',
    name: 'pomoclaw',
    version: '2.1.0',
    revision: REVIEW_REVISION,
    verification: 'no_registry_hash',
    verified: false,
    suggested_category: suggested,
    replaces_existing: false,
    // Fixture values for the staged-review wire fields no pin reads (the
    // review pins are name/version/revision/verification/category).
    has_local_changes_to_replace: false,
    expires_at: '2026-12-06T00:00:00Z',
  }
}

// The pre-fix server's own answer to a direct POST /skills/install for an
// unverified skill at trust Ask (pkg/gateway/rest_skills_install_trust.go::
// installTrustAskText) — correct C-3 behaviour the client must surface, not
// reinterpret as "already installed".
const SERVER_REVIEW_NEEDED = 'Review needed: this skill is unverified, and unverified skills are set to Ask. Review it in Skills & Tools first.'

function toastTexts(): string[] {
  return addToast.mock.calls.map((call) => {
    const first = call[0] as { message?: unknown } | string | undefined
    return typeof first === 'string' ? first : String(first?.message ?? '')
  })
}

beforeEach(async () => {
  SkillsToolsPage = await requireSkillsToolsPage()
  vi.clearAllMocks()
  vi.mocked(api.fetchSkills).mockResolvedValue([])
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([])
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([])
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchMcpServers).mockResolvedValue([])
  vi.mocked(api.fetchSkillMarketplaceStatus).mockResolvedValue({
    enabled: true,
    registries: [{ name: 'clawhub', enabled: true }],
  } as never)
  vi.mocked(api.searchSkills).mockResolvedValue([POMO])
  // The catalog path under the fix: the C-13 stage returns the review with
  // the registry's suggested category (S-56).
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture('research'))
  vi.mocked(api.installReviewedSkill).mockResolvedValue(undefined)
  vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
    review_id: 'rvw-pomoclaw-1', state: 'staged', revision: REVIEW_REVISION,
  } as never)
  vi.mocked(api.discardSkillInstallReview).mockResolvedValue(undefined)
  // The direct endpoint answers exactly as the pre-fix server does at trust
  // Ask; the catalog flow must never lean on it (FR-042/FR-068).
  vi.mocked(api.installSkillBySlug).mockRejectedValue(
    new ApiError(409, SERVER_REVIEW_NEEDED, { body: JSON.stringify({ error: SERVER_REVIEW_NEEDED }) }),
  )
})

async function installPomoclawFromCatalog() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}>
      <SkillsToolsPage />
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: /New skill/ }))
  await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
  await user.type(await screen.findByTestId('skill-search-input'), 'pomoclaw')
  await screen.findByText('PomoClaw')
  await user.click(screen.getByTestId('skill-install-pomoclaw'))
  return user
}

describe('ST-16 — a catalog install of a not-installed skill', () => {
  it('never answers "already installed" (row ST-16; ST16-09)', async () => {
    await installPomoclawFromCatalog()
    // Settle whatever answer the flow produces before reading the toasts.
    await waitFor(() => {
      expect(
        vi.mocked(api.installSkillBySlug).mock.calls.length + vi.mocked(api.stageSkillInstallReview).mock.calls.length,
      ).toBeGreaterThan(0)
    }, { timeout: 4000 })
    const texts = toastTexts()
    expect(
      texts.join('\n'),
      `row ST-16 / ST16-09: PomoClaw is not installed — no answer may claim it is "already installed"; toasts were: ${JSON.stringify(texts)}`,
    ).not.toContain('already installed')
  })

  it('shows the install review with a required, preselected category before it completes (FR-042, S-56; US-7 AS4/AS5)', async () => {
    await installPomoclawFromCatalog()
    const review = await screen.findByLabelText('Review pomoclaw')
    expect(
      api.installSkillBySlug,
      'FR-042/FR-068: the catalog install must pass the C-13 review — the direct install endpoint is not the catalog path',
    ).not.toHaveBeenCalled()
    expect(vi.mocked(api.stageSkillInstallReview)).toHaveBeenCalled()
    // S-56/FR-042: the registry's suggested category is preselected.
    const category = within(review).getByLabelText('Category')
    expect(within(category).getByText('Research'), 'S-56: the suggested category is preselected').toBeInTheDocument()
    // The reviewed install completes with exactly that category.
    within(review).getByRole('button', { name: 'Install skill' }).click()
    await waitFor(() => {
      expect(api.installReviewedSkill).toHaveBeenCalledWith(
        expect.objectContaining({ slug: 'pomoclaw', category: 'research', review_id: 'rvw-pomoclaw-1' }),
      )
    }, { timeout: 4000 })
  })

  it('without a valid category nothing installs and the review says so (S-55)', async () => {
    vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture(null))
    await installPomoclawFromCatalog()
    const review = await screen.findByLabelText(
      'Review pomoclaw',
      {},
      { timeout: 4000 },
    )
    within(review).getByRole('button', { name: 'Install skill' }).click()
    expect(
      await screen.findByText('Choose a category.'),
      'S-55: no category chosen → "Choose a category.", nothing installed',
    ).toBeInTheDocument()
    expect(api.installReviewedSkill).not.toHaveBeenCalled()
  })
})
