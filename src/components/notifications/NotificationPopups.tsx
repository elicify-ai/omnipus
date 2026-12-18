// NotificationPopups — the §10.1 pop-up host's notification part, rendered by
// the catalogued bottom-right ToastContainer (notifications spec §10.1, §16A,
// §1.6 O-6; D21, D30, D39, D70).
//
// Source: only a `notification_created` frame with `popup: true` for an id the
// tab did not hold (subscribeNotificationCreated). Durations by severity,
// paused by hover or keyboard focus and resumed with the remaining time; at
// most three visible, the rest collapse into "+N more — open notifications";
// a freed slot goes to the oldest queued pop-up with its full duration;
// resolved, deleted and cleared entries leave every tab.

import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { FocusEvent, KeyboardEvent } from 'react'
import { useNavigate, useRouter, type RegisteredRouter } from '@tanstack/react-router'
import { BellRinging, CheckCircle, Info, Warning, WarningCircle, X } from '@phosphor-icons/react'

import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { cn } from '@/lib/utils'
import { entryOf, subscribeNotificationCreated, useNotificationsStore, type NotifEntry } from '@/store/notifications'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import {
  isChatOpenAndVisible,
  openNotificationTarget,
  targetActionLabel,
} from '@/components/notifications/notificationTargets'

/** §10.1 Cap: at most three pop-ups on screen. */
const MAX_VISIBLE = 3

/** §10.1 Duration; null = until dismissed or handled. */
function popupDuration(severity: NotifEntry['severity']): number | null {
  if (severity === 'info' || severity === 'success') return 5_000
  if (severity === 'warning') return 10_000
  return null
}

const SEVERITY_ICON: Record<NotifEntry['severity'], { Icon: typeof Info; color: string }> = {
  info: { Icon: Info, color: 'var(--color-accent)' },
  success: { Icon: CheckCircle, color: 'var(--color-success)' },
  warning: { Icon: Warning, color: 'var(--color-warning)' },
  error: { Icon: WarningCircle, color: 'var(--color-error)' },
  needs_you: { Icon: BellRinging, color: 'var(--color-accent)' },
}

/** A countdown that pauses (keeping the remaining time) while any pause
 * reason holds — pointer hover or keyboard focus inside (§10.1). */
function useCountdown(duration: number | null, onElapsed: () => void) {
  const remaining = useRef(duration)
  const startedAt = useRef(0)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const reasons = useRef(new Set<string>())
  const elapsed = useRef(onElapsed)
  useLayoutEffect(() => {
    elapsed.current = onElapsed
  })

  const stop = useCallback(() => {
    if (timer.current === null) return
    clearTimeout(timer.current)
    timer.current = null
    if (remaining.current !== null) remaining.current = Math.max(0, remaining.current - (Date.now() - startedAt.current))
  }, [])
  const start = useCallback(() => {
    if (remaining.current === null || timer.current !== null || reasons.current.size > 0) return
    startedAt.current = Date.now()
    timer.current = setTimeout(() => {
      timer.current = null
      elapsed.current()
    }, remaining.current)
  }, [])

  useEffect(() => {
    start()
    return stop
  }, [start, stop])

  const pause = useCallback((reason: string) => {
    reasons.current.add(reason)
    stop()
  }, [stop])
  const resume = useCallback((reason: string) => {
    reasons.current.delete(reason)
    start()
  }, [start])
  return { pause, resume }
}

interface PopupCardProps {
  item: NotifEntry
  onDismiss: (id: string) => void
  onAction: (item: NotifEntry) => void
  onFocusCard: (id: string) => void
}

function PopupCard({ item, onDismiss, onAction, onFocusCard }: PopupCardProps) {
  const { pause, resume } = useCountdown(popupDuration(item.severity), () => onDismiss(item.id))
  const { Icon, color } = SEVERITY_ICON[item.severity]
  const urgent = item.severity === 'error' || item.severity === 'needs_you'

  const onBlur = (event: FocusEvent<HTMLDivElement>) => {
    if (event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)) return
    resume('focus')
  }
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'Escape') return
    event.stopPropagation()
    onDismiss(item.id)
  }

  return (
    <div
      data-notification-popup={item.id}
      // Error and needs_you are announced at once (role="alert"); the rest
      // politely. A literal ternary keeps the controls scanner able to prove
      // no branch is an interactive role.
      role={urgent ? 'alert' : 'status'}
      onPointerEnter={() => pause('hover')}
      onPointerLeave={() => resume('hover')}
      onFocus={() => {
        pause('focus')
        onFocusCard(item.id)
      }}
      onBlur={onBlur}
      onKeyDown={onKeyDown}
      // #1639: pressing a pop-up never dismisses the surface underneath it.
      onPointerDown={(event) => event.stopPropagation()}
      className={cn(
        'flex items-start gap-[var(--space-2-5)] rounded-lg border px-[var(--space-3)] py-[var(--space-2-5)] shadow-lg pointer-events-auto',
        'bg-[var(--color-surface-2)] text-[var(--color-secondary)] border-[var(--color-border)]',
        'animate-in slide-in-from-bottom-2 fade-in motion-reduce:animate-none',
      )}
    >
      <Icon size={16} weight="fill" aria-hidden="true" className="mt-[var(--space-0-5)] shrink-0" style={{ color }} />
      <div className="min-w-0 flex-1">
        <p className="text-[length:var(--type-body-compact-size)] font-medium">{item.title}</p>
        {item.body && (
          <p className="mt-[var(--space-0-5)] line-clamp-2 text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
            {item.body}
          </p>
        )}
      </div>
      <Button
        type="button"
        variant="link"
        size="sm"
        onClick={() => onAction(item)}
        className="h-auto shrink-0 p-0 text-[length:var(--type-utility-xs-size)]"
      >
        {targetActionLabel(item.target, item.severity)}
      </Button>
      <IconButton
        onClick={() => onDismiss(item.id)}
        aria-label="Dismiss"
        className="h-auto w-auto shrink-0 p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)]"
      >
        <X size={14} aria-hidden="true" />
      </IconButton>
    </div>
  )
}

