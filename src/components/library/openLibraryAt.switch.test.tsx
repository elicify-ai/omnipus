// RED pack for epic #2082 — US-4, a link to another workspace's file
// switches workspace and chat (BS-13..BS-18, FR-006..FR-008, FR-019).
//
// Unit boundary: REAL openLibraryAt → REAL panel/workspaces/session/ui
// stores → REAL leave gate and unsaved guard. Edges only: the router (a
// registered navigate stand-in — src/lib/appNavigate.ts is how non-component
// code navigates to a workspace chat route) and the network (mocked api).
// Every expected value below comes from the #2082 spec, never from the
// implementation: the switch path is the SIDEBAR path (C2 recommendation in
// force: setActiveWorkspaceId + navigate to /workspaces/<id>/chat — the
// remembered chat), so the assertions are on the store, the navigation
// target and the panel context, not on any new mechanism.
//
// RED today: openLibraryAt opens the docked Library for the link's
// workspace but switches NOTHING — no activeWorkspaceId move, no chat
// navigation, no rollback-with-toast on a failed attach. Each test anchors
// on the switch where today's code cannot satisfy the scenario at all
// (T-I-16/17/21) or pins unchanged behaviour that must SURVIVE the switch
// (T-I-18/19).
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, within, waitFor } from '@testing-library/react'
import { act } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { LibraryEntry, Workspace } from '@/lib/api'
import type { KnowledgeBaseInfo } from '@/lib/api/generated/openapi-types'
import { openLibraryAt } from './openLibraryAt'
import { LibraryExplorer } from './LibraryExplorer'
import {
  setLibraryEditorDirty,
  isLibraryEditorDirty,
  getDiscardConfirmDialogOpen,
  resolveDiscardConfirmDialog,
} from './preview/unsavedGuard'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useSessionStore } from '@/store/session'
import { registerAppNavigate, type AppNavigate } from '@/lib/appNavigate'
import { resolveWorkspaceSwitch } from '@/components/panel-shell/workspaceSwitch'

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
  fetchLibraryContent,
  fetchKnowledgeBaseInfo,
  fetchKnowledgeOutline,
  fetchKnowledgeGraph,
  searchVault,
  searchFiles,
} from '@/lib/api'
// Importing the chat store binds the draft state to it (page-lifetime
// drafts); the switch's session side and the draft tests both need it.
import '@/store/chat'

const X = { id: 'ws-X', name: 'Alpha' }
const Y = { id: 'ws-Y', name: 'Beta' }

const LINK_TARGET = { workspaceId: 'ws-Y', path: 'notes/plan.md' }

let navigateSpy: ReturnType<typeof vi.fn>
let unregisterNavigate: () => void = () => {}

function wsRow(w: { id: string; name: string }, over: Partial<Workspace> = {}): Workspace {
  return { id: w.id, name: w.name, is_default: false, ...over } as Workspace
}

/** The two workspaces both lists must know, and the known chat of X. */
function primeWorld() {
  vi.mocked(fetchWorkspaces).mockResolvedValue([wsRow(X), wsRow(Y)])
  vi.mocked(fetchLibraryWorkspaces).mockResolvedValue([
    { id: X.id, name: X.name, entry_count: 1 },
    { id: Y.id, name: Y.name, entry_count: 0 },
  ])
}

function entry(over: Partial<LibraryEntry> = {}): LibraryEntry {
  return {
    name: 'a.md',
    path: 'a.md',
    is_dir: false,
    is_hidden: false,
    size: 3,
    modified_at: '2026-12-16T00:00:00Z',
    mime: 'text/markdown',
    is_text_editable: true,
    ...over,
  }
}

function primeKnowledgeSilence() {
  vi.mocked(fetchKnowledgeBaseInfo).mockResolvedValue({
    workspace_id: 'ws-X',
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

beforeEach(() => {
  vi.clearAllMocks()
  primeWorld()
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-X' })
    useSessionStore.getState().setActiveSession('chat-x', 'mia')
  })
  setLibraryEditorDirty(false)
  navigateSpy = vi.fn()
  unregisterNavigate = registerAppNavigate(navigateSpy as unknown as AppNavigate)
})

afterEach(() => {
  unregisterNavigate()
  unregisterNavigate = () => {}
  setLibraryEditorDirty(false)
  // Settle a discard dialog a failing test may have left pending.
  if (getDiscardConfirmDialogOpen()) resolveDiscardConfirmDialog(true)
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    useSessionStore.getState().setActiveSession(null)
  })
})

