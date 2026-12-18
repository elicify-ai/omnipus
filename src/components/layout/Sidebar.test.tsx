import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, act, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useSidebarStore } from '@/store/sidebar'
import { fetchWorkspaces, fetchSessions, fetchSessionPage, logout, fetchAppState, fetchGodMode } from '@/lib/api'

// JSDOM does not implement window.matchMedia — Sidebar uses it for pin breakpoint detection.
// Return matches: true so canPin=true and the pin toggle button renders in tests.
Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: (query: string) => ({
    matches: true,
    media: query,
    onchange: null,
    addListener: vi.fn(),
    removeListener: vi.fn(),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  }),
})

// Radix DropdownMenu polyfills for jsdom (the username popup uses DropdownMenu)
if (typeof HTMLElement !== 'undefined') {
  HTMLElement.prototype.hasPointerCapture = () => false
  HTMLElement.prototype.scrollIntoView = () => {}
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} }
}

// Helper: open the username dropdown (Radix DropdownMenu opens on pointerDown)
async function openUserMenu() {
  const trigger = screen.getByTestId('sidebar-profile-trigger')
  await act(async () => {
    fireEvent.pointerDown(trigger, { button: 0, pointerType: 'mouse' })
    fireEvent.pointerUp(trigger, { button: 0, pointerType: 'mouse' })
  })
}

// Mock TanStack Router — Sidebar uses useLocation and useNavigate.
// mockNavigate is a stable module-level spy (not a fresh vi.fn() per call)
// so tests (e.g. the FR-020 sign-out test below) can assert on it.
// The Link double folds `search` into the href so the God Mode pill test
// can assert the full /settings?tab=gateway target.
const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', () => ({
  useLocation: () => ({ pathname: '/' }),
  useNavigate: () => mockNavigate,
  Link: ({ children, to, search, onClick, className, ...rest }: {
    children: React.ReactNode
    to: string
    search?: Record<string, string>
    onClick?: () => void
    className?: string
  } & Record<string, unknown>) => (
    <a
      href={search ? `${to}?${new URLSearchParams(search).toString()}` : to}
      onClick={onClick}
      className={className}
      {...rest}
    >
      {children}
    </a>
  ),
}))

// Mock SVG URL import
vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: '/mock-avatar.svg' }))

// Mock fetchWorkspaces so the Sidebar's useQuery never hits the network in tests.
// Using vi.fn() so individual tests can override the resolved value with mockResolvedValueOnce.
//
// ADR-057 U24/W16f: `importOriginal` + spread (rather than a hand-rolled
// object, as before) so the REAL, pure session-tree helpers
// (`buildSessionTree`, `attachSessionChildren`, `findSessionNode`,
// `insertOrphanSessionAsRoot`) that SessionTree.tsx imports from this same
// module stay wired — Sidebar.tsx's new WorkspaceSessionTree renders through
// them on every expand, so a hand-rolled mock lacking them would throw the
// moment any test expands a workspace whose root session has children.
// `fetchSessionPage` (the network call `useSessionForest` fires per expanded
// node) is mocked explicitly, same as `fetchSessions`.
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaces: vi.fn().mockResolvedValue([]),
    logout: vi.fn().mockResolvedValue(undefined),
    fetchSessions: vi.fn().mockResolvedValue([]),
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSessionPage: vi.fn().mockResolvedValue({ sessions: [] }),
    // God Mode pill (useGodModeOn in useGodModeLiveStatus.ts) — default to a
    // definitive "off"
    // so the pill renders nothing in the suites that are not about it.
    fetchAppState: vi.fn().mockResolvedValue({
      onboarding_complete: true,
      dev_mode_bypass: false,
      identity: { mode: 'platform', edition: 'hosted', signed_in: true },
    } as never),
    fetchGodMode: vi.fn().mockResolvedValue({
      enabled: false,
      available: true,
      supported: true,
      persisted: false,
    }),
    workspacesQueryKeys: {
      list: (params?: unknown) => ['workspaces', params],
    },
  }
})

// Capturable spies for the workspace/session store actions + the selectSession
// handler. Declared via vi.hoisted so the vi.mock factories below (which run
// before module-level const declarations) can close over stable references —
// a plain `const` referenced directly in the mock body would be re-created
// fresh on every hook call, making it impossible for a test to assert on
// calls made from inside a later user interaction (e.g. a click handler
// captured at render time).
const { mockSetActiveWorkspaceId, mockStartNewSession, mockSelectSession, workspaceStoreState } = vi.hoisted(() => ({
  mockSetActiveWorkspaceId: vi.fn(),
  mockStartNewSession: vi.fn(),
  mockSelectSession: vi.fn(),
  // The workspace store's state object, hoisted so a test can set
  // activeWorkspaceId before rendering (the #2082 sidebar Library test reads
  // it). Reset to null in beforeEach.
  workspaceStoreState: { activeWorkspaceId: null as string | null },
}))

