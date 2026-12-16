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
import { render, screen, fireEvent, within } from '@testing-library/react'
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
  it('link to workspace Y while X is active ends with Y active, Y chat route, Y Library with path', () => {
    openLibraryAt(LINK_TARGET)

    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-Y')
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

    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-Y')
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
  it('under a lost connection the link switch ends where a sidebar pick of Y ends (parity, no rollback)', () => {
    openLibraryAt(LINK_TARGET)

    // Same active workspace as the sidebar pick: Y (not rolled back to X).
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-Y')
    // Same navigation as the sidebar pick: the workspace's chat route.
    expect(navigateSpy).toHaveBeenCalledTimes(1)
    expect(navigateSpy).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: 'ws-Y' }))
    // Same notice as the sidebar pick: none. No "Connection lost" toast, and
    // (the draft is empty) no other notice either.
    expect(useUiStore.getState().toasts).toHaveLength(0)
  })
})
