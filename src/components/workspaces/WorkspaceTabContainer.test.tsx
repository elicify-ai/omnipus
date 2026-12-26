// Unit tests for WorkspaceTabContainer layout and session integration.
//
// Verifies:
//   - Container renders the hamburger button in row 1
//   - WorkspaceTabBar panel-toggle entries are rendered inside row 1 (no Chat entry, SP-40)
//   - ChatControls renders ONLY when the active tab is 'chat'
//   - Breadcrumb (row 2) is BELOW the top bar (row 1)
//   - enterWorkspaceChat is called with the workspace id on mount
//   - The enterWorkspaceChat effect fires on workspaceId change (workspace switch),
//     NOT on tab switch within the same workspace (Bug 1 regression)
//
// ChatControls is mocked — it's owned by another agent.

import React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, act, fireEvent } from '@testing-library/react'

// ── Mocks ─────────────────────────────────────────────────────────────────────

// TanStack Router — provide location and navigation primitives
let mockPathname = '/workspaces/ws-1/chat'
let mockSearch: Record<string, unknown> = {}
vi.mock('@tanstack/react-router', () => ({
  Outlet: () => <div data-testid="outlet" />,
  useNavigate: () => vi.fn(),
  useLocation: () => ({ pathname: mockPathname, search: mockSearch }),
  Link: ({ children, to, params, role, 'aria-selected': ariaSelected, 'data-testid': testId }: {
    children: React.ReactNode
    to: string
    params?: Record<string, string>
    role?: string
    'aria-selected'?: boolean
    'data-testid'?: string
  }) => {
    const href = params ? to.replace('$workspaceId', params.workspaceId) : to
    return <a href={href} role={role} aria-selected={ariaSelected} data-testid={testId}>{children}</a>
  },
}))

// Framer Motion
vi.mock('framer-motion', () => ({
  motion: {
    div: ({ children, ...rest }: React.HTMLAttributes<HTMLDivElement>) => <div {...rest}>{children}</div>,
  },
}))

// TanStack Query — workspace queries return a resolved workspace
let mockWorkspaceId = 'ws-1'
let mockWorkspaceName = 'My Workspace'
// D9: flip to true to exercise the QueryErrorState blocking-error path for
// the active (non-archived) workspaces list.
let mockWorkspacesError = false
const mockRefetchWorkspaces = vi.fn()

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: vi.fn().mockImplementation(({ queryKey }: { queryKey: unknown[] }) => {
      const key = JSON.stringify(queryKey)
      if (key.includes('app-state')) {
        return { data: { onboarding_complete: true, dev_mode_bypass: false }, isLoading: false, isError: false }
      }
      if (key.includes('rooms')) {
        return {
          data: {
            id: 'room-1', workspace_id: 'ws-1', kind: 'squad', name: 'Launch',
            members: ['mia', 'jim'], muted: [], paused: false, generation: 1,
            allocated_cost_micro_usd: 0, allocated_cost_unpriced: false, hidden: false,
          },
          isLoading: false, isError: false, refetch: mockRefetchWorkspaces,
        }
      }
      if (key.includes('agents')) {
        return {
          data: [
            { id: 'mia', name: 'Mia', figure: 'Omnipus', role: 'general' },
            { id: 'jim', name: 'Jim', figure: 'Man', role: 'general' },
          ],
          isLoading: false, isError: false,
        }
      }
      if (key.includes('archived')) {
        return { data: [], isLoading: false, isError: false }
      }
      if (mockWorkspacesError) {
        return { data: undefined, isLoading: false, isError: true, refetch: mockRefetchWorkspaces }
      }
      return {
        data: [{ id: mockWorkspaceId, name: mockWorkspaceName, is_default: true, core_team: [] }],
        isLoading: false,
        isError: false,
        refetch: mockRefetchWorkspaces,
      }
    }),
  }
})

// Sidebar store — toggle action
const mockOpen = vi.fn()
vi.mock('@/store/sidebar', () => ({
  useSidebarStore: (selector: ((s: { open: () => void; pin: () => void; isOpen: boolean; isPinned: boolean }) => unknown) | undefined) => {
    const state = { open: mockOpen, pin: vi.fn(), isOpen: false, isPinned: false }
    return selector ? selector(state) : state
  },
  SIDEBAR_PIN_BREAKPOINT: 1024,
}))

// Session store — only enterWorkspaceChat matters for the container. The real
// module is kept for everything else: the chat header slot (rendered by the
// container) reaches the chat store, which registers its replay callbacks
// with the session store at import time.
const mockEnterWorkspaceChat = vi.fn()
vi.mock('@/store/session', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/store/session')>()),
  useSessionStore: (selector: ((s: { enterWorkspaceChat: (id: string) => void }) => unknown) | undefined) => {
    const state = { enterWorkspaceChat: mockEnterWorkspaceChat }
    return selector ? selector(state) : state
  },
}))

