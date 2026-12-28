// A removal message can name ids this tab never held: the 30-day cleanup also
// removes stored entries that the server hides from the list, and its removal
// message names their ids (#1604). Such an id changes neither the list nor the
// unread count (docs/internal/specs/notifications-spec.md §8.4.3 rule 2: an
// absent id is a no-op).
//
// The messages go through the production route for server frames
// (useChatStore handleFrame), as in notifications.reconcile.test.tsx.

import { beforeEach, describe, expect, it } from 'vitest'
import { act } from 'react'

import { useChatStore } from '@/store/chat'
import { useNotificationsStore } from '@/store/notifications'
import { makeClearedFrame, makeCreatedFrame, makeDeletedFrame, makeNotification } from '@/test/notifications-harness'

function shown() {
  const s = useNotificationsStore.getState()
  return { order: [...s.order], titles: s.order.map((id) => s.byId[id].title), unread: s.unreadCount }
}

beforeEach(() => {
  useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
  const { apply } = useNotificationsStore.getState()
  apply(makeCreatedFrame(makeNotification({ id: 'held-1', revision: 5, title: 'First' })))
  apply(makeCreatedFrame(makeNotification({ id: 'held-2', revision: 5, title: 'Second' })))
  expect(shown().order).toHaveLength(2)
  expect(shown().unread).toBe(2)
})

describe('a removal naming an id the tab never held (#1604, §8.4.3 rule 2)', () => {
  it('one removed id leaves the list and the unread count as they were', () => {
    const before = shown()
    act(() => useChatStore.getState().handleFrame(makeDeletedFrame('never-held', { revision: 9 })))
    expect(shown()).toEqual(before)
  })

  it('several removed ids leave the list and the unread count as they were', () => {
    const before = shown()
    act(() => useChatStore.getState().handleFrame(makeClearedFrame(['never-held-a', 'never-held-b'], { revision: 9 })))
    expect(shown()).toEqual(before)
  })

  it('beside a held id, only the held one goes', () => {
    act(() => useChatStore.getState().handleFrame(makeClearedFrame(['held-1', 'never-held'], { revision: 9 })))
    expect(shown()).toEqual({ order: ['held-2'], titles: ['Second'], unread: 1 })
  })
})