// Mock useWorkspacesStore used by Sidebar. activeWorkspaceId is a getter so
// a test that assigns workspaceStoreState.activeWorkspaceId is seen live by
// every later selector call.
vi.mock('@/store/workspacesStore', () => {
  const state = {
    get activeWorkspaceId() {
      return workspaceStoreState.activeWorkspaceId
    },
    setActiveWorkspaceId: mockSetActiveWorkspaceId,
  }
  return {
    useWorkspacesStore: (selector?: (s: typeof state) => unknown) => (selector ? selector(state) : state),
  }
})

// Mock useSessionStore (used by the workspace accordion's active-session highlight
// and the "New chat" row's direct `useSessionStore.getState().startNewSession()`
// call — the mock must expose a `.getState()` static, mirroring the real
// zustand hook shape, or that call throws).
vi.mock('@/store/session', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/store/session')>()
  const state = { activeSessionId: null as string | null, startNewSession: mockStartNewSession }
  const useSessionStore = (selector?: (s: typeof state) => unknown) => (selector ? selector(state) : state)
  useSessionStore.getState = () => state
  return { ...actual, useSessionStore }
})
vi.mock('@/components/chat/useSelectSession', () => ({
  useSelectSession: () => mockSelectSession,
}))

// Mock useAuthStore used by Sidebar (handleLogout + username hook)
vi.mock('@/store/auth', () => {
  const mockState = { clearAuth: vi.fn(), username: 'testuser', token: null, role: null }
  const useAuthStore = (selector?: (s: typeof mockState) => unknown) =>
    selector ? selector(mockState) : mockState
  useAuthStore.getState = () => mockState
  // Spec 4.4.3: bound-send registers onSignOut at load. Assertions unchanged.
  return { useAuthStore, onSignOut: () => () => {} }
})

// Mock useUiStore — Sidebar calls toggleNotificationPanel via the selector-
// less hook call, and (library-spec.md D-3; side-panel-shell-spec.md §8.1)
// openPanel/openSearchModal via useUiStore.getState() from click handlers —
// the mock needs a `.getState` static mirroring the real zustand hook shape,
// or those calls throw.
// vi.hoisted (not a plain const): the vi.mock factory below is hoisted above
// this file's top-level declarations by Vitest's static transform, so a
// plain `const` here would be a temporal-dead-zone ReferenceError when the
// factory runs — same reasoning as mockSetActiveWorkspaceId etc. above.
const { mockOpenPanel, mockOpenSearchModal } = vi.hoisted(() => ({
  mockOpenPanel: vi.fn(),
  mockOpenSearchModal: vi.fn(),
}))
vi.mock('@/store/ui', () => {
  const state = {
    toggleNotificationPanel: vi.fn(),
    openPanel: mockOpenPanel,
    openSearchModal: mockOpenSearchModal,
  }
  const useUiStore = (selector?: (s: typeof state) => unknown) => (selector ? selector(state) : state)
  useUiStore.getState = () => state
  return { useUiStore }
})

// Mock useNotificationsStore — Sidebar reads unreadCount
vi.mock('@/store/notifications', () => ({
  useNotificationsStore: (selector?: (s: { unreadCount: number }) => unknown) => {
    const state = { unreadCount: 0 }
    return selector ? selector(state) : state
  },
}))

// Mock DropdownMenu primitives — jsdom doesn't support Radix portals
vi.mock('@/components/ui/dropdown-menu', () => ({
  DropdownMenu: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  DropdownMenuTrigger: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  DropdownMenuContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DropdownMenuItem: ({ children, onSelect, 'aria-label': ariaLabel, className }: {
    children: React.ReactNode
    onSelect?: () => void
    'aria-label'?: string
    className?: string
  }) => (
    <button onClick={onSelect} aria-label={ariaLabel} className={className}>
      {children}
    </button>
  ),
  DropdownMenuLabel: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DropdownMenuSeparator: () => <hr />,
}))

// Mock NewWorkspaceSlideOver — it imports more dependencies we don't need in these tests
vi.mock('@/components/workspaces/NewWorkspaceSlideOver', () => ({
  NewWorkspaceSlideOver: () => null,
}))

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return function Wrapper({ children }: { children: React.ReactNode }) {
    return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  }
}

// Like makeWrapper(), but also hands back the QueryClient instance itself —
// makeWrapper() intentionally only exposes the Wrapper component (every
// existing call site just needs `wrapper:`), but the landing-race
// queryClient.clear()-on-sign-out test below needs to seed/inspect the SAME
// client Sidebar's useQueryClient() hook resolves to.
function makeWrapperWithClient() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const Wrapper = ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { Wrapper, queryClient }
}

