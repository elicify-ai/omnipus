// #1094, export-memory-and-full-backup spec rows 3, 6–9, 15–17.
// Keep the wizard, transport, selection and navigation real.
// The HTTP fixture cannot establish what an archive contains.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider, useSearch } from '@tanstack/react-router'
import { DataSection } from '@/components/settings/DataSection'
import { WorkspaceQuickExportButton } from '@/components/workspaces/WorkspaceQuickExportButton'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import type { PackageCatalog, PackageExportPlan, PackageExportPlanRequest, StorageStats } from '@/lib/api/generated/openapi-types'
import { validateExportImportSearch } from '@/routes/_app/export-import'
import { exportCatalog, exportItem } from '../../../tests/helpers/export-chosen-fixture'
import { ExportWizard } from './ExportWizard'

const PLAN_PATH = '/api/v1/packages/export/plan'
const PLAN_ID = 'e3c9b276-d764-4d0a-ba02-736ccec8e649'
const PLAN_READ = `${PLAN_PATH}/${PLAN_ID}`
const CATALOG_PATH = '/api/v1/packages/catalog'
const WRITER = { id: 'writer', name: 'Cedar Writer' }
const RESEARCH = { id: 'research', name: 'Research' }
const BLOCKED = { id: 'blocked', name: 'Blocked Observatory' }
const PROMPTLESS = { id: 'unavailable', name: 'Amber Writer', reason: 'This agent has no prompt.' }
const BAD_KNOWLEDGE = `Knowledge bases of ${BLOCKED.name}`
const KNOWLEDGE_REASON = 'The workspace’s knowledge bases could not be read.'
const ALL_TYPES = ['memory', 'knowledge', 'files'] as const
const PARTS = [['memory', 'Agent and shared memory'], ['knowledge', 'Knowledge'], ['files', 'Work files']] as const
const MEMORY_NOTICE = 'Saved notes are copied into this file as written. Check them before sharing.'

const writer = exportItem(`agent:${WRITER.id}`, WRITER.name, { agent_kind: 'main' })
const research = exportItem(`workspace:${RESEARCH.id}`, RESEARCH.name)
const promptless = exportItem(`agent:${PROMPTLESS.id}`, PROMPTLESS.name, { agent_kind: 'main', exportable: false, reason: PROMPTLESS.reason })
const unreadableKnowledge = exportItem(`knowledge:workspace:${BLOCKED.id}`, BAD_KNOWLEDGE, {
  owner: `workspace:${BLOCKED.id}`, exportable: false, reason: KNOWLEDGE_REASON,
})

function catalog(extra: PackageCatalog['items'] = []): PackageCatalog {
  const base = exportCatalog([
    writer, research,
    exportItem(`agent_memory:agent:${WRITER.id}`, 'Agent memory', { owner: `agent:${WRITER.id}`, bytes: 83 }),
    exportItem(`agent_memory:workspace:${RESEARCH.id}`, 'Shared memory', { owner: `workspace:${RESEARCH.id}`, bytes: 71 }),
    exportItem(`knowledge:workspace:${RESEARCH.id}`, 'Knowledge', { owner: `workspace:${RESEARCH.id}` }),
    exportItem(`work_files:workspace:${RESEARCH.id}`, 'Work files', { owner: `workspace:${RESEARCH.id}` }),
    ...extra,
  ])
  base.kinds.push(
    { kind: 'agent_memory', label_one: 'Memory', label_many: 'Memory', available: true, include_option: 'memory' },
    { kind: 'knowledge', label_one: 'Knowledge', label_many: 'Knowledge', available: true, include_option: 'knowledge' },
    { kind: 'work_files', label_one: 'Work files', label_many: 'Work files', available: true, include_option: 'files' },
  )
  base.options = [
    { type: 'memory', label: 'Memory', description: 'Saved notes.', available: true, owner_kinds: ['agent', 'workspace'] },
    { type: 'knowledge', label: 'Knowledge', description: 'Knowledge bases.', available: true, owner_kinds: ['workspace'] },
    { type: 'files', label: 'Work files', description: 'Workspace files.', available: true, owner_kinds: ['workspace'] },
  ]
  return base
}

// FR-10: distinguish all four counts and count only owners with a memory row.
function overviewCatalog(): PackageCatalog {
  return catalog([
    exportItem('workspace:field', 'Field station'),
    exportItem('agent:scout', 'Scout', { agent_kind: 'main' }),
    exportItem('agent:reader', 'Reader', { agent_kind: 'main' }),
    ...['briefs', 'maps', 'plans', 'summaries'].map((id) => exportItem(`skill:${id}`, id)),
    ...['archive', 'calendar', 'index', 'telemetry', 'weather'].map((id) => exportItem(`connector:${id}`, id)),
  ])
}

function review(scope: PackageExportPlan['scope'], extra: Partial<PackageExportPlan> = {}): PackageExportPlan {
  const now = Date.now()
  return {
    plan_id: PLAN_ID, scope,
    created_at: new Date(now).toISOString(), expires_at: new Date(now + 30 * 60_000).toISOString(),
    elements: [], left_out: [], needs_secrets: [],
    disclosures: [{ code: 'free_text_copied', message: 'Your instructions are copied as written.' }],
    file_name: 'Research.omnpkg',
    ...extra,
  }
}

