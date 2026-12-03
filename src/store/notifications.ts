import { create } from 'zustand'

import { onAccountChange } from '@/lib/accountEpoch'

import type { NotificationList } from '@/lib/api/generated/openapi-types'
import type {
  Notification,
  NotificationChangedFrame,
  NotificationClearedFrame,
  NotificationCreatedFrame,
  NotificationDeletedFrame,
  NotificationTarget,
} from '@/lib/api/generated/asyncapi-types'

// #264 / #1604 — the notification centre's one store (spec §8.4.3: "One
// module, src/store/notifications.ts"). REST snapshots (GET /notifications)
// and the four §7.2 frames (created, changed, deleted, cleared) both land
// here, reconciled by ONE ordering rule on `revision`:
//
//   1. An upsert (created / changed) applies only when its revision is
//      newer than the revision the tab holds for that item. An EQUAL
//      revision is the same saved change again (the server bumps the store
//      revision once per change, §8.4.1), a replay, so it changes nothing:
//      it must not overwrite local state such as an optimistic read
//      (review gate U12b). An upsert for an id whose delete is in flight
//      (`pendingRemovals`) is dropped too: no apply, no pop-up, no
//      announcement; a failed delete restores the item and refetches the
//      list, so a change dropped meanwhile is not lost (CA ruling, 3 Dec
//      2026, choice B).
//   2. A removal (deleted, each id of cleared) removes the item only when the
//      removal's revision is newer than the item's, so a late old delete
//      never removes a re-created item; an absent id is a no-op.
//   3. A snapshot replaces the list, except a snapshot whose revision is
//      lower than the newest revision this tab has applied (one number per
//      tab, nothing tracked per entry).
//   4. Refetch on every successful WebSocket (re-)authentication and on
//      window focus (wired in OmnipusRuntimeProvider and AppShell); the
//      unread badge is recomputed from the list after every frame and
//      every snapshot.
//
// Each entry is held twice: `byId` is the row view (the pre-#1604 NotifItem
// shape other code reads) and `wire` is the full generated `Notification`
// (category, revision, target, resolved time). A wire record counts only
// while its row exists, so replacing `byId` from outside starts afresh.

/** The row view of one entry. */
export interface NotifItem {
  id: string
  /** Event class (`Notification.type`). */
  type: Notification['type']
  title: string
  body: string
  severity: Notification['severity']
  read: boolean
  createdAtMs: number
  /** The wire has no schedule id since G1 (spec §7.1, §7.6): always undefined. */
  scheduleId?: string
  /** Shortcut for `target.session_id` (chat targets and task runs). */
  sessionId?: string
  agentId?: string
}

/** A row joined with the wire fields the centre and pop-ups act on. */
export interface NotifEntry extends NotifItem {
  category: Notification['category']
  /** The recipient store's revision at this item's last change (§8.4.1). */
  revision: number
  /** Set when the entry was handled anywhere or its condition cleared (§8.3). */
  resolvedAtMs?: number
  /** Where the entry leads (§7.6). */
  target: NotificationTarget
}

function fromWire(n: Notification): NotifItem {
  return {
    id: n.id,
    type: n.type,
    title: n.title,
    body: n.body ?? '',
    severity: n.severity,
    read: n.read,
    createdAtMs: n.created_at_ms,
    scheduleId: undefined,
    sessionId: n.target.session_id,
    agentId: n.agent_id,
  }
}

/** Joins a row with its wire record. */
export function toEntry(item: NotifItem, wire: Notification): NotifEntry {
  return {
    ...item,
    category: wire.category,
    revision: wire.revision,
    resolvedAtMs: wire.resolved_at_ms,
    target: wire.target,
  }
}

function countUnread(byId: Record<string, NotifItem>): number {
  let n = 0
  for (const id in byId) if (!byId[id].read) n++
  return n
}

/** The list load as the shell's query sees it (§8.6 state table). */
export type NotificationListLoad = 'loading' | 'ready' | 'failed'

/** What a failed optimistic delete / clear puts back (§8.6 Mutation failed). */
export interface RemovedSnapshot {
  items: Array<{ item: NotifItem; wire: Notification }>
  /** Index of each removed id in `order` at the moment of removal. */
  positions: Record<string, number>
}

/** Live-entry events: only a created frame for an id the tab did not hold.
 * Snapshots and replays never emit (§8.6 announcements, §10.1 Source). */
export interface NotificationCreatedEvent {
  entry: NotifEntry
  /** The server's pop-up verdict (§7.2); the browser never re-derives it. */
  popup: boolean
}

