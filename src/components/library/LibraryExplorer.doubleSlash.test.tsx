// Oracle: an addressed Library path with two trailing slashes
// (`projects/notes//`) is trimmed once only, so it reads as
// `projects/notes/`, which matches no entry in the folder `projects`. Moving
// from the open folder `projects` to that path on the same page shows the
// not-found banner and keeps listing `projects`: nothing from inside `notes`
// appears. An ordinary visible row in `projects` is the control that the
// listing really rendered.
//
// The same holds with three trailing slashes. Only one is trimmed when the
// address is read (#1157, CA Q-C8), so two are left on it, and the folder shown
// must still be `projects`, the one that would contain it.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useUiStore } from '@/store/ui'
import { useKnowledgeIndexStore } from '@/store/knowledgeIndex'
import type { LibraryEntry, LibraryWorkspaceNode } from '@/lib/api'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchLibraryWorkspaces: vi.fn(),
    fetchLibraryEntries: vi.fn(),
    fetchLibraryContent: vi.fn(),
    fetchKnowledgeBaseInfo: vi.fn(),
    fetchKnowledgeOutline: vi.fn(),
    fetchKnowledgeGraph: vi.fn(),
    searchVault: vi.fn(),
    searchFiles: vi.fn(),
    libraryDownloadUrl: vi.fn((wsId: string, path: string) => `/api/v1/library/${wsId}/download?path=${path}`),
    mintLibraryPreviewToken: vi.fn(),
  }
})

import { fetchLibraryWorkspaces, fetchLibraryEntries, fetchKnowledgeBaseInfo } from '@/lib/api'
import { LibraryExplorer } from './LibraryExplorer'

const mockedFetchWorkspaces = vi.mocked(fetchLibraryWorkspaces)
const mockedFetchEntries = vi.mocked(fetchLibraryEntries)
const mockedKnowledgeInfo = vi.mocked(fetchKnowledgeBaseInfo)

type Address = { workspaceId?: string; path?: string; folder?: string }

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function entry(name: string, path: string, over: Partial<LibraryEntry> = {}): LibraryEntry {
  return {
    name,
    path,
    is_dir: false,
    is_hidden: false,
    size: 10,
    modified_at: '2026-07-28T10:15:00Z',
    is_text_editable: true,
    ...over,
  }
}

function dir(name: string, path: string): LibraryEntry {
  return entry(name, path, { is_dir: true, is_text_editable: false, size: 0 })
}

function node(id: string, name: string): LibraryWorkspaceNode {
  return { id, name, entry_count: 1 }
}

const rootEntries = [dir('notes', 'notes'), dir('projects', 'projects')]
const notesEntries = [
  entry('plan.md', 'notes/plan.md'),
  entry('.secret.md', 'notes/.secret.md', { is_hidden: true }),
]
const projectsEntries = [
  dir('notes', 'projects/notes'),
  entry('readme.md', 'projects/readme.md'),
]
const projectsNotesEntries = [
  entry('plan.md', 'projects/notes/plan.md'),
  entry('.secret.md', 'projects/notes/.secret.md', { is_hidden: true }),
]

// Mirrors the server edge: the folder listing route cleans the path it is
// given (path.Clean), so `projects/notes`, `projects/notes/` and
// `projects/notes//` all list `projects/notes`.
function serve() {
  mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string, includeHidden?: boolean) => {
    if (wsId !== 'ws-1') return []
    const cleaned = (folder ?? '').replace(/\/+$/, '')
    const byFolder: Record<string, LibraryEntry[]> = {
      '': rootEntries,
      notes: notesEntries,
      projects: projectsEntries,
      'projects/notes': projectsNotesEntries,
    }
    const all = byFolder[cleaned] ?? []
    return includeHidden ? all : all.filter((e) => !e.is_hidden)
  })
}

function renderAddressed(address: Address) {
  const client = makeClient()
  const onAddressChange = vi.fn()
  const tree = (a: Address) => (
    <QueryClientProvider client={client}>
      <LibraryExplorer address={a} onAddressChange={onAddressChange} />
    </QueryClientProvider>
  )
  const utils = render(tree(address))
  return {
    onAddressChange,
    navigateTo: (next: Address) => utils.rerender(tree(next)),
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  useUiStore.setState({ toasts: [] })
  useKnowledgeIndexStore.setState({ byCollection: {} })
  mockedKnowledgeInfo.mockResolvedValue({
    workspace_id: 'ws-1',
    root_path: '',
    is_knowledge_base: false,
    marker: 'none',
  })
  mockedFetchWorkspaces.mockResolvedValue([node('ws-1', 'UAT Build')])
})

describe('LibraryExplorer — double-slash folder address', () => {
  it.each([
    'projects/notes//',
    'projects/notes///',
  ])('moving from open projects to %s shows the notice, keeps projects rows, and lists nothing from notes', async (address) => {
    serve()
    const { onAddressChange, navigateTo } = renderAddressed({ workspaceId: 'ws-1', folder: 'projects' })
    await waitFor(() => expect(screen.getByTestId('library-row-projects/readme.md')).toBeInTheDocument())
    const visibleControl = screen.getByTestId('library-row-projects/readme.md')
    expect(visibleControl, 'instrument: an ordinary visible row in projects is rendered').toBeVisible()
    expect(screen.getByTestId('library-row-projects/notes')).toBeInTheDocument()
    expect(screen.queryByTestId('library-row-projects/notes/plan.md')).not.toBeInTheDocument()

    navigateTo({ workspaceId: 'ws-1', path: address })

    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toBeInTheDocument()
    // The trimmed path keeps a trailing slash and matches no entry in `projects`, so
    // `notes` is not opened and its contents must not sit under the banner.
    expect(screen.queryByTestId('library-row-projects/notes/plan.md'), 'notes contents must not be listed').not.toBeInTheDocument()
    expect(screen.queryByTestId('library-row-projects/notes/.secret.md')).not.toBeInTheDocument()
    // The folder that would contain the trimmed path (`projects`) is still
    // listed, with an ordinary visible row as the control.
    expect(screen.getByTestId('library-row-projects/readme.md')).toBeVisible()
    expect(screen.getByTestId('library-row-projects/notes')).toBeInTheDocument()
    // The folder is not opened through the address rewrite either.
    expect(onAddressChange).not.toHaveBeenCalled()
  })

  it('control: a plain folder address opens that folder', async () => {
    serve()
    renderAddressed({ workspaceId: 'ws-1', path: 'projects' })

    await waitFor(() => expect(screen.getByTestId('library-row-projects/readme.md')).toBeInTheDocument())
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
  })
})
