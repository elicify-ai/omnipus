// #1094, FR-12/18–22 and rows 21, 25 and 27. The actual wizards drive the
// controls, navigation, transport and response rendering. Only fetch is a
// double; the server pack, not this file, proves archive and restore bytes.
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider, useSearch } from '@tanstack/react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ErrorResponse, PackageCatalog, PackageExportPlan, PackageExportPlanRequest, PackageImportApplyRequest, PackageImportPlanRequest, PackageImportPreview, PackageImportResult, PackageItemRow, Workspace } from '@/lib/api/generated/openapi-types'
import { currentIdentityMode, rememberIdentityMode } from '@/lib/api/identityMode'
import { validateExportImportSearch } from '@/routes/_app/export-import'
import { exportCatalog, exportItem } from '../../../tests/helpers/export-chosen-fixture'
import { ExportWizard } from './ExportWizard'
import { ImportWizard } from './ImportWizard'

const PATH = '/export-import'
const IMPORT = '/api/v1/packages/import'
const EXPORT = '/api/v1/packages/export/plan'
const STAGING = '51ec4308-985c-462f-8f00-ac8f4c433424'
const PLAN = 'a4d480cf-2c77-4e16-9e5d-82b279504a13'
const APPLY = `${IMPORT}/${STAGING}/apply`
const PREVIEW = `${IMPORT}/${STAGING}/preview`
const WORKSPACE_ID = '41414141-4141-4141-8141-414141414141'
const WRITER_ID = '31313131-3131-4131-8131-313131313131'
const NEW_WRITER_ID = '21212121-2121-4121-8121-212121212121'
const DIGEST = 'd'.repeat(64)
const WRITER = 'Ordinary writer'
const EXPORT_BUTTON = /^Export(?: \d+ items?)?$/i
const IMPORT_BUTTON = /^(?:Import|Replace)(?:\s|$)/i
const MEMORY_PART = 'Agent and shared memory'
const MIA_LABEL = 'Memory of Mia'
const JIM_LABEL = 'Memory of Jim'
const NEW_OMISSION = 'Memory of Mia is left out with Add as new. Use Replace or Merge to add these notes.'
const ONLY_MEMORY_REFUSAL = 'Add as new cannot import this file: it contains only the memories of built-in agents.'
const OVERWRITE_WARNING = /This overwrites the settings and instructions of (\d+) items?\b/i
const MEMORY_ONLY_REASON = /^(?=.*\bAdd as new\b)(?=.*(?:\bonly\b.*\bmemor\w*\b|\bmemor\w*\b.*\bonly\b))(?=.*\b(?:cannot|can.t|nothing|unavailable|left out|leaves? .* out)\b).+/i
const BUILT_INS_STAY = /built-in agents\b.*(?:not included|aren.t included|(?:do not|don.t) (?:go|travel|come)|stay behind)/i
const ONLY_THEIR_MEMORY_TRAVELS = /\b(?:but|however|their|what they)\b.*\b(?:memor\w*|remembered)\b(?!.*\b(?:not|aren.t|don.t)\b).*(?:\bincluded\b|\bgo(?:es)? (?:with|along)\b|\bbacked up\b|\b(?:is|are|do|does)[.!]?$)/i

function WizardRoute() {
  const search = validateExportImportSearch(useSearch({ strict: false }))
  return search.wizard === 'import' ? <ImportWizard search={search} /> : <ExportWizard search={search} />
}

function mount(query: string) {
  const root = createRootRoute({ component: Outlet })
  const wizard = createRoute({ getParentRoute: () => root, path: PATH, validateSearch: validateExportImportSearch, component: WizardRoute })
  const router = createRouter({ routeTree: root.addChildren([wizard]), history: createMemoryHistory({ initialEntries: [`${PATH}?${query}`] }) })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
}

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function requestJson(init: RequestInit | undefined): unknown {
  if (typeof init?.body !== 'string') throw new Error('Expected the wizard to send JSON')
  return JSON.parse(init.body)
}

function iso(offset = 0) {
  return new Date(Date.now() + offset).toISOString()
}

