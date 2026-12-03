import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { CheckCircle, Info, Tray, Trash, Warning, WarningCircle, BellRinging } from '@phosphor-icons/react'

import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Callout, CalloutActions, CalloutDescription } from '@/components/ui/callout'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { Skeleton } from '@/components/ui/skeleton'
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia } from '@/components/ui/empty'
import { useUiStore } from '@/store/ui'
import { getAccountEpoch } from '@/lib/accountEpoch'
import {
  subscribeNotificationCreated,
  useNotificationsStore,
  entryOf,
  type NotifEntry,
  type RemovedSnapshot,
} from '@/store/notifications'
import {
  clearNotifications,
  deleteNotification,
  markAllNotificationsRead,
  markNotificationRead,
} from '@/lib/api'
import {
  CATEGORY_LABEL,
  CATEGORY_ORDER,
  openNotificationTarget,
  relativeTime,
  type NotificationCategory,
} from '@/components/notifications/notificationTargets'

// #264 / #1604 — the notification centre (notifications spec §8.6, §16A):
// the right-hand sheet opened from the account menu. A category filter with
// unread counts, rows split into a primary button (navigates to the §7.6
// target) and a separate Delete icon-button, Mark all read and Clear all
// (behind a confirm-dialog, D17), the §8.6 state table, focus repair and one
// polite announcement per new live entry.

type Filter = 'all' | NotificationCategory

const FILTERS: Filter[] = ['all', ...CATEGORY_ORDER]

function filterLabel(filter: Filter): string {
  return filter === 'all' ? 'All' : CATEGORY_LABEL[filter]
}

const SEVERITY_ICON: Record<NotifEntry['severity'], { Icon: typeof Info; color: string }> = {
  info: { Icon: Info, color: 'var(--color-accent)' },
  success: { Icon: CheckCircle, color: 'var(--color-success)' },
  warning: { Icon: Warning, color: 'var(--color-warning)' },
  error: { Icon: WarningCircle, color: 'var(--color-error)' },
  needs_you: { Icon: BellRinging, color: 'var(--color-accent)' },
}

/** The account menu button the centre is opened from (§8.6 Escape rule). */
const ACCOUNT_MENU_TRIGGER = '[data-testid="sidebar-profile-trigger"]'
/** The shell's main landmark (AppShell), focusable with tabIndex -1. */
const MAIN_CONTENT_ID = 'main-content'

interface CentreFilterProps {
  value: Filter
  onChange: (filter: Filter) => void
  /** Null while the list is loading or failed to load with nothing cached: no count is known yet. */
  counts: Record<Filter, number> | null
  groupRef: React.RefObject<HTMLDivElement | null>
}

/** §8.6 filter: All · Needs you · Tasks & plans · System-wide, each with its
 * unread count; arrow keys move the selection (§16A). */