// WorkspacesStore — the component calls it with NO selector, getting back the full state
const mockSetActiveWorkspaceId = vi.fn()
const mockSetActivePlanId = vi.fn()
vi.mock('@/store/workspacesStore', () => ({
  useWorkspacesStore: (selector?: ((s: {
    activeWorkspaceId: string | null
    setActiveWorkspaceId: (id: string | null) => void
    activePlanId: string | null
    setActivePlanId: (id: string | null) => void
    boardAltitude: string
    setBoardAltitude: (a: string) => void
  }) => unknown)) => {
    const state = {
      activeWorkspaceId: null,
      setActiveWorkspaceId: mockSetActiveWorkspaceId,
      activePlanId: null,
      setActivePlanId: mockSetActivePlanId,
      boardAltitude: 'top-level',
      setBoardAltitude: vi.fn(),
    }
    return selector ? selector(state) : state
  },
}))

// ChatControls — self-contained stub (owned by another agent)
vi.mock('@/components/chat/ChatControls', () => ({
  ChatControls: () => <div data-testid="chat-controls-mock">ChatControls</div>,
}))

// ── Component under test ───────────────────────────────────────────────────────
import { WorkspaceTabContainer } from './WorkspaceTabContainer'
import { useUiStore } from '@/store/ui'

// ── Tests ─────────────────────────────────────────────────────────────────────

describe('WorkspaceTabContainer — layout', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/workspaces/ws-1/chat'
    mockWorkspaceId = 'ws-1'
    mockWorkspaceName = 'My Workspace'
  })

  it('renders the hamburger button in the top bar row', async () => {
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    const hamburger = screen.getByTestId('workspace-hamburger')
    expect(hamburger).toBeTruthy()
    // Hamburger is inside the top-bar row
    const topBar = screen.getByTestId('workspace-top-bar')
    expect(topBar.contains(hamburger)).toBe(true)
  })

  it('renders the five panel-toggle entries inside the top bar row and NO Chat entry (SP-40, FR-007; settings via the name button)', async () => {
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    const topBar = screen.getByTestId('workspace-top-bar')
    // Oracle: side-panel-shell-spec.md SP-40 / FR-007 — Chat is NEVER rendered
    // as a strip entry; the entries are the registered panel toggles Tasks
    // ('board' segment), Calendar, Library ('media'), Mail and Team (§1
    // panel inventory + wave 3; Browser has no strip entry).
    const segments = ['board', 'calendar', 'media', 'mail', 'team']
    expect(screen.queryAllByTestId('workspace-tab-chat')).toHaveLength(0)
    for (const seg of segments) {
      // WorkspaceTabBar renders each segment twice (full strip + sr-only strip).
      const tabs = screen.getAllByTestId(`workspace-tab-${seg}`)
      expect(tabs.length).toBeGreaterThan(0)
      // At least one instance must be inside the top-bar row.
      const inTopBar = tabs.some((tab) => topBar.contains(tab))
      expect(inTopBar).toBe(true)
    }
  })

  it('renders ChatControls in the top bar when the active tab is chat', async () => {
    mockPathname = '/workspaces/ws-1/chat'
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    const controls = screen.getByTestId('chat-controls-mock')
    expect(controls).toBeTruthy()
    const topBar = screen.getByTestId('workspace-top-bar')
    expect(topBar.contains(controls)).toBe(true)
  })

  it('does NOT render ChatControls when the active tab is board', async () => {
    mockPathname = '/workspaces/ws-1/board'
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    expect(screen.queryByTestId('chat-controls-mock')).toBeNull()
  })

  it('renders the chat header slot at the right end of the top bar row (#1449 D13)', async () => {
    mockPathname = '/workspaces/ws-1/chat'
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    // The chat's own chrome sits in the SAME line as the workspace strip:
    // no new row, no bar, no border, no background — and the strip keeps the
    // left, with the slot at the right end.
    const topBar = screen.getByTestId('workspace-top-bar')
    const slot = screen.getByTestId('chat-header-slot')
    expect(topBar.contains(slot)).toBe(true)
    expect(topBar.lastElementChild).toBe(slot)
    // The workspace strip is still on the left of that line.
    expect(topBar.firstElementChild?.getAttribute('data-testid')).toBe('workspace-hamburger')
    expect(topBar.querySelector('[data-testid="workspace-tab-strip"]')).not.toBeNull()
  })

  it('does NOT render the chat header slot outside the chat tab', async () => {
    mockPathname = '/workspaces/ws-1/board'
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    expect(screen.queryByTestId('chat-header-slot')).toBeNull()
  })

  it('renders the Participants button in the header slot on a room page (S-98)', async () => {
    // The rooms segment resolves to 'chat' for the strip, but a room is a
    // different conversation: once the room record is known, the slot shows
    // the Participants button and nothing of the remembered main chat.
    mockPathname = '/workspaces/ws-1/rooms/room-1'
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    const slot = screen.getByTestId('chat-header-slot')
    const button = await screen.findByRole('button', { name: 'Participants, 2 members' })
    expect(slot.contains(button)).toBe(true)
    expect(screen.queryByTestId('feed-kind-label')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add participant' })).toBeNull()
  })

  it('does NOT render a secondary breadcrumb row below the top bar', async () => {
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    // The breadcrumb row was removed for flat 44px shell alignment — the tab
    // strip already names the workspace + active view, so the second chrome
    // line was redundant. Guard against reintroduction.
    expect(screen.queryByTestId('workspace-breadcrumb')).toBeNull()
  })

  it('calls sidebar toggle when the hamburger is clicked', async () => {
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    const hamburger = screen.getByTestId('workspace-hamburger')
    fireEvent.click(hamburger)

    expect(mockOpen).toHaveBeenCalledOnce()
  })
})