function edge(list: PackageCatalog, held: PackageExportPlan = review('pick')) {
  const requests: string[] = []
  const posts: PackageExportPlanRequest[] = []
  const unexpected: string[] = []
  const stats: StorageStats = { workspace_size_bytes: 0, session_count: 0, memory_entry_count: 0 }
  const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), 'http://localhost').pathname
    const method = init?.method ?? 'GET'
    requests.push(`${method} ${path}`)
    if (method === 'GET' && path === '/api/v1/storage/stats') return json(stats)
    if (method === 'GET' && path === CATALOG_PATH) return json(list)
    if (method === 'POST' && path === PLAN_PATH) {
      if (typeof init?.body !== 'string') throw new Error('Export plan request did not carry JSON')
      posts.push(JSON.parse(init.body))
      // Only GET carries the notices exercised by rows 15 and 17. This makes
      // it impossible to pass by surfacing the POST reply instead of readback.
      return json(review(held.scope), 201)
    }
    if (method === 'GET' && path === PLAN_READ) return json(held)
    unexpected.push(`${method} ${path}`)
    throw new Error(`Unexpected fetch: ${method} ${path}`)
  })
  return { requests, posts, unexpected }
}

type Edge = ReturnType<typeof edge>

function WizardRoute() {
  const search = useSearch({ strict: false })
  return <ExportWizard search={validateExportImportSearch(search)} />
}

// Only the surrounding shell/route table is replaced; the real Settings and
// workspace controls navigate into the real wizard, with no navigate spy.
function mount(entry: string) {
  const root = createRootRoute({ component: Outlet })
  const settings = createRoute({ getParentRoute: () => root, path: '/settings', component: DataSection })
  const workspace = createRoute({
    getParentRoute: () => root, path: '/workspaces/$workspaceId/settings',
    component: () => <WorkspaceQuickExportButton workspace={RESEARCH} />,
  })
  const exporting = createRoute({ getParentRoute: () => root, path: '/export-import', validateSearch: validateExportImportSearch, component: WizardRoute })
  const router = createRouter({ routeTree: root.addChildren([settings, workspace, exporting]), history: createMemoryHistory({ initialEntries: [entry] }) })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
}

const PICK = '/export-import?wizard=export&scope=pick'
const EVERYTHING = '/export-import?wizard=export&scope=everything'

function click(name: string) {
  fireEvent.click(screen.getByRole('button', { name }))
}

async function openChooser() {
  fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
  return within(await screen.findByRole('dialog', { name: 'Add to export' }))
}

async function choose(item: string) {
  const dialog = await openChooser()
  fireEvent.change(dialog.getByLabelText('Search'), { target: { value: item } })
  fireEvent.click(await dialog.findByText(item, { exact: true }))
  fireEvent.click(dialog.getByRole('button', { name: 'Add 1 item' }))
  expect(await screen.findByRole('button', { name: `Remove ${item} from export` })).toBeVisible()
}

async function showParts(owner: string) {
  expect(await screen.findByRole('button', { name: `Remove ${owner} from export` })).toBeVisible()
  const expand = screen.queryByRole('button', { name: `Show what comes with ${owner}` })
  if (expand) fireEvent.click(expand)
}

async function expectWorkspaceParts(owner: string) {
  await showParts(owner)
  expect(await screen.findByRole('button', { name: `Remove Shared memory of ${owner} from export` })).toBeVisible()
  expect(screen.getByRole('button', { name: `Remove Knowledge of ${owner} from export` })).toBeVisible()
  expect(screen.getByRole('button', { name: `Remove Work files of ${owner} from export` })).toBeVisible()
  expect(screen.queryAllByRole('checkbox')).toHaveLength(0)
}

const EXPORT_BUTTON = /^Export(?: \d+ items?)?$/i

async function submit(net: Edge): Promise<PackageExportPlanRequest> {
  expect(net.posts, 'an export must not be sent before the person presses Export').toEqual([])
  const button = screen.getByRole('button', { name: EXPORT_BUTTON })
  expect(button).toBeEnabled()
  fireEvent.click(button)
  const link = await screen.findByRole('link', { name: 'Download file' })
  expect(link).toBeVisible()
  expect(link.getAttribute('href')).toMatch(new RegExp(`${PLAN_READ}/file$`))
  expect(net.requests.filter((r) => r.startsWith('GET ') && r.includes(PLAN_PATH))).toEqual([`GET ${PLAN_READ}`])
  expect(net.posts, 'exactly one real plan request').toHaveLength(1)
  expect(net.unexpected).toEqual([])
  return net.posts[0]
}

function sortedTypes(types: readonly string[]) {
  return [...types].sort()
}

function expectPick(
  body: PackageExportPlanRequest,
  agents: string[],
  roots: NonNullable<PackageExportPlanRequest['roots']>,
  types: readonly string[],
  exclude: NonNullable<PackageExportPlanRequest['exclude']> = [],
) {
  const refs = (values: typeof roots) => [...values].sort((a, b) => a.type.localeCompare(b.type) || a.id.localeCompare(b.id))
  expect(body.scope).toBe('pick')
  expect(body.agent_ids).toEqual(agents)
  expect(refs(body.roots ?? [])).toEqual(refs(roots))
  expect(refs(body.exclude ?? [])).toEqual(refs(exclude))
  expect(sortedTypes(body.types ?? [])).toEqual(sortedTypes(types))
}

