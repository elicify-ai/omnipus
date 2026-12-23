// SkillsToolsPage.installPermissionRefresh.test.tsx — RED for #2166 (WP-3 of
// stream 1963; test author lane, fix authored later by a different model —
// this file pins the oracle, never the implementation).
//
// Oracle (issue #2166, never the code): right after a skill install completes,
// its NEW row on Skills & Tools shows Ask pressed (aria-pressed="true")
// WITHOUT a reload of the page, and the pressed state comes from a FRESH read
// of GET /security/permissions served on the real permissions edge (the shared
// fetch-level fixture, tests/helpers/skill-permission-network.ts). The install
// today only invalidates the ['skills'] query (useSkillInstall.ts:71); the
// permission queue is filled by load() on page mount, on load Retry and on
// external-service change — never after an install — so the new row reads a
// permissions state that predates the skill and no button is pressed.
//
// Addendum ruling 1 (test-author-1963-addendum-1.md): the fixture permissions
// must NOT contain the new skill — the existing catalog install test starts
// with it already on Ask, which hides the bug. The server-side effect of the
// install (the new skill now exists in the permission state, at the default
// trust Ask) is modelled by flipping the fixture's stored state at the moment
// the install status answers installed; a fix that only repaints the row
// without re-reading the permissions edge cannot pass the GET assertion.
//
// Addendum ruling 2: no assertion is made about a FAILED re-read after an
// install — that gap is a separate issue, not this round.
//
// First red run: /workspace/logs/1963/red-wp3-v1.log.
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
    uploadFiles: vi.fn(),
  }
})
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})
// Selector-aware (see SkillsToolsPage.catalogInstallReview.test.tsx): the real
// useUiStore applies its selector to the store state.
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (state: { addToast: typeof addToast }) => unknown) =>
    selector ? selector({ addToast }) : { addToast },
}))

import * as api from '@/lib/api'
import type { SkillSearchResult } from '@/lib/api'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

// Addendum ruling 1: the permissions state this test starts from does NOT
// contain the new skill — nothing may press Ask before any install happened.
const permissions = useSkillPermissionNetwork(() => ({
  policies: {},
  skill_policies: {},
  visibility: {},
  skill_visibility: {},
  skill_trust: 'ask',
}))

// The catalog hit: PomoClaw is NOT installed before the install (fetchSkills
// → []). After the install completes the server lists it (fetchSkills →
// [INSTALLED_POMO]), which is what makes the new row appear without a reload.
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
const INSTALLED_REVISION = 'a'.repeat(64)

// The installed PomoClaw the skills refetch serves after the install (Skill
// wire shape, same fields as the catalog install review test's fixture).
const INSTALLED_POMO = {
  id: 'pomoclaw',
  name: 'pomoclaw',
  version: '2.1.0',
  status: 'active' as const,
  verified: false,
  revision: INSTALLED_REVISION,
  has_local_changes: false,
  category: 'tools' as const,
  trust_approved: false,
}

type SkillInstallReview = Awaited<ReturnType<typeof api.stageSkillInstallReview>>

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
    has_local_changes_to_replace: false,
    expires_at: '2026-12-30T00:00:00Z',
  }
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
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture('tools'))
  vi.mocked(api.installReviewedSkill).mockResolvedValue(undefined)
  vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
    review_id: 'rvw-pomoclaw-1', state: 'staged', revision: REVIEW_REVISION,
  } as never)
  vi.mocked(api.discardSkillInstallReview).mockResolvedValue(undefined)
  vi.mocked(api.uploadFiles).mockResolvedValue({ files: [] } as never)
})

function renderPage(): void {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}>
      <SkillsToolsPage />
    </QueryClientProvider>,
  )
}

// The catalog flow the screen drives (same steps as the catalog install
// review test): New skill → Browse the catalog → search → Install.
async function openCatalogReview() {
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: /New skill/ }))
  await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
  await user.type(await screen.findByTestId('skill-search-input'), 'pomoclaw')
  await screen.findByText('PomoClaw')
  await user.click(screen.getByTestId('skill-install-pomoclaw'))
  return user
}

describe('#2166 — right after an install the new row shows Ask pressed without a reload', () => {
  it('presses Ask on the new row from a fresh GET /security/permissions after the install completes', async () => {
    // The skills list gains the row only after the install completed.
    let installed = false
    vi.mocked(api.fetchSkills).mockImplementation(async () => (installed ? [INSTALLED_POMO] : []))
    // The install completing on the server is the moment the new skill exists
    // in the server's permission state (default trust Ask). Any permissions
    // read served AFTER this moment answers with it; the mount-time read
    // before the install answered without it.
    vi.mocked(api.fetchSkillInstallStatus).mockImplementation(async () => {
      if (!installed) {
        installed = true
        const net = permissions()
        net.stored = { ...net.stored, skill_policies: { pomoclaw: 'ask' } }
      }
      return {
        review_id: 'rvw-pomoclaw-1', state: 'installed' as const,
        revision: REVIEW_REVISION, installed_revision: REVIEW_REVISION, replaced_revision: null,
      }
    })

    renderPage()
    const user = await openCatalogReview()
    const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    await user.click(within(review).getByRole('button', { name: 'Install skill' }))

    // The new row appears without any reload (the ['skills'] refetch the
    // install already does today). It sits in its category group, which is
    // collapsed until opened — opening the group is the step a person takes
    // to look at the new row (no reload, same mounted page).
    await user.click(await screen.findByRole('button', { name: /^tools/i }))
    const row = await screen.findByTestId('skill-row-pomoclaw', {}, { timeout: 4000 })

    // #2166: the row's Ask button is pressed — without a reload.
    await waitFor(() => {
      expect(
        within(row).getByRole('button', { name: /^ask$/i }),
        '#2166: right after the install the new row shows Ask pressed (aria-pressed="true") without a reload',
      ).toHaveAttribute('aria-pressed', 'true')
    }, { timeout: 4000 })

    // And the pressed state came from a FRESH read of the permissions edge,
    // not from the one mount-time read: the network fixture served more than
    // one GET /security/permissions in this page's lifetime. A fix that only
    // repaints the row from client-side knowledge cannot pass this.
    const gets = permissions().seen.filter(({ method, path }) => method === 'GET' && path === '/api/v1/security/permissions')
    expect(
      gets.length,
      '#2166: the fresh Ask state must come from a re-read of GET /security/permissions served by the network helper (the mount-time read alone is not enough)',
    ).toBeGreaterThan(1)
  })
})
