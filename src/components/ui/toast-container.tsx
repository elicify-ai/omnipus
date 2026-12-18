import { useEffect, useRef, useState } from 'react'
import type { CSSProperties, RefObject } from 'react'
import { flushSync } from 'react-dom'
import { X, CheckCircle, Warning, WarningCircle } from '@phosphor-icons/react'
import { useUiStore } from '@/store/ui'
import { useSessionStore } from '@/store/session'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { NotificationPopups } from '@/components/notifications/NotificationPopups'

/** Viewport inset of the host (Tailwind bottom-4 / top-4 / right-4 / left-4). */
const EDGE = 16
/** The host's normal width cap (Tailwind max-w-sm). */
const STACK_WIDTH = 384
/** Narrowest stack still readable beside a dialog (Tailwind w-64). */
const MIN_SIDE_WIDTH = 256
/** Open dialog-like surfaces: Radix dialog, sheet, alert dialog, popover. */
const OPEN_SURFACES = '[role="dialog"][data-state="open"], [role="alertdialog"][data-state="open"]'
/** The chat composer card (OmnipusComposer). Not a dialog: it is always on a
 * chat screen, so the stack keeps clear of it instead of moving away. */
const COMPOSER = '[data-testid="composer-card"]'
/** Gap between the composer's top edge and a stack lifted above it (--space-2). */
const COMPOSER_GAP = 8

/** Where the host sits. `default` is the plain bottom-right corner; `top` is
 * the top edge above a phone-width dialog that leaves no room beside it;
 * `under` is below a wider dialog's layer that leaves no room beside it. */
type Placement =
  | { kind: 'default'; bottom?: number }
  | { kind: 'side'; side: 'left' | 'right'; width: number }
  | { kind: 'top' }
  | { kind: 'under' }

function overlaps(a: DOMRect, b: { left: number; right: number; top: number; bottom: number }) {
  return a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top
}

/** #1604 L1 UAT: the stack must never cover an open dialog's own controls
 * (two sticky failure pop-ups sat over the event editor's Cancel, and a
 * mouse or touch press landed on the pop-up). While an open dialog-like
 * surface overlaps the stack's corner, the stack moves beside it — right,
 * else left, narrowed to the free room — so it stays readable and
 * dismissable. With no room beside it at phone width (a full-width sheet or
 * dialog), the stack moves to the top edge, still above the dialog, so the dialog's
 * Cancel and Save stay free and a pop-up or toast stays visible (#1639: a
 * refused save inside an open editor stays visible). Each card keeps its own
 * touch-size Dismiss, so a sticky card over the dialog's close button can
 * always be cleared; Escape and Cancel still close the dialog. Decision:
 * omnipus-coordination decisions/2026-12-06-ca-1604-popups-phone-q1.md.
 * Wider than phone width with no room beside (unchanged): the stack drops
 * under the dialog layer, unless a legacy toast shows (#1639).
 *
 * An empty host is measured as a 1 px band at its corner, so the placement is
 * already decided when a dialog opens — before the first pop-up arrives. A
 * pop-up that paints first and moves a frame later could take a press meant
 * for the dialog (#1604 L1 row b, phone width). */
function computePlacement(host: HTMLElement | null, toastShowing: boolean): Placement {
  if (!host) return { kind: 'default' }
  const height = Math.max(host.offsetHeight, 1)
  const vw = document.documentElement.clientWidth
  const vh = document.documentElement.clientHeight
  const narrow = vw < 480
  const right = vw - EDGE
  const left = narrow ? EDGE : Math.max(EDGE, right - STACK_WIDTH)
  const corner = { left, right, top: vh - EDGE - height, bottom: vh - EDGE }
  const bottom = composerLift(host, corner, vh)
  const lifted = bottom === undefined ? corner : { left, right, top: vh - bottom - height, bottom: vh - bottom }

  const surfaces = Array.from(document.querySelectorAll<HTMLElement>(OPEN_SURFACES))
    .filter((el) => !host.contains(el))
    .map((el) => el.getBoundingClientRect())
    .filter((rect) => rect.width > 0 && rect.height > 0)
  if (!surfaces.some((rect) => overlaps(rect, corner) || overlaps(rect, lifted))) {
    return bottom === undefined ? { kind: 'default' } : { kind: 'default', bottom }
  }

  const freeRight = vw - Math.max(...surfaces.map((rect) => rect.right)) - 2 * EDGE
  if (freeRight >= MIN_SIDE_WIDTH) return { kind: 'side', side: 'right', width: Math.min(STACK_WIDTH, freeRight) }
  const freeLeft = Math.min(...surfaces.map((rect) => rect.left)) - 2 * EDGE
  if (freeLeft >= MIN_SIDE_WIDTH) return { kind: 'side', side: 'left', width: Math.min(STACK_WIDTH, freeLeft) }
  if (narrow) return { kind: 'top' }
  return toastShowing ? { kind: 'default' } : { kind: 'under' }
}