describe('WorkspaceTabContainer — incoming Mail deep links', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/workspaces/ws-1/chat'
    mockWorkspaceId = 'ws-1'
    mockWorkspaceName = 'First Workspace'
    mockWorkspacesError = false
    mockSearch = { panel: 'mail', agent: 'mia' }
    useUiStore.getState().closePanel()
  })

  it('leaves a fresh bare Mail link to the URL adoption hook rather than following Mia into another workspace', async () => {
    const { rerender, unmount } = render(<WorkspaceTabContainer workspaceId="ws-1" />)
    await act(async () => { /* flush effects */ })
    act(() => useUiStore.getState().openPanel('mail', { workspaceId: 'ws-1', mailboxId: 'mia' }))

    mockSearch = { panel: 'mail' }
    mockPathname = '/workspaces/ws-2/chat'
    mockWorkspaceId = 'ws-2'
    mockWorkspaceName = 'Second Workspace'
    await act(async () => { rerender(<WorkspaceTabContainer workspaceId="ws-2" />) })

    // The child URL-adoption hook is intentionally absent from this isolated
    // container test. Until it runs, this shell must leave the old context
    // untouched instead of moving Mia to ws-2, which would make adoption
    // incorrectly conclude the bare link was already handled.
    expect(useUiStore.getState().activePanel).toMatchObject({
      id: 'mail', context: { workspaceId: 'ws-1', mailboxId: 'mia' },
    })
    unmount()
    useUiStore.getState().closePanel()
  })
})

