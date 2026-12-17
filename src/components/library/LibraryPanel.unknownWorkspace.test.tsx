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
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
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
// SPLIT NOTE (structure only, size budget): this file's wait-rule rows were
// one describe whose callback exceeded the listed (arg of describe) budget
// (557 > 126 — Tool-Error-From-Status Lint). They are now several describes
// with the SAME title and a part suffix; every it( block is byte-identical,
// no test was renamed, removed, added or reordered, and the shared fresh-graph
// harness below moved to the nearest common scope with its bodies unchanged.
// The describes each re-arm the same beforeEach/afterEach the single
// describe ran, so per-test behaviour is unchanged.

let FreshLibraryPanel: typeof LibraryPanel
let freshOpenLibraryAt: typeof openLibraryAt
let freshUi: typeof useUiStore
let freshWorkspaces: typeof useWorkspacesStore
let freshAppNavigate: typeof import('@/lib/appNavigate')
let freshApi: typeof import('@/lib/api')
let unregisterFreshNavigate: () => void = () => {}
let resolveList: (list: Workspace[]) => void = () => {}
let rejectList: (err: unknown) => void = () => {}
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

type FreshEntry = Awaited<ReturnType<typeof freshApi.fetchLibraryEntries>>[number]
function fileEntry(name: string): FreshEntry {
  return {
    name,
    path: name,
    is_dir: false,
    is_hidden: false,
    size: 3,
    modified_at: '2026-12-16T00:00:00Z',
    mime: 'text/markdown',
    is_text_editable: true,
  } as FreshEntry
}

/** The describes' shared beforeEach — byte-identical to the single
 * describe's beforeEach it replaces. */
async function setupFreshGraphWorld() {
  vi.resetModules()
  freshApi = await import('@/lib/api')
  freshUi = (await import('@/store/ui')).useUiStore
  freshWorkspaces = (await import('@/store/workspacesStore')).useWorkspacesStore
  freshOpenLibraryAt = (await import('./openLibraryAt')).openLibraryAt
  FreshLibraryPanel = (await import('./LibraryPanel')).LibraryPanel
  freshAppNavigate = await import('@/lib/appNavigate')

  pendingList = new Promise<Workspace[]>((resolve, reject) => {
    resolveList = resolve
    rejectList = reject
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
}

/** The describes' shared afterEach — byte-identical to the single
 * describe's afterEach it replaces. */
function teardownFreshNavigate() {
  unregisterFreshNavigate()
  unregisterFreshNavigate = () => {}
}

function renderFreshDockedLibrary() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <FreshLibraryPanel />
    </QueryClientProvider>,
  )
}

describe('LibraryPanel — a link clicked before the workspace list loads waits for it (CA ruling 16 Dec 13:06Z, US-7) — part 1 (W-1..W-3b)', () => {
  // Same hooks the single describe ran; the async setup is returned so vitest
  // awaits it exactly as it awaited the original inline async beforeEach.
  beforeEach(setupFreshGraphWorld)

  afterEach(() => {
    teardownFreshNavigate()
  })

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

  // ROW W-2 (CONTROL, STRENGTHENED per the CA's answer, Discord message
  // 1582805979257643240). The same wait for a KNOWN id: while the list
  // request is STILL PENDING the click must not have switched yet (the wait,
  // not only a correct switch after), and once the list arrives the switch
  // happens (the active workspace is the link's workspace) with no not-found
  // notice. The mid-wait assertion is what makes this row die when the wait
  // is removed (mutant a): a waitless head judges the link at once against
  // no list, trusts it ('unverified') and has already switched to ws-2 here.
  it('W-2: a link to a known workspace clicked before the list loads does not switch while the list is pending, then switches once it arrives, with no not-found notice', async () => {
    const { container } = renderFreshDockedLibrary()

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
    })

    // While the list is pending, nothing may switch (ruling: WAIT)…
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    await act(async () => {
      resolveList([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })

    // …then the switch happened: the active workspace is the link's workspace.
    await waitFor(() => expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-2'))
    // …and no not-found notice for the known id.
    expect(container.textContent).not.toContain('This link points to workspace ws-2, which does not exist.')
  })

  // ROW W-3. The pending request FAILS while a link waits (US-7 AS-6: "the
  // workspace list could not load at all"). Oracle (spec + ruling, never the
  // code): no switch (a failed list judges the link like "not known"), the
  // person sees the list's EXISTING error state — the explorer's
  // `library-workspaces-error` banner with its Retry control, the same state
  // LibraryPanel.resolution.test.tsx pins — never the not-found sentence (a
  // failed list cannot know the id is absent) and never a silent drop.
  it('W-3: a list request that fails during the wait: no switch, the list error state shows, no not-found sentence', async () => {
    const { container } = renderFreshDockedLibrary()

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })

    // The WAIT itself: still nothing applied while the request runs.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    // The pending workspace-list request fails.
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })

    // No switch: the failed link is judged like "not known".
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    // The person sees the list's existing error state, Retry included
    // (US-7 AS-6: "the list error state shows instead").
    await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
    // …and never the not-found sentence (US-7 AS-6: NOT shown as "does not
    // exist" — the unknown verdict needs a loaded list).
    expect(sentenceCount(container, 'This link points to workspace ws-ghost, which does not exist.')).toBe(0)
  })

  // ROWS W-3b, W-3c and W-3d — added by the developer for CA ruling A (Discord
  // msg 1582820042809024646), next to GLM's W-3, which they leave untouched.
  // Oracle (ruling A, conditions 1 and 2; founder rule "only the active workspace"):
  // (1) the failed-list state shows ONLY the error with Retry — never the
  //     active workspace's listing, never any other workspace's content and
  //     never a list of workspaces;
  // (2) Retry runs the same wait again, then the normal rule: a known id
  //     switches, an unknown id shows the not-found sentence exactly once.
  type FreshEntry = Awaited<ReturnType<typeof freshApi.fetchLibraryEntries>>[number]
  function fileEntry(name: string): FreshEntry {
    return {
      name,
      path: name,
      is_dir: false,
      is_hidden: false,
      size: 3,
      modified_at: '2026-12-16T00:00:00Z',
      mime: 'text/markdown',
      is_text_editable: true,
    } as FreshEntry
  }

  it('W-3b: a failed list during the wait shows only the error with Retry: no listing of the active workspace, no other workspace, no workspace list', async () => {
    // Each workspace has a file of its own, so any listing would be visible.
    vi.mocked(freshApi.fetchLibraryEntries).mockImplementation(async (workspaceId: string) =>
      workspaceId === 'ws-1' ? [fileEntry('website-only.md')] : [fileEntry('marketing-only.md')],
    )
    const { container } = renderFreshDockedLibrary()
    // Positive control: before the click the active workspace's file is listed.
    await waitFor(() => expect(screen.getByText('website-only.md')).toBeInTheDocument())

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })

    await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    // Nothing of any workspace is shown in that state: no file, no workspace
    // crumb, no workspace names.
    expect(container.textContent).not.toContain('website-only.md')
    expect(container.textContent).not.toContain('marketing-only.md')
    expect(screen.queryByTestId('library-crumb-workspace')).toBeNull()
    expect(container.textContent).not.toContain('Website API')
    expect(container.textContent).not.toContain('Marketing')
    // …and the unknown workspace was never listed.
    expect(vi.mocked(freshApi.fetchLibraryEntries)).not.toHaveBeenCalledWith(
      'ws-ghost',
      expect.anything(),
      expect.anything(),
    )
  })
})

