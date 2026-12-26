// #2340 R2: the flat accordion specified by the Skills & Tools component map.
// Real page, ListGroup/DisclosureRow, rows, filters, tabs, queue and API adapters.
// Only HTTP and JSDOM's missing browser facilities use the existing G1 fixture.
// Geometry is intentionally left to screen-alignment-2340.spec.ts.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { PermissionSettings, Skill } from '@/lib/api/generated/openapi-types'
import { SkillsToolsPage } from './SkillsToolsPage'
import { renderG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

const skill = (id: string, category: Skill['category']): Skill => ({
  id, name: id, category, description: `Description of ${id}.`,
  source: 'global', status: 'active', verified: true, trust_approved: false,
  version: '1.0.0', revision: '1'.repeat(64), has_local_changes: false,
})
const skills = [skill('alpha', 'tools'), skill('beta', 'tools'), skill('gamma', 'research')]
const permissionState: PermissionSettings = {
  policies: {}, skill_policies: { alpha: 'ask', beta: 'ask', gamma: 'ask' },
  visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}
const clients: Array<ReturnType<typeof renderG1>['client']> = []
let originalUser: string | null
let originalCsrf: string | undefined

beforeEach(() => {
  originalUser = localStorage.getItem('omnipus_auth_username')
  originalCsrf = document.cookie.split('; ').find((cookie) => cookie.startsWith('csrf='))
})
afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  if (originalUser === null) localStorage.removeItem('omnipus_auth_username')
  else localStorage.setItem('omnipus_auth_username', originalUser)
  document.cookie = originalCsrf ? `${originalCsrf}; Path=/` : 'csrf=; Max-Age=0; Path=/'
})

async function mount(focusSkill?: string, entries = skills) {
  const transport = transportG1()
  Object.assign(transport.defaults, {
    '/skills': entries, '/mcp-servers': [],
    '/security/permissions': {
      policies: {}, skill_policies: { alpha: 'ask', beta: 'ask', gamma: 'ask' },
      visibility: {}, skill_visibility: {}, skill_trust: 'ask',
    },
  })
  const view = renderG1(<SkillsToolsPage focusSkill={focusSkill} />)
  clients.push(view.client)
  await waitFor(() => expect(view.client.isFetching(), 'HTTP reads have settled before structural assertions').toBe(0))
  expect(view.client.getQueryCache().getAll().filter((query) => query.state.status === 'error')
    .map((query) => query.queryKey), 'fixture reads must succeed; an error/empty screen is not evidence').toEqual([])
  await screen.findByRole('tab', { name: /^Skills\s*3$|^Skills\s*0$/ })
  return { ...view, transport, user: userEvent.setup() }
}

function header(name: 'Tools' | 'Research') {
  return screen.getByRole('button', { name: new RegExp(`^${name}\\s*\\d+(?: of \\d+)?$`, 'i') })
}
function group(name: 'Tools' | 'Research') {
  const section = header(name).closest('section')
  expect(section, `${name} disclosure has its own sibling list group`).not.toBeNull()
  return section as HTMLElement
}

// JSDOM does not lay out or compile Tailwind utilities. These two narrow style
// assertions are the R2 exception requested in the brief: frame vs divider is a
// painted property with no accessible role. They inspect DOM classes ONLY for
// the outer group/list, never row-card classes; browser geometry is not inferred.
function assertNoClosedFrame(element: HTMLElement) {
  const tokens = element.className.split(/\s+/)
  expect(tokens, 'R2: no all-sides border enclosing a category').not.toContain('border')
  expect(tokens.filter((token) => /^rounded(?:-|$)/.test(token)),
    'R2: no rounded category frame; item and trust cards are not inspected').toEqual([])
}

