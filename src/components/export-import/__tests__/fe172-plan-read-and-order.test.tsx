// CA ruling 172 items 4–6 and addendum 23:34Z (coord 0c0f84ca), lead R2 brief 4.
// Independent oracles: one deliberate Retry after an uncoded 503; pick ->
// successful plan POST -> Download's single GET 404 -> picker and notice,
// no export; three agents -> one whole plan request in CHOSEN order; and
// D1 = A: the wizard keeps the same choice after GET 409 plan_stale.
// /workspace/logs/1094/fe-map/report-1.md lines 30, 43–45 maps the retired duties.
//
// Real: picker, wizard, download, selection rules and API transport.
// Doubles: fetch (process edge) and router navigation (external host only).
// Rows 3 and 5 use the ordinary picker, with no address preselection or Review.
// Row 1 was released by the lead under addendum 25d3a3dc; rows 1, 2 and 4
// retain their assertions. Proof-of-failability/mutations are deferred to CHECK.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import type { PackageCatalog, PackageExportPlan } from '@/lib/api/generated/openapi-types'
import {
  PackageCatalog as PackageCatalogSchema,
  PackageExportPlan as PackageExportPlanSchema,
} from '@/lib/api/generated/schemas'
import { shouldRetryMutation, mutationRetryDelay } from '@/lib/queryClient'

const { navigate } = vi.hoisted(() => ({ navigate: vi.fn() }))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigate,
}))

import { ExportChosenScreen } from '../ExportChosenScreen'
import { ExportDownloadStep } from '../ExportDownloadStep'
import { ExportWizard } from '../ExportWizard'

const PLAN_ID = '11111111-1111-4111-8111-000000000172'
const PLAN_PATH = `/api/v1/packages/export/plan/${PLAN_ID}`
const FILE_PATH = `${PLAN_PATH}/file`
const CATALOG_PATH = '/api/v1/packages/catalog'
const PLAN_CREATE_PATH = '/api/v1/packages/export/plan'
// Exact lead-amended notice: fe-map report row 5 and b7-pick-screen's oracle.
const EXPIRED_NOTICE = 'Your items changed since you pressed Export. Check your choice and press Export again.'

// Catalog order and alphabetical order are Coder, Helper, Writer. The person's
// click order below is Writer, Coder, Helper: sorting cannot satisfy the oracle.
const CATALOG: PackageCatalog = {
  scopes: [{ scope: 'pick', label: 'Pick items', available: true }],
  kinds: [{ kind: 'agent', label_one: 'Agent', label_many: 'Agents', available: true, root_eligible: true }],
  items: [
    { ref: 'agent:a-coder', kind: 'agent', id: 'a-coder', name: 'Coder', agent_kind: 'external_worker', exportable: true, requires: [] },
    { ref: 'agent:a-helper', kind: 'agent', id: 'a-helper', name: 'Helper', agent_kind: 'worker', exportable: true, requires: [] },
    { ref: 'agent:a-writer', kind: 'agent', id: 'a-writer', name: 'Writer', agent_kind: 'main', exportable: true, requires: [] },
  ],
  // No owned rows in this fixture; the full request must therefore have types: [].
  options: [],
}

function plan(): PackageExportPlan {
  return {
    plan_id: PLAN_ID,
    created_at: new Date(Date.now() - 60_000).toISOString(),
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    scope: 'pick',
    elements: [{
      type: 'agent', source_id: 'a-writer', name: 'Writer', kind: 'main',
      files: [{ path: 'omnipus/agents/a-writer/SOUL.md', size: 12 }], bytes: 12,
    }],
    left_out: [],
    needs_secrets: [],
    disclosures: [],
    file_name: 'Writer.omnpkg',
    size_estimate_bytes: 12,
  }
}

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function pathOf(url: RequestInfo | URL): string {
  return new URL(typeof url === 'string' || url instanceof URL ? String(url) : url.url, window.location.origin).pathname
}

function observeFetch() {
  return vi.spyOn(globalThis, 'fetch')
}

let fetchSpy: ReturnType<typeof observeFetch>