describe('LibraryPanel — a link clicked before the workspace list loads waits for it (CA ruling 16 Dec 13:06Z, US-7) — part 2 (W-3c..W-3e)', () => {
  beforeEach(setupFreshGraphWorld)

  afterEach(() => {
    teardownFreshNavigate()
  })

  it('W-3c: Retry after a failed list runs the wait again; a known workspace then switches', async () => {
    renderFreshDockedLibrary()

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
    })
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })
    await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    // The next list request is held open, so the wait itself is visible.
    let resolveRetry: (list: Workspace[]) => void = () => {}
    vi.mocked(freshApi.fetchWorkspaces).mockImplementation(
      () => new Promise<Workspace[]>((resolve) => { resolveRetry = resolve }),
    )
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /retry/i }))
    })
    // The wait again: no switch while the retried request runs.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    await act(async () => {
      resolveRetry([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })
    // The normal rule: the known workspace becomes active.
    await waitFor(() => expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-2'))
  })

  it('W-3d: Retry after a failed list runs the wait again; an unknown workspace then shows the not-found sentence exactly once', async () => {
    const { container } = renderFreshDockedLibrary()

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })
    await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())

    vi.mocked(freshApi.fetchWorkspaces).mockResolvedValue([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /retry/i }))
    })

    const sentence = 'This link points to workspace ws-ghost, which does not exist.'
    await waitFor(() => expect(sentenceCount(container, sentence)).toBe(1))
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(screen.queryByTestId('library-workspaces-error')).toBeNull()
  })

  // ROW W-3e — added 16 Dec 2026, test author GLM (this round), closing the
  // CHECK delta 2's OPEN-2 (reviews-teamc-2082/check-delta2-grok-2082-2026-12-16.md
  // §7): W-3d passes even when the Retry re-wait is removed, because the
  // explorer names an unknown id by itself once the list loads. Ruling A
  // condition 2 (msg 1582820042809024646) says Retry runs the SAME WAIT; for
  // an unknown id this row therefore pins the re-wait itself: the retried
  // request is held open (W-3c's technique), NOTHING applies while it runs,
  // and when it resolves without the workspace the link's judgement re-runs —
  // the re-run re-opens the link's address, observable as a panelIntentRevision
  // bump (store/ui.ts::openPanel is its only writer). Without the re-wait the
  // dropped link never re-judges and the revision does not move, so this row
  // dies there; the sentence-once outcome alone cannot (the explorer shows it
  // either way — the W-3d limit this row exists to close).
  it('W-3e: after Retry the held link waits on the RETRIED request: nothing applies while it runs, then the judgement re-runs for the unknown id', async () => {
    // Files in two workspaces, so "no content of another workspace" is
    // observable while the retried request is held (ruling A condition 1).
    vi.mocked(freshApi.fetchLibraryEntries).mockImplementation(async (workspaceId: string) =>
      workspaceId === 'ws-1' ? [fileEntry('website-only.md')] : [fileEntry('marketing-only.md')],
    )
    const { container } = renderFreshDockedLibrary()
    // Positive control: the active workspace's file is listed before the click.
    await waitFor(() => expect(screen.getByText('website-only.md')).toBeInTheDocument())

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })
    // The list fails during the wait: the banner state (US-7 AS-6), as W-3d.
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })
    await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())

    // The RETRIED request is held open, so the re-wait itself is visible.
    let resolveRetry: (list: Workspace[]) => void = () => {}
    vi.mocked(freshApi.fetchWorkspaces).mockImplementation(
      () => new Promise<Workspace[]>((resolve) => { resolveRetry = resolve }),
    )
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /retry/i }))
    })
    const revisionBeforeResolution = freshUi.getState().panelIntentRevision

    // While the retried request runs, the held link applies nothing (the
    // ruling's held state): no switch, no sentence (the list is not loaded —
    // US-7 AS-6), no content of any workspace.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(sentenceCount(container, 'This link points to workspace ws-ghost, which does not exist.')).toBe(0)
    expect(container.textContent).not.toContain('website-only.md')
    expect(container.textContent).not.toContain('marketing-only.md')

    // The held request resolves WITHOUT the workspace: the normal rule.
    await act(async () => {
      resolveRetry([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })
    // The not-found sentence exactly once (US-7 AS-2), no switch (US-7 AS-1),
    // the list error gone.
    const sentence = 'This link points to workspace ws-ghost, which does not exist.'
    await waitFor(() => expect(sentenceCount(container, sentence)).toBe(1))
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(screen.queryByTestId('library-workspaces-error')).toBeNull()
    // …and the link's judgement RE-RAN on the retried request (ruling A
    // condition 2): the re-run re-opens the link's address and bumps the
    // panel intent. On a head without the re-wait the link is dropped at the
    // failure and the intent never moves — this is the line that dies there.
    expect(freshUi.getState().panelIntentRevision).toBeGreaterThan(revisionBeforeResolution)
  })
})