function catalog(own: boolean): PackageCatalog {
  return {
    ...exportCatalog([
      ...(own ? [
        exportItem(`agent:${WRITER_ID}`, WRITER, { agent_kind: 'main' }),
        exportItem(`agent_memory:agent:${WRITER_ID}`, 'Agent memory', { owner: `agent:${WRITER_ID}`, bytes: 530 }),
      ] : []),
      exportItem('agent_memory:agent:mia', MIA_LABEL, { owner: 'agent:mia', bytes: 30 }),
      exportItem('agent_memory:agent:jim', JIM_LABEL, { owner: 'agent:jim', bytes: 46 }),
    ]),
    kinds: [...exportCatalog().kinds, { kind: 'agent_memory', label_one: 'Memory', label_many: 'Memory', include_option: 'memory', available: true }],
    options: [{ type: 'memory', label: 'Memory', description: 'Saved notes.', available: true, owner_kinds: ['agent', 'workspace'] }],
  }
}

function exportEdge(own: boolean) {
  const requests: string[] = []
  const plans: PackageExportPlanRequest[] = []
  const unexpected: string[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), 'http://localhost').pathname
    const method = init?.method ?? 'GET'
    requests.push(`${method} ${path}`)
    if (method === 'GET' && path === '/api/v1/packages/catalog') return json(catalog(own))
    if ((method === 'POST' && path === EXPORT) || (method === 'GET' && path === `${EXPORT}/${PLAN}`)) {
      if (method === 'POST') plans.push(requestJson(init) as PackageExportPlanRequest)
      const p: PackageExportPlan = {
        plan_id: PLAN, scope: plans.at(-1)?.scope ?? 'everything', created_at: iso(), expires_at: iso(30 * 60_000),
        elements: [], left_out: [], needs_secrets: [], disclosures: [], file_name: 'backup.omnpkg',
      }
      return json(p, method === 'POST' ? 201 : 200)
    }
    unexpected.push(`${method} ${path}`)
    throw new Error(`Unexpected export request: ${method} ${path}`)
  })
  return { requests, plans, unexpected }
}

type ExportEdge = ReturnType<typeof exportEdge>
async function submitExport(net: ExportEdge) {
  expect(net.plans).toEqual([])
  const exportButton = screen.getByRole('button', { name: EXPORT_BUTTON })
  expect(exportButton).toBeEnabled()
  fireEvent.click(exportButton)
  expect(await screen.findByRole('link', { name: 'Download file' })).toHaveAttribute('href', expect.stringMatching(new RegExp(`${EXPORT}/${PLAN}/file$`)))
  expect(net.plans).toHaveLength(1)
  expect(net.requests.filter((r) => r.startsWith(`GET ${EXPORT}/`))).toEqual([`GET ${EXPORT}/${PLAN}`])
  expect(net.unexpected).toEqual([])
  return net.plans[0]
}

async function backupParts() {
  return within(await screen.findByRole('list', { name: 'Parts of the backup' }))
}

const builtIns = [{ id: 'mia', name: 'Mia', notes: 2 }, { id: 'jim', name: 'Jim', notes: 1 }] as const
const ref = (id: string) => `agent_memory:agent:${id}`
const trust = (agent: typeof builtIns[number]) => `${agent.notes} ${agent.notes === 1 ? 'note is' : 'notes are'} added to ${agent.name}’s memory. Import only files you trust.`
type Mode = PackageImportApplyRequest['mode']

function memoryRow(agent: typeof builtIns[number]): PackageItemRow {
  return {
    ref: ref(agent.id), source_id: `agent:${agent.id}`, owner: `agent:${agent.id}`,
    kind: 'agent_memory', kind_label: 'Memory', name: `Memory of ${agent.name}`, action: 'merge',
    counts: { notes: agent.notes }, overwrite_count: 0, overwrites: [],
  }
}

function writerRow(action: PackageItemRow['action']): PackageItemRow {
  return { ref: `agent:${WRITER_ID}`, source_id: WRITER_ID, kind: 'agent', kind_label: 'Agents', name: WRITER, action }
}

