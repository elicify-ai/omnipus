// #1094 R5 regression additions, commissioned by the lead after report-1.
// Oracles: lead Decision B (Download 404 -> EXPORT_STALE_NOTICE + same choice),
// docs/export-import.md::How to export (no page download dispatch),
// contracts/components/schemas/PackageExportPlanRequest.yaml (pick request),
// CA ruling 83 addendum (Chosen order is the person's own, stable order).
// Expected IDs/copy below were fixed in plan-2.md before any execution.
//
// REAL: file-route, wizard, picker/dialog, selection, Download, navigation,
// package API functions, HTTP transport and generated response validators.
// Doubles: global fetch and window.open only, at the process edge. The app
// authentication shell is outside this route boundary; local mode/CSRF are
// explicit preconditions. These are regressions, not historical RED proof.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { Route } from '@/routes/_app/export-import'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import { mutationRetryDelay, shouldRetryMutation, shouldRetryQuery } from '@/lib/queryClient'
import type { PackageCatalog, PackageExportPlan } from '@/lib/api/packages'

const PLAN_ID = '11111111-1111-4111-8111-000000001094'
const PLAN_PATH = '/api/v1/packages/export/plan'
const READ_PATH = `${PLAN_PATH}/${PLAN_ID}`
const STALE_NOTICE = 'Your items changed since you pressed Export. Check your choice and press Export again.'
// Deliberately not catalog order: Coder, Helper, Writer. Sorting or reversing
// this user choice is wrong, even if it happens to contain the same IDs.
const EXPECTED_REQUEST = {
  scope: 'pick',
  agent_ids: ['a-writer', 'a-coder', 'a-helper'],
  roots: [],
  exclude: [],
  types: [], // No owned parts are offered by this catalog; empty means none.
}
const EXPECTED_CHOSEN = ['Remove Writer from export', 'Remove Coder from export', 'Remove Helper from export']
const CATALOG: PackageCatalog = {
  scopes: [{ scope: 'pick', label: 'Pick items', available: true }],
  kinds: [{ kind: 'agent', label_one: 'agent', label_many: 'Agents', available: true, root_eligible: true }],
  items: [
    { ref: 'agent:a-coder', kind: 'agent', id: 'a-coder', name: 'Coder', agent_kind: 'worker', exportable: true, requires: [] },
    { ref: 'agent:a-helper', kind: 'agent', id: 'a-helper', name: 'Helper', agent_kind: 'worker', exportable: true, requires: [] },
    { ref: 'agent:a-writer', kind: 'agent', id: 'a-writer', name: 'Writer', agent_kind: 'main', exportable: true, requires: [] },
  ],
  options: [],
}

// not-wire-format: observations at the mocked fetch edge, not a product type.
interface SentRequest { path: string; method: string; body: unknown }

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function plan(): PackageExportPlan {
  return {
    plan_id: PLAN_ID,
    // The response's 30-minute lifetime is a fixture precondition, not a
    // timing oracle. Neither test asserts elapsed time or a measured size.
    created_at: new Date().toISOString(),
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    scope: 'pick',
    elements: [],
    left_out: [],
    needs_secrets: [],
    disclosures: [],
    file_name: 'omnipus-3-agents-2026-12-07.omnpkg',
  }
}

function heldResponse() {
  let resolve!: (response: Response) => void
  const promise = new Promise<Response>((done) => { resolve = done })
  return { promise, resolve }
}

let sent: SentRequest[]
let unexpected: SentRequest[]
let client: QueryClient | undefined
let identity: ReturnType<typeof currentIdentityMode>

function network(read: Promise<Response>) {
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request: SentRequest = {
      path: new URL(String(input), 'http://localhost').pathname,
      method: init?.method ?? 'GET',
      body: typeof init?.body === 'string' ? JSON.parse(init.body) : null,
    }
    sent.push(request)
    if (request.method === 'GET' && request.path === '/api/v1/packages/catalog') return json(200, CATALOG)
    if (request.method === 'POST' && request.path === PLAN_PATH) return json(201, plan())
    if (request.method === 'GET' && request.path === READ_PATH) return read
    unexpected.push(request)
    throw new Error(`Unexpected fetch: ${request.method} ${request.path}`)
  })
}

async function renderPage() {
  client = new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetryQuery },
      mutations: { retry: shouldRetryMutation, retryDelay: mutationRetryDelay },
    },
  })
  const root = createRootRoute({ component: Outlet })
  const app = createRoute({ getParentRoute: () => root, id: '_app', component: Outlet })
  // The actual file-route registration, limited to this flow. No replacement
  // page or useNavigate/useSearch mock can manufacture the return transition.
  const linked = Route.update({
    id: '/export-import', path: '/export-import', getParentRoute: () => app,
  } as Parameters<typeof Route.update>[0])
  const router = createRouter({
    routeTree: root.addChildren([app.addChildren([linked])]),
    history: createMemoryHistory({ initialEntries: ['/export-import?wizard=export'] }),
    defaultPendingMinMs: 0,
  })
  const page = <QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>
  const rendered = render(page)
  await act(async () => { await router.load() })
  await screen.findByRole('button', { name: 'Add to export' })
  return { router, rerender: () => rendered.rerender(page) }
}

