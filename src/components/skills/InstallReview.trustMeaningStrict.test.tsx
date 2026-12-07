// #2051 OPEN-3/6: stricter truth/availability, additions only.
// Spec :188-194 governs unverified skills; :301 binds screen confirmation to
// the reviewed revision; :1482 prescribes S-27. docs/skills.md :145/:236:
// verified is exempt; legacy stores reach this page as a canonical GET deny.
// No oracle for undefined/loading is invented here (OPEN for the CA).
// Real page/card/hook/permission queue; only process edges doubled.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { SkillSearchResult } from '@/lib/api'
import type { ToolPolicy, UploadFilesResponse } from '@/lib/api/generated/openapi-types'
import { SkillsToolsPage } from './SkillsToolsPage'
import { expectPermissionPatches, useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

const addToast = vi.fn()
vi.mock('@/lib/api', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api')>(),
  fetchSkills: vi.fn(), fetchRegistryTools: vi.fn(), fetchBuiltinTools: vi.fn(),
  fetchProviders: vi.fn(), fetchMcpServers: vi.fn(), fetchSkillMarketplaceStatus: vi.fn(),
  searchSkills: vi.fn(), uploadFiles: vi.fn(), stageSkillInstallReview: vi.fn(),
  installReviewedSkill: vi.fn(), fetchSkillInstallStatus: vi.fn(),
  discardSkillInstallReview: vi.fn(), installSkillBySlug: vi.fn(),
}))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...await importOriginal<typeof import('@tanstack/react-router')>(),
  useNavigate: () => vi.fn(), useParams: () => ({}),
}))
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (state: { addToast: typeof addToast }) => unknown) =>
    selector ? selector({ addToast }) : { addToast },
}))
import * as api from '@/lib/api'

type Review = Awaited<ReturnType<typeof api.stageSkillInstallReview>>
const permissions = useSkillPermissionNetwork(() => ({
  policies: {}, skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}))
