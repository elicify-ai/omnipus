// -library.invalidPath.test.tsx — #1157 US-11 (spec §19): the /library route
// shows the existing not-found banner for an invalid path (BS-37) and, when
// the address names no workspace, resolves the active workspace (US-2) and
// STILL shows it — never the all-workspaces root without a message (BS-38).
//
// FILE PLACEMENT (deliberate, reported to the lead): the spec table puts
// T-I-39/T-I-40 as "-library.test.tsx new case", but that file mocks the
// LibraryExplorer MODULE entirely (its own header: "LibraryExplorer itself is
// mocked — its own behaviour lives in LibraryExplorer.test.tsx"), and these
// two scenarios' observables — the rendered `library-deeplink-unresolved`
// banner and the absence of workspace rows — live inside the REAL explorer's
// render. Asserted through that mock they would be vacuous (the same
// file-placement reasoning the RED pack documented in
// LibraryPanel.resolution.test.tsx). This file therefore mounts the REAL
// route component with the REAL explorer below it; the router seam is mocked
// exactly as -library.test.tsx mocks it (fixed useSearch, useNavigate,
// useBlocker — navigation write-back is not under test here). The spec's
// test NAMES are unchanged and traceable.
//
// Oracles, all spec-derived (docs/internal/specs/2082-library-active-workspace-only.md §19):
//   - BS-37 / FR-020: `#/library?workspace=ws-1&path=nope.md` → the banner
//     `library-deeplink-unresolved` with exactly `"nope.md" was not found.
//     Showing the folder that would contain it.` above the root listing.
//   - BS-38 / FR-021/FR-022: `#/library?path=nope.md` with active ws-1 → the
//     same banner; and NO list of workspaces (no `library-workspace-node-*`).
//   - BS-46 / FR-025 (T-I-50, amendment of 16 Dec): `#/library?workspace=ws-1
//     &path=gone/dir`, whose direct parent `gone` is missing → the SECOND
//     sentence `"gone/dir" was not found. Showing the nearest folder that
//     exists.` above the root listing; never `library-entries-error`.
import React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { LibraryEntry, LibraryWorkspaceNode } from '@/lib/api'
import type { KnowledgeBaseInfo } from '@/lib/api/generated/openapi-types'
import { useUiStore } from '@/store/ui'
import { useKnowledgeIndexStore } from '@/store/knowledgeIndex'
import { useWorkspacesStore } from '@/store/workspacesStore'

let mockSearch: { workspace?: string; path?: string; folder?: string; popout?: string } = {}

// The route resolves which workspace the Library shows when the address
// names none (US-2) from the WORKSPACE list / active store — mocked at the
// api module edge so no test reaches the network.
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaces: vi.fn(),
    fetchLibraryWorkspaces: vi.fn(),
    fetchLibraryEntries: vi.fn(),
    fetchLibraryContent: vi.fn(),
    fetchLibraryContentVersioned: vi.fn(),
    fetchKnowledgeBaseInfo: vi.fn(),
    fetchKnowledgeOutline: vi.fn(),
    fetchKnowledgeGraph: vi.fn(),
    searchVault: vi.fn(),
    searchFiles: vi.fn(),
    fetchHostFolders: vi.fn(),
    createWorkspaceMount: vi.fn(),
    deleteWorkspaceMount: vi.fn(),
    libraryDownloadUrl: vi.fn((wsId: string, path: string) => `/api/v1/library/${wsId}/download?path=${path}`),
    mintLibraryPreviewToken: vi.fn(),
  }
})

const { mockNavigate, mockUseBlocker } = vi.hoisted(() => ({
  mockNavigate: vi.fn(),
  mockUseBlocker: vi.fn(),
}))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: { component: React.ComponentType; validateSearch?: unknown }) => ({
      ...opts,
      useSearch: () => mockSearch,
    }),
    useNavigate: () => mockNavigate,
    useBlocker: (opts: unknown) => mockUseBlocker(opts),
  }
})

import { ApiError, fetchWorkspaces, fetchLibraryWorkspaces, fetchLibraryEntries, fetchKnowledgeBaseInfo, fetchKnowledgeOutline, fetchKnowledgeGraph, searchVault, searchFiles } from '@/lib/api'
// The REAL explorer — the banner is its render; mocking this module would
// make every assertion below vacuous (see the file-placement note above).
import { LibraryExplorer } from '@/components/library/LibraryExplorer'
import { Route } from './library'

const mockedFetchWorkspaces = vi.mocked(fetchWorkspaces)
const mockedFetchLibraryWorkspaces = vi.mocked(fetchLibraryWorkspaces)
const mockedFetchEntries = vi.mocked(fetchLibraryEntries)

// Route.component is the React component created by createFileRoute — same
// extraction as -library.test.tsx (see its comment on the cast).
const LibraryRoute = (Route as unknown as { component: React.ComponentType }).component

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function renderRoute() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <LibraryRoute />
    </QueryClientProvider>,
  )
}

function setStoreActiveWorkspace(id: string | null) {
  act(() => useWorkspacesStore.setState({ activeWorkspaceId: id }))
}

/** A workspace list row (src/lib/api Workspace — the resolution source). */
const wsOf = (id: string, over: { is_default?: boolean; name?: string } = {}) => ({
  id,
  name: over.name ?? `WS ${id}`,
  is_default: over.is_default ?? false,
})

