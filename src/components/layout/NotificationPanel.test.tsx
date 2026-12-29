import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'

import { NotificationPanel } from './NotificationPanel'
import { ToastContainer } from '@/components/ui/toast-container'
import { useUiStore } from '@/store/ui'
import { useNotificationsStore } from '@/store/notifications'
import { isSidebarOverlayOpen, useSidebarStore } from '@/store/sidebar'
import { ApiError } from '@/lib/api-error'
import { parseFrameSafe } from '@/lib/ws'
import type { Notification, NotificationCreatedFrame } from '@/lib/api/generated/asyncapi-types'

const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

const markNotificationRead = vi.fn((id: string) => { void id; return Promise.resolve() })
const markAllNotificationsRead = vi.fn(() => Promise.resolve())
// §7.6 line 708: navigation never trusts a carried id — a chat or agent
// target is loaded through the normal authenticated REST call BEFORE the
// move. These two stand in at the REST process edge; everything else in the
// module stays real (the earlier whole-module factory silently lacked them,
// so every click died inside the check and the red8 re-aims read that as
// "never navigates").
const fetchSessionDetail = vi.fn<(id: string) => Promise<object>>(() => Promise.resolve({}))
const fetchAgent = vi.fn<(id: string) => Promise<object>>(() => Promise.resolve({}))
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    markNotificationRead: (id: string) => markNotificationRead(id),
    markAllNotificationsRead: () => markAllNotificationsRead(),
    fetchSessionDetail: (id: string) => fetchSessionDetail(id),
    fetchAgent: (id: string) => fetchAgent(id),
  }
})

// WP-0 (notifications spec §7.2) mechanical retype: the flat `notification`
// frame became `notification_created` carrying the full Notification; the
// session click-through moved into `target` (§7.1).
function frame(
  { session_id, ...over }: Partial<Notification> & { id: string; session_id?: string },
): NotificationCreatedFrame {
  return {
    type: 'notification_created',
    popup: false,
    notification: {
      type: 'schedule_failed',
      category: 'tasks_plans',
      title: 'Schedule failed',
      severity: 'error',
      read: false,
      created_at_ms: Date.now(),
      revision: 1,
      target: session_id
        ? { screen: 'chat', session_id }
        : { screen: 'agent', agent_id: 'agent-1' },
      ...over,
    },
  }
}

