// #1094, export-memory-and-full-backup-spec FR-21: a refused memory note "is
// refused and names the note". The real import wizard drives the File and
// Confirm steps; only fetch is a double.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider, useSearch } from '@tanstack/react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ErrorResponse, PackageImportPlanRequest, PackageImportPreview, Workspace } from '@/lib/api/generated/openapi-types'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import { validateExportImportSearch } from '@/routes/_app/export-import'
import { ImportWizard } from './ImportWizard'

const PATH = '/export-import'
const IMPORT = '/api/v1/packages/import'
const STAGING = '51ec4308-985c-462f-8f00-ac8f4c433424'
const PREVIEW = `${IMPORT}/${STAGING}/preview`
const AGENT_SENTENCE = 'The agent in this bundle is not valid.'
const LIMIT_SENTENCE = 'most is 8 GB'
const NOTE = 'omnipus/memory/agent/mia/memories/odd-header-note.md'

function WizardRoute() {
  const search = validateExportImportSearch(useSearch({ strict: false }))
  return search.wizard === 'import' ? <ImportWizard search={search} /> : null
}

function mount() {
  const root = createRootRoute({ component: Outlet })
  const wizard = createRoute({ getParentRoute: () => root, path: PATH, validateSearch: validateExportImportSearch, component: WizardRoute })
  const router = createRouter({ routeTree: root.addChildren([wizard]), history: createMemoryHistory({ initialEntries: [`${PATH}?wizard=import&step=file`] }) })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function iso(offset = 0) {
  return new Date(Date.now() + offset).toISOString()
}

// A bundle that holds only the notes of a built-in agent: Add as new takes
// nothing from it, Replace and Merge read the notes on the Confirm step.
function staged(): PackageImportPreview {
  const ref = 'agent_memory:agent:mia'
  return {
    staging_id: STAGING, expires_at: iso(30 * 60_000), mode: 'new',
    manifest: {
      format: 'omnpkg', format_version: 4, scope: 'everything', counts: { agent_memory: 1 },
      elements: [{ type: 'agent_memory', schema: 1, source_id: 'agent:mia', ref, owner: 'agent:mia', name: 'Memory of Mia', files: [] }],
      files: {}, source_build: 'v0.1.1-test', created_at: iso(), includes_sessions: false, needs_secrets: [],
    },
    will_add: [], skipped_elements: [], needs_secrets: [], items: [],
    warnings: [{ code: 'fixture_new_omission', ref, message: 'Memory of Mia is left out with Add as new.' }],
  }
}

function edge(upload: { body: unknown; status: number }, replan?: { body: unknown; status: number }) {
  const replans: PackageImportPlanRequest[] = []
  const unexpected: string[] = []
  const workspace: Workspace = {
    id: '41414141-4141-4141-8141-414141414141', name: 'Observatory', status: 'active', is_default: true, pinned: false,
    pin_order: 0, task_count: 0, created_at: iso(), updated_at: iso(), revision: 'c'.repeat(64),
  }
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), 'http://localhost').pathname
    const method = init?.method ?? 'GET'
    if (method === 'GET' && path === '/api/v1/workspaces') return json([workspace])
    if (method === 'GET' && path === '/api/v1/packages/imports') return json({ imports: [] })
    if (method === 'POST' && path === IMPORT) return json(upload.body, upload.status)
    if (method === 'POST' && path === PREVIEW && replan) {
      replans.push(JSON.parse(String(init?.body)) as PackageImportPlanRequest)
      return json(replan.body, replan.status)
    }
    if (method === 'DELETE' && path === `${IMPORT}/${STAGING}`) return new Response(null, { status: 204 })
    unexpected.push(`${method} ${path}`)
    throw new Error(`Unexpected import request: ${method} ${path}`)
  })
  return { replans, unexpected }
}

async function chooseFile() {
  mount()
  expect(await screen.findByRole('button', { name: 'Choose a bundle file' })).toBeVisible()
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')
  expect(input).not.toBeNull()
  fireEvent.change(input!, { target: { files: [new File(['x'], 'bundle.omnpkg')] } })
}

async function chooseOnConfirm(mode: 'replace' | 'merge', net: ReturnType<typeof edge>) {
  await chooseFile()
  expect(await screen.findByRole('heading', { name: 'Preview' })).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByRole('heading', { name: 'Confirm' })).toBeVisible()
  const choices = within(await screen.findByRole('radiogroup', { name: 'How to import' }))
  fireEvent.click(choices.getByRole('radio', { name: mode === 'replace' ? /^Replace/i : /^Merge/i }))
  await waitFor(() => expect(net.replans).toEqual([{ mode }]))
}

// The text of the one alert the File step shows for a refused upload.
async function uploadAlert(refusal: ErrorResponse, status: number) {
  const net = edge({ body: refusal, status })
  await chooseFile()
  const alert = await screen.findByRole('alert')
  expect(net.unexpected).toEqual([])
  return alert
}

