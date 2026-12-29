// #1094 TA-CATALOG: lead's 9 Dec 2026 09:02Z CA cache ruling, 09:05Z
// precision: invalidate BOTH catalog and agents after apply and each Undo.
// Independent oracles: new N -> Chosen (1), removed N -> Chosen (0), no
// mutation -> no extra GET within 30 s. CA193/194 preselect rules stay real.
// Only fetch is mocked; all components, UI, router, queries and API validators
// run unchanged. GREEN/mutations are deferred to a fresh independent CHECK.
import { useState, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { fetchAgents, fetchWorkspaces, workspacesQueryKeys, type Agent, type Workspace } from '@/lib/api'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import { queryClient as applicationQueryClient } from '@/lib/queryClient'
import {
  listPackageImports,
  undoPackageImport,
  type PackageCatalog,
  type PackageImportList,
  type PackageImportPreview,
  type PackageImportResult,
  type PackageImportState,
  type PackageImportUndoResult,
} from '@/lib/api/packages'
import { makeAgent } from '@/test/factories'
import { EarlierImportsBox } from './EarlierImportsBox'
import { ExportChosenScreen } from './ExportChosenScreen'
import { ImportConfirmStep } from './ImportConfirmStep'
import { ImportResultWithUndo } from './ImportResultUndo'

const OLD_ID = '11111111-1111-4111-8111-000000001094'
const NEW_ID = '11111111-1111-4111-8111-000000001095'
const SOURCE_ID = 'source-writer'
const STAGING_ID = 'catalog-cache-import'
const WORKSPACE_ID = '11111111-1111-4111-8111-000000001096'
const NEW_NAME = 'Writer (imported)'
const UNDO_UNTIL = new Date(Date.now() + 7 * 24 * 3600_000).toISOString()
const GONE_NOTICE = 'This agent no longer exists.' // CA brief, not product text import.
const CATALOG_PATH = '/api/v1/packages/catalog'
const AGENTS_PATH = '/api/v1/agents'
const READBACK_PATH = `/api/v1/packages/import/${STAGING_ID}`
const APPLY_PATH = `/api/v1/packages/import/${STAGING_ID}/apply`
const UNDO_PATH = `/api/v1/packages/import/${STAGING_ID}/undo`

function catalog(withImported: boolean): PackageCatalog {
  const row = (id: string, name: string): PackageCatalog['items'][number] => ({
    ref: `agent:${id}`, kind: 'agent', id, name, agent_kind: 'main', exportable: true, requires: [],
  })
  return {
    scopes: [{ scope: 'pick', label: 'Pick items', available: true }],
    kinds: [{ kind: 'agent', label_one: 'agent', label_many: 'Agents', available: true, root_eligible: true }],
    options: [],
    items: [row(OLD_ID, 'Existing writer'), ...(withImported ? [row(NEW_ID, NEW_NAME)] : [])],
  }
}

function result(): PackageImportResult {
  return {
    mode: 'new',
    created: [{ type: 'agent', source_id: SOURCE_ID, new_id: NEW_ID, name: NEW_NAME, workspace_id: WORKSPACE_ID }],
    warnings: [], needs_secrets: [], activation: 'active',
    // Undo's 7-day lifetime is a fixture precondition, not a cache timer.
    undo_until: UNDO_UNTIL,
  }
}

function preview(): PackageImportPreview {
  return {
    staging_id: STAGING_ID,
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg', format_version: 1, scope: 'custom',
      elements: [{ type: 'agent', schema: 1, source_id: SOURCE_ID, name: 'Writer', files: ['agent.json', 'SOUL.md'] }],
      counts: {}, files: {}, source_build: 'v0.1.1', created_at: new Date().toISOString(),
      includes_sessions: false, needs_secrets: [],
    },
    will_add: [{ type: 'agent', source_id: SOURCE_ID, source_name: 'Writer', proposed_name: NEW_NAME, renamed: true }],
    skipped_elements: [], warnings: [], needs_secrets: [],
  }
}