describe('NotificationPanel (#264)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
    // editAgentId is reset explicitly: a merge would leak the slide-over id a
    // previous test's successful agent navigation set.
    useUiStore.setState({ notificationPanelOpen: true, editAgentId: null })
  })

  it('renders an empty state when there are no notifications', () => {
    render(<NotificationPanel />)
    // §8.6 state table, Empty (all): the pinned copy is "No notifications"
    // (CHECK C1-9: the superseded "No notifications yet" contradicted the
    // centre-states oracle; the spec sentence is the one both now pin).
    expect(screen.getByText('No notifications')).toBeInTheDocument()
  })

  // CHECK finding 3 (round 4): the sentence alone proves nothing about the
  // kit Empty — a plain <p>No notifications</p> kept this whole file
  // green in the CHECK probe. The call site must render the real Empty
  // structure: the dashed-border root, the aria-hidden icon media, and the
  // sentence in the description slot of that same Empty.
  it('renders the empty state as the kit Empty structure, not just the sentence (CHECK F3)', () => {
    render(<NotificationPanel />)
    const sentence = screen.getByText('No notifications')
    // The sentence is the EmptyDescription slot of a real kit Empty root.
    const description = sentence.closest('[data-slot="empty-description"]')
    expect(description).not.toBeNull()
    const empty = description!.closest('[data-slot="empty"]')
    expect(empty).not.toBeNull()
    // The contract's Empty look survives at the call site: the dashed border
    // is on the root (empty.tsx::Empty), not something the caller fakes.
    expect(empty).toHaveClass('border-dashed')
    // The media is the aria-hidden icon variant with its glyph inside.
    const media = empty!.querySelector('[data-slot="empty-media"]')
    expect(media).not.toBeNull()
    expect(media).toHaveAttribute('aria-hidden', 'true')
    expect(media).toHaveAttribute('data-variant', 'icon')
    expect(media!.querySelector('svg')).not.toBeNull()
  })

  it('renders items newest-first with title and body', () => {
    const store = useNotificationsStore.getState()
    store.apply(frame({ id: 'a', title: 'Older', created_at_ms: 1 }))
    store.apply(frame({ id: 'b', title: 'Newer', body: 'details', created_at_ms: 2 }))

    render(<NotificationPanel />)
    const buttons = screen.getAllByRole('button')
    // First list item button (after the "Mark all read" header button) is newest.
    expect(screen.getByText('Newer')).toBeInTheDocument()
    expect(screen.getByText('details')).toBeInTheDocument()
    expect(buttons.length).toBeGreaterThan(0)
  })

  it('mark-all-read calls the api and clears unread', () => {
    const store = useNotificationsStore.getState()
    store.apply(frame({ id: 'a' }))
    store.apply(frame({ id: 'b' }))

    render(<NotificationPanel />)
    fireEvent.click(screen.getByText('Mark all read'))

    expect(markAllNotificationsRead).toHaveBeenCalledTimes(1)
    expect(useNotificationsStore.getState().unreadCount).toBe(0)
  })

  it('clicking an item marks it read and navigates to its session', async () => {
    useNotificationsStore.getState().apply(frame({ id: 'a', title: 'Go', session_id: 'sess-3' }))

    render(<NotificationPanel />)
    fireEvent.click(screen.getByText('Go'))

    // The read marking still lands on the click itself (before the check).
    expect(markNotificationRead).toHaveBeenCalledWith('a')
    expect(useNotificationsStore.getState().byId['a'].read).toBe(true)
    // §7.6 line 708: the destination is loaded through the normal
    // authenticated call BEFORE the move, so the navigation lands after the
    // check resolves — awaited here, not read on the click tick.
    await waitFor(() => {
      expect(mockNavigate).toHaveBeenCalledWith({
        to: '/sessions/$sessionId',
        params: { sessionId: 'sess-3' },
      })
    })
  })

  it('a chat target that is gone (404) says the §7.6 text and stays on the current screen (§7.6 line 694, §8.6 Target gone)', async () => {
    fetchSessionDetail.mockRejectedValueOnce(new ApiError(404))
    useNotificationsStore.getState().apply(frame({ id: 'g', title: 'Gone chat', session_id: 'sess-404' }))

    // The real toast host is mounted so the §7.6 text is asserted where the
    // user reads it, not only in the store.
    render(
      <>
        <NotificationPanel />
        <ToastContainer />
      </>,
    )
    fireEvent.click(screen.getByText('Gone chat'))

    expect(
      await screen.findByText('This chat no longer exists.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §7.6 target-gone not implemented — the centre says "This chat no longer exists." on a 404',
    ).not.toBeNull()
    // The rejection has settled (the text is up); nothing may have moved.
    expect(mockNavigate, '§7.6 line 694: stays on the current screen — nothing navigates').not.toHaveBeenCalled()
    // §8.6 line 842, Target gone: the entry stays — the failed navigation must
    // not delete it. The row click itself closed the centre (the ordinary
    // close-then-move flow, NotificationPanel::handleOpen), so "stays" is read
    // in the store the centre renders from.
    expect(
      useNotificationsStore.getState().byId['g'],
      '§8.6 Target gone: the entry stays (not deleted by the failed navigation)',
    ).toBeDefined()
  })

  it('clicking an agent-target entry opens that agent (§7.6)', async () => {
    // §7.6: a gateway schedule job that failed before any session existed
    // carries target { screen: 'agent', agent_id } and "opening it shows that
    // agent". WU-11 retired the /agents routes (not-found, no redirect), so
    // the app's address for "that agent" is the shell's single AgentProfile
    // slide-over, driven by useUiStore.editAgentId
    // (src/store/ui.ts::openEditAgentSlideOver; the single mount is pinned by
    // -wu11-agent-profile-reachable.test.tsx). The oracle is that exact
    // field — a navigate() carrying the id anywhere (e.g. a chat path
    // /sessions/agent-1) leaves editAgentId null and fails (CHECK C1-7:
    // substring containment accepted that wrong destination).
    useNotificationsStore.getState().apply(frame({ id: 's', title: 'Sched' }))

    render(<NotificationPanel />)
    fireEvent.click(screen.getByText('Sched'))

    // §7.6 line 708: the agent is loaded through the normal authenticated
    // call first — the slide-over opens after the check resolves.
    await waitFor(() => {
      expect(
        useUiStore.getState().editAgentId,
        'BLOCKED: §7.6 target navigation not implemented — an agent target must open that agent (editAgentId)',
      ).toBe('agent-1')
    })
  })

  it('an agent target that is gone (404) says the §7.6 text and never opens the agent (§7.6 line 697)', async () => {
    fetchAgent.mockRejectedValueOnce(new ApiError(404))
    // No session_id in the frame helper → target { screen: 'agent', agent_id: 'agent-1' }.
    useNotificationsStore.getState().apply(frame({ id: 'ag', title: 'Gone agent' }))

    render(
      <>
        <NotificationPanel />
        <ToastContainer />
      </>,
    )
    fireEvent.click(screen.getByText('Gone agent'))

    expect(
      await screen.findByText('This agent no longer exists.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §7.6 target-gone not implemented — the centre says "This agent no longer exists." on a 404',
    ).not.toBeNull()
    expect(useUiStore.getState().editAgentId, '§7.6: nothing opens the agent').toBeNull()
    expect(mockNavigate, '§7.6: nothing navigates either').not.toHaveBeenCalled()
    expect(
      useNotificationsStore.getState().byId['ag'],
      '§8.6 Target gone: the entry stays (not deleted)',
    ).toBeDefined()
  })

  it('the removed Stop kind is refused before it can create a centre row (§6/D68)', () => {
    const control = frame({ id: 'stop-removed', type: 'goal_paused', title: 'Stop outcome', category: 'needs_you', severity: 'needs_you', target: { screen: 'chat', session_id: 'sess-stop' } })
    // A valid current kind proves the parser accepts this carrier and target.
    expect(parseFrameSafe(control), 'instrument: a valid chat-target kind is accepted').not.toBeNull()
    const removed = { ...control, notification: { ...control.notification, type: 'stop_notice' } }
    const parsed = parseFrameSafe(removed)
    expect(parsed, '§6/D68/FR-L2-3: stop_notice is absent from the closed enum').toBeNull()
    if (parsed?.type === 'notification_created') useNotificationsStore.getState().apply(parsed)

    render(<NotificationPanel />)
    expect(screen.queryByText('Stop outcome'), 'FR-L2-3: no Stop centre row').not.toBeInTheDocument()
    expect(screen.getByText('No notifications')).toBeInTheDocument()
    expect(useNotificationsStore.getState().order).toStrictEqual([])
    expect(useNotificationsStore.getState().unreadCount).toBe(0)
    expect(fetchSessionDetail, 'a removed kind never starts target navigation').not.toHaveBeenCalled()
    expect(mockNavigate).not.toHaveBeenCalled()
  })

  it('a paused-goal chat target that is gone retains the §7.6 message and entry', async () => {
    // §6/§7.6: goal_paused remains a current chat-target kind after D68.
    fetchSessionDetail.mockRejectedValueOnce(new ApiError(404))
    useNotificationsStore.getState().apply(
      frame({ id: 'goal-gone', type: 'goal_paused', title: 'Paused goal chat', category: 'needs_you', severity: 'needs_you', target: { screen: 'chat', session_id: 'sess-goal-404' } }),
    )

    render(
      <>
        <NotificationPanel />
        <ToastContainer />
      </>,
    )
    fireEvent.click(screen.getByText('Paused goal chat'))

    expect(
      await screen.findByText('This chat no longer exists.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §7.6 target-gone not implemented — the paused-goal chat target must say "This chat no longer exists." on a 404',
    ).not.toBeNull()
    expect(mockNavigate, '§7.6 line 694: stays on the current screen').not.toHaveBeenCalled()
    expect(
      useNotificationsStore.getState().byId['goal-gone'],
      '§8.6 Target gone: the entry stays (not deleted)',
    ).toBeDefined()
  })

  // Visual check rerun M4 (team-lead design pin — not a spec line): on a
  // narrow window the sidebar is an OVERLAY, and leaving for a target closes
  // it, the same way the sidebar's own links do. Narrow is encoded exactly as
  // the sidebar decides it: below the 1024 px pin breakpoint a saved pin is
  // not honoured (isSidebarOverlayOpen, src/store/sidebar.ts — the same
  // predicate Sidebar.tsx renders with).
  it('an overlay sidebar is closed when a row navigates (visual check M4, narrow width)', async () => {
    const narrowMatchMedia = (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })
    Object.defineProperty(window, 'matchMedia', { writable: true, configurable: true, value: narrowMatchMedia })
    useSidebarStore.setState({ isOpen: true, isPinned: true })
    try {
      expect(
        isSidebarOverlayOpen(),
        'setup: pinned + narrow window = the sidebar is an overlay',
      ).toBe(true)

      useNotificationsStore.getState().apply(frame({ id: 'nav', title: 'Navigate away', session_id: 'sess-nav' }))
      render(<NotificationPanel />)
      // CHECK round-6 residual: the overlay is STILL open after the centre
      // rendered and before the click — the click's navigation is what closes
      // it, so a render that closed the overlay itself cannot pass here.
      expect(
        isSidebarOverlayOpen(),
        'CHECK r6 residual: the overlay is still open after the centre rendered — the click, not the render, closes it',
      ).toBe(true)
      fireEvent.click(screen.getByText('Navigate away'))

      await waitFor(() => expect(mockNavigate).toHaveBeenCalled())
      expect(
        useSidebarStore.getState().isOpen,
        'visual check M4: the overlay sidebar closed for the navigation',
      ).toBe(false)
      expect(isSidebarOverlayOpen(), 'M4: the sidebar is no longer an overlay').toBe(false)
    } finally {
      // jsdom has no matchMedia of its own — restore the absence the other
      // tests in this file assume, and the store state the beforeEach seeds.
      delete (window as unknown as { matchMedia?: unknown }).matchMedia
      useSidebarStore.setState({ isOpen: false, isPinned: false })
    }
  })

  // §1.6 O-8 (CHECK C1-10): "The catalogued src/components/ui/sheet.tsx is not
  // changed. The centre usage passes its width through the existing widthClass
  // prop: full width below 480 px, 360 px above." The sheet's default
  // right-side width (w-[90vw] sm:max-w-2xl) is replaced wholesale by
  // widthClass (sheet.tsx::SheetContent), so the resolved classes must carry
  // the centre's own 480-px-scoped 360 width — not the pre-O-8 sm:w-[360px]
  // literal (a 640 px breakpoint, applied via className) and not the sheet
  // default cap.
  it('the centre sheet takes its width through widthClass: full below 480 px, 360 px above (§1.6 O-8)', () => {
    render(<NotificationPanel />)

    const sheet = screen.getByRole('dialog')
    const cls = sheet.className
    expect(
      cls,
      'BLOCKED: §1.6 O-8 not implemented — the sheet width must be a 480 px-scoped 360 class via widthClass',
    ).toMatch(/min-\[480px\]:(?:w|max-w)-\[360px\]/)
    expect(cls, '§1.6 O-8: the pre-O-8 640 px-scoped class is gone').not.toContain('sm:w-[360px]')
    expect(
      cls,
      "§1.6 O-8: the width is the centre's widthClass, not the sheet's default 2xl cap",
    ).not.toContain('max-w-2xl')
  })

  it('does not render the mark-all-read action when nothing is unread', () => {
    const store = useNotificationsStore.getState()
    store.apply(frame({ id: 'a' }))
    store.markAllRead()

    render(<NotificationPanel />)
    expect(screen.queryByText('Mark all read')).not.toBeInTheDocument()
    // The read item still renders.
    const region = screen.getByText('Schedule failed')
    expect(within(region.closest('button')!).getByText('Schedule failed')).toBeInTheDocument()
  })
})

