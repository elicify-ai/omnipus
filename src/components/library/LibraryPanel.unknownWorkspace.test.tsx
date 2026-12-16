// RED pack for epic #2082 — the unknown-workspace link state (US-7,
// BS-28/29/30, D-1 row 7/8): a library link whose workspace id is not in the
// Workspace list never switches, never repairs to a near-miss id, and shows
// the named unknown-workspace state with a way back to the active workspace.
//
// NOTE ON FILE PLACEMENT (deliberate, reported to the lead): the spec table
// lists T-I-31..33 with the panel tests, but the observables — the sentence,
// the way-back button, the crumb after returning — render inside the REAL
// explorer, which `LibraryPanel.test.tsx` mocks out entirely. Through the
// mock these assertions would be vacuous. This file mounts the REAL
// LibraryExplorer inside the REAL docked LibraryPanel; the spec's test names
// are unchanged and traceable.
//
// Oracles, all spec-derived (US-7 AS-1/AS-2/AS-3, BS-28/29/30):
//   - sentence exactly: `This link points to workspace <id>, which does not
//     exist.` (asserted via toHaveTextContent — the id may render in a
//     nested element and the direct-text-node matcher would miss it)
//   - the way-back button names the ACTIVE workspace's library:
//     `Open the Library of Website API`
//   - the active workspace never changes (no switch, no fallback)
//   - a near-miss id (ws-1x vs ws-1) is never repaired: no entries request
//     for the unknown id at all
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { act } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { LibraryWorkspaceNode, Workspace } from '@/lib/api'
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

import { fetchWorkspaces, fetchLibraryWorkspaces, fetchLibraryEntries, fetchKnowledgeBaseInfo, fetchKnowledgeOutline, fetchKnowledgeGraph, searchVault, searchFiles } from '@/lib/api'

const mockedFetchEntries = vi.mocked(fetchLibraryEntries)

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

function wsRow(id: string, name: string): Workspace {
  return { id, name, is_default: false } as Workspace
}

function nodeRow(over: Partial<LibraryWorkspaceNode> = {}): LibraryWorkspaceNode {
  return { id: 'ws-1', name: 'Website API', entry_count: 2, ...over }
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
  vi.mocked(fetchWorkspaces).mockResolvedValue([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
  vi.mocked(fetchLibraryWorkspaces).mockResolvedValue([
    nodeRow({ id: 'ws-1', name: 'Website API', entry_count: 2 }),
    nodeRow({ id: 'ws-2', name: 'Marketing', entry_count: 0 }),
  ])
  mockedFetchEntries.mockResolvedValue([])
  silenceKnowledge()
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
  })
})

afterEach(() => {
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
  })
})

