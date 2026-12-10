// #1094 R2 regression pack: Restore must reach the real wizard's Confirm on
// Replace, not merely a directly mounted ImportConfirmStep with a test prop.
// Oracles: spec-b8-replace-merge-undo.md::B8R-25 / B8-S-36 (Q126 B),
// "What B8 adds" (ordinary Import defaults to Add as new), and the R2 brief.
// Expected choices/addresses were fixed in plan-1.md before product-code reading.
//
// REAL: file route, search validation/navigation, ImportWizard, file upload,
// Preview, Confirm, ModeChoice, API transport and generated preview validation.
// DOUBLE: fetch only. No replacement wizard, step, router hook or import record.
// A cold Preview/Confirm link deliberately cancels the upload, so first upload
// through the real File step to give this mounted wizard its held preview.
// The two Confirm cases then navigate directly to the requested Confirm search,
// independently of Continue; the third case tests Continue's address itself.
// Author fault probes are regression evidence, not independent CHECK or a
// historical pre-fix RED run. Formal CHECK remains a different instance.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { Route, type ExportImportSearch } from '@/routes/_app/export-import'
import { PackageImportPreviewSchema, type PackageImportPreview } from '@/lib/api/packages'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import { IMPORT_RECORD_KEY } from '../importRecord'

const STAGING_ID = 'restore-wizard-1094'
const IMPORT_PATH = '/api/v1/packages/import'
const REPLAN_PATH = `${IMPORT_PATH}/${STAGING_ID}/preview`

// Contract-valid fixture, not an oracle read back from the implementation.
// The 30-minute expiry is only an unexpired-upload precondition, not a timer test.
function preview(mode: 'new' | 'replace'): PackageImportPreview {
  const value: PackageImportPreview = {
    staging_id: STAGING_ID,
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg', format_version: 3, scope: 'agents',
      elements: [{ type: 'agent', schema: 1, source_id: 'writer', name: 'Writer', files: ['agent.json'] }],
      counts: {}, files: {}, source_build: 'v0.1.1',
      created_at: '2026-12-08T00:00:00Z', includes_sessions: false, needs_secrets: [],
    },
    will_add: [], skipped_elements: [], warnings: [], needs_secrets: [],
    mode, plan_digest: (mode === 'new' ? 'a' : 'b').repeat(64),
    items: [{
      ref: 'agent:writer', kind: 'agent', kind_label: 'Agents', source_id: 'writer', name: 'Writer',
      action: mode === 'new' ? 'add' : 'replace',
      proposed_name: mode === 'new' ? 'Writer (imported)' : 'Writer',
      target_id: 'writer-here', target_name: 'Writer', renamed: mode === 'new',
    }],
  }
  PackageImportPreviewSchema.parse(value)
  return value
}

// not-wire-format: observations at the fetch process edge, never a gateway type.
interface RequestSeen { method: string; path: string; body: unknown }
let seen: RequestSeen[]
let unexpected: RequestSeen[]
let client: QueryClient | undefined
let identity: ReturnType<typeof currentIdentityMode>

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

beforeEach(() => {
  identity = currentIdentityMode()
  rememberIdentityMode('local')
  sessionStorage.removeItem(IMPORT_RECORD_KEY)
  document.cookie = 'csrf=restore-wizard-1094; path=/'
  seen = []
  unexpected = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request: RequestSeen = {
      method: init?.method ?? 'GET',
      path: new URL(String(input), 'http://localhost').pathname,
      body: typeof init?.body === 'string' ? JSON.parse(init.body) : null,
    }
    seen.push(request)
    if (request.method === 'GET' && request.path === '/api/v1/packages/imports') return json({ imports: [] })
    if (request.method === 'POST' && request.path === IMPORT_PATH) return json(preview('new'), 201)
    if (request.method === 'POST' && request.path === REPLAN_PATH) return json(preview('replace'))
    if (request.method === 'GET' && request.path === '/api/v1/workspaces') return json([])
    // Real wizard unmount cleanup cancels an upload that was never applied.
    if (request.method === 'DELETE' && request.path === `${IMPORT_PATH}/${STAGING_ID}`) return new Response(null, { status: 204 })
    unexpected.push(request)
    throw new Error(`Unexpected fetch: ${request.method} ${request.path}`)
  })
})

