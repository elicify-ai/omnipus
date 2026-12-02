// NotificationPanel.centre-states.test.tsx — the §8.6 state table (R-NC-6),
// driven through the REAL shell: AppShell owns the GET /notifications query
// (src/components/layout/AppShell.tsx::useQuery['notifications']) and hydrates
// the store, so loading/empty/failed states can only be exercised through it.
//
// ORACLE: notifications spec §8.6 state table (Loading / Empty (all) /
// Load failed nothing cached / Load failed cached items) and §8.4.3 rule 4
// ("refetch … on window focus") and §8.6 ("new live entries are announced
// once (polite) on created only; snapshot hydration and replays are never
// announced"). Never the code under test.
//
// MOCK BOUNDARY: only the process edge is doubled — '@/lib/api' (the REST
// client) and the heavy shell neighbours (Sidebar, OmnipusRuntimeProvider,
// MediaLightbox, router), exactly like
// src/components/layout/AppShell.quiet-disconnect.test.tsx. No production
// store or component is stubbed; the notifications query is the real
// react-query query with the real fetchNotifications wrapper replaced.

import React from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { act } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { AppState, NotificationList } from '@/lib/api/generated/openapi-types'

const apiMocks = vi.hoisted(() => ({
  fetchNotifications: vi.fn<() => Promise<NotificationList>>(),
}))

vi.mock('./Sidebar', () => ({ Sidebar: () => null }))
vi.mock('@/components/chat/MediaLightbox', () => ({ MediaLightbox: () => null }))
vi.mock('@/components/chat/OmnipusRuntimeProvider', () => ({
  OmnipusRuntimeProvider: ({ children }: { children?: React.ReactNode }) => children ?? null,
}))
vi.mock('@/hooks/useVersionCheck', () => ({ useVersionCheck: vi.fn() }))
vi.mock('@tanstack/react-router', () => ({
  Outlet: () => null,
  useRouter: () => ({ navigate: vi.fn() }),
  useNavigate: () => vi.fn(),
  useLocation: () => ({ pathname: '/' }),
  Link: ({ children }: { children?: React.ReactNode }) => React.createElement('a', null, children),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAppState: vi.fn().mockResolvedValue({ onboarding_complete: true, dev_mode_bypass: false, identity: { mode: 'local', edition: 'core', signed_in: false, blocked_reason: 'signed_out' } } satisfies AppState),
    fetchTasks: vi.fn().mockResolvedValue([]),
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchWorkspaces: vi.fn().mockResolvedValue([]),
    fetchNotifications: () => apiMocks.fetchNotifications(),
  }
})

import { AppShell } from './AppShell'
import { useNotificationsStore } from '@/store/notifications'
import { useChatStore } from '@/store/chat'
import { useUiStore } from '@/store/ui'
import { makeCreatedFrame, makeNotification } from '@/test/notifications-harness'

function emptyList(): NotificationList {
  return { items: [], unread_count: 0, revision: 0 }
}

function renderShell() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <AppShell />
    </QueryClientProvider>,
  )
  return client
}

beforeEach(() => {
  vi.clearAllMocks()
  useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
  // The centre sheet is open for every state below (§8.6 describes the sheet's
  // states, and the shell only seeds the store while mounted).
  useUiStore.setState({ notificationPanelOpen: true })
})

describe('§8.6 state table — Loading and Empty (all)', () => {
  it('Loading: first fetch in flight shows skeleton rows and never the empty list', async () => {
    apiMocks.fetchNotifications.mockReturnValueOnce(new Promise<NotificationList>(() => {}))
    renderShell()

    // The fetch itself is proof the state machine reached "first fetch in
    // flight" — independent of the skeleton, which is the thing under test.
    await waitFor(() => {
      expect(apiMocks.fetchNotifications).toHaveBeenCalled()
    })
    // W6 (fe report): the catalogued Skeleton adds .skeleton-shimmer only
    // after its 400 ms delay, so the shimmer is awaited, not read
    // synchronously.
    await waitFor(
      () => {
        expect(
          document.querySelector('.skeleton-shimmer'),
          'BLOCKED: §8.6 Loading state not implemented — skeleton rows while the first fetch is in flight',
        ).not.toBeNull()
      },
      { timeout: 2000 },
    )
    expect(screen.queryByText('No notifications'), '§8.6: a loading centre never shows the empty state').toBeNull()
  })

  it('Empty (all): the fetch succeeded with no items and the empty copy is "No notifications" (§8.6)', async () => {
    apiMocks.fetchNotifications.mockResolvedValueOnce(emptyList())
    renderShell()

    await waitFor(() => {
      expect(apiMocks.fetchNotifications).toHaveBeenCalled()
    })
    expect(
      screen.queryByText('No notifications'),
      'BLOCKED: §8.6 Empty (all) state not implemented — the table pins the copy "No notifications"',
    ).not.toBeNull()
  })
})

