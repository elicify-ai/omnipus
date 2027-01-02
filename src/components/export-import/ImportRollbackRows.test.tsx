import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { packageUndoneDetails, type PackageImportUndoneDetails } from '@/lib/api/packages'
import { ApiError } from '@/lib/api-error'
import { ImportUndoneResult } from './ImportResultStep'

const details: PackageImportUndoneDetails = {
  staging_id: 'failed-import',
  leftovers: ['unverified_addition:agent_memory:agent:local-mia-id/memories/plan.md'],
  leftover_count: 1,
  removed_items: [
    { ref: 'agent_memory:agent:local-mia-id', kind: 'agent_memory', kind_label: 'Agent memory', source_id: 'agent:local-mia-id', name: 'Mia', action: 'restore' },
    { ref: 'agent:source-agent-id', kind: 'agent', kind_label: 'Agents', source_id: 'source-agent-id', name: 'Cedarwatch Writer', action: 'removed' },
  ],
  removed_with_work: [{
    new_id: 'restored-agent-id',
    name: 'Cedarwatch Writer',
    sessions_deleted: 2,
    sessions_kept_shared: 0,
    tasks_unassigned: 0,
    workspaces_updated: 0,
    delegation_lines_removed: 0,
  }],
}

function renderRollback() {
  const err = new ApiError(500, undefined, { code: 'import_rolled_back', body: JSON.stringify({ details }) })
  const parsed = packageUndoneDetails(err)
  expect(parsed).toEqual(details)
  render(<ImportUndoneResult details={parsed} onStartOver={vi.fn()} />)
  expect(screen.getByRole('heading', { name: /^Result$/ })).toBeVisible()
}

describe('automatic rollback Result', () => {
  it('names the kept memory file by the item name, not its ID', () => {
    renderRollback()
    expect(screen.getByText(
      "This file was kept too: memories/plan.md (Mia). Check it, and delete it yourself if you don't need it.",
      { exact: true },
    )).toBeVisible()
    expect(document.body).not.toHaveTextContent('local-mia-id')
    expect(document.body).not.toHaveTextContent('Nothing was added.')
  })

  it('lists an agent present in both response lists just once, with its removed work', () => {
    renderRollback()
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Cedarwatch WriterRemoved: 2 chats.',
    ])
    expect(screen.getAllByText('Cedarwatch Writer', { exact: true })).toHaveLength(1)
    expect(screen.getByText('Removed: 2 chats.', { exact: true })).toBeVisible()
  })
})