// Mock Framer Motion — AnimatePresence/motion renders children without animation
vi.mock('framer-motion', () => ({
  motion: {
    aside: ({ children, className, ...rest }: React.HTMLAttributes<HTMLElement>) => (
      <aside className={className} {...rest}>{children}</aside>
    ),
    div: ({ children, className, onClick, ...rest }: React.HTMLAttributes<HTMLDivElement>) => (
      <div className={className} onClick={onClick} {...rest}>{children}</div>
    ),
  },
  AnimatePresence: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}))

import { Sidebar } from './Sidebar'

beforeEach(() => {
  workspaceStoreState.activeWorkspaceId = null
  act(() => {
    useSidebarStore.setState({ isOpen: false, isPinned: false })
  })
  // Reset fetchWorkspaces to the default empty-list response before each test.
  vi.mocked(fetchWorkspaces).mockResolvedValue([])
  mockNavigate.mockClear()
  vi.mocked(logout).mockClear()
  vi.mocked(logout).mockResolvedValue(undefined)
  vi.mocked(fetchSessions).mockResolvedValue([])
  vi.mocked(fetchSessionPage).mockReset().mockResolvedValue({ sessions: [] })
  mockSetActiveWorkspaceId.mockReset()
  mockStartNewSession.mockReset()
  mockSelectSession.mockReset()
})

