// What the Library shows after a rename or move of a knowledge-base note
// (docs/library.md, "Rename or move a knowledge-base note"): if some notes may
// still use the old name, a warning names them, shows up to three paths,
// counts the rest and stays until it is dismissed. Otherwise, and after a
// copy, only the normal message appears.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import type { LibraryEntry } from '@/lib/api'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchLibraryWorkspaces: vi.fn(),
    fetchLibraryEntries: vi.fn(),
    fetchLibraryContent: vi.fn(),
    renameLibraryEntry: vi.fn(),
    moveLibraryEntry: vi.fn(),
    copyLibraryEntry: vi.fn(),
    fetchWorkspaces: vi.fn(),
    fetchKnowledgeBaseInfo: vi.fn(),
    fetchKnowledgeOutline: vi.fn(),
    fetchKnowledgeGraph: vi.fn(),
    searchVault: vi.fn(),
    searchFiles: vi.fn(),
    libraryDownloadUrl: vi.fn(() => '/download'),
  }
})

import {
  fetchLibraryWorkspaces,
  fetchLibraryEntries,
  fetchLibraryContent,
  renameLibraryEntry,
  moveLibraryEntry,
  copyLibraryEntry,
  fetchWorkspaces,
  fetchKnowledgeBaseInfo,
  fetchKnowledgeOutline,
  fetchKnowledgeGraph,
} from '@/lib/api'
import { LibraryExplorer } from './LibraryExplorer'
import { ToastContainer } from '@/components/ui/toast-container'

const note: LibraryEntry = {
  name: 'Old.md',
  path: 'Old.md',
  is_dir: false,
  is_hidden: false,
  size: 12,
  modified_at: '2027-01-02T10:00:00Z',
  mime: 'text/markdown',
  is_text_editable: true,
}

const paths = ['team/alpha.md', 'team/bravo.md', 'team/charlie.md', 'team/delta.md', 'team/echo.md']

beforeEach(() => {
  vi.clearAllMocks()
  useUiStore.setState({ toasts: [] })
  act(() => useWorkspacesStore.setState({ activeWorkspaceId: null }))
  vi.mocked(fetchLibraryWorkspaces).mockResolvedValue([])
  vi.mocked(fetchWorkspaces).mockResolvedValue([])
  vi.mocked(fetchLibraryEntries).mockResolvedValue([note])
  vi.mocked(fetchLibraryContent).mockResolvedValue(undefined as never)
  vi.mocked(fetchKnowledgeBaseInfo).mockResolvedValue(undefined as never)
  vi.mocked(fetchKnowledgeOutline).mockResolvedValue(undefined as never)
  vi.mocked(fetchKnowledgeGraph).mockResolvedValue(undefined as never)
})

afterEach(() => {
  vi.useRealTimers()
})

async function openRowAction(action: RegExp) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <LibraryExplorer initialWorkspaceId="ws-1" onClose={vi.fn()} onPopOut={vi.fn()} />
      <ToastContainer />
    </QueryClientProvider>,
  )
  await screen.findByTestId('library-row-Old.md')
  fireEvent.pointerDown(screen.getByTestId('library-row-menu-Old.md'), { ctrlKey: false, button: 0 })
  fireEvent.click(await screen.findByRole('menuitem', { name: action }))
}

async function rename(notes?: string[]) {
  vi.mocked(renameLibraryEntry).mockResolvedValue({
    ...note,
    name: 'New.md',
    path: 'New.md',
    ...(notes ? { notes_with_uncertain_links: notes } : {}),
  })
  await openRowAction(/rename/i)
  fireEvent.change(await screen.findByTestId('library-rename-input'), { target: { value: 'New.md' } })
  fireEvent.click(screen.getByTestId('library-rename-confirm'))
}

async function transfer(action: RegExp) {
  await openRowAction(action)
  fireEvent.change(await screen.findByTestId('library-transfer-path'), { target: { value: 'archive/Old.md' } })
  fireEvent.click(screen.getByTestId('library-transfer-confirm'))
}

/** The one message the Library raised. */
async function onlyToast() {
  await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(1))
  return useUiStore.getState().toasts[0]
}

/** The message is on screen, names the shown paths and not the hidden ones. */
function expectNamed(message: string, shown: string[], hidden: string[]) {
  for (const path of shown) expect(message).toContain(path)
  for (const path of hidden) expect(message).not.toContain(path)
  expect(screen.getByText(message)).toBeInTheDocument()
}

describe('Library: notes to check after a rename or move', () => {
  it.each([
    [1, 0],
    [3, 0],
    [5, 2],
  ])('a rename with %i notes to check names them in a warning', async (count, more) => {
    await rename(paths.slice(0, count))
    const toast = await onlyToast()
    expect(toast.variant).toBe('warning')
    expect(toast.message).toContain('Renamed.')
    expectNamed(toast.message, paths.slice(0, Math.min(count, 3)), paths.slice(Math.min(count, 3)))
    if (more > 0) expect(toast.message).toContain(`and ${more} more`)
    else expect(toast.message).not.toMatch(/\bmore\b/)
  })

  it('the warning stays until it is dismissed', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await rename(paths.slice(0, 1))
    const toast = await onlyToast()
    act(() => {
      vi.advanceTimersByTime(10 * 60 * 1000)
    })
    expect(screen.getByText(toast.message)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    await waitFor(() => expect(screen.queryByText(toast.message)).not.toBeInTheDocument())
  })

  it('a move within the workspace names the notes to check', async () => {
    vi.mocked(moveLibraryEntry).mockResolvedValue({
      ...note,
      path: 'archive/Old.md',
      notes_with_uncertain_links: paths,
    })
    await transfer(/move/i)
    const toast = await onlyToast()
    expect(toast.variant).toBe('warning')
    expect(toast.message).toContain('Moved.')
    expectNamed(toast.message, paths.slice(0, 3), paths.slice(3))
    expect(toast.message).toContain('and 2 more')
    expect(toast.duration).toBe(0)
  })

  it('a copy shows only the normal message', async () => {
    vi.mocked(copyLibraryEntry).mockResolvedValue({ ...note, path: 'archive/Old.md' })
    await transfer(/copy/i)
    expect(await onlyToast()).toMatchObject({ message: 'Copied.', variant: 'success' })
  })

  it('a rename without notes to check shows the normal message', async () => {
    await rename()
    expect(await onlyToast()).toMatchObject({ message: 'Renamed.', variant: 'success' })
  })

  it('a move without notes to check shows the normal message', async () => {
    vi.mocked(moveLibraryEntry).mockResolvedValue({ ...note, path: 'archive/Old.md' })
    await transfer(/move/i)
    expect(await onlyToast()).toMatchObject({ message: 'Moved.', variant: 'success' })
  })
})
