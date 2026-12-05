import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createElement, type ComponentType } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Books, Brain, Buildings, FolderOpen, HardDrives, PuzzlePiece, Robot, X, type Icon } from '@phosphor-icons/react'
import type { PackageCatalog, PackageExportPlan, PackageExportPlanRequest } from '@/lib/api/generated/openapi-types'

/**
 * Independent step-4 RED, #1094. There is NO written step-4 spec section.
 * Sources (absolute paths and line numbers are in the RED report/plan):
 * F = founder-export-wireframe-b-final, 2026-12-04, lines 4–6.
 * CA = 2026-12-03-ca-1094-b3-b5-rulings: 30/105, 54/158, 61/175,
 *      62/177 (casing superseded by F), 68/204–206, 83/277–287 (including v3).
 * CA83 supersedes client-derived file totals and the old per-row file captions.
 * Mock-only copy is not an oracle; remaining literal patterns also occur in WF prose.
 * BASE = spec-base.md S5/370–381, 561; B7 = B7A-05/169.
 * WF = /workspace/logs/1094/wireframe-v2.6/index.html.
 * DRAW = /workspace/wt/a-1094-wire/src/wf/ExportAdd26.tsx, ONLY 166–330.
 *
 * REAL: wizard, Chosen screen, all selection/picker helpers, controls, icons,
 * router and query client. Only HTTP is replaced. No FE1 production bodies or
 * other export/import authors' tests were read; no assertions use their output.
 * The existence binder is fatal, not an import error, skip, stub or fake green.
 * GREEN and production mutations/Proof-of-failability are deferred to CHECK.
 */

// A missing glob entry is an explicit assertion failure in EACH collected case.
// Once present, a broken module import is allowed to fail; no catch masks it.
const chosenModules = import.meta.glob<{ ExportChosenScreen: ComponentType }>('./ExportChosenScreen.tsx')

async function requireChosen(source: string) {
  const load = chosenModules['./ExportChosenScreen.tsx']
  if (!load) {
    throw new Error(`BLOCKED: ExportChosenScreen not implemented — required by #1094 step-4 ${source}; expected a real Chosen screen, found no module`)
  }
  const loaded = await load()
  expect(loaded, 'The real Chosen component must be exported, not replaced by a test stand-in').toHaveProperty('ExportChosenScreen')
}

type CatalogItem = PackageCatalog['items'][number]
// not-wire-format: local test HTTP observation, not an application wire declaration.
type ObservedHttp = { method: string; path: string }
let catalog: PackageCatalog
let requests: ObservedHttp[]
let plans: PackageExportPlanRequest[]
let planResponse: PackageExportPlan
let unexpected: string[]
let client: QueryClient | undefined
let user: ReturnType<typeof userEvent.setup>

function item(kind: string, id: string, name: string, extra: Partial<CatalogItem> = {}): CatalogItem {
  return { ref: `${kind}:${id}`, kind, id, name, exportable: true, requires: [], ...extra }
}

// Fixture identities are author-chosen. Relationships, not matching names, bind parts.
function graphItems(): CatalogItem[] {
  return [
    item('agent', 'atlas', 'Atlas', { agent_kind: 'worker', requires: ['skill:outline', 'connector:lookup'] }),
    item('agent_memory', 'agent/atlas', 'Agent memory', { owner: 'agent:atlas' }),
    item('skill', 'outline', 'Outline'),
    item('connector', 'lookup', 'Lookup'),
    item('workspace', 'orchard', 'Orchard', { requires: ['agent:lyra'] }),
    item('agent_memory', 'workspace/orchard', 'Shared memory', { owner: 'workspace:orchard' }),
    item('knowledge', 'orchard/library', 'Knowledge', { owner: 'workspace:orchard' }),
    item('work_files', 'orchard/files', 'Work files', { owner: 'workspace:orchard' }),
    item('agent', 'lyra', 'Lyra', { agent_kind: 'worker', requires: ['skill:review', 'connector:archive'] }),
    item('agent_memory', 'agent/lyra', 'Agent memory', { owner: 'agent:lyra' }),
    item('skill', 'review', 'Review'),
    item('connector', 'archive', 'Archive'),
    // These decoys must NOT become parts just because they share kind/name text.
    item('agent', 'unrelated', 'Unrelated', { agent_kind: 'worker' }),
    item('skill', 'decoy', 'Atlas decoy'),
    item('agent_memory', 'agent/unrelated', 'Unrelated memory', { owner: 'agent:unrelated' }),
  ]
}