function staged(own: boolean, twoBuiltIns: boolean): PackageImportPreview {
  const agents = twoBuiltIns ? builtIns : builtIns.slice(0, 1)
  return {
    staging_id: STAGING, expires_at: iso(30 * 60_000), mode: 'new',
    manifest: {
      format: 'omnpkg', format_version: 4, scope: 'everything', counts: { agent_memory: agents.length, ...(own ? { agent: 1 } : {}) },
      elements: [
        ...(own ? [{ type: 'agent', schema: 1, source_id: WRITER_ID, ref: `agent:${WRITER_ID}`, name: WRITER, files: [] }] : []),
        ...agents.map((a) => ({ type: 'agent_memory', schema: 1, source_id: `agent:${a.id}`, ref: ref(a.id), owner: `agent:${a.id}`, name: `Memory of ${a.name}`, files: [] })),
      ],
      files: {}, source_build: 'v0.1.1-test', created_at: iso(), includes_sessions: false, needs_secrets: [],
    },
    will_add: own ? [{ type: 'agent', source_id: WRITER_ID, source_name: WRITER, proposed_name: WRITER, renamed: false }] : [],
    skipped_elements: [], needs_secrets: [],
    warnings: agents.map((a) => ({ code: 'fixture_new_omission', ref: ref(a.id), message: NEW_OMISSION.replace('Mia', a.name) })),
    items: own ? [writerRow('add')] : [],
  }
}

function planned(base: PackageImportPreview, mode: 'replace' | 'merge', own: boolean): PackageImportPreview {
  return {
    ...base, mode, plan_digest: DIGEST,
    items: [...(own ? [{ ...writerRow(mode), target_id: WRITER_ID, target_name: WRITER, overwrite_count: 1, overwrites: ['SOUL.md'] }] : []), ...builtIns.map(memoryRow)],
    warnings: builtIns.map((a) => ({ code: 'fixture_trust', ref: ref(a.id), message: trust(a) })),
  }
}

function resultFor(base: PackageImportPreview, mode: Mode, own: boolean): PackageImportResult {
  const rows = mode === 'new' ? base : planned(base, mode, own)
  return {
    mode, activation: 'pending', needs_secrets: [], items: rows.items, warnings: mode === 'new' ? base.warnings : [],
    created: own && mode === 'new' ? [{ name: WRITER, type: 'agent', source_id: WRITER_ID, new_id: NEW_WRITER_ID, workspace_id: WORKSPACE_ID }] : [],
  }
}

type ImportFixture = 'mixed-new' | 'only-memory-new' | 'only-memory-change' | 'mixed-replace'
function importEdge(fixture: ImportFixture) {
  const own = fixture === 'mixed-new' || fixture === 'mixed-replace'
  const base = staged(own, fixture === 'mixed-replace' || fixture === 'only-memory-change')
  const workspace: Workspace = {
    id: WORKSPACE_ID, name: 'Observatory', status: 'active', is_default: true, pinned: false, pin_order: 0, task_count: 0,
    created_at: iso(), updated_at: iso(), revision: 'c'.repeat(64),
  }
  const uploaded: unknown[] = []
  const replans: PackageImportPlanRequest[] = []
  const applications: PackageImportApplyRequest[] = []
  const unexpected: string[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), 'http://localhost').pathname
    const method = init?.method ?? 'GET'
    if (method === 'GET' && path === '/api/v1/workspaces') return json([workspace])
    if (method === 'GET' && path === '/api/v1/packages/imports') return json({ imports: [] })
    if (method === 'POST' && path === IMPORT) {
      uploaded.push(init?.body)
      return json(base, 201)
    }
    if (method === 'POST' && path === PREVIEW) {
      const body = requestJson(init) as PackageImportPlanRequest
      replans.push(body)
      if (body.mode !== 'new') return json(planned(base, body.mode, own))
      return json(base)
    }
    if (method === 'POST' && path === APPLY) {
      const body = requestJson(init) as PackageImportApplyRequest
      applications.push(body)
      if (fixture === 'only-memory-new' && body.mode === 'new') {
        // FR-20 requires a mode-specific explanation, not a particular code.
        // The existing 422 envelope supplies refusal text at the HTTP edge;
        // the wizard may instead prevent the request and explain why itself.
        const refusal: ErrorResponse = { error: ONLY_MEMORY_REFUSAL, code: 'no_supported_element' }
        return json(refusal, 422)
      }
      return json(resultFor(base, body.mode, own))
    }
    if (method === 'DELETE' && path === `${IMPORT}/${STAGING}`) return new Response(null, { status: 204 })
    unexpected.push(`${method} ${path}`)
    throw new Error(`Unexpected import request: ${method} ${path}`)
  })
  return { uploaded, replans, applications, unexpected }
}