// test_sidebar_overlay_rendering
// Traces to: wave0-brand-design-spec.md Scenario: Sidebar opens as overlay (US-5 AC2, FR-011)
describe('Sidebar — overlay rendering when open', () => {
  it('renders the Workspaces section + Assets when sidebar is open', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    // + an Assets section (Skills & Tools, Connectors, Library) + username trigger.
    // library-spec.md D-7: "Library" renamed the SECTION to "Assets"; the new
    // nav entry (opens the Library panel) took the "Library" name instead.
    // WU-11 (FR-108): the Agents entry is retired with the Agents screen.
    expect(screen.getByRole('group', { name: 'Workspaces' })).toBeTruthy()
    expect(screen.getByRole('group', { name: 'Assets' })).toBeTruthy()

    expect(screen.queryByText('Agents')).toBeNull()
    expect(screen.getByText('Skills & Tools')).toBeTruthy()
    expect(screen.getByText('Connectors')).toBeTruthy()
    expect(screen.getByTestId('sidebar-library-button')).toBeTruthy()
    expect(screen.getByTestId('sidebar-profile-trigger')).toBeTruthy()

    // Removed entries must NOT be present. "Admin chat" was removed from the
    // sidebar (founder request 2026-10-11): Admin's one main chat lives in
    // the default workspace's agent rows (ADR-20261007), and /admin/chat is
    // a redirect stub — never a standalone Assets entry again.
    expect(screen.queryByText('Chat')).toBeNull()
    expect(screen.queryByText('Admin chat')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Admin chat' })).toBeNull()
    expect(screen.queryByText('Automations')).toBeNull()
    expect(screen.queryByText('Command Center')).toBeNull()
  })

  // Re-aimed per decisions/2026-12-04-ca-library-workspace-bound.md ruling 1 (founder #delivery 4 Dec 02:14Z) and the R2 allowance of the CA, 10 Dec 19:19Z: the all-workspaces root is disabled, not deleted.
  // Was: "the Library nav entry opens the Library panel at the virtual root"
  // (asserted `openPanel('library', {})`). Now: the Library nav entry opens
  // the Library panel of the ACTIVE workspace (US-1 AS-1 / BS-1 / FR-001) —
  // the person with a chat open in workspace A gets A's files, not a list of
  // every workspace.
  it('the Library nav entry opens the Library panel of the active workspace (US-1 AS-1)', () => {
    workspaceStoreState.activeWorkspaceId = 'ws-1'
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    mockOpenPanel.mockClear()
    fireEvent.click(screen.getByTestId('sidebar-library-button'))

    expect(mockOpenPanel).toHaveBeenCalledTimes(1)
    expect(mockOpenPanel).toHaveBeenCalledWith('library', { workspaceId: 'ws-1' })
  })

  it('shows the "omnipus.ai" wordmark in sidebar (gold .ai)', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    // The wordmark splits "omnipus" and ".ai" (gold) into separate spans.
    expect(screen.getByText('omnipus')).toBeTruthy()
    expect(screen.getByText('.ai')).toBeTruthy()
  })

  it('renders nothing visible when sidebar is closed', () => {
    // Sidebar closed + unpinned: overlay motion aside should not render
    act(() => { useSidebarStore.setState({ isOpen: false, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    // Library labels should not be in the DOM when closed.
    expect(screen.queryByText('Agents')).toBeNull()
    expect(screen.queryByText('Connectors')).toBeNull()
  })
})

// ADR-052 FR-036: verifier-role sessions must stay hidden from the sidebar's
// session list by default. GET /sessions defaults to excluding type
// "verifier" unless include_verifier=true is passed — this is a regression
// guard that the sidebar's session query never opts in.
//
// ADR-057 W22b [grill2 M2-9, spec "SPA tests that MUST be deliberately
// inverted, never deleted"]: this test's OLD assertion was
// `toHaveBeenCalledWith()` — literally "no arguments at all". That shape
// breaks the moment FR-091/FR-092/FR-104's paging lands on fetchSessions's
// call sites, so it is DELIBERATELY INVERTED here (not deleted) to assert
// the new, still-narrower contract that actually matters: the sidebar's
// top-level query calls fetchSessions with ZERO opts (so the roots-only
// default and the excluded-verifier default both still apply by
// construction). Sidebar.tsx::fetchSessions is still that zero-arg call.
// The old per-node fetchSessionPage tree is gone with the session accordion;
// this assertion stays because verifier exclusion is still the default of
// the remaining query.
describe('Sidebar — ADR-052 FR-036: verifier sessions excluded by default', () => {
  it('calls the top-level fetchSessions() with zero options — no include_verifier, no explicit paging (roots-only default applies)', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    expect(vi.mocked(fetchSessions)).toHaveBeenCalledWith()
    // Positive lower bound (Rule 4): prove the mock is actually wired to the
    // component's real query, not merely never called.
    expect(vi.mocked(fetchSessions).mock.calls.length).toBeGreaterThan(0)
  })
})

// test_sidebar_pin_icon_hidden_mobile
// Traces to: wave0-brand-design-spec.md Scenario: Pin icon hidden on phone breakpoint (US-5 AC7, FR-015)
// Sidebar hotfix: the brand row's keep-open control is the pin toggle
// (PushPinSimple), wide windows only. The old Hide sidebar button is gone —
// hiding is Cmd/Ctrl+B; showing (hamburger or shortcut) never pins.
describe('Sidebar — pin control visibility and behaviour', () => {
  // This file's module-level matchMedia stub answers matches:true (wide).
  // The narrow tests below swap in a matches:false stub for the duration —
  // and afterEach restores the wide stub, because a leaked narrow stub would
  // flip canPin to false for every later describe in this file.
  function mockMatchMedia(matches: boolean) {
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches,
        media: query,
        onchange: null,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    })
  }
  afterEach(() => {
    mockMatchMedia(true)
  })

  it('shows Pin sidebar on a wide window while the sidebar is open and unpinned', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    const pinBtn = screen.getByRole('button', { name: 'Pin sidebar' })
    expect(pinBtn).toBeTruthy()
    // Not pinned: regular weight, not pressed.
    expect(pinBtn.getAttribute('aria-pressed')).toBe('false')
    expect(screen.queryByRole('button', { name: 'Unpin sidebar' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Hide sidebar' })).toBeNull()
  })

  it('shows Unpin sidebar while the sidebar is pinned on a wide window', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: true }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    const unpinBtn = screen.getByRole('button', { name: 'Unpin sidebar' })
    expect(unpinBtn).toBeTruthy()
    // Pinned: pressed state on, no separate Pin label.
    expect(unpinBtn.getAttribute('aria-pressed')).toBe('true')
    expect(screen.queryByRole('button', { name: 'Pin sidebar' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Hide sidebar' })).toBeNull()
  })

  it('renders no pin control below 1024px — the sidebar is always an overlay there', () => {
    mockMatchMedia(false)
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    expect(screen.queryByRole('button', { name: 'Pin sidebar' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Unpin sidebar' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Hide sidebar' })).toBeNull()
  })

  it('clicking Pin sidebar pins and keeps the sidebar open', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    fireEvent.click(screen.getByRole('button', { name: 'Pin sidebar' }))
    expect(useSidebarStore.getState().isPinned).toBe(true)
    expect(useSidebarStore.getState().isOpen).toBe(true)
  })

  it('clicking Unpin sidebar unpins but leaves the sidebar open, so a later click outside can close it', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: true }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    fireEvent.click(screen.getByRole('button', { name: 'Unpin sidebar' }))
    expect(useSidebarStore.getState().isPinned).toBe(false)
    expect(useSidebarStore.getState().isOpen).toBe(true)
  })
})

// Traces to: wave0-brand-design-spec.md Scenario: Pinned sidebar stays open on nav (US-5 AC6, FR-014)
describe('Sidebar — pinned mode rendering', () => {
  it('renders pinned sidebar as aside element', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: true }) })
    const { container } = render(<Sidebar />, { wrapper: makeWrapper() })

    // Pinned mode renders a permanent aside (not inside AnimatePresence).
    // The old test looked for 'aside.hidden.md:flex' — that CSS class no longer exists;
    // the component uses JS conditional rendering (effectivelyPinned) instead.
    // We now verify that pinned sidebar content is present in the document.
    expect(container.querySelector('aside')).not.toBeNull()
    expect(container.querySelector('nav[aria-label="Main navigation"]')).not.toBeNull()
  })
})