function makeCatalog(items: CatalogItem[] = graphItems()): PackageCatalog {
  return {
    scopes: [
      { scope: 'pick', label: 'Pick items', available: true },
      { scope: 'everything', label: 'Everything', available: true, default_types: ['memory', 'knowledge', 'files'] },
    ],
    kinds: [
      { kind: 'workspace', label_one: 'Workspace', label_many: 'Workspaces', available: true, root_eligible: true },
      { kind: 'agent', label_one: 'Agent', label_many: 'Agents', available: true, root_eligible: true },
      { kind: 'skill', label_one: 'Skill', label_many: 'Skills', available: true, root_eligible: true },
      { kind: 'connector', label_one: 'MCP server', label_many: 'MCP servers', available: true, root_eligible: true },
      { kind: 'agent_memory', label_one: 'Agent memory', label_many: 'Memory', available: true, root_eligible: false, include_option: 'memory' },
      { kind: 'knowledge', label_one: 'Knowledge', label_many: 'Knowledge', available: true, root_eligible: false, include_option: 'knowledge' },
      { kind: 'work_files', label_one: 'Work files', label_many: 'Work files', available: true, root_eligible: false, include_option: 'files' },
    ],
    items,
    options: [
      { type: 'memory', label: 'Memory', description: 'Agent and shared memory.', available: true, owner_kinds: ['agent', 'workspace'], default_on: true },
      { type: 'knowledge', label: 'Knowledge', description: 'Workspace knowledge.', available: true, owner_kinds: ['workspace'], default_on: true },
      { type: 'files', label: 'Work files', description: 'Workspace work files.', available: true, owner_kinds: ['workspace'], default_on: true },
    ],
  }
}

// Literal server answers, never a second selection resolver. Request assertions
// inspect OUTGOING JSON; C03 separately checks counts from its fixed server rows.
const PLAN: PackageExportPlan = {
  plan_id: '568b91e4-6904-46ce-a292-042c94fb55ae',
  created_at: '2026-12-04T20:00:00Z',
  expires_at: '2099-12-04T20:30:00Z',
  scope: 'pick', elements: [], items: [], left_out: [], needs_secrets: [],
  disclosures: [], file_name: 'chosen.omnpkg', size_estimate_bytes: 0, entry_count: 0,
}

beforeEach(() => {
  document.cookie = 'csrf=chosen-screen-test; path=/'
  catalog = makeCatalog()
  requests = []
  plans = []
  planResponse = PLAN
  unexpected = []
  user = userEvent.setup()
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = input instanceof Request ? input : undefined
    const path = new URL(request?.url ?? String(input), 'http://localhost').pathname
    const method = (init?.method ?? request?.method ?? 'GET').toUpperCase()
    requests.push({ method, path })
    const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
      status, headers: { 'Content-Type': 'application/json' },
    })
    if (method === 'GET' && path === '/api/v1/packages/catalog') return json(catalog)
    if (method === 'POST' && path === '/api/v1/packages/export/plan') {
      const body = typeof init?.body === 'string' ? init.body : await request?.text()
      if (!body) throw new Error('Expected the real export plan request to contain JSON')
      plans.push(JSON.parse(body) as PackageExportPlanRequest)
      return json(planResponse, 201)
    }
    if (method === 'GET' && path === `/api/v1/packages/export/plan/${planResponse.plan_id}`) return json(planResponse)
    unexpected.push(`${method} ${path}`)
    throw new Error(`Unexpected HTTP boundary: ${method} ${path}`)
  }))
})

afterEach(() => {
  cleanup()
  client?.clear()
  client = undefined
  vi.unstubAllGlobals()
  document.cookie = 'csrf=; max-age=0; path=/'
  document.cookie = '__Host-csrf=; max-age=0; path=/'
  expect(unexpected, 'Search and screen-only edits must not invent endpoints or write install state').toEqual([])
})

async function start(source: string, items?: CatalogItem[]) {
  await requireChosen(source)
  if (items) catalog = makeCatalog(items)
  const { ExportWizard } = await import('./ExportWizard')
  client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  // Only the existing prop NAME was bound. No production function body was read.
  const root = createRootRoute({ component: () => <ExportWizard search={{}} /> })
  const router = createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ['/'] }) })
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
  await screen.findByRole('button', { name: 'Add to export' })
}

function escaped(value: string) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

async function openPicker() {
  await user.click(screen.getByRole('button', { name: 'Add to export' }))
  return screen.findByRole('dialog', { name: 'Add to export' })
}

function addButton(dialog: HTMLElement) {
  // WF81/97 documents Add (with a count); unrelated Add back cannot match.
  // Count copy is optional; the exact resulting chosen/root sets are asserted.
  return within(dialog).getByRole('button', { name: /^Add(?: \d+ items?)?$/ })
}

