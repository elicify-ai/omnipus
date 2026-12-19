// MarkAskComposer — the small ask form that opens after a mark (#2054 stage 4,
// part-stage4.md M-6 / M-11 / M-13). Shaped like the annotate flow's popover
// (src/components/browser/BrowserLiveAnnotatePopover.tsx): anchored to the
// bottom of the preview, the auto-filled place line (editable), a required
// request, Cancel and Send. No picture (founder, Q136): the context line and
// the marked content that travel with the place (Word: text around the
// selection; PowerPoint: the shape's name and text; Excel: the cell values)
// are shown read-only, shortened, so the person sees what is sent.
//
// - Send is disabled until the request has content, and while sending.
// - While sending every control is disabled and Send shows progress
//   (aria-busy, "Sending…").
// - A failure shows its sentence and keeps the draft; Send works again once
//   the parent clears `sending` (retry).
// - Escape or Cancel discards. Tab stays inside the form while it is open
//   (focus trap); the parent returns focus to Mark & ask on close.

import { useEffect, useId, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'

export interface MarkAskComposerProps {
  /** The auto-filled place line; a new mark replaces it. */
  place: string
  /** Read-only context line sent with the place; omitted when empty. */
  context?: string
  /** Read-only marked content sent with the place; omitted when empty. */
  content?: string
  sending: boolean
  /** The reason the last send failed, or why the mark cannot be sent. */
  error?: string | null
  /** True when the mark itself cannot be sent (over a limit): Send stays off. */
  blocked?: boolean
  onCancel: () => void
  onSubmit: (draft: { place: string; request: string }) => void
  /** Present only for a file-changed refusal: shows the Refresh action. */
  onRefresh?: () => void
}

const FOCUSABLE = 'input:not([disabled]), textarea:not([disabled]), button:not([disabled])'

export function MarkAskComposer({ place, context, content, sending, error, blocked = false, onCancel, onSubmit, onRefresh }: MarkAskComposerProps) {
  const [placeText, setPlaceText] = useState(place)
  const [request, setRequest] = useState('')
  const rootRef = useRef<HTMLFormElement>(null)
  const placeId = useId()
  const requestId = useId()
  const errorId = useId()

  // A new mark replaces the place line; the typed request stays.
  useEffect(() => {
    setPlaceText(place)
  }, [place])

  const canSend = !sending && !blocked && request.trim().length > 0

  const onKeyDown = (event: KeyboardEvent<HTMLFormElement>) => {
    if (event.key === 'Escape') {
      event.stopPropagation()
      onCancel()
      return
    }
    if (event.key !== 'Tab' || !rootRef.current) return
    const items = Array.from(rootRef.current.querySelectorAll<HTMLElement>(FOCUSABLE))
    if (items.length === 0) return
    const first = items[0]
    const last = items[items.length - 1]
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault()
      first.focus()
    }
  }

  return (
    <form
      ref={rootRef}
      aria-label="Ask the agent about the marked place"
      data-testid="mark-ask-composer"
      onKeyDown={onKeyDown}
      onSubmit={(event) => {
        event.preventDefault()
        if (canSend) onSubmit({ place: placeText, request })
      }}
      className="absolute inset-x-0 bottom-0 z-20 border-t border-[var(--color-border)] bg-[var(--color-surface-1)] p-[var(--space-2-5)] shadow-lg"
    >
      <label htmlFor={placeId} className="block text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
        Place
      </label>
      <Input
        id={placeId}
        value={placeText}
        onChange={(event) => setPlaceText(event.target.value)}
        disabled={sending}
        data-testid="mark-ask-place"
        className="mt-[var(--space-1)] h-8 text-[length:var(--type-utility-xs-size)]"
      />
      {context && (
        <p data-testid="mark-ask-context" className="mt-[var(--space-1)] line-clamp-2 break-words text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
          Context: {context}
        </p>
      )}
      {content && (
        <p data-testid="mark-ask-content" className="mt-[var(--space-1)] line-clamp-2 whitespace-pre-line break-words text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
          Content: {content}
        </p>
      )}
      <label htmlFor={requestId} className="mt-[var(--space-2)] block text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
        Request
      </label>
      <Textarea
        id={requestId}
        value={request}
        onChange={(event) => setRequest(event.target.value)}
        placeholder="What should the agent change here?"
        disabled={sending}
        autoFocus
        aria-describedby={error ? errorId : undefined}
        data-testid="mark-ask-request"
        className="mt-[var(--space-1)] min-h-[60px] text-[length:var(--type-utility-xs-size)]"
      />
      {error && (
        <p id={errorId} role="alert" data-testid="mark-ask-error" className="mt-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-error)]">
          {error}
        </p>
      )}
      <div className="mt-[var(--space-2)] flex flex-wrap justify-end gap-[var(--space-2)]">
        {onRefresh && (
          <Button
            type="button"
            variant="outline"
            onClick={onRefresh}
            disabled={sending}
            data-testid="mark-ask-refresh"
            className="h-auto rounded px-[var(--space-2-5)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-[var(--font-weight-regular)] pointer-coarse:min-h-[44px]"
          >
            Refresh
          </Button>
        )}
        <Button
          type="button"
          variant="ghost"
          onClick={onCancel}
          disabled={sending}
          data-testid="mark-ask-cancel"
          className="h-auto rounded px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] disabled:cursor-not-allowed disabled:opacity-40 pointer-coarse:min-h-[44px]"
        >
          Cancel
        </Button>
        <Button
          type="submit"
          disabled={!canSend}
          aria-busy={sending ? 'true' : undefined}
          data-testid="mark-ask-send"
          className="h-auto rounded bg-[var(--color-accent)] px-[var(--space-2-5)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-medium text-[var(--color-primary)] hover:bg-[var(--color-accent)] hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-40 pointer-coarse:min-h-[44px]"
        >
          {sending ? 'Sending…' : 'Send'}
        </Button>
      </div>
    </form>
  )
}