describe('LibraryPanel — a link to a workspace that does not exist (US-7, BS-28/29/30)', () => {
  // BS-28 / US-7 AS-1+AS-2: link to a ghost id while ws-1 is active → no
  // switch, the named sentence, and a way back to ws-1's library.
  // RED today: openLibraryAt just opens the panel for ws-ghost; the explorer
  // fetches ws-ghost's (empty) listing — no sentence, no way-back button.
  it('a link to an unknown workspace shows the unknown state and does not switch', async () => {
    const { container } = renderDockedLibrary()
    await waitFor(() => expect(mockedFetchEntries).toHaveBeenCalledWith('ws-1', '', false))

    // The link is a store update made outside React: act() lets React 19
    // render the resulting panel state before the screen is read.
    await act(async () => {
      openLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })

    // No switch: the active workspace is unchanged.
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-1')
    // The named sentence, exactly (container-scoped textContent: robust to
    // the id rendering inside a nested element).
    await waitFor(() =>
      expect(container).toHaveTextContent('This link points to workspace ws-ghost, which does not exist.'),
    )
    expect(screen.getByRole('button', { name: 'Open the Library of Website API' })).toBeInTheDocument()
  })

  // BS-29 / US-7 AS-3: the way-back control opens the ACTIVE workspace's
  // library root. RED today: the button does not exist.
  it('the way-back button opens the active workspace library', async () => {
    renderDockedLibrary()
    await waitFor(() => expect(mockedFetchEntries).toHaveBeenCalledWith('ws-1', '', false))
    mockedFetchEntries.mockClear()

    await act(async () => {
      openLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Open the Library of Website API' }))

    await waitFor(() => expect(mockedFetchEntries).toHaveBeenCalledWith('ws-1', '', false))
    expect(screen.getByTestId('library-crumb-workspace')).toHaveTextContent('Website API')
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-1')
  })

  // BS-30: a near-miss id (ws-1x against the real ws-1) is NEVER repaired to
  // the similar real id — no entries request for ws-1x at all, the state
  // names ws-1x, and ws-1 stays active. RED today: the explorer happily
  // lists ws-1x (empty), no sentence anywhere.
  it('a near-miss id is never repaired to the similar real workspace', async () => {
    const { container } = renderDockedLibrary()
    await waitFor(() => expect(mockedFetchEntries).toHaveBeenCalledWith('ws-1', '', false))
    mockedFetchEntries.mockClear()

    await act(async () => {
      openLibraryAt({ workspaceId: 'ws-1x', path: 'x.md' })
    })

    await waitFor(() =>
      expect(container).toHaveTextContent('This link points to workspace ws-1x, which does not exist.'),
    )
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-1')
    expect(mockedFetchEntries).not.toHaveBeenCalledWith('ws-1x', expect.anything(), expect.anything())
  })
})

// ===========================================================================
// Added 16 Dec 2026, test author GLM — the WAIT rule (CA ruling, Discord
// message 1582745059818737678, 16 Dec 13:06Z): a link clicked while the
// workspace list is STILL LOADING must WAIT, neither refuse nor trust.
// While the existing workspace-list query is in flight nothing switches;
// when the list arrives the normal rule applies: a known id switches (W-2)
// and an unknown id shows the spec's not-found notice EXACTLY ONCE and still
// switches nothing (W-1). Oracles, never the current code behaviour:
//   - US-7 AS-1/AS-2 and BS-28 of docs/internal/specs/
//     2082-library-active-workspace-only.md — the sentence exactly
//     `This link points to workspace <id>, which does not exist.` and
//     "the active workspace and the chat stay as they were";
//   - the ruling above: WAIT, DON'T REFUSE, on the EXISTING list query
//     (no new mechanism, no second list, no permanent refuse state);
//   - "known" = the workspace-pick set (spec C3): fetchWorkspaces
//     ({status:'all'}), the same list lookupLinkWorkspace judges a link on.
//
// HARNESS NOTE (reported to the lead): these rows run on a FRESH module
// graph (vi.resetModules + dynamic imports in the describe's beforeEach).
// useLibraryWorkspaceResolution keeps the latest list outcome in its
// module-level `lastOutcome`, and every earlier test in this file (its real
// explorer mounts) has already set it to a loaded list — a stale-loaded list
// would let lookupLinkWorkspace answer 'missing'/'known' with no fetch at
// all, the premise "the list is not loaded yet" would be false, and W-1
// would pass for the wrong reason. The reset restores that state's real
// fresh-page value (null) and an empty app query client. The api mocks are
// re-primed through the freshly imported module, so the deferral below holds
// however vitest re-creates mock instances across resetModules. The judging
// list `fetchWorkspaces` is deferred per row; `fetchLibraryWorkspaces` (the
// explorer's names / Move-Copy destinations) stays immediate — it is not the
// list a link is judged on.
// ===========================================================================
describe('LibraryPanel — a link clicked before the workspace list loads waits for it (CA ruling 16 Dec 13:06Z, US-7)', () => {
  let FreshLibraryPanel: typeof LibraryPanel
  let freshOpenLibraryAt: typeof openLibraryAt
  let freshUi: typeof useUiStore
  let freshWorkspaces: typeof useWorkspacesStore
  let freshAppNavigate: typeof import('@/lib/appNavigate')
  let freshApi: typeof import('@/lib/api')
  let unregisterFreshNavigate: () => void = () => {}
  let resolveList: (list: Workspace[]) => void = () => {}
  let pendingList: Promise<Workspace[]> = Promise.resolve([])

  /** The file's knowledge silences, re-applied on the fresh api module. */
  function silenceKnowledgeOn(api: typeof import('@/lib/api')) {
    vi.mocked(api.fetchKnowledgeBaseInfo).mockResolvedValue({
      workspace_id: 'ws-1',
      root_path: 'notes',
      is_knowledge_base: false,
      marker: 'none',
      collection_id: 'kb_1',
    } as KnowledgeBaseInfo)
    vi.mocked(api.fetchKnowledgeOutline).mockResolvedValue({ path: 'a.md', is_knowledge_base: false, headings: [] })
    vi.mocked(api.fetchKnowledgeGraph).mockResolvedValue({
      collection_id: 'kb_1',
      kind: 'backlinks',
      nodes: [],
      edges: [],
      skipped: [],
      truncated: false,
    })
    vi.mocked(api.searchVault).mockResolvedValue({ collection_id: 'kb_1', complete: true, notes: [], records: [], views: [] })
    vi.mocked(api.searchFiles).mockResolvedValue({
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

  /** Counts how often `sentence` renders in the whole panel (exactly-once
   * check: robust to the id rendering in a nested element, and it counts a
   * duplicated notice the way a person sees one). */
  function sentenceCount(container: HTMLElement, sentence: string): number {
    return (container.textContent ?? '').split(sentence).length - 1
  }

  beforeEach(async () => {
    vi.resetModules()
    freshApi = await import('@/lib/api')
    freshUi = (await import('@/store/ui')).useUiStore
    freshWorkspaces = (await import('@/store/workspacesStore')).useWorkspacesStore
    freshOpenLibraryAt = (await import('./openLibraryAt')).openLibraryAt
    FreshLibraryPanel = (await import('./LibraryPanel')).LibraryPanel
    freshAppNavigate = await import('@/lib/appNavigate')

    pendingList = new Promise<Workspace[]>((resolve) => {
      resolveList = resolve
    })
    vi.mocked(freshApi.fetchWorkspaces).mockImplementation(() => pendingList)
    vi.mocked(freshApi.fetchLibraryWorkspaces).mockResolvedValue([
      nodeRow({ id: 'ws-1', name: 'Website API', entry_count: 2 }),
      nodeRow({ id: 'ws-2', name: 'Marketing', entry_count: 0 }),
    ])
    vi.mocked(freshApi.fetchLibraryEntries).mockResolvedValue([])
    silenceKnowledgeOn(freshApi)

    unregisterFreshNavigate = freshAppNavigate.registerAppNavigate(vi.fn())
    act(() => {
      freshUi.setState({ activePanel: null, toasts: [], guardPending: false })
      freshWorkspaces.setState({ activeWorkspaceId: 'ws-1' })
      freshUi.getState().openPanel('library', {})
    })
  })

  afterEach(() => {
    unregisterFreshNavigate()
    unregisterFreshNavigate = () => {}
  })

  function renderFreshDockedLibrary() {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    return render(
      <QueryClientProvider client={client}>
        <FreshLibraryPanel />
      </QueryClientProvider>,
    )
  }

  // ROW W-1. RED expected on the current head: openLibraryAt TRUSTS a link
  // whose workspace cannot be verified yet ('unverified') and switches at
  // once, so the first assertion dies with the active workspace already
  // 'ws-ghost' — switched to an unknown workspace. The ruling requires the
  // WAIT: no switch while the list is in flight, then the US-7 not-found
  // notice exactly once and still no switch.
  it('W-1: a link to a workspace that does not exist clicked before the list loads waits: no switch, then the not-found notice exactly once', async () => {
    const { container } = renderFreshDockedLibrary()

    // The link is clicked while fetchWorkspaces is still in flight.
    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })

    // While the list is pending, nothing may switch (ruling: WAIT).
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    // The EXISTING workspace-list query resolves; it does not contain ws-ghost.
    await act(async () => {
      resolveList([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })

    // The spec's not-found notice (US-7 AS-2), shown EXACTLY ONCE…
    const sentence = 'This link points to workspace ws-ghost, which does not exist.'
    await waitFor(() => expect(sentenceCount(container, sentence)).toBe(1))
    // …and still no switch after the judgement (US-7 AS-1).
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
  })

  // ROW W-2 (CONTROL). The same wait for a KNOWN id: once the list arrives,
  // the switch happens (the active workspace is the link's workspace) and no
  // not-found notice shows. May be green on the current head (the link is
  // trusted and switches at once); it pins that the fixed WAIT keeps the
  // switch for a known id (ruling: "known id -> switch"; US-4 AS-1 path).
  it('W-2: a link to a known workspace clicked before the list loads switches once the list arrives, with no not-found notice', async () => {
    const { container } = renderFreshDockedLibrary()

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
    })

    await act(async () => {
      resolveList([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })

    // The switch happened: the active workspace is the link's workspace.
    await waitFor(() => expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-2'))
    // …and no not-found notice for the known id.
    expect(container.textContent).not.toContain('This link points to workspace ws-2, which does not exist.')
  })
})
