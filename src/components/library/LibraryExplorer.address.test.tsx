// LibraryExplorer.address.test.tsx — the 2026-09-13 UAT findings on how an
// ADDRESSED explorer follows its URL: D-108 (a same-route change of `folder=`
// updated the address bar and nothing else), D-64 (switching workspace by URL
// kept the previous workspace's folder in the breadcrumb) and D-36 (a `path=`
// naming a folder was announced as "not found" while listed on screen).
//
// Each fails on the old code: `folder` was a one-time seed, the workspace
// change left `browsedDir` untouched, and a folder path fell into the
// missing-file branch.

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

import { ApiError, fetchLibraryWorkspaces, fetchLibraryEntries, fetchKnowledgeBaseInfo } from '@/lib/api'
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

/** Listings per (workspace, folder). */
function serve(map: Record<string, Record<string, LibraryEntry[]>>) {
  mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string) => map[wsId]?.[folder ?? ''] ?? [])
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
  mockedFetchWorkspaces.mockResolvedValue([node('ws-1', 'UAT Build'), node('ws-2', 'My Workspace')])
})

describe('LibraryExplorer — addressed navigation (D-108, D-64, D-36)', () => {
  it('D-108: a same-route change of `folder=` (no file selected) moves the listing to that folder', async () => {
    serve({
      'ws-1': {
        'UAT Vault/Assets': [entry('page.html', 'UAT Vault/Assets/page.html')],
        'UAT Vault/Dashboards': [entry('Board.md', 'UAT Vault/Dashboards/Board.md')],
      },
    })
    const { navigateTo } = renderAddressed({ workspaceId: 'ws-1', folder: 'UAT Vault/Assets' })
    await waitFor(() => expect(screen.getByTestId('library-row-UAT Vault/Assets/page.html')).toBeInTheDocument())

    navigateTo({ workspaceId: 'ws-1', folder: 'UAT Vault/Dashboards' })

    await waitFor(() => expect(screen.getByTestId('library-row-UAT Vault/Dashboards/Board.md')).toBeInTheDocument())
    expect(screen.queryByTestId('library-row-UAT Vault/Assets/page.html')).not.toBeInTheDocument()
    expect(mockedFetchEntries).toHaveBeenCalledWith('ws-1', 'UAT Vault/Dashboards', false)
  })

  it('D-64: switching workspace by URL drops the previous workspace’s folder', async () => {
    serve({
      'ws-1': { 'UAT Vault/Projects': [entry('Alpha.md', 'UAT Vault/Projects/Alpha.md')] },
      'ws-2': { '': [entry('readme.md', 'readme.md')] },
    })
    const { navigateTo } = renderAddressed({ workspaceId: 'ws-1', folder: 'UAT Vault/Projects' })
    await waitFor(() => expect(screen.getByTestId('library-row-UAT Vault/Projects/Alpha.md')).toBeInTheDocument())

    navigateTo({ workspaceId: 'ws-2' })

    // The new workspace is listed from ITS root, never from the old folder.
    await waitFor(() => expect(screen.getByTestId('library-row-readme.md')).toBeInTheDocument())
    expect(mockedFetchEntries).toHaveBeenCalledWith('ws-2', '', false)
    expect(mockedFetchEntries).not.toHaveBeenCalledWith('ws-2', 'UAT Vault/Projects', false)
    expect(screen.queryByText('Projects')).not.toBeInTheDocument()
  })

  it('D-36: a `path=` that names a FOLDER opens that folder instead of announcing it was not found', async () => {
    serve({
      'ws-1': {
        '': [dir('UAT Vault', 'UAT Vault'), entry('loose.md', 'loose.md')],
        'UAT Vault': [entry('Home.md', 'UAT Vault/Home.md')],
      },
    })
    const { onAddressChange } = renderAddressed({ workspaceId: 'ws-1', path: 'UAT Vault' })

    await waitFor(() => expect(screen.getByTestId('library-row-UAT Vault/Home.md')).toBeInTheDocument())
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
    // The URL is brought in line with the screen: the folder is browsed, no file is selected.
    expect(onAddressChange).toHaveBeenCalledWith({ workspaceId: 'ws-1', path: undefined })
  })

  it('a `path=` that names a genuinely missing file still gets the honest banner (regression guard)', async () => {
    serve({ 'ws-1': { '': [dir('UAT Vault', 'UAT Vault')] } })
    renderAddressed({ workspaceId: 'ws-1', path: 'ghost.md' })
    await waitFor(() => expect(screen.getByTestId('library-deeplink-unresolved')).toHaveTextContent(/"ghost.md" was not found/))
  })

  // T-I-38 (BS-37, #1157 US-11): pins the banner to the EXACT spec sentence
  // (§19.1/BS-37 oracle: `"<path>" was not found. Showing the folder that
  // would contain it.`) and to its place — the `library-deeplink-unresolved`
  // banner ABOVE the listing it is about (§19.2 "same text and same place").
  // Pin only: this behaviour exists today; it must survive US-11 unchanged.
  it('missing file in a loaded folder shows the existing not-found text (T-I-38, BS-37)', async () => {
    serve({ 'ws-1': { '': [entry('plan.md', 'plan.md')] } })
    renderAddressed({ workspaceId: 'ws-1', path: 'nope.md' })

    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent('"nope.md" was not found. Showing the folder that would contain it.')
    // BS-37: the root listing stays usable under the message.
    const row = screen.getByTestId('library-row-plan.md')
    expect(row).toBeInTheDocument()
    // "above the listing": the banner precedes the row in the document.
    expect(banner.compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})

// UAT D-122 (2026-09-13): an `.obsidian` mount never said an import was needed.
describe('LibraryExplorer — D-122 an un-imported Obsidian vault says so', () => {
  it('shows the import notice for marker=obsidian', async () => {
    serve({ 'ws-1': { '': [entry('Home.md', 'Home.md')] } })
    mockedKnowledgeInfo.mockResolvedValue({
      workspace_id: 'ws-1',
      root_path: '',
      is_knowledge_base: true,
      marker: 'obsidian',
      collection_id: 'kb_obs',
    })
    renderAddressed({ workspaceId: 'ws-1' })
    const notice = await screen.findByTestId('library-obsidian-not-imported')
    expect(notice).toHaveTextContent(/not been imported/)
    expect(notice).toHaveTextContent(/records import-obsidian/)
  })

  it('shows nothing of the sort for an Omnipus vault (control)', async () => {
    serve({ 'ws-1': { '': [entry('Home.md', 'Home.md')] } })
    mockedKnowledgeInfo.mockResolvedValue({
      workspace_id: 'ws-1',
      root_path: '',
      is_knowledge_base: true,
      marker: 'omnipus_vault',
      collection_id: 'kb_1',
    })
    renderAddressed({ workspaceId: 'ws-1' })
    await waitFor(() => expect(screen.getByTestId('library-row-Home.md')).toBeInTheDocument())
    await waitFor(() => expect(mockedKnowledgeInfo).toHaveBeenCalled())
    expect(screen.queryByTestId('library-obsidian-not-imported')).not.toBeInTheDocument()
  })
})

// ── #1157 US-11 (spec §19): every invalid path gets the honest banner ──────
// Oracles, all spec-derived (docs/internal/specs/2082-library-active-workspace-only.md
// §19): the not-found sentence is `"<path>" was not found. Showing the folder
// that would contain it.` (BS-37); the folder error state is
// `library-entries-error` ("Could not load this folder.", BS-40/BS-42); the
// hidden-file wording is `"<path>" is a hidden file. Turn on Show hidden to
// open it.` (§19.1, kept). The D-5 Expected column is the per-row oracle.
describe('LibraryExplorer — addressed invalid paths (#1157 US-11)', () => {
  // T-I-43 (BS-40): a path under a MISSING parent folder is as invalid as a
  // missing file (the ask: "every invalid path"). The listing of the folder
  // that would hold the path is answered 404 by the server
  // (pkg/gateway/rest_library.go::mapLibraryErr: library.ErrNotFound → 404;
  // the entries handler routes list errors through it). RED today: the claim
  // needs a loaded listing, so the person gets "Could not load this folder."
  // and NO not-found message.
  it('a path under a missing folder (listing 404) shows the not-found banner, not library-entries-error (T-I-43, BS-40)', async () => {
    mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string) => {
      if (wsId === 'ws-1' && folder === 'gone/dir') {
        throw new ApiError(404, 'The requested resource was not found.', {
          body: JSON.stringify({ error: 'not found' }),
        })
      }
      // The root listing itself loads (the always-root mounts query reads it
      // too); only the missing parent is refused.
      return !folder ? [dir('notes', 'notes')] : []
    })

    renderAddressed({ workspaceId: 'ws-1', path: 'gone/dir/nope.md' })

    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent('"gone/dir/nope.md" was not found. Showing the folder that would contain it.')
    // BS-40: the generic folder error must NOT be the answer to a path that
    // simply does not exist (FR-021).
    expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
  })

  // T-I-44 (BS-41, dataset D-5): each invalid shape keeps its OWN result —
  // row by row the oracle is the D-5 Expected column (§19.4). Row 4 is RED
  // today (same reason as T-I-43); the other rows are pins.
  type D5Case = {
    row: number
    label: string
    path: string
    kind: 'banner' | 'folder-opens' | 'hidden' | 'file-opens'
    text?: string
    also?: 'root-listing' | 'notes-listing' | 'no-entries-error'
    missingParent?: boolean
  }
  const d5Root = [dir('notes', 'notes')]
  const d5Notes = [
    entry('plan.md', 'notes/plan.md'),
    entry('.secret.md', 'notes/.secret.md', { is_hidden: true }),
  ]
  const D5: D5Case[] = [
    {
      row: 1,
      label: 'missing file at the root shows the not-found banner naming nope.md',
      path: 'nope.md',
      kind: 'banner',
      text: '"nope.md" was not found. Showing the folder that would contain it.',
      also: 'root-listing',
    },
    {
      row: 2,
      label: 'missing folder shows the not-found banner naming nope',
      path: 'nope',
      kind: 'banner',
      text: '"nope" was not found. Showing the folder that would contain it.',
    },
    {
      row: 3,
      label: 'missing file inside notes shows the banner and the notes listing',
      path: 'notes/nope.md',
      kind: 'banner',
      text: '"notes/nope.md" was not found. Showing the folder that would contain it.',
      also: 'notes-listing',
    },
    {
      row: 4,
      label: 'path under a missing parent (listing 404) shows the banner, no folder error',
      path: 'gone/dir/nope.md',
      kind: 'banner',
      text: '"gone/dir/nope.md" was not found. Showing the folder that would contain it.',
      also: 'no-entries-error',
      missingParent: true,
    },
    {
      row: 5,
      label: 'existing folder notes opens with no banner',
      path: 'notes',
      kind: 'folder-opens',
    },
    {
      row: 6,
      label: 'existing hidden file shows the hidden-file wording',
      path: 'notes/.secret.md',
      kind: 'hidden',
    },
    {
      row: 7,
      label: 'existing file notes/plan.md opens with no banner',
      path: 'notes/plan.md',
      kind: 'file-opens',
    },
  ]

  it.each(D5)('D-5 row $row — $label (T-I-44, BS-41)', async ({ path, kind, text, also, missingParent }) => {
    // D-5-local mock: mirrors the SERVER edge (GET /library/{ws}/entries,
    // `root.List(rel, includeHidden)`) — with Show hidden OFF the listing
    // OMITS hidden entries, exactly as the real endpoint answers. (The
    // shared `serve` helper above ignores the flag; D-5 row 6 needs the
    // faithful shape, and the shared helper stays untouched for the older
    // tests.)
    const serveD5 = () => {
      mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string, includeHidden?: boolean) => {
        if (wsId !== 'ws-1') return []
        const all = !folder ? d5Root : folder === 'notes' ? d5Notes : []
        return includeHidden ? all : all.filter((e) => !e.is_hidden)
      })
    }
    if (missingParent) {
      mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string) => {
        if (wsId === 'ws-1' && folder === 'gone/dir') {
          throw new ApiError(404, 'The requested resource was not found.', {
            body: JSON.stringify({ error: 'not found' }),
          })
        }
        return !folder ? d5Root.filter((e) => !e.is_hidden) : []
      })
    } else {
      serveD5()
    }

    renderAddressed({ workspaceId: 'ws-1', path })

    if (kind === 'banner') {
      const banner = await screen.findByTestId('library-deeplink-unresolved')
      expect(banner).toHaveTextContent(text!)
      if (also === 'root-listing') {
        expect(screen.getByTestId('library-row-notes')).toBeInTheDocument()
      }
      if (also === 'notes-listing') {
        expect(screen.getByTestId('library-row-notes/plan.md')).toBeInTheDocument()
      }
      if (also === 'no-entries-error') {
        expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
      }
    } else if (kind === 'folder-opens') {
      await waitFor(() => expect(screen.getByTestId('library-row-notes/plan.md')).toBeInTheDocument())
      expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
    } else if (kind === 'hidden') {
      const banner = await screen.findByTestId('library-deeplink-unresolved')
      expect(banner).toHaveTextContent('"notes/.secret.md" is a hidden file. Turn on Show hidden to open it.')
      expect(banner).not.toHaveTextContent(/not found/i)
    } else {
      expect(await screen.findByTestId('library-preview-pane')).toBeInTheDocument()
      expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
    }
  })

  // T-I-45 (BS-42): a 500 on the listing is NOT a verdict about the path.
  // The existing folder-failure rule is kept — `library-entries-error` with
  // Retry shows, and no not-found claim is made. (The in-flight half of
  // BS-42 is already pinned by 'says nothing at all while the folder listing
  // is still in flight' in LibraryExplorer.test.tsx — re-run, not re-written.)
  it('after a 500 listing the folder error shows with Retry and no not-found claim is made (T-I-45, BS-42)', async () => {
    mockedFetchEntries.mockRejectedValue(
      new ApiError(500, 'Library listing failed', { body: JSON.stringify({ error: 'internal server error' }) }),
    )

    renderAddressed({ workspaceId: 'ws-1', path: 'nope.md' })

    await waitFor(() => expect(screen.getByTestId('library-entries-error')).toBeInTheDocument())
    expect(screen.getByTestId('library-entries-error')).toHaveTextContent('Could not load this folder.')
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
  })
})
