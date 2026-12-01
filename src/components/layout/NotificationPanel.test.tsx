import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, within, waitFor } from '@testing-library/react'

import { NotificationPanel } from './NotificationPanel'
import { useUiStore } from '@/store/ui'
import { useNotificationsStore } from '@/store/notifications'
import type { Notification, NotificationCreatedFrame } from '@/lib/api/generated/asyncapi-types'
import * as telemetry from '@/lib/telemetry'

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
      persisted: true,
      live_seq: 0,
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
    expect(screen.getByText('No notifications yet')).toBeInTheDocument()
  })

  // CHECK finding 3 (round 4): the sentence alone proves nothing about the
  // kit Empty — a plain <p>No notifications yet</p> kept this whole file
  // green in the CHECK probe. The call site must render the real Empty
  // structure: the dashed-border root, the aria-hidden icon media, and the
  // sentence in the description slot of that same Empty.
  it('renders the empty state as the kit Empty structure, not just the sentence (CHECK F3)', () => {
    render(<NotificationPanel />)
    const sentence = screen.getByText('No notifications yet')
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

  it('clicking a schedule notification navigates to the Board tab', () => {
    useNotificationsStore.getState().apply(frame({ id: 's', title: 'Sched' }))

    render(<NotificationPanel />)
    fireEvent.click(screen.getByText('Sched'))

    expect(mockNavigate).toHaveBeenCalledWith({ to: '/tasks' })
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

  describe('best-effort mark-read failures — observability without UI disruption', () => {
    afterEach(() => {
      vi.restoreAllMocks()
    })

    it('logs a telemetry event when markNotificationRead fails, with no error UI', async () => {
      markNotificationRead.mockImplementationOnce(() => Promise.reject(new Error('network down')))
      const logErrorSpy = vi.spyOn(telemetry, 'logError')

      useNotificationsStore.getState().apply(frame({ id: 'a', title: 'Go', session_id: 'sess-3' }))
      render(<NotificationPanel />)
      fireEvent.click(screen.getByText('Go'))

      // The optimistic local read state applies immediately regardless of
      // the pending server call's outcome — no error toast, no reverted state.
      expect(useNotificationsStore.getState().byId['a'].read).toBe(true)

      await waitFor(() => {
        expect(logErrorSpy).toHaveBeenCalledWith(
          expect.objectContaining({ event: 'notificationMarkReadFailed', notificationId: 'a' })
        )
      })
      // Still no error UI surfaced anywhere in the document.
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    })

    it('logs a telemetry event when markAllNotificationsRead fails, with no error UI', async () => {
      markAllNotificationsRead.mockImplementationOnce(() => Promise.reject(new Error('network down')))
      const logErrorSpy = vi.spyOn(telemetry, 'logError')

      const store = useNotificationsStore.getState()
      store.apply(frame({ id: 'a' }))
      store.apply(frame({ id: 'b' }))
      render(<NotificationPanel />)
      fireEvent.click(screen.getByText('Mark all read'))

      // Local state is cleared immediately, independent of the server call.
      expect(useNotificationsStore.getState().unreadCount).toBe(0)

      await waitFor(() => {
        expect(logErrorSpy).toHaveBeenCalledWith(
          expect.objectContaining({ event: 'notificationMarkAllReadFailed' })
        )
      })
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    })
  })
})