describe('LibraryPanel — a link clicked before the workspace list loads waits for it (CA ruling 16 Dec 13:06Z, US-7) — part 3 (W-4..W-6)', () => {
  beforeEach(setupFreshGraphWorld)

  afterEach(() => {
    teardownFreshNavigate()
  })

  // ROW W-4. Several clicks while the same request is pending: a ghost link,
  // then a known one. Oracle (ruling: last click wins): when the list
  // arrives ONLY the last click is applied — the known workspace is active
  // AND shown (crumb "Marketing"), the superseded ghost click produced no
  // not-found sentence and never even requested the ghost's listing
  // (FR-012: a link to a workspace the list does not contain never lists it).
  it('W-4: of two clicks during the wait only the last is applied: the known workspace becomes active, no not-found sentence from the first', async () => {
    const { container } = renderFreshDockedLibrary()

    // First click while the list is loading: a ghost id.
    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })
    // Second click, same still-pending request: a known id.
    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
    })
    // Mid-wait: NEITHER click may have applied yet.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    await act(async () => {
      resolveList([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })

    // Only the last click applied: ws-2 active…
    await waitFor(() => expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-2'))
    // …and shown: the Library's crumb names Marketing.
    expect(screen.getByTestId('library-crumb-workspace')).toHaveTextContent('Marketing')
    // The superseded ghost click applied nothing: no not-found sentence…
    expect(sentenceCount(container, 'This link points to workspace ws-ghost, which does not exist.')).toBe(0)
    // …and the ghost's listing was never requested.
    expect(vi.mocked(freshApi.fetchLibraryEntries)).not.toHaveBeenCalledWith(
      'ws-ghost',
      expect.anything(),
      expect.anything(),
    )
  })

  // ROW W-4b — the same "last click wins" rule with the clicks in the
  // REVERSED order (known first, ghost second). Added because mutant c (the
  // click counter removed) SURVIVED W-4: in the ghost→known order the
  // superseded click's judging is overwritten by the last click's within one
  // committed render, leaving no durable trace to assert. Reversed, the
  // superseded KNOWN click's workspace SWITCH is durable store state: on a
  // head without the counter the first click switches to ws-2 and stays
  // there; the ruling requires ws-1 still active with only the ghost's
  // not-found state shown (the general rule: ONLY the last click applies).
  it('W-4b: with the clicks reversed (known, then ghost) only the ghost is applied: no switch from the superseded known click', async () => {
    const { container } = renderFreshDockedLibrary()

    // First click while the list is loading: a KNOWN id.
    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
    })
    // Second click, same still-pending request: a ghost id.
    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
    })
    // Mid-wait: NEITHER click may have applied yet.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    await act(async () => {
      resolveList([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })

    // Only the last (ghost) click applied: the known click's switch never
    // happened — the active workspace is still ws-1…
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    // …the Library shows the ghost's not-found state, exactly once, with its
    // way back to the ACTIVE workspace's library (US-7 AS-2 / BS-28 — the
    // plain state replaces the listing, so orientation is asserted by the
    // way-back control, not by a workspace crumb)…
    const sentence = 'This link points to workspace ws-ghost, which does not exist.'
    await waitFor(() => expect(sentenceCount(container, sentence)).toBe(1))
    expect(screen.getByRole('button', { name: 'Open the Library of Website API' })).toBeInTheDocument()
    // …and the superseded known click's listing was never requested.
    expect(vi.mocked(freshApi.fetchLibraryEntries)).not.toHaveBeenCalledWith(
      'ws-2',
      expect.anything(),
      expect.anything(),
    )
  })

  // ROW W-5. The person leaves the page while the link waits (the panel
  // unmounts; the request is still running). Oracle (ruling row 4): nothing
  // is applied afterwards — no switch, no notice, no unhandled error, no
  // state-update warning. RED on the current head is a FINDING, not
  // something this test-author round fixes (R2): the lead sends the exact
  // line to the developer.
  it('W-5: leaving during the wait (panel unmounted) applies nothing afterwards: no switch, no notice', async () => {
    const { unmount } = renderFreshDockedLibrary()

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
    })
    // Mid-wait: nothing applied yet.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    // The person leaves: the panel unmounts while the request still runs.
    unmount()

    await act(async () => {
      resolveList([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })

    // Nothing may be applied afterwards: no switch…
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    // …and no notice.
    expect(freshUi.getState().toasts).toEqual([])
  })

  // ROW W-6. A leave decision (a discard dialog) becomes pending WHILE the
  // link waits. openLibraryAtNow re-checks the leave gate after the wait
  // (its first statement), so the waiting link must be dropped: no switch,
  // nothing opened. This row pins that re-check; it is green on a head that
  // re-checks the gate and dies on one that skips it.
  it('W-6: a leave decision taken during the wait drops the waiting link (the gate is re-checked after the wait)', async () => {
    const { container } = renderFreshDockedLibrary()

    await act(async () => {
      freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
    })
    // Mid-wait: the gate was clear at click time, so the link is waiting.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')

    // A discard decision becomes pending while the link waits.
    await act(async () => {
      freshUi.setState({ guardPending: true })
    })

    await act(async () => {
      resolveList([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
    })

    // The waiting link is dropped: no switch…
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    // …nothing was opened for it…
    expect(vi.mocked(freshApi.fetchLibraryEntries)).not.toHaveBeenCalledWith(
      'ws-2',
      expect.anything(),
      expect.anything(),
    )
    // …and no notice of any kind rendered.
    expect(sentenceCount(container, 'This link points to workspace ws-2, which does not exist.')).toBe(0)
  })
})