type ImportEdge = ReturnType<typeof importEdge>
async function upload(net: ImportEdge) {
  mount('wizard=import&step=file')
  expect(await screen.findByRole('button', { name: 'Choose a bundle file' })).toBeVisible()
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')
  expect(input).not.toBeNull()
  const file = new File([new Uint8Array([0x21, 0x41])], 'memory-backup.omnpkg', { type: 'application/octet-stream' })
  fireEvent.change(input!, { target: { files: [file] } })
  expect(await screen.findByRole('heading', { name: 'Preview' })).toBeVisible()
  expect(net.uploaded).toEqual([file])
  expect(net.replans).toEqual([])
  expect(net.applications).toEqual([])
}

async function confirm() {
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByRole('heading', { name: 'Confirm' })).toBeVisible()
}

async function modeRadio(mode: Mode) {
  const choices = within(await screen.findByRole('radiogroup', { name: 'How to import' }))
  // The accessible name can join the mode label and its help text without a space.
  const names = { new: /^Add as new/i, replace: /^Replace/i, merge: /^Merge/i }
  return choices.getByRole('radio', { name: names[mode] })
}

async function chooseMode(mode: 'replace' | 'merge', net: ImportEdge) {
  const radio = await modeRadio(mode)
  fireEvent.click(radio)
  expect(radio).toHaveAttribute('aria-checked', 'true')
  await waitFor(() => expect(net.replans).toEqual([{ mode }]))
  for (const agent of builtIns) {
    expect(await screen.findByText(trust(agent), { exact: true })).toBeVisible()
    expect(screen.getAllByText(trust(agent), { exact: true })).toHaveLength(1)
    expect(screen.getByText(`Memory of ${agent.name}`, { exact: true })).toBeVisible()
    expect(screen.queryByText(agent.id, { exact: true })).not.toBeInTheDocument()
  }
  expect(net.applications).toEqual([])
}

let priorMode: ReturnType<typeof currentIdentityMode>
beforeEach(() => {
  priorMode = currentIdentityMode()
  rememberIdentityMode('local')
  document.cookie = 'csrf=builtin-memory-screen-fixture; path=/'
})
afterEach(() => {
  cleanup()
  // The real wizard's pending-unmount cancellation reads this tab's record.
  sessionStorage.clear()
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
  rememberIdentityMode(priorMode)
})

describe('#1094 row 21: Add as new and built-in memories', () => {
  it('names the omission on the first preview and again after a mixed import', async () => {
    const net = importEdge('mixed-new')
    await upload(net)
    expect(screen.getByText(NEW_OMISSION)).toBeVisible()
    expect(screen.getByText(WRITER, { exact: true })).toBeVisible()
    await confirm()
    expect(await modeRadio('new')).toHaveAttribute('aria-checked', 'true')
    fireEvent.click(await screen.findByRole('button', { name: 'Import' }))
    expect(await screen.findByRole('heading', { name: 'Result' })).toBeVisible()
    expect(screen.getByText(/Ordinary writer was added to Observatory/)).toBeVisible()
    expect(screen.getByText(NEW_OMISSION)).toBeVisible()
    expect(net.applications).toEqual([{ mode: 'new', workspace_id: WORKSPACE_ID }])
    expect(net.unexpected).toEqual([])
  })

  it('explains why a memory-only file cannot be added as new, without showing a success', async () => {
    const net = importEdge('only-memory-new')
    await upload(net)
    expect(screen.getByText(NEW_OMISSION)).toBeVisible()
    const available = (control: HTMLElement | null): control is HTMLElement =>
      control !== null && !control.matches(':disabled,[aria-disabled="true"]')
    const next = screen.queryByRole('button', { name: 'Continue' })
    if (available(next)) {
      await confirm()
      expect(await modeRadio('new')).toHaveAttribute('aria-checked', 'true')
      await waitFor(() => expect(screen.queryByText('Loading workspaces…')).not.toBeInTheDocument())
    }
    const button = screen.queryByRole('button', { name: /^Import\b(?! another)/i })
    if (available(button)) {
      fireEvent.click(button)
      expect(await screen.findByText(MEMORY_ONLY_REASON)).toBeVisible()
      expect(net.applications).toEqual([{ mode: 'new', workspace_id: WORKSPACE_ID }])
    } else {
      expect(await screen.findByText(MEMORY_ONLY_REASON)).toBeVisible()
      expect(net.applications).toEqual([])
    }
    expect(screen.queryByRole('heading', { name: /^(Result|Import finished)$/ })).not.toBeInTheDocument()
    expect(net.unexpected).toEqual([])
  })
})