function sentRequests() {
  return fetchSpy.mock.calls.map(([url, init]) => ({
    method: (init?.method ?? 'GET').toUpperCase(),
    path: pathOf(url),
  }))
}

function expectNoDownloadRequest() {
  // Positive read/plan assertions in every row prove this installed fetch spy
  // sees the real transport; neither zero below is an unobserved API mock.
  expect(sentRequests().filter((r) => r.method === 'POST' && r.path === '/api/v1/packages/export'), 'no legacy export POST').toEqual([])
  expect(sentRequests().filter((r) => r.path.endsWith('/file')), 'the page never fetches bundle bytes').toEqual([])
}

function renderReal(children: ReactNode) {
  // Keep the production mutation retryer live. Step-owned retry:false, rather
  // than test defaults, must prevent any automatic package resend.
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: shouldRetryMutation, retryDelay: mutationRetryDelay } },
  })
  return render(<QueryClientProvider client={client}>{children}</QueryClientProvider>)
}

beforeEach(() => {
  navigate.mockReset()
  document.cookie = 'csrf=fe172-plan-tests; path=/'
  fetchSpy = observeFetch()
  fetchSpy.mockImplementation(async (url, init) => {
    throw new Error(`Unexpected request: ${init?.method ?? 'GET'} ${pathOf(url)}`)
  })
  // Successful network fixtures must satisfy the generated wire contracts.
  PackageCatalogSchema.parse(CATALOG)
  PackageExportPlanSchema.parse(plan())
})

afterEach(() => {
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
})