describe('LibraryPanel — a link clicked before the workspace list loads waits for it (CA ruling 16 Dec 13:06Z, US-7) — part 4 (W-7..W-8)', () => {
  beforeEach(setupFreshGraphWorld)

  afterEach(() => {
    teardownFreshNavigate()
  })

  // ROW W-7 — added 16 Dec 2026, test author GLM (this round). The list has
  // ALREADY failed before the click (retry:false, so no request is running
  // again — at click time there is no wait to join). Spec oracle US-7 AS-6:
  // "Given the workspace list could not load at all, When a link is clicked,
  // Then this is NOT shown as 'does not exist'; the list error state shows
  // instead", with ruling A's conditions (msg 1582820042809024646), relayed
  // for this already-failed case by this round's brief per the CA: the
  // Library opens with NO workspace selected — only the existing list-error
  // banner with Retry; no content or name of any other workspace, including
  // the link's; never the active workspace. EXPECTED RED on the current head
  // (25bec7c423): openLibraryAtNow's failed branch opens the ACTIVE
  // workspace's Library instead (the Opus fix report's open item 2, OPEN-2).
  // The red run is the finding; R2 — no product change on this lane.
  it('W-7: a link clicked when the list has already failed opens with no workspace: only the list error with Retry, never the active workspace', async () => {
    // Files in two workspaces, so any workspace listing would be visible.
    vi.mocked(freshApi.fetchLibraryEntries).mockImplementation(async (workspaceId: string) =>
      workspaceId === 'ws-1' ? [fileEntry('website-only.md')] : [fileEntry('marketing-only.md')],
    )
    const { container } = renderFreshDockedLibrary()
    // Positive control: the active workspace's file is listed before the failure.
    await waitFor(() => expect(screen.getByText('website-only.md')).toBeInTheDocument())

    // The list fails BEFORE the click. The suite's query client does not
    // retry, so no new list request starts: at click time nothing is in
    // flight and the link is judged immediately (no wait to join).
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })

    // No unhandled rejection may escape the click (the same listener shape
    // ChatScreen.history-r10-fill-rejection-logging uses; vitest's own run
    // summary is the second net).
    const unhandled: unknown[] = []
    const onUnhandled = (reason: unknown) => { unhandled.push(reason) }
    process.on('unhandledRejection', onUnhandled)
    try {
      await act(async () => {
        freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
      })

      // The list error state with Retry (US-7 AS-6; ruling A)…
      await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
      // …with NO workspace selected: never the active workspace's Library…
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      expect(container.textContent).not.toContain('website-only.md')
      // …never any other workspace's content or name, including the link's
      // (ruling A condition 1; the founder's one-workspace rule)…
      expect(container.textContent).not.toContain('marketing-only.md')
      expect(screen.queryByTestId('library-crumb-workspace')).toBeNull()
      expect(container.textContent).not.toContain('Website API')
      expect(container.textContent).not.toContain('Marketing')
      // …the link's unknown workspace never listed (FR-012) and never shown
      // as "does not exist" (US-7 AS-6: a failed list cannot judge)…
      expect(vi.mocked(freshApi.fetchLibraryEntries)).not.toHaveBeenCalledWith(
        'ws-ghost',
        expect.anything(),
        expect.anything(),
      )
      expect(sentenceCount(container, 'This link points to workspace ws-ghost, which does not exist.')).toBe(0)
      // …and no unhandled rejection escaped the click.
      expect(unhandled).toEqual([])
    } finally {
      process.off('unhandledRejection', onUnhandled)
    }
  })

  // ROW W-8 — added 16 Dec 2026, test author GLM. Closes the Opus fix
  // report's OPEN-1 (reviews-teamc-2082/fix-edge2-opus-2082-2026-12-16.md):
  // after the first click the Library shows the link's own unresolved
  // address, so a SECOND click on THE SAME link walks into the
  // shown-workspace exception with a FAILED lookup. Oracle (rulings, never
  // the code): the CA 20:08Z ruling (msg 1582851491767779439, "same as
  // ruling A") and ruling A (msg 1582820042809024646) — while the workspace
  // list is down NOTHING is switched blind; the shown address is not a
  // workspace the list ever confirmed, so the shown-workspace trust must not
  // apply to a failed lookup. Expected RED on the pre-fix head: the second
  // click switched the active workspace to ws-ghost (the blind-switch
  // mutant's `expected 'ws-ghost' to be 'ws-1'`, fix report §3 item 2,
  // log round3-09's shape) — mutant g survived all 15 rows before this one
  // because no row clicked the link again while the banner showed
  // (fix report §4, mutant g row).
  it('W-8: with the list already failed, clicking the same link again still switches nothing: the banner stays and the active workspace stays', async () => {
    // Files in two workspaces, so any workspace listing would be visible.
    vi.mocked(freshApi.fetchLibraryEntries).mockImplementation(async (workspaceId: string) =>
      workspaceId === 'ws-1' ? [fileEntry('website-only.md')] : [fileEntry('marketing-only.md')],
    )
    const { container } = renderFreshDockedLibrary()
    // Positive control: the active workspace's file is listed before the failure.
    await waitFor(() => expect(screen.getByText('website-only.md')).toBeInTheDocument())

    // The list fails BEFORE any click (retry:false, as W-7: at click time
    // nothing is in flight and the link is judged immediately, no wait).
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })

    // No unhandled rejection may escape either click (W-7's listener shape;
    // vitest's own run summary is the second net).
    const unhandled: unknown[] = []
    const onUnhandled = (reason: unknown) => { unhandled.push(reason) }
    process.on('unhandledRejection', onUnhandled)
    try {
      // First click: the Library opens on the link's address — banner only.
      await act(async () => {
        freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
      })
      await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      expect(container.textContent).not.toContain('website-only.md')
      expect(container.textContent).not.toContain('marketing-only.md')
      expect(screen.queryByTestId('library-crumb-workspace')).toBeNull()
      expect(container.textContent).not.toContain('Website API')
      expect(container.textContent).not.toContain('Marketing')
      expect(vi.mocked(freshApi.fetchLibraryEntries)).not.toHaveBeenCalledWith(
        'ws-ghost',
        expect.anything(),
        expect.anything(),
      )
      expect(sentenceCount(container, 'This link points to workspace ws-ghost, which does not exist.')).toBe(0)

      // THE SAME link clicked a second time, while the banner still shows:
      // the panel now shows the link's address, but that is not a workspace
      // the failed list ever confirmed — trusting it would switch blind.
      await act(async () => {
        freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
      })

      // The active workspace NEVER became the link's (no blind switch — the
      // assertion the blind-switch mutant dies on, checked first so its
      // failure message names the switch itself).
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      // The SAME end state again (US-7 AS-6; ruling A; the 20:08Z ruling):
      // the banner with Retry is still the only thing shown…
      expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
      // …no content or name of any workspace…
      expect(container.textContent).not.toContain('website-only.md')
      expect(container.textContent).not.toContain('marketing-only.md')
      expect(screen.queryByTestId('library-crumb-workspace')).toBeNull()
      expect(container.textContent).not.toContain('Website API')
      expect(container.textContent).not.toContain('Marketing')
      // …the ghost's listing is still never requested (FR-012)…
      expect(vi.mocked(freshApi.fetchLibraryEntries)).not.toHaveBeenCalledWith(
        'ws-ghost',
        expect.anything(),
        expect.anything(),
      )
      // …never judged "does not exist" (a failed list cannot judge)…
      expect(sentenceCount(container, 'This link points to workspace ws-ghost, which does not exist.')).toBe(0)
      // …and no unhandled rejection escaped either click.
      expect(unhandled).toEqual([])
    } finally {
      process.off('unhandledRejection', onUnhandled)
    }
  })
})

