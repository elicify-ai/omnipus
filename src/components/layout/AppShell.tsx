import { useCallback, useEffect, useRef } from 'react'
import { Outlet, useLocation } from '@tanstack/react-router'
import { Sidebar } from './Sidebar'
import { AgentProfile } from '@/components/agents/AgentProfile'
import { NotificationPanel } from './NotificationPanel'
import { ToastContainer } from '@/components/ui/toast-container'
import { Button } from '@/components/ui/button'
import { ToolApprovalModal } from '@/components/agents/ToolApprovalModal'
import { INLINE_TOOL_APPROVALS_ENABLED } from '@/lib/featureSwitches'
import { MediaLightbox } from '@/components/chat/MediaLightbox'
import { SearchModal } from '@/components/search/SearchModal'
import { OmnipusRuntimeProvider } from '@/components/chat/OmnipusRuntimeProvider'
import { ErrorBoundary } from '@/components/shared/ErrorBoundary'
import { GodModeCornerDot } from './GodModeIndicators'
import { queryClient } from '@/lib/queryClient'
import { fetchTasks, fetchAgents, fetchAppState, fetchNotifications } from '@/lib/api'
import { getAccountEpoch, onAccountChange } from '@/lib/accountEpoch'
import { NOTIFICATION_PREFERENCES_KEY } from '@/components/settings/useNotificationPreferences'
import { useConnectionStore } from '@/store/connection'
import { useNotificationsStore } from '@/store/notifications'
import { useUiStore } from '@/store/ui'
import { useAuthStore } from '@/store/auth'
import { useQuery } from '@tanstack/react-query'
import { useVersionCheck } from '@/hooks/useVersionCheck'
import { useAgentsCrossTabRefresh } from '@/hooks/useAgentsCrossTabRefresh'
import { useMediaQuery } from '@/hooks/useMediaQuery'
import { PANEL_TAKEOVER_PX } from '@/components/panel-shell/panelWidth'
import { SidePanelShell } from '@/components/panel-shell/SidePanelShell'
import { PanelTabPresenceBridge } from '@/components/panel-shell/PanelTabPresenceBridge'
import { panels } from '@/components/panel-shell/registry'
import { computeAppMetrics } from './appShellViewport'
import { CONNECTION_LOSS_TEXT } from '@/components/chat/ConnectionStatus'

// US-4: Application shell — sidebar + main content area
// #1604 S1: the cached notification list and preferences belong to the user
// who loaded them. When that user is gone (sign-out, or a sign-in as someone
// else), both cache entries go with them, so the next user's shell loads its
// own list fresh instead of riding the previous user's cached answer. The
// store itself clears on the same signal (src/store/notifications.ts).
onAccountChange((signedIn) => {
  if (signedIn) return
  queryClient.removeQueries({ queryKey: ['notifications'] })
  queryClient.removeQueries({ queryKey: NOTIFICATION_PREFERENCES_KEY })
})

