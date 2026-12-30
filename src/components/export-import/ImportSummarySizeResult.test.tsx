import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import type { PackageImportResult } from '@/lib/api/generated/openapi-types'
import { ImportResultStep } from './ImportResultStep'

afterEach(cleanup)

it('shows which oversized summary was left out alongside the restored agent', () => {
  const writer = 'Observatory Writer'
  const workspace = 'Summary Observatory'
  const message = 'End-of-chat summaries over 64 KB are left out.'
  const result: PackageImportResult = {
    mode: 'merge', activation: 'pending', needs_secrets: [],
    created: [{ name: writer, type: 'agent', source_id: 'source-writer', new_id: 'restored-writer', workspace_id: 'observatory' }],
    items: [{ ref: 'agent:source-writer', source_id: 'source-writer', kind: 'agent', kind_label: 'Agents', name: writer, action: 'add' }],
    warnings: [{ code: 'memory_summary_too_long', element_source_id: 'workspace:observatory', message, items: ['Mia'] }],
  }
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ImportResultStep result={result} workspaceName={workspace} onOpenTeam={vi.fn()} onOpenChat={vi.fn()} onImportAnother={vi.fn()} />
    </QueryClientProvider>,
  )

  expect(screen.getByRole('heading', { name: 'Result' })).toBeVisible()
  expect(screen.getByText('Observatory Writer was added to Summary Observatory.')).toBeVisible()
  expect(screen.getByText('End-of-chat summaries over 64 KB are left out: Mia.')).toBeVisible()
})