async function commitPicker(dialog: HTMLElement) {
  expect(addButton(dialog), 'An in-range nonempty selection must be addable').toBeEnabled()
  await user.click(addButton(dialog))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Add to export' })).not.toBeInTheDocument())
}

async function choose(...names: string[]) {
  const dialog = await openPicker()
  for (const name of names) {
    const matches = within(dialog).getByRole('list', { name: 'Matches' })
    const row = within(matches).getByText(name, { exact: true }).closest('li')
    if (!row) throw new Error(`Expected catalog match ${name} to occupy its own list row`)
    await user.click(within(row).getByRole('checkbox', { name: new RegExp(`^${escaped(name)}(?:\\s|$)`) }))
  }
  await commitPicker(dialog)
}

function chosenList() {
  return screen.getByRole('list', { name: 'Chosen items' })
}

function assertChosen(names: string[]) {
  expect(screen.getByRole('heading', { name: `Chosen (${names.length})` })).toBeVisible()
  if (names.length === 0) {
    expect(screen.queryByRole('list', { name: 'Chosen items' })).not.toBeInTheDocument()
    return
  }
  const rows = Array.from(chosenList().children)
  const actual = rows.map(row => row.querySelector('button[aria-label^="Remove "]')?.getAttribute('aria-label'))
  expect(actual.sort(), 'Chosen roots must be the exact items added, with no promoted dependencies').toEqual(
    names.map(name => `Remove ${name} from export`).sort(),
  )
  expect(within(chosenList()).queryAllByRole('checkbox'), 'Chosen rows use X, not selection checkboxes').toHaveLength(0)
}

async function showParts(name: string) {
  const row = remove(name).closest('li')
  if (!row) throw new Error(`Expected chosen owner ${name} to occupy a list row`)
  // Bind the public expand/collapse state, not the mock's exact button wording.
  const toggle = within(row).getAllByRole('button').find(button => button.hasAttribute('aria-expanded'))
  if (!toggle) throw new Error(`Expected an accessible Comes with it toggle for ${name}`)
  if (toggle.getAttribute('aria-expanded') !== 'true') await user.click(toggle)
  expect(toggle).toHaveAttribute('aria-expanded', 'true')
}

function remove(name: string) {
  return screen.getByRole('button', { name: `Remove ${name} from export` })
}

function partRemove(owner: string, label: string) {
  const row = remove(owner).closest('li')
  if (!row) throw new Error(`Expected chosen owner ${owner} to occupy a list row`)
  // The sources fix the part and its action, not the full accessible wording.
  return within(row).getByRole('button', { name: new RegExp(`^(?:Remove|Leave out) ${escaped(label)}\\b`) })
}

async function exportRequest() {
  await user.click(screen.getByRole('button', { name: /^Export(?: \d+ items?)?$/ }))
  await waitFor(() => expect(plans, 'Export must submit exactly one real review request').toHaveLength(1))
  return plans[0]
}

function rootRefs(request: PackageExportPlanRequest) {
  // The contract permits agent_ids and/or roots. Compare their complete union,
  // retaining duplicates so that sending the same root twice cannot pass.
  return [
    ...request.agent_ids.map(id => `agent:${id}`),
    ...(request.roots ?? []).map(ref => `${ref.type}:${ref.id}`),
  ].sort()
}

function visibleMatchNames(dialog: HTMLElement, items: CatalogItem[]) {
  const list = within(dialog).queryByRole('list', { name: 'Matches' })
  if (!list) return []
  return within(list).getAllByRole('listitem')
    .filter(row => within(row).queryByRole('checkbox'))
    .map(row => items.find(entry => within(row).queryByText(entry.name, { exact: true }))?.name ?? '<unnamed match>')
}

async function selectAll(dialog: HTMLElement, count: number) {
  await user.click(within(dialog).getByRole('button', { name: `Select all ${count} matches` }))
}

function skills(count: number, prefix = 'Skill'): CatalogItem[] {
  return Array.from({ length: count }, (_, index) => {
    const number = String(index + 1).padStart(3, '0')
    return item('skill', `${prefix.toLowerCase()}-${number}`, `${prefix} ${number}`)
  })
}

function shapes(svg: Element) {
  return Array.from(svg.querySelectorAll('path,line,rect,circle,ellipse,polyline,polygon')).map(part =>
    `${part.tagName}:${Array.from(part.attributes).filter(a => !['fill', 'stroke', 'opacity', 'stroke-width'].includes(a.name))
      .map(a => `${a.name}=${a.value}`).sort().join(';')}`,
  ).join('|')
}

