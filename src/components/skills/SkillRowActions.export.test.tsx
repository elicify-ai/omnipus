// SkillRowActions.export.test.tsx — the Export item in a skill row's More
// actions menu (Export & Import #1094 B3S-27, B3-S-15, D3-1; CA ruling 59: the
// item replaces the row's Quick Export button). Rendered through the real
// Skills & Tools page with the network edge doubled, as in
// SkillsToolsPage.skillRows.test.tsx; this also carries the mount case of the
// retired b3-skill-quick-export.test.tsx (the page shows the item on the row).
//
// Oracles, from the B3 spec and ruling 59:
//   - The item reads "Export" and sits right after "Make a copy", before
//     "Remove".
//   - It is offered only in the self-hosted edition (identity mode local) and
//     only on a skill of your own (source global). Built-in, workspace and
//     unknown sources, the platform edition and an unknown edition get no item.
//   - Choosing it navigates once to
//     /export-import?wizard=export&step=choose&scope=pick&preselect=skill:<id>,
//     using the skill id, never its display name.
// Expectations are literal text, never imported constants.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Skill } from '@/lib/api'
import { useUiStore } from '@/store/ui'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { SkillsToolsPage } from './SkillsToolsPage'

const { navigateSpy } = vi.hoisted(() => ({ navigateSpy: vi.fn() }))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSkills: vi.fn(),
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
  return { ...actual, useNavigate: () => navigateSpy, useParams: () => ({}) }
})

import * as api from '@/lib/api'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

useSkillPermissionNetwork(() => ({
  policies: {},
  skill_policies: {},
  visibility: {},
  skill_visibility: {},
  skill_trust: 'ask',
}))

function skill(id: string, name: string, source: Skill['source'] | undefined): Skill {
  return {
    has_local_changes: false,
    id,
    name,
    description: `Skill ${id}.`,
    source: source as Skill['source'],
    status: 'active',
    verified: true,
    version: '1.0.0',
    revision: 'a'.repeat(64),
    category: 'tools',
    trust_approved: false,
  }
}

const SKILLS: Skill[] = [
  skill('plan', 'Plan', 'builtin'),
  skill('Team-Recap_2', 'Team recap', 'global'),
  skill('crew-notes', 'Crew notes', 'workspace'),
  skill('odd', 'Odd', undefined),
]

beforeEach(() => {
  vi.clearAllMocks()
  navigateSpy.mockReset()
  useUiStore.setState({ toasts: [] })
  vi.mocked(api.fetchSkills).mockImplementation(async () => structuredClone(SKILLS))
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([])
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([])
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchSkillMarketplaceStatus).mockResolvedValue({} as never)
  vi.mocked(api.searchSkills).mockResolvedValue([])
  vi.mocked(api.fetchMcpServers).mockResolvedValue([])
})

afterEach(() => {
  cleanup()
  rememberIdentityMode(undefined)
})

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  return render(
    <QueryClientProvider client={client}>
      <SkillsToolsPage />
    </QueryClientProvider>,
  )
}

// The skills here are in category "tools", whose group starts collapsed.
async function openToolsGroup() {
  const trigger = await waitFor(
    () => {
      const found = screen.getAllByRole('button', { name: /^Tools/ }).find((button) => button.hasAttribute('aria-expanded'))
      expect(found, 'the Tools group disclosure is present').toBeDefined()
      return found as HTMLElement
    },
    { timeout: 3000 },
  )
  if (trigger.getAttribute('aria-expanded') === 'false') await userEvent.setup().click(trigger)
}

async function openMenu(skillName: string) {
  const user = userEvent.setup()
  const button = await screen.findByRole('button', { name: `More actions for ${skillName}` })
  await waitFor(() => expect(button).toBeEnabled(), { timeout: 3000 })
  await user.click(button)
  return { user, menu: await screen.findByRole('menu') }
}

// The names of the items More actions offers on one skill row, in order.
async function actionsOffered(skillName: string): Promise<string[]> {
  const { user, menu } = await openMenu(skillName)
  const names = within(menu).getAllByRole('menuitem').map((item) => item.textContent ?? '')
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('menu')).toBeNull())
  return names
}

describe('Skill row Export item (B3S-27, D3-1, CA ruling 59)', () => {
  it('self-hosted: your own skill offers Make a copy, Export, Remove; built-in, workspace and unknown sources offer no Export', async () => {
    rememberIdentityMode('local')
    renderPage()
    await openToolsGroup()

    expect(await actionsOffered('Team recap')).toEqual(['Make a copy', 'Export', 'Remove'])
    expect(await actionsOffered('Plan')).toEqual(['Make a copy'])
    expect(await actionsOffered('Crew notes')).toEqual(['Make a copy', 'Remove'])
    expect(await actionsOffered('Odd')).toEqual(['Make a copy', 'Remove'])
    expect(navigateSpy).not.toHaveBeenCalled()
  })

  it.each([
    ['platform', 'platform'],
    ['unknown', undefined],
  ] as const)('%s edition: your own skill offers no Export', async (_label, mode) => {
    rememberIdentityMode(mode)
    renderPage()
    await openToolsGroup()

    expect(await actionsOffered('Team recap')).toEqual(['Make a copy', 'Remove'])
  })

  it('B3-S-15: choosing Export navigates once to the exact address, preselecting the skill by its id', async () => {
    rememberIdentityMode('local')
    renderPage()
    await openToolsGroup()

    const { user, menu } = await openMenu('Team recap')
    await user.click(within(menu).getByRole('menuitem', { name: 'Export' }))
    expect(navigateSpy.mock.calls).toEqual([
      [{ to: '/export-import', search: { wizard: 'export', step: 'choose', scope: 'pick', preselect: 'skill:Team-Recap_2' } }],
    ])
  })
})