// ── sprint/258 — Connectors nav item ──────────────────────────────────────────
// Traces to: sprint/258-jun-2026 — Sidebar "Connectors" nav item + /connectors route.

describe('Sidebar — Connectors nav item (sprint/258)', () => {
  it('renders a "Connectors" nav link pointing to /connectors', () => {
    // Content test: the Connectors item is present and links to the correct route.
    //
    // Note: The Sidebar.test.tsx Link mock renders <a href={to}> where to="/connectors".
    // In the real app, TanStack Router HashRouter renders "/#/connectors" — the mock
    // uses the plain route path. We assert on href="/connectors" to match the mock.
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    const { container } = render(<Sidebar />, { wrapper: makeWrapper() })

    // The label text must be "Connectors".
    expect(screen.getByText('Connectors')).toBeTruthy()

    // The anchor element must have href="/connectors" (mock renders to= as href).
    const link = container.querySelector('a[href="/connectors"]') as HTMLAnchorElement | null
    expect(link).not.toBeNull()
  })

  it('Connectors link is NOT rendered when sidebar is closed', () => {
    // Differentiation test: nav items only appear in the open sidebar.
    act(() => { useSidebarStore.setState({ isOpen: false, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    expect(screen.queryByText('Connectors')).toBeNull()
  })
})

// ── Wave 2b — Archive section (F7-F06) ────────────────────────────────────────
// Traces to: project-task-management-level1-spec.md line 1033 (FR-029)
//            A8: Archive section as collapsible "▸ Archive" at bottom of sidebar Projects area; hidden by default

describe('Sidebar — Archive section (F7-F06)', () => {
  it('Archive toggle button is present but archived projects not shown by default', () => {
    // BDD: Given sidebar is open
    // BDD: When rendered with no interaction
    // BDD: Then the "Archive" toggle button exists (it is always rendered) but expanded=false
    // Traces to: project-task-management-level1-spec.md line 1033 — "hidden by default"
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    // The Archive toggle button is always present in the DOM
    const archiveToggle = screen.getByRole('button', { name: /archive/i })
    expect(archiveToggle).toBeTruthy()

    // It must NOT be expanded by default
    expect(archiveToggle.getAttribute('aria-expanded')).toBe('false')
  })

  it('Archive section shows archived project names when toggle is clicked', async () => {
    // BDD: Given sidebar is open and there is one archived project "Old Project"
    // BDD: When user clicks the Archive toggle button
    // BDD: Then "Old Project" appears in the sidebar
    // Traces to: project-task-management-level1-spec.md line 1033 (FR-029 — archived projects shown in sidebar section)

    // Active-projects query returns empty; archived-projects query returns one project.
    // fetchWorkspaces is called with { status: 'active' } for the main list and
    // { status: 'archived' } for the archive section (enabled only after archiveOpen=true).
    vi.mocked(fetchWorkspaces).mockImplementation((params?: { status?: string }) => {
      if (params?.status === 'archived') {
        return Promise.resolve([
          {
            revision: '0'.repeat(64),
            id: 'p-archived',
            name: 'Old Project',
            status: 'archived',
            pinned: false,
            pin_order: 0,
            task_count: 0,
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
          },
        ])
      }
      return Promise.resolve([])
    })

    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    // Each test needs a fresh QueryClient so the archived-projects query is not cached.
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={queryClient}><Sidebar /></QueryClientProvider>
    )

    // Differentiation test — before clicking, "Old Project" must NOT be visible
    expect(screen.queryByText('Old Project')).toBeNull()

    // Click the Archive toggle to expand the section
    const archiveToggle = screen.getByRole('button', { name: /archive/i })
    act(() => { fireEvent.click(archiveToggle) })

    // Content test — "Old Project" must now appear after the query resolves
    await waitFor(() => {
      expect(screen.getByText('Old Project')).toBeTruthy()
    })

    // The toggle must now show aria-expanded=true
    expect(archiveToggle.getAttribute('aria-expanded')).toBe('true')
  })
})


// ── Bottom section: Notifications + Profile ────────────────────────────────────
// Traces to: feat/0.1.0-uat-fixes — sidebar bottom section (notifications + profile)

describe('Sidebar — username popup: Notifications', () => {
  it('renders a Notifications item in the username popup', async () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    await openUserMenu()
    // Radix DropdownMenuItem doesn't forward data-testid; query by text
    expect(screen.getByText('Notifications')).toBeTruthy()
  })

  it('does not show the unread badge when unreadCount is 0', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    // unreadCount is 0 in the mock — the badge must not appear on the trigger
    expect(screen.queryByTestId('sidebar-notification-badge')).toBeNull()
  })

  it('Notifications item does not throw when clicked', async () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    await openUserMenu()
    const notifItem = screen.getByText('Notifications')
    expect(() => act(() => { fireEvent.click(notifItem) })).not.toThrow()
  })
})