/** #1604 H5 (CA ruling 242): at phone width a sticky error pop-up sat over
 * the chat composer's enabled Send, and a sticky card never times out. When a
 * composer overlaps the default corner, the stack keeps the default corner
 * but its bottom edge moves to just above the composer's top (the CSS
 * `bottom` offset this returns); no composer over the corner returns
 * undefined and the placement is exactly as before. An open dialog over the
 * corner still decides the placement (computePlacement), as before. */
function composerLift(host: HTMLElement, corner: { left: number; right: number; top: number; bottom: number }, vh: number): number | undefined {
  const tops = Array.from(document.querySelectorAll<HTMLElement>(COMPOSER))
    .filter((el) => !host.contains(el))
    .map((el) => el.getBoundingClientRect())
    .filter((rect) => rect.width > 0 && rect.height > 0 && overlaps(rect, corner))
    .map((rect) => rect.top)
  if (tops.length === 0) return undefined
  return Math.round(vh - Math.min(...tops) + COMPOSER_GAP)
}

function samePlacement(a: Placement, b: Placement) {
  if (a.kind !== b.kind) return false
  if (a.kind === 'side' && b.kind === 'side') return a.side === b.side && a.width === b.width
  if (a.kind === 'default' && b.kind === 'default') return a.bottom === b.bottom
  return true
}

/** Re-measures when a dialog opens, closes or finishes sliding in, when the
 * window resizes, when the stack itself changes size, and when a chat
 * composer appears, leaves, moves with the page or changes size (#1604 H5).
 * A size change of the stack or of a composer is applied before that frame paints
 * (ResizeObserver callbacks run between layout and paint; flushSync commits
 * the new placement there), so a new card never shows over a dialog first. */
function useClearOfOpenDialogs(hostRef: RefObject<HTMLDivElement | null>, toastShowing: boolean): Placement {
  const [placement, setPlacement] = useState<Placement>({ kind: 'default' })
  useEffect(() => {
    let frame = 0
    const resize = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => measureNow())
    // Composers being watched for size changes (a draft growing to more lines).
    let watched: Element[] = []
    const watchComposers = () => {
      if (!resize) return
      const current = Array.from(document.querySelectorAll(COMPOSER))
      for (const el of watched) if (!current.includes(el)) resize.unobserve(el)
      for (const el of current) if (!watched.includes(el)) resize.observe(el)
      watched = current
    }
    const measure = () => {
      frame = 0
      watchComposers()
      const next = computePlacement(hostRef.current, toastShowing)
      setPlacement((current) => (samePlacement(current, next) ? current : next))
    }
    const schedule = () => {
      if (frame === 0) frame = requestAnimationFrame(measure)
    }
    function measureNow() {
      if (frame !== 0) {
        cancelAnimationFrame(frame)
        frame = 0
      }
      const next = computePlacement(hostRef.current, toastShowing)
      flushSync(() => setPlacement((current) => (samePlacement(current, next) ? current : next)))
    }
    // Two observers: a second observe() call on the same node with one
    // observer replaces the first call's options instead of adding to them.
    // The node list is watched over the whole page (not only portals on
    // body): the composer mounts deep inside a chat screen, and content
    // added around it can move it. Each change costs at most one measure per
    // frame; a placement change only touches the host's class and style
    // (attributes, not nodes), so it never re-triggers this observer.
    const portals = new MutationObserver(schedule)
    portals.observe(document.body, { childList: true, subtree: true })
    const states = new MutationObserver(schedule)
    states.observe(document.body, { attributes: true, attributeFilter: ['data-state'], subtree: true })
    if (hostRef.current) resize?.observe(hostRef.current)
    window.addEventListener('resize', schedule)
    document.addEventListener('animationend', schedule, true)
    document.addEventListener('transitionend', schedule, true)
    schedule()
    return () => {
      if (frame !== 0) cancelAnimationFrame(frame)
      portals.disconnect()
      states.disconnect()
      resize?.disconnect()
      window.removeEventListener('resize', schedule)
      document.removeEventListener('animationend', schedule, true)
      document.removeEventListener('transitionend', schedule, true)
    }
  }, [hostRef, toastShowing])
  return placement
}

