import { useEffect, useCallback, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { motion, AnimatePresence } from 'framer-motion'
import {
  PlugsConnected,
  PuzzlePiece,
  Buildings,
  ChartBar,
  Gear,
  PushPinSimple,
  SignOut,
  Plus,
  Tray,
  CaretDown,
  CaretRight,
  MagnifyingGlass,
  WarningCircle,
  ArrowClockwise,
  UserCircle,
  Files,
  FolderOpen,
  Package,
} from '@phosphor-icons/react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useSidebarStore, isSidebarOverlayOpen, SIDEBAR_PIN_BREAKPOINT } from '@/store/sidebar'
import { useAuthStore } from '@/store/auth'
import { useUiStore } from '@/store/ui'
import { leaveGateThen } from '@/components/panel-shell/leaveGate'
import { useNotificationsStore } from '@/store/notifications'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { fetchWorkspaces, createWorkspace, workspacesQueryKeys, fetchSessions, fetchAgents, logout } from '@/lib/api'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { currentIdentityMode } from '@/lib/api/identityMode'
import { logError } from '@/lib/telemetry'
import type { Workspace } from '@/lib/api'
import { WorkspaceAgentList } from './sidebar/WorkspaceAgentList'
import { OmnipusEntry } from './sidebar/OmnipusEntry'
import type { RosterState } from './sidebar/workspaceRoster'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { cn, isEditableEventTarget } from '@/lib/utils'
import { Wordmark } from '@/components/shared/Wordmark'
import { GodModeSidebarPill } from './GodModeIndicators'

// Assets — reusable, cross-workspace resources (library-spec.md D-7 rename:
// this section used to be titled "Library"; that name now belongs to the new
// file-explorer nav entry below it, so the SECTION was renamed to avoid the
// two meaning different things under the same label).
// (Per-workspace work — chat, tasks, calendar, team — lives inside the
// workspace tabs, not the sidebar.)
// No "Agents" entry (omnipus-system-agent FR-108): there is no Agents screen;
// a workspace's Team is the home of its agents.
const ASSET_ITEMS = [
  { to: '/skills', label: 'Skills & Tools', Icon: PuzzlePiece },
  { to: '/connectors', label: 'Connectors', Icon: PlugsConnected },
  // Export & Import (#1967 B1): self-hosted edition only, hidden while the
  // edition is not yet known (fail closed).
  { to: '/export-import', label: 'Export & Import', Icon: Package, localOnly: true },
] as const

const PROJECT_COLLAPSE_THRESHOLD = 5

// Focus-trap query selector for the overlay sidebar (Task 1, FW-3). Kept
// module-level — it's static and reused on every open/keydown.
const SIDEBAR_FOCUSABLE_SELECTOR =
  'a[href], button:not([disabled]), input:not([disabled]), textarea:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])'

// US-5: Sidebar — overlay default, pin option, Framer Motion, Zustand
export function Sidebar() {
  const { isOpen, isPinned, close, open, pin, unpin, hide } = useSidebarStore()
  const location = useLocation()
  const navigate = useNavigate()
  const { activeWorkspaceId, setActiveWorkspaceId } = useWorkspacesStore()

  const { toggleNotificationPanel } = useUiStore()
  const unreadCount = useNotificationsStore((s) => s.unreadCount)
  const username = useAuthStore((s) => s.username)

  const queryClient = useQueryClient()
  const [projectsExpanded, setProjectsExpanded] = useState(false)
  const [archiveOpen, setArchiveOpen] = useState(false)

  // Inline workspace creation — name-only, edited directly in the list.
  const [creatingWorkspace, setCreatingWorkspace] = useState(false)
  const [newWorkspaceName, setNewWorkspaceName] = useState('')
  const createWorkspaceMut = useMutation({
    mutationFn: (name: string) => createWorkspace({ name }),
    onSuccess: (ws) => {
      // Seed the active-list cache with the created workspace SYNCHRONOUSLY
      // before navigating — WorkspaceTabContainer resolves the workspace from
      // this cache, and an invalidate alone refetches asynchronously (the
      // container would look up the id in the stale list and render
      // "Workspace not found"). Note: keys must match exactly — the list is
      // cached under {status:'active'}; a bare list() key matches nothing.
      queryClient.setQueryData<Workspace[]>(
        workspacesQueryKeys.list({ status: 'active' }),
        (old) => (old ? [...old, ws] : [ws]),
      )
      // Background refetch for canonical ordering/fields ('workspaces' prefix
      // matches every params variant).
      queryClient.invalidateQueries({ queryKey: ['workspaces'] })
      setCreatingWorkspace(false)
      setNewWorkspaceName('')
      setActiveWorkspaceId(ws.id)
      navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: ws.id } })
    },
    onError: (err) => {
      useUiStore.getState().addToast({
        message: err instanceof Error ? err.message : 'Could not create workspace',
        variant: 'error',
      })
    },
  })
  const commitCreateWorkspace = () => {
    const name = newWorkspaceName.trim()
    if (!name || createWorkspaceMut.isPending) return
    createWorkspaceMut.mutate(name)
  }

  // Track whether the viewport is wide enough to allow pinning (≥1024px).
  const [canPin, setCanPin] = useState<boolean>(
    () => window.matchMedia(`(min-width: ${SIDEBAR_PIN_BREAKPOINT}px)`).matches
  )

  // The sidebar is effectively pinned only when the viewport allows it.
  // Declared early so all hooks below can reference it.
  const effectivelyPinned = isPinned && canPin
  const isVisible = effectivelyPinned || isOpen

  // Track when overlay sidebar was open so we can return focus to the hamburger on close
  const wasOverlayOpenRef = useRef(false)

  const handleLogout = useCallback(() => {
    // FR-020 (grafted from hotfix/v0.1.1): revoke the session server-side
    // BEFORE clearing local state — client-side clearing alone would leave
    // the omnipus-session cookie valid and replayable. Best-effort: proceed
    // to local teardown even if the network call fails (e.g. offline), so
    // the user is never stuck.
    void logout().catch((err) => {
      // The user is signing out regardless (see comment above) — but a
      // server-side revoke failure must not vanish silently. Log it so an
      // operator can spot a cookie that stayed valid server-side.
      logError({ event: 'logoutRevokeFailed', error: String(err) })
    }).finally(() => {
      useAuthStore.getState().clearAuth()
      // Drop every cached query/mutation along with the session — otherwise
      // a subsequent login (same tab, possibly a different user) can ride
      // this session's cached workspaces/sessions/agents data for as long as
      // its staleTime window allows. Mirrors forceLogout()'s own
      // queryClient.clear() (src/lib/authLogout.ts) for the involuntary path;
      // this is the deliberate manual "Sign out" path, which calls
      // clearAuth()/navigate() directly rather than forceLogout() so it never
      // shows the involuntary-logout banner (D2 fix #3) — but it needs the
      // same cache teardown.
      queryClient.clear()
      navigate({ to: '/login' })
    })
  }, [navigate, queryClient])

  // Workspaces query — refetch every 30s
  const {
    data: projects = [],
    isLoading: projectsLoading,
    isError: projectsError,
    isSuccess: projectsSuccess,
    isPaused: projectsPaused,
  } = useQuery({
    ...activeWorkspacesQueryOptions,
    staleTime: 30_000,
    refetchInterval: 30_000,
  })

  // Archived workspaces query — only enabled when archive section is open
  const {
    data: archivedProjects = [],
    isError: archivedError,
    refetch: refetchArchived,
  } = useQuery({
    queryKey: workspacesQueryKeys.list({ status: 'archived' }),
    queryFn: () => fetchWorkspaces({ status: 'archived' }),
    enabled: archiveOpen,
    staleTime: 30_000,
  })

  // Sessions + agents — used by the workspace accordion's expanded session list.
  // ADR-052 FR-036: verifier-role adjudication sessions (type "verifier")
  // MUST stay hidden from this list — GET /sessions defaults to excluding
  // them (include_verifier=false) unless the caller explicitly opts in.
  // fetchSessions() below is called with NO 3rd (opts) argument — the
  // includeVerifier opt-in exists on the signature (UsageScreen uses it)
  // but is intentionally omitted here, so this stays the excluded default
  // by construction — do not add it.
  const { data: allSessions = [], isError: sessionsError, data: sessionsData } = useQuery({
    queryKey: ['sessions'],
    queryFn: () => fetchSessions(),
    staleTime: 15_000,
    // done can precede the server's lifecycle commit; frames alone cannot
    // keep a mounted row fresh after that last signal.
    refetchInterval: isVisible ? 15_000 : false,
  })
  const agentsQuery = useQuery({
    queryKey: ['agents'],
    queryFn: fetchAgents,
    staleTime: 30_000,
  })
  const agents = agentsQuery.data ?? []
  const rosterState: RosterState = agentsQuery.isError
    ? (agentsQuery.data ? 'failed-stale-cache' : 'failed-no-cache')
    : 'fresh'

  // Workspace accordion expansion state. Seeded with the active workspace so
  // the one the user is already in opens without an extra click; the lazy
  // initializer runs once at mount only, so it never overrides a collapse the
  // user made afterward.
  const [expandedWorkspaceIds, setExpandedWorkspaceIds] = useState<Set<string>>(
    () => new Set(activeWorkspaceId ? [activeWorkspaceId] : []),
  )
  const toggleWorkspaceExpansion = useCallback((workspaceId: string) => {
    setExpandedWorkspaceIds((prev) => {
      const next = new Set(prev)
      if (next.has(workspaceId)) {
        next.delete(workspaceId)
      } else {
        next.add(workspaceId)
      }
      return next
    })
  }, [])
  // One-shot expand when the active workspace actually CHANGES (not on every
  // render) — gated on the dependency array, so it never re-fires just
  // because something else caused Sidebar to re-render. That gate is what
  // lets a deliberate manual collapse of the still-active workspace survive:
  // nothing re-adds it to the set until activeWorkspaceId moves to a
  // different id. The previously-active workspace is only ever ADDED to,
  // never removed from, the set, so switching workspaces never collapses the
  // one just left.
  const prevActiveWorkspaceIdRef = useRef(activeWorkspaceId)
  useEffect(() => {
    const prevId = prevActiveWorkspaceIdRef.current
    prevActiveWorkspaceIdRef.current = activeWorkspaceId
    if (!activeWorkspaceId || activeWorkspaceId === prevId) return
    setExpandedWorkspaceIds((prev) => {
      if (prev.has(activeWorkspaceId)) return prev
      const next = new Set(prev)
      next.add(activeWorkspaceId)
      return next
    })
  }, [activeWorkspaceId])

  // Inbox workspace (is_default: true) always appears first; other workspaces: pinned then unpinned.
  const inboxProject = projects.find((p) => p.is_default)
  const nonInboxProjects = projects.filter((p) => !p.is_default)
  const pinnedProjects = nonInboxProjects.filter((p) => p.pinned)
  const unpinnedProjects = nonInboxProjects.filter((p) => !p.pinned)
  const hasMore = unpinnedProjects.length > PROJECT_COLLAPSE_THRESHOLD
  const visibleUnpinned = projectsExpanded
    ? unpinnedProjects
    : unpinnedProjects.slice(0, PROJECT_COLLAPSE_THRESHOLD)
  // Inbox always first, then pinned, then visible unpinned
  const visibleProjects = [
    ...(inboxProject ? [inboxProject] : []),
    ...pinnedProjects,
    ...visibleUnpinned,
  ]

  // Cmd+B / Ctrl+B follows the same Show action as the header hamburger and
  // the Hide action the keyboard still owns. Flipping only isOpen does
  // nothing visible on a docked wide window. When the sidebar is on screen,
  // the shortcut hides it and forgets the dock. When it is hidden, the
  // shortcut shows it — open() on any width; showing never pins (founder
  // decision, sidebar hotfix: pinning is the in-sidebar control's click).
  // The shortcut belongs to the global gesture only outside editor
  // surfaces — a rich-text editor (Tiptap in the Mail draft editor + Mail
  // compose dialog, AssistantUI's composer, etc.) owns its own keymap
  // (Mod-b = bold, Mod-i = italic, Mod-k = link, ...) and must not lose
  // keystrokes to it. Only the Mod+B branch checks editable targets;
  // Escape still closes the overlay from a focused editor or any other
  // control, and does not forget a saved dock.
  const handleKeydown = useCallback(
    (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key === 'b' && !isEditableEventTarget(e.target)) {
        e.preventDefault()
        if (isVisible) hide()
        else open()
      }
      // Escape closes the overlay — but only when no dismissable layer
      // inside the sidebar has already consumed the key. Radix's
      // DismissableLayer (the row's ⋯ menu, the profile menu, dialogs,
      // popovers) handles Escape from a document-level CAPTURE keydown:
      // the topmost layer closes and calls event.preventDefault() BEFORE
      // this window-level bubble listener sees the key, so a
      // defaultPrevented Escape means "a layer above this sidebar just
      // dismissed" and the overlay must stay open. Closing here too would
      // animate the whole sidebar out under an Escape that was only ever
      // meant to dismiss the menu (CI job 114998058497, sidebar-agent-row-menu
      // e2e D8). Same pattern as panel-shell/panelEscape.ts
      // (shouldClosePanelOnEscape). With nothing else open, no layer
      // preventDefaults, and Escape closes the overlay as before. A docked
      // wide sidebar is not an overlay, so Escape leaves it; below 1024px a
      // saved dock is not on screen, and close() drops the overlay without
      // clearing that dock.
      //
      // R3 N6: the "overlay is open" half of the condition is the SHARED
      // isSidebarOverlayOpen predicate, not this component's render state —
      // useCancelState's global cancel handler stands down on the very same
      // predicate, so the two Escape owners read one source of truth and
      // cannot disagree about who owns a keypress (the handler must never
      // cancel a streaming turn while this overlay is the top surface).
      // With the cancel handler standing down, the Escape arrives here NOT
      // defaultPrevented, and only the sidebar closes.
      if (e.key === 'Escape' && !e.defaultPrevented && isSidebarOverlayOpen()) {
        close()
      }
    },
    [isVisible, hide, open, close]
  )

  // Track when the viewport crosses the pin breakpoint.
  // We do NOT call unpin() here — the user's pin preference is preserved.
  // effectivelyPinned = isPinned && canPin already suppresses pinned behaviour
  // at narrow viewports, and the preference is automatically restored on widen.
  useEffect(() => {
    const mq = window.matchMedia(`(min-width: ${SIDEBAR_PIN_BREAKPOINT}px)`)
    function handleChange(e: MediaQueryListEvent) {
      setCanPin(e.matches)
    }
    mq.addEventListener('change', handleChange)
    return () => mq.removeEventListener('change', handleChange)
  }, [setCanPin])

  useEffect(() => {
    window.addEventListener('keydown', handleKeydown)
    return () => window.removeEventListener('keydown', handleKeydown)
  }, [handleKeydown])

  // Return focus to hamburger when overlay sidebar closes (Task 4)
  useEffect(() => {
    const overlayOpen = isOpen && !effectivelyPinned
    if (wasOverlayOpenRef.current && !overlayOpen) {
      const hamburger = document.getElementById('sidebar-hamburger') as HTMLButtonElement | null
      hamburger?.focus()
    }
    wasOverlayOpenRef.current = overlayOpen
  }, [isOpen, effectivelyPinned])

  // Focus management for the overlay sidebar (Task 1, FW-3). The drawer
  // declares aria-modal="true" but is DOM-EARLIER than the main content —
  // without this effect, opening it via the hamburger left focus behind on
  // the hamburger itself, so Tab walked straight into the background content
  // the drawer had just covered. Fix: on open, move focus to the drawer's
  // first focusable control; while open, trap Tab/Shift+Tab inside the
  // drawer (wrap at both edges). Escape-to-close (handleKeydown above) and
  // restore-to-hamburger (the effect above) already cover the rest of the
  // WAI-ARIA modal dialog pattern.
  //
  // Queries the DOM by id rather than a ref: framer-motion's real
  // `motion.aside` forwards refs fine, but the test double used across this
  // file's specs is a plain function component that does not — id lookup
  // works identically against both.
  useEffect(() => {
    const overlayOpen = isOpen && !effectivelyPinned
    if (!overlayOpen) return undefined
    const panel = document.getElementById('sidebar-overlay-panel')
    if (!panel) return undefined

    const getFocusable = () =>
      Array.from(panel.querySelectorAll<HTMLElement>(SIDEBAR_FOCUSABLE_SELECTOR))

    // Move focus into the drawer — its first focusable control.
    getFocusable()[0]?.focus()

    function handleTrapKeydown(e: KeyboardEvent) {
      if (e.key !== 'Tab') return
      const items = getFocusable()
      if (items.length === 0) return
      const first = items[0]
      const last = items[items.length - 1]
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault()
        last.focus()
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault()
        first.focus()
      }
    }

    panel.addEventListener('keydown', handleTrapKeydown)
    return () => panel.removeEventListener('keydown', handleTrapKeydown)
  }, [isOpen, effectivelyPinned])

  // Sidebar content shared between pinned and overlay modes
  const sidebarContent = (
    <nav className="flex h-full flex-col" aria-label="Main navigation">
      {/* Brand row — wordmark only (no logo mark; the mark lives on login/
          onboarding/landing). 44px chrome row, no border-b (flat shell). */}
      <div className="flex items-center gap-[var(--space-2)] px-[var(--space-3)] h-chrome-header min-h-chrome-header shrink-0">
        <Wordmark className="text-base" />
        {/* God Mode pill (founder decision 2026-09-25) — replaces the old
            app-wide banner; renders nothing unless god-mode is live. Off,
            loading, unknown, fetch error and bypass all render nothing
            (revision 2 ruling: no unknown variant exists). See
            GodModeIndicators.tsx. */}
        <GodModeSidebarPill />
        {/* Search icon — opens the cross-workspace session search modal */}
        <IconButton
          onClick={() => useUiStore.getState().openSearchModal()}
          aria-label="Search sessions"
          title="Search sessions"
          className="h-auto w-auto ml-auto shrink-0 rounded p-[var(--space-1)] text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)]"
        >
          <MagnifyingGlass size={16} />
        </IconButton>
        {/* Pin toggle — icon-only in the brand row, where the old pin lived.
            Wide windows only (below 1024px the sidebar is always an overlay).
            Showing the sidebar — hamburger or Cmd/Ctrl+B — never pins; this
            is the only keep-open control. Unpin leaves the sidebar open so a
            following click outside closes it. */}
        {canPin && (
          <IconButton
            onClick={() => (isPinned ? unpin() : pin())}
            aria-label={isPinned ? 'Unpin sidebar' : 'Pin sidebar'}
            aria-pressed={isPinned}
            title={isPinned ? 'Unpin sidebar' : 'Pin sidebar'}
            className="h-auto w-auto shrink-0 rounded p-[var(--space-1)] text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)]"
          >
            <PushPinSimple size={16} weight={isPinned ? 'fill' : 'regular'} />
          </IconButton>
        )}
      </div>

      {/* Workspaces (primary, scrollable) */}
      {/* overscroll-contain: stop iOS scroll chaining — without it, hitting the
          end of the sidebar scroll drags the page itself up, leaving a gap at
          the bottom (the shell is fixed-position; the page should never move). */}
      <div className="flex-1 overflow-y-auto overscroll-contain py-[var(--space-2-5)]">
        {/* omnipus-system-agent FR-100/FR-101 (F:D15): the fixed Omnipus
            entry ABOVE the workspaces — one conversation, reachable from
            every workspace, opened without switching the active one. */}
        <OmnipusEntry
          workspaces={projects}
          workspacesLoading={projectsLoading}
          agents={agents}
          sessions={allSessions}
          sessionsStatus={sessionsError ? (sessionsData ? 'stale' : 'failed') : 'fresh'}
          onOpened={() => {
            if (!effectivelyPinned) close()
          }}
        />
        {/* Workspaces section. The old hidden `/`-to-filter input is removed —
            undiscoverable (no visual hint, focus-dependent) and a subset of
            what the search modal does; workspace lookup lives there now. */}
        <div className="mb-[var(--space-1)]" role="group" aria-label="Workspaces">
          {/* Section header */}
          <div className="flex items-center justify-between px-[var(--space-3)] py-[var(--space-1)]">
            <span className="text-[length:var(--type-caption-size)] font-semibold uppercase tracking-widest text-[var(--color-muted)]">
              Workspaces
            </span>
            <IconButton
              onClick={() => setCreatingWorkspace(true)}
              aria-label="New workspace"
              className="h-auto w-auto rounded p-[var(--space-0-5)] text-[var(--color-muted)] hover:text-[var(--color-secondary)] hover:bg-[var(--color-surface-2)]"
            >
              <Plus size={14} />
            </IconButton>
          </div>

          {/* Inline workspace creation — name is the only required field.
              + adds an editable row right in the list; Enter creates, Escape cancels. */}
          {creatingWorkspace && (
            <div className="flex items-center gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-1)]">
              <Buildings size={14} className="flex-shrink-0 text-[var(--color-muted)]" />
              <input tabIndex={0}
                autoFocus
                type="text"
                value={newWorkspaceName}
                onChange={(e) => setNewWorkspaceName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault()
                    commitCreateWorkspace()
                  } else if (e.key === 'Escape') {
                    // The field consumes its own Escape: preventDefault marks
                    // the key handled so the sidebar's window-level Escape
                    // handler (handleKeydown) stands down and the overlay
                    // stays open — cancelling the name must not also throw
                    // the whole sidebar away.
                    e.preventDefault()
                    setCreatingWorkspace(false)
                    setNewWorkspaceName('')
                  }
                }}
                onBlur={() => {
                  // Commit on blur if a name was typed; otherwise cancel quietly.
                  if (newWorkspaceName.trim()) commitCreateWorkspace()
                  else { setCreatingWorkspace(false); setNewWorkspaceName('') }
                }}
                placeholder="Workspace name…"
                aria-label="New workspace name"
                disabled={createWorkspaceMut.isPending}
                // border is --color-border, NOT --color-accent: the accent border
                // was permanent decoration meaning "you are editing", and the
                // global :focus-visible rule paints a gold outline 2px outside
                // it, so an autofocused field showed two concentric gold rings.
                // `outline-none` here does not prevent that — the global rule's
                // `:focus-visible:not([data-no-focus-ring])` outranks a single
                // utility class. With a neutral border the gold ring means one
                // thing only: this field has focus.
                className="flex-1 min-w-0 rounded border border-[var(--color-border)] bg-[var(--color-surface-1)] px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)] placeholder:text-[var(--color-muted)] disabled:opacity-50"
              />
            </div>
          )}

          {/* Failed or offline workspace loading uses the same status row. */}
          {(projectsError || projectsPaused) && (
            <div className="px-[var(--space-3)] py-[var(--space-1)] flex items-center gap-[var(--space-1)]">
              <WarningCircle size={14} className={cn(
                'flex-shrink-0',
                projectsPaused ? 'text-[var(--color-muted)]' : 'text-[var(--color-error)]',
              )} />
              <span className={cn(
                'text-[length:var(--type-utility-xs-size)] flex-1',
                projectsPaused ? 'text-[var(--color-muted)]' : 'text-[var(--color-error)]',
              )}>
                {projectsPaused
                  ? 'Offline — workspaces will load when you reconnect.'
                  : 'Could not load workspaces'}
              </span>
              {!projectsPaused && (
                <IconButton
                  onClick={() => Promise.all([
                    queryClient.invalidateQueries({
                      queryKey: workspacesQueryKeys.list({ status: 'active' }),
                      exact: true,
                    }),
                    queryClient.invalidateQueries({
                      queryKey: workspacesQueryKeys.list({ status: 'archived' }),
                      exact: true,
                    }),
                  ])}
                  aria-label="Retry loading workspaces"
                  className="h-auto w-auto rounded p-[var(--space-0-5)] text-[var(--color-muted)] hover:text-[var(--color-secondary)] hover:bg-[var(--color-surface-2)]"
                >
                  <ArrowClockwise size={12} />
                </IconButton>
              )}
            </div>
          )}

          {/* Loading skeleton */}
          {projectsLoading && (
            <div className="flex flex-col gap-[var(--space-1)] px-[var(--space-3)] py-[var(--space-1)]">
              {[1, 2, 3].map((i) => (
                <div
                  key={i}
                  className="h-7 rounded bg-[var(--color-surface-2)] animate-pulse"
                  style={{ width: `${60 + i * 12}%` }}
                />
              ))}
            </div>
          )}

          {/* Empty state */}
          {projectsSuccess && !projectsPaused && projects.length === 0 && (
            <div className="px-[var(--space-3)] py-[var(--space-1)]">
              <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">No workspaces yet — </span>
              <Button
                variant="link"
                onClick={() => setCreatingWorkspace(true)}
                className="text-[length:var(--type-utility-xs-size)] font-[var(--font-weight-regular)]"
              >
                New workspace
              </Button>
            </div>
          )}

          {/* Workspace list — name opens the workspace; chevron toggles the attention cue. Agent rows replace the old session accordion. */}
          {!projectsLoading && (
            <WorkspaceAgentList
              projects={visibleProjects}
              expandedIds={expandedWorkspaceIds}
              activeId={activeWorkspaceId}
              agents={agents}
              rosterState={rosterState}
              sessions={allSessions}
              onToggle={toggleWorkspaceExpansion}
              onOpen={(project) => {
                setActiveWorkspaceId(project.id)
                navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: project.id } })
                if (!effectivelyPinned) close()
              }}
              onOverlayClose={() => {
                if (!effectivelyPinned) close()
              }}
            />
          )}

          {/* Show more / less toggle */}
          {!projectsLoading && hasMore && (
            <Button
              variant="ghost"
              onClick={() => setProjectsExpanded((v) => !v)}
              className="h-auto w-full justify-start gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-1)] font-[var(--font-weight-regular)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] hover:text-[var(--color-secondary)] hover:bg-transparent"
            >
              {projectsExpanded
                ? 'Show fewer'
                : `${unpinnedProjects.length - PROJECT_COLLAPSE_THRESHOLD} more…`}
            </Button>
          )}

          {/* Archive section (Fix 9) */}
          <Button
            variant="ghost"
            onClick={() => setArchiveOpen((v) => !v)}
            className="h-auto w-full justify-start gap-[var(--space-1)] px-[var(--space-3)] py-[var(--space-1)] font-[var(--font-weight-regular)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] hover:text-[var(--color-secondary)] hover:bg-transparent mt-[var(--space-1)]"
            aria-expanded={archiveOpen}
          >
            {archiveOpen ? <CaretDown size={10} /> : <CaretRight size={10} />}
            Archive
          </Button>

          {archiveOpen && archivedError && (
            <div className="flex items-center justify-between gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-2)] text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
              <span>Could not load archived workspaces</span>
              <Button
                variant="link"
                onClick={() => refetchArchived()}
                className="p-0 h-auto flex-shrink-0 font-[var(--font-weight-regular)] text-[length:var(--type-utility-xs-size)]"
              >
                Retry
              </Button>
            </div>
          )}

          {archiveOpen && archivedProjects.map((project) => {
            return (
              <Button
                variant="ghost"
                key={project.id}
                onClick={() => {
                  setActiveWorkspaceId(project.id)
                  navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: project.id } })
                  if (!effectivelyPinned) close()
                }}
                className="h-auto w-full justify-start gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-2)] mx-0 font-[var(--font-weight-regular)] text-[length:var(--type-body-compact-size)] text-left opacity-70 text-[var(--color-secondary)] hover:bg-[var(--color-surface-2)]"
              >
                <Buildings size={14} className="flex-shrink-0 text-[var(--color-muted)]" />
                <span className="flex-1 truncate">{project.name}</span>
              </Button>
            )
          })}
        </div>

      </div>

      {/* Tiny divider between scrollable workspaces and fixed library items */}
      <div className="mx-[var(--space-3)] my-[var(--space-1)] border-t border-[var(--color-border)]" />

      {/* Assets section (fixed bottom — not scrollable): Agents / Skills &
          Tools / Connectors links, plus the Library file-explorer entry
          point (library-spec.md D-3 sidebar entry point → the virtual root,
          every workspace as a top-level node). Section header carries an
          icon people associate with files (operator decision, D-7). */}
      <div className="shrink-0 py-[var(--space-2)]" role="group" aria-label="Assets">
        <div className="flex items-center gap-[var(--space-1)] px-[var(--space-3)] py-[var(--space-1)] mb-[var(--space-0-5)]">
          <Files size={12} className="text-[var(--color-muted)]" aria-hidden="true" />
          <span className="text-[length:var(--type-caption-size)] font-semibold uppercase tracking-widest text-[var(--color-muted)]">
            Assets
          </span>
        </div>
        {ASSET_ITEMS.filter((item) => !('localOnly' in item) || currentIdentityMode() === 'local').map(({ to, label, Icon }) => {
          const isActive = location.pathname === to || location.pathname.startsWith(`${to}/`)
          return (
            <Link
              key={to}
              to={to}
              tabIndex={0}
              aria-label={label}
              aria-current={isActive ? 'page' : undefined}
              onClick={() => {
                if (!effectivelyPinned) close()
              }}
              className={cn(
                'flex items-center gap-[var(--space-2-5)] px-[var(--space-3)] py-[var(--space-2)] mx-[var(--space-2)] rounded-lg text-[length:var(--type-body-compact-size)] transition-colors',
                isActive
                  ? 'bg-[var(--color-surface-2)] text-[var(--color-accent)] font-medium'
                  : 'text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)]',
              )}
            >
              <Icon
                size={18}
                weight={isActive ? 'fill' : 'regular'}
                className={isActive ? 'text-[var(--color-accent)]' : ''}
              />
              <span className="flex-1">{label}</span>
            </Link>
          )
        })}
        {/* Library — NOT a route Link like the items above: it opens the
            docked LibraryPanel (mounted once in AppShell) on the ACTIVE
            workspace (#2082 FR-001: the Library shows only the active
            workspace). The /_app/library route remains available for
            standalone links. */}
        <Button
          variant="ghost"
          data-testid="sidebar-library-button"
          data-panel-trigger="library"
          aria-label="Library"
          onClick={() => {
            // CRIT-001: opening Library REPLACES whatever panel is open
            // (SP-7), so the outgoing panel's leave gate runs first. Scoped
            // to the active workspace; with none active yet the context stays
            // empty and the panel shows the default workspace without
            // changing the active one (#2082 FR-003).
            const libraryContext = activeWorkspaceId ? { workspaceId: activeWorkspaceId } : {}
            leaveGateThen(useUiStore.getState().activePanel?.id ?? null, () => {
              useUiStore.getState().openPanel('library', libraryContext)
            })
            if (!effectivelyPinned) close()
          }}
          className="h-auto justify-start gap-[var(--space-2-5)] w-[calc(100%-16px)] px-[var(--space-3)] py-[var(--space-2)] mx-[var(--space-2)] rounded-lg font-[var(--font-weight-regular)] text-[length:var(--type-body-compact-size)] text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)]"
        >
          <FolderOpen size={18} />
          <span className="flex-1 text-left">Library</span>
        </Button>
      </div>

      {/* Username — stable at the very bottom, opens a popup menu */}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            aria-label="Open user menu"
            data-testid="sidebar-profile-trigger"
            className="h-auto justify-start gap-[var(--space-2-5)] px-[var(--space-3)] py-[var(--space-2)] mx-[var(--space-2)] rounded-lg font-[var(--font-weight-regular)] text-[length:var(--type-body-compact-size)] text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)] w-[calc(100%-16px)]"
          >
            <UserCircle size={18} weight="regular" />
            <span className="flex-1 text-left truncate">{username ?? 'User'}</span>
            {unreadCount > 0 && (
              <span
                data-testid="sidebar-notification-badge"
                className="flex h-4 min-w-4 items-center justify-center rounded-full px-[var(--space-1)] text-[length:var(--type-caption-size)] font-medium leading-none bg-[var(--color-error)] text-[var(--color-primary)]"
              >
                {unreadCount > 99 ? '99+' : unreadCount}
              </span>
            )}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent
          side="top"
          align="start"
          className="min-w-[180px] bg-[var(--color-surface-1)] border border-[var(--color-border)]"
        >
          <DropdownMenuLabel className="text-[length:var(--type-caption-size)] uppercase tracking-widest text-[var(--color-muted)]">
            {username ?? 'Account'}
          </DropdownMenuLabel>
          <DropdownMenuSeparator className="bg-[var(--color-border)]" />
          <DropdownMenuItem
            data-testid="sidebar-notifications"
            onSelect={() => { toggleNotificationPanel(); if (!effectivelyPinned) close() }}
            className="flex items-center gap-[var(--space-2)] cursor-pointer"
          >
            <Tray size={14} />
            Notifications
            {unreadCount > 0 && (
              <span className="ml-auto flex h-4 min-w-4 items-center justify-center rounded-full px-[var(--space-1)] text-[length:var(--type-caption-size)] font-medium leading-none bg-[var(--color-error)] text-[var(--color-primary)]">
                {unreadCount > 99 ? '99+' : unreadCount}
              </span>
            )}
          </DropdownMenuItem>
          <DropdownMenuItem asChild onSelect={() => { if (!effectivelyPinned) close() }}>
            <Link to="/usage" className="flex items-center gap-[var(--space-2)] cursor-pointer">
              <ChartBar size={14} />
              Usage
            </Link>
          </DropdownMenuItem>
          <DropdownMenuItem asChild onSelect={() => { if (!effectivelyPinned) close() }}>
            <Link to="/profile" className="flex items-center gap-[var(--space-2)] cursor-pointer">
              <UserCircle size={14} />
              Profile
            </Link>
          </DropdownMenuItem>
          <DropdownMenuItem asChild onSelect={() => { if (!effectivelyPinned) close() }}>
            <Link to="/settings" className="flex items-center gap-[var(--space-2)] cursor-pointer">
              <Gear size={14} />
              Settings
            </Link>
          </DropdownMenuItem>
          <DropdownMenuSeparator className="bg-[var(--color-border)]" />
          <DropdownMenuItem
            onSelect={handleLogout}
            aria-label="Sign out"
            className="flex items-center gap-[var(--space-2)] cursor-pointer text-[var(--color-muted)]"
          >
            <SignOut size={14} />
            Sign out
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

    </nav>
  )

  return (
    <>
      {/* FR-015: Pinned mode — permanent panel, only rendered when ≥1024px AND user chose to pin */}
      {effectivelyPinned && (
        <aside
          className="flex flex-col h-full flex-shrink-0 bg-[var(--color-surface-0)] border-r border-[var(--color-border)]"
          style={{
            width: 'var(--spacing-sidebar)',
            paddingTop: 'env(safe-area-inset-top,var(--space-0))',
            paddingBottom: 'env(safe-area-inset-bottom,var(--space-0))',
            paddingLeft: 'env(safe-area-inset-left,var(--space-0))',
          }}
        >
          {/* No aria-label here — the <nav aria-label="Main navigation"> inside
              sidebarContent already names the navigation landmark; labeling
              both this wrapping aside and the nav duplicated the landmark
              name in the accessibility tree. */}
          {sidebarContent}
        </aside>
      )}

      {/* US-5: Overlay mode — slides in from left, no backdrop dim */}
      <AnimatePresence>
        {isVisible && !effectivelyPinned && (
          <motion.aside
            initial={{ x: '-100%' }}
            animate={{ x: 0 }}
            exit={{ x: '-100%' }}
            transition={{ type: 'tween', duration: 0.22, ease: [0.4, 0, 0.2, 1] }}
            // `absolute`, NOT `fixed`: this aside renders inside the app shell,
            // which follows the VISUAL viewport (--app-top) on iOS. A fixed
            // aside anchors to the LAYOUT viewport instead — when iOS pans the
            // visual viewport (keyboard/momentum) the shell+header follow but
            // a fixed sidebar stays behind and appears to scroll off-screen.
            // Absolute anchors it to the shell box, so they move as one.
            className="absolute left-0 top-0 z-40 flex h-full flex-col bg-[var(--color-surface-0)] border-r border-[var(--color-border)] shadow-2xl"
            style={{
              width: 'var(--spacing-sidebar)',
              paddingTop: 'env(safe-area-inset-top,var(--space-0))',
              paddingBottom: 'env(safe-area-inset-bottom,var(--space-0))',
              paddingLeft: 'env(safe-area-inset-left,var(--space-0))',
            }}
            id="sidebar-overlay-panel"
            role="dialog"
            aria-modal="true"
            aria-label="Main navigation"
          >
            {sidebarContent}
          </motion.aside>
        )}
      </AnimatePresence>

      {/* US-5: Click-outside overlay dismiss — no background dimming */}
      <AnimatePresence>
        {isOpen && !effectivelyPinned && (
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.15 }}
            className="absolute inset-0 z-30"
            onClick={close}
            aria-hidden="true"
          />
        )}
      </AnimatePresence>
    </>
  )
}
