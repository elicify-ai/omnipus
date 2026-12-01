import { create } from 'zustand'

import type { NotificationList } from '@/lib/api/generated/openapi-types'
import type {
  Notification,
  NotificationChangedFrame,
  NotificationCreatedFrame,
} from '@/lib/api/generated/asyncapi-types'

// #264 — dedicated Notifications store backing the header notification center
// (bell + unread badge + dropdown). REST items and the notification_created /
// notification_changed frames both carry the same `Notification`, normalized
// into a single internal NotifItem shape.
//
// WP-0 (notifications spec §7) is a mechanical retype only. The revision-based
// reconciliation, delete/clear frames and the new fields belong to WP-4.
//
// hydrate() seeds from REST on mount; apply() prepends a live WS frame and bumps
// the unread count. markRead/markAllRead manage per-user read state optimistically
// (the REST POSTs are fired by the caller; this store only mutates local state).

export interface NotifItem {
  id: string
  /** Event class (`Notification.type`). */
  type: Notification['type']
  title: string
  body: string
  severity: Notification['severity']
  read: boolean
  createdAtMs: number
  scheduleId?: string
  sessionId?: string
  agentId?: string
}

function fromRest(n: Notification): NotifItem {
  return {
    id: n.id,
    type: n.type,
    title: n.title,
    body: n.body ?? '',
    severity: n.severity,
    read: n.read,
    createdAtMs: n.created_at_ms,
    // schedule_id is no longer on the wire (spec §7.1/§7.6); scheduleId stays
    // undefined until WP-4 reworks navigation on `target`.
    scheduleId: undefined,
    sessionId: n.target.session_id,
    agentId: n.agent_id,
  }
}

interface NotificationsStore {
  /** All items by id. */
  byId: Record<string, NotifItem>
  /** Ids newest-first; drives render order. */
  order: string[]
  /** Unread count for the badge. */
  unreadCount: number

  /** Apply a live WS frame: prepend (or replace existing id) + bump unread. */
  apply: (frame: NotificationCreatedFrame | NotificationChangedFrame) => void
  /** Replace state from a REST list (initial hydrate / refetch). */
  hydrate: (list: NotificationList) => void
  /** Mark one read; idempotent (decrements unread at most once per item). */
  markRead: (id: string) => void
  /** Mark all read; unread → 0. */
  markAllRead: () => void
}

export const useNotificationsStore = create<NotificationsStore>((set) => ({
  byId: {},
  order: [],
  unreadCount: 0,

  apply: (frame) =>
    set((s) => {
      const item = fromRest(frame.notification)
      const existing = s.byId[item.id]
      const byId = { ...s.byId, [item.id]: item }
      // Newest-first: a brand-new id goes to the front; a coalesced update
      // (same id re-emitted) keeps its position but refreshes its content.
      const order = existing ? s.order : [item.id, ...s.order]
      // Only an unread item contributes to the badge. A coalesced update from
      // read→unread re-arms the badge; an already-unread update leaves it.
      const wasUnread = existing ? !existing.read : false
      const isUnread = !item.read
      const unreadCount = s.unreadCount + (isUnread ? 1 : 0) - (wasUnread ? 1 : 0)
      return { byId, order, unreadCount: Math.max(0, unreadCount) }
    }),

  hydrate: (list) =>
    set(() => {
      const byId: Record<string, NotifItem> = {}
      const order: string[] = []
      // REST returns newest-first; preserve that order.
      for (const n of list.items) {
        const item = fromRest(n)
        byId[item.id] = item
        order.push(item.id)
      }
      return { byId, order, unreadCount: Math.max(0, list.unread_count) }
    }),

  markRead: (id) =>
    set((s) => {
      const item = s.byId[id]
      if (!item || item.read) return s // idempotent: no-op if absent or already read
      return {
        byId: { ...s.byId, [id]: { ...item, read: true } },
        unreadCount: Math.max(0, s.unreadCount - 1),
      }
    }),

  markAllRead: () =>
    set((s) => {
      if (s.unreadCount === 0) return s
      const byId: Record<string, NotifItem> = {}
      for (const id of Object.keys(s.byId)) {
        byId[id] = s.byId[id].read ? s.byId[id] : { ...s.byId[id], read: true }
      }
      return { byId, unreadCount: 0 }
    }),
}))
