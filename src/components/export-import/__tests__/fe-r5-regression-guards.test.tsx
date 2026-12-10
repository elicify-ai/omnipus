// #1094 round 5: seven regression guards on the correct 7f0b28538 product.
// Oracles were fixed in progress-5-plan.md before these interface reads:
// lead R5 g1/h1/j04, B1 B2A-11/FR-025a/import flow, ADR FR-5a,
// and PackageItemRow.target_choices (several matches, not a single match).
// Network functions and the navigation host are the only doubles. The steps,
// Confirm's pending state, query/mutation hooks, Select and record code are real.
// Product mutation execution and proof of failability belong to independent CHECK.
import type { ReactNode } from 'react'
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type {
  PackageExportPlan,
  PackageImportPreview,
  PackageImportResult,
  components,
} from '@/lib/api/generated/openapi-types'
import { PackageExportPlan as PackageExportPlanSchema } from '@/lib/api/generated/schemas'
import { PackageImportPreviewSchema } from '@/lib/api/packages'

const { readPlan, upload, replan, apply, workspaces, navigate } = vi.hoisted(() => ({
  readPlan: vi.fn(), upload: vi.fn(), replan: vi.fn(), apply: vi.fn(),
  workspaces: vi.fn(), navigate: vi.fn(),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageExportPlan: readPlan,
  uploadPackageImport: upload,
  replanPackageImport: replan,
  applyPackageImport: apply,
}))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchWorkspaces: workspaces,
}))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigate,
}))

import { ExportFileCount } from '../ExportFileCount'
import { ImportPreviewStep } from '../ImportPreviewStep'
import { ImportConfirmStep } from '../ImportConfirmStep'
import { ImportFileStep } from '../ImportFileStep'
import { ExportImportLanding } from '../landing'
import { readImportRecord, writeImportRecord } from '../importRecord'

type ItemRow = components['schemas']['PackageItemRow']
const PLAN_ID = '0b5f7a3e-2c1d-4e8f-9a6b-7c5d4e3f2a1b'
const DIGEST = '1'.repeat(64)
// Exact on-screen sentence specified by export-import-e2e-adr.md::FR-5a.
const SEVERAL_NOTICE = 'Items are added one after another. While the import runs you may briefly see some of them. If something fails, everything added is removed again automatically.'
const RECORD_KEY = 'omnipus.exportImport.import' // B1 per-tab record contract.

function item(id: string, action: ItemRow['action'] = 'add'): ItemRow {
  return { ref: `agent:${id}`, kind: 'agent', kind_label: 'Agents', source_id: id, name: id, action }
}

function preview(names: string[] = ['Writer']): PackageImportPreview {
  const value: PackageImportPreview = {
    staging_id: 'S1',
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg', format_version: 1, scope: 'custom',
      elements: names.map((name) => ({ type: 'agent', schema: 1, source_id: name, name, files: ['agent.json'] })),
      counts: {}, files: {}, source_build: 'v0.1.1',
      created_at: new Date(Date.now() - 60_000).toISOString(),
      includes_sessions: false, needs_secrets: [],
    },
    will_add: names.map((name) => ({ type: 'agent', source_id: name, source_name: name, proposed_name: name, renamed: false })),
    skipped_elements: [], warnings: [], needs_secrets: [],
  }
  PackageImportPreviewSchema.parse(value)
  return value
}

function replacePreview(choiceCount: 1 | 2): PackageImportPreview {
  const targetChoices = [{ id: 'writer-one', name: 'Writer' }, { id: 'writer-two', name: 'Writer' }].slice(0, choiceCount)
  const value: PackageImportPreview = {
    ...preview(), mode: 'replace', plan_digest: DIGEST,
    items: [{ ...item('Writer', 'replace'), target_id: 'writer-one', target_name: 'Writer', target_choices: targetChoices }],
  }
  PackageImportPreviewSchema.parse(value)
  return value
}

function withQueries(node: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(<QueryClientProvider client={client}>{node}</QueryClientProvider>)
}

function confirm(onApplied = vi.fn()) {
  return withQueries(<ImportConfirmStep stagingId="S1" preview={preview()} initialMode="replace" onApplied={onApplied} onBack={vi.fn()} />)
}

function deferred<T>() {
  let resolve: (value: T) => void = () => { throw new Error('Deferred resolver was not installed') }
  const promise = new Promise<T>((settle) => { resolve = settle })
  return { promise, resolve }
}

