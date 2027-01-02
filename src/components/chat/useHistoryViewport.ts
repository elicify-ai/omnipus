import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { RefObject } from 'react'
import { useRouter } from '@tanstack/react-router'
import type { ChatMessage } from '@/store/chat'
import { emptyHistoryState } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { showsDetailRow } from '@/lib/detail-level'
import { HISTORY_OPENING_SCREENS, HistoryRowMeasurements, historyPageSizing, historyPixelTrigger } from '@/lib/chat-history-sizing'
import { shouldRenderJudgeVerdictInThread, shouldRenderToolCall } from '@/lib/toolVisibility'
import { logDiagnostic } from '@/lib/telemetry'
import { useConversationSource, type ConversationSource } from './conversationSource'

export function drawnHistoryRows(message: ChatMessage, verbose: boolean): number {
  if (message.type === 'judge_verdict') return Number(shouldRenderJudgeVerdictInThread(verbose) && !!message.verdict)
  const tools = message.tool_calls?.filter(call => shouldRenderToolCall(call.tool, call.params, verbose, call.status === 'error')).length ?? 0
  return Number(!!message.content || (tools === 0 && message.role !== 'assistant')) + tools
}
/**
 * A row's unrounded layout (border-box) height. Unlike offsetHeight it keeps
 * the fractional part, so many measured rows do not add up to a prefix that is
 * off by their rounding (D5: a 111.48px row read as 111 made 40 rows 19px
 * short). Unlike a DOMRect of a translateY-placed virtual row it does not move
 * with the row's offset (#185). Falls back to offsetHeight where layout gives
 * no number (no stylesheet, display:contents).
 */
export function historyLayoutHeight(element: HTMLElement): number {
  const style = getComputedStyle(element)
  const height = Number.parseFloat(style.height)
  if (!Number.isFinite(height)) return element.offsetHeight
  if (style.boxSizing === 'border-box') return height
  const edges = [style.paddingTop, style.paddingBottom, style.borderTopWidth, style.borderBottomWidth]
  return height + edges.reduce((sum, value) => sum + (Number.parseFloat(value) || 0), 0)
}
type FillDirection = 'older' | 'newer'
type FillOwner = { frame: number | null; finishLayout: (() => void) | null } // not-wire-format
type Anchor = { position: string; offset: number; part?: { position: string; offset: number; element?: HTMLElement }; alternatives: { position: string; screenTop: number }[]
  /** A live reply's text blocks from the reader's own down, best first; only set for a reply still being written. */
  lines?: { element: HTMLElement; offset: number }[] } // not-wire-format

/** A row's drawn source parts (#1452 S11 reading position): the `data-history-part` markers that name a position. */
function partMarkers(root: ParentNode): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>('[data-history-part]')].filter(part => !!part.dataset.historyPart)
}
/** The drawn marker of one source position, if mounted: the held element while it still draws it. */
function partMarker(root: ParentNode, position: string, held?: HTMLElement): HTMLElement | undefined {
  if (held?.isConnected && held.dataset.historyPart === position) return held
  return root.querySelector<HTMLElement>(`[data-history-part="${position.replace(/["\\]/g, '\\$&')}"]`) ?? undefined
}

/** Less of a text block than this in view is not a line somebody reads. */
const READABLE_LINE = 16
/**
 * The text blocks of a live reply that can hold the reader's place. A tool's own
 * box is never a place: it is what changes size, or goes away, while the text
 * below it is read. The plain list draws a live reply as a saved row, whose
 * source part marker can start above such a tool, so its text counts as well.
 * Finished rows have only the part markers.
 */
function liveTextBlocks(row: HTMLElement): HTMLElement[] {
  return [...row.querySelectorAll<HTMLElement>('[data-live-text] > * > *, [data-live-parts] > :not([data-history-tool-row])')]
}
/** Move a held place by a scroll that is already applied. */
function moveHeld(held: Anchor, by: number): void {
  held.offset += by
  if (held.part) held.part.offset += by
  for (const line of held.lines ?? []) line.offset += by
}

// Empty room above the first row. Near the start of a chat, content above the
// held line can shrink by more than the list can still scroll back; only room
// above it keeps the line in place then. A measured height, not a design space.
function readingRoom(scroller: HTMLElement): number {
  return Number.parseFloat(scroller.querySelector<HTMLElement>('[data-history-content]')?.style.marginTop ?? '') || 0
}
function setReadingRoom(scroller: HTMLElement, height: number): void {
  const content = scroller.querySelector<HTMLElement>('[data-history-content]')
  if (content && readingRoom(scroller) !== height) content.style.marginTop = height > 0 ? `${height}px` : ''
}

// The same below the last row. When the content under the reader gets shorter
// than the view (a large picture becomes a row of small ones), the browser moves
// the text down; only room below keeps it in place. The room sits in the last
// child, the floating slot, whose padding never merges with a neighbour's margin.
function roomSlot(scroller: HTMLElement): HTMLElement | null {
  const last = scroller.querySelector('[data-history-content]')?.parentElement?.lastElementChild
  return last instanceof HTMLElement && !last.hasAttribute('data-history-content') ? last : null
}
function roomBelow(scroller: HTMLElement): number {
  return Number.parseFloat(roomSlot(scroller)?.style.paddingTop ?? '') || 0
}
function setRoomBelow(scroller: HTMLElement, height: number): void {
  const slot = roomSlot(scroller)
  if (slot && roomBelow(scroller) !== height) slot.style.paddingTop = height > 0 ? `${height}px` : ''
}
/**
 * Take away the room above the first row once the reader has scrolled past it,
 * by the same distance on the page and in the scroll position, so nothing on the
 * screen moves. Waiting for the next layout is too late: a reader who is back
 * at the start by then sees the empty space. A reader who scrolled only part of
 * it keeps the rest until they come back to the start: taking it away sooner
 * would move the text they are reading.
 */
function dropPassedReadingRoom(scroller: HTMLElement): void {
  const room = readingRoom(scroller)
  const top = scroller.scrollTop
  if (!room || (top > 0 && top < room)) return
  setReadingRoom(scroller, 0)
  scroller.scrollTop = Math.max(0, top - room)
}
/** Make the list just long enough to scroll to `top`. */
function reachWithRoomBelow(scroller: HTMLElement, top: number): void {
  const content = roomSlot(scroller)?.parentElement
  if (!content || top - (scroller.scrollHeight - scroller.clientHeight) < 1) return
  const end = content.getBoundingClientRect().bottom - scroller.getBoundingClientRect().top + scroller.scrollTop
    - roomBelow(scroller) + (Number.parseFloat(getComputedStyle(scroller).paddingBottom) || 0)
  setRoomBelow(scroller, Math.max(0, Math.ceil(top + scroller.clientHeight - end)))
}
/** Take away the room that is out of view, so nothing on the screen moves. */
function trimRoomBelow(scroller: HTMLElement): void {
  const room = roomBelow(scroller)
  if (!room) return
  const unseen = scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop
  if (scroller.scrollTop <= 0) setRoomBelow(scroller, 0)
  else if (unseen >= 1) setRoomBelow(scroller, Math.max(0, room - unseen))
}

