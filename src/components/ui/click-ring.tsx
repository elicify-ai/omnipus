import { useLayoutEffect, useRef } from 'react'
import { cn } from '@/lib/utils'

// ClickRing — the immediate "your click was taken" mark on a remote surface
// (the live browser view). It shows at the clicked spot the moment the click
// is made, before any answer from the remote side, and fades out once.
//
// Purely presentational: aria-hidden, no role, not a hit target
// (pointer-events none), never focusable. The caller owns its lifetime:
// render one per click (keyed by the click) inside a `relative` container
// and remove it after CLICK_RING_LIFETIME_MS. With reduced motion the ring
// does not animate; it stays still and goes when the caller removes it.
//
// Position is set imperatively from `x`/`y` (CSS pixels from the container's
// top-left corner), so no inline style attribute is rendered.

/** How long a caller keeps one ring mounted. Longer than the fade itself. */
export const CLICK_RING_LIFETIME_MS = 600

export interface ClickRingProps {
  /** Horizontal position in CSS pixels from the container's left edge. */
  x: number
  /** Vertical position in CSS pixels from the container's top edge. */
  y: number
  className?: string
}

export function ClickRing({ x, y, className }: ClickRingProps) {
  const ref = useRef<HTMLSpanElement | null>(null)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    el.style.left = `${x}px`
    el.style.top = `${y}px`
  }, [x, y])
  return (
    <span
      ref={ref}
      aria-hidden="true"
      data-click-ring=""
      className={cn(
        'pointer-events-none absolute size-[var(--space-4)] -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-[var(--color-accent)]',
        'animate-[ds-click-ring_var(--motion-duration-slow)_var(--motion-easing-standard)_both] motion-reduce:animate-none',
        className,
      )}
    />
  )
}
