// SkillsToolsPage.states.test.tsx — order 30 (S-66, S-67, S-132; C-16, FR-050,
// FR-084). The page's loading, failure and empty states, driven through the
// imported page with the network edge doubled (CHECK round 1 finding 2: the
// earlier file held only a file-existence guard):
//   S-66: while the skills request is unanswered, "Loading skills…" and
//         skeleton rows show, the count reads "…", and search, filters and
//         badges are disabled;
//   S-67: a failing tools request shows the cause with Retry and no badge
//         is enabled;
//   empty catalogue control: no rows and no error — the page renders its
//         empty state rather than a failure;
//   S-132 (added in fix round 4, Part F, after spec amendment b27c64109):
//         the Omnipus tools load and the permissions do not — rows show their
//         GET /tools levels, read-only; "Permissions could not be loaded."
//         with Retry; after a successful Retry the badges work.
//
// S-131 (the Skills-tab notice "The upgrade has not finished for <n> agents",
// read from `PermissionSettings.upgrade_unfinished`) is RETIRED: the founder's
// rule of 2026-11-28 removes every trace of an upgrade (spec C-19 "Nothing is
// left behind", test 67 retired, test 30 rewritten). Its six notice cases, the
// helpers only they used and the `upgrade_unfinished` double were deleted in
// the Part U round; no replacement exists because nothing is shown any more.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { RegistryTool } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
// The pack's BLOCKED seam (support.tsx::requireModule convention): the
// missing module is a named, loud failure — the acceptance oracles are the
// interaction tests below.
import type { ComponentType } from 'react'

const pageModules = import.meta.glob<Record<string, unknown>>(['/src/components/skills/SkillsToolsPage.tsx'])
async function requireSkillsToolsPage(): Promise<ComponentType> {
  expect(
    Object.keys(pageModules),
    'BLOCKED: SkillsToolsPage is not implemented — required by skills-tools-redesign-spec S-66, S-67',
  ).toContain('/src/components/skills/SkillsToolsPage.tsx')
  const mod = (await pageModules['/src/components/skills/SkillsToolsPage.tsx']()) as Record<string, unknown>
  expect(typeof mod.SkillsToolsPage, 'BLOCKED: SkillsToolsPage public export').toBe('function')
  return mod.SkillsToolsPage as ComponentType
}

let SkillsToolsPage: ComponentType

beforeEach(async () => {
  SkillsToolsPage = await requireSkillsToolsPage()
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSkills: vi.fn(),
    fetchAgents: vi.fn(),
    fetchRegistryTools: vi.fn(),
    fetchBuiltinTools: vi.fn(),
    fetchProviders: vi.fn(),
    fetchSkillMarketplaceStatus: vi.fn(),
    searchSkills: vi.fn(),
    fetchMcpServers: vi.fn(),
  }
})
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})
vi.mock('@/store/ui', () => ({
  useUiStore: () => ({ addToast: vi.fn() }),
}))

import * as api from '@/lib/api'
import { expectPermissionPatches, useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

const permissions = useSkillPermissionNetwork(() => ({
  policies: {}, skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}))

function pageWrapper({ children }: { children: React.ReactNode }) {
  return (
    <QueryClientProvider
      client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}
    >
      {children}
    </QueryClientProvider>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.fetchAgents).mockResolvedValue([])
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([])
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([])
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchSkillMarketplaceStatus).mockResolvedValue({} as never)
  vi.mocked(api.searchSkills).mockResolvedValue([])
  vi.mocked(api.fetchMcpServers).mockResolvedValue([])
})

describe('SkillsToolsPage — states (order 30)', () => {
  it('S-66: while the skills request is pending, writing is disabled and the count reads "…"', () => {
    vi.mocked(api.fetchSkills).mockReturnValue(new Promise(() => {})) // never answers
    render(<SkillsToolsPage />, { wrapper: pageWrapper })

    expect(screen.getByText('Loading skills…')).toBeInTheDocument()
    expect(screen.getByText('…')).toBeInTheDocument() // the count placeholder
    // The catalogued SearchField renders type=search, whose role is searchbox
    // (CHECK round 4, candidate 13); the accessible name and the disabled
    // oracle (S-66: writing is disabled while the request is pending) are kept.
    expect(screen.getByRole('searchbox', { name: /search/i })).toBeDisabled()
    expect(screen.getByRole('button', { name: /permission filter/i })).toBeDisabled()
    // Skeleton rows: at least one loading placeholder is rendered.
    expect(screen.getAllByTestId(/skeleton/).length).toBeGreaterThan(0)
  })

  it('S-67: a failing tools request shows the cause with Retry and no badge is enabled', async () => {
    vi.mocked(api.fetchSkills).mockResolvedValue([])
    vi.mocked(api.fetchRegistryTools).mockRejectedValue(new ApiError(0, 'Omnipus did not respond'))
    render(<SkillsToolsPage />, { wrapper: pageWrapper })

    expect(await screen.findByText('Omnipus did not respond')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
    // No badge is enabled anywhere (no writable rows without data). The row badges are toggle buttons and the three
    // choices of the trust block are radios (spec "Accessibility and Keyboard"), so both roles are looked at.
    for (const badge of [
      ...screen.queryAllByRole('button', { name: /^(allow|ask|deny)$/i }),
      ...screen.queryAllByRole('radio', { name: /^(allow|ask|deny)$/i }),
    ]) {
      expect(badge).toBeDisabled()
    }
  })

  it('empty control: an empty catalogue renders no rows and no error', async () => {
    vi.mocked(api.fetchSkills).mockResolvedValue([])
    render(<SkillsToolsPage />, { wrapper: pageWrapper })

    await screen.findByRole('tab', { name: /^skills/i })
    expect(screen.queryByTestId(/tool-row-/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /retry/i })).not.toBeInTheDocument()
  })
})