describe('WorkspaceTabContainer — session lifecycle (Bug 1 regression)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/workspaces/ws-1/chat'
    mockWorkspaceId = 'ws-1'
    mockWorkspaceName = 'My Workspace'
  })

  it('calls enterWorkspaceChat with the workspace id on mount', async () => {
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    expect(mockEnterWorkspaceChat).toHaveBeenCalledWith('ws-1')
  })

  it('calls enterWorkspaceChat again when the workspace id changes (workspace switch)', async () => {
    const { rerender } = render(<WorkspaceTabContainer workspaceId="ws-1" />)
    await act(async () => { /* flush effects */ })

    expect(mockEnterWorkspaceChat).toHaveBeenCalledTimes(1)
    expect(mockEnterWorkspaceChat).toHaveBeenLastCalledWith('ws-1')

    // Simulate navigating to a different workspace
    mockWorkspaceId = 'ws-2'
    mockWorkspaceName = 'Second Workspace'
    await act(async () => {
      rerender(<WorkspaceTabContainer workspaceId="ws-2" />)
    })

    expect(mockEnterWorkspaceChat).toHaveBeenCalledTimes(2)
    expect(mockEnterWorkspaceChat).toHaveBeenLastCalledWith('ws-2')
  })

  it('does NOT call enterWorkspaceChat again when only the tab changes within the same workspace', async () => {
    // BDD: Given user is on ws-1/chat, When they navigate to ws-1/board and back to ws-1/chat,
    // Then enterWorkspaceChat fires only ONCE (on mount with ws-1), not on tab switches.
    // This simulates the bug fix: the container stays mounted and workspaceId doesn't change.
    const { rerender } = render(<WorkspaceTabContainer workspaceId="ws-1" />)
    await act(async () => { /* flush effects */ })

    expect(mockEnterWorkspaceChat).toHaveBeenCalledTimes(1)

    // Tab switch: update pathname to board (same workspace)
    mockPathname = '/workspaces/ws-1/board'
    await act(async () => {
      rerender(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    // workspaceId prop didn't change, so the effect didn't re-fire
    expect(mockEnterWorkspaceChat).toHaveBeenCalledTimes(1)

    // Switch back to chat
    mockPathname = '/workspaces/ws-1/chat'
    await act(async () => {
      rerender(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    // Still only once
    expect(mockEnterWorkspaceChat).toHaveBeenCalledTimes(1)
  })
})

// FR-047/K9: the server posts setup at creation; the deleted client-hook
// wiring's two cases are explicitly retired in WU10-KICKOFF-ORACLE-LEDGER.md.
// Real create/open no-client-frame coverage is Workspace.serverSetupOffer.

// ---------------------------------------------------------------------------
// D9 — the workspaces-list query error path used to be a dead-end div with no
// retry action. It now renders the shared QueryErrorState with a working
// Retry button wired to the query's own refetch().
// ---------------------------------------------------------------------------
describe('WorkspaceTabContainer — query error state (D9)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/workspaces/ws-1/chat'
    mockWorkspaceId = 'ws-1'
    mockWorkspaceName = 'My Workspace'
    mockWorkspacesError = false
  })

  it('renders the shared QueryErrorState (not the old plain dead-end div) when the workspaces query errors', async () => {
    mockWorkspacesError = true
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    expect(screen.getByTestId('workspace-container-error')).toBeTruthy()
    expect(screen.getByText(/failed to load workspace/i)).toBeTruthy()
  })

  it('clicking Retry calls the workspaces query refetch()', async () => {
    mockWorkspacesError = true
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    fireEvent.click(screen.getByRole('button', { name: /retry/i }))
    expect(mockRefetchWorkspaces).toHaveBeenCalledOnce()
  })

  it('does NOT render the error state when the workspaces query succeeds', async () => {
    mockWorkspacesError = false
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    expect(screen.queryByTestId('workspace-container-error')).toBeNull()
  })
})

// U2. The route is where the workspace is named, and this container is the ONLY
// thing that turns it into store state. Everything downstream depends on that
// one effect: ChatControls' "Open browser" launcher reads activeWorkspaceId and
// sends it with POST /sessions, the gateway stamps it on the new session's
// meta, and the live browser panel resolves which workspace's browser — and
// whose live logins — to show by reading that meta server-side (ADR-075
// FR-016/FR-017). Break this binding and the launcher silently goes back to
// creating workspace-less sessions, and a multi-workspace agent is refused as
// ambiguous while being told to open the panel from a workspace chat — which is
// where the click came from. That whole chain was tested end to end EXCEPT
// here, so this is the link that closes it.
describe('WorkspaceTabContainer — the route binds the active workspace', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname = '/workspaces/ws-alpha/chat'
    mockWorkspaceId = 'ws-alpha'
    mockWorkspaceName = 'Alpha'
    mockWorkspacesError = false
  })

  it('puts the route\'s workspace id into the store', async () => {
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-alpha" />)
    })

    expect(mockSetActiveWorkspaceId).toHaveBeenCalledWith('ws-alpha')
  })

  it('never binds the "inbox" alias as if it were a real workspace id', async () => {
    // 'inbox' is a route alias resolved to the default workspace by a redirect;
    // binding it verbatim would make the launcher send "inbox" as a
    // workspace_id, which the gateway rejects as a workspace that does not
    // exist — a 400 where the operator expects a browser.
    mockPathname = '/workspaces/inbox/chat'
    mockWorkspaceId = 'inbox'
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="inbox" />)
    })

    expect(mockSetActiveWorkspaceId).not.toHaveBeenCalledWith('inbox')
  })
})

// ── God Mode dot removal (founder decision 2026-09-25 revision 2) ────────────
//
// The per-hamburger dot is deleted: AppShell renders ONE corner indicator
// app-wide instead (covered in AppShell.test.tsx). Pin the removal so a
// merge cannot resurrect the per-button variant as a "conflict-free
// addition": no dot testid, no God Mode extension of the hamburger's
// accessible name.
describe('WorkspaceTabContainer — God Mode dot removal (2026-09-25)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // Mirror the layout describe's resets — earlier describes mutate these
    // (the workspace-switch tests move mockWorkspaceId to ws-2), and a stale
    // id makes the container render its "Workspace not found" state instead
    // of the top bar.
    mockPathname = '/workspaces/ws-1/chat'
    mockWorkspaceId = 'ws-1'
    mockWorkspaceName = 'My Workspace'
  })

  it('renders no God Mode dot on the hamburger and keeps its plain accessible name', async () => {
    await act(async () => {
      render(<WorkspaceTabContainer workspaceId="ws-1" />)
    })

    expect(screen.getByTestId('workspace-hamburger')).toBeTruthy()
    expect(screen.queryByTestId('sidebar-god-mode-dot')).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Toggle navigation sidebar — God Mode is on' })
    ).toBeNull()
  })
})
