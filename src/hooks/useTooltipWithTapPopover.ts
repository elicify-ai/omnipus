import { useCallback, useEffect, useRef, useState } from 'react'

/**
 * The tap popover looks like the tooltip bubble it stands in for
 * (`src/components/ui/tooltip.tsx::TooltipContent`): width fits the text up to
 * the caption measure or the viewport, caption type, tight padding. It
 * overrides PopoverContent's default `w-72` and `--space-3` padding.
 */
export const TAP_DETAILS_POPOVER_CLASS =
  'w-auto max-w-[min(var(--type-caption-measure),calc(100vw-var(--space-4)))] px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-caption-size)] text-balance'

/**
 * One trigger, two layers (#1714, design option A): hover and keyboard focus
 * open the Radix Tooltip as before; a tap, click, Enter or Space opens a
 * Popover with the same text, because touch never opens a tooltip
 * (`src/components/ui/tooltip.tsx`, founder Q2 = A: "touch users get the text
 * another way where they need it").
 *
 * The text must never show twice: the tooltip is kept closed while the
 * popover is open, and it does not re-open when the popover hands focus back
 * to the trigger on close (Radix FocusScope runs `onCloseAutoFocus` right
 * before it focuses the trigger, and the tooltip opens on that focus).
 *
 * Spread `tooltip` on `<Tooltip>`, `popover` on `<Popover>`, and
 * `popoverContent` on `<PopoverContent>`.
 */
/**
 * The popover keeps the same gutter from the screen edge as the tooltip it
 * stands in for: the `--space-2` token (`TooltipContent` collisionPadding).
 * Radix takes a number, so the token's value is read from the page.
 */
function screenGutter(): number {
  if (typeof document === 'undefined') return 0
  const value = Number.parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--space-2'))
  return Number.isFinite(value) ? value : 0
}

export function useTooltipWithTapPopover() {
  const [tooltipOpen, setTooltipOpen] = useState(false)
  const [popoverOpen, setPopoverOpen] = useState(false)
  const suppressTooltipRef = useRef(false)
  const releaseTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const [collisionPadding] = useState(screenGutter)

  useEffect(
    () => () => {
      if (releaseTimerRef.current !== null) clearTimeout(releaseTimerRef.current)
    },
    [],
  )

  const onTooltipOpenChange = useCallback((next: boolean) => {
    if (next && suppressTooltipRef.current) return
    setTooltipOpen(next)
  }, [])

  const onPopoverOpenChange = useCallback((next: boolean) => {
    setPopoverOpen(next)
    if (next) setTooltipOpen(false)
  }, [])

  const onCloseAutoFocus = useCallback(() => {
    // The focus that follows synchronously is the popover returning focus to
    // the trigger, not a user focusing it: keep the tooltip closed for it,
    // then release the guard so the next real hover or focus opens it again.
    suppressTooltipRef.current = true
    if (releaseTimerRef.current !== null) clearTimeout(releaseTimerRef.current)
    releaseTimerRef.current = setTimeout(() => {
      suppressTooltipRef.current = false
      releaseTimerRef.current = null
    }, 0)
  }, [])

  return {
    tooltip: { open: tooltipOpen && !popoverOpen, onOpenChange: onTooltipOpenChange },
    popover: { open: popoverOpen, onOpenChange: onPopoverOpenChange },
    popoverContent: { onCloseAutoFocus, collisionPadding },
  }
}
