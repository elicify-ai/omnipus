// NotificationPanel.centre-rows.test.tsx — the §8.6 centre structure:
// the category filter (segmented control, counts, arrow keys), the row split
// (primary button + separate Delete icon-button), resolved "Handled", the
// Clear all confirm-dialog (D17), the §8.6 Mutation-failed row for delete and
// clear (500 `notification_store_unwritable` restores the item), and the
// focus-repair rule.
//
// ORACLE: notifications spec §8.6 (bullets + state table), §6 (the kind →
// category mapping behind the filter counts), §7.2/§8.4.3 (the cleared frame
// the filter-empty and focus-repair scenarios arrive on), D17 (confirm-dialog
// is a dialog the user opens). Never the code under test.
//
// MOCK BOUNDARY: '@/lib/api' (the REST client) only; every store is real and
// seeded through the production frame path (apply / chat handleFrame). The
// delete/clear REST wrappers do not exist in '@/lib/api' yet — the two
// hoisted mocks below stand in at the same process edge and are wired by WP-4
// (first failure for those rows is the missing UI control, so the mock is
// never the oracle today).

import { act } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, within } from '@testing-library/react'

import { NotificationPanel } from './NotificationPanel'
import { useAuthStore } from '@/store/auth'
import { useNotificationsStore } from '@/store/notifications'
import { useChatStore } from '@/store/chat'
import { useUiStore } from '@/store/ui'
import {
  makeChangedFrame,
  makeClearedFrame,
  makeCreatedFrame,
  makeNotificationList,
  makeNotification,
} from '@/test/notifications-harness'

