import * as React from 'react'
import { cn } from '@/lib/utils'

/**
 * #2059 (visual audit F07): the chat's one centred column for everything that
 * is not a message — the composer, every notice above it (connection,
 * restart, rate limit, model retry/silent, helper rows, loop status), the
 * thread-tail cards (question, secret request) and the read-only banner.
 *
 * One column, one width: the composer's. Before this, each notice chose its
 * own box, so several spanned the whole chat pane while the composer below
 * them was a centred column (founder: wide messages are fine, just centred —
 * the message list keeps its own wider centred column, ChatMessageList.tsx).
 * `max-w-3xl` is rem-based, so it follows the user's font-size setting
 * (48rem = 672px at the 14px default root size).
 *
 * The horizontal inset is part of the column so every child's outer edge
 * lines up with the composer card's edge. `data-chat-column` is the layout
 * contract's test hook.
 *
 * No `className` pass-through: the column's box is fixed (see `spacing`).
 * Kept chat-local rather than catalogued: it is a layout slot of this one
 * screen, not a reusable control.
 */
/**
 * The column's only per-slot difference — its vertical spacing — as a closed
 * set. (The composer's slot keeps its safe-area bottom padding in
 * ChatScreen.tsx, inside the column, where that padding is registered.)
 * - none: the children space themselves;
 * - notice: one notice above the composer;
 * - stack: a stack of notices above the composer;
 * - banner: the read-only banner at the top of the chat.
 */
export type ChatColumnSpacing = 'none' | 'notice' | 'stack' | 'banner'

type ChatColumnProps = Omit<React.HTMLAttributes<HTMLDivElement>, 'className' | 'style'> & {
  spacing?: ChatColumnSpacing
  /**
   * `false` for children that already carry the 16 px event-line inset
   * (fallback note, helper lines): the column box stays the composer's, and
   * the child's own inset puts its text on the composer card's edge.
   */
  inset?: boolean
}

export const ChatColumn = React.forwardRef<HTMLDivElement, ChatColumnProps>(
  function ChatColumn({ spacing = 'none', inset = true, ...props }, ref) {
    return (
      <div
        ref={ref}
        data-chat-column=""
        className={cn(
          'mx-auto w-full max-w-3xl',
          inset && 'px-[var(--space-3)]',
          spacing === 'notice' && 'pb-[var(--space-2)]',
          spacing === 'stack' && 'space-y-[var(--space-2)] pb-[var(--space-2)]',
          spacing === 'banner' && 'pt-[var(--space-2)]',
        )}
        {...props}
      />
    )
  },
)