const UNDONE: PackageImportUndoResult = {
  staging_id: STAGING_ID,
  removed_items: [{ ref: `agent:${SOURCE_ID}`, kind: 'agent', kind_label: 'Agents', source_id: SOURCE_ID, new_id: NEW_ID, name: NEW_NAME, action: 'removed' }],
  kept_items: [],
}

const WORKSPACE: Workspace = {
  revision: 'd'.repeat(64), id: WORKSPACE_ID, name: 'General', status: 'active',
  pinned: false, pin_order: 0, is_default: true, task_count: 0,
  created_at: '2026-12-09T08:00:00Z', updated_at: '2026-12-09T08:00:00Z',
}

// not-wire-format: HTTP-edge observations, never a gateway carrier.
interface CacheRequest { method: string; path: string; body: unknown }

let client: QueryClient
let identity: ReturnType<typeof currentIdentityMode>
let sent: CacheRequest[]
let unexpected: CacheRequest[]

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } })
}

function network(initiallyImported: boolean, lostAnswer?: 'apply' | 'undo') {
  let hasImported = initiallyImported
  // Both V1 and V2 start with the separately cached agents snapshot missing N
  // (lead's 09:05Z precision); the catalog can have been loaded more recently.
  let agents: Agent[] = [makeAgent({ id: OLD_ID, name: 'Existing writer' })]
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request: CacheRequest = {
      method: init?.method ?? 'GET',
      path: new URL(String(input), 'http://localhost').pathname,
      body: typeof init?.body === 'string' ? JSON.parse(init.body) : null,
    }
    sent.push(request)
    if (request.method === 'GET') {
      if (request.path === CATALOG_PATH) return json(catalog(hasImported))
      if (request.path === AGENTS_PATH) return json(agents)
      if (request.path === `/api/v1/agents/${NEW_ID}`) return json(makeAgent({ id: NEW_ID, name: NEW_NAME }))
      if (request.path === '/api/v1/workspaces') return json([WORKSPACE])
      if (request.path === READBACK_PATH) {
        const state: PackageImportState = hasImported
          ? { state: 'committed', result: result(), undo_until: UNDO_UNTIL }
          : { state: 'undone' }
        return json(state)
      }
      if (request.path === '/api/v1/packages/imports') {
        const list: PackageImportList = { imports: [{
          id: STAGING_ID, imported_at: new Date().toISOString(), undo_until: result().undo_until!,
          state: hasImported ? 'committed' : 'undone', counts: { agent: 1 },
        }] }
        return json(list)
      }
    }
    if (request.method === 'POST' && request.path === APPLY_PATH) {
      hasImported = true
      agents = [...agents, makeAgent({ id: NEW_ID, name: NEW_NAME })]
      // The server committed; only its answer is lost (not a refused apply).
      if (lostAnswer === 'apply') throw new TypeError('Failed to fetch')
      return json(result())
    }
    if (request.method === 'POST' && request.path === UNDO_PATH) {
      hasImported = false
      agents = agents.filter((agent) => agent.id !== NEW_ID)
      // Likewise, GET must discover the completed Undo, never resend it.
      if (lostAnswer === 'undo') throw new TypeError('Failed to fetch')
      return json(UNDONE)
    }
    unexpected.push(request)
    throw new Error(`Unexpected fetch: ${request.method} ${request.path}`)
  })
}

function requests(method: string, path: string) {
  return sent.filter((request) => request.method === method && request.path === path)
}

// An observer, NOT a mock: subscribes just as the app's roster does. It neither
// seeds nor invalidates/refetches the cache. Without it a fresh catalog could
// conceal a still-stale agents query, since Choose needs agents only for an
// absent preselect (CA194). Expose actual IDs for an independent data oracle.
function AgentsCacheObserver() {
  const agents = useQuery({ queryKey: ['agents'], queryFn: fetchAgents })
  return <output aria-label="Cached agent ids">{JSON.stringify(agents.data?.map((agent) => agent.id) ?? null)}</output>
}