describe('openLibraryAt — a link to another workspace switches workspace and chat (US-4)', () => {
  // BS-13 / US-4 AS-1 / FR-006 — the CA's first red test. RED today: the
  // workspace does not move and no chat navigation happens (the panel opens
  // for Y, but the person is still in X with X's chat). "The chat shown is a
  // chat of ws-Y" is the route's remembered-chat resolution — pinned
  // end-to-end by tests/e2e/library-active-workspace.spec.ts, not here.
  //
  // Re-aimed per the CA single link rule (Discord 1583016777850290288,
  // 17 Dec 07:04Z, Q-a yes): the EXPECTED OUTCOME IS UNCHANGED — Y active,
  // Y chat route, Y Library with the file's path. What changed is the reach:
  // with no full list loaded the link now starts the status=all request and
  // waits before it is judged (the sidebar's cached active list is not
  // verification). primeWorld's mocked fetchWorkspaces response ([X, Y]) is
  // that list; Y is known in it, so the same switch happens once it resolves.
  // The wait-form assertion passes on the clean head (judged now: already
  // switched when polled) and on the patched tree (waits, then switches).
  it('link to workspace Y while X is active ends with Y active, Y chat route, Y Library with path', async () => {
    openLibraryAt(LINK_TARGET)

    await vi.waitFor(() => expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-Y'))
    // The chat side goes through THE SIDEBAR PATH (setter + navigate to the
    // workspace's chat route — the remembered chat), never a second
    // mechanism.
    expect(navigateSpy).toHaveBeenCalledWith(
      expect.objectContaining({ workspaceId: 'ws-Y' }),
    )
    expect(useUiStore.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'ws-Y', path: 'notes/plan.md' },
    })
  })

  // BS-14 / US-4 AS-1 risk R-1: the panel keeps the file path through the
  // SP-29 follow. The switch must leave a Y panel in place (so the follow
  // sees a panel NOT opened in the previous workspace) and the follow
  // decision for such a panel is 'stay' — nothing wipes the path.
  it('the panel keeps the file path after the SP-29 follow', async () => {
    openLibraryAt(LINK_TARGET)

    // The end state waits (the same form as the row above): with no full list
    // loaded the link starts the status=all request and the switch lands once
    // it resolves. The old synchronous assert only passed when an earlier row
    // had already left the list outcome loaded (module state in
    // useLibraryWorkspaceResolution), so this row was a false red alone.
    await vi.waitFor(() => expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-Y'))
    // The panel opened for Y carries the file path…
    expect(useUiStore.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'ws-Y', path: 'notes/plan.md' },
    })
    // …and the route's SP-29 follow (WorkspaceTabContainer's decision for a
    // panel not opened in the previous workspace) is STAY — the real
    // decision function the container runs, the real library policy
    // (switchFollows 'when-scoped'), so the Y panel is never re-opened with
    // its path wiped to the workspace root.
    expect(await resolveWorkspaceSwitch({
      panelId: 'library',
      openedWorkspaceId: undefined,
      nextWorkspaceId: 'ws-Y',
    })).toEqual({ action: 'stay' })
  })

  // BS-15 / US-4 AS-2 / FR-007: a link INSIDE the active workspace switches
  // nothing — the file opens as today. Regression guard: green by design
  // today, and it must stay green once the switch exists.
  it('same-workspace link does not switch or navigate', () => {
    const setSpy = vi.fn()
    const originalSetter = useWorkspacesStore.getState().setActiveWorkspaceId
    act(() => useWorkspacesStore.setState({ setActiveWorkspaceId: setSpy }))
    try {
      openLibraryAt({ workspaceId: 'ws-X', path: 'notes/plan.md' })

      expect(setSpy).not.toHaveBeenCalled()
      expect(navigateSpy).not.toHaveBeenCalled()
      expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-X')
      expect(useUiStore.getState().activePanel).toEqual({
        id: 'library',
        context: { workspaceId: 'ws-X', path: 'notes/plan.md' },
      })
    } finally {
      act(() => useWorkspacesStore.setState({ setActiveWorkspaceId: originalSetter }))
    }
  })

  // BS-16 / US-4 AS-3 / FR-008: a cancelled leave gate switches NOTHING —
  // the dialog host is the real docked LibraryExplorer (the same explorer
  // the guard's dialog lives in). Green by design today; it guards the
  // ORDER the switch must keep (gate first, switch only on Discard).
  it('cancelled discard switches nothing', async () => {
    vi.mocked(fetchLibraryEntries).mockResolvedValue([
      entry({ name: 'a.md', path: 'a.md' }),
      entry({ name: 'b.md', path: 'b.md' }),
    ])
    vi.mocked(fetchLibraryContent).mockResolvedValue({
      path: 'a.md',
      content: '# A\n',
      size: 4,
      is_text: true,
      too_large: false,
    })
    primeKnowledgeSilence()

    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <LibraryExplorer initialWorkspaceId="ws-X" onClose={vi.fn()} onPopOut={vi.fn()} />
      </QueryClientProvider>,
    )
    // The docked Library IS the outgoing panel.
    act(() => {
      useUiStore.getState().openPanel('library', { workspaceId: 'ws-X' })
    })

    // Make the open Library dirty (a real editor mount, then the guard flag).
    fireEvent.click(await screen.findByTestId('library-row-a.md'))
    await screen.findByTestId('library-preview-mode-view')
    act(() => setLibraryEditorDirty(true))
    expect(isLibraryEditorDirty()).toBe(true)

    openLibraryAt(LINK_TARGET)

    // The gate asks first.
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('Discard unsaved changes?')
    fireEvent.click(within(dialog).getByText('Cancel'))

    // Cancelled: the workspace, the chat and the panel are all unchanged.
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-X')
    expect(useSessionStore.getState().activeSessionId).toBe('chat-x')
    expect(useUiStore.getState().activePanel?.context).toEqual({ workspaceId: 'ws-X' })
    expect(navigateSpy).not.toHaveBeenCalled()
    expect(isLibraryEditorDirty()).toBe(true)
  })

  // BS-18 / US-4 AS-5 / FR-019 — re-aimed 16 Dec 2026 to PARITY (CA ruling,
  // Discord 1582721201858551851, 16 Dec 11:33Z). C2 is settled as the
  // Sidebar pattern: setter plus navigate (Sidebar.tsx:595-596), NO chat
  // attach inside the switch and NO rollback in this epic. Under a lost
  // connection the link switch therefore must give what a sidebar pick of Y
  // gives under the same failure. The sidebar pick itself runs no attach
  // and shows no notice: the workspace becomes Y, the router is told to
  // open Y's chat route, and nothing else happens (the chat route owns its
  // own attach and its own failure handling). Socket down: no connection is
  // bound in this harness, so any attach of Y's chat could not be sent.
  // What happens on the chat route's attach under a lost connection is the
  // route's behaviour, not specified for the sidebar pick either: OPEN /
  // follow-on, not invented here.
  it('under a lost connection the link switch ends where a sidebar pick of Y ends (parity, no rollback)', async () => {
    openLibraryAt(LINK_TARGET)

    // Same end-state wait as the rows above (see the SP-29 row's note): the
    // switch lands once the link's list request resolves, so the assert waits
    // instead of depending on an earlier row's loaded list.
    await vi.waitFor(() => expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-Y'))
    // Same navigation as the sidebar pick: the workspace's chat route.
    expect(navigateSpy).toHaveBeenCalledTimes(1)
    expect(navigateSpy).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: 'ws-Y' }))
    // Same notice as the sidebar pick: none. No "Connection lost" toast, and
    // (the draft is empty) no other notice either.
    expect(useUiStore.getState().toasts).toHaveLength(0)
  })
})

