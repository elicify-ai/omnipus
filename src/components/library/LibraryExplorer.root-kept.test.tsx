// RED pack for epic #2082 — T-U-08 (BS-11, FR-005): the all-workspaces root
// CODE is kept, reachable only through the test-only `allowWorkspaceRoot`
// prop (default false, no production caller). Founder ruling 4 Dec 02:14Z:
// "disable, not delete".
//
// This file is the PROOF THE CODE WAS KEPT. After the switch-off lands, the
// root list must still render when the prop is passed — if the developer
// deletes the root branch, the components, or the drill-in handler instead
// of disabling them, THIS file goes red. On the pre-change code the root
// renders unconditionally, so these assertions are GREEN today BY DESIGN —
// they are the keep-guard the checker and the audit rely on, not a red
// receipt. The red receipts for the switch-off itself are the re-aimed tests
// in LibraryExplorer.test.tsx (T-I-09..13).
//
// Oracle: docs/internal/specs/2082-library-active-workspace-only.md US-3
// AS-3 / BS-11, FR-005, and the R2 allowance section 3 ("a test of the kept
// code itself stays").
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { LibraryEntry, LibraryWorkspaceNode } from '@/lib/api'
import type { KnowledgeBaseInfo } from '@/lib/api/generated/openapi-types'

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
    fetchHostFolders: vi.fn(),
    createWorkspaceMount: vi.fn(),
    deleteWorkspaceMount: vi.fn(),
    libraryDownloadUrl: vi.fn((wsId: string, path: string) => `/api/v1/library/${wsId}/download?path=${path}`),
    mintLibraryPreviewToken: vi.fn(),
  }
})

import {
  fetchLibraryWorkspaces,
  fetchLibraryEntries,
  fetchKnowledgeBaseInfo,
  fetchKnowledgeOutline,
  fetchKnowledgeGraph,
  searchVault,
  searchFiles,
} from '@/lib/api'
import { LibraryExplorer } from './LibraryExplorer'

const mockedFetchWorkspaces = vi.mocked(fetchLibraryWorkspaces)
const mockedFetchEntries = vi.mocked(fetchLibraryEntries)

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function makeWorkspaceNode(over: Partial<LibraryWorkspaceNode> = {}): LibraryWorkspaceNode {
  return { id: 'ws-1', name: 'Website API', entry_count: 3, ...over }
}

function makeEntry(over: Partial<LibraryEntry> = {}): LibraryEntry {
  return {
    name: 'report.md',
    path: 'report.md',
    is_dir: false,
    is_hidden: false,
    size: 2048,
    modified_at: '2026-07-28T10:15:00Z',
    mime: 'text/markdown',
    is_text_editable: true,
    ...over,
  }
}

function renderKeptRootExplorer() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <LibraryExplorer
        // The test-only switch under FR-005: the ONLY production-legal way
        // the root list may render after #2082.
        allowWorkspaceRoot
        onClose={vi.fn()}
        onPopOut={vi.fn()}
      />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  mockedFetchEntries.mockResolvedValue([])
  mockedFetchWorkspaces.mockResolvedValue([])
  vi.mocked(fetchKnowledgeBaseInfo).mockResolvedValue({
    workspace_id: 'ws-1',
    root_path: 'notes',
    is_knowledge_base: false,
    marker: 'none',
    collection_id: 'kb_1',
  } as KnowledgeBaseInfo)
  vi.mocked(fetchKnowledgeOutline).mockResolvedValue({ path: 'report.md', is_knowledge_base: false, headings: [] })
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
})

describe('LibraryExplorer — the all-workspaces root code is kept (BS-11, FR-005)', () => {
  it('with allowWorkspaceRoot the root list still renders (code kept)', async () => {
    mockedFetchWorkspaces.mockResolvedValue([
      makeWorkspaceNode({ id: 'ws-1', name: 'Website API', entry_count: 3 }),
      makeWorkspaceNode({ id: 'ws-2', name: 'Marketing', entry_count: 0 }),
    ])

    renderKeptRootExplorer()

    await waitFor(() => expect(screen.getByTestId('library-workspace-node-ws-1')).toBeInTheDocument())
    expect(screen.getByTestId('library-workspace-node-ws-2')).toBeInTheDocument()
    expect(screen.getByText('Website API')).toBeInTheDocument()
    expect(screen.getByText('Marketing')).toBeInTheDocument()
  })

  it('with allowWorkspaceRoot clicking a node still drills into that workspace (the kept handler works)', async () => {
    mockedFetchWorkspaces.mockResolvedValue([makeWorkspaceNode({ id: 'ws-1', name: 'Website API' })])
    mockedFetchEntries.mockResolvedValue([makeEntry({ name: 'notes', path: 'notes', is_dir: true })])

    renderKeptRootExplorer()

    await waitFor(() => expect(screen.getByTestId('library-workspace-node-ws-1')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('library-workspace-node-ws-1'))

    await waitFor(() => expect(mockedFetchEntries).toHaveBeenCalledWith('ws-1', '', false))
  })
})