const CHOICES = [
  { trust: 'allow', word: 'Allow' },
  { trust: 'ask', word: 'Ask' },
  { trust: 'deny', word: 'Deny' },
] as const
const CATALOG: SkillSearchResult = {
  slug: 'pomoclaw', display_name: 'PomoClaw', summary: 'Pomodoro timer helper.',
  version: '2.1.0', score: 0.9, registry_name: 'clawhub', owner_handle: 'acme',
}
const SOURCE = 'media://strict-trust-pomoclaw-source'
const MARKDOWN = '---\nname: pomoclaw\ndescription: Pomodoro helper.\nmetadata:\n  category: research\n---\n'
const UPLOAD: UploadFilesResponse = { files: [{
  name: 'pomoclaw.md', path: 'uploads/strict-trust/pomoclaw.md', ref: SOURCE,
  size: new TextEncoder().encode(MARKDOWN).length, content_type: 'text/markdown',
}] }
// Only S-27's full sentence is specified byte-for-byte (:1482).
const DENY_REASON = 'Unverified skills are set to Deny above. Choose Ask or Allow to install this skill.'
// :192-193 say proceeds / reviewed approval, not a negated install or approval.
// Match negation attached to those verbs, not e.g. "not verified" elsewhere.
const NEGATED_ACTION = /\b(?:(?:does|do|will|would|can)\s+not|doesn['’]t|don['’]t|won['’]t|wouldn['’]t|can['’]t|cannot|never|not)\s+(?:(?:be|ever|also|[a-z]+ly)\s+)*(?:install(?:s|ed|ing)?|approv(?:e|es|ed|ing|al))\b/i
const DENIAL_EFFECT = /\b(?:(?:cannot|can not|can['’]t)\s+(?:be\s+installed|install)|install(?:ation)?\s+is\s+(?:refused|blocked))\b/i
function reviewFixture(verified: boolean): Review {
  return {
    review_id: 'rvw-strict-pomoclaw', name: 'pomoclaw', version: '2.1.0',
    revision: 'e'.repeat(64), verified, verification: verified ? 'matched' : 'no_registry_hash',
    suggested_category: 'research', replaces_existing: false,
    has_local_changes_to_replace: false, expires_at: '2030-01-01T00:00:00Z',
  }
}

let client: QueryClient
beforeEach(() => {
  vi.clearAllMocks()
  client = new QueryClient({ defaultOptions: {
    queries: { retry: false, gcTime: Infinity }, mutations: { retry: false },
  } })
  vi.mocked(api.fetchSkills).mockResolvedValue([])
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([])
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([])
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchMcpServers).mockResolvedValue([])
  vi.mocked(api.fetchSkillMarketplaceStatus).mockResolvedValue({
    enabled: true, registries: [{ name: 'clawhub', enabled: true }],
  })
  vi.mocked(api.searchSkills).mockResolvedValue([CATALOG])
  vi.mocked(api.uploadFiles).mockResolvedValue(UPLOAD)
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture(false))
  vi.mocked(api.installReviewedSkill).mockResolvedValue(undefined)
  vi.mocked(api.discardSkillInstallReview).mockResolvedValue(undefined)
  vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
    review_id: 'rvw-strict-pomoclaw', state: 'staged', revision: 'e'.repeat(64),
    installed_revision: null, replaced_revision: null,
  })
})
afterEach(() => { cleanup(); client.clear() })

async function openReview(source: 'catalog' | 'upload', verified: boolean, trust: ToolPolicy, word: string) {
  permissions().stored.skill_trust = trust
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture(verified))
  render(<QueryClientProvider client={client}><SkillsToolsPage /></QueryClientProvider>)
  const user = userEvent.setup()
  const block = await screen.findByTestId('trust-block')
  await waitFor(() => {
    expect(within(block).getByRole('radio', { name: word }), 'setup: canonical GET choice').toHaveAttribute('aria-checked', 'true')
    expect(within(block).getByRole('radio', { name: word }), 'setup: permission read settled').toBeEnabled()
  })
  await user.click(await screen.findByRole('button', { name: /^New skill$/i }))
  if (source === 'upload') {
    await user.click(screen.getByRole('menuitem', { name: 'Upload a skill' }))
    const inputs = document.querySelectorAll<HTMLInputElement>('input[type="file"]')
    expect(inputs, 'setup: actual upload chooser').toHaveLength(1)
    await user.upload(inputs[0], new File([MARKDOWN], 'pomoclaw.md', { type: 'text/markdown' }))
  } else {
    await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
    await user.type(await screen.findByTestId('skill-search-input'), 'pomoclaw')
    await screen.findByText('PomoClaw')
    await user.click(screen.getByTestId('skill-install-pomoclaw'))
  }
  const review = await screen.findByRole('region', { name: 'Review pomoclaw' })
  expect(review, 'setup: real review card').toBeVisible()
  expect(review.contains(block), 'setup: page trust block cannot satisfy review assertions').toBe(false)
  expect(api.stageSkillInstallReview, 'setup: source staged exactly once').toHaveBeenCalledExactlyOnceWith(
    source === 'upload' ? { upload_id: SOURCE } : { slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme' },
  )
  expectPermissionPatches(permissions())
  return review
}

function expectStrictMeaning(review: HTMLElement, verified: boolean, trust: ToolPolicy, word: string) {
  const textOf = (element: Element) => (element.textContent ?? '').replace(/\s+/g, ' ').trim()
  const choice = new RegExp(`\\b${word}\\b`)
  const lines = Array.from(review.querySelectorAll('p')).filter((p) =>
    /\bunverified skills\b/i.test(textOf(p)) && choice.test(textOf(p)) && textOf(p) !== DENY_REASON,
  )
  expect(lines, 'strict meaning: one current-setting explanation inside the card').toHaveLength(1)
  const line = lines[0]
  expect(line, 'strict meaning: effect is visible').toBeVisible()
  const text = textOf(line)
  if (verified) {
    // :188 and docs :145: the setting does NOT govern a verified skill.
    expect(text, 'strict meaning: verified identifies applicability').toMatch(/\bverified\b/i)
    expect(text, 'strict meaning: verified status is not negated').not.toMatch(/\b(?:not|never|isn['’]t)\s+verified\b/i)
    expect(text, 'strict meaning: verified setting does not apply').toMatch(/\b(?:does not apply|doesn['’]t apply|not applicable)\b/i)
    expect(text, 'strict meaning: verified does not claim installation refusal').not.toMatch(DENIAL_EFFECT)
  } else if (trust === 'allow') {
    expect(text, 'strict meaning: Allow does not negate install or approval').not.toMatch(NEGATED_ACTION)
    expect(text, 'strict meaning: Allow describes installation').toMatch(/\binstall(?:s|ed|ing)?\b/i)
    expect(text, 'strict meaning: Allow has no trust check').toMatch(/\b(?:without\s+(?:a\s+)?trust check|no trust check)\b/i)
  } else if (trust === 'ask') {
    // :193/:301: the person's Install skill action approves THIS reviewed revision.
    expect(text, 'strict meaning: Ask does not negate install or approval').not.toMatch(NEGATED_ACTION)
    expect(text, 'strict meaning: Ask names the install action').toMatch(/\bInstall skill\b/i)
    expect(text, 'strict meaning: Ask approves this reviewed version').toMatch(/\bapprov(?:e|es|al)(?:\s+of)?\s+(?:this|the\s+(?:reviewed|exact))\s+(?:version|revision)\b/i)
  } else {
    // :194 refuses THIS skill. "Other skills cannot..." is not its explanation.
    expect(text, 'strict meaning: Deny refers to this skill').toMatch(/\bthis\s+skill\b/i)
    expect(text, 'strict meaning: Deny is not about other skills').not.toMatch(/\bother\s+skills?\b/i)
    expect(text, 'strict meaning: Deny refuses installation').toMatch(DENIAL_EFFECT)
    expect(within(review).getByText(DENY_REASON), 'S-27: exact explanation inside the card').toBeVisible()
  }
  const install = within(review).getByRole('button', { name: 'Install skill' })
  if (!verified && trust === 'deny') {
    expect(install, 'strict availability: unverified Deny is disabled').toBeDisabled()
  } else {
    expect(install, 'strict availability: Allow Ask or verified skill can install').toBeEnabled()
  }
  expect(api.installReviewedSkill, 'reading the review is not an install').not.toHaveBeenCalled()
}

for (const source of ['catalog', 'upload'] as const) {
  for (const verified of [false, true]) {
    for (const { trust, word } of CHOICES) {
      it(`${source} ${verified ? 'verified' : 'unverified'} ${word}: strict review truth and install availability`, async () => {
        expectStrictMeaning(await openReview(source, verified, trust, word), verified, trust, word)
      })
    }
  }
  // Spec :179-182 and docs :236 decide the canonical GET answer, NOT a loading
  // default. This is the normalized-wire precondition, not a backend store test.
  it(`${source} legacy store GET deny: review refuses this unverified skill`, async () => {
    const review = await openReview(source, false, 'deny', 'Deny')
    expect(permissions().seen, 'setup: page read the normalized permissions endpoint').toContainEqual({
      method: 'GET', path: '/api/v1/security/permissions',
    })
    expect(permissions().stored.skill_trust, 'setup: canonical server answer for legacy store').toBe('deny')
    expectStrictMeaning(review, false, 'deny', 'Deny')
  })
}