async function chooseThreeAgents() {
  fireEvent.click(screen.getByRole('button', { name: 'Add to export' }))
  const dialog = await screen.findByRole('dialog')
  // One dialog, three deliberate clicks: insertion order differs from both
  // the server catalog and the alphabetic/ID order.
  for (const name of [/Writer/, /Coder/, /Helper/]) {
    fireEvent.click(within(dialog).getByRole('checkbox', { name }))
  }
  fireEvent.click(within(dialog).getByRole('button', { name: 'Add 3 items' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(chosenRows(), 'setup: the real picker kept the three clicks in chosen order').toEqual(EXPECTED_CHOSEN)
}

function chosenRows() {
  return within(screen.getByRole('list', { name: 'Chosen items' }))
    .getAllByRole('button', { name: /^Remove .+ from export$/ })
    .map((button) => button.getAttribute('aria-label'))
}

function planPosts() {
  return sent.filter((request) => request.method === 'POST' && request.path === PLAN_PATH)
}

beforeEach(() => {
  sent = []
  unexpected = []
  identity = currentIdentityMode()
  rememberIdentityMode('local')
  document.cookie = 'csrf=fe-map-wizard-regressions; path=/'
})

afterEach(() => {
  cleanup()
  client?.clear()
  client = undefined
  vi.restoreAllMocks()
  rememberIdentityMode(identity)
  document.cookie = 'csrf=; max-age=0; path=/'
  expect(unexpected, 'only the declared process-edge requests may occur').toEqual([])
})

describe('#1094 R5 real export route regressions', () => {
  it('Download read 404 returns to pick with the exact stale notice and the same selection, without any download dispatch', async () => {
    const read = heldResponse()
    const fetch = network(read.promise)
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    const page = await renderPage()
    await chooseThreeAgents()
    fireEvent.click(screen.getByRole('button', { name: /^Export$/ }))
    await screen.findByText('Preparing your file…')
    await waitFor(() => expect(sent.filter((request) => request.path === READ_PATH)).toHaveLength(1))
    expect(new URLSearchParams(page.router.state.location.searchStr).get('step')).toBe('download')
    expect(planPosts(), 'positive control: real plan transport reached fetch once').toEqual([
      { method: 'POST', path: PLAN_PATH, body: EXPECTED_REQUEST },
    ])
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()

    await act(async () => { read.resolve(json(404, { code: 'plan_not_found', error: 'gone' })) })

    expect(await screen.findByText(STALE_NOTICE, { exact: true })).toBeVisible()
    expect(await screen.findByRole('heading', { name: /^Export$/ })).toBeVisible()
    await waitFor(() => expect(new URLSearchParams(page.router.state.location.searchStr).get('step')).toBe('choose'))
    expect(page.router.state.location.pathname).toBe('/export-import')
    expect(chosenRows(), '404 return preserves every chosen agent and its order, not an empty/preselected default').toEqual(EXPECTED_CHOSEN)
    expect(screen.getByRole('button', { name: /^Export$/ })).toBeEnabled()
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
    expect(screen.queryByText('The review expired. Check your choice and review again.')).not.toBeInTheDocument()
    expect(planPosts(), '404 must not dispatch another plan or a legacy export').toEqual([
      { method: 'POST', path: PLAN_PATH, body: EXPECTED_REQUEST },
    ])
    expect(sent.filter((request) => request.path === READ_PATH)).toEqual([
      { method: 'GET', path: READ_PATH, body: null },
    ])
    expect(sent.filter((request) => request.path.endsWith('/file') || request.path === '/api/v1/packages/export')).toEqual([])
    expect(open, '404 must not initiate a browser download either').not.toHaveBeenCalled()
    expect(fetch.mock.calls.length, 'the no-dispatch assertions observe a live fetch instrument').toBe(sent.length)
  })

  it('three chosen agents reach the real plan transport in exact chosen order exactly once per Export action', async () => {
    const read = heldResponse()
    network(read.promise)
    const page = await renderPage()
    await chooseThreeAgents()
    fireEvent.click(screen.getByRole('button', { name: /^Export$/ }))
    await screen.findByText('Preparing your file…')
    expect(planPosts(), 'the whole request preserves all three IDs in click order and is sent only once').toEqual([
      { method: 'POST', path: PLAN_PATH, body: EXPECTED_REQUEST },
    ])

    await act(async () => { read.resolve(json(200, plan())) })
    expect(await screen.findByRole('link', { name: 'Download file' })).toHaveAttribute('href', `${READ_PATH}/file`)
    await act(async () => { page.rerender() })

    expect(new URLSearchParams(page.router.state.location.searchStr).get('step')).toBe('download')
    expect(planPosts(), 'settling the read and rerendering must not resend or reorder the original plan request').toEqual([
      { method: 'POST', path: PLAN_PATH, body: EXPECTED_REQUEST },
    ])
    expect(sent.filter((request) => request.path === READ_PATH)).toEqual([
      { method: 'GET', path: READ_PATH, body: null },
    ])
    expect(sent.filter((request) => request.method !== 'GET'), 'there is no hidden second write at another package URL').toEqual([
      { method: 'POST', path: PLAN_PATH, body: EXPECTED_REQUEST },
    ])
  })
})