describe('#1094 row 25: only the backup includes built-in memory', () => {
  it('does not expose either built-in as a choice, but still includes real own memory', async () => {
    const net = exportEdge(true)
    mount('wizard=export&scope=pick')
    fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
    const chooser = within(await screen.findByRole('dialog', { name: 'Add to export' }))
    for (const { name } of builtIns) {
      fireEvent.change(chooser.getByLabelText('Search'), { target: { value: name } })
      expect(await chooser.findByText(`Nothing matches “${name}”`)).toBeVisible()
      expect(chooser.queryByText(`Memory of ${name}`, { exact: true })).not.toBeInTheDocument()
    }
    fireEvent.change(chooser.getByLabelText('Search'), { target: { value: WRITER } })
    fireEvent.click(await chooser.findByText(WRITER, { exact: true }))
    fireEvent.click(chooser.getByRole('button', { name: 'Add 1 item' }))
    expect(await screen.findByRole('button', { name: `Remove ${WRITER} from export` })).toBeVisible()
    const closed = screen.queryByRole('button', { name: `Show what comes with ${WRITER}` })
    if (closed) fireEvent.click(closed)
    expect(await screen.findByRole('button', { name: `Remove Agent memory of ${WRITER} from export` })).toBeVisible()
    expect(screen.queryByText(MIA_LABEL, { exact: true })).not.toBeInTheDocument()
    expect(screen.queryByText(JIM_LABEL, { exact: true })).not.toBeInTheDocument()
    const sent = await submitExport(net)
    expect(sent.scope).toBe('pick')
    expect(sent.agent_ids).toEqual([WRITER_ID])
    expect(sent.roots ?? []).toEqual([])
    expect(sent.exclude ?? []).toEqual([])
    expect(sent.types).toEqual(['memory'])
  })

  it('counts two memory owners with no own roots, allows removal and restores the ability to back up', async () => {
    const net = exportEdge(false)
    mount('wizard=export&scope=everything')
    const parts = await backupParts()
    expect(parts.getByText(MEMORY_PART, { exact: true })).toBeVisible()
    expect(parts.getByText(/\b2 agents\b/)).toBeVisible()
    expect(screen.getByText(/Everything of your own/)).not.toHaveTextContent(/\b2 agents\b/)
    expect(screen.getByText(BUILT_INS_STAY)).toBeVisible()
    expect(screen.getByText(ONLY_THEIR_MEMORY_TRAVELS)).toBeVisible()
    fireEvent.click(parts.getByRole('button', { name: `Leave ${MEMORY_PART} out of the backup` }))
    expect(await screen.findByText(`Left out: ${MEMORY_PART}`)).toBeVisible()
    expect(net.plans).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: `Add back ${MEMORY_PART}` }))
    expect((await backupParts()).getByText(/\b2 agents\b/)).toBeVisible()
    const sent = await submitExport(net)
    expect(sent.scope).toBe('everything')
    expect(sent.agent_ids).toEqual([])
    expect(sent.roots).toBeUndefined()
    expect(sent.exclude ?? []).toEqual([])
    expect(sent.types ?? ['memory', 'knowledge', 'files']).toContain('memory')
  })

  it('omitting the memory part removes it from a still-exportable full backup', async () => {
    const net = exportEdge(true)
    mount('wizard=export&scope=everything')
    const parts = await backupParts()
    expect(parts.getByText(/\b3 agents\b/)).toBeVisible()
    expect(screen.getByText(ONLY_THEIR_MEMORY_TRAVELS)).toBeVisible()
    fireEvent.click(parts.getByRole('button', { name: `Leave ${MEMORY_PART} out of the backup` }))
    expect(await screen.findByText(`Left out: ${MEMORY_PART}`)).toBeVisible()
    // #1094 FR-12/FR-18: the overview promises built-in memories only while the
    // memory part is included; left out, it names only that built-ins stay.
    expect(screen.getByText(BUILT_INS_STAY)).toBeVisible()
    expect(screen.queryByText(ONLY_THEIR_MEMORY_TRAVELS)).not.toBeInTheDocument()
    expect(screen.queryByText(/Their memories go along/)).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: `Add back ${MEMORY_PART}` }))
    expect(await screen.findByText(ONLY_THEIR_MEMORY_TRAVELS)).toBeVisible()
    const partsAgain = await backupParts()
    expect(partsAgain.getByText(MEMORY_PART, { exact: true })).toBeVisible()
    fireEvent.click(partsAgain.getByRole('button', { name: `Leave ${MEMORY_PART} out of the backup` }))
    expect(await screen.findByText(`Left out: ${MEMORY_PART}`)).toBeVisible()
    expect(screen.queryByText(ONLY_THEIR_MEMORY_TRAVELS)).not.toBeInTheDocument()
    const sent = await submitExport(net)
    expect(sent.scope).toBe('everything')
    expect(sent.agent_ids).toEqual([])
    expect(sent.types).toBeDefined()
    expect(sent.types).not.toContain('memory')
  })
})

