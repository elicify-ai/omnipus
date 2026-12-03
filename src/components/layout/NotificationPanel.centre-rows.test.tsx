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
import { useNotificationsStore } from '@/store/notifications'
import { useChatStore } from '@/store/chat'
import { useUiStore } from '@/store/ui'
import {
  makeClearedFrame,
  makeCreatedFrame,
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
