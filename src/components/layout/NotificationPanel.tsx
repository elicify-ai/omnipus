import { useNavigate } from '@tanstack/react-router'
import { Tray, Circle } from '@phosphor-icons/react'

import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Button } from '@/components/ui/button'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia } from '@/components/ui/empty'
import { useUiStore } from '@/store/ui'
import { useNotificationsStore, type NotifItem } from '@/store/notifications'
import { markNotificationRead, markAllNotificationsRead } from '@/lib/api'
import { logError } from '@/lib/telemetry'

// #264 — header notification center (right-side Sheet). Lists notifications
// newest-first; unread items are visually distinct (surface-2 background + a
// severity-colored dot). Clicking an item marks it read and navigates to its
// click-through target (session id → that session; else schedule id → Board via /tasks).

// WP-0 retype only: `success` and `needs_you` (notifications spec §7.1) get
// their colours with the centre rework (WP-4); until then they render uncoloured.
const SEVERITY_COLOR: Partial<Record<NotifItem['severity'], string>> = {
  info: 'var(--color-accent)',
  warning: 'var(--color-warning)',
  error: 'var(--color-error)',
}

function relativeTime(ms: number): string {
  const diff = Date.now() - ms
  if (diff < 0) return 'just now'
  const sec = Math.floor(diff / 1000)
  if (sec < 60) return 'just now'
  const min = Math.floor(sec / 60)
  if (min < 60) return `${min}m ago`
  const hr = Math.floor(min / 60)
  if (hr < 24) return `${hr}h ago`
  const day = Math.floor(hr / 24)
  if (day < 7) return `${day}d ago`
  return new Date(ms).toLocaleDateString()
}

export function NotificationPanel() {
  const open = useUiStore((s) => s.notificationPanelOpen)
  const closePanel = useUiStore((s) => s.closeNotificationPanel)
  const navigate = useNavigate()

  const order = useNotificationsStore((s) => s.order)
  const byId = useNotificationsStore((s) => s.byId)
  const storeMarkRead = useNotificationsStore((s) => s.markRead)
  const storeMarkAllRead = useNotificationsStore((s) => s.markAllRead)
  const unreadCount = useNotificationsStore((s) => s.unreadCount)

  const items = order.map((id) => byId[id]).filter((n): n is NotifItem => Boolean(n))

  function handleClick(item: NotifItem) {
    if (!item.read) {
      storeMarkRead(item.id)
      void markNotificationRead(item.id).catch((err) => {
        // Best-effort: the optimistic local read state stays; a failed server
        // write reconciles on the next hydrate. No error UI clutter.
        logError({
          event: 'notificationMarkReadFailed',
          notificationId: item.id,
          message: err instanceof Error ? err.message : String(err),
        })
      })
    }
    closePanel()
    if (item.sessionId) {
      void navigate({ to: '/sessions/$sessionId', params: { sessionId: item.sessionId } })
    } else if (item.scheduleId) {
      void navigate({ to: '/tasks' })
    }
  }

  function handleMarkAllRead() {
    storeMarkAllRead()
    void markAllNotificationsRead().catch((err) => {
      // Best-effort; local state already cleared.
      logError({
        event: 'notificationMarkAllReadFailed',
        message: err instanceof Error ? err.message : String(err),
      })
    })
  }

  return (
    <Sheet open={open} onOpenChange={(v) => (v ? undefined : closePanel())}>
      <SheetContent
        side="right"
        className="sm:w-[360px] bg-[var(--color-surface-0)] border-[var(--color-border)] overflow-y-auto p-0"
      >
        <SheetHeader className="justify-between">
          <SheetTitle>
            Notifications
          </SheetTitle>
          {unreadCount > 0 && (
            <Button
              type="button"
              variant="link"
              onClick={handleMarkAllRead}
              className="text-[length:var(--type-utility-xs-size)]"
            >
              Mark all read
            </Button>
          )}
        </SheetHeader>

        {items.length === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyMedia variant="icon"><Tray className="size-[var(--icon-size-prominent)]" /></EmptyMedia>
              <EmptyDescription>No notifications yet</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <ul className="divide-y divide-[var(--color-border)]">
            {items.map((item) => (
              <li key={item.id}>
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => handleClick(item)}
                  className={`h-auto w-full items-start justify-start gap-[var(--space-2)] whitespace-normal rounded-none px-[var(--space-3)] py-[var(--space-2-5)] text-left font-[var(--font-weight-regular)] transition-colors hover:bg-[var(--color-surface-2)] ${
                    item.read ? '' : 'bg-[var(--color-surface-2)]'
                  }`}
                >
                  <Circle
                    size={10}
                    weight="fill"
                    className="mt-[var(--space-1)] shrink-0"
                    style={{
                      color: item.read
                        ? 'var(--color-border)'
                        : SEVERITY_COLOR[item.severity],
                    }}
                  />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-baseline justify-between gap-[var(--space-2)]">
                      <span
                        className={`truncate text-[length:var(--type-body-compact-size)] ${
                          item.read
                            ? 'text-[var(--color-secondary)]'
                            : 'font-medium text-[var(--color-secondary)]'
                        }`}
                      >
                        {/* Unread state today is color/weight/dot-only — none
                            of which reaches a screen reader. This text does. */}
                        {!item.read && <span className="sr-only">Unread: </span>}
                        {item.title}
                      </span>
                      <span className="shrink-0 text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
                        {relativeTime(item.createdAtMs)}
                      </span>
                    </div>
                    {item.body && (
                      <p className="mt-[var(--space-0-5)] line-clamp-2 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
                        {item.body}
                      </p>
                    )}
                  </div>
                </Button>
              </li>
            ))}
          </ul>
        )}
      </SheetContent>
    </Sheet>
  )
}
