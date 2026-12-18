// notifications.account-switch.test.tsx — #1604 S1: the tab's notification
// store belongs to ONE signed-in user (Chief Architect fit, founder Q88 A;
// coordination decision 2026-11-30-ca-1604-brief-spec-check.md, "01:45Z
// 3 Dec"). The ruling: the tab's notification store and its revision floor
// are cleared when the signed-in user changes (sign-out, or a sign-in as
// someone else), then loaded fresh — in ONE place, the auth change. The
// team-lead addendum: a response for the previous account must not fill the
// store again.
//
// ORACLE: the ruling and addendum above, plus spec §8.4.3 (the store and its
// revision floor are per-tab state; the floor makes a late, older list
// refused). The developer's round-7 case list is input, not the oracle; the
// cases pinned here each trace to the ruling or the addendum (see the report
// for the two cases that go beyond them and are NOT pinned).
//
// SEAMS: the REAL auth store (the one place the user changes — its
// clearAuth/setUsername drive the account signal the store subscribes to),
// the REAL notifications store (hydrate/apply/applyRemoval are the same
// entry points the shell and the chat reducer use). Only the documents
// (lists, frames) are fixtures. No component renders here; the shell's
// cache drop and the query-level epoch guard are pinned in AppShell.test.tsx.
//
// Every test fails on the pre-merge head (ca3d13e12), where the auth change
// cleared nothing: the failing line is recorded in the red11 report.

import { beforeEach, describe, expect, it } from 'vitest'
import { act } from 'react'

import { useAuthStore } from '@/store/auth'
import { useChatStore } from '@/store/chat'
import { useNotificationsStore } from '@/store/notifications'
import {
  makeChangedFrame,
  makeCreatedFrame,
  makeClearedFrame,
  makeDeletedFrame,
  makeNotification,
  makeNotificationList,
} from '@/test/notifications-harness'
import type { NotificationList } from '@/test/notifications-harness'

const notifications = () => useNotificationsStore.getState()

/** Alice's list: revision 50 — far above anything Bob will hold. */
function aliceList(): NotificationList {
  return makeNotificationList(
    [makeNotification({ id: 'a-1', type: 'task_failed', title: 'Alice entry', revision: 50 })],
    { revision: 50, unread_count: 1 },
  )
}

/** Bob's list: revision 3 — far BELOW Alice's (the founder scenario's point). */
function bobList(): NotificationList {
  return makeNotificationList(
    [makeNotification({ id: 'b-1', type: 'task_failed', title: 'Bob entry', revision: 3 })],
    { revision: 3, unread_count: 1 },
  )
}

beforeEach(() => {
  // The auth store initializes from localStorage at module import; the tests
  // drive its actions, so start from a signed-out, empty state. Direct
  // setState does not fire the account signal — only the actions do.
  localStorage.clear()
  useAuthStore.setState({ username: null })
  localStorage.setItem('omnipus_auth_username', 'alice')
  useAuthStore.setState({ username: 'alice' })
  useNotificationsStore.setState({
    byId: {}, wire: {}, order: [], unreadCount: 0,
    floorRevision: 0, floorList: null, pendingRemovals: {}, accepting: true,
    listLoad: 'ready', retryList: null,
  })
})

