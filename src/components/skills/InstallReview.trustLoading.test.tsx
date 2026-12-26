// #2051 loading oracle: CA 7 Dec 21:04Z ruling A, and 16:14Z :65-70;
// skills-tools-redesign-spec.md US7 scenario4 (:887): CURRENT choice in card.
// Expected RED on 0d74133a: case 1 (catalog/upload) has a guessed Ask line
// while the real permissions GET is pending. Not an observed RED yet.
// Loaded effects: spec :188-194/:301; exact S-27 :1482. No error-line
// oracle is specified by those sources: permissions load ERROR stays CA OPEN.
// Correction to the preceding historical note: CA a26f0130, 7 Dec 21:06Z,
// now decides case 4: failed GET also shows no trust line, keeps the existing
// page error/Retry and adds no error copy. Expected base RED includes case 4.
// Real page/card/hook/cache/queue; only API/fetch, routing and toast edges doubled.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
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
  { trust: 'deny', word: 'Deny' },
  { trust: 'ask', word: 'Ask' },
  { trust: 'allow', word: 'Allow' },
] as const
const CATALOG: SkillSearchResult = {
  slug: 'pomoclaw', display_name: 'PomoClaw', summary: 'Pomodoro timer helper.',
  version: '2.1.0', score: 0.9, registry_name: 'clawhub', owner_handle: 'acme',
}
const SOURCE = 'media://loading-pomoclaw-source'
const MARKDOWN = '---\nname: pomoclaw\ndescription: Pomodoro helper.\nmetadata:\n  category: research\n---\n'
const UPLOAD: UploadFilesResponse = { files: [{
  name: 'pomoclaw.md', path: 'uploads/loading/pomoclaw.md', ref: SOURCE,
  size: new TextEncoder().encode(MARKDOWN).length, content_type: 'text/markdown',
}] }
const REVIEW: Review = {
  review_id: 'rvw-loading-pomoclaw', name: 'pomoclaw', version: '2.1.0',
  revision: 'f'.repeat(64), verified: false, verification: 'no_registry_hash',
  suggested_category: 'research', replaces_existing: false,
  has_local_changes_to_replace: false, expires_at: '2030-01-01T00:00:00Z',
}
// S-27 alone prescribes its whole sentence; effect prose is semantic.
const DENY_REASON = 'Unverified skills are set to Deny. Choose Ask or Allow to install this skill.'
let client: QueryClient
let releaseRead: () => void
let heldGets: number
let failRead: () => void
let readFailure: TypeError | undefined
const READ_FAILURE_DETAIL = 'permissions GET rejected in test transport'
beforeEach(() => {
  vi.clearAllMocks()
  client = new QueryClient({ defaultOptions: {
    queries: { retry: false, gcTime: Infinity }, mutations: { retry: false },
  } })
  heldGets = 0
  const gate = new Promise<void>((resolve) => { releaseRead = resolve })
  readFailure = undefined
  failRead = () => { readFailure = new TypeError(READ_FAILURE_DETAIL); releaseRead() }
  const fetchEdge = permissions().fetch
  // Delay only the HTTP GET answer. No production query/permission hook is mocked.
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const response = await fetchEdge(input, init)
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (method === 'GET' && new URL(input instanceof Request ? input.url : String(input), 'http://localhost').pathname === '/api/v1/security/permissions') {
      heldGets++
      await gate
      heldGets--
      if (readFailure) throw readFailure
    }
    return response
  })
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
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(REVIEW)
  vi.mocked(api.installReviewedSkill).mockResolvedValue(undefined)
  vi.mocked(api.discardSkillInstallReview).mockResolvedValue(undefined)
  vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
    review_id: REVIEW.review_id, state: 'staged', revision: REVIEW.revision,
    installed_revision: null, replaced_revision: null,
  })
})
afterEach(() => { cleanup(); client.clear(); releaseRead() })