/**
 * A discarded history read must never become an unhandled rejection. The
 * store's read shows its own action-specific error and Retry first and then
 * re-throws a raw TypeError (an internal fault, not a transport error); the
 * viewport discards these promises, so the fault is reported here instead of
 * vanishing.
 */
function logViewportReadRejection(action: FillDirection | 'latest', error: unknown): void {
  logDiagnostic('chatHistoryReadRejected', { action, error: error instanceof Error ? error.name : 'unknown' })
}

/** The reader's hold on the scroll bar, from the press to the release. */
type BarHold = { // not-wire-format
  pointerId: number; pressedY: number; scrolled: boolean
  touchedEnd: boolean; endTop: number | null
}
/** How far the pointer can move up without changing intent: 1 px of mouse can be 20 px of text. */
const RELEASE_SLACK = 2

/** Native scrollbar moves are not delivered to the DOM. Compare the scroll position
 * with the contacted end, in content pixels, allowing for whole-pixel pointer rounding. */
function leftHeldEnd(scroller: HTMLElement, endTop: number): boolean {
  return scroller.clientHeight <= 0 || endTop - scroller.scrollTop > (RELEASE_SLACK + 1) * scroller.scrollHeight / scroller.clientHeight
}

/**
 * Whether the input belongs to a box inside the list that scrolls on its own (a
 * long code block or table). A wide box counts only while it can still move
 * sideways the way `deltaX` turns.
 */
function insideOwnScroller(target: EventTarget | null, scroller: HTMLElement, deltaX = 0): boolean {
  const scrolls = (overflow: string) => overflow === 'auto' || overflow === 'scroll'
  for (let element = target instanceof Element ? target : null; element && element !== scroller; element = element.parentElement) {
    if (element.scrollHeight > element.clientHeight + 1 && scrolls(getComputedStyle(element).overflowY)) return true
    const room = deltaX > 0 ? element.scrollWidth - element.clientWidth - element.scrollLeft : deltaX < 0 ? element.scrollLeft : 0
    if (room >= 1 && scrolls(getComputedStyle(element).overflowX)) return true
  }
  return false
}

/**
 * Reader intent from real input. `downward` is armed by the reader's own
 * downward input (wheel, ArrowDown/PageDown/End/Space, a touch swipe up) and
 * disarmed by upward input: only an armed reader may resume follow-latest by
 * reaching the end of the loaded window. A scroll with no reader input behind
 * it (the list's own placement, a measurement re-anchor, a restore) never
 * counts as the reader returning to the bottom. At the end itself nothing can
 * scroll any more, so there `followAtEnd` asks at once.
 *
 * While the scroll bar is held, the browser and our own corrections take turns
 * in placing the list, and it can touch the end although the reader drags up.
 * So nothing is decided before the release, and then by the mouse (#1772).
 */
function bindReaderIntent(scroller: HTMLElement, enterReading: () => void, upAtTop: () => void, followAtEnd: (heldContact?: boolean) => void, hold: { current: BarHold | null }, downward: { current: boolean }): () => void {
  // Intent to read earlier content means something only when there is earlier
  // content to scroll to: a conversation that fits never leaves the live end,
  // so it must not show Return to latest (final-gate architect item A).
  const enter = () => { if (scroller.scrollHeight > scroller.clientHeight) enterReading() }
  const up = () => { downward.current = false; if (scroller.scrollTop <= 0) upAtTop(); enter() }
  const down = (atOnce = true) => { downward.current = true; if (atOnce) followAtEnd() }
  let touchY: number | null = null
  const wheel = (event: WheelEvent) => {
    if (event.ctrlKey) return
    if (hold.current) hold.current.endTop = null
    if (event.deltaY < 0) up()
    else if (event.deltaY > 0) down(event.deltaY > Math.abs(event.deltaX) && !insideOwnScroller(event.target, scroller, event.deltaX))
  }
  const key = (event: KeyboardEvent) => {
    // Tab moves the focus, also out of a text field: the scroll it causes is no wish to go down.
    if (event.key === 'Tab') downward.current = false
    if (event.defaultPrevented || (event.target instanceof Element && event.target.closest('input, textarea, [contenteditable="true"], [role="combobox"]'))) return
    if (['ArrowUp', 'PageUp', 'Home'].includes(event.key)) up()
    else if (event.key === ' ' && event.shiftKey) downward.current = false
    // Space on a control uses that control: no wish to go down.
    else if (event.key === ' ' && event.target instanceof Element && event.target.closest('a, button, select, summary, [role="button"]')) downward.current = false
    else if (['ArrowDown', 'PageDown', 'End', ' '].includes(event.key)) down(!insideOwnScroller(event.target, scroller))
  }
  const touchStart = (event: TouchEvent) => { touchY = event.touches.length === 1 ? event.touches[0].clientY : null }
  const touchMove = (event: TouchEvent) => {
    const y = event.touches.length === 1 ? event.touches[0].clientY : null
    if (y !== null && touchY !== null && y > touchY) up()
    else if (y !== null && touchY !== null && y < touchY) down(!insideOwnScroller(event.target, scroller))
    touchY = y
  }
  const press = (event: PointerEvent) => {
    if (event.target !== scroller || event.button !== 0) return
    hold.current = { pointerId: event.pointerId, pressedY: event.clientY, scrolled: false, touchedEnd: false, endTop: null }
    // Earlier input down does not count for this drag.
    downward.current = false
  }
  const release = (event: MouseEvent) => {
    const held = hold.current
    if (!held || ('pointerId' in event && event.pointerId !== held.pointerId)) return
    hold.current = null
    if (held.touchedEnd) {
      // Do not fall back to the original press after a departure from the bottom.
      downward.current = false
      if (held.endTop !== null && event.clientY >= held.pressedY - RELEASE_SLACK && !leftHeldEnd(scroller, held.endTop)) followAtEnd(true)
      return
    }
    // A scroll event still to come finds `downward` armed.
    if (event.clientY > held.pressedY + RELEASE_SLACK || (held.scrolled && event.clientY >= held.pressedY - RELEASE_SLACK)) down()
    else downward.current = false
  }
  const letGo = () => { hold.current = null }
  // The page may not hear of a release on the scroll bar: a new press, a key
  // or a wheel turn without a pressed button shows that it is over.
  const missedRelease = (event: Event) => { if (event.type !== 'wheel' || !(event as WheelEvent).buttons) letGo() }
  scroller.addEventListener('wheel', wheel, { passive: true })
  scroller.addEventListener('keydown', key)
  scroller.addEventListener('touchstart', touchStart, { passive: true })
  scroller.addEventListener('touchmove', touchMove, { passive: true })
  // On the window and before all others, so that no handler can hide them.
  for (const type of ['pointerdown', 'keydown', 'wheel']) window.addEventListener(type, missedRelease, { capture: true, passive: true })
  scroller.addEventListener('pointerdown', press)
  window.addEventListener('pointerup', release, true)
  window.addEventListener('pointercancel', letGo, true)
  window.addEventListener('blur', letGo)
  return () => {
    scroller.removeEventListener('wheel', wheel); scroller.removeEventListener('keydown', key)
    scroller.removeEventListener('touchstart', touchStart); scroller.removeEventListener('touchmove', touchMove)
    for (const type of ['pointerdown', 'keydown', 'wheel']) window.removeEventListener(type, missedRelease, true)
    scroller.removeEventListener('pointerdown', press); window.removeEventListener('pointerup', release, true)
    window.removeEventListener('pointercancel', letGo, true); window.removeEventListener('blur', letGo)
    letGo()
  }
}

