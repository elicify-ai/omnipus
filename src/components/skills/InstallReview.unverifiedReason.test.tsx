// InstallReview.unverifiedReason.test.tsx — RED for #2170 (WP-4 of stream
// 1963; test author lane, fix authored later by a different model — this file
// pins the oracle, never the implementation).
//
// Oracle (issue #2170 + lead rulings in test-author-1963-addendum-1.md):
//   1. UPLOAD review: when the staged review's `verification` is
//      `no_registry_hash`, the install review card shows a plain one-line
//      REASON for "Unverified" — by design an upload has no registry checksum
//      to check against (docs/skills.md:256; CA confirmed at the #2051 gate).
//      Round 2 (checker F2): the approved wording IS the issue's own sentence,
//      exactly — "Unverified: files you upload can't be checked against the
//      catalog." — with either the straight apostrophe (') or the typographic
//      one (’). The line must be VISIBLE (not hidden by CSS or aria-hidden),
//      and the oracle matches that sentence and nothing else — never a
//      two-substring approximation of its meaning.
//   2. CATALOG review with the SAME `verification` value: NO such line. A
//      catalog skill without a published checksum also gets
//      `no_registry_hash`, and the issue's sentence would be false there —
//      lead ruling: the reason line is shown for uploads only; the catalog
//      path stays as it is. Round 2 pins the catalog path's existing
//      verification-status text, so "no reason line" no longer stands in for
//      "nothing else changed".
//   3. CATALOG review with `matched` (Verified): unchanged — Verified shown,
//      no Unverified, no reason line.
//   Negative controls (round 2, in-test oracle self-check): the
//   opposite-meaning sentence "Uploads are verified against the catalog."
//   and a two-substring lookalike ("Upload verification complete.") must
//   never match the oracle, and a CSS-hidden approved line is not a visible
//   explanation.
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
// ("Not verified: the catalog did not answer.", InstallReview.tsx:141).
// First red run: /workspace/logs/1963/red-wp4-v1.log.
// Round-2 red run: /workspace/logs/1963/test-author-r2-red-wp3-wp4.log.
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

