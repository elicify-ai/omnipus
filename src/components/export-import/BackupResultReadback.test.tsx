import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'
import type { PackageImportResult, PackageImportState } from '@/lib/api/packages'
import { ImportWizard, RESULT_ADDRESS_NOTICE } from './ImportWizard'
import { clearImportRecord, readImportRecord, writeImportRecord } from './importRecord'

const STAGING = 'loaded-result'
const WORKSPACE = 'imported-workspace'
const UNTIL = '2026-12-31T12:00:00Z'
const { getImport, apply, undo, cancel, upload, navigate, fetchAgent } = vi.hoisted(() => ({
  getImport: vi.fn(), apply: vi.fn(), undo: vi.fn(), cancel: vi.fn(), upload: vi.fn(), navigate: vi.fn(), fetchAgent: vi.fn(),
}))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigate,
}))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgent,
}))
vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageImport: getImport,
  undoPackageImport: undo,
  applyPackageImport: apply,
  cancelPackageImport: cancel,
  uploadPackageImport: upload,
}))

function committed(): PackageImportState {
  const result: PackageImportResult = {
    mode: 'new', activation: 'active', undo_until: UNTIL, needs_secrets: [], warnings: [],
    created: [{ type: 'agent', source_id: 'writer', new_id: 'new-writer', name: 'Birch Writer', workspace_id: WORKSPACE }],
    items: [
      { ref: 'agent:writer', source_id: 'writer', kind: 'agent', kind_label: 'Agents', name: 'Birch Writer', action: 'add' },
      { ref: 'workspace:deck', source_id: 'deck', kind: 'workspace', kind_label: 'Workspaces', name: 'Birch Deck', action: 'add' },
      { ref: 'agent_memory:workspace:deck', source_id: 'workspace:deck', owner: 'workspace:deck', kind: 'agent_memory',
        kind_label: 'Memory', name: 'Shared memory', action: 'add', counts: { notes: 2 }, details: ['Added: 2 notes.'] },
    ],
  }
  return { state: 'committed', result, undo_until: UNTIL }
}

function expectNoWrites() {
  expect(apply).not.toHaveBeenCalled()
  expect(undo).not.toHaveBeenCalled()
  expect(cancel).not.toHaveBeenCalled()
  expect(upload).not.toHaveBeenCalled()
}

function mount(staging = STAGING) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}>
    <ImportWizard search={{ wizard: 'import', step: 'result', staging_id: staging }} />
  </QueryClientProvider>)
}

beforeEach(() => {
  vi.resetAllMocks()
  // The tab record timestamps its write with new Date() and ages it with Date.now().
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-12-30T12:00:00Z'))
  fetchAgent.mockResolvedValue({ id: 'new-writer', type: 'Main' })
  writeImportRecord({
    staging_id: STAGING, phase: 'done', workspace_id: WORKSPACE, workspace_name: 'Birch Deck',
    result: { name: 'Birch Writer', new_id: 'new-writer', workspace_name: 'Birch Deck', activation: 'active', count: 1, workspace_count: 1 },
  })
  expect(readImportRecord()?.staging_id, 'the completed tab record must still be readable').toBe(STAGING)
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  clearImportRecord()
})

