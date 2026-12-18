// -library.notFoundRoute.test.tsx — #1157 US-11 (spec §19, T-I-47 / BS-44):
// a non-Library address (`#/library/nope`, `#/workspaces/<id>/library/nope`)
// still renders the app 404 — "This page drifted into the deep." — as today.
// This PINS the out-of-scope decision (spec §19.5: these are not Library
// routes; the Library takes its path as a query parameter) until the CA
// rules on Q-C5; if the ruling changes, this file changes with it.
//
// FILE PLACEMENT (deliberate, reported to the lead): the spec offers
// "-library.test.tsx new case, or the existing -wu11-retired-routes.test.tsx
// pattern at :203-249". -library.test.tsx mocks createFileRoute (no real
// route tree), so a real-routeTree not-found assertion cannot live there.
// This file follows the wu11 pattern exactly: the route tree is REAL
// (routeTree.gen), the router is REAL (memory history), and only the network
// edge is controlled.
//
// Oracles (spec §19 BS-44, US-11 AS-9): the branded 404 text, the URL kept
// (no redirect), and no Library render answering the address.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, cleanup, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import type { ReactNode } from 'react'

const { apiEdges } = vi.hoisted(() => ({
  apiEdges: {
    fetchAppState: vi.fn(),
    fetchAgents: vi.fn(),
    fetchSessions: vi.fn(),
    fetchWorkspaces: vi.fn(),
    fetchWorkspace: vi.fn(),
    fetchWorkspaceDelegation: vi.fn(),
    fetchTasks: vi.fn(),
    fetchPlans: vi.fn(),
    fetchLibraryWorkspaces: vi.fn(),
    fetchLibraryEntries: vi.fn(),
    fetchLibraryContent: vi.fn(),
    fetchKnowledgeBaseInfo: vi.fn(),
  },
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  ...apiEdges,
}))

import { routeTree } from '@/routeTree.gen'

const SIGNED_IN = {
  onboarding_complete: true,
  identity: { mode: 'local', edition: 'core', signed_in: true, blocked_reason: 'none' },
}

function mockSignedInShell() {
  apiEdges.fetchAppState.mockResolvedValue(SIGNED_IN)
  apiEdges.fetchAgents.mockResolvedValue([])
  apiEdges.fetchSessions.mockResolvedValue([])
  apiEdges.fetchWorkspaces.mockResolvedValue([
    { id: 'ws-1', name: 'UAT Build', status: 'active', is_default: true },
  ])
  apiEdges.fetchWorkspace.mockImplementation(async (id: string) => ({
    id,
    name: 'UAT Build',
    status: 'active',
    pinned: false,
    pin_order: 0,
    task_count: 0,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    revision: '0'.repeat(64),
    is_default: false,
  }))
  apiEdges.fetchWorkspaceDelegation.mockResolvedValue({
    revision: '0'.repeat(64),
    workspace_id: 'ws-1',
    team: [],
    edges: [],
    default_depth: 10,
  })
  apiEdges.fetchTasks.mockResolvedValue([])
  apiEdges.fetchPlans.mockResolvedValue([])
  apiEdges.fetchLibraryWorkspaces.mockResolvedValue([])
  apiEdges.fetchLibraryEntries.mockResolvedValue([])
  apiEdges.fetchLibraryContent.mockResolvedValue({ path: '', content: '', size: 0, is_text: true, too_large: false })
  apiEdges.fetchKnowledgeBaseInfo.mockResolvedValue({
    workspace_id: 'ws-1',
    root_path: '',
    is_knowledge_base: false,
    marker: 'none',
  })
}

async function mountAt(path: string) {
  const history = createMemoryHistory({ initialEntries: [path] })
  const router = createRouter({ routeTree, history })
  const wrapper = ({ children }: { children: ReactNode }) => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    })
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>
  }
  render(<RouterProvider router={router} />, { wrapper })
  return {
    /** The live memory-history path — the no-redirect oracle. Read it only
     * AFTER a content assertion has settled the tree. */
    currentPath: () => history.location.pathname,
  }
}

beforeEach(() => {
  if (!window.matchMedia) {
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    })
  }
  mockSignedInShell()
})

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('app router — a non-Library address stays the app 404 (T-I-47, BS-44)', () => {
  // BS-44: `#/library/nope` — the app 404 shows, AS TODAY (the out-of-scope
  // decision pinned until Q-C5 is ruled on). A route catch-all added for the
  // not-found work would make this go red on purpose.
  it('#/library/nope still renders the app 404 and keeps the URL (T-I-47, BS-44)', async () => {
    const view = await mountAt('/library/nope')

    await waitFor(
      () => expect(screen.queryByText(/drifted into the deep/)).toBeInTheDocument(),
      { timeout: 10_000 },
    )
    // No redirect — the URL stays exactly where the stale link points.
    expect(view.currentPath()).toBe('/library/nope')
    // And no Library render answers the address (the explorer never mounts).
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
    expect(screen.queryByTestId(/^library-workspace-node-/)).not.toBeInTheDocument()
  })

  // US-11 AS-9 names the workspace-scoped spelling too: it is not a route.
  it('#/workspaces/<id>/library/nope still renders the app 404 and keeps the URL (US-11 AS-9)', async () => {
    const view = await mountAt('/workspaces/ws-1/library/nope')

    await waitFor(
      () => expect(screen.queryByText(/drifted into the deep/)).toBeInTheDocument(),
      { timeout: 10_000 },
    )
    expect(view.currentPath()).toBe('/workspaces/ws-1/library/nope')
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
    expect(screen.queryByTestId(/^library-workspace-node-/)).not.toBeInTheDocument()
  })
})
