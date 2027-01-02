import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider, useSearch } from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import type { PackageImportPreview } from '@/lib/api/generated/openapi-types'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import { validateExportImportSearch } from '@/routes/_app/export-import'
import { ImportWizard } from './ImportWizard'

const PATH = '/export-import'
const IMPORT = '/api/v1/packages/import'
const STAGING = '51ec4308-985c-462f-8f00-ac8f4c433424'
const PRESENT = 'Memory of Jim is left out with Add as new. Use Replace or Merge to add these notes.'
const MISSING = "Memory of Mia is left out because Mia isn't on this install."
const initialIdentityMode = currentIdentityMode()

afterEach(() => {
  cleanup()
  sessionStorage.clear()
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
  rememberIdentityMode(initialIdentityMode)
})

function WizardRoute() {
  return <ImportWizard search={validateExportImportSearch(useSearch({ strict: false }))} />
}

it('repeats both preview reasons when Add as new cannot import a memory-only backup', async () => {
  const now = new Date()
  const preview: PackageImportPreview = {
    staging_id: STAGING, expires_at: new Date(now.getTime() + 30 * 60_000).toISOString(), mode: 'new',
    needs_target_workspace: false, items: [], will_add: [], skipped_elements: [], needs_secrets: [],
    manifest: {
      format: 'omnpkg', format_version: 4, scope: 'everything', counts: { agent_memory: 2 },
      elements: [{ id: 'jim', name: 'Jim' }, { id: 'mia', name: 'Mia' }].map(({ id, name }) => ({
        type: 'agent_memory', schema: 1, source_id: `agent:${id}`, ref: `agent_memory:agent:${id}`,
        owner: `agent:${id}`, name: `Memory of ${name}`, files: [],
      })),
      files: {}, source_build: 'v0.1.1-test', created_at: now.toISOString(), includes_sessions: false, needs_secrets: [],
    },
    warnings: [
      { code: 'builtin_memory_not_in_new', ref: 'agent_memory:agent:jim', message: PRESENT },
      { code: 'builtin_memory_agent_missing', ref: 'agent_memory:agent:mia', message: MISSING },
    ],
  }
  rememberIdentityMode('local')
  document.cookie = 'csrf=memory-only-reasons; path=/'
  const requests: string[] = []
  const unexpected: string[] = []
  const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), 'http://localhost').pathname
    const request = `${init?.method ?? 'GET'} ${path}`
    requests.push(request)
    switch (request) {
      case 'GET /api/v1/workspaces': return json([])
      case 'GET /api/v1/packages/imports': return json({ imports: [] })
      case `POST ${IMPORT}`: return json(preview, 201)
      case `DELETE ${IMPORT}/${STAGING}`: return new Response(null, { status: 204 })
      default:
        unexpected.push(request)
        throw new Error(`Unexpected request: ${request}`)
    }
  })
  const root = createRootRoute({ component: Outlet })
  const wizard = createRoute({ getParentRoute: () => root, path: PATH, validateSearch: validateExportImportSearch, component: WizardRoute })
  const router = createRouter({ routeTree: root.addChildren([wizard]), history: createMemoryHistory({ initialEntries: [`${PATH}?wizard=import&step=file`] }) })
  render(<QueryClientProvider client={new QueryClient()}><RouterProvider router={router} /></QueryClientProvider>)

  expect(await screen.findByRole('button', { name: 'Choose a bundle file' })).toBeVisible()
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')
  expect(input).not.toBeNull()
  fireEvent.change(input!, { target: { files: [new File(['fixture'], 'memory-only.omnpkg', { type: 'application/octet-stream' })] } })
  expect(await screen.findByRole('heading', { name: 'Preview' })).toBeVisible()
  expect(screen.getByText(PRESENT)).toBeVisible()
  expect(screen.getByText(MISSING)).toBeVisible()

  fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByRole('heading', { name: 'Confirm' })).toBeVisible()
  const modes = within(screen.getByRole('radiogroup', { name: 'How to import' }))
  expect(modes.getByRole('radio', { name: /^Add as new/i })).toHaveAttribute('aria-checked', 'true')
  expect(screen.getByRole('button', { name: /^Import$/ })).toBeDisabled()
  expect(screen.queryByRole('heading', { name: 'Result' })).not.toBeInTheDocument()
  expect(requests.filter((r) => r.startsWith('POST '))).toEqual([`POST ${IMPORT}`])
  expect(unexpected).toEqual([])
  expect(screen.getByText(MISSING)).toBeVisible()
  expect(screen.getByText(PRESENT)).toBeVisible()
})
