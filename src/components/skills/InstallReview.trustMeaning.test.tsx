// #2051 meaning coverage: spec oracles, not copies of TRUST_EFFECT/trustLine.
// skills-tools-redesign-spec.md :188 limits trust to unverified skills;
// :192 / :1473 Allow installs without a trust check; :193 and C-12 row 9
// (:301) bind Install skill to approval of this version/reviewed revision;
// :194 refuses Deny, and S-27 (:1482) prescribes its exact explanation.
// The real page/card/hook/permission queue run. Only process edges are doubled.
// Author native runs are held for GO; independent Sonnet CHECK remains separate.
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
const SOURCE = 'media://trust-meaning-pomoclaw-source'
const MARKDOWN = '---\nname: pomoclaw\ndescription: Pomodoro helper.\nmetadata:\n  category: research\n---\n'
const UPLOAD: UploadFilesResponse = { files: [{
  name: 'pomoclaw.md', path: 'uploads/trust-meaning/pomoclaw.md', ref: SOURCE,
  size: new TextEncoder().encode(MARKDOWN).length, content_type: 'text/markdown',
}] }
// S-27 :1482 is deliberately exact; unlike the effect prose its bytes ARE specified.
const DENY_REASON = 'Unverified skills are set to Deny above. Choose Ask or Allow to install this skill.'
function reviewFixture(verified: boolean): Review {
  return {
    review_id: 'rvw-meaning-pomoclaw', name: 'pomoclaw', version: '2.1.0',
    revision: 'd'.repeat(64), verified, verification: verified ? 'matched' : 'no_registry_hash',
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
    review_id: 'rvw-meaning-pomoclaw', state: 'staged', revision: 'd'.repeat(64),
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
    expect(within(block).getByRole('radio', { name: word }), 'setup: canonical trust choice').toHaveAttribute('aria-checked', 'true')
    expect(within(block).getByRole('radio', { name: word }), 'setup: permission read settled').toBeEnabled()
  })
  await user.click(await screen.findByRole('button', { name: /^New skill$/i }))
  if (source === 'upload') {
    await user.click(screen.getByRole('menuitem', { name: 'Upload a skill' }))
    const inputs = document.querySelectorAll<HTMLInputElement>('input[type="file"]')
    expect(inputs, 'setup: the real upload chooser').toHaveLength(1)
    await user.upload(inputs[0], new File([MARKDOWN], 'pomoclaw.md', { type: 'text/markdown' }))
  } else {
    await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
    await user.type(await screen.findByTestId('skill-search-input'), 'pomoclaw')
    await screen.findByText('PomoClaw')
    await user.click(screen.getByTestId('skill-install-pomoclaw'))
  }
  const review = await screen.findByRole('region', { name: 'Review pomoclaw' })
  expect(review, 'setup: real review card').toBeVisible()
  expect(review.contains(block), 'setup: the page trust block is not inside the review').toBe(false)
  expect(api.stageSkillInstallReview, 'setup: this source was staged exactly once').toHaveBeenCalledExactlyOnceWith(
    source === 'upload' ? { upload_id: SOURCE } : { slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme' },
  )
  expectPermissionPatches(permissions())
  return review
}

function expectMeaning(review: HTMLElement, verified: boolean, trust: ToolPolicy, word: string) {
  // Paragraph is only the DOM boundary for the line, not an expected sentence.
  // Exclude the exact S-27 paragraph: it must not satisfy an effect assertion.
  const textOf = (element: Element) => (element.textContent ?? '').replace(/\s+/g, ' ').trim()
  const choice = new RegExp(`\\b${word}\\b`)
  const lines = Array.from(review.querySelectorAll('p')).filter((p) =>
    /\bunverified skills\b/i.test(textOf(p)) && choice.test(textOf(p)) && textOf(p) !== DENY_REASON,
  )
  expect(lines, 'trust meaning: one current-setting explanation inside the card').toHaveLength(1)
  const line = lines[0]
  expect(line, 'trust meaning: explanation is visible').toBeVisible()
  const text = textOf(line)
  if (verified) {
    // :188: applicability, not the unverified Allow/Ask/Deny action.
    expect(text, 'trust meaning: verified skill identifies applicability').toMatch(/\bverified\b/i)
    expect(text, 'trust meaning: verified setting does not apply').toMatch(/\b(?:does not apply|doesn['’]t apply|not applicable)\b/i)
  } else if (trust === 'allow') {
    // :192 and :1473: install proceeds without a trust check, in either word order.
    expect(text, 'trust meaning: Allow describes installation').toMatch(/\binstall(?:s|ed|ing)?\b/i)
    expect(text, 'trust meaning: Allow has no trust check').toMatch(/\b(?:without\s+(?:a\s+)?trust check|no trust check)\b/i)
  } else if (trust === 'ask') {
    // :193 / C-12 row 9 :301: THIS reviewed revision, approved by Install skill.
    expect(text, 'trust meaning: Ask names the install action').toMatch(/\bInstall skill\b/i)
    expect(text, 'trust meaning: Ask approves this reviewed version').toMatch(/\bapprov(?:e|es|al)(?:\s+of)?\s+(?:this|the\s+(?:reviewed|exact))\s+(?:version|revision)\b/i)
  } else {
    // :194 refuses installation; :1482 requires S-27 in addition to that meaning.
    expect(text, 'trust meaning: Deny refuses installation').toMatch(/\b(?:(?:cannot|can not|can['’]t)\s+be\s+installed|install(?:ation)?\s+is\s+(?:refused|blocked))\b/i)
    expect(within(review).getByText(DENY_REASON), 'S-27: explanation remains inside the card').toBeVisible()
    expect(within(review).getByRole('button', { name: 'Install skill' }), 'S-27: unverified Deny cannot install').toBeDisabled()
  }
  expect(api.installReviewedSkill, 'reviewing the meaning does not install').not.toHaveBeenCalled()
}

for (const source of ['catalog', 'upload'] as const) {
  for (const verified of [false, true]) {
    for (const { trust, word } of CHOICES) {
      it(`${source} ${verified ? 'verified' : 'unverified'} ${word}: review explains the trust effect`, async () => {
        const review = await openReview(source, verified, trust, word)
        expectMeaning(review, verified, trust, word)
      })
    }
  }
}
