import { expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { PackageImportList, PackageImportResult, PackageImportUndoResult } from '@/lib/api/packages'
import { ImportResultWithUndo } from './ImportResultUndo'
import { ImportUndoOutcome } from './ImportResultStep'

const STAGING = 'backup-import'
const UNTIL = new Date(Date.now() + 6 * 24 * 3600_000).toISOString()
const RESULT: PackageImportResult = {
  mode: 'merge', activation: 'active', undo_until: UNTIL, warnings: [], created: [], needs_secrets: [],
  items: [
    { ref: 'workspace:deck', source_id: 'deck', kind: 'workspace', kind_label: 'Workspaces', name: 'Birch Deck', action: 'merge' },
    { ref: 'agent_memory:workspace:deck', source_id: 'workspace:deck', owner: 'workspace:deck', kind: 'agent_memory',
      kind_label: 'Memory', name: 'Shared memory', action: 'merge', counts: { notes: 0, kept_yours: 2 } },
  ],
}

it('confirms the count of changed items from the same server list as Earlier imports, not all result rows', async () => {
  const listing: PackageImportList = { imports: [{
    id: STAGING, imported_at: new Date().toISOString(), undo_until: UNTIL, state: 'committed', counts: { workspace: 1 },
  }] }
  const edge = { listImports: vi.fn().mockResolvedValue(listing) }
  const query = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={query}>
    <ImportResultWithUndo {...edge} result={RESULT} stagingId={STAGING} workspaceName="Birch Deck"
      onOpenTeam={vi.fn()} onOpenChat={vi.fn()} onImportAnother={vi.fn()} onStartOver={vi.fn()} onUndone={vi.fn()} />
  </QueryClientProvider>)
  expect(screen.getByText('Shared memory', { exact: true })).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Undo this import' }))
  const dialog = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
  expect(within(dialog).getByRole('button', { name: 'Undo 1 item', exact: true })).toBeEnabled()
  expect(within(dialog).queryByRole('button', { name: 'Undo 2 items' })).not.toBeInTheDocument()
  expect(edge.listImports).toHaveBeenCalledTimes(1)
})

it('shows the name and kind of a kept workspace once', () => {
  const result: PackageImportUndoResult = {
    staging_id: STAGING, removed_items: [],
    kept_items: [{ ref: 'workspace:deck', kind: 'workspace', name: 'Birch Deck', reason: 'changed_since_import' }],
  }
  render(<ImportUndoOutcome result={result} onStartOver={vi.fn()} />)
  const text = screen.getByText('0 items were put back. 1 item was kept because it changed after the import or holds something that did: Birch Deck (Workspace).', { exact: true })
  expect(text).toBeVisible()
  expect(screen.getAllByText(/Birch Deck/)).toHaveLength(1)
})
