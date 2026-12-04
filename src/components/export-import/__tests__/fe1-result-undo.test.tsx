// "Undo this import" wired on the Result (FE1, epic #1094 landing 1, lead task 3).
//
// Oracles:
// - B8R-22: POST /packages/import/{staging_id}/undo with a fresh password
//   token; a lost undo answer is read back with GET /packages/import/{id},
//   NEVER resent; answers 409 import_in_progress / import_already_undone,
//   404 import_not_found, 500 import_rollback_incomplete.
// - B8R-27: the confirmation names the number of items (spec-b8 "Undo button /
//   confirm"); the outcome is shown and never hidden.
// - FE2's useImportPassword owns the dialog and the reauth retry; here it is
//   replaced by a stand-in that confirms at once with token "tok", so these
//   rows test FE1's wiring only (the ask text, the call, the answers).
// - Date form "10 Dec 2026" (wireframe v2.1 07, FE2's Earlier imports box).
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { ApiError } from '@/lib/api-error'

const { mockUndo, mockGet, mockFetchAgent, asks } = vi.hoisted(() => ({
  mockUndo: vi.fn(),
  mockGet: vi.fn(),
  mockFetchAgent: vi.fn(),
  asks: [] as Array<string | undefined>,
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  undoPackageImport: mockUndo,
  getPackageImport: mockGet,
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgent: mockFetchAgent,
  invalidateAfterAgentCreate: vi.fn(),
}))

vi.mock('../ImportPasswordPrompt', () => ({
  useImportPassword: <T,>(opts: {
    apply: (token: string | undefined) => Promise<T>
    onApplied: (r: T) => void
    onFailed: (e: unknown) => void
    ask?: string
  }) => {
    asks.push(opts.ask)
    return {
      start: () => {
        void opts.apply('tok').then(opts.onApplied, opts.onFailed)
      },
      prompt: null,
    }
  },
}))

import { ImportResultWithUndo, UNDO_READBACK_TEXT } from '../ImportResultUndo'
import { undoConfirmText, undoUntilText } from '../itemRowsText'
import { importErrorText } from '../importErrors'
import { packageErrorText, type PackageImportResult, type PackageImportUndoResult } from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

const UNTIL = new Date(Date.now() + 7 * 24 * 3600_000).toISOString()

function item(ref: string, name: string, action: PackageItemRow['action']): PackageItemRow {
  const [kind, id] = ref.split(':')
  return { ref, kind: kind as string, kind_label: kind === 'skill' ? 'Skills' : 'Agents', source_id: id as string, name, action }
}

function result(): PackageImportResult {
  return {
    mode: 'replace',
    created: [],
    warnings: [],
    needs_secrets: [],
    activation: 'active',
    undo_until: UNTIL,
    items: [item('agent:w', 'Writer', 'replace'), item('agent:r', 'Researcher', 'replace'), item('skill:pdf', 'pdf', 'add')],
  }
}

function undone(): PackageImportUndoResult {
  return { staging_id: 'S1', removed_items: [item('skill:pdf', 'pdf', 'removed')], kept_items: [] }
}

const onUndone = vi.fn()

function renderIt(r: PackageImportResult = result()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrap = (c: ReactNode) => <QueryClientProvider client={client}>{c}</QueryClientProvider>
  return render(
    wrap(
      <ImportResultWithUndo
        result={r}
        stagingId="S1"
        workspaceName="Main workspace"
        onOpenTeam={vi.fn()}
        onImportAnother={vi.fn()}
        onOpenChat={vi.fn()}
        onStartOver={vi.fn()}
        onUndone={onUndone}
      />,
    ),
  )
}

const undoButton = () => screen.getByRole('button', { name: 'Undo this import' })

beforeEach(() => {
  mockUndo.mockReset()
  mockGet.mockReset()
  mockFetchAgent.mockReset()
  mockFetchAgent.mockReturnValue(new Promise(() => {}))
  onUndone.mockReset()
  asks.length = 0
})

describe('The date line uses the wireframe form', () => {
  it('"You can undo this import until 10 Dec 2026."', () => {
    expect(undoUntilText('2026-12-10T10:00:00Z')).toBe('You can undo this import until 10 Dec 2026.')
  })
})

