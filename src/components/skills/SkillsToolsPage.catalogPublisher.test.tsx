// SkillsToolsPage.catalogPublisher.test.tsx — #2051 catalog install: the
// publisher of the picked row (owner_handle), the catalog error answers, and
// the failed-discard notice.
//
// Oracles (ruling and contract text, never the implementation):
// - CA ruling 6 Dec 08:57Z, Ruling 1
//   (omnipus-coordination/decisions/2026-12-06-ca-2051-catalog-install-owner-and-metadata.md):
//   "The screen sends the publisher of the row the person picked, every time
//   the row has one (not only when the name is ambiguous). No server-side
//   guessing, no automatic retry with the first publisher."
// - contracts/components/schemas/SkillInstallRequest.yaml owner_handle:
//   "copied from the owner_handle of the SkillSearchResult the person picked
//   (same field, same values ...). Allowed only with slug; sent with
//   upload_id → 400. ... The review stores it: POST /skills/install with
//   review_id must name the same publisher (absent on both, or equal)".
// - contracts/openapi.yaml /skills/install/review: 409 SKILL_PUBLISHER_AMBIGUOUS
//   ("Nothing was staged.") and 502 SKILL_CATALOG_FAILED ("the skill catalog
//   could not be reached, or answered with an error (its own message is quoted
//   in error) ... Nothing was installed. A local staging failure (disk,
//   permissions) is a 502 without this code and with the storage text.").
//   So a coded catalog answer is shown with the server's own `error` text and
//   no disk or staging text is added by the screen.
// - CA ruling B 6 Dec 08:53Z: the failed-discard notice is exactly
//   "Nothing was installed. The staged copy was not discarded: <reason>."
//
// Harness: the SkillsToolsPage harness of
// SkillsToolsPage.catalogInstallReview.test.tsx (api module double at the
// @/lib/api edge; the permissions edge is the shared fetch-level double).
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, fireEvent, render, screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const addToast = vi.fn()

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
// Selector-aware, as in SkillsToolsPage.catalogInstallReview.test.tsx.
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (state: { addToast: typeof addToast }) => unknown) =>
    selector ? selector({ addToast }) : { addToast },
}))

import * as api from '@/lib/api'
import { ApiError } from '@/lib/api'
import type { SkillSearchResult } from '@/lib/api'
import { SkillsToolsPage } from './SkillsToolsPage'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

type SkillInstallReview = Awaited<ReturnType<typeof api.stageSkillInstallReview>>

useSkillPermissionNetwork(() => ({
  policies: {},
  skill_policies: { pomoclaw: 'ask' },
  visibility: {},
  skill_visibility: {},
  skill_trust: 'ask',
}))

// Two publishers use the same name in the catalog (the ambiguous case the
// ruling is about). Each row shows its own publisher.
const POMO_ACME: SkillSearchResult = {
  slug: 'pomoclaw', display_name: 'PomoClaw', summary: 'Pomodoro timer helper.',
  version: '2.1.0', score: 0.9, registry_name: 'clawhub', owner_handle: 'acme',
}
const POMO_OCTO: SkillSearchResult = {
  slug: 'pomoclaw', display_name: 'PomoClaw', summary: 'Another pomodoro helper.',
  version: '3.0.0', score: 0.8, registry_name: 'clawhub', owner_handle: 'octofleet',
}
// A row the catalog gives no publisher for (SkillSearchResult.owner_handle is
// optional: "when available").
const POMO_NO_OWNER: SkillSearchResult = {
  slug: 'pomoclaw', display_name: 'PomoClaw', summary: 'Pomodoro timer helper.',
  version: '2.1.0', score: 0.9, registry_name: 'clawhub',
}

const REVIEW_REVISION = 'c'.repeat(64)
const REVIEW: SkillInstallReview = {
  review_id: 'rvw-pomoclaw-1', name: 'pomoclaw', version: '2.1.0', revision: REVIEW_REVISION,
  verification: 'no_registry_hash', verified: false, suggested_category: 'research',
  replaces_existing: false, has_local_changes_to_replace: false, expires_at: '2026-12-08T00:00:00Z',
}

