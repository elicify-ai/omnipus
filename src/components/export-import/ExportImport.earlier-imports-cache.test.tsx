// #1094 OBS-4: lead's 9 Dec 2026 RED brief and OBS-4 investigator report.
// Independent oracle: [A] -> [B,A] (newest first) after apply/result Undo,
// including a committed read-back; each Undo addresses its own card's id.
// Only fetch is mocked. Components, API validators, router and app query defaults
// stay real. GREEN and mutation proof are deferred to an independent CHECK.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import type { Workspace } from '@/lib/api'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import { queryClient as applicationQueryClient } from '@/lib/queryClient'
import {
  listPackageImports,
  undoPackageImport,
  type PackageImportList,
  type PackageImportPreview,
  type PackageImportResult,
  type PackageImportState,
  type PackageImportSummary,
  type PackageImportUndoResult,
} from '@/lib/api/packages'
import { makeAgent } from '@/test/factories'
import { EarlierImportsBox } from './EarlierImportsBox'
import { ImportConfirmStep } from './ImportConfirmStep'
import { ImportResultWithUndo } from './ImportResultUndo'

const IMPORT_A = 'obs4-import-a'
const IMPORT_B = 'obs4-import-b'
const SOURCE_ID = 'obs4-source-writer'
const AGENT_ID = '11111111-1111-4111-8111-000000001094'
const WORKSPACE_ID = '11111111-1111-4111-8111-000000001095'
const IMPORTS_PATH = '/api/v1/packages/imports'
const APPLY_PATH = `/api/v1/packages/import/${IMPORT_B}/apply`
const READBACK_PATH = `/api/v1/packages/import/${IMPORT_B}`
const FIXTURE_NOW = Date.now()
// Fixture preconditions from the brief: A one hour older, both inside Undo's
// seven-day lifetime. The upload expires in 30 minutes, not the cache's 30 s.
const UNDO_UNTIL = new Date(FIXTURE_NOW + 7 * 24 * 3600_000).toISOString()
const WORKSPACE: Workspace = {
  revision: 'd'.repeat(64), id: WORKSPACE_ID, name: 'General', status: 'active',
  pinned: false, pin_order: 0, is_default: true, task_count: 0,
  created_at: new Date(FIXTURE_NOW).toISOString(), updated_at: new Date(FIXTURE_NOW).toISOString(),
}

function imported(): PackageImportResult {
  return {
    mode: 'new',
    created: [{ type: 'agent', source_id: SOURCE_ID, new_id: AGENT_ID, name: 'Writer (imported)', workspace_id: WORKSPACE_ID }],
    warnings: [], needs_secrets: [], activation: 'active', undo_until: UNDO_UNTIL,
  }
}

function preview(): PackageImportPreview {
  return {
    staging_id: IMPORT_B, expires_at: new Date(FIXTURE_NOW + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg', format_version: 1, scope: 'custom',
      elements: [{ type: 'agent', schema: 1, source_id: SOURCE_ID, name: 'Writer', files: ['agent.json', 'SOUL.md'] }],
      counts: {}, files: {}, source_build: 'v0.1.1', created_at: new Date(FIXTURE_NOW).toISOString(),
      includes_sessions: false, needs_secrets: [],
    },
    will_add: [{ type: 'agent', source_id: SOURCE_ID, source_name: 'Writer', proposed_name: 'Writer (imported)', renamed: true }],
    skipped_elements: [], warnings: [], needs_secrets: [],
  }
}

function undoResult(id: string): PackageImportUndoResult {
  return {
    staging_id: id,
    removed_items: [{ ref: `agent:${SOURCE_ID}`, kind: 'agent', kind_label: 'Agents', source_id: SOURCE_ID, new_id: AGENT_ID, name: 'Writer (imported)', action: 'removed' }],
    kept_items: [],
  }
}

// not-wire-format: HTTP-edge observations, never a gateway carrier.
interface ObservedRequest { method: string; path: string; body: unknown }
let client: QueryClient
let identity: ReturnType<typeof currentIdentityMode>
let sent: ObservedRequest[]
let unexpected: ObservedRequest[]

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } })
}

