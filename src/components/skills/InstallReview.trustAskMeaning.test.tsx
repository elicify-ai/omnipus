// #2051 Ask oracle: US4 scenario4; trust table :188-194 and C12 row9 :301;
// CA 7 Dec 16:14Z: explain what Ask does to THIS install inside the review.
// Voice rules 1/2/8: neutral, specific action/consequence, not a product-name keyword.
// The screen review is consent: Install must affirm approval of this version,
// OR the line explicitly requires the person's approval before installing.
// No output-derived whole-sentence oracle. PLAN.md was frozen before this file.
// Prepared only: GREEN and the two named faults are NOT observed evidence.
// Real page/card/hooks/cache/queue; only API/fetch, routing and toast edges doubled.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { SkillSearchResult } from '@/lib/api'
import type { UploadFilesResponse } from '@/lib/api/generated/openapi-types'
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

// ASK_MATCHERS_BEGIN — pure grammar, also exercised by prepared negative fixtures.
const ASK_ACTION_APPROVAL = /\b(?:click(?:ing)?|choos(?:e|ing)|select(?:ing)?)\s+(?:the\s+)?["“]?Install skill["”]?\s+(?:(?:will|to)\s+)?(?:approve(?:s)?|confirm(?:s)?)\s+(?:this|the)\s+(?:(?:reviewed|staged)\s+)?(?:version|revision|install(?:ation)?|skill)\b/i
const ASK_BEFORE_INSTALL = /\b(?:asks?\s+(?:you|the person)\s+to\s+(?:approve|confirm)\s+(?:this|the)\s+(?:(?:reviewed|staged)\s+)?(?:version|revision|install(?:ation)?|skill)|(?:requires?|needs?)\s+(?:your\s+(?:approval|confirmation)|you\s+to\s+(?:approve|confirm)\s+(?:this|the)\s+(?:version|revision|install(?:ation)?|skill)))\s+before\s+(?:it\s+)?install(?:s|ing|ation)?\b/i
const ASK_CONTRADICTION = /\b(?:without\s+(?:asking|approv\w*|confirm\w*|your\s+(?:approval|confirmation))|(?:does\s+not|doesn't|never|not)\s+(?:ask\w*|approv\w*|confirm\w*|require\s+(?:your\s+)?(?:approval|confirmation))|no\s+(?:approval|confirmation)\s+(?:is\s+)?(?:needed|required)|install\w*\s+before\s+(?:you\s+)?(?:approve|confirm|approval|confirmation)|(?:approv\w*|confirm\w*)\s+after\s+install\w*)\b/i
const ASK_CONSENT = new RegExp(`^(?![\\s\\S]*${ASK_CONTRADICTION.source})[\\s\\S]*(?:${ASK_ACTION_APPROVAL.source}|${ASK_BEFORE_INSTALL.source})[\\s\\S]*$`, 'i')
const VERIFIED_EXEMPTION = /\b(?:this\s+)?skill\s+is\s+verified\b[^.!?]*\b(?:that|this|the)?\s*(?:trust\s+)?setting\s+(?:does\s+not|doesn't)\s+apply\b/i
// ASK_MATCHERS_END

// Approval is linked to the Install action AND this version, or explicitly
// precedes install. Bare "Install skill. Approval." cannot satisfy the grammar;
// a negated/without-asking clause also cannot pass by adding those keywords.
type Review = Awaited<ReturnType<typeof api.stageSkillInstallReview>>
const permissions = useSkillPermissionNetwork(() => ({
  policies: {}, skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}))
const CATALOG: SkillSearchResult = {
  slug: 'pomoclaw', display_name: 'PomoClaw', summary: 'Pomodoro timer helper.',
  version: '2.1.0', score: 0.9, registry_name: 'clawhub', owner_handle: 'acme',
}
const SOURCE = 'media://ask-meaning-pomoclaw-source'
const MARKDOWN = '---\nname: pomoclaw\ndescription: Pomodoro helper.\nmetadata:\n  category: research\n---\n'
const UPLOAD: UploadFilesResponse = { files: [{
  name: 'pomoclaw.md', path: 'uploads/ask-meaning/pomoclaw.md', ref: SOURCE,
  size: new TextEncoder().encode(MARKDOWN).length, content_type: 'text/markdown',
}] }
function reviewFixture(verified: boolean): Review {
  return {
    review_id: 'rvw-ask-meaning-pomoclaw', name: 'pomoclaw', version: '2.1.0',
    revision: 'a'.repeat(64), verified, verification: verified ? 'matched' : 'no_registry_hash',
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
  vi.mocked(api.installReviewedSkill).mockResolvedValue(undefined)
  vi.mocked(api.discardSkillInstallReview).mockResolvedValue(undefined)
  vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
    review_id: 'rvw-ask-meaning-pomoclaw', state: 'staged', revision: 'a'.repeat(64),
    installed_revision: null, replaced_revision: null,
  })
})
afterEach(() => { cleanup(); client.clear() })

async function openReview(source: 'catalog' | 'upload', verified: boolean) {
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture(verified))
  render(<QueryClientProvider client={client}><SkillsToolsPage /></QueryClientProvider>)
  const user = userEvent.setup()
  const block = await screen.findByTestId('trust-block')
  await waitFor(() => {
    const ask = within(block).getByRole('radio', { name: 'Ask' })
    expect(ask, 'setup: actual permissions GET selected Ask').toHaveAttribute('aria-checked', 'true')
    expect(ask, 'setup: canonical permissions have finished loading').toBeEnabled()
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
  expect(review.contains(block), 'setup: page trust block cannot satisfy card oracle').toBe(false)
  expect(api.stageSkillInstallReview, 'setup: exact source staged once').toHaveBeenCalledExactlyOnceWith(
    source === 'upload' ? { upload_id: SOURCE } : { slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme' },
  )
  return review
}

for (const source of ['catalog', 'upload'] as const) {
  for (const verified of [false, true]) {
    it(`${source} ${verified ? 'verified' : 'unverified'} Ask: ${verified ? 'setting is explicitly inapplicable' : 'approval gates this reviewed install'}`, async () => {
      const review = await openReview(source, verified)
      const textOf = (element: Element) => (element.textContent ?? '').replace(/\s+/g, ' ').trim()
      const lines = Array.from(review.querySelectorAll('p')).filter((p) => /^Unverified skills\s*:\s*Ask\b/i.test(textOf(p)))
      expect(lines, 'ask-meaning: one current Ask explanation inside review').toHaveLength(1)
      expect(lines[0], 'ask-meaning: explanation is visible').toBeVisible()
      const text = textOf(lines[0])
      if (verified) {
        expect(text, 'ask-meaning: verified status makes this setting inapplicable').toMatch(VERIFIED_EXEMPTION)
        expect(text, 'ask-meaning: verified setting imposes no Install approval').not.toMatch(ASK_ACTION_APPROVAL)
        expect(text, 'ask-meaning: verified setting imposes no approval gate').not.toMatch(ASK_BEFORE_INSTALL)
      } else {
        expect(text, 'ask-meaning: consent gates this reviewed install').toMatch(ASK_CONSENT)
      }
      expect(within(review).getByRole('button', { name: 'Install skill' }), 'Ask or verified review remains installable').toBeEnabled()
      expectPermissionPatches(permissions())
      expect(api.installReviewedSkill, 'ask-meaning: reading a review does not install').not.toHaveBeenCalled()
    })
  }
}