// The server's own reasons (pkg/gateway/rest_skills_catalog.go::writeCatalogFailure,
// ::catalogFailureText); the screen must show them as the server wrote them.
const AMBIGUOUS_REASON = 'Several publishers in the skill catalog use the name "pomoclaw". Choose the skill from the catalog search results, which name its publisher, and try again. Nothing was installed.'
const CATALOG_REASON = 'The skill catalog could not be reached: connection refused. Nothing was installed. Check the network connection and try again.'
// Words of the local staging (disk) failure text that a catalog answer must
// never carry (openapi.yaml: "A local staging failure (disk, permissions) is a
// 502 without this code and with the storage text").
const DISK_OR_STAGING = /disk|storage|staging|staged|permission/i

beforeEach(() => {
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
  vi.mocked(api.searchSkills).mockResolvedValue([POMO_ACME])
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(REVIEW)
  vi.mocked(api.installReviewedSkill).mockResolvedValue(undefined)
  vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
    review_id: 'rvw-pomoclaw-1', state: 'staged', revision: REVIEW_REVISION,
  } as never)
  vi.mocked(api.discardSkillInstallReview).mockResolvedValue(undefined)
})

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}>
      <SkillsToolsPage />
    </QueryClientProvider>,
  )
  return userEvent.setup()
}

/** Opens the catalog, searches, and presses Install on result number `pick`. */
async function pickFromCatalog(pick = 0) {
  const user = renderPage()
  await user.click(await screen.findByRole('button', { name: /New skill/ }))
  await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
  await user.type(await screen.findByTestId('skill-search-input'), 'pomoclaw')
  await screen.findAllByText('PomoClaw')
  await user.click(screen.getAllByTestId('skill-install-pomoclaw')[pick])
  return user
}

async function pressInstallOnReview(user: ReturnType<typeof userEvent.setup>) {
  const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
  await user.click(within(review).getByRole('button', { name: 'Install skill' }))
}