// The bottom-right host for legacy toasts and, since notifications #1604, the
// §10.1 notification pop-ups (NotificationPopups), which are always mounted so
// a pop-up arriving while no toast shows is not missed.
export function ToastContainer() {
  const { toasts, removeToast } = useUiStore()
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  const visibleToasts = toasts.filter(toast => !toast.sessionId || toast.sessionId === activeSessionId)
  const hostRef = useRef<HTMLDivElement>(null)
  const placement = useClearOfOpenDialogs(hostRef, visibleToasts.length > 0)
  const placementStyle: CSSProperties | undefined =
    placement.kind === 'side'
      ? { maxWidth: placement.width }
      : placement.kind === 'default' && placement.bottom !== undefined
        ? { bottom: placement.bottom }
        : undefined

  return (
    <div
      ref={hostRef}
      // #1604 L1 row a: an open modal dialog marks everything outside it
      // aria-hidden (Radix hideOthers), which took the pop-ups and their
      // Dismiss out of the accessibility tree while the dialog stayed open.
      // hideOthers keeps elements that carry aria-live, so the host carries
      // it. "off" keeps announcements exactly as before: each toast
      // (role alert/status) and the pop-up list stay their own live regions.
      aria-live="off"
      data-placement={placement.kind === 'side' ? `side-${placement.side}` : placement.kind}
      style={placementStyle}
      className={cn(
        'fixed flex flex-col gap-[var(--space-2)] max-w-sm w-full pointer-events-none',
        placement.kind === 'top' ? 'top-4' : 'bottom-4',
        placement.kind === 'under' ? 'z-40' : 'z-[100]',
        placement.kind === 'side'
          ? placement.side === 'left' ? 'left-4' : 'right-4'
          : 'right-4 max-[479px]:left-4 max-[479px]:max-w-none max-[479px]:w-auto',
      )}
    >
      {visibleToasts.map((toast) => {
        return (
        <div
          key={toast.id}
          data-testid={toast.testId}
          // ARIA APG toast pattern: a toast is a transient status message,
          // not a modal dialog. Errors must be announced immediately
          // (role="alert" carries implicit aria-live="assertive"); info,
          // success, and warning use role="status" with implicit
          // aria-live="polite" so they don't interrupt the user. Inlined as a
          // literal ternary (rather than a `toastRole` local) so the
          // controls/raw-button scanner can statically prove every branch is
          // outside {button,radio,switch,tab} — a variable alias of the same
          // ternary is invisible to it and fails closed (see
          // scripts/design-system-locks/controls.mjs, FIX-ROLEBUTTON notes,
          // which name this exact call site).
          role={toast.variant === 'error' ? 'alert' : 'status'}
          // #1639: a toast sits outside any open sheet or dialog, so a
          // pointerdown on it (e.g. Dismiss) reached Radix's document-level
          // outside-press listener and closed the open editor, discarding its
          // unsaved draft. Pressing a toast is never a request to dismiss the
          // surface underneath it.
          onPointerDown={(event) => event.stopPropagation()}
          className={cn(
            'flex items-start gap-[var(--space-2-5)] rounded-lg border px-[var(--space-3)] py-[var(--space-2-5)] shadow-lg pointer-events-auto',
            'animate-in slide-in-from-bottom-2 fade-in',
            toast.variant === 'error'
              ? 'bg-[var(--color-surface-2)] border-[var(--color-error)]/30 text-[var(--color-secondary)]'
              : toast.variant === 'success'
              ? 'bg-[var(--color-surface-2)] border-[var(--color-success)]/30 text-[var(--color-secondary)]'
              : toast.variant === 'warning'
              ? 'bg-[var(--color-surface-2)] border-[var(--color-accent)]/30 text-[var(--color-secondary)]'
              : 'bg-[var(--color-surface-2)] border-[var(--color-border)] text-[var(--color-secondary)]'
          )}
        >
          {toast.variant === 'error' && (
            <WarningCircle size={16} className="text-[var(--color-error)] shrink-0 mt-[var(--space-0-5)]" weight="fill" />
          )}
          {toast.variant === 'success' && (
            <CheckCircle size={16} className="text-[var(--color-success)] shrink-0 mt-[var(--space-0-5)]" weight="fill" />
          )}
          {toast.variant === 'warning' && (
            <Warning size={16} className="text-[var(--color-accent)] shrink-0 mt-[var(--space-0-5)]" weight="fill" />
          )}
          <p className="flex-1 text-[length:var(--type-body-compact-size)]">{toast.message}</p>
          {toast.action && (
            <Button
              variant="ghost"
              onClick={() => {
                toast.action!.onClick()
                removeToast(toast.id)
              }}
              className="h-auto w-auto shrink-0 p-0 text-[length:var(--type-utility-xs-size)] font-medium text-[var(--color-accent)] hover:bg-transparent hover:text-[var(--color-accent)] hover:underline"
            >
              {toast.action.label}
            </Button>
          )}
          <IconButton
            onClick={() => removeToast(toast.id)}
            aria-label="Dismiss"
            className="h-auto w-auto shrink-0 p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)]"
          >
            <X size={14} />
          </IconButton>
        </div>
        )
      })}
      <NotificationPopups />
    </div>
  )
}