function expectEverything(body: PackageExportPlanRequest, exclude: PackageExportPlanRequest['exclude'] = []) {
  expect(body.scope).toBe('everything')
  expect(body.agent_ids).toEqual([])
  expect(body.roots).toBeUndefined()
  expect(body.exclude ?? []).toEqual(exclude)
}

async function partList() {
  return within(await screen.findByRole('list', { name: 'Parts of the backup' }))
}

let priorMode: ReturnType<typeof currentIdentityMode>
beforeEach(() => {
  priorMode = currentIdentityMode()
  rememberIdentityMode('local')
  // The real HTTP client requires the cookie a signed-in tab already has.
  document.cookie = 'csrf=export-memory-screen-fixture; path=/'
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
  rememberIdentityMode(priorMode)
})

describe('#1094 pick-screen memory', () => {
  it.each(['included', 'left out', 'added back'] as const)('row 3: Agent memory is correctly requested when %s', async (state) => {
    const net = edge(catalog())
    mount(PICK)
    await choose(WRITER.name)
    await showParts(WRITER.name)
    const remove = `Remove Agent memory of ${WRITER.name} from export`
    const leftOut = `Left out: Agent memory of ${WRITER.name}`
    expect(await screen.findByRole('button', { name: remove })).toBeVisible()
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0)
    if (state !== 'included') {
      click(remove)
      expect(screen.queryByRole('button', { name: remove })).not.toBeInTheDocument()
      expect(await screen.findByText(leftOut)).toBeVisible()
      const addBack = `Add back Agent memory of ${WRITER.name}`
      expect(screen.getByRole('button', { name: addBack })).toHaveTextContent(/^Add back$/)
      if (state === 'added back') {
        click(addBack)
        expect(await screen.findByRole('button', { name: remove })).toBeVisible()
        expect(screen.queryByText(leftOut)).not.toBeInTheDocument()
      }
    }
    expectPick(
      await submit(net), [WRITER.id], [], state === 'left out' ? [] : ['memory'],
      state === 'left out' ? [{ type: 'agent_memory', id: `agent:${WRITER.id}` }] : [],
    )
  })

  it.each(['by hand', 'from its workspace page'] as const)('row 3: adding a workspace %s includes all three parts', async (entry) => {
    const net = edge(catalog())
    if (entry === 'by hand') {
      mount(PICK)
      await choose(RESEARCH.name)
    } else {
      mount(`/workspaces/${RESEARCH.id}/settings`)
      fireEvent.click(await screen.findByRole('button', { name: `Export ${RESEARCH.name}` }))
    }
    await expectWorkspaceParts(RESEARCH.name)
    expectPick(await submit(net), [], [{ type: 'workspace', id: RESEARCH.id }], ALL_TYPES)
  })
})

describe('#1094 full-backup overview', () => {
  it('row 6: Settings opens the overview with four correct counts and real Everything scope', async () => {
    const net = edge(overviewCatalog(), review('everything'))
    mount('/settings')
    fireEvent.click(await screen.findByRole('button', { name: 'Back up everything' }))
    const counts = await screen.findByText(/Everything of your own/)
    expect(counts).toBeVisible()
    for (const count of [/\b2 workspaces\b/, /\b3 agents\b/, /\b4 skills\b/, /\b5 MCP servers\b/]) {
      expect(counts).toHaveTextContent(count)
    }
    expect(screen.queryByText(/Everything on this install/i)).not.toBeInTheDocument()
    const parts = await partList()
    expect(parts.getAllByRole('listitem')).toHaveLength(3)
    const memoryRow = parts.getAllByRole('listitem').find((row) => within(row).queryByText('Agent and shared memory'))
    expect(memoryRow).toBeDefined()
    expect(memoryRow).toHaveTextContent(/\b1 agent and 1 workspace\b/)
    for (const [, name] of PARTS) {
      expect(parts.getByText(name)).toBeVisible()
      expect(parts.getByRole('button', { name: `Leave ${name} out of the backup` })).toBeEnabled()
    }
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0)
    const sent = await submit(net)
    expectEverything(sent)
    expect(sent.types).toBeUndefined()
  })

  for (const [type, name] of PARTS) {
    it.each(['left out', 'added back'] as const)(`row 7: ${name} is correctly requested when %s`, async (state) => {
      const net = edge(catalog(), review('everything'))
      mount(EVERYTHING)
      const leaveOut = `Leave ${name} out of the backup`
      const omitted = `Left out: ${name}`
      fireEvent.click((await partList()).getByRole('button', { name: leaveOut }))
      expect((await partList()).queryByText(name)).not.toBeInTheDocument()
      expect(await screen.findByText(omitted)).toBeVisible()
      const restore = screen.getByRole('button', { name: `Add back ${name}` })
      expect(restore).toHaveTextContent(/^Add back$/)
      if (state === 'added back') {
        fireEvent.click(restore)
        expect((await partList()).getByRole('button', { name: leaveOut })).toBeVisible()
        expect(screen.queryByText(omitted)).not.toBeInTheDocument()
      }
      const sent = await submit(net)
      expectEverything(sent)
      if (state === 'left out') {
        expect(sortedTypes(sent.types ?? ALL_TYPES)).toEqual(sortedTypes(ALL_TYPES.filter((option) => option !== type)))
      } else {
        expect(sortedTypes(sent.types ?? ALL_TYPES)).toEqual(sortedTypes(ALL_TYPES))
      }
    })
  }

  it('row 8: switching to Everything and back preserves the earlier picked agent and memory exclusion', async () => {
    const net = edge(catalog())
    mount(PICK)
    await choose(WRITER.name)
    await showParts(WRITER.name)
    fireEvent.click(await screen.findByRole('button', { name: `Remove Agent memory of ${WRITER.name} from export` }))
    fireEvent.click(screen.getByRole('button', { name: 'Back up everything instead' }))
    expect(await screen.findByText(/Everything of your own/)).toBeVisible()
    expect((await partList()).getByText('Agent and shared memory')).toBeVisible()
    click('Pick items instead')
    expect(await screen.findByRole('button', { name: `Remove ${WRITER.name} from export` })).toBeVisible()
    await showParts(WRITER.name)
    expect(await screen.findByText(`Left out: Agent memory of ${WRITER.name}`)).toBeVisible()
    expectPick(await submit(net), [WRITER.id], [], [], [{ type: 'agent_memory', id: `agent:${WRITER.id}` }])
  })
})