describe('LibraryPanel — a link clicked before the workspace list loads waits for it (CA ruling 16 Dec 13:06Z, US-7) — part 5 (W-9)', () => {
  beforeEach(setupFreshGraphWorld)

  afterEach(() => {
    teardownFreshNavigate()
  })

  // ROWS W-9 and W-9b — added 16 Dec 2026, test author GLM. Close CHECK
  // delta 3 OPEN-1 (reviews-teamc-2082/check-delta3-grok-2082-2026-12-16.md
  // §6/§7): the re-arm call at the END of openLibraryAtNow
  // (openLibraryAt.ts::holdForNextListRequest after the re-open) is what
  // records the SECOND click of a failed-list link — the first click's
  // registration (showListFailureFor's) is dropped by stillWanted once the
  // second click bumps latestLinkClick, so deleting only that trailing call
  // left all 16 rows green (check log
  // check-grok-delta3-16-mutant-line203-shown-failed-rewait-removed, exit 0)
  // and Retry after that second click had nothing left to wait on.
  // Oracles (rulings and spec, never the code's output):
  //   - ruling A (msg 1582819981731696701): Retry re-runs the wait, then the
  //     normal rule; while it runs only the banner shows — no workspace's
  //     content or name (founder 4 Dec: never an all-workspaces view);
  //   - CA 20:08Z (msg 1582851209914753037): the already-failed click obeys
  //     the same ruling A;
  //   - CA 21:53Z (msg 1582878291151552634): ONE rule for every link —
  //     "Retry switches once the list answers", so a KNOWN id switches when
  //     the retried request resolves (W-9);
  //   - US-7 AS-1/AS-2/AS-6 (spec lines 184/185/189): no switch; the
  //     not-found sentence exactly once; a failed/unloaded list is never
  //     "does not exist" (W-9b);
  //   - CA 21:16Z (msg 1582868884711800843): for the unknown id the screen
  //     is the same with or without the re-wait, so the counter
  //     (panelIntentRevision, W-3e's technique) is what must die on the
  //     re-arm's removal — the held-state assertions pin ruling A's
  //     user-facing half and pass under that mutant, by the ruling's own
  //     split. The second click also opens the link's address again, which
  //     store/ui.ts::openPanel makes observable as a panelIntentRevision
  //     bump on every open (delta 3 §6: W-8 never read it).
  it('W-9: with the list already failed, the SECOND click of the same link re-arms the wait: when the held Retry request resolves, the known workspace switches', async () => {
    // Files in two workspaces, so any workspace listing would be visible
    // (ruling A condition 1: while the hold lasts, no workspace's content).
    vi.mocked(freshApi.fetchLibraryEntries).mockImplementation(async (workspaceId: string) =>
      workspaceId === 'ws-1' ? [fileEntry('website-only.md')] : [fileEntry('marketing-only.md')],
    )
    const { container } = renderFreshDockedLibrary()
    // Positive control: the active workspace's file is listed before the failure.
    await waitFor(() => expect(screen.getByText('website-only.md')).toBeInTheDocument())

    // The list fails BEFORE any click (retry:false, as W-7/W-8: at click
    // time nothing is in flight and the link is judged immediately).
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })

    // No unhandled rejection may escape the clicks, the Retry press or the
    // resolve (W-7/W-8's listener shape; vitest's own run summary is the
    // second net).
    const unhandled: unknown[] = []
    const onUnhandled = (reason: unknown) => { unhandled.push(reason) }
    process.on('unhandledRejection', onUnhandled)
    try {
      // First click on the KNOWN id's link: the Library opens on the link's
      // address — banner only (W-8's first-click end state).
      await act(async () => {
        freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
      })
      await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())
      const revisionAfterFirstClick = freshUi.getState().panelIntentRevision

      // THE SAME link clicked a second time, while the banner still shows.
      await act(async () => {
        freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
      })
      // The click still switches nothing (W-8's rule)…
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      // …it opens the link's address again: the panel intent moves
      // (store/ui.ts::openPanel bumps on every open). A second click that
      // did not re-open would leave it unmoved (delta 3 §6's second gap)…
      expect(freshUi.getState().panelIntentRevision).toBeGreaterThan(revisionAfterFirstClick)
      // …and the banner state is W-8's end state again: the error with Retry
      // still the only thing shown, no sentence, no content or name of
      // either workspace (no new list request has started yet).
      expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
      expect(sentenceCount(container, 'This link points to workspace ws-2, which does not exist.')).toBe(0)
      expect(container.textContent).not.toContain('website-only.md')
      expect(container.textContent).not.toContain('marketing-only.md')
      expect(screen.queryByTestId('library-crumb-workspace')).toBeNull()
      expect(container.textContent).not.toContain('Website API')
      expect(container.textContent).not.toContain('Marketing')

      // The RETRIED request is held open, so the re-armed wait is visible.
      let resolveRetry: ((list: Workspace[]) => void) | undefined
      vi.mocked(freshApi.fetchWorkspaces).mockImplementation(
        () => new Promise<Workspace[]>((resolve) => { resolveRetry = resolve }),
      )
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: /retry/i }))
      })
      // The Retry press really started the request this row holds (its
      // resolve is what the re-armed wait must be waiting on).
      expect(resolveRetry).toBeDefined()

      // While the retried request runs, the re-armed link applies nothing
      // (ruling A's held conditions, W-3e's sanctioned hold set): no switch,
      // no not-found sentence (US-7 AS-6 — the list is not loaded while it
      // retries), no content or name of either workspace. The list's own
      // mid-retry loading state is US-6 AS-4 territory (already pinned by
      // LibraryPanel.resolution.test.tsx); this row pins only what the HOLD
      // must keep off the screen.
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      expect(sentenceCount(container, 'This link points to workspace ws-2, which does not exist.')).toBe(0)
      expect(container.textContent).not.toContain('website-only.md')
      expect(container.textContent).not.toContain('marketing-only.md')
      expect(screen.queryByTestId('library-crumb-workspace')).toBeNull()
      expect(container.textContent).not.toContain('Website API')
      expect(container.textContent).not.toContain('Marketing')

      // The held request resolves WITH ws-2 in the list: the normal rule —
      // the known id switches (CA 21:53Z: "Retry switches once the list
      // answers"). THE RE-ARM'S KILLER: on a head without the second-click
      // re-arm, the second click registered nothing, the resolution applies
      // nothing and ws-1 stays active — this is where that mutant dies.
      await act(async () => {
        if (!resolveRetry) throw new Error('the retried workspace-list request never started')
        resolveRetry([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
      })
      await waitFor(() => expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-2'))
      // …and the Library shows it: the crumb names the switched workspace.
      await waitFor(() => expect(screen.getByTestId('library-crumb-workspace')).toHaveTextContent('Marketing'))
      // A known id is never shown as "does not exist" (US-7 AS-2's negative).
      expect(sentenceCount(container, 'This link points to workspace ws-2, which does not exist.')).toBe(0)
      // No unhandled rejection escaped any step.
      expect(unhandled).toEqual([])
    } finally {
      process.off('unhandledRejection', onUnhandled)
    }
  })
})