export function AppShell() {
  const connectionError = useConnectionStore((s) => s.connectionError)
  const reconnect = useConnectionStore((s) => s.reconnect)
  const connectionLoss = useConnectionStore((s) => (
    s.isConnected || s.reconnectPhase === null
      ? null
      : (typeof navigator !== 'undefined' && navigator.onLine === false ? 'offline' : 'unreachable')
  ))
  const setNotificationsLoad = useNotificationsStore((s) => s.setListLoad)
  const username = useAuthStore((s) => s.username)
  // FR-068 (Settings redesign, U1-3): Settings renders its own "Skip to
  // settings content" link, which must be the first Tab stop there, so the
  // shell's global link steps aside on that screen.
  const screenOwnsSkipLink = useLocation().pathname === '/settings'

  const { data: appState, isError: appStateError } = useQuery({
    queryKey: ['app-state'],
    queryFn: fetchAppState,
    staleTime: 60_000,
  })
  // `dev_mode_bypass` is a security-relevant state — `appState` being
  // undefined on a fetch failure must NOT collapse to the same "bypass is
  // off" falsy value as a genuinely successful fetch that reports it off.
  // See the app-state-fetch-error-banner below for the fetch-failure case.
  const devModeBypass = appState?.dev_mode_bypass === true

  // Side-panel shell (side-panel-shell-spec.md §8.1): one panel at a time.
  // Used below to inert the chat region when the phone takeover (<680px,
  // SP-25) collapses it to full-screen over the chat.
  const activePanel = useUiStore((s) => s.activePanel)
  // Takeover threshold — SP-25 sets it at 680px, and the wave-0 shell ships
  // the constant (panelWidth.ts::PANEL_TAKEOVER_PX). The old query was the
  // Tailwind `sm:` breakpoint (639px); the spec's threshold replaces it.
  const isPhoneViewport = useMediaQuery(`(max-width: ${PANEL_TAKEOVER_PX - 1}px)`)

  // #264 / #1604: seed the notification centre from REST on mount; the four
  // notification frames keep it live (chatStore.handleFrame). The store
  // applies the §8.4.3 revision rule to every snapshot, so a late, older list
  // never rolls back what a frame already applied. The query function itself
  // hands each answer to the store, together with the §8.6 load state the
  // centre shows (Loading / Load failed), so the centre follows the request
  // the moment it settles.
  const notificationsRefetch = useRef<() => void>(() => {})
  const retryNotifications = useCallback(() => notificationsRefetch.current(), [])
  const notificationsQuery = useQuery({
    queryKey: ['notifications'],
    queryFn: async () => {
      const store = useNotificationsStore.getState()
      // #1604 S1: a list fetched for a user who has signed out since (for
      // example Alice's request answering after Bob signed in) is dropped: it
      // never fills the store or sets its load state.
      const account = getAccountEpoch()
      const stillSameUser = () => getAccountEpoch() === account
      try {
        // Review gate U8: the list is ready only when the store applied it.
        // A list older than what the tab holds (a frame overtook the request)
        // is ignored by rule 3; one fresh request then normally catches up.
        // If that one is older too, the centre says it could not refresh
        // (or load) and offers Retry instead of calling an unapplied list
        // ready.
        let list = await fetchNotifications()
        if (!stillSameUser()) return list
        if (!store.hydrate(list)) {
          list = await fetchNotifications()
          if (!stillSameUser()) return list
          if (!store.hydrate(list)) {
            store.setListLoad('failed', retryNotifications)
            return list
          }
        }
        store.setListLoad('ready', retryNotifications)
        return list
      } catch (err) {
        if (stillSameUser()) store.setListLoad('failed', retryNotifications)
        throw err
      }
    },
    staleTime: 60_000,
    // §8.4.3 rule 4 refetches on window focus explicitly (below), exactly
    // once per focus; the library's own visibility refetch would add a
    // second request for the same return to the tab.
    refetchOnWindowFocus: false,
  })
  const refetchNotifications = notificationsQuery.refetch
  useEffect(() => {
    notificationsRefetch.current = () => {
      void refetchNotifications()
    }
  }, [refetchNotifications])
  // §8.6 Loading: the first fetch is in flight and nothing is cached.
  const notificationsPendingAtMount = useRef(notificationsQuery.isPending)
  useEffect(() => {
    if (notificationsPendingAtMount.current) setNotificationsLoad('loading', retryNotifications)
    // The shell owns the list query: once it is gone, nothing loads the list.
    return () => setNotificationsLoad('ready', null)
  }, [setNotificationsLoad, retryNotifications])
  // §8.4.3 rule 4: refetch on window focus, even inside the stale time.
  useEffect(() => {
    const onFocus = () => {
      void refetchNotifications()
    }
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [refetchNotifications])

  // Version-drift detection (#110): shows a toast when build_sha changes
  useVersionCheck()

  // T-11 / FR-010: the shell, not the removed composer agent picker, refreshes
  // the agent roster and workspace membership on focus and on becoming visible,
  // even while those queries are still inside their stale time.
  useAgentsCrossTabRefresh()

  // Prefetch command center data on app load so it's cached when the user navigates there
  useEffect(() => {
    queryClient.prefetchQuery({
      queryKey: ['tasks'],
      queryFn: () => fetchTasks(),
      staleTime: 30_000,
    })
    queryClient.prefetchQuery({
      queryKey: ['agents'],
      queryFn: fetchAgents,
      staleTime: 30_000,
    })
  }, [])

  // Pin the shell to the actual VISUAL viewport via window.visualViewport, not
  // CSS viewport units — ALWAYS ON, not gated on focus. See
  // docs/internal/architecture/ios-scroll-stability.md (part 2) for the full
  // regression history; the short version:
  //  • iOS pans the VISUAL viewport (not the document — that's locked by
  //    `body{position:fixed}`) whenever the keyboard opens OR a tap lands on
  //    non-editable chrome (a message bubble, a tab, empty space). Either way
  //    `vv.offsetTop` can become > 0, and a shell anchored to the
  //    layout-viewport top has its header pushed above the visible area
  //    unless it mirrors `vv.offsetTop` into its own `top`.
  //  • A prior "fix" (`dec7713b`) gated var-publishing on an editable being
  //    focused. That REMOVED the vars (shell snaps to top:0/100dvh) the
  //    instant focus left the composer for anything non-editable — the
  //    exact "tap a message and the header jumps" regression this hook now
  //    fixes. The gate is gone; tracking runs on every vv resize/scroll
  //    regardless of `document.activeElement`.
  //  • The gate existed to guard against a DIFFERENT bug: always-on tracking
  //    could latch a stale-short `vv.height` after the keyboard closed (a
  //    missed final `resize` event), permanently shortening the shell
  //    (IMG_0616). That guard is now DETERMINISTIC instead of focus-based —
  //    see `computeAppMetrics` in `./appShellViewport`: `--app-vh` is
  //    removed (CSS `100dvh` fallback) whenever `|vv.height - innerHeight| <
  //    2px` (keyboard closed by height math, not by what's focused), and set
  //    to `vv.height` otherwise. `--app-top` is never gated at all.
  //  • iOS can still drop the FINAL `resize` event right as the keyboard
  //    closes — the same miss `dec7713b` was papering over. Instead of
  //    disabling tracking, a `focusout` listener schedules a trailing
  //    re-read (~250ms) that recomputes the vars from whatever
  //    `visualViewport` reports once things have settled.
  // Published as `--app-vh` / `--app-top`; the shell consumes them below and
  // falls back to (100dvh, 0) whenever visualViewport is unavailable
  // (desktop, older browsers, pre-hydrate).
  useEffect(() => {
    const vv = window.visualViewport
    // Only track visualViewport on touch devices (iOS Safari needs it for the
    // on-screen keyboard). On desktop the CSS fallback (100dvh, 0px) is
    // always correct.
    if (!vv || !window.matchMedia('(pointer: coarse)').matches) return undefined
    let raf = 0
    let trailingRead: ReturnType<typeof setTimeout> | undefined
    const applyMetrics = () => {
      const { appTop, appVh } = computeAppMetrics(vv, window.innerHeight)
      document.documentElement.style.setProperty('--app-top', appTop)
      if (appVh) {
        document.documentElement.style.setProperty('--app-vh', appVh)
      } else {
        document.documentElement.style.removeProperty('--app-vh')
      }
    }
    const setAppMetrics = () => {
      cancelAnimationFrame(raf)
      raf = requestAnimationFrame(applyMetrics)
    }
    // iOS occasionally drops the final vv `resize` right as the keyboard
    // closes on blur — re-read once things have settled to catch it.
    const handleFocusOut = () => {
      setAppMetrics()
      if (trailingRead) clearTimeout(trailingRead)
      trailingRead = setTimeout(() => {
        trailingRead = undefined
        applyMetrics()
      }, 250)
    }
    setAppMetrics()
    vv.addEventListener('resize', setAppMetrics)
    vv.addEventListener('scroll', setAppMetrics)
    document.addEventListener('focusout', handleFocusOut)
    return () => {
      cancelAnimationFrame(raf)
      if (trailingRead) clearTimeout(trailingRead)
      vv.removeEventListener('resize', setAppMetrics)
      vv.removeEventListener('scroll', setAppMetrics)
      document.removeEventListener('focusout', handleFocusOut)
    }
  }, [])

  return (
    <>
    {/* Shell pinned to the VISUAL viewport (see the --app-vh / --app-top hook
        above): `fixed inset-x-0` for width, `top`/`height` from the vars so it
        tracks the visible area through toolbar collapse + keyboard. `overflow-
        hidden` (with the html/body locks) keeps the inner message list the sole
        scroller. NB: do NOT add a transform here — overlays (modals/lightbox)
        rely on descendant `position:fixed` staying viewport-relative. */}
    <div
      data-app-shell
      className="fixed inset-x-0 flex overflow-hidden bg-[var(--color-primary)]"
      style={{ top: 'var(--app-top, 0px)', height: 'var(--app-vh, 100dvh)' }}
    >
      {/* Skip-to-content link — first focusable element in the shell, visually
          hidden until it receives keyboard focus (WCAG 2.4.1 Bypass Blocks).
          tabIndex={1}: the composer's positive tab ring (see the map in
          ChatControls.tsx) starts at 2. Slot 3, the old agent picker, is gone.
          This link is still the first stop document-wide — without an explicit
          positive index here, the chat screen's positive-tabIndex controls
          would win the first Tab and the skip link would never be reachable
          (WCAG 2.4.1 functionally dead). Settings supplies its own skip link
          as its first Tab stop (FR-068), so this one is not rendered there. */}
      {!screenOwnsSkipLink && (
        <a
          href="#main-content"
          tabIndex={1}
          onClick={(e) => {
            // U3-4 (US-9 AS4, WCAG 2.4.1): under hash routing a plain
            // #main-content would become the route and blank the screen;
            // move focus to the main region and leave the address alone.
            e.preventDefault()
            document.getElementById('main-content')?.focus()
          }}
          className="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:top-2 focus:left-2 focus:px-[var(--space-2-5)] focus:py-[var(--space-2)] focus:rounded-md focus:bg-[var(--color-surface-2)] focus:text-[var(--color-secondary)] focus:text-[length:var(--type-body-compact-size)]"
        >
          Skip to content
        </a>
      )}

      {/* Keeps the cross-tab presence list live before any panel entry point
          can open a duplicate docked surface (SP-18/SP-30). */}
      <PanelTabPresenceBridge />

      {/* Sidebar renders in both pinned (flex child) and overlay (fixed) modes */}
      <Sidebar />

      {/* The ONE store-driven agent editor (AgentProfile). It reads
          editAgentId, so it must be hosted exactly once at the shell level:
          the sidebar's row-menu Edit, the Team tab, and Settings → System
          agents all open this same instance, and a second host anywhere would open a
          second simultaneous sheet (CR F6). */}
      <AgentProfile />

      {/* The real application host for the shared panel shell. Its chat child
          is the existing routed application column; Library and Browser are
          selected from the production registry and occupy the one panel slot. */}
      <SidePanelShell
        panels={panels}
        username={username ?? 'anonymous'}
        chat={
          <div
            data-testid="app-main-content"
            className="flex flex-1 flex-col min-w-0 overflow-hidden"
            inert={Boolean(activePanel) && isPhoneViewport}
          >
            {/* OmnipusRuntimeProvider: AssistantUI context + WebSocket connection for entire app */}
            <OmnipusRuntimeProvider>
              {/* Global connection error banner — visible on every screen */}
              {connectionError && (
                <div
                  role="alert"
                  className="flex items-center justify-between gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-2)] bg-[var(--color-error)]/10 border-b border-[var(--color-error)]/20 text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] shrink-0"
                >
                  <span>{connectionError}</span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={reconnect}
                    className="h-auto px-[var(--space-2)] py-[var(--space-1)] rounded text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] hover:bg-[var(--color-error)]/20 hover:text-[var(--color-error)] transition-colors"
                  >
                    Retry
                  </Button>
                </div>
              )}

              {/* Notifications spec §11.3: the app-wide browser↔server loss
                  indicator, shown in every reconnecting phase, with the same
                  sentence as the chat line. A polite status, not an alert. */}
              {connectionLoss !== null && (
                <div
                  data-testid="connection-loss-banner"
                  role="status"
                  aria-live="polite"
                  className="flex items-center justify-center px-[var(--space-3)] py-[var(--space-1)] border-b border-[var(--color-border)] text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)] shrink-0"
                >
                  <span>{CONNECTION_LOSS_TEXT[connectionLoss]}</span>
                </div>
              )}

              {/* Dev-mode bypass banner — persistent red warning when dev_mode_bypass=true */}
              {devModeBypass && (
                <div
                  data-testid="dev-mode-banner"
                  role="alert"
                  className="flex items-center gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-2)] bg-[var(--color-error)] text-[var(--color-primary)] text-[length:var(--type-utility-xs-size)] font-medium shrink-0"
                >
                  <span>Development mode active — authentication bypass enabled</span>
                </div>
              )}

              {/* App-state fetch failed — dev-mode-bypass status is unknown, not
              confirmed off. Must not silently vanish on its own fetch
              failure: show an explicit "status unknown" indicator instead of
              nothing. (The God Mode indicators deliberately do NOT have such
              a variant — founder decision 2026-09-25: red when on, invisible
              otherwise; this banner is the failure surface for unknown
              gateway state.) */}
              {appStateError && (
                <div
                  data-testid="app-state-fetch-error-banner"
                  role="alert"
                  className="flex items-center gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-2)] bg-[color-mix(in_srgb,var(--color-warning)_10%,transparent)] border-b border-[color-mix(in_srgb,var(--color-warning)_30%,transparent)] text-[var(--color-warning)] text-[length:var(--type-utility-xs-size)] font-medium shrink-0"
                >
                  <span>
                    Could not fetch gateway state — security status (e.g. development-mode bypass) is unknown. Check
                    your connection and reload.
                  </span>
                </div>
              )}

              {/* No "waiting in another chat" notice (founder ruling
              2026-10-18): an approval shows as a card in its parent chat and
              lights that main's sidebar attention cue; nothing else. */}

              {/* Screen content — relative so children can use absolute inset-0 for bounded scrolling */}
              <main id="main-content" tabIndex={-1} className="flex-1 relative min-h-0 overflow-hidden">
                <ErrorBoundary>
                  <Outlet />
                </ErrorBoundary>
              </main>
            </OmnipusRuntimeProvider>
          </div>
        }
      />

      {/* Global enlarged-media overlay (images + diagrams) — single instance,
          decoupled from the virtualized chat list so it survives row remounts */}
      <MediaLightbox />

      {/* Cross-workspace session search — store-driven single instance opened
          from the sidebar search icon and the /sessions slash command (step 6). */}
      <SearchModal />

      {/* Tool approval modal — FR-011, FR-082. L1 stage 1: the release modal
          shows every pending approval while the inline card is hidden. */}
      {!INLINE_TOOL_APPROVALS_ENABLED && <ToolApprovalModal />}

      {/* Notification center panel — #264 */}
      <NotificationPanel />

      {/* God Mode corner dot (founder decision 2026-09-25) — rendered ONCE
          here at the SHELL ROOT, outside the ErrorBoundary, and — review
          round 2, finding 3 — deliberately NOT inside <main>: on a
          phone-width takeover the docked panels above collapse <main> to
          zero width and inert it, which would make a dot in there invisible
          and unclickable exactly while God Mode is on. At the root,
          absolute + z-40 keeps it above the static panels and outside the
          inert region, and a crashed screen cannot take the indicator down
          with it. Shows only while god-mode is on AND the sidebar is
          hidden; anchored just below the 44px chrome-header band so its
          hit area never overlaps the sidebar-open hamburger — see
          GodModeIndicators.tsx for the full geometry. */}
      <GodModeCornerDot />
    </div>

    {/* Global toast notifications — deliberately OUTSIDE the shell (#1639).
        A `position: fixed` element always forms its own stacking context, so
        inside the fixed shell the toast region's z-index only ranked among the
        shell's children. Radix sheets and dialogs portal to <body> at z-50 and
        painted over every toast — a refused save in an open editor sheet showed
        no error. As a sibling of the shell, the toast region's z-index ranks
        against those portals directly. */}
    <ToastContainer />
    </>
  )
}