describe('#1094 unavailable items and Download', () => {
  it('row 9: Pick explains a missing prompt without selecting that agent or blocking a healthy export', async () => {
    const net = edge(catalog([promptless]))
    mount(PICK)
    const dialog = await openChooser()
    fireEvent.change(dialog.getByLabelText('Search'), { target: { value: PROMPTLESS.name } })
    const badRow = (await dialog.findByText(PROMPTLESS.name)).closest('li')
    if (!badRow) throw new Error('The unavailable agent must be a named row in the chooser')
    expect(badRow).toBeVisible()
    expect(badRow).toHaveTextContent(PROMPTLESS.reason)
    fireEvent.click(within(badRow).getByText(PROMPTLESS.name))
    const add = dialog.queryByRole('button', { name: 'Add 1 item' })
    if (add) expect(add).toBeDisabled()
    expect(net.posts).toEqual([])
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }))
    await choose(WRITER.name)
    expectPick(await submit(net), [WRITER.id], [], ['memory'])
  })

  it('row 9: Everything names the unavailable agent before Export and excludes only that agent', async () => {
    const net = edge(catalog([promptless]), review('everything'))
    mount(EVERYTHING)
    const omission = await screen.findByText(/Not in the backup: Amber Writer/)
    expect(omission).toBeVisible()
    expect(omission).toHaveTextContent(PROMPTLESS.reason)
    expectEverything(await submit(net), [{ type: 'agent', id: PROMPTLESS.id }])
  })

  it.each(['with memory', 'without memory'] as const)('row 15: Download shows the held memory notice only for a file %s', async (state) => {
    const result = review('pick')
    if (state === 'with memory') result.disclosures.push({ code: 'memory_copied', message: MEMORY_NOTICE })
    const net = edge(catalog(), result)
    mount(PICK)
    await choose(WRITER.name)
    if (state === 'without memory') {
      await showParts(WRITER.name)
      fireEvent.click(await screen.findByRole('button', { name: `Remove Agent memory of ${WRITER.name} from export` }))
    }
    expectPick(
      await submit(net), [WRITER.id], [], state === 'with memory' ? ['memory'] : [],
      state === 'without memory' ? [{ type: 'agent_memory', id: `agent:${WRITER.id}` }] : [],
    )
    if (state === 'with memory') expect(screen.getByText(MEMORY_NOTICE)).toBeVisible()
    else expect(screen.queryByText(/saved notes.*copied/i)).not.toBeInTheDocument()
  })

  it('row 16: Pick names unreadable knowledge without dropping either selected workspace', async () => {
    const net = edge(catalog([exportItem(`workspace:${BLOCKED.id}`, BLOCKED.name), unreadableKnowledge]))
    mount(PICK)
    await choose(RESEARCH.name)
    await choose(BLOCKED.name)
    await showParts(BLOCKED.name)
    const omission = await screen.findByText(/Not in the file: Knowledge bases of Blocked Observatory/)
    expect(omission).toBeVisible()
    expect(omission).toHaveTextContent(KNOWLEDGE_REASON)
    expect(screen.queryByRole('button', { name: /Add back.*Blocked Observatory/ })).not.toBeInTheDocument()
    await expectWorkspaceParts(RESEARCH.name)
    expectPick(await submit(net), [], [
      { type: 'workspace', id: RESEARCH.id }, { type: 'workspace', id: BLOCKED.id },
    ], ALL_TYPES, [{ type: 'knowledge', id: `workspace:${BLOCKED.id}` }])
  })

  it('row 16: Everything names unreadable knowledge before Export and retains the Knowledge part for other workspaces', async () => {
    const net = edge(catalog([exportItem(`workspace:${BLOCKED.id}`, BLOCKED.name), unreadableKnowledge]), review('everything'))
    mount(EVERYTHING)
    const omission = await screen.findByText(`Not in the backup: ${BAD_KNOWLEDGE}.`, { exact: false })
    expect(omission).toBeVisible()
    expect(omission).toHaveTextContent(KNOWLEDGE_REASON)
    expect((await partList()).getByText('Knowledge')).toBeVisible()
    const sent = await submit(net)
    expectEverything(sent, [{ type: 'knowledge', id: `workspace:${BLOCKED.id}` }])
    expect(sortedTypes(sent.types ?? ALL_TYPES)).toEqual(sortedTypes(ALL_TYPES))
  })

  it('row 17: Download shows each held omission by name with its actual, distinct reason', async () => {
    const rows: PackageExportPlan['left_out'] = [
      { type: 'agent', reason: 'agent_prompt_missing', ref: `agent:${PROMPTLESS.id}`, message: PROMPTLESS.reason, items: [PROMPTLESS.name] },
      { type: 'agent_memory', reason: 'folder_unreadable', ref: `agent_memory:agent:${WRITER.id}`, message: 'This agent’s memory folder could not be read.', items: [WRITER.name] },
      { type: 'agent', reason: 'excluded_by_user', ref: 'agent:violet', message: 'You chose not to include this agent.', items: ['Violet Writer'] },
    ]
    // The omission list is evidence from GET, not a reconstruction from the
    // catalog or from a local UI flag. The server companion checks classification.
    const net = edge(catalog(), review('everything', { left_out: rows }))
    mount(`${EVERYTHING}&step=download&plan_id=${PLAN_ID}`)
    expect(await screen.findByRole('link', { name: 'Download file' })).toBeVisible()
    expect(net.requests).toEqual([`GET ${PLAN_READ}`])
    expect(net.posts).toEqual([])
    expect(net.unexpected).toEqual([])
    const omitted = within(screen.getByRole('region', { name: 'Left out of the file' }))
    for (const row of rows) {
      const line = omitted.getByText(row.message).closest('li')
      if (!line) throw new Error(`No named omission row for ${row.ref}`)
      expect(line).toBeVisible()
      expect(within(line).getByText(row.items![0])).toBeVisible()
      if (row.reason !== 'excluded_by_user') expect(line).not.toHaveTextContent(/you chose|your choice/i)
    }
  })
})

