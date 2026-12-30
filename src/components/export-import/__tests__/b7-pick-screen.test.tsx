// The one-screen export picker (B7-T09 screen half; FE1, epic #1094 landing 1,
// one-screen export step 3). Component: ExportPickScreen.tsx.
//
// Oracles:
// - Wireframe v2.3 screen 2 (/workspace/logs/1094/wireframe-v2/index.html,
//   img/02*.png, review-v2.3.html): one screen, a tree grouped by workspace
//   then agent, Skills and MCP servers also as their own groups, a visible
//   "Search" label, "Select all" ("Select all matches" while searching), the
//   "{n} of {m} selected" line, "N of M" on every group, a dash (mixed) on a
//   partly ticked group, the shared-row note, the keys sentence, the button
//   "Export {n} items" that is off at zero with "Pick at least one item.",
//   the no-match state "Nothing matches “{query}”" with a hint and Clear
//   search, the plan_stale notice (wording after the FE1 voice check:
//   "Your items changed since you pressed Export. Check your choice and press Export again.") shown on
//   this screen (no Review step), long groups closed.
// - Wireframe v2.3 long state (img/02i-export-long-*.png, review-v2.3.html
//   "25 agents shown at a time with Show more"): a list longer than 25 rows
//   shows 25, then a button "Show {n} more" (n = the next page, at most 25)
//   that adds the next rows; counts, ticks and Select all still cover the
//   rows not shown yet. Paging is per list, also while searching.
// - Accessibility (B7U-12, wireframe review: native elements, real labels):
//   axe-core finds no WCAG 2.1 A/AA violation on the normal and the long
//   screen (jsdom: colour contrast and the page-landmark rule off, as in
//   b2-choose.test.tsx).
// - B7U-12: a loading status line; a catalog error with a retry; "That item is
//   no longer on this install." for a preselected item that is gone.
// - B7U-06 and CA ruling 30: Export posts createPackageExportPlan once with
//   toRequest of the selection (pick from a screen, everything from Back up
//   everything); a refusal is shown on the screen with the ticks kept; the
//   page never resends by itself.
// - Q4 B, CA rulings 53, 54 and 56: nothing ticked on a normal export; the
//   entry point preselects; Memory is a child row under each agent; workspace
//   groups in catalog order under their names.
// - D1 = A (lead): the parent keeps the selection; the screen takes it back
//   (initialSelection) when Download sends the person back on plan_stale.
//
// The network edge is mocked (getPackageCatalog, createPackageExportPlan).
import type React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'
import type { PackageCatalog } from '@/lib/api/packages'

const { mockCatalog, mockPlanCreate } = vi.hoisted(() => ({
  mockCatalog: vi.fn(),
  mockPlanCreate: vi.fn(),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageCatalog: mockCatalog,
  createPackageExportPlan: mockPlanCreate,
}))

import { ExportPickScreen, EXPORT_STALE_NOTICE, showMoreText } from '../ExportPickScreen'
import type { ExportSelection } from '../exportSelection'

type Item = PackageCatalog['items'][number]

function item(ref: string, name: string, extra: Partial<Item> = {}): Item {
  const at = ref.indexOf(':')
  return { ref, kind: ref.slice(0, at), id: ref.slice(at + 1), name, exportable: true, requires: [], ...extra }
}