describe('CA ruling 172: replacement frontend responsibilities', () => {
  it('404 agent_not_found sends the real Download wizard to pick with the expired notice, no link and zero export requests', async () => {
    // Lead release at 22:57Z; ruling 172 addendum A (coord 25d3a3dc).
    fetchSpy.mockImplementation(async (url, init) => {
      const path = pathOf(url)
      if (path === PLAN_PATH && (init?.method ?? 'GET') === 'GET') {
        return jsonResponse(404, { code: 'agent_not_found', error: 'This agent no longer exists.' })
      }
      if (path === CATALOG_PATH && (init?.method ?? 'GET') === 'GET') return jsonResponse(200, CATALOG)
      throw new Error(`Unexpected request: ${init?.method ?? 'GET'} ${path}`)
    })
    renderReal(<ExportWizard search={{ wizard: 'export', step: 'download', plan_id: PLAN_ID, preselect: 'agent:a-writer' }} />)

    expect(await screen.findByText(EXPIRED_NOTICE)).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: 'Add to export' })).toBeEnabled()
    expect(screen.getByRole('heading', { name: /^Export$/ })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
    expect(sentRequests(), 'one failed plan read, then the actual picker catalog; no resends').toEqual([
      { method: 'GET', path: PLAN_PATH },
      { method: 'GET', path: CATALOG_PATH },
    ])
    expect(sentRequests().filter((r) => r.method === 'POST'), 'zero export or plan POSTs on missing agent').toEqual([])
    expectNoDownloadRequest()
  })

  it('uncoded 503: one explicit Retry makes exactly one further plan read and no export POST', async () => {
    let reads = 0
    fetchSpy.mockImplementation(async (url, init) => {
      if (pathOf(url) === PLAN_PATH && (init?.method ?? 'GET') === 'GET') {
        reads += 1
        return reads === 1 ? jsonResponse(503, { error: 'Service unavailable.' }) : jsonResponse(200, plan())
      }
      throw new Error(`Unexpected request: ${init?.method ?? 'GET'} ${pathOf(url)}`)
    })
    const onStale = vi.fn()
    renderReal(<ExportDownloadStep planId={PLAN_ID} onStale={onStale} onChangeChoice={vi.fn()} onExportAnother={vi.fn()} onDone={vi.fn()} />)

    const alert = await screen.findByRole('alert')
    expect(within(alert).getByText('Omnipus could not be reached. Check the connection and try again.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Change choice' })).toBeEnabled()
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
    expect(sentRequests(), 'one initial read, not an automatic retry').toEqual([{ method: 'GET', path: PLAN_PATH }])
    expect(reads).toBe(1)
    expect(onStale).toHaveBeenCalledTimes(0)
    expectNoDownloadRequest()

    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(await screen.findByRole('link', { name: 'Download file' })).toHaveAttribute('href', FILE_PATH)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(sentRequests(), 'one click adds exactly one read').toEqual([
      { method: 'GET', path: PLAN_PATH },
      { method: 'GET', path: PLAN_PATH },
    ])
    expect(reads).toBe(2)
    expect(onStale).toHaveBeenCalledTimes(0)
    expectNoDownloadRequest()
  })

  for (const code of ['plan_not_found', undefined]) {
    it(`real wizard: pick and successful plan creation, then Download 404 (${code ?? 'uncoded'}) returns to pick with the expired notice and no export request`, async () => {
      let reads = 0
      fetchSpy.mockImplementation(async (url, init) => {
        const path = pathOf(url)
        if (path === PLAN_PATH && (init?.method ?? 'GET') === 'GET') {
          reads += 1
          return jsonResponse(404, { ...(code ? { code } : {}), error: 'The plan no longer exists.' })
        }
        if (path === PLAN_CREATE_PATH && init?.method === 'POST') return jsonResponse(200, plan())
        if (path === CATALOG_PATH && (init?.method ?? 'GET') === 'GET') return jsonResponse(200, CATALOG)
        throw new Error(`Unexpected request: ${init?.method ?? 'GET'} ${path}`)
      })
      // Ruling 172 addendum: enter the way a person does, not through the
      // unsupported Review address. The choice lives only in wizard memory.
      renderReal(<ExportWizard search={{ wizard: 'export' }} />)
      fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
      const dialog = await screen.findByRole('dialog')
      fireEvent.click(within(dialog).getByRole('checkbox', { name: /Writer/ }))
      expect(within(dialog).getByText('1 selected')).toBeInTheDocument()
      fireEvent.click(within(dialog).getByRole('button', { name: 'Add 1 item' }))
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
      expect(screen.getByRole('heading', { name: 'Chosen (1)' })).toBeInTheDocument()
      expect(sentRequests(), 'choosing alone only loads the catalog').toEqual([{ method: 'GET', path: CATALOG_PATH }])
      expect(reads, 'Download has not been reached before Export').toBe(0)
      expectNoDownloadRequest()

      const exportButton = screen.getByRole('button', { name: /^Export$/ })
      expect(exportButton).toBeEnabled()
      fireEvent.click(exportButton)
      expect(await screen.findByText(EXPIRED_NOTICE)).toBeInTheDocument()
      expect(await screen.findByRole('button', { name: 'Add to export' })).toBeEnabled()
      expect(screen.getByRole('heading', { name: /^Export$/ })).toBeInTheDocument()
      expect(within(screen.getByRole('list', { name: 'Chosen items' })).getByText('Writer')).toBeInTheDocument()
      expect(screen.getByRole('heading', { name: 'Chosen (1)' })).toBeInTheDocument()
      expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /^Download$/ })).not.toBeInTheDocument()
      // Initial picker catalog -> create plan -> Download read -> remounted
      // picker catalog. The two Download observers share one plan query key.
      expect(sentRequests()).toEqual([
        { method: 'GET', path: CATALOG_PATH },
        { method: 'POST', path: PLAN_CREATE_PATH },
        { method: 'GET', path: PLAN_PATH },
        { method: 'GET', path: CATALOG_PATH },
      ])
      expect(reads, 'Download performed exactly one plan read').toBe(1)
      expectNoDownloadRequest()
    })
  }

  it('current pick screen: three agents send one full plan request in chosen order, not sorted order', async () => {
    fetchSpy.mockImplementation(async (url, init) => {
      const path = pathOf(url)
      if (path === CATALOG_PATH && (init?.method ?? 'GET') === 'GET') return jsonResponse(200, CATALOG)
      if (path === PLAN_CREATE_PATH && init?.method === 'POST') return jsonResponse(200, plan())
      throw new Error(`Unexpected request: ${init?.method ?? 'GET'} ${path}`)
    })
    const onPlan = vi.fn()
    renderReal(<ExportChosenScreen onPlan={onPlan} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
    const dialog = await screen.findByRole('dialog')
    for (const name of [/Writer/, /Coder/, /Helper/]) {
      fireEvent.click(within(dialog).getByRole('checkbox', { name }))
    }
    expect(within(dialog).getByText('3 selected')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add 3 items' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByRole('heading', { name: 'Chosen (3)' })).toBeInTheDocument()
    expect(sentRequests(), 'choosing does not create a plan until Export').toEqual([{ method: 'GET', path: CATALOG_PATH }])

    fireEvent.click(screen.getByRole('button', { name: /^Export$/ }))
    await waitFor(() => expect(onPlan).toHaveBeenCalledTimes(1))
    expect(sentRequests(), 'exactly one real plan POST and no export download').toEqual([
      { method: 'GET', path: CATALOG_PATH },
      { method: 'POST', path: PLAN_CREATE_PATH },
    ])
    const [, init] = fetchSpy.mock.calls[1]
    expect(JSON.parse(String(init?.body)), 'ruling 172 item 6: the ENTIRE plan request in click order').toEqual({
      scope: 'pick',
      agent_ids: ['a-writer', 'a-coder', 'a-helper'],
      roots: [],
      exclude: [],
      types: [],
    })
    expect(onPlan.mock.calls[0]).toEqual([PLAN_ID, {
      scope: 'pick', roots: ['agent:a-writer', 'agent:a-coder', 'agent:a-helper'], exclude: [], owned: {},
    }])
    expectNoDownloadRequest()
  })

  it('choice kept after stale: real pick-to-Download wizard returns from 409 plan_stale with the same three agents, notice and no export request', async () => {
    fetchSpy.mockImplementation(async (url, init) => {
      const path = pathOf(url)
      if (path === CATALOG_PATH && (init?.method ?? 'GET') === 'GET') return jsonResponse(200, CATALOG)
      if (path === PLAN_CREATE_PATH && init?.method === 'POST') return jsonResponse(200, plan())
      if (path === PLAN_PATH && (init?.method ?? 'GET') === 'GET') {
        return jsonResponse(409, { code: 'plan_stale', error: 'The chosen items changed.' })
      }
      throw new Error(`Unexpected request: ${init?.method ?? 'GET'} ${path}`)
    })
    // No preselect or injected initialSelection can restore a lost choice:
    // only ExportWizard carrying view.selection can satisfy the assertions.
    renderReal(<ExportWizard search={{ wizard: 'export' }} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
    const dialog = await screen.findByRole('dialog')
    for (const name of [/Writer/, /Coder/, /Helper/]) {
      fireEvent.click(within(dialog).getByRole('checkbox', { name }))
    }
    expect(within(dialog).getByText('3 selected')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add 3 items' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByRole('heading', { name: 'Chosen (3)' })).toBeInTheDocument()
    expect(sentRequests(), 'a real choice, but no plan before Export').toEqual([{ method: 'GET', path: CATALOG_PATH }])
    expectNoDownloadRequest()

    const exportButton = screen.getByRole('button', { name: /^Export$/ })
    expect(exportButton).toBeEnabled()
    fireEvent.click(exportButton)
    expect(await screen.findByText(EXPIRED_NOTICE)).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: 'Add to export' })).toBeEnabled()
    expect(screen.getByRole('heading', { name: /^Export$/ })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Chosen (3)' })).toBeInTheDocument()
    const chosen = screen.getByRole('list', { name: 'Chosen items' })
    expect(within(chosen).getAllByRole('listitem').map((item) =>
      within(item).getByText(/^(Writer|Coder|Helper)$/).textContent,
    ), 'D1 = A: the complete choice remains in chosen order').toEqual(['Writer', 'Coder', 'Helper'])
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Download$/ })).not.toBeInTheDocument()
    expect(sentRequests(), 'one create and one failed plan read, then the picker reload; no resends').toEqual([
      { method: 'GET', path: CATALOG_PATH },
      { method: 'POST', path: PLAN_CREATE_PATH },
      { method: 'GET', path: PLAN_PATH },
      { method: 'GET', path: CATALOG_PATH },
    ])
    expectNoDownloadRequest()
  })
})