function CentreFilter({ value, onChange, counts, groupRef }: CentreFilterProps) {
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'ArrowRight' && event.key !== 'ArrowLeft') return
    event.preventDefault()
    const step = event.key === 'ArrowRight' ? 1 : -1
    const next = FILTERS[(FILTERS.indexOf(value) + step + FILTERS.length) % FILTERS.length]
    onChange(next)
    const button = groupRef.current?.querySelector<HTMLElement>(`[data-filter="${next}"]`)
    button?.focus()
  }
  return (
    <SegmentedControl
      ref={groupRef}
      aria-label="Filter notifications"
      value={value}
      onValueChange={(v) => onChange(v as Filter)}
      onKeyDown={onKeyDown}
      className="flex flex-wrap h-auto"
    >
      {FILTERS.map((filter) => (
        <SegmentedControlItem
          key={filter}
          value={filter}
          data-filter={filter}
          aria-label={filterLabel(filter)}
          aria-describedby={counts ? `notification-filter-count-${filter}` : undefined}
          className="gap-[var(--space-1)]"
        >
          <span aria-hidden="true">{filterLabel(filter)}</span>
          {counts && (
            <span id={`notification-filter-count-${filter}`} className="text-[var(--color-muted)]">
              {counts[filter]}
            </span>
          )}
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
  )
}

interface CentreRowProps {
  item: NotifEntry
  failure: boolean
  onOpen: (item: NotifEntry) => void
  onDelete: (id: string) => void
  onFocusRow: (id: string) => void
  registerRow: (id: string, el: HTMLButtonElement | null) => void
}

function CentreRow({ item, failure, onOpen, onDelete, onFocusRow, registerRow }: CentreRowProps) {
  const { Icon, color } = SEVERITY_ICON[item.severity]
  const resolved = item.resolvedAtMs !== undefined
  return (
    <li className="flex flex-col" onFocus={() => onFocusRow(item.id)}>
      {/* Unread tint spans the whole row, delete button included. */}
      <div className={`flex items-start ${item.read ? '' : 'bg-[var(--color-surface-2)]'}`}>
        <Button
          ref={(el) => registerRow(item.id, el)}
          type="button"
          variant="ghost"
          onClick={() => onOpen(item)}
          className="h-auto min-w-0 flex-1 items-start justify-start gap-[var(--space-2)] whitespace-normal rounded-none px-[var(--space-3)] py-[var(--space-2-5)] text-left font-[var(--font-weight-regular)] hover:bg-[var(--color-surface-2)]"
        >
          <Icon
            size={16}
            weight="fill"
            aria-hidden="true"
            className="mt-[var(--space-0-5)] shrink-0"
            style={{ color: item.read ? 'var(--color-muted)' : color }}
          />
          <span className="min-w-0 flex-1">
            <span className="flex items-baseline justify-between gap-[var(--space-2)]">
              <span
                className={`truncate text-[length:var(--type-body-compact-size)] ${
                  item.read ? 'text-[var(--color-muted)]' : 'font-semibold text-[var(--color-secondary)]'
                }`}
              >
                {/* Unread is otherwise colour, weight, dot and icon only. */}
                {!item.read && <span className="sr-only">Unread: </span>}
                {item.title}
              </span>
              <span className="flex shrink-0 items-center gap-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
                {relativeTime(item.createdAtMs)}
                {!item.read && (
                  <span aria-hidden="true" className="h-[var(--space-2)] w-[var(--space-2)] rounded-full bg-[var(--color-accent)]" />
                )}
              </span>
            </span>
            {item.body && (
              <span className="mt-[var(--space-0-5)] block line-clamp-2 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
                {item.body}
              </span>
            )}
            {resolved && (
              <span className="mt-[var(--space-0-5)] block text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
                Handled
              </span>
            )}
          </span>
        </Button>
        <IconButton
          size="sm"
          aria-label={`Delete notification: ${item.title}`}
          onClick={() => onDelete(item.id)}
          className="m-[var(--space-1)] shrink-0 text-[var(--color-muted)]"
        >
          <Trash size={14} aria-hidden="true" />
        </IconButton>
      </div>
      {failure && (
        <div className="px-[var(--space-3)] pb-[var(--space-2)]">
          <Callout variant="error">
            <CalloutDescription>Could not delete.</CalloutDescription>
            <CalloutActions>
              <Button type="button" variant="link" size="sm" onClick={() => onDelete(item.id)}>
                Retry
              </Button>
            </CalloutActions>
          </Callout>
        </div>
      )}
    </li>
  )
}

function useCentreItems(filter: Filter) {
  const order = useNotificationsStore((s) => s.order)
  const byId = useNotificationsStore((s) => s.byId)
  const wire = useNotificationsStore((s) => s.wire)
  const items = useMemo(
    () => order.map((id) => entryOf({ byId, wire }, id)).filter((n): n is NotifEntry => Boolean(n)),
    [order, byId, wire],
  )
  const counts = useMemo(() => {
    const c: Record<Filter, number> = { all: 0, needs_you: 0, tasks_plans: 0, system_wide: 0 }
    for (const item of items) {
      if (item.read) continue
      c.all++
      c[item.category]++
    }
    return c
  }, [items])
  const visible = useMemo(
    () => (filter === 'all' ? items : items.filter((item) => item.category === filter)),
    [items, filter],
  )
  return { items, counts, visible }
}

/** §8.6 focus repair: when the focused row disappears, focus the next row,
 * else the previous, else the filter. */
function useFocusRepair(visibleIds: string[], filterRef: React.RefObject<HTMLDivElement | null>) {
  const rows = useRef(new Map<string, HTMLButtonElement>())
  const focusedRow = useRef<string | null>(null)
  const previousIds = useRef<string[]>(visibleIds)

  useLayoutEffect(() => {
    const before = previousIds.current
    previousIds.current = visibleIds
    const lost = focusedRow.current
    if (lost === null || visibleIds.includes(lost)) return
    focusedRow.current = null
    const active = document.activeElement
    if (active && active !== document.body) return
    const index = before.indexOf(lost)
    if (index === -1) return
    const present = new Set(visibleIds)
    const next = before.slice(index + 1).find((id) => present.has(id))
      ?? [...before.slice(0, index)].reverse().find((id) => present.has(id))
    const target = next ? rows.current.get(next) : filterRef.current?.querySelector<HTMLElement>('[aria-pressed="true"]')
    target?.focus()
  }, [visibleIds, filterRef])

  const registerRow = useCallback((id: string, el: HTMLButtonElement | null) => {
    if (el) rows.current.set(id, el)
    else rows.current.delete(id)
  }, [])
  const onFocusRow = useCallback((id: string) => {
    focusedRow.current = id
  }, [])
  const onFocusElsewhere = useCallback(() => {
    focusedRow.current = null
  }, [])
  return { registerRow, onFocusRow, onFocusElsewhere }
}

/** §8.6: new live entries are announced once (polite) on `created` only. */
function useLiveAnnouncement(): string {
  const [text, setText] = useState('')
  useEffect(
    () => subscribeNotificationCreated(({ entry }) => setText(`New notification: ${entry.title}`)),
    [],
  )
  return text
}

/** The optimistic writes of §8.6, each restoring on failure (no optimistic loss). */
function useCentreMutations() {
  const store = useNotificationsStore
  // Review gate U5: one failure per row, so overlapping failed deletes each
  // keep their own "Could not delete." and Retry.
  const [deleteFailures, setDeleteFailures] = useState<ReadonlySet<string>>(() => new Set())
  const [clearFailed, setClearFailed] = useState(false)

  // Each REST call is awaited inside an async callback, so the call itself is
  // made synchronously on the click and its rejection is always handled.
  // #1604 S1: an answer that arrives after the user signed out belongs to
  // that user; it neither restores nor settles anything in the next user's
  // list (`sameUser` is checked after every await).
  const markRead = useCallback(async (id: string) => {
    const sameUser = sameUserCheck()
    store.getState().markRead(id)
    try {
      await markNotificationRead(id)
    } catch {
      // §8.6: a rejected mark read leaves the item unread.
      if (sameUser()) store.getState().unmarkRead([id])
    }
  }, [store])

  const markAllRead = useCallback(async () => {
    const sameUser = sameUserCheck()
    const s = store.getState()
    const unread = s.order.filter((id) => s.byId[id] && !s.byId[id].read)
    s.markAllRead()
    try {
      await markAllNotificationsRead()
    } catch {
      if (sameUser()) store.getState().unmarkRead(unread)
    }
  }, [store])

  const remove = useCallback(async (id: string) => {
    const sameUser = sameUserCheck()
    setDeleteFailures((current) => withoutId(current, id))
    const snapshot = store.getState().removeLocal([id])
    try {
      await deleteNotification(id)
      if (sameUser()) store.getState().settleRemoval(snapshot)
    } catch {
      if (!sameUser()) return
      // Put back only what no newer removal took away (U6); a row another
      // tab deleted meanwhile stays gone and shows no failure.
      const restored = store.getState().restore(snapshot)
      // The row shows its failure whenever it is in the list after the
      // failed call (restored now, or already back); only a row another tab
      // deleted meanwhile (marked gone, U6) shows none.
      if (restored.includes(id) || store.getState().byId[id]) setDeleteFailures((current) => new Set(current).add(id))
      // CA ruling 3 Dec 2026 (choice B): upserts for the item were dropped
      // while the delete was in flight; the refetched list brings them in.
      store.getState().retryList?.()
    }
  }, [store])

  const clearAll = useCallback(async () => {
    const sameUser = sameUserCheck()
    setClearFailed(false)
    const snapshot: RemovedSnapshot = store.getState().removeLocal([...store.getState().order])
    try {
      await clearNotifications()
      if (sameUser()) store.getState().settleRemoval(snapshot)
    } catch {
      if (!sameUser()) return
      store.getState().restore(snapshot)
      setClearFailed(true)
      // CA ruling 3 Dec 2026 (choice B): see remove() above.
      store.getState().retryList?.()
    }
  }, [store])

  return { markRead, markAllRead, remove, clearAll, deleteFailures, clearFailed }
}

/** True while the user who started an action is still the signed-in one. */
function sameUserCheck(): () => boolean {
  const account = getAccountEpoch()
  return () => getAccountEpoch() === account
}

function withoutId(ids: ReadonlySet<string>, id: string): ReadonlySet<string> {
  if (!ids.has(id)) return ids
  const next = new Set(ids)
  next.delete(id)
  return next
}

function CentreSkeleton() {
  return (
    <div className="flex flex-col gap-[var(--space-2)] p-[var(--space-3)]" aria-busy="true">
      {[0, 1, 2].map((i) => (
        <Skeleton key={i} className="h-[var(--space-9)] w-full" />
      ))}
    </div>
  )
}

function CentreEmpty({ text, onShowAll }: { text: string; onShowAll?: () => void }) {
  return (
    <div className="p-[var(--space-3)]">
      <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <Tray className="size-[var(--icon-size-prominent)]" />
          </EmptyMedia>
          <EmptyDescription>{text}</EmptyDescription>
        </EmptyHeader>
        {onShowAll && (
          <Button type="button" variant="outline" size="sm" onClick={onShowAll}>
            Show all
          </Button>
        )}
      </Empty>
    </div>
  )
}

export function NotificationPanel() {
  const open = useUiStore((s) => s.notificationPanelOpen)
  const closePanel = useUiStore((s) => s.closeNotificationPanel)
  const navigate = useNavigate()
  const listLoad = useNotificationsStore((s) => s.listLoad)
  const retryList = useNotificationsStore((s) => s.retryList)
  const [filter, setFilter] = useState<Filter>('all')
  const [confirmClear, setConfirmClear] = useState(false)
  const filterRef = useRef<HTMLDivElement>(null)
  const { items, counts, visible } = useCentreItems(filter)
  const visibleIds = useMemo(() => visible.map((item) => item.id), [visible])
  const focus = useFocusRepair(visibleIds, filterRef)
  const announcement = useLiveAnnouncement()
  const mutations = useCentreMutations()

  // Every opening starts on All.
  useEffect(() => {
    if (open) setFilter('all')
  }, [open])

  function handleOpen(item: NotifEntry) {
    if (!item.read) void mutations.markRead(item.id)
    closePanel()
    openNotificationTarget(item.target, navigate)
  }

  const failedEmpty = listLoad === 'failed' && items.length === 0
  const loadingEmpty = listLoad === 'loading' && items.length === 0

  return (
    <Sheet open={open} onOpenChange={(v) => (v ? undefined : closePanel())}>
      <SheetContent
        side="right"
        widthClass="w-full min-[480px]:max-w-[360px]"
        className="flex flex-col bg-[var(--color-surface-0)] border-[var(--color-border)] overflow-y-auto p-0"
        onCloseAutoFocus={(event) => {
          // §8.6 line 827: focus returns to the account menu button. If the
          // sidebar holding it was closed meanwhile, focus moves to the main
          // content instead of being dropped on the page root. Outside the
          // shell (neither exists) the sheet's own focus return applies.
          const target =
            document.querySelector<HTMLElement>(ACCOUNT_MENU_TRIGGER) ?? document.getElementById(MAIN_CONTENT_ID)
          if (!target) return
          event.preventDefault()
          target.focus()
        }}
      >
        <SheetHeader>
          <SheetTitle>Notifications</SheetTitle>
        </SheetHeader>
        <div
          onFocus={focus.onFocusElsewhere}
          className="flex flex-col gap-[var(--space-2)] border-b border-[var(--color-border)] px-[var(--space-3)] pb-[var(--space-2)]"
        >
          <CentreFilter value={filter} onChange={setFilter} counts={failedEmpty || loadingEmpty ? null : counts} groupRef={filterRef} />
          <div className="flex flex-wrap items-center gap-[var(--space-3)]">
            {counts.all > 0 && (
              <Button type="button" variant="link" size="sm" className="px-0" onClick={() => void mutations.markAllRead()}>
                Mark all read
              </Button>
            )}
            {items.length > 0 && (
              <Button type="button" variant="link" size="sm" className="px-0" onClick={() => setConfirmClear(true)}>
                Clear all
              </Button>
            )}
          </div>
          {mutations.clearFailed && (
            <Callout variant="error">
              <CalloutDescription>Could not clear.</CalloutDescription>
              <CalloutActions>
                <Button type="button" variant="link" size="sm" onClick={() => void mutations.clearAll()}>
                  Retry
                </Button>
              </CalloutActions>
            </Callout>
          )}
          {listLoad === 'failed' && items.length > 0 && (
            <Callout variant="error">
              <CalloutDescription>Could not refresh — showing the last loaded list.</CalloutDescription>
              <CalloutActions>
                <Button type="button" variant="link" size="sm" onClick={() => retryList?.()}>
                  Retry
                </Button>
              </CalloutActions>
            </Callout>
          )}
        </div>

        <span role="status" className="sr-only">{announcement}</span>

        {loadingEmpty ? (
          <CentreSkeleton />
        ) : failedEmpty ? (
          <div className="flex min-h-0 flex-1 flex-col">
            <QueryErrorState
              layout="fill"
              message="Notifications could not be loaded."
              onRetry={retryList ? () => retryList() : undefined}
            />
          </div>
        ) : items.length === 0 ? (
          <CentreEmpty text="No notifications" />
        ) : visible.length === 0 ? (
          <CentreEmpty text={`Nothing under ${filterLabel(filter)}`} onShowAll={() => setFilter('all')} />
        ) : (
          <ul className="divide-y divide-[var(--color-border)]">
            {visible.map((item) => (
              <CentreRow
                key={item.id}
                item={item}
                failure={mutations.deleteFailures.has(item.id)}
                onOpen={handleOpen}
                onDelete={(id) => void mutations.remove(id)}
                onFocusRow={focus.onFocusRow}
                registerRow={focus.registerRow}
              />
            ))}
          </ul>
        )}

        <ConfirmDialog
          open={confirmClear}
          onOpenChange={setConfirmClear}
          title="Clear all notifications?"
          description="Every notification is deleted. Requests that are waiting for you stay open in their chats."
          confirmLabel="Clear all"
          destructive
          onConfirm={() => {
            setConfirmClear(false)
            void mutations.clearAll()
          }}
        />
      </SheetContent>
    </Sheet>
  )
}