// Removed with the sidebar session accordion (agent-first navigation).
// Those cases asserted session titles, "More…", a workspace-level New chat,
// heartbeat-first ordering, an HB badge, accordion delete-absence, and the
// ADR-057 parent/delegate tree. The sidebar now lists eligible main agents
// (FR-001, FR-003), not session rows. Extras start only from the agent-row
// action (FR-005; Sidebar.agentRows.test.tsx). Session titles, per-row
// status, and parent/helper nesting live in the Sessions view (FR-006,
// FR-026, FR-030, BDD-08.2). The case "sessions are absent before expand"
// passed only because it queried a session title the sidebar no longer
// renders, so it was removed with them rather than left as a vacuous green.


describe('Sidebar — username popup: User + Sign out', () => {
  it('renders the username on the trigger button', () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    const trigger = screen.getByTestId('sidebar-profile-trigger')
    expect(trigger.textContent).toContain('testuser')
  })

  it('renders Sign out in the popup when opened', async () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    await openUserMenu()
    expect(screen.getByText('Sign out')).toBeTruthy()
  })
})

// ── D8: stale sidebar backdrop swallows the first click ─────────────────────
// Traces to: UAT v0.1.1 D7 findings — the Usage/Profile/Settings items in the
// profile popup never called the sidebar store's close(), unlike every other
// nav link (Library items :626-628, workspace rows :596-600/:466-467, and the
// dropdown's own Notifications item :679). Radix always closes the DROPDOWN
// itself on select, but the SIDEBAR's own `isOpen` stayed true, so the
// full-viewport `aria-hidden` backdrop (Sidebar.tsx, z-30, invisible — "no
// background dimming") kept rendering over the page the user just navigated
// to, and its onClick=close() silently swallowed the very next click
// anywhere on that page (including on a target control), before finally
// closing the (already-hidden) backdrop.
describe('Sidebar — D8: profile-menu Usage/Profile/Settings close the (unpinned) sidebar on select', () => {
  it.each(['Usage', 'Profile', 'Settings'])(
    'clicking "%s" in the profile menu closes the overlay sidebar (isOpen -> false) when unpinned',
    async (label) => {
      act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
      render(<Sidebar />, { wrapper: makeWrapper() })
      await openUserMenu()

      const item = screen.getByRole('button', { name: label })
      expect(useSidebarStore.getState().isOpen).toBe(true)
      act(() => { fireEvent.click(item) })

      // D8 fix: close() must fire — on the unfixed code isOpen stays true,
      // which is exactly what leaves the invisible backdrop covering the
      // newly-navigated-to page and swallowing the next click.
      expect(useSidebarStore.getState().isOpen).toBe(false)
    },
  )

  // NON-DISCRIMINATING GUARD (test-coverage gate on fix/uat-v0.1.1-defects,
  // GAP 5) — flagged honestly rather than left looking like proof, per the
  // AgentProfile.test.tsx "reachability probe" convention (see that file's
  // "Finding A" describe block for the same pattern applied to a different
  // fix).
  //
  // What this asserts: after clicking Usage/Profile/Settings while PINNED,
  // `isOpen` is still `true`.
  //
  // Why it can't tell the fix apart from its own absence: on TODAY's fixed
  // code, each item's `onSelect={() => { if (!effectivelyPinned) close() }}`
  // (Sidebar.tsx ~690-707) is reached and correctly SKIPS `close()` because
  // `effectivelyPinned` is true — `isOpen` stays `true` as an intended
  // outcome. But on the PRE-D8 code this test is meant to guard against, these
  // three items had NO `onSelect` prop at all (see the sibling "unpinned"
  // it.each above and its own D8 header comment) — `close()` was never
  // reachable in ANY pin state, so `isOpen` ALSO stays `true`, for a
  // completely unrelated reason (the handler doesn't exist, not "the handler
  // ran and correctly declined to act"). Both code paths produce the
  // identical `isOpen === true` outcome this test checks, so it passes
  // vacuously on the broken code too — it is a reachability/regression-shape
  // sanity check, not evidence the pinned-guard branch itself executes.
  //
  // Why it can't be strengthened from here: the ONLY observable effect of
  // these items' `onSelect` in production is the guarded `close()` call
  // itself (confirmed by reading Sidebar.tsx ~690-707) — no toast, no store
  // write, no distinguishable call, is made either way. The `Link` child
  // navigates via its own `href` regardless of whether `onSelect` exists at
  // all (this file's `@tanstack/react-router` mock, ~line 48, renders a
  // plain `<a href>` with no `onSelect` wiring), so asserting on navigation
  // doesn't discriminate either. Making this test load-bearing would require
  // a production-code change to add a distinguishable side effect inside the
  // guard — out of qa-lead's test-only scope; flagging here for
  // frontend-lead rather than leaving a false sense of coverage. The
  // "unpinned" it.each immediately above IS fully discriminating (it fails
  // outright on the pre-D8 code, since `isOpen` stays `true` there instead of
  // flipping to `false`) and is what actually protects the D8 fix.
  it.each(['Usage', 'Profile', 'Settings'])(
    'NON-DISCRIMINATING: clicking "%s" in the profile menu leaves isOpen=true while PINNED (guarded-skip and never-wired-at-all are indistinguishable here — see comment above)',
    async (label) => {
      // canPin is true in this test file's matchMedia stub, so isPinned:true
      // means effectivelyPinned:true — the `if (!effectivelyPinned) close()`
      // guard must skip close() here (mirrors the existing Notifications /
      // Library-link / workspace-row convention for pinned mode).
      act(() => { useSidebarStore.setState({ isOpen: true, isPinned: true }) })
      render(<Sidebar />, { wrapper: makeWrapper() })
      await openUserMenu()

      const item = screen.getByRole('button', { name: label })
      act(() => { fireEvent.click(item) })

      expect(useSidebarStore.getState().isOpen).toBe(true)
    },
  )
})