type AnchorRefs = { // not-wire-format: the viewport's anchor bookkeeping refs
  anchor: RefObject<Anchor | null>; settledTop: RefObject<number | null>; compensating: RefObject<boolean>; priorFocus: RefObject<Element | null>
}
type ViewportState = { // not-wire-format: the latest rendered inputs, read by async fill/settle work
  sid: string | null; history: ReturnType<typeof emptyHistoryState>; messages: ChatMessage[]; verbose: boolean; anchorOffset?: (position: string) => number | undefined
  /** #1449 FE-1: the conversation (session or group) the viewport reads and pages. */
  source: ConversationSource | null
}
type FillEnv = { // not-wire-format
  scroller: HTMLElement; current: RefObject<ViewportState>; fills: RefObject<Record<FillDirection, FillOwner | null>>
  heights: RefObject<Map<string, number>>; samples: RefObject<HistoryRowMeasurements>; opening: RefObject<boolean>
  evaluateFill: RefObject<(direction: FillDirection) => void>; measure: () => void
}

/** Hold the first row really inside the viewport as the reader's anchor. */
function captureAnchor(scroller: HTMLElement, rows: HTMLElement[], offset: (element: Element) => number, refs: AnchorRefs, source: ConversationSource | null): void {
  // Nothing below changes layout before the last read, so each element is
  // measured once instead of once per check (a plain list draws every row).
  const rects = new Map<Element, DOMRect>()
  const rect = (element: Element) => {
    let value = rects.get(element)
    if (!value) { value = element.getBoundingClientRect(); rects.set(element, value) }
    return value
  }
  const top = rect(scroller).top
  const mounted = rows.filter(row => rect(row).height > 0)
  // Only a row actually inside the viewport can anchor the reader. Right
  // after a jump the virtualizer may still show rows far below it.
  const visible = mounted.filter(row => rect(row).bottom > top && rect(row).top < top + scroller.clientHeight)
  const within = (element: Element, band: number) => rect(element).bottom > top && rect(element).top < top + band
  // S11: a re-anchor after our own correction keeps the held source part
  // while it is still in view, instead of whatever row a not yet re-laid-out
  // list shows first.
  const heldPart = refs.anchor.current?.part ? partMarker(scroller, refs.anchor.current.part.position, refs.anchor.current.part.element) : undefined
  const kept = heldPart && within(heldPart, scroller.clientHeight) ? heldPart : undefined
  // The same for a held line of a live reply: a shorter picture above it
  // brings earlier text into view that the reader is not reading.
  const keptLine = refs.anchor.current?.lines?.find(line => line.element.isConnected && within(line.element, scroller.clientHeight))?.element
  const keptRow = (kept ?? keptLine)?.closest<HTMLElement>('[data-history-anchor]') ?? undefined
  const first = keptRow ?? visible[0]
  if (!first) return
  const alternatives = [...visible, ...mounted.filter(row => rect(row).bottom <= top).reverse()]
  refs.settledTop.current = scroller.scrollTop
  // Inside a row that combines several sources, the reader's point is the
  // topmost visible source part, not the row's own (first) position.
  const part = kept ?? partMarkers(first).find(item => within(item, scroller.clientHeight))
  const blocks = liveTextBlocks(first)
  const from = keptLine ? blocks.indexOf(keptLine) : blocks.findIndex(block => within(block, scroller.clientHeight) && rect(block).bottom - top >= READABLE_LINE)
  const lines = from < 0 ? [] : blocks.slice(from).filter(block => within(block, scroller.clientHeight)).map(element => ({ element, offset: offset(element) }))
  refs.anchor.current = { position: first.dataset.historyAnchor!, offset: offset(first), ...(part ? { part: { position: part.dataset.historyPart!, offset: offset(part), element: part } } : {}),
    ...(lines.length ? { lines } : {}),
    alternatives: alternatives.map(row => ({ position: row.dataset.historyAnchor!, screenTop: rect(row).top - top })) }
  const protectedPositions = new Set(visible.filter(row => rect(row).top < top + 2 * scroller.clientHeight).flatMap(row => {
    const parts = partMarkers(row)
    if (parts.length) return parts.filter(item => within(item, 2 * scroller.clientHeight)).map(item => item.dataset.historyPart!)
    return row.dataset.historyPosition ? [row.dataset.historyPosition] : []
  }))
  const focusedPart = document.activeElement?.closest<HTMLElement>('[data-history-part]')
  const focused = focusedPart?.dataset.historyPart ? undefined : document.activeElement?.closest<HTMLElement>('[data-history-position]')
  if (focusedPart?.dataset.historyPart) protectedPositions.add(focusedPart.dataset.historyPart)
  if (focused?.dataset.historyPosition) protectedPositions.add(focused.dataset.historyPosition)
  source?.protectPositions(protectedPositions)
  refs.priorFocus.current = scroller.contains(document.activeElement) ? document.activeElement : null
}

// A correction's own scroll can synchronously re-render the list, whose
// layout pass would correct again from the not-yet-advanced anchor and apply
// the same delta twice. The outer correction settles it instead.
const correcting = new WeakSet<HTMLElement>()

// Per conversation, the row a reader left at. In memory only, used once.
const leftPlaces = new Map<string, { top: number; anchor: Anchor }>()
const LEFT_PLACES = 20

/** Remember the row the reader leaves at; a conversation left at its end keeps none. */
function rememberPlace(sid: string, refs: AnchorRefs, reading: boolean): void {
  leftPlaces.delete(sid)
  const held = refs.anchor.current
  const top = refs.settledTop.current
  if (!reading || !held || top === null) return
  leftPlaces.set(sid, { top, anchor: { ...held, lines: undefined, part: held.part && { ...held.part, element: undefined } } })
  if (leftPlaces.size > LEFT_PLACES) leftPlaces.delete(leftPlaces.keys().next().value!)
}

/**
 * A list that starts in the middle of a conversation holds the row the reader
 * left at (#1772). It is new and only estimates the rows above, so the old
 * scrollTop alone would show another row.
 */
