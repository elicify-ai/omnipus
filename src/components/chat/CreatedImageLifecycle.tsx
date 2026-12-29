import { useContext, useEffect, useLayoutEffect, useRef, useState, type FocusEvent, type ReactNode } from 'react'
import { CreatedImageProjectionContext, type CreatedImageSlot } from './createdImageProjection'
import { createdImageComposer } from './useCreatedImageActions'
import { imageOutcomes, MAKING_PICTURE, PICTURE_READY } from './tools/createImageResult'

function occurrenceKey(messageId: string, callId: string): string {
  return JSON.stringify([messageId, callId])
}

function elementKey(element: HTMLElement): string {
  return occurrenceKey(element.dataset.imageMessageId ?? '', element.dataset.imageCallId ?? '')
}

/** A single live region outside the recyclable list rows. History never speaks on mount. */
export function CreatedImageLifecycle({ catchingUp, children }: { catchingUp: boolean; children: ReactNode }) {
  const { byMessage } = useContext(CreatedImageProjectionContext)
  const announced = useRef(new Map<string, 'making' | 'done'>())
  const [updates, setUpdates] = useState<{ key: string; text: string }[]>([])
  const list = useRef<HTMLDivElement>(null)
  const focused = useRef<{ element: HTMLElement; marker: HTMLElement; standIn?: HTMLElement } | null>(null)

  useEffect(() => {
    const states = announced.current
    const additions: typeof updates = []
    for (const calls of byMessage.values()) {
      for (const slot of calls.values()) {
        const key = occurrenceKey(slot.messageId, slot.call.id)
        const previous = states.get(key)
        if (previous === 'done' || (!previous && !slot.live)) continue
        if (!previous) {
          if (catchingUp) {
            states.set(key, 'done')
            continue
          }
          states.set(key, 'making')
          additions.push({ key: `${key}:start`, text: MAKING_PICTURE })
        }
        if (slot.call.status === 'running') continue
        const lines = imageOutcomes(slot.call, !!slot.media)
        const text = lines[0]?.text ?? (slot.media ? PICTURE_READY : undefined)
        if (!text) continue
        states.set(key, 'done')
        if (!catchingUp) additions.push({ key: `${key}:end`, text })
      }
    }
    if (additions.length) setUpdates(previous => [...previous, ...additions].slice(-8))
  }, [byMessage, catchingUp])

  useLayoutEffect(() => {
    const previous = focused.current
    if (!previous || previous.element.isConnected || !list.current) return
    focused.current = null
    if (document.activeElement !== document.body && document.activeElement !== previous.standIn) return
    const { imageMessageId, imageCallId } = previous.marker.dataset
    const slot = byMessage.get(imageMessageId ?? '')?.get(imageCallId ?? '')
    const target = slot && focusAfterChange(list.current, slot, [...byMessage.values()].flatMap(calls => [...calls.values()]), previous.marker.dataset.imageLine)
    target?.focus({ preventScroll: true })
  }, [byMessage])

  function rememberFocus(event: FocusEvent<HTMLDivElement>) {
    const element = event.target
    const previous = focused.current
    focused.current = null
    if (!(element instanceof HTMLElement)) return
    // The list itself takes the focus when the focused control is gone. That is
    // not the person moving on, so the picture's own next place still counts.
    if (previous && !previous.element.isConnected && element.querySelector('[data-history-content]')) {
      focused.current = { ...previous, standIn: element }
      return
    }
    const marker = element.closest<HTMLElement>('[data-created-image-focus], [data-image-line]')
    if (marker) focused.current = { element, marker }
  }

  return (
    <div ref={list} className="contents" data-created-image-list onFocusCapture={rememberFocus}>
      <div role="status" aria-live="polite" aria-atomic="false" className="sr-only" data-testid="create-image-announcement">
        {updates.map(update => <span key={update.key}>{update.text}</span>)}
      </div>
      {children}
    </div>
  )
}

function focusAfterChange(root: HTMLElement, slot: CreatedImageSlot, slots: CreatedImageSlot[], previousLine?: string): HTMLElement | undefined {
  const key = occurrenceKey(slot.messageId, slot.call.id)
  const lines = [...root.querySelectorAll<HTMLElement>('[data-image-line]')]
  const matchingLine = lines.find(line => elementKey(line) === key &&
    (line.dataset.imageLine === (previousLine ?? 'failure') || line.dataset.imageLine === 'unrecognized-result'))
  const action = matchingLine?.querySelector<HTMLElement>('button:not(:disabled), a[href]')
  if (action) return action

  const pictures = [...root.querySelectorAll<HTMLElement>('[data-created-image-focus="picture"]')]
  const same = pictures.find(picture => elementKey(picture) === key)
  if (same) return same
  if (slot.call.status === 'running') return undefined
  const after = slots.slice(slots.indexOf(slot) + 1)
  for (const next of after) {
    const picture = pictures.find(element => elementKey(element) === occurrenceKey(next.messageId, next.call.id))
    if (picture) return picture
  }
  return createdImageComposer()
}