type CreatedListener = (event: NotificationCreatedEvent) => void
const createdListeners = new Set<CreatedListener>()

/** Subscribe to new live entries (centre announcement, pop-up host). */
export function subscribeNotificationCreated(listener: CreatedListener): () => void {
  createdListeners.add(listener)
  return () => {
    createdListeners.delete(listener)
  }
}

interface NotificationsStore {
  /** All rows by id. */
  byId: Record<string, NotifItem>
  /** The wire record of each row (valid only while the row exists). */
  wire: Record<string, Notification>
  /** Ids newest-first; drives render order. */
  order: string[]
  /** Unread count for the badge, recomputed from the list. */
  unreadCount: number
  /** The newest revision this tab has applied (rule 3's one number). It
   * belongs to the list it was applied to (`floorList`): a list replaced
   * from outside this module (a store reset) starts a fresh tab history. */
  floorRevision: number
  floorList: Record<string, NotifItem> | null
  /** Rows taken away by an optimistic delete or clear whose call has not
   * answered yet: id → the revision the row had, or 'gone' once a newer
   * removal (a frame, or a list without it) showed the server removed it
   * anyway. A failed call puts back only the rows still held here (U6). */
  pendingRemovals: Record<string, number | 'gone'>
  /** False between a sign-out and the next sign-in (#1604 S1): the list
   * belongs to no user then, so frames, lists and restores are refused. */
  accepting: boolean
  /** The shell's GET /notifications state; `ready` when no shell drives it. */
  listLoad: NotificationListLoad
  /** Re-runs the shell's list query (the Retry of the §8.6 failure states). */
  retryList: (() => void) | null

  /** Apply a created or changed frame (rule 1). */
  apply: (frame: NotificationCreatedFrame | NotificationChangedFrame) => void
  /** Apply a deleted or cleared frame (rule 2). */
  applyRemoval: (frame: NotificationDeletedFrame | NotificationClearedFrame) => void
  /** Replace state from a REST list unless it is older than the floor (rule 3).
   * Returns false when the list was ignored as older. */
  hydrate: (list: NotificationList) => boolean
  /** Optimistically mark one read; idempotent. */
  markRead: (id: string) => void
  /** Optimistically mark all read. */
  markAllRead: () => void
  /** Undo an optimistic read for these ids (a rejected mark read, §8.6). */
  unmarkRead: (ids: string[]) => void
  /** Optimistically remove ids; returns what to put back if the call fails. */
  removeLocal: (ids: string[]) => RemovedSnapshot
  /** Put back items an optimistic removal took away (no optimistic loss),
   * except those a newer removal deleted meanwhile; returns the ids put back. */
  restore: (snapshot: RemovedSnapshot) => string[]
  /** The removal call succeeded: forget the snapshot's pending ids. */
  settleRemoval: (snapshot: RemovedSnapshot) => void
  /** The shell reports its list query state. */
  setListLoad: (load: NotificationListLoad, retry: (() => void) | null) => void
  /** #1604 S1: the signed-in user changed. `signedIn` false clears the
   * list, its revision floor and pending removals and refuses input until
   * `signedIn` true opens the store for the next user. */
  setAccount: (signedIn: boolean) => void
}

type State = Pick<NotificationsStore, 'byId' | 'wire' | 'floorList' | 'floorRevision'>

function floorOf(s: State): number {
  return s.floorList === s.byId ? s.floorRevision : 0
}

function wireOf(s: State, id: string): Notification | undefined {
  return s.byId[id] ? s.wire[id] : undefined
}

/** The entry for `id`, or undefined when the row or its wire record is gone. */
export function entryOf(s: Pick<NotificationsStore, 'byId' | 'wire'>, id: string): NotifEntry | undefined {
  const item = s.byId[id]
  const wire = item ? s.wire[id] : undefined
  return item && wire ? toEntry(item, wire) : undefined
}

/** Pending removals with `ids` marked gone (a newer removal reached them). */
function markGone(pending: Record<string, number | 'gone'> | undefined, gone: (id: string, revision: number) => boolean) {
  if (!pending) return pending
  let next: Record<string, number | 'gone'> | undefined
  for (const [id, revision] of Object.entries(pending)) {
    if (revision === 'gone' || !gone(id, revision)) continue
    next = next ?? { ...pending }
    next[id] = 'gone'
  }
  return next ?? pending
}

