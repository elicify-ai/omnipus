/**
 * b8-earlier-imports.test.tsx — the "Earlier imports" box on the Import page
 * (#1094 FE2, WORK IN PROGRESS on BE1's contract commit 093d3dd87:
 * GET /packages/imports, PackageImportList, PackageImportSummary).
 *
 * Oracles:
 * - contract 093d3dd87: the list holds the imports still inside the 7 days
 *   Undo is offered, newest first; state applying | committed | undone;
 *   undo_until; counts per element type.
 * - spec-b8 B8R-22 and line 114: one "Undo this import" for the whole import,
 *   offered for 7 days, with a fresh password (X-Reauth-Token); the UI text
 *   table "Undo button / confirm" and "Undo window".
 * - wireframe v2 screen 4 (CA Q2 A): a small box under the file picker,
 *   "Earlier import · <date>", "You can undo it until <date>."; screen 8:
 *   after 7 days the button is off and says so.
 * Texts with no spec line (loading, load error, applying, undone, window over)
 * are FE2 wording to the omnipus-voice rules, named in the FE2 report.
 *
 * The network edge is mocked: listImports and undoImport are props (FE1's
 * packages.ts provides them), reAuth is mocked; ReAuthDialog stays real.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, fireEvent, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, reAuth: vi.fn() }
})

import * as api from '@/lib/api'
import { ApiError } from '@/lib/api'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import type { PackageImportList, PackageImportUndoResult } from '@/lib/api/generated/openapi-types'
import { EarlierImportsBox } from '../EarlierImportsBox'

const NOW = new Date('2026-12-05T12:00:00Z')

const committed = {
  id: 'st-new',
  imported_at: '2026-12-03T12:00:00Z',
  undo_until: '2026-12-10T12:00:00Z',
  state: 'committed' as const,
  counts: { agent: 2, skill: 1 },
}
const undoneRow = {
  id: 'st-undone',
  imported_at: '2026-12-02T12:00:00Z',
  undo_until: '2026-12-09T12:00:00Z',
  state: 'undone' as const,
  counts: { agent: 1 },
}
const applyingRow = {
  id: 'st-applying',
  imported_at: '2026-12-01T12:00:00Z',
  undo_until: '2026-12-08T12:00:00Z',
  state: 'applying' as const,
  counts: { workspace: 1 },
}
const windowOver = {
  id: 'st-old',
  imported_at: '2026-11-28T12:00:00Z',
  undo_until: '2026-12-05T11:00:00Z',
  state: 'committed' as const,
  counts: { agent: 1 },
}

const undoResult = { staging_id: 'st-new', removed_items: [], kept_items: [] } as unknown as PackageImportUndoResult

function renderBox(
  listImports: () => Promise<PackageImportList>,
  undoImport: (id: string, token: string) => Promise<PackageImportUndoResult> = vi.fn(),
  onUndone = vi.fn(),
) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <EarlierImportsBox listImports={listImports} undoImport={undoImport} onUndone={onUndone} now={() => NOW} />
    </QueryClientProvider>,
  )
  return { onUndone }
}

beforeEach(() => {
  vi.clearAllMocks()
  rememberIdentityMode('local')
})
afterEach(() => rememberIdentityMode(undefined))

describe('Earlier imports box: states', () => {
  it('while loading shows a status line and no rows', () => {
    renderBox(() => new Promise(() => {}))
    expect(screen.getByText('Loading earlier imports…')).toHaveAttribute('role', 'status')
    expect(screen.queryByRole('button', { name: /Undo this import/ })).not.toBeInTheDocument()
  })

  it('with no earlier imports shows nothing at all', async () => {
    const list = vi.fn().mockResolvedValue({ imports: [] })
    renderBox(list)
    await waitFor(() => expect(list).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(screen.queryByText('Loading earlier imports…')).not.toBeInTheDocument())
    expect(screen.queryByText('Earlier imports')).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('a failed read says so and Retry reads once more', async () => {
    const list = vi
      .fn()
      .mockRejectedValueOnce(new ApiError(500, 'boom'))
      .mockResolvedValueOnce({ imports: [committed] })
    renderBox(list)
    const alert = await screen.findByRole('alert')
    expect(within(alert).getByText('Earlier imports could not be loaded.')).toBeInTheDocument()
    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('Earlier import · 3 Dec 2026')).toBeInTheDocument()
    expect(list).toHaveBeenCalledTimes(2)
  })
})

describe('Earlier imports box: rows', () => {
  it('lists every import the server returns, newest first, with its own line', async () => {
    renderBox(vi.fn().mockResolvedValue({ imports: [committed, undoneRow, applyingRow, windowOver] }))
    expect(await screen.findByText('Earlier imports')).toBeInTheDocument()
    const rows = screen.getAllByTestId('earlier-import-row')
    expect(rows.map((r) => r.getAttribute('data-import-id'))).toEqual(['st-new', 'st-undone', 'st-applying', 'st-old'])

    expect(within(rows[0]).getByText('Earlier import · 3 Dec 2026')).toBeInTheDocument()
    expect(within(rows[0]).getByText('You can undo it until 10 Dec 2026.')).toBeInTheDocument()
    expect(within(rows[0]).getByRole('button', { name: 'Undo this import' })).toBeEnabled()

    expect(within(rows[1]).getByText('This import was undone.')).toBeInTheDocument()
    expect(within(rows[1]).queryByRole('button')).not.toBeInTheDocument()

    expect(within(rows[2]).getByText('An undo of this import is running.')).toBeInTheDocument()
    expect(within(rows[2]).queryByRole('button')).not.toBeInTheDocument()

    expect(within(rows[3]).getByText('Undo was offered until 5 Dec 2026.')).toBeInTheDocument()
    expect(within(rows[3]).getByRole('button', { name: 'Undo this import' })).toBeDisabled()
  })
})

describe('Earlier imports box: Undo this import', () => {
  it('asks for the password with the B8 undo text and sends nothing before it', async () => {
    const undo = vi.fn()
    renderBox(vi.fn().mockResolvedValue({ imports: [committed] }), undo)
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    expect(
      await screen.findByText('This takes back the 3 items this import added or changed. Items you changed since are kept.'),
    ).toBeInTheDocument()
    expect(undo).not.toHaveBeenCalled()
    expect(api.reAuth).not.toHaveBeenCalled()
  })

  it('the right password undoes that import once with the token, reports the result and reads the list again', async () => {
    vi.mocked(api.reAuth).mockResolvedValue({ verified: true, token: 'tok-1', expires_in: 300 } as never)
    const list = vi
      .fn()
      .mockResolvedValueOnce({ imports: [committed] })
      .mockResolvedValueOnce({ imports: [{ ...committed, state: 'undone' }] })
    const undo = vi.fn().mockResolvedValue(undoResult)
    const { onUndone } = renderBox(list, undo)
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    fireEvent.change(await screen.findByTestId('reauth-password-input'), { target: { value: 'pw' } })
    fireEvent.click(screen.getByTestId('reauth-confirm'))
    await waitFor(() => expect(onUndone).toHaveBeenCalledWith(undoResult))
    expect(undo.mock.calls).toEqual([['st-new', 'tok-1']])
    expect(await screen.findByText('This import was undone.')).toBeInTheDocument()
    expect(list).toHaveBeenCalledTimes(2)
  })

  it('a refused password (reauth_required) reopens the dialog and never resends', async () => {
    vi.mocked(api.reAuth).mockResolvedValue({ verified: true, token: 'tok-1', expires_in: 300 } as never)
    const undo = vi.fn().mockRejectedValue(new ApiError(403, 'refused', { code: 'reauth_required' }))
    const { onUndone } = renderBox(vi.fn().mockResolvedValue({ imports: [committed] }), undo)
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    fireEvent.change(await screen.findByTestId('reauth-password-input'), { target: { value: 'pw' } })
    fireEvent.click(screen.getByTestId('reauth-confirm'))
    expect(
      await screen.findByText('The password was not accepted. Nothing was changed. Type it again to continue.'),
    ).toBeInTheDocument()
    expect(undo).toHaveBeenCalledTimes(1)
    expect(onUndone).not.toHaveBeenCalled()
  })

  it('another refusal shows its text in that row', async () => {
    vi.mocked(api.reAuth).mockResolvedValue({ verified: true, token: 'tok-1', expires_in: 300 } as never)
    const undo = vi.fn().mockRejectedValue(new ApiError(409, 'already undone', { code: 'import_already_undone' }))
    renderBox(vi.fn().mockResolvedValue({ imports: [committed] }), undo)
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    fireEvent.change(await screen.findByTestId('reauth-password-input'), { target: { value: 'pw' } })
    fireEvent.click(screen.getByTestId('reauth-confirm'))
    const row = screen.getByTestId('earlier-import-row')
    expect(await within(row).findByText('This import was already undone.')).toHaveAttribute('role', 'alert')
  })

  it('the undo goes to the row that was pressed', async () => {
    vi.mocked(api.reAuth).mockResolvedValue({ verified: true, token: 'tok-1', expires_in: 300 } as never)
    const second = { ...committed, id: 'st-second', imported_at: '2026-12-04T12:00:00Z', undo_until: '2026-12-11T12:00:00Z' }
    const undo = vi.fn().mockResolvedValue(undoResult)
    renderBox(vi.fn().mockResolvedValue({ imports: [second, committed] }), undo)
    await screen.findAllByRole('button', { name: 'Undo this import' })
    const rows = screen.getAllByTestId('earlier-import-row')
    fireEvent.click(within(rows[1]).getByRole('button', { name: 'Undo this import' }))
    fireEvent.change(await screen.findByTestId('reauth-password-input'), { target: { value: 'pw' } })
    fireEvent.click(screen.getByTestId('reauth-confirm'))
    await waitFor(() => expect(undo).toHaveBeenCalledTimes(1))
    expect(undo.mock.calls[0]).toEqual(['st-new', 'tok-1'])
  })
})