describe('#1094 row 27: name and warn per built-in without counting memory as overwritten', () => {
  it.each(['replace', 'merge'] as const)('shows both disclosures, but no settings overwrite for memory-only %s', async (mode) => {
    const net = importEdge('only-memory-change')
    await upload(net)
    await confirm()
    await chooseMode(mode, net)
    expect(screen.queryByText(OVERWRITE_WARNING)).not.toBeInTheDocument()
    const submit = await screen.findByRole('button', { name: IMPORT_BUTTON })
    expect(submit).toBeEnabled()
    fireEvent.click(submit)
    expect(await screen.findByRole('heading', { name: 'Result' })).toBeVisible()
    for (const agent of builtIns) {
      expect(screen.getByText(`Memory of ${agent.name}`, { exact: true })).toBeVisible()
      expect(screen.queryByText(agent.id, { exact: true })).not.toBeInTheDocument()
    }
    expect(net.applications).toEqual([{ mode, workspace_id: WORKSPACE_ID, plan_digest: DIGEST }])
    expect(net.unexpected).toEqual([])
  })

  it('counts the real ordinary Replace overwrite, not the two memory rows', async () => {
    const net = importEdge('mixed-replace')
    await upload(net)
    await confirm()
    await chooseMode('replace', net)
    const warning = await screen.findByText(OVERWRITE_WARNING)
    expect(warning).toHaveTextContent(/instructions of 1 item\b/i)
    expect(net.applications).toEqual([])
    expect(net.unexpected).toEqual([])
  })
})

const ABOARD = 'Aboard Observatory'
const SUMMARY_TRUST = `Mia’s end-of-chat summary for ${ABOARD} will be imported. Import only files you trust.`
const MISSING_MIA = 'Memory of Mia cannot be imported because Mia is not on this install.'

type MemoryAcceptanceFixture = 'only-memory' | 'workspace-and-memory' | 'workspace-custom-member' | 'missing-mia' | 'summary' | 'undo'

