// The Import page mounts FE2's Earlier imports box (FE1, epic #1094 landing 1,
// step 6; founder Q5 A, wireframe v2.3 screen 4, CA ruling 28: the box ships
// with GET /packages/imports).
//
// Oracles:
// - Q5 A / wireframe screen 4: a small box under the file picker on the
//   Import page, one row per earlier import.
// - Contract (PackageImportList at 44b8b674f): the rows come from
//   GET /packages/imports (listPackageImports).
// - With no earlier import the box shows nothing (FE2's box rule).
// The box's own rows, Undo and texts are FE2's (b8-earlier-imports.test.tsx);
// this file tests only that the page mounts it with FE1's requests.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const { mockList, mockUndo, navigateSpy } = vi.hoisted(() => ({
  mockList: vi.fn(),
  mockUndo: vi.fn(),
  navigateSpy: vi.fn(),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  listPackageImports: mockList,
  undoPackageImport: mockUndo,
}))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateSpy,
}))

import { ImportWizard } from '../ImportWizard'
import { rememberIdentityMode } from '@/lib/api/identityMode'

const committed = {
  id: 'st-new',
  imported_at: '2026-12-03T12:00:00Z',
  undo_until: '2099-12-10T12:00:00Z',
  state: 'committed' as const,
  counts: { agent: 2, skill: 1 },
}

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <ImportWizard search={{ wizard: 'import', step: 'file' }} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  mockList.mockReset()
  mockUndo.mockReset()
  navigateSpy.mockReset()
  sessionStorage.clear()
  rememberIdentityMode('local')
})

describe('the Import page mounts Earlier imports (Q5 A)', () => {
  it('the file step shows the box with the rows GET /packages/imports returns', async () => {
    mockList.mockResolvedValue({ imports: [committed] })
    renderPage()
    expect(await screen.findByRole('heading', { name: 'Earlier imports' })).toBeInTheDocument()
    expect(screen.getAllByTestId('earlier-import-row')).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Undo this import' })).toBeInTheDocument()
    expect(mockList).toHaveBeenCalledTimes(1)
    expect(mockUndo).not.toHaveBeenCalled()
  })

  it('no earlier import: no box', async () => {
    mockList.mockResolvedValue({ imports: [] })
    renderPage()
    await vi.waitFor(() => expect(mockList).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('heading', { name: 'Earlier imports' })).toBeNull()
  })
})