// ── FR-020 (grafted from hotfix/v0.1.1): sign-out revokes the server session
// before clearing local state ──────────────────────────────────────────────
describe('Sidebar — FR-020 sign-out calls server logout before local teardown', () => {
  it('calls logout(), then clearAuth(), then navigates to /login, in that order', async () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    const { useAuthStore } = await import('@/store/auth')
    const clearAuthMock = useAuthStore.getState().clearAuth as ReturnType<typeof vi.fn>
    clearAuthMock.mockClear()

    const signOutBtn = screen.getByRole('button', { name: 'Sign out' })
    await act(async () => {
      fireEvent.click(signOutBtn)
      // Flush the logout().catch().finally() microtask chain.
      await new Promise((resolve) => setTimeout(resolve, 0))
    })

    expect(logout).toHaveBeenCalledOnce()
    expect(clearAuthMock).toHaveBeenCalledOnce()
    expect(mockNavigate).toHaveBeenCalledWith({ to: '/login' })

    // Order matters: a client-side-only teardown would leave the
    // omnipus-session cookie valid and replayable (spec S14).
    const logoutOrder = vi.mocked(logout).mock.invocationCallOrder[0]
    const clearAuthOrder = clearAuthMock.mock.invocationCallOrder[0]
    const navigateOrder = mockNavigate.mock.invocationCallOrder[0]
    expect(logoutOrder).toBeLessThan(clearAuthOrder)
    expect(clearAuthOrder).toBeLessThan(navigateOrder)
  })

  it('still clears local state and navigates when the server logout call fails (best-effort, never stuck)', async () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    const { useAuthStore } = await import('@/store/auth')
    const clearAuthMock = useAuthStore.getState().clearAuth as ReturnType<typeof vi.fn>
    clearAuthMock.mockClear()
    vi.mocked(logout).mockRejectedValueOnce(new Error('network unavailable'))

    const signOutBtn = screen.getByRole('button', { name: 'Sign out' })
    await act(async () => {
      fireEvent.click(signOutBtn)
      await new Promise((resolve) => setTimeout(resolve, 0))
    })

    expect(clearAuthMock).toHaveBeenCalledOnce()
    expect(mockNavigate).toHaveBeenCalledWith({ to: '/login' })
  })

  // Landing-race bugfix: a manual "Sign out" must drop the query cache too
  // (mirrors forceLogout()'s queryClient.clear() in authLogout.ts, covered
  // separately in authLogout.test.ts) — otherwise a later sign-in on the
  // same tab could silently reuse this session's cached data (e.g. the
  // workspaces list — see DefaultWorkspaceRedirect.tsx's shared
  // workspacesQueryKeys entry) for as long as its staleTime window allows.
  it('clears the query cache on sign-out, so a later sign-in cannot reuse this session\'s cached data', async () => {
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    const { Wrapper, queryClient } = makeWrapperWithClient()
    render(<Sidebar />, { wrapper: Wrapper })

    // Seed an arbitrary cache entry — stands in for any session-scoped query
    // (workspaces, sessions, agents, ...) that could otherwise ride into a
    // subsequent sign-in.
    act(() => { queryClient.setQueryData(['test-cache-key'], 'stale-value') })
    expect(queryClient.getQueryData(['test-cache-key'])).toBe('stale-value')

    const signOutBtn = screen.getByRole('button', { name: 'Sign out' })
    await act(async () => {
      fireEvent.click(signOutBtn)
      await new Promise((resolve) => setTimeout(resolve, 0))
    })

    expect(queryClient.getQueryData(['test-cache-key'])).toBeUndefined()
  })
})