it('reloads the confirmed server result with its names, note count and Undo, without resending a write', async () => {
  getImport.mockResolvedValue(committed())
  mount()
  expect(await screen.findByRole('heading', { name: 'Result' })).toBeVisible()
  expect(screen.getByText('Birch Writer', { exact: true })).toBeVisible()
  expect(screen.getByText('Birch Deck', { exact: true })).toBeVisible()
  expect(screen.getByText('Added: 2 notes.', { exact: true })).toBeVisible()
  expect(screen.getByText('You can undo this import until 31 Dec 2026.')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Undo this import' })).toBeEnabled()
  expect(getImport.mock.calls).toEqual([[STAGING]])
  expectNoWrites()
})

it('does not open the completed result of a different staging ID in this tab', async () => {
  getImport.mockResolvedValue(committed())
  mount('another-result')
  expect(await screen.findByText(RESULT_ADDRESS_NOTICE)).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
  expect(getImport).not.toHaveBeenCalled()
  expectNoWrites()
})

it('keeps the local summary but does not offer Undo when the server says it expired', async () => {
  getImport.mockResolvedValue({ state: 'expired' } satisfies PackageImportState)
  mount()
  await waitFor(() => expect(getImport.mock.calls).toEqual([[STAGING]]))
  expect(await screen.findByText('Birch Writer was added to Birch Deck.')).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
  expectNoWrites()
})

it('shows Import undone with the exact sentence, no old summary, no Undo and no Open chat for a confirmed undone import', async () => {
  // Spec reload row (export-import-b1-spec.md line 1138) and docs/export-import.md
  // "If the answer to Undo does not arrive and the page checks what happened".
  getImport.mockResolvedValue({ state: 'undone' } satisfies PackageImportState)
  mount()
  expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeVisible()
  expect(screen.getByText('This import was undone.')).toBeVisible()
  expect(screen.queryByText('Birch Writer was added to Birch Deck.')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Open chat' })).not.toBeInTheDocument()
  expect(getImport.mock.calls).toEqual([[STAGING]])
  expectNoWrites()
})

it('shows Import partly undone with the exact sentence, no old summary, no Undo and no Open chat for a confirmed partly undone import', async () => {
  // Spec reload row (export-import-b1-spec.md line 1138): partly_undone says
  // some items were kept, without the old summary or Undo.
  getImport.mockResolvedValue({ state: 'partly_undone' } satisfies PackageImportState)
  mount()
  expect(await screen.findByRole('heading', { name: 'Import partly undone' })).toBeVisible()
  expect(
    screen.getByText('This import was partly undone. Some items were kept because they changed after the import.'),
  ).toBeVisible()
  expect(screen.queryByText('Birch Writer was added to Birch Deck.')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Open chat' })).not.toBeInTheDocument()
  expect(getImport.mock.calls).toEqual([[STAGING]])
  expectNoWrites()
})

it('keeps the saved summary under Import finished while an undo is applying, with no Undo and one read-back', async () => {
  // Reload row (export-import-b1-spec.md lines 1136-1138): applying did not
  // confirm an outcome, so the saved summary and the read-failure sentence
  // show, with Check again (enabled once settled) and no Undo.
  getImport.mockResolvedValue({ state: 'applying' } satisfies PackageImportState)
  mount()
  expect(await screen.findByRole('heading', { name: 'Import finished' })).toBeVisible()
  expect(await screen.findByText('Omnipus could not read whether this import can still be undone.')).toBeVisible()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Check again' })).toBeEnabled())
  expect(screen.getByText('Birch Writer was added to Birch Deck.')).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Open chat' })).not.toBeInTheDocument()
  expect(getImport.mock.calls).toEqual([[STAGING]])
  expectNoWrites()
})

it('retries the read without inventing item rows or resending a write', async () => {
  const { act } = await import('@testing-library/react')
  let rejectFirstRead!: (error: ApiError) => void
  const firstRead = new Promise<PackageImportState>((_resolve, reject) => {
    rejectFirstRead = reject
  })
  getImport.mockReturnValueOnce(firstRead).mockResolvedValueOnce(committed())
  mount()
  const retry = await screen.findByRole('button', { name: 'Check again' })
  expect(retry).toBeDisabled()
  expect(screen.getByText('Birch Writer was added to Birch Deck.')).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
  expect(screen.queryByText('Added: 2 notes.')).not.toBeInTheDocument()
  expect(getImport.mock.calls).toEqual([[STAGING]])

  await act(async () => {
    rejectFirstRead(new ApiError(500, 'unavailable'))
  })
  await waitFor(() => expect(retry).toBeEnabled())
  expect(screen.getByText('Birch Writer was added to Birch Deck.')).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
  expect(screen.queryByText('Added: 2 notes.')).not.toBeInTheDocument()
  expect(getImport.mock.calls).toEqual([[STAGING]])
  await userEvent.click(retry)
  expect(await screen.findByText('Added: 2 notes.')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Undo this import' })).toBeEnabled()
  expect(getImport.mock.calls).toEqual([[STAGING], [STAGING]])
  expectNoWrites()
})
