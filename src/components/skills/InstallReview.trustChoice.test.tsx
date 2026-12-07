// #2051 RED: the current trust choice belongs INSIDE the staged review card.
// Oracle fixed before assertions: skills-tools-redesign-spec.md US-7 AS4
// (:886), FR-042 (:3144), and the CA addendum 2026-12-07 16:14Z at ef6efead
// (decisions/2026-12-06-ca-2051-catalog-install-owner-and-metadata.md).
// Every review includes the choice: neither the spec nor the CA gives verified
// skills an exception. docs/skills.md :145's omission is not an exception.
// No full sentence is specified; the words are the existing Allow/Ask/Deny.
// Real page, card, install hook and permission save queue; only network,
// navigation and toast edges are doubled. No trust field on the review answer.
// RED execution is held for lead GO; GREEN/mutation proof belongs to CHECK.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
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
  fetchSkills: vi.fn(),
  fetchRegistryTools: vi.fn(),
  fetchBuiltinTools: vi.fn(),
  fetchProviders: vi.fn(),
  fetchMcpServers: vi.fn(),
  fetchSkillMarketplaceStatus: vi.fn(),
  searchSkills: vi.fn(),
  uploadFiles: vi.fn(),
  stageSkillInstallReview: vi.fn(),
  installReviewedSkill: vi.fn(),
  fetchSkillInstallStatus: vi.fn(),
  discardSkillInstallReview: vi.fn(),
  installSkillBySlug: vi.fn(),
}))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...await importOriginal<typeof import('@tanstack/react-router')>(),
  useNavigate: () => vi.fn(),
  useParams: () => ({}),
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
// Literal oracle rows, not imported from the production label mapping.
const CHOICES = [
  { trust: 'ask', word: 'Ask' },
  { trust: 'allow', word: 'Allow' },
  { trust: 'deny', word: 'Deny' },
] as const
const CATALOG: SkillSearchResult = {
  slug: 'pomoclaw', display_name: 'PomoClaw', summary: 'Pomodoro timer helper.',
  version: '2.1.0', score: 0.9, registry_name: 'clawhub', owner_handle: 'acme',
}
// S-27, spec :1481: this required Deny explanation legitimately names all
// three labels. Its CURRENT choice is Deny, not a static three-choice legend.
const DENY_REASON = 'Unverified skills are set to Deny above. Choose Ask or Allow to install this skill.'
const SOURCE = 'media://trust-card-pomoclaw-source'
const MARKDOWN = '---\nname: pomoclaw\ndescription: Pomodoro helper.\nmetadata:\n  category: research\n---\n'
const UPLOAD: UploadFilesResponse = { files: [{
  name: 'pomoclaw.md', path: 'uploads/trust-card/pomoclaw.md', ref: SOURCE,
  size: new TextEncoder().encode(MARKDOWN).length, content_type: 'text/markdown',
}] }
function reviewFixture(verified: boolean): Review {
  return {
    review_id: 'rvw-trust-pomoclaw', name: 'pomoclaw', version: '2.1.0',
    revision: 'c'.repeat(64), verified,
    verification: verified ? 'matched' : 'no_registry_hash',
    suggested_category: 'research', replaces_existing: false,
    has_local_changes_to_replace: false, expires_at: '2026-12-08T00:00:00Z',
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
    review_id: 'rvw-trust-pomoclaw', state: 'staged', revision: 'c'.repeat(64),
    installed_revision: null, replaced_revision: null,
  })
})
afterEach(() => {
  cleanup()
  client.clear()
})

async function openReview(source: 'upload' | 'catalog', trust: ToolPolicy, word: string, verified: boolean) {
  permissions().stored.skill_trust = trust
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture(verified))
  render(<QueryClientProvider client={client}><SkillsToolsPage /></QueryClientProvider>)
  const user = userEvent.setup()
  const block = await screen.findByTestId('trust-block')
  await waitFor(() => {
    expect(within(block).getByRole('radio', { name: word }), 'setup: canonical screen choice').toHaveAttribute('aria-checked', 'true')
    expect(within(block).getByRole('radio', { name: word }), 'setup: permission read settled').toBeEnabled()
  })
  await user.click(await screen.findByRole('button', { name: /^New skill$/i }))
  if (source === 'upload') {
    await user.click(screen.getByRole('menuitem', { name: 'Upload a skill' }))
    const inputs = document.querySelectorAll<HTMLInputElement>('input[type="file"]')
    expect(inputs, 'setup: real file chooser, not fabricated card props').toHaveLength(1)
    await user.upload(inputs[0], new File([MARKDOWN], 'pomoclaw.md', { type: 'text/markdown' }))
  } else {
    await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
    await user.type(await screen.findByTestId('skill-search-input'), 'pomoclaw')
    await screen.findByText('PomoClaw')
    await user.click(screen.getByTestId('skill-install-pomoclaw'))
  }
  const review = await screen.findByRole('region', { name: 'Review pomoclaw' })
  expect(review, 'setup: the real review card is visible').toBeVisible()
  expect(review.contains(block), 'the separate page trust block cannot satisfy a card assertion').toBe(false)
  expect(api.stageSkillInstallReview, 'C-13: the intended source reached the staged review').toHaveBeenCalledExactlyOnceWith(
    source === 'upload' ? { upload_id: SOURCE } : { slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme' },
  )
  expectPermissionPatches(permissions())
  return { user, block, review }
}

