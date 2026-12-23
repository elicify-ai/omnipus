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
// Round 4 (checker F8/F9, checker-red-tests-report-v3.md): the held check no
// longer swallows anything and never changes group state before it looks.
// F8: the round-3 blanket `.catch(() => null)` around the Tools-group lookup
// is gone — "the group may be absent" is expressed with optional queries
// (queryBy* returns null ONLY when nothing matches; a broken query or an
// ambiguous "Tools" accessible name still throws) plus a bounded, catching-
// nothing observation window for the post-install skills refetch. F9: the
// row is inspected BEFORE any group toggle, and the group is opened only
// when its real aria-expanded state says collapsed — the round-3 helper
// clicked the group whenever it existed, so an already-open group was
// CLOSED first, the row vanished, and an optimistic client-side claim
// escaped both preclaim assertions (the checker's surviving mutant). A row
// can only be rendered once the skills list has been re-requested (the row
// mounts inside its category group), so without a post-install refetch the
// absence is genuine and the read-first order still passes. Named controls
// pin the optimistic-claim rejection in BOTH group states (open and
// collapsed), the genuine-absence allowance, and the ambiguity failure.
//
// Round 5 (checker F12/F13/F14, checker-red-tests-report-v4.md): the held
// check no longer infers the page's state from the skills REQUEST counter.
// F12: a wrong fix can publish the installed row straight into the skills
// query cache — no extra fetchSkills call at all — and the round-4 gate
// "no extra request → return" skipped the collapsed-group inspection for
// exactly that shape, so an optimistic Ask claim behind a collapsed cached
// group passed all seven WP-3 cases (the exact v3 tests reject it). F13:
// the round-4 helper AWAITED the Tools group (4,000 ms) before it allowed
// the held response to be released whenever a skills request had fired —
// but a correct fix may request the skills metadata early and publish its
// rows only AFTER the delivered response, so the group cannot exist while
// held and the compulsory wait deadlocked a valid implementation (the
// exact v3 tests accepted it). The group's existence is now judged by the
// REAL UI only: any mounted row is inspected first; a group that really
// exists and is collapsed is opened (a real click — an open group is never
// closed) and any resulting row inspected, with or without a request;
// genuine UI absence resolves, regardless of request counts. F14: the
// compulsory pre-release group wait is REMOVED — the only bounded
// pre-release observation left is the round-3/4 1,500 ms window, and no
// timeout was enlarged to chase green.
//
// First red run: /workspace/logs/1963/red-wp3-v1.log.
// Round-2 red run: /workspace/logs/1963/test-author-r2-red-wp3-wp4.log.
// Round-3 red run: /workspace/logs/1963/test-author-r3-red-wp3-wp4.log.
// Round-4 red run (release, intended failures only):
// /workspace/logs/1963/test-author-r4-release-baseline-v1.log.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within, waitFor, act } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useState, type ComponentType } from 'react'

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

import { Button } from '@/components/ui/button'
import { DisclosureRow } from '@/components/ui/disclosure-row'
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
 * The two preclaim assertions for one rendered row (round 4, checker F9):
 * while the fresh response is held unanswered, a RENDERED row must not
 * claim Ask or Deny from client-side state. Shared by both inspection
 * paths of the held check below.
 */
function expectRowClaimsNoPermission(row: HTMLElement): void {
  expect(
    within(row).getByRole('button', { name: /^ask$/i }),
    '#2166: while the fresh GET /security/permissions is held unanswered the row must not claim Ask from client-side state — the pressed state may only come from the delivered fresh response',
  ).not.toHaveAttribute('aria-pressed', 'true')
  expect(
    within(row).getByRole('button', { name: /^deny$/i }),
    '#2166: while the fresh GET is held unanswered the row must not claim any permission for the new skill',
  ).not.toHaveAttribute('aria-pressed', 'true')
  expect(
    within(row).getByRole('button', { name: /^allow$/i }),
    '#2166: while the fresh GET is held unanswered the row must not claim Allow for the new skill',
  ).not.toHaveAttribute('aria-pressed', 'true')
}

