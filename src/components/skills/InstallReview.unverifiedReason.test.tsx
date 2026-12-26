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
//      two-substring approximation of its meaning. Round 3 (checker F5/F6):
//      "visible" means the card's VISIBLE text — the sentence counts when it
//      is split across plain inline children, and words inside a
//      display:none or aria-hidden descendant do NOT count. The oracle
//      selects from the rendered text itself (a text-node walk that skips
//      hidden subtrees), not from a queryAllByText pre-selection — Testing
//      Library's byText only sees an element's own text nodes, which
//      silently dropped every container whose sentence lives in inline
//      children.
//   2. CATALOG review with the SAME `verification` value: NO such line. A
//      catalog skill without a published checksum also gets
//      `no_registry_hash`, and the issue's sentence would be false there —
//      lead ruling: the reason line is shown for uploads only; the catalog
//      path stays as it is. Round 2 pins the catalog path's existing
//      verification-status text, so "no reason line" no longer stands in for
//      "nothing else changed".
//   3. CATALOG review with `matched` (Verified): unchanged — Verified shown,
//      no Unverified, no reason line.
//   Round 3 (checker F3): the round-1 absence guard — NO line naming the
//   upload AND the check/verification, in ANY wording — is restored on both
//   catalog paths, alongside the strict exact-sentence oracle on the upload
//   card and every existing status pin. The checker's catalog regression is
//   a named negative control: a catalog card that adds "Uploaded files
//   cannot be checked against the catalog." must FAIL the guards.
//   Negative controls (rounds 2+3, named oracle controls): the
//   opposite-meaning sentence "Uploads are verified against the catalog."
//   and a two-substring lookalike ("Upload verification complete.") must
//   never match the oracle; a CSS-hidden approved line is not a visible
//   explanation; the approved sentence split across two visible inline
//   spans IS a match; explanatory words hidden by display:none or
//   aria-hidden inside a descendant are NOT.
//   Round 4 (checker F10/F11, checker-red-tests-report-v3.md): both open
//   sides of the round-3 contract are closed. F10: "visible" also excludes
//   ZERO OPACITY — an element, any of its ancestors, or a descendant
//   CONTRIBUTING explanatory words at opacity: 0 does not count (jsdom
//   computes inline opacity; ancestors are walked explicitly, exactly like
//   display/visibility). F11: the catalog absence guard no longer
//   preselects its candidates by a single text-node match — every
//   container's FULL descendant text is evaluated against the unchanged
//   broad upload + check/verification predicate, and duplicate containers
//   are reduced to the innermost matching ones afterwards, so forbidden
//   wording split across inline children (or sibling paragraphs) fails on
//   both catalog statuses too. Negative controls added: a zero-opacity
//   child inside a visible line must NOT carry the reason, and the
//   inline-split forbidden catalog paragraph must FAIL the absence guard.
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
// Round-3 red run: /workspace/logs/1963/test-author-r3-red-wp3-wp4.log
// (release still RED; the checker's round-2 counterexamples are named
// in-file controls now: valid inline-split accepted, hidden/aria-hidden
// descendants and the extra catalog paragraph rejected).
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

/**
 * The catalog regression the round-2 guards accepted (checker F3): a plain
 * paragraph that explains an upload's verification in other words than the
 * approved sentence. The exact-sentence oracle cannot see it; only the
 * restored round-1 leaf guard below does — the named negative control pins
 * that it must FAIL the guards on a catalog card.
 */
const CATALOG_EXTRA_UPLOAD_LINE = 'Uploaded files cannot be checked against the catalog.'

/**
 * The same forbidden explanation, split across two visible inline children
 * (round 4, checker F11): the paragraph owns no direct text nodes and each
 * span carries only half the meaning, so the round-3 queryAllByText
 * preselection had no candidate left and both catalog guards returned zero.
 * The named negative control pins that the descendant-text guard fails it
 * on either catalog status.
 */
const CATALOG_EXTRA_UPLOAD_LINE_SPLIT = ['Uploaded files ', 'cannot be checked against the catalog.'] as const

/**
 * Round 3 (checker F5), extended round 4 (checker F10): whether `el` roots a
 * subtree that is not rendered to users and not exposed to assistive tech —
 * the `hidden` attribute, an aria-hidden subtree, CSS hiding, or ZERO
 * OPACITY. CSS is checked on the subtree root AND its ancestors (jsdom does
 * not inherit display or opacity into a child's computed style), so inline
 * `display:none` / `visibility:hidden` / `opacity:0` anywhere on the path to
 * the element hides the subtree. A merely dimmed element (0 < opacity < 1)
 * still counts as rendered — the pin is invisibility, not dimming.
 */
