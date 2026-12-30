// CA ruling 177: retain the B1/B2 Choose intents on the real Chosen screen.
// Oracles: B1 US-2.1/2.6, FR-016, D3; wireframe B (ExportAdd26.tsx 168-327),
// ruling 83 (catalog names/kinds/counts, 500 roots), B7U-11/12. Network edge
// only is doubled. This file still tests the route + wizard, not the dead
// ExportChooseStep component. Assertion re-aims/retirements are in the report.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor, act, within } from '@testing-library/react'
import { ApiError } from '@/lib/api-error'
import type { Agent } from '@/lib/api/generated/openapi-types'
import { Agent as AgentSchema, PackageCatalog as PackageCatalogSchema } from '@/lib/api/generated/schemas'
import { exportCatalog, exportItem } from '../../../tests/helpers/export-chosen-fixture'

let mockSearch: Record<string, string | undefined> = {}
const { navigateSpy, mockCatalog, mockPlanCreate, mockAgents } = vi.hoisted(() => ({
  navigateSpy: vi.fn(), mockCatalog: vi.fn(), mockPlanCreate: vi.fn(), mockAgents: vi.fn(),
}))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  createFileRoute: () => (opts: Record<string, unknown>) => ({ ...opts, useSearch: () => mockSearch }),
  useNavigate: () => navigateSpy,
}))
vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageCatalog: mockCatalog,
  createPackageExportPlan: mockPlanCreate,
}))
// CA ruling 194: the existing ['agents'] query, not a second catalog path.
// This doubles the API-function network edge only, as the package doubles do.
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: mockAgents,
}))

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'

function rosterAgent(id: string, name: string, type: Agent['type'], locked = false): Agent {
  const agent: Agent = {
    revision: 'a'.repeat(64), id, name, type, locked,
    figure: 'Robot', role: 'writer', status: 'active', soul: '',
    max_tool_iterations: 30, max_tool_iterations_source: 'global',
    max_tool_iterations_override_ignored: false, needs_model: false, memory_enabled: true,
  }
  AgentSchema.parse(agent)
  return agent
}

beforeEach(() => {
  mockSearch = { wizard: 'export' }
  navigateSpy.mockReset()
  mockCatalog.mockReset().mockResolvedValue(exportCatalog())
  mockPlanCreate.mockReset()
  // Built-ins live in the agents answer, never in the export catalog (194).
  mockAgents.mockReset().mockResolvedValue([
    rosterAgent('mia', 'Mia', 'core', true),
    rosterAgent('a-judge', 'Judge', 'system', true),
    rosterAgent('a-planner', 'Planner', 'Subagent', true),
  ])
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
})
afterEach(() => { sessionStorage.clear() })

function renderPage() {
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(<Component />)
}

async function openAdd() {
  fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
  return screen.findByRole('dialog', { name: 'Add to export' })
}
function matches(dialog: HTMLElement) { return within(dialog).getByRole('list', { name: 'Matches' }) }
function chosen() { return screen.getByRole('list', { name: 'Chosen items' }) }