function memoryAcceptanceImportEdge(fixture: MemoryAcceptanceFixture, waitForPlan?: Promise<void>) {
  const wsRef = `workspace:${WORKSPACE_ID}`
  const summaryRef = `agent_memory:${wsRef}`
  const own = fixture === 'workspace-custom-member'
  const base = staged(own, fixture === 'undo')
  if (!waitForPlan) base.needs_target_workspace = false
  const wsRow: PackageItemRow = { ref: wsRef, source_id: WORKSPACE_ID, kind: 'workspace', kind_label: 'Workspace', name: ABOARD, action: 'add' }
  const summaryRow: PackageItemRow = { ref: summaryRef, source_id: wsRef, owner: wsRef, kind: 'agent_memory', kind_label: 'Memory', name: 'Shared memory', action: 'merge' }
  const withWorkspace = own || fixture === 'summary' || fixture === 'workspace-and-memory'
  if (fixture === 'summary') {
    base.manifest.elements = [{ type: 'agent_memory', schema: 1, source_id: wsRef, ref: summaryRef, owner: wsRef, name: 'Shared memory', files: [] }]
    base.warnings = [{ code: 'carry_forward_trust', ref: summaryRef, message: SUMMARY_TRUST }]
  }
  if (withWorkspace) {
    base.manifest.elements.unshift({ type: 'workspace', schema: 1, source_id: WORKSPACE_ID, ref: wsRef, name: ABOARD, files: [] })
    base.manifest.counts.workspace = 1
    base.items = [wsRow, ...(base.items ?? [])]
  }
  if (fixture === 'missing-mia') {
    base.warnings = [{ code: 'built_in_memory_missing', ref: ref('mia'), message: 'Mia is not on this install; her notes will be left out.' }]
  }
  const rows = [
    ...(withWorkspace ? [wsRow] : []),
    ...(own ? [writerRow('add')] : []),
    ...(fixture === 'summary' ? [summaryRow] : fixture === 'missing-mia' ? [] : builtIns.slice(0, fixture === 'undo' ? 2 : 1).map(memoryRow)),
  ]
  const uploaded: unknown[] = []
  const replans: PackageImportPlanRequest[] = []
  const applications: PackageImportApplyRequest[] = []
  const unexpected: string[] = []
  const undoRequests: string[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const path = new URL(String(input), 'http://localhost').pathname
    const method = init?.method ?? 'GET'
    if (method === 'GET' && path === '/api/v1/workspaces') return json([])
    if (method === 'GET' && path === '/api/v1/packages/imports') {
      return json({ imports: fixture === 'undo' && applications.length > 0 ? [{
        id: STAGING, imported_at: iso(0), undo_until: iso(30 * 60_000), state: 'committed', counts: { agent_memory: 2 },
      }] : [] } satisfies import('@/lib/api/generated/openapi-types').PackageImportList)
    }
    if (method === 'POST' && path === IMPORT) {
      uploaded.push(init?.body)
      return json(base, 201)
    }
    if (method === 'POST' && path === PREVIEW) {
      const body = requestJson(init) as PackageImportPlanRequest
      replans.push(body)
      if (waitForPlan) await waitForPlan
      if (body.mode === 'new' && !waitForPlan) return json(base)
      const warnings = fixture === 'missing-mia' ? [{ code: 'built_in_memory_missing', ref: ref('mia'), message: MISSING_MIA }]
        : fixture === 'summary' ? base.warnings : [{ code: 'fixture_trust', ref: ref('mia'), message: trust(builtIns[0]) }]
      return json({ ...base, mode: body.mode, plan_digest: DIGEST, needs_target_workspace: false, warnings, items: rows } satisfies PackageImportPreview)
    }
    if (method === 'POST' && path === APPLY) {
      const body = requestJson(init) as PackageImportApplyRequest
      applications.push(body)
      if (fixture === 'missing-mia') return json({ error: MISSING_MIA, code: 'no_supported_element' } satisfies ErrorResponse, 422)
      return json({
        mode: body.mode, activation: 'pending', created: [], items: rows, needs_secrets: [], warnings: [],
        ...(fixture === 'undo' ? { undo_until: iso(30 * 60_000) } : {}),
      } satisfies PackageImportResult)
    }
    if (method === 'POST' && path === `${IMPORT}/${STAGING}/undo` && fixture === 'undo') {
      undoRequests.push(path)
      return json({
        staging_id: STAGING,
        kept_items: [{ ref: ref('mia'), kind: 'agent_memory', name: MIA_LABEL, reason: 'changed_since_import' }],
        removed_items: [{ ...memoryRow(builtIns[1]), action: 'removed' }],
      } satisfies import('@/lib/api/generated/openapi-types').PackageImportUndoResult)
    }
    if (method === 'DELETE' && path === `${IMPORT}/${STAGING}`) return new Response(null, { status: 204 })
    unexpected.push(`${method} ${path}`)
    throw new Error(`Unexpected import request: ${method} ${path}`)
  })
  return { uploaded, replans, applications, unexpected, undoRequests }
}

async function selectMemoryAcceptanceMode(mode: 'merge' | 'replace') {
  const radio = await modeRadio(mode)
  fireEvent.click(radio)
  expect(radio).toHaveAttribute('aria-checked', 'true')
}

async function submitMemoryAcceptance() {
  const button = await screen.findByRole('button', { name: IMPORT_BUTTON })
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.click(button)
  expect(await screen.findByRole('heading', { name: 'Result' })).toBeVisible()
}