function holdLeftPlace(scroller: HTMLElement, sid: string, refs: AnchorRefs): void {
  const left = leftPlaces.get(sid)
  leftPlaces.delete(sid)
  if (!left) return
  scroller.scrollTop = left.top
  // A shorter list ends the scroll earlier; the correction makes up for it.
  const moved = scroller.scrollTop - left.top
  const { anchor } = left
  refs.anchor.current = { ...anchor, offset: anchor.offset + moved, part: anchor.part && { ...anchor.part, offset: anchor.part.offset + moved } }
  refs.settledTop.current = scroller.scrollTop
}

// Names for the router, never the same twice, also not after a reload: it keeps
// the names it noted in the browser's session storage.
const namedSince = Date.now().toString(36)
let names = 0
const newListName = () => `conversation-${namedSince}-${++names}`

/** Signed compensation: put the held anchor back where the reader saw it. */
function correctAnchor(scroller: HTMLElement, rows: () => HTMLElement[], offset: (element: Element) => number, refs: AnchorRefs,
  anchorOffset: ((position: string) => number | undefined) | undefined, capture: () => void, live: boolean, partRow?: (position: string) => string | undefined): void {
  const held = refs.anchor.current
  if (correcting.has(scroller)) return
  // A genuine reader move dropped the old anchor; adopt the first row that
  // is now really visible as soon as the virtualizer has drawn one.
  if (!held) { capture(); return }
  // Content shrinking at the scroll end makes the browser clamp scrollTop.
  // That is not reader movement: count it as not yet applied, so the anchor
  // is restored as soon as the content allows (and a shrink above the reader
  // that the clamp already compensated is not corrected a second time).
  if (refs.settledTop.current !== null) {
    const moved = scroller.scrollTop - refs.settledTop.current
    if (moved < 0 && scroller.scrollTop >= scroller.scrollHeight - scroller.clientHeight - 1) {
      moveHeld(held, moved)
      refs.settledTop.current = scroller.scrollTop
    } else if (Math.abs(moved) > scroller.clientHeight) {
      // The reader jumped and the scroll event is still to come. The old row is
      // out of view: height changes around it would move the reader, so hold
      // the row that is visible now, as the scroll event would (#1772).
      refs.anchor.current = null
      capture()
      return
    }
  }
  const observedTop = scroller.scrollTop
  // Listing every drawn row is only needed when the held part is not drawn
  // (a plain list draws hundreds of rows).
  let drawn: HTMLElement[] | undefined
  const mounted = () => drawn ??= rows()
  let delta = 0
  let estimatedOnly = false
  // S11: a held source part is found wherever it is drawn now, also after a
  // fold re-keyed or re-slotted the row around it.
  const part = held.part ? partMarker(scroller, held.part.position, held.part.element) : undefined
  if (part && held.part) held.part.element = part
  // A live reply is held at the line being read, not at its top: a tool above
  // that line can change its height at any time.
  const line = held.lines?.find(item => item.element.isConnected)
  const point = line?.element ?? part
  const place = line ?? held.part
  let row = point?.closest<HTMLElement>('[data-history-anchor]') ?? mounted().find(item => item.dataset.historyAnchor === held.position)
  if (point && place) {
    delta = offset(point) - place.offset
    const missing = -(scroller.scrollTop + delta)
    if (line && missing >= 1) {
      setReadingRoom(scroller, readingRoom(scroller) + missing)
      delta = offset(point) - place.offset
    }
    if (row) held.position = row.dataset.historyAnchor!
    held.offset = row ? offset(row) - delta : held.offset
  }
  else if (row) delta = offset(row) - held.offset
  else {
    // A prepend can move the retained anchor outside the mounted range before
    // this layout effect. Use the real virtualizer's current measured/estimated
    // item offset, not total scrollHeight or a guessed source rank.
    // A held source part outside the mounted range is estimated from the row
    // that draws it now plus its captured offset inside that row.
    const owner = held.part ? partRow?.(held.part.position) : undefined
    if (owner !== undefined) held.position = owner
    const estimated = anchorOffset?.(held.position)
    if (estimated !== undefined && Number.isFinite(estimated)) { delta = estimated - held.offset; estimatedOnly = true }
    else {
      const fallback = held.alternatives.find(item => mounted().some(element => element.dataset.historyAnchor === item.position))
      row = fallback ? mounted().find(item => item.dataset.historyAnchor === fallback.position) : undefined
      if (row && fallback) delta = row.getBoundingClientRect().top - scroller.getBoundingClientRect().top - fallback.screenTop
    }
  }
  // Only a position the held anchor was actually measured at is accounted
  // for; an estimate-only pass that applies nothing must not claim a reader's
  // own scroll as ours (its scroll event then re-anchors the reader).
  if (!estimatedOnly || delta !== 0) refs.settledTop.current = observedTop
  const exact = row !== undefined && row.dataset.historyAnchor === held.position
  let residual = delta
  // Only a reply being written changes under the reader by itself. Room once
  // given stays right while that reply is finished.
  if (!estimatedOnly && Number.isFinite(delta) && (live || roomBelow(scroller) > 0)) reachWithRoomBelow(scroller, scroller.scrollTop + delta)
  if (Number.isFinite(delta) && delta !== 0) {
    refs.compensating.current = true
    const before = scroller.scrollTop
    const top = before + delta
    correcting.add(scroller)
    try {
      if (typeof scroller.scrollTo === 'function') scroller.scrollTo({ top, behavior: 'instant' })
      else scroller.scrollTop = top
    } finally { correcting.delete(scroller) }
    // Consume only what the browser actually applied, so the next layout
    // pass neither applies this delta twice nor forgets the part a scroll
    // edge clamp or device-pixel snapping held back.
    const applied = scroller.scrollTop - before
    moveHeld(held, applied)
    residual = delta - applied
    refs.settledTop.current = scroller.scrollTop
    queueMicrotask(() => { refs.compensating.current = false })
    // The scroll can re-lay out the list synchronously (a virtual range
    // re-render with new estimates above). A held part that is not where it
    // belongs yet is corrected by the next layout pass, never re-anchored here.
    if (point?.isConnected && place) residual = offset(point) - place.offset
  }
  // Only a lost focus is caught here: another owner may already have placed it.
  if (refs.priorFocus.current && !refs.priorFocus.current.isConnected && (document.activeElement ?? document.body) === document.body) scroller.focus({ preventScroll: true })
  // Re-anchor only once the held row sits where it belongs. Re-capturing the
  // first visible row at an estimated or clamped position would turn that
  // error into permanent drift.
  // At the top edge a negative remainder can never be applied (content
  // above shrank while the reader sits at scrollTop 0): accept the position
  // rather than letting that stale remainder distort the next correction.
  const unreachable = residual < 0 && scroller.scrollTop <= 0
  if (!estimatedOnly && (!exact || !Number.isFinite(residual) || Math.abs(residual) < 1 || unreachable)) capture()
}