interface PopupQueue {
  visible: NotifEntry[]
  queued: NotifEntry[]
}

/** Drop ids; the oldest queued pop-ups take the freed slots. */
function withoutIds(state: PopupQueue, gone: (item: NotifEntry) => boolean): PopupQueue {
  const visible = state.visible.filter((item) => !gone(item))
  const queued = state.queued.filter((item) => !gone(item))
  if (visible.length === state.visible.length && queued.length === state.queued.length) return state
  const free = Math.max(0, MAX_VISIBLE - visible.length)
  return { visible: [...visible, ...queued.slice(0, free)], queued: queued.slice(free) }
}

/** §1.6 O-6 / D70: no Needs-you pop-up for the chat open in this visible tab. */
function useSuppression() {
  const router = useRouter({ warn: false }) as RegisteredRouter | undefined
  const routerRef = useRef(router)
  useLayoutEffect(() => {
    routerRef.current = router
  })
  return useCallback((item: NotifEntry) => {
    if (item.category !== 'needs_you' || item.target.screen !== 'chat' || !item.target.session_id) return false
    return isChatOpenAndVisible(
      item.target.session_id,
      useSessionStore.getState().activeSessionId,
      routerRef.current?.state.location.pathname,
      document.visibilityState,
    )
  }, [])
}

/** §16A: when the focused pop-up goes, focus the next one, else return to
 * where focus was before it entered the host. */
function usePopupFocusRepair(visible: NotifEntry[], hostRef: React.RefObject<HTMLDivElement | null>) {
  const focusedId = useRef<string | null>(null)
  const returnTo = useRef<HTMLElement | null>(null)
  const previous = useRef<string[]>([])

  useLayoutEffect(() => {
    const ids = visible.map((item) => item.id)
    const before = previous.current
    previous.current = ids
    const lost = focusedId.current
    if (lost === null || ids.includes(lost)) return
    focusedId.current = null
    if (document.activeElement && document.activeElement !== document.body) return
    const index = before.indexOf(lost)
    const nextId = ids[Math.min(Math.max(index, 0), ids.length - 1)]
    const next = nextId ? hostRef.current?.querySelector<HTMLElement>(`[data-notification-popup="${nextId}"] button`) : null
    const target = next ?? (returnTo.current?.isConnected ? returnTo.current : null)
    target?.focus()
  }, [visible, hostRef])

  const onHostFocus = useCallback((event: FocusEvent<HTMLDivElement>) => {
    const from = event.relatedTarget
    if (from instanceof HTMLElement && !event.currentTarget.contains(from)) returnTo.current = from
  }, [])
  const onFocusCard = useCallback((id: string) => {
    focusedId.current = id
  }, [])
  return { onHostFocus, onFocusCard }
}

export function NotificationPopups() {
  const navigate = useNavigate()
  const openCentre = useUiStore((s) => s.openNotificationPanel)
  const byId = useNotificationsStore((s) => s.byId)
  const wire = useNotificationsStore((s) => s.wire)
  const [queue, setQueue] = useState<PopupQueue>({ visible: [], queued: [] })
  const suppressed = useSuppression()
  const hostRef = useRef<HTMLDivElement>(null)
  const focus = usePopupFocusRepair(queue.visible, hostRef)

  useEffect(
    () =>
      subscribeNotificationCreated(({ entry: item, popup }) => {
        if (!popup || suppressed(item)) return
        setQueue((state) => {
          if (state.visible.some((p) => p.id === item.id) || state.queued.some((p) => p.id === item.id)) return state
          return state.visible.length < MAX_VISIBLE
            ? { ...state, visible: [...state.visible, item] }
            : { ...state, queued: [...state.queued, item] }
        })
      }),
    [suppressed],
  )

  // §10.1 Remove: resolved, deleted and cleared entries leave the host.
  useEffect(() => {
    setQueue((state) =>
      withoutIds(state, (item) => {
        const current = entryOf({ byId, wire }, item.id)
        return !current || current.resolvedAtMs !== undefined
      }),
    )
  }, [byId, wire])

  const dismiss = useCallback((id: string) => {
    setQueue((state) => withoutIds(state, (item) => item.id === id))
  }, [])
  const act = useCallback((item: NotifEntry) => {
    openNotificationTarget(item.target, navigate)
    dismiss(item.id)
  }, [navigate, dismiss])

  if (queue.visible.length === 0) return null

  return (
    <div
      ref={hostRef}
      aria-live="polite"
      onFocus={focus.onHostFocus}
      className="flex flex-col gap-[var(--space-2)]"
    >
      {queue.visible.map((item) => (
        <PopupCard key={item.id} item={item} onDismiss={dismiss} onAction={act} onFocusCard={focus.onFocusCard} />
      ))}
      {queue.queued.length > 0 && (
        <Button
          type="button"
          variant="link"
          size="sm"
          onClick={openCentre}
          className="pointer-events-auto self-end"
        >
          {`+${queue.queued.length} more — open notifications`}
        </Button>
      )}
    </div>
  )
}