function expectCardChoice(review: HTMLElement, word: string) {
  // A repeated current word/inline markup is fine; an unrelated static legend
  // is not a current choice. S-27's exact explanation means Deny and is the
  // sole spec-defined exception to treating each other label as a wrong value.
  const text = (review.textContent ?? '').replaceAll(DENY_REASON, 'Deny')
  const words = [...new Set(text.match(/\b(?:Allow|Ask|Deny)\b/g) ?? [])].sort()
  expect(words, 'trust-card: current choice inside Review pomoclaw').toEqual([word])
  // Innermost matches avoid parent/child duplicates. Hidden text cannot
  // satisfy the claim that a person sees the word inside the card.
  const label = new RegExp(`\\b${word}\\b`)
  const lines = within(review).getAllByText((_text, element) =>
    element !== null && label.test(element.textContent ?? '') &&
    !Array.from(element.children).some((child) => label.test(child.textContent ?? '')),
  )
  for (const line of lines) expect(line, `trust-card: ${word} is visible inside the card`).toBeVisible()
}

describe('#2051 review card — current trust from PermissionSettings.skill_trust', () => {
  // US-7 AS4 (spec :886), FR-042 (:3144), CA 7 Dec 16:14Z at ef6efead
  // :67–69: unverified upload reviews show Ask/Allow/Deny INSIDE the card.
  it.each(CHOICES)('unverified upload: $word is the current trust choice inside the review', async ({ trust, word }) => {
    const { review } = await openReview('upload', trust, word, false)
    expectCardChoice(review, word)
  })

  // US-7 AS4 (spec :886), FR-042 (:3144), CA 7 Dec 16:14Z at ef6efead
  // :67–69: EVERY review shows the choice; there is no verified exception.
  it.each(CHOICES)('verified catalog: $word is the current trust choice inside the review', async ({ trust, word }) => {
    const { review } = await openReview('catalog', trust, word, true)
    expectCardChoice(review, word)
  })

  // US-7 AS4 (spec :886), FR-042 (:3144), CA 7 Dec 16:14Z at ef6efead
  // :67–69: CURRENT choice comes from the screen, not the staged answer.
  it('open unverified catalog review follows Ask → Allow → Deny without retaining a stale choice', async () => {
    const { user, block, review } = await openReview('catalog', 'ask', 'Ask', false)
    expectCardChoice(review, 'Ask')

    await user.click(within(block).getByRole('radio', { name: 'Allow' }))
    await waitFor(() => {
      expectPermissionPatches(permissions(), { skill_trust: 'allow' })
      expect(permissions().stored.skill_trust, 'setup: server saved Allow').toBe('allow')
      expect(within(block).getByRole('status'), 'setup: Allow save settled').toHaveTextContent('Saved')
    })
    await waitFor(() => expectCardChoice(review, 'Allow'))

    await user.click(within(block).getByRole('radio', { name: 'Deny' }))
    await waitFor(() => {
      expectPermissionPatches(permissions(), { skill_trust: 'allow' }, { skill_trust: 'deny' })
      expect(permissions().stored.skill_trust, 'setup: server saved Deny').toBe('deny')
      expect(within(block).getByRole('status'), 'setup: Deny save settled').toHaveTextContent('Saved')
    })
    await waitFor(() => expectCardChoice(review, 'Deny'))
    expect(screen.getByRole('region', { name: 'Review pomoclaw' }), 'the same review remains open').toBe(review)
    expect(api.stageSkillInstallReview, 'trust changes do not replace the staged review').toHaveBeenCalledExactlyOnceWith({
      slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme',
    })
    expect(api.installReviewedSkill, 'this is a review observation, not an install').not.toHaveBeenCalled()
  })
})