// Attributes outside the rows that can change every row's layout (text or
// added and removed nodes beside a row cannot change that row's own height).
const LAYOUT_ATTRIBUTES = new Set(['style', 'class', 'hidden', 'open'])
type DrawnRow = { height?: number; tools?: { key: string; height: number }[] } // not-wire-format

/**
 * Layout heights of drawn rows and their tool rows, kept until something could
 * have changed them. A plain list draws every loaded row, and reading the
 * computed style of hundreds of unchanged rows again on every commit and
 * layout callback dominated reading a long conversation (#1452 F1). A row is
 * read again after any DOM change inside it. Every row is read again after a
 * width change, a layout event (resize, load, font, ResizeObserver), a layout
 * attribute change outside the rows, or when no MutationObserver can prove
 * the DOM unchanged.
 */
class DrawnRowHeights {
  private rows = new WeakMap<HTMLElement, DrawnRow>()
  private pending: MutationRecord[] = []
  private watcher: MutationObserver | null = null
  private scroller: HTMLElement | null = null
  private width = Number.NaN

  invalidate(): void { this.rows = new WeakMap() }

  disconnect(): void {
    this.watcher?.disconnect()
    this.watcher = null; this.scroller = null; this.pending = []; this.width = Number.NaN
    this.invalidate()
  }

  /** Forget what the DOM changes since the last sample may have changed. */
  sync(scroller: HTMLElement, width: number): void {
    if (scroller !== this.scroller) {
      this.disconnect()
      this.scroller = scroller
      if (typeof MutationObserver !== 'undefined') {
        this.watcher = new MutationObserver(records => { this.pending.push(...records) })
        this.watcher.observe(scroller, { subtree: true, childList: true, characterData: true, attributes: true })
      }
    }
    if (!this.watcher || width !== this.width) { this.width = width; this.invalidate() }
    const records = this.pending.splice(0).concat(this.watcher?.takeRecords() ?? [])
    for (const record of records) {
      const node = record.target instanceof Element ? record.target : record.target.parentElement
      const row = node?.closest<HTMLElement>('[data-history-anchor]')
      if (row) this.rows.delete(row)
      else if (record.type === 'attributes' && LAYOUT_ATTRIBUTES.has(record.attributeName ?? '')) { this.invalidate(); return }
    }
  }

  private entry(row: HTMLElement): DrawnRow {
    let value = this.rows.get(row)
    if (!value) { value = {}; this.rows.set(row, value) }
    return value
  }

  height(row: HTMLElement): number {
    const value = this.entry(row)
    return value.height ??= historyLayoutHeight(row)
  }

  tools(row: HTMLElement): { key: string; height: number }[] {
    const value = this.entry(row)
    return value.tools ??= [...row.querySelectorAll<HTMLElement>('[data-history-tool-row]')].map(node => ({ key: node.dataset.historyToolRow!, height: historyLayoutHeight(node) })).filter(tool => Number.isFinite(tool.height) && tool.height > 0)
  }
}

/** Sample drawn-row heights (D5 running average). Returns true on a width change. */
function sampleHistoryRows(scroller: HTMLElement, rows: HTMLElement[], messages: ChatMessage[], verbose: boolean,
  samples: HistoryRowMeasurements, heights: Map<string, number>, priorWidth: RefObject<number>, drawn: DrawnRowHeights): boolean {
  const stablePositions = new Set(messages.filter(message => message.historyPosition && !message.isStreaming && message.status !== 'streaming').map(message => message.historyPosition!))
  for (const position of heights.keys()) if (!stablePositions.has(position)) heights.delete(position)
  const width = scroller.getBoundingClientRect().width
  const widthChanged = !!priorWidth.current && Math.abs(width - priorWidth.current) > 1
  if (widthChanged) { samples.reset(); heights.clear() }
  priorWidth.current = width
  drawn.sync(scroller, width)
  const byPosition = new Map<string, ChatMessage>()
  for (const message of messages) if (message.historyPosition && !byPosition.has(message.historyPosition)) byPosition.set(message.historyPosition, message)
  for (const element of rows) {
    const position = element.dataset.historyPosition
    if (!position) continue // Live DOM anchors are not public page selectors or history samples.
    const message = byPosition.get(position)
    if (!message || message.isStreaming || message.status === 'streaming' || element.hidden || element.getAttribute('aria-hidden') === 'true') {
      stablePositions.delete(position); heights.delete(position); continue
    }
    // Sample the transform-independent layout size the virtualizer itself
    // measures. A translated row's DOMRect height shifts by float rounding
    // with its offset (685.234375 vs 685.23388671875 near 10,000px), so an
    // unchanged row changed A -> virtualizer.measure() -> new translateY ->
    // new A, until React's update-depth limit (#185) unmounted the list.
    const height = drawn.height(element)
    if (!Number.isFinite(height) || height < 0) { stablePositions.delete(position); heights.delete(position); continue }
    heights.set(position, height)
    if (height === 0) { stablePositions.delete(position); continue }
    // One complete tool row includes its expanded body, not only a toggle.
    const tools = drawn.tools(element)
    const toolHeight = tools.reduce((sum, tool) => sum + tool.height, 0)
    const overhead = !message.content && tools.length ? Math.max(0, height - toolHeight) / tools.length : 0
    for (const tool of tools) samples.observe(`${position}:tool:${tool.key}`, tool.height + overhead)
    if (message.content) samples.observe(`${position}:text`, height - toolHeight)
    else if (tools.length === 0 && drawnHistoryRows(message, verbose) > 0) samples.observe(position, height)
  }
  samples.retainPositions(stablePositions)
  return widthChanged
}