const apiMocks = vi.hoisted(() => ({
  deleteNotification: vi.fn<(id: string) => Promise<void>>(),
  clearNotifications: vi.fn<() => Promise<void>>(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    markNotificationRead: vi.fn().mockResolvedValue(undefined),
    markAllNotificationsRead: vi.fn().mockResolvedValue(undefined),
    deleteNotification: (id: string) => apiMocks.deleteNotification(id),
    clearNotifications: () => apiMocks.clearNotifications(),
  }
})

function seed() {
  const store = useNotificationsStore.getState()
  // §6: task_failed → Tasks & plans; approval_requested → Needs you;
  // knowledge_drift → System-wide. Two unread task failures, one unread
  // approval, one read system-wide entry — plus a stop_notice (D68: kept in
  // landing 1, category system_wide, unread).
  store.apply(makeCreatedFrame(makeNotification({ id: 't-1', type: 'task_failed', title: 'First', revision: 1 }), false))
  store.apply(makeCreatedFrame(makeNotification({ id: 't-2', type: 'task_failed', title: 'Second', revision: 2 }), false))
  store.apply(makeCreatedFrame(makeNotification({ id: 'n-1', type: 'approval_requested', title: 'Approval', revision: 3 }), false))
  store.apply(makeCreatedFrame(makeNotification({ id: 's-1', type: 'knowledge_drift', title: 'Drift', read: true, revision: 4 }), false))
  store.apply(makeCreatedFrame(makeNotification({ id: 's-2', type: 'stop_notice', title: 'Stop could not finish', revision: 5 }), false))
}

function filterOption(name: RegExp): HTMLElement {
  const option = screen.queryByRole('button', { name })
  expect(
    option,
    'BLOCKED: §8.6 filter not implemented — the segmented control All · Needs you · Tasks & plans · System-wide is missing',
  ).not.toBeNull()
  return option!
}

function dialogConfirm(dialog: HTMLElement): HTMLElement {
  // The catalogue confirm-dialog marks its confirm action with
  // data-confirm-dialog-action (src/components/ui/confirm-dialog.tsx).
  const marked = dialog.querySelector('[data-confirm-dialog-action]') as HTMLElement | null
  if (marked) return marked
  return within(dialog).getByRole('button', { name: /clear/i })
}

beforeEach(() => {
  vi.clearAllMocks()
  useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
  useUiStore.setState({ notificationPanelOpen: true })
  seed()
})

describe('§8.6 filter — segmented control with counts and arrow keys', () => {
  it('offers exactly the four options, each with its unread count (§8.6)', () => {
    render(<NotificationPanel />)

    const all = filterOption(/^All$/)
    const needsYou = filterOption(/Needs you/)
    const tasks = filterOption(/Tasks & plans/)
    const systemWide = filterOption(/System-wide/)

    // §8.6: "each with its count (unread items in that category)"; §6 maps
    // task_failed → Tasks & plans (2 unread), approval_requested → Needs you
    // (1 unread), System-wide counts the unread stop_notice (D68: stop_notice
    // is category system_wide in landing 1; the read knowledge_drift entry
    // does not count).
    expect(within(tasks).getByText('2'), 'Tasks & plans counts its 2 unread').toBeInTheDocument()
    expect(within(needsYou).getByText('1'), 'Needs you counts its 1 unread').toBeInTheDocument()
    expect(within(systemWide).getByText('1'), 'System-wide counts its 1 unread (the D68 stop_notice)').toBeInTheDocument()
    expect(within(all).getByText('4'), 'All counts all 4 unread').toBeInTheDocument()

    // A segmented control: single-select pressed state (catalogue contract,
    // src/components/ui/segmented-control.tsx).
    expect(all).toHaveAttribute('aria-pressed')
  })

  it('arrow keys move the pressed option in the filter order — ArrowRight from All presses Needs you (§8.6)', () => {
    render(<NotificationPanel />)

    const all = filterOption(/^All$/)
    expect(all).toHaveAttribute('aria-pressed', 'true')
    fireEvent.keyDown(all, { key: 'ArrowRight' })

    // §8.6: "All · Needs you · Tasks & plans · System-wide" — the options move
    // in that order, so the right neighbour of All is Needs you.
    const needsYou = screen.queryByRole('button', { name: /Needs you/ })
    expect(
      needsYou,
      'BLOCKED: §8.6 filter arrow-key movement not implemented — arrow keys move between options',
    ).not.toBeNull()
    expect(needsYou!, '§8.6 filter order: ArrowRight from All lands on Needs you').toHaveAttribute(
      'aria-pressed',
      'true',
    )
    expect(all, '§8.6: single-select — All is no longer pressed').toHaveAttribute('aria-pressed', 'false')
  })

  it('Empty (filter): "Nothing under {category}" with Show all (§8.6 state table)', () => {
    render(<NotificationPanel />)

    // Another tab clears the only Needs-you entry (§7.2 one cleared frame).
    // Items still exist (Tasks & plans, System-wide), but none in Needs you.
    act(() => {
      useChatStore.getState().handleFrame(makeClearedFrame(['n-1'], { revision: 9 }))
    })

    expect(
      screen.queryByText('Approval'),
      'BLOCKED: §8.4.3 rule 2 not implemented — the cleared frame must remove the Needs-you entry first',
    ).toBeNull()

    // The "Empty (filter)" state exists only while THAT filter is selected
    // (W3, fe report): select Needs you, which now has no items.
    fireEvent.click(filterOption(/Needs you/))

    expect(
      screen.queryByText('Nothing under Needs you'),
      'BLOCKED: §8.6 Empty (filter) not implemented — "Nothing under {category}" with Show all',
    ).not.toBeNull()
    expect(screen.queryByRole('button', { name: 'Show all' }), '§8.6: Show all returns to All').not.toBeNull()
  })

  it('a stop_notice entry sits under System-wide (D68: category system_wide in landing 1)', () => {
    render(<NotificationPanel />)

    // On All, the entry is rendered like any other (the §8.6 filter has no
    // stop_notice option of its own — the filter lists only the three
    // categories, §1.6).
    expect(screen.queryByText('Stop could not finish'), 'D68: the centre shows the stop_notice row').not.toBeNull()

    fireEvent.click(filterOption(/System-wide/))
    expect(
      screen.queryByText('Stop could not finish'),
      'D68 12:05Z: stop_notice is category system_wide, so the row sits under System-wide',
    ).not.toBeNull()
    expect(screen.queryByText('First'), 'the narrow shows its own category only').toBeNull()
    expect(screen.queryByText('Approval'), 'the narrow shows its own category only').toBeNull()
  })
})

describe('§8.6 rows — split actions and resolved state', () => {
  it('each row has a separate Delete icon-button named "Delete notification: {title}" (§8.6)', () => {
    render(<NotificationPanel />)

    expect(
      screen.queryByRole('button', { name: 'Delete notification: First' }),
      'BLOCKED: §8.6 row split not implemented — Delete must be a separate icon-button with the pinned accessible name',
    ).not.toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Delete notification: Second' }),
      '§8.6: every row carries its own delete control',
    ).not.toBeNull()
  })

  it('a resolved entry shows "Handled" (§8.6)', () => {
    useNotificationsStore.getState().apply(
      makeCreatedFrame(
        makeNotification({ id: 'done-1', type: 'task_failed', title: 'Resolved one', read: true, resolved_at_ms: 1234, revision: 5 }),
        false,
      ),
    )
    render(<NotificationPanel />)

    expect(
      screen.queryByText('Handled'),
      'BLOCKED: §8.6 resolved marker not implemented — a resolved row shows "Handled"',
    ).not.toBeNull()
  })
})