function isHiddenSubtree(el: Element): boolean {
  if (el.closest('[hidden], [aria-hidden="true"]') !== null) return true
  for (let node: Element | null = el; node !== null; node = node.parentElement) {
    const style = window.getComputedStyle(node)
    if (style.display === 'none' || style.visibility === 'hidden' || style.visibility === 'collapse') return true
    if (Number.parseFloat(style.opacity) === 0) return true
  }
  return false
}

/**
 * Round 3 (checker F5/F6): the text of `root` a person can actually read and
 * assistive tech can actually hear — every text node below it, in document
 * order, EXCEPT the ones inside a hidden subtree (round 4, checker F10: a
 * zero-opacity descendant is a hidden subtree, so its words are skipped
 * too). Whitespace is normalized
 * the way Testing Library normalizes (collapse inner whitespace, trim ends),
 * so markup between the words does not matter: the sentence counts when it
 * is split across plain inline children, and it does NOT count when its
 * explanatory words sit in a hidden or aria-hidden descendant.
 */
function visibleText(root: Element): string {
  const parts: string[] = []
  const walk = (node: Node): void => {
    for (const child of Array.from(node.childNodes)) {
      if (child.nodeType === Node.TEXT_NODE) {
        parts.push(child.textContent ?? '')
      } else if (child.nodeType === Node.ELEMENT_NODE && !isHiddenSubtree(child as Element)) {
        walk(child)
      }
    }
  }
  walk(root)
  return parts.join('').replace(/\s+/g, ' ').trim()
}

/**
 * The innermost elements of `root` whose VISIBLE text is exactly an approved
 * variant of the issue's sentence — never a substring match, so the
 * opposite-meaning sentence and any larger container cannot match; words in
 * hidden or aria-hidden subtrees do not count (checker F5). An innermost
 * element is one with no descendant that is itself a match, so a wrapper
 * around the sentence does not double-count. Candidates inside a hidden or
 * zero-opacity subtree are skipped outright (round 4, checker F10). Round 3 (checker F6): the
 * candidates are the descendants of `root` themselves — NOT a queryAllByText
 * pre-selection, whose byText matcher only sees an element's own text nodes
 * and silently dropped every container whose approved sentence lives in
 * inline children.
 */
function approvedUploadReasonLines(root: HTMLElement): HTMLElement[] {
  const candidates: HTMLElement[] = []
  const collect = (node: Element): void => {
    for (const child of Array.from(node.children)) {
      if (isHiddenSubtree(child)) continue
      candidates.push(child as HTMLElement)
      collect(child)
    }
  }
  collect(root)
  const matches = candidates.filter((el) =>
    APPROVED_UPLOAD_REASON_LINES.some((variant) => visibleText(el) === variant))
  return matches.filter((el) => !matches.some((other) => other !== el && el.contains(other)))
}

/**
 * Round 3 (checker F3): the round-1 absence guard, restored VERBATIM from
 * prior CHECK head 4b2112194 — "lines" whose text names the UPLOAD and the
 * CHECK/VERIFICATION its files could not get, whatever the wording. Round 4
 * (checker F11): the candidates are ALL descendants of the review — no
 * queryAllByText preselection, whose byText matcher only sees an element's
 * OWN text nodes and silently dropped every container whose forbidden
 * sentence lives in inline children or sibling paragraphs. The predicate is
 * unchanged (evaluated on the candidate's FULL descendant text; a candidate
 * counts as a line only when none of its children already matches, and
 * duplicate containers are reduced to the innermost matching ones
 * afterwards). On a catalog review ANY such line is forbidden — including
 * "Uploaded files cannot be checked against the catalog.", split or not,
 * which the exact-sentence oracle alone cannot see.
 */
function unverifiedUploadReasonLines(review: HTMLElement): HTMLElement[] {
  const candidates: HTMLElement[] = []
  const collect = (node: Element): void => {
    for (const child of Array.from(node.children)) {
      candidates.push(child as HTMLElement)
      collect(child)
    }
  }
  collect(review)
  const matches = candidates.filter((el) => {
    const text = el.textContent ?? ''
    if (!/upload/i.test(text) || !/check|verif/i.test(text)) return false
    return !Array.from(el.children).some((child) => {
      const childText = child.textContent ?? ''
      return /upload/i.test(childText) && /check|verif/i.test(childText)
    })
  })
  return matches.filter((el) => !matches.some((other) => other !== el && el.contains(other)))
}