async function addAgents(names: string[]) {
  const dialog = await openAdd()
  for (const name of names) fireEvent.click(within(dialog).getByRole('checkbox', { name: new RegExp(name) }))
  fireEvent.click(within(dialog).getByRole('button', { name: names.length === 1 ? 'Add 1 item' : `Add ${names.length} items` }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
}

// Both the old native input and the kit's Radix checkbox are labelled controls;
// read the associated label rather than a sibling's DOM position.
function accessibleName(el: Element): string {
  const label = el.getAttribute('aria-label')
  if (label) return label
  const associated = Array.from(document.querySelectorAll('label')).find((l) => l.htmlFor === el.id)
  return (associated?.textContent ?? el.closest('label')?.textContent ?? '').replace(/\s+/g, ' ').trim()
}

describe('Export Choose — the own-agent list on Chosen (US-2.1, B2A-01)', () => {
  it('lists exportable own agents sorted by name and shows why an unavailable own agent cannot be chosen', async () => {
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Chosen (0)' })).toBeInTheDocument()
    expect(screen.getByText('Nothing chosen yet')).toBeInTheDocument()
    expect(screen.getByText('Add at least one item.')).toBeInTheDocument()
    const dialog = await openAdd()
    const list = within(matches(dialog))
    const boxes = list.getAllByRole('checkbox')
    // Built-ins stay absent; an unavailable own agent
    // stays visible with its reason and cannot be selected, even by Select all.
    const reason = "Can't be exported. This agent has no prompt, so it cannot be exported."
    expect(boxes.map(accessibleName)).toEqual(['Coder Agent', 'Helper Agent', 'Writer Agent', `Unavailable writer Agent ${reason}`])
    for (const name of ['Mia', 'Planner', 'Judge']) expect(within(dialog).queryByText(name)).toBeNull()
    const unavailable = list.getAllByRole('listitem').find((row) => within(row).queryByText('Unavailable writer', { exact: true }))
    expect(unavailable).toBeDefined()
    const blocked = within(unavailable!)
    expect(blocked.getByText('Unavailable writer', { exact: true })).toBeVisible()
    expect(blocked.getByText(reason, { exact: true })).toBeVisible()
    const blockedBox = blocked.getByRole('checkbox')
    expect(blockedBox).toBeDisabled()
    expect(blockedBox).not.toBeChecked()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Select all 3 matches' }))
    for (const box of boxes.slice(0, 3)) expect(box).toBeChecked()
    expect(blockedBox).not.toBeChecked()
    expect(within(dialog).getByRole('button', { name: 'Add 3 items' })).toBeEnabled()
    expect(list.getAllByText('Agent')).toHaveLength(4)
    expect(mockAgents).toHaveBeenCalledTimes(0)
  })

  it('two own agents with the same name are both listed and disambiguated (ID prefix, FR-016)', async () => {
    mockCatalog.mockResolvedValue(exportCatalog([
      exportItem('agent:writer-a1b2c3d4', 'Writer', { agent_kind: 'main' }),
      exportItem('agent:writer-9e8f7a6b', 'Writer', { agent_kind: 'main' }),
    ]))
    renderPage()
    const dialog = await openAdd()
    const boxes = within(dialog).getAllByRole('checkbox')
    expect(boxes, 'both same-name agents are offered').toHaveLength(2)
    const names = boxes.map(accessibleName)
    expect(names.every((n) => n.includes('Writer'))).toBe(true)
    // FR-016's first eight ID characters remain necessary when there is no
    // workspace caption to tell these two same-kind, same-name items apart.
    expect(names.filter((n) => n.includes('writer-a')), 'first agent ID prefix').toHaveLength(1)
    expect(names.filter((n) => n.includes('writer-9')), 'second agent ID prefix').toHaveLength(1)
    expect(new Set(names).size, 'each result is addressable by a distinct name').toBe(2)
  })

  it('ticking several agents keeps every tick and shows the count (B2A-01, Chosen)', async () => {
    renderPage()
    const dialog = await openAdd()
    const coder = within(dialog).getByRole('checkbox', { name: /Coder/ })
    const writer = within(dialog).getByRole('checkbox', { name: /Writer/ })
    fireEvent.click(coder)
    expect(coder).toBeChecked()
    fireEvent.click(writer)
    expect(writer).toBeChecked()
    expect(coder).toBeChecked()
    expect(within(dialog).getByText('2 selected')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add 2 items' }))
    expect(screen.getByRole('heading', { name: 'Chosen (2)' })).toBeInTheDocument()
    expect(within(chosen()).getAllByRole('listitem').map((r) => within(r).getByText(/^(Coder|Writer)$/).textContent)).toEqual(['Coder', 'Writer'])
    fireEvent.click(screen.getByRole('button', { name: 'Remove Writer from export' }))
    expect(screen.queryByRole('button', { name: 'Remove Writer from export' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Remove Coder from export' })).toBeEnabled()
    expect(screen.getByRole('heading', { name: 'Chosen (1)' })).toBeInTheDocument()
  })

  it('without a choice Export is disabled with the hint "Add at least one item."', async () => {
    renderPage()
    await screen.findByText('Nothing chosen yet')
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
    expect(screen.getByText('Add at least one item.')).toBeInTheDocument()
  })

  it('with only built-in agents: the empty text and no enabled Export action', async () => {
    // Only built-ins on the install means an empty export catalog (194).
    // The agents-list double still holds the built-ins above.
    mockCatalog.mockResolvedValue(exportCatalog([]))
    renderPage()
    expect(await screen.findByText('Nothing chosen yet')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
    const dialog = await openAdd()
    expect(within(dialog).queryAllByRole('checkbox')).toEqual([])
    expect(within(dialog).getByText('Nothing matches “”')).toBeInTheDocument()
  })
})

describe('Export Choose — the filter field (FR-016, D3)', () => {
  async function openList() { renderPage(); return openAdd() }
  async function filterTo(dialog: HTMLElement, query: string) {
    await act(async () => { fireEvent.change(within(dialog).getByLabelText('Search', { exact: true }), { target: { value: query } }) })
  }

  it('a matching query narrows the list to the matching agent', async () => {
    const dialog = await openList()
    await filterTo(dialog, 'wri')
    expect(within(dialog).getAllByRole('checkbox').map(accessibleName)).toEqual([
      'Writer Agent', expect.stringMatching(/^Unavailable writer Agent\b.*\bno prompt\b/),
    ])
    const unavailable = within(dialog).getByRole('checkbox', { name: /^Unavailable writer\b/ })
    expect(unavailable).toBeDisabled()
    expect(unavailable).not.toBeChecked()
    expect(within(dialog).queryByRole('checkbox', { name: /Coder|Helper/ })).toBeNull()
  })

  it('a query with no match shows "Nothing matches" and no rows', async () => {
    const dialog = await openList()
    await filterTo(dialog, 'zzz')
    expect(within(dialog).getByText('Nothing matches “zzz”')).toBeInTheDocument()
    expect(within(dialog).getByText('Check the spelling, or search for part of a name.')).toBeInTheDocument()
    expect(within(dialog).queryAllByRole('checkbox')).toEqual([])
  })

  it('the search-field offers its Clear button while text is present, and clicking it restores the full list', async () => {
    const dialog = await openList()
    await filterTo(dialog, 'zzz')
    expect(within(dialog).getByText('Nothing matches “zzz”')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Clear search' }))
    expect(within(dialog).queryByText('Nothing matches “zzz”')).toBeNull()
    expect(within(dialog).getAllByRole('checkbox').map(accessibleName)).toEqual([
      'Coder Agent', 'Helper Agent', 'Writer Agent', expect.stringMatching(/^Unavailable writer Agent\b.*\bno prompt\b/),
    ])
    const unavailable = within(dialog).getByRole('checkbox', { name: /^Unavailable writer\b/ })
    expect(unavailable).toBeDisabled()
    expect(unavailable).not.toBeChecked()
    expect(within(dialog).queryByRole('button', { name: 'Clear search' })).toBeNull()
    // The catalogue search-field contract (base Part 3; B2 component table)
    // still applies: clear is available with a MATCHING query too, not just
    // as recovery from an empty result. No retirement for a missing twin.
    await filterTo(dialog, 'wri')
    expect(within(dialog).getAllByRole('searchbox')).toHaveLength(1)
    expect(within(dialog).getByRole('button', { name: 'Clear search' })).toBeInTheDocument()
  })

  it('Escape clears the filter and restores the full list', async () => {
    const dialog = await openList()
    await filterTo(dialog, 'zzz')
    const field = within(dialog).getByLabelText('Search', { exact: true })
    fireEvent.keyDown(field, { key: 'Escape' })
    expect(field, 'one Escape clears a nonempty filter, not the dialog').toHaveValue('')
    expect(screen.getByRole('dialog', { name: 'Add to export' })).toBeInTheDocument()
    expect(within(dialog).queryByText('Nothing matches “zzz”')).toBeNull()
    expect(within(dialog).getAllByRole('checkbox').map(accessibleName)).toEqual([
      'Coder Agent', 'Helper Agent', 'Writer Agent', expect.stringMatching(/^Unavailable writer Agent\b.*\bno prompt\b/),
    ])
    const unavailable = within(dialog).getByRole('checkbox', { name: /^Unavailable writer\b/ })
    expect(unavailable).toBeDisabled()
    expect(unavailable).not.toBeChecked()
  })
})

describe('Export Choose — refusals at review time (US-2.6, D1, B2A-03)', () => {
  async function chooseWriterAndReview() {
    renderPage()
    await addAgents(['Writer'])
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitFor(() => expect(mockPlanCreate).toHaveBeenCalledTimes(1))
    expect(mockPlanCreate).toHaveBeenCalledWith({ scope: 'pick', agent_ids: ['a-writer'], roots: [], exclude: [], types: [] })
  }

  const rows: Array<[string, () => ApiError, string]> = [
    ['blank SOUL.md', () => new ApiError(422, 'refused', { code: 'agent_prompt_missing' }), 'This agent has no prompt, so it cannot be exported.'],
    ['SOUL.md of 1,048,577 bytes', () => new ApiError(422, 'refused', {
      code: 'agent_file_unreadable', body: JSON.stringify({ code: 'agent_file_unreadable', error: 'file unreadable', details: { check: 'too_large', file: 'SOUL.md' } }),
    }), 'A file of this agent could not be read safely (SOUL.md). It is over 1 MB.'],
    ['SOUL.md is a link', () => new ApiError(422, 'refused', {
      code: 'agent_file_unreadable', body: JSON.stringify({ code: 'agent_file_unreadable', error: 'file unreadable', details: { check: 'link', file: 'SOUL.md' } }),
    }), 'A file of this agent could not be read safely (SOUL.md).'],
  ]
  for (const [condition, makeError, text] of rows) {
    it(`${condition}: the Choose step shows the mapped text and stays`, async () => {
      mockPlanCreate.mockRejectedValue(makeError())
      await chooseWriterAndReview()
      expect(await screen.findByText(text)).toBeInTheDocument()
      expect(within(chosen()).getByText('Writer')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Export' })).toBeEnabled()
      expect(navigateSpy).not.toHaveBeenCalled()
    })
  }

  it('a worker with an empty description: the export rule text with the field', async () => {
    mockCatalog.mockResolvedValue(exportCatalog([exportItem('agent:a-worker', 'Helper', { agent_kind: 'worker' })]))
    mockPlanCreate.mockRejectedValue(new ApiError(422, 'refused', {
      code: 'element_not_creatable', body: JSON.stringify({ code: 'element_not_creatable', field: 'description' }),
    }))
    renderPage()
    await addAgents(['Helper'])
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    expect(await screen.findByText('This agent breaks a rule for agents and cannot be exported: description')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Export' })).toBeEnabled()
    expect(within(chosen()).getByText('Helper')).toBeInTheDocument()
  })
})

describe('Export Choose — unusable preselect (D3-5…7, US-3.3)', () => {
  // CA 193 item 2 / 194 item 3 distinguish absent agent IDs from no ID.
  for (const [value, text] of [
    ['agent:does-not-exist', 'This agent no longer exists.'],
    ['agent:', 'That item is no longer on this install.'],
  ]) {
    it(`preselect=${value}: nothing chosen, notice explains the unusable item`, async () => {
      mockSearch = { wizard: 'export', preselect: value }
      renderPage()
      expect(await screen.findByText(text)).toBeInTheDocument()
      expect(screen.getByRole('heading', { name: 'Chosen (0)' })).toBeInTheDocument()
      expect(screen.queryByRole('list', { name: 'Chosen items' })).toBeNull()
      expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
      expect(mockAgents).toHaveBeenCalledTimes(value === 'agent:' ? 0 : 1)
    })
  }

  it('preselect=agent:mia: nothing chosen, notice explains that built-in agents cannot be exported', async () => {
    // CA 194: Mia is absent from the catalog, but core/locked in the agents
    // answer. Only fixture setup moves; the exact B1 sentence stays.
    mockSearch = { wizard: 'export', preselect: 'agent:mia' }
    renderPage()
    expect(await screen.findByText('Built-in agents are on every install and cannot be exported.')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Chosen (0)' })).toBeInTheDocument()
    expect(screen.queryByRole('list', { name: 'Chosen items' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
    expect(mockAgents).toHaveBeenCalledTimes(1)
  })

  it('preselect=skill:research: a supported non-agent item is chosen, not rejected as an unsupported kind', async () => {
    // Same D3-7 input, now supported by the final wireframe's Skills filter.
    mockCatalog.mockResolvedValue(exportCatalog([exportItem('skill:research', 'research')]))
    mockSearch = { wizard: 'export', preselect: 'skill:research' }
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Chosen (1)' })).toBeInTheDocument()
    expect(within(chosen()).getByText('research')).toBeInTheDocument()
    expect(screen.queryByText('That item is no longer on this install.')).toBeNull()
    expect(screen.getByRole('button', { name: 'Export' })).toBeEnabled()
  })
})

describe('Export Choose — preselected agent classification (CA ruling 193 item 2)', () => {
  // Same ID in all three cases: neither an ID whitelist nor catalog absence
  // alone can distinguish the core and non-core cases. Only network answers
  // change; the actual route, wizard, Chosen screen and selection stay real.
  const id = 'a-preselect'
  const builtInText = 'Built-in agents are on every install and cannot be exported.'

  afterEach(() => { vi.restoreAllMocks() })

  function renderPreselectedAgent(catalog: ReturnType<typeof exportCatalog>, type: Agent['type']) {
    // Leave locked false: (b) must classify core by type, not by lock alone.
    const agent = rosterAgent(id, 'Candidate', type)
    PackageCatalogSchema.parse(catalog)
    mockCatalog.mockResolvedValue(catalog)
    mockSearch = { wizard: 'export', step: 'choose', preselect: `agent:${id}` }
    // Same fetchAgents edge double as Mia, per CA 194. The screen and
    // isBuiltInAgent classifier stay real; all three notice oracles stay.
    mockAgents.mockResolvedValue([agent])
    renderPage()
  }

  function expectNothingChosen() {
    expect(screen.getByRole('heading', { name: 'Chosen (0)' })).toBeInTheDocument()
    expect(screen.queryByRole('list', { name: 'Chosen items' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
    expect(mockPlanCreate).toHaveBeenCalledTimes(0)
    expect(navigateSpy).toHaveBeenCalledTimes(0)
  }

  it('(a) a listed nonexportable agent shows its catalog reason, never the built-in sentence', async () => {
    // PackageCatalog.items.reason is plain text supplied by the catalog, not
    // a proxy for core type (PackageCatalog description; ruling 193 item 2).
    const reason = 'This agent has no prompt, so it cannot be exported.'
    renderPreselectedAgent(exportCatalog([
      exportItem(`agent:${id}`, 'Candidate', { exportable: false, reason, agent_kind: 'main' }),
    ]), 'Main')
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(screen.queryByText(builtInText)).toBeNull()
    expectNothingChosen()
    expect(mockAgents).toHaveBeenCalledTimes(0)
  })

  it('(b) an absent catalog agent marked core by the agents list shows core_agent_not_exportable text', async () => {
    // Built-ins are absent from PackageCatalog; Agent.type supplies core.
    renderPreselectedAgent(exportCatalog([]), 'core')
    expect(await screen.findByText(builtInText)).toBeInTheDocument()
    expect(screen.queryByText('This agent no longer exists.')).toBeNull()
    expectNothingChosen()
    expect(mockAgents).toHaveBeenCalledTimes(1)
  })

  it('(c) an absent catalog agent not marked core shows agent_not_found text', async () => {
    // Same absent ID as (b), but Agent.type is Main: ruling 193 requires the
    // exact agent_not_found text, not the general B7 gone-item notice.
    renderPreselectedAgent(exportCatalog([]), 'Main')
    expect(await screen.findByText('This agent no longer exists.')).toBeInTheDocument()
    expect(screen.queryByText(builtInText)).toBeNull()
    expectNothingChosen()
    expect(mockAgents).toHaveBeenCalledTimes(1)
  })
})

describe('Export Choose — a pending review locks the chosen rows (F-R2-2)', () => {
  it('under a pending review the chosen row stays, its change actions are disabled, and an enabled row was changeable', async () => {
    mockPlanCreate.mockImplementation(() => new Promise(() => {}))
    renderPage()
    await addAgents(['Writer'])
    expect(screen.getByRole('button', { name: 'Remove Writer from export' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Add to export' })).toBeEnabled()
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    expect(await screen.findByText('Preparing the file…')).toBeInTheDocument()
    expect(within(chosen()).getByText('Writer')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Chosen (1)' })).toBeInTheDocument()
    const remove = screen.getByRole('button', { name: 'Remove Writer from export' })
    expect(remove).toBeDisabled()
    // F-R2-2's dim-together intent survives on the chosen row's replacement
    // control: the disabled IconButton root contains its glyph and dims both.
    // Like the old row, jsdom checks the class contract, not painted pixels.
    expect(remove.querySelector('svg'), 'the glyph is inside the disabled control').not.toBeNull()
    expect(remove.className.split(/\s+/), 'root and glyph dim together when disabled').toContain('disabled:opacity-50')
    expect(screen.getByRole('button', { name: 'Add to export' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
    expect(mockPlanCreate).toHaveBeenCalledTimes(1)
    expect(mockPlanCreate).toHaveBeenCalledWith({ scope: 'pick', agent_ids: ['a-writer'], roots: [], exclude: [], types: [] })
  })
})
