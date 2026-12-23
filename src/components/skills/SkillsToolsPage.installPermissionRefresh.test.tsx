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
// Round 2 (checker F1, checker-red-tests-report-v1.md §3/§4/§6): a lifetime
// traffic count cannot tell a real fresh read from extra traffic, so the
// oracle now walks the whole chain. After the installed outcome a NEW GET
// /security/permissions is REQUIRED. Its successful response is HELD
// unanswered until the test releases it, and while it is held the row must
// not claim the new permission from client-side state. After the release the
// row must follow the DELIVERED response, and a companion case serves Deny
// for the new skill — Deny selected, Ask NOT selected — to prove the response
// is used, not a client-only repaint. No assertion is made about a FAILED
// re-read (addendum ruling 2 stands). The hold/release is a test-local
// control on the same fetch edge the shared helper owns: no helper edit, no
// product edit.
//
// Addendum ruling 1 (test-author-1963-addendum-1.md): the fixture permissions
// must NOT contain the new skill — the existing catalog install test starts
// with it already on Ask, which hides the bug. The server-side effect of the
// install (the new skill now exists in the permission state, at the default
// trust Ask) is modelled by flipping the fixture's stored state at the moment
// the install status answers installed; a fix that only repaints the row
// without re-reading the permissions edge cannot pass the fresh-GET chain.
//
// Addendum ruling 2: no assertion is made about a FAILED re-read after an
// install — that gap is a separate issue, not this round.
//
// Round 3 (checker F4/F7, checker-red-tests-report-v2.md): the harness no
// longer forces an implementation order. The held fresh read is exposed to
// the test BEFORE anything that may depend on it is awaited — the test waits
// for the post-install GET at the transport edge, not for the new row; while
// the read is held a RENDERED row must not claim the new permission (the
// row's existence is not required: a read-first fix publishes it only with
// the delivered response); the release delivers the successful cohort AND
// opens the edge, so later successful reads (a sequential follow-up read a
// valid implementation may need) are never stranded by the wrapper itself —
// pinned by a named sequential-read control. Both valid orders must reach
// the domain assertions: refetching skills in parallel with the read, and
// reading the permissions first and invalidating the skills list only after
// (read-first-then-invalidate-skills).
//
// First red run: /workspace/logs/1963/red-wp3-v1.log.
// Round-2 red run: /workspace/logs/1963/test-author-r2-red-wp3-wp4.log.
// Round-3 red run: /workspace/logs/1963/test-author-r3-red-wp3-wp4.log.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within, waitFor, act } from '@testing-library/react'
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

// --- Round 2: the fresh-read control and the strengthened oracle ---

/** One recorded GET /security/permissions in the helper's `seen` log. */
function isPermissionsGet(entry: { method: string; path: string }): boolean {
  return entry.method === 'GET' && entry.path === '/api/v1/security/permissions'
}

/**
 * Round 2 (checker F1) — the fresh-read control, test-local on the SAME fetch
 * edge the shared helper owns (no helper edit, no product edit): after
 * `hold()` every NEW GET /security/permissions is counted at request time and
 * held UNANSWERED — the successful response is deferred, not failed — until
 * `release()` delivers the held cohort. Round 3 (checker F7): `release()`
 * also OPENS the edge again — later successful reads flow through, so a
 * valid implementation that needs a sequential follow-up read is never
 * starved by the wrapper itself (pinned by the sequential-read control
 * below). The helper keeps recording every request and answer in `seen`.
 */
function freshReadControl() {
  let holding = false
  let requested = 0
  const held: Array<() => void> = []
  const fetchFn: typeof globalThis.fetch = async (input, init) => {
    const rawURL = input instanceof Request ? input.url : String(input)
    const path = new URL(rawURL, 'http://localhost').pathname
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (holding && method === 'GET' && path === '/api/v1/security/permissions') {
      requested += 1
      await new Promise<void>((resolve) => held.push(resolve))
    }
    return permissions().fetch(input, init)
  }
  return {
    fetch: fetchFn,
    hold: () => { holding = true },
    requestedCount: () => requested,
    release: async () => {
      // F7: the hold is over — the held cohort is delivered AND every later
      // successful read is served, exactly as the open edge would.
      holding = false
      const resolvers = held.splice(0)
      await act(async () => {
        resolvers.forEach((resolve) => resolve())
        await new Promise((resolve) => setTimeout(resolve, 0))
      })
    },
  }
}
type FreshReadControl = ReturnType<typeof freshReadControl>

/**
 * Settles one real macrotask inside act: a client-only repaint (if a wrong
 * fix makes one) has its chance to show before the held-response check.
 */