function network(loseApplyAnswer = false) {
  let includesB = false
  const undoneIds = new Set<string>()
  const row = (id: string): PackageImportSummary => ({
    id,
    imported_at: new Date(id === IMPORT_A ? FIXTURE_NOW - 3600_000 : FIXTURE_NOW).toISOString(),
    undo_until: UNDO_UNTIL,
    state: undoneIds.has(id) ? 'undone' : 'committed',
    counts: { agent: 1 },
  })
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request: ObservedRequest = {
      method: init?.method ?? 'GET',
      path: new URL(String(input), 'http://localhost').pathname,
      body: typeof init?.body === 'string' ? JSON.parse(init.body) : null,
    }
    sent.push(request)
    if (request.method === 'GET') {
      if (request.path === IMPORTS_PATH) {
        const list: PackageImportList = { imports: [...(includesB ? [row(IMPORT_B)] : []), row(IMPORT_A)] }
        return json(list)
      }
      if (request.path === '/api/v1/workspaces') return json([WORKSPACE])
      if (request.path === `/api/v1/agents/${AGENT_ID}`) return json(makeAgent({ id: AGENT_ID, name: 'Writer (imported)' }))
      if (request.path === READBACK_PATH && includesB) {
        const state: PackageImportState = { state: 'committed', result: imported(), undo_until: UNDO_UNTIL }
        return json(state)
      }
    }
    if (request.method === 'POST' && request.path === APPLY_PATH) {
      includesB = true
      // The server committed; the transport lost only the answer (B8R-16).
      if (loseApplyAnswer) throw new TypeError('Failed to fetch')
      return json(imported())
    }
    for (const id of [IMPORT_A, IMPORT_B]) {
      if (request.method === 'POST' && request.path === `/api/v1/packages/import/${id}/undo`) {
        if (id === IMPORT_B) includesB = true
        undoneIds.add(id)
        return json(undoResult(id))
      }
    }
    unexpected.push(request)
    throw new Error(`Unexpected fetch: ${request.method} ${request.path}`)
  })
}

function requests(method: string, path: string) {
  return sent.filter((request) => request.method === method && request.path === path)
}

async function mount(content: ReactNode) {
  const root = createRootRoute({ component: Outlet })
  const route = createRoute({ getParentRoute: () => root, path: '/', component: () => content })
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ['/'] }), defaultPendingMinMs: 0 })
  await act(async () => { await router.load() })
  return render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
}

function historyBox() {
  return <EarlierImportsBox listImports={listPackageImports} undoImport={undoPackageImport} />
}

function historyIds() {
  return screen.getAllByTestId('earlier-import-row').map((row) => row.getAttribute('data-import-id'))
}

function historyRow(id: string) {
  const row = screen.getAllByTestId('earlier-import-row').find((candidate) => candidate.getAttribute('data-import-id') === id)
  expect(row, `instrument: history must render the card for ${id}`).toBeDefined()
  return row!
}

async function historySettled() {
  await waitFor(() => expect(client.getQueryState(['package-imports'])).toMatchObject({ status: 'success', fetchStatus: 'idle' }))
  // Flush query notifications before reading the DOM, not an expiry wait.
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
}

function insideCacheWindow(cachedAt: number) {
  expect(Date.now() - cachedAt, 'precondition: observe history before the original 30 s freshness window expires').toBeLessThan(30_000)
}

async function prime(loseApplyAnswer = false) {
  network(loseApplyAnswer)
  const initial = await mount(historyBox())
  await screen.findByTestId('earlier-import-row')
  await historySettled()
  expect(historyIds(), 'instrument: the first real GET seeds only A').toEqual([IMPORT_A])
  expect(requests('GET', IMPORTS_PATH)).toEqual([{ method: 'GET', path: IMPORTS_PATH, body: null }])
  const cachedAt = client.getQueryState(['package-imports'])!.dataUpdatedAt
  initial.unmount()

  // No-mutation control: an ordinary remount must still use the fresh cache.
  insideCacheWindow(cachedAt)
  const unchanged = await mount(historyBox())
  await historySettled()
  expect(historyIds()).toEqual([IMPORT_A])
  expect(requests('GET', IMPORTS_PATH), 'control: mounting alone must not trigger a second GET').toHaveLength(1)
  expect(sent.filter((request) => request.method !== 'GET'), 'control: no mutation seeded the cache').toEqual([])
  unchanged.unmount()
  return cachedAt
}

async function applyFromConfirm() {
  const applied = vi.fn()
  const confirm = await mount(<ImportConfirmStep stagingId={IMPORT_B} preview={preview()} onApplied={applied} onBack={vi.fn()} />)
  const importButton = await screen.findByRole('button', { name: /^Import$/ })
  await waitFor(() => expect(importButton).toBeEnabled())
  expect(screen.getByRole('combobox')).toHaveTextContent('General')
  fireEvent.click(importButton)
  await waitFor(() => expect(applied).toHaveBeenCalledTimes(1))
  expect(applied).toHaveBeenCalledWith(imported(), 'General')
  expect(requests('POST', APPLY_PATH), 'apply must be sent exactly once with the chosen workspace').toEqual([
    { method: 'POST', path: APPLY_PATH, body: { mode: 'new', workspace_id: WORKSPACE_ID } },
  ])
  confirm.unmount()
}

async function observeAfterMutation(cachedAt: number) {
  insideCacheWindow(cachedAt)
  await mount(historyBox())
  await screen.findAllByTestId('earlier-import-row')
  await historySettled()
  insideCacheWindow(cachedAt)
  // These are copied values, captured BEFORE a history-card Undo can perform
  // its own working refresh. A later Undo must not conceal stale history here.
  return {
    importsGets: requests('GET', IMPORTS_PATH).length,
    firstCard: historyIds()[0],
    cardIds: historyIds(),
    undoCardIds: screen.getAllByTestId('earlier-import-row')
      .filter((row) => within(row).queryByRole('button', { name: 'Undo this import' }) !== null)
      .map((row) => row.getAttribute('data-import-id')),
  }
}