/**
 * The reason line must be a real explanation on the card: rendered and
 * visible, not hidden by CSS and not inside a hidden or aria-hidden subtree.
 * Round 4 (checker F10): the line and every ancestor must also keep nonzero
 * opacity — opacity: 0 hides the words from a sighted reader.
 */
function expectVisibleReasonLine(line: HTMLElement): void {
  expect(line, '#2170: the reason line must be visible on the card, not hidden by CSS').toBeVisible()
  expect(
    line.closest('[hidden], [aria-hidden="true"]'),
    '#2170: the reason line must not sit inside a hidden or aria-hidden subtree',
  ).toBeNull()
  for (let node: Element | null = line; node !== null; node = node.parentElement) {
    const opacity = Number.parseFloat(window.getComputedStyle(node).opacity)
    expect(
      Number.isNaN(opacity) ? 1 : opacity,
      '#2170 (checker F10): the reason line and every ancestor must keep nonzero opacity — opacity: 0 hides the words',
    ).not.toBe(0)
  }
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
    ).toContain(visibleText(lines[0]))
    expectVisibleReasonLine(lines[0])
    // The opposite meaning must not appear on the card in any wording.
    expect(
      within(review).queryByText(CONTRADICTORY_UPLOAD_REASON_LINE),
      '#2170: the card must not say the opposite of the reason ("Uploads are verified against the catalog.")',
    ).not.toBeInTheDocument()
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
    // no Verified chip, no unavailable line — and no reason line of ANY
    // upload-check wording (round 3 restores the round-1 guard, checker F3)
    // and no approved line.
    expect(within(review).getByText('Unverified')).toBeInTheDocument()
    expect(within(review).queryByText('Verified')).not.toBeInTheDocument()
    expect(within(review).queryByText('Not verified: the catalog did not answer.')).not.toBeInTheDocument()
    expect(
      unverifiedUploadReasonLines(review),
      'addendum ruling (round 3, checker F3): the upload reason line is shown for uploads only — a catalog review with no_registry_hash keeps the plain Unverified chip and NO line naming the upload and the check it cannot get, in any wording ("Uploaded files cannot be checked against the catalog." fails here)',
    ).toHaveLength(0)
    expect(
      approvedUploadReasonLines(review),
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
    // Unverified chip, no unavailable line — and no reason line of ANY
    // upload-check wording (round 3 restores the round-1 guard, checker F3)
    // and no approved line.
    expect(within(review).getByText('Verified')).toBeInTheDocument()
    expect(within(review).queryByText('Unverified')).not.toBeInTheDocument()
    expect(within(review).queryByText('Not verified: the catalog did not answer.')).not.toBeInTheDocument()
    expect(
      unverifiedUploadReasonLines(review),
      'round 3 (checker F3): the matched catalog review gains no line naming the upload and the check it cannot get, in any wording ("Uploaded files cannot be checked against the catalog." fails here)',
    ).toHaveLength(0)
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

describe('#2170 — oracle controls for the upload reason line', () => {
  // --- Round 3: named oracle controls (checker F3/F5/F6) ---

  /** A minimal card with the status chip, attached to the document (jsdom computes styles only in the document). */
  function attachedCard(status: string): HTMLElement {
    const card = document.createElement('section')
    const chip = document.createElement('span')
    chip.textContent = status
    card.append(chip)
    document.body.append(card)
    return card
  }

  /** A plain paragraph with exactly `text`. */
  function paragraph(text: string): HTMLParagraphElement {
    const p = document.createElement('p')
    p.textContent = text
    return p
  }

  it('oracle control (valid, plain): the approved sentence matches in both apostrophes, whitespace-normalized', () => {
    const card = attachedCard('Unverified')
    try {
      const straight = paragraph(APPROVED_UPLOAD_REASON_LINES[0])
      const typographic = paragraph(`  ${APPROVED_UPLOAD_REASON_LINES[1].replace('files you upload', 'files  you\n upload')}  `)
      card.append(straight, typographic)
      expect(
        approvedUploadReasonLines(card),
        '#2170: both approved apostrophes are the approved line, and markup whitespace between its words does not matter',
      ).toEqual([straight, typographic])
      expectVisibleReasonLine(straight)
    } finally {
      card.remove()
    }
  })

  it('oracle control (valid, inline split — checker F6): the exact sentence split across two visible inline spans still counts', () => {
    const card = attachedCard('Unverified')
    try {
      const line = document.createElement('p')
      const label = document.createElement('span')
      label.textContent = 'Unverified: '
      const reason = document.createElement('span')
      reason.textContent = "files you upload can't be checked against the catalog."
      line.append(label, reason)
      card.append(line)
      // The counterexample this control pins: the raw text is there, but no
      // single element owns it as its own text nodes.
      expect(
        within(line).queryAllByText(/./),
        '#2170 F6: the setup — no element owns the whole sentence as its own text nodes',
      ).toEqual([label, reason])
      const lines = approvedUploadReasonLines(card)
      expect(
        lines,
        '#2170 F6: inline styling of the approved sentence is not a DOM contract — all visible words count wherever they sit',
      ).toEqual([line])
      expect(APPROVED_UPLOAD_REASON_LINES).toContain(visibleText(lines[0]))
      expectVisibleReasonLine(lines[0])
    } finally {
      card.remove()
    }
  })

  it('oracle control (invalid, hidden child — checker F5): explanatory words in a display:none descendant do not count', () => {
    const card = attachedCard('Unverified')
    try {
      const line = document.createElement('p')
      line.append(document.createTextNode('Unverified: '))
      const hidden = document.createElement('span')
      hidden.style.display = 'none'
      hidden.textContent = "files you upload can't be checked against the catalog."
      line.append(hidden)
      card.append(line)
      // The counterexample this control pins: the container's raw text is
      // the exact approved sentence, but the explanatory words are not
      // rendered — so no line counts and the upload card fails the oracle.
      expect(
        line.textContent?.replace(/\s+/g, ' ').trim(),
        '#2170 F5: the setup — the raw text IS the approved sentence',
      ).toBe(APPROVED_UPLOAD_REASON_LINES[0])
      expect(line).toBeVisible()
      expect(hidden).not.toBeVisible()
      expect(
        approvedUploadReasonLines(card),
        '#2170 F5: a visible container whose explanatory words are hidden does not carry the reason',
      ).toHaveLength(0)
    } finally {
      card.remove()
    }
  })

  it('oracle control (invalid, aria-hidden child — checker F5): explanatory words in an aria-hidden descendant do not count', () => {
    const card = attachedCard('Unverified')
    try {
      const line = document.createElement('p')
      line.append(document.createTextNode('Unverified: '))
      const hidden = document.createElement('span')
      hidden.setAttribute('aria-hidden', 'true')
      hidden.textContent = "files you upload can't be checked against the catalog."
      line.append(hidden)
      card.append(line)
      expect(hidden).toHaveAttribute('aria-hidden', 'true')
      expect(
        approvedUploadReasonLines(card),
        '#2170 F5: words excluded from assistive output do not carry the reason',
      ).toHaveLength(0)
    } finally {
      card.remove()
    }
  })

  it('oracle control (invalid, opacity-zero child — checker F10): explanatory words at opacity 0 in a descendant do not count', () => {
    const card = attachedCard('Unverified')
    try {
      const line = document.createElement('p')
      line.append(document.createTextNode('Unverified: '))
      const hidden = document.createElement('span')
      hidden.style.opacity = '0'
      hidden.textContent = "files you upload can't be checked against the catalog."
      line.append(hidden)
      card.append(line)
      // The counterexample this control pins (checker F10): the container's
      // raw text IS the approved sentence and the paragraph itself is
      // visible, but the words that explain it are invisible — so no line
      // counts and the upload card fails the oracle.
      expect(
        line.textContent?.replace(/\s+/g, ' ').trim(),
        '#2170 F10: the setup — the raw text IS the approved sentence',
      ).toBe(APPROVED_UPLOAD_REASON_LINES[0])
      expect(line).toBeVisible()
      expect(hidden).not.toBeVisible()
      expect(getComputedStyle(hidden).opacity, '#2170 F10: the setup — the child really is at opacity 0').toBe('0')
      expect(
        approvedUploadReasonLines(card),
        '#2170 F10: a visible container whose explanatory words sit at opacity 0 does not carry the reason',
      ).toHaveLength(0)
      // The same pin one level up: a wholly zero-opacity approved line is
      // neither a match nor a visible explanation.
      const whole = paragraph(APPROVED_UPLOAD_REASON_LINES[0])
      whole.style.opacity = '0'
      card.append(whole)
      expect(
        approvedUploadReasonLines(card),
        '#2170 F10: a wholly zero-opacity approved line is not a match either',
      ).toHaveLength(0)
      expect(
        () => expectVisibleReasonLine(whole),
        '#2170 F10: a zero-opacity explanation is not a visible explanation',
      ).toThrow()
    } finally {
      card.remove()
    }
  })

  it('oracle control (invalid): the opposite-meaning sentence and the two-substring lookalike never match', () => {
    const card = attachedCard('Unverified')
    try {
      const contradiction = paragraph(CONTRADICTORY_UPLOAD_REASON_LINE)
      const lookalike = paragraph(LOOKALIKE_UPLOAD_REASON_LINE)
      card.append(contradiction, lookalike)
      expect(
        approvedUploadReasonLines(card),
        '#2170 negative controls: the opposite-meaning sentence and the two-substring lookalike must never match the oracle',
      ).toHaveLength(0)
    } finally {
      card.remove()
    }
  })

  it('oracle control (invalid, whole line hidden): a CSS-hidden approved line is no match at all and no visible explanation', () => {
    const card = attachedCard('Unverified')
    try {
      const hidden = paragraph(APPROVED_UPLOAD_REASON_LINES[0])
      hidden.style.display = 'none'
      card.append(hidden)
      // Round 3: the oracle itself now refuses hidden words, AND the
      // independent visibility assertion still rejects the element.
      expect(
        approvedUploadReasonLines(card),
        '#2170: a hidden explanation is not a line the oracle counts',
      ).toHaveLength(0)
      expect(
        () => expectVisibleReasonLine(hidden),
        '#2170: a CSS-hidden explanation is not a visible explanation',
      ).toThrow()
    } finally {
      card.remove()
    }
  })

  it('oracle control (catalog regression — checker F3): an extra upload-verification paragraph on a catalog card must FAIL the guards', () => {
    // The checker's exact regression, as a named negative control: a catalog
    // card (either status) that adds "Uploaded files cannot be checked
    // against the catalog." keeps every status pin and passes the
    // exact-sentence guard, but MUST fail the restored round-1 absence
    // guard — no line naming the upload and the check it cannot get.
    for (const status of ['Unverified', 'Verified']) {
      const card = attachedCard(status)
      try {
        card.append(paragraph(CATALOG_EXTRA_UPLOAD_LINE))
        expect(
          approvedUploadReasonLines(card),
          `#2170 F3: the exact approved-sentence guard alone does NOT catch the extra paragraph on a ${status} card — this is why the round-1 leaf guard is restored`,
        ).toHaveLength(0)
        expect(
          unverifiedUploadReasonLines(card),
          `#2170 F3: a catalog card that adds "Uploaded files cannot be checked against the catalog." must FAIL the no-upload-reason guards`,
        ).toHaveLength(1)
        expect(
          () => expect(unverifiedUploadReasonLines(card)).toHaveLength(0),
          `#2170 F3: asserting the absence guard on that ${status} card throws — the regression is rejected`,
        ).toThrow()
      } finally {
        card.remove()
      }
    }
  })

  it('oracle control (catalog inline split — checker F11): forbidden wording split across inline spans must FAIL the guards on both catalog statuses', () => {
    for (const status of ['Unverified', 'Verified']) {
      const card = attachedCard(status)
      try {
        const line = document.createElement('p')
        const first = document.createElement('span')
        first.textContent = CATALOG_EXTRA_UPLOAD_LINE_SPLIT[0]
        const second = document.createElement('span')
        second.textContent = CATALOG_EXTRA_UPLOAD_LINE_SPLIT[1]
        line.append(first, second)
        card.append(line)
        // The counterexample this control pins: the paragraph owns no text
        // nodes of its own and each span carries only half the forbidden
        // meaning — the round-3 byText preselection had no candidate left.
        expect(
          within(line).queryAllByText(/upload/i),
          `#2170 F11: the setup — on a ${status} card no element owns the whole forbidden sentence as its own text nodes (only the upload half)`,
        ).toEqual([first])
        expect(
          approvedUploadReasonLines(card),
          `#2170 F11: the split paragraph is different wording, so the exact-sentence guard alone cannot catch it on a ${status} card`,
        ).toHaveLength(0)
        expect(
          unverifiedUploadReasonLines(card),
          `#2170 F11: a ${status} catalog card whose forbidden upload-check explanation is split across inline spans must FAIL the absence guard — full descendant text, not a text-node preselection`,
        ).toHaveLength(1)
        expect(
          () => expect(unverifiedUploadReasonLines(card)).toHaveLength(0),
          `#2170 F11: asserting the absence guard on that ${status} card throws — the split regression is rejected`,
        ).toThrow()
      } finally {
        card.remove()
      }
    }
  })
})