// The same install as b7-selection-rules.test.ts, without memory rows: the
// catalog has none yet (BE1 review), so the screen adds one per owner.
const CATALOG: PackageCatalog = {
  scopes: [
    { scope: 'pick', label: 'Pick items', available: true },
    { scope: 'everything', label: 'Everything', available: true, default_types: ['memory', 'knowledge', 'files'] },
  ],
  kinds: [
    { kind: 'agent', label_one: 'Agent', label_many: 'Agents', available: true, root_eligible: true },
    { kind: 'skill', label_one: 'Skill', label_many: 'Skills', available: true, root_eligible: true },
    { kind: 'mcp_server', label_one: 'MCP server', label_many: 'MCP servers', available: true, root_eligible: true },
    { kind: 'workspace', label_one: 'Workspace', label_many: 'Workspaces', available: true, root_eligible: true },
    { kind: 'agent_memory', label_one: 'Memory', label_many: 'Memory', available: true, include_option: 'memory' },
    { kind: 'knowledge', label_one: 'Knowledge', label_many: 'Knowledge', available: true, include_option: 'knowledge' },
    { kind: 'work_files', label_one: 'Work files', label_many: 'Work files', available: true, include_option: 'files' },
  ],
  items: [
    item('agent:writer', 'Writer', { agent_kind: 'main', requires: ['skill:pdf', 'mcp_server:files'] }),
    item('agent:helper', 'Helper', { agent_kind: 'worker', requires: ['skill:pdf'] }),
    // CA 194: built-ins are absent; keep the disabled-row scenario with an own agent.
    item('agent:unavailable', 'Unavailable writer', { agent_kind: 'main', exportable: false, reason: 'This agent has no prompt, so it cannot be exported.' }),
    item('skill:pdf', 'pdf'),
    item('skill:csv', 'csv'),
    item('mcp_server:files', 'files'),
    item('workspace:ws1', 'Marketing', { requires: ['agent:writer'] }),
    item('knowledge:ws1/docs', 'docs', { owner: 'workspace:ws1' }),
    item('work_files:ws1/work', 'Work files of Marketing', { owner: 'workspace:ws1' }),
  ],
  options: [
    { type: 'memory', label: 'Memory', description: 'Notes agents and workspaces keep.', available: true, owner_kinds: ['agent', 'workspace'] },
    { type: 'knowledge', label: 'Knowledge', description: 'Workspace knowledge.', available: true, owner_kinds: ['workspace'] },
    { type: 'files', label: 'Work files', description: 'Files in the workspace.', available: true, owner_kinds: ['workspace'] },
  ],
}

// Exportable rows: writer, helper, pdf, csv, files, ws1, docs, work files,
// and the three added Memory rows (writer, helper, ws1) = 11.
const TOTAL = 11

const PLAN = { plan_id: 'plan-1' }

function renderScreen(props: Partial<React.ComponentProps<typeof ExportPickScreen>> = {}) {
  const onPlan = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <ExportPickScreen onPlan={onPlan} {...props} />
    </QueryClientProvider>,
  )
  return { onPlan }
}

const box = (name: string) => screen.getByRole('checkbox', { name })
const boxes = (name: string) => screen.getAllByRole('checkbox', { name })
const exportButton = () => screen.getByRole('button', { name: /^Export/ })

async function loaded() {
  await screen.findByRole('checkbox', { name: 'Marketing' })
}

beforeEach(() => {
  mockCatalog.mockReset().mockResolvedValue(CATALOG)
  mockPlanCreate.mockReset().mockResolvedValue(PLAN)
})

