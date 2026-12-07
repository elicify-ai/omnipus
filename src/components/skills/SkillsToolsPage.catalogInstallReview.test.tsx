// SkillsToolsPage.catalogInstallReview.test.tsx — RED for UAT-2 row ST-16,
// catalog leg (tester REPORT-2.md ST-16 FAIL part + F-top3; validator
// REPORT-2.md STEP 2: ST-16 CONFIRMED FAIL — "Spec US-7 AS4/AS5 + FR-042/S-55
// require a required, preselected category and a review at Ask"; PM+CA
// decision 2026-12-05-night-2051-sort-fix-before-landing.md).
//
// Oracle (spec, never the implementation):
// - FR-042: "Every install (catalog and file) MUST pass a review of the
//   staged files (C-13) showing name, version, verified or not, the trust
//   value, and a required Category; metadata.category MUST preselect when it
//   is a valid value; Install MUST publish exactly the reviewed revision."
// - S-55: with no category chosen, Install shows "Choose a category." and
//   nothing is installed.
// - S-56: a valid suggested category is preselected in the review.
// - FR-068: installs stage without publishing and publish exactly the
//   reviewed revision — the direct install endpoint is never the catalog
//   path's answer.
// - Hands-on being pinned: ST16-09 (false toast `Skill "pomoclaw" is already
//   installed` under trust Ask — the server had answered 409 "Review needed:
//   ...", which the client mislabels) and ST16-12 (under trust Allow the
//   skill lands in UNCATEGORISED with no review and no category prompt).
//
// Harness: the SkillsToolsPage harness (api module double, like
// SkillsToolsPage.focus.test.tsx); the permissions edge is the shared
// fetch-level double with skill_trust 'ask' (C-3).
//
// RED on d01796612: the catalog install calls installSkillBySlug directly
// (no review), the review never opens, and the false "already installed"
// toast fires for a skill that is not installed.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within, waitFor, cleanup } from '@testing-library/react'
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
  }
})
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})
// Selector-aware: the real useUiStore applies its selector to the store state
// (zustand). The previous mock returned { addToast } for every call, so a
// component selecting (s) => s.addToast — useSkillInstall, SkillRowActions,
// SkillCopyDialog, useExternalServices — received the STATE OBJECT and its
// addToast(...) threw "addToast is not a function" (seen as an unhandled
// rejection the first time the install success path ran). Callers without a
// selector (SkillBrowser.tsx's useUiStore()) keep getting the state object.
// The mock replaces no other store field.
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (state: { addToast: typeof addToast }) => unknown) =>
    selector ? selector({ addToast }) : { addToast },
}))

import * as api from '@/lib/api'
import { ApiError } from '@/lib/api'
import type { SkillSearchResult } from '@/lib/api'

// The review shape is the stage endpoint's own response type (FR-042 C-13
// staging) — derived, so the fixture cannot drift from the wire type.
type SkillInstallReview = Awaited<ReturnType<typeof api.stageSkillInstallReview>>
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

// Trust Ask — the C-3 value the tester's failing session ran under.
useSkillPermissionNetwork(() => ({
  policies: {},
  skill_policies: { pomoclaw: 'ask' },
  visibility: {},
  skill_visibility: {},
  skill_trust: 'ask',
}))

// The catalog hit: PomoClaw is NOT installed (fetchSkills → []).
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
    // Fixture values for the staged-review wire fields no pin reads (the
    // review pins are name/version/revision/verification/category).
    has_local_changes_to_replace: false,
    expires_at: '2026-12-06T00:00:00Z',
  }
}

// The replacement review (finding 1a): the review itself says the install
// would replace an installed skill whose folder has local changes
// (SkillInstallReview.replaces_existing / has_local_changes_to_replace).
function replacedReviewFixture(suggested: SkillInstallReview['suggested_category']): SkillInstallReview {
  return {
    ...reviewFixture(suggested),
    replaces_existing: true,
    has_local_changes_to_replace: true,
  }
}

// The installed PomoClaw whose folder has local changes (Skill C-1 fields),
// with the revision the replacement must carry (SkillInstallRequest.yaml:
// "Replacing an installed skill requires its revision").
const INSTALLED_REVISION = 'a'.repeat(64)
const INSTALLED_POMO_WITH_LOCAL_CHANGES = {
  id: 'pomoclaw',
  name: 'pomoclaw',
  version: '1.9.0',
  status: 'active' as const,
  verified: false,
  revision: INSTALLED_REVISION,
  has_local_changes: true,
  category: 'tools' as const,
  trust_approved: false,
}