describe('S1: sign-out clears the tab store and its revision floor (CA fit, founder Q88 A)', () => {
  it('founder scenario: Alice held rev-50 entries, signs out, Bob signs in — Bob’s rev-3 list applies and nothing of Alice remains', () => {
    expect(
      notifications().hydrate(aliceList()),
      'setup: Alice’s rev-50 list applies under Alice',
    ).toBe(true)
    expect(notifications().unreadCount, 'setup: Alice’s entry is loaded and unread').toBe(1)

    // Sign-out: the store and its revision floor are cleared.
    act(() => useAuthStore.getState().clearAuth())
    const out = notifications()
    expect(
      Object.keys(out.byId),
      'BLOCKED: S1 not implemented — Alice’s entries survive her sign-out (the store must clear on the auth change)',
    ).toEqual([])
    expect(out.unreadCount, 'the badge carries nothing of Alice after sign-out').toBe(0)
    expect(out.order, 'the render order is empty after sign-out').toEqual([])
    expect(
      out.floorRevision,
      'the revision floor is cleared with the list (CA fit: "store + revision floor")',
    ).toBe(0)
    expect(out.pendingRemovals, 'no pending removals survive the sign-out').toEqual({})

    // Alice’s inputs are refused while nobody is signed in.
    expect(
      notifications().hydrate(makeNotificationList([makeNotification({ id: 'a-2', revision: 52 })], { revision: 52 })),
      'a late Alice list arriving after sign-out is refused — it belongs to the gone account (team-lead addendum)',
    ).toBe(false)
    act(() => applyToStore(makeNotification({ id: 'a-3', revision: 51 })))
    expect(notifications().byId['a-3'], 'a late Alice frame is refused while the store is closed').toBeUndefined()

    // Bob signs in (same tab, no reload): the store opens for him.
    act(() => useAuthStore.getState().setUsername('bob'))
    expect(
      notifications().hydrate(bobList()),
      'BLOCKED: S1 floor reset not implemented — Bob’s rev-3 list is refused against Alice’s rev-50 floor; the floor must clear with the sign-out',
    ).toBe(true)
    expect(notifications().byId['b-1'], 'Bob’s entry is loaded').toBeDefined()
    expect(notifications().byId['a-1'], 'no Alice entry remains once Bob is signed in').toBeUndefined()
    expect(notifications().unreadCount, 'the badge counts only Bob’s unread entry').toBe(1)
  })

  it('the same late answer arriving before anyone signs in is ignored and changes no load state (team-lead addendum)', () => {
    expect(notifications().hydrate(aliceList()), 'setup: Alice’s list is loaded').toBe(true)
    act(() => useAuthStore.getState().clearAuth())
    const load = notifications().listLoad

    expect(
      notifications().hydrate(makeNotificationList([makeNotification({ id: 'a-9', revision: 52 })], { revision: 52 })),
      'BLOCKED: the closed-store gate not implemented — Alice’s late list filled the store of no user',
    ).toBe(false)
    expect(notifications().byId['a-9'], 'the late answer does not fill the store while nobody is signed in').toBeUndefined()
    expect(notifications().listLoad, 'the late answer changes no load state (§8.6 stays with the shell)').toBe(load)
  })

  it('a late frame from Alice’s session (created, changed, deleted, cleared) after sign-out does not land; a Bob frame after he signs in does', () => {
    expect(notifications().hydrate(aliceList()), 'setup: Alice’s list is loaded').toBe(true)
    // Alice holds a second entry so a CHANGED frame has something to change.
    expect(
      notifications().hydrate(makeNotificationList([
        makeNotification({ id: 'a-1', type: 'task_failed', title: 'Alice entry', revision: 50 }),
        makeNotification({ id: 'a-4', type: 'task_failed', title: 'Alice second', revision: 49 }),
      ], { revision: 50, unread_count: 2 })),
      'setup: two Alice entries are loaded',
    ).toBe(true)

    act(() => useAuthStore.getState().clearAuth())

    act(() => applyToStore(makeNotification({ id: 'a-5', revision: 51 })))
    act(() => applyToStore(makeNotification({ id: 'a-1', revision: 53, title: 'Alice changed', read: true, resolved_at_ms: 1 }), 'changed'))
    act(() => useChatStore.getState().handleFrame(makeDeletedFrame('a-4', { revision: 52 })))
    act(() => useChatStore.getState().handleFrame(makeClearedFrame(['a-1', 'a-4'], { revision: 54 })))

    const out = notifications()
    expect(
      Object.keys(out.byId),
      'BLOCKED: S1 closed-store gate not implemented — a late frame from Alice’s session landed after sign-out',
    ).toEqual([])
    expect(out.unreadCount, 'the badge stays empty through Alice’s late frames').toBe(0)

    act(() => useAuthStore.getState().setUsername('bob'))
    act(() => applyToStore(makeNotification({ id: 'b-2', revision: 4 })))
    expect(notifications().byId['b-2'], 'a frame of the NOW signed-in user applies').toBeDefined()
  })

  it('a sign-in as someone else clears the previous user’s list; the same user again changes nothing', () => {
    act(() => useAuthStore.getState().clearAuth())
    act(() => useAuthStore.getState().setUsername('bob'))
    expect(notifications().hydrate(bobList()), 'setup: Bob’s list is loaded').toBe(true)

    // Sign-in as someone else is a user change too (CA fit: "on auth user
    // change", no sign-out required).
    act(() => useAuthStore.getState().setUsername('carol'))
    expect(
      Object.keys(notifications().byId),
      'BLOCKED: S1 not implemented — a sign-in as someone else left Bob’s list standing',
    ).toEqual([])

    // Carol loads her list; then the SAME user signs in again — that is not a
    // user change, so nothing is cleared (the CA fit scopes the clear to a
    // USER CHANGE; a same-user sign-in must not wipe the loaded list).
    expect(notifications().hydrate(makeNotificationList(
      [makeNotification({ id: 'c-1', revision: 2 })], { revision: 2, unread_count: 1 },
    )), 'setup: Carol’s list is loaded').toBe(true)
    act(() => useAuthStore.getState().setUsername('carol'))
    expect(
      notifications().byId['c-1'],
      'a same-user sign-in is not a user change — the loaded list must survive it',
    ).toBeDefined()
  })

  it('a failed delete’s restore answering while the store is closed (signed out) restores nothing (team-lead addendum)', () => {
    expect(notifications().hydrate(aliceList()), 'setup: Alice’s list is loaded').toBe(true)
    // Alice deletes her entry optimistically; the DELETE is in flight.
    const snapshot = notifications().removeLocal(['a-1'])
    expect(notifications().byId['a-1'], 'setup: the optimistic removal took the row away').toBeUndefined()

    // The DELETE answers AFTER the sign-out — with a FAILURE. Its restore is
    // an input for the previous account; the closed store refuses it. (The
    // variant where Bob has ALREADY signed in is pinned in
    // NotificationPanel.centre-rows.test.tsx — the panel's sameUser guard,
    // the production path for that case.)
    act(() => useAuthStore.getState().clearAuth())

    act(() => notifications().restore(snapshot))

    expect(
      notifications().byId['a-1'],
      'BLOCKED: the addendum not implemented — Alice’s failed delete restored her entry into the signed-out store',
    ).toBeUndefined()
    expect(notifications().order, 'the closed store stays empty').toEqual([])
    expect(notifications().unreadCount, 'and the badge stays at zero').toBe(0)
    expect(notifications().pendingRemovals, 'the refused restore re-introduces no pending state (the sign-out dropped it)').toEqual({})
  })

  it('a rejected mark-read answering after the sign-out unmarks nothing in the next user’s store (team-lead addendum)', () => {
    expect(notifications().hydrate(aliceList()), 'setup: Alice’s list is loaded').toBe(true)
    notifications().markRead('a-1')
    expect(notifications().byId['a-1']?.read, 'setup: the optimistic mark-read landed').toBe(true)

    act(() => useAuthStore.getState().clearAuth())
    act(() => useAuthStore.getState().setUsername('bob'))
    expect(notifications().hydrate(bobList()), 'setup: Bob’s list applies').toBe(true)

    // The mark-read REJECTS afterwards; its revert (unmark) belongs to Alice.
    act(() => notifications().unmarkRead(['a-1', 'b-1']))

    expect(
      notifications().byId['a-1'],
      'BLOCKED: the addendum not implemented — Alice’s late revert wrote into Bob’s store',
    ).toBeUndefined()
    expect(notifications().byId['b-1']?.read, 'Bob’s own entry is untouched by Alice’s revert').toBe(false)
    expect(notifications().unreadCount, 'the badge still counts only Bob’s unread entry').toBe(1)
  })
})

/// Frame helpers: the created/changed frames route through the chat reducer in
/// production; the reconcile file pins that routing, so these tests feed the
/// store's apply() directly (the same seam that file uses for rules 1 tests).
/// Deleted/cleared frames go through the chat store's handleFrame, the
/// production WS → SPA routing path.
function applyToStore(
  notification: ReturnType<typeof makeNotification>,
  kind: 'created' | 'changed' = 'created',
) {
  if (kind === 'changed') {
    useNotificationsStore.getState().apply(makeChangedFrame('updated', notification))
  } else {
    useNotificationsStore.getState().apply(makeCreatedFrame(notification, false))
  }
}