async function settle(): Promise<void> {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 200)) })
}

/** #2166: a NEW read of the permissions edge must be requested after the installed outcome. */
async function waitForFreshReadRequested(control: FreshReadControl): Promise<void> {
  await waitFor(() => {
    expect(
      control.requestedCount(),
      '#2166: after the installed outcome a NEW GET /security/permissions must be requested — a fix that only repaints the row from client-side state never requests one',
    ).toBeGreaterThanOrEqual(1)
  }, { timeout: 4000 })
}

/**
 * Drives the catalog install to the installed outcome with the fresh-read
 * control armed. The moment the install status answers installed, the
 * server's permission state gains the new skill at `policy` AND every later
 * permissions GET is held — a successful response the test has not delivered
 * yet; the mount-time read before the install answered without the new skill.
 *
 * Round 3 (checker F4): the control is exposed to the caller BEFORE the test
 * waits for anything that may depend on the held response. The helper waits
 * only for the post-install GET to be REQUESTED at the transport edge — never
 * for the Tools group or the new row, which a correct implementation may
 * publish only AFTER the delivered response (read-first-then-invalidate-
 * skills). Refetching skills in parallel with the read must work too.
 */
async function installPomoWithFreshReadHeld(policy: 'ask' | 'deny'): Promise<{
  control: FreshReadControl
  boundaryGets: number
  user: ReturnType<typeof userEvent.setup>
}> {
  const control = freshReadControl()
  vi.stubGlobal('fetch', control.fetch)
  let installed = false
  let boundaryGets = -1
  vi.mocked(api.fetchSkills).mockImplementation(async () => (installed ? [INSTALLED_POMO] : []))
  vi.mocked(api.fetchSkillInstallStatus).mockImplementation(async () => {
    if (!installed) {
      installed = true
      const net = permissions()
      net.stored = { ...net.stored, skill_policies: { pomoclaw: policy } }
      control.hold()
      boundaryGets = permissions().seen.filter(isPermissionsGet).length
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

  // #2166: a NEW read of the permissions edge must be requested after the
  // installed outcome — a fix that only repaints the row from client-side
  // state never requests one and fails here. NOTHING else is awaited before
  // the control is back in the caller's hands: in particular not the new
  // row (checker F4 — a read-first fix renders it only after the delivered
  // response below).
  await waitForFreshReadRequested(control)
  return { control, boundaryGets, user }
}

/**
 * Round 3 (checker F4): while the fresh read is held unanswered, the new row
 * must not claim the new permission from client-side state — IF the row is
 * already rendered. The row's existence is NOT required: a correct
 * read-first fix publishes it only after the delivered response. The skills
 * list may have refetched in parallel with the read, so the row CAN be
 * there; its category group is collapsed until opened, and opening it is
 * the step a person takes to look at the new row (no reload, same mounted
 * page) — so the group is opened whenever it exists.
 */
async function expectNoPermissionClaimedWhileFreshReadHeld(
  user: ReturnType<typeof userEvent.setup>,
): Promise<void> {
  await settle()
  const toolsGroup = await screen.findByRole('button', { name: /^tools/i }, { timeout: 1500 }).catch(() => null)
  if (toolsGroup) await user.click(toolsGroup)
  const row = screen.queryByTestId('skill-row-pomoclaw')
  if (!row) return
  expect(
    within(row).getByRole('button', { name: /^ask$/i }),
    '#2166: while the fresh GET /security/permissions is held unanswered the row must not claim Ask from client-side state — the pressed state may only come from the delivered fresh response',
  ).not.toHaveAttribute('aria-pressed', 'true')
  expect(
    within(row).getByRole('button', { name: /^deny$/i }),
    '#2166: while the fresh GET is held unanswered the row must not claim any permission for the new skill',
  ).not.toHaveAttribute('aria-pressed', 'true')
}

/**
 * Finds the new row AFTER the delivered response, opening its collapsed
 * category group if it is not open yet (the step a person takes to look at
 * the new row; no reload, same mounted page). In the parallel order the row
 * is already rendered — and its group already opened by the held check; in
 * the read-first order the group appears only once the skills refetch that
 * follows the delivered response has run.
 */
async function findInstalledPomoRow(user: ReturnType<typeof userEvent.setup>): Promise<HTMLElement> {
  const already = screen.queryByTestId('skill-row-pomoclaw')
  if (already) return already
  await user.click(await screen.findByRole('button', { name: /^tools/i }, { timeout: 4000 }))
  return await screen.findByTestId('skill-row-pomoclaw', {}, { timeout: 4000 })
}

describe('#2166 — right after an install the new row shows Ask pressed without a reload', () => {
  it('presses Ask on the new row from a fresh GET /security/permissions after the install completes', async () => {
    const { control, boundaryGets, user } = await installPomoWithFreshReadHeld('ask')

    // The fresh read is held: a successful response exists on the edge but
    // the test has not delivered it. While it is held a RENDERED row must
    // not claim the new permission — a fix that paints the row locally, with
    // or without firing a request whose answer it then ignores, fails here.
    // (A read-first fix has no row yet: its row may only come with the
    // delivered response — checker F4.)
    await expectNoPermissionClaimedWhileFreshReadHeld(user)

    // Deliver the fresh response: the row follows it — Ask pressed, without
    // a reload.
    await control.release()
    const row = await findInstalledPomoRow(user)
    await waitFor(() => {
      expect(
        within(row).getByRole('button', { name: /^ask$/i }),
        '#2166: right after the install the new row shows Ask pressed (aria-pressed="true") without a reload',
      ).toHaveAttribute('aria-pressed', 'true')
    }, { timeout: 4000 })

    // The fresh GET was not only requested, it was SERVED: the network
    // helper answered it after the install. Round-1 oracle, kept: the
    // mount-time read alone is not enough.
    const gets = permissions().seen.filter(isPermissionsGet)
    expect(
      gets.length,
      '#2166: the fresh read must be served by the network helper after the install — the mount-time read alone is not enough',
    ).toBeGreaterThanOrEqual(boundaryGets + 1)
    expect(
      gets.length,
      '#2166: the fresh Ask state must come from a re-read of GET /security/permissions served by the network helper (the mount-time read alone is not enough)',
    ).toBeGreaterThan(1)
  })

  it('uses the delivered response: when the fresh read says Deny the row selects Deny, not Ask', async () => {
    const { control, boundaryGets, user } = await installPomoWithFreshReadHeld('deny')

    await expectNoPermissionClaimedWhileFreshReadHeld(user)

    // Deliver the fresh response, which says Deny for the new skill: the row
    // must follow the DELIVERED state — Deny selected, Ask NOT selected. A
    // fix that repaints Ask from client-side knowledge, or fires the read and
    // ignores its answer, fails here.
    await control.release()
    const row = await findInstalledPomoRow(user)
    await waitFor(() => {
      expect(
        within(row).getByRole('button', { name: /^deny$/i }),
        '#2166: the row follows the delivered fresh response — Deny selected when the fresh read says Deny',
      ).toHaveAttribute('aria-pressed', 'true')
    }, { timeout: 4000 })
    expect(
      within(row).getByRole('button', { name: /^ask$/i }),
      '#2166: Ask is NOT selected when the delivered fresh response says Deny — a client-only repaint of Ask fails here',
    ).not.toHaveAttribute('aria-pressed', 'true')

    const gets = permissions().seen.filter(isPermissionsGet)
    expect(
      gets.length,
      '#2166: the fresh read must be served by the network helper after the install — the mount-time read alone is not enough',
    ).toBeGreaterThanOrEqual(boundaryGets + 1)
  })

  it('oracle self-check (checker F7): the held read is served on release and later reads are not stranded', async () => {
    // The wrapper's release lifecycle, at the transport edge, with the real
    // permissions fixture behind it: while held the GET is counted and NOT
    // served; release() delivers the successful response; and a later
    // successful read flows through WITHOUT a second release — a valid
    // implementation that needs a sequential follow-up read is never
    // starved by the wrapper itself.
    const control = freshReadControl()
    vi.stubGlobal('fetch', control.fetch)
    try {
      control.hold()
      const held = control.fetch('/api/v1/security/permissions')
      expect(
        control.requestedCount(),
        '#2166: the held GET is counted at the transport edge',
      ).toBe(1)
      expect(
        permissions().seen.filter(isPermissionsGet),
        '#2166: a held GET is NOT served before release',
      ).toHaveLength(0)
      await control.release()
      const answered = await held
      expect(
        answered.status,
        '#2166: release() delivers the held successful response',
      ).toBe(200)
      expect(permissions().seen.filter(isPermissionsGet)).toHaveLength(1)
      const followup = await control.fetch('/api/v1/security/permissions')
      expect(
        followup.status,
        '#2166: after release() a later successful read is served WITHOUT a second release (checker F7)',
      ).toBe(200)
      expect(permissions().seen.filter(isPermissionsGet)).toHaveLength(2)
    } finally {
      vi.unstubAllGlobals()
    }
  })
})