afterEach(async () => {
  cleanup()
  // Flush the wizard's documented setTimeout(0) leave-cancel before restoring
  // the fetch edge; this is teardown settlement, never an elapsed-time oracle.
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
  client?.clear()
  client = undefined
  vi.restoreAllMocks()
  sessionStorage.removeItem(IMPORT_RECORD_KEY)
  document.cookie = 'csrf=; max-age=0; path=/'
  rememberIdentityMode(identity)
  expect(unexpected, 'no undeclared network request, including apply, may occur').toEqual([])
})

async function openPreview(mode?: 'replace') {
  client = new QueryClient({ defaultOptions: {
    queries: { retry: false, gcTime: 0 }, mutations: { retry: false },
  } })
  const root = createRootRoute({ component: Outlet })
  const app = createRoute({ getParentRoute: () => root, id: '_app', component: Outlet })
  const linked = Route.update({
    id: '/export-import', path: '/export-import', getParentRoute: () => app,
  } as Parameters<typeof Route.update>[0])
  const router = createRouter({
    routeTree: root.addChildren([app.addChildren([linked])]),
    history: createMemoryHistory({ initialEntries: [`/export-import?wizard=import&step=file${mode ? '&mode=replace' : ''}`] }),
    defaultPendingMinMs: 0,
  })
  const { container } = render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
  await act(async () => { await router.load() })
  await screen.findByRole('button', { name: 'Choose a bundle file' })
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')
  expect(input, 'setup: upload through the real wizard file input').not.toBeNull()
  fireEvent.change(input!, { target: { files: [new File(['fixture'], 'writer.omnpkg', { type: 'application/octet-stream' })] } })
  await screen.findByRole('button', { name: 'Continue' })
  await waitFor(() => expect(new URLSearchParams(router.state.location.searchStr).get('step')).toBe('preview'))
  expect(seen.filter((request) => request.method === 'POST' && request.path === IMPORT_PATH), 'setup: one real upload reached fetch').toEqual([
    { method: 'POST', path: IMPORT_PATH, body: null },
  ])
  return router
}

function expectChoices(selected: 'new' | 'replace') {
  expect(screen.getAllByRole('radio'), 'Confirm exposes exactly the three specified choices').toHaveLength(3)
  expect(screen.getByRole('radio', { name: /Add as new/ }), `Add as new selected only for ordinary Import (${selected})`).toHaveAttribute('aria-checked', String(selected === 'new'))
  expect(screen.getByRole('radio', { name: /Replace/ }), `Restore must select Replace, not Add as new (${selected})`).toHaveAttribute('aria-checked', String(selected === 'replace'))
  expect(screen.getByRole('radio', { name: /Merge/ }), 'Merge is not a default in either entry path').toHaveAttribute('aria-checked', 'false')
}

describe('#1094 Restore mode through the real import wizard route (Q126 B)', () => {
  it('confirm address with mode=replace selects Replace in the wizard, not the ordinary Add as new default', async () => {
    const router = await openPreview('replace')
    const search: ExportImportSearch = { wizard: 'import', step: 'confirm', staging_id: STAGING_ID, mode: 'replace' }
    await act(async () => { await router.navigate({ to: '/export-import', search }) })
    await screen.findByRole('radiogroup')
    expectChoices('replace')
    await waitFor(() => expect(seen.filter((request) => request.path === REPLAN_PATH)).toEqual([
      { method: 'POST', path: REPLAN_PATH, body: { mode: 'replace' } },
    ]))
  })

  it('confirm address without mode selects Add as new and never silently selects Replace or replans', async () => {
    const router = await openPreview()
    const search: ExportImportSearch = { wizard: 'import', step: 'confirm', staging_id: STAGING_ID }
    await act(async () => { await router.navigate({ to: '/export-import', search }) })
    await screen.findByRole('radiogroup')
    expectChoices('new')
    expect(seen.filter((request) => request.path === REPLAN_PATH), 'ordinary Import must not silently replan as Replace').toEqual([])
  })

  it('preview Continue retains mode=replace and the staging ID in the next Confirm address', async () => {
    const router = await openPreview('replace')
    expect(Object.fromEntries(new URLSearchParams(router.state.location.searchStr)), 'setup: Preview carries the Restore search').toEqual({
      wizard: 'import', step: 'preview', staging_id: STAGING_ID, mode: 'replace',
    })
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(new URLSearchParams(router.state.location.searchStr).get('step')).toBe('confirm'))
    expect(Object.fromEntries(new URLSearchParams(router.state.location.searchStr)), 'Continue must not drop the Restore mode from the next address').toEqual({
      wizard: 'import', step: 'confirm', staging_id: STAGING_ID, mode: 'replace',
    })
    await screen.findByRole('radiogroup')
    expectChoices('replace')
  })
})