describe('LibraryPanel — a link clicked before the workspace list loads waits for it (CA ruling 16 Dec 13:06Z, US-7) — part 6 (W-9b..W-10)', () => {
  beforeEach(setupFreshGraphWorld)

  afterEach(() => {
    teardownFreshNavigate()
  })

  // W-9b: its oracle block ("ROWS W-9 and W-9b") sits above W-9 in part 5,
  // the part boundary split the pair's comment from this row — structure
  // only, no test text changed.
  it('W-9b: the same re-arm for an unknown id: the held Retry request resolving without it shows the not-found sentence exactly once and re-runs the judgement', async () => {
    // Files in two workspaces, so any workspace listing would be visible
    // (ruling A condition 1), as W-9.
    vi.mocked(freshApi.fetchLibraryEntries).mockImplementation(async (workspaceId: string) =>
      workspaceId === 'ws-1' ? [fileEntry('website-only.md')] : [fileEntry('marketing-only.md')],
    )
    const { container } = renderFreshDockedLibrary()
    // Positive control: the active workspace's file is listed before the failure.
    await waitFor(() => expect(screen.getByText('website-only.md')).toBeInTheDocument())

    // The list fails BEFORE any click (retry:false, as W-7/W-8).
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })

    const unhandled: unknown[] = []
    const onUnhandled = (reason: unknown) => { unhandled.push(reason) }
    process.on('unhandledRejection', onUnhandled)
    try {
      // First click on the UNKNOWN id's link: banner only (W-8's first click).
      await act(async () => {
        freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
      })
      await waitFor(() => expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument())
      const revisionAfterFirstClick = freshUi.getState().panelIntentRevision

      // THE SAME link clicked a second time: switches nothing, opens the
      // address again (the intent bump observable, as W-9), and the banner
      // state is W-8's end state again — no sentence, no content or name.
      await act(async () => {
        freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'x.md' })
      })
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      expect(freshUi.getState().panelIntentRevision).toBeGreaterThan(revisionAfterFirstClick)
      expect(screen.getByTestId('library-workspaces-error')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
      expect(sentenceCount(container, 'This link points to workspace ws-ghost, which does not exist.')).toBe(0)
      expect(container.textContent).not.toContain('website-only.md')
      expect(container.textContent).not.toContain('marketing-only.md')
      expect(screen.queryByTestId('library-crumb-workspace')).toBeNull()
      expect(container.textContent).not.toContain('Website API')
      expect(container.textContent).not.toContain('Marketing')

      // The RETRIED request is held open (W-3c/W-3e's technique).
      let resolveRetry: ((list: Workspace[]) => void) | undefined
      vi.mocked(freshApi.fetchWorkspaces).mockImplementation(
        () => new Promise<Workspace[]>((resolve) => { resolveRetry = resolve }),
      )
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: /retry/i }))
      })
      // The Retry press really started the request this row holds.
      expect(resolveRetry).toBeDefined()

      // While held, the re-armed link applies nothing (ruling A's held
      // conditions, W-3e's sanctioned hold set): no switch, no sentence, no
      // content or name of either workspace. The list's own mid-retry
      // loading state is US-6 AS-4 territory (already pinned by
      // LibraryPanel.resolution.test.tsx); this row pins only what the HOLD
      // must keep off the screen.
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      expect(sentenceCount(container, 'This link points to workspace ws-ghost, which does not exist.')).toBe(0)
      expect(container.textContent).not.toContain('website-only.md')
      expect(container.textContent).not.toContain('marketing-only.md')
      expect(screen.queryByTestId('library-crumb-workspace')).toBeNull()
      expect(container.textContent).not.toContain('Website API')
      expect(container.textContent).not.toContain('Marketing')
      const revisionBeforeResolution = freshUi.getState().panelIntentRevision

      // The held request resolves WITHOUT the ghost: the normal rule
      // (US-7 AS-2) — the not-found sentence exactly once…
      await act(async () => {
        if (!resolveRetry) throw new Error('the retried workspace-list request never started')
        resolveRetry([wsRow('ws-1', 'Website API'), wsRow('ws-2', 'Marketing')])
      })
      const sentence = 'This link points to workspace ws-ghost, which does not exist.'
      await waitFor(() => expect(sentenceCount(container, sentence)).toBe(1))
      // …no switch (US-7 AS-1), the list error gone…
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      expect(screen.queryByTestId('library-workspaces-error')).toBeNull()
      // …and the judgement RE-RAN on the retried request (ruling A condition
      // 2): the re-run re-opens the link's address and the intent moves.
      // For the unknown id the sentence alone cannot prove the re-arm (the
      // explorer names the id by itself once the list loads — the W-3d
      // limit), so per CA 21:16Z the counter is what dies on the re-arm's
      // removal: without the second-click re-arm the link was dropped at the
      // second click, nothing re-opened it, and the intent never moves.
      expect(freshUi.getState().panelIntentRevision).toBeGreaterThan(revisionBeforeResolution)
      // No unhandled rejection escaped any step.
      expect(unhandled).toEqual([])
    } finally {
      process.off('unhandledRejection', onUnhandled)
    }
  })

  // ROW W-10 — added 17 Dec 2026, test author GLM. Closes CHECK delta 4
  // OPEN-1 (reviews-teamc-2082/check-delta4-grok-2082-2026-12-17.md §7/§11):
  // no library row read the exact sentence the failed-list docs bullet
  // promises, so rewording the product message left W-7/W-8/W-9 green (they
  // assert only the error node's test id and a Retry button). Oracle: the
  // docs bullet itself (docs/library.md, "When the workspace list cannot
  // load.") — the Library "opens showing **Could not load workspaces.** with
  // **Retry** … and it shows no workspace's files", "not a message that the
  // workspace does not exist". Setup is W-8's (the list fails before any
  // click; retry:false, so the click is judged immediately), on W-9's
  // known-id link (ws-2) — the first click a person makes on a link whose
  // workspace cannot be checked. The node this row reads is the real product
  // path (LibraryExplorer.tsx failed-list branch, `workspaceList.status ===
  // 'error'`); the same words also sit in the test-only `allowWorkspaceRoot`
  // branch, which this row never renders and never touches.
  it('W-10: with the list already failed, the Library says exactly what the docs promise: "Could not load workspaces." with Retry, and the known link switches nothing', async () => {
    // Files in two workspaces, so any workspace listing would be visible
    // (the docs bullet: it "shows no workspace's files"), as W-8.
    vi.mocked(freshApi.fetchLibraryEntries).mockImplementation(async (workspaceId: string) =>
      workspaceId === 'ws-1' ? [fileEntry('website-only.md')] : [fileEntry('marketing-only.md')],
    )
    const { container } = renderFreshDockedLibrary()
    // Positive control: the active workspace's file is listed before the failure.
    await waitFor(() => expect(screen.getByText('website-only.md')).toBeInTheDocument())

    // The list fails BEFORE any click (retry:false, as W-7/W-8/W-9).
    await act(async () => {
      rejectList(new Error('workspace list request failed'))
    })

    const unhandled: unknown[] = []
    const onUnhandled = (reason: unknown) => { unhandled.push(reason) }
    process.on('unhandledRejection', onUnhandled)
    try {
      // The link to the KNOWN other workspace (ws-2) is clicked once: its
      // workspace cannot be checked against the failed list, so the Library
      // opens with the list error and no files (docs bullet).
      await act(async () => {
        freshOpenLibraryAt({ workspaceId: 'ws-2', path: 'notes/plan.md' })
      })
      const errorNode = await waitFor(() => screen.getByTestId('library-workspaces-error'))

      // THE DOCS PROMISE (delta 4 OPEN-1): the error node says exactly
      // "Could not load workspaces." — the sentence the bullet quotes,
      // exactly once, no other wording in its place. This is the assertion
      // the message-wording mutant dies on.
      expect(errorNode).toHaveTextContent('Could not load workspaces.')
      expect(sentenceCount(container, 'Could not load workspaces.')).toBe(1)
      // …with a button named Retry inside that same error node (the bullet's
      // "with **Retry**")…
      expect(within(errorNode).getByRole('button', { name: /retry/i })).toBeInTheDocument()
      // …never the not-found sentence (the bullet: "not a message that the
      // workspace does not exist" — a failed list cannot judge existence)…
      expect(sentenceCount(container, 'This link points to workspace ws-2, which does not exist.')).toBe(0)
      // …the active workspace stays (US-7 AS-1 / ruling A: a failed list
      // switches nothing)…
      expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
      // …and no workspace's files: neither ws-2's (the link's) nor ws-1's
      // (the active one's).
      expect(container.textContent).not.toContain('marketing-only.md')
      expect(container.textContent).not.toContain('website-only.md')
      // No unhandled rejection escaped the click.
      expect(unhandled).toEqual([])
    } finally {
      process.off('unhandledRejection', onUnhandled)
    }
  })
})
