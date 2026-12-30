// "Undo this import" wired on the Result (FE1, epic #1094 landing 1, lead task 3).
//
// Oracles:
// - B8R-22: POST /packages/import/{staging_id}/undo, no password and no
//   token (CA ruling 55); a lost undo answer is read back with GET /packages/import/{id},
//   NEVER resent; answers 409 import_in_progress / import_already_undone,
//   404 import_not_found, 500 import_rollback_incomplete.
// - B8R-27: the confirmation names the number of items (spec-b8 "Undo button /
//   confirm"); the outcome is shown and never hidden.
// - Wireframe v2.3 screen 8: one plain confirm, "Undo this import?" with the
//   item-count sentence and the button "Undo {n} items"; Cancel sends nothing.
// - Date form "10 Dec 2026" (wireframe v2.1 07, FE2's Earlier imports box).
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { ApiError } from '@/lib/api-error'

const { mockUndo, mockGet, mockFetchAgent } = vi.hoisted(() => ({
  mockUndo: vi.fn(),
  mockGet: vi.fn(),
  mockFetchAgent: vi.fn(),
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


import { ImportResultWithUndo, UNDO_READBACK_TEXT } from '../ImportResultUndo'
import { undoConfirmText, undoUntilText } from '../itemRowsText'
import { importErrorText } from '../importErrors'
import { packageErrorText, type PackageImportResult, type PackageImportUndoResult } from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'
import warningFixture from '../../../../pkg/gateway/testdata/removal-undo-warnings.json'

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
    items: [item('agent:w', 'Writer', 'replace'), item('agent:r', 'Researcher', 'replace'), item('skill:pdf', 'PDF Reader', 'add')],
  }
}

function undone(): PackageImportUndoResult {
  return { staging_id: 'S1', removed_items: [item('skill:pdf', 'PDF Reader', 'removed')], kept_items: [] }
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

// Undo this import, then the one confirm (wireframe v2.3 screen 8; the fixture has 3 items).
function startUndo() {
  fireEvent.click(undoButton())
  fireEvent.click(screen.getByRole('button', { name: 'Undo 3 items' }))
}

beforeEach(() => {
  mockUndo.mockReset()
  mockGet.mockReset()
  mockFetchAgent.mockReset()
  mockFetchAgent.mockReturnValue(new Promise(() => {}))
  onUndone.mockReset()
})

describe('The date line uses the wireframe form', () => {
  it('"You can undo this import until 10 Dec 2026."', () => {
    expect(undoUntilText('2026-12-10T10:00:00Z')).toBe('You can undo this import until 10 Dec 2026.')
  })
})

describe('Undo this import from the Result (B8R-22, B8R-27)', () => {
  it('confirms with the item count, sends one undo with no token and shows the outcome', async () => {
    mockUndo.mockResolvedValue(undone())
    renderIt()
    startUndo()
    expect(screen.getByRole('alertdialog', { name: 'Undo this import?' })).toBeInTheDocument()
    expect(screen.getByText(undoConfirmText(3))).toBeInTheDocument()
    expect(screen.queryByLabelText(/password/i)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Undo 3 items' }))
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    expect(screen.queryByText(/kept too/)).not.toBeInTheDocument()
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(mockUndo.mock.calls[0]).toEqual(['S1'])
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
    startUndo()
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(mockGet).not.toHaveBeenCalled()
    expect(onUndone).not.toHaveBeenCalled()
  })

  it('500 import_rollback_incomplete shows the clean-up text and Undo is no longer offered', async () => {
    mockUndo.mockRejectedValue(new ApiError(500, 'server text', { code: 'import_rollback_incomplete' }))
    renderIt()
    startUndo()
    expect(await screen.findByText(packageErrorText.import_rollback_incomplete)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
    expect(mockGet).not.toHaveBeenCalled()
  })
})

describe('Cancel on the confirm sends nothing (wireframe v2.3 screen 8)', () => {
  it('Cancel closes the confirm; no undo is sent and Undo is still offered', () => {
    renderIt()
    fireEvent.click(undoButton())
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(mockUndo).not.toHaveBeenCalled()
    expect(undoButton()).toBeInTheDocument()
  })
})

describe('A plain 500 on a person undo (CA ruling 45, 2d876f6)', () => {
  it('a 500 without a code: nothing changed, the not-undone text, Undo still offered, nothing read back', async () => {
    mockUndo.mockRejectedValue(new ApiError(500, 'server text', {}))
    renderIt()
    startUndo()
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
    startUndo()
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
    startUndo()
    expect(await screen.findByText(UNDO_READBACK_TEXT.notUndone)).toBeInTheDocument()
    expect(undoButton()).toBeInTheDocument()
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(onUndone).not.toHaveBeenCalled()
  })

  it('state expired: the not-found text, Undo gone', async () => {
    lost()
    mockGet.mockResolvedValue({ state: 'expired' })
    renderIt()
    startUndo()
    expect(await screen.findByText(importErrorText.import_not_found)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
  })

  it('state applying: the running text and Check again reads once more, never resends', async () => {
    lost()
    mockGet.mockResolvedValueOnce({ state: 'applying' }).mockResolvedValueOnce({ state: 'undone' })
    renderIt()
    startUndo()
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
    startUndo()
    expect(await screen.findByText(UNDO_READBACK_TEXT.lost)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: UNDO_READBACK_TEXT.checkAgain }))
    expect(await screen.findByText(UNDO_READBACK_TEXT.notUndone)).toBeInTheDocument()
    await waitFor(() => expect(mockGet).toHaveBeenCalledTimes(2))
    expect(mockUndo).toHaveBeenCalledTimes(1)
  })
})

describe('What the undo could not finish is said on its outcome', () => {
  it('shows every warning of the answer with the items it names', async () => {
    const { undoNotRefreshed, undoGrantNotRemoved } = warningFixture
    mockUndo.mockResolvedValue({
      ...undone(),
      warnings: [undoNotRefreshed, undoGrantNotRemoved],
    } satisfies PackageImportUndoResult)
    renderIt()
    startUndo()
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    const warnings = within(screen.getByTestId('import-undo-warnings'))
    expect(warnings.getByText(undoNotRefreshed.message)).toBeVisible()
    expect(warnings.getByText(undoGrantNotRemoved.message)).toBeVisible()
    expect(warnings.getByText(undoGrantNotRemoved.items[0])).toBeVisible()
  })

  it.each([['no list', undefined], ['an empty list', []]])('shows no warning when the answer has %s', async (_name, warnings) => {
    mockUndo.mockResolvedValue({ ...undone(), warnings })
    renderIt()
    startUndo()
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    expect(screen.queryByTestId('import-undo-warnings')).not.toBeInTheDocument()
  })
})

describe('Kept files on the undo outcome (FR-19)', () => {
  it('shows the kept-files warning callout for a kept item', async () => {
    mockUndo.mockResolvedValue({
      ...undone(),
      kept_items: [{ ref: 'agent:w', kind: 'agent', name: 'Writer', reason: 'changed_since_import' }],
      leftovers: ['unverified_addition:agent:w/notes/plan.md'],
      leftover_count: 1,
    } satisfies PackageImportUndoResult)
    renderIt()
    startUndo()
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    const sentence = `This file was kept too: notes/plan.md (Writer). Check it, and delete it yourself if you don't need it.`
    const text = screen.getByText(sentence)
    expect(text).toBeVisible()
    expect(text.closest('[data-variant]')?.getAttribute('data-variant')).toBe('warning')
  })

  it('names items listed in removed_items on their kept files', async () => {
    mockUndo.mockResolvedValue({
      ...undone(),
      kept_items: [{ ref: 'agent:w', kind: 'agent', name: 'Writer', reason: 'changed_since_import' }],
      leftovers: [
        'unverified_addition:skill:pdf/notes/plan.md',
        'unverified_addition:agent:w/notes/writer.md',
      ],
      leftover_count: 2,
    } satisfies PackageImportUndoResult)
    renderIt()
    startUndo()
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    // The removed skill's display name differs from its ref suffix ("pdf"),
    // so a renderer that uses the ID cannot pass.
    expect(screen.getByText(
      `These files were kept too: notes/plan.md (PDF Reader), notes/writer.md (Writer). Check them, and delete the ones you don't need yourself.`,
      { exact: true },
    )).toBeVisible()
  })

  it('lists 50 of 53 kept files on manual Undo and reports the 3 remaining files', async () => {
    const paths = Array.from({ length: 50 }, (_, i) => `notes/kept-${i + 1}.md`)
    mockUndo.mockResolvedValue({
      ...undone(),
      leftovers: paths.map((path) => `unverified_addition:skill:pdf/${path}`),
      leftover_count: 53,
    } satisfies PackageImportUndoResult)
    renderIt()
    startUndo()
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    const named = paths.map((path) => `${path} (PDF Reader)`).join(', ')
    expect(screen.getByText(
      `These files were kept too: ${named} and 3 more. Check them, and delete the ones you don't need yourself.`,
      { exact: true },
    )).toBeVisible()
  })

  it('lists exactly 50 of 50 kept files on manual Undo without a remainder', async () => {
    const paths = Array.from({ length: 50 }, (_, i) => `notes/kept-${i + 1}.md`)
    mockUndo.mockResolvedValue({
      ...undone(),
      leftovers: paths.map((path) => `unverified_addition:skill:pdf/${path}`),
      leftover_count: 50,
    } satisfies PackageImportUndoResult)
    renderIt()
    startUndo()
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    const named = paths.map((path) => `${path} (PDF Reader)`).join(', ')
    expect(screen.getByText(
      `These files were kept too: ${named}. Check them, and delete the ones you don't need yourself.`,
      { exact: true },
    )).toBeVisible()
    expect(screen.queryByText(/and \d+ more/)).not.toBeInTheDocument()
  })

  it('shows no actual warning region when manual Undo keeps no files', async () => {
    mockUndo.mockResolvedValue(undone())
    const { container } = renderIt()
    startUndo()
    expect(await screen.findByRole('heading', { name: 'Import undone' })).toBeInTheDocument()
    expect(screen.queryByText(/kept too/)).not.toBeInTheDocument()
    expect(screen.queryAllByRole('alert')).toHaveLength(0)
    expect(screen.queryByTestId('import-undo-warnings')).not.toBeInTheDocument()
    expect(container.querySelectorAll('[data-slot="callout"][data-variant="warning"]')).toHaveLength(0)
  })
})
