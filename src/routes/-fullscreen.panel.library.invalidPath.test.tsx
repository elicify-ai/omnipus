// -fullscreen.panel.library.invalidPath.test.tsx — #1157 US-11 (spec §19,
// T-I-41 / BS-38): the full-screen Library panel at `#/panel/library` shows
// the existing not-found banner for an invalid path — with the workspace
// named AND with no workspace in the address (which must resolve the active
// workspace, US-2 / FR-022, and never fall back to the all-workspaces root).
//
// FILE PLACEMENT (deliberate, reported to the lead): the spec table's
// `src/routes/_fullscreen/-panel.library.invalidPath.test.tsx` does not match
// this repo's layout — the existing `-fullscreen.*.test.tsx` files sit in
// `src/routes/` (the spec's own note lets the author pick the name beside
// them), and no `_fullscreen/` directory exists. This file sits beside them.
// Harness: the REAL route tree, REAL router (memory history), REAL panel
// registry and REAL (lazily imported) LibraryPanel — the banner lives in the
// explorer's render, so the panel content is not mocked (the
// LibraryPanel.resolution.test.tsx file-placement precedent). Only auth
// (authenticatedBeforeLoad), the browser-side presence/popout announcements
// and the api edge are mocked.
//
// Oracle (spec §19 BS-38, FR-021, FR-022): the banner
// `library-deeplink-unresolved` with exactly `"nope.md" was not found.
// Showing the folder that would contain it.` and NO list of workspaces
// (no `library-workspace-node-*`). RED today on the no-workspace arm (§19.1
// G-1: the claim needs a workspace; the root shows instead) — spec OPEN-4:
// stays RED until US-2 is built.
import { cleanup, render, screen } from '@testing-library/react'
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { LibraryEntry, LibraryWorkspaceNode } from '@/lib/api'
import type { KnowledgeBaseInfo } from '@/lib/api/generated/openapi-types'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'

const panelPresence = vi.hoisted(() => ({
  announce: vi.fn(() => ({ update: vi.fn(), stop: vi.fn() })),
  identity: vi.fn((panelId: string, context: Record<string, unknown>) => ({ panelId, ...context })),
}))

vi.mock('./-authenticatedBeforeLoad', () => ({ authenticatedBeforeLoad: vi.fn(async () => {}) }))
vi.mock('@/lib/panelTabPresence', () => ({
  announcePanelTabPresence: panelPresence.announce,
  panelIdentityFromContext: panelPresence.identity,
}))
vi.mock('@/lib/panelPopoutLifecycle', () => ({
  announcePanelPopoutClosed: vi.fn(),
  announcePanelPopoutContext: vi.fn(),
  announcePanelPopoutDeparture: vi.fn(),
}))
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

import { routeTree } from '@/routeTree.gen'
import { fetchWorkspaces, fetchLibraryWorkspaces, fetchLibraryEntries, fetchKnowledgeBaseInfo, fetchKnowledgeOutline, fetchKnowledgeGraph, searchVault, searchFiles } from '@/lib/api'

const mockedFetchWorkspaces = vi.mocked(fetchWorkspaces)
const mockedFetchLibraryWorkspaces = vi.mocked(fetchLibraryWorkspaces)
const mockedFetchEntries = vi.mocked(fetchLibraryEntries)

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

function renderPanelAt(search: string) {
  const router = createRouter({ routeTree, history: createMemoryHistory({ initialEntries: [`/panel/library${search}`] }) })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  // jsdom has no matchMedia; the panel's display-mode/width queries need it
  // (the same stub -fullscreen.exit.test.tsx uses).
  vi.stubGlobal(
    'matchMedia',
    vi.fn((query: string) => ({ matches: false, media: query, addEventListener: vi.fn(), removeEventListener: vi.fn() })),
  )
  useUiStore.getState().closePanel()
  useWorkspacesStore.setState({ activeWorkspaceId: null })
  silenceKnowledge()
  mockedFetchWorkspaces.mockResolvedValue([
    { id: 'ws-1', name: 'UAT Build', is_default: true },
    { id: 'ws-2', name: 'My Workspace', is_default: false },
  ] as never)
  mockedFetchLibraryWorkspaces.mockResolvedValue([node('ws-1', 'UAT Build'), node('ws-2', 'My Workspace')])
  serve({ 'ws-1': { '': [entry('plan.md', 'plan.md')] } })
})

afterEach(() => {
  cleanup()
  useUiStore.getState().closePanel()
  useWorkspacesStore.setState({ activeWorkspaceId: null })
  vi.unstubAllGlobals()
})

describe('full-screen panel route: path with and without workspace shows the not-found banner (T-I-41, BS-38)', () => {
  it.each([
    { arm: 'workspace named', search: '?workspace=ws-1&path=nope.md' },
    { arm: 'no workspace in the address', search: '?path=nope.md' },
  ])('arm: $arm — the banner names the missing path and no workspace list shows', async ({ search }) => {
    // BS-38's Given: the ACTIVE workspace is ws-1 (the resolution source once
    // US-2 lands; today the panel reads no active workspace into a bare
    // `path=` address — that is the RED).
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })

    renderPanelAt(search)

    const banner = await screen.findByTestId('library-deeplink-unresolved', {}, { timeout: 10_000 })
    expect(banner).toHaveTextContent('"nope.md" was not found. Showing the folder that would contain it.')
    // FR-021: the all-workspaces root must not answer a path that does not
    // exist — no list of workspaces on either arm.
    expect(screen.queryByTestId(/^library-workspace-node-/)).not.toBeInTheDocument()
  })
})