useSkillPermissionNetwork(() => ({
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

// --- Round 2 (checker F2): the exact approved-sentence oracle ---

/**
 * The approved wording of the reason line IS the issue's own sentence, in
 * both apostrophe spellings. Round 1 matched any line naming the upload AND
 * the check/verification — which accepted the opposite meaning — so the
 * oracle is now the sentence itself, and nothing else.
 */
const APPROVED_UPLOAD_REASON_LINES = [
  "Unverified: files you upload can't be checked against the catalog.",
  'Unverified: files you upload can’t be checked against the catalog.',
]

/** The issue's sentence with its meaning flipped; it must never match. */
const CONTRADICTORY_UPLOAD_REASON_LINE = 'Uploads are verified against the catalog.'

/** A two-substring lookalike the round-1 matcher accepted; it must never match. */
const LOOKALIKE_UPLOAD_REASON_LINE = 'Upload verification complete.'

/** Testing library's default normalizer: collapse inner whitespace, trim ends. */
function lineText(el: Element): string {
  return (el.textContent ?? '').replace(/\s+/g, ' ').trim()
}

/**
 * The innermost lines of `root` whose FULL text is exactly an approved
 * variant of the issue's sentence — never a substring match, so the
 * opposite-meaning sentence and any container cannot match. An innermost
 * element is one with no descendant that is itself a match, so a wrapper
 * around the sentence does not double-count.
 */
function approvedUploadReasonLines(root: HTMLElement): HTMLElement[] {
  const candidates = within(root).queryAllByText(/./)
  const matches = candidates.filter((el) =>
    APPROVED_UPLOAD_REASON_LINES.some((variant) => lineText(el) === variant))
  return matches.filter((el) => !matches.some((other) => other !== el && el.contains(other)))
}

/**
 * The reason line must be a real explanation on the card: rendered and
 * visible, not hidden by CSS and not inside a hidden or aria-hidden subtree.
 */
function expectVisibleReasonLine(line: HTMLElement): void {
  expect(line, '#2170: the reason line must be visible on the card, not hidden by CSS').toBeVisible()
  expect(
    line.closest('[hidden], [aria-hidden="true"]'),
    '#2170: the reason line must not sit inside a hidden or aria-hidden subtree',
  ).toBeNull()
}

describe('#2170 — the install review card explains an upload\'s "Unverified"', () => {
  it('shows exactly the approved reason line, visible, for an upload with verification no_registry_hash (#2170)', async () => {
    const review = await openUploadReview(reviewFixture({}))
    // Context the reason complements: the card says Unverified.
    expect(within(review).getByText('Unverified')).toBeInTheDocument()
    const lines = approvedUploadReasonLines(review)
    expect(
      lines,
      '#2170: an upload review with no_registry_hash shows exactly ONE line — the issue\'s approved sentence, word for word ("Unverified: files you upload can\'t be checked against the catalog.", straight or typographic apostrophe)',
    ).toHaveLength(1)
    expect(
      APPROVED_UPLOAD_REASON_LINES,
      '#2170: the rendered line is the approved sentence, exactly (straight or typographic apostrophe)',
    ).toContain(lineText(lines[0]))
    expectVisibleReasonLine(lines[0])
    // The opposite meaning must not appear on the card in any wording.
    expect(
      within(review).queryByText(CONTRADICTORY_UPLOAD_REASON_LINE),
      '#2170: the card must not say the opposite of the reason ("Uploads are verified against the catalog.")',
    ).not.toBeInTheDocument()
  })

  it('oracle self-check: the approved sentence matches (either apostrophe), the opposite meaning and a lookalike do not, and a hidden line is not visible', () => {
    // A scratch DOM for the oracle itself: the negative controls prove the
    // predicate takes the approved sentence and refuses the sentences that
    // must never pass for it.
    const scratch = document.createElement('div')
    document.body.append(scratch)
    try {
      const straight = document.createElement('p')
      straight.textContent = APPROVED_UPLOAD_REASON_LINES[0]
      const typographic = document.createElement('p')
      typographic.textContent = APPROVED_UPLOAD_REASON_LINES[1]
      scratch.append(straight, typographic)
      expect(
        approvedUploadReasonLines(scratch),
        '#2170: both approved apostrophes are the approved line',
      ).toEqual([straight, typographic])
      expectVisibleReasonLine(straight)

      const contradiction = document.createElement('p')
      contradiction.textContent = CONTRADICTORY_UPLOAD_REASON_LINE
      const lookalike = document.createElement('p')
      lookalike.textContent = LOOKALIKE_UPLOAD_REASON_LINE
      scratch.append(contradiction, lookalike)
      expect(
        approvedUploadReasonLines(scratch),
        '#2170 negative controls: the opposite-meaning sentence and the two-substring lookalike must never match the oracle',
      ).toEqual([straight, typographic])

      const hidden = document.createElement('p')
      hidden.textContent = APPROVED_UPLOAD_REASON_LINES[0]
      hidden.style.display = 'none'
      scratch.append(hidden)
      expect(
        approvedUploadReasonLines(scratch),
        '#2170: the predicate still finds the line — VISIBILITY is a separate assertion',
      ).toContain(hidden)
      expect(
        () => expectVisibleReasonLine(hidden),
        '#2170: a CSS-hidden explanation is not a visible explanation',
      ).toThrow()
    } finally {
      scratch.remove()
    }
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
    // Pinned existing status text of this path: the plain Unverified chip,
    // no Verified chip, no unavailable line — and no approved line.
    expect(within(review).getByText('Unverified')).toBeInTheDocument()
    expect(within(review).queryByText('Verified')).not.toBeInTheDocument()
    expect(within(review).queryByText('Not verified: the catalog did not answer.')).not.toBeInTheDocument()
    const lines = approvedUploadReasonLines(review)
    expect(
      lines,
      'addendum ruling: the approved reason line is shown for uploads only — a catalog review with no_registry_hash keeps the plain Unverified chip and no approved line',
    ).toHaveLength(0)
    expect(
      within(review).queryByText(CONTRADICTORY_UPLOAD_REASON_LINE),
      'the catalog card must not gain the opposite-meaning sentence either',
    ).not.toBeInTheDocument()
  })

  it('leaves the matched catalog path unchanged: Verified, no Unverified, no reason line', async () => {
    const review = await openCatalogReview(reviewFixture({
      review_id: 'rvw-catalog-matched-1',
      name: 'pomoclaw',
      version: '2.1.0',
      verification: 'matched',
      verified: true,
    }))
    // Pinned existing status text of this path: the Verified chip, no
    // Unverified chip, no unavailable line — and no approved line.
    expect(within(review).getByText('Verified')).toBeInTheDocument()
    expect(within(review).queryByText('Unverified')).not.toBeInTheDocument()
    expect(within(review).queryByText('Not verified: the catalog did not answer.')).not.toBeInTheDocument()
    expect(
      approvedUploadReasonLines(review),
      'the matched catalog review gains no approved reason line',
    ).toHaveLength(0)
    expect(
      within(review).queryByText(CONTRADICTORY_UPLOAD_REASON_LINE),
      'the matched catalog card must not gain the opposite-meaning sentence either',
    ).not.toBeInTheDocument()
  })
})
