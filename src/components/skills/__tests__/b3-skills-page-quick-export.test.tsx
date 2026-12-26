// #1094 R2: the real Skills & Tools PAGE must mount each skill's row actions.
// Directly rendering SkillRowActions cannot catch a missing page-level mount.
// Oracles: spec-b3-skills.md::B3S-27 / B3S-30 / D3-1, scenario B3-S-15,
// CA170: Export beside More actions, global skills only, self-hosted only,
// exact skill:<slug> preselection and accessible name Export <skill name>.
// Expected rows/addresses were fixed in plan-1.md before product-code reading.
// REAL: SkillsToolsPage, PermissionCatalog/rows, SkillRowActions,
// SkillQuickExportButton/hook, permission queue, API transport and validation.
// DOUBLES: fetch responses and external navigation only. No page/row/UI mock.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { PermissionSettings, Skill } from '@/lib/api/generated/openapi-types'
import { Skill as SkillSchema } from '@/lib/api/generated/schemas'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'

const { navigateSpy } = vi.hoisted(() => ({ navigateSpy: vi.fn() }))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateSpy,
}))

import { SkillsToolsPage } from '../SkillsToolsPage'

function skill(id: string, name: string, source: Skill['source']): Skill {
  const value: Skill = {
    id, name, source, description: `${name} skill.`, status: 'active',
    has_local_changes: false, verified: false, version: '1.0.0',
    revision: 'a'.repeat(64), category: 'tools', trust_approved: false,
  }
  SkillSchema.parse(value)
  return value
}

// Two global rows catch first-row-only/duplicate mounts and wrong-slug wiring;
// built-in and workspace rows are negative controls, not more exportable rows.
const SKILLS = [
  skill('notes', 'Meeting notes', 'global'),
  skill('team-recap', 'Team recap', 'global'),
  skill('plan', 'Plan', 'builtin'),
  skill('workspace-helper', 'Workspace helper', 'workspace'),
]
const PERMISSIONS: PermissionSettings = {
  policies: {}, skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}

let client: QueryClient | undefined
let identity: ReturnType<typeof currentIdentityMode>
let seen: string[]
let unexpected: string[]

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

beforeEach(() => {
  identity = currentIdentityMode()
  rememberIdentityMode('local')
  navigateSpy.mockReset()
  seen = []
  unexpected = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request = `${init?.method ?? 'GET'} ${new URL(String(input), 'http://localhost').pathname}`
    seen.push(request)
    if (request === 'GET /api/v1/skills') return json(SKILLS)
    if (request === 'GET /api/v1/security/permissions') return json(PERMISSIONS)
    if (request === 'GET /api/v1/state') return json({ onboarding_complete: true, dev_mode_bypass: false, identity: currentIdentityMode() === 'platform' ? { mode: 'platform', edition: 'hosted', signed_in: true } : { mode: 'local', edition: 'core', signed_in: false } })
    if (['GET /api/v1/tools', 'GET /api/v1/mcp-servers', 'GET /api/v1/agents'].includes(request)) return json([])
    unexpected.push(request)
    throw new Error(`Unexpected fetch: ${request}`)
  })
})

afterEach(() => {
  cleanup()
  client?.clear()
  client = undefined
  vi.restoreAllMocks()
  rememberIdentityMode(identity)
  expect(unexpected, 'no undeclared network request or export dispatch may occur').toEqual([])
})

async function openSkillsPage() {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } })
  render(<QueryClientProvider client={client}><SkillsToolsPage /></QueryClientProvider>)
  // The actual page starts its category groups collapsed. Open the group,
  // not directly rendered test rows or mocked page contents.
  const groupLabel = await screen.findByText('Tools', { exact: true })
  const group = groupLabel.closest('button')
  expect(group, 'setup: the exact Tools label belongs to its real disclosure button').not.toBeNull()
  fireEvent.click(group!)
  await screen.findByTestId('skill-row-notes')
  expect(screen.getAllByTestId(/^skill-row-/), 'the page renders all four server skills').toHaveLength(4)
  for (const row of SKILLS) {
    const host = screen.getByTestId(`skill-row-${row.id}`)
    expect(within(host).getByText(row.name), `page row ${row.id} keeps its own display name`).toBeInTheDocument()
  }
  await waitFor(() => expect(screen.getByRole('searchbox', { name: /search/i }), 'permissions and lists have loaded, not an empty/disabled false green').toBeEnabled())
  expect(seen.filter((request) => request === 'GET /api/v1/skills'), 'positive control: the real page read its skill list').toEqual(['GET /api/v1/skills'])
}

function expectEveryRowsActions() {
  expect(screen.queryAllByRole('button', { name: /^More actions for / }), 'one real SkillRowActions mount for every skill, not only the first/exportable rows').toHaveLength(4)
  for (const row of SKILLS) {
    const host = screen.getByTestId(`skill-row-${row.id}`)
    expect(within(host).getAllByRole('button', { name: `More actions for ${row.name}` }), `row ${row.id} has exactly its own actions`).toHaveLength(1)
  }
}

describe('#1094 Quick Export is reachable from actual Skills & Tools page rows (B3S-27, CA170)', () => {
  it('self-hosted page mounts each row actions and exactly one Quick Export per global skill with its own address', async () => {
    await openSkillsPage()
    expectEveryRowsActions()
    expect(screen.queryAllByRole('button', { name: /^Export / }), 'only the two global rows are exportable').toHaveLength(2)
    for (const row of SKILLS) {
      const host = screen.getByTestId(`skill-row-${row.id}`)
      if (row.source === 'global') {
        const exports = within(host).getAllByRole('button', { name: `Export ${row.name}` })
        expect(exports, `${row.id}: exactly one Export beside this row's More actions`).toHaveLength(1)
        expect(exports[0]).toHaveTextContent(/^Export$/)
        fireEvent.click(exports[0])
      } else {
        expect(within(host).queryAllByRole('button', { name: /^Export / }), `${row.source} rows must not export`).toEqual([])
      }
    }
    expect(navigateSpy.mock.calls, 'both page-mounted controls navigate once with their own slug, never the display name or another row').toEqual([
      [{ to: '/export-import', search: { wizard: 'export', step: 'choose', scope: 'pick', preselect: 'skill:notes' } }],
      [{ to: '/export-import', search: { wizard: 'export', step: 'choose', scope: 'pick', preselect: 'skill:team-recap' } }],
    ])
  })

  it('platform page keeps every skill row actions but offers no Quick Export for any source', async () => {
    rememberIdentityMode('platform')
    await openSkillsPage()
    expectEveryRowsActions()
    expect(screen.queryAllByRole('button', { name: /^Export / }), 'B3S-27: Quick Export is self-hosted only, even when global rows exist').toEqual([])
    expect(navigateSpy.mock.calls, 'no page row initiates an export navigation in platform mode').toEqual([])
  })
})