describe('Undo this import from the Result (B8R-22, B8R-27)', () => {
  it('asks with the item count, sends one undo with the token and shows the outcome', async () => {
    mockUndo.mockResolvedValue(undone())
    renderIt()
    expect(asks.at(-1)).toBe(undoConfirmText(3))
    fireEvent.click(undoButton())
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(mockUndo).toHaveBeenCalledWith('S1', 'tok')
    expect(onUndone).toHaveBeenCalledTimes(1)
    expect(mockGet).not.toHaveBeenCalled()
  })

  it.each([
    [409, 'import_already_undone', importErrorText.import_already_undone],
    [409, 'import_in_progress', packageErrorText.import_in_progress],
    [404, 'import_not_found', importErrorText.import_not_found],
  ])('a %i %s refusal shows its text on the Result, nothing is read back or resent', async (status, code, text) => {
    mockUndo.mockRejectedValue(new ApiError(status, 'server text', { code }))
    renderIt()
    fireEvent.click(undoButton())
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(mockGet).not.toHaveBeenCalled()
    expect(onUndone).not.toHaveBeenCalled()
  })

  it('500 import_rollback_incomplete shows the clean-up text and Undo is no longer offered', async () => {
    mockUndo.mockRejectedValue(new ApiError(500, 'server text', { code: 'import_rollback_incomplete' }))
    renderIt()
    fireEvent.click(undoButton())
    expect(await screen.findByText(packageErrorText.import_rollback_incomplete)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
    expect(mockGet).not.toHaveBeenCalled()
  })
})

describe('A plain 500 on a person undo (CA ruling 45, 2d876f6)', () => {
  it('a 500 without a code: nothing changed, the not-undone text, Undo still offered, nothing read back', async () => {
    mockUndo.mockRejectedValue(new ApiError(500, 'server text', {}))
    renderIt()
    fireEvent.click(undoButton())
    expect(await screen.findByText(UNDO_READBACK_TEXT.notUndone)).toBeInTheDocument()
    expect(undoButton()).toBeInTheDocument()
    expect(mockGet).not.toHaveBeenCalled()
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(onUndone).not.toHaveBeenCalled()
  })
})

describe('A lost undo answer is read back, never resent (B8R-16, B8R-22)', () => {
  const lost = () => mockUndo.mockRejectedValue(new TypeError('Failed to fetch'))

  it('state undone: the undone notice, Undo gone, onUndone once', async () => {
    lost()
    mockGet.mockResolvedValue({ state: 'undone' })
    renderIt()
    fireEvent.click(undoButton())
    expect(await screen.findByText(UNDO_READBACK_TEXT.undone)).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    expect(mockGet).toHaveBeenCalledWith('S1')
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(onUndone).toHaveBeenCalledTimes(1)
  })

  it('state committed: not undone, Undo still offered', async () => {
    lost()
    mockGet.mockResolvedValue({ state: 'committed', undo_until: UNTIL })
    renderIt()
    fireEvent.click(undoButton())
    expect(await screen.findByText(UNDO_READBACK_TEXT.notUndone)).toBeInTheDocument()
    expect(undoButton()).toBeInTheDocument()
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(onUndone).not.toHaveBeenCalled()
  })

  it('state expired: the not-found text, Undo gone', async () => {
    lost()
    mockGet.mockResolvedValue({ state: 'expired' })
    renderIt()
    fireEvent.click(undoButton())
    expect(await screen.findByText(importErrorText.import_not_found)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
  })

  it('state applying: the running text and Check again reads once more, never resends', async () => {
    lost()
    mockGet.mockResolvedValueOnce({ state: 'applying' }).mockResolvedValueOnce({ state: 'undone' })
    renderIt()
    fireEvent.click(undoButton())
    expect(await screen.findByText(UNDO_READBACK_TEXT.running)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: UNDO_READBACK_TEXT.checkAgain }))
    expect(await screen.findByText(UNDO_READBACK_TEXT.undone)).toBeInTheDocument()
    expect(mockGet).toHaveBeenCalledTimes(2)
    expect(mockUndo).toHaveBeenCalledTimes(1)
  })

  it('the readback fails too: the lost text and Check again, Undo not offered', async () => {
    lost()
    mockGet.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce({ state: 'committed', undo_until: UNTIL })
    renderIt()
    fireEvent.click(undoButton())
    expect(await screen.findByText(UNDO_READBACK_TEXT.lost)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: UNDO_READBACK_TEXT.checkAgain }))
    expect(await screen.findByText(UNDO_READBACK_TEXT.notUndone)).toBeInTheDocument()
    await waitFor(() => expect(mockGet).toHaveBeenCalledTimes(2))
    expect(mockUndo).toHaveBeenCalledTimes(1)
  })
})