function node(id: string, name: string): LibraryWorkspaceNode {
  return { id, name, entry_count: 1 }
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

function silenceKnowledge() {
  vi.mocked(fetchKnowledgeBaseInfo).mockResolvedValue({
    workspace_id: 'ws-1',
    root_path: '',
    is_knowledge_base: false,
    marker: 'none',
  } as KnowledgeBaseInfo)
  vi.mocked(fetchKnowledgeOutline).mockResolvedValue({ path: 'plan.md', is_knowledge_base: false, headings: [] })
  vi.mocked(fetchKnowledgeGraph).mockResolvedValue({
    collection_id: 'kb_1',
    kind: 'backlinks',
    nodes: [],
    edges: [],
    skipped: [],
    truncated: false,
  })
  vi.mocked(searchVault).mockResolvedValue({ collection_id: 'kb_1', complete: true, notes: [], records: [], views: [] })
  vi.mocked(searchFiles).mockResolvedValue({
    hits: [],
    truncated: false,
    limits_applied: {
      files: 50000,
      bytes: 268435456,
      matches: 1000,
      matches_per_file: 50,
      depth: 32,
      deadline_ms: 3000,
      output_bytes: 1048576,
    },
    stats: {
      files_visited: 0,
      bytes_scanned: 0,
      files_skipped_problems: 0,
      files_pruned_ignored: 0,
      files_skipped_per_file_cap: 0,
      hits_capped_per_file: 0,
    },
  })
}

/** Listings per (workspace, folder). */
function serve(map: Record<string, Record<string, LibraryEntry[]>>) {
  mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string) => map[wsId]?.[folder ?? ''] ?? [])
}

beforeEach(() => {
  vi.clearAllMocks()
  mockSearch = {}
  setStoreActiveWorkspace(null)
  act(() => {
    useUiStore.setState({ toasts: [] })
    useKnowledgeIndexStore.setState({ byCollection: {} })
  })
  silenceKnowledge()
  // Default: empty lists — each test serves its own fixture.
  mockedFetchWorkspaces.mockResolvedValue([] as never)
  mockedFetchLibraryWorkspaces.mockResolvedValue([])
  mockedFetchEntries.mockResolvedValue([])
})

describe('/library route — an invalid path shows the not-found banner (#1157 US-11)', () => {
  // T-I-39 (BS-37, pin): with the workspace NAMED, the route threads
  // workspace+path into the real explorer and the existing honest banner
  // shows, with the exact spec sentence, above the listing it is about.
  it('/library route: workspace and missing path shows the not-found banner (T-I-39, BS-37)', async () => {
    mockSearch = { workspace: 'ws-1', path: 'nope.md' }
    mockedFetchLibraryWorkspaces.mockResolvedValue([node('ws-1', 'UAT Build')])
    serve({ 'ws-1': { '': [entry('plan.md', 'plan.md')] } })

    renderRoute()

    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent('"nope.md" was not found. Showing the folder that would contain it.')
    // BS-37: the root listing stays usable under the message…
    const row = screen.getByTestId('library-row-plan.md')
    expect(row).toBeInTheDocument()
    // …and the banner is ABOVE that listing (§19.2 "same place").
    expect(banner.compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    // FR-021: the root listing is shown WITH the message, never instead of it.
    expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
  })

  // T-I-40 (BS-38, RED until US-2 is built — spec OPEN-4): the address names
  // NO workspace; the Library must resolve the ACTIVE workspace (US-2 /
  // FR-022) and still claim the path is missing. RED today: the explorer is
  // handed no workspace, the claim cannot be made (§19.1 G-1), and the
  // all-workspaces root — a list of workspaces — shows instead.
  it('/library route: path with no workspace resolves the active workspace and shows the not-found banner, no workspace rows (T-I-40, BS-38)', async () => {
    mockSearch = { path: 'nope.md' }
    setStoreActiveWorkspace('ws-1')
    mockedFetchWorkspaces.mockResolvedValue([wsOf('ws-1'), wsOf('ws-2')] as never)
    mockedFetchLibraryWorkspaces.mockResolvedValue([node('ws-1', 'UAT Build'), node('ws-2', 'My Workspace')])
    serve({ 'ws-1': { '': [entry('plan.md', 'plan.md')] } })

    renderRoute()

    // BS-38: the same banner shows…
    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent('"nope.md" was not found. Showing the folder that would contain it.')
    // …and NO list of workspaces: the all-workspaces root must not answer a
    // path that does not exist (FR-021).
    expect(screen.queryByTestId(/^library-workspace-node-/)).not.toBeInTheDocument()
  })

  // T-I-50 (BS-46; NEW in the amendment of 16 Dec, CA Q-C7): the second
  // sentence on the REAL /library route. The address `workspace=ws-1&path=
  // gone/dir` names a folder-like missing path whose direct parent `gone` is
  // also missing; FR-025 then requires the SECOND sentence and the nearest
  // existing folder's listing (the workspace root), never the generic folder
  // error. Mock per the amendment: the listings of both missing ancestors
  // (`gone/dir`, `gone`) answer 404; the root loads. RED today (§19.1 G-2):
  // the claim needs a loaded listing, so no banner shows at all and
  // "Could not load this folder." answers instead.
  it('/library route: workspace and path under a missing folder shows the second sentence (T-I-50, BS-46)', async () => {
    mockSearch = { workspace: 'ws-1', path: 'gone/dir' }
    mockedFetchLibraryWorkspaces.mockResolvedValue([node('ws-1', 'UAT Build')])
    mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string) => {
      if (wsId === 'ws-1' && (folder === 'gone/dir' || folder === 'gone')) {
        throw new ApiError(404, 'The requested resource was not found.', {
          body: JSON.stringify({ error: 'not found' }),
        })
      }
      return !folder ? [dir('notes', 'notes')] : []
    })

    renderRoute()

    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent('"gone/dir" was not found. Showing the nearest folder that exists.')
    // BS-46: the root listing — the nearest existing folder — shows under
    // the message…
    expect(screen.getByTestId('library-row-notes')).toBeInTheDocument()
    // …and the generic folder error does not answer a path that simply does
    // not exist (FR-021).
    expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
  })
})
