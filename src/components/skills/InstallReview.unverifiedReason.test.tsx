// InstallReview.unverifiedReason.test.tsx — RED for #2170 (WP-4 of stream
// 1963; test author lane, fix authored later by a different model — this file
// pins the oracle, never the implementation).
//
// Oracle (issue #2170 + lead rulings in test-author-1963-addendum-1.md):
//   1. UPLOAD review: when the staged review's `verification` is
//      `no_registry_hash`, the install review card shows a plain one-line
//      REASON for "Unverified" — by design an upload has no registry checksum
//      to check against (docs/skills.md:256; CA confirmed at the #2051 gate).
//      The issue proposes "Unverified: files you upload can't be checked
//      against the catalog."; the final wording is the docs owner's, so this
//      pin is the LINE'S MEANING (it names the upload and the check the files
//      could not get), not the exact sentence.
//   2. CATALOG review with the SAME `verification` value: NO such line. A
//      catalog skill without a published checksum also gets
//      `no_registry_hash`, and the issue's sentence would be false there —
//      lead ruling: the reason line is shown for uploads only; the catalog
//      path stays as it is (Unverified chip, no reason).
//   3. CATALOG review with `matched` (Verified): unchanged — Verified shown,
//      no Unverified, no reason line.
//
// Both paths drive the real page (SkillsToolsPage), because the fix's prop
// name on InstallReview is not fixed (addendum): the uploads come through the
// page's file input, the catalog hits through Browse the catalog, and both
// reviews render from the page with the network helper on the permissions
// edge — exactly the release harness of SkillsToolsPage.catalogInstallReview
// .test.tsx.
//
// Release state this fails against (map stream-1963 WP-4, read at
// cebd684781a35): InstallReview.tsx renders "Verified/Unverified" with no
// reason and handles only `verification === 'unavailable'`
// ("Not verified: the catalog did not answer.", InstallReview.tsx:130).
// First red run: /workspace/logs/1963/red-wp4-v1.log.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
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
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (state: { addToast: typeof addToast }) => unknown) =>
    selector ? selector({ addToast }) : { addToast },
}))

import * as api from '@/lib/api'
import type { SkillSearchResult } from '@/lib/api'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

const permissions = useSkillPermissionNetwork(() => ({
  policies: {},
  skill_policies: {},
  visibility: {},
  skill_visibility: {},
  skill_trust: 'ask',
}))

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

type SkillInstallReview = Awaited<ReturnType<typeof api.stageSkillInstallReview>>

function reviewFixture(overrides: Partial<SkillInstallReview>): SkillInstallReview {
  return {
    review_id: 'rvw-1',
    name: 'demo-skill',
    version: '1.0.0',
    revision: REVIEW_REVISION,
    verification: 'no_registry_hash',
    verified: false,
    suggested_category: 'tools',
    replaces_existing: false,
    has_local_changes_to_replace: false,
    expires_at: '2026-12-30T00:00:00Z',
    ...overrides,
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
  vi.mocked(api.installReviewedSkill).mockResolvedValue(undefined)
  vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
    review_id: 'rvw-1', state: 'staged', revision: REVIEW_REVISION,
  } as never)
  vi.mocked(api.discardSkillInstallReview).mockResolvedValue(undefined)
  vi.mocked(api.uploadFiles).mockResolvedValue({ files: [{ ref: 'ref-upload-1' }] } as never)
})

function renderPage(): void {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}>
      <SkillsToolsPage />
    </QueryClientProvider>,
  )
}

/** Opens the review of an UPLOADED skill (the page's file input, mocked upload edge). */
async function openUploadReview(review: SkillInstallReview): Promise<HTMLElement> {
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(review)
  const user = userEvent.setup()
  renderPage()
  const file = new File(['PK-placeholder'], 'demo-skill.zip', { type: 'application/zip' })
  await user.upload(await screen.findByLabelText('Skill file to upload'), file)
  return await screen.findByLabelText(`Review ${review.name}`, {}, { timeout: 4000 })
}

/** Opens the review of a CATALOG skill (Browse the catalog → Install). */
async function openCatalogReview(review: SkillInstallReview): Promise<HTMLElement> {
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(review)
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: /New skill/ }))
  await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
  await user.type(await screen.findByTestId('skill-search-input'), review.name)
  await screen.findByText('PomoClaw')
  await user.click(screen.getByTestId(`skill-install-${review.name}`))
  return await screen.findByLabelText(`Review ${review.name}`, {}, { timeout: 4000 })
}

/**
 * The innermost "lines" of the review whose text matches both parts of the
 * oracle: the line names the UPLOAD and the CHECK/VERIFICATION its files
 * could not get (the issue's proposed sentence: "Unverified: files you upload
 * can't be checked against the catalog."). An innermost element is one with
 * no matching child (containers are not lines). The "Unverified" chip and the
 * `unavailable` line ("Not verified: the catalog did not answer.") match
 * neither part — a correct fix for the upload case renders exactly one such
 * line, and no path but the upload may render any.
 */
function unverifiedUploadReasonLines(review: HTMLElement): HTMLElement[] {
  const candidates = within(review).queryAllByText(/./)
  return candidates.filter((el) => {
    const text = el.textContent ?? ''
    if (!/upload/i.test(text) || !/check|verif/i.test(text)) return false
    return !Array.from(el.children).some((child) => {
      const childText = child.textContent ?? ''
      return /upload/i.test(childText) && /check|verif/i.test(childText)
    })
  })
}

describe('#2170 — the install review card explains an upload\'s "Unverified"', () => {
  it('shows one plain reason line for an upload with verification no_registry_hash (#2170)', async () => {
    const review = await openUploadReview(reviewFixture({}))
    // Context the reason complements: the card says Unverified.
    expect(within(review).getByText('Unverified')).toBeInTheDocument()
    const lines = unverifiedUploadReasonLines(review)
    expect(
      lines,
      '#2170: an upload review with no_registry_hash shows ONE plain line saying why it is unverified (the files you upload cannot be checked against the catalog); the wording is the docs owner\'s, the line is not',
    ).toHaveLength(1)
  })

  it('shows no upload reason line for a CATALOG skill with the same no_registry_hash (addendum ruling)', async () => {
    // A catalog skill without a published checksum also gets
    // no_registry_hash; "files you upload can't be checked" would be false
    // there. Lead ruling: the catalog path stays as it is.
    const review = await openCatalogReview(reviewFixture({
      review_id: 'rvw-catalog-1',
      name: 'pomoclaw',
      version: '2.1.0',
    }))
    // It is still unverified — only the reason line is ruled out.
    expect(within(review).getByText('Unverified')).toBeInTheDocument()
    const lines = unverifiedUploadReasonLines(review)
    expect(
      lines,
      'addendum ruling: the upload reason line is shown for uploads only — a catalog review with no_registry_hash keeps the plain Unverified chip and shows no reason line',
    ).toHaveLength(0)
  })

  it('leaves the matched catalog path unchanged: Verified, no Unverified, no reason line', async () => {
    const review = await openCatalogReview(reviewFixture({
      review_id: 'rvw-catalog-matched-1',
      name: 'pomoclaw',
      version: '2.1.0',
      verification: 'matched',
      verified: true,
    }))
    expect(within(review).getByText('Verified')).toBeInTheDocument()
    expect(within(review).queryByText('Unverified')).not.toBeInTheDocument()
    expect(
      unverifiedUploadReasonLines(review),
      'the matched catalog review gains no reason line',
    ).toHaveLength(0)
  })
})
