/**
 * c6-earlier-imports-state.test.tsx — DEVELOPER EVIDENCE ONLY (#1094 FE2, C6).
 * The test author owns the final rows; the Sonnet checker, not FE2, runs the
 * mutants (PM conditions, 4 Dec 2026).
 *
 * The "Earlier imports" row follows the state GET /packages/imports answers,
 * never this device's clock.
 *
 * Oracles:
 * - spec-b8 B8R-22: "Undo is offered while the current time is before
 *   undo_until; at undo_until it is closed (state expired) (CA ruling 79)".
 * - CA ruling 79 condition: the screen never decides from its own clock; it
 *   shows what GET answers (committed or expired).
 * - CA ruling 81 and contract 2d500c2fb: PackageImportSummary.state gains
 *   expired (and partly_undone, ruling 80); "Undo is offered only while the
 *   state is committed".
 * - Row texts: the committed, closed and undone lines of b8-earlier-imports
 *   (wireframe v2 screen 4).
 *
 * The browser clock is faked (Date only) far past every undo_until but one, so
 * a clock check anywhere in the box would show. The partly_undone row (R4)
 * follows after the voice check picks its sentence (PM condition 3).
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { PackageImportList, PackageImportSummary } from '@/lib/api/generated/openapi-types'
import { EarlierImportsBox } from '../EarlierImportsBox'

const FAKE_NOW = '2030-06-15T12:00:00Z'

function row(id: string, state: PackageImportSummary['state'], undoUntil: string): PackageImportSummary {
  return { id, imported_at: '2026-11-28T12:00:00Z', undo_until: undoUntil, state, counts: { agent: 1 } }
}

const R1 = row('r1-committed-past', 'committed', '2020-01-01T12:00:00Z')
const R2 = row('r2-committed-at-now', 'committed', FAKE_NOW)
const R3 = row('r3-expired-future', 'expired', '2099-12-31T12:00:00Z')
const R5 = row('r5-undone-future', 'undone', '2099-12-31T12:00:00Z')

function renderBox(imports: PackageImportSummary[]) {
  const list: PackageImportList = { imports }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <EarlierImportsBox listImports={() => Promise.resolve(list)} undoImport={vi.fn()} />
    </QueryClientProvider>,
  )
}

async function rowFor(id: string): Promise<HTMLElement> {
  const rows = await screen.findAllByTestId('earlier-import-row')
  const found = rows.find((r) => r.getAttribute('data-import-id') === id)
  if (!found) throw new Error(`no row ${id}`)
  return found
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(FAKE_NOW))
})
afterEach(() => {
  vi.useRealTimers()
})

describe('C6: the Earlier imports row follows GET state, never the clock (CA rulings 79, 81)', () => {
  it('R1 committed, undo_until long before the clock: Undo is still offered', async () => {
    renderBox([R1])
    const r = await rowFor('r1-committed-past')
    expect(within(r).getByText('You can undo it until 1 Jan 2020.')).toBeInTheDocument()
    expect(within(r).getByRole('button', { name: 'Undo this import' })).toBeEnabled()
  })

  it('R2 committed, undo_until equal to the clock: Undo is still offered (the server decides the boundary)', async () => {
    renderBox([R2])
    const r = await rowFor('r2-committed-at-now')
    expect(within(r).getByText('You can undo it until 15 Jun 2030.')).toBeInTheDocument()
    expect(within(r).getByRole('button', { name: 'Undo this import' })).toBeEnabled()
  })

  it('R3 expired, undo_until far after the clock: the closed line and no button', async () => {
    renderBox([R3])
    const r = await rowFor('r3-expired-future')
    expect(within(r).getByText('Undo was offered until 31 Dec 2099.')).toBeInTheDocument()
    expect(within(r).queryByRole('button')).not.toBeInTheDocument()
  })

  it('R5 undone, undo_until after the clock: the undone line and no button', async () => {
    renderBox([R5])
    const r = await rowFor('r5-undone-future')
    expect(within(r).getByText('This import was undone.')).toBeInTheDocument()
    expect(within(r).queryByRole('button')).not.toBeInTheDocument()
  })
})