describe('§8.6 header actions and the Mutation-failed row', () => {
  it('Clear all is a button that opens a confirm-dialog the user confirms (§8.6, D17)', () => {
    render(<NotificationPanel />)

    const clearAll = screen.queryByRole('button', { name: 'Clear all' })
    expect(clearAll, 'BLOCKED: §8.6 Clear all not implemented — header button next to Mark all read').not.toBeNull()

    // D17: the dialog is opened by the user, and the clear fires only on
    // confirm — nothing happens on the button click itself.
    fireEvent.click(clearAll!)
    const dialog = screen.queryByRole('alertdialog')
    expect(dialog, 'BLOCKED: D17 not implemented — Clear all must open a confirm-dialog').not.toBeNull()
    expect(apiMocks.clearNotifications, 'D17: no store change before the user confirms').not.toHaveBeenCalled()

    fireEvent.click(dialogConfirm(dialog!))
    expect(
      apiMocks.clearNotifications,
      'BLOCKED: §8.6 Clear all not wired — confirming the dialog performs the clear',
    ).toHaveBeenCalledTimes(1)
  })

  it('a delete rejected with 500 restores the item and offers Retry that repeats the same call (§8.6 Mutation failed)', async () => {
    apiMocks.deleteNotification.mockRejectedValueOnce(
      Object.assign(new Error('store unwritable'), { status: 500, code: 'notification_store_unwritable' }),
    )
    apiMocks.deleteNotification.mockResolvedValueOnce(undefined)
    render(<NotificationPanel />)

    const del = screen.queryByRole('button', { name: 'Delete notification: First' })
    expect(del, 'BLOCKED: §8.6 row split not implemented — the delete control is the failure trigger').not.toBeNull()
    fireEvent.click(del!)

    // No optimistic loss: the item is still there while the write failed
    // (the restore lands after the rejection resolves — assert it async).
    await vi.waitFor(() => {
      expect(screen.getByText('First'), '§8.6: the item is restored (no optimistic loss)').toBeInTheDocument()
    })
    // §8.6 Mutation failed (clarified 2026-12-02): the sentence names only
    // the state — "Could not delete." — and Retry is a SEPARATE button after
    // it; the spec dropped the "— Retry" join.
    expect(
      await screen.findByText('Could not delete.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §8.6 Mutation failed not implemented — the row shows "Could not delete."',
    ).not.toBeNull()
    const deleteRetry = screen.getByRole('button', { name: 'Retry' })
    expect(
      screen.getByText('Could not delete.').compareDocumentPosition(deleteRetry) & Node.DOCUMENT_POSITION_FOLLOWING,
      '§8.6: Retry follows the sentence',
    ).toBeTruthy()

    // Retry repeats the SAME call and it succeeds this time.
    fireEvent.click(deleteRetry)
    await vi.waitFor(() => expect(apiMocks.deleteNotification).toHaveBeenCalledTimes(2))
    expect(apiMocks.deleteNotification.mock.calls[0]?.[0], '§8.6: Retry repeats the same call').toBe(
      apiMocks.deleteNotification.mock.calls[1]?.[0],
    )
    await vi.waitFor(() => expect(screen.queryByText('First')).toBeNull())
    expect(screen.queryByText('Could not delete'), 'the recovery clears the failure line').toBeNull()
  })

  it('a Clear all rejected with 500 restores every item and the header offers Retry (§8.6 Mutation failed)', async () => {
    apiMocks.clearNotifications.mockRejectedValueOnce(
      Object.assign(new Error('store unwritable'), { status: 500, code: 'notification_store_unwritable' }),
    )
    render(<NotificationPanel />)

    const clearAll = screen.queryByRole('button', { name: 'Clear all' })
    expect(clearAll, 'BLOCKED: §8.6 Clear all not implemented — the header button is the failure trigger').not.toBeNull()
    fireEvent.click(clearAll!)
    const dialog = screen.queryByRole('alertdialog')
    expect(dialog, 'BLOCKED: D17 not implemented — the Clear all confirm-dialog').not.toBeNull()
    fireEvent.click(dialogConfirm(dialog!))

    // The restore lands after the rejection resolves — assert async.
    await vi.waitFor(() => {
      expect(screen.getByText('First'), '§8.6: items are restored (no optimistic loss)').toBeInTheDocument()
      expect(screen.getByText('Approval'), '§8.6: every item is restored').toBeInTheDocument()
    })
    // §8.6 Mutation failed (clarified 2026-12-02): "Could not clear." with a
    // separate Retry button after it (never the joined "— Retry" sentence) —
    // the same order pin the delete test carries (CHECK residual b).
    expect(
      await screen.findByText('Could not clear.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §8.6 Mutation failed not implemented — the header shows "Could not clear."',
    ).not.toBeNull()
    const clearRetry = screen.getByRole('button', { name: 'Retry' })
    expect(
      screen.getByText('Could not clear.').compareDocumentPosition(clearRetry) & Node.DOCUMENT_POSITION_FOLLOWING,
      '§8.6: Retry follows the sentence',
    ).toBeTruthy()
    await vi.waitFor(() => {
      expect(useNotificationsStore.getState().unreadCount, '§8.6: the badge is restored (4 unread: t-1, t-2, n-1 and the D68 stop_notice)').toBe(4)
    })
  })

  // Gate round 1 U5 (silent-failure F4): the failure state is PER ROW — two
  // deletes failing while both errors stand means BOTH rows show their own
  // "Could not delete." + Retry, and each Retry re-sends its own id. A single
  // shared failure slot loses the first row's error the moment the second
  // fails (§8.6 Mutation failed: "the row or header shows …" — a row state).
  it('gate1 U5: two overlapping delete failures each keep their own error and Retry', async () => {
    apiMocks.deleteNotification.mockRejectedValueOnce(
      Object.assign(new Error('store unwritable'), { status: 500, code: 'notification_store_unwritable' }),
    )
    apiMocks.deleteNotification.mockRejectedValueOnce(
      Object.assign(new Error('store unwritable'), { status: 500, code: 'notification_store_unwritable' }),
    )
    render(<NotificationPanel />)

    // The delete is optimistic: the row leaves the list while the call is in
    // flight and comes back when the failure is restored — so each row
    // element is captured only AFTER its failure has landed.
    fireEvent.click(screen.getByRole('button', { name: 'Delete notification: First' }))
    await vi.waitFor(() => {
      expect(screen.getByText('First'), 'setup: the failed delete restored the row').toBeInTheDocument()
    })
    const firstRow = screen.getByText('First').closest('li') as HTMLElement
    expect(
      within(firstRow).getByText('Could not delete.'),
      'setup: the first delete failed into its own row',
    ).toBeInTheDocument()

    // The second delete fails while the first error is still standing.
    fireEvent.click(screen.getByRole('button', { name: 'Delete notification: Second' }))
    await vi.waitFor(() => {
      expect(screen.getByText('Second'), 'setup: the second failed delete restored its row').toBeInTheDocument()
    })
    const secondRow = screen.getByText('Second').closest('li') as HTMLElement
    expect(
      within(secondRow).getByText('Could not delete.'),
      '§8.6 Mutation failed: the second failing row shows its own error',
    ).toBeInTheDocument()

    expect(
      within(screen.getByText('First').closest('li') as HTMLElement).queryByText('Could not delete.'),
      'BLOCKED: gate1 U5 not implemented — the first row lost its error when the second failed (a single shared failure slot)',
    ).not.toBeNull()

    // Each row offers its own Retry, and First's Retry repeats FIRST's call.
    const firstRetry = within(screen.getByText('First').closest('li') as HTMLElement).getByRole('button', { name: 'Retry' })
    expect(
      within(secondRow).getByRole('button', { name: 'Retry' }),
      '§8.6: the second failing row offers its own Retry too',
    ).toBeInTheDocument()
    fireEvent.click(firstRetry)
    await vi.waitFor(() => expect(apiMocks.deleteNotification).toHaveBeenCalledTimes(3))
    expect(
      apiMocks.deleteNotification.mock.calls[2]?.[0],
      "§8.6: the row's Retry repeats the same call — its own id, not the other row's",
    ).toBe('t-1')
  })
})

describe('§8.6 focus repair', () => {
  it('when the focused row is cleared from another tab, focus moves to the next row', () => {
    render(<NotificationPanel />)

    const second = screen.getByText('Second').closest('button') as HTMLElement
    second.focus()
    expect(document.activeElement).toBe(second)

    // Another tab cleared 'Second' (§7.2 one cleared frame, all ids).
    act(() => {
      useChatStore.getState().handleFrame(makeClearedFrame(['t-2'], { revision: 6 }))
    })

    expect(
      screen.queryByText('Second'),
      'BLOCKED: §8.4.3 rule 2 not implemented — the cleared frame must remove the focused row first',
    ).toBeNull()
    const active = document.activeElement?.textContent ?? ''
    // W2 (fe report): the seed's store order is newest-first — [s-2 'Stop…',
    // s-1 'Drift', n-1 'Approval', t-2 'Second', t-1 'First'] — so the row
    // AFTER the cleared 'Second' is 'First' (§8.6 line 831: next row, else
    // previous, else the filter). The old expectation named 'Third', which is
    // not in the seed at all.
    expect(
      active.includes('First'),
      '§8.6 focus repair: focus moves to the NEXT row (else previous, else the filter)',
    ).toBe(true)
  })
})

describe('in-flight delete and Clear all (§8.4.3 rule 1, CA ruling 3 Dec 2026, choice B)', () => {
  // The shared beforeEach does not reset every store field the ruling's paths
  // touch (pendingRemovals, floor, accepting, the retryList wiring); these
  // tests start from a FULLY fresh store, then seed.
  beforeEach(() => {
    useNotificationsStore.setState({
      byId: {}, wire: {}, order: [], unreadCount: 0,
      floorRevision: 0, floorList: null, pendingRemovals: {}, accepting: true,
      listLoad: 'ready', retryList: null,
    })
    seed()
  })

  // "An upsert for an id whose delete is in flight is dropped (no apply, no
  // pop-up, no announcement). On a failed delete the item is restored and the
  // list is refetched." The store half is pinned in
  // notifications.reconcile.test.tsx; this is the user-visible flow.
  it('in-flight delete: upserts for the id are dropped, a 500 restores it, the list refetches once and E shows its handled state (3 Dec ruling B)', async () => {
    // Hold the DELETE in flight.
    let rejectDelete: (err: unknown) => void = () => {}
    apiMocks.deleteNotification.mockImplementationOnce(
      () => new Promise<void>((_, reject) => (rejectDelete = reject)),
    )
    // The shell's list refetch, wired as the store's retryList — the test
    // plays the shell (its query is the refetch; what the refetch ANSWERS is
    // driven here through the store's own hydrate, rule 3's seam).
    const refetches = vi.fn(() => {
      useNotificationsStore.getState().hydrate(
        makeNotificationList([
          makeNotification({ id: 't-1', type: 'task_failed', title: 'First', revision: 6, read: true, resolved_at_ms: 1 }),
          makeNotification({ id: 't-2', type: 'task_failed', title: 'Second', revision: 2 }),
          makeNotification({ id: 'n-1', type: 'approval_requested', title: 'Approval', revision: 3 }),
          makeNotification({ id: 's-1', type: 'knowledge_drift', title: 'Drift', read: true, revision: 4 }),
          makeNotification({ id: 's-2', type: 'stop_notice', title: 'Stop could not finish', revision: 5 }),
        ], { revision: 6, unread_count: 3 }),
      )
    })
    useNotificationsStore.getState().setListLoad('ready', refetches)
    render(<NotificationPanel />)

    // E = the seeded 'First' (t-1, rev 1, unread). Delete it; the call hangs.
    fireEvent.click(screen.getByRole('button', { name: 'Delete notification: First' }))
    await vi.waitFor(() => {
      expect(screen.queryByText('First'), 'setup: the optimistic removal took E away').toBeNull()
    })

    // While the DELETE is in flight: a changed E (rev 6, resolved/handled)
    // and then a replayed created E (its original revision, popup) arrive.
    act(() => {
      useChatStore.getState().handleFrame(
        makeChangedFrame('resolved', makeNotification({ id: 't-1', type: 'task_failed', title: 'First', revision: 6, read: true, resolved_at_ms: 1 })),
      )
    })
    act(() => {
      useChatStore.getState().handleFrame(makeCreatedFrame(makeNotification({ id: 't-1', type: 'task_failed', title: 'First', revision: 1 }), true))
    })

    expect(
      screen.queryByText('First'),
      'BLOCKED: the in-flight-delete drop not implemented — an upsert for the id being deleted brought the row back',
    ).toBeNull()
    expect(
      screen.queryAllByRole('status').map((el) => el.textContent).join('|'),
      'no announcement for the dropped frames — no "New notification" for an id whose delete is in flight',
    ).not.toContain('New notification')
    expect(refetches, 'the dropped frames cause no refetch — only a FAILED delete does').not.toHaveBeenCalled()

    // The DELETE fails with a 500: E comes back with "Could not delete." +
    // Retry, and the list is refetched ONCE at once.
    await act(async () => {
      rejectDelete(Object.assign(new Error('store unwritable'), { status: 500, code: 'notification_store_unwritable' }))
    })
    expect(
      await screen.findByText('Could not delete.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: the failed in-flight delete must show "Could not delete." on the restored row',
    ).not.toBeNull()
    expect(
      screen.getByText('First'),
      'the failed delete restores E (no optimistic loss)',
    ).toBeInTheDocument()
    expect(
      refetches,
      'BLOCKED: the refetch-on-failed-delete not implemented — the list is refetched exactly once',
    ).toHaveBeenCalledTimes(1)

    // The refetched list carries E at revision 6 (handled) — E then shows
    // handled, not its pre-delete unread copy.
    await vi.waitFor(() => {
      expect(screen.getByText('Handled'), 'E shows its handled state from the refetched list').toBeInTheDocument()
    })
    expect(
      useNotificationsStore.getState().wire['t-1']?.revision,
      'E is at its rev-6 handled state, not the restored rev-1 copy',
    ).toBe(6)
  })

  it('CONTROL: the same interleaved frames with the DELETE succeeding — E stays gone and no refetch fires', async () => {
    const refetches = vi.fn()
    useNotificationsStore.getState().setListLoad('ready', refetches)
    // Hold the DELETE so the frames genuinely arrive while the id is pending
    // (a promise that resolves on the first tick would settle before them).
    let resolveDelete: () => void = () => {}
    apiMocks.deleteNotification.mockImplementationOnce(
      () => new Promise<void>((resolve) => (resolveDelete = resolve)),
    )
    render(<NotificationPanel />)

    fireEvent.click(screen.getByRole('button', { name: 'Delete notification: First' }))
    await vi.waitFor(() => {
      expect(screen.queryByText('First'), 'setup: E is optimistically gone').toBeNull()
    })
    act(() => {
      useChatStore.getState().handleFrame(
        makeChangedFrame('resolved', makeNotification({ id: 't-1', type: 'task_failed', title: 'First', revision: 6, read: true, resolved_at_ms: 1 })),
      )
    })
    act(() => {
      useChatStore.getState().handleFrame(makeCreatedFrame(makeNotification({ id: 't-1', type: 'task_failed', title: 'First', revision: 1 }), true))
    })
    expect(
      screen.queryAllByText('First').length,
      'the same frames are dropped while the id is merely pending (no failure involved)',
    ).toBe(0)

    // The DELETE then SUCCEEDS: settleRemoval clears the pending id; the
    // dropped frames stay dropped — E stays gone.
    await act(async () => {
      resolveDelete()
    })
    expect(screen.queryByText('First'), 'E stays gone after a successful delete').toBeNull()
    expect(
      refetches,
      'a successful delete causes no list refetch',
    ).not.toHaveBeenCalled()
    expect(screen.queryByText('Could not delete.'), 'no failure line on success').toBeNull()
  })

  it('in-flight Clear all: upserts for cleared ids are dropped; a 500 restores them and refetches once (3 Dec ruling B extended — AWAITS CA CONFIRMATION)', async () => {
    // The 3 Dec ruling names "an id whose delete is in flight"; Clear all is
    // the developer's extension of the same pendingRemovals path. This pin
    // follows the ruling's line; the report marks it as awaiting the CA.
    let rejectClear: (err: unknown) => void = () => {}
    apiMocks.clearNotifications.mockImplementationOnce(
      () => new Promise<void>((_, reject) => (rejectClear = reject)),
    )
    const refetches = vi.fn()
    useNotificationsStore.getState().setListLoad('ready', refetches)
    render(<NotificationPanel />)

    fireEvent.click(screen.getByRole('button', { name: 'Clear all' }))
    fireEvent.click(dialogConfirm(screen.getByRole('alertdialog')))
    await vi.waitFor(() => {
      expect(screen.queryByText('First'), 'setup: the optimistic clear took the rows away').toBeNull()
    })

    // Frames for cleared ids while the clear is in flight: dropped.
    act(() => {
      useChatStore.getState().handleFrame(makeCreatedFrame(makeNotification({ id: 't-1', type: 'task_failed', title: 'First', revision: 7 }), true))
    })
    act(() => {
      useChatStore.getState().handleFrame(
        makeChangedFrame('updated', makeNotification({ id: 't-2', type: 'task_failed', title: 'Second', revision: 8 })),
      )
    })
    expect(screen.queryByText('First'), 'BLOCKED: an upsert for a cleared id resurrected it').toBeNull()
    expect(screen.queryByText('Second'), 'an upsert for the second cleared id is dropped too').toBeNull()

    // The clear fails with a 500: every row comes back, the header offers
    // Retry, and the list is refetched once.
    await act(async () => {
      rejectClear(Object.assign(new Error('store unwritable'), { status: 500, code: 'notification_store_unwritable' }))
    })
    expect(
      await screen.findByText('Could not clear.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: the failed clear must show "Could not clear."',
    ).not.toBeNull()
    expect(screen.getByText('First'), 'the failed clear restores the rows (no optimistic loss)').toBeInTheDocument()
    expect(refetches, 'the failed clear refetches the list once, like a failed delete').toHaveBeenCalledTimes(1)
  })

  // Round 9 N1 (Mac architect 08:33Z; docs/notifications.md:38): the list
  // refetch answering WHILE the delete is in flight must not bring the row
  // back — a list is an upsert of every row, and an upsert for a pending id
  // is dropped (choice B). The delete's own answer decides what the user
  // sees: 500 → the row returns WITH its "Could not delete." + Retry.
  it('N1: a list refetch during the in-flight delete keeps the row hidden; the failed delete still brings it back with its failure', async () => {
    let rejectDelete: (err: unknown) => void = () => {}
    apiMocks.deleteNotification.mockImplementationOnce(
      () => new Promise<void>((_, reject) => (rejectDelete = reject)),
    )
    // The refetch this time answers with a list that STILL CARRIES t-1 —
    // exactly the answer that resurrected the row before the fix.
    const refetches = vi.fn(() => {
      useNotificationsStore.getState().hydrate(
        makeNotificationList([
          makeNotification({ id: 't-1', type: 'task_failed', title: 'First', revision: 6 }),
          makeNotification({ id: 't-2', type: 'task_failed', title: 'Second', revision: 2 }),
          makeNotification({ id: 'n-1', type: 'approval_requested', title: 'Approval', revision: 3 }),
          makeNotification({ id: 's-1', type: 'knowledge_drift', title: 'Drift', read: true, revision: 4 }),
          makeNotification({ id: 's-2', type: 'stop_notice', title: 'Stop could not finish', revision: 5 }),
        ], { revision: 6, unread_count: 4 }),
      )
    })
    useNotificationsStore.getState().setListLoad('ready', refetches)
    render(<NotificationPanel />)

    fireEvent.click(screen.getByRole('button', { name: 'Delete notification: First' }))
    await vi.waitFor(() => {
      expect(
        screen.queryByText('First'),
        'setup: the optimistic removal took the row away',
      ).toBeNull()
    })

    // The refetch fires while the delete is still pending (the shell's
    // window-focus refetch, played here through the store's retryList seam).
    await act(async () => {
      refetches()
    })
    expect(
      screen.queryByText('First'),
      'BLOCKED: N1 not implemented — the refetched list brought the deleting row back while its delete is in flight',
    ).toBeNull()
    expect(
      screen.queryByText('Could not delete.'),
      'the hidden row shows no failure line while its delete is undecided',
    ).toBeNull()
    // The rest of the list updated (the refetch applied; only E stayed out).
    expect(screen.getByText('Approval'), 'the refetched list’s other rows are showing').toBeInTheDocument()

    // The delete answers 500: the row returns, with its own failure line.
    await act(async () => {
      rejectDelete(Object.assign(new Error('boom'), { status: 500, code: 'notification_store_unwritable' }))
    })
    expect(
      await screen.findByText('Could not delete.', {}, { timeout: 2000 }).catch(() => null),
      'the failed delete shows "Could not delete."',
    ).not.toBeNull()
    expect(
      within(screen.getByText('First').closest('li')!).getByText('Could not delete.'),
      'the failure line sits in E’s own row',
    ).toBeInTheDocument()
    expect(
      within(screen.getByText('First').closest('li')!).getByRole('button', { name: /retry/i }),
      '§8.6/§1509: the row’s failure carries its Retry',
    ).toBeInTheDocument()
  })

  // S1-R7-2 at the panel level (founder: fix now; the http-layer pin is
  // http.csrf-retry.test.ts): A's Clear all gets a CSRF 403, A signs out and
  // B signs in before the answer — the transport must not replay the DELETE
  // (no second DELETE reaches the server as B), and the panel must neither
  // report a failure nor touch B's rows (its own sameUser guard).
  it('S1-R7-2: a Clear-all CSRF 403 answering after the user changed sends no replayed DELETE and reports nothing to B', async () => {
    let rejectClear: (err: unknown) => void = () => {}
    apiMocks.clearNotifications.mockImplementationOnce(
      () => new Promise<void>((_, reject) => (rejectClear = reject)),
    )
    render(<NotificationPanel />)
    expect(screen.getByText('First'), 'setup: A’s rows are showing').toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Clear all' }))
    fireEvent.click(dialogConfirm(screen.getByRole('alertdialog')))
    await vi.waitFor(() => expect(apiMocks.clearNotifications).toHaveBeenCalledTimes(1))

    // A signs out; B signs in — the epoch moves while the DELETE is open.
    act(() => {
      useAuthStore.getState().clearAuth()
      useAuthStore.getState().setUsername('bob')
    })

    // The server answers A's DELETE with the CSRF 403.
    await act(async () => {
      rejectClear(Object.assign(new Error('csrf'), { status: 403, code: 'csrf_missing', body: '{"error":"csrf cookie missing"}' }))
    })

    expect(
      apiMocks.clearNotifications,
      'BLOCKED: S1-R7-2 not implemented — the panel or the transport issued a second DELETE after the user changed',
    ).toHaveBeenCalledTimes(1)
    expect(
      screen.queryByText('Could not clear.'),
      'the answer belonged to A — the panel reports nothing into B’s screen',
    ).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
      'no failure UI reports into the screen after the user changed',
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('First'),
      'A’s rows do not linger into the switched session (the S1 store reset)',
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('heading', { name: 'Notifications' }),
      'the centre is still mounted — no crash',
    ).toBeInTheDocument()
  })
})