beforeAll(() => {
  // Same jsdom browser-API shims as the catalogued Select's own tests; no Select mock.
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.scrollIntoView ??= () => {}
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver
})
beforeEach(() => {
  for (const mock of [readPlan, upload, replan, apply, workspaces, navigate]) mock.mockReset()
  workspaces.mockResolvedValue([{ id: 'ws-1', name: 'Main workspace', is_default: true, pinned: false }])
  navigate.mockResolvedValue(undefined)
  sessionStorage.clear()
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  sessionStorage.clear()
})

it('[g1] positively shows the exact two-chosen plus three-accompanying count line', async () => {
  // Lead R5: 2 chosen + 3 accompanying = 5, independently of product formatting.
  const value: PackageExportPlan = {
    plan_id: PLAN_ID, created_at: new Date().toISOString(),
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    scope: 'pick', elements: [], left_out: [], needs_secrets: [], disclosures: [],
    file_name: 'five-items.omnpkg', items: ['a', 'b', 'c', 'd', 'e'].map((id) => item(id, 'export')),
  }
  PackageExportPlanSchema.parse(value)
  readPlan.mockResolvedValue(value)
  withQueries(<ExportFileCount planId={PLAN_ID} chosenRefs={['agent:a', 'agent:b']} />)
  const count = await screen.findByText('2 chosen, and 3 that come with them: 5 items go into the file.', { exact: true })
  expect(count.textContent).toBe('2 chosen, and 3 that come with them: 5 items go into the file.')
  expect(readPlan).toHaveBeenCalledTimes(1)
  expect(readPlan).toHaveBeenCalledWith(PLAN_ID)
})

it('[g5] omits the several-agents notice for one agent and shows it for two', () => {
  const callbacks = { onCancel: vi.fn(), onContinue: vi.fn() }
  const view = render(<ImportPreviewStep preview={preview(['Writer', 'Reader'])} {...callbacks} />)
  expect(screen.getByText(SEVERAL_NOTICE, { exact: true })).toBeInTheDocument()
  view.rerender(<ImportPreviewStep preview={preview(['Writer'])} {...callbacks} />)
  expect(screen.getByText('Writer', { exact: true })).toBeInTheDocument()
  expect(screen.queryByText(SEVERAL_NOTICE, { exact: true })).not.toBeInTheDocument()
  view.rerender(<ImportPreviewStep preview={preview(['Writer', 'Reader'])} {...callbacks} />)
  expect(screen.getByText(SEVERAL_NOTICE, { exact: true })).toBeInTheDocument()
})

it('[h1] disables the real target Select for the entire pending import and enables it afterward', async () => {
  // Drive the real Confirm -> replan -> apply flow, not a synthetic busy prop.
  replan.mockResolvedValue(replacePreview(2))
  const pending = deferred<PackageImportResult>()
  const result: PackageImportResult = { mode: 'replace', created: [], warnings: [], needs_secrets: [], activation: 'active' }
  apply.mockReturnValue(pending.promise)
  const onApplied = vi.fn()
  confirm(onApplied)
  await screen.findByRole('group', { name: 'Which Writer to update' })
  // Replan changes the query key and can replace the group: always inspect live DOM.
  const targetPicker = () => within(screen.getByRole('group', { name: 'Which Writer to update' })).getByRole('combobox')
  const target = targetPicker()
  expect(target).toBeEnabled()
  fireEvent.click(target)
  const option = await screen.findByRole('option', { name: 'Writer · writer-one' })
  fireEvent.pointerDown(option, { pointerId: 1, button: 0 })
  fireEvent.click(option)
  const submit = await screen.findByRole('button', { name: 'Replace 1' })
  await waitFor(() => expect(submit).toBeEnabled())
  try {
    fireEvent.click(submit)
    await waitFor(() => expect(apply).toHaveBeenCalledTimes(1))
    expect(apply).toHaveBeenCalledWith('S1', {
      mode: 'replace', workspace_id: 'ws-1', plan_digest: DIGEST,
      decisions: [{ ref: 'agent:Writer', action: 'replace', target_id: 'writer-one' }],
    })
    expect(screen.getByText('Importing…', { exact: true })).toBeInTheDocument()
    expect(targetPicker()).toBeInTheDocument()
    expect(targetPicker()).toBeDisabled()
  } finally {
    await act(async () => { pending.resolve(result) })
  }
  await waitFor(() => expect(onApplied).toHaveBeenCalledWith(result, 'Main workspace'))
  expect(onApplied).toHaveBeenCalledTimes(1)
  await waitFor(() => expect(targetPicker()).toBeEnabled())
})