/** One direction's fill owner (D5): fetch contiguous pages until the goal is covered. */
async function runHistoryFill(env: FillEnv, direction: FillDirection, initial: boolean): Promise<void> {
  const { scroller, current, fills, heights, samples, opening, evaluateFill, measure } = env
  const sessionId = current.current.sid
  const source = current.current.source
  if (!sessionId || !source || fills.current[direction] || document.hidden || scroller.clientHeight <= 0) return
  const generation = current.current.history.viewGeneration
  const starting = new Set(current.current.history.readerPositions)
  const owner: FillOwner = { frame: null, finishLayout: null }
  fills.current[direction] = owner
  let committed = false
  try {
    for (;;) {
      const kept = source.read()
      if (fills.current[direction] !== owner || current.current.sid !== sessionId || document.hidden || scroller.clientHeight <= 0 || !kept || kept.catchingUp || kept.history.viewGeneration !== generation || kept.history.requests.refresh.status !== 'idle' || kept.history.requests[direction].status === 'error') break
      const selected = current.current.messages.filter(message => message.historyPosition && (!starting.has(message.historyPosition) || initial))
      const added = selected.reduce((sum, message) => sum + (heights.current.get(message.historyPosition!) ?? drawnHistoryRows(message, current.current.verbose) * samples.current.average), 0)
      const remaining = Math.max(0, (initial ? HISTORY_OPENING_SCREENS : 2) * scroller.clientHeight - added)
      if (remaining <= 0) break
      const before = direction === 'older' ? kept.history.olderBoundary : kept.history.newerBoundary
      const previousPositions = new Set(kept.history.readerPositions)
      const size = historyPageSizing(scroller.clientHeight, samples.current.average)
      size.limit = Math.min(100, Math.max(20, Math.ceil(remaining / samples.current.average)))
      size.min_rows = Math.min(size.limit, size.min_rows)
      await (direction === 'older' ? source.loadOlder(size) : source.loadNewer(size))
      if (fills.current[direction] !== owner || document.hidden) break
      // External-store commits must reach layout before newly drawn heights
      // can decide whether this same fill owner needs a contiguous top-up.
      await new Promise<void>(resolve => {
        owner.finishLayout = resolve
        owner.frame = requestAnimationFrame(() => { owner.frame = null; owner.finishLayout = null; resolve() })
      })
      if (fills.current[direction] !== owner || current.current.sid !== sessionId || document.hidden) break
      const after = source.read()
      if (!after || after.history.viewGeneration !== generation || after.history.requests[direction].status !== 'idle' || before === (direction === 'older' ? after.history.olderBoundary : after.history.newerBoundary)) break
      committed = true
      measure()
      const newRows = current.current.messages.filter(message => message.historyPosition && !previousPositions.has(message.historyPosition))
      if (!newRows.some(message => (heights.current.get(message.historyPosition!) ?? drawnHistoryRows(message, current.current.verbose) * samples.current.average) > 0) || previousPositions.size === 500) break
    }
  } finally {
    if (fills.current[direction] === owner) {
      fills.current[direction] = null
      if (initial) opening.current = false
      // New content moved the geometry: ask the OTHER direction again, once,
      // in case the reader reached its edge meanwhile. Only after a real
      // commit, so two edges that both cannot load never ping-pong.
      if (committed) requestAnimationFrame(() => { if (current.current.sid === sessionId) evaluateFill.current(direction === 'older' ? 'newer' : 'older') })
    }
  }
}

/**
 * Re-settle on every layout-changing event of the conversation area. Without
 * ResizeObserver, DOM mutations stand in for size changes and call `mutated`.
 */
function observeHistoryLayout(scroller: HTMLElement, rows: () => HTMLElement[], settle: () => void, mutated: () => void = settle): () => void {
  scroller.addEventListener('load', settle, true); scroller.addEventListener('error', settle, true)
  window.addEventListener('resize', settle); document.fonts?.addEventListener('loadingdone', settle)
  let observer: ResizeObserver | MutationObserver | undefined
  if (typeof ResizeObserver !== 'undefined') {
    const resize = new ResizeObserver(settle)
    resize.observe(scroller)
    for (const row of rows()) resize.observe(row)
    const content = scroller.querySelector('[data-history-content]')
    if (content) resize.observe(content)
    observer = resize
  } else if (typeof MutationObserver !== 'undefined') {
    const mutations = new MutationObserver(mutated)
    mutations.observe(scroller, { subtree: true, childList: true, attributes: true, attributeFilter: ['style', 'class', 'hidden', 'open'] })
    observer = mutations
  }
  return () => {
    observer?.disconnect(); scroller.removeEventListener('load', settle, true); scroller.removeEventListener('error', settle, true)
    window.removeEventListener('resize', settle); document.fonts?.removeEventListener('loadingdone', settle)
  }
}

/** Release both directions' fill owners: cancel a pending frame and resolve a waiting layout. */
function cancelHistoryFills(fills: RefObject<Record<FillDirection, FillOwner | null>>): void {
  for (const direction of ['older', 'newer'] as const) {
    const owner = fills.current[direction]
    fills.current[direction] = null
    if (owner?.frame !== null && owner?.frame !== undefined) cancelAnimationFrame(owner.frame)
    owner?.finishLayout?.()
    if (owner) { owner.frame = null; owner.finishLayout = null }
  }
}