describe('#2051 F1 — the publisher of the picked row goes with the catalog install (Ruling 1)', () => {
  it('a row with a publisher: the review and the Install both send that owner_handle', async () => {
    await pickFromCatalog()
    await waitFor(() => expect(api.stageSkillInstallReview).toHaveBeenCalledTimes(1))
    expect(
      vi.mocked(api.stageSkillInstallReview).mock.calls[0][0],
      'Ruling 1: the review request names the publisher of the picked row (owner_handle "acme")',
    ).toEqual({ slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme' })
    const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    // Derived from C-13 (:330,337) and FR-042 (:3144) in
    // skills-tools-redesign-spec.md: Install publishes the reviewed operation,
    // not another staged review. The lead's settle-window brief and CHECK
    // OPEN 1/2 require one 1000 ms poll interval plus margin: observe 1500 ms
    // on success and T1's error paths, not a forever/no-retry guarantee.
    vi.useFakeTimers()
    try {
      await act(async () => {
        fireEvent.click(within(review).getByRole('button', { name: 'Install skill' }))
        await Promise.resolve()
      })
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1500)
        await Promise.resolve()
      })
    } finally {
      vi.useRealTimers()
    }
    expect(api.stageSkillInstallReview, 'the reviewed source is not staged again after successful Install').toHaveBeenCalledExactlyOnceWith({
      slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme',
    })
    expect(api.installReviewedSkill, 'one reviewed publication after the settle window').toHaveBeenCalledExactlyOnceWith({
      slug: 'pomoclaw', owner_handle: 'acme', review_id: 'rvw-pomoclaw-1', category: 'research',
    })
    await waitFor(() => expect(api.installReviewedSkill).toHaveBeenCalledTimes(1))
    expect(
      vi.mocked(api.installReviewedSkill).mock.calls[0][0],
      'SkillInstallRequest.yaml: Install with review_id names the same publisher as the review',
    ).toEqual({ slug: 'pomoclaw', owner_handle: 'acme', review_id: 'rvw-pomoclaw-1', category: 'research' })
  })

  it('two publishers with the same name: the second row picked sends the second publisher, never the first', async () => {
    vi.mocked(api.searchSkills).mockResolvedValue([POMO_ACME, POMO_OCTO])
    const user = await pickFromCatalog(1)
    await waitFor(() => expect(api.stageSkillInstallReview).toHaveBeenCalledTimes(1))
    expect(
      vi.mocked(api.stageSkillInstallReview).mock.calls[0][0],
      'Ruling 1: the publisher of the row the person picked (octofleet), not the first publisher',
    ).toEqual({ slug: 'pomoclaw', version: '3.0.0', owner_handle: 'octofleet' })
    await pressInstallOnReview(user)
    await waitFor(() => expect(api.installReviewedSkill).toHaveBeenCalledTimes(1))
    expect(vi.mocked(api.installReviewedSkill).mock.calls[0][0]).toEqual({
      slug: 'pomoclaw', owner_handle: 'octofleet', review_id: 'rvw-pomoclaw-1', category: 'research',
    })
  })

  it('a row without a publisher: owner_handle is not sent at all, in the review or the Install', async () => {
    vi.mocked(api.searchSkills).mockResolvedValue([POMO_NO_OWNER])
    const user = await pickFromCatalog()
    await waitFor(() => expect(api.stageSkillInstallReview).toHaveBeenCalledTimes(1))
    const staged = vi.mocked(api.stageSkillInstallReview).mock.calls[0][0]
    expect(staged).toEqual({ slug: 'pomoclaw', version: '2.1.0' })
    expect(Object.keys(staged), 'the field is absent, not sent empty').not.toContain('owner_handle')
    await pressInstallOnReview(user)
    await waitFor(() => expect(api.installReviewedSkill).toHaveBeenCalledTimes(1))
    const body = vi.mocked(api.installReviewedSkill).mock.calls[0][0]
    expect(body).toEqual({ slug: 'pomoclaw', review_id: 'rvw-pomoclaw-1', category: 'research' })
    expect(Object.keys(body), 'the field is absent, not sent empty').not.toContain('owner_handle')
  })

  it('an upload install never sends owner_handle, even after a catalog review with a publisher', async () => {
    // First a catalog review with a publisher, cancelled.
    const user = await pickFromCatalog()
    const catalogReview = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    await user.click(within(catalogReview).getByRole('button', { name: 'Cancel' }))
    await screen.findByText('Nothing was installed.')
    // Then an upload: "Allowed only with slug; sent with upload_id → 400."
    vi.mocked(api.uploadFiles).mockResolvedValue({
      files: [{ ref: 'media://upload-pomoclaw-1', name: 'pomoclaw.md', path: '', size: 10, content_type: 'text/markdown' }],
    } as never)
    await user.click(await screen.findByRole('button', { name: /New skill/ }))
    await user.click(screen.getByRole('menuitem', { name: /Upload/ }))
    const input = document.querySelector('input[type="file"]') as HTMLInputElement
    expect(input, 'the upload file input').not.toBeNull()
    await user.upload(input, new File(['---\nname: pomoclaw\n---\n'], 'pomoclaw.md', { type: 'text/markdown' }))
    await waitFor(() => expect(api.stageSkillInstallReview).toHaveBeenCalledTimes(2))
    expect(vi.mocked(api.stageSkillInstallReview).mock.calls[1][0]).toEqual({ upload_id: 'media://upload-pomoclaw-1' })
    await pressInstallOnReview(user)
    await waitFor(() => expect(api.installReviewedSkill).toHaveBeenCalledTimes(1))
    const body = vi.mocked(api.installReviewedSkill).mock.calls[0][0]
    expect(body).toEqual({ upload_id: 'media://upload-pomoclaw-1', review_id: 'rvw-pomoclaw-1', category: 'research' })
    expect(Object.keys(body)).not.toContain('owner_handle')
  })
})

