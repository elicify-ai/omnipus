// Undoing an import takes agents off teams and can remove whole workspaces, so
// the agents list and every open list of workspaces are read again, once each,
// wherever the undo was started and also when its answer got lost.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'

const { undo, readBack } = vi.hoisted(() => ({ undo: vi.fn(), readBack: vi.fn() }))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  undoPackageImport: undo,
  getPackageImport: readBack,
}))

import type { PackageImportList, PackageImportResult, PackageImportUndoResult } from '@/lib/api/packages'
import { EarlierImportsBox } from './EarlierImportsBox'
import { ImportResultWithUndo } from './ImportResultUndo'

const UNTIL = new Date(Date.now() + 7 * 24 * 3600_000).toISOString()
const ITEM = { ref: 'skill:pdf', kind: 'skill', kind_label: 'Skills', source_id: 'pdf', name: 'pdf', action: 'add' } as const
const RESULT: PackageImportResult = {
  mode: 'new', created: [], warnings: [], needs_secrets: [], activation: 'active', undo_until: UNTIL, items: [ITEM],
}
const IMPORTS: PackageImportList = {
  imports: [{ id: 'S1', imported_at: new Date().toISOString(), undo_until: UNTIL, state: 'committed', counts: { skill: 1 } }],
}
const UNDONE: PackageImportUndoResult = { staging_id: 'S1', removed_items: [{ ...ITEM, action: 'removed' }], kept_items: [] }

let reads: Record<'agents' | 'active' | 'archived', number>

function OpenLists() {
  useQuery({ queryKey: ['agents'], queryFn: () => { reads.agents += 1; return [] } })
  useQuery({ queryKey: ['workspaces', { status: 'active' }], queryFn: () => { reads.active += 1; return [] } })
  useQuery({ queryKey: ['workspaces', { status: 'archived' }], queryFn: () => { reads.archived += 1; return [] } })
  return null
}

const onResult = (
  <ImportResultWithUndo result={RESULT} stagingId="S1" workspaceName="General" onOpenTeam={vi.fn()}
    onImportAnother={vi.fn()} onOpenChat={vi.fn()} onStartOver={vi.fn()} onUndone={vi.fn()} />
)
const onEarlierImports = <EarlierImportsBox listImports={async () => IMPORTS} undoImport={undo} />

beforeEach(() => {
  reads = { agents: 0, active: 0, archived: 0 }
  undo.mockReset().mockResolvedValue(UNDONE)
  readBack.mockReset().mockResolvedValue({ state: 'undone' })
})
afterEach(cleanup)

describe('lists after an import is undone', () => {
  // The lists read once when opened. ImportResultStep refreshes them once more;
  // Earlier imports does not refresh these lists until undo succeeds.
  it.each([
    ['on the result', onResult, false, 2],
    ['on the result, with its answer lost', onResult, true, 2],
    ['under Earlier imports', onEarlierImports, false, 1],
  ])('undo %s reads agents and workspaces once more', async (_name, place, answerLost, initialReads) => {
    if (answerLost) undo.mockRejectedValue(new TypeError('Failed to fetch'))
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: 30_000, retry: false }, mutations: { retry: false } } })
    render(<QueryClientProvider client={client}><OpenLists />{place}</QueryClientProvider>)
    const button = await screen.findByRole('button', { name: 'Undo this import' })
    await waitFor(() => {
      expect(client.isFetching()).toBe(0)
      expect(reads).toEqual({ agents: initialReads, active: initialReads, archived: initialReads })
    })
    const before = { ...reads }

    fireEvent.click(button)
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Undo 1 item' }))
    const expected = { agents: before.agents + 1, active: before.active + 1, archived: before.archived + 1 }
    await waitFor(() => expect(reads).toEqual(expected))
    // Include work scheduled 100 ms after undo, not just the first refresh.
    await new Promise((resolve) => setTimeout(resolve, 150))
    expect(reads, 'list reads after the page settles').toEqual(expected)
  })
})