function assertIcon(container: HTMLElement, IconFamily: Icon) {
  // WF31–39 specifies the FAMILY, not the weight. Accept every public weight,
  // comparing actual vector shapes, not a class/test-id/name invented by FE1.
  const families = (['thin', 'light', 'regular', 'bold', 'fill', 'duotone'] as const).map(weight => {
    const holder = document.createElement('div')
    holder.innerHTML = renderToStaticMarkup(createElement(IconFamily, { weight }))
    return shapes(holder.querySelector('svg')!)
  })
  const icons = Array.from(container.querySelectorAll('svg'))
  const matching = icons.filter(svg => families.includes(shapes(svg)))
  expect(matching, 'The documented type icon family must be beside the visible type label').toHaveLength(1)
  expect(matching[0], 'Type icons are decorative because the visible words carry the meaning').toHaveAttribute('aria-hidden', 'true')
}

function lineForRemove(name: string) {
  const line = remove(name).parentElement
  if (!line) throw new Error(`Expected a visible row containing Remove ${name} from export`)
  return line
}

function assertLimitExplanation(container: HTMLElement, remaining?: number) {
  // WF101–106 specifies the facts and way forward, not an entire sentence.
  // Find their smallest common text container without inventing a CSS/test ID.
  const candidates = Array.from(container.querySelectorAll('*')).filter(node =>
    /\b500\b/.test(node.textContent ?? '') && /Back up everything/.test(node.textContent ?? ''),
  )
  const lines = candidates.filter(node => !candidates.some(other => other !== node && node.contains(other)))
  expect(lines, 'A visible limit explanation must state 500 and point to Back up everything').toHaveLength(1)
  expect(lines[0]).toBeVisible()
  expect(lines[0]).toHaveTextContent(/\b(?:most|maximum|limit|up to)\b/i)
  if (remaining !== undefined) {
    expect(lines[0], 'The explanation must state the exact remaining room, not merely repeat the limit')
      .toHaveTextContent(new RegExp(
        `(?:\\b(?:add|choose|select)(?:\\s+up to|\\s+at most)?\\s+${remaining}\\b|\\b${remaining}\\s+(?:more|remaining)\\b|\\b(?:room|remaining)\\s*(?:for\\s+)?${remaining}\\b)`,
        'i',
      ))
  }
}