async function undoHistoryCard(id: string) {
  const before = sent.filter((request) => request.method === 'POST' && request.path.endsWith('/undo'))
  fireEvent.click(within(historyRow(id)).getByRole('button', { name: 'Undo this import' }))
  const dialog = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
  fireEvent.click(within(dialog).getByRole('button', { name: 'Undo 1 item' }))
  await waitFor(() => expect(
    sent.filter((request) => request.method === 'POST' && request.path.endsWith('/undo')),
    `Undo on card ${id} must send that card's id, never a sibling's`,
  ).toEqual([...before, { method: 'POST', path: `/api/v1/packages/import/${id}/undo`, body: null }]))
  await waitFor(() => expect(within(historyRow(id)).getByText('This import was undone.', { exact: true })).toBeVisible())
  expect(within(historyRow(id)).queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
}

beforeEach(() => {
  sent = []
  unexpected = []
  identity = currentIdentityMode()
  rememberIdentityMode('local')
  document.cookie = 'csrf=obs4-history-cache; path=/'
  client = new QueryClient({ defaultOptions: applicationQueryClient.getDefaultOptions() })
  expect(client.getDefaultOptions().queries?.staleTime, 'instrument: retain the real app freshness default').toBe(30_000)
})

afterEach(async () => {
  cleanup()
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
  client.clear()
  vi.restoreAllMocks()
  rememberIdentityMode(identity)
  document.cookie = 'csrf=; max-age=0; path=/'
  sessionStorage.clear()
  expect(unexpected, 'an undeclared request must not masquerade as an OBS-4 cache failure').toEqual([])
})

describe('#1094 OBS-4 Earlier imports freshness', () => {
  it('apply refetches history within 30 s and shows B before A; each card Undo sends its own id', async () => {
    const cachedAt = await prime()
    await applyFromConfirm()
    expect(requests('GET', READBACK_PATH), 'a received apply answer needs no read-back').toEqual([])
    const observed = await observeAfterMutation(cachedAt)

    // Passing controls even on RED: A's own Undo refetches the server snapshot
    // containing B. Click A FIRST (not the newest card), then B, to catch any
    // accidental "all Undo buttons target the first card" implementation.
    await undoHistoryCard(IMPORT_A)
    expect(historyIds(), 'instrument: the server really has the newer B snapshot').toEqual([IMPORT_B, IMPORT_A])
    await undoHistoryCard(IMPORT_B)
    expect(observed, 'OBS-4: the snapshot BEFORE either history-card Undo must already have refreshed after apply').toEqual({
      importsGets: 2, firstCard: IMPORT_B, cardIds: [IMPORT_B, IMPORT_A], undoCardIds: [IMPORT_B, IMPORT_A],
    })
  })

  it('result-screen Undo refetches history within 30 s, shows B first as undone, and leaves A Undo bound to A', async () => {
    const cachedAt = await prime()
    const undone = vi.fn()
    const result = await mount(
      <ImportResultWithUndo result={imported()} stagingId={IMPORT_B} workspaceName="General"
        onOpenTeam={vi.fn()} onImportAnother={vi.fn()} onOpenChat={vi.fn()} onStartOver={vi.fn()} onUndone={undone} />,
    )
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Undo 1 item' }))
    await waitFor(() => expect(undone).toHaveBeenCalledTimes(1))
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeVisible()
    expect(requests('POST', `/api/v1/packages/import/${IMPORT_B}/undo`)).toEqual([
      { method: 'POST', path: `/api/v1/packages/import/${IMPORT_B}/undo`, body: null },
    ])
    result.unmount()
    const observed = await observeAfterMutation(cachedAt)

    await undoHistoryCard(IMPORT_A)
    expect(within(historyRow(IMPORT_B)).getByText('This import was undone.', { exact: true })).toBeVisible()
    expect(within(historyRow(IMPORT_B)).queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
    expect(observed, 'OBS-4: history must refresh after result Undo, not only after its own Undo').toEqual({
      importsGets: 2, firstCard: IMPORT_B, cardIds: [IMPORT_B, IMPORT_A], undoCardIds: [IMPORT_A],
    })
  })

  it('read-back control: a lost apply answer confirmed committed refetches history within 30 s without resending apply', async () => {
    const cachedAt = await prime(true)
    await applyFromConfirm()
    expect(requests('GET', READBACK_PATH), 'B8R-16: a GET, not a second apply, proves the committed outcome').toEqual([
      { method: 'GET', path: READBACK_PATH, body: null },
    ])
    const observed = await observeAfterMutation(cachedAt)
    expect(observed, 'OBS-4: a committed read-back must also replace cached A with the newest-first B,A history').toEqual({
      importsGets: 2, firstCard: IMPORT_B, cardIds: [IMPORT_B, IMPORT_A], undoCardIds: [IMPORT_B, IMPORT_A],
    })
    expect(requests('POST', APPLY_PATH), 'reading history must never replay the mutation').toHaveLength(1)
  })
})