/**
 * Round 3 (checker F4), rewritten round 4 (checker F8/F9), rewritten
 * round 5 (checker F12/F13/F14): while the fresh read is held unanswered,
 * a RENDERED new row must not claim the new permission from client-side
 * state. The row's existence is NOT required — a correct fix may publish
 * it only after the delivered response — so genuine absence is accepted.
 *
 * What round 5 changed:
 *  - F12: whether an existing collapsed group gets inspected is judged by
 *    the REAL UI, never by the fetchSkills request counter. A wrong fix can
 *    publish the installed row straight into the skills query cache (no
 *    extra skills request at all); the round-4 gate "no extra request →
 *    return" skipped the inspection for exactly that shape and let an
 *    optimistic claim behind a collapsed cached group pass.
 *  - F13: NO compulsory pre-release wait remains. The round-4 helper
 *    awaited the Tools group for 4,000 ms before it allowed the response
 *    to be released whenever a skills request had fired — but a correct
 *    fix may request the metadata early and publish its rows only AFTER
 *    the delivered response, so the group cannot exist while held and the
 *    wait deadlocked the release. Group presence is optional now:
 *    queryByRole returns null ONLY for true absence, and an ambiguous
 *    "Tools" accessible name still throws.
 *  - F14: the compulsory pre-release role wait is gone, not enlarged. The
 *    only bounded pre-release observation left is the round-3/4 1,500 ms
 *    window below — the prior bound, unchanged.
 * Carried from round 4:
 *  - F8: nothing is caught. Absence is expressed with optional queries
 *    (queryBy* returns null ONLY when nothing matches); a broken query or
 *    an ambiguous "Tools" accessible name still throws.
 *  - F9: a mounted row is inspected BEFORE any group toggle, and the
 *    group is opened only when its real aria-expanded state says
 *    collapsed — an already-open group is never closed (closing it
 *    unmounts the row and would hide exactly the optimistic claim this
 *    check exists to reject).
 */