async function openPendingReview(source: 'catalog' | 'upload', answer: ToolPolicy) {
  permissions().stored.skill_trust = answer
  render(<QueryClientProvider client={client}><SkillsToolsPage /></QueryClientProvider>)
  const user = userEvent.setup()
  await waitFor(() => { expect(heldGets, 'setup: one actual permissions GET is unanswered').toBe(1) })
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
  expect(review, 'loading: review still renders while permissions are pending').toBeVisible()
  expect(within(review).getByRole('heading', { name: 'pomoclaw' }), 'US7: name remains visible').toBeVisible()
  expect(within(review).getByText('2.1.0'), 'US7: version remains visible').toBeVisible()
  expect(within(review).getByText('Unverified'), 'US7: staged verification remains visible').toBeVisible()
  expect(within(review).getByRole('combobox', { name: 'Category' }), 'US7: category remains visible').toBeVisible()
  expect(within(review).getByRole('button', { name: 'Install skill' }), 'US7: install action remains visible').toBeVisible()
  expect(heldGets, 'setup: GET remains unanswered after staging completes').toBe(1)
  expect(api.stageSkillInstallReview, 'setup: source staged exactly once').toHaveBeenCalledExactlyOnceWith(
    source === 'upload' ? { upload_id: SOURCE } : { slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme' },
  )
  expectPermissionPatches(permissions())
  return review
}

const textOf = (element: Element) => (element.textContent ?? '').replace(/\s+/g, ' ').trim()
function trustLines(review: HTMLElement) {
  return Array.from(review.querySelectorAll('p')).filter((p) => /\bunverified skills\s*:/i.test(textOf(p)))
}

for (const source of ['catalog', 'upload'] as const) {
  it(`${source} case 1: pending permissions show no trust line while the review remains visible`, async () => {
    // Saved Deny is deliberately hidden behind the pending GET; guessed Ask is false.
    const review = await openPendingReview(source, 'deny')
    expect(trustLines(review), 'loading: pending review has no trust line').toHaveLength(0)
    const choiceEffects = Array.from(review.querySelectorAll('p')).filter((p) =>
      /\b(?:Allow|Ask|Deny)\b/i.test(textOf(p)) && /\b(?:trust|install\w*|approv\w*)\b/i.test(textOf(p)),
    )
    expect(choiceEffects, 'loading: pending review has no Allow Ask Deny trust sentence').toHaveLength(0)
    expect(api.installReviewedSkill, 'loading: reading pending review does not install').not.toHaveBeenCalled()
  })
  for (const { trust, word } of CHOICES) {
    it(`${source} loaded ${word}: the same pending review shows the resolved choice and install state`, async () => {
      const review = await openPendingReview(source, trust)
      // Case 1 owns the before-load absence assertion; these rows isolate resolution.
      await act(async () => { releaseRead() })
      await waitFor(() => {
        expect(heldGets, 'loading: permissions GET completed').toBe(0)
        const lines = trustLines(review)
        expect(lines, 'loading: one loaded trust line inside the same card').toHaveLength(1)
        expect(lines[0], 'loading: loaded trust line is visible').toBeVisible()
        const text = textOf(lines[0])
        expect(text, 'loading: loaded line names the actual current choice').toMatch(new RegExp(`\\b${word}\\b`))
        const install = within(review).getByRole('button', { name: 'Install skill' })
        if (trust === 'deny') {
          expect(text, 'loading: loaded Deny refuses this skill').toMatch(/\bthis skill cannot be installed\b/i)
          expect(within(review).getByText(DENY_REASON), 'S-27: loaded Deny explanation appears').toBeVisible()
          expect(install, 'S-27: loaded Deny Install is disabled').toBeDisabled()
        } else {
          expect(install, 'loading: loaded Allow or Ask Install is enabled').toBeEnabled()
          if (trust === 'allow') {
            expect(text, 'loading: loaded Allow installs without a trust check').toMatch(/\bwithout\s+(?:a\s+)?trust check\b/i)
          } else {
            expect(text, 'loading: loaded Ask confirms this reviewed version').toMatch(/\bInstall skill\s+approves\s+this\s+version\b/i)
          }
        }
      })
      expect(screen.getByRole('region', { name: 'Review pomoclaw' }), 'loading: resolution did not replace the review card').toBe(review)
      expectPermissionPatches(permissions())
      expect(api.installReviewedSkill, 'loading: resolution alone does not install').not.toHaveBeenCalled()
    })
  }
}

for (const source of ['catalog', 'upload'] as const) {
  it(`${source} case 4: failed permissions show no trust line and keep only the existing page error`, async () => {
    // CA a26f0130 (21:06Z) + US10 scenario 5: failure is not a loaded Ask.
    const review = await openPendingReview(source, 'deny')
    // State invariant from "no new text": preserve the review's other copy.
    // Strip the forbidden pending trust line from this detached clone so an
    // isolated pending-only fault does not contaminate the error-state row.
    const unchangedCopy = review.cloneNode(true) as HTMLElement
    for (const line of trustLines(unchangedCopy)) line.remove()
    await act(async () => { failRead() })
    expect(await screen.findByText('Permissions could not be loaded.'), 'US10: existing page load error remains').toBeVisible()
    expect(heldGets, 'error: actual permissions GET has rejected').toBe(0)
    expect(screen.getByRole('region', { name: 'Review pomoclaw' }), 'error: the same review remains open').toBe(review)
    expect(review, 'error: the review remains visible').toBeVisible()
    expect(trustLines(review), 'error: failed permissions review has no trust line').toHaveLength(0)
    const choiceEffects = Array.from(review.querySelectorAll('p')).filter((p) =>
      /\b(?:Allow|Ask|Deny)\b/i.test(textOf(p)) && /\b(?:trust|install\w*|approv\w*)\b/i.test(textOf(p)),
    )
    expect(choiceEffects, 'error: failed review has no Allow Ask Deny trust sentence').toHaveLength(0)
    expect(textOf(review), 'a26f0130: failed load adds no review copy').toBe(textOf(unchangedCopy))
    const alerts = screen.getAllByRole('alert')
    expect(alerts, 'a26f0130: only the existing page load-error callout').toHaveLength(1)
    expect(alerts[0], 'US10: unchanged page error and Retry, no extra error text').toHaveTextContent(/^Permissions could not be loaded\.\s*Retry$/)
    expect(within(alerts[0]).getByRole('button', { name: 'Retry' }), 'US10: existing Retry remains available').toBeEnabled()
    expect(within(review).queryByRole('alert'), 'a26f0130: no new review error callout').not.toBeInTheDocument()
    expect(screen.queryByText(READ_FAILURE_DETAIL, { exact: false }), 'a26f0130: transport detail is not new page copy').not.toBeInTheDocument()
    expect(addToast, 'a26f0130: failed load adds no new toast').not.toHaveBeenCalled()
    expectPermissionPatches(permissions())
    expect(api.installReviewedSkill, 'error: failed permissions load does not install').not.toHaveBeenCalled()
  })
}