it('keeps the Everything work-files omission after switching to Pick and back', async () => {
  const net = edge(catalog(), review('everything'))
  mount(EVERYTHING)
  fireEvent.click((await partList()).getByRole('button', { name: 'Leave Work files out of the backup' }))
  expect(await screen.findByText('Left out: Work files')).toBeVisible()
  click('Pick items instead')
  fireEvent.click(await screen.findByRole('button', { name: 'Back up everything instead' }))
  expect(await screen.findByText('Left out: Work files')).toBeVisible()
  expect((await partList()).queryByText('Work files')).not.toBeInTheDocument()
  const sent = await submit(net)
  expectEverything(sent)
  expect(sortedTypes(sent.types ?? ALL_TYPES)).toEqual(['knowledge', 'memory'])
})

function summaryOnlyCatalog(part: 'Knowledge' | 'Work files'): PackageCatalog {
  const data = catalog()
  const summaryRef = `agent_memory:workspace:${RESEARCH.id}`
  data.items = data.items.filter((item) => item.ref === `workspace:${RESEARCH.id}` || item.ref === summaryRef
    || item.ref === `${part === 'Knowledge' ? 'knowledge' : 'work_files'}:workspace:${RESEARCH.id}`)
    .map((item) => item.ref === summaryRef ? { ...item, everything_only: true } : item)
  return data
}

it.each(['Knowledge', 'Work files'] as const)('shows a summary-only workspace in Memory independently of %s', async (part) => {
  const net = edge(summaryOnlyCatalog(part), review('everything'))
  mount(EVERYTHING)
  const parts = await partList()
  const memory = parts.getAllByRole('listitem').find((row) => within(row).queryByText('Agent and shared memory'))
  expect(memory).toHaveTextContent(/\b1 workspace\b/)
  expect(memory).not.toHaveTextContent(/\b\d+ agents?\b/)
  fireEvent.click(parts.getByRole('button', { name: `Leave ${part} out of the backup` }))
  expect(await screen.findByText(`Left out: ${part}`)).toBeVisible()
  expect((await partList()).getByText('Agent and shared memory')).toBeVisible()
  const sent = await submit(net)
  expectEverything(sent)
  const removed = part === 'Knowledge' ? 'knowledge' : 'files'
  expect(sortedTypes(sent.types ?? ALL_TYPES)).toEqual(sortedTypes(ALL_TYPES.filter((v) => v !== removed)))
})