async function expectNoPermissionClaimedWhileFreshReadHeld(
  user: ReturnType<typeof userEvent.setup>,
): Promise<void> {
  await settle()

  // F9: state-preserving inspection FIRST — an already-open group is never
  // closed by this helper, because closing it unmounts the row and would
  // hide exactly the optimistic claim this check exists to reject.
  const rendered = screen.queryByTestId('skill-row-pomoclaw')
  if (rendered) {
    expectRowClaimsNoPermission(rendered)
    return
  }

  /**
   * F12: a Tools group can exist while the response is held even WITHOUT
   * any skills request — the installed row's metadata may have been
   * published straight into the skills query cache. If a group REALLY
   * exists and is collapsed, open it (the step a person takes to look at
   * the new row; a real click on the real toggle) so the row it holds can
   * be inspected. Optional by construction: queryByRole returns null ONLY
   * when nothing matches — genuine absence still resolves — and an
   * ambiguous "Tools" accessible name still throws (F8). An open group is
   * never toggled (F9: only `aria-expanded="false"` is clicked).
   */
  const openExistingCollapsedGroup = async (): Promise<void> => {
    const group = screen.queryByRole('button', { name: /^tools/i })
    if (group && group.getAttribute('aria-expanded') === 'false') {
      await user.click(group)
    }
  }

  // Bounded, catching-nothing observation window (F14: the round-3/4
  // 1,500 ms bound, unchanged): while the response is held, a row can
  // still mount — a parallel fix refetches the skills list and publishes
  // it at once, a cached publication renders the group immediately. The
  // window polls for a MOUNTED row and opens any group that really exists
  // collapsed along the way; it never derives either from a request count
  // (F12) and never WAITS for the group itself (F13 — its presence stays
  // optional: when the window closes with nothing mounted and no group
  // exists, the read-first and early-request fixes have genuinely nothing
  // to show before the delivered response).
  const deadline = Date.now() + 1500
  let row = screen.queryByTestId('skill-row-pomoclaw')
  while (!row && Date.now() < deadline) {
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 50)) })
    await openExistingCollapsedGroup()
    row = screen.queryByTestId('skill-row-pomoclaw')
  }
  if (!row) {
    // The group may have appeared inside the last observation tick —
    // one final optional look before absence is accepted.
    await openExistingCollapsedGroup()
    row = screen.queryByTestId('skill-row-pomoclaw')
  }
  if (!row) return
  expectRowClaimsNoPermission(row)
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
    // (A read-first or early-request fix may have no row yet: its row may
    // only come with the delivered response — checker F4; the check looks
    // at the real UI, never at request counts — checker F12/F13.)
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

  // --- Round 4: named oracle controls for the held check (checker F8/F9) ---

  /**
   * A minimal category group rendered through the page's OWN primitives
   * (FE-C2, 23 Dec 2026: the fixture must not hand-build controls — the
   * design-system scanner's controls/raw-button lock counts every raw
   * <button>/document.createElement('button') as new debt, and this file
   * has no reviewed boundary). The group toggle is the real DisclosureRow
   * the page uses for its group headers (PermissionCatalog.tsx) and the
   * row's Ask/Deny controls are the catalogued Button, so the fixture
   * toggles exactly the way the real page does; RTL's render attaches the
   * container to the document (jsdom computes styles only in the
   * document). It mirrors the page's real group contract (PermissionCatalog
   * renders a group's rows only while the group is open; its DisclosureRow
   * toggle REALLY toggles): a collapsed group mounts its row only when the
   * toggle is clicked and flips aria-expanded to "true"; an OPEN group's
   * toggle really collapses — clicking it unmounts the row. A pressed Ask
   * stands for the optimistic client-side claim the held check must
   * reject. Because the open toggle is real, the open-group control also
   * pins that the helper never CLICKS it: a click-then-check regression
   * would close the group, unmount the row, and the control would fail.
   */
  function HeldCheckGroupFixture({ open }: { open: boolean }) {
    const [expanded, setExpanded] = useState(open)
    return (
      <section>
        <DisclosureRow expanded={expanded} expandable onExpandedChange={setExpanded}>
          <span>Tools</span>
        </DisclosureRow>
        {expanded && (
          <div data-testid="skill-row-pomoclaw">
            <Button type="button" aria-pressed="true">Ask</Button>
            <Button type="button" aria-pressed="false">Deny</Button>
          </div>
        )}
      </section>
    )
  }

  function heldCheckFixture(open: boolean): { group: HTMLElement; toggle: HTMLButtonElement } {
    // The holder is deliberately UNMANAGED plain DOM: the controls clean up
    // with `group.remove()`, and hand-removing a React-managed node makes
    // RTL's cleanup unmount throw jsdom NotFoundError ("The node to be
    // removed is not a child of this node") — probe
    // .scratch-fec2/probe-react-managed-removal.test.tsx (case A red, case C
    // green). RTL renders INTO the holder; cleanup only unmounts the tree.
    const group = document.createElement('div')
    document.body.append(group)
    render(<HeldCheckGroupFixture open={open} />, { container: group })
    // Scoped to THIS fixture's holder: the F8 ambiguous control renders two
    // fixtures at once, so a whole-screen query would be ambiguous by design.
    const toggle = within(group).getByRole('button', { name: /^tools/i }) as HTMLButtonElement
    return { group, toggle }
  }

  it('oracle control (checker F9, open group): a claim on a row in an ALREADY-OPEN Tools group fails the held check, and the group stays open', async () => {
    const { group, toggle } = heldCheckFixture(true)
    try {
      await expect(
        expectNoPermissionClaimedWhileFreshReadHeld(userEvent.setup()),
        '#2166 F9: an optimistic Ask claim on a row whose group is already open must FAIL the held check — the round-3 helper closed the group first, the row unmounted, and both preclaim assertions were skipped',
      ).rejects.toThrow(/must not claim Ask/)
      // State preservation: the helper looked at the row, it did not toggle.
      expect(
        toggle,
        '#2166 F9: the helper must never close an already-open group',
      ).toHaveAttribute('aria-expanded', 'true')
      expect(
        group.contains(screen.getByTestId('skill-row-pomoclaw')),
        '#2166 F9: the inspected row is still mounted after the failed check',
      ).toBe(true)
    } finally {
      group.remove()
    }
  })

  it('oracle control (checker F9/F12, collapsed group, no request): a claim is rejected after the helper opens the genuinely collapsed group', async () => {
    const { group, toggle } = heldCheckFixture(false)
    try {
      // This fixture involves NO skills request at all — under the round-4
      // helper the request-count gate ("no extra fetchSkills → return") was
      // the only thing standing between a wrong cached row and the
      // inspection; round 5 (checker F12) inspects the group that really
      // exists, request or not.
      await expect(
        expectNoPermissionClaimedWhileFreshReadHeld(userEvent.setup()),
        '#2166 F12: a collapsed Tools group that really exists is opened (the step a person takes to look at the new row) even with NO skills request — a cached row behind it must still FAIL the held check if it claims',
      ).rejects.toThrow(/must not claim Ask/)
      expect(
        toggle,
        '#2166 F9: the collapsed group was opened (aria-expanded flipped), never closed',
      ).toHaveAttribute('aria-expanded', 'true')
    } finally {
      group.remove()
    }
  })

  it('oracle control (checker F8): an ambiguous Tools query fails the held check instead of being swallowed', async () => {
    const first = heldCheckFixture(false)
    const second = heldCheckFixture(false)
    try {
      await expect(
        expectNoPermissionClaimedWhileFreshReadHeld(userEvent.setup()),
        '#2166 F8: two buttons answering to /^tools/i make the role query AMBIGUOUS — that error must propagate, not be demoted to "group absent" like the round-3 blanket .catch(() => null) did',
      ).rejects.toThrow(/Found multiple/)
    } finally {
      first.group.remove()
      second.group.remove()
    }
  })

  it('oracle control (checker F8, read-first): with no refetch and no group the held check accepts genuine absence', async () => {
    // Nothing rendered and no skills refetch: the observation window closes
    // with nothing to inspect — exactly the read-first shape, whose row may
    // only come with the delivered response. The check resolves because
    // there was nothing to look at, not because any error was caught:
    // there is no catch.
    await expect(
      expectNoPermissionClaimedWhileFreshReadHeld(userEvent.setup()),
      '#2166 F8: genuine absence (no refetch fired, nothing rendered) must resolve — the read-first order depends on it',
    ).resolves.toBeUndefined()
    expect(screen.queryByTestId('skill-row-pomoclaw')).toBeNull()
  })

  it('oracle control (checker F13): a fired skills request with nothing rendered creates NO compulsory pre-release group wait — absence still resolves', async () => {
    // The F13 shape: a correct fix may request the skills metadata early
    // and publish its rows only AFTER the delivered response. While the
    // response is held the page shows NO group yet, although a skills
    // request HAS fired (simulated here by one recorded call on the mocked
    // edge). The round-4 helper awaited the Tools group for 4,000 ms in
    // exactly this shape — "a request happened, so the group must come" —
    // and deadlocked the release of a valid implementation. The held check
    // must resolve on the real UI instead: no mounted row, no existing
    // group → nothing to inspect.
    await api.fetchSkills()
    expect(vi.mocked(api.fetchSkills).mock.calls.length, '#2166 F13 control setup: a skills request HAS been recorded').toBe(1)
    await expect(
      expectNoPermissionClaimedWhileFreshReadHeld(userEvent.setup()),
      '#2166 F13: a fired skills request is NOT authority for a compulsory pre-release Tools-group wait — absence (nothing rendered) must resolve so the held response can be released',
    ).resolves.toBeUndefined()
    expect(screen.queryByTestId('skill-row-pomoclaw')).toBeNull()
  })
})