function withoutPending(pending: Record<string, number | 'gone'> | undefined, ids: Iterable<string>) {
  const next = { ...(pending ?? {}) }
  for (const id of ids) delete next[id]
  return next
}

/** After a row-only change, keep the floor tied to the new row map. */
function keepFloor(s: State, byId: Record<string, NotifItem>) {
  return { floorList: s.floorList === s.byId ? byId : s.floorList }
}

export const useNotificationsStore = create<NotificationsStore>((set) => ({
  byId: {},
  wire: {},
  order: [],
  unreadCount: 0,
  floorRevision: 0,
  floorList: null,
  pendingRemovals: {},
  accepting: true,
  listLoad: 'ready',
  retryList: null,

  apply: (frame) => {
    let created: NotificationCreatedEvent | null = null
    set((s) => {
      if (s.accepting === false) return s
      const n = frame.notification
      // CA ruling 3 Dec 2026 (choice B): this tab is deleting the item; an
      // upsert for it would bring it back (and a replayed created frame
      // would pop up). Dropped; a failed delete refetches the list.
      if (s.pendingRemovals?.[n.id] !== undefined) return s
      const existing = wireOf(s, n.id)
      // Rule 1: an upsert applies only when newer than what the tab holds;
      // an older or equal one (a replay) is refused.
      if (existing && n.revision <= existing.revision) return s
      const item = fromWire(n)
      const byId = { ...s.byId, [n.id]: item }
      const wire = { ...s.wire, [n.id]: n }
      const isNew = !s.byId[n.id]
      // Newest-first: a brand-new id goes to the front; a changed item keeps
      // its position.
      const order = isNew ? [n.id, ...s.order.filter((id) => id !== n.id)] : s.order
      if (isNew && frame.type === 'notification_created') {
        created = { entry: toEntry(item, n), popup: frame.popup }
      }
      return {
        byId,
        wire,
        order,
        unreadCount: countUnread(byId),
        floorRevision: Math.max(floorOf(s), n.revision),
        floorList: byId,
      }
    })
    if (created) for (const listener of [...createdListeners]) listener(created)
  },

  applyRemoval: (frame) =>
    set((s) => {
      if (s.accepting === false) return s
      const ids = frame.type === 'notification_deleted' ? [frame.id] : frame.cleared_ids
      // Rule 2: remove only when the removal is newer than the item.
      const gone = ids.filter((id) => {
        const w = wireOf(s, id)
        return w !== undefined && frame.revision > w.revision
      })
      const floorRevision = Math.max(floorOf(s), frame.revision)
      // U6: a row this tab took away optimistically is removed on the server
      // too when the removal is newer than the row; a failed call must not
      // bring it back.
      const removedIds = new Set(ids)
      const pendingRemovals = markGone(s.pendingRemovals, (id, revision) => removedIds.has(id) && frame.revision > revision)
      if (gone.length === 0) {
        return { floorRevision, floorList: s.byId, pendingRemovals }
      }
      const byId = { ...s.byId }
      const wire = { ...s.wire }
      for (const id of gone) {
        delete byId[id]
        delete wire[id]
      }
      const goneSet = new Set(gone)
      return {
        byId,
        wire,
        order: s.order.filter((id) => !goneSet.has(id)),
        unreadCount: countUnread(byId),
        floorRevision,
        floorList: byId,
        pendingRemovals,
      }
    }),

  hydrate: (list) => {
    let applied = false
    set((s) => {
      // Rule 3: a late, older list is ignored entirely.
      if (s.accepting === false || list.revision < floorOf(s)) return s
      applied = true
      const byId: Record<string, NotifItem> = {}
      const wire: Record<string, Notification> = {}
      const order: string[] = []
      // REST returns newest-first; preserve that order. A row whose delete is
      // still pending stays out: a list is an upsert of every row, and an
      // upsert for it is dropped (CA ruling 3 Dec 2026, choice B; round 9 N1,
      // Mac architect 08:33Z). The delete's answer decides: success, gone;
      // failure, restored with its "Could not delete." and a refetch. A row
      // already marked 'gone' needs no rule here.
      const listed = new Set<string>()
      for (const n of list.items) {
        listed.add(n.id)
        if (typeof s.pendingRemovals?.[n.id] === 'number') continue
        byId[n.id] = fromWire(n)
        wire[n.id] = n
        order.push(n.id)
      }
      // U6: a newer list without a row this tab is deleting says the server
      // removed it; a failed call must not bring it back.
      const pendingRemovals = markGone(s.pendingRemovals, (id, revision) => !listed.has(id) && list.revision > revision)
      return {
        byId,
        wire,
        order,
        unreadCount: countUnread(byId),
        floorRevision: list.revision,
        floorList: byId,
        pendingRemovals,
      }
    })
    return applied
  },

  markRead: (id) =>
    set((s) => {
      const item = s.byId[id]
      if (!item || item.read) return s // idempotent: no-op if absent or already read
      const byId = { ...s.byId, [id]: { ...item, read: true } }
      return { byId, unreadCount: countUnread(byId), ...keepFloor(s, byId) }
    }),

  markAllRead: () =>
    set((s) => {
      if (s.unreadCount === 0) return s
      const byId: Record<string, NotifItem> = {}
      for (const id of Object.keys(s.byId)) {
        byId[id] = s.byId[id].read ? s.byId[id] : { ...s.byId[id], read: true }
      }
      return { byId, unreadCount: 0, ...keepFloor(s, byId) }
    }),

  unmarkRead: (ids) =>
    set((s) => {
      const byId = { ...s.byId }
      let changed = false
      for (const id of ids) {
        const item = byId[id]
        // A newer change (a resolve) owns the state now.
        if (!item || !item.read || wireOf(s, id)?.resolved_at_ms !== undefined) continue
        byId[id] = { ...item, read: false }
        changed = true
      }
      if (!changed) return s
      return { byId, unreadCount: countUnread(byId), ...keepFloor(s, byId) }
    }),

  removeLocal: (ids) => {
    const snapshot: RemovedSnapshot = { items: [], positions: {} }
    set((s) => {
      const present = ids.filter((id) => s.byId[id] && s.wire[id])
      if (present.length === 0) return s
      const byId = { ...s.byId }
      const wire = { ...s.wire }
      for (const id of present) {
        snapshot.items.push({ item: s.byId[id], wire: s.wire[id] })
        snapshot.positions[id] = s.order.indexOf(id)
        delete byId[id]
        delete wire[id]
      }
      const goneSet = new Set(present)
      const pendingRemovals = { ...(s.pendingRemovals ?? {}) }
      for (const id of present) pendingRemovals[id] = s.wire[id].revision
      return {
        byId,
        wire,
        order: s.order.filter((id) => !goneSet.has(id)),
        unreadCount: countUnread(byId),
        pendingRemovals,
        ...keepFloor(s, byId),
      }
    })
    return snapshot
  },

  restore: (snapshot) => {
    const restored: string[] = []
    set((s) => {
      if (s.accepting === false) return s
      const ids = snapshot.items.map(({ item }) => item.id)
      const pendingRemovals = withoutPending(s.pendingRemovals, ids)
      // A row already back (a newer upsert) or removed by a newer removal
      // meanwhile (U6) is not put back.
      const back = snapshot.items.filter(({ item }) => !s.byId[item.id] && s.pendingRemovals?.[item.id] !== 'gone')
      if (back.length === 0) return { pendingRemovals }
      const byId = { ...s.byId }
      const wire = { ...s.wire }
      const order = [...s.order]
      const sorted = [...back].sort((a, b) => snapshot.positions[a.item.id] - snapshot.positions[b.item.id])
      for (const { item, wire: w } of sorted) {
        byId[item.id] = item
        wire[item.id] = w
        order.splice(Math.min(snapshot.positions[item.id], order.length), 0, item.id)
        restored.push(item.id)
      }
      return {
        byId,
        wire,
        order,
        unreadCount: countUnread(byId),
        pendingRemovals,
        ...keepFloor(s, byId),
      }
    })
    return restored
  },

  settleRemoval: (snapshot) =>
    set((s) => ({ pendingRemovals: withoutPending(s.pendingRemovals, snapshot.items.map(({ item }) => item.id)) })),

  setListLoad: (listLoad, retryList) => set({ listLoad, retryList }),

  setAccount: (signedIn) =>
    set(signedIn
      ? { accepting: true }
      : {
          byId: {},
          wire: {},
          order: [],
          unreadCount: 0,
          floorRevision: 0,
          floorList: null,
          pendingRemovals: {},
          accepting: false,
          listLoad: 'loading',
          retryList: null,
        }),
}))

// #1604 S1: the one place the list follows the signed-in user. Sign-out (or a
// sign-in as someone else) clears this tab's list and floor; open pop-ups
// leave with their entries (NotificationPopups removes ids no longer held).
onAccountChange((signedIn) => useNotificationsStore.getState().setAccount(signedIn))