it.each(['only-memory', 'workspace-and-memory', 'workspace-custom-member'] as const)('offers Merge on an install with no active workspace for %s', async (kind) => {
  const net = memoryAcceptanceImportEdge(kind)
  await upload(net)
  await confirm()
  await selectMemoryAcceptanceMode('merge')
  expect(await screen.findByText(trust(builtIns[0]))).toBeVisible()
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  expect(screen.queryByText(/Create a workspace first|Choose a workspace/)).not.toBeInTheDocument()
  if (kind === 'workspace-custom-member') {
    expect((await screen.findAllByText(WRITER))[0]).toBeVisible()
  }
  await submitMemoryAcceptance()
  expect(net.replans).toContainEqual({ mode: 'merge' })
  expect(net.applications).toEqual([{ mode: 'merge', plan_digest: DIGEST }])
  expect(net.unexpected).toEqual([])
})

it('does not allow a workspace-free import until the plan explicitly says none is needed', async () => {
  let finishPlan!: () => void
  const pendingPlan = new Promise<void>((resolve) => { finishPlan = resolve })
  const net = memoryAcceptanceImportEdge('workspace-custom-member', pendingPlan)
  const enabledImports = () => screen.queryAllByRole('button', { name: IMPORT_BUTTON })
    .filter((button) => !button.matches(':disabled,[aria-disabled="true"]'))
  try {
    await upload(net)
    await confirm()
    await waitFor(() => expect(screen.queryByText('Loading workspaces…')).not.toBeInTheDocument())
    expect(enabledImports()).toEqual([])
    expect(net.applications).toEqual([])

    await selectMemoryAcceptanceMode('merge')
    await waitFor(() => expect(net.replans).toContainEqual({ mode: 'merge' }))
    expect(enabledImports()).toEqual([])
    expect(net.applications).toEqual([])
  } finally {
    finishPlan()
  }
  await submitMemoryAcceptance()
  expect(net.applications).toEqual([{ mode: 'merge', plan_digest: DIGEST }])
  expect(net.unexpected).toEqual([])
})

it.each(['replace', 'merge'] as const)('names the author and workspace of the summary before %s', async (mode) => {
  const net = memoryAcceptanceImportEdge('summary')
  await upload(net)
  expect(screen.getAllByText(SUMMARY_TRUST)).toHaveLength(1)
  expect(screen.getByText(SUMMARY_TRUST)).toBeVisible()
  await confirm()
  await selectMemoryAcceptanceMode(mode)
  expect(await screen.findByText(SUMMARY_TRUST)).toBeVisible()
  expect(screen.getAllByText(SUMMARY_TRUST)).toHaveLength(1)
  await waitFor(() => expect(net.replans).toContainEqual({ mode }))
  expect(net.applications).toEqual([])
  expect(net.unexpected).toEqual([])
})

it('names Mia in Confirm and offers no enabled Import when her memory is the only item and she is missing', async () => {
  const net = memoryAcceptanceImportEdge('missing-mia')
  await upload(net)
  await confirm()
  await selectMemoryAcceptanceMode('merge')
  await waitFor(() => expect(net.replans).toContainEqual({ mode: 'merge' }))
  expect(await screen.findByText(MISSING_MIA)).toBeVisible()
  const enabled = screen.queryAllByRole('button', { name: IMPORT_BUTTON }).filter((b) => !b.matches(':disabled,[aria-disabled="true"]'))
  expect(enabled).toEqual([])
  expect(net.applications).toEqual([])
  expect(net.unexpected).toEqual([])
})

it('shows the human names of the memory kept and the memory removed by Undo', async () => {
  const net = memoryAcceptanceImportEdge('undo')
  await upload(net)
  await confirm()
  await selectMemoryAcceptanceMode('merge')
  expect(await screen.findByText(trust(builtIns[0]))).toBeVisible()
  await submitMemoryAcceptance()
  fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
  const dialog = within(await screen.findByRole('alertdialog', { name: 'Undo this import?' }))
  fireEvent.click(dialog.getByRole('button', { name: /^Undo \d+ items?$/ }))
  expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeVisible()
  expect(screen.getByText((text) => /\bkept because\b/.test(text) && text.endsWith(`: ${MIA_LABEL}.`))).toBeVisible()
  expect(screen.getByText(JIM_LABEL, { exact: true })).toBeVisible()
  expect(screen.queryAllByText(/\b(?:mia|jim)\b/)).toHaveLength(0)
  expect(net.undoRequests).toEqual([`${IMPORT}/${STAGING}/undo`])
  expect(net.unexpected).toEqual([])
})
