// RED pack for epic #2082 — the Library's own loading and failure states
// for the workspace RESOLUTION (BS-26, BS-27, US-6 AS-4/AS-5, US-7 AS-6,
// D-1 row 10).
//
// NOTE ON FILE PLACEMENT (deliberate, reported to the lead): the spec table
// puts T-I-29/T-I-30 in `LibraryPanel.test.tsx`, but that file mocks
// LibraryExplorer entirely, and these two scenarios' observables — a visible
// skeleton, the error state with its Retry button, and the absence of the
// unknown-workspace state — live inside the REAL explorer's render. Asserted
// through the mock they would be vacuous. This file therefore mounts the
// REAL LibraryExplorer inside the REAL docked LibraryPanel; the spec's test
// NAMES are unchanged and traceable.
//
// Oracles, all spec-derived:
//   - BS-26: while the workspace list is pending, a loading skeleton shows
//     and no entries request goes out. The skeleton is the explorer's
//     EXISTING ListSkeleton (library-loading-skeleton) — reuse, not a second
//     loading mechanism.
//   - BS-27 / US-6 AS-5: a failed workspace list shows the EXISTING error
//     state with Retry (the library-workspaces-error behaviour — the spec
//     names it).
//   - US-7 AS-6 / D-1 row 10: when the list failed, a link click is NOT
//     reported as "does not exist" — the unknown-workspace state requires a
//     loaded list to know the id is absent.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { act } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Workspace } from '@/lib/api'
import type { KnowledgeBaseInfo } from '@/lib/api/generated/openapi-types'
import { LibraryPanel } from './LibraryPanel'
import { openLibraryAt } from './openLibraryAt'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaces: vi.fn(),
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
  fetchWorkspaces,
  fetchLibraryWorkspaces,
  fetchLibraryEntries,
  fetchKnowledgeBaseInfo,
  fetchKnowledgeOutline,
  fetchKnowledgeGraph,
  searchVault,
  searchFiles,
} from '@/lib/api'

function silenceKnowledge() {
  vi.mocked(fetchKnowledgeBaseInfo).mockResolvedValue({
    workspace_id: 'ws-1',
    root_path: 'notes',
    is_knowledge_base: false,
    marker: 'none',
    collection_id: 'kb_1',
  } as KnowledgeBaseInfo)
  vi.mocked(fetchKnowledgeOutline).mockResolvedValue({ path: 'a.md', is_knowledge_base: false, headings: [] })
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

function wsRow(id: string, over: Partial<Workspace> = {}): Workspace {
  return { id, name: `WS ${id}`, is_default: false, ...over } as Workspace
}

function renderDockedLibrary() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  act(() => {
    useUiStore.getState().openPanel('library', {})
  })
  return render(
    <QueryClientProvider client={client}>
      <LibraryPanel />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  // The Library list itself is loaded and empty in these tests — the query
  // whose states are under test here is the WORKSPACE list (the resolution
  // source), mocked per test.
  vi.mocked(fetchLibraryWorkspaces).mockResolvedValue([])
  silenceKnowledge()
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
  })
})

afterEach(() => {
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
  })
})

describe('LibraryPanel — resolution loading and failure states (#2082 US-6/US-7)', () => {
  // BS-26 / US-6 AS-4: pending workspace list → a skeleton shows, no
  // entries request. RED today: with the Workspace list pending, the page
  // immediately shows a RESOLVED-looking state (today's all-workspaces root
  // with its own empty/list content) — no skeleton and no gating of the
  // entries request on a settled resolution.
  it('Library shows a skeleton and requests nothing while the workspace list loads', async () => {
    vi.mocked(fetchWorkspaces).mockReturnValue(new Promise(() => {})) // pending

    renderDockedLibrary()

    // A loading skeleton is on screen while the resolution is unsettled…
    expect(await screen.findByTestId('library-loading-skeleton')).toBeInTheDocument()
    // …and it STAYS. The Library list's own mock resolves within a frame,
    // whose first-paint skeleton this test must not mistake for the
    // resolution gate: after the Library list has long settled, a skeleton
    // can only be there because the WORKSPACE list is still pending.
    await act(() => new Promise((resolve) => setTimeout(resolve, 300)))
    expect(screen.getByTestId('library-loading-skeleton')).toBeInTheDocument()
    // No entries request may go out — there is no workspace to list yet.
    expect(fetchLibraryEntries).not.toHaveBeenCalled()
    // And no settled-looking state either: no workspace nodes, no
    // "no workspace" verdict.
    expect(screen.queryByTestId(/^library-workspace-node-/)).not.toBeInTheDocument()
    expect(screen.queryByText('No workspace yet', { exact: false })).not.toBeInTheDocument()
    expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
  })

  // BS-27 / US-6 AS-5: a failed workspace list shows the EXISTING error
  // state with Retry. RED today: the Workspace list failure is never even
  // consulted — the page shows the root's own empty state instead.
  it('Library list failure shows Retry', async () => {
    vi.mocked(fetchWorkspaces).mockRejectedValue(new Error('list failed'))

    renderDockedLibrary()

    expect(await screen.findByTestId('library-workspaces-error')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
  })

  // US-7 AS-6 / D-1 row 10: with the list FAILED, a link click is NOT
  // reported as "does not exist" — the unknown verdict needs a loaded list.
  // RED today: vacuous in the wrong direction — nothing about links is
  // gated on the list at all; after the change this must stay true.
  it('a link click on an unknown id is not reported as "does not exist" while the list is failed', async () => {
    vi.mocked(fetchWorkspaces).mockRejectedValue(new Error('list failed'))

    const { container } = renderDockedLibrary()
    await screen.findByTestId('library-workspaces-error')

    openLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })

    // toHaveTextContent (not queryByText-exact): the sentence may render with
    // the id in a nested element, and the direct-text-node matcher would
    // miss it and falsely pass this negative arm.
    expect(container).not.toHaveTextContent('This link points to workspace ws-ghost, which does not exist.')
    expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument()
  })
})