// The reserved-name catalog hit (finding 1b): `plan` is a built-in skill's
// name, so the publish is refused with BUILTIN_NAME_RESERVED.
const PLAN: SkillSearchResult = {
  slug: 'plan',
  display_name: 'Plan',
  summary: 'Name-collision fixture.',
  version: '2.0.0',
  score: 0.9,
  registry_name: 'clawhub',
  owner_handle: 'acme',
}

function planReviewFixture(suggested: SkillInstallReview['suggested_category']): SkillInstallReview {
  return {
    ...reviewFixture(suggested),
    review_id: 'rvw-plan-1',
    name: 'plan',
    version: '2.0.0',
  }
}

// The exact refusal sentence is the spec's wording (skills-spec r15 §5.10,
// designs-20261029/skills-spec-r15.md:431), with the fixture slug — not a
// value read off the implementation.
const RESERVED_SENTENCE = "'plan' is the name of a built-in skill and cannot be used for another skill. Choose a different name."

// The exact success toast is the spec's own wording (skills-tools-redesign
// spec, UI states table, Install review row, line 1008): "Installed <name>.
// It is set to Ask: an agent needs your yes to use it unless Auto-approve is
// on. No agent is granted it yet; grant it on an agent's Skills tab." —
// written here from that line with <name> = the fixture slug, not read off
// the implementation.
const INSTALLED_TOAST_TEXT = "Installed pomoclaw. It is set to Ask: an agent needs your yes to use it unless Auto-approve is on. No agent is granted it yet; grant it on an agent's Skills tab."

// The pre-fix server's own answer to a direct POST /skills/install for an
// unverified skill at trust Ask (pkg/gateway/rest_skills_install_trust.go::
// installTrustAskText) — correct C-3 behaviour the client must surface, not
// reinterpret as "already installed".
const SERVER_REVIEW_NEEDED = 'Review needed: this skill is unverified, and unverified skills are set to Ask. Review it in Skills & Tools first.'

function toastTexts(): string[] {
  return addToast.mock.calls.map((call) => {
    const first = call[0] as { message?: unknown } | string | undefined
    return typeof first === 'string' ? first : String(first?.message ?? '')
  })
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
  // The catalog path under the fix: the C-13 stage returns the review with
  // the registry's suggested category (S-56).
  vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture('research'))
  vi.mocked(api.installReviewedSkill).mockResolvedValue(undefined)
  vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
    review_id: 'rvw-pomoclaw-1', state: 'staged', revision: REVIEW_REVISION,
  } as never)
  vi.mocked(api.discardSkillInstallReview).mockResolvedValue(undefined)
  // The direct endpoint answers exactly as the pre-fix server does at trust
  // Ask; the catalog flow must never lean on it (FR-042/FR-068).
  vi.mocked(api.installSkillBySlug).mockRejectedValue(
    new ApiError(409, SERVER_REVIEW_NEEDED, { body: JSON.stringify({ error: SERVER_REVIEW_NEEDED }) }),
  )
})

async function installFromCatalog(slug = 'pomoclaw', display = 'PomoClaw', client?: QueryClient) {
  render(
    <QueryClientProvider client={client ?? new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}>
      <SkillsToolsPage />
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: /New skill/ }))
  await user.click(screen.getByRole('menuitem', { name: 'Browse the catalog' }))
  await user.type(await screen.findByTestId('skill-search-input'), slug)
  await screen.findByText(display)
  await user.click(screen.getByTestId(`skill-install-${slug}`))
  return user
}