// ── God Mode pill (founder decision 2026-09-25) ──────────────────────────────
//
// The pill in the sidebar brand row replaces the deleted app-wide
// GodModeActiveBanner. Founder ruling 2026-09-25 (revision 2): RED when
// god-mode is on, INVISIBLE in every other state — off, unknown (fetch
// error), loading, dev_mode_bypass. There is no amber/unknown variant
// anywhere. Clicking navigates to Settings → Gateway at the God Mode control
// (?focus=god-mode scrolls to + focuses it); the pill never toggles god-mode
// itself (that keeps its step-up gate in GodModeControl).
describe('Sidebar — God Mode pill (2026-09-25)', () => {
  beforeEach(() => {
    // This file has no file-level clearAllMocks, so calls (and
    // mockResolvedValue overrides) from earlier describes would otherwise
    // leak in. clearAllMocks clears call history only — factory-set
    // implementations survive — then the defaults are re-pinned below.
    vi.clearAllMocks()
    vi.mocked(fetchAppState).mockResolvedValue({
      onboarding_complete: true,
      dev_mode_bypass: false,
      identity: { mode: 'platform', edition: 'hosted', signed_in: true },
    } as never)
    vi.mocked(fetchGodMode).mockResolvedValue({
      enabled: false,
      available: true,
      supported: true,
      persisted: false,
    })
  })

  it('renders the red pill in the brand row when god-mode is on', async () => {
    vi.mocked(fetchGodMode).mockResolvedValue({
      enabled: true,
      available: true,
      supported: true,
      persisted: true,
    })
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    const pill = await screen.findByTestId('sidebar-god-mode-pill')
    expect(pill).toHaveTextContent('God Mode')
    expect(pill).toHaveAttribute('aria-label', 'God Mode is on — open settings to turn it off')
  })

  it('renders nothing when god-mode is off', async () => {
    // The pill lives inside the sidebar content — open the overlay so it
    // actually mounts (the file-level beforeEach resets the store closed).
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })
    await waitFor(() => expect(fetchGodMode).toHaveBeenCalled())
    expect(screen.queryByTestId('sidebar-god-mode-pill')).not.toBeInTheDocument()
  })

  // Founder ruling 2026-09-25 (revision 2), pinning the deleted unknown
  // variant's absence: a fetch failure must render NOTHING — no amber "God
  // Mode ?" pill. This deliberately supersedes the deleted banner's
  // "never silence an unknown status" property for this indicator.
  it('renders nothing when the status fetch fails — no unknown variant (2026-09-25 ruling)', async () => {
    vi.mocked(fetchGodMode).mockRejectedValue(new Error('network error'))
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    await waitFor(() => expect(fetchGodMode).toHaveBeenCalled())
    expect(screen.queryByTestId('sidebar-god-mode-pill')).not.toBeInTheDocument()
    expect(screen.queryByTestId('sidebar-god-mode-unknown')).not.toBeInTheDocument()
    expect(screen.queryByText('God Mode ?')).not.toBeInTheDocument()
  })

  it('renders nothing under dev_mode_bypass and never fires the doomed god-mode request', async () => {
    vi.mocked(fetchAppState).mockResolvedValue({
      onboarding_complete: true,
      dev_mode_bypass: true,
      identity: { mode: 'platform', edition: 'hosted', signed_in: true },
    } as never)
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    await waitFor(() => expect(fetchAppState).toHaveBeenCalled())
    expect(fetchGodMode).not.toHaveBeenCalled()
    expect(screen.queryByTestId('sidebar-god-mode-pill')).not.toBeInTheDocument()
    expect(screen.queryByTestId('sidebar-god-mode-unknown')).not.toBeInTheDocument()
  })

  it('clicking the pill navigates to Settings → Gateway at the God Mode control and closes the overlay sidebar', async () => {
    vi.mocked(fetchGodMode).mockResolvedValue({
      enabled: true,
      available: true,
      supported: true,
      persisted: true,
    })
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: false }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    const pill = await screen.findByTestId('sidebar-god-mode-pill')
    // The Gateway tab is the target and ?focus=god-mode lands the operator
    // on the control (scroll + focus) — the GodModeControl switch lives
    // there. URLSearchParams keeps insertion order: tab, then focus.
    expect(pill).toHaveAttribute('href', '/settings?tab=gateway&focus=god-mode')

    fireEvent.click(pill)
    // Overlay discipline shared with every other sidebar nav affordance:
    // navigating from the open overlay closes it.
    expect(useSidebarStore.getState().isOpen).toBe(false)
  })

  it('clicking the pill from a pinned sidebar leaves the panel open', async () => {
    vi.mocked(fetchGodMode).mockResolvedValue({
      enabled: true,
      available: true,
      supported: true,
      persisted: true,
    })
    // matchMedia is mocked matches:true → canPin=true → truly pinned.
    act(() => { useSidebarStore.setState({ isOpen: true, isPinned: true }) })
    render(<Sidebar />, { wrapper: makeWrapper() })

    const pill = await screen.findByTestId('sidebar-god-mode-pill')
    fireEvent.click(pill)
    expect(useSidebarStore.getState().isOpen).toBe(true)
  })
})