describe('#2340 R2 — flat Skills & Tools grouped list', () => {
  it('uses the catalogued ListGroup for every category, in one sibling list', async () => {
    await mount()
    const research = group('Research'), tools = group('Tools')
    expect(research, 'R2/spec component map: reuse the shared flat ListGroup').toHaveAttribute('data-slot', 'list-group')
    expect(tools).toHaveAttribute('data-slot', 'list-group')
    expect(research.parentElement, 'R2: categories belong to one list, not independent boxed lists').toBe(tools.parentElement)
    expect(Array.from(tools.parentElement!.children)).toEqual([research, tools])
  })

  it.each([false, true])('has no closed category frames when expanded=%s', async (expanded) => {
    const { user } = await mount()
    if (expanded) {
      await user.click(header('Research'))
      await user.click(header('Tools'))
      expect(screen.getAllByTestId(/^skill-row-/)).toHaveLength(3)
    }
    for (const name of ['Research', 'Tools'] as const) assertNoClosedFrame(group(name))
  })

  it('separates adjacent categories with a divider, not whitespace-only cards', async () => {
    await mount()
    const research = group('Research'), tools = group('Tools')
    // Both supported flat forms are visual equivalents: bottom borders on
    // siblings or a shared divide-y list. This does not prescribe one layout.
    const ownDivider = research.classList.contains('border-b')
    const sharedDivider = research.parentElement!.classList.contains('divide-y')
    expect(ownDivider || sharedDivider, 'R2: a visible category divider must be authored').toBe(true)
    expect(research.parentElement).toBe(tools.parentElement)
  })

  it('CONTROL R2: keeps independent collapse state, counts and real aria-controls targets', async () => {
    const { user } = await mount()
    expect(header('Tools')).toHaveAccessibleName(/^Tools\s*2$/i)
    for (const name of ['Research', 'Tools'] as const) {
      const button = header(name)
      expect(button).toHaveAttribute('aria-expanded', 'false')
      expect(document.getElementById(button.getAttribute('aria-controls')!)).not.toBeNull()
    }
    expect(screen.queryAllByTestId(/^skill-row-/)).toHaveLength(0)
    await user.click(header('Tools'))
    expect(screen.getAllByTestId(/^skill-row-/).map((row) => row.getAttribute('data-testid')))
      .toEqual(['skill-row-alpha', 'skill-row-beta'])
    expect(header('Research')).toHaveAttribute('aria-expanded', 'false')
    await user.click(header('Tools'))
    expect(screen.queryAllByTestId(/^skill-row-/)).toHaveLength(0)
  })

  it('CONTROL R1: preserves exact permission labels, saved selection and no nested controls', async () => {
    const { user, transport } = await mount()
    transport.on('PATCH', '/security/permissions', (call) => {
      expect(call.body).toEqual({ skill_policies: { alpha: 'deny' } })
      return Response.json({ ...permissionState, skill_policies: { alpha: 'deny', beta: 'ask', gamma: 'ask' } })
    })
    await user.click(header('Tools'))
    const row = screen.getByTestId('skill-row-alpha')
    const choices = within(row).getByRole('group', { name: 'Permission for alpha' })
    expect(within(choices).getAllByRole('button').map((button) => button.textContent)).toEqual(['Allow', 'Ask', 'Deny'])
    expect(within(choices).getByRole('button', { name: 'Ask' })).toHaveAttribute('aria-pressed', 'true')
    await user.click(within(choices).getByRole('button', { name: 'Deny' }))
    await waitFor(() => expect(within(choices).getByRole('button', { name: 'Deny' })).toHaveAttribute('aria-pressed', 'true'))
    await waitFor(() => expect(transport.writes('/security/permissions').map((call) => call.body)).toEqual([{ skill_policies: { alpha: 'deny' } }]))
    expect(row.querySelectorAll('button button, button input, button a')).toHaveLength(0)
  })

  it('CONTROL R2: Enter and Space toggle the focused category without moving focus', async () => {
    const { user } = await mount()
    const button = header('Tools')
    button.focus()
    await user.keyboard('{Enter}')
    expect(button).toHaveAttribute('aria-expanded', 'true')
    expect(button).toHaveFocus()
    await user.keyboard(' ')
    expect(button).toHaveAttribute('aria-expanded', 'false')
    expect(button).toHaveFocus()
  })

  it('CONTROL R2: search reveals only matches; no matches are explicit; clear restores collapsed groups', async () => {
    const { user } = await mount()
    const search = screen.getByRole('searchbox', { name: 'Search skills' })
    await user.type(search, 'beta')
    expect(await screen.findAllByTestId(/^skill-row-/)).toHaveLength(1)
    expect(screen.getByTestId('skill-row-beta')).toBeVisible()
    expect(header('Tools')).toHaveAccessibleName(/^Tools\s*1 of 2$/i)
    expect(screen.queryByRole('button', { name: /^Research/i })).not.toBeInTheDocument()
    await user.clear(search)
    await user.type(search, 'no-such-skill')
    expect(screen.getByText('No skills match “no-such-skill”')).toBeVisible()
    expect(screen.queryAllByTestId(/^skill-row-/)).toHaveLength(0)
    await user.click(screen.getByRole('button', { name: 'Clear search and filters' }))
    expect(search).toHaveValue('')
    expect(header('Tools')).toHaveAttribute('aria-expanded', 'false')
    expect(header('Research')).toHaveAttribute('aria-expanded', 'false')
  })

  it('CONTROL R2: a skill deep link opens its category and focuses the stored choice', async () => {
    await mount('gamma')
    expect(header('Research')).toHaveAttribute('aria-expanded', 'true')
    expect(header('Tools')).toHaveAttribute('aria-expanded', 'false')
    const ask = within(screen.getByTestId('skill-row-gamma')).getByRole('button', { name: 'Ask' })
    await waitFor(() => expect(ask).toHaveFocus())
  })

  it('CONTROL R2: an unknown deep link leaves ordinary collapsed groups intact', async () => {
    await mount('missing-skill')
    expect(header('Tools')).toHaveAttribute('aria-expanded', 'false')
    expect(header('Research')).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryAllByTestId(/^skill-row-/)).toHaveLength(0)
  })

  it('CONTROL R2: all three tabs remain keyboard-selectable with their own search and empty states', async () => {
    const { user } = await mount()
    const tabs = screen.getAllByRole('tab')
    expect(tabs.map((tab) => tab.textContent)).toEqual(['Skills3', 'External tools (MCP)0', 'Omnipus tools0'])
    tabs[0].focus()
    await user.keyboard('{ArrowRight}')
    await waitFor(() => expect(tabs[1]).toHaveAttribute('aria-selected', 'true'))
    expect(screen.getByRole('searchbox', { name: 'Search external tools' })).toBeVisible()
    expect(screen.getByText('No external services yet')).toBeVisible()
    await user.keyboard('{End}')
    await waitFor(() => expect(tabs[2]).toHaveAttribute('aria-selected', 'true'))
    expect(screen.getByRole('searchbox', { name: 'Search tools' })).toBeVisible()
    expect(screen.getByText('No Omnipus tools reported')).toBeVisible()
  })

  it('CONTROL R2: an empty skill list keeps its empty state, with no invented category', async () => {
    await mount(undefined, [])
    expect(screen.getByText('No skills installed')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Browse the catalog' })).toBeEnabled()
    expect(document.querySelectorAll('[data-group-id], [data-slot="list-group"]')).toHaveLength(0)
  })
})