describe('ST-16 — a catalog install of a not-installed skill', () => {
  it('never answers "already installed" (row ST-16; ST16-09)', async () => {
    await installFromCatalog()
    // Settle whatever answer the flow produces before reading the toasts.
    await waitFor(() => {
      expect(
        vi.mocked(api.installSkillBySlug).mock.calls.length + vi.mocked(api.stageSkillInstallReview).mock.calls.length,
      ).toBeGreaterThan(0)
    }, { timeout: 4000 })
    const texts = toastTexts()
    expect(
      texts.join('\n'),
      `row ST-16 / ST16-09: PomoClaw is not installed — no answer may claim it is "already installed"; toasts were: ${JSON.stringify(texts)}`,
    ).not.toContain('already installed')
  })

  it('shows the install review with a required, preselected category before it completes (FR-042, S-56; US-7 AS4/AS5)', async () => {
    await installFromCatalog()
    const review = await screen.findByLabelText('Review pomoclaw')
    expect(
      api.installSkillBySlug,
      'FR-042/FR-068: the catalog install must pass the C-13 review — the direct install endpoint is not the catalog path',
    ).not.toHaveBeenCalled()
    expect(vi.mocked(api.stageSkillInstallReview)).toHaveBeenCalled()
    // S-56/FR-042: the registry's suggested category is preselected.
    const category = within(review).getByLabelText('Category')
    expect(within(category).getByText('Research'), 'S-56: the suggested category is preselected').toBeInTheDocument()
    // The reviewed install completes with exactly that category — and with
    // the EXACT contract body: every key the request may carry is pinned, so
    // no extra key (above all replace_local_changes) can slip through on a
    // flag-false review. Oracle (contract + ruling, never the code):
    // contracts/components/schemas/SkillInstallRequest.yaml — oneOf requires
    // exactly one of slug/upload_id; review_id ties the publish to the
    // staged review; category required; version optional; revision only
    // "when replacing"; replace_local_changes "Required true to replace an
    // installed skill whose has_local_changes is true. Absent means false."
    // This review is not a replacement (replaces_existing false → no
    // revision) and has_local_changes_to_replace is false → the body is
    // exactly {slug, review_id, category}. SkillInstallReview.yaml:83-86
    // ("installing needs replace_local_changes"), openapi.yaml:8636-8638
    // (409 LOCAL_CHANGES_CONFIRMATION_REQUIRED) and ruling 03:28Z line 29
    // (the flag goes only with the true flag) name the guard an always-true
    // flag would skip.
    within(review).getByRole('button', { name: 'Install skill' }).click()
    await waitFor(() => {
      // #2051 CA ruling 2026-12-06 08:57Z, Ruling 1 + SkillInstallRequest.yaml
      // owner_handle: the picked row's publisher (POMO.owner_handle 'acme')
      // goes with Install whenever the row has one.
      expect(api.installReviewedSkill).toHaveBeenCalledWith({
        slug: 'pomoclaw',
        owner_handle: 'acme',
        review_id: 'rvw-pomoclaw-1',
        category: 'research',
      })
    }, { timeout: 4000 })
  })

  it('without a valid category nothing installs and the review says so (S-55)', async () => {
    vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture(null))
    await installFromCatalog()
    const review = await screen.findByLabelText(
      'Review pomoclaw',
      {},
      { timeout: 4000 },
    )
    within(review).getByRole('button', { name: 'Install skill' }).click()
    expect(
      await screen.findByText('Choose a category.'),
      'S-55: no category chosen → "Choose a category.", nothing installed',
    ).toBeInTheDocument()
    expect(api.installReviewedSkill).not.toHaveBeenCalled()
  })

  // CHECK gap (CHECK-REPORT-23d492e24 finding 1a): the exact publish body
  // for a replacement of an installed skill with local changes. Oracle
  // (contract, never the code): contracts/components/schemas/
  // SkillInstallRequest.yaml — replace_local_changes: "Required true to
  // replace an installed skill whose has_local_changes is true. Absent
  // means false."; revision: "Replacing an installed skill requires its
  // revision"; oneOf requires slug; version optional (the catalog flow
  // stages by slug, so it is legitimately absent); SkillInstallReview.yaml
  // :85 — has_local_changes_to_replace: "installing needs
  // replace_local_changes"; contracts/openapi.yaml /skills/install 409 —
  // LOCAL_CHANGES_CONFIRMATION_REQUIRED: "the installed skill has local
  // changes; resend with replace_local_changes: true". The exact equality
  // (every contract field, nothing extra — additionalProperties: false).
  it('publishes a replacement of a local-changes skill with the exact contract body, replace_local_changes:true (C-13)', async () => {
    vi.mocked(api.fetchSkills).mockResolvedValue([INSTALLED_POMO_WITH_LOCAL_CHANGES])
    vi.mocked(api.stageSkillInstallReview).mockResolvedValue(replacedReviewFixture('research'))
    await installFromCatalog()
    const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    within(review).getByRole('button', { name: 'Install skill' }).click()
    await waitFor(() => {
      // #2051 Ruling 1: the picked row's publisher (POMO.owner_handle 'acme').
      expect(api.installReviewedSkill).toHaveBeenCalledWith({
        slug: 'pomoclaw',
        owner_handle: 'acme',
        review_id: 'rvw-pomoclaw-1',
        category: 'research',
        revision: INSTALLED_REVISION,
        replace_local_changes: true,
      })
    }, { timeout: 4000 })
  })

  // CHECK gap (CHECK-REPORT-23d492e24 finding 1b): the reserved-name
  // refusal keeps its exact server text on the review. Oracle (spec, never
  // the code): skills-spec r15 §5.10 (designs-20261029/skills-spec-r15.md
  // :431) — BUILTIN_NAME_RESERVED refuses with exactly "'<slug>' is the
  // name of a built-in skill and cannot be used for another skill. Choose
  // a different name."; contracts/openapi.yaml /skills/install 409 names
  // the code. The generic "changed after review" text must NOT appear.
  it('shows the exact reserved-name refusal text on the review (r15 §5.10)', async () => {
    vi.mocked(api.searchSkills).mockResolvedValue([PLAN])
    vi.mocked(api.stageSkillInstallReview).mockResolvedValue(planReviewFixture('research'))
    vi.mocked(api.installReviewedSkill).mockRejectedValue(
      new ApiError(409, RESERVED_SENTENCE, { body: JSON.stringify({ code: 'BUILTIN_NAME_RESERVED', error: RESERVED_SENTENCE }) }),
    )
    await installFromCatalog('plan', 'Plan')
    const review = await screen.findByLabelText('Review plan', {}, { timeout: 4000 })
    within(review).getByRole('button', { name: 'Install skill' }).click()
    expect(
      await screen.findByText(`Not installed: ${RESERVED_SENTENCE}`, { exact: true }),
      "r15 §5.10: the reserved-name refusal shows the server's exact text on the review",
    ).toBeInTheDocument()
    expect(
      screen.queryByText(/changed after review/i),
      'the reserved-name refusal must not be mislabelled as a changed-after-review conflict',
    ).not.toBeInTheDocument()
  })

  // CA ruling addendum 03:28Z 6 Dec (omnipus-coordination/decisions/
  // 2026-12-05-night-2051-sort-fix-before-landing.md, line 29): when
  // review.has_local_changes_to_replace is true, the review screen shows ONE
  // line that the local changes to <name> will be replaced, and Install
  // sends replace_local_changes: true — the review is the confirmation. The
  // other oracle is the contract: contracts/components/schemas/
  // SkillInstallReview.yaml has_local_changes_to_replace ("True when the
  // installed skill this would replace has local changes (installing needs
  // replace_local_changes)"). Pinned here: the line's presence ONLY under
  // the true flag, EXACTLY ONE such line (the ruling says "one line"), the
  // skill name in it, and the ruling's meaning words
  // ("local changes", "replace"). The exact sentence is Team B's house
  // voice (the ruling explicitly leaves the wording to Team B), NOT a spec
  // text — so it is deliberately NOT pinned byte-exact.
  it('shows one line naming the local changes it will replace, only when it replaces local changes (ruling 03:28Z; C-13)', async () => {
    // Leg 1 (ruling: the line exists when the flag is true) — the replacement
    // review of installed PomoClaw (has_local_changes_to_replace: true).
    vi.mocked(api.fetchSkills).mockResolvedValue([INSTALLED_POMO_WITH_LOCAL_CHANGES])
    vi.mocked(api.stageSkillInstallReview).mockResolvedValue(replacedReviewFixture('research'))
    await installFromCatalog()
    const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    const candidates = within(review).queryAllByText(/local changes/i)
    // A "line" is the innermost matching element: one no child of which
    // matches again (the review container also matches /local changes/i,
    // because the line's text is part of its textContent — the container is
    // not a line). The ruling says ONE line; a second rendered line fails
    // this count.
    const lines = candidates.filter(
      (el) => !Array.from(el.children).some((child) => /local changes/i.test(child.textContent ?? '')),
    )
    expect(
      lines,
      'ruling 03:28Z: exactly ONE line names the local changes being replaced',
    ).toHaveLength(1)
    const line = lines[0]
    expect(
      line?.textContent,
      'ruling 03:28Z: when has_local_changes_to_replace is true the review shows one line naming the skill and saying its local changes are replaced',
    ).toMatch(/pomoclaw/)
    expect(
      line?.textContent,
      'ruling 03:28Z: the line says the local changes are replaced',
    ).toMatch(/replace/i)

    // Leg 2 (ruling: the line exists ONLY when the flag is true) — the plain
    // review (has_local_changes_to_replace: false) shows no such line.
    cleanup()
    vi.mocked(api.stageSkillInstallReview).mockResolvedValue(reviewFixture('research'))
    await installFromCatalog()
    const plainReview = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    expect(
      within(plainReview).queryByText(/local changes/i),
      'ruling 03:28Z: the line exists only when has_local_changes_to_replace is true — the plain review shows no replacement line',
    ).not.toBeInTheDocument()
  })

  // R5-audit gaps A1+A2 (final-f6569a3bc AUDIT, O2): a catalog install that
  // completes through the review invalidates the skills query and shows the
  // spec's success toast. The old SkillBrowser direct-install pins
  // (41f0fb127, SkillBrowser.test.tsx:211-215) had no successor after FR-042
  // moved the catalog path behind the review. Oracle: spec :1008 (Install
  // review row — the success toast's exact sentence) + FR-042 (:3143, the
  // review completes the install); invalidateQueries({queryKey:['skills']})
  // old pin shape kept exactly (41f0fb127 :211-213).
  it('after the review completes, the skills query is invalidated and the spec success toast shows (audit A1+A2; FR-042/C-13)', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    const invalidateSpy = vi.spyOn(client, 'invalidateQueries')
    // The status poll must answer installed with the reviewed revision, so
    // the install completes (C-13) and the success path runs. Full
    // SkillInstallReviewStatus wire shape (no cast): revision is the reviewed
    // content revision; installed_revision is set only when installed.
    vi.mocked(api.fetchSkillInstallStatus).mockResolvedValue({
      review_id: 'rvw-pomoclaw-1', state: 'installed', revision: REVIEW_REVISION,
      installed_revision: REVIEW_REVISION, replaced_revision: null,
    })
    await installFromCatalog('pomoclaw', 'PomoClaw', client)
    const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    within(review).getByRole('button', { name: 'Install skill' }).click()
    // A2: the skills query is invalidated (old pin shape, 41f0fb127 :211-213).
    await waitFor(() => {
      expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['skills'] })
    }, { timeout: 4000 })
    // A1: the success toast carries the spec's exact text and success
    // variant (spec :1008; old pin 41f0fb127 :214-215 pinned only
    // variant success — the exact sentence is the stronger successor).
    await waitFor(() => {
      expect(addToast).toHaveBeenCalledWith({ message: INSTALLED_TOAST_TEXT, variant: 'success' })
    }, { timeout: 4000 })
  })

  // R5-audit gap A3 (final-f6569a3bc AUDIT, O3): Cancel on the install
  // review discards the staged copy and never publishes. The old pin
  // (41f0fb127, SkillBrowser.local-changes.test.tsx:99-105: Cancel closes
  // the question, no install request) had no successor on the review path.
  // Oracle: spec :1008 ("Cancel usable, discards") + FR-042/C-13 (:3143,
  // nothing installs without the review); SkillInstallReview.yaml
  // review_id names what is discarded.
  it('Cancel on the review discards the staged review with its id and never publishes (audit A3; C-13)', async () => {
    await installFromCatalog()
    const review = await screen.findByLabelText('Review pomoclaw', {}, { timeout: 4000 })
    within(review).getByRole('button', { name: 'Cancel' }).click()
    // The staged copy is discarded by its review id (C-13).
    expect(vi.mocked(api.discardSkillInstallReview)).toHaveBeenCalledWith('rvw-pomoclaw-1')
    // Cancel never publishes.
    expect(api.installReviewedSkill, 'Cancel on the review never publishes').not.toHaveBeenCalled()
    // The review closes with the spec's nothing-installed notice.
    expect(await screen.findByText('Nothing was installed.')).toBeInTheDocument()
    expect(
      screen.queryByLabelText('Review pomoclaw'),
      'the review is closed after Cancel',
    ).not.toBeInTheDocument()
  })
})