describe('#1094 step-4 Chosen screen — independent decision-derived RED', () => {
  it('C01 empty selection cannot export and has an enabled Add action [WF79,CA68]', async () => {
    await start('WF79; CA68')
    assertChosen([])
    expect(screen.getByRole('button', { name: 'Add to export' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
    expect(plans).toEqual([])
  })

  it('C02 Add produces exactly the chosen roots without Chosen checkboxes [F4,WF50,DRAW171,196]', async () => {
    await start('F4; WF50; DRAW171,196')
    await choose('Atlas', 'Orchard')
    assertChosen(['Atlas', 'Orchard'])
    expect(plans, 'Adding is screen-only, not an export').toEqual([])
  })

  it('C03 catalog parts exclude decoys, but file counts use only returned plan rows [CA61/68/83,WF126/137]', async () => {
    await start('CA61/68/83; WF126/137')
    // A catalog can go stale. Atlas was requested but the server left it out.
    // CA83: t=4 returned rows, n=1 matching a request root, m=4-1=3.
    // Neither the catalog closure (12), selected roots (2), legacy elements (0)
    // nor bundle entry_count (17, a different unit) is the file-item count.
    planResponse = {
      ...PLAN,
      entry_count: 17,
      items: [
        { ref: 'workspace:orchard', kind: 'workspace', kind_label: 'Workspaces', source_id: 'orchard', name: 'Orchard', action: 'export' },
        { ref: 'agent_memory:workspace/orchard', kind: 'agent_memory', kind_label: 'Memory', source_id: 'workspace/orchard', name: 'Shared memory', action: 'export', owner: 'workspace:orchard' },
        { ref: 'knowledge:orchard/library', kind: 'knowledge', kind_label: 'Knowledge', source_id: 'orchard/library', name: 'Knowledge', action: 'export', owner: 'workspace:orchard' },
        { ref: 'work_files:orchard/files', kind: 'work_files', kind_label: 'Work files', source_id: 'orchard/files', name: 'Work files', action: 'export', owner: 'workspace:orchard' },
      ],
      left_out: [{ type: 'agent', reason: 'not_installed', ref: 'agent:atlas', message: 'Atlas is no longer installed.' }],
    }
    await choose('Atlas', 'Orchard')
    await showParts('Atlas')
    await showParts('Orchard')
    for (const name of ['Outline', 'Lookup', 'Lyra', 'Review', 'Archive', 'Shared memory', 'Knowledge', 'Work files']) {
      expect(within(chosenList()).getByText(name, { exact: true }), `Catalog-linked part ${name} must appear`).toBeVisible()
    }
    expect(within(chosenList()).getAllByText('Agent memory', { exact: true })).toHaveLength(2)
    expect(within(chosenList()).queryByText('Atlas decoy', { exact: true })).not.toBeInTheDocument()
    expect(chosenList(), 'An unrelated catalog item must not appear as a part, included or left out')
      .not.toHaveTextContent(/Atlas decoy/)
    expect(within(chosenList()).queryByText('Unrelated memory', { exact: true })).not.toBeInTheDocument()
    expect(screen.queryByText(/\b\d+ items? (?:go|goes) into the file\b/), 'File totals are unknown until a server review answers').not.toBeInTheDocument()
    const request = await exportRequest()
    expect(rootRefs(request)).toEqual(['agent:atlas', 'workspace:orchard'])
    // The prose pattern is independently documented in WF137, not mock-only.
    expect(await screen.findByText('1 chosen, and 3 that come with them: 4 items go into the file.')).toBeVisible()
  })

  it('C04 X removes only its chosen root without deleting install data [F5,CA68,DRAW213–215]', async () => {
    await start('F5; CA68; DRAW213–215')
    await choose('Outline', 'Review')
    assertIcon(remove('Outline'), X)
    await user.click(remove('Outline'))
    assertChosen(['Review'])
    expect(screen.queryByRole('alertdialog'), 'Removing from an export must not ask to delete the real item').not.toBeInTheDocument()
    expect(requests, 'Remove is a screen-only edit').toEqual([{ method: 'GET', path: '/api/v1/packages/catalog' }])
  })

  it('C05 Undo restores the exact removed root, not an import [CA68,WF76,DRAW185–186]', async () => {
    await start('CA68; WF76; DRAW185–186')
    await choose('Outline', 'Review')
    await user.click(remove('Outline'))
    expect(screen.getByText('Removed Outline from export.')).toBeVisible()
    assertChosen(['Review'])
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    assertChosen(['Outline', 'Review'])
    const request = await exportRequest()
    expect(request.scope).toBe('pick')
    expect(rootRefs(request)).toEqual(['skill:outline', 'skill:review'])
    expect(request.exclude ?? []).toEqual([])
  })

  it('C06 leaving out Work files keeps its owner and Add back restores the part [CA68(3),B7A-05,WF70]', async () => {
    await start('CA68(3); B7A-05/169; WF70')
    await choose('Orchard')
    await showParts('Orchard')
    await user.click(partRemove('Orchard', 'Work files'))
    assertChosen(['Orchard'])
    expect(screen.getByText('Left out: Work files of Orchard')).toBeVisible()
    expect(screen.queryByRole('button', { name: /^(?:Remove|Leave out) Work files\b/ })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Add back' }))
    expect(partRemove('Orchard', 'Work files')).toBeVisible()
    expect(screen.queryByText('Left out: Work files of Orchard')).not.toBeInTheDocument()
    const request = await exportRequest()
    expect(request.scope).toBe('pick')
    expect(rootRefs(request)).toEqual(['workspace:orchard'])
    expect(request.exclude ?? []).toEqual([])
  })

  it('C07 Undo of an owned-part removal restores the exact export selection [CA68/83,WF70/76]', async () => {
    await start('CA68/83; WF70/76')
    await choose('Orchard')
    await showParts('Orchard')
    await user.click(partRemove('Orchard', 'Work files'))
    expect(screen.getByText('Left out: Work files of Orchard')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect(partRemove('Orchard', 'Work files')).toBeVisible()
    expect(screen.queryByText('Left out: Work files of Orchard')).not.toBeInTheDocument()
    const request = await exportRequest()
    expect(request.scope).toBe('pick')
    expect(rootRefs(request)).toEqual(['workspace:orchard'])
    expect(request.exclude ?? [], 'Undo must remove the owned-part exclusion, not only redraw the row').toEqual([])
    expect([...(request.types ?? [])].sort(), 'Undo retains all three owned-part options').toEqual(['files', 'knowledge', 'memory'])
  })

  it('C08 one owned-memory exclusion leaves the other owner included and sends scope pick [CA30/54/68,BASE375,B7A-05]', async () => {
    await start('CA30/54/68; BASE375/561; B7A-05/169')
    await choose('Atlas', 'Lyra')
    await showParts('Atlas')
    await showParts('Lyra')
    await user.click(partRemove('Atlas', 'Agent memory'))
    assertChosen(['Atlas', 'Lyra'])
    const request = await exportRequest()
    expect(request.scope, 'Normal Export must never send the legacy agents scope').toBe('pick')
    expect(rootRefs(request)).toEqual(['agent:atlas', 'agent:lyra'])
    expect(request.exclude, 'Only the named owned ref, not the owner or every memory, is excluded').toEqual([
      { type: 'agent_memory', id: 'agent/atlas' },
    ])
    expect(request.types).toEqual(['memory'])
  })

  it('C09 the workspace store is Shared memory in sentence case, never Workspace memory [F5,CA62,WF52]', async () => {
    await start('F5; CA62; WF52')
    await choose('Orchard')
    await showParts('Orchard')
    expect(screen.getByText('Shared memory', { exact: true })).toBeVisible()
    expect(screen.queryByText('Shared Memory', { exact: true })).not.toBeInTheDocument()
    expect(screen.queryByText('Workspace memory', { exact: true })).not.toBeInTheDocument()
  })

  it.each([
    ['Workspace', 'Orchard', 'Orchard', Buildings],
    ['Agent', 'Atlas', 'Atlas', Robot],
    ['Skill', 'Outline', 'Outline', PuzzlePiece],
    ['MCP server', 'Lookup', 'Lookup', HardDrives],
    ['Agent memory', 'Atlas', 'Agent memory', Brain],
    ['Shared memory', 'Orchard', 'Shared memory', Brain],
    ['Knowledge', 'Orchard', 'Knowledge', Books],
    ['Work files', 'Orchard', 'Work files', FolderOpen],
  ] as const)('C10 %s has its documented decorative icon beside its label [F6,WF31–43]', async (label, root, part, IconFamily) => {
    await start(`F6; WF31–43 (${label})`)
    await choose(root)
    if (root !== part) await showParts(root)
    const line = root === part ? lineForRemove(root) : partRemove(root, part).parentElement
    if (!line) throw new Error(`Expected the type label ${label} to have a visible row`)
    expect(within(line).getByText(label, { exact: true })).toBeVisible()
    assertIcon(line, IconFamily)
  })

  it('C11 one Add dialog searches the full catalog, not a second tree picker [CA61/68,DRAW239–269]', async () => {
    const items = [item('agent', 'orchard-agent', 'Orchard helper'), item('skill', 'orchard-notes', 'Orchard notes'), item('workspace', 'orchard', 'Orchard'), item('skill', 'other', 'Other')]
    await start('CA61/68; DRAW239–269', items)
    const dialog = await openPicker()
    expect(screen.getAllByRole('dialog')).toHaveLength(1)
    expect(screen.queryAllByRole('tree')).toHaveLength(0)
    await user.type(within(dialog).getByRole('textbox', { name: 'Search' }), 'Orchard')
    expect(visibleMatchNames(dialog, items).sort()).toEqual(['Orchard', 'Orchard helper', 'Orchard notes'])
    expect(requests, 'Search filters the loaded catalog without a new search request').toEqual([{ method: 'GET', path: '/api/v1/packages/catalog' }])
  })

  it('C12 Kind narrows a search to the exact skill matches [CA68,DRAW248–253]', async () => {
    const items = [item('agent', 'same-agent', 'Same agent'), item('skill', 'same-skill', 'Same skill'), item('connector', 'same-server', 'Same server'), item('workspace', 'same-workspace', 'Same workspace')]
    await start('CA68; DRAW248–253', items)
    const dialog = await openPicker()
    await user.type(within(dialog).getByRole('textbox', { name: 'Search' }), 'Same')
    await user.click(within(dialog).getByRole('button', { name: 'Skills' }))
    expect(visibleMatchNames(dialog, items)).toEqual(['Same skill'])
    expect(within(dialog).getByRole('group', { name: 'Kind' })).toBeVisible()
  })

  it('C13 no search match cannot add anything or alter Chosen [CA68,DRAW254–259,322]', async () => {
    await start('CA68; DRAW254–259,322')
    const dialog = await openPicker()
    await user.type(within(dialog).getByRole('textbox', { name: 'Search' }), 'zz-no-such-name')
    expect(visibleMatchNames(dialog, catalog.items)).toEqual([])
    expect(within(dialog).queryAllByRole('checkbox')).toHaveLength(0)
    expect(addButton(dialog)).toBeDisabled()
    await user.click(addButton(dialog))
    expect(plans).toEqual([])
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    assertChosen([])
  })

  it.each([0, 1, 24, 25, 26, 50, 51])('C14 paging exposes at most 25 of %i matches before Show more [CA68,DRAW264,273,303]', async count => {
    // 0/1 lower edge; 24/25/26 page boundary; 50/51 second-page boundary.
    const items = skills(count)
    await start(`CA68; DRAW264,273,303 (${count} matches)`, items)
    const dialog = await openPicker()
    expect(visibleMatchNames(dialog, items)).toEqual(items.slice(0, 25).map(entry => entry.name))
    if (count > 25) {
      // CA83 permits match numbers, but does not require them in button copy.
      await user.click(within(dialog).getByRole('button', { name: /^Show(?: \d+)? more$/ }))
      expect(visibleMatchNames(dialog, items)).toEqual(items.slice(0, 50).map(entry => entry.name))
      if (count === 51) {
        await user.click(within(dialog).getByRole('button', { name: /^Show(?: \d+)? more$/ }))
        expect(visibleMatchNames(dialog, items)).toEqual(items.map(entry => entry.name))
      }
    }
    expect(within(dialog).queryByRole('button', { name: /^Show(?: \d+)? more$/ })).not.toBeInTheDocument()
  })

  it('C15 Select all includes the 26th match that was not displayed [CA68,WF97,DRAW267–269]', async () => {
    const items = skills(26)
    await start('CA68; WF97; DRAW267–269', items)
    const dialog = await openPicker()
    expect(visibleMatchNames(dialog, items)).toHaveLength(25)
    expect(within(dialog).queryByText('Skill 026', { exact: true })).not.toBeInTheDocument()
    await selectAll(dialog, 26)
    await commitPicker(dialog)
    assertChosen(items.map(entry => entry.name))
    const request = await exportRequest()
    expect(request.scope).toBe('pick')
    expect(rootRefs(request)).toEqual(items.map(entry => entry.ref).sort())
  })

  it.each([499, 500])('C16 exactly %i chosen items are accepted; Add stops only at 500 [CA68(1),BASE370/561,WF104]', async count => {
    const items = skills(count)
    await start(`CA68(1); BASE370/561; WF104 (${count} chosen)`, items)
    const dialog = await openPicker()
    await selectAll(dialog, count)
    await commitPicker(dialog)
    assertChosen(items.map(entry => entry.name))
    const add = screen.getByRole('button', { name: 'Add to export' })
    if (count === 499) {
      expect(add).toBeEnabled()
    } else {
      expect(add).toBeDisabled()
      assertLimitExplanation(document.body)
      await user.click(add)
      expect(screen.queryByRole('dialog', { name: 'Add to export' })).not.toBeInTheDocument()
      await user.click(remove('Skill 001'))
      expect(screen.getByRole('button', { name: 'Add to export' })).toBeEnabled()
      expect(screen.getByRole('heading', { name: 'Chosen (499)' })).toBeVisible()
      await user.click(screen.getByRole('button', { name: 'Undo' }))
    }
    const request = await exportRequest()
    expect(request.scope).toBe('pick')
    expect(rootRefs(request)).toEqual(items.map(entry => entry.ref).sort())
  })

  it('C17 Select all 501 is refused visibly, never truncated silently to 500 [CA68(1),WF103,DRAW310–324]', async () => {
    await start('CA68(1); WF103; DRAW310–324', skills(501))
    const dialog = await openPicker()
    await selectAll(dialog, 501)
    expect(addButton(dialog)).toBeDisabled()
    assertLimitExplanation(dialog, 500)
    await user.click(addButton(dialog))
    expect(screen.getByRole('dialog', { name: 'Add to export' })).toBeVisible()
    expect(plans).toEqual([])
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    assertChosen([])
  })

  it('C18 499 plus two is refused, while 499 plus one reaches 500 [CA68(1),WF103,DRAW313]', async () => {
    const batch = skills(499, 'Batch')
    const extra = skills(2, 'Extra')
    await start('CA68(1); WF103; DRAW313 (remaining room)', [...batch, ...extra])
    let dialog = await openPicker()
    await user.type(within(dialog).getByRole('textbox', { name: 'Search' }), 'Batch')
    await selectAll(dialog, 499)
    await commitPicker(dialog)
    dialog = await openPicker()
    const search = within(dialog).getByRole('textbox', { name: 'Search' })
    await user.clear(search)
    await user.type(search, 'Extra')
    await selectAll(dialog, 2)
    expect(addButton(dialog)).toBeDisabled()
    assertLimitExplanation(dialog, 1)
    await user.click(within(dialog).getByRole('checkbox', { name: /^Extra 002(?:\s|$)/ }))
    await commitPicker(dialog)
    assertChosen([...batch.map(entry => entry.name), 'Extra 001'])
    expect(screen.getByRole('button', { name: 'Add to export' })).toBeDisabled()
    const request = await exportRequest()
    expect(rootRefs(request)).toEqual([...batch.map(entry => entry.ref), 'skill:extra-001'].sort())
  })

  it('C19 an already-chosen match has no second checkbox and exports once [WF81/136,DRAW278–286,BASE374]', async () => {
    await start('WF81/136; DRAW278–286; BASE374')
    await choose('Outline')
    const dialog = await openPicker()
    await user.type(within(dialog).getByRole('textbox', { name: 'Search' }), 'Outline')
    expect(within(dialog).getByText('Already chosen', { exact: true })).toBeVisible()
    expect(within(dialog).queryAllByRole('checkbox')).toHaveLength(0)
    expect(addButton(dialog)).toBeDisabled()
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    assertChosen(['Outline'])
    const request = await exportRequest()
    expect(request.scope).toBe('pick')
    expect(rootRefs(request)).toEqual(['skill:outline'])
  })

  it('C20 Kind filter and search matches each retain their type icon and word [F6,WF31,DRAW249–251,294–297]', async () => {
    await start('F6; WF31; DRAW249–251,294–297')
    const dialog = await openPicker()
    for (const [label, IconFamily] of [['Workspaces', Buildings], ['Agents', Robot], ['Skills', PuzzlePiece], ['MCP servers', HardDrives]] as const) {
      assertIcon(within(dialog).getByRole('button', { name: label }), IconFamily)
    }
    const matches = within(dialog).getByRole('list', { name: 'Matches' })
    for (const [name, label, IconFamily] of [['Orchard', 'Workspace', Buildings], ['Atlas', 'Agent', Robot], ['Outline', 'Skill', PuzzlePiece], ['Lookup', 'MCP server', HardDrives]] as const) {
      const match = within(matches).getByText(name, { exact: true }).closest('li')
      if (!match) throw new Error(`Expected the catalog match ${name} to occupy its own row`)
      expect(match).toHaveTextContent(new RegExp(`\\b${escaped(label)}\\b`))
      assertIcon(match, IconFamily)
    }
  })

  it('C21 captions count only each row own parts, including a shared part, never a file share [CA83 v3]', async () => {
    const items = [
      item('agent', 'solo', 'Solo', { agent_kind: 'worker' }),
      item('agent', 'first', 'First', { agent_kind: 'worker', requires: ['skill:shared'] }),
      item('agent', 'second', 'Second', { agent_kind: 'worker', requires: ['skill:shared', 'connector:local'] }),
      item('skill', 'shared', 'Shared toolkit'),
      item('connector', 'local', 'Local lookup'),
    ]
    await start('CA83 v3/287; CA85 C-4 (no synthetic memory)', items)
    await choose('Solo', 'First', 'Second')
    assertChosen(['Solo', 'First', 'Second'])
    const solo = remove('Solo').closest('li')
    const first = remove('First').closest('li')
    const second = remove('Second').closest('li')
    if (!solo || !first || !second) throw new Error('Expected each chosen root to occupy its own row')
    expect(within(solo).queryByText(/^\d+ comes? with it$/), 'Zero parts has no caption; the root itself is not a part').not.toBeInTheDocument()
    expect(within(first).getByText('1 comes with it', { exact: true })).toBeVisible()
    expect(within(second).getByText('2 come with it', { exact: true })).toBeVisible()
    await showParts('First')
    await showParts('Second')
    expect(partRemove('First', 'Shared toolkit')).toBeVisible()
    expect(partRemove('Second', 'Shared toolkit')).toBeVisible()
    expect(partRemove('Second', 'Local lookup')).toBeVisible()
    // One root removal plus exactly the captioned part removals in each row.
    expect(within(first).getAllByRole('button', { name: /^(?:Remove|Leave out) / })).toHaveLength(2)
    expect(within(second).getAllByRole('button', { name: /^(?:Remove|Leave out) / })).toHaveLength(3)
    expect(within(chosenList()).queryByText(/\bitems? in the file\b/), 'Per-row captions must never imply a share of the file total').not.toBeInTheDocument()
    expect(within(chosenList()).queryByText('Agent memory', { exact: true }), 'Missing server memory rows must not be invented').not.toBeInTheDocument()
  })
})
