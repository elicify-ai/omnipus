import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitForElementToBeRemoved, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { listPackageImports, undoPackageImport } from '@/lib/api/packages'
import type { PackageImportList, PackageImportState } from '@/lib/api/generated/openapi-types'
import { EarlierImportsBox } from '../EarlierImportsBox'
import { ImportApplyReadback } from '../ImportApplyReadback'

// CA 31 Dec 06:36Z and docs/export-import.md, "Earlier imports". Keep the
// expected copy independent of the components and their string constants.
const PARTLY_UNDONE = 'This import was partly undone. Some items were kept because they changed after the import.'
const STAGING = 'earlier-restore'

function renderInQueryClient(node: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}>{node}</QueryClientProvider>)
}

function observeNetwork(expectedPath: string, payload: PackageImportList | PackageImportState) {
  const requests: Array<{ method: string; path: string }> = []
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const path = new URL(input, 'http://localhost').pathname
    const method = (init?.method ?? 'GET').toUpperCase()
    requests.push({ method, path })
    if (path !== expectedPath || method !== 'GET') {
      throw new Error(`Unexpected request: ${method} ${path}`)
    }
    return new Response(JSON.stringify(payload), { headers: { 'Content-Type': 'application/json' } })
  }))
  return requests
}

beforeEach(() => {
  // Synthetic cookie: an accidental write must reach the recording edge,
  // rather than being hidden by the client's no-cookie refusal.
  document.cookie = 'csrf=backup-undo-retention-fixture; path=/'
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  document.cookie = 'csrf=; max-age=0; path=/'
})

it('Earlier Imports shows the exact partial Undo outcome without a deadline or Undo offer', async () => {
  const path = '/api/v1/packages/imports'
  const requests = observeNetwork(path, {
    imports: [{
      id: STAGING,
      state: 'partly_undone',
      imported_at: '2026-12-03T12:00:00Z',
      // The list contract carries the original deadline, still in the
      // future. Terminal status must not let it re-open Undo or show it.
      undo_until: '2026-12-10T12:00:00Z',
      counts: { agent: 1 },
    }],
  })
  renderInQueryClient(<EarlierImportsBox
    listImports={listPackageImports}
    undoImport={undoPackageImport}
    now={() => new Date('2026-12-05T12:00:00Z')}
  />)

  const row = within(await screen.findByTestId('earlier-import-row'))
  expect.soft(row.queryByText(PARTLY_UNDONE, { exact: true }), 'show the exact terminal partial Undo sentence').toBeInTheDocument()
  expect.soft(row.queryByText(/until|10 Dec 2026/i), 'a partly undone row must not display the original deadline').not.toBeInTheDocument()
  expect.soft(row.queryByRole('button', { name: /undo/i }), 'a partly undone row must not offer Undo').not.toBeInTheDocument()
  expect(requests, 'opening Earlier Imports must only read the list').toEqual([{ method: 'GET', path }])
})

it('Apply readback shows partial Undo as terminal, without Check again, Undo, or a repeated write', async () => {
  const path = `/api/v1/packages/import/${STAGING}`
  const requests = observeNetwork(path, { state: 'partly_undone' })
  const onResult = vi.fn()
  const onStartOver = vi.fn()
  renderInQueryClient(<ImportApplyReadback
    stagingId={STAGING}
    places={[{ place: 'skills' }]}
    onResult={onResult}
    onStartOver={() => onStartOver()}
  />)

  // Both the terminal and indeterminate branches have a Start over action.
  // Wait for settlement, not for the expected sentence, so a wrong branch
  // also reports which unwanted controls it showed.
  await waitForElementToBeRemoved(screen.getByText('Checking whether the import finished…'))
  expect.soft(screen.queryByText(PARTLY_UNDONE, { exact: true }), 'show the exact terminal partial Undo sentence').toBeInTheDocument()
  expect.soft(screen.queryByRole('button', { name: 'Check again' }), 'a terminal state must not offer a repeat read').not.toBeInTheDocument()
  expect.soft(screen.queryByRole('button', { name: /undo/i }), 'a terminal state must not offer another Undo').not.toBeInTheDocument()
  expect.soft(screen.queryByText(/The result is not known\./), 'a terminal state must not look indeterminate').not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Start over' }))
  expect(onStartOver.mock.calls, 'the normal terminal navigation must still work').toEqual([[]])
  expect(onResult.mock.calls, 'the old committed result must not reopen').toEqual([])
  expect(requests, 'read the staging once; never replay Apply, Undo, or Cancel').toEqual([{ method: 'GET', path }])
})