describe('#2051 F2 — catalog answers show the server reason, no disk text, no automatic retry', () => {
  it.each([
    ['409 SKILL_PUBLISHER_AMBIGUOUS', 409, 'SKILL_PUBLISHER_AMBIGUOUS', AMBIGUOUS_REASON],
    ['502 SKILL_CATALOG_FAILED', 502, 'SKILL_CATALOG_FAILED', CATALOG_REASON],
  ])('%s: the server reason is on the screen, with no disk or staging text and one request only', async (_label, status, code, reason) => {
    vi.mocked(api.stageSkillInstallReview).mockRejectedValue(
      new ApiError(status, reason, { code, body: JSON.stringify({ error: reason, code }) }),
    )
    await pickFromCatalog()
    const shown = await screen.findByText((text) => text.includes(reason), {}, { timeout: 4000 })
    const notice = shown.textContent ?? ''
    expect(notice.replace(reason, ''), 'no disk or staging text next to the catalog reason').not.toMatch(DISK_OR_STAGING)
    expect(screen.queryByLabelText('Review pomoclaw'), 'nothing was staged: no review is offered').not.toBeInTheDocument()
    // Ruling 1: "no automatic retry with the first publisher".
    await new Promise((resolve) => setTimeout(resolve, 300))
    expect(api.stageSkillInstallReview, 'no automatic retry').toHaveBeenCalledTimes(1)
    expect(vi.mocked(api.stageSkillInstallReview).mock.calls[0][0]).toEqual({ slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme' })
    expect(api.installReviewedSkill).not.toHaveBeenCalled()
    expect(api.installSkillBySlug).not.toHaveBeenCalled()
  })
})

// T1: CHECK-fe-1c2ebbaec item 1 — the same catalog error contract applies
// after review, on POST /skills/install with review_id (Ruling 1;
// openapi.yaml /skills/install responses 409 and 502). Reasons below are
// server-input fixtures, deliberately different from ApiError's fallback.
describe('#2051 T1 — Install-step catalog errors preserve the server reason without retrying', () => {
  it.each([
    [409, 'SKILL_PUBLISHER_AMBIGUOUS', 'Several publishers use the name pomoclaw. Choose it from the catalog list.'],
    [502, 'SKILL_CATALOG_FAILED', 'The skill catalog could not be reached: registry maintenance window.'],
  ] as const)('%i %s: Install shows the server reason, no disk or staging text, and sends exactly one request', async (status, code, reason) => {
    vi.mocked(api.installReviewedSkill).mockRejectedValue(
      new ApiError(status, 'Client-side fallback must not replace the catalog reason.', {
        code, body: JSON.stringify({ error: reason, code }),
      }),
    )
    await pickFromCatalog()
    const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    // C-13 (skills-tools-redesign-spec.md:325,330): stage for review, then
    // publish that same staged folder; FR-042 (:3144): "Install MUST publish
    // exactly the reviewed revision." Do not silently stage another review.
    // Lead settle-window brief / CHECK OPEN 1/2: observe 1500 ms (one
    // 1000 ms poll interval + 500 ms margin) before checking exact-once calls.
    // This bounded observation catches the delayed first-tick re-stage.
    vi.useFakeTimers()
    try {
      await act(async () => {
        fireEvent.click(within(review).getByRole('button', { name: 'Install skill' }))
        await Promise.resolve()
      })
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1500)
        await Promise.resolve()
      })
    } finally {
      vi.useRealTimers()
    }
    const shown = await within(review).findByText((text) => text.includes(reason))
    expect(shown, 'Ruling 1: show the server error reason, not the client fallback').toHaveTextContent(reason)
    expect(review, 'only a local staging failure may carry disk or staging text').not.toHaveTextContent(DISK_OR_STAGING)
    expect(api.installReviewedSkill, 'Ruling 1: never retry a catalog failure automatically').toHaveBeenCalledExactlyOnceWith({
      slug: 'pomoclaw', owner_handle: 'acme', review_id: 'rvw-pomoclaw-1', category: 'research',
    })
    expect(api.stageSkillInstallReview, 'the reviewed source is not staged again').toHaveBeenCalledExactlyOnceWith({
      slug: 'pomoclaw', version: '2.1.0', owner_handle: 'acme',
    })
    expect(api.installSkillBySlug, 'no fallback install outside the review').not.toHaveBeenCalled()
  })
})

describe('#2051 F3 — failed discard notice (CA ruling B, 6 Dec 08:53Z)', () => {
  it('says exactly "Nothing was installed. The staged copy was not discarded: <reason>."', async () => {
    vi.mocked(api.discardSkillInstallReview).mockRejectedValue(
      new ApiError(500, 'permission denied', { body: JSON.stringify({ error: 'permission denied' }) }),
    )
    const user = await pickFromCatalog()
    const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    await user.click(within(review).getByRole('button', { name: 'Cancel' }))
    expect(
      await screen.findByText('Nothing was installed. The staged copy was not discarded: permission denied.', { exact: true }),
      'ruling B: the sentence "It is removed when the review expires." is dropped',
    ).toBeInTheDocument()
    expect(screen.queryByText(/removed when the review expires/)).not.toBeInTheDocument()
    // T2 / N1-500: spec User Story 7 acceptance 10a and CA ruling B line 8
    // also require no install request, even though discarding failed.
    expect(api.discardSkillInstallReview, 'Cancel discards exactly this review').toHaveBeenCalledExactlyOnceWith('rvw-pomoclaw-1')
    expect(api.installReviewedSkill, 'acceptance 10a: failed Cancel must not install').not.toHaveBeenCalled()
    expect(api.installSkillBySlug, 'no legacy install after failed Cancel').not.toHaveBeenCalled()
  })
})