async function mount(content: ReactNode) {
  const root = createRootRoute({ component: Outlet })
  const route = createRoute({ getParentRoute: () => root, path: '/', component: () => <><AgentsCacheObserver />{content}</> })
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ['/'] }), defaultPendingMinMs: 0 })
  await act(async () => { await router.load() })
  return render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
}

function choose(id: string) {
  return <ExportChosenScreen preselect={`agent:${id}`} onPlan={vi.fn()} />
}

async function prime(withImported: boolean, lostAnswer?: 'apply' | 'undo') {
  network(withImported, lostAnswer)
  const view = await mount(choose(withImported ? NEW_ID : OLD_ID))
  expect(await screen.findByRole('heading', { name: 'Chosen (1)' }), 'instrument: catalog actually loaded an exportable row').toBeVisible()
  await waitFor(() => expect(screen.getByLabelText('Cached agent ids')).toHaveTextContent(JSON.stringify([OLD_ID])))
  expect(requests('GET', CATALOG_PATH), 'instrument: catalog cache populated through fetch, not preset data').toHaveLength(1)
  expect(requests('GET', AGENTS_PATH), 'instrument: separate agents cache also populated through fetch').toHaveLength(1)
  expect(client.getQueryData(['packages', 'catalog'])).toEqual(catalog(withImported))
  expect(client.getQueryData<Agent[]>(['agents'])?.map((agent) => agent.id)).toEqual([OLD_ID])
  const cachedAt = client.getQueryState(['packages', 'catalog'])!.dataUpdatedAt
  view.unmount()
  return cachedAt
}

function insideCacheWindow(cachedAt: number) {
  // Precondition only: successful UI/request assertions below, not elapsed
  // time, decide correctness. No waiting out staleTime or advancing timers.
  expect(Date.now() - cachedAt, 'decisive mount must occur before the original 30 s cache window expires').toBeLessThan(30_000)
}

async function agentsSettled() {
  await waitFor(() => expect(client.getQueryState(['agents'])).toMatchObject({
    status: 'success', fetchStatus: 'idle', isInvalidated: false,
  }))
}

beforeEach(() => {
  sent = []
  unexpected = []
  identity = currentIdentityMode()
  rememberIdentityMode('local')
  document.cookie = 'csrf=ta-catalog-cache; path=/'
  client = new QueryClient({ defaultOptions: applicationQueryClient.getDefaultOptions() })
  expect(client.getDefaultOptions().queries?.staleTime, 'use the actual app freshness default').toBe(30_000)
})

afterEach(async () => {
  cleanup()
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
  client.clear()
  vi.restoreAllMocks()
  rememberIdentityMode(identity)
  document.cookie = 'csrf=; max-age=0; path=/'
  sessionStorage.clear()
  expect(unexpected, 'no undeclared network request may masquerade as a cache failure').toEqual([])
})