it('leaves the full-backup-only summary out when the person presses the Memory X', async () => {
  const net = edge(summaryOnlyCatalog('Work files'), review('everything'))
  mount(EVERYTHING)
  const part = 'Agent and shared memory'
  fireEvent.click((await partList()).getByRole('button', { name: `Leave ${part} out of the backup` }))
  expect(await screen.findByText(`Left out: ${part}`)).toBeVisible()
  expect((await partList()).queryByText(part)).not.toBeInTheDocument()
  const sent = await submit(net)
  expectEverything(sent)
  expect(sortedTypes(sent.types ?? ALL_TYPES)).toEqual(['files', 'knowledge'])
})

it('offers the workspace and its files in Pick, but not its full-backup-only summary', async () => {
  const net = edge(summaryOnlyCatalog('Work files'))
  mount(PICK)
  await choose(RESEARCH.name)
  await showParts(RESEARCH.name)
  expect(await screen.findByRole('button', { name: `Remove Work files of ${RESEARCH.name} from export` })).toBeVisible()
  expect(screen.queryByText(/shared memory/i)).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /(?:Remove|Add back).*memory/i })).not.toBeInTheDocument()
  expectPick(await submit(net), [], [{ type: 'workspace', id: RESEARCH.id }], ['files'])
})

it('names unavailable Mia and excludes her exact memory ref in the Everything request', async () => {
  const miaRef = 'agent_memory:agent:mia'
  const list = catalog([exportItem(miaRef, 'Memory of Mia', {
    owner: 'agent:mia', exportable: false, reason: 'Mia’s memory folder could not be read.',
  })])
  const net = edge(list, review('everything'))
  mount(EVERYTHING)
  const omission = await screen.findByText(/Not in the backup: Memory of Mia/)
  expect(omission).toBeVisible()
  expect(omission).toHaveTextContent('Mia’s memory folder could not be read.')
  expectEverything(await submit(net), [{ type: 'agent_memory', id: 'agent:mia' }])
})

it('uses the exact unreadable-knowledge placeholder from the server in the Everything request', async () => {
  const id = 'blocked-workspace'
  const list = catalog([
    exportItem(`workspace:${id}`, 'Blocked Observatory'),
    exportItem('knowledge:blocked-workspace/', BAD_KNOWLEDGE, { owner: `workspace:${id}`, reason: KNOWLEDGE_REASON, exportable: false }),
  ])
  const net = edge(list, review('everything'))
  mount(EVERYTHING)
  const omission = await screen.findByText(`Not in the backup: ${BAD_KNOWLEDGE}.`, { exact: false })
  expect(omission).toHaveTextContent(KNOWLEDGE_REASON)
  expectEverything(await submit(net), [{ type: 'knowledge', id: 'blocked-workspace/' }])
})

it.each([
  { cause: 'unreadable', reason: 'folder_unreadable', message: 'This agent’s memory folder could not be read.' },
  { cause: 'left out by choice', reason: 'excluded_by_user', message: 'You chose not to include this memory.' },
  { cause: 'readable without an attributed choice', reason: 'not_carried', message: 'Not included in this file.' },
])('names the only omitted memory in Download when $cause', async ({ reason, message }) => {
  const left_out: PackageExportPlan['left_out'] = [{
    type: 'agent_memory', reason,
    ref: `agent_memory:agent:${WRITER.id}`, message, items: [WRITER.name],
  }]
  const net = edge(catalog(), review('pick', { left_out }))
  mount(`${PICK}&step=download&plan_id=${PLAN_ID}`)
  const omitted = await screen.findByRole('region', { name: 'Left out of the file' })
  const lists = within(omitted).getAllByRole('list')
  const outerLists = lists.filter((list) => !lists.some((other) => other !== list && other.contains(list)))
  expect(outerLists).toHaveLength(1)
  const outer = outerLists[0]
  const rows = within(outer).getAllByRole('listitem').filter((row) => row.parentElement === outer)
  expect(rows).toHaveLength(1)
  expect(rows[0]).toHaveTextContent(WRITER.name)
  expect(rows[0]).toHaveTextContent(message)
  if (reason !== 'excluded_by_user') expect(rows[0]).not.toHaveTextContent(/you chose|your choice/i)
  expect(net.requests).toEqual([`GET ${PLAN_READ}`])
})

it('excludes the only unreadable Writer memory in Pick and names the reason in Download', async () => {
  const id = `agent:${WRITER.id}`
  const ref = `agent_memory:${id}`
  const reason = 'This agent’s memory folder could not be read.'
  const list = catalog()
  list.items = [writer, exportItem(ref, `Agent memory of ${WRITER.name}`, { owner: id, exportable: false, reason })]
  const net = edge(list, review('pick', { left_out: [{
    type: 'agent_memory', reason: 'folder_unreadable', ref, message: reason, items: [WRITER.name],
  }] }))
  mount(PICK)
  await choose(WRITER.name)
  expectPick(await submit(net), [WRITER.id], [], [], [{ type: 'agent_memory', id }])
  const omitted = await screen.findByRole('region', { name: 'Left out of the file' })
  const lists = within(omitted).getAllByRole('list')
  const outerLists = lists.filter((list) => !lists.some((other) => other !== list && other.contains(list)))
  expect(outerLists).toHaveLength(1)
  const outer = outerLists[0]
  const rows = within(outer).getAllByRole('listitem').filter((row) => row.parentElement === outer)
  expect(rows).toHaveLength(1)
  expect(rows[0]).toHaveTextContent(WRITER.name)
  expect(rows[0]).toHaveTextContent(reason)
  expect(rows[0]).not.toHaveTextContent(/you chose|your choice/i)
})

