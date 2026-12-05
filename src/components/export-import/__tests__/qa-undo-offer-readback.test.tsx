/**
 * qa-undo-offer-readback.test.tsx — independent test author (qa-lead), rows U1, U2, U3, U4, U11.
 * NEW FILE: shares no test body with FE1's files.
 *
 * GREEN-FIRST rows (U1–U4): the behaviour is implemented on the branch head
 * (ImportResultWithUndo landed earlier). These tests passing on today's code
 * PROVES NOTHING by itself — they exist so the independent mutation checker
 * kills mutants against them (a hardcoded offer, a resent undo, a closed
 * offer that reopens, would each fail a row below).
 *
 * Oracles (rows U1–U4, U11, /workspace/logs/1094/fe1/undo-screen-state.md):
 * - U1: B8R-22 (spec-b8 line 241), B8R-27 (line 245), CA ruling 55 (line 160):
 *   Undo offered while committed; confirm names the number of items; one POST,
 *   no body, no password; the outcome is shown.
 * - U2: B8R-27, CA ruling 45 case 1 (line 138): 500 import_rollback_incomplete
 *   — the clean-up text, Undo no longer offered.
 * - U3: CA ruling 45 case 2 (line 138): a plain 500 without that code means
 *   nothing was changed — the not-undone text, Undo still offered. (U2 vs U3
 *   is the differentiation pair: same status, different code, different screen.)
 * - U4: B8R-16 (line 246), B8R-22: a lost answer is read back with GET and
 *   never resent; undone/committed/expired/lost each show their own screen.
 * - U11 (RED): CA ruling 79 (line 260): "The screen never decides from its own
 *   clock: it shows what GET answers"; CA ruling 82 W1 (line 274): the dated
 *   sentence is kept. Today's undoOffered (ImportResultStep.tsx:44) compares
 *   undo_until with Date.now() — a screen-clock decision, so this row is RED.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api/packages', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/packages')>()
  return {
    ...actual,
    getPackageImport: vi.fn(),
    undoPackageImport: vi.fn(),
  }
})

import * as api from '@/lib/api/packages'
import { ApiError } from '@/lib/api'
import type { PackageImportResult } from '@/lib/api/packages'
import { packageErrorText } from '@/lib/api/packages'
import { ImportResultWithUndo, UNDO_READBACK_TEXT } from '../ImportResultUndo'
import { undoConfirmText, undoButtonText, undoUntilText, undoOutcomeText } from '../itemRowsText'
import { importErrorText } from '../importErrors'

/** Fixture: a committed two-item import, undo window ending 12 Dec 2026. */
function makeResult(undoUntil = '2026-12-12T00:00:00Z'): PackageImportResult {
  return {
    mode: 'new',
    created: [{ type: 'agent', source_id: 'writer', new_id: 'a1', name: 'Writer', workspace_id: 'studio' }],
    warnings: [],
    needs_secrets: [],
    activation: 'pending',
    undo_until: undoUntil,
    items: [
      { ref: 'agent:writer', kind: 'agent', kind_label: 'Agents', source_id: 'writer', name: 'Writer' },
      { ref: 'skill:notes', kind: 'skill', kind_label: 'Skills', source_id: 'notes', name: 'Notes' },
    ],
  } as unknown as PackageImportResult
}

function mount(result = makeResult(), onUndone = vi.fn()) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportResultWithUndo
        result={result}
        stagingId="st-1"
        workspaceName="Studio"
        onOpenTeam={vi.fn()}
        onImportAnother={vi.fn()}
        onOpenChat={vi.fn()}
        onStartOver={vi.fn()}
        onUndone={onUndone}
      />
    </QueryClientProvider>,
  )
  return onUndone
}

async function pressUndoAndConfirm() {
  fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
  fireEvent.click(await screen.findByRole('button', { name: undoButtonText(2) }))
}

describe('U1 (green-first): the offer, its confirm and the one POST', () => {
  beforeEach(() => {
    vi.mocked(api.getPackageImport).mockReset()
    vi.mocked(api.undoPackageImport).mockReset()
  })

  it('offers Undo, names the item count in the confirm, sends one POST without a body and shows the outcome', async () => {
    // Arrange (Given): a committed result; GET is not needed on this path.
    vi.mocked(api.undoPackageImport).mockResolvedValueOnce({
      staging_id: 'st-1',
      removed_items: [],
      kept_items: [],
    })
    mount()

    // Act (When): press Undo; the confirm names the count (B8R-27), then send.
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    // The confirm description names the number of items (B8R-27, ruling 55:
    // one plain confirm; no password dialog exists anywhere in this flow).
    expect(screen.getByText(undoConfirmText(2))).toBeInTheDocument()
    expect(screen.getByRole('button', { name: undoButtonText(2) })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: undoButtonText(2) }))

    // Assert (Then): the outcome is shown (B8R-27) — the outcome heading and
    // its sentence (nothing removed, nothing kept); exactly one POST with only
    // the staging id (no body, no password — ruling 55), and no readback.
    expect(await screen.findByText('Import undone')).toBeInTheDocument()
    expect(screen.getByText(undoOutcomeText(0, []))).toBeInTheDocument()
    expect(api.undoPackageImport).toHaveBeenCalledTimes(1)
    expect(api.undoPackageImport).toHaveBeenCalledWith('st-1')
    expect(api.getPackageImport).not.toHaveBeenCalled()
  })
})