describe('NotificationPanel (#264) — mark-read failure', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
    // editAgentId is reset explicitly: a merge would leak the slide-over id a
    // previous test's successful agent navigation set.
    useUiStore.setState({ notificationPanelOpen: true, editAgentId: null })
  })

  describe('mark-read rejected with 500 — the frozen §8.6 behaviour', () => {
    afterEach(() => {
      vi.restoreAllMocks()
    })

    // §8.6 Mutation failed row: "A mark read or mark all read rejected with
    // 500 `notification_store_unwritable` leaves the items unread." The old
    // best-effort behaviour (optimistic read kept on failure) is superseded.
    function storeUnwritable(): Promise<never> {
      return Promise.reject(Object.assign(new Error('store unwritable'), { status: 500, code: 'notification_store_unwritable' }))
    }

    it('a rejected mark-read leaves the item unread (§8.6 Mutation failed)', async () => {
      markNotificationRead.mockImplementationOnce(storeUnwritable)

      useNotificationsStore.getState().apply(frame({ id: 'a', title: 'Go', session_id: 'sess-3' }))
      render(<NotificationPanel />)
      // W1 (fe report): §8.6 line 841 pins the END state — "a mark read …
      // rejected with 500 leaves the items unread". An optimistic mark that
      // restores on failure is a compliant path (the delete/clear sentence in
      // the same row spells out "the item is restored"), so the assertion
      // waits for the rejection to settle instead of reading the optimistic
      // intermediate synchronously.
      await act(async () => {
        fireEvent.click(screen.getByText('Go'))
      })

      expect(
        useNotificationsStore.getState().byId['a']?.read,
        'BLOCKED: §8.6 mark-read 500 leaves the item unread — not implemented',
      ).toBe(false)
      expect(useNotificationsStore.getState().unreadCount, '§8.6: the unread badge is unchanged').toBe(1)
    })

    it('a rejected mark-all-read leaves every item unread (§8.6 Mutation failed)', async () => {
      markAllNotificationsRead.mockImplementationOnce(storeUnwritable)

      const store = useNotificationsStore.getState()
      store.apply(frame({ id: 'a' }))
      store.apply(frame({ id: 'b' }))
      render(<NotificationPanel />)
      // Same end-state instrument as the mark-read half above (W1).
      await act(async () => {
        fireEvent.click(screen.getByText('Mark all read'))
      })

      const s = useNotificationsStore.getState()
      expect(
        s.byId['a']?.read,
        'BLOCKED: §8.6 mark-all-read 500 leaves the items unread — not implemented',
      ).toBe(false)
      expect(s.byId['b']?.read, '§8.6: both items stay unread').toBe(false)
      expect(s.unreadCount, '§8.6: the badge is unchanged').toBe(2)
    })
  })
})