describe('loading and errors (B7U-12)', () => {
  it('shows a status line while the catalog loads', async () => {
    mockCatalog.mockReturnValue(new Promise(() => {}))
    renderScreen()
    expect(await screen.findByText('Loading your items…')).toBeInTheDocument()
  })

  it('a catalog error shows the error with Retry, which reads the catalog again', async () => {
    mockCatalog.mockRejectedValueOnce(new ApiError(500, 'boom'))
    renderScreen()
    expect(await screen.findByText('The item list could not be loaded.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await loaded()
    expect(mockCatalog).toHaveBeenCalledTimes(2)
  })

  it('an install with nothing of its own says so and offers no Export', async () => {
    // CA 194: an install with only built-ins has no catalog items.
    mockCatalog.mockResolvedValue({ ...CATALOG, items: [] })
    renderScreen()
    expect(await screen.findByText('You have nothing of your own to export yet.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Export/ })).toBeNull()
  })
})

describe('a normal export (Q4 B)', () => {
  it('nothing ticked; Export is off with its reason; the keys sentence shows', async () => {
    renderScreen()
    await loaded()
    expect(screen.getByText('Pick what goes into one file.')).toBeInTheDocument()
    expect(screen.getAllByRole('checkbox').filter((c) => (c as HTMLInputElement).checked)).toEqual([])
    expect(exportButton()).toHaveTextContent(/^Export$/)
    expect(exportButton()).toBeDisabled()
    expect(screen.getByText('Pick at least one item.')).toBeInTheDocument()
    expect(screen.getByText(`0 of ${TOTAL} selected`)).toBeInTheDocument()
    expect(
      screen.getByText('Stored keys and passwords never go into the file. Text you wrote is copied as written, so a key pasted into it goes too.'),
    ).toBeInTheDocument()
  })

  it('the tree: workspace by name, its agent with skill, MCP server and Memory; Not in a workspace; Skills; MCP servers', async () => {
    renderScreen()
    await loaded()
    for (const name of ['Marketing', 'Writer', 'Helper', 'Not in a workspace', 'Skills', 'MCP servers', 'docs', 'Work files of Marketing', 'csv']) {
      expect(boxes(name).length).toBeGreaterThan(0)
    }
    // Memory under Writer, Helper and Marketing; pdf under Writer, Helper and Skills.
    expect(boxes('Memory')).toHaveLength(3)
    expect(boxes('pdf')).toHaveLength(3)
    expect(screen.getAllByText('Skill').length).toBeGreaterThan(0)
    expect(screen.getByText('Knowledge')).toBeInTheDocument()
    expect(
      screen.getByText('Skills and MCP servers are also listed under each agent that uses them. Ticking one ticks both.'),
    ).toBeInTheDocument()
  })

  it('a row that cannot be exported is off and shows its reason', async () => {
    renderScreen()
    await loaded()
    expect(box('Unavailable writer')).toBeDisabled()
    expect(screen.getByText('This agent has no prompt, so it cannot be exported.')).toBeInTheDocument()
  })

  it('no Main label (CA ruling 56)', async () => {
    renderScreen()
    await loaded()
    expect(screen.queryByText('Main')).toBeNull()
  })
})

describe('ticking (B7U-05, CA ruling 54)', () => {
  it('ticking an agent ticks what it uses and its Memory everywhere they show; counts and button follow', async () => {
    renderScreen()
    await loaded()
    fireEvent.click(box('Writer'))
    expect(box('Writer')).toBeChecked()
    for (const c of boxes('pdf')) expect(c).toBeChecked()
    expect(boxes('files')[0]).toBeChecked()
    expect(screen.getByText(`4 of ${TOTAL} selected`)).toBeInTheDocument()
    expect(exportButton()).toHaveTextContent('Export 4 items')
    expect(exportButton()).toBeEnabled()
    expect(screen.queryByText('Pick at least one item.')).toBeNull()
  })

  it('a partly ticked group shows the dash (mixed) and its N of M', async () => {
    renderScreen()
    await loaded()
    fireEvent.click(box('Writer'))
    expect(box('Skills')).toBePartiallyChecked()
    expect(within(screen.getByTestId('group-group:skill')).getByText('1 of 2')).toBeInTheDocument()
  })

  it('ticking a heading group ticks its rows; one row says Export 1 item', async () => {
    renderScreen()
    await loaded()
    fireEvent.click(boxes('csv')[0])
    expect(exportButton()).toHaveTextContent('Export 1 item')
    fireEvent.click(box('MCP servers'))
    expect(boxes('files')[0]).toBeChecked()
  })

  it('Select all ticks every row; unticking it clears the choice', async () => {
    renderScreen()
    await loaded()
    fireEvent.click(box('Select all'))
    expect(screen.getByText(`${TOTAL} of ${TOTAL} selected`)).toBeInTheDocument()
    fireEvent.click(box('Select all'))
    expect(screen.getByText(`0 of ${TOTAL} selected`)).toBeInTheDocument()
  })
})

describe('search (B7U-12, wireframe v2.3)', () => {
  it('has a visible Search label and filters the tree', async () => {
    renderScreen()
    await loaded()
    expect(screen.getByText('Search')).toBeInTheDocument()
    fireEvent.change(screen.getByPlaceholderText('Agents, skills, MCP servers, workspaces'), { target: { value: 'CSV' } })
    expect(boxes('csv')).toHaveLength(1)
    expect(screen.queryByRole('checkbox', { name: 'Writer' })).toBeNull()
    expect(screen.getByRole('checkbox', { name: 'Select all matches' })).toBeInTheDocument()
  })

  it('no match: the empty state with Clear search, which brings the tree back', async () => {
    renderScreen()
    await loaded()
    fireEvent.change(screen.getByPlaceholderText('Agents, skills, MCP servers, workspaces'), { target: { value: 'zzz' } })
    const empty = screen.getByTestId('pick-no-match')
    expect(within(empty).getByText('Nothing matches “zzz”')).toBeInTheDocument()
    expect(
      within(empty).getByText('Check the spelling, or search for part of a name. Skills and MCP servers are listed by name.'),
    ).toBeInTheDocument()
    fireEvent.click(within(empty).getByRole('button', { name: 'Clear search' }))
    expect(box('Marketing')).toBeInTheDocument()
  })
})

describe('groups open and close', () => {
  it('a group closes and opens by its button; Collapse all and Expand all act on every group', async () => {
    renderScreen()
    await loaded()
    const toggle = screen.getByRole('button', { name: 'Marketing', expanded: true })
    fireEvent.click(toggle)
    expect(screen.queryByRole('checkbox', { name: 'Writer' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Marketing', expanded: false })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Expand all' }))
    expect(box('Writer')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Collapse all' }))
    expect(screen.queryByRole('checkbox', { name: 'Writer' })).toBeNull()
  })

  it('a group with more than 20 rows starts closed', async () => {
    const many = Array.from({ length: 21 }, (_, n) => item(`skill:s${n}`, `skill ${n}`))
    mockCatalog.mockResolvedValue({ ...CATALOG, items: [...CATALOG.items, ...many] })
    renderScreen()
    await loaded()
    expect(screen.getByRole('button', { name: 'Skills', expanded: false })).toBeInTheDocument()
    expect(screen.queryByRole('checkbox', { name: 'csv' })).toBeNull()
  })
})

describe('entry points (Q4 B, CA rulings 30 and 53)', () => {
  it('preselect=workspace:<id>: the workspace with its agent, Memory, Knowledge and Work files', async () => {
    renderScreen({ scope: 'pick', preselect: 'workspace:ws1' })
    await loaded()
    expect(box('Marketing')).toBeChecked()
    expect(box('Writer')).toBeChecked()
    expect(box('docs')).toBeChecked()
    expect(box('Work files of Marketing')).toBeChecked()
  })

  it('a preselected item that is gone: the notice, nothing ticked', async () => {
    renderScreen({ preselect: 'agent:gone' })
    await loaded()
    expect(screen.getByText('That item is no longer on this install.')).toBeInTheDocument()
    expect(exportButton()).toBeDisabled()
  })

  it('scope=everything: every row ticked', async () => {
    renderScreen({ scope: 'everything' })
    await loaded()
    expect(exportButton()).toHaveTextContent(`Export ${TOTAL} items`)
  })
})

describe('Export (B7U-06, CA ruling 30)', () => {
  it('posts one plan request with the pick selection and hands the plan and the selection up', async () => {
    const { onPlan } = renderScreen({ preselect: 'agent:writer' })
    await loaded()
    fireEvent.click(exportButton())
    await waitFor(() => expect(onPlan).toHaveBeenCalledTimes(1))
    expect(mockPlanCreate).toHaveBeenCalledTimes(1)
    expect(mockPlanCreate.mock.calls[0][0]).toEqual({ scope: 'pick', agent_ids: ['writer'], roots: [], exclude: [], types: ['memory'] })
    const [planId, selection] = onPlan.mock.calls[0] as [string, ExportSelection]
    expect(planId).toBe('plan-1')
    expect(selection.roots).toEqual(['agent:writer'])
  })

  it('Everything posts scope everything with no roots', async () => {
    renderScreen({ scope: 'everything' })
    await loaded()
    fireEvent.click(exportButton())
    await waitFor(() => expect(mockPlanCreate).toHaveBeenCalledTimes(1))
    expect(mockPlanCreate.mock.calls[0][0]).toEqual({ scope: 'everything', agent_ids: [], exclude: [{ type: 'agent', id: 'unavailable' }] })
  })

  it('a refusal shows on the screen, keeps the ticks and is not resent', async () => {
    mockPlanCreate.mockRejectedValueOnce(new ApiError(422, 'Nothing to export.', { code: 'no_roots' }))
    const { onPlan } = renderScreen({ preselect: 'skill:csv' })
    await loaded()
    fireEvent.click(exportButton())
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(boxes('csv')[0]).toBeChecked()
    expect(onPlan).not.toHaveBeenCalled()
    expect(mockPlanCreate).toHaveBeenCalledTimes(1)
  })
})

describe('back from Download on plan_stale (D1 = A)', () => {
  it('shows the notice and restores the choice the person made', async () => {
    const kept: ExportSelection = { scope: 'pick', roots: ['skill:csv'], exclude: [], owned: {} }
    renderScreen({ notice: EXPORT_STALE_NOTICE, initialSelection: kept })
    await loaded()
    expect(screen.getByText('Your items changed since you pressed Export. Check your choice and press Export again.')).toBeInTheDocument()
    expect(boxes('csv')[0]).toBeChecked()
    expect(exportButton()).toHaveTextContent('Export 1 item')
  })
})

// A long install: 60 skills besides pdf and csv, so the Skills group lists 62
// rows (25 + 25 + 12) and the whole install has TOTAL + 60 rows.
const LONG = Array.from({ length: 60 }, (_, n) => item(`skill:x${String(n).padStart(2, '0')}`, `extra ${String(n).padStart(2, '0')}`))
const LONG_CATALOG: PackageCatalog = { ...CATALOG, items: [...CATALOG.items, ...LONG] }

function skillsGroup() {
  return within(screen.getByTestId('group-group:skill'))
}

async function openLongSkills() {
  mockCatalog.mockResolvedValue(LONG_CATALOG)
  renderScreen()
  await loaded()
  fireEvent.click(screen.getByRole('button', { name: 'Skills', expanded: false }))
}

describe('long lists: 25 rows at a time with Show more (wireframe v2.3 long state)', () => {
  it('the button text says how many rows come next', () => {
    expect(showMoreText(25)).toBe('Show 25 more')
    expect(showMoreText(12)).toBe('Show 12 more')
    expect(showMoreText(1)).toBe('Show 1 more')
  })

  it('a list of 62 rows shows 25, then 50, then all 62; the button goes when nothing is left', async () => {
    await openLongSkills()
    // pdf and csv come first in catalog order, then extra 00..extra 59.
    expect(skillsGroup().getAllByRole('checkbox')).toHaveLength(1 + 25)
    expect(skillsGroup().getByRole('checkbox', { name: 'extra 22' })).toBeInTheDocument()
    expect(skillsGroup().queryByRole('checkbox', { name: 'extra 23' })).toBeNull()
    fireEvent.click(skillsGroup().getByRole('button', { name: /^Show 25 more/ }))
    expect(skillsGroup().getAllByRole('checkbox')).toHaveLength(1 + 50)
    expect(skillsGroup().getByRole('checkbox', { name: 'extra 47' })).toBeInTheDocument()
    expect(skillsGroup().queryByRole('checkbox', { name: 'extra 48' })).toBeNull()
    fireEvent.click(skillsGroup().getByRole('button', { name: /^Show 12 more/ }))
    expect(skillsGroup().getAllByRole('checkbox')).toHaveLength(1 + 62)
    expect(skillsGroup().getByRole('checkbox', { name: 'extra 59' })).toBeInTheDocument()
    expect(skillsGroup().queryByRole('button', { name: /^Show \d+ more/ })).toBeNull()
  })

  it('the Show more button names its group for screen readers', async () => {
    await openLongSkills()
    expect(skillsGroup().getByRole('button', { name: 'Show 25 more in Skills' })).toHaveTextContent(/^Show 25 more$/)
  })

  it('a list of exactly 25 rows has no Show more', async () => {
    const few = LONG.slice(0, 23)
    mockCatalog.mockResolvedValue({ ...CATALOG, items: [...CATALOG.items, ...few] })
    renderScreen()
    await loaded()
    fireEvent.click(screen.getByRole('button', { name: 'Skills', expanded: false }))
    expect(skillsGroup().getAllByRole('checkbox')).toHaveLength(1 + 25)
    expect(screen.queryByRole('button', { name: /^Show \d+ more/ })).toBeNull()
  })

  it('counts and ticks cover the rows not shown yet', async () => {
    await openLongSkills()
    expect(screen.getByText(`0 of ${TOTAL + 60} selected`)).toBeInTheDocument()
    expect(skillsGroup().getByText('0 of 62')).toBeInTheDocument()
    fireEvent.click(box('Skills'))
    expect(skillsGroup().getByText('62 of 62')).toBeInTheDocument()
    expect(exportButton()).toHaveTextContent('Export 62 items')
    fireEvent.click(skillsGroup().getByRole('button', { name: /^Show 25 more/ }))
    expect(skillsGroup().getByRole('checkbox', { name: 'extra 40' })).toBeChecked()
  })

  it('search results are paged the same way', async () => {
    mockCatalog.mockResolvedValue(LONG_CATALOG)
    renderScreen()
    await loaded()
    fireEvent.change(screen.getByPlaceholderText('Agents, skills, MCP servers, workspaces'), { target: { value: 'extra' } })
    expect(skillsGroup().getAllByRole('checkbox')).toHaveLength(1 + 25)
    fireEvent.click(skillsGroup().getByRole('button', { name: /^Show 25 more/ }))
    expect(skillsGroup().getAllByRole('checkbox')).toHaveLength(1 + 50)
    // Select all matches still ticks every match, shown or not.
    fireEvent.click(box('Select all matches'))
    expect(screen.getByText(`60 of ${TOTAL + 60} selected`)).toBeInTheDocument()
  })
})

type AxeApi = typeof import('axe-core')

// axe in jsdom, the rule set of b2-choose.test.tsx: WCAG 2.1 A and AA, colour
// contrast (no layout engine) and the page-landmark rule (a screen, not a page)
// off. One line per violation, so a failure names the rule and the element.
async function axeViolations(root: Element): Promise<string[]> {
  const loaded: unknown = await import('axe-core')
  const axe = ((loaded as { default?: AxeApi }).default ?? loaded) as AxeApi
  const results = await axe.run(root, {
    runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'] },
    rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
  })
  return results.violations.map((v) => `${v.id} (${v.impact}): ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
}

describe('accessibility (axe, WCAG 2.1 A and AA)', () => {
  it('the normal screen with a partly ticked group has no violation', async () => {
    renderScreen()
    await loaded()
    fireEvent.click(box('Writer'))
    expect(await axeViolations(document.body)).toEqual([])
  })

  it('the long screen with Show more, and the no-match state, have no violation', async () => {
    await openLongSkills()
    expect(await axeViolations(document.body)).toEqual([])
    fireEvent.change(screen.getByPlaceholderText('Agents, skills, MCP servers, workspaces'), { target: { value: 'zzz' } })
    expect(await axeViolations(document.body)).toEqual([])
  })
})