// ---------------------------------------------------------------------------
// S-132 — added in Skills & Tools fix round 4, Part F, for the spec amendment
// of 2026-11-25 (commit b27c64109, ruling spec-gaps-1 on gap (b)). Expected
// values are the spec's own sentences and the D-set's literals; none was read
// from the page. They cannot pass on a tree whose page lacks the partial
// state, and that is the point.
// ---------------------------------------------------------------------------

const PERMISSION_WORDS = /^(allow|ask|deny)$/i

function tool(name: string, category: string, visibility: RegistryTool['visibility']): RegistryTool {
  return {
    name,
    description: `${name} description`,
    scope: 'general',
    category,
    source: 'builtin',
    visibility,
    visibility_locked: false,
    permission_fixed: false,
  }
}

async function openTab(name: RegExp) {
  await userEvent.setup().click(await screen.findByRole('tab', { name }))
}

// A group starts collapsed; its disclosure is the button carrying aria-expanded whose name starts with the label.
async function openGroup(label: RegExp) {
  const trigger = await waitFor(
    () => {
      const found = screen.getAllByRole('button', { name: label }).find((button) => button.hasAttribute('aria-expanded'))
      expect(found, `the ${label} group disclosure is present`).toBeDefined()
      return found as HTMLElement
    },
    { timeout: 3000 },
  )
  if (trigger.getAttribute('aria-expanded') === 'false') await userEvent.setup().click(trigger)
}

// The level control's accessible name. The spec's A11y list (line 964) says "What the model sees for <name>:
// <level>"; this matcher keeps the fixed start and the level at the end and leaves the middle free, so the
// partial-state rule is not tied to the name's exact middle (the name itself is a separate requirement).
function levelButton(row: HTMLElement, word: string): HTMLElement {
  return within(row).getByRole('button', { name: new RegExp(`^What the model sees\\b.*: ${word}$`) })
}

const permissionReads = () => permissions().seen.filter(({ method }) => method === 'GET').length

describe('SkillsToolsPage — Omnipus tools load but permissions fail (S-132; FR-050)', () => {
  // S-132's Given: GET /tools answers; GET /security/permissions fails with "Omnipus did not respond".
  beforeEach(() => {
    vi.mocked(api.fetchRegistryTools).mockResolvedValue([
      tool('send_email', 'communication', 'name_only'),
      tool('fetch_url', 'web', 'full'),
    ])
    permissions().stored.policies = { send_email: 'ask', fetch_url: 'ask' }
    permissions().failNextRead(500, 'Omnipus did not respond')
  })

  it('the tab says "Permissions could not be loaded." with a Retry beside it', async () => {
    render(<SkillsToolsPage />, { wrapper: pageWrapper })
    await openTab(/^omnipus tools/i)

    const sentence = await screen.findByText('Permissions could not be loaded.')
    const container = (sentence.closest('[data-slot="callout"]') ?? screen.getByRole('tabpanel')) as HTMLElement
    expect(within(container).getByRole('button', { name: /^retry$/i })).toBeEnabled()
  })

  it('the rows show the levels GET /tools gave them, and no badge or level control can write', async () => {
    render(<SkillsToolsPage />, { wrapper: pageWrapper })
    await openTab(/^omnipus tools/i)
    await openGroup(/^communication/i)
    await openGroup(/^web/i)

    const email = await screen.findByTestId('tool-row-send_email')
    const fetchUrl = await screen.findByTestId('tool-row-fetch_url')
    expect(levelButton(email, 'Name only'), 'send_email shows the level GET /tools gave it').toBeDisabled()
    expect(levelButton(fetchUrl, 'Full'), 'fetch_url shows the level GET /tools gave it').toBeDisabled()
    for (const row of [email, fetchUrl]) {
      const badges = within(row).getAllByRole('button', { name: PERMISSION_WORDS })
      expect(badges, 'Allow, Ask and Deny are all there').toHaveLength(3)
      for (const badge of badges) expect(badge, 'a badge cannot write without the permissions').toBeDisabled()
    }
    expect(permissions().patches(), 'nothing was written').toEqual([])
  })

  it('after a successful Retry the badges work', async () => {
    render(<SkillsToolsPage />, { wrapper: pageWrapper })
    const user = userEvent.setup()
    await openTab(/^omnipus tools/i)
    await openGroup(/^communication/i)
    await screen.findByTestId('tool-row-send_email')
    const readsBefore = permissionReads()

    await user.click((await screen.findAllByRole('button', { name: /^retry$/i }))[0])

    await waitFor(() => expect(permissionReads(), 'Retry reads the permissions again').toBeGreaterThan(readsBefore))
    const allow = () => within(screen.getByTestId('tool-row-send_email')).getByRole('button', { name: /^allow$/i })
    await waitFor(() => expect(allow()).toBeEnabled())
    expect(screen.queryByText('Permissions could not be loaded.'), 'the message goes once the read succeeds').toBeNull()

    await user.click(allow())
    await waitFor(() => expectPermissionPatches(permissions(), { policies: { send_email: 'allow' } }))
  })
})