/** One signed compensation/fill owner for virtual and plain layouts. */
export function useHistoryViewport(scrollRef: RefObject<HTMLDivElement | null>, messages: ChatMessage[], anchorOffset?: (position: string) => number | undefined) {
  // #1449 FE-1: the normal chat's session or the group on screen.
  const source = useConversationSource()
  const sid = source.key
  const history = source.history
  const catchingUp = source.catchingUp
  const verbose = useChatPreferencesStore((s) => showsDetailRow(s.detailLevel, 'L6.result'))
  const samples = useRef(new HistoryRowMeasurements())
  const heights = useRef(new Map<string, number>())
  const drawn = useRef(new DrawnRowHeights())
  const anchor = useRef<Anchor | null>(null)
  const priorFocus = useRef<Element | null>(null)
  const priorWidth = useRef(0)
  const lastTop = useRef(0)
  const hold = useRef<BarHold | null>(null)
  // Armed by the reader's own downward input; see bindReaderIntent.
  const downward = useRef(false)
  const compensating = useRef(false)
  // scrollTop the anchor bookkeeping last accounted for (capture or correction).
  const settledTop = useRef<number | null>(null)
  // Last scrollTop an application-owned placement produced (latest pin,
  // virtualizer adjustment). Such movement never ends follow-latest.
  const ownedTop = useRef<number | null>(null)
  // Whether this list already has a position: it was scrolled, or its page was rendered.
  const arrived = useRef(false)
  const opening = useRef(true)
  // Armed when the reader LEAVES follow-latest (the view mode changes from
  // latest to historical) and cleared when follow-latest resumes. Only a
  // reader who left follow-latest can come back to it by reaching the end of
  // the loaded window: a reader who was placed into history reading without
  // ever following the latest has no end to return to.
  const leftFollowLatest = useRef(false)
  const anchorRefs = useMemo<AnchorRefs>(() => ({ anchor, settledTop, compensating, priorFocus }), [])
  // D5: one fill owner per view AND per direction. A single shared owner let
  // an in-flight older fill refuse the newer fill of a reader who jumped to the
  // newer edge, and nothing asked again once the older fill settled (T16 B12).
  const fills = useRef<Record<FillDirection, FillOwner | null>>({ older: null, newer: null })
  // Re-evaluates one direction's pixel trigger; assigned below, after requestFill.
  const evaluateFill = useRef<(direction: FillDirection) => void>(() => {})
  const [prefix, setPrefix] = useState(0)
  const [widthGeneration, bumpWidthGeneration] = useState(0)
  const current = useRef<ViewportState>({ sid, history, messages, verbose, anchorOffset, source })
  useLayoutEffect(() => {
    const previousMode = current.current.history.viewMode
    if (previousMode !== history.viewMode) {
      if (history.viewMode === 'latest') leftFollowLatest.current = false
      else if (previousMode === 'latest') leftFollowLatest.current = true
    }
    current.current = { sid, history, messages, verbose, anchorOffset, source }
  })
  const rows = useCallback(() => [...(scrollRef.current?.querySelectorAll<HTMLElement>('[data-history-anchor]') ?? [])], [scrollRef])
  const offset = useCallback((element: Element) => {
    const scroller = scrollRef.current!
    return element.getBoundingClientRect().top - scroller.getBoundingClientRect().top + scroller.scrollTop
  }, [scrollRef])
  const capture = useCallback(() => {
    const scroller = scrollRef.current
    if (scroller) captureAnchor(scroller, rows(), offset, anchorRefs, current.current.source)
  }, [anchorRefs, offset, rows, scrollRef])
  const correct = useCallback(() => {
    const scroller = scrollRef.current
    if (!scroller) return
    if (current.current.history.viewMode !== 'historical') { setReadingRoom(scroller, 0); setRoomBelow(scroller, 0); return }
    // Room the reader has scrolled past goes away unseen: the correction below
    // takes the same distance off the scroll position.
    if (!anchor.current) dropPassedReadingRoom(scroller)
    else if (scroller.scrollTop >= readingRoom(scroller)) setReadingRoom(scroller, 0)
    trimRoomBelow(scroller)
    const live = !!current.current.messages.at(-1)?.isStreaming
    correctAnchor(scroller, rows, offset, anchorRefs, current.current.anchorOffset, capture, live, position => {
      const row = current.current.messages.find(message => message.historyPosition === position || message.historyParts?.some(part => part.position === position))
      return row ? row.historyPosition ?? `live:${row.id}` : undefined
    })
  }, [anchorRefs, capture, offset, rows, scrollRef])
  const measure = useCallback(() => {
    const scroller = scrollRef.current
    const state = current.current
    if (!scroller || !state.sid) return
    if (sampleHistoryRows(scroller, rows(), state.messages, state.verbose, samples.current, heights.current, priorWidth, drawn.current)) bumpWidthGeneration(value => value + 1)
    const content = scroller.querySelector('[data-history-content]')
    setPrefix(content ? offset(content) : 0)
    state.source?.recordGeometry(scroller.clientHeight, samples.current.average)
  }, [offset, rows, scrollRef])

  const requestFill = useCallback(async (direction: FillDirection, initial = false) => {
    const scroller = scrollRef.current
    if (scroller) await runHistoryFill({ scroller, current, fills, heights, samples, opening, evaluateFill, measure }, direction, initial)
  }, [measure, scrollRef])

  /**
   * Every discarded fill goes through here: the promise is caught and the
   * rejection is reported, so a read that fails after showing its error and
   * Retry never leaves an unhandled rejection behind (D8: an action ends in a
   * visible recoverable error, never a stranded loading state).
   */
  const fill = useCallback((direction: FillDirection, initial = false) => {
    void requestFill(direction, initial).catch(error => logViewportReadRejection(direction, error))
  }, [requestFill])

  const cancelFill = useCallback(() => cancelHistoryFills(fills), [])
  useLayoutEffect(() => {
    evaluateFill.current = (direction) => {
      const scroller = scrollRef.current
      const state = current.current
      if (!scroller || !state.sid || state.history.requests.refresh.status !== 'idle') return
      if (direction === 'older') {
        if (historyPixelTrigger(scroller.scrollTop, scroller.clientHeight, !document.hidden)) fill('older', opening.current)
      } else if (state.history.hasLater && historyPixelTrigger(scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight, scroller.clientHeight, !document.hidden)) fill('newer')
    }
  }, [fill, scrollRef])
  // Re-enter follow-latest exactly as the Return-to-latest control does:
  // a fresh latest READ. It LOADS the true latest page, so it never
  // silently claims a window whose end is not the live end (a window with
  // newer pages beyond it is corrected by that same read).
  const returnToLatest = useCallback((scroller: HTMLElement) => {
    downward.current = false
    // Its status line makes the list taller, so the same wheel turn scrolls on.
    if (current.current.source?.read()?.history.requests.latest.status === 'loading') return
    const size = historyPageSizing(scroller.clientHeight, samples.current.average, HISTORY_OPENING_SCREENS)
    void current.current.source?.returnToLatest(size).catch(error => logViewportReadRejection('latest', error))
  }, [])
  /** Downward input at the end, including a released thumb whose contacted end has moved. */
  const followAtEnd = useCallback((heldContact = false) => {
    const scroller = scrollRef.current
    // As it is now, not as last drawn: one wheel turn sends many events. A
    // running or failed read is not asked for again; that is Retry's part.
    const history = current.current.source?.read()?.history
    if (!scroller || hold.current || !leftFollowLatest.current || history?.viewMode !== 'historical' || history.requests.latest.status !== 'idle') return
    const { scrollHeight, scrollTop, clientHeight } = scroller
    if (scrollHeight > clientHeight && (heldContact || scrollHeight - scrollTop - clientHeight <= 1)) returnToLatest(scroller)
  }, [returnToLatest, scrollRef])
  const onScroll = useCallback(() => {
    const scroller = scrollRef.current
    const state = current.current
    if (!scroller || !state.sid || compensating.current) return
    // Leaving follow-latest is decided by actual displacement away from the
    // live end (scrollbar, Find, momentum, keys, wheel, programmatic), unless
    // the application placed the viewport itself. Content growth leaves
    // scrollTop unchanged and fires no scroll, so it never ends following.
    const owned = ownedTop.current !== null && Math.abs(scroller.scrollTop - ownedTop.current) < 1
    // The same at-bottom threshold the viewport already uses: one pixel of
    // slack, so a reader who reaches the real end counts as at the end. The
    // overflow test is the one reader intent already uses (316e7f309): a
    // conversation that does not overflow has no bottom to return from.
    const distanceToEnd = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight
    const awayFromEnd = distanceToEnd > 1
    const overflowing = scroller.scrollHeight > scroller.clientHeight
    // Our own correction's scroll event arrives a frame later, when a row
    // measurement may already have moved the content again: keep holding the
    // same anchor then. Any other position is genuine reader movement.
    const own = settledTop.current !== null && Math.abs(scroller.scrollTop - settledTop.current) < 0.5
    const held = hold.current
    if (held && !own && !owned) {
      held.scrolled = true
      if (overflowing && !awayFromEnd && scroller.scrollTop > lastTop.current) {
        held.touchedEnd = true
        held.endTop = scroller.scrollTop
      } else if (awayFromEnd && held.endTop !== null && leftHeldEnd(scroller, held.endTop)) held.endTop = null
    }
    if (state.history.viewMode === 'latest' && !owned && awayFromEnd && (scroller.scrollTop < lastTop.current - 1 || hold.current)) {
      state.source?.enterReading()
    } else if (state.history.viewMode === 'historical' && leftFollowLatest.current && overflowing && !awayFromEnd && !own && !owned
      && downward.current && !hold.current && scroller.scrollTop > lastTop.current + 1) {
      // The reader scrolled back to the END of the loaded window by hand --
      // with their own input (downward wheel/keys/swipe or a scrollbar drag
      // that is over). An application-owned or input-less scroll that lands at
      // the end is not the reader returning, and never triggers this read.
      // Passive page, live and reconnect updates never reach this branch: they
      // do not move the reader downward, and our own anchor correction is
      // excluded.
      returnToLatest(scroller)
    }
    arrived.current = true
    if (!own) { dropPassedReadingRoom(scroller); trimRoomBelow(scroller) }
    lastTop.current = scroller.scrollTop
    if (own && state.history.viewMode === 'historical') correct()
    else {
      // Reader movement replaces the anchor. If no row is drawn at the new
      // position yet, hold none rather than keep correcting toward the old one.
      anchor.current = null
      capture()
    }
    if (state.history.requests.refresh.status !== 'idle') return
    // D5 Dtop: distance from the viewport top to the earliest loaded content
    // boundary INCLUDING the prefix controls above the first row, i.e. scrollTop.
    if (historyPixelTrigger(scroller.scrollTop, scroller.clientHeight, !document.hidden)) fill('older', opening.current)
    else if (historyPixelTrigger(distanceToEnd, scroller.clientHeight, !document.hidden) && state.history.hasLater) fill('newer')
  }, [capture, correct, fill, returnToLatest, scrollRef])
  // The source of THIS opened conversation, for the reset's cleanup below.
  const sourceRef = useRef(source)
  sourceRef.current = source
  // Before the reset below: its cleanup drops the anchor this one keeps.
  useLayoutEffect(() => {
    arrived.current = false
    return () => { if (sid) rememberPlace(sid, anchorRefs, current.current.history.viewMode === 'historical') }
  }, [sid, anchorRefs])
  useLayoutEffect(() => {
    samples.current.reset(); heights.current.clear(); drawn.current.disconnect(); anchor.current = null; settledTop.current = null; ownedTop.current = null; opening.current = true
    priorFocus.current = null; priorWidth.current = 0; lastTop.current = 0; leftFollowLatest.current = false; downward.current = false; setPrefix(0)
    if (scrollRef.current) { setReadingRoom(scrollRef.current, 0); setRoomBelow(scrollRef.current, 0) }
    const opened = sourceRef.current
    return () => {
      cancelFill(); samples.current.reset(); heights.current.clear(); drawn.current.disconnect(); anchor.current = null; priorFocus.current = null
      current.current = { sid: null, history: emptyHistoryState(), messages: [], verbose, anchorOffset: undefined, source: null }
      if (sid) { opened.forgetGeometry(); opened.releaseProtection() }
    }
  }, [sid, verbose, cancelFill, scrollRef])
  useLayoutEffect(() => {
    const scroller = scrollRef.current
    if (!scroller || !sid) return
    const opened = sourceRef.current
    // A list that cannot scroll further up sends no scroll event, so the reader
    // who asks for the start is only seen here.
    const upAtTop = () => {
      if (!readingRoom(scroller)) return
      setReadingRoom(scroller, 0)
      anchor.current = null
      capture()
    }
    return bindReaderIntent(scroller, () => opened.enterReading(), upAtTop, followAtEnd, hold, downward)
  }, [sid, scrollRef, capture, followAtEnd])
  useLayoutEffect(() => {
    const visibility = () => {
      if (document.hidden) cancelFill()
      else { drawn.current.invalidate(); measure(); if (opening.current && current.current.history.viewMode === 'latest' && samples.current.count > 0) fill('older', true) }
    }
    document.addEventListener('visibilitychange', visibility)
    return () => document.removeEventListener('visibilitychange', visibility)
  }, [cancelFill, fill, measure])
  useLayoutEffect(() => {
    cancelFill()
    if (current.current.history.viewMode === 'latest') opening.current = true
  }, [history.viewGeneration, cancelFill])
  useLayoutEffect(() => {
    correct(); measure()
    const scroller = scrollRef.current
    if (scroller && history.historyLoaded && history.viewMode === 'latest' && !catchingUp) {
      scroller.scrollTop = scroller.scrollHeight
      ownedTop.current = scroller.scrollTop
      lastTop.current = scroller.scrollTop
      capture()
      // A layoutless/plain fallback stays manually reachable rather than
      // fetching invisible content on a guessed height.
      if (opening.current && samples.current.count > 0) fill('older', true)
    }
  })
  useLayoutEffect(() => {
    const scroller = scrollRef.current
    if (!scroller) return
    const settle = () => { correct(); measure() }
    return observeHistoryLayout(scroller, rows, () => { drawn.current.invalidate(); settle() }, settle)
  }, [messages, correct, measure, rows, scrollRef])
  // This hook is the one coordinator of the list's position (D8; D9: returning
  // opens the newest page). TanStack Router (main.tsx scrollRestoration) would
  // write back a scrollTop too, also when only the address of a page that stays
  // changes (a side panel adds one), and that number can be outdated. The router
  // finds an element by the name it noted before the change, so the list takes
  // a new name at every change, after the router's own note in the same emit.
  const router = useRouter({ warn: false })
  useLayoutEffect(() => {
    // No router (routerless render) or a partial router stand-in: nothing restores scroll.
    if (typeof router?.subscribe !== 'function') return
    const rename = () => { scrollRef.current?.setAttribute('data-scroll-restoration-id', newListName()) }
    rename()
    const stopRenaming = router.subscribe('onBeforeLoad', rename)
    const stopPlacing = router.subscribe('onRendered', () => {
      const scroller = scrollRef.current
      const { sid: shown, history: { viewMode } } = current.current
      const first = !arrived.current
      if (!scroller || !shown) return
      arrived.current = true
      if (viewMode === 'historical') {
        if (first) holdLeftPlace(scroller, shown, anchorRefs)
        correct()
        return
      }
      scroller.scrollTop = scroller.scrollHeight
      ownedTop.current = scroller.scrollTop
      lastTop.current = scroller.scrollTop
    })
    return () => { stopRenaming(); stopPlacing() }
  }, [router, correct, scrollRef, anchorRefs])
  const busy = Object.values(history.requests).some(request => request.status === 'loading')
  /** Record a placement the list itself made (e.g. a virtualizer size adjustment). */
  const claimScroll = useCallback(() => {
    const scroller = scrollRef.current
    if (scroller) ownedTop.current = scroller.scrollTop
  }, [scrollRef])
  /**
   * The running row average, read when it is needed and never render state: a
   * measurement that redraws the list is measured again, without end (#1772).
   */
  const average = useCallback(() => samples.current.average, [])
  /** Where the held place is now: the row a person reads, or the live end the list is pinned to. Undefined holds nothing. */
  const heldOffset = useCallback((): number | 'end' | undefined => {
    const { history, source, anchorOffset } = current.current
    if (history.viewMode === 'historical') return anchor.current ? anchorOffset?.(anchor.current.position) : undefined
    return history.historyLoaded && !source?.catchingUp ? 'end' : undefined
  }, [])
  return { average, heldOffset, prefix, widthGeneration, onScroll, claimScroll, busy, historical: history.viewMode === 'historical' }
}
