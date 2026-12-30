import { useCallback, useEffect, useLayoutEffect, useRef, useState, type FocusEvent } from 'react'

/**
 * How long the answers of a card stay switched off after it took the place of
 * another card. A person who was about to click or press Enter on the old card
 * needs about this long to see that another request is in front of them; a
 * shorter pause lets that click through, a longer one is felt as a hang.
 */
export const CARD_CHANGE_PAUSE_MS = 1000

/**
 * True while the shown card must not take an answer yet, because another card
 * stood in its place a moment ago. It is true from the first paint of the new
 * card. A card that disappeared less than the pause ago still counts, so a
 * click meant for it cannot answer the next one. The first card is never
 * paused, and neither is a card that comes back with the same id.
 */
export function useApprovalCardPause(approvalId: string | undefined): boolean {
  const [lastShownId, setLastShownId] = useState(approvalId)
  const [pausedId, setPausedId] = useState<string | undefined>(undefined)
  // Set while rendering, not in an effect: an effect would leave the new card
  // answerable for one paint.
  if (approvalId !== undefined && approvalId !== lastShownId) {
    setLastShownId(approvalId)
    setPausedId(lastShownId === undefined ? undefined : approvalId)
  }
  const paused = approvalId !== undefined && pausedId === approvalId

  useEffect(() => {
    if (approvalId !== undefined && !paused) return undefined
    const timer = setTimeout(() => {
      setPausedId(undefined)
      if (approvalId === undefined) setLastShownId(undefined)
    }, CARD_CHANGE_PAUSE_MS)
    return () => clearTimeout(timer)
  }, [approvalId, paused])

  return paused
}

/**
 * Keeps the keyboard focus with the card when one card replaces another. The
 * focused button goes away with the old card, and the browser would drop the
 * focus without a word. The new card itself gets it instead: a screen reader
 * then reads the card's title and who is asking, and Enter or Space on the card
 * does nothing. Focus that is elsewhere, in the composer for example, is left
 * alone, and a card that appears where none was takes no focus.
 */
export function useApprovalCardFocus(approvalId: string | undefined) {
  const cardRef = useRef<HTMLElement>(null)
  const shownId = useRef(approvalId)
  const focusInCard = useRef(false)

  const onFocus = useCallback(() => {
    focusInCard.current = true
  }, [])
  const onBlur = useCallback((event: FocusEvent<HTMLElement>) => {
    const { target, relatedTarget } = event
    // Not a move away: the button was switched off while its answer is being
    // sent, or the whole window lost the focus.
    if (target.matches(':disabled') || document.activeElement === target) return
    focusInCard.current = relatedTarget instanceof Node && event.currentTarget.contains(relatedTarget)
  }, [])

  useLayoutEffect(() => {
    const previousId = shownId.current
    shownId.current = approvalId
    if (previousId === approvalId) return
    const focusIsNowhere = !document.activeElement || document.activeElement === document.body
    const moveFocus = previousId !== undefined && approvalId !== undefined && focusInCard.current && focusIsNowhere
    focusInCard.current = false
    if (moveFocus) cardRef.current?.focus({ preventScroll: true })
  }, [approvalId])

  return { cardRef, onFocus, onBlur }
}