describe('§8.6 state table — Load failed, with and without cached items', () => {
  it('Load failed, nothing cached: query-error-state with Retry, never an empty list', async () => {
    apiMocks.fetchNotifications.mockRejectedValueOnce(new Error('gateway down'))
    renderShell()

    await waitFor(() => {
      expect(apiMocks.fetchNotifications).toHaveBeenCalled()
    })
    const failed = await waitFor(() => screen.getByTestId('query-error-state'), {
      timeout: 2000,
    }).catch(() => null)
    expect(
      failed,
      'BLOCKED: §8.6 Load failed (nothing cached) not implemented — a query-error-state with Retry, never an empty list',
    ).not.toBeNull()
    expect(screen.queryByText('Notifications could not be loaded.'), '§8.6 pins the failed-load copy').not.toBeNull()
    expect(screen.queryByText('No notifications'), '§8.6: a failed load must not render as empty').toBeNull()
  })

  it('Load failed, cached items: the cached list stays and a "Could not refresh" line appears with Retry', async () => {
    apiMocks.fetchNotifications.mockResolvedValueOnce({
      items: [makeNotification({ id: 'kept-1', title: 'Cached entry' })],
      unread_count: 1,
      revision: 1,
    })
    const client = renderShell()
    await screen.findByText('Cached entry')

    // The refetch fails. The trigger wiring (focus / re-auth) is pinned in
    // src/store/notifications.reconcile.test.tsx (row 6) and the focus test
    // below; this row pins what the user sees when a refetch fails.
    apiMocks.fetchNotifications.mockRejectedValueOnce(new Error('gateway down'))
    await act(async () => {
      await client.refetchQueries({ queryKey: ['notifications'] })
    })

    expect(screen.getByText('Cached entry'), '§8.6: cached items stay on a failed refetch').toBeInTheDocument()
    expect(
      screen.queryByText('Could not refresh — showing the last loaded list.'),
      'BLOCKED: §8.6 Load failed (cached) not implemented — the FormError line with the pinned copy',
    ).not.toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
      '§8.6: the failed refetch offers Retry',
    ).not.toBeNull()
  })
})

describe('§8.4.3 rule 4 and §8.6 announcements', () => {
  it('a window focus triggers a refetch even inside the list stale time', async () => {
    apiMocks.fetchNotifications.mockResolvedValue(emptyList())
    renderShell()
    await waitFor(() => {
      expect(apiMocks.fetchNotifications).toHaveBeenCalledTimes(1)
    })

    act(() => {
      window.dispatchEvent(new Event('focus'))
    })
    // §8.4.3 rule 4: ONE refetch per focus event — the initial load plus
    // exactly one. An exact count kills a refetch storm (every focus firing
    // several requests) that a >= check would wave through (CHECK lower
    // note).
    await waitFor(
      () => {
        expect(apiMocks.fetchNotifications.mock.calls.length, 'the focus refetch fired, exactly once').toBe(2)
      },
      { timeout: 2000 },
    ).catch(() => {
      expect(
        apiMocks.fetchNotifications.mock.calls.length,
        'BLOCKED: §8.4.3 rule 4 refetch-on-focus not implemented — the list must refetch on window focus, exactly once',
      ).toBe(2)
    })
  })

  it('new live entries are announced once, politely; hydration never announces (§8.6)', async () => {
    apiMocks.fetchNotifications.mockResolvedValueOnce(emptyList())
    renderShell()
    await waitFor(() => {
      expect(apiMocks.fetchNotifications).toHaveBeenCalled()
    })

    const politeAnnouncements = () =>
      screen
        .queryAllByRole('status')
        .filter((el) => el.textContent?.includes('Live entry'))
        .length

    // Hydration of the (empty) snapshot must not announce anything.
    expect(politeAnnouncements(), '§8.6: snapshot hydration is never announced').toBe(0)

    act(() => {
      useChatStore.getState().handleFrame(makeCreatedFrame(makeNotification({ id: 'live-1', title: 'Live entry' }), false))
    })

    expect(
      politeAnnouncements(),
      'BLOCKED: §8.6 live-announcement not implemented — a new live entry is announced once via a polite live region',
    ).toBe(1)

    // A replayed/duplicated created frame must not announce a second time.
    act(() => {
      useChatStore.getState().handleFrame(makeCreatedFrame(makeNotification({ id: 'live-1', title: 'Live entry' }), false))
    })
    expect(politeAnnouncements(), '§8.6: the announcement happens once, not per replay').toBe(1)
  })
})