it('[h3] shows a target picker for two choices but no picker for exactly one', async () => {
  // Confirm invokes the real rowsWithChoices; TargetPicker alone does not filter.
  replan.mockResolvedValue(replacePreview(2))
  const first = confirm()
  expect(await screen.findByRole('group', { name: 'Which Writer to update' })).toBeInTheDocument()
  expect(screen.getAllByRole('combobox')).toHaveLength(2) // Target and workspace.
  first.unmount()
  replan.mockResolvedValue(replacePreview(1))
  confirm()
  const submit = await screen.findByRole('button', { name: 'Replace 1' })
  await waitFor(() => expect(workspaces).toHaveBeenCalledTimes(2))
  expect(screen.queryByRole('group', { name: 'Which Writer to update' })).not.toBeInTheDocument()
  expect(screen.getAllByRole('combobox')).toHaveLength(1) // Workspace only.
  expect(submit).toBeEnabled() // The one-choice plan really finished loading.
})

it('[j04] disables Choose a bundle file while its real upload mutation is pending', async () => {
  const pending = deferred<PackageImportPreview>()
  const answer = preview()
  const onUploaded = vi.fn()
  upload.mockReturnValue(pending.promise)
  const view = withQueries(<ImportFileStep onUploaded={onUploaded} />)
  const button = screen.getByRole('button', { name: 'Choose a bundle file' })
  expect(button).toBeEnabled()
  const input = view.container.querySelector<HTMLInputElement>('input[type="file"]')!
  const inputClick = vi.spyOn(input, 'click')
  fireEvent.click(button)
  expect(inputClick).toHaveBeenCalledTimes(1) // The idle control can open the input.
  inputClick.mockClear()
  const file = new File(['bundle bytes'], 'one-agent.omnpkg', { type: 'application/octet-stream' })
  try {
    fireEvent.change(input, { target: { files: [file] } })
    await screen.findByText('Checking the bundle…', { exact: true })
    expect(button).toBeDisabled()
    fireEvent.click(button)
    expect(inputClick).not.toHaveBeenCalled()
    expect(upload).toHaveBeenCalledTimes(1)
    expect(upload).toHaveBeenCalledWith(file)
  } finally {
    await act(async () => { pending.resolve(answer) })
  }
  await waitFor(() => expect(onUploaded).toHaveBeenCalledWith(answer))
  expect(onUploaded).toHaveBeenCalledTimes(1)
  expect(button).toBeEnabled()
})

it('[j13] retains the record through two hours and clears it when strictly older', () => {
  // FR-025a says OVER two hours: exercise -1ms, exact boundary, +1ms.
  vi.useFakeTimers()
  const writtenAt = '2026-12-09T00:00:00.000Z'
  vi.setSystemTime(new Date(writtenAt))
  writeImportRecord({ staging_id: 'S1', phase: 'previewed' })
  const expected = { staging_id: 'S1', phase: 'previewed', written_at: writtenAt }
  expect(JSON.parse(sessionStorage.getItem(RECORD_KEY)!)).toEqual(expected)
  vi.setSystemTime(new Date('2026-12-09T01:59:59.999Z'))
  expect(readImportRecord()).toEqual(expected)
  vi.setSystemTime(new Date('2026-12-09T02:00:00.000Z'))
  expect(readImportRecord()).toEqual(expected)
  expect(sessionStorage.getItem(RECORD_KEY)).not.toBeNull()
  vi.setSystemTime(new Date('2026-12-09T02:00:00.001Z'))
  expect(readImportRecord()).toBeNull()
  expect(sessionStorage.getItem(RECORD_KEY)).toBeNull()
})

it('[j14] Start import navigates to the import file step, not the export wizard', () => {
  // Navigation-edge unit assertion only; not a browser or route-reachability claim.
  render(<ExportImportLanding />)
  expect(navigate).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Start import' }))
  expect(navigate).toHaveBeenCalledTimes(1)
  expect(navigate).toHaveBeenCalledWith({ to: '/export-import', search: { wizard: 'import', step: 'file' } })
})