// ===========================================================================
// Added 17 Dec 2026, test author GLM — the SINGLE LINK RULE (CA ruling,
// Discord message 1583016777850290288, 17 Dec 07:04Z, Q-c): with no FULL
// workspace list loaded, a workspace link STARTS the existing list request
// (or joins one that is running) and WAITS. The sidebar's cached
// active-workspaces list does NOT count as verification. The old rule —
// "no request running: judge the link now" — is withdrawn: judging now
// trusted a workspace that does not exist and switched to it, against FR-012
// (T-E-04's real-browser trace: the route became #/workspaces/ws-ghost/chat).
// Outcomes are unchanged: known → switch; missing → the sentence; failed →
// the list error with Retry.
//
// Row: "BS-28 with no Library open and only the active workspace cached".
// Oracles, spec-derived (never the code): FR-012 / US-7 AS-1 / BS-28 of
// docs/internal/specs/2082-library-active-workspace-only.md — a link to a
// workspace that does not exist must not switch anything and the Library
// must name the id (the sentence exactly "This link points to workspace
// ws-ghost, which does not exist.", LibraryExplorer's unknown state); plus
// the CA rule above — while the list request is pending NOTHING happens (no
// switch, no navigation, nothing opened: "no ws-ghost anywhere"), and the
// link itself starts the status=all request.
//
// FILE PLACEMENT (reported, per the dispatch brief): THIS file, not
// LibraryPanel.unknownWorkspace.test.tsx — that file's harness MOUNTS the
// docked Library before the click, and a mounted Library starts the
// workspace-list request itself, which is exactly the state this row must
// exclude (the Library is closed; only the sidebar's cached active list
// exists). This file's unit boundary — real openLibraryAt, real stores, a
// registered navigate stand-in, mocked network — is the closed-Library
// surface.
//
// HARNESS NOTE: fresh module graph per row (vi.resetModules + dynamic
// imports), the same pattern as the wait-rule rows in
// LibraryPanel.unknownWorkspace.test.tsx: useLibraryWorkspaceResolution
// keeps the latest list outcome in its module-level `lastOutcome`, and any
// earlier row that mounted a Library surface has already set it — a stale
// loaded list would let lookupLinkWorkspace answer 'missing' with no fetch
// at all, the premise "no full list loaded" would be false, and the row
// would pass for the wrong reason. The fresh graph also gives an empty app
// query client, so the seeded active list below is the ONLY cache — the
// exact premise. The sentence is rendered by the REAL LibraryPanel/explorer
// reading the SAME app query client the link's list request wrote, so one
// request feeds the whole path (the app has exactly one client, src/main.tsx).
// ===========================================================================
describe('openLibraryAt — BS-28 with no Library open and only the active workspace cached (CA single link rule, 17 Dec 07:04Z)', () => {
  let freshApi: typeof import('@/lib/api')
  let freshOpenLibraryAt: typeof openLibraryAt
  let FreshLibraryPanel: typeof import('./LibraryPanel')['LibraryPanel']
  let freshUi: typeof useUiStore
  let freshWorkspaces: typeof useWorkspacesStore
  let freshAppNavigate: typeof import('@/lib/appNavigate')
  let freshAppQueryClient: typeof import('@/lib/queryClient')['queryClient']
  let unregisterFreshNavigate: () => void = () => {}
  let navigateSpy: ReturnType<typeof vi.fn>
  let resolveList: (list: Workspace[]) => void = () => {}
  let pendingList: Promise<Workspace[]> = Promise.resolve([])

  /** The file's knowledge silences, re-applied on the fresh api module. */
  function silenceFreshKnowledge() {
    vi.mocked(freshApi.fetchKnowledgeBaseInfo).mockResolvedValue({
      workspace_id: 'ws-1',
      root_path: 'notes',
      is_knowledge_base: false,
      marker: 'none',
      collection_id: 'kb_1',
    } as KnowledgeBaseInfo)
    vi.mocked(freshApi.fetchKnowledgeOutline).mockResolvedValue({ path: 'notes/x.md', is_knowledge_base: false, headings: [] })
    vi.mocked(freshApi.fetchKnowledgeGraph).mockResolvedValue({
      collection_id: 'kb_1',
      kind: 'backlinks',
      nodes: [],
      edges: [],
      skipped: [],
      truncated: false,
    })
    vi.mocked(freshApi.searchVault).mockResolvedValue({ collection_id: 'kb_1', complete: true, notes: [], records: [], views: [] })
    vi.mocked(freshApi.searchFiles).mockResolvedValue({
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

  beforeEach(async () => {
    vi.resetModules()
    freshApi = await import('@/lib/api')
    freshUi = (await import('@/store/ui')).useUiStore
    freshWorkspaces = (await import('@/store/workspacesStore')).useWorkspacesStore
    freshOpenLibraryAt = (await import('./openLibraryAt')).openLibraryAt
    FreshLibraryPanel = (await import('./LibraryPanel')).LibraryPanel
    freshAppNavigate = await import('@/lib/appNavigate')
    freshAppQueryClient = (await import('@/lib/queryClient')).queryClient

    // The full list request is deferred under the row's control: it resolves
    // WITHOUT ws-ghost only when the row releases it (BS-28's premise: "a
    // list without ws-ghost", and the CA rule's "waits").
    pendingList = new Promise<Workspace[]>((resolve) => {
      resolveList = resolve
    })
    vi.mocked(freshApi.fetchWorkspaces).mockImplementation(() => pendingList)
    // Silence (not oracles): the explorer's names/destination list, entries
    // and knowledge reads — the unknown state must render from the workspace
    // LIST alone.
    vi.mocked(freshApi.fetchLibraryWorkspaces).mockResolvedValue([])
    vi.mocked(freshApi.fetchLibraryEntries).mockResolvedValue([])
    silenceFreshKnowledge()

    // GIVEN (the premise): the sidebar's cached ACTIVE list is the only cache
    // — ws-1 is in it, ws-ghost is in no cache, no full list is loaded.
    freshAppQueryClient.setQueryData(freshApi.workspacesQueryKeys.list({ status: 'active' }), [
      wsRow({ id: 'ws-1', name: 'Website API' }),
    ])

    navigateSpy = vi.fn()
    unregisterFreshNavigate = freshAppNavigate.registerAppNavigate(navigateSpy as unknown as AppNavigate)
    act(() => {
      freshUi.setState({ activePanel: null, toasts: [], guardPending: false })
      freshWorkspaces.setState({ activeWorkspaceId: 'ws-1' })
    })
  })

  afterEach(() => {
    unregisterFreshNavigate()
    unregisterFreshNavigate = () => {}
  })

  it('link to ws-ghost with the Library closed: starts the list request, waits, then the sentence names the id — no switch', async () => {
    // GIVEN: the Library is closed (the premise the real browser had).
    expect(freshUi.getState().activePanel).toBeNull()

    // WHEN the link is opened.
    freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'notes/x.md' })

    // THEN the single rule's WAIT: nothing switched. RED anchor on the
    // withdrawn rule — it judged the link now, trusted ws-ghost and
    // switched, so this assertion dies with activeWorkspaceId already
    // 'ws-ghost' (the switch to ws-ghost, named expected vs actual).
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(navigateSpy).not.toHaveBeenCalled()
    expect(freshUi.getState().activePanel).toBeNull()
    // …and the link STARTED the full list request itself (join-or-start; the
    // sidebar's cached active list is not verification, so judging without
    // the request is the defect).
    expect(freshApi.fetchWorkspaces).toHaveBeenCalledTimes(1)
    expect(freshApi.fetchWorkspaces).toHaveBeenCalledWith(expect.objectContaining({ status: 'all' }))

    // The list resolves WITHOUT ws-ghost.
    await act(async () => {
      resolveList([wsRow({ id: 'ws-1', name: 'Website API' })])
    })

    // STILL no switch (US-7 AS-1), and the Library opened on the link's own
    // address — the state under which the unknown-workspace sentence shows.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(navigateSpy).not.toHaveBeenCalled()
    await vi.waitFor(() =>
      expect(freshUi.getState().activePanel).toEqual({
        id: 'library',
        context: { workspaceId: 'ws-ghost', path: 'notes/x.md' },
      }),
    )

    // The sentence (US-7 AS-2), rendered by the REAL explorer from the SAME
    // cached list the link's request wrote — one request, no second fetch.
    const { container } = render(
      <QueryClientProvider client={freshAppQueryClient}>
        <FreshLibraryPanel />
      </QueryClientProvider>,
    )
    await waitFor(() =>
      expect(container).toHaveTextContent('This link points to workspace ws-ghost, which does not exist.'),
    )
    // No switch, before or after the judgement (FR-012); still one request.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(navigateSpy).not.toHaveBeenCalled()
    expect(freshApi.fetchWorkspaces).toHaveBeenCalledTimes(1)
  })

  // Row 2 of the CA single rule (17 Dec 07:04Z; Grok delta-7 check OPEN item
  // 2): the list request the link STARTED FAILS while the Library is closed.
  // Oracles, spec-derived (never the code): the CA rule's failed arm — no
  // switch (the active workspace stays ws-1), the Library opens on the link's
  // own address and shows only the list error with its Retry control, never
  // the "does not exist" sentence (US-7 AS-6, spec line 188: "this is NOT
  // shown as 'does not exist'; the list error state shows instead"; FR-012).
  // After Retry, with the list loaded and ws-ghost still not in it, the
  // NORMAL judgement lands: the sentence (US-7 AS-2, spec line 185) and still
  // no switch. The failure edge is a 404 ApiError built from THIS row's fresh
  // module graph — the app's own shouldRetryQuery never retries a 404
  // (src/lib/queryClient.ts), so the failure is terminal and the row is
  // deterministic without touching any timeout. No total call count is
  // pinned after the panel mounts: the mounted Library starts its own list
  // requests on the same app client (the app's retry-on-mount of an errored
  // query), which is the app's real behaviour, not this row's oracle.
  it('a failed full-list request while the Library is closed: no switch, the list error with Retry on the link address, Retry lands the sentence', async () => {
    // GIVEN: the Library is closed; only the sidebar's cached active list
    // (ws-1) exists — the describe's beforeEach premise, asserted.
    expect(freshUi.getState().activePanel).toBeNull()

    // The list fails until the row lets it succeed (the Retry phase). A
    // call-count-shaped mock would have to guess how many requests the
    // mounted panel itself starts; the flag stays honest about the sequence
    // the row actually drives.
    //
    // The 404 is built from the REAL, unmocked '@/lib/api-error' of this
    // row's module graph — the class src/lib/queryClient.ts's
    // shouldRetryQuery checks with instanceof. The mocked '@/lib/api'
    // re-export must NOT be used here: after vi.resetModules its factory
    // spread can carry the previous graph's class object, an old-class
    // instance fails the predicate's instanceof check, and a terminal 404
    // silently becomes three retried attempts (observed: a pending 2000ms
    // query-core retry timer at teardown, run 01 of 17 Dec).
    const { ApiError: FreshGraphApiError } = await import('@/lib/api-error')
    const listDown = new FreshGraphApiError(404, 'workspace list unavailable')
    let listFails = true
    vi.mocked(freshApi.fetchWorkspaces).mockImplementation(() => {
      if (listFails) return Promise.reject(listDown)
      return Promise.resolve([wsRow({ id: 'ws-1', name: 'Website API' })])
    })

    // WHEN the link is opened.
    freshOpenLibraryAt({ workspaceId: 'ws-ghost', path: 'notes/x.md' })

    // THEN the rule's WAIT, on a request that is about to fail: nothing
    // switched, and the link STARTED the full-list request itself. (Red
    // anchor of the judge-now revert: that mutant trusts ws-ghost and
    // switches before any request exists.)
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(navigateSpy).not.toHaveBeenCalled()
    expect(freshApi.fetchWorkspaces).toHaveBeenCalledTimes(1)
    expect(freshApi.fetchWorkspaces).toHaveBeenCalledWith(expect.objectContaining({ status: 'all' }))

    // The failure lands (US-7 AS-6): the Library opens on the LINK's own
    // address, still with no switch anywhere. (Red anchor of the catch
    // mutant: treating the failed fetch as a known list switches to
    // ws-ghost, and this is where the row names it.)
    await vi.waitFor(() =>
      expect(freshUi.getState().activePanel).toEqual({
        id: 'library',
        context: { workspaceId: 'ws-ghost', path: 'notes/x.md' },
      }),
    )
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(navigateSpy).not.toHaveBeenCalled()

    // The REAL panel, against the SAME app client the link's request failed
    // in: the list error with its Retry control — and never the sentence
    // (a failed list is not "does not exist", US-7 AS-6).
    const { container } = render(
      <QueryClientProvider client={freshAppQueryClient}>
        <FreshLibraryPanel />
      </QueryClientProvider>,
    )
    const banner = await waitFor(() => {
      const el = within(container).getByTestId('library-workspaces-error')
      expect(el).toHaveRole('alert')
      return el
    })
    expect(within(banner).getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(container).not.toHaveTextContent('This link points to workspace ws-ghost, which does not exist.')

    // RETRY, with the list now loading (and ws-ghost still not in it): the
    // normal judgement is the sentence (FR-012 / US-7 AS-2) — and still no
    // switch, no navigation, the panel still on the link's own address.
    listFails = false
    fireEvent.click(within(banner).getByRole('button', { name: 'Retry' }))
    await waitFor(() =>
      expect(container).toHaveTextContent('This link points to workspace ws-ghost, which does not exist.'),
    )
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-1')
    expect(navigateSpy).not.toHaveBeenCalled()
    expect(freshUi.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'ws-ghost', path: 'notes/x.md' },
    })
  })

  // =========================================================================
  // Added 17 Dec 2026, test author GLM — CA ruling A (Discord message
  // 1583108022367162532, 17 Dec 13:08Z): with NO full workspace list loaded,
  // a link to a workspace that IS in the sidebar's cached ACTIVE list
  // switches AT ONCE — a hit is enough. Only a MISS starts the full-list
  // request and waits, which is the T-E-04 rule the two rows above already
  // pin. Oracles: the ruling plus the already-pinned switch end state
  // (US-4/FR-006, the BS-13 row in the top describe) — active workspace, the
  // sidebar-path navigation, the panel context, and NO status=all request.
  // Never the code. Row A asserts the switch SYNCHRONOUSLY on purpose: "at
  // once" is the ruling, and a head that waits for the full list fails the
  // first assert (the mutant this row must kill: the active-cache hit
  // dropped from lookupLinkWorkspace — mutant m1 of the lane report).
  // =========================================================================
  it('positive hit: a link to a workspace on the sidebar active list switches at once and starts no full-list request', () => {
    // GIVEN: the sidebar's cached ACTIVE list knows Y as well as X (stale by
    // premise — the full list is nowhere: no status=all cache, no archived
    // list, no loaded outcome); the Library is closed.
    freshAppQueryClient.setQueryData(freshApi.workspacesQueryKeys.list({ status: 'active' }), [
      wsRow({ id: 'ws-1', name: 'Website API' }),
      wsRow(Y),
    ])
    expect(freshUi.getState().activePanel).toBeNull()

    // WHEN the link to Y is opened while X is active.
    freshOpenLibraryAt(LINK_TARGET)

    // THEN the switch happened AT ONCE (no list request, no waiting): Y is
    // the active workspace, the chat route was told (the sidebar path), and
    // the Library opened on the file.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-Y')
    expect(navigateSpy).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: 'ws-Y' }))
    expect(freshUi.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'ws-Y', path: 'notes/plan.md' },
    })
    // A hit is enough: the full-list request was NEVER started — only a miss
    // starts it (the miss arm is the two rows above).
    expect(freshApi.fetchWorkspaces).not.toHaveBeenCalled()
  })

  // =========================================================================
  // Row S — re-pinned 17 Dec 2026 to TODAY'S behaviour per the CA's second
  // ruling (#cross-team message 1583117693752705162, 13:49Z: "A. Accept it
  // and pin it. No product change today."). The first ruling (msg
  // 1583108022367162532) expected the "does not exist" sentence or the
  // failed-list banner; the red run (rowsAS-logs/gate-switch-file-r1.log)
  // showed that outcome is NOT reachable after ruling A's at-once switch:
  // the panel mounts straight onto the vanished workspace and its entries
  // fetch alone decides what renders. The CA accepted that behaviour, and
  // this row now pins it — a characterization pin BY the ruling, not a
  // weakening: the folder error's full visible text is asserted in full
  // (anchored, not a partial match), so a later wording or behaviour
  // improvement must change this row deliberately. NOT asserted, per the
  // ruling: the raw id in the crumb, the absence of the "does not exist"
  // sentence, and the workspace-list banner (that expectation is withdrawn;
  // the withdrawn text stays in the lane report for auditability).
  //
  // One case, not two: the old second case (the full-list request fails)
  // is not pinned by this row. After the hit-switch the requested and the
  // active workspace are equal, so the list result no longer decides what is
  // shown (LibraryExplorer.tsx::needsWorkspaceList is false). The mounted
  // Explorer may still load the full list in the background; this row leaves
  // that request pending and does not prove behaviour after either list
  // outcome. What renders is decided by the vanished workspace's entries
  // fetch alone, which for a deleted workspace (404 — the terminal class
  // shouldRetryQuery never retries) is the same folder error this row pins.
  //
  // Premise note (unchanged): the full list is fetched with status=all and
  // an ARCHIVED workspace stays in it (spec C3, the hook header), so
  // deletion is the real-world event that can leave the switched-to
  // workspace out of the loaded list; a deleted workspace's file tree is
  // gone server-side (its entries request 404s).
  // =========================================================================
  it('stale sidebar: the link switches onto the deleted workspace and the Library shows the folder error in full, with Retry', async () => {
    // GIVEN: the sidebar active list still knows Y; the link switches at
    // once (ruling A's hit rule, the row above) and starts no list request.
    freshAppQueryClient.setQueryData(freshApi.workspacesQueryKeys.list({ status: 'active' }), [
      wsRow({ id: 'ws-1', name: 'Website API' }),
      wsRow(Y),
    ])
    expect(freshUi.getState().activePanel).toBeNull()
    freshOpenLibraryAt(LINK_TARGET)
    expect(freshApi.fetchWorkspaces).not.toHaveBeenCalled()

    // Y was deleted: its file tree is gone server-side (entries 404 — the
    // terminal class the app's shouldRetryQuery never retries, as the
    // failed-request row above), X still lists empty.
    const { ApiError: FreshGraphApiError } = await import('@/lib/api-error')
    vi.mocked(freshApi.fetchLibraryEntries).mockImplementation(async (workspaceId: string) => {
      if (workspaceId === 'ws-Y') throw new FreshGraphApiError(404, 'workspace removed')
      return []
    })

    // The Library panel mounts on the switched-to address (the link itself
    // starts no list request; the switch already made the addressed workspace
    // the active one, see the comment above).
    const { container } = render(
      <QueryClientProvider client={freshAppQueryClient}>
        <FreshLibraryPanel />
      </QueryClientProvider>,
    )

    // THEN (the re-pin, the CA ruling msg 1583117693752705162): the switch
    // itself went through — Y is the active workspace and the Library did
    // not stay on the previous one (X) — and the person sees today's
    // entries-level folder error, its full visible text asserted in full,
    // with a Retry control.
    expect(freshWorkspaces.getState().activeWorkspaceId).toBe('ws-Y')
    expect(freshUi.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'ws-Y', path: 'notes/plan.md' },
    })
    const folderError = await waitFor(() => {
      const el = within(container).getByTestId('library-entries-error')
      expect(el).toHaveRole('alert')
      return el
    })
    // FULL visible text: the anchored regex matches only when the message
    // element's whole text is exactly the ruling's sentence — a later
    // wording change (a longer or different message) fails this row and
    // must be a deliberate test change, never a partial match.
    expect(within(folderError).getByText(/^Could not load this folder\.$/)).toBeInTheDocument()
    expect(within(folderError).getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  })
})