describe('U2 vs U3 (green-first): the two different 500s of CA ruling 45', () => {
  beforeEach(() => {
    vi.mocked(api.getPackageImport).mockReset()
    vi.mocked(api.undoPackageImport).mockReset()
  })

  it('U2: 500 import_rollback_incomplete — clean-up text, Undo no longer offered', async () => {
    // Ruling 45 case 1: the undo steps ran and stopped; it finishes at the
    // next start; hide Undo (B8R-22).
    vi.mocked(api.undoPackageImport).mockRejectedValueOnce(
      new ApiError(500, 'rollback stopped', { code: 'import_rollback_incomplete' }),
    )
    mount()
    await pressUndoAndConfirm()

    expect(await screen.findByText(packageErrorText.import_rollback_incomplete)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
  })

  it('U3: plain 500 without a code — not-undone text, Undo still offered (different screen than U2)', async () => {
    // Ruling 45 case 2: the policy write itself failed; nothing changed and
    // nothing recorded; Undo can be pressed again.
    vi.mocked(api.undoPackageImport).mockRejectedValueOnce(new ApiError(500, 'policy write failed'))
    mount()
    await pressUndoAndConfirm()

    expect(await screen.findByText(UNDO_READBACK_TEXT.notUndone)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Undo this import' })).toBeInTheDocument()
    // Differentiation: same status as U2, different code, different notice.
    expect(screen.queryByText(packageErrorText.import_rollback_incomplete)).not.toBeInTheDocument()
  })
})

describe('U4 (green-first): a lost answer is read back with GET and never resent', () => {
  beforeEach(() => {
    vi.mocked(api.getPackageImport).mockReset()
    vi.mocked(api.undoPackageImport).mockReset()
    // The answer never arrives (transport failure, status 0): B8R-16.
    vi.mocked(api.undoPackageImport).mockRejectedValue(new ApiError(0, 'network lost'))
  })

  async function loseAnswer() {
    // The answer never arrives (transport failure, status 0): B8R-16 — an
    // unknown answer kind sends the screen to its GET readback. The readback
    // phases are transient (React batches the checking phase with the state
    // it resolves to), so no intermediate phase is awaited here; each test
    // awaits its own end state instead.
    fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
    fireEvent.click(await screen.findByRole('button', { name: undoButtonText(2) }))
  }

  it('undone: the undone notice, no Undo offer, tab record cleared once', async () => {
    vi.mocked(api.getPackageImport).mockResolvedValueOnce({ state: 'undone' })
    const onUndone = mount()
    await loseAnswer()

    expect(await screen.findByText(UNDO_READBACK_TEXT.undone)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
    expect(onUndone).toHaveBeenCalledTimes(1)
  })

  it('committed: the not-undone notice and the Undo offer again', async () => {
    vi.mocked(api.getPackageImport).mockResolvedValueOnce({ state: 'committed', undo_until: '2026-12-12T00:00:00Z' })
    mount()
    await loseAnswer()

    expect(await screen.findByText(UNDO_READBACK_TEXT.notUndone)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Undo this import' })).toBeInTheDocument()
  })

  it('expired: the not-found text and no Undo offer', async () => {
    // B8R-22: 404 import_not_found (unknown, expired or removed; one outcome).
    vi.mocked(api.getPackageImport).mockResolvedValueOnce({ state: 'expired' })
    mount()
    await loseAnswer()

    expect(await screen.findByText(importErrorText.import_not_found)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
    // No Check again once the state is known.
    expect(screen.queryByRole('button', { name: UNDO_READBACK_TEXT.checkAgain })).not.toBeInTheDocument()
  })

  it('readback fails too: the lost text and Check again — and the undo was never resent', async () => {
    vi.mocked(api.getPackageImport).mockRejectedValueOnce(new ApiError(0, 'gone too'))
    mount()
    await loseAnswer()

    expect(await screen.findByText(UNDO_READBACK_TEXT.lost)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: UNDO_READBACK_TEXT.checkAgain })).toBeInTheDocument()
    // B8R-16: never resend a mutating call — exactly one POST, whatever the
    // readback said.
    expect(api.undoPackageImport).toHaveBeenCalledTimes(1)
    expect(api.undoPackageImport).toHaveBeenCalledWith('st-1')
  })
})

describe('U11 (RED): the screen never decides the offer from its own clock', () => {
  beforeEach(() => {
    vi.mocked(api.getPackageImport).mockReset()
    vi.mocked(api.undoPackageImport).mockReset()
  })

  it('shows the offer and the dated line for a committed result whose undo_until has passed', async () => {
    // CA ruling 79: the screen shows what the state says; expiry is the
    // server's decision (enforced through the readback and the 404 refusal,
    // pinned by U4). CA ruling 82 W1: the dated sentence is kept.
    mount(makeResult('2026-01-01T00:00:00Z'))

    // RED today: undoOffered (ImportResultStep.tsx:44) compares undo_until
    // with Date.now() and hides both the button and the dated line.
    expect(await screen.findByRole('button', { name: 'Undo this import' })).toBeInTheDocument()
    expect(screen.getByText(undoUntilText('2026-01-01T00:00:00Z'))).toBeInTheDocument()
  })
})
