/**
 * qa-earlier-imports-states.test.tsx — independent test author (qa-lead), row E1.
 * NEW FILE. FE2 owns EarlierImportsBox.tsx; this test pins the row-line
 * behaviour the CA rulings require, not FE2's wording.
 *
 * Oracle (row E1, /workspace/logs/1094/fe1/undo-screen-state.md):
 * - CA ruling 80 Q-G3 (rulings file line 263): PackageImportSummary.state
 *   gains partly_undone "in the same BE4 commit, derived the same way"; "the
 *   two must not differ" (PackageImportState vs PackageImportSummary).
 * - CA ruling 81 C6 (line 269): PackageImportSummary.state gains expired,
 *   "derived by the server with the ruling 79 boundary. EarlierImportsBox
 *   stops deciding from its own clock (ruling 79 condition)."
 * - CA ruling 79 (line 260): "The screen never decides from its own clock: it
 *   shows what GET answers (state committed or expired), so screen and server
 *   cannot disagree."
 * - CA ruling 82 W1 (line 274): the dated sentence stays true; "You can still
 *   undo it" would be false for an expired row because the server refuses the
 *   Undo.
 * - B8R-22 (line 241): Undo is offered only while the state is committed.
 *
 * Killer shape: both rows carry a FUTURE undo_until. Any clock-based line
 * logic renders the "you can undo it until" line for them; state-driven logic
 * renders the state lines. RED on 9a915d3e8: rowLine (EarlierImportsBox.tsx)
 * has no partly_undone or expired branches — both fall into its clock check
 * and show the open-window line.
 *
 * Wording: the partly-undone and expired line texts are FE2's to word (voice
 * check). The assertions bind MEANING: the partly-undone line speaks of the
 * row being partly undone; neither row shows an open undo window.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api/packages', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/packages')>()
  return { ...actual, undoPackageImport: vi.fn() }
})

import * as api from '@/lib/api/packages'
import type { PackageImportList } from '@/lib/api/generated/openapi-types'
import { EarlierImportsBox } from '../EarlierImportsBox'

function row(id: string, state: PackageImportList['imports'][number]['state'], undoUntil: string): PackageImportList['imports'][number] {
  return {
    id,
    imported_at: '2026-12-03T12:00:00Z',
    undo_until: undoUntil,
    state,
    counts: { agent: 2 },
  }
}

function mount(imports: PackageImportList['imports']) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <EarlierImportsBox
        listImports={vi.fn().mockResolvedValue({ imports } satisfies PackageImportList)}
        undoImport={vi.mocked(api.undoPackageImport)}
      />
    </QueryClientProvider>,
  )
}

function rowBox(id: string) {
  const all = screen.getAllByTestId('earlier-import-row')
  const mine = all.find((el) => el.getAttribute('data-import-id') === id)
  if (!mine) throw new Error(`row ${id} not rendered`)
  return within(mine)
}

describe('E1: row lines follow PackageImportSummary.state, never a clock', () => {
  beforeEach(() => {
    vi.mocked(api.undoPackageImport).mockReset()
  })

  it('a partly_undone row shows the partly-undone line, not an open undo window, and no Undo button', async () => {
    // Arrange (Given): the server says partly_undone; undo_until is still in
    // the future, so a clock-based screen would wrongly show an open window.
    mount([row('st-p', 'partly_undone', '2027-01-10T00:00:00Z')])

    // Act: the list renders (no clock passed — the real clock is whatever the
    // machine says; the line must not depend on it).
    await waitFor(() => expect(screen.getAllByTestId('earlier-import-row')).toHaveLength(1))
    const box = rowBox('st-p')

    // Assert (Then): the line names the partial outcome (ruling 80 Q-G3:
    // same meaning as PackageImportState.state; ruling 77: the evidence of a
    // partial undo is visible, never hidden).
    expect(await box.findByText(/partly undone/i)).toBeInTheDocument()
    // No open-window sentence (ruling 82 W1: an open-window claim for a row
    // the server closed would be false).
    expect(box.queryByText(/undo it until/i)).not.toBeInTheDocument()
    expect(box.queryByText(/offered until/i)).not.toBeInTheDocument()
    // Undo is offered only while committed (B8R-22; ruling 77).
    expect(box.queryByRole('button', { name: /undo/i })).not.toBeInTheDocument()
  })

  it('an expired row shows its expired line even with a future undo_until, and no Undo button', async () => {
    // Arrange (Given): the server derived expired at read time (ruling 79
    // boundary); the client clock still thinks the window is open — the
    // server's word wins (ruling 81 C6).
    mount([row('st-e', 'expired', '2027-01-11T00:00:00Z')])

    await waitFor(() => expect(screen.getAllByTestId('earlier-import-row')).toHaveLength(1))
    const box = rowBox('st-e')

    // Assert (Then): no open-window sentence (ruling 82 W1(b): "You can still
    // undo it" would be false — the server refuses the Undo).
    expect(box.queryByText(/undo it until/i)).not.toBeInTheDocument()
    expect(box.queryByText(/offered until/i)).not.toBeInTheDocument()
    // Some line IS shown for the row (shown, never blank).
    expect(box.getByText(/Earlier import · /)).toBeInTheDocument()
    // Undo is offered only while committed (B8R-22; ruling 81 C6).
    expect(box.queryByRole('button', { name: /undo/i })).not.toBeInTheDocument()
  })

  it('a committed row keeps its offer — the differentiation row (state-driven, not clock-driven)', async () => {
    // Arrange: committed with a future window renders the open-window line and
    // the Undo button — the different output that proves the box reads state,
    // not just "never offer".
    mount([row('st-c', 'committed', '2027-01-12T00:00:00Z')])

    await waitFor(() => expect(screen.getAllByTestId('earlier-import-row')).toHaveLength(1))
    const box = rowBox('st-c')

    // Assert (Then): the window line and the button are there.
    expect(await box.findByText(/undo it until/i)).toBeInTheDocument()
    expect(box.getByRole('button', { name: /undo/i })).toBeEnabled()
    // No undo flows on this render: the button only opens the confirm.
    expect(api.undoPackageImport).not.toHaveBeenCalled()
  })

  it('the undo of a partly_undone row is never sent even if something presses it', async () => {
    // B8R-22: neither undone nor partly_undone offers Undo again (ruling 77).
    // Guard row: with no button there is nothing to click; the assertion pins
    // that no code path sent an undo for the closed rows above.
    mount([row('st-p', 'partly_undone', '2027-01-10T00:00:00Z')])
    await waitFor(() => expect(screen.getAllByTestId('earlier-import-row')).toHaveLength(1))
    fireEvent.click(screen.getByTestId('earlier-import-row'))
    expect(api.undoPackageImport).not.toHaveBeenCalled()
  })
})
