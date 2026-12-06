/**
 * chat.notification-frame.test.ts — #264 frame-routing regression.
 *
 * Asserts that handleFrame({ type: 'notification', ... }) reaches the dedicated
 * notifications store (the WS → store wiring added next to the #283
 * whatsapp_pairing case).
 */

import { describe, it, expect, beforeEach } from 'vitest'

import { useChatStore } from './chat'
import { useNotificationsStore } from './notifications'
import type { NotificationCreatedFrame } from '@/lib/api/generated/asyncapi-types'

describe('chat handleFrame → notifications store (#264)', () => {
  beforeEach(() => {
    useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
  })

  it('routes a notification frame into the notifications store and normalizes the type', () => {
    // WP-0 (notifications spec §7.2) mechanical retype: the flat
    // `notification` frame became `notification_created`. schedule_id is no
    // longer on the wire (§7.1/§7.6), so the fixture cannot carry it.
    const frame: NotificationCreatedFrame = {
      type: 'notification_created',
      popup: false,
      notification: {
        id: 'n-1',
        type: 'schedule_failed',
        category: 'tasks_plans',
        title: 'Daily report failed',
        body: 'provider overloaded',
        severity: 'error',
        read: false,
        created_at_ms: 42,
        revision: 1,
        target: { screen: 'chat', session_id: 'sess-7' },
      },
    }

    useChatStore.getState().handleFrame(frame)

    const s = useNotificationsStore.getState()
    expect(s.order).toEqual(['n-1'])
    expect(s.unreadCount).toBe(1)
    expect(s.byId['n-1'].type).toBe('schedule_failed')
    // G1 (§7.1 line 599, §7.6): the click-through session comes from
    // `target.session_id`; the removed top-level `schedule_id` has no
    // successor on the wire (the legacy internal field stays unset until
    // WP-4 reworks navigation on `target`).
    expect(s.byId['n-1'].sessionId).toBe('sess-7')
    expect(s.byId['n-1'].scheduleId).toBeUndefined()
  })
})