it.each([
  { reason: 'changed_while_reading', sentence: /changed.*(?:while|during).*read|read.*changed/i, other: /could not be read|unreadable/i },
  { reason: 'folder_unreadable', sentence: /(?:could not|couldn.t|cannot|can.t) (?:be )?read|unreadable/i, other: /changed/i },
])('explains $reason from the plan error details without showing the code', async ({ reason, sentence, other }) => {
  const posts: PackageExportPlanRequest[] = []
  const fallback = 'The export could not be prepared.'
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), 'http://localhost').pathname
    const method = init?.method ?? 'GET'
    const json = (body: unknown, status: number) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
    if (path === CATALOG_PATH && method === 'GET') return json(catalog(), 200)
    if (path === PLAN_PATH && method === 'POST' && typeof init?.body === 'string') {
      posts.push(JSON.parse(init.body))
      return json({ code: 'memory_not_exportable', error: fallback, details: { owner: `agent:${WRITER.id}`, reason } }, 422)
    }
    throw new Error(`Unexpected export request: ${method} ${path}`)
  })
  mount(PICK)
  await choose(WRITER.name)
  expect(posts).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: EXPORT_BUTTON }))
  const explanation = await screen.findByText(sentence)
  expect(explanation).toBeVisible()
  expect(explanation).toHaveTextContent(WRITER.name)
  expect(explanation).not.toHaveTextContent(other)
  expect(screen.queryByText(fallback)).not.toBeInTheDocument()
  expect(screen.queryByText(/memory_not_exportable|changed_while_reading|folder_unreadable/)).not.toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
  expect(posts).toHaveLength(1)
  expectPick(posts[0], [WRITER.id], [], ['memory'])
})

it('shows Writer and the reason, not the code, if memory becomes unreadable after choosing', async () => {
  const posts: PackageExportPlanRequest[] = []
  const fallback = 'The export could not be prepared.'
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), 'http://localhost').pathname
    const method = init?.method ?? 'GET'
    const json = (body: unknown, status: number) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
    if (path === CATALOG_PATH && method === 'GET') return json(catalog(), 200)
    if (path === PLAN_PATH && method === 'POST' && typeof init?.body === 'string') {
      posts.push(JSON.parse(init.body))
      return json({
        code: 'memory_not_exportable', error: fallback,
        details: { owner: `agent:${WRITER.id}`, reason: 'folder_unreadable' },
      }, 422)
    }
    throw new Error(`Unexpected export request: ${method} ${path}`)
  })
  mount(PICK)
  await choose(WRITER.name)
  expect(posts).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: EXPORT_BUTTON }))
  const message = await screen.findByText('Cedar Writer’s memory folder could not be read. Check the permissions of the folder, or leave this memory out, and try again.')
  expect(message).toBeVisible()
  expect(message).toHaveTextContent(WRITER.name)
  expect(screen.queryByText(fallback)).not.toBeInTheDocument()
  expect(screen.queryByText(/memory_not_exportable|folder_unreadable/)).not.toBeInTheDocument()
  expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
  expect(posts).toHaveLength(1)
  expectPick(posts[0], [WRITER.id], [], ['memory'])
})

// FR-16/18: a built-in agent's summary counts even when no private notes travel.
it('says built-in memories go along only while the summary-only memory is included', async () => {
  const net = edge(summaryOnlyCatalog('Work files'), review('everything'))
  mount(EVERYTHING)
  const part = 'Agent and shared memory'
  const base = 'Built-in agents are on every install and are not included.'
  const included = `${base} Their memories go along with ${part}.`
  const statement = () => screen.getByText(/^Built-in agents are on every install/)
  const parts = await partList()
  expect(statement()).toBeVisible()
  expect.soft(statement()).toHaveTextContent(included)

  fireEvent.click(parts.getByRole('button', { name: `Leave ${part} out of the backup` }))
  expect(await screen.findByText(`Left out: ${part}`)).toBeVisible()
  expect(statement()).toBeVisible()
  expect(statement()).toHaveTextContent(base)
  expect(statement()).not.toHaveTextContent('Their memories go along')

  fireEvent.click(screen.getByRole('button', { name: `Add back ${part}` }))
  expect((await partList()).getByText(part)).toBeVisible()
  expect(statement()).toBeVisible()
  expect.soft(statement()).toHaveTextContent(included)
  expect(net.posts).toEqual([])
  expect(net.unexpected).toEqual([])
})

const FOUR_ITEMS_FILE = 'omnipus-4-items-2026-12-30.omnpkg'