describe('#1094 catalog and agents freshness after import mutations', () => {
  it('V1: Add as new refreshes both cached snapshots so the new agent is Chosen (1) without a nonexistent-agent notice', async () => {
    const cachedAt = await prime(false)
    const applied = vi.fn()
    const confirm = await mount(<ImportConfirmStep stagingId={STAGING_ID} preview={preview()} onApplied={applied} onBack={vi.fn()} />)
    const importButton = await screen.findByRole('button', { name: /^Import$/ })
    await waitFor(() => expect(importButton).toBeEnabled())
    expect(screen.getByRole('combobox')).toHaveTextContent('General')
    expect(requests('GET', CATALOG_PATH)).toHaveLength(1)
    expect(requests('GET', AGENTS_PATH)).toHaveLength(1)
    fireEvent.click(importButton)
    await waitFor(() => expect(applied).toHaveBeenCalledTimes(1))
    expect(applied.mock.calls[0][0]).toEqual(result())
    expect(requests('POST', APPLY_PATH)).toEqual([{ method: 'POST', path: APPLY_PATH, body: { mode: 'new', workspace_id: WORKSPACE_ID } }])
    confirm.unmount()

    insideCacheWindow(cachedAt)
    await mount(choose(NEW_ID))
    expect(await screen.findByRole('heading', { name: 'Chosen (1)' }), 'CA: the successfully imported agent must be selectable inside the cache window').toBeVisible()
    expect(screen.getByRole('button', { name: `Remove ${NEW_NAME} from export` })).toBeVisible()
    expect(screen.queryByText(GONE_NOTICE, { exact: true })).not.toBeInTheDocument()
    await waitFor(() => expect(screen.getByLabelText('Cached agent ids')).toHaveTextContent(JSON.stringify([OLD_ID, NEW_ID])))
    expect(requests('GET', CATALOG_PATH), 'apply refreshes the cached catalog once').toHaveLength(2)
    expect(requests('GET', AGENTS_PATH), 'catalog refresh alone must not hide a stale agents query').toHaveLength(2)
  })

  it('V1b: a lost Add as new answer read back as committed refreshes both caches so the new agent is Chosen (1)', async () => {
    const cachedAt = await prime(false, 'apply')
    const applied = vi.fn()
    const confirm = await mount(<ImportConfirmStep stagingId={STAGING_ID} preview={preview()} onApplied={applied} onBack={vi.fn()} />)
    const importButton = await screen.findByRole('button', { name: /^Import$/ })
    await waitFor(() => expect(importButton).toBeEnabled())
    expect(screen.getByRole('combobox')).toHaveTextContent('General')
    expect(requests('GET', CATALOG_PATH)).toHaveLength(1)
    expect(requests('GET', AGENTS_PATH)).toHaveLength(1)
    fireEvent.click(importButton)
    await waitFor(() => expect(applied).toHaveBeenCalledTimes(1))
    expect(applied).toHaveBeenCalledWith(result(), 'General')
    expect(requests('POST', APPLY_PATH), 'instrument: lost answer must not resend apply').toEqual([
      { method: 'POST', path: APPLY_PATH, body: { mode: 'new', workspace_id: WORKSPACE_ID } },
    ])
    expect(requests('GET', READBACK_PATH), 'instrument: success must come through the committed read-back').toEqual([
      { method: 'GET', path: READBACK_PATH, body: null },
    ])
    confirm.unmount()

    insideCacheWindow(cachedAt)
    await mount(choose(NEW_ID))
    expect(await screen.findByRole('heading', { name: 'Chosen (1)' }), 'CA: a read-back-confirmed import must be selectable inside the cache window').toBeVisible()
    expect(screen.getByRole('button', { name: `Remove ${NEW_NAME} from export` })).toBeVisible()
    expect(screen.queryByText(GONE_NOTICE, { exact: true })).not.toBeInTheDocument()
    await waitFor(() => expect(screen.getByLabelText('Cached agent ids')).toHaveTextContent(JSON.stringify([OLD_ID, NEW_ID])))
    expect(requests('GET', CATALOG_PATH), 'committed read-back refreshes the cached catalog once').toHaveLength(2)
    expect(requests('GET', AGENTS_PATH), 'committed read-back must also refresh the separate agents snapshot').toHaveLength(2)
  })

  it.each(['Result', 'Earlier imports'] as const)('V2: %s Undo refreshes both caches and the removed agent is not chosen', async (surface) => {
    const cachedAt = await prime(true)
    const undone = vi.fn()
    const undoView = await mount(surface === 'Result' ? (
      <ImportResultWithUndo result={result()} stagingId={STAGING_ID} workspaceName="General"
        onOpenTeam={vi.fn()} onImportAnother={vi.fn()} onOpenChat={vi.fn()} onStartOver={vi.fn()} onUndone={undone} />
    ) : <EarlierImportsBox listImports={listPackageImports} undoImport={undoPackageImport} onUndone={undone} />)
    const undoButton = await screen.findByRole('button', { name: 'Undo this import' })
    // Result already invalidates agents ON MOUNT. Let that finish, then
    // measure from a fresh cache immediately BEFORE Undo so it cannot make
    // this test falsely pass in place of the required post-Undo invalidation.
    await agentsSettled()
    const agentsBeforeUndo = requests('GET', AGENTS_PATH).length
    expect(requests('GET', CATALOG_PATH)).toHaveLength(1)
    expect(client.getQueryData(['packages', 'catalog'])).toEqual(catalog(true))
    expect(client.getQueryData<Agent[]>(['agents'])?.map((agent) => agent.id)).toEqual([OLD_ID])
    fireEvent.click(undoButton)
    const dialog = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Undo 1 item' }))
    await waitFor(() => expect(undone).toHaveBeenCalledTimes(1))
    expect(requests('POST', UNDO_PATH)).toEqual([{ method: 'POST', path: UNDO_PATH, body: null }])
    if (surface === 'Result') expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeVisible()
    else expect(undone).toHaveBeenCalledWith(UNDONE)
    undoView.unmount()

    insideCacheWindow(cachedAt)
    await mount(choose(NEW_ID))
    expect(await screen.findByRole('heading', { name: 'Chosen (0)' }), 'CA: an undone agent must not remain ticked from the cached catalog').toBeVisible()
    expect(screen.queryByRole('button', { name: `Remove ${NEW_NAME} from export` })).not.toBeInTheDocument()
    expect(await screen.findByText(GONE_NOTICE, { exact: true }), 'CA193/194: this agent really is absent after Undo').toBeVisible()
    await agentsSettled()
    expect(requests('GET', CATALOG_PATH), 'Undo must fetch the second catalog answer without N').toHaveLength(2)
    expect(requests('GET', AGENTS_PATH), 'Undo must invalidate agents too, independently of any earlier Result-mount refresh').toHaveLength(agentsBeforeUndo + 1)
    expect(screen.getByLabelText('Cached agent ids')).toHaveTextContent(JSON.stringify([OLD_ID]))
  })

  it('V2c: a lost Result Undo answer read back as undone refreshes both caches and the removed agent is not chosen', async () => {
    const cachedAt = await prime(true, 'undo')
    const undone = vi.fn()
    const undoView = await mount(
      <ImportResultWithUndo result={result()} stagingId={STAGING_ID} workspaceName="General"
        onOpenTeam={vi.fn()} onImportAnother={vi.fn()} onOpenChat={vi.fn()} onStartOver={vi.fn()} onUndone={undone} />,
    )
    const undoButton = await screen.findByRole('button', { name: 'Undo this import' })
    // As in V2, Result's mount refresh is not evidence of Undo freshness.
    await agentsSettled()
    const agentsBeforeUndo = requests('GET', AGENTS_PATH).length
    expect(requests('GET', CATALOG_PATH)).toHaveLength(1)
    expect(client.getQueryData(['packages', 'catalog'])).toEqual(catalog(true))
    expect(client.getQueryData<Agent[]>(['agents'])?.map((agent) => agent.id)).toEqual([OLD_ID])
    fireEvent.click(undoButton)
    const dialog = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Undo 1 item' }))
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeVisible()
    await waitFor(() => expect(undone).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
    expect(requests('POST', UNDO_PATH), 'instrument: lost answer must not resend Undo').toEqual([
      { method: 'POST', path: UNDO_PATH, body: null },
    ])
    expect(requests('GET', READBACK_PATH), 'instrument: the lost Undo answer must be read back').toEqual([
      { method: 'GET', path: READBACK_PATH, body: null },
    ])
    undoView.unmount()

    insideCacheWindow(cachedAt)
    await mount(choose(NEW_ID))
    expect(await screen.findByRole('heading', { name: 'Chosen (0)' }), 'CA: a read-back-confirmed Undo must not leave the removed agent chosen').toBeVisible()
    expect(screen.queryByRole('button', { name: `Remove ${NEW_NAME} from export` })).not.toBeInTheDocument()
    expect(await screen.findByText(GONE_NOTICE, { exact: true }), 'CA193/194: read-back confirmed this agent was removed').toBeVisible()
    await agentsSettled()
    expect(requests('GET', CATALOG_PATH), 'undone read-back must fetch the second catalog answer without N').toHaveLength(2)
    expect(requests('GET', AGENTS_PATH), 'undone read-back must refresh agents after the pre-Undo baseline').toHaveLength(agentsBeforeUndo + 1)
    expect(screen.getByLabelText('Cached agent ids')).toHaveTextContent(JSON.stringify([OLD_ID]))
  })

  it.each([
    ['confirmed', undefined],
    ['read back after a lost answer', 'apply'],
  ] as const)('V4: an import %s reads the agents and every open list of workspaces once each, up to its Result', async (_name, lostAnswer) => {
    network(false, lostAnswer)
    function TeamLists() {
      useQuery({ queryKey: workspacesQueryKeys.list({ status: 'active' }), queryFn: () => fetchWorkspaces({ status: 'active' }) })
      useQuery({ queryKey: workspacesQueryKeys.list({ status: 'archived' }), queryFn: () => fetchWorkspaces({ status: 'archived' }) })
      return null
    }
    function ConfirmThenResult() {
      const [imported, setImported] = useState<PackageImportResult | null>(null)
      if (!imported) return <ImportConfirmStep stagingId={STAGING_ID} preview={preview()} onApplied={setImported} onBack={vi.fn()} />
      return <ImportResultWithUndo result={imported} stagingId={STAGING_ID} workspaceName="General"
        onOpenTeam={vi.fn()} onImportAnother={vi.fn()} onOpenChat={vi.fn()} onStartOver={vi.fn()} onUndone={vi.fn()} />
    }
    await mount(<><TeamLists /><ConfirmThenResult /></>)
    const importButton = await screen.findByRole('button', { name: /^Import$/ })
    await waitFor(() => expect(importButton).toBeEnabled())
    await waitFor(() => expect(client.isFetching()).toBe(0))
    const agents = requests('GET', AGENTS_PATH).length
    const workspaces = requests('GET', '/api/v1/workspaces').length
    fireEvent.click(importButton)
    expect(await screen.findByRole('button', { name: 'Undo this import' })).toBeVisible()
    await waitFor(() => expect(screen.getByLabelText('Cached agent ids')).toHaveTextContent(JSON.stringify([OLD_ID, NEW_ID])))
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(requests('GET', AGENTS_PATH).length - agents, 'one read of the agents').toBe(1)
    expect(requests('GET', '/api/v1/workspaces').length - workspaces, 'one read of each of the two open lists').toBe(2)
  })

  it('V3 control: without an import or Undo, remounting within 30 seconds uses both cached snapshots without another GET', async () => {
    const cachedAt = await prime(false)
    insideCacheWindow(cachedAt)
    await mount(choose(OLD_ID))
    expect(await screen.findByRole('heading', { name: 'Chosen (1)' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Remove Existing writer from export' })).toBeVisible()
    await agentsSettled()
    expect(requests('GET', CATALOG_PATH), 'do not fix mutation freshness by always refetching Choose').toHaveLength(1)
    expect(requests('GET', AGENTS_PATH), 'ordinary roster caching must keep working too').toHaveLength(1)
    expect(sent.filter((request) => request.method !== 'GET'), 'no import or Undo occurred between the mounts').toEqual([])
    expect(screen.queryByText(GONE_NOTICE, { exact: true })).not.toBeInTheDocument()
  })
})