let priorMode: ReturnType<typeof currentIdentityMode>
beforeEach(() => {
  priorMode = currentIdentityMode()
  rememberIdentityMode('local')
  document.cookie = 'csrf=refused-note-screen-fixture; path=/'
})
afterEach(() => {
  cleanup()
  sessionStorage.clear()
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
  rememberIdentityMode(priorMode)
})

describe('Confirm step, notes of a built-in agent (#1094)', () => {
  it.each(['replace', 'merge'] as const)('a refused note is named and there is no Retry (%s)', async (mode) => {
    const refusal: ErrorResponse = {
      error: 'The memory note odd-header-note.md could not be imported.',
      code: 'invalid_element',
      details: { element_type: 'agent_memory', file: NOTE, reason: 'note' },
    }
    const net = edge({ body: staged(), status: 201 }, { body: refusal, status: 422 })
    await chooseOnConfirm(mode, net)
    expect(await screen.findByText(/odd-header-note\.md/)).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
    expect(screen.queryByText(AGENT_SENTENCE)).not.toBeInTheDocument()
    expect(net.unexpected).toEqual([])
  })

  it.each([
    ['a note over the size limit', 413, 'big-note.md', {
      error: 'The memory note big-note.md is too large.', code: 'package_too_large',
      details: { limit: 'file', type: 'agent_memory', file: 'omnipus/memory/agent/mia/memories/big-note.md' },
    }],
    ['a missing memory file', 422, 'omnipus/memory/agent/mia/memories/lost-note.md', {
      error: 'an element in the package is not valid: missing_file', code: 'invalid_element',
      details: { element_type: 'agent_memory', file: 'omnipus/memory/agent/mia/memories/lost-note.md', reason: 'missing_file' },
    }],
  ] as Array<[string, number, string, ErrorResponse]>)('another refused file is named and there is no Retry: %s', async (_case, status, named, refusal) => {
    const net = edge({ body: staged(), status: 201 }, { body: refusal, status })
    await chooseOnConfirm('replace', net)
    expect(await screen.findByText((text) => text.includes(named))).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
    expect(screen.queryByText(AGENT_SENTENCE)).not.toBeInTheDocument()
    expect(screen.queryByText((text) => text.includes(LIMIT_SENTENCE))).not.toBeInTheDocument()
    expect(net.unexpected).toEqual([])
  })

  it('control: another failure of the preview still offers Retry', async () => {
    const net = edge({ body: staged(), status: 201 }, { body: { error: 'internal server error' }, status: 500 })
    await chooseOnConfirm('merge', net)
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    expect(net.unexpected).toEqual([])
  })
})

describe('File step, a note over the size limit (#1094)', () => {
  it('names the note and its limit and does not blame the size of the whole bundle', async () => {
    const alert = await uploadAlert({
      error: 'The memory note big-note.md is too large.',
      code: 'package_too_large',
      details: { limit: 'file', type: 'agent_memory', file: 'omnipus/memory/agent/mia/memories/big-note.md' },
    }, 413)
    expect(alert).toHaveTextContent('big-note.md')
    expect(alert).toHaveTextContent('1 MB')
    expect(alert).not.toHaveTextContent(LIMIT_SENTENCE)
  })

  it('control: a bundle over the limit still gets the 8 GB sentence', async () => {
    const alert = await uploadAlert({ error: 'the package is too large', code: 'package_too_large', details: { limit: 'bundle' } }, 413)
    expect(alert).toHaveTextContent(LIMIT_SENTENCE)
  })
})

describe('File step, another fault in a named file (#1094)', () => {
  it.each([
    ['memory', 'omnipus/memory/agent/mia/memories/lost-note.md'],
    ['skill', 'omnipus/skills/notes/SKILL.md'],
    ['workspace', 'omnipus/workspaces/observatory/AGENT.md'],
  ])('names the whole path and does not blame the agent (%s)', async (_kind, file) => {
    const alert = await uploadAlert({
      error: 'an element in the package is not valid: missing_file',
      code: 'invalid_element',
      details: { file, reason: 'missing_file' },
    }, 422)
    expect(alert).toHaveTextContent(file)
    expect(alert).not.toHaveTextContent(AGENT_SENTENCE)
  })

  it.each([
    ['a fault in the agent file', { element: 'writer', file: 'omnipus/agents/writer/agent.json', reason: 'agent.json is not a JSON object' }],
    ['an answer without a file', { element: 'writer', reason: 'agent.json is not a JSON object' }],
  ])('control: %s keeps the agent sentence', async (_case, details) => {
    const alert = await uploadAlert({
      error: 'an element in the package is not valid: agent.json is not a JSON object',
      code: 'invalid_element',
      details,
    }, 422)
    expect(alert).toHaveTextContent(AGENT_SENTENCE)
  })
})