function fourBackupRoots() {
  const scout = exportItem('agent:scout', 'Birch Scout', { agent_kind: 'main' })
  const field = exportItem('workspace:field', 'Birch Field Station')
  const moreMemory = [
    exportItem('agent_memory:agent:scout', 'Agent memory', { owner: scout.ref, bytes: 42 }),
    exportItem('agent_memory:workspace:field', 'Shared memory', { owner: field.ref, bytes: 42 }),
  ]
  const list = catalog([scout, field, ...moreMemory])
  list.items = list.items.filter((row) => row.kind !== 'work_files' && row.kind !== 'knowledge')
  const items: NonNullable<PackageExportPlan['items']> = list.items.map((row) => ({
    ref: row.ref, source_id: row.id, kind: row.kind, name: row.name,
    kind_label: row.kind === 'agent' ? 'Agents' : row.kind === 'workspace' ? 'Workspaces' : 'Memory',
    owner: row.owner, action: 'export', file_count: 1,
  }))
  return { list, items, names: [WRITER.name, RESEARCH.name, 'Birch Scout', 'Birch Field Station'] }
}

describe('Backup included names and item count (#1094 hands-on point 6)', () => {
  it('counts two workspaces and two agents as four items on the overview', async () => {
    const { list } = fourBackupRoots()
    edge(list)
    mount(EVERYTHING)
    const overview = await screen.findByText(/Everything of your own/)
    expect(overview).toHaveTextContent('Everything of your own: 4 items. That is 2 workspaces and 2 agents, with the parts below.')
    expect(screen.getByRole('button', { name: 'Export 4 items', exact: true })).toBeEnabled()
  })

  it('reports the same four-item count as the held filename at Download', async () => {
    const { list, items } = fourBackupRoots()
    const net = edge(list, review('everything', { items, file_name: FOUR_ITEMS_FILE }))
    mount(EVERYTHING)
    await screen.findByRole('button', { name: EXPORT_BUTTON })
    expectEverything(await submit(net))
    expect(await screen.findByText(FOUR_ITEMS_FILE, { exact: true })).toBeVisible()
    expect(screen.getByText('4 items go into the file.', { exact: true })).toBeVisible()
    expect(screen.queryByText('8 items go into the file.', { exact: true })).not.toBeInTheDocument()
  })

  it('counts chosen and accompanying roots, not their notes, on a picked export', async () => {
    const { list, items } = fourBackupRoots()
    const area = list.items.find((row) => row.ref === `workspace:${RESEARCH.id}`)
    if (!area) throw new Error('The Research workspace is missing from the test catalog')
    // Research brings Birch Scout as a third root, not as a separately chosen item.
    list.items = list.items.map((row) => row === area ? { ...area, requires: ['agent:scout'] } : row)
    const selected = new Set([`workspace:${RESEARCH.id}`, `agent:${WRITER.id}`, 'agent:scout'])
    const planItems = items.filter((row) => selected.has(row.owner ?? row.ref))
    const filename = 'omnipus-3-items-2026-12-30.omnpkg'
    const net = edge(list, review('pick', { items: planItems, file_name: filename }))
    mount(PICK)
    await choose(WRITER.name)
    await choose(RESEARCH.name)
    expectPick(await submit(net), [WRITER.id], [{ type: 'workspace', id: RESEARCH.id }], ['memory'])
    expect(await screen.findByText(filename, { exact: true })).toBeVisible()
    expect(screen.getByText('2 chosen, and 1 that come with them: 3 items go into the file.', { exact: true })).toBeVisible()
  })

  it('names the held plan’s four agents and workspaces once each when Download is reopened', async () => {
    const { list, items, names } = fourBackupRoots()
    const net = edge(list, review('everything', { items, file_name: FOUR_ITEMS_FILE }))
    mount(`${EVERYTHING}&step=download&plan_id=${PLAN_ID}`)
    expect(await screen.findByText(FOUR_ITEMS_FILE, { exact: true })).toBeVisible()
    const included = screen.getByRole('region', { name: 'In the file' })
    for (const name of names) expect(within(included).getByText(name, { exact: true })).toBeVisible()
    expect(within(included).getAllByRole('listitem')).toHaveLength(4)
    expect(screen.getByText('4 items go into the file.', { exact: true })).toBeVisible()
    expect(net.requests).toEqual([`GET ${PLAN_READ}`])
    expect(net.posts).toEqual([])
  })

  it('counts a rootless backup by its two included memory entries', async () => {
    const roots = [
      exportItem('agent_memory:agent:mia', 'Memory of Mia', { owner: 'agent:mia', everything_only: true, bytes: 83 }),
      exportItem('agent_memory:agent:jim', 'Memory of Jim', { owner: 'agent:jim', everything_only: true, bytes: 71 }),
    ]
    const list = catalog()
    list.items = roots
    const items: NonNullable<PackageExportPlan['items']> = roots.map((row) => ({
      ref: row.ref, source_id: row.id, kind: row.kind, name: row.name,
      kind_label: 'Memory', owner: row.owner, action: 'export', file_count: 1,
    }))
    const filename = 'omnipus-2-items-2026-12-30.omnpkg'
    const net = edge(list, review('everything', { items, file_name: filename }))
    mount(EVERYTHING)
    expect(await screen.findByRole('button', { name: 'Export 2 items' })).toBeEnabled()
    expectEverything(await submit(net))
    expect(await screen.findByText(filename, { exact: true })).toBeVisible()
    expect(screen.getByText('2 items go into the file.', { exact: true })).toBeVisible()
  })
})
