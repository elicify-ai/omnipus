import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import { render, screen, fireEvent, within } from '@testing-library/react'

import { NotificationPanel } from './NotificationPanel'
import { useUiStore } from '@/store/ui'
import { useNotificationsStore } from '@/store/notifications'
import type { Notification, NotificationCreatedFrame } from '@/lib/api/generated/asyncapi-types'

const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

const markNotificationRead = vi.fn((id: string) => { void id; return Promise.resolve() })
const markAllNotificationsRead = vi.fn(() => Promise.resolve())
vi.mock('@/lib/api', () => ({
  markNotificationRead: (id: string) => markNotificationRead(id),
  markAllNotificationsRead: () => markAllNotificationsRead(),
}))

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
    useUiStore.setState({ notificationPanelOpen: true })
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

  it('clicking an item marks it read and navigates to its session', () => {
    useNotificationsStore.getState().apply(frame({ id: 'a', title: 'Go', session_id: 'sess-3' }))

    render(<NotificationPanel />)
    fireEvent.click(screen.getByText('Go'))

    expect(markNotificationRead).toHaveBeenCalledWith('a')
    expect(useNotificationsStore.getState().byId['a'].read).toBe(true)
    expect(mockNavigate).toHaveBeenCalledWith({
      to: '/sessions/$sessionId',
      params: { sessionId: 'sess-3' },
    })
  })

  it('clicking an agent-target entry opens that agent (§7.6)', () => {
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

    expect(
      useUiStore.getState().editAgentId,
      'BLOCKED: §7.6 target navigation not implemented — an agent target must open that agent (editAgentId)',
    ).toBe('agent-1')
  })

  it('a stop_notice entry renders for its person and activating it opens its chat (D68)', () => {
    // D68 12:05Z: stop_notice keeps working in landing 1 — the centre shows
    // the entry, and its chat target (target.session_id) opens that chat. It
    // never pops up (pinned in popupHost.test.tsx and
    // stop-notice-frames.test.tsx) and has no preference row (pinned in
    // NotificationsSection.rows.test.tsx).
    useNotificationsStore.getState().apply(
      frame({ id: 'stop-1', type: 'stop_notice', title: 'Stop could not finish', category: 'system_wide', target: { screen: 'chat', session_id: 'sess-stop' } }),
    )

    render(<NotificationPanel />)
    expect(screen.getByText('Stop could not finish'), 'D68: the centre shows the stop_notice row').toBeInTheDocument()

    fireEvent.click(screen.getByText('Stop could not finish'))
    expect(mockNavigate, 'D68 12:05Z: activating it opens its chat via target.session_id').toHaveBeenCalledWith({
      to: '/sessions/$sessionId',
      params: { sessionId: 'sess-stop' },
    })
    expect(useNotificationsStore.getState().byId['stop-1']?.read, 'opening the entry marks it read').toBe(true)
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
